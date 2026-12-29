package g22_test

import (
	"crypto/sha256"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/luzhuzai/l-ai-gateway/internal/auth"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	p "github.com/luzhuzai/l-ai-gateway/internal/ports/phase2"
	migrate "github.com/luzhuzai/l-ai-gateway/migrations/phase2"
)

func (f *fixture) upgrade(t *testing.T) {
	t.Helper()
	err := migrate.Upgrade(f.ctx, f.db, f.schema, migrate.Options{})
	if err != nil {
		t.Fatalf("upgrade: %v", err)
	}
}

func TestV61FrozenSources(t *testing.T) {
	f := ledger(t)
	f.exec(t, history)
	f.upgrade(t)
	f.upgrade(t)
	f.assert(t, `SELECT count(*)=2 AND bool_and(o.origin='legacy_internal')
 FROM gateway_requests r JOIN request_origins o USING(tenant_id,project_id,principal_id,request_id)
 WHERE NOT EXISTS(SELECT FROM retail_holds) AND NOT EXISTS(SELECT FROM journal_entries)`)
	f.reject(t, "23514", "immutable_record", "UPDATE request_origins SET origin='retail'")
	f.reject(t, "23514", "immutable_record", "DELETE FROM request_origins")
}

func TestV62PhysicalOwnership(t *testing.T) {
	f := ledger(t)
	f.exec(t, history)
	f.upgrade(t)
	f.upgrade(t)
	f.exec(t, `INSERT INTO usage_facts(tenant_id,project_id,principal_id,request_id,attempt_id,meter,source,revision,units)
 SELECT tenant_id,project_id,principal_id,request_id,attempt_id,'tokens','test',1,3
 FROM gateway_requests JOIN attempts USING(request_id)`)
	f.reject(t, "23503", "usage_scope", `INSERT INTO usage_facts(tenant_id,project_id,principal_id,request_id,attempt_id,meter,source,revision,units)
 SELECT wrong.tenant_id,r.project_id,r.principal_id,r.request_id,a.attempt_id,'tokens','cross',1,3
 FROM gateway_requests r JOIN attempts a USING(request_id) JOIN gateway_requests wrong ON r.tenant_id<>wrong.tenant_id`)
	f.reject(t, "23503", "usage_attempt", `INSERT INTO usage_facts(tenant_id,project_id,principal_id,request_id,attempt_id,meter,source,revision,units)
 SELECT r.tenant_id,r.project_id,r.principal_id,r.request_id,a.attempt_id,'tokens','cross',1,3
 FROM gateway_requests r JOIN attempts a ON a.request_id<>r.request_id`)
}

func TestV61UpgradeFailures(t *testing.T) {
	for _, kind := range []string{"outbox", "initial_drift", "interrupted", "index", "checksum", "conflict", "missing", "unclassified", "privileges"} {
		t.Run(kind, func(t *testing.T) {
			f := ledger(t)
			run := func() error { return migrate.Upgrade(f.ctx, f.db, f.schema, migrate.Options{}) }
			reject := func(code, con string) {
				t.Helper()
				var pg *pgconn.PgError
				if err := run(); !errors.As(err, &pg) || pg.Code != code || pg.ConstraintName != con {
					t.Fatalf("missing upgrade denial %s (%s)", code, con)
				}
			}
			if kind != "unclassified" {
				f.exec(t, history)
			}
			switch kind {
			case "outbox":
				f.exec(t, `INSERT INTO outbox(event_id,request_id,attempt_id,event_kind,dedup_key)
    SELECT gen_random_uuid(),g.request_id,a.attempt_id,'test','cross' FROM gateway_requests g JOIN attempts a ON g.request_id<>a.request_id LIMIT 1`)
				f.reconcile(t)
				reject("23514", "event_scope")
				f.assert(t, "SELECT to_regclass('phase2_migrations') IS NULL")
				return
			case "initial_drift":
				f.exec(t, "ALTER TABLE attempts DISABLE TRIGGER post_attempt")
			case "interrupted":
				// Force failure in the final access script after tables and indexes were created.
				role := f.schema + "_p2_billing"
				f.exec(t, "CREATE ROLE "+role+" NOLOGIN")
				collision := true
				defer func() {
					if collision {
						f.exec(t, "DROP ROLE "+role)
					}
				}()
				reject("42710", "")
				f.assert(t, "SELECT to_regclass('phase2_migrations') IS NULL AND to_regclass('p2_request_scope') IS NULL")
				f.exec(t, "DROP ROLE "+role)
				collision = false
				f.upgrade(t)
				f.upgrade(t)
				f.reconcile(t)
				return
			default:
				f.upgrade(t)
				switch kind {
				case "index":
					f.exec(t, "DROP INDEX once_per_request")
				case "privileges":
					f.exec(t, "GRANT INSERT ON journal_lines TO "+f.schema+"_p2_console")
				case "checksum":
					f.exec(t, "UPDATE phase2_migrations SET checksum='corrupt'")
				case "conflict", "missing":
					f.exec(t, "ALTER TABLE request_origins DISABLE TRIGGER append_only")
					if kind == "missing" {
						f.exec(t, "DELETE FROM request_origins")
					} else {
						f.exec(t, "UPDATE request_origins SET origin='retail'")
					}
					f.exec(t, "ALTER TABLE request_origins ENABLE TRIGGER append_only")
					reject("23514", "legacy_origin_mismatch")
					f.assert(t, "SELECT NOT EXISTS(SELECT FROM retail_holds) AND NOT EXISTS(SELECT FROM journal_entries)")
					return
				case "unclassified":
					f.exec(t, history)
					reject("23514", "capture_required")
					check(t, migrate.Upgrade(f.ctx, f.db, f.schema, migrate.Options{CaptureDelta: true}))
					f.upgrade(t)
					return
				}
			}
			if !errors.Is(run(), migrate.ErrDrift) {
				t.Fatal("schema drift not detected")
			}
		})
	}
}

