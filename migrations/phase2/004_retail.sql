CREATE TABLE offers (
    sku text, offer_version text, amount_minor bigint NOT NULL CHECK(amount_minor>0),
    currency text NOT NULL CHECK(currency='CNY'), PRIMARY KEY(sku,offer_version),
    UNIQUE(sku,offer_version,amount_minor,currency)
);
CREATE TABLE price_heads (
    contract_version text, model text, active_version text, revision bigint NOT NULL CHECK(revision>0),
    PRIMARY KEY(contract_version,model)
);
CREATE TABLE retail_prices (
    contract_version text, model text, price_version text, meter_version text NOT NULL,
    input_per_million bigint NOT NULL CHECK(input_per_million>=0),
    output_per_million bigint NOT NULL CHECK(output_per_million>=0),
    currency text NOT NULL CHECK(currency='CNY'), rounding_mode text NOT NULL, region text NOT NULL,
    tax_version text NOT NULL, discount_version text NOT NULL, valid_from timestamptz NOT NULL,
    valid_to timestamptz NOT NULL CHECK(valid_to>valid_from), approval_id uuid UNIQUE NOT NULL REFERENCES approvals,
    PRIMARY KEY(contract_version,model,price_version), FOREIGN KEY(contract_version,model) REFERENCES price_heads
);
ALTER TABLE price_heads ADD FOREIGN KEY(contract_version,model,active_version) REFERENCES retail_prices;
-- The price catalog is shared. A tenant publication must reference the exact
-- contract and price versions assigned to that tenant.
CREATE TABLE tenant_contract_prices (
    tenant_id uuid REFERENCES tenants, contract_id uuid, contract_version text, model text NOT NULL, price_version text,
    PRIMARY KEY(tenant_id,contract_id,contract_version,price_version),
    FOREIGN KEY(contract_version,model,price_version) REFERENCES retail_prices
);
ALTER TABLE outbox_v1
    ADD COLUMN contract_ref uuid GENERATED ALWAYS AS (CASE WHEN aggregate_type='contract' THEN aggregate_id END) STORED,
    ADD COLUMN contract_version_ref text GENERATED ALWAYS AS (CASE WHEN aggregate_type='contract' THEN payload->>'contract_version' END) STORED,
    ADD COLUMN price_version_ref text GENERATED ALWAYS AS (CASE WHEN aggregate_type='contract' THEN payload->>'price_version' END) STORED,
    ADD CONSTRAINT event_contract_version CHECK(aggregate_type<>'contract' OR
        (contract_version_ref IS NOT NULL AND price_version_ref IS NOT NULL)),
    ADD CONSTRAINT event_contract FOREIGN KEY(tenant_id,contract_ref,contract_version_ref,price_version_ref)
        REFERENCES tenant_contract_prices;
