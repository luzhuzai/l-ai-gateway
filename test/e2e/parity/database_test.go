//go:build parity_integration

package parity_test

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
	if dsn == "" {
		t.Fatal("requires isolated PostgreSQL 16 TEST_DATABASE_URL")
	}
	cfg, err := pgx.ParseConfig(dsn)
	local := func(host string) bool {
		return host == "127.0.0.1" || host == "::1" || filepath.IsAbs(host)
	}
	if err != nil || cfg.Database != "gateway_ledger_test" || !local(cfg.Host) {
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
	schema := "g15_" + hex.EncodeToString(suffix[:])
	role := schema + "_app"
	reader := schema + "_observe"

	var madeRole, madeSchema, madeReader bool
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
		if madeReader {
			if _, err := f.db.Exec(ctx, "DROP ROLE "+reader); err != nil {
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
	f.exec(t, "CREATE ROLE "+reader+" NOLOGIN")
	madeReader = true
	f.exec(t, "CREATE SCHEMA "+schema)
	madeSchema = true
	f.exec(t, "SET search_path TO "+schema)
	f.exec(t, file(t, "migrations/001_ledger.sql"))
	f.exec(t, file(t, "migrations/002_ledger_guards.sql"))
	f.exec(t, "GRANT USAGE ON SCHEMA "+schema+" TO "+role+","+reader)
	f.exec(t, "GRANT SELECT (attempt_id,request_id,ledger_event_id,billing_status) ON attempts TO "+reader)
	f.exec(t, "GRANT SELECT (event_id,attempt_id,request_id,event_kind,created_at) ON outbox TO "+reader)
	f.exec(t, "GRANT SELECT (account_id,held_nanos,spent_nanos) ON budget_accounts TO "+reader)
	f.exec(t, "GRANT SELECT (account_id,held_delta_nanos,spent_delta_nanos) ON budget_postings TO "+reader)
	f.count(t, 0, `SELECT count(*) WHERE has_column_privilege($1,'outbox','payload','SELECT')
	OR has_table_privilege($1,'budget_postings','INSERT') OR has_column_privilege($1,'attempts','usage_counts','SELECT')`, reader)
	f.exec(t, strings.ReplaceAll(file(t, "migrations/runtime.sql"), `:"ledger_role"`, role))
	f.exec(t, "GRANT INSERT (task_id,tenant_id,project_id,principal_id,status,deadline_at,max_steps,max_parallel,max_attempts,created_at), UPDATE (status) ON tasks TO "+role)
	f.exec(t, "GRANT SELECT (tenant_id,project_id,principal_id,task_id,limit_nanos), INSERT (account_id,tenant_id,project_id,principal_id,task_id,limit_nanos) ON budget_accounts TO "+role)
	f.exec(t, "GRANT INSERT (event_id,request_id,event_kind,dedup_key,payload) ON outbox TO "+role)
	f.exec(t, `INSERT INTO budget_accounts(account_id,tenant_id,project_id,limit_nanos)
 VALUES($1,$1,NULL,1000000),($2,$1,$2,1000000)`, tenant, project)
	connect := func(role string) string {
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
	f.auditURL = connect(reader)
	return connect(role)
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

// No worker is running. Every attempt must have its own HELD and terminal
// events, including a zero-delta PENDING, on all applicable account layers.
func (f *fixture) audit(t *testing.T, a, b, pending, tasks int) {
	t.Helper()
	for _, stop := range f.drain {
		stop()
	}
	if f.up.Received() != uint64(a) || int(f.secondary.Load()) != b {
		t.Fatalf("physical A=%d B=%d", f.up.Received(), f.secondary.Load())
	}
	n := a + b
	held, spent := pending*hold, (a-pending)*cost+b*72000
	f.count(t, n+2*tasks, "SELECT count(*) FROM gateway_requests")
	f.count(t, n, "SELECT count(*) FROM attempts")
	f.count(t, n, "SELECT count(*) FROM gateway_requests WHERE api_operation='chat.completions'")
	f.count(t, pending, `SELECT count(*) FROM attempts WHERE status='CANCELLED' AND billing_status='PENDING' AND reserved_nanos=66000 AND charged_nanos=0`)
	f.count(t, a-pending, `SELECT count(*) FROM attempts WHERE status='SUCCEEDED' AND billing_status='SETTLED' AND reserved_nanos=66000 AND charged_nanos=18000 AND price_version='lab-1'`)
	f.count(t, b, `SELECT count(*) FROM attempts WHERE status='SUCCEEDED' AND billing_status='SETTLED' AND reserved_nanos=81000 AND charged_nanos=72000 AND price_version='lab-2'`)
	f.count(t, 2, `SELECT count(*) FROM budget_accounts WHERE task_id IS NULL AND held_nanos=$1 AND spent_nanos=$2`, held, spent)
	f.count(t, tasks, `SELECT count(*) FROM budget_accounts WHERE task_id IS NOT NULL AND held_nanos=66000 AND spent_nanos=0`)
	f.count(t, tasks, `SELECT count(*) FROM tasks WHERE status='CANCELLED' AND current_parallel=0 AND attempts_used=1 AND steps_used=1`)
	f.count(t, 2*n+tasks, "SELECT count(*) FROM outbox")
	f.count(t, 0, "SELECT count(*) FROM outbox WHERE published_at IS NOT NULL")
	f.count(t, tasks, `SELECT count(*) FROM outbox WHERE event_kind='TASK_CANCEL'`)
	f.count(t, 4*n+2*tasks, "SELECT count(*) FROM budget_postings")
	f.count(t, 0, `SELECT count(*) FROM attempts a JOIN gateway_requests r USING(request_id)
	WHERE a.status<>r.status OR a.attempt_no<>1 OR a.provider_request_id IS NULL
	OR (SELECT count(*) FROM outbox o WHERE o.attempt_id=a.attempt_id)<>2
	OR NOT EXISTS (SELECT FROM outbox o WHERE o.attempt_id=a.attempt_id AND event_kind='HELD')
	OR NOT EXISTS (SELECT FROM outbox o WHERE o.event_id=a.ledger_event_id AND o.attempt_id=a.attempt_id AND event_kind=a.billing_status)`)
	f.count(t, 0, `SELECT count(*) FROM outbox o JOIN attempts a USING(attempt_id)
	JOIN gateway_requests r ON r.request_id=a.request_id WHERE
	(SELECT count(*) FROM budget_postings p WHERE p.event_id=o.event_id AND
	p.held_delta_nanos=CASE o.event_kind WHEN 'HELD' THEN a.reserved_nanos WHEN 'PENDING' THEN 0 ELSE -a.reserved_nanos END AND
	p.spent_delta_nanos=CASE o.event_kind WHEN 'SETTLED' THEN a.charged_nanos ELSE 0 END)
	<> 2+(r.task_id IS NOT NULL)::integer`)
	sets, err := f.db.PgConn().Exec(f.ctx, file(t, "contracts/reconcile.sql")).ReadAll()
	check(t, err)
	if len(sets) != 6 {
		t.Fatal("missing reconciliation")
	}
	for i, set := range sets[1:5] {
		if !set.CommandTag.Select() || len(set.Rows) != 0 {
			t.Fatalf("reconcile %d differences=%d", i+1, len(set.Rows))
		}
	}
	t.Logf("physical A=%d B=%d requests=%d attempts=%d pending=%d held/parent=%d spent/parent=%d outbox=%d postings=%d reconcile=[0 0 0 0]", a, b, n+2*tasks, n, pending, held, spent, n*2+tasks, 4*n+2*tasks)
}
