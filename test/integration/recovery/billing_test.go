//go:build recovery_integration

package recovery_test

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/pricing"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/openai"
	"github.com/luzhuzai/l-ai-gateway/internal/recovery"
	"github.com/luzhuzai/l-ai-gateway/internal/store"
	pg "github.com/luzhuzai/l-ai-gateway/internal/store/recovery"
	"github.com/luzhuzai/l-ai-gateway/internal/testprovider"
)

// Intercept the server's COMMIT command tag after the transaction is durable.
type dropAck struct {
	net.Conn
	armed  *atomic.Bool
	offset int
}

func (c *dropAck) Read(buf []byte) (int, error) {
	n, err := c.Conn.Read(buf)
	const tag = "COMMIT\x00"
	for _, b := range buf[:n] {
		if b != tag[c.offset] {
			c.offset = 0
		}
		if b == tag[c.offset] {
			c.offset++
		}
		if c.offset == len(tag) {
			c.offset = 0
			if c.armed.CompareAndSwap(true, false) {
				c.Close()
				return 0, io.ErrUnexpectedEOF
			}
		}
	}
	return n, err
}

// Keep sender and worker privileges separate. Reacquiring the only slot
// after a lost acknowledgement also checks that the failed session exited.
func faultPool(t *testing.T, ctx context.Context, base *pgxpool.Pool) (*pgxpool.Pool, func(func() error)) {
	t.Helper()
	var armed atomic.Bool
	cfg := base.Config()
	cfg.MaxConns = 1
	cfg.ConnConfig.AfterNetConnect = func(_ context.Context, _ *pgconn.Config, c net.Conn) (net.Conn, error) {
		return &dropAck{Conn: c, armed: &armed}, nil
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	check(t, err)
	t.Cleanup(pool.Close)
	return pool, func(op func() error) {
		t.Helper()
		armed.Store(true)
		if err := op(); err == nil || armed.Load() {
			t.Fatal("no lost commit acknowledgement")
		}
		check(t, pool.Ping(ctx))
	}
}

func TestV26Commit(t *testing.T) {
	f := setup(t)
	up, err := testprovider.Start(testprovider.Config{Seed: 31, Events: 3})
	check(t, err)
	defer up.Close()
	k := f.reserve(t, 1)
	sender, loseSettlement := faultPool(t, f.ctx, f.executor)
	permit, err := store.New(sender, identity.NewID).BeginSendWithPermit(f.ctx, k)
	check(t, err)
	adapter, err := openai.New(openai.Config{Provider: "lab", Deployment: "a", Alias: "chat", Model: "fake-text-a",
		APIKey: "fixture", Endpoint: up.URL + "/v1/chat/completions"})
	check(t, err)
	defer adapter.CloseIdleConnections()
	at := domain.Attempt{Lease: k, Candidate: domain.Candidate{Provider: "lab", Deployment: "a", Model: "fake-text-a", Features: domain.Capabilities{Text: true}, MaxOutputTokens: 500, ContextTokens: 4096}}
	in := domain.Intent{Request: domain.Request{ID: k.RequestID, Principal: k.Principal, Operation: domain.ChatCompletions, Deadline: k.Deadline},
		Model: "chat", Required: at.Candidate.Features, Messages: []domain.Message{{Role: domain.User, Content: "synthetic"}}, MaxCompletionTokens: 500}
	s, err := adapter.Open(f.ctx, at, in)
	check(t, err)
	check(t, ports.ReadStream(f.ctx, at, s, nil, func(domain.Event) error { return nil }))
	r := s.(openai.ReceiptStream).Receipt()
	if !r.Complete || !r.UsageFinal || r.ProviderRequestID != "fake-1" {
		t.Fatal("missing supplier receipt")
	}
	value, err := pricing.Cost(domain.PriceBook{Version: "p1", InputPerMillion: 2_000_000_000, OutputPerMillion: 8_000_000_000}, *r.Evidence.Usage)
	check(t, err)
	r.Evidence.Cost, r.Evidence.Amount = domain.VerifiedUsage, &value
	o := domain.Outcome{Lease: k, Status: domain.AttemptSucceeded, RequestStatus: domain.RequestSucceeded, ProviderRequestID: r.ProviderRequestID, Evidence: r.Evidence}
	loseSettlement(func() error { return permit.Finish(f.ctx, o) })
	f.audit(t, 1, 0, 2, 0, 26000)
	check(t, permit.Finish(f.ctx, o))
	if p, err := f.ledger.BeginSendWithPermit(f.ctx, k); p != nil || !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatal("second send right after lost settlement acknowledgement")
	}
	f.audit(t, 1, 0, 2, 0, 26000)

	dir := recovery.Directory(t.TempDir())
	b := recovery.Bill{Kind: "line", ProviderRef: "lab", ProviderRequestID: "fake-1", Line: "line", Revision: 1, Amount: 30000}
	billing, loseCorrection := faultPool(t, f.ctx, f.pool)
	loseCorrection(func() error {
		_, err := pg.New(billing, identity.NewID).Import(f.ctx, b, dir)
		return err
	})
	f.audit(t, 1, 0, 3, 0, 30000)
	w := pg.New(f.pool, identity.NewID)
	for _, v := range []struct{ rev, amount int64 }{{1, 30000}, {4, 25000}, {3, 99999}, {4, 25000}} {
		b.Revision, b.Amount = v.rev, domain.Nanos(v.amount)
		reason, err := w.Import(f.ctx, b, dir)
		check(t, err)
		if reason != "" {
			t.Fatal(reason)
		}
	}
	check(t, w.Recover(f.ctx, 10))
	check(t, f.ledger.Finish(f.ctx, o))
	f.count(t, 1, "SELECT count(*) FROM attempts WHERE bill_revision=4 AND charged_nanos=25000")
	f.count(t, 3, "SELECT count(*) FROM budget_postings WHERE spent_delta_nanos=-5000")
	f.audit(t, 1, 0, 4, 0, 25000)
	if up.Received() != 1 {
		t.Fatalf("physical receipts=%d", up.Received())
	}
	t.Log("physical receipts=1, lost settlement and correction acknowledgements, replay and stale revision ignored")
}

