//go:build ledger_integration

package ledger_test

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/store"
)

func expectError(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("got %v, want %v", err, want)
	}
}

func (db *database) healthy(t *testing.T) {
	t.Helper()
	if got := db.reconcile(t); got != [4]int{} {
		t.Fatal(got)
	}
}

func TestUsageHistory(t *testing.T) {
	for _, order := range []string{"stale charge", "ascending", "mixed dimensions", "concurrent"} {
		t.Run(order, func(t *testing.T) {
			db, l, r := fixture(t, 12_000_000)
			final := sent(t, db, l, r)
			large := final
			large.Evidence.Amount = nil
			small := large
			small.Evidence.Usage = &domain.Usage{PromptTokens: 1900, CompletionTokens: 100, TotalTokens: 2000}
			switch order {
			case "ascending":
				check(t, l.Finish(db.ctx, small))
				check(t, l.Finish(db.ctx, large))
			case "concurrent":
				check(t, l.Finish(db.ctx, small))
				for _, err := range parallel(8, func(i int) error {
					if i%2 == 0 {
						return l.Finish(db.ctx, large)
					}
					return l.Finish(db.ctx, small)
				}) {
					check(t, err)
				}
			default:
				check(t, l.Finish(db.ctx, large))
				stale := small
				stale.Evidence.Amount = new(domain.Nanos(4_600_000))
				if order == "mixed dimensions" {
					stale.Evidence.Usage = &domain.Usage{PromptTokens: 2000, CompletionTokens: 100, TotalTokens: 2100}
					stale.Evidence.Amount = new(domain.Nanos(4_800_000))
				}
				expectError(t, l.Finish(db.ctx, stale), domain.ErrInvalidEvidence)
			}
			s, err := l.GetRequest(db.ctx, final.Lease.Principal, final.Lease.RequestID)
			check(t, err)
			a := s.Attempts[0]
			if a.Usage == nil || *a.Usage != *final.Evidence.Usage || a.Billing.Status != domain.Pending || a.Billing.ChargedNanos != nil {
				t.Fatalf("pending snapshot lost: %+v", a.Usage)
			}
			db.exec(t, "CREATE TEMP TABLE snapshot AS SELECT xmin::text AS version FROM attempts")
			check(t, l.Finish(db.ctx, small))
			check(t, l.Finish(db.ctx, large))
			db.assert(t, "SELECT count(*) FROM attempts WHERE xmin::text=(SELECT version FROM snapshot)", 1)
			db.balances(t, 3, 8_000_000, 0)
			db.counts(t, 1, 1, 2, 6)
			check(t, l.Finish(db.ctx, final))
			db.balances(t, 3, 0, 5_400_000)
			db.counts(t, 1, 1, 3, 9)
			db.healthy(t)
		})
	}
}

func TestBillEntrance(t *testing.T) {
	db, l, r := fixture(t, 0)
	os := []domain.Outcome{sent(t, db, l, r), sent(t, db, l, next(r))}
	for _, o := range os {
		o.Evidence = domain.Evidence{Cost: domain.VerifiedBill, Amount: new(domain.Nanos(4_000_000))}
		expectError(t, l.Finish(db.ctx, o), domain.ErrInvalidEvidence)
		o.Evidence = domain.Evidence{Execution: domain.PossiblySent}
		check(t, l.Finish(db.ctx, o))
	}
	b := store.Bill{ProviderRef: r.Candidate.Provider, ProviderRequestID: os[0].ProviderRequestID, Line: "same", Revision: 4, Amount: 4_000_000}
	i := one(t, parallel(2, func(i int) error { return l.ApplyBill(db.ctx, os[i].Lease, b) }), domain.ErrInvalidEvidence)
	b.Amount = 7_000_000
	expectError(t, l.ApplyBill(db.ctx, os[i].Lease, b), domain.ErrInvalidEvidence)
	b.Revision = 3
	check(t, l.ApplyBill(db.ctx, os[i].Lease, b))
	db.assert(t, "SELECT count(*) FROM attempts WHERE bill_line='same' AND bill_revision=4", 1)
	db.counts(t, 2, 2, 5, 10)
	db.balances(t, 2, 8_000_000, 4_000_000)
	db.healthy(t)
}