CREATE FUNCTION check_price_range() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    -- A row lock alone leaves a REPEATABLE READ snapshot blind to the prior
    -- writer's new interval. Write a tuple version without activating a price
    -- or advancing the published revision. A stale writer must restart (40001).
    UPDATE price_heads SET revision=revision
        WHERE contract_version=NEW.contract_version AND model=NEW.model;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'missing price head' USING ERRCODE='23503',CONSTRAINT='price_head_required';
    END IF;
    IF EXISTS(SELECT FROM retail_prices WHERE contract_version=NEW.contract_version AND model=NEW.model
              AND valid_from<NEW.valid_to AND valid_to>NEW.valid_from) THEN
        RAISE EXCEPTION 'overlapping prices' USING ERRCODE='23P01';
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER price_range BEFORE INSERT ON retail_prices FOR EACH ROW EXECUTE FUNCTION check_price_range();
CREATE TABLE quotes (
    tenant_id uuid, project_id uuid, principal_id uuid, quote_id uuid, contract_version text NOT NULL,
    model text NOT NULL, price_version text NOT NULL, estimated_max_nanos bigint NOT NULL CHECK(estimated_max_nanos>=0),
    prompt_tokens bigint NOT NULL CHECK(prompt_tokens>=0), max_completion_tokens bigint NOT NULL CHECK(max_completion_tokens>0),
    expires_at timestamptz NOT NULL, PRIMARY KEY(tenant_id,project_id,principal_id,quote_id),
    FOREIGN KEY(tenant_id,project_id,principal_id) REFERENCES service_accounts,
    FOREIGN KEY(contract_version,model,price_version) REFERENCES retail_prices
);
CREATE TABLE authorizations (
    authorization_id uuid PRIMARY KEY, tenant_id uuid NOT NULL, project_id uuid NOT NULL, principal_id uuid NOT NULL,
    quote_id uuid NOT NULL, key_digest bytea NOT NULL CHECK(length(key_digest)=32),
    body_digest bytea NOT NULL CHECK(length(body_digest)=32), task_id uuid, step_id uuid,
    CHECK((task_id IS NULL)=(step_id IS NULL)), upper_nanos bigint NOT NULL CHECK(upper_nanos>=0),
    expires_at timestamptz NOT NULL, consumed_at timestamptz,
    UNIQUE(tenant_id,project_id,principal_id,key_digest),
    FOREIGN KEY(tenant_id,project_id,principal_id,task_id) REFERENCES tasks(tenant_id,project_id,principal_id,task_id),
    FOREIGN KEY(tenant_id,project_id,principal_id,quote_id) REFERENCES quotes
);
CREATE TABLE route_snapshots (
    plan_id uuid, version bigint CHECK(version>0), digest bytea NOT NULL CHECK(length(digest)=32),
    evidence_epoch bigint NOT NULL, approval_id uuid UNIQUE NOT NULL REFERENCES approvals, expires_at timestamptz NOT NULL,
    PRIMARY KEY(plan_id,version)
);
CREATE TABLE decision_logs (
    tenant_id uuid NOT NULL, project_id uuid NOT NULL, principal_id uuid NOT NULL,
    request_id uuid NOT NULL, attempt_id uuid PRIMARY KEY, reason text NOT NULL, plan_id uuid NOT NULL, version bigint NOT NULL,
    FOREIGN KEY(plan_id,version) REFERENCES route_snapshots,
    FOREIGN KEY(tenant_id,project_id,principal_id,request_id) REFERENCES gateway_requests(tenant_id,project_id,principal_id,request_id),
    FOREIGN KEY(request_id,attempt_id) REFERENCES attempts(request_id,attempt_id)
);

