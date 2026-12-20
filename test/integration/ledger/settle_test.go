//go:build ledger_integration

package ledger_test

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/store"
)

func sent(t *testing.T, db *database, l *store.Ledger, r domain.Reservation) domain.Outcome {
	t.Helper()
	o, _ := sentWithPermit(t, db, l, r)
	return o
}

func sentWithPermit(t *testing.T, db *database, l *store.Ledger, r domain.Reservation) (domain.Outcome, *store.SendPermit) {
	t.Helper()
	k, err := l.Reserve(db.ctx, r)
	check(t, err)
	permit, err := l.BeginSendWithPermit(db.ctx, k)
	check(t, err)
	return domain.Outcome{Lease: k, Status: domain.AttemptSucceeded, RequestStatus: domain.RequestSucceeded,
		ProviderRequestID: "up-1", Evidence: domain.Evidence{Execution: domain.Executed, Cost: domain.VerifiedUsage,
			Usage: &domain.Usage{PromptTokens: 1900, CompletionTokens: 200, TotalTokens: 2100}, Amount: new(domain.Nanos(5_400_000))}}, permit
}

func TestV14Revisions(t *testing.T) {
	db, l, r := fixture(t, 12_000_000)
	o := sent(t, db, l, r)
	for _, err := range parallel(3, func(int) error { return l.Finish(db.ctx, o) }) {
		check(t, err)
	}
	db.balances(t, 3, 0, 5_400_000)
	db.counts(t, 1, 1, 2, 6)
	b := store.Bill{ProviderRef: r.Candidate.Provider, ProviderRequestID: o.ProviderRequestID, Line: "line-1"}
	for _, v := range []struct {
		rev  int64
		cost domain.Nanos
	}{{1, 6_000_000}, {4, 4_000_000}, {4, 4_000_000}, {3, 7_000_000}, {2, 3_000_000}} {
		b.Revision, b.Amount = v.rev, v.cost
		check(t, l.ApplyBill(db.ctx, o.Lease, b))
	}
	check(t, l.Finish(db.ctx, o))
	b.Revision = 4
	if !errors.Is(l.ApplyBill(db.ctx, o.Lease, b), domain.ErrInvalidEvidence) {
		t.Fatal("conflicting revision")
	}
	db.counts(t, 1, 1, 4, 12)
	db.balances(t, 3, 0, 4_000_000)
	db.assert(t, "SELECT steps_used,attempts_used,current_parallel FROM tasks", 1, 1, 0)
	db.assert(t, `SELECT count(*) FROM budget_postings WHERE held_delta_nanos=-8000000 AND spent_delta_nanos=5400000`, 3)
	db.assert(t, `SELECT count(*) FROM budget_postings WHERE held_delta_nanos=0 AND spent_delta_nanos=-2000000`, 3)
	db.assert(t, `SELECT (payload->>'revision')::bigint, (payload->>'previous_nanos')::bigint,
		(payload->>'charged_nanos')::bigint FROM outbox
		WHERE event_kind='CORRECTED' AND payload->>'revision'='4' AND payload->>'reason'='verified_bill'`,
		4, 6_000_000, 4_000_000)
	if got := db.reconcile(t); got != [4]int{} {
		t.Fatal(got)
	}
	state, err := l.GetRequest(db.ctx, r.Request.Principal, r.Request.ID)
	check(t, err)
	if state.Status != domain.RequestSucceeded || state.Ref != r.Request.Ref || len(state.Attempts) != 1 {
		t.Fatal("request")
	}
	a := state.Attempts[0]
	if a.Billing.Status != domain.Settled || a.Billing.ChargedNanos == nil || *a.Billing.ChargedNanos != 4_000_000 ||
		a.Usage == nil || *a.Usage != *o.Evidence.Usage || a.ReservedNanos != 8_000_000 {
		t.Fatal("last valid revision or usage lost")
	}
}

// A second receipt can establish execution and the provider's request ID
// before the invoice arrives. It is not a replay of the weaker first receipt.
func TestPendingEvidence(t *testing.T) {
	db, l, r := fixture(t, 12_000_000)
	o := sent(t, db, l, r)
	o.Status, o.RequestStatus = domain.AttemptCancelled, domain.RequestCancelled
	o.ProviderRequestID = ""
	o.CancelRequested = true
	o.Evidence = domain.Evidence{Execution: domain.PossiblySent}
	check(t, l.Finish(db.ctx, o))

	late := o
	late.ProviderRequestID = "up-late"
	late.CancelRequested = false
	late.Evidence = domain.Evidence{Execution: domain.Executed}
	for _, err := range parallel(3, func(int) error { return l.Finish(db.ctx, late) }) {
		check(t, err)
	}
	// A stale replay must not refresh the recovery age or rewrite the row.
	db.exec(t, "CREATE TEMP TABLE before_replay AS SELECT xmin::text AS version FROM attempts")
	check(t, l.Finish(db.ctx, o))
	check(t, l.Finish(db.ctx, late))
	db.assert(t, "SELECT count(*) FROM attempts WHERE xmin::text=(SELECT version FROM before_replay)", 1)
	conflict := o
	conflict.Evidence = domain.Evidence{Execution: domain.NotExecuted, Cost: domain.NoCharge}
	if err := l.Finish(db.ctx, conflict); !errors.Is(err, domain.ErrInvalidEvidence) {
		t.Fatalf("contradictory release after execution: %v", err)
	}
	db.counts(t, 1, 1, 2, 6)
	db.balances(t, 3, 8_000_000, 0)
	db.assert(t, "SELECT current_parallel FROM tasks", 0)
	db.assert(t, `SELECT count(*) FROM attempts WHERE billing_status='PENDING'
		AND (finish_meta->>'cancel_requested')::bool AND provider_request_id='up-late'`, 1)
	b := store.Bill{ProviderRef: r.Candidate.Provider, ProviderRequestID: late.ProviderRequestID,
		Line: "line-late", Revision: 1, Amount: 5_400_000}
	for _, err := range parallel(3, func(int) error { return l.ApplyBill(db.ctx, o.Lease, b) }) {
		check(t, err)
	}
	db.counts(t, 1, 1, 3, 9)
	db.balances(t, 3, 0, 5_400_000)
	if got := db.reconcile(t); got != [4]int{} {
		t.Fatal(got)
	}
}

