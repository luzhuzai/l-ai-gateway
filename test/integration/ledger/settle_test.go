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
	k, err := l.Reserve(db.ctx, r)
	check(t, err)
	check(t, l.BeginSend(db.ctx, k))
	return domain.Outcome{Lease: k, Status: domain.AttemptSucceeded, RequestStatus: domain.RequestSucceeded,
		ProviderRequestID: "up-1", Evidence: domain.Evidence{Execution: domain.Executed, Cost: domain.VerifiedUsage,
			Usage: &domain.Usage{PromptTokens: 1900, CompletionTokens: 200, TotalTokens: 2100}, Amount: new(domain.Nanos(5_400_000))}}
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
