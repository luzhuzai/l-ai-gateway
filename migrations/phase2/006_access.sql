-- Only new objects. The owner must own the dedicated schema. No inherited DDL.
-- A rollback is another approved revision. An older enable cannot override a
-- later disable. A stale or missing approval never exposes an earlier version.
CREATE VIEW current_features WITH (security_barrier=true) AS
    SELECT DISTINCT ON (f.tenant_id,f.environment,f.feature) f.tenant_id,f.environment,f.feature,f.revision,
        (f.enabled AND a.consumed_at IS NOT NULL AND a.consumed_at<a.expires_at
        AND a.action='feature.enable' AND a.resource=f.environment||'/'||f.feature
        AND a.target_version=f.revision AND a.digest=sha256(convert_to(
            f.tenant_id::text||'/'||f.environment||'/'||f.feature||'/'||f.revision::text||'/on','UTF8'))) AS enabled
    FROM feature_revisions f JOIN approvals a USING(tenant_id,approval_id)
    WHERE f.tenant_id=nullif(current_setting('lai.tenant',true),'')::uuid
    ORDER BY f.tenant_id,f.environment,f.feature,f.revision DESC;
CREATE VIEW v1_request_cost WITH (security_barrier=true) AS
    SELECT r.tenant_id,r.project_id,r.principal_id,r.request_id,r.task_id,r.step_id,r.config_version,
           r.status,a.attempt_id,a.status AS attempt_status,a.price_version,a.billing_status,a.reserved_nanos,
           CASE WHEN a.billing_status='SETTLED' THEN a.charged_nanos END AS charged_nanos
    FROM gateway_requests r LEFT JOIN attempts a USING(request_id);
CREATE VIEW customer_usage WITH (security_barrier=true) AS
    SELECT request_id,model,price_version,currency,state,upper_nanos,settled_nanos
    FROM retail_holds WHERE tenant_id=nullif(current_setting('lai.tenant',true),'')::uuid
      AND project_id=nullif(current_setting('lai.project',true),'')::uuid
      AND principal_id=nullif(current_setting('lai.principal',true),'')::uuid;
CREATE VIEW showcase WITH (security_barrier=true) AS
    SELECT r.slug,r.title,r.summary,r.logo_asset,r.docs_slug,r.model_aliases FROM public_revisions r
    JOIN projects p USING(tenant_id,project_id) JOIN tenants t USING(tenant_id)
    WHERE p.published_revision=r.revision AND p.archived_at IS NULL AND t.disabled_at IS NULL;

-- Only the digest of a high-entropy session token reaches SQL. Evaluate membership
-- and role scope in the same statement as the projection. No client-provided tenant.
CREATE VIEW console_context WITH (security_barrier=true) AS
    SELECT s.user_id,s.active_tenant_id AS tenant_id,s.context_version
    FROM sessions s JOIN users u USING(user_id,security_version)
    JOIN tenant_memberships m ON m.user_id=s.user_id AND m.tenant_id=s.active_tenant_id
    JOIN tenants t ON t.tenant_id=m.tenant_id
    WHERE s.token_digest=decode(current_setting('lai.session',true),'hex')
      AND s.revoked_at IS NULL AND s.expires_at>statement_timestamp()
      AND u.disabled_at IS NULL AND t.disabled_at IS NULL AND m.disabled_at IS NULL
      AND (m.expires_at IS NULL OR m.expires_at>statement_timestamp());
CREATE VIEW console_projects WITH (security_barrier=true) AS
    SELECT c.tenant_id,c.user_id,c.context_version,p.project_id,p.name,p.environment,p.revision
    FROM console_context c JOIN projects p USING(tenant_id)
    WHERE p.archived_at IS NULL AND EXISTS (
        SELECT FROM role_bindings b WHERE b.tenant_id=c.tenant_id AND b.user_id=c.user_id
        AND b.revoked_at IS NULL AND (b.expires_at IS NULL OR b.expires_at>statement_timestamp())
        AND (b.project_id=p.project_id OR (b.project_id IS NULL AND b.role_id IN ('Owner','Admin'))));

