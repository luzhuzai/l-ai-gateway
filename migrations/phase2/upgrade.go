// Package phase2 installs a single additive revision over the original 001 and 002.
// Use a dedicated owner connection and schema, with admissions quiesced.
package phase2

import (
	"context"
	"crypto/sha256"
	"embed"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
)

//go:embed *.sql
var files embed.FS

// PG16 catalog of 001_ledger.sql and 002_ledger_guards.sql before any extension.
// Changing that baseline requires an explicit compatibility review.
const original = "bbecdd20ea94179eaccd5d92281e8a366f866949fccc08e49624d84ffb785071"

// PG16 structure of internal/store/recovery/queues.sql, independent of the worker name.
const recovery = "a8bf50c4e03aa62f8a4ceaadc19bccad2c459be0c06542a7c71a73ebfe3e37b4"

var schemaName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)
var ErrDrift = errors.New("phase2: database definition, roles or migration digest changed")

func script(name string) string {
	b, err := files.ReadFile(name + ".sql")
	if err != nil {
		panic(err)
	} // build-time packaging error
	return string(b)
}

const ownerCheck = `SELECT current_setting('server_version_num')::int/10000=16 AND NOT pg_is_in_recovery()
 AND nspowner=current_user::regrole AND nspname=$1 AND current_schema()=$1
 AND NOT EXISTS(SELECT FROM aclexplode(coalesce(nspacl,acldefault('n',nspowner))) a
    WHERE a.grantee<>nspowner AND a.privilege_type='CREATE')
 AND NOT EXISTS(SELECT FROM pg_class WHERE relnamespace=n.oid
    AND (relowner<>nspowner OR relpersistence<>'p' OR relkind NOT IN ('r','v','i')))
 AND NOT EXISTS(SELECT FROM pg_inherits i JOIN pg_class c ON c.oid IN (i.inhrelid,i.inhparent)
    WHERE c.relnamespace=n.oid)
 AND NOT EXISTS(SELECT FROM pg_rewrite r JOIN pg_class c ON c.oid=r.ev_class
    WHERE c.relnamespace=n.oid AND r.rulename<>'_RETURN')
 AND NOT EXISTS(SELECT FROM pg_proc WHERE pronamespace=n.oid AND proowner<>nspowner)
 AND NOT EXISTS(SELECT FROM pg_trigger t JOIN pg_class c ON t.tgrelid=c.oid
    WHERE c.relnamespace=n.oid AND t.tgenabled<>'O')
 AND NOT EXISTS(SELECT FROM pg_proc p,aclexplode(coalesce(p.proacl,acldefault('f',p.proowner))) a
    WHERE p.pronamespace=n.oid AND p.prosecdef AND a.grantee=0)
 FROM pg_namespace n WHERE nspname=$1`

// Legacy gateway and worker grants vary by installation. Check effective
// privileges of the nine new groups, including PUBLIC and column-only grants,
// without pinning unrelated v1 ACLs in the catalog digest.
const roleCheck = `SELECT count(*)=9 AND bool_and(
 has_schema_privilege(r.oid,current_schema(),'USAGE')
 AND NOT (rolsuper OR rolbypassrls OR rolcreaterole OR rolcreatedb OR rolreplication OR rolcanlogin OR rolinherit)
 AND NOT has_schema_privilege(r.oid,current_schema(),'CREATE,USAGE WITH GRANT OPTION')
 AND NOT EXISTS(SELECT FROM pg_auth_members m WHERE m.member=r.oid)
 AND NOT has_function_privilege(r.oid,'post_attempt()','EXECUTE')
 AND NOT EXISTS (
    SELECT FROM pg_class c WHERE c.relnamespace=current_schema()::regnamespace
      AND c.relname IN ('tasks','budget_accounts','gateway_requests','attempts','outbox','budget_postings',
                        'recovery_events','recovery_reviews')
      AND (has_table_privilege(r.oid,c.oid,'SELECT,INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER')
        OR has_any_column_privilege(r.oid,c.oid,'SELECT,INSERT,UPDATE,REFERENCES'))))
 FROM pg_roles r WHERE rolname IN (SELECT current_schema()||'_p2_'||suffix FROM unnest(
 ARRAY['console','public','audit','directory','identity','billing','callback','ops','fulfill']) suffix)`

// Upgrade always captures the initial snapshot. CaptureDelta additionally
// requires an offline non-commercial cutover barrier and explicit confirmation
// of the origin of all missing rows.
type Options struct{ CaptureDelta bool }

