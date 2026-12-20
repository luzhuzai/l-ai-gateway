package store

import (
	"testing"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

func TestCumulativeEvidence(t *testing.T) {
	a := locked{status: domain.AttemptFailed, billing: domain.Pending,
		meta:  facts{Cost: domain.VerifiedUsage},
		usage: &domain.Usage{PromptTokens: 10, CompletionTokens: 20, TotalTokens: 30},
		price: domain.PriceBook{Version: "frozen", Minimum: 100}}
	for _, tc := range []struct {
		name    string
		in, out int64
		proof   domain.CostProof
		amount  *domain.Nanos
		want    error
	}{
		{"stale at same minimum", 10, 19, domain.VerifiedUsage, new(domain.Nanos(100)), domain.ErrInvalidEvidence},
		{"mixed", 11, 19, domain.VerifiedUsage, nil, domain.ErrInvalidEvidence},
		{"unverified increase", 10, 21, domain.CostUnknown, nil, domain.ErrInvalidEvidence},
		{"verified increase", 10, 21, domain.VerifiedUsage, new(domain.Nanos(100)), nil},
		{"duplicate", 10, 20, domain.VerifiedUsage, nil, nil},
		{"bill", 10, 20, domain.VerifiedBill, new(domain.Nanos(100)), domain.ErrInvalidEvidence},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := &domain.Usage{PromptTokens: tc.in, CompletionTokens: tc.out, TotalTokens: tc.in + tc.out}
			o := domain.Outcome{Status: a.status, Evidence: domain.Evidence{Cost: tc.proof, Amount: tc.amount, Usage: u}}
			if _, err := classify(o, a); err != tc.want {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestReceiptReasons(t *testing.T) {
	a := locked{status: domain.Sending, billing: domain.Held}
	o := domain.Outcome{Reason: domain.UpstreamFailure}
	m := a.receipt(o, domain.Pending)
	late := domain.Outcome{Committed: true, DeliveryFailed: true, Reason: domain.DeadlineExceeded}
	m = m.withDelivery(late).withDelivery(domain.Outcome{DeliveryFailed: true, Reason: domain.Unavailable})
	if m.OutcomeReason != domain.UpstreamFailure || m.DeliveryReason != domain.DeadlineExceeded || !m.Committed || !m.DeliveryFailed {
		t.Fatal(m)
	}
}
