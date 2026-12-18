package porttest

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/testclock"
)

func setup(t *testing.T) (*Ledger, *testclock.Clock, domain.Lease) {
	t.Helper()
	c := testclock.New(time.Unix(100, 0))
	l := NewLedger(c)
	r := domain.Reservation{
		Request: domain.Request{ID: "request", Principal: domain.Principal{Tenant: "tenant", Project: "project", ID: "principal"},
			Operation: domain.ChatCompletions, ConfigVersion: "c1", Deadline: c.Now().Add(time.Minute)},
		AttemptID: "attempt", Number: 1, ReservedNanos: 8000000,
		Candidate: domain.Candidate{Price: domain.PriceBook{Version: "p1"}},
	}
	lease, err := l.Reserve(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	return l, c, lease
}

func TestBeginSendOnce(t *testing.T) {
	l, _, lease := setup(t)
	const n = 32
	start := make(chan struct{})
	results := make(chan error, n)
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			<-start
			results <- l.BeginSend(t.Context(), lease)
		})
	}
	close(start)
	wg.Wait()
	close(results)
	granted := 0
	for err := range results {
		if err == nil {
			granted++
		} else if !errors.Is(err, domain.ErrInvalidTransition) {
			t.Fatal(err)
		}
	}
	if granted != 1 {
		t.Fatalf("granted %d permits", granted)
	}
	if err := l.BeginSend(t.Context(), lease); !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatal("sequential duplicate send accepted")
	}
}

func TestLeaseChecks(t *testing.T) {
	l, c, lease := setup(t)
	forged := lease
	forged.Principal.Tenant = "other"
	if err := l.BeginSend(t.Context(), forged); !errors.Is(err, domain.NotFound) {
		t.Fatal("wrong tenant")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !errors.Is(l.BeginSend(ctx, lease), context.Canceled) {
		t.Fatal("cancelled context")
	}
	c.Advance(time.Minute)
	if !errors.Is(l.BeginSend(t.Context(), lease), domain.DeadlineExceeded) {
		t.Fatal("expired lease")
	}
	if err := l.Finish(t.Context(), domain.Outcome{Lease: lease, Status: domain.AttemptCancelled,
		RequestStatus: domain.RequestCancelled, Evidence: domain.Evidence{Execution: domain.NotExecuted, Cost: domain.NoCharge}}); err != nil {
		t.Fatal(err)
	}
	if l.BeginSend(t.Context(), lease) == nil {
		t.Fatal("cancelled lease sent")
	}
}

func TestPendingSuccess(t *testing.T) {
	ctx := t.Context()
	l, c, lease := setup(t)
	if err := l.BeginSend(ctx, lease); err != nil {
		t.Fatal(err)
	}
	if err := l.MarkStreaming(ctx, lease); err != nil {
		t.Fatal(err)
	}
	out := domain.Outcome{Lease: lease, Status: domain.AttemptSucceeded, RequestStatus: domain.RequestSucceeded,
		DeliveryFailed: true, Committed: true, Evidence: domain.Evidence{Execution: domain.Executed}}
	if err := l.Finish(ctx, out); err != nil {
		t.Fatal(err)
	}
	if err := l.Finish(ctx, out); !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatal("duplicate finalization")
	}
	c.Advance(365 * 24 * time.Hour)
	other := lease.Principal
	other.Project = "other"
	if _, err := l.GetRequest(ctx, other, lease.RequestID); !errors.Is(err, domain.NotFound) {
		t.Fatal("cross-project query")
	}
	for range 2 {
		s, err := l.GetRequest(ctx, lease.Principal, lease.RequestID)
		if err != nil || s.Status != domain.RequestSucceeded || len(s.Attempts) != 1 {
			t.Fatalf("wrong request: %v", err)
		}
		a := s.Attempts[0]
		if a.Status != domain.AttemptSucceeded || a.Billing.Status != domain.Pending ||
			a.Billing.ChargedNanos != nil || a.ReservedNanos != 8000000 || a.Usage != nil {
			t.Fatalf("wrong billing: %+v", a)
		}
		s.Attempts[0].Billing.Status = domain.Released // must not mutate the ledger
	}
}

func TestSettlementCopiesEvidence(t *testing.T) {
	ctx := t.Context()
	l, _, lease := setup(t)
	if err := l.BeginSend(ctx, lease); err != nil {
		t.Fatal(err)
	}
	usage := domain.Usage{PromptTokens: 1900, CompletionTokens: 200, TotalTokens: 2100}
	amount := domain.Nanos(5400000)
	o := domain.Outcome{Lease: lease, Status: domain.AttemptSucceeded, RequestStatus: domain.RequestSucceeded,
		Evidence: domain.Evidence{Execution: domain.Executed, Cost: domain.VerifiedUsage, Usage: &usage, Amount: &amount}}
	if err := l.Finish(ctx, o); err != nil {
		t.Fatal(err)
	}
	usage.PromptTokens, amount = 0, 0
	for range 2 {
		state, err := l.GetRequest(ctx, lease.Principal, lease.RequestID)
		if err != nil {
			t.Fatal(err)
		}
		a := state.Attempts[0]
		if a.Billing.Status != domain.Settled || a.Billing.ChargedNanos == nil || *a.Billing.ChargedNanos != 5400000 ||
			a.Usage == nil || a.Usage.PromptTokens != 1900 {
			t.Fatal("settlement changed outside the ledger")
		}
		*a.Billing.ChargedNanos, a.Usage.PromptTokens = 0, 0
	}
}
