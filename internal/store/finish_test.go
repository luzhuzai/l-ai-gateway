package store

import (
	"errors"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

func TestPinnedCost(t *testing.T) {
	a := locked{status: domain.Sending, price: domain.PriceBook{Version: "v", InputPerMillion: 2_000_000, OutputPerMillion: 4_000_000}}
	o := domain.Outcome{Status: domain.AttemptSucceeded, Evidence: domain.Evidence{Cost: domain.VerifiedUsage, Execution: domain.Executed,
		Usage: &domain.Usage{PromptTokens: 2, CompletionTokens: 3, TotalTokens: 5}}}
	b, err := classify(o, a)
	if err != nil || b.Status != domain.Pending {
		t.Fatal("incomplete evidence")
	}
	o.Evidence.Amount = new(domain.Nanos(10))
	if _, err = classify(o, a); !errors.Is(err, domain.ErrInvalidEvidence) {
		t.Fatal("unverified amount accepted")
	}
	o.Evidence.Amount = new(domain.Nanos(16))
	b, err = classify(o, a)
	if err != nil || b.Status != domain.Settled || *b.ChargedNanos != 16 {
		t.Fatal("pinned tariff")
	}
	a.status = domain.Reserved
	o.Status = domain.AttemptCancelled
	if _, err = classify(o, a); !errors.Is(err, domain.ErrInvalidEvidence) {
		t.Fatal("charged before send authorization")
	}
}

func TestPendingReceipt(t *testing.T) {
	a := locked{billing: domain.Pending, status: domain.AttemptCancelled,
		meta: facts{Execution: domain.PossiblySent, Cancel: true}}
	late := domain.Outcome{Status: a.status, DeliveryFailed: true, Evidence: domain.Evidence{Execution: domain.Executed}}
	a.meta = a.receipt(late, domain.Pending)
	want := facts{Execution: domain.Executed, Cancel: true, DeliveryFailed: true}
	for _, execution := range []domain.Execution{domain.ExecutionUnknown, domain.PossiblySent, domain.Executed} {
		replay := domain.Outcome{Status: a.status, Evidence: domain.Evidence{Execution: execution}}
		if got := a.receipt(replay, domain.Pending); got != want {
			t.Fatalf("execution %d: lost facts %+v", execution, got)
		}
	}
	free := domain.Outcome{Status: a.status, Evidence: domain.Evidence{Execution: domain.NotExecuted, Cost: domain.NoCharge}}
	if _, err := classify(free, a); !errors.Is(err, domain.ErrInvalidEvidence) {
		t.Fatalf("release after execution: %v", err)
	}
	a.meta.Execution = domain.NotExecuted
	if _, err := classify(late, a); !errors.Is(err, domain.ErrInvalidEvidence) {
		t.Fatalf("conflicting execution: %v", err)
	}
}

func TestFallbackVetoes(t *testing.T) {
	now := time.Unix(1, 0)
	a := locked{status: domain.Sending, billing: domain.Held, request: domain.Running}
	o := domain.Outcome{Status: domain.AttemptFailed, RequestStatus: domain.Running, Lease: domain.Lease{Deadline: now.Add(time.Minute)},
		Reason: domain.Unavailable, Evidence: domain.Evidence{Execution: domain.NotExecuted, Cost: domain.NoCharge}}
	free := domain.Billing{Status: domain.Released}
	if err := canEnd(a, o, free, now); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*domain.Outcome){
		func(v *domain.Outcome) { v.CancelRequested = true },
		func(v *domain.Outcome) { v.Committed = true },
		func(v *domain.Outcome) { v.DeliveryFailed = true },
		func(v *domain.Outcome) { v.Lease.Deadline = now },
		func(v *domain.Outcome) { v.Status = domain.AttemptCancelled },
		func(v *domain.Outcome) { v.Reason = domain.Forbidden },
		func(v *domain.Outcome) { v.Evidence.Execution = domain.PossiblySent },
	} {
		v := o
		mutate(&v)
		if canEnd(a, v, free, now) == nil {
			t.Fatal("unsafe retry")
		}
	}
	if canEnd(a, o, domain.Billing{Status: domain.Pending}, now) == nil {
		t.Fatal("pending retry")
	}
}

func TestUUID(t *testing.T) {
	if !validID("018f9c20-1111-7111-8111-111111111111") {
		t.Fatal("valid id rejected")
	}
	for _, s := range []string{"", "018f9c20111171118111111111111111", "018f9c20_1111_7111_8111_111111111111", "018f9c20-1111-7111-8111-11111111111z"} {
		if validID(s) {
			t.Fatal("malformed id")
		}
	}
}
