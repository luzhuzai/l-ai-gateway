-- Run only through Upgrade. Existing USD tables and their writers keep their grants.
CREATE UNIQUE INDEX p2_request_scope ON gateway_requests(tenant_id,project_id,principal_id,request_id);
CREATE UNIQUE INDEX p2_attempt_scope ON attempts(request_id,attempt_id);

CREATE TABLE phase2_migrations (
    version integer PRIMARY KEY, checksum text NOT NULL, definition text NOT NULL,
    source_commit text NOT NULL DEFAULT 'a9c9b5864088f406a2f89992e2f5cf116c846282',
    installed_schema name NOT NULL DEFAULT current_schema(),
    installed_at timestamptz NOT NULL DEFAULT now(), installed_by name NOT NULL DEFAULT current_user,
    recovery_worker name
);
CREATE FUNCTION immutable_record() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'append only' USING ERRCODE='23514',CONSTRAINT='immutable_record';
END $$;

CREATE TABLE users (
    user_id uuid PRIMARY KEY, display_name text NOT NULL, disabled_at timestamptz,
    security_version bigint NOT NULL DEFAULT 1 CHECK(security_version>0),
    profile_version bigint NOT NULL DEFAULT 1 CHECK(profile_version>0)
);
CREATE TABLE identities (
    issuer text NOT NULL, subject text NOT NULL, user_id uuid NOT NULL REFERENCES users,
    PRIMARY KEY(issuer,subject)
);
CREATE TABLE tenants (
    tenant_id uuid PRIMARY KEY, name text NOT NULL, disabled_at timestamptz,
    revision bigint NOT NULL DEFAULT 1 CHECK(revision>0)
);
CREATE TABLE tenant_memberships (
    tenant_id uuid REFERENCES tenants, user_id uuid REFERENCES users,
    disabled_at timestamptz, expires_at timestamptz, revision bigint NOT NULL DEFAULT 1 CHECK(revision>0),
    PRIMARY KEY(tenant_id,user_id)
);
CREATE TABLE sessions (
    session_id uuid PRIMARY KEY, token_digest bytea UNIQUE NOT NULL CHECK(length(token_digest)=32),
    user_id uuid NOT NULL REFERENCES users, security_version bigint NOT NULL CHECK(security_version>0),
    active_tenant_id uuid, context_version bigint NOT NULL CHECK(context_version>0),
    csrf_digest bytea NOT NULL CHECK(length(csrf_digest)=32), expires_at timestamptz NOT NULL, revoked_at timestamptz,
    FOREIGN KEY(active_tenant_id,user_id) REFERENCES tenant_memberships,
    UNIQUE(session_id,user_id)
);
CREATE TRIGGER closed_session BEFORE UPDATE OR DELETE ON sessions
    FOR EACH ROW WHEN (OLD.revoked_at IS NOT NULL) EXECUTE FUNCTION immutable_record();
-- A switch away and back must never revive an earlier context.
CREATE TRIGGER session_context BEFORE UPDATE ON sessions FOR EACH ROW
    WHEN (NEW.context_version<OLD.context_version OR
        (NEW.context_version=OLD.context_version AND
         (NEW.active_tenant_id,NEW.security_version) IS DISTINCT FROM (OLD.active_tenant_id,OLD.security_version)))
    EXECUTE FUNCTION immutable_record();
