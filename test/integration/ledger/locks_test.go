//go:build ledger_integration

package ledger_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

// Use pg_locks rather than elapsed time as the barrier. The admin connection
// owns a row lock. A second connection must actually be blocked by that PID.
func (db *database) waitForBlock(t *testing.T) {
	t.Helper()
	for {
		var waiting int
		check(t, db.admin.QueryRow(db.ctx, `SELECT count(DISTINCT pid) FROM pg_locks
			WHERE NOT granted AND pg_backend_pid()=ANY(pg_blocking_pids(pid))`).Scan(&waiting))
		if waiting > 0 {
			t.Logf("PG lock waiters blocked by fixture transaction: %d", waiting)
			return
		}
	}
}

func TestRowLocks(t *testing.T) {
	db, l, r := fixture(t, 12_000_000)
	db.exec(t, "BEGIN; SELECT account_id FROM budget_accounts WHERE project_id IS NULL FOR UPDATE")
	type result struct {
		k   domain.Lease
		err error
	}
	reserved := make(chan result, 1)
	go func() { k, err := l.Reserve(db.ctx, r); reserved <- result{k, err} }()
	db.waitForBlock(t)
	db.exec(t, "COMMIT")
	got := <-reserved
	check(t, got.err)

	// If BeginSend reads an unlocked task snapshot it can miss cancellation.
	db.exec(t, "BEGIN; SELECT task_id FROM tasks FOR UPDATE")
	sent := make(chan error, 1)
	go func() { sent <- l.BeginSend(db.ctx, got.k) }()
	db.waitForBlock(t)
	db.exec(t, "UPDATE tasks SET status='CANCELLING'; COMMIT")
	if err := <-sent; !errors.Is(err, domain.TaskClosed) {
		t.Fatal(err)
	}
	db.assert(t, "SELECT count(*) FROM attempts WHERE status='RESERVED'", 1)
	check(t, l.Finish(db.ctx, domain.Outcome{Lease: got.k, Status: domain.AttemptCancelled, RequestStatus: domain.RequestCancelled,
		CancelRequested: true, Evidence: domain.Evidence{Execution: domain.NotExecuted, Cost: domain.NoCharge}}))
	db.balances(t, 3, 0, 0)
	db.assert(t, "SELECT current_parallel FROM tasks", 0)
}

// Block the last account and probe its parents from the blocking connection.
// A savepoint keeps the task account locked across each expected NOWAIT error.
func TestCancelAtLastAccount(t *testing.T) {
	db, l, r := fixture(t, 12_000_000)
	db.exec(t, "BEGIN; SELECT account_id FROM budget_accounts WHERE task_id IS NOT NULL FOR UPDATE")
	ctx, cancel := context.WithCancel(db.ctx)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := l.Reserve(ctx, r)
		result <- err
	}()
	db.waitForBlock(t)
	for _, parent := range []string{"project_id IS NULL", "project_id IS NOT NULL AND task_id IS NULL"} {
		db.exec(t, "SAVEPOINT probe")
		_, err := db.admin.Exec(db.ctx, "SELECT account_id FROM budget_accounts WHERE "+parent+" FOR UPDATE NOWAIT")
		if e, ok := errors.AsType[*pgconn.PgError](err); !ok || e.Code != "55P03" {
			t.Fatalf("expected parent lock (%s): %v", parent, err)
		}
		db.exec(t, "ROLLBACK TO probe; RELEASE probe")
	}
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("reserve blocked on task account: %v", err)
	}
	db.exec(t, "COMMIT")
	// Reacquiring the task lock waits for the cancelled backend to roll back.
	db.exec(t, "SELECT task_id FROM tasks FOR UPDATE")
	db.counts(t, 0, 0, 0, 0)
	db.balances(t, 3, 0, 0)
	db.assert(t, "SELECT steps_used,attempts_used,current_parallel FROM tasks", 0, 0, 0)
}

// Hold the winner inside the posting trigger until a second transaction is
// waiting on its uncommitted unique index entry. A fast lookup cannot see it.
func TestUniqueLoser(t *testing.T) {
	db, l, r := fixture(t, 0)
	db.exec(t, "BEGIN; SELECT account_id FROM budget_accounts WHERE project_id IS NULL FOR UPDATE")
	winner := make(chan error, 1)
	go func() { _, err := l.Reserve(db.ctx, r); winner <- err }()
	db.waitForBlock(t)
	loser := make(chan error, 1)
	go func() { _, err := l.Reserve(db.ctx, distinct(r, 2)); loser <- err }()
	for {
		var chained bool
		check(t, db.admin.QueryRow(db.ctx, `SELECT EXISTS(
			SELECT FROM pg_locks w JOIN pg_locks l ON w.pid=ANY(pg_blocking_pids(l.pid))
			WHERE NOT w.granted AND NOT l.granted AND l.locktype='transactionid'
			AND pg_backend_pid()=ANY(pg_blocking_pids(w.pid)))`).Scan(&chained))
		if chained {
			break
		}
	}
	db.exec(t, "COMMIT")
	check(t, <-winner)
	conflict, ok := errors.AsType[*domain.Conflict](<-loser)
	if !ok || conflict.RequestID != r.Request.ID || conflict.Reason != domain.RequestExists {
		t.Fatal("unique loser did not re-read winner")
	}
	db.counts(t, 1, 1, 1, 2)
	db.balances(t, 2, 8_000_000, 0)
}