// Legacy service grants can be provisioned independently. None of the nine
// phase-two roles may use those tables directly, even through PUBLIC.
func TestV61LegacyRoleDrift(t *testing.T) {
	for _, layout := range []string{"runtime", "recovery"} {
		t.Run(layout, func(t *testing.T) {
			f := ledger(t)
			f.exec(t, history)
			if layout == "recovery" {
				installRecovery(t, f)
			} else {
				f.runtime(t)
			}
			f.upgrade(t)
			f.upgrade(t)
			drift := func(t *testing.T) {
				t.Helper()
				if err := migrate.Upgrade(f.ctx, f.db, f.schema, migrate.Options{}); !errors.Is(err, migrate.ErrDrift) {
					t.Fatalf("expected permission drift, got %T", err)
				}
			}
			for _, tc := range []struct{ role, grant string }{
				{"billing", "UPDATE(spent_nanos) ON budget_accounts"},
				{"console", "SELECT ON gateway_requests"},
				{"identity", "INSERT(task_id) ON tasks"},
				{"audit", "TRUNCATE ON budget_postings"},
				{"callback", "REFERENCES(event_id) ON outbox"},
				{"ops", "TRIGGER ON attempts"},
				{"public", "SELECT(payload) ON outbox"},
				{"fulfill", "DELETE ON attempts"},
				{"directory", "EXECUTE ON FUNCTION post_attempt()"},
				{"PUBLIC", "UPDATE(status) ON gateway_requests"},
			} {
				t.Run(tc.role, func(t *testing.T) {
					role := f.schema + "_p2_" + tc.role
					if tc.role == "PUBLIC" {
						role = "PUBLIC"
					}
					f.exec(t, "GRANT "+tc.grant+" TO "+role)
					defer f.exec(t, "REVOKE "+tc.grant+" FROM "+role)
					drift(t)
				})
			}
			t.Run("schema_usage", func(t *testing.T) {
				role := f.schema + "_p2_console"
				f.exec(t, "REVOKE USAGE ON SCHEMA "+f.schema+" FROM "+role)
				defer f.exec(t, "GRANT USAGE ON SCHEMA "+f.schema+" TO "+role)
				drift(t)
				f.assert(t, "SELECT NOT has_schema_privilege($1,current_schema(),'USAGE')", role)
			})
			t.Run("schema_grant_option", func(t *testing.T) {
				role := f.schema + "_p2_ops"
				f.exec(t, "GRANT USAGE ON SCHEMA "+f.schema+" TO "+role+" WITH GRANT OPTION")
				defer f.exec(t, "REVOKE GRANT OPTION FOR USAGE ON SCHEMA "+f.schema+" FROM "+role)
				drift(t)
			})
			f.upgrade(t)
			f.assert(t, `SELECT has_table_privilege($1,'gateway_requests','SELECT')
				AND has_column_privilege($1,'attempts','billing_status','UPDATE')
				AND (SELECT count(*)=4 AND bool_and(held_nanos=8000000 AND spent_nanos=0) FROM budget_accounts)
				AND (SELECT count(*)=2 FROM request_origins WHERE origin='legacy_internal')
				AND NOT EXISTS(SELECT FROM retail_holds)`, f.role)
			f.reconcile(t)
		})
	}
}

