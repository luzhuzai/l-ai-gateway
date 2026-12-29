package g22_test

import "testing"

const eventInsert = `INSERT INTO outbox_v1(event_id,schema_version,revision,trace_id,event_type,aggregate_type,
 aggregate_id,tenant_id,project_id,principal_id,request_id,attempt_id,payload)
 SELECT gen_random_uuid(),1,1,gen_random_uuid(),`

func TestV62EventScope(t *testing.T) {
	f := ledger(t)
	f.exec(t, history)
	f.upgrade(t)
	f.exec(t, authoritySeed+`
 INSERT INTO offers VALUES('demo','v1',1,'CNY');
 INSERT INTO orders SELECT tenant_id,gen_random_uuid(),'demo','v1',1,'CNY','OPEN','PENDING' FROM tenants;`)
	// Both sides have complete, valid scope. Change only the aggregate, then
	// publish the correct rows at the same revision and check real duplicates.
	const parents = ` FROM (SELECT * FROM gateway_requests JOIN attempts USING(request_id)
 JOIN orders USING(tenant_id)) r JOIN (SELECT * FROM gateway_requests JOIN attempts USING(request_id)
 JOIN orders USING(tenant_id)) p ON (p.tenant_id=r.tenant_id)=$2`
	for _, tc := range []struct{ kind, fields, code, constraint string }{
		{"project", `'showcase.changed',$1,p.project_id,r.tenant_id,r.project_id,NULL,NULL,NULL,
		 jsonb_build_object('visible',false)`, "23514", "event_scope_id"},
		{"request", `'request.registered',$1,p.request_id,r.tenant_id,r.project_id,r.principal_id,r.request_id,NULL,
		 jsonb_build_object('price_version','usd-1')`, "23514", "event_scope_id"},
		{"attempt", `'usage.recorded',$1,p.attempt_id,r.tenant_id,r.project_id,r.principal_id,r.request_id,r.attempt_id,
		 jsonb_build_object('meter','text','source','fixture','units',1)`, "23514", "event_scope_id"},
		{"order", `'order.changed',$1,p.order_id,r.tenant_id,NULL,NULL,NULL,NULL,
		 jsonb_build_object('payment_status','OPEN')`, "23503", "event_order"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			stmt := eventInsert + tc.fields + parents
			f.reject(t, tc.code, tc.constraint, stmt, tc.kind, false)
			f.reject(t, "23514", "event_kind", stmt, "user", true)
			tag, err := f.db.Exec(f.ctx, stmt, tc.kind, true)
			check(t, err)
			if tag.RowsAffected() != 2 {
				t.Fatal("expected both tenants to publish")
			}
			f.reject(t, "23505", "event_revision", stmt, tc.kind, true)
		})
	}
	f.assert(t, `SELECT count(*)=8 AND count(DISTINCT tenant_id)=2 FROM outbox_v1`)
	f.assert(t, `SELECT NOT EXISTS(SELECT FROM retail_holds) AND NOT EXISTS(SELECT FROM journal_entries)
 AND NOT EXISTS(SELECT FROM payment_attempts) AND NOT EXISTS(SELECT FROM captured_payments)`)
	f.upgrade(t)
	f.reconcile(t)
}

func TestV62EventRevision(t *testing.T) {
	f := ledger(t)
	f.upgrade(t)
	f.exec(t, `INSERT INTO tenants VALUES($1,'one')`, tenant)
	f.exec(t, `INSERT INTO projects(tenant_id,project_id,name,slug,environment)
 VALUES($1,$2,'first','a','sandbox'),($1,$3,'second','b','sandbox')`, tenant, project, other)
	const stmt = eventInsert + `'showcase.changed','project',$1,$2,$3,NULL,NULL,NULL,jsonb_build_object('visible',true)`
	f.reject(t, "23514", "event_scope_id", stmt, other, tenant, project)
	f.exec(t, stmt, other, tenant, other)
	f.reject(t, "23505", "event_revision", stmt, other, tenant, other)
	f.assert(t, "SELECT count(*)=1 AND bool_and(project_id=aggregate_id) FROM outbox_v1")
}

