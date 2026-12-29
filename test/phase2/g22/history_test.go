package g22_test

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
	"github.com/luzhuzai/l-ai-gateway/internal/store"
)

// The proposal requires a positive retail binding. Even a valid legacy request
// cannot be used as the parent of a hold. This probe models only that invariant.
const originDDL = `
CREATE TABLE IF NOT EXISTS probe_origin (
    tenant_id uuid NOT NULL, project_id uuid NOT NULL, principal_id uuid NOT NULL,
    request_id uuid PRIMARY KEY,
    FOREIGN KEY (tenant_id,project_id,principal_id,request_id)
        REFERENCES gateway_requests(tenant_id,project_id,principal_id,request_id),
    origin text NOT NULL CHECK (origin IN ('legacy_internal','retail')),
    UNIQUE(tenant_id,project_id,principal_id,request_id,origin)
);
CREATE TABLE IF NOT EXISTS probe_holds (
    tenant_id uuid NOT NULL, project_id uuid NOT NULL, principal_id uuid NOT NULL,
    request_id uuid PRIMARY KEY,
    origin text NOT NULL CHECK (origin='retail'),
    CONSTRAINT retail_only FOREIGN KEY (tenant_id,project_id,principal_id,request_id,origin)
        REFERENCES probe_origin(tenant_id,project_id,principal_id,request_id,origin)
);
`

// Each fixture captures a fixed source set at the cutover barrier, not on
// every run. A later commercial request is not part of this backfill.
const originProbe = originDDL + `
CREATE TABLE IF NOT EXISTS probe_legacy AS
    SELECT tenant_id,project_id,principal_id,request_id FROM gateway_requests;
CREATE OR REPLACE FUNCTION probe_deny_origin_change() RETURNS trigger
LANGUAGE plpgsql AS $guard$
BEGIN
    RAISE EXCEPTION 'immutable origin' USING ERRCODE='23514',CONSTRAINT='origin_immutable';
END $guard$;
CREATE OR REPLACE TRIGGER probe_immutable BEFORE UPDATE OR DELETE ON probe_origin
    FOR EACH ROW EXECUTE FUNCTION probe_deny_origin_change();
DO $backfill$
BEGIN
    INSERT INTO probe_origin SELECT tenant_id,project_id,principal_id,request_id,'legacy_internal'
        FROM probe_legacy ON CONFLICT (request_id) DO NOTHING;
    IF EXISTS (
        SELECT 1 FROM probe_legacy l LEFT JOIN probe_origin o
            USING(tenant_id,project_id,principal_id,request_id)
        WHERE o.origin IS DISTINCT FROM 'legacy_internal'
    ) THEN
        RAISE EXCEPTION 'legacy origin mismatch' USING ERRCODE='23514',CONSTRAINT='legacy_origin_mismatch';
    END IF;
END $backfill$;`

func (f *fixture) reconcile(t *testing.T) {
	t.Helper()
	results, err := f.db.PgConn().Exec(f.ctx, file(t, "contracts/reconcile.sql")).ReadAll()
	check(t, err)
	if len(results) != 6 || results[0].CommandTag.String() != "BEGIN" || results[5].CommandTag.String() != "COMMIT" {
		t.Fatal("missing reconciliation snapshot")
	}
	for i, r := range results[1:5] {
		if !r.CommandTag.Select() || len(r.Rows) != 0 {
			t.Fatalf("reconciliation group %d", i+1)
		}
	}
}

func TestV61LegacyHistory(t *testing.T) {
	f := ledger(t)
	f.exec(t, history)
	f.exec(t, `
        UPDATE attempts SET status='SENDING';
        UPDATE attempts SET status='UNKNOWN',billing_status='PENDING',ledger_event_id=gen_random_uuid()
          WHERE request_id=(SELECT request_id FROM gateway_requests ORDER BY tenant_id LIMIT 1);
        UPDATE attempts SET status='SUCCEEDED',billing_status='SETTLED',charged_nanos=5400000,
          ledger_event_id=gen_random_uuid() WHERE status='SENDING';
        UPDATE gateway_requests r SET status=a.status FROM attempts a WHERE a.request_id=r.request_id;`)
	f.reconcile(t)
	// Compare entire original rows (including IDs, HMACs, price books and postings), not just totals.
	const snapshot = `SELECT jsonb_agg(row_data ORDER BY row_data) FROM (
        SELECT to_jsonb(r) row_data FROM gateway_requests r
        UNION ALL SELECT to_jsonb(a) FROM attempts a
        UNION ALL SELECT to_jsonb(b) FROM budget_accounts b
        UNION ALL SELECT to_jsonb(o) FROM outbox o
        UNION ALL SELECT to_jsonb(p) FROM budget_postings p
    ) records`
	f.exec(t, "CREATE TEMP TABLE baseline AS "+snapshot)
	for i := 0; i < 2; i++ {
		f.upgrade(t)
		f.assert(t, "SELECT ("+snapshot+")=(SELECT * FROM baseline)")
		f.assert(t, `SELECT count(*)=2 AND bool_and(origin='legacy_internal') FROM request_origins`)
		// A single failing multi-row INSERT would only prove one denial.
		for offset := 0; offset < 2; offset++ {
			f.reject(t, "23503", "retail_only", `INSERT INTO retail_holds(tenant_id,project_id,principal_id,request_id,contract_version,model,price_version,upper_nanos,state)
                SELECT tenant_id,project_id,principal_id,request_id,'contract','text','v1',1,'HELD'
                FROM request_origins ORDER BY tenant_id LIMIT 1 OFFSET $1`, offset)
		}
		f.assert(t, "SELECT NOT EXISTS (SELECT FROM retail_holds) AND NOT EXISTS(SELECT FROM journal_entries)")
		f.assert(t, `SELECT count(*) FILTER (WHERE held_nanos=8000000 AND spent_nanos=0)=2
            AND count(*) FILTER (WHERE held_nanos=0 AND spent_nanos=5400000)=2 FROM budget_accounts`)
	}
	// Old reader, under the original runtime grants, with the additive objects still present.
	old := store.New(f.runtime(t), identity.NewID)
	for _, state := range []string{"PENDING", "SETTLED"} {
		var tenant, project, principal, request, attempt string
		check(t, f.db.QueryRow(f.ctx, `SELECT tenant_id,project_id,principal_id,request_id,attempt_id
            FROM gateway_requests JOIN attempts USING(request_id) WHERE billing_status=$1`, state).
			Scan(&tenant, &project, &principal, &request, &attempt))
		p := domain.Principal{Tenant: domain.TenantID(tenant), Project: domain.ProjectID(project), ID: domain.PrincipalID(principal)}
		got, err := old.GetRequest(f.ctx, p, domain.RequestID(request))
		check(t, err)
		if string(got.ID) != request || len(got.Attempts) != 1 || string(got.Attempts[0].ID) != attempt ||
			got.Attempts[0].ReservedNanos != 8000000 {
			t.Fatal("v1 request or attempt changed")
		}
		b := got.Attempts[0].Billing
		if string(b.Status) != state || (state == "PENDING" && b.ChargedNanos != nil) ||
			(state == "SETTLED" && (b.ChargedNanos == nil || *b.ChargedNanos != 5400000)) {
			t.Fatal("v1 cost changed")
		}
	}
	f.reconcile(t)
}