func TestV61InitialPublicGrant(t *testing.T) {
	f := ledger(t)
	f.exec(t, "GRANT SELECT(held_nanos) ON budget_accounts TO PUBLIC")
	if err := migrate.Upgrade(f.ctx, f.db, f.schema, migrate.Options{}); !errors.Is(err, migrate.ErrDrift) {
		t.Fatalf("unsafe initial grant, got %T", err)
	}
	f.assert(t, "SELECT to_regclass('phase2_migrations') IS NULL")
	f.exec(t, "REVOKE SELECT(held_nanos) ON budget_accounts FROM PUBLIC")
	f.upgrade(t)
}

func TestV61StaticGrant(t *testing.T) {
	f := ledger(t)
	f.upgrade(t)
	f.exec(t, history+authoritySeed)
	var k auth.Key
	var ref p.GrantRef
	check(t, f.db.QueryRow(f.ctx, "SELECT tenant_id,project_id,principal_id,family_id,gen_random_uuid() FROM families").
		Scan(&k.Principal.Tenant, &k.Principal.Project, &k.Principal.ID, &ref.FamilyID, &ref.KeyID))
	ref.AuthRevision = 17
	k.Prefix = "legacy"
	k.Digest = sha256.Sum256([]byte("synthetic verifier"))
	k.ExpiresAt = time.Now().Add(time.Hour).Truncate(time.Microsecond)
	k.MaxCompletionTokens = 512
	k.Models = []string{"fixture"}
	k.RequireTask = true
	k.ReadRequests = true
	k.ManageTasks = true
	importGrant := func() error {
		return pgx.BeginFunc(f.ctx, f.db, func(tx pgx.Tx) error { return migrate.ImportStatic(f.ctx, tx, k, ref) })
	}
	check(t, importGrant())
	check(t, importGrant())
	f.assert(t, `SELECT count(*)=1 AND bool_and(verifier=$1 AND verifier_version=1 AND require_task AND read_requests
 AND manage_tasks AND max_output_tokens=512 AND models='{fixture}' AND expires_at=$2 AND auth_revision=17)
 FROM credentials WHERE public_prefix='legacy'`, k.Digest[:], k.ExpiresAt)
	k.RequireTask = false
	if !errors.Is(importGrant(), migrate.ErrDrift) {
		t.Fatal("expanded static authority")
	}
	k.RequireTask = true
	f.exec(t, "UPDATE credentials SET revoked_at=now(),auth_revision=18 WHERE key_id=$1", ref.KeyID)
	if !errors.Is(importGrant(), migrate.ErrDrift) {
		t.Fatal("revoked key revived")
	}
	f.reject(t, "23514", "", "UPDATE credentials SET revoked_at=NULL,auth_revision=19 WHERE key_id=$1", ref.KeyID)
}

func TestV61RetailBoundary(t *testing.T) {
	f := ledger(t)
	f.upgrade(t)
	// Force an abort after the actual USD trigger and trusted binding function.
	f.exec(t, "BEGIN")
	f.exec(t, history+authoritySeed)
	var req string
	var s p.Scope
	var g p.GrantRef
	check(t, f.db.QueryRow(f.ctx, `SELECT c.tenant_id,c.project_id,c.principal_id,key_id,family_id,auth_revision,request_id
 FROM credentials c JOIN gateway_requests USING(tenant_id,project_id,principal_id) WHERE public_prefix='first'`).
		Scan(&s.TenantID, &s.ProjectID, &s.PrincipalID, &g.KeyID, &g.FamilyID, &g.AuthRevision, &req))
	s.AuthRevision = g.AuthRevision
	f.exec(t, "SET LOCAL ROLE "+f.schema+"_p2_billing")
	f.exec(t, "SELECT bind_retail($1,$2,$3,$4)", req, g.KeyID, g.FamilyID, g.AuthRevision)
	deadline, err := p.LockAdmission(f.ctx, f.db, rowDirectory{}, s, g, domain.RequestID(req))
	check(t, err)
	if deadline.ExpiresAt.IsZero() {
		t.Fatal("missing grant deadline")
	}
	f.exec(t, "RESET ROLE")
	f.assert(t, `SELECT (SELECT count(*) FROM request_admissions)=1 AND (SELECT count(*) FROM budget_postings)=4`)
	f.reject(t, "23505", "request_origins_pkey", bindFirst)
	f.exec(t, "ROLLBACK")
	f.assert(t, `SELECT NOT EXISTS(SELECT FROM request_origins) AND NOT EXISTS(SELECT FROM attempts)
 AND NOT EXISTS(SELECT FROM budget_postings) AND NOT EXISTS(SELECT FROM request_admissions)`)
	f.exec(t, history+authoritySeed)
	check(t, migrate.Upgrade(f.ctx, f.db, f.schema, migrate.Options{CaptureDelta: true}))
	f.reject(t, "P0002", "", bindFirst)
	f.assert(t, "SELECT count(*)=2 AND bool_and(origin='legacy_internal') FROM request_origins")
	f.reconcile(t)
}

