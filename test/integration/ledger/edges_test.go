//go:build ledger_integration

package ledger_test

import (
	"errors"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/store"
)

func TestScopeAndLimits(t *testing.T) {
	db, l, r := fixture(t, 50_000_000)
	db.exec(t, "UPDATE tasks SET max_parallel=1")
	k, err := l.Reserve(db.ctx, r)
	check(t, err)
	for _, change := range []func(*domain.Principal){
		func(p *domain.Principal) { p.Tenant = domain.TenantID(id(44)) },
		func(p *domain.Principal) { p.Project = domain.ProjectID(id(45)) },
		func(p *domain.Principal) { p.ID = domain.PrincipalID(id(46)) },
	} {
		bad := r
		change(&bad.Request.Principal)
		p := bad.Request.Principal
		if _, err := l.GetRequest(db.ctx, p, k.RequestID); !errors.Is(err, domain.NotFound) {
			t.Fatal(err)
		}
		if _, err := l.Reserve(db.ctx, bad); !errors.Is(err, domain.NotFound) {
			t.Fatal(err)
		}
		fake := k
		fake.Principal = p
		if err := l.BeginSend(db.ctx, fake); !errors.Is(err, domain.NotFound) {
			t.Fatal(err)
		}
	}
	for _, change := range []func(*domain.Lease){
		func(f *domain.Lease) { f.PriceVersion = "other" },
		func(f *domain.Lease) { f.ReservedNanos-- },
		func(f *domain.Lease) { f.Number++ },
		func(f *domain.Lease) { f.Deadline = f.Deadline.Add(time.Nanosecond) },
	} {
		fake := k
		change(&fake)
		if err := l.BeginSend(db.ctx, fake); !errors.Is(err, domain.NotFound) {
			t.Fatal(err)
		}
	}
	conflict := next(r)
	conflict.Request.Ref = r.Request.Ref
	if _, err = l.Reserve(db.ctx, conflict); !errors.Is(err, domain.StepConflict) {
		t.Fatal(err)
	}
	for _, limits := range []string{"max_parallel=1", "max_parallel=2,max_steps=1", "max_steps=2,max_attempts=1"} {
		db.exec(t, "UPDATE tasks SET "+limits)
		if _, err = l.Reserve(db.ctx, next(r)); !errors.Is(err, domain.TaskLimit) {
			t.Fatal(err)
		}
	}
	db.exec(t, "UPDATE tasks SET deadline_at=clock_timestamp()")
	if err = l.BeginSend(db.ctx, k); !errors.Is(err, domain.TaskClosed) {
		t.Fatal(err)
	}
	if _, err = l.Reserve(db.ctx, next(r)); !errors.Is(err, domain.TaskClosed) {
		t.Fatal(err)
	}
	if _, err = l.Reserve(db.ctx, r); !errors.Is(err, domain.RequestExists) {
		t.Fatal(err)
	}
	db.counts(t, 1, 1, 1, 3)
	db.balances(t, 3, 8_000_000, 0)
}

func TestPendingAndOverrun(t *testing.T) {
	db, l, r := fixture(t, 12_000_000)
	o := sent(t, db, l, r)
	check(t, l.MarkStreaming(db.ctx, o.Lease))
	o.CancelRequested = true
	o.Status, o.RequestStatus = domain.AttemptCancelled, domain.RequestCancelled
	o.Evidence = domain.Evidence{Execution: domain.PossiblySent}
	check(t, l.Finish(db.ctx, o))
	db.exec(t, "UPDATE attempts SET updated_at=updated_at-interval '1 year'")
	check(t, l.Finish(db.ctx, o))
	db.balances(t, 3, 8_000_000, 0)
	db.assert(t, "SELECT current_parallel FROM tasks", 0)
	s, err := l.GetRequest(db.ctx, o.Lease.Principal, o.Lease.RequestID)
	check(t, err)
	if len(s.Attempts) != 1 || s.Attempts[0].Billing.Status != domain.Pending || s.Attempts[0].Billing.ChargedNanos != nil || s.Attempts[0].Usage != nil {
		t.Fatal("pending appearance")
	}
	falseRelease := o
	falseRelease.Evidence = domain.Evidence{Execution: domain.NotExecuted, Cost: domain.NoCharge}
	if !errors.Is(l.Finish(db.ctx, falseRelease), domain.ErrInvalidEvidence) {
		t.Fatal("streaming evidence forgotten during late release")
	}
	b := store.Bill{ProviderRef: r.Candidate.Provider, ProviderRequestID: o.ProviderRequestID, Line: "row", Revision: 0, Amount: 13_000_000}
	wrong := b
	wrong.ProviderRef = "other"
	if !errors.Is(l.ApplyBill(db.ctx, o.Lease, wrong), domain.ErrInvalidEvidence) {
		t.Fatal("wrong account")
	}
	check(t, l.ApplyBill(db.ctx, o.Lease, b))
	check(t, l.ApplyBill(db.ctx, o.Lease, b))
	db.assert(t, "SELECT count(*) FROM outbox WHERE (payload->>'over_reservation')::bool", 1)
	db.assert(t, "SELECT current_parallel FROM tasks", 0)
	if _, err := l.Reserve(db.ctx, next(r)); !errors.Is(err, domain.BudgetExceeded) {
		t.Fatal(err)
	}
	db.balances(t, 3, 0, 13_000_000)
	db.counts(t, 1, 1, 3, 9)
	if got := db.reconcile(t); got != [4]int{} {
		t.Fatal(got)
	}
}

