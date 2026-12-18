-- PostgreSQL 16 · 在空 schema 上执行一次。ID 由应用分配。所有金额均为 USD nanos。
-- 此文件定义结构和局部约束。跨表身份、三层合计、状态迁移和追加权限由事务服务执行。
BEGIN;

CREATE TABLE tasks (
    task_id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL, project_id uuid NOT NULL, principal_id uuid NOT NULL,
    status text NOT NULL CHECK (status IN ('ACTIVE','CANCELLING','CANCELLED','EXPIRED','COMPLETED')),
    deadline_at timestamptz NOT NULL,
    max_steps integer NOT NULL CHECK (max_steps > 0),
    max_parallel integer NOT NULL CHECK (max_parallel > 0),
    max_attempts integer NOT NULL CHECK (max_attempts > 0),
    steps_used integer NOT NULL DEFAULT 0 CHECK (steps_used BETWEEN 0 AND max_steps),
    attempts_used integer NOT NULL DEFAULT 0 CHECK (attempts_used BETWEEN 0 AND max_attempts),
    current_parallel integer NOT NULL DEFAULT 0 CHECK (current_parallel BETWEEN 0 AND max_parallel),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, project_id, principal_id, task_id)
);
CREATE INDEX tasks_due ON tasks (deadline_at) WHERE status = 'ACTIVE';

-- project_id 为空表示租户。task_id 非空表示任务，任务预算取 limit_nanos。
CREATE TABLE budget_accounts (
    account_id uuid PRIMARY KEY, tenant_id uuid NOT NULL, project_id uuid,
    principal_id uuid, task_id uuid,
    limit_nanos bigint NOT NULL CHECK (limit_nanos >= 0),
    held_nanos bigint NOT NULL DEFAULT 0 CHECK (held_nanos >= 0),
    spent_nanos bigint NOT NULL DEFAULT 0 CHECK (spent_nanos >= 0),
    CHECK ((task_id IS NULL AND principal_id IS NULL)
        OR (task_id IS NOT NULL AND principal_id IS NOT NULL AND project_id IS NOT NULL)),
    FOREIGN KEY (tenant_id, project_id, principal_id, task_id)
        REFERENCES tasks (tenant_id, project_id, principal_id, task_id),
    UNIQUE NULLS NOT DISTINCT (tenant_id, project_id, task_id)
);

CREATE TABLE gateway_requests (
    request_id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL, project_id uuid NOT NULL, principal_id uuid NOT NULL,
    api_operation text NOT NULL CHECK (api_operation IN ('chat.completions','tasks.create','tasks.cancel')),
    key_hmac bytea NOT NULL CHECK (octet_length(key_hmac) = 32),
    body_hmac bytea NOT NULL CHECK (octet_length(body_hmac) = 32),
    task_id uuid, step_id uuid,
    status text NOT NULL CHECK (status IN ('ACCEPTED','RUNNING','SUCCEEDED','FAILED','CANCELLED','UNKNOWN')),
    config_version text NOT NULL, deadline_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (tenant_id, project_id, principal_id, task_id)
        REFERENCES tasks (tenant_id, project_id, principal_id, task_id),
    CHECK (CASE WHEN api_operation = 'chat.completions'
          THEN (task_id IS NULL) = (step_id IS NULL)
          ELSE task_id IS NOT NULL AND step_id IS NULL END),
    UNIQUE (tenant_id, project_id, principal_id, api_operation, key_hmac),
    UNIQUE (task_id, step_id)
);

CREATE TABLE attempts (
    attempt_id uuid PRIMARY KEY,
    request_id uuid NOT NULL REFERENCES gateway_requests,
    attempt_no integer NOT NULL CHECK (attempt_no > 0),
    provider_ref text NOT NULL, model_name text NOT NULL, provider_request_id text,
    price_version text NOT NULL, usage_counts jsonb,
    reserved_nanos bigint NOT NULL CHECK (reserved_nanos >= 0),
    charged_nanos bigint NOT NULL DEFAULT 0 CHECK (charged_nanos >= 0),
    status text NOT NULL CHECK (status IN
        ('RESERVED','SENDING','STREAMING','SUCCEEDED','FAILED','CANCELLED','UNKNOWN')),
    billing_status text NOT NULL CHECK (billing_status IN ('HELD','SETTLED','RELEASED','PENDING')),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (request_id, attempt_no),
    CHECK ((status IN ('RESERVED','SENDING','STREAMING')) = (billing_status = 'HELD')),
    CHECK (billing_status = 'SETTLED' OR charged_nanos = 0)
);
-- 首版每个逻辑请求串行尝试。已知无执行才可切换，具体条件仍须业务校验。
CREATE UNIQUE INDEX attempts_one_live ON attempts (request_id) WHERE billing_status = 'HELD';
CREATE INDEX attempts_recovery ON attempts (updated_at) WHERE billing_status IN ('HELD','PENDING');

-- 每次账务变更有一个 event_id，多层账户分别落一笔 posting。
CREATE TABLE outbox (
    event_id uuid PRIMARY KEY,
    request_id uuid NOT NULL REFERENCES gateway_requests,
    attempt_id uuid REFERENCES attempts,
    event_kind text NOT NULL, dedup_key text NOT NULL UNIQUE,
    payload jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at timestamptz NOT NULL DEFAULT now(), published_at timestamptz
);
CREATE INDEX outbox_queue ON outbox (created_at) WHERE published_at IS NULL;

CREATE TABLE budget_postings (
    event_id uuid NOT NULL REFERENCES outbox,
    account_id uuid NOT NULL REFERENCES budget_accounts,
    held_delta_nanos bigint NOT NULL, spent_delta_nanos bigint NOT NULL,
    PRIMARY KEY (event_id, account_id)
);
CREATE INDEX postings_account ON budget_postings (account_id);