CREATE TABLE challenges (
    digest bytea PRIMARY KEY CHECK(length(digest)=32), purpose text NOT NULL, audience text NOT NULL,
    user_id uuid REFERENCES users, expires_at timestamptz NOT NULL, consumed_at timestamptz
);
CREATE TABLE invitations (
    tenant_id uuid NOT NULL REFERENCES tenants, digest bytea PRIMARY KEY CHECK(length(digest)=32),
    audience_digest bytea NOT NULL CHECK(length(audience_digest)=32), role_id text NOT NULL,
    expires_at timestamptz NOT NULL, consumed_at timestamptz
);
CREATE TABLE projects (
    tenant_id uuid REFERENCES tenants, project_id uuid NOT NULL, name text NOT NULL, slug text NOT NULL,
    environment text NOT NULL CHECK(environment IN ('sandbox','production')),
    revision bigint NOT NULL DEFAULT 1 CHECK(revision>0), archived_at timestamptz,
    published_revision bigint, PRIMARY KEY(tenant_id,project_id), UNIQUE(tenant_id,slug)
);
CREATE TABLE public_slugs (
    slug text PRIMARY KEY CHECK(slug COLLATE "C" ~ '^[a-z0-9-]{1,64}$'), tenant_id uuid NOT NULL, project_id uuid NOT NULL,
    FOREIGN KEY(tenant_id,project_id) REFERENCES projects, UNIQUE(tenant_id,project_id,slug)
);
-- Count only valid distinct elements. NULL, malformed or repeated aliases
-- reduce the count below the array size. Empty arrays are valid.
CREATE FUNCTION valid_showcase_aliases(aliases text[]) RETURNS boolean
LANGUAGE sql IMMUTABLE STRICT AS $$
    SELECT CASE WHEN cardinality(aliases)>100 OR array_ndims(aliases)>1 THEN false
        ELSE cardinality(aliases)=(SELECT count(DISTINCT model COLLATE "C")
            FROM unnest(aliases) AS a(model) WHERE model COLLATE "C" ~ '^[a-zA-Z0-9_-]{1,64}$')
    END
$$;
CREATE TABLE public_revisions (
    tenant_id uuid, project_id uuid, revision bigint CHECK(revision>0), slug text NOT NULL,
    title text NOT NULL CHECK(char_length(title) BETWEEN 1 AND 80 AND title !~ '[<>]'),
    summary text NOT NULL CHECK(char_length(summary) BETWEEN 1 AND 500 AND summary !~ '[<>]'),
    logo_asset text NOT NULL CHECK(logo_asset COLLATE "C" ~ '^[a-zA-Z0-9_-]{1,64}$'),
    docs_slug text NOT NULL CHECK(docs_slug COLLATE "C" ~ '^[a-z0-9-]{1,64}$'),
    model_aliases text[] NOT NULL CHECK(valid_showcase_aliases(model_aliases)),
    digest bytea NOT NULL CHECK(length(digest)=32), PRIMARY KEY(tenant_id,project_id,revision),
    FOREIGN KEY(tenant_id,project_id,slug) REFERENCES public_slugs(tenant_id,project_id,slug)
);
ALTER TABLE projects ADD FOREIGN KEY(tenant_id,project_id,published_revision) REFERENCES public_revisions;
CREATE TABLE role_bindings (
    tenant_id uuid NOT NULL, project_id uuid, user_id uuid NOT NULL, role_id text NOT NULL,
    expires_at timestamptz, revoked_at timestamptz,
    CHECK(CASE WHEN project_id IS NULL THEN role_id IN ('Owner','Admin','Member','Billing')
          ELSE role_id IN ('ProjectAdmin','Developer','Viewer') END),
    UNIQUE NULLS NOT DISTINCT(tenant_id,project_id,user_id,role_id),
    FOREIGN KEY(tenant_id,user_id) REFERENCES tenant_memberships,
    FOREIGN KEY(tenant_id,project_id) REFERENCES projects
);
CREATE TABLE service_accounts (
    tenant_id uuid, project_id uuid, principal_id uuid, disabled_at timestamptz,
    auth_revision bigint NOT NULL CHECK(auth_revision>0),
    PRIMARY KEY(tenant_id,project_id,principal_id), FOREIGN KEY(tenant_id,project_id) REFERENCES projects
);
CREATE TABLE families (
    tenant_id uuid, project_id uuid, principal_id uuid, family_id uuid, revoked_at timestamptz,
    limit_nanos bigint CHECK(limit_nanos>=0), timezone text NOT NULL, limit_period text NOT NULL CHECK(limit_period='month'),
    PRIMARY KEY(tenant_id,project_id,principal_id,family_id),
    FOREIGN KEY(tenant_id,project_id,principal_id) REFERENCES service_accounts
);
CREATE TABLE credentials (
    key_id uuid PRIMARY KEY, tenant_id uuid NOT NULL, project_id uuid NOT NULL, principal_id uuid NOT NULL,
    family_id uuid NOT NULL, public_prefix text UNIQUE NOT NULL CHECK(public_prefix<>''),
    verifier bytea UNIQUE NOT NULL CHECK(length(verifier)=32), verifier_version integer NOT NULL CHECK(verifier_version>0),
    auth_revision bigint NOT NULL CHECK(auth_revision>0), scopes text[] NOT NULL CHECK(cardinality(scopes)>0),
    models text[] NOT NULL CHECK(cardinality(models)>0 OR NOT ('chat.create'=ANY(scopes))), ip_cidrs cidr[] NOT NULL DEFAULT '{}',
    max_output_tokens bigint NOT NULL CHECK(max_output_tokens>=0 AND (max_output_tokens>0 OR NOT ('chat.create'=ANY(scopes)))), require_task boolean NOT NULL,
    read_requests boolean NOT NULL, manage_tasks boolean NOT NULL, expires_at timestamptz NOT NULL, revoked_at timestamptz,
    FOREIGN KEY(tenant_id,project_id,principal_id,family_id) REFERENCES families,
    UNIQUE(tenant_id,project_id,principal_id,key_id,family_id)
);
CREATE FUNCTION guard_revision() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.revoked_at IS NOT NULL OR NEW.auth_revision<=OLD.auth_revision OR
        (NEW.tenant_id,NEW.project_id,NEW.principal_id,NEW.family_id,NEW.key_id,NEW.public_prefix,NEW.verifier)
        IS DISTINCT FROM
        (OLD.tenant_id,OLD.project_id,OLD.principal_id,OLD.family_id,OLD.key_id,OLD.public_prefix,OLD.verifier) THEN
        RAISE EXCEPTION 'invalid credential transition' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER grant_guard BEFORE UPDATE ON credentials FOR EACH ROW EXECUTE FUNCTION guard_revision();
