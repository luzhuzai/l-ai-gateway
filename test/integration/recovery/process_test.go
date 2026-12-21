//go:build recovery_integration

package recovery_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/recovery"
)

func (f *fixture) workerDSN(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		u, err := url.Parse(dsn)
		if err != nil {
			t.Fatal("invalid test URL")
		}
		q := u.Query()
		q.Set("role", f.role)
		q.Set("search_path", f.schema)
		u.RawQuery = q.Encode()
		return u.String()
	}
	return dsn + " role=" + f.role + " search_path=" + f.schema
}

func TestWorkerRestart(t *testing.T) {
	f := setup(t)
	exe := filepath.Join(t.TempDir(), "worker")
	check(t, exec.CommandContext(f.ctx, "go", "build", "-o", exe, "../../../cmd/worker").Run())
	dir := t.TempDir()
	dsn := f.workerDSN(t)
	worker := func(args ...string) *exec.Cmd {
		cmd := exec.CommandContext(f.ctx, exe, append([]string{"-dir", dir}, args...)...)
		cmd.Env = append(os.Environ(), "WORKER_DATABASE_URL="+dsn)
		return cmd
	}
	k := f.reserve(t, 1)
	check(t, f.ledger.BeginSend(f.ctx, k))
	check(t, f.ledger.BindProviderRequest(f.ctx, k, "fixture"))
	f.expire(t, &k)
	// Hold the marker update behind a row lock. The durable consumer result
	// must already exist when the first process reaches this barrier.
	f.exec(t, "BEGIN; SELECT event_id FROM outbox FOR NO KEY UPDATE")
	child := worker()
	check(t, child.Start())
	defer func() {
		if child.ProcessState == nil {
			_ = child.Process.Kill()
			_ = child.Wait()
		}
	}()
	f.waiters(t, 1)
	var first, version string
	check(t, f.admin.QueryRow(f.ctx, "SELECT event_id::text,xmin::text FROM recovery_events").Scan(&first, &version))
	f.count(t, 1, "SELECT count(*) FROM recovery_events")
	check(t, child.Process.Kill())
	var exited *exec.ExitError
	if !errors.As(child.Wait(), &exited) || exited.ProcessState.Exited() {
		t.Fatal("worker did not die at marker")
	}
	// Killing a client alone need not abort a statement already inside
	// PostgreSQL. Cancel only the marker statement behind our own lock and
	// observe the barrier clear before releasing the row.
	f.exec(t, `SELECT pg_cancel_backend(pid) FROM pg_locks
 WHERE NOT granted AND pg_backend_pid()=ANY(pg_blocking_pids(pid))`)
	for {
		var blocked bool
		check(t, f.admin.QueryRow(f.ctx, `SELECT EXISTS(SELECT FROM pg_locks
 WHERE NOT granted AND pg_backend_pid()=ANY(pg_blocking_pids(pid)))`).Scan(&blocked))
		if !blocked {
			break
		}
	}
	f.exec(t, "COMMIT")
	f.count(t, 2, "SELECT count(*) FROM outbox WHERE published_at IS NULL")
	f.exec(t, "UPDATE outbox SET created_at=clock_timestamp()-interval '2 days' WHERE event_kind='PENDING'")
	out, err := worker("-pending-cycle", "24h").CombinedOutput()
	check(t, err)
	if !bytes.Contains(out, []byte("WARN")) || !bytes.Contains(out, []byte("gw_pending_oldest_seconds=")) || !bytes.Contains(out, []byte("alert=true")) {
		t.Fatal("no ageing alert on restart")
	}
	f.count(t, 2, "SELECT count(*) FROM outbox WHERE published_at IS NOT NULL")
	f.count(t, 2, "SELECT count(*) FROM recovery_events")
	f.count(t, 1, "SELECT count(*) FROM recovery_events WHERE event_id=$1 AND xmin::text=$2", first, version)
	f.audit(t, 1, 0, 2, hold, 0)
	t.Log("SIGKILL at marker, replay after restart, pending alert observed")

	path := filepath.Join(t.TempDir(), "verified.json")
	b := recovery.Bill{Kind: "aggregate", ProviderRef: "lab", Line: "summary", Revision: 1, Amount: 4000}
	submit := func() {
		data, err := json.Marshal(b)
		check(t, err)
		check(t, os.WriteFile(path, data, 0600))
		check(t, worker("-job", "import", "-bill", path).Run())
	}
	submit()
	submit()
	f.count(t, 1, "SELECT count(*) FROM recovery_reviews")
	queue, err := worker("-job", "reviews").Output()
	check(t, err)
	var r recovery.Review
	check(t, json.Unmarshal(queue, &r))
	if r.Reason != "aggregate" || r.Bill != b {
		t.Fatal("missing queued difference")
	}
	f.audit(t, 1, 0, 2, hold, 0)
	b.Kind, b.Line, b.ProviderRequestID = "line", "detail", "fixture"
	submit()
	submit()
	check(t, worker().Run())
	f.count(t, 3, "SELECT count(*) FROM outbox WHERE published_at IS NOT NULL")
	f.audit(t, 1, 0, 3, 0, 4000)

	// A verified overrun must not be clipped to the hold or budget.
	b.Revision, b.Amount = 2, 1_000_000_001
	submit()
	submit()
	out, err = worker().CombinedOutput()
	check(t, err)
	if !bytes.Contains(out, []byte("WARN")) || !bytes.Contains(out, []byte("charge exceeds reservation")) {
		t.Fatal("missing overrun alert")
	}
	if _, err = f.ledger.Reserve(f.ctx, reservation(2)); !errors.Is(err, domain.BudgetExceeded) {
		t.Fatal("overdrawn account still admitted work")
	}
	f.count(t, 1, "SELECT count(*) FROM outbox WHERE published_at IS NOT NULL AND event_kind='CORRECTED'")
	f.audit(t, 1, 0, 4, 0, int(b.Amount))
	f.count(t, 4, "SELECT count(*) FROM recovery_events")
	files, err := os.ReadDir(dir)
	check(t, err)
	if len(files) != 0 {
		t.Fatal("healthy database wrote files")
	}
}
