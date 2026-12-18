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
COMMIT;