// Exercise the proposed transaction boundary with the actual USD trigger.
// Deliberately fail after the trigger and the first customer-side insert.
func TestV61RollbackBoundary(t *testing.T) {
	f := ledger(t)
	f.exec(t, history)
	f.exec(t, probe+originProbe)
	const attempt = `
        INSERT INTO gateway_requests(request_id,tenant_id,project_id,principal_id,api_operation,
            key_hmac,body_hmac,status,config_version,deadline_at)
        SELECT gen_random_uuid(),tenant_id,project_id,principal_id,api_operation,
            decode(repeat('03',32),'hex'),body_hmac,'RUNNING','new',deadline_at
        FROM gateway_requests ORDER BY tenant_id LIMIT 1;
        INSERT INTO attempts(attempt_id,request_id,attempt_no,provider_ref,model_name,price_version,
            price_book,reserved_nanos,status,billing_status,ledger_event_id)
        SELECT gen_random_uuid(),request_id,1,'fixture','text','usd-1','{}',8000000,'RESERVED','HELD',gen_random_uuid()
        FROM gateway_requests WHERE config_version='new';
        INSERT INTO probe_origin SELECT tenant_id,project_id,principal_id,request_id,'retail'
            FROM gateway_requests WHERE config_version='new';`
	const hold = `INSERT INTO probe_holds SELECT * FROM probe_origin WHERE origin='retail'`
	f.exec(t, "BEGIN")
	f.exec(t, attempt+hold)
	f.exec(t, originProbe)
	f.assert(t, "SELECT count(*)=2 FROM probe_legacy")
	f.assert(t, `SELECT (SELECT count(*) FROM budget_accounts WHERE held_nanos=16000000)=2
        AND (SELECT count(*) FROM probe_holds)=1`)
	f.reject(t, "23505", "probe_holds_pkey", hold)
	f.exec(t, "ROLLBACK")
	f.assert(t, `SELECT (SELECT count(*) FROM gateway_requests)=2 AND (SELECT count(*) FROM attempts)=2
        AND (SELECT count(*) FROM budget_accounts WHERE held_nanos=8000000 AND spent_nanos=0)=4
        AND (SELECT count(*) FROM outbox)=2 AND (SELECT count(*) FROM budget_postings)=4
        AND (SELECT count(*) FROM probe_origin)=2 AND NOT EXISTS(SELECT FROM probe_holds)`)
	f.reconcile(t)
}

func TestV61OriginGuard(t *testing.T) {
	f := ledger(t)
	f.exec(t, history+probe+originDDL)
	// An incorrect existing classification in the frozen input must stop the whole batch.
	f.exec(t, `INSERT INTO probe_origin
        SELECT tenant_id,project_id,principal_id,request_id,'retail' FROM gateway_requests ORDER BY tenant_id LIMIT 1`)
	f.reject(t, "23514", "legacy_origin_mismatch", originProbe)
	f.assert(t, `SELECT count(*)=1 AND bool_and(origin='retail')
        AND NOT EXISTS(SELECT FROM probe_holds) FROM probe_origin`)
}

func TestV61OriginImmutable(t *testing.T) {
	f := ledger(t)
	f.exec(t, history+probe+originProbe)
	for _, stmt := range []string{"UPDATE probe_origin SET origin='retail'", "DELETE FROM probe_origin"} {
		f.reject(t, "23514", "origin_immutable", stmt)
	}
	pool := f.runtime(t)
	for _, stmt := range []string{"UPDATE probe_origin SET origin='retail'", "DELETE FROM probe_origin",
		"INSERT INTO probe_origin DEFAULT VALUES", "INSERT INTO probe_holds DEFAULT VALUES"} {
		_, err := pool.Exec(f.ctx, stmt)
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != "42501" {
			t.Fatal("runtime role must not write origin or hold tables")
		}
	}
	f.exec(t, originProbe)
	f.assert(t, `SELECT count(*)=2 AND bool_and(origin='legacy_internal')
        AND NOT EXISTS(SELECT FROM probe_holds) FROM probe_origin`)
}
