//go:build h2_integration

package h2_test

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
	cost    = 26_000 // one input plus three actual output tokens
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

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
	schema := "h2_" + hex.EncodeToString(suffix[:])
	role := schema + "_app"
	f.role = role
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

func (f *fixture) audit(t *testing.T, id, status, billing string, held, spent int) {
	t.Helper()
	f.count(t, 1, "SELECT count(*) FROM gateway_requests")
	f.count(t, 1, "SELECT count(*) FROM attempts")
	f.count(t, 1, `SELECT count(*) FROM gateway_requests r JOIN attempts a USING(request_id)
 WHERE request_id=$1 AND tenant_id=$2 AND project_id=$3 AND principal_id=$4
 AND r.status=$5 AND a.status=$5 AND a.billing_status=$6 AND a.reserved_nanos=$7 AND a.charged_nanos=$8
 AND a.provider_request_id='fake-1' AND a.attempt_no=1 AND a.price_version='lab-1' AND r.config_version='mock-0001'`,
		id, tenant, project, subject, status, billing, hold, spent)
	f.count(t, 2, "SELECT count(*) FROM outbox")
	f.count(t, 4, "SELECT count(*) FROM budget_postings")
	f.count(t, 2, `SELECT count(*) FROM (
 SELECT account_id FROM budget_accounts JOIN budget_postings USING(account_id) JOIN outbox USING(event_id)
 GROUP BY account_id HAVING held_nanos=$1 AND spent_nanos=$2
 AND sum(held_delta_nanos)=held_nanos AND sum(spent_delta_nanos)=spent_nanos
 AND count(*) FILTER (WHERE event_kind='HELD' AND held_delta_nanos=$3 AND spent_delta_nanos=0)=1
 AND count(*) FILTER (WHERE event_kind=$4)=1) b`, held, spent, hold, billing)
	sets, err := f.db.PgConn().Exec(f.ctx, file(t, "contracts/reconcile.sql")).ReadAll()
	check(t, err)
	if len(sets) != 6 {
		t.Fatal("missing reconciliation result sets")
	}
	for i, s := range sets[1:5] {
		if !s.CommandTag.Select() || len(s.Rows) != 0 {
			t.Fatalf("reconciliation %d differences=%d", i+1, len(s.Rows))
		}
	}
	if f.up.Received() != 1 {
		t.Fatalf("physical receipts=%d", f.up.Received())
	}
	t.Logf("verified TLS ALPN=h2 physical=1 request=1 attempt=1 %s/%s reserved=%d held=%d spent=%d per layer events=2 postings=4 reconcile=[0 0 0 0]", status, billing, hold, held, spent)
}
