//go:build recovery_integration

package recovery_test

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
	"github.com/luzhuzai/l-ai-gateway/internal/recovery"
	"github.com/luzhuzai/l-ai-gateway/internal/store"
	pg "github.com/luzhuzai/l-ai-gateway/internal/store/recovery"
)

func TestV25(t *testing.T) {
	f := setup(t)
	w := pg.New(f.pool, identity.NewID)
	reserved, sent := f.reserve(t, 1), f.reserve(t, 2)
	check(t, f.ledger.BeginSend(f.ctx, sent))
	// Fault boundary: the executor disappears immediately after each commit.
	check(t, w.Recover(f.ctx, 10))
	f.audit(t, 2, 2, 2, 2*hold, 0)
	f.expire(t, &reserved)
	f.expire(t, &sent)
	check(t, w.Recover(f.ctx, 10))
	check(t, pg.New(f.pool, identity.NewID).Recover(f.ctx, 10))
	f.count(t, 1, "SELECT count(*) FROM attempts WHERE attempt_id=$1 AND status='CANCELLED' AND billing_status='RELEASED'", reserved.AttemptID)
	f.count(t, 1, "SELECT count(*) FROM attempts WHERE attempt_id=$1 AND status='UNKNOWN' AND billing_status='PENDING'", sent.AttemptID)
	for _, k := range []domain.Lease{reserved, sent} {
		if !errors.Is(f.ledger.BeginSend(f.ctx, k), domain.ErrInvalidTransition) {
			t.Fatal("lease reused")
		}
	}
	f.audit(t, 2, 0, 4, hold, 0)
}

// G08 chat has no task. Break the executor connection immediately after
// each state change, then lose the recovery worker's first COMMIT too.
func TestV25NoTask(t *testing.T) {
	f := setup(t)
	executor, loseAck := faultPool(t, f.ctx, f.executor)
	l := store.New(executor, identity.NewID)
	a, b := reservation(1), reservation(2)
	a.Request.Ref, b.Request.Ref = domain.TaskRef{}, domain.TaskRef{}
	loseAck(func() error {
		k, err := l.Reserve(f.ctx, a)
		if k != (domain.Lease{}) {
			t.Fatal("unconfirmed reservation returned a lease")
		}
		return err
	})
	k, err := l.Reserve(f.ctx, b)
	check(t, err)
	loseAck(func() error {
		permit, err := l.BeginSendWithPermit(f.ctx, k)
		if permit != nil {
			t.Fatal("unconfirmed send returned a permit")
		}
		return err
	})
	f.count(t, 1, "SELECT count(*) FROM attempts WHERE status='RESERVED' AND billing_status='HELD'")
	f.count(t, 1, "SELECT count(*) FROM attempts WHERE status='SENDING' AND billing_status='HELD'")
	f.count(t, 2, "SELECT count(*) FROM budget_accounts WHERE task_id IS NULL AND held_nanos=$1", 2*hold)
	f.reconcile(t, [4]int{})
	f.exec(t, "UPDATE gateway_requests SET deadline_at=statement_timestamp()-interval '1 minute'")
	pool, loseRelease := faultPool(t, f.ctx, f.pool)
	loseRelease(func() error { return pg.New(pool, identity.NewID).Recover(f.ctx, 1) })
	f.count(t, 1, "SELECT count(*) FROM attempts WHERE billing_status='RELEASED'")
	w := pg.New(f.pool, identity.NewID)
	check(t, w.Recover(f.ctx, 2))
	check(t, w.Recover(f.ctx, 2))
	for _, tc := range []struct {
		r       domain.Reservation
		status  domain.RequestStatus
		billing domain.BillingStatus
	}{{a, domain.RequestCancelled, domain.Released}, {b, domain.RequestUnknown, domain.Pending}} {
		s, err := f.ledger.GetRequest(f.ctx, tc.r.Request.Principal, tc.r.Request.ID)
		check(t, err)
		if s.Status != tc.status || len(s.Attempts) != 1 || s.Attempts[0].ID != tc.r.AttemptID ||
			s.Attempts[0].Billing.Status != tc.billing || s.Attempts[0].Billing.ChargedNanos != nil {
			t.Fatal("unexpected request state or unconfirmed charge exposed")
		}
	}
	f.count(t, 2, "SELECT count(*) FROM gateway_requests WHERE task_id IS NULL")
	f.count(t, 2, "SELECT count(*) FROM attempts")
	f.count(t, 2, "SELECT count(*) FROM budget_accounts WHERE task_id IS NULL AND held_nanos=$1 AND spent_nanos=0", hold)
	f.count(t, 1, "SELECT count(*) FROM budget_accounts WHERE task_id IS NOT NULL AND held_nanos=0 AND spent_nanos=0")
	f.count(t, 4, "SELECT count(*) FROM outbox")
	f.count(t, 8, "SELECT count(*) FROM budget_postings")
	f.reconcile(t, [4]int{})
}

// Follow actual PostgreSQL lock dependencies back to the fixture. Both
// workers have completed the unlocked scan before the executor is released.
func (f *fixture) waiters(t *testing.T, n int) {
	t.Helper()
	for {
		var count int
		check(t, f.admin.QueryRow(f.ctx, `WITH RECURSIVE waiting(pid) AS (
 SELECT pg_backend_pid()
 UNION SELECT l.pid FROM pg_locks l JOIN waiting w ON w.pid=ANY(pg_blocking_pids(l.pid)) WHERE NOT l.granted)
 SELECT count(*)-1 FROM waiting`).Scan(&count))
		if count >= n {
			return
		}
	}
}

