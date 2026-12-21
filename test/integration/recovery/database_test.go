//go:build recovery_integration

package recovery_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
	"github.com/luzhuzai/l-ai-gateway/internal/store"
)

type fixture struct {
	ctx          context.Context
	admin        *pgx.Conn
	pool         *pgxpool.Pool
	executor     *pgxpool.Pool
	ledger       *store.Ledger
	schema, role string
}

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

func (f *fixture) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	_, err := f.admin.Exec(f.ctx, q, args...)
	check(t, err)
}

func setup(t *testing.T) *fixture {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	cfg, err := pgxpool.ParseConfig(dsn)
	local := func(h string) bool { return h == "localhost" || h == "127.0.0.1" || h == "::1" || filepath.IsAbs(h) }
	if err != nil || dsn == "" || cfg.ConnConfig.Database != "gateway_ledger_test" || !local(cfg.ConnConfig.Host) {
		t.Fatal("requires isolated local gateway_ledger_test")
	}
	for _, alt := range cfg.ConnConfig.Fallbacks {
		if !local(alt.Host) {
			t.Fatal("non-local fallback")
		}
	}
	cfg.ConnConfig.ConnectTimeout = 4 * time.Second
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	admin, err := pgx.ConnectConfig(ctx, cfg.ConnConfig.Copy())
	if err != nil {
		t.Fatal("unable to reach isolated PostgreSQL")
	}
	var suffix [8]byte
	rand.Read(suffix[:])
	name := "recovery_" + hex.EncodeToString(suffix[:])
	f := &fixture{ctx: ctx, admin: admin, schema: name, role: name + "_worker"}
	var roleCreated, schemaCreated bool
	t.Cleanup(func() {
		c, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		defer admin.Close(c)
		if admin.PgConn().TxStatus() != 'I' {
			_, _ = admin.Exec(c, "ROLLBACK")
		}
		if schemaCreated {
			if _, err := admin.Exec(c, "DROP SCHEMA "+name+" CASCADE"); err != nil {
				t.Error(err)
			}
		}
		if roleCreated {
			if _, err := admin.Exec(c, "DROP ROLE "+f.role); err != nil {
				t.Error(err)
			}
		}
	})
	var version int
	check(t, admin.QueryRow(ctx, "SELECT current_setting('server_version_num')::int").Scan(&version))
	if version/10000 != 16 {
		t.Fatalf("expected PG16, got %d", version)
	}
	f.exec(t, "CREATE ROLE "+f.role+" NOLOGIN")
	roleCreated = true
	f.exec(t, "CREATE SCHEMA "+name)
	schemaCreated = true
	f.exec(t, "SET search_path TO "+name)
	f.exec(t, file(t, "migrations/001_ledger.sql"))
	f.exec(t, file(t, "migrations/002_ledger_guards.sql"))
	f.exec(t, "GRANT USAGE ON SCHEMA "+name+" TO "+f.role)
	f.exec(t, strings.ReplaceAll(file(t, "migrations/runtime.sql"), `:"ledger_role"`, f.role))
	f.exec(t, "REVOKE INSERT ON gateway_requests,attempts FROM "+f.role)
	f.exec(t, strings.ReplaceAll(file(t, "internal/store/recovery/queues.sql"), `:"worker_role"`, f.role))
	cfg.MaxConns = 8
	cfg.ConnConfig.RuntimeParams["application_name"] = name
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, "SET ROLE "+f.role+"; SET search_path TO "+name)
		return err
	}
	f.pool, err = pgxpool.NewWithConfig(ctx, cfg)
	check(t, err)
	t.Cleanup(f.pool.Close)

	// Separate the simulated executor from the worker role.
	cfg = cfg.Copy()
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, "SET search_path TO "+name)
		return err
	}
	f.executor, err = pgxpool.NewWithConfig(ctx, cfg)
	check(t, err)
	t.Cleanup(f.executor.Close)
	f.ledger = store.New(f.executor, identity.NewID)
	f.exec(t, `INSERT INTO tasks(task_id,tenant_id,project_id,principal_id,status,deadline_at,max_steps,max_parallel,max_attempts)
 VALUES ($1,$2,$3,$4,'ACTIVE',clock_timestamp()+interval '2 hours',50,50,50)`, id(4), id(1), id(2), id(3))
	f.exec(t, `INSERT INTO budget_accounts(account_id,tenant_id,project_id,principal_id,task_id,limit_nanos)
 VALUES($1,$4,NULL,NULL,NULL,1000000000),($2,$4,$5,NULL,NULL,1000000000),($3,$4,$5,$6,$7,1000000000)`,
		id(11), id(12), id(13), id(1), id(2), id(3), id(4))
	return f
}