-- The shared SQL primitive locks the exact authority row, not the newest key.
-- G25 still intersects model, source and operation policy in this transaction.
CREATE FUNCTION lock_grant(k uuid,f uuid,v bigint) RETURNS timestamptz LANGUAGE plpgsql SECURITY DEFINER AS $$
DECLARE
    t uuid := nullif(current_setting('lai.tenant',true),'')::uuid;
    p uuid := nullif(current_setting('lai.project',true),'')::uuid;
    a uuid := nullif(current_setting('lai.principal',true),'')::uuid;
    deadline timestamptz;
BEGIN
    PERFORM 1 FROM tenants WHERE tenant_id=t AND disabled_at IS NULL FOR UPDATE;
    IF NOT FOUND THEN RETURN NULL; END IF;
    PERFORM 1 FROM projects WHERE tenant_id=t AND project_id=p AND archived_at IS NULL FOR UPDATE;
    IF NOT FOUND THEN RETURN NULL; END IF;
    PERFORM 1 FROM service_accounts WHERE tenant_id=t AND project_id=p AND principal_id=a AND disabled_at IS NULL FOR UPDATE;
    IF NOT FOUND THEN RETURN NULL; END IF;
    PERFORM 1 FROM families WHERE tenant_id=t AND project_id=p AND principal_id=a AND family_id=f AND revoked_at IS NULL FOR UPDATE;
    IF NOT FOUND THEN RETURN NULL; END IF;
    SELECT expires_at INTO deadline FROM credentials WHERE tenant_id=t AND project_id=p AND principal_id=a
        AND key_id=k AND family_id=f AND auth_revision=v AND revoked_at IS NULL AND 'chat.create'=ANY(scopes) FOR UPDATE;
    IF deadline>clock_timestamp() THEN RETURN deadline; END IF;
    RETURN NULL;
END $$;

-- Called by the trusted participant, after the original reserve and authorization locks.
-- Require a newly created first attempt AND posting, not just a recently updated request.
CREATE FUNCTION bind_retail(req uuid,k uuid,f uuid,v bigint) RETURNS void LANGUAGE plpgsql SECURITY DEFINER AS $$
DECLARE r gateway_requests%ROWTYPE;
BEGIN
    SELECT g.* INTO STRICT r FROM gateway_requests g JOIN attempts a USING(request_id)
        JOIN outbox o ON o.event_id=a.ledger_event_id AND o.request_id=g.request_id AND o.attempt_id=a.attempt_id
        WHERE g.request_id=req AND g.status='RUNNING' AND g.api_operation='chat.completions'
          AND a.attempt_no=1 AND a.status='RESERVED' AND a.billing_status='HELD'
          AND g.xmin=pg_current_xact_id()::xid AND a.xmin=g.xmin AND o.xmin=g.xmin
          AND EXISTS(SELECT FROM budget_postings b WHERE b.event_id=o.event_id AND b.xmin=g.xmin)
          AND g.tenant_id=nullif(current_setting('lai.tenant',true),'')::uuid
          AND g.project_id=nullif(current_setting('lai.project',true),'')::uuid
          AND g.principal_id=nullif(current_setting('lai.principal',true),'')::uuid;
    IF lock_grant(k,f,v) IS NULL THEN RAISE insufficient_privilege; END IF;
    INSERT INTO request_origins VALUES(r.tenant_id,r.project_id,r.principal_id,req,'retail');
    INSERT INTO request_admissions(tenant_id,project_id,principal_id,request_id,key_id,family_id,auth_revision)
        VALUES(r.tenant_id,r.project_id,r.principal_id,req,k,f,v);
END $$;

