package h3_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	tenant  = "00000000-0000-4000-8000-000000000001"
	project = "00000000-0000-4000-8000-000000000002"
	subject = "00000000-0000-4000-8000-000000000003"
	other   = "00000000-0000-4000-8000-000000000004"
	hold    = 66_000 // one input token plus an output cap of eight
	cost    = 18_000 // one input plus two actual output tokens
)

func file(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("../../..", path))
	check(t, err)
	return string(b)
}

// The admin connection creates only a random test schema and its runtime
// role. Never run migrations against the default search_path.
func (f *fixture) database(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	cfg, err := pgx.ParseConfig(dsn)
	local := func(host string) bool {
		return host == "127.0.0.1" || host == "::1" || host == "localhost" || filepath.IsAbs(host)
	}
	if err != nil || dsn == "" || cfg.Database != "gateway_ledger_test" || !local(cfg.Host) {
		t.Fatal("requires local gateway_ledger_test")
	}
	for _, alt := range cfg.Fallbacks {
		if !local(alt.Host) {
			t.Fatal("non-local fallback")
		}
	}
	cfg.ConnectTimeout = 4 * time.Second
	f.db, err = pgx.ConnectConfig(f.ctx, cfg)
	if err != nil {
		t.Fatal("cannot connect to isolated database")
	}
	var suffix [8]byte
	rand.Read(suffix[:])
	schema := "h3_" + hex.EncodeToString(suffix[:])
	role := schema + "_app"

	var madeRole, madeSchema bool
	t.Cleanup(func() {
		ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		defer f.db.Close(ctx)
		if f.db.PgConn().TxStatus() != 'I' {
			_, _ = f.db.Exec(ctx, "ROLLBACK")
		}
		if madeSchema {
			if _, err := f.db.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
				t.Error(err)
			}
		}
		if madeRole {
			if _, err := f.db.Exec(ctx, "DROP ROLE "+role); err != nil {
				t.Error(err)
			}
		}
	})
	var version int
	check(t, f.db.QueryRow(f.ctx, "SELECT current_setting('server_version_num')::int").Scan(&version))
	if version/10000 != 16 {
		t.Fatalf("need PostgreSQL 16, got %d", version)
	}
	f.exec(t, "CREATE ROLE "+role+" NOLOGIN")
	madeRole = true
	f.exec(t, "CREATE SCHEMA "+schema)
	madeSchema = true
	f.exec(t, "SET search_path TO "+schema)
	f.exec(t, file(t, "migrations/001_ledger.sql"))
	f.exec(t, file(t, "migrations/002_ledger_guards.sql"))
	f.exec(t, "GRANT USAGE ON SCHEMA "+schema+" TO "+role)
	f.exec(t, strings.ReplaceAll(file(t, "migrations/runtime.sql"), `:"ledger_role"`, role))
	f.exec(t, `INSERT INTO budget_accounts(account_id,tenant_id,project_id,limit_nanos)
 VALUES($1,$1,NULL,1000000),($2,$1,$2,1000000)`, tenant, project)
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		u, err := url.Parse(dsn)
		if err != nil {
			t.Fatal("invalid test URL")
		}
		q := u.Query()
		q.Set("search_path", schema)
		q.Set("role", role)
		u.RawQuery = q.Encode()
		return u.String()
	}
	return dsn + " search_path=" + schema + " role=" + role
}

func (f *fixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	_, err := f.db.Exec(f.ctx, sql, args...)
	check(t, err)
}

func (f *fixture) count(t *testing.T, want int, sql string, args ...any) {
	t.Helper()
	var got int
	check(t, f.db.QueryRow(f.ctx, sql, args...).Scan(&got))
	if got != want {
		t.Fatalf("count=%d want %d in %s", got, want, sql)
	}
}

// Audit after process exit so a late retry or missing finalizer cannot
// escape the check. Amounts apply independently to tenant and project.
func (f *fixture) audit(t *testing.T, settled, pending int) {
	t.Helper()
	f.shutdown()
	n := settled + pending
	if f.up.Received() != uint64(n) {
		t.Fatalf("physical=%d want %d", f.up.Received(), n)
	}
	f.count(t, n, "SELECT count(*) FROM gateway_requests")
	f.count(t, n, "SELECT count(*) FROM attempts")
	f.count(t, n, `SELECT count(*) FROM attempts a JOIN gateway_requests r USING(request_id)
 WHERE tenant_id=$1 AND project_id=$2 AND principal_id=$3 AND a.attempt_no=1
 AND r.status=a.status AND a.reserved_nanos=$4 AND a.price_version='lab-1'
 AND r.config_version='mock-0001' AND a.provider_request_id IS NOT NULL`, tenant, project, subject, hold)
	f.count(t, settled, "SELECT count(*) FROM attempts WHERE status='SUCCEEDED' AND billing_status='SETTLED' AND charged_nanos=$1", cost)
	f.count(t, pending, "SELECT count(*) FROM attempts WHERE billing_status='PENDING' AND charged_nanos=0")
	f.count(t, 2*n, "SELECT count(*) FROM outbox")
	f.count(t, 4*n, "SELECT count(*) FROM budget_postings")
	f.count(t, 2*n, "SELECT count(*) FROM budget_postings JOIN outbox USING(event_id) WHERE event_kind='HELD' AND held_delta_nanos=$1 AND spent_delta_nanos=0", hold)
	f.count(t, 2, "SELECT count(*) FROM budget_accounts WHERE held_nanos=$1 AND spent_nanos=$2", pending*hold, settled*cost)
	sets, err := f.db.PgConn().Exec(f.ctx, file(t, "contracts/reconcile.sql")).ReadAll()
	check(t, err)
	if len(sets) != 6 {
		t.Fatal("missing reconciliation results")
	}
	for i, s := range sets[1:5] {
		if !s.CommandTag.Select() || len(s.Rows) != 0 {
			t.Fatalf("reconcile check %d differences=%d", i+1, len(s.Rows))
		}
	}
	t.Logf("physical=requests=attempts=%d settled=%d pending=%d reserved/attempt=%d held/layer=%d spent/layer=%d events=%d postings=%d reconcile=[0 0 0 0]", n, settled, pending, hold, pending*hold, settled*cost, 2*n, 4*n)
}
