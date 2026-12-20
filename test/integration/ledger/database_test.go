//go:build ledger_integration

package ledger_test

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

type database struct {
	ctx   context.Context
	admin *pgx.Conn
	pool  *pgxpool.Pool
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (db *database) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	_, err := db.admin.Exec(db.ctx, sql, args...)
	check(t, err)
}

func setup(t *testing.T) *database {
	t.Helper()
	db := setupThrough001(t)
	db.exec(t, string(read(t, "migrations/002_ledger_guards.sql")))
	return db
}

func localConfig(t *testing.T) *pgxpool.Config {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	cfg, err := pgxpool.ParseConfig(url)
	if url == "" || err != nil {
		t.Fatal("requires TEST_DATABASE_URL")
	}
	cc := cfg.ConnConfig
	local := func(host string) bool {
		return host == "127.0.0.1" || host == "::1" || host == "localhost" || filepath.IsAbs(host)
	}
	if cc.Database != "gateway_ledger_test" || !local(cc.Host) {
		t.Fatal("requires a local gateway_ledger_test database")
	}
	for _, f := range cc.Fallbacks {
		if !local(f.Host) {
			t.Fatal("non-local fallback")
		}
	}

	cc.ConnectTimeout = 4 * time.Second
	return cfg
}

func setupThrough001(t *testing.T) *database {
	t.Helper()
	cfg := localConfig(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	conn, err := pgx.ConnectConfig(ctx, cfg.ConnConfig.Copy())
	if err != nil {
		t.Fatal("cannot connect to isolated test database")
	}
	db := &database{ctx: ctx, admin: conn}
	t.Cleanup(func() {
		c, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		check(t, conn.Close(c))
	})
	var version int
	check(t, conn.QueryRow(ctx, "SELECT current_setting('server_version_num')::int").Scan(&version))
	if version/10000 != 16 {
		t.Fatalf("requires PG16, got %d", version)
	}

	// Random names isolate test resources, even across concurrent test runs.
	var suffix [8]byte
	rand.Read(suffix[:])
	schema := "ledger_" + hex.EncodeToString(suffix[:])
	role := schema + "_app"
	db.exec(t, "CREATE ROLE "+role+" NOLOGIN")
	t.Cleanup(func() {
		c, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		_, err := conn.Exec(c, "DROP ROLE "+role)
		check(t, err)
	})
	db.exec(t, "CREATE SCHEMA "+schema)
	t.Cleanup(func() {
		c, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if conn.PgConn().TxStatus() != 'I' {
			_, err := conn.Exec(c, "ROLLBACK")
			check(t, err)
		}
		_, err := conn.Exec(c, "DROP SCHEMA "+schema+" CASCADE")
		check(t, err)
	})
	db.exec(t, "SET search_path TO "+schema)
	db.exec(t, string(read(t, "migrations/001_ledger.sql")))
	db.exec(t, "GRANT USAGE ON SCHEMA "+schema+" TO "+role)
	db.exec(t, strings.ReplaceAll(string(read(t, "migrations/runtime.sql")), `:"ledger_role"`, role))
	configureRuntime(cfg, schema)
	db.pool, err = pgxpool.NewWithConfig(ctx, cfg)
	check(t, err)
	t.Cleanup(db.pool.Close)
	return db
}

func configureRuntime(cfg *pgxpool.Config, schema string) {
	cfg.MaxConns = 16
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		role := pgx.Identifier{schema + "_app"}.Sanitize()
		_, err := c.Exec(ctx, "SET ROLE "+role+"; SET search_path TO "+pgx.Identifier{schema}.Sanitize())
		return err
	}
}

func TestLedgerPermissions(t *testing.T) {
	db := setup(t)
	for _, table := range []string{"budget_postings", "budget_accounts", "outbox"} {
		for _, q := range []string{"INSERT INTO " + table + " DEFAULT VALUES", "DELETE FROM " + table, "TRUNCATE " + table} {
			_, err := db.pool.Exec(db.ctx, q)
			if pe, ok := errors.AsType[*pgconn.PgError](err); !ok || pe.Code != "42501" {
				t.Fatalf("expected insufficient privilege on %s: %v", q, err)
			}
		}
	}
	_, err := db.pool.Exec(db.ctx, "UPDATE budget_postings SET held_delta_nanos=0")
	if pe, ok := errors.AsType[*pgconn.PgError](err); !ok || pe.Code != "42501" {
		t.Fatalf("expected update denied: %v", err)
	}
}