CREATE TRIGGER credential_tombstone BEFORE DELETE ON credentials FOR EACH ROW EXECUTE FUNCTION immutable_record();
CREATE TABLE ws_tickets (
    ticket_digest bytea PRIMARY KEY CHECK(length(ticket_digest)=32), tenant_id uuid NOT NULL, project_id uuid NOT NULL,
    user_id uuid NOT NULL, session_id uuid NOT NULL, context_version bigint NOT NULL CHECK(context_version>0),
    origin text NOT NULL, purpose text NOT NULL, issued_at timestamptz NOT NULL, expires_at timestamptz NOT NULL,
    consumed_at timestamptz, CHECK(expires_at>issued_at AND expires_at<=issued_at+interval '30s'),
    FOREIGN KEY(tenant_id,project_id) REFERENCES projects, FOREIGN KEY(session_id,user_id) REFERENCES sessions(session_id,user_id),
    FOREIGN KEY(tenant_id,user_id) REFERENCES tenant_memberships
);

-- A mutable session context cannot be the target of a historical ticket FK:
-- an outstanding ticket must neither block a switch nor follow it to another tenant.
CREATE FUNCTION guard_ws_ticket() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE deadline timestamptz; checked_at timestamptz;
BEGIN
    IF TG_OP='INSERT' THEN
        IF NEW.consumed_at IS NOT NULL THEN
            RAISE EXCEPTION 'ticket already consumed' USING ERRCODE='23514',CONSTRAINT='ws_ticket_transition';
        END IF;
    ELSE
        IF OLD.consumed_at IS NOT NULL OR NEW.consumed_at IS NULL OR
           (NEW.ticket_digest,NEW.tenant_id,NEW.project_id,NEW.user_id,NEW.session_id,NEW.context_version,
            NEW.origin,NEW.purpose,NEW.issued_at,NEW.expires_at) IS DISTINCT FROM
           (OLD.ticket_digest,OLD.tenant_id,OLD.project_id,OLD.user_id,OLD.session_id,OLD.context_version,
            OLD.origin,OLD.purpose,OLD.issued_at,OLD.expires_at) THEN
            RAISE EXCEPTION 'invalid ticket transition' USING ERRCODE='23514',CONSTRAINT='ws_ticket_transition';
        END IF;
    END IF;

    -- SHARE conflicts with non-key changes (revocation, context switch, expiry).
    -- Evaluate the clock only after acquiring every lock, including any wait.
    SELECT least(s.expires_at,m.expires_at,NEW.expires_at) INTO deadline
    FROM users u
    JOIN tenants t ON t.tenant_id=NEW.tenant_id
    JOIN projects p ON p.tenant_id=t.tenant_id AND p.project_id=NEW.project_id
    JOIN tenant_memberships m ON m.tenant_id=t.tenant_id AND m.user_id=u.user_id
    JOIN sessions s ON s.user_id=u.user_id AND s.security_version=u.security_version
        AND s.active_tenant_id=t.tenant_id AND s.context_version=NEW.context_version
    WHERE u.user_id=NEW.user_id AND s.session_id=NEW.session_id AND s.revoked_at IS NULL
        AND u.disabled_at IS NULL AND t.disabled_at IS NULL AND m.disabled_at IS NULL AND p.archived_at IS NULL
    FOR SHARE OF u,t,p,m,s;
    checked_at := clock_timestamp();
    IF NOT FOUND OR NEW.issued_at>checked_at OR deadline<=checked_at THEN
        RAISE EXCEPTION 'invalid ticket context' USING ERRCODE='23514',CONSTRAINT='ws_ticket_context';
    END IF;
    IF TG_OP='UPDATE' THEN NEW.consumed_at := checked_at; END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER ws_ticket_guard BEFORE INSERT OR UPDATE ON ws_tickets
    FOR EACH ROW EXECUTE FUNCTION guard_ws_ticket();