-- G05. Keep the text tariff with the attempt, even after config rotation.
-- provider_ref denotes the specific provider billing account.
ALTER TABLE attempts
    ADD COLUMN price_book jsonb NOT NULL,
    ADD COLUMN ledger_event_id uuid NOT NULL,
    ADD COLUMN finish_meta jsonb NOT NULL DEFAULT '{}',
    ADD COLUMN bill_line text,
    ADD COLUMN bill_revision bigint CHECK (bill_revision >= 0),
    ADD CHECK ((bill_revision IS NULL) = (bill_line IS NULL)),
    ADD CHECK (bill_line IS NULL OR (billing_status = 'SETTLED' AND provider_request_id IS NOT NULL)),
    ADD UNIQUE (provider_ref, bill_line);

-- Only an attempt mutation can post. Neither account IDs nor balance deltas
-- are supplied by the runtime. Failure at any level aborts the whole statement.
CREATE FUNCTION post_attempt() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER AS $$
DECLARE
    req gateway_requests%ROWTYPE;
    acct budget_accounts%ROWTYPE;
    layers integer := 0;
    dh bigint := 0;
    ds bigint := 0;
    previous bigint := 0;
    kind text := NEW.billing_status;
    dedup text := NEW.attempt_id::text || ':' || kind;
BEGIN
    SELECT * INTO STRICT req FROM gateway_requests WHERE request_id = NEW.request_id;
    IF TG_OP = 'INSERT' THEN
        IF NEW.status <> 'RESERVED' OR NEW.billing_status <> 'HELD' THEN
            RAISE EXCEPTION 'invalid initial hold';
        END IF;
        dh := NEW.reserved_nanos;
    ELSE
        previous := OLD.charged_nanos;
        IF OLD.billing_status = 'SETTLED' AND NEW.billing_status = 'SETTLED'
           AND NEW.bill_revision IS NOT NULL AND NEW.bill_revision > coalesce(OLD.bill_revision, -1)
           AND (OLD.bill_line IS NULL OR OLD.bill_line = NEW.bill_line) THEN
            kind := 'CORRECTED';
        ELSIF OLD.billing_status IN ('HELD','PENDING') AND NEW.billing_status IN ('SETTLED','RELEASED') THEN
            dh := -NEW.reserved_nanos;
        ELSIF OLD.billing_status <> 'HELD' OR NEW.billing_status <> 'PENDING' THEN
            RAISE EXCEPTION 'invalid billing transition';
        END IF;
        ds := NEW.charged_nanos - previous;
    END IF;
    IF NEW.bill_line IS NOT NULL THEN
        dedup := jsonb_build_array(NEW.provider_ref, NEW.bill_line, NEW.bill_revision)::text;
    END IF;

    INSERT INTO outbox(event_id, request_id, attempt_id, event_kind, dedup_key, payload)
    VALUES (NEW.ledger_event_id, req.request_id, NEW.attempt_id, kind, dedup,
        NEW.finish_meta || jsonb_build_object('previous_nanos', previous,
            'charged_nanos', CASE WHEN NEW.billing_status = 'SETTLED' THEN NEW.charged_nanos END,
            'over_reservation', NEW.charged_nanos > NEW.reserved_nanos,
            'revision', NEW.bill_revision));

    -- (tenant, project, task) in that order. Numeric subtraction cannot wrap
    -- even if an authoritative bill has taken an account over its limit.
    FOR acct IN
        SELECT * FROM budget_accounts WHERE tenant_id = req.tenant_id
          AND (project_id IS NULL OR project_id = req.project_id)
          AND (task_id IS NULL OR (task_id = req.task_id AND principal_id = req.principal_id))
        ORDER BY project_id NULLS FIRST, task_id NULLS FIRST FOR UPDATE
    LOOP
        layers := layers + 1;
        UPDATE budget_accounts
        SET held_nanos = held_nanos + dh, spent_nanos = spent_nanos + ds
        WHERE account_id = acct.account_id
          AND (TG_OP <> 'INSERT' OR (dh >= 0 AND limit_nanos::numeric - spent_nanos - held_nanos >= dh));
        IF NOT FOUND THEN
            RAISE EXCEPTION 'budget exceeded' USING ERRCODE = 'LG001';
        END IF;
        INSERT INTO budget_postings(event_id, account_id, held_delta_nanos, spent_delta_nanos)
        VALUES (NEW.ledger_event_id, acct.account_id, dh, ds);
    END LOOP;
    IF layers <> (2 + (req.task_id IS NOT NULL)::integer) THEN
        RAISE EXCEPTION 'missing budget account' USING ERRCODE = 'LG001';
    END IF;
    -- A hot tenant row may have consumed the remaining admission window.
    IF TG_OP = 'INSERT' AND clock_timestamp() >= req.deadline_at THEN
        RAISE EXCEPTION 'admission expired' USING ERRCODE = 'LG002';
    END IF;
    RETURN NULL;
END;
$$;

-- Install in an owner-controlled schema. Do not resolve objects in a
-- caller-controlled search path (including pg_temp) with owner privileges.
DO $$
BEGIN
    EXECUTE format('ALTER FUNCTION post_attempt() SET search_path = pg_catalog, %I, pg_temp', current_schema());
END;
$$;
REVOKE ALL ON FUNCTION post_attempt() FROM PUBLIC;
REVOKE ALL ON budget_accounts, budget_postings, outbox FROM PUBLIC;
CREATE TRIGGER post_attempt AFTER INSERT OR UPDATE OF billing_status, charged_nanos, bill_revision
    ON attempts FOR EACH ROW EXECUTE FUNCTION post_attempt();
COMMIT;
