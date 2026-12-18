package domain

import (
	"errors"
	"time"
)

// Zero values carry no evidence. Neither a status code nor cancellation
// establishes that the operation was free.
type Execution uint8
type CostProof uint8

const (
	ExecutionUnknown Execution = iota
	NotExecuted
	PossiblySent
	Executed
)

const (
	CostUnknown CostProof = iota
	NoCharge
	VerifiedUsage
	VerifiedBill
)

type Evidence struct {
	Execution Execution
	Cost      CostProof
	Usage     *Usage
	Amount    *Nanos // nil until priced against the pinned book or confirmed by bill
}

type Billing struct {
	Status       BillingStatus
	ChargedNanos *Nanos // present only for SETTLED, including an explicit zero
}

var ErrInvalidEvidence = errors.New("invalid billing evidence")

// ClassifyBilling has no clock input. Missing proof always retains the hold.
// Invalid evidence must be investigated without releasing the reservation.
func ClassifyBilling(status AttemptStatus, e Evidence) (Billing, error) {
	if !status.ValidPair(Pending) || e.Execution > Executed || e.Cost > VerifiedBill {
		return Billing{}, ErrInvalidEvidence
	}
	if e.Amount != nil && (*e.Amount < 0 || e.Cost < VerifiedUsage) {
		return Billing{}, ErrInvalidEvidence
	}
	if u := e.Usage; u != nil && (u.PromptTokens < 0 || u.CompletionTokens < 0 ||
		u.TotalTokens < u.PromptTokens || u.TotalTokens-u.PromptTokens != u.CompletionTokens) {
		return Billing{}, ErrInvalidEvidence
	}
	if e.Execution == NotExecuted {
		if status == AttemptSucceeded || e.Usage != nil || e.Cost == VerifiedUsage || e.Cost == VerifiedBill {
			return Billing{}, ErrInvalidEvidence
		}
		if e.Cost == NoCharge {
			return Billing{Status: Released}, nil
		}
	}
	if e.Amount != nil && (e.Cost == VerifiedBill || (e.Cost == VerifiedUsage && e.Usage != nil)) {
		return Billing{Status: Settled, ChargedNanos: new(*e.Amount)}, nil
	}
	return Billing{Status: Pending}, nil
}

type Fallback struct {
	Previous                                            Outcome
	Cancelled, SideEffectsPossible                      bool
	Released, PolicyAllows, Compatible, BudgetAvailable bool
	AttemptsLeft                                        int32
	Now                                                 time.Time
	Deadline                                            time.Time // optional tighter bound, never replaces the lease deadline
	MinDuration                                         time.Duration
}

// CanFallback is a veto check. A true result still requires a new reservation
// and a confirmed BeginSend under the original request deadline.
func CanFallback(f Fallback) bool {
	p := f.Previous
	if f.Cancelled || p.CancelRequested || p.Committed || p.DeliveryFailed || f.SideEffectsPossible {
		return false
	}
	if p.Status != AttemptFailed || p.RequestStatus != Running || !f.Released ||
		!f.PolicyAllows || !f.Compatible || !f.BudgetAvailable || f.AttemptsLeft <= 0 {
		return false
	}
	deadline := EarliestDeadline(p.Lease.Deadline, f.Deadline, time.Time{})
	if f.Now.IsZero() || f.MinDuration < 0 || !deadline.After(f.Now) || deadline.Sub(f.Now) < f.MinDuration {
		return false
	}
	switch p.Reason {
	case UpstreamFailure, Unavailable, RateLimited:
		b, err := ClassifyBilling(p.Status, p.Evidence)
		return err == nil && b.Status == Released
	default:
		return false
	}
}
