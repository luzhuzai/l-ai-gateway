//go:build ledger_integration

package ledger_test

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/pricing"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/openai"
	"github.com/luzhuzai/l-ai-gateway/internal/store"
	"github.com/luzhuzai/l-ai-gateway/internal/testprovider"
)

func independentPool(t *testing.T, db *database) *pgxpool.Pool {
	t.Helper()
	cfg := db.pool.Config()
	cfg.MaxConns = 8
	pool, err := pgxpool.NewWithConfig(db.ctx, cfg)
	check(t, err)
	t.Cleanup(pool.Close)
	var sender, observer int32
	check(t, db.pool.QueryRow(db.ctx, "SELECT pg_backend_pid()").Scan(&sender))
	check(t, pool.QueryRow(db.ctx, "SELECT pg_backend_pid()").Scan(&observer))
	if sender == observer {
		t.Fatal("expected independent PG sessions")
	}
	return pool
}

func independentLedger(t *testing.T, db *database) *store.Ledger {
	t.Helper()
	var seq atomic.Int32
	return store.New(independentPool(t, db), func() (string, error) { return id(3000 + int(seq.Add(1))), nil })
}

// Each subtest owns just one logical request and an independent G03 server.
func (db *database) phase(t *testing.T, request domain.RequestStatus, attempt domain.AttemptStatus,
	billing domain.BillingStatus, held, spent, active, events int64) {
	t.Helper()
	var matching int64
	check(t, db.admin.QueryRow(db.ctx, `SELECT count(*) FROM gateway_requests r JOIN attempts a USING(request_id)
		WHERE r.status=$1 AND a.status=$2 AND a.billing_status=$3 AND a.charged_nanos=$4`,
		request, attempt, billing, spent).Scan(&matching))
	if matching != 1 {
		t.Fatalf("missing %s/%s/%s charge=%d", request, attempt, billing, spent)
	}
	db.assert(t, "SELECT steps_used,attempts_used,current_parallel FROM tasks", 1, 1, active)
	db.counts(t, 1, 1, events, events*3)
	db.balances(t, 3, held, spent)
	db.assert(t, `SELECT count(*) FROM (
		SELECT b.account_id FROM budget_accounts b JOIN budget_postings USING(account_id)
		GROUP BY b.account_id
		HAVING sum(held_delta_nanos)=b.held_nanos AND sum(spent_delta_nanos)=b.spent_nanos
	) p`, 3)
}

func localAdapter(t *testing.T, url string, c domain.Candidate) *openai.Adapter {
	t.Helper()
	a, err := openai.New(openai.Config{Endpoint: url + "/v1/chat/completions", Provider: c.Provider,
		Deployment: c.Deployment, Model: c.Model, Alias: "chat", APIKey: "synthetic", JSONTimeout: 3 * time.Second})
	check(t, err)
	t.Cleanup(a.CloseIdleConnections)
	return a
}

func localIntent(r domain.Reservation) domain.Intent {
	return domain.Intent{Request: r.Request, Model: "chat", Required: domain.Capabilities{Text: true},
		Messages: []domain.Message{{Role: domain.User, Content: "synthetic"}}, MaxCompletionTokens: r.Candidate.MaxOutputTokens}
}