-- Only a single returned row identifies a successful handshake. The trigger
-- revalidates the locked context even for direct writes to consumed_at.
CREATE FUNCTION consume_ws_ticket(digest bytea,expected_origin text,expected_purpose text)
RETURNS TABLE(tenant_id uuid,project_id uuid,user_id uuid,session_id uuid,context_version bigint)
LANGUAGE sql AS $$
    UPDATE ws_tickets w SET consumed_at=clock_timestamp()
    WHERE w.ticket_digest=digest AND w.origin=expected_origin AND w.purpose=expected_purpose
        AND w.consumed_at IS NULL AND w.expires_at>clock_timestamp()
    RETURNING w.tenant_id,w.project_id,w.user_id,w.session_id,w.context_version
$$;

CREATE TABLE control_operations (
    operation_id uuid PRIMARY KEY, domain text NOT NULL CHECK(domain IN ('user','ops','tenant')),
    tenant_id uuid REFERENCES tenants, principal_id uuid NOT NULL, operation text NOT NULL, resource_ref text NOT NULL,
    key_digest bytea NOT NULL CHECK(length(key_digest)=32), input_digest bytea NOT NULL CHECK(length(input_digest)=32),
    result_ref uuid, CHECK((domain='tenant')=(tenant_id IS NOT NULL)),
    UNIQUE NULLS NOT DISTINCT(domain,tenant_id,principal_id,operation,resource_ref,key_digest)
);
CREATE TABLE approvals (
    approval_id uuid PRIMARY KEY, tenant_id uuid REFERENCES tenants, actor uuid NOT NULL, approver uuid NOT NULL,
    CHECK(actor<>approver), action text NOT NULL, resource text NOT NULL, target_version bigint NOT NULL CHECK(target_version>0),
    digest bytea NOT NULL CHECK(length(digest)=32), expires_at timestamptz NOT NULL, consumed_at timestamptz,
    UNIQUE(tenant_id,approval_id)
);
CREATE TABLE feature_revisions (
    environment text NOT NULL CHECK(environment IN ('sandbox','production')), tenant_id uuid NOT NULL,
    feature text NOT NULL, revision bigint CHECK(revision>0), enabled boolean NOT NULL, approval_id uuid UNIQUE NOT NULL,
    PRIMARY KEY(environment,tenant_id,feature,revision), FOREIGN KEY(tenant_id,approval_id) REFERENCES approvals(tenant_id,approval_id)
);
CREATE TABLE audit_events (
    audit_id uuid PRIMARY KEY, tenant_id uuid REFERENCES tenants, actor uuid NOT NULL, effective_principal uuid NOT NULL,
    action text NOT NULL, resource text NOT NULL, decision text NOT NULL CHECK(decision IN ('allow','deny')),
    reason text NOT NULL, before_digest bytea CHECK(length(before_digest)=32), after_digest bytea CHECK(length(after_digest)=32),
    approver uuid CHECK(approver<>actor), request_id uuid NOT NULL, occurred_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE outbox_v1 (
    event_id uuid PRIMARY KEY, event_type text NOT NULL, schema_version integer NOT NULL CHECK(schema_version=1),
    occurred_at timestamptz NOT NULL DEFAULT now(), aggregate_type text NOT NULL, aggregate_id uuid NOT NULL,
    revision bigint NOT NULL CHECK(revision>0), tenant_id uuid REFERENCES tenants, project_id uuid, principal_id uuid,
    request_id uuid, attempt_id uuid, trace_id uuid NOT NULL, payload jsonb NOT NULL CHECK(jsonb_typeof(payload)='object'),
    CHECK((tenant_id IS NULL)=(event_type IN ('identity.registered','callback.received'))),
    CONSTRAINT event_kind CHECK((event_type,aggregate_type) IN (
        ('identity.registered','user'),('callback.received','inbox'),('membership.changed','membership'),
        ('showcase.changed','project'),('credential.revoked','credential'),('price.published','contract'),
        ('request.registered','request'),('usage.recorded','attempt'),('retail.changed','hold'),('order.changed','order'))),
    CHECK((project_id IS NOT NULL)=(event_type IN ('showcase.changed','credential.revoked','request.registered','usage.recorded','retail.changed'))),
    CHECK((principal_id IS NOT NULL)=(event_type IN ('credential.revoked','request.registered','usage.recorded','retail.changed'))),
    CHECK((request_id IS NOT NULL)=(event_type IN ('request.registered','usage.recorded','retail.changed'))),
    CHECK((attempt_id IS NOT NULL)=(event_type='usage.recorded')),
    FOREIGN KEY(tenant_id,project_id,principal_id) REFERENCES service_accounts,
    CHECK(request_id IS NULL OR principal_id IS NOT NULL), CHECK(attempt_id IS NULL OR request_id IS NOT NULL),
    FOREIGN KEY(tenant_id,project_id) REFERENCES projects,
    FOREIGN KEY(tenant_id,project_id,principal_id,request_id) REFERENCES gateway_requests(tenant_id,project_id,principal_id,request_id),
    FOREIGN KEY(request_id,attempt_id) REFERENCES attempts(request_id,attempt_id),
    CONSTRAINT event_scope_id CHECK(CASE aggregate_type
        WHEN 'project' THEN aggregate_id=project_id
        WHEN 'request' THEN aggregate_id=request_id
        WHEN 'attempt' THEN aggregate_id=attempt_id
        WHEN 'hold' THEN aggregate_id=request_id
        ELSE true END),
    -- Only the selected parent key is populated. Writers cannot omit it or
    -- supply an independent key. Retail and order references follow in 004/005.
    user_ref uuid GENERATED ALWAYS AS (CASE WHEN aggregate_type='user' THEN aggregate_id END) STORED,
    member_ref uuid GENERATED ALWAYS AS (CASE WHEN aggregate_type='membership' THEN aggregate_id END) STORED,
    credential_ref uuid GENERATED ALWAYS AS (CASE WHEN aggregate_type='credential' THEN aggregate_id END) STORED,
    family_ref uuid GENERATED ALWAYS AS (CASE WHEN aggregate_type='credential' THEN (payload->>'family_id')::uuid END) STORED,
    CONSTRAINT event_user FOREIGN KEY(user_ref) REFERENCES users,
    CONSTRAINT event_member_id CHECK(aggregate_type<>'membership' OR
        payload->>'user_id' IS NOT DISTINCT FROM aggregate_id::text),
    CONSTRAINT event_member FOREIGN KEY(tenant_id,member_ref) REFERENCES tenant_memberships,
    CONSTRAINT event_credential_id CHECK(aggregate_type<>'credential' OR
        (payload->>'key_id' IS NOT DISTINCT FROM aggregate_id::text AND family_ref IS NOT NULL)),
    CONSTRAINT event_credential FOREIGN KEY(tenant_id,project_id,principal_id,credential_ref,family_ref)
        REFERENCES credentials(tenant_id,project_id,principal_id,key_id,family_id),
    CONSTRAINT event_revision UNIQUE NULLS NOT DISTINCT(tenant_id,event_type,aggregate_type,aggregate_id,revision)
);
CREATE TABLE consumer_receipts (
    consumer text, event_id uuid REFERENCES outbox_v1, processed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY(consumer,event_id)
);
