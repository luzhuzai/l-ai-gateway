package domain

import (
	"errors"
	"testing"
	"time"
)

func TestSendTransition(t *testing.T) {
	if err := Reserved.Transition(Sending); err != nil {
		t.Fatal(err)
	}
	for _, next := range []AttemptStatus{Reserved, Sending} {
		if !errors.Is(Sending.Transition(next), ErrInvalidTransition) {
			t.Fatalf("SENDING -> %s did not reject a second permit", next)
		}
	}
}

func TestCanFallback(t *testing.T) {
	now := time.Unix(1, 0)
	safe := Fallback{
		Previous: Outcome{Status: AttemptFailed, RequestStatus: Running, Reason: UpstreamFailure,
			Lease:    Lease{Deadline: now.Add(time.Second)},
			Evidence: Evidence{Execution: NotExecuted, Cost: NoCharge}},
		Released: true, PolicyAllows: true, Compatible: true, BudgetAvailable: true,
		AttemptsLeft: 1, Now: now, Deadline: now.Add(time.Second), MinDuration: time.Millisecond,
	}
	if !CanFallback(safe) || CanFallback(Fallback{}) {
		t.Fatal("explicit safe case must pass, zero value must fail")
	}
	for name, change := range map[string]func(*Fallback){
		"cancelled":              func(f *Fallback) { f.Cancelled = true },
		"cancel requested":       func(f *Fallback) { f.Previous.CancelRequested = true },
		"committed":              func(f *Fallback) { f.Previous.Committed = true },
		"possibly sent":          func(f *Fallback) { f.Previous.Evidence.Execution = PossiblySent },
		"executed":               func(f *Fallback) { f.Previous.Evidence.Execution = Executed },
		"missing proof":          func(f *Fallback) { f.Previous.Evidence.Execution = 0 },
		"unknown fee":            func(f *Fallback) { f.Previous.Evidence.Cost = 0 },
		"not released":           func(f *Fallback) { f.Released = false },
		"policy":                 func(f *Fallback) { f.PolicyAllows = false },
		"incompatible":           func(f *Fallback) { f.Compatible = false },
		"exhausted budget":       func(f *Fallback) { f.BudgetAvailable = false },
		"no attempts":            func(f *Fallback) { f.AttemptsLeft = 0 },
		"expired original lease": func(f *Fallback) { f.Previous.Lease.Deadline = now },
		"request already closed": func(f *Fallback) { f.Previous.RequestStatus = RequestCancelled },
		"write failed":           func(f *Fallback) { f.Previous.DeliveryFailed = true },
		"deadline":               func(f *Fallback) { f.Deadline = now },
		"insufficient time":      func(f *Fallback) { f.MinDuration = 2 * time.Second },
		"zero clock":             func(f *Fallback) { f.Now = time.Time{} },
		"side effects":           func(f *Fallback) { f.SideEffectsPossible = true },
		"permission":             func(f *Fallback) { f.Previous.Reason = Forbidden },
		"cancelled outcome":      func(f *Fallback) { f.Previous.Status = AttemptCancelled },
		"contradictory amount":   func(f *Fallback) { f.Previous.Evidence.Amount = new(Nanos(1)) },
	} {
		t.Run(name, func(t *testing.T) {
			f := safe
			change(&f)
			if CanFallback(f) {
				t.Fatal("unsafe fallback")
			}
		})
	}
}

func TestSuccessWithoutUsage(t *testing.T) {
	for _, e := range []Evidence{{}, {Execution: Executed}, {Execution: Executed, Cost: VerifiedUsage}, {Cost: VerifiedUsage, Amount: new(Nanos)}} {
		got, err := ClassifyBilling(AttemptSucceeded, e)
		if err != nil || got.Status != Pending || got.ChargedNanos != nil {
			t.Fatalf("missing usage should remain frozen: %+v, %v", got, err)
		}
	}
}

func TestBillingEvidence(t *testing.T) {
	usage := Usage{PromptTokens: 1900, CompletionTokens: 200, TotalTokens: 2100}
	for _, tc := range []struct {
		name   string
		status AttemptStatus
		e      Evidence
		want   BillingStatus
	}{
		{"known no cost", AttemptFailed, Evidence{Execution: NotExecuted, Cost: NoCharge}, Released},
		{"cancel before send", AttemptCancelled, Evidence{Execution: NotExecuted, Cost: NoCharge}, Released},
		{"cancel after send", AttemptCancelled, Evidence{Execution: PossiblySent}, Pending},
		{"no execution proof alone", AttemptFailed, Evidence{Execution: NotExecuted}, Pending},
		{"no cost alone", AttemptUnknown, Evidence{Cost: NoCharge}, Pending},
		{"untrusted usage", AttemptSucceeded, Evidence{Execution: Executed, Usage: &usage}, Pending},
		{"confirmed", AttemptSucceeded, Evidence{Execution: Executed, Usage: &usage, Cost: VerifiedUsage, Amount: new(Nanos(5400000))}, Settled},
		{"missing amount", AttemptSucceeded, Evidence{Cost: VerifiedUsage, Usage: &usage}, Pending},
		{"late bill", AttemptCancelled, Evidence{Cost: VerifiedBill, Amount: new(Nanos(10))}, Settled},
		{"invalid usage", AttemptSucceeded, Evidence{Cost: VerifiedUsage, Usage: &Usage{PromptTokens: -1}}, ""},
		{"negative", AttemptUnknown, Evidence{Cost: VerifiedBill, Amount: new(Nanos(-1))}, ""},
		{"contradiction", AttemptSucceeded, Evidence{Execution: NotExecuted, Cost: NoCharge}, ""},
		{"active", Sending, Evidence{}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ClassifyBilling(tc.status, tc.e)
			if tc.want == "" {
				if err == nil {
					t.Fatal("invalid evidence accepted")
				}
				return
			}
			if err != nil || got.Status != tc.want {
				t.Fatalf("got %+v, %v", got, err)
			}
			if tc.want == Settled {
				if got.ChargedNanos == nil || *got.ChargedNanos != *tc.e.Amount {
					t.Fatal("wrong charge")
				}
			} else if got.ChargedNanos != nil {
				t.Fatal("unconfirmed cost exposed")
			}
		})
	}
}