func TestPendingRelease(t *testing.T) {
	db, l, r := fixture(t, 12_000_000)
	o, permit := sentWithPermit(t, db, l, r)
	o.Status, o.RequestStatus = domain.AttemptUnknown, domain.RequestUnknown
	o.Evidence = domain.Evidence{Execution: domain.PossiblySent}
	check(t, l.Finish(db.ctx, o))
	o.Evidence = domain.Evidence{Execution: domain.NotExecuted, Cost: domain.NoCharge}
	expectError(t, l.Finish(db.ctx, o), domain.ErrInvalidTransition)
	for _, err := range parallel(3, func(int) error { return permit.Finish(db.ctx, o) }) {
		check(t, err)
	}
	db.counts(t, 1, 1, 3, 9)
	db.balances(t, 3, 0, 0)
	db.assert(t, "SELECT current_parallel FROM tasks", 0)
	db.assert(t, "SELECT count(*) FROM attempts WHERE status='UNKNOWN' AND billing_status='RELEASED'", 1)
	if got := db.reconcile(t); got != [4]int{} {
		t.Fatal(got)
	}
}

func TestPendingUsageCannotBeReleased(t *testing.T) {
	db, l, r := fixture(t, 12_000_000)
	o := sent(t, db, l, r)
	o.Status, o.RequestStatus = domain.AttemptFailed, domain.RequestFailed
	o.Evidence.Execution = domain.PossiblySent
	o.Evidence.Amount = nil
	early := o
	early.Evidence = domain.Evidence{Execution: domain.PossiblySent}
	check(t, l.Finish(db.ctx, early))
	check(t, l.Finish(db.ctx, o))
	state, err := l.GetRequest(db.ctx, o.Lease.Principal, o.Lease.RequestID)
	check(t, err)
	if len(state.Attempts) != 1 || state.Attempts[0].Usage == nil || *state.Attempts[0].Usage != *o.Evidence.Usage ||
		state.Attempts[0].Billing.Status != domain.Pending || state.Attempts[0].Billing.ChargedNanos != nil {
		t.Fatal("expected late usage without a confirmed charge")
	}
	conflict := o
	conflict.Evidence = domain.Evidence{Execution: domain.NotExecuted, Cost: domain.NoCharge}
	if err := l.Finish(db.ctx, conflict); !errors.Is(err, domain.ErrInvalidEvidence) {
		t.Fatalf("release despite recorded usage: %v", err)
	}
	db.balances(t, 3, 8_000_000, 0)
	o.Evidence.Amount = new(domain.Nanos(5_400_000))
	check(t, l.Finish(db.ctx, o))
	db.counts(t, 1, 1, 3, 9)
	db.balances(t, 3, 0, 5_400_000)
	db.assert(t, "SELECT current_parallel FROM tasks", 0)
}

func TestV15Rollback(t *testing.T) {
	t.Run("last account", func(t *testing.T) {
		db, l, r := fixture(t, 7_999_999)
		if _, err := l.Reserve(db.ctx, r); !errors.Is(err, domain.BudgetExceeded) {
			t.Fatal(err)
		}
		db.counts(t, 0, 0, 0, 0)
		db.balances(t, 3, 0, 0)
		db.assert(t, "SELECT steps_used,attempts_used,current_parallel FROM tasks", 0, 0, 0)
	})
	t.Run("abort after postings", func(t *testing.T) {
		db, l, r := fixture(t, 12_000_000)
		o := sent(t, db, l, r)
		db.exec(t, `CREATE FUNCTION fail_late() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER AS $$
			BEGIN
				IF (SELECT count(*) FROM budget_postings WHERE held_delta_nanos<0)=3 THEN
					RAISE EXCEPTION 'injected after release' USING ERRCODE='LG099';
				END IF;
				RETURN NEW;
			END; $$;
			CREATE TRIGGER late BEFORE UPDATE ON gateway_requests FOR EACH ROW EXECUTE FUNCTION fail_late()`)
		err := l.Finish(db.ctx, o)
		if e, ok := errors.AsType[*pgconn.PgError](err); !ok || e.Code != "LG099" {
			t.Fatalf("fault missed: %v", err)
		}
		db.counts(t, 1, 1, 1, 3)
		db.balances(t, 3, 8_000_000, 0)
		db.assert(t, "SELECT steps_used,attempts_used,current_parallel FROM tasks", 1, 1, 1)
		db.assert(t, "SELECT count(*) FROM attempts WHERE status='SENDING' AND billing_status='HELD'", 1)
		db.exec(t, "DROP TRIGGER late ON gateway_requests")
		check(t, l.Finish(db.ctx, o))
		db.counts(t, 1, 1, 2, 6)
		db.balances(t, 3, 0, 5_400_000)
	})
}