func pending(t *testing.T, f *fixture, n int, providerID string) domain.Lease {
	t.Helper()
	k := f.reserve(t, n)
	check(t, f.ledger.BeginSend(f.ctx, k))
	check(t, f.ledger.Finish(f.ctx, domain.Outcome{Lease: k, Status: domain.AttemptCancelled, RequestStatus: domain.RequestCancelled,
		CancelRequested: true, ProviderRequestID: providerID, Evidence: domain.Evidence{Execution: domain.PossiblySent}}))
	return k
}

func TestV27(t *testing.T) {
	f := setup(t)
	k := pending(t, f, 1, "p1")
	w := pg.New(f.pool, identity.NewID)
	dir := recovery.Directory(t.TempDir())
	b := recovery.Bill{Kind: "aggregate", ProviderRef: "lab", Line: "summary", Revision: 1, Amount: 7000000}
	for range 2 {
		reason, err := w.Import(f.ctx, b, dir)
		check(t, err)
		if reason != "aggregate" {
			t.Fatal("aggregate applied")
		}
	}
	files, err := os.ReadDir(string(dir))
	check(t, err)
	if len(files) != 0 {
		t.Fatal("healthy PostgreSQL must not write the fallback directory")
	}
	f.count(t, 1, "SELECT count(*) FROM recovery_reviews WHERE payload->>'reason'='aggregate'")
	f.audit(t, 1, 0, 2, hold, 0)

	f.exec(t, "UPDATE outbox SET created_at=clock_timestamp()-interval '3 days' WHERE event_kind='PENDING'")
	check(t, f.ledger.RecordDelivery(f.ctx, k, store.Delivery{DeliveryFailed: true}))
	p, err := w.Pending(f.ctx, 24*time.Hour)
	check(t, err)
	if !p.Alert || p.Count != 1 || p.Oldest < 72*time.Hour {
		t.Fatal("delivery reset pending age")
	}
	f.count(t, 1, "SELECT count(*) FROM attempts WHERE status='CANCELLED' AND billing_status='PENDING' AND bill_line IS NULL")
	f.audit(t, 1, 0, 2, hold, 0)
	t.Log("aggregate reviews=1 age>=72h alert=true")
}

func TestUnmatchedAndAmbiguous(t *testing.T) {
	f := setup(t)
	pending(t, f, 1, "same")
	pending(t, f, 2, "same")
	w := pg.New(f.pool, identity.NewID)
	dir := recovery.Directory(t.TempDir())
	b := recovery.Bill{Kind: "line", ProviderRef: "lab", Line: "detail", ProviderRequestID: "same", Amount: 1}
	for _, tc := range []struct{ ref, want string }{{"lab", "ambiguous"}, {"different", "unmatched"}} {
		b.ProviderRef = tc.ref
		reason, err := w.Import(f.ctx, b, dir)
		check(t, err)
		if reason != tc.want {
			t.Fatal("unsafe bill resolution")
		}
	}
	f.audit(t, 2, 0, 4, 2*hold, 0)
}

func TestConcurrentBillConflict(t *testing.T) {
	f := setup(t)
	pending(t, f, 1, "p1")
	dir := recovery.Directory(t.TempDir())
	b := recovery.Bill{Kind: "line", ProviderRef: "lab", ProviderRequestID: "p1", Line: "line", Revision: 1, Amount: 1234}
	start := make(chan struct{})
	results := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			reason, err := pg.New(f.pool, identity.NewID).Import(f.ctx, b, dir)
			if reason != "" {
				err = domain.ErrInvalidEvidence
			}
			results <- err
		}()
	}
	close(start)
	for range 2 {
		check(t, <-results)
	}
	w := pg.New(f.pool, identity.NewID)
	p, err := w.Pending(f.ctx, time.Hour)
	check(t, err)
	if p.Alert || p.Count != 0 || p.Oldest != 0 {
		t.Fatal("settled hold still ageing")
	}
	b.Amount++
	reason, err := w.Import(f.ctx, b, dir)
	check(t, err)
	if reason != "conflicting_evidence" {
		t.Fatal("conflicting revision silently acknowledged")
	}
	f.audit(t, 1, 0, 3, 0, 1234)
}