func TestV62LedgerRoles(t *testing.T) {
	f := ledger(t)
	f.upgrade(t)
	f.exec(t, history+authoritySeed)
	f.exec(t, `INSERT INTO retail_accounts SELECT tenant_id,tenant_id,'CNY','customer' FROM tenants;
 INSERT INTO retail_accounts SELECT tenant_id,project_id,'CNY','clearing' FROM projects;`)
	const entry = `INSERT INTO journal_entries VALUES('00000000-0000-4000-8000-000000000001',
 '00000000-0000-4000-8000-000000000003','grant',gen_random_uuid(),NULL,1,'CNY')`
	const lines = `INSERT INTO journal_lines SELECT tenant_id,entry_id,1,tenant_id,'CNY',-10 FROM journal_entries`
	f.exec(t, "BEGIN;"+entry+";"+lines)
	f.reject(t, "23514", "balanced_entry", "COMMIT")
	f.exec(t, "BEGIN;"+entry+";"+lines+`;INSERT INTO journal_lines SELECT j.tenant_id,j.entry_id,2,p.project_id,'CNY',10
 FROM journal_entries j JOIN projects p USING(tenant_id);COMMIT`)
	f.reject(t, "23514", "closed_entry", `INSERT INTO journal_lines SELECT tenant_id,entry_id,3,tenant_id,'CNY',10 FROM journal_entries`)
	f.reject(t, "23514", "immutable_record", "DELETE FROM journal_lines")
	f.exec(t, `INSERT INTO entitlement_lots(tenant_id,lot_id,source_kind,source_id,benefit_line,grant_nanos,held_nanos)
 SELECT tenant_id,gen_random_uuid(),'gift',gen_random_uuid(),1,10,7 FROM tenants`)
	f.reject(t, "23514", "entitlement_lots_check2", "UPDATE entitlement_lots SET refund_held_nanos=4")
	for _, role := range []string{"console", "public", "audit", "directory", "identity", "billing", "callback", "ops", "fulfill"} {
		f.exec(t, "SET ROLE "+f.schema+"_p2_"+role)
		f.assert(t, `SELECT NOT has_schema_privilege(current_schema(),'CREATE') AND NOT has_table_privilege('journal_lines','INSERT')
 AND NOT has_table_privilege('budget_accounts','UPDATE') AND NOT has_table_privilege('request_origins','INSERT')
 AND NOT has_table_privilege('request_admissions','TRUNCATE') AND NOT has_table_privilege('outbox_v1','UPDATE')`)
		if role == "directory" {
			f.assert(t, "SELECT NOT EXISTS(SELECT FROM credentials)")
			f.exec(t, "BEGIN;SET LOCAL lai.tenant='"+tenant+"'")
			f.assert(t, "SELECT count(*)=2 FROM credentials")
			f.exec(t, "COMMIT")
			f.assert(t, "SELECT NOT EXISTS(SELECT FROM credentials)")
		}
		f.exec(t, "RESET ROLE")
	}
}

func TestV61PriceAndHold(t *testing.T) {
	f, _, _, _ := claimFixture(t)
	f.exec(t, `INSERT INTO approvals SELECT gen_random_uuid(),tenant_id,gen_random_uuid(),gen_random_uuid(),
 'price.publish','text',1,sha256('fixture'),now()+interval '1 hour',now() FROM tenants;
 INSERT INTO price_heads VALUES('c1','text',NULL,1);`)
	const price = `INSERT INTO retail_prices SELECT 'c1','text',$1,'tokens-v1',20000000000,60000000000,'CNY',
 'ceil','local','t1','d1',now()-interval '1 hour',now()+interval '1 hour',approval_id
 FROM approvals WHERE tenant_id=$2`
	f.exec(t, price, "p1", tenant)
	f.reject(t, "23P01", "", price, "p2", project)
	const hold = `INSERT INTO retail_holds(tenant_id,project_id,principal_id,request_id,contract_version,model,price_version,upper_nanos,state)
 SELECT tenant_id,project_id,principal_id,request_id,'c1','text','p1',50000000,'HELD' FROM request_admissions`
	f.exec(t, hold)
	f.reject(t, "23505", "retail_holds_pkey", hold)
	f.upgrade(t)
	f.assert(t, `SELECT count(*)=1 AND bool_and(currency='CNY' AND upper_nanos=50000000 AND settled_nanos IS NULL)
 AND (SELECT count(*) FROM legacy_manifest)=1 AND (SELECT count(*) FROM journal_entries)=0 FROM retail_holds`)
	f.assert(t, `SELECT count(*)=2 AND bool_and(reserved_nanos=8000000 AND charged_nanos IS NULL) FROM v1_request_cost`)
	f.reconcile(t)
}