func TestSubsequentAttempt(t *testing.T) {
	db, l, r := fixture(t, 12_000_000)
	o, permit := sentWithPermit(t, db, l, r)
	o.Evidence = domain.Evidence{Execution: domain.NotExecuted, Cost: domain.NoCharge}
	o.Status, o.RequestStatus, o.Reason = domain.AttemptFailed, domain.Running, domain.UpstreamFailure
	expectError(t, l.Finish(db.ctx, o), domain.ErrInvalidTransition)
	check(t, permit.Finish(db.ctx, o))
	db.balances(t, 3, 0, 0)
	r.AttemptID = domain.AttemptID(id(17))
	r.Number = 2
	r.Candidate.Price.Version = "p2"
	r.Candidate.Price.Fixed = 1_000_000
	r.ReservedNanos = 9_000_000
	bad := r
	bad.Request.ConfigVersion = "changed"
	if _, err := l.Reserve(db.ctx, bad); !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatal(err)
	}
	k, err := l.Reserve(db.ctx, r)
	check(t, err)
	check(t, l.Finish(db.ctx, o))
	db.balances(t, 3, 9_000_000, 0)
	db.assert(t, "SELECT steps_used,attempts_used,current_parallel FROM tasks", 1, 2, 1)
	if err = l.BeginSend(db.ctx, o.Lease); !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatal(err)
	}
	check(t, l.BeginSend(db.ctx, k))
	zero := domain.Outcome{Lease: k, Status: domain.AttemptSucceeded, RequestStatus: domain.RequestSucceeded,
		Evidence: domain.Evidence{Cost: domain.VerifiedBill, Amount: new(domain.Nanos)}}
	expectError(t, l.Finish(db.ctx, zero), domain.ErrInvalidEvidence)
	zero.ProviderRequestID, zero.Evidence = "up-zero", domain.Evidence{Execution: domain.Executed}
	check(t, l.Finish(db.ctx, zero))
	db.balances(t, 3, 9_000_000, 0)
	check(t, l.ApplyBill(db.ctx, k, store.Bill{ProviderRef: r.Candidate.Provider, ProviderRequestID: "up-zero",
		Line: "explicit-zero", Revision: 0, Amount: 0}))
	db.balances(t, 3, 0, 0)
	s, err := l.GetRequest(db.ctx, k.Principal, k.RequestID)
	check(t, err)
	if len(s.Attempts) != 2 || s.Attempts[0].ID != o.Lease.AttemptID || s.Attempts[1].ID != k.AttemptID ||
		s.Attempts[1].Billing.ChargedNanos == nil || *s.Attempts[1].Billing.ChargedNanos != 0 {
		t.Fatal("attempt list")
	}
	if got := db.reconcile(t); got != [4]int{} {
		t.Fatal(got)
	}
}

func TestBillOwnershipAndOverflow(t *testing.T) {
	db, l, r := fixture(t, 0)
	first := sent(t, db, l, r)
	second := sent(t, db, l, next(r))
	second.ProviderRequestID = "up-2"
	check(t, l.Finish(db.ctx, first))
	check(t, l.Finish(db.ctx, second))
	b := store.Bill{ProviderRef: r.Candidate.Provider, ProviderRequestID: first.ProviderRequestID, Line: "one", Revision: 1, Amount: 5_000_000}
	check(t, l.ApplyBill(db.ctx, first.Lease, b))
	b.ProviderRequestID = second.ProviderRequestID
	if err := l.ApplyBill(db.ctx, second.Lease, b); !errors.Is(err, domain.ErrInvalidEvidence) {
		t.Fatalf("shared line: %v", err)
	}
	b.Line = "two"
	b.Amount = 1<<63 - 1
	if err := l.ApplyBill(db.ctx, second.Lease, b); err == nil {
		t.Fatal("balance wrapped")
	}
	db.counts(t, 2, 2, 5, 10)
	db.balances(t, 2, 0, 10_400_000)
	if got := db.reconcile(t); got != [4]int{} {
		t.Fatal(got)
	}
}