func id(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }

const hold = 8_000_000

func (f *fixture) reserve(t *testing.T, n int) domain.Lease {
	t.Helper()
	k, err := f.ledger.Reserve(f.ctx, reservation(n))
	check(t, err)
	return k
}

func reservation(n int) domain.Reservation {
	p := domain.Principal{Tenant: domain.TenantID(id(1)), Project: domain.ProjectID(id(2)), ID: domain.PrincipalID(id(3))}
	deadline := time.Now().Add(time.Hour)
	return domain.Reservation{Request: domain.Request{Principal: p, ID: domain.RequestID(id(100 + n)), Operation: domain.ChatCompletions,
		Ref:     domain.TaskRef{Task: domain.TaskID(id(4)), Step: domain.StepID(id(200 + n))},
		KeyHMAC: domain.Digest{byte(n)}, BodyHMAC: domain.Digest{41}, ConfigVersion: "v1", Deadline: deadline},
		AttemptID: domain.AttemptID(id(300 + n)), Number: 1, ReservedNanos: hold,
		Candidate: domain.Candidate{Provider: "lab", Model: "fake-text-a", ContextTokens: 4096, MaxOutputTokens: 500,
			Price: domain.PriceBook{Version: "p1", ValidUntil: deadline, InputPerMillion: 2_000_000_000, OutputPerMillion: 8_000_000_000}}}
}

func (f *fixture) expire(t *testing.T, k *domain.Lease) {
	t.Helper()
	check(t, f.admin.QueryRow(f.ctx, `UPDATE gateway_requests SET deadline_at=clock_timestamp()-interval '1 minute'
 WHERE request_id=$1 RETURNING deadline_at`, k.RequestID).Scan(&k.Deadline))
}

func (f *fixture) count(t *testing.T, want int, q string, args ...any) {
	t.Helper()
	var got int
	check(t, f.admin.QueryRow(f.ctx, q, args...).Scan(&got))
	if want != got {
		t.Fatalf("got %d want %d in %s", got, want, q)
	}
}

func (f *fixture) reconcile(t *testing.T, want [4]int) {
	t.Helper()
	results, err := f.admin.PgConn().Exec(f.ctx, file(t, "contracts/reconcile.sql")).ReadAll()
	check(t, err)
	if len(results) != 6 || results[0].CommandTag.String() != "BEGIN" || results[5].CommandTag.String() != "COMMIT" {
		t.Fatal("incomplete reconciliation")
	}
	var got [4]int
	for i, r := range results[1:5] {
		if !r.CommandTag.Select() {
			t.Fatal("missing SELECT")
		}
		got[i] = len(r.Rows)
	}
	if got != want {
		t.Fatalf("reconcile got %v want %v", got, want)
	}
	t.Logf("reconcile rows=%v", got)
}

func (f *fixture) audit(t *testing.T, n, active, events, held, spent int) {
	t.Helper()
	f.count(t, n, "SELECT count(*) FROM gateway_requests")
	f.count(t, n, "SELECT count(*) FROM attempts")
	f.count(t, 1, "SELECT count(*) FROM tasks WHERE steps_used=$1 AND attempts_used=$1 AND current_parallel=$2", n, active)
	f.count(t, events, "SELECT count(*) FROM outbox")
	f.count(t, events*3, "SELECT count(*) FROM budget_postings")
	f.count(t, 3, "SELECT count(*) FROM budget_accounts WHERE held_nanos=$1 AND spent_nanos=$2", held, spent)
	f.reconcile(t, [4]int{})
	t.Logf("requests=%d attempts=%d parallel=%d events=%d postings=%d held=%d spent=%d per layer", n, n, active, events, 3*events, held, spent)
}