func TestStatusGuard(t *testing.T) {
	db, l, r := fixture(t, 12_000_000)
	o := sent(t, db, l, r)
	reject := func(sql string) {
		t.Helper()
		_, err := db.pool.Exec(db.ctx, sql)
		if pe, ok := errors.AsType[*pgconn.PgError](err); !ok || pe.Code != "23514" {
			t.Errorf("runtime rollback %s: %v", sql, err)
		}
	}
	reject("UPDATE attempts SET status='RESERVED'")
	expectError(t, l.BeginSend(db.ctx, o.Lease), domain.ErrInvalidTransition)
	check(t, l.MarkStreaming(db.ctx, o.Lease))
	reject("UPDATE attempts SET status='SENDING'")
	check(t, l.Finish(db.ctx, o))
	reject("UPDATE attempts SET status='FAILED'")
	reject("UPDATE gateway_requests SET status='RUNNING'")
	db.counts(t, 1, 1, 2, 6)
	db.balances(t, 3, 0, 5_400_000)
	db.healthy(t)
}

func TestUpgradePopulatedLedger(t *testing.T) {
	db, l, r := seedLedger(t, setupThrough001(t), 0)
	old := sent(t, db, l, r)
	// Recreate the historical 001 unversioned writer, including its trigger.
	db.exec(t, `UPDATE attempts SET status='SUCCEEDED',billing_status='SETTLED',charged_nanos=4000000,
		ledger_event_id=$1,provider_request_id=$2,finish_meta='{"proof":3}'`, id(45), old.ProviderRequestID)
	db.exec(t, "UPDATE gateway_requests SET status='SUCCEEDED'")
	live := sent(t, db, l, next(r))
	db.counts(t, 2, 2, 3, 6)
	db.balances(t, 2, 8_000_000, 4_000_000)
	db.healthy(t)
	db.exec(t, string(read(t, "migrations/002_ledger_guards.sql")))
	b := store.Bill{ProviderRef: r.Candidate.Provider, ProviderRequestID: old.ProviderRequestID, Line: "row", Revision: 3, Amount: 7_000_000}
	expectError(t, l.ApplyBill(db.ctx, old.Lease, b), domain.ErrInvalidEvidence)
	_, err := db.pool.Exec(db.ctx, `UPDATE attempts SET billing_status='SETTLED',charged_nanos=7000000,
		ledger_event_id=$1,bill_line='row',bill_revision=3 WHERE attempt_id=$2`, id(47), old.Lease.AttemptID)
	if pe, ok := errors.AsType[*pgconn.PgError](err); !ok || pe.Code != "23514" {
		t.Fatalf("old writer corrected an unversioned bill: %v", err)
	}
	_, err = db.pool.Exec(db.ctx, `UPDATE attempts SET status='SUCCEEDED',billing_status='SETTLED',charged_nanos=4000000,
		ledger_event_id=$1,provider_request_id='up-2',finish_meta='{"proof":3}' WHERE attempt_id=$2`, id(46), live.Lease.AttemptID)
	if pe, ok := errors.AsType[*pgconn.PgError](err); !ok || pe.Code != "23514" {
		t.Fatalf("old writer not rejected: %v", err)
	}
	db.counts(t, 2, 2, 3, 6)
	db.balances(t, 2, 8_000_000, 4_000_000)
	live.ProviderRequestID = "up-2"
	check(t, l.Finish(db.ctx, live))
	db.counts(t, 2, 2, 4, 8)
	db.balances(t, 2, 0, 9_400_000)
	db.healthy(t)
}