func receiveJSON(t *testing.T, db *database, a *openai.Adapter, k domain.Lease, r domain.Reservation) domain.Outcome {
	t.Helper()
	ctx, cancel := context.WithTimeout(db.ctx, 5*time.Second)
	defer cancel()
	at := domain.Attempt{Lease: k, Candidate: r.Candidate}
	s, err := a.Open(ctx, at, localIntent(r))
	check(t, err)
	var ends int
	check(t, ports.ReadStream(ctx, at, s, nil, func(e domain.Event) error {
		if e.Kind == domain.End {
			ends++
		}
		return nil
	}))
	receipt := s.(openai.ReceiptStream).Receipt()
	e := receipt.Evidence
	if ends != 1 || !receipt.Complete || !receipt.UsageFinal || receipt.Failure != nil ||
		receipt.ProviderRequestID != "fake-1" || e.Execution != domain.Executed || e.Usage == nil ||
		*e.Usage != (domain.Usage{PromptTokens: 1, CompletionTokens: 3, TotalTokens: 4}) {
		t.Fatal("missing complete supplier evidence")
	}
	cost, err := pricing.Cost(r.Candidate.Price, *e.Usage)
	check(t, err)
	if cost != 26_000 {
		t.Fatal(cost)
	}
	e.Cost, e.Amount = domain.VerifiedUsage, &cost
	return domain.Outcome{Lease: k, Status: domain.AttemptSucceeded, RequestStatus: domain.RequestSucceeded,
		ProviderRequestID: receipt.ProviderRequestID, Evidence: e}
}

func TestJR04(t *testing.T) {
	for _, shape := range []string{"failed", "cancelled", "fallback"} {
		for _, order := range []string{"send_first", "release_first"} {
			for i := range 20 {
				t.Run(fmt.Sprintf("%s/%s/%02d", shape, order, i), func(t *testing.T) {
					runJR04(t, shape, order, i%2 == 0)
				})
			}
		}
	}
}