func TestExecutorRace(t *testing.T) {
	for _, order := range []string{"executor_first", "recovery_first", "reserved"} {
		t.Run(order, func(t *testing.T) {
			f := setup(t)
			k := f.reserve(t, 1)
			if order != "reserved" {
				check(t, f.ledger.BeginSend(f.ctx, k))
				check(t, f.ledger.BindProviderRequest(f.ctx, k, "active"))
				check(t, f.ledger.MarkStreaming(f.ctx, k))
			}
			f.expire(t, &k)
			f.exec(t, "BEGIN; SELECT task_id FROM tasks FOR UPDATE")
			result := make(chan error, 1)
			workers := make(chan error, 2)
			finish := func() {
				if order == "reserved" {
					result <- f.ledger.BeginSend(f.ctx, k)
					return
				}
				result <- f.ledger.Finish(f.ctx, domain.Outcome{Lease: k, Status: domain.AttemptSucceeded, RequestStatus: domain.RequestSucceeded,
					ProviderRequestID: "active", Evidence: domain.Evidence{Execution: domain.Executed, Cost: domain.VerifiedUsage,
						Usage: &domain.Usage{PromptTokens: 1, CompletionTokens: 3, TotalTokens: 4}, Amount: new(domain.Nanos(26000))}})
			}
			if order == "executor_first" {
				go finish()
				f.waiters(t, 1)
			}
			for range 2 {
				go func() { workers <- pg.New(f.pool, identity.NewID).Recover(f.ctx, 10) }()
			}
			if order != "executor_first" {
				f.waiters(t, 2)
				go finish()
			}
			f.waiters(t, 3)
			f.exec(t, "COMMIT")
			for range 2 {
				check(t, <-workers)
			}
			err := <-result
			switch order {
			case "executor_first":
				check(t, err)
				f.count(t, 1, "SELECT count(*) FROM attempts WHERE status='SUCCEEDED' AND billing_status='SETTLED'")
				f.audit(t, 1, 0, 2, 0, 26000)
			case "recovery_first":
				if !errors.Is(err, domain.ErrInvalidTransition) {
					t.Fatal("terminal state overwritten")
				}
				f.count(t, 1, "SELECT count(*) FROM attempts WHERE status='UNKNOWN' AND billing_status='PENDING'")
				f.audit(t, 1, 0, 2, hold, 0)
				w := pg.New(f.pool, identity.NewID)
				reason, err := w.Import(f.ctx, recovery.Bill{Kind: "line", ProviderRef: "lab", ProviderRequestID: "active", Line: "verified", Revision: 1, Amount: 26000}, recovery.Directory(t.TempDir()))
				check(t, err)
				if reason != "" {
					t.Fatal(reason)
				}
				f.count(t, 1, "SELECT count(*) FROM attempts WHERE status='UNKNOWN' AND billing_status='SETTLED'")
				f.audit(t, 1, 0, 3, 0, 26000)
			case "reserved":
				if !errors.Is(err, domain.ErrInvalidTransition) {
					t.Fatal("late send permit")
				}
				f.audit(t, 1, 0, 2, 0, 0)
			}
		})
	}
}

func TestLockedHeadDoesNotBlockRecovery(t *testing.T) {
	f := setup(t)
	first, second := f.reserve(t, 1), f.reserve(t, 2)
	check(t, f.ledger.BeginSend(f.ctx, second))
	f.exec(t, "UPDATE gateway_requests SET deadline_at=statement_timestamp()-interval '1 minute'")
	// Tied deadlines are ordered by attempt ID. Only the first request is busy.
	f.exec(t, "BEGIN")
	f.exec(t, "SELECT request_id FROM gateway_requests WHERE request_id=$1 FOR UPDATE", first.RequestID)
	cfg := f.pool.Config()
	cfg.ConnConfig.RuntimeParams["lock_timeout"] = "100ms"
	pool, err := pgxpool.NewWithConfig(f.ctx, cfg)
	check(t, err)
	defer pool.Close()
	w := pg.New(pool, identity.NewID)
	err = w.Recover(f.ctx, 1)
	if e, ok := errors.AsType[*pgconn.PgError](err); !ok || e.Code != "55P03" {
		t.Fatalf("expected lock timeout, got %v", err)
	}
	check(t, w.Recover(f.ctx, 1))
	f.count(t, 1, "SELECT count(*) FROM attempts WHERE attempt_id=$1 AND billing_status='PENDING'", second.AttemptID)
	f.count(t, 1, "SELECT count(*) FROM attempts WHERE attempt_id=$1 AND billing_status='HELD'", first.AttemptID)
	f.exec(t, "COMMIT")
	check(t, w.Recover(f.ctx, 1))
	f.audit(t, 2, 0, 4, hold, 0)
}

func TestReconcileDetectsDamage(t *testing.T) {
	for _, tc := range []struct {
		name, damage string
		want         [4]int
	}{
		{"balance", "UPDATE budget_accounts SET held_nanos=0 WHERE project_id IS NULL", [4]int{1, 0, 0, 0}},
		{"missing_layer", "UPDATE budget_accounts SET project_id='" + id(96) + "' WHERE task_id IS NULL AND project_id IS NOT NULL", [4]int{1, 1, 0, 1}},
		{"task", "UPDATE tasks SET current_parallel=0", [4]int{0, 0, 1, 0}},
		{"event", "UPDATE outbox SET attempt_id=NULL", [4]int{0, 0, 0, 3}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			f.reserve(t, 1)
			f.audit(t, 1, 1, 1, hold, 0)
			f.exec(t, tc.damage)
			f.reconcile(t, tc.want)
		})
	}
}
