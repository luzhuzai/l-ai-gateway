//go:build recovery_integration

package recovery_test

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/luzhuzai/l-ai-gateway/internal/identity"
	"github.com/luzhuzai/l-ai-gateway/internal/recovery"
	pg "github.com/luzhuzai/l-ai-gateway/internal/store/recovery"
)

func fileCount(t *testing.T, dir recovery.Directory, want int) {
	t.Helper()
	files, err := os.ReadDir(string(dir))
	check(t, err)
	if len(files) != want {
		t.Fatalf("fallback files=%d want=%d", len(files), want)
	}
}

func TestV26Publication(t *testing.T) {
	f := setup(t)
	f.reserve(t, 1)
	first := pg.New(f.pool, identity.NewID)
	second := pg.New(f.pool, identity.NewID)
	dir := recovery.Directory(t.TempDir())
	f.exec(t, "REVOKE UPDATE (published_at) ON outbox FROM "+f.role)
	if err := first.Dispatch(f.ctx, 1, dir); err == nil {
		t.Fatal("failed marker was acknowledged")
	}
	f.count(t, 1, "SELECT count(*) FROM outbox WHERE published_at IS NULL")
	var version string
	check(t, f.admin.QueryRow(f.ctx, "SELECT xmin::text FROM recovery_events").Scan(&version))
	fileCount(t, dir, 0)
	f.exec(t, "GRANT UPDATE (published_at) ON outbox TO "+f.role)
	// Hold the marker behind a row lock. The consumer effect must already
	// be committed, and another session must skip the active claim.
	f.exec(t, "BEGIN; SELECT event_id FROM outbox FOR NO KEY UPDATE")
	result := make(chan error, 1)
	go func() { result <- first.Dispatch(f.ctx, 1, dir) }()
	f.waiters(t, 1)
	f.count(t, 0, `SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND state LIKE 'idle in transaction%' AND application_name=$1`, f.schema)
	f.count(t, 1, "SELECT count(*) FROM recovery_events WHERE xmin::text=$1", version)
	check(t, second.Dispatch(f.ctx, 1, dir))
	f.exec(t, "COMMIT")
	check(t, <-result)
	check(t, second.Dispatch(f.ctx, 1, dir))
	f.count(t, 1, "SELECT count(*) FROM recovery_events WHERE xmin::text=$1", version)
	f.count(t, 1, "SELECT count(*) FROM outbox WHERE published_at IS NOT NULL")
	fileCount(t, dir, 0)
	f.audit(t, 1, 1, 1, hold, 0)
}

func TestCancelledPublisher(t *testing.T) {
	f := setup(t)
	f.reserve(t, 1)
	w := pg.New(f.pool, identity.NewID)
	dir := recovery.Directory(t.TempDir())
	f.exec(t, "BEGIN; LOCK recovery_events IN SHARE MODE")
	ctx, stop := context.WithCancel(f.ctx)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- w.Dispatch(ctx, 1, dir) }()
	f.waiters(t, 1)
	stop()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("lost cancellation: %v", err)
	}
	f.exec(t, "COMMIT")
	fileCount(t, dir, 0)
	f.count(t, 1, "SELECT count(*) FROM outbox WHERE published_at IS NULL")
	check(t, w.Dispatch(f.ctx, 1, dir))
	f.count(t, 1, "SELECT count(*) FROM outbox WHERE published_at IS NOT NULL")
	f.count(t, 0, `SELECT count(*) FROM pg_locks JOIN pg_stat_activity USING(pid)
 WHERE application_name=$1 AND locktype='advisory'`, f.schema)
	f.audit(t, 1, 1, 1, hold, 0)
}

func TestFailedHeadDoesNotBlockPublication(t *testing.T) {
	f := setup(t)
	first := f.reserve(t, 1)
	second := f.reserve(t, 2)
	f.exec(t, "UPDATE outbox SET created_at=created_at-interval '1 hour' WHERE attempt_id=$1", first.AttemptID)
	// A deterministic write rejection is not a database outage.
	f.exec(t, "ALTER TABLE recovery_events ADD CONSTRAINT reject_first CHECK (payload->>'attempt_id'<>'"+string(first.AttemptID)+"')")
	w := pg.New(f.pool, identity.NewID)
	dir := recovery.Directory(t.TempDir())
	if err := w.Dispatch(f.ctx, 1, dir); err == nil {
		t.Fatal("expected one failed claim")
	}
	fileCount(t, dir, 0)
	check(t, w.Dispatch(f.ctx, 1, dir))
	f.count(t, 1, "SELECT count(*) FROM outbox WHERE attempt_id=$1 AND published_at IS NOT NULL", second.AttemptID)
	f.count(t, 1, "SELECT count(*) FROM outbox WHERE attempt_id=$1 AND published_at IS NULL", first.AttemptID)
	f.exec(t, "ALTER TABLE recovery_events DROP CONSTRAINT reject_first")
	check(t, w.Dispatch(f.ctx, 1, dir))
	f.count(t, 2, "SELECT count(*) FROM outbox WHERE published_at IS NOT NULL")
	f.count(t, 2, "SELECT count(*) FROM recovery_events")
	f.audit(t, 2, 2, 2, 2*hold, 0)
}