DO $$
DECLARE s name := current_schema(); rel name; fn regprocedure; kind text; role_name name;
BEGIN
    FOREACH rel IN ARRAY ARRAY['request_origins','legacy_manifest','request_admissions','usage_facts',
        'offers','retail_prices','tenant_contract_prices','quotes','public_slugs','public_revisions','feature_revisions','audit_events',
        'outbox_v1','consumer_receipts','route_snapshots','decision_logs','journal_entries','journal_lines',
        'order_lines','merchants','order_merchants','invoice_allocations','settlements','disputes'] LOOP
        EXECUTE format('CREATE TRIGGER append_only BEFORE UPDATE OR DELETE ON %I FOR EACH ROW EXECUTE FUNCTION immutable_record()',rel);
    END LOOP;
    FOR fn IN SELECT oid::regprocedure FROM pg_proc WHERE pronamespace=s::regnamespace AND proname IN
        ('immutable_record','valid_showcase_aliases','guard_revision','guard_ws_ticket','consume_ws_ticket','check_price_range',
         'balanced_entry','new_entry_only','guard_order','check_order_creation','bind_checkout','check_invoice','bind_retail','lock_grant')
    LOOP
        EXECUTE format('ALTER FUNCTION %s SET search_path=pg_catalog,%I,pg_temp',fn,s);
        EXECUTE format('REVOKE ALL ON FUNCTION %s FROM PUBLIC',fn);
    END LOOP;
    FOR rel IN SELECT c.relname FROM pg_class c JOIN pg_attribute a ON a.attrelid=c.oid
        WHERE c.relnamespace=s::regnamespace AND c.relkind='r' AND a.attname='tenant_id'
        AND c.relname NOT IN ('tasks','gateway_requests','budget_accounts')
    LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY',rel);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY',rel);
        EXECUTE format('CREATE POLICY maintenance ON %I TO %I USING (true) WITH CHECK (true)',rel,current_user);
        EXECUTE format('CREATE POLICY tenant_scope ON %I USING (tenant_id=nullif(current_setting(''lai.tenant'',true),'''')::uuid)',rel);
    END LOOP;
    FOREACH kind IN ARRAY ARRAY['console','public','audit','directory','identity','billing','callback','ops','fulfill'] LOOP
        role_name := s||'_p2_'||kind;
        EXECUTE format('CREATE ROLE %I NOLOGIN NOINHERIT NOSUPERUSER NOBYPASSRLS',role_name);
        EXECUTE format('GRANT USAGE ON SCHEMA %I TO %I',s,role_name);
    END LOOP;
    EXECUTE format('GRANT SELECT ON current_features,console_context,console_projects TO %I',s||'_p2_console');
    EXECUTE format('GRANT SELECT ON showcase TO %I',s||'_p2_public');
    EXECUTE format('GRANT SELECT ON v1_request_cost,audit_events TO %I',s||'_p2_audit');
    EXECUTE format('GRANT SELECT ON credentials,families,service_accounts TO %I',s||'_p2_directory');
    EXECUTE format('GRANT SELECT,INSERT ON sessions,challenges,identities,users,tenant_memberships TO %I',s||'_p2_identity');
    EXECUTE format('GRANT UPDATE(revoked_at) ON sessions TO %I',s||'_p2_identity');
    EXECUTE format('GRANT EXECUTE ON FUNCTION lock_grant(uuid,uuid,bigint),bind_retail(uuid,uuid,uuid,bigint) TO %I',s||'_p2_billing');
    EXECUTE format('GRANT SELECT ON current_features,customer_usage,request_admissions TO %I',s||'_p2_billing');
    EXECUTE format('GRANT INSERT(inbox_id,environment,channel,merchant_ref,provider_event_id,raw_digest)
        ON callback_inbox TO %I',s||'_p2_callback');
    EXECUTE format('GRANT SELECT ON current_features,approvals,route_snapshots TO %I',s||'_p2_ops');
    EXECUTE format('GRANT SELECT ON callback_inbox,orders,payment_attempts,captured_payments TO %I',s||'_p2_fulfill');
END $$;