func recoveryWorker(ctx context.Context, tx pgx.Tx) (*string, error) {
	var queues, tables int
	if err := tx.QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE relkind='r')
 FROM pg_class WHERE relnamespace=current_schema()::regnamespace
 AND relname IN ('recovery_events','recovery_reviews')`).Scan(&queues, &tables); err != nil || queues == 0 {
		return nil, err
	}
	if tables != 2 {
		return nil, ErrDrift
	}
	if _, err := tx.Exec(ctx, "LOCK TABLE recovery_events,recovery_reviews IN SHARE ROW EXCLUSIVE MODE"); err != nil {
		return nil, err
	}
	var definition string
	if err := tx.QueryRow(ctx, script("catalog"), true).Scan(&definition); err != nil {
		return nil, err
	}
	if definition != recovery {
		return nil, ErrDrift
	}
	var worker string
	if err := tx.QueryRow(ctx, script("recovery")).Scan(&worker); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrDrift
		}
		return nil, err
	}
	return &worker, nil
}

func Upgrade(ctx context.Context, conn *pgx.Conn, schema string, opts Options) error {
	if conn == nil || !schemaName.MatchString(schema) || schema == "public" || schema == "pg_catalog" {
		return ErrDrift
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer func() {
		c, done := context.WithTimeout(context.Background(), 3*time.Second)
		defer done()
		_ = tx.Rollback(c)
	}()
	if _, err = tx.Exec(ctx, `SET LOCAL lock_timeout='3s'; SET LOCAL statement_timeout='20s';
 SET LOCAL search_path=`+pgx.Identifier{schema}.Sanitize()+`,pg_temp;
 SELECT pg_advisory_xact_lock(220022,1)`); err != nil {
		return err
	}
	var valid, installed bool
	if err = tx.QueryRow(ctx, ownerCheck, schema).Scan(&valid); err != nil {
		return err
	}
	if !valid {
		return ErrDrift
	}
	if _, err = tx.Exec(ctx, `LOCK TABLE tasks,gateway_requests,attempts,outbox,budget_accounts,budget_postings IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		return err
	}
	if err = tx.QueryRow(ctx, `SELECT to_regclass('phase2_migrations') IS NOT NULL`).Scan(&installed); err != nil {
		return err
	}
	worker, err := recoveryWorker(ctx, tx)
	if err != nil {
		return err
	}
	var definition string
	if err = tx.QueryRow(ctx, script("catalog"), false).Scan(&definition); err != nil {
		return err
	}
	digest := sha256.New()
	for _, name := range []string{"003_identity", "004_retail", "005_orders", "006_access", "backfill", "preflight", "catalog", "recovery"} {
		fmt.Fprintf(digest, "%s\x00%s\x00", name, script(name))
	}
	checksum := fmt.Sprintf("%x", digest.Sum(nil))
	if installed {
		if err = tx.QueryRow(ctx, `SELECT count(*)=1 AND bool_and(version=22 AND checksum=$1 AND definition=$2 AND installed_by=current_user AND installed_schema=current_schema() AND source_commit='a9c9b5864088f406a2f89992e2f5cf116c846282')
 FROM phase2_migrations`, checksum, definition).Scan(&valid); err != nil {
			return err
		}
		if !valid {
			return ErrDrift
		}
		// G09 may appear after the initial cutover. Once observed, neither
		// removal of both queues nor replacement of the worker is a no-op.
		var registered *string
		if err = tx.QueryRow(ctx, "SELECT recovery_worker FROM phase2_migrations FOR UPDATE").Scan(&registered); err != nil {
			return err
		}
		if registered != nil && (worker == nil || *registered != *worker) {
			return ErrDrift
		}
		if registered == nil && worker != nil {
			if _, err = tx.Exec(ctx, "UPDATE phase2_migrations SET recovery_worker=$1", *worker); err != nil {
				return err
			}
		}
	} else if definition != original {
		return ErrDrift
	}
	if _, err = tx.Exec(ctx, script("preflight")); err != nil {
		return err
	}
	if !installed {
		for _, name := range []string{"003_identity", "004_retail", "005_orders", "006_access"} {
			if _, err = tx.Exec(ctx, script(name)); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
		}
		if err = tx.QueryRow(ctx, script("catalog"), false).Scan(&definition); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO phase2_migrations(version,checksum,definition,recovery_worker) VALUES(22,$1,$2,$3)`, checksum, definition, worker); err != nil {
			return err
		}
	}
	if err = tx.QueryRow(ctx, roleCheck).Scan(&valid); err != nil {
		return err
	}
	if !valid {
		return ErrDrift
	}
	if _, err = tx.Exec(ctx, `SELECT set_config('lai.capture',$1,true)`, map[bool]string{true: "on", false: "off"}[!installed || opts.CaptureDelta]); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, script("backfill")); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