CREATE TABLE legacy_manifest (
    tenant_id uuid NOT NULL, project_id uuid NOT NULL, principal_id uuid NOT NULL, request_id uuid PRIMARY KEY,
    digest bytea NOT NULL CHECK(length(digest)=32), batch bigint NOT NULL CHECK(batch>0),
    FOREIGN KEY(tenant_id,project_id,principal_id,request_id) REFERENCES gateway_requests(tenant_id,project_id,principal_id,request_id)
);
CREATE TABLE request_origins (
    tenant_id uuid NOT NULL, project_id uuid NOT NULL, principal_id uuid NOT NULL, request_id uuid PRIMARY KEY,
    origin text NOT NULL CHECK(origin IN ('legacy_internal','retail')),
    FOREIGN KEY(tenant_id,project_id,principal_id,request_id) REFERENCES gateway_requests(tenant_id,project_id,principal_id,request_id),
    UNIQUE(tenant_id,project_id,principal_id,request_id,origin)
);
CREATE TABLE request_admissions (
    tenant_id uuid NOT NULL, project_id uuid NOT NULL, principal_id uuid NOT NULL, request_id uuid PRIMARY KEY,
    key_id uuid NOT NULL, family_id uuid NOT NULL, auth_revision bigint NOT NULL CHECK(auth_revision>0),
    origin text NOT NULL DEFAULT 'retail' CHECK(origin='retail'),
    FOREIGN KEY(tenant_id,project_id,principal_id,request_id,origin)
        REFERENCES request_origins(tenant_id,project_id,principal_id,request_id,origin),
    FOREIGN KEY(tenant_id,project_id,principal_id,key_id,family_id)
        REFERENCES credentials(tenant_id,project_id,principal_id,key_id,family_id)
);
CREATE TABLE usage_facts (
    tenant_id uuid NOT NULL, project_id uuid NOT NULL, principal_id uuid NOT NULL, request_id uuid NOT NULL,
    attempt_id uuid, meter text, source text, revision bigint CHECK(revision>0), units bigint NOT NULL CHECK(units>=0),
    evidence_ref uuid, PRIMARY KEY(attempt_id,meter,source,revision),
    CONSTRAINT usage_scope FOREIGN KEY(tenant_id,project_id,principal_id,request_id)
        REFERENCES gateway_requests(tenant_id,project_id,principal_id,request_id),
    CONSTRAINT usage_attempt FOREIGN KEY(request_id,attempt_id) REFERENCES attempts(request_id,attempt_id)
);
CREATE TABLE retail_accounts (
    tenant_id uuid REFERENCES tenants, account_id uuid, currency text NOT NULL CHECK(currency='CNY'),
    kind text NOT NULL, PRIMARY KEY(tenant_id,account_id), UNIQUE(tenant_id,account_id,currency)
);
CREATE TABLE quota_windows (
    tenant_id uuid REFERENCES tenants, kind text CHECK(kind IN ('tenant','project','family','key')),
    resource_id uuid, project_id uuid, principal_id uuid, family_id uuid, key_id uuid,
    CHECK(CASE kind
        WHEN 'tenant' THEN resource_id=tenant_id AND num_nonnulls(project_id,principal_id,family_id,key_id)=0
        WHEN 'project' THEN project_id IS NOT NULL AND resource_id=project_id AND num_nonnulls(principal_id,family_id,key_id)=0
        WHEN 'family' THEN num_nonnulls(project_id,principal_id,family_id)=3 AND resource_id=family_id AND key_id IS NULL
        WHEN 'key' THEN num_nonnulls(project_id,principal_id,family_id,key_id)=4 AND resource_id=key_id END),
    FOREIGN KEY(tenant_id,project_id) REFERENCES projects,
    FOREIGN KEY(tenant_id,project_id,principal_id,family_id) REFERENCES families,
    FOREIGN KEY(tenant_id,project_id,principal_id,key_id,family_id) REFERENCES credentials(tenant_id,project_id,principal_id,key_id,family_id),
    period_start timestamptz, period_end timestamptz NOT NULL CHECK(period_end>period_start),
    limit_nanos bigint NOT NULL CHECK(limit_nanos>=0), held_nanos bigint NOT NULL CHECK(held_nanos>=0),
    spent_nanos bigint NOT NULL CHECK(spent_nanos>=0), CHECK(held_nanos::numeric+spent_nanos<=limit_nanos),
    PRIMARY KEY(tenant_id,kind,resource_id,period_start)
);
CREATE TABLE retail_holds (
    tenant_id uuid NOT NULL, project_id uuid NOT NULL, principal_id uuid NOT NULL, request_id uuid PRIMARY KEY,
    origin text NOT NULL DEFAULT 'retail' CHECK(origin='retail'), currency text NOT NULL DEFAULT 'CNY' CHECK(currency='CNY'),
    contract_version text NOT NULL, model text NOT NULL, price_version text NOT NULL,
    upper_nanos bigint NOT NULL CHECK(upper_nanos>=0), settled_nanos bigint CHECK(settled_nanos BETWEEN 0 AND upper_nanos),
    state text NOT NULL CHECK(state IN ('HELD','PENDING','SETTLED','RELEASED')),
    CHECK((state='SETTLED')=(settled_nanos IS NOT NULL)),
    UNIQUE(tenant_id,request_id),
    CONSTRAINT retail_only FOREIGN KEY(tenant_id,project_id,principal_id,request_id,origin)
        REFERENCES request_origins(tenant_id,project_id,principal_id,request_id,origin),
    FOREIGN KEY(request_id) REFERENCES request_admissions,
    FOREIGN KEY(contract_version,model,price_version) REFERENCES retail_prices
);
-- Settlement can change the state and actual charge, never the admission
-- or its original price ceiling. Retain the row even after release.
CREATE TRIGGER hold_snapshot BEFORE UPDATE ON retail_holds FOR EACH ROW
    WHEN ((NEW.tenant_id,NEW.project_id,NEW.principal_id,NEW.request_id,NEW.origin,NEW.currency,
           NEW.contract_version,NEW.model,NEW.price_version,NEW.upper_nanos)
      IS DISTINCT FROM
          (OLD.tenant_id,OLD.project_id,OLD.principal_id,OLD.request_id,OLD.origin,OLD.currency,
           OLD.contract_version,OLD.model,OLD.price_version,OLD.upper_nanos))
    EXECUTE FUNCTION immutable_record();