func TestV62EventReferences(t *testing.T) {
	f, _, _, _ := claimFixture(t)
	f.exec(t, `
 INSERT INTO users SELECT principal_id,'member' FROM gateway_requests;
 INSERT INTO tenant_memberships SELECT tenant_id,principal_id FROM gateway_requests;
 INSERT INTO merchants VALUES('sandbox','card','test','test');
 INSERT INTO callback_inbox(inbox_id,environment,channel,merchant_ref,raw_digest)
 VALUES(gen_random_uuid(),'sandbox','card','test',sha256('fixture'));
 INSERT INTO approvals SELECT gen_random_uuid(),tenant_id,gen_random_uuid(),gen_random_uuid(),
 'price.publish','text',1,sha256('fixture'),now()+interval '1 hour',now() FROM request_admissions;
 INSERT INTO price_heads VALUES('c1','text',NULL,1);
 INSERT INTO retail_prices SELECT 'c1','text','p1','tokens-v1',1,1,'CNY','ceil','local','t1','d1',
 now(),now()+interval '1 hour',approval_id FROM approvals;
 INSERT INTO tenant_contract_prices(tenant_id,contract_id,contract_version,model,price_version)
 SELECT tenant_id,gen_random_uuid(),'c1','text','p1' FROM request_admissions;
 INSERT INTO retail_holds(tenant_id,project_id,principal_id,request_id,contract_version,model,price_version,upper_nanos,state)
 SELECT tenant_id,project_id,principal_id,request_id,'c1','text','p1',50000000,'HELD' FROM request_admissions;`)
	for _, tc := range []struct{ kind, fields, constraint string }{
		{"user", `'identity.registered',$1,CASE WHEN $2 THEN user_id ELSE gen_random_uuid() END,
		 NULL,NULL,NULL,NULL,NULL,jsonb_build_object('security_version',1) FROM users`, "event_user"},
		{"inbox", `'callback.received',$1,CASE WHEN $2 THEN inbox_id ELSE gen_random_uuid() END,
		 NULL,NULL,NULL,NULL,NULL,jsonb_build_object('channel','card') FROM callback_inbox`, "event_inbox"},
		{"membership", `'membership.changed',$1,m.user_id,t.tenant_id,NULL,NULL,NULL,NULL,
		 jsonb_build_object('active',true,'user_id',m.user_id)
		 FROM tenant_memberships m JOIN tenants t ON (t.tenant_id=m.tenant_id)=$2`, "event_member"},
		{"credential", `'credential.revoked',$1,k.key_id,s.tenant_id,s.project_id,s.principal_id,NULL,NULL,
		 jsonb_build_object('key_id',k.key_id,'family_id',k.family_id,'auth_revision',7)
		 FROM credentials k JOIN service_accounts s ON (s.tenant_id=k.tenant_id)=$2`, "event_credential"},
		{"hold", `'retail.changed',$1,r.request_id,r.tenant_id,r.project_id,r.principal_id,r.request_id,NULL,
		 jsonb_build_object('currency','CNY','status','HELD') FROM gateway_requests r
		 WHERE (EXISTS(SELECT FROM retail_holds h WHERE h.request_id=r.request_id))=$2`, "event_hold"},
		{"contract", `'price.published',$1,c.contract_id,t.tenant_id,NULL,NULL,NULL,NULL,
		 jsonb_build_object('contract_version','c1','price_version','p1')
		 FROM tenant_contract_prices c JOIN tenants t ON (t.tenant_id=c.tenant_id)=$2`, "event_contract"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			stmt := eventInsert + tc.fields
			f.reject(t, "23503", tc.constraint, stmt, tc.kind, false)
			f.reject(t, "23514", "event_kind", stmt, "order", true)
			f.exec(t, stmt, tc.kind, true)
		})
	}
	f.assert(t, "SELECT count(*)=9 AND count(DISTINCT event_type)=6 FROM outbox_v1")
	f.reject(t, "23514", "event_member_id", eventInsert+`'membership.changed','membership',user_id,tenant_id,
 NULL,NULL,NULL,NULL,jsonb_build_object('active',true,'user_id',gen_random_uuid()) FROM tenant_memberships`)
	f.reject(t, "23514", "event_credential_id", eventInsert+`'credential.revoked','credential',key_id,tenant_id,
 project_id,principal_id,NULL,NULL,jsonb_build_object('key_id',key_id,'auth_revision',7) FROM credentials`)
	f.reject(t, "23514", "event_contract_version", eventInsert+`'price.published','contract',contract_id,tenant_id,
 NULL,NULL,NULL,NULL,jsonb_build_object('price_version','p1') FROM tenant_contract_prices`)
	const next = `INSERT INTO outbox_v1(event_id,schema_version,revision,trace_id,event_type,aggregate_type,
 aggregate_id,tenant_id,project_id,principal_id,request_id,attempt_id,payload)
 SELECT gen_random_uuid(),1,2,gen_random_uuid(),event_type,aggregate_type,aggregate_id,tenant_id,
 project_id,principal_id,request_id,attempt_id,`
	f.reject(t, "23503", "event_contract", next+`payload || jsonb_build_object('price_version','p2')
 FROM outbox_v1 WHERE aggregate_type='contract'`)
	f.reject(t, "23503", "event_credential", next+`payload || jsonb_build_object('family_id',gen_random_uuid())
 FROM outbox_v1 WHERE aggregate_type='credential'`)
	f.reject(t, "23514", "event_credential_id", next+`payload || jsonb_build_object('key_id',gen_random_uuid())
 FROM outbox_v1 WHERE aggregate_type='credential'`)
	f.assert(t, `SELECT count(*)=9 AND bool_and(NOT has_any_column_privilege(oid,'outbox_v1','INSERT,UPDATE')
 AND NOT has_table_privilege(oid,'outbox_v1','INSERT,UPDATE,DELETE,TRUNCATE')
 AND NOT has_table_privilege(oid,'tenant_contract_prices','INSERT,UPDATE,DELETE,TRUNCATE'))
 FROM pg_roles WHERE starts_with(rolname,current_schema()||'_p2_')`)
	f.upgrade(t)
	f.reconcile(t)
}
