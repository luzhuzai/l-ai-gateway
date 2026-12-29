package g22_test

import (
	"strings"
	"testing"
)

// Only a relational counterexample for the proposal. No deployment entry point.
// Model the attachment of a usage fact to BOTH its owner and its physical attempt.
const singleColumn = `
    CONSTRAINT fact_owner FOREIGN KEY (request_id) REFERENCES gateway_requests,
    CONSTRAINT fact_attempt FOREIGN KEY (attempt_id) REFERENCES attempts`

const references = `
    CONSTRAINT fact_owner FOREIGN KEY (tenant_id,project_id,principal_id,request_id)
        REFERENCES gateway_requests(tenant_id,project_id,principal_id,request_id),
    CONSTRAINT fact_attempt FOREIGN KEY (request_id,attempt_id)
        REFERENCES attempts(request_id,attempt_id)`

const probe = `
CREATE UNIQUE INDEX IF NOT EXISTS probe_request_scope
    ON gateway_requests(tenant_id,project_id,principal_id,request_id);
CREATE UNIQUE INDEX IF NOT EXISTS probe_request_attempt ON attempts(request_id,attempt_id);
CREATE TABLE IF NOT EXISTS probe_facts (
    tenant_id uuid NOT NULL, project_id uuid NOT NULL, principal_id uuid NOT NULL,
    request_id uuid NOT NULL, attempt_id uuid NOT NULL,
    ` + references + `
);`

const history = `
INSERT INTO budget_accounts(account_id, tenant_id, project_id, limit_nanos)
SELECT gen_random_uuid(),t,CASE WHEN project THEN gen_random_uuid() END,30000000
FROM (VALUES ('00000000-0000-4000-8000-000000000001'::uuid),
             ('00000000-0000-4000-8000-000000000002'::uuid)) tenants(t)
CROSS JOIN (VALUES (true),(false)) projects(project);
INSERT INTO gateway_requests(request_id,tenant_id,project_id,principal_id,api_operation,
    key_hmac,body_hmac,status,config_version,deadline_at)
SELECT gen_random_uuid(), tenant_id,project_id,gen_random_uuid(),
    'chat.completions',decode(repeat('01',32),'hex'),decode(repeat('02',32),'hex'),
    'RUNNING','old',now()+interval '1 hour'
FROM budget_accounts WHERE project_id IS NOT NULL;
INSERT INTO attempts(attempt_id,request_id,attempt_no,provider_ref,model_name,price_version,
    price_book,reserved_nanos,status,billing_status,ledger_event_id)
SELECT gen_random_uuid(),request_id,1,'fixture','text','usd-1','{}',8000000,'RESERVED','HELD',gen_random_uuid()
FROM gateway_requests;`

func TestV62FactOwnership(t *testing.T) {
	f := ledger(t)
	f.exec(t, history)
	f.exec(t, probe)
	const valid = `INSERT INTO probe_facts SELECT tenant_id,project_id,principal_id,request_id,attempt_id
        FROM gateway_requests JOIN attempts USING(request_id)`
	f.exec(t, valid)
	// Negative control: the exact same parents and mutations under separate FKs.
	weak := strings.ReplaceAll(strings.Replace(probe, references, singleColumn, 1), "probe_facts", "probe_weak")
	f.exec(t, weak)
	f.exec(t, strings.Replace(valid, "probe_facts", "probe_weak", 1))
	f.assert(t, "SELECT count(*)=2 FROM probe_facts")
	for _, col := range []string{"tenant_id", "project_id", "principal_id", "attempt_id"} {
		t.Run(col, func(t *testing.T) {
			constraint := "fact_owner"
			if col == "attempt_id" {
				constraint = "fact_attempt"
			}
			// Both parents exist. Swap exactly one dimension, preserving a valid request.
			mutation := "UPDATE probe_facts SET " + col + "=(SELECT " + col +
				" FROM gateway_requests JOIN attempts USING(request_id) ORDER BY tenant_id DESC LIMIT 1)" +
				" WHERE request_id=(SELECT request_id FROM gateway_requests ORDER BY tenant_id LIMIT 1)"
			f.exec(t, "BEGIN")
			result, err := f.db.Exec(f.ctx, strings.Replace(mutation, "probe_facts", "probe_weak", 1))
			check(t, err)
			if result.RowsAffected() != 1 {
				t.Fatal("missing counterexample")
			}
			f.exec(t, "ROLLBACK")
			f.reject(t, "23503", constraint, mutation)
		})
	}
}
