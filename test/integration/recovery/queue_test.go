//go:build recovery_integration

package recovery_test

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
	"github.com/luzhuzai/l-ai-gateway/internal/recovery"
	pg "github.com/luzhuzai/l-ai-gateway/internal/store/recovery"
)

func TestReviewOutage(t *testing.T) {
	f := setup(t)
	pending(t, f, 1, "p1")
	dir := recovery.Directory(t.TempDir())
	// A private directory with no listening Unix socket forces a real
	// connection failure without stopping any other test's database.
	cfg := f.pool.Config()
	cfg.ConnConfig.Host, cfg.ConnConfig.Fallbacks = t.TempDir(), nil
	pool, err := pgxpool.NewWithConfig(f.ctx, cfg)
	check(t, err)
	defer pool.Close()
	offline := pg.New(pool, identity.NewID)
	b := recovery.Bill{Kind: "aggregate", ProviderRef: "lab", Line: "summary", Revision: 1, Amount: 3500}
	for range 2 {
		reason, err := offline.Import(f.ctx, b, dir)
		check(t, err)
		if reason != "aggregate" {
			t.Fatal("missing manual review")
		}
	}
	line := b
	line.Kind, line.ProviderRequestID, line.Line = "line", "p1", "detail"
	reason, err := offline.Import(f.ctx, line, dir)
	check(t, err)
	if reason != "database_unavailable" {
		t.Fatal("offline detail falsely settled")
	}
	fileCount(t, dir, 2)
	f.count(t, 0, "SELECT count(*) FROM recovery_reviews")
	verify := func(w *pg.Worker) {
		t.Helper()
		var got []recovery.Review
		check(t, w.Reviews(f.ctx, dir, func(r recovery.Review) error { got = append(got, r); return nil }))
		seen := map[string]recovery.Bill{}
		for _, r := range got {
			seen[r.Reason] = r.Bill
		}
		if len(got) != 2 || seen["aggregate"] != b || seen["database_unavailable"] != line {
			t.Fatal("unexpected manual queue")
		}
	}
	verify(offline)
	if err = offline.Replay(f.ctx, dir, 1); err == nil {
		t.Fatal("file acknowledged before database became available")
	}
	fileCount(t, dir, 2)
	w := pg.New(f.pool, identity.NewID)
	// A duplicate online submission races with recovery of the old files.
	_, err = w.Import(f.ctx, b, dir)
	check(t, err)
	check(t, w.Replay(f.ctx, dir, 1))
	fileCount(t, dir, 1)
	check(t, w.Replay(f.ctx, dir, 1))
	fileCount(t, dir, 0)
	f.count(t, 2, "SELECT count(*) FROM recovery_reviews")
	verify(w)
	f.audit(t, 1, 0, 2, hold, 0)
}

func TestEventOutage(t *testing.T) {
	f := setup(t)
	f.reserve(t, 1)
	dir := recovery.Directory(t.TempDir())
	w := pg.New(f.pool, identity.NewID)
	f.exec(t, "BEGIN; LOCK recovery_events IN SHARE MODE")
	done := make(chan error, 1)
	go func() { done <- w.Dispatch(f.ctx, 1, dir) }()
	f.waiters(t, 1)
	// Target only this fixture's own blocked delivery session.
	var pid int32
	check(t, f.admin.QueryRow(f.ctx, `SELECT pid FROM pg_stat_activity
 WHERE application_name=$1 AND datname=current_database() AND pid<>pg_backend_pid()
 AND pg_backend_pid()=ANY(pg_blocking_pids(pid))`, f.schema).Scan(&pid))
	f.exec(t, "SELECT pg_terminate_backend($1) FROM pg_stat_activity WHERE pid=$1 AND application_name=$2", pid, f.schema)
	if err := <-done; err == nil {
		t.Fatal("buffered event falsely marked successful")
	}
	f.exec(t, "COMMIT")
	fileCount(t, dir, 1)
	f.count(t, 0, "SELECT count(*) FROM recovery_events")
	f.count(t, 1, "SELECT count(*) FROM outbox WHERE published_at IS NULL")
	// Two sweepers and outbox redelivery may overlap after reconnection.
	for range 2 {
		go func() { done <- pg.New(f.pool, identity.NewID).Replay(f.ctx, dir, 1) }()
	}
	for range 2 {
		check(t, <-done)
	}
	fileCount(t, dir, 0)
	f.count(t, 1, "SELECT count(*) FROM recovery_events")
	check(t, w.Dispatch(f.ctx, 1, dir))
	f.count(t, 1, "SELECT count(*) FROM recovery_events e JOIN outbox o USING(event_id) WHERE published_at IS NOT NULL")
	f.audit(t, 1, 1, 1, hold, 0)
}

func TestQueueFailsClosed(t *testing.T) {
	f := setup(t)
	k := f.reserve(t, 1)
	w := pg.New(f.pool, identity.NewID)
	dir := recovery.Directory(t.TempDir())
	b := recovery.Bill{Kind: "aggregate", ProviderRef: "lab", Line: "summary", Revision: 1, Amount: 3500}
	f.exec(t, "REVOKE INSERT (review_id,payload) ON recovery_reviews FROM "+f.role)
	if _, err := w.Import(f.ctx, b, dir); err == nil {
		t.Fatal("missing queue privileges masked")
	}
	f.exec(t, "ALTER TABLE recovery_reviews RENAME TO unavailable_reviews")
	if _, err := w.Import(f.ctx, b, dir); err == nil {
		t.Fatal("missing schema masked")
	}
	fileCount(t, dir, 0)
	check(t, w.Dispatch(f.ctx, 1, ""))
	var e recovery.Event
	check(t, f.admin.QueryRow(f.ctx, "SELECT payload FROM recovery_events").Scan(&e))
	if e.Attempt != k.AttemptID || e.Request != k.RequestID || e.Kind != "HELD" || e.Reserved != hold {
		t.Fatal("wrong event projection")
	}
	e.Reserved++
	check(t, dir.Publish(f.ctx, e))
	if err := w.Replay(f.ctx, dir, 1); !errors.Is(err, domain.ErrInvalidEvidence) {
		t.Fatal("mismatched buffered event acknowledged")
	}
	fileCount(t, dir, 1)
	f.count(t, 1, "SELECT count(*) FROM recovery_events WHERE (payload->>'reserved_nanos')::bigint=$1", hold)
	f.audit(t, 1, 1, 1, hold, 0)
}
