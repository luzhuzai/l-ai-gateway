//go:build rehearsal_integration

package rehearsal

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// Never take a DSN, data directory, pid or port from the environment.
// pg_ctl can only address the PGDATA allocated by this test.
type cluster struct {
	dir, dsn string
	db       *pgx.Conn
}

func privateDB(t *testing.T) *cluster {
	t.Helper()
	for _, item := range os.Environ() {
		if strings.HasPrefix(item, "PG") {
			t.Setenv(strings.SplitN(item, "=", 2)[0], "")
		}
	}
	dir, err := os.MkdirTemp("/tmp", "g17-")
	check(t, err)
	p := &cluster{dir: dir, dsn: "host=" + dir + " port=5617 dbname=postgres user=owner sslmode=disable connect_timeout=3 search_path=g17"}
	t.Cleanup(func() {
		if p.db != nil {
			p.down(t)
		}
		if _, err := os.Stat(dir + "/data/postmaster.pid"); !os.IsNotExist(err) {
			t.Errorf("check private cluster before cleanup: %s", dir)
			return
		}
		check(t, os.RemoveAll(dir))
	})
	p.run(t, "initdb", "-U", "owner", "-A", "trust", "--auth-host=reject", "--no-locale", "-E", "UTF8")
	p.up(t)
	p.exec(t, `CREATE SCHEMA g17;
CREATE ROLE gateway NOLOGIN;
CREATE ROLE worker NOLOGIN;
GRANT USAGE ON SCHEMA g17 TO gateway,worker`)
	for _, name := range []string{"001_ledger.sql", "002_ledger_guards.sql"} {
		p.exec(t, file(t, "migrations/"+name))
	}
	for _, role := range []string{"gateway", "worker"} {
		p.exec(t, strings.ReplaceAll(file(t, "migrations/runtime.sql"), `:"ledger_role"`, role))
	}
	p.exec(t, "REVOKE INSERT ON gateway_requests, attempts FROM worker")
	p.exec(t, strings.ReplaceAll(file(t, "internal/store/recovery/queues.sql"), `:"worker_role"`, "worker"))
	p.exec(t, `INSERT INTO budget_accounts(account_id, tenant_id, project_id, limit_nanos)
VALUES($1,$1,NULL,1000000), ($2,$1,$2,1000000)`, tenant, project)
	return p
}

func file(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("../..", path))
	check(t, err)
	return string(data)
}

func (p *cluster) run(t *testing.T, name string, args ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, append([]string{"-D", p.dir + "/data"}, args...)...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C", "HOME=" + p.dir}
	if err := cmd.Run(); err != nil {
		t.Fatalf("private PG16 %s: %v", name, err)
	}
}

func (p *cluster) up(t *testing.T) {
	t.Helper()
	p.run(t, "pg_ctl", "-l", p.dir+"/pg.log", "-w", "-t", "15", "-o",
		"-k "+p.dir+" -p 5617 -c listen_addresses='' -c statement_timeout=5000 -c idle_in_transaction_session_timeout=5000", "start")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	db, err := pgx.Connect(ctx, p.dsn)
	if err != nil {
		p.run(t, "pg_ctl", "-m", "fast", "-w", "-t", "15", "stop")
		t.Fatal("private PG connection failed")
	}
	p.db = db
	p.count(t, 1, `SELECT count(*) WHERE current_setting('server_version_num')::int/10000=16
AND current_setting('listen_addresses')='' AND inet_server_addr() IS NULL AND NOT pg_is_in_recovery()`)
}

func (p *cluster) down(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	check(t, p.db.Close(ctx))
	p.db = nil
	p.run(t, "pg_ctl", "-m", "fast", "-w", "-t", "15", "stop")
}

func (p *cluster) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	_, err := p.db.Exec(ctx, sql, args...)
	check(t, err)
}

func (p *cluster) count(t *testing.T, want int, sql string, args ...any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var n int
	check(t, p.db.QueryRow(ctx, sql, args...).Scan(&n))
	if n != want {
		t.Fatalf("got %d rows, expected %d", n, want)
	}
}