func runJR04(t *testing.T, shape, order string, bind bool) {
	db, l, r := fixture(t, 12_000_000)
	observer := independentLedger(t, db)
	r.Candidate.Model, r.Candidate.Deployment, r.Candidate.Features.Text = "fake-text-a", "loopback", true
	var completed atomic.Int32
	up, err := testprovider.Start(testprovider.Config{Seed: 505, Events: 3, Observe: func(e testprovider.Evidence) {
		if e.Number == 1 && e.Outcome == "complete" && e.Sent == 1 {
			completed.Add(1)
		}
	}})
	check(t, err)
	t.Cleanup(func() { check(t, up.Close()) })
	adapter := localAdapter(t, up.URL, r.Candidate)
	k, err := l.Reserve(db.ctx, r)
	check(t, err)
	state, err := observer.GetRequest(db.ctx, k.Principal, k.RequestID)
	check(t, err)
	if len(state.Attempts) != 1 || state.Attempts[0].Status != domain.Reserved || state.Attempts[0].Billing.Status != domain.Held {
		t.Fatal("observer missed the reservation")
	}
	old := domain.Outcome{Lease: k, Status: domain.AttemptFailed, RequestStatus: domain.RequestFailed, Reason: domain.Unavailable,
		Evidence: domain.Evidence{Execution: domain.NotExecuted, Cost: domain.NoCharge}}
	switch shape {
	case "cancelled":
		old.Status, old.RequestStatus, old.CancelRequested = domain.AttemptCancelled, domain.RequestCancelled, true
	case "fallback":
		old.RequestStatus = domain.Running
	}
	db.phase(t, domain.Running, domain.Reserved, domain.Held, 8_000_000, 0, 1, 1)
	if order == "release_first" {
		// PG wait queues force the conditional release to win against the sender.
		db.exec(t, "BEGIN; SELECT task_id FROM tasks FOR UPDATE")
		released, started := make(chan error, 1), make(chan error, 1)
		go func() { released <- observer.Finish(db.ctx, old) }()
		db.waitForBlock(t)
		go func() { started <- l.BeginSend(db.ctx, k) }()
		db.waitForChain(t)
		db.exec(t, "COMMIT")
		check(t, <-released)
		sendErr := <-started
		if sendErr == nil {
			receiveJSON(t, db, adapter, k, r)
		}
		expectError(t, sendErr, domain.ErrInvalidTransition)
		check(t, observer.Finish(db.ctx, old))
		expectError(t, l.BeginSend(db.ctx, k), domain.ErrInvalidTransition)
		db.phase(t, old.RequestStatus, old.Status, domain.Released, 0, 0, 0, 2)
		db.assert(t, "SELECT count(*) FROM outbox WHERE event_kind='RELEASED'", 1)
		if up.Received() != 0 || completed.Load() != 0 {
			t.Fatal("sent after pre-send release")
		}
		db.healthy(t)
		return
	}

	check(t, l.BeginSend(db.ctx, k))
	o := receiveJSON(t, db, adapter, k, r)
	if bind {
		check(t, l.BindProviderRequest(db.ctx, k, o.ProviderRequestID))
	}
	if up.Received() != 1 || completed.Load() != 1 {
		t.Fatal("supplier did not receive and complete exactly once")
	}
	db.phase(t, domain.Running, domain.Sending, domain.Held, 8_000_000, 0, 1, 1)

	// The complete provider receipt is available but the owner's Finish must
	// wait until the separate observer has tried to spend its stale evidence.
	ready, proceed, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		close(ready)
		select {
		case <-proceed:
			done <- l.Finish(db.ctx, o)
		case <-db.ctx.Done():
			done <- db.ctx.Err()
		}
	}()
	<-ready
	staleErr := observer.Finish(db.ctx, old)
	bill := store.Bill{ProviderRef: r.Candidate.Provider, ProviderRequestID: o.ProviderRequestID, Line: "receipt", Revision: 1, Amount: 26_000}
	if staleErr == nil {
		close(proceed)
		finishErr := <-done
		billErr := l.ApplyBill(db.ctx, k, bill)
		db.phase(t, old.RequestStatus, old.Status, domain.Released, 0, 0, 0, 2)
		t.Fatalf("stale release accepted: physical=%d complete=%d expected=26000 held=0 spent=0 parallel=0 events=2 postings=6 owner=%v bill=%v reconcile=%v",
			up.Received(), completed.Load(), finishErr, billErr, db.reconcile(t))
	}
	expectError(t, staleErr, domain.ErrInvalidTransition)
	expectError(t, observer.FinishAfterSend(db.ctx, old), domain.ErrInvalidTransition)
	expectError(t, observer.ReleaseExpiredReservation(db.ctx, k), domain.ErrInvalidTransition)
	partial := old
	partial.Evidence.Cost = domain.CostUnknown
	expectError(t, observer.Finish(db.ctx, partial), domain.ErrInvalidTransition)
	partial.Evidence = domain.Evidence{Cost: domain.NoCharge}
	expectError(t, observer.Finish(db.ctx, partial), domain.ErrInvalidTransition)
	db.phase(t, domain.Running, domain.Sending, domain.Held, 8_000_000, 0, 1, 1)
	close(proceed)
	check(t, <-done)
	db.phase(t, domain.RequestSucceeded, domain.AttemptSucceeded, domain.Settled, 0, 26_000, 0, 2)
	db.assert(t, `SELECT count(*) FROM attempts WHERE provider_request_id='fake-1'
		AND usage_counts @> '{"PromptTokens":1,"CompletionTokens":3,"TotalTokens":4}'`, 1)
	check(t, l.ApplyBill(db.ctx, k, bill))
	db.phase(t, domain.RequestSucceeded, domain.AttemptSucceeded, domain.Settled, 0, 26_000, 0, 3)
	corrected := bill
	corrected.Revision, corrected.Amount = 2, 28_000
	check(t, l.ApplyBill(db.ctx, k, corrected))
	for range 3 {
		err := observer.Finish(db.ctx, old)
		if !errors.Is(err, domain.ErrInvalidEvidence) && !errors.Is(err, domain.ErrInvalidTransition) {
			t.Fatalf("stale replay: %v", err)
		}
		check(t, l.Finish(db.ctx, o))
		check(t, l.ApplyBill(db.ctx, k, bill))
		check(t, l.ApplyBill(db.ctx, k, corrected))
	}
	db.phase(t, domain.RequestSucceeded, domain.AttemptSucceeded, domain.Settled, 0, 28_000, 0, 4)
	db.assert(t, "SELECT count(*) FROM budget_postings WHERE held_delta_nanos=-8000000 AND spent_delta_nanos=26000", 3)
	db.assert(t, "SELECT count(*) FROM budget_postings WHERE held_delta_nanos=0 AND spent_delta_nanos=2000", 3)
	db.assert(t, `SELECT count(*) FILTER (WHERE event_kind='SETTLED'),
		count(*) FILTER (WHERE event_kind='CORRECTED'),count(*) FILTER (WHERE event_kind='RELEASED') FROM outbox`, 1, 2, 0)
	if up.Received() != 1 || completed.Load() != 1 {
		t.Fatal("duplicate physical execution")
	}
	db.healthy(t)
}

