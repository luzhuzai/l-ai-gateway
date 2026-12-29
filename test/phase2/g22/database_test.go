package g22_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		return
	}
	// Do not dump DSNs, SQL details or input bodies on assertion failures.
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		t.Fatalf("PG %s (%s)", pg.Code, pg.ConstraintName)
	}
	t.Fatalf("unexpected error (%T)", err)
}

func file(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("../../..", name))
	check(t, err)
	return string(b)
}

type fixture struct {
	ctx    context.Context
	db     *pgx.Conn
	config *pgxpool.Config
	schema string
	role   string
}

func (f *fixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	_, err := f.db.Exec(f.ctx, sql, args...)
	check(t, err)
}

func (f *fixture) assert(t *testing.T, query string, args ...any) {
	t.Helper()
	var ok bool
	check(t, f.db.QueryRow(f.ctx, query, args...).Scan(&ok))
	if !ok {
		t.Fatal("database invariant failed")
	}
}

func (f *fixture) reject(t *testing.T, code, constraint, sql string, args ...any) {
	t.Helper()
	_, err := f.db.Exec(f.ctx, sql, args...)
	var pg *pgconn.PgError
	if err == nil {
		t.Fatalf("unexpectedly accepted row, expected %s (%s)", code, constraint)
	}
	if !errors.As(err, &pg) || pg.Code != code || pg.ConstraintName != constraint {
		check(t, err)
	}
}

// No default connection. Only touch a fresh, randomly named schema in a local test DB.
func ledger(t *testing.T) *fixture {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("PG16 NOT RUN: set TEST_DATABASE_URL for isolated gateway_ledger_test")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	check(t, err)
	cc := cfg.ConnConfig
	local := func(host string) bool { return filepath.IsAbs(host) || host == "127.0.0.1" || host == "::1" }
	if cc.Database != "gateway_ledger_test" || !local(cc.Host) {
		t.Fatal("requires isolated local gateway_ledger_test")
	}
	for _, alt := range cc.Fallbacks {
		if !local(alt.Host) {
			t.Fatal("nonlocal fallback")
		}
	}
	cc.ConnectTimeout = 3 * time.Second
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	t.Cleanup(cancel)
	db, err := pgx.ConnectConfig(ctx, cc)
	check(t, err)
	t.Cleanup(func() {
		c, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		check(t, db.Close(c))
	})
	var nonce [8]byte
	rand.Read(nonce[:])
	schema := "g22_" + hex.EncodeToString(nonce[:])
	f := &fixture{ctx: ctx, db: db, config: cfg, schema: schema}
	f.assert(t, `SELECT current_setting('server_version_num')::int/10000=16
        AND current_database()='gateway_ledger_test'
        AND (inet_server_addr() IS NULL OR inet_server_addr() IN ('127.0.0.1','::1'))`)
	f.exec(t, "CREATE SCHEMA "+schema)
	t.Cleanup(func() {
		c, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if db.PgConn().TxStatus() != 'I' {
			_, _ = db.Exec(c, "ROLLBACK")
		}
		var installed bool
		check(t, db.QueryRow(c, "SELECT to_regclass($1) IS NOT NULL", schema+".phase2_migrations").Scan(&installed))
		_, err := db.Exec(c, "DROP SCHEMA "+schema+" CASCADE")
		check(t, err)
		if installed {
			for _, suffix := range []string{"console", "public", "audit", "directory", "identity", "billing", "callback", "ops", "fulfill"} {
				_, err = db.Exec(c, "DROP ROLE IF EXISTS "+schema+"_p2_"+suffix)
				check(t, err)
			}
		}
		if f.role != "" {
			_, err = db.Exec(c, "DROP ROLE "+f.role)
			check(t, err)
		}
	})
	f.exec(t, "SET search_path TO "+schema)
	f.exec(t, file(t, "migrations/001_ledger.sql"))
	f.exec(t, file(t, "migrations/002_ledger_guards.sql"))
	return f
}

// Run the unmodified v1 handler with its original grants, never as the schema owner.
func (f *fixture) runtime(t *testing.T) *pgxpool.Pool {
	role := f.schema + "_app"
	f.exec(t, "CREATE ROLE "+role+" NOLOGIN")
	f.role = role
	f.exec(t, "GRANT USAGE ON SCHEMA "+f.schema+" TO "+role)
	f.exec(t, strings.ReplaceAll(file(t, "migrations/runtime.sql"), `:"ledger_role"`, role))
	cfg := f.config.Copy()
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, "SET ROLE "+role+"; SET search_path TO "+f.schema)
		return err
	}
	pool, err := pgxpool.NewWithConfig(f.ctx, cfg)
	check(t, err)
	t.Cleanup(pool.Close)
	var restricted bool
	check(t, pool.QueryRow(f.ctx, `SELECT current_user::text=$1 AND NOT rolsuper AND NOT rolbypassrls
        AND NOT has_schema_privilege(current_schema(),'CREATE')
        AND NOT has_table_privilege('budget_postings','INSERT')
        FROM pg_roles WHERE rolname=current_user`, role).Scan(&restricted))
	if !restricted {
		t.Fatal("v1 runtime role has excess privileges")
	}
	return pool
}

func (f *fixture) peer(t *testing.T) *pgx.Conn {
	t.Helper()
	other, err := pgx.ConnectConfig(f.ctx, f.config.ConnConfig.Copy())
	check(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		check(t, other.Close(ctx))
	})
	_, err = other.Exec(f.ctx, "SET search_path TO "+f.schema)
	check(t, err)
	return other
}

// Release the first transaction only after PG confirms the second is waiting.
func commitAhead(t *testing.T, f *fixture, first pgx.Tx, second *pgx.Conn, run func(context.Context) error) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(f.ctx, 5*time.Second)
	pid := int32(second.PgConn().PID())
	finished := make(chan struct{})
	var result error
	go func() {
		defer close(finished)
		result = run(ctx)
	}()
	defer func() {
		cancel()
		<-finished
	}()
	for {
		var waiting bool
		check(t, first.QueryRow(ctx, "SELECT pg_backend_pid()=ANY(pg_blocking_pids($1))", pid).Scan(&waiting))
		if waiting {
			break
		}
		select {
		case <-finished:
			check(t, result)
			t.Fatal("second operation bypassed the expected row lock")
		default:
		}
	}
	check(t, first.Commit(ctx))
	<-finished
	return result
}