CREATE TRIGGER retain_hold BEFORE DELETE ON retail_holds FOR EACH ROW EXECUTE FUNCTION immutable_record();
ALTER TABLE outbox_v1
    ADD COLUMN hold_ref uuid GENERATED ALWAYS AS (CASE WHEN aggregate_type='hold' THEN aggregate_id END) STORED,
    ADD CONSTRAINT event_hold FOREIGN KEY(tenant_id,hold_ref) REFERENCES retail_holds(tenant_id,request_id);
CREATE TABLE journal_entries (
    tenant_id uuid REFERENCES tenants, entry_id uuid, kind text NOT NULL, business_ref uuid NOT NULL, request_id uuid,
    revision bigint NOT NULL CHECK(revision>0), currency text NOT NULL CHECK(currency='CNY'),
    CHECK(kind NOT IN ('initial','adjustment') OR request_id IS NOT NULL),
    PRIMARY KEY(tenant_id,entry_id), UNIQUE(tenant_id,entry_id,currency),
    UNIQUE(tenant_id,kind,business_ref,revision,currency),
    FOREIGN KEY(tenant_id,request_id) REFERENCES retail_holds(tenant_id,request_id)
);
CREATE UNIQUE INDEX once_per_request ON journal_entries(request_id) WHERE kind='initial';
CREATE TABLE journal_lines (
    tenant_id uuid, entry_id uuid, line_no integer CHECK(line_no>0), account_id uuid NOT NULL,
    currency text NOT NULL, signed_nanos bigint NOT NULL CHECK(signed_nanos<>0),
    PRIMARY KEY(tenant_id,entry_id,line_no),
    FOREIGN KEY(tenant_id,entry_id,currency) REFERENCES journal_entries(tenant_id,entry_id,currency),
    FOREIGN KEY(tenant_id,account_id,currency) REFERENCES retail_accounts(tenant_id,account_id,currency)
);
CREATE FUNCTION balanced_entry() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS(SELECT FROM journal_lines WHERE tenant_id=NEW.tenant_id AND entry_id=NEW.entry_id
                  HAVING count(*)>=2 AND sum(signed_nanos::numeric)=0) THEN
        RAISE EXCEPTION 'unbalanced journal' USING ERRCODE='23514',CONSTRAINT='balanced_entry';
    END IF;
    RETURN NULL;
END $$;
CREATE CONSTRAINT TRIGGER balance_entry AFTER INSERT ON journal_entries DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION balanced_entry();
CREATE FUNCTION new_entry_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS(SELECT FROM journal_entries WHERE tenant_id=NEW.tenant_id AND entry_id=NEW.entry_id
                  AND xmin=pg_current_xact_id()::xid) THEN
        RAISE EXCEPTION 'closed journal' USING ERRCODE='23514',CONSTRAINT='closed_entry';
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER closed_entry BEFORE INSERT ON journal_lines FOR EACH ROW EXECUTE FUNCTION new_entry_only();
CREATE CONSTRAINT TRIGGER balance_line AFTER INSERT ON journal_lines DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION balanced_entry();