func TestPermitOwnership(t *testing.T) {
	db, l, r := fixture(t, 16_000_000)
	a, permit := sentWithPermit(t, db, l, r)
	b, other := sentWithPermit(t, db, l, next(r))
	a.Status, a.RequestStatus = domain.AttemptFailed, domain.RequestFailed
	a.Evidence = domain.Evidence{Execution: domain.NotExecuted, Cost: domain.NoCharge}
	for _, wrong := range []*store.SendPermit{nil, {}, other} {
		expectError(t, wrong.Finish(db.ctx, a), domain.ErrInvalidTransition)
	}
	loser, err := independentLedger(t, db).BeginSendWithPermit(db.ctx, a.Lease)
	expectError(t, err, domain.ErrInvalidTransition)
	if loser != nil {
		t.Fatal("loser obtained capability")
	}
	tampered := a
	tampered.Lease.Principal.Tenant = domain.TenantID(id(90))
	expectError(t, permit.Finish(db.ctx, tampered), domain.ErrInvalidTransition)
	db.balances(t, 3, 16_000_000, 0)
	db.assert(t, "SELECT current_parallel FROM tasks", 2)
	check(t, l.MarkStreaming(db.ctx, a.Lease))
	expectError(t, permit.Finish(db.ctx, a), domain.ErrInvalidEvidence)
	expectError(t, l.Finish(db.ctx, a), domain.ErrInvalidEvidence)
	check(t, l.Finish(db.ctx, b))
	db.balances(t, 3, 8_000_000, 5_400_000)
	db.assert(t, "SELECT current_parallel FROM tasks", 1)
	db.healthy(t)
}

func TestOwnerDialFailure(t *testing.T) {
	db, l, r := fixture(t, 12_000_000)
	r.Candidate.Model, r.Candidate.Deployment, r.Candidate.Features.Text = "fake-text-a", "loopback", true
	up, err := testprovider.Start(testprovider.Config{Seed: 505, Events: 3})
	check(t, err)
	check(t, up.Close()) // refuse the actual TCP dial before any write
	a := localAdapter(t, up.URL, r.Candidate)
	k, err := l.Reserve(db.ctx, r)
	check(t, err)
	permit, err := l.BeginSendWithPermit(db.ctx, k)
	check(t, err)
	s, err := a.Open(db.ctx, domain.Attempt{Lease: k, Candidate: r.Candidate}, localIntent(r))
	var f *domain.Failure
	if s != nil || !errors.As(err, &f) || f.Reason != domain.UpstreamFailure ||
		f.Evidence.Execution != domain.NotExecuted || f.Evidence.Cost != domain.NoCharge || up.Received() != 0 {
		t.Fatalf("expected an unsent dial failure, received=%d", up.Received())
	}
	o := domain.Outcome{Lease: k, Status: domain.AttemptFailed, RequestStatus: domain.RequestFailed,
		Reason: f.Reason, Evidence: f.Evidence}
	expectError(t, l.Finish(db.ctx, o), domain.ErrInvalidTransition)
	check(t, permit.Finish(db.ctx, o))
	check(t, permit.Finish(db.ctx, o))
	db.phase(t, o.RequestStatus, o.Status, domain.Released, 0, 0, 0, 2)
	db.healthy(t)
}
