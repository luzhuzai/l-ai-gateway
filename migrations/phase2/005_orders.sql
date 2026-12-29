CREATE TABLE orders (
    tenant_id uuid REFERENCES tenants, order_id uuid, sku text NOT NULL, offer_version text NOT NULL,
    amount_minor bigint NOT NULL, currency text NOT NULL, payment_status text NOT NULL
        CHECK(payment_status IN ('OPEN','PAID','CLOSED','EXCEPTION')),
    fulfillment_status text NOT NULL CHECK(fulfillment_status IN ('PENDING','GRANTED','HELD','REVERSED')),
    environment text NOT NULL DEFAULT 'sandbox' CHECK(environment IN ('sandbox','production')),
    created_xid xid8 NOT NULL,
    PRIMARY KEY(tenant_id,order_id), UNIQUE(tenant_id,order_id,amount_minor,currency),
    UNIQUE(tenant_id,order_id,environment),
    FOREIGN KEY(sku,offer_version,amount_minor,currency) REFERENCES offers(sku,offer_version,amount_minor,currency)
);
-- A later status write changes xmin. Keep the original transaction ID instead
-- so status changes and invoice allocations cannot reopen lines or merchants.
CREATE FUNCTION guard_order() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='INSERT' THEN
        NEW.created_xid := pg_current_xact_id();
    ELSIF TG_OP='DELETE' OR
        (NEW.tenant_id,NEW.order_id,NEW.sku,NEW.offer_version,NEW.amount_minor,NEW.currency,NEW.environment,NEW.created_xid)
        IS DISTINCT FROM
        (OLD.tenant_id,OLD.order_id,OLD.sku,OLD.offer_version,OLD.amount_minor,OLD.currency,OLD.environment,OLD.created_xid) THEN
        RAISE EXCEPTION 'immutable order snapshot' USING ERRCODE='23514',CONSTRAINT='immutable_record';
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER order_snapshot BEFORE INSERT OR UPDATE OR DELETE ON orders
    FOR EACH ROW EXECUTE FUNCTION guard_order();
CREATE TABLE order_lines (
    tenant_id uuid, order_id uuid, line_no integer CHECK(line_no>0), benefit text NOT NULL,
    PRIMARY KEY(tenant_id,order_id,line_no), FOREIGN KEY(tenant_id,order_id) REFERENCES orders
);
CREATE TABLE entitlement_lots (
    tenant_id uuid REFERENCES tenants, lot_id uuid, source_kind text NOT NULL, source_id uuid NOT NULL,
    order_id uuid, order_line integer, benefit_line integer NOT NULL CHECK(benefit_line>0),
    CHECK((order_id IS NULL)=(order_line IS NULL)), CHECK((source_kind='order')=(order_id IS NOT NULL)),
    grant_nanos bigint NOT NULL CHECK(grant_nanos>0), used_nanos bigint NOT NULL DEFAULT 0 CHECK(used_nanos>=0),
    held_nanos bigint NOT NULL DEFAULT 0 CHECK(held_nanos>=0),
    refund_held_nanos bigint NOT NULL DEFAULT 0 CHECK(refund_held_nanos>=0),
    refunded_nanos bigint NOT NULL DEFAULT 0 CHECK(refunded_nanos>=0),
    disputed_nanos bigint NOT NULL DEFAULT 0 CHECK(disputed_nanos>=0), expires_at timestamptz,
    CHECK(used_nanos::numeric+held_nanos+refund_held_nanos+refunded_nanos+disputed_nanos<=grant_nanos),
    PRIMARY KEY(tenant_id,lot_id), UNIQUE(tenant_id,source_kind,source_id,benefit_line),
    UNIQUE(tenant_id,order_id,order_line,benefit_line),
    FOREIGN KEY(tenant_id,order_id,order_line) REFERENCES order_lines
);
CREATE TABLE allocations (
    tenant_id uuid, request_id uuid, lot_id uuid, amount_nanos bigint NOT NULL CHECK(amount_nanos>0),
    PRIMARY KEY(tenant_id,request_id,lot_id), FOREIGN KEY(tenant_id,request_id) REFERENCES retail_holds(tenant_id,request_id),
    FOREIGN KEY(tenant_id,lot_id) REFERENCES entitlement_lots
);
CREATE TABLE merchants (
    environment text CHECK(environment IN ('sandbox','production')), channel text CHECK(channel IN ('wechat','alipay','card')),
    merchant_ref text, app_ref text NOT NULL, PRIMARY KEY(environment,channel,merchant_ref)
);
-- Different channels may each accept a real payment for one order. Freeze
-- exactly one approved merchant per offered channel in the creation transaction.
CREATE TABLE order_merchants (
    tenant_id uuid, order_id uuid, environment text NOT NULL, channel text, merchant_ref text NOT NULL,
    PRIMARY KEY(tenant_id,order_id,channel),
    UNIQUE(tenant_id,order_id,environment,channel,merchant_ref),
    FOREIGN KEY(tenant_id,order_id,environment) REFERENCES orders(tenant_id,order_id,environment),
    FOREIGN KEY(environment,channel,merchant_ref) REFERENCES merchants
);
CREATE FUNCTION check_order_creation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS(SELECT FROM orders WHERE tenant_id=NEW.tenant_id AND order_id=NEW.order_id
                  AND created_xid=pg_current_xact_id()) THEN
        RAISE EXCEPTION 'order snapshot closed' USING ERRCODE='23514',CONSTRAINT=TG_NAME;
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER merchant_at_creation BEFORE INSERT ON order_merchants
    FOR EACH ROW EXECUTE FUNCTION check_order_creation();
-- Check new rows only. A duplicate line ignored by ON CONFLICT adds no benefit.
CREATE TRIGGER line_at_creation AFTER INSERT ON order_lines
    FOR EACH ROW EXECUTE FUNCTION check_order_creation();
CREATE TABLE payment_attempts (
    tenant_id uuid, order_id uuid NOT NULL, payment_attempt_id uuid, state text NOT NULL,
    environment text NOT NULL, channel text NOT NULL, merchant_ref text NOT NULL, merchant_trade_no text NOT NULL,
    PRIMARY KEY(tenant_id,payment_attempt_id), FOREIGN KEY(tenant_id,order_id) REFERENCES orders,
    CONSTRAINT attempt_merchant FOREIGN KEY(tenant_id,order_id,environment,channel,merchant_ref)
        REFERENCES order_merchants(tenant_id,order_id,environment,channel,merchant_ref),
    UNIQUE(environment,channel,merchant_ref,merchant_trade_no),
    UNIQUE(tenant_id,order_id,payment_attempt_id,environment,channel,merchant_ref)
);
-- A trusted server can create the order and its first attempt atomically.
-- After that transaction, checkout can only use a preselected channel.
CREATE FUNCTION bind_checkout() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO order_merchants(tenant_id,order_id,environment,channel,merchant_ref)
    SELECT tenant_id,order_id,NEW.environment,NEW.channel,NEW.merchant_ref FROM orders
    WHERE tenant_id=NEW.tenant_id AND order_id=NEW.order_id AND created_xid=pg_current_xact_id()
    ON CONFLICT (tenant_id,order_id,channel) DO NOTHING;
    RETURN NEW;
END $$;
CREATE TRIGGER bind_checkout BEFORE INSERT ON payment_attempts FOR EACH ROW EXECUTE FUNCTION bind_checkout();
CREATE TRIGGER attempt_snapshot BEFORE UPDATE ON payment_attempts FOR EACH ROW
    WHEN ((NEW.tenant_id,NEW.order_id,NEW.payment_attempt_id,NEW.environment,NEW.channel,NEW.merchant_ref,NEW.merchant_trade_no)
      IS DISTINCT FROM
          (OLD.tenant_id,OLD.order_id,OLD.payment_attempt_id,OLD.environment,OLD.channel,OLD.merchant_ref,OLD.merchant_trade_no))
    EXECUTE FUNCTION immutable_record();
CREATE TRIGGER retain_attempt BEFORE DELETE ON payment_attempts FOR EACH ROW EXECUTE FUNCTION immutable_record();
-- No tenant until the verified facts have been reconciled against an order.
CREATE TABLE callback_inbox (
    inbox_id uuid PRIMARY KEY, environment text NOT NULL, channel text NOT NULL, merchant_ref text NOT NULL,
    provider_event_id text CHECK(provider_event_id<>''), raw_digest bytea NOT NULL CHECK(length(raw_digest)=32),
    received_at timestamptz NOT NULL DEFAULT now(), state text NOT NULL DEFAULT 'received',
    FOREIGN KEY(environment,channel,merchant_ref) REFERENCES merchants,
    UNIQUE(environment,channel,merchant_ref,provider_event_id)
);
CREATE UNIQUE INDEX callback_without_id ON callback_inbox(environment,channel,merchant_ref,raw_digest)
    WHERE provider_event_id IS NULL;
ALTER TABLE outbox_v1
    ADD COLUMN order_ref uuid GENERATED ALWAYS AS (CASE WHEN aggregate_type='order' THEN aggregate_id END) STORED,
    ADD COLUMN inbox_ref uuid GENERATED ALWAYS AS (CASE WHEN aggregate_type='inbox' THEN aggregate_id END) STORED,
    ADD CONSTRAINT event_order FOREIGN KEY(tenant_id,order_ref) REFERENCES orders,
    ADD CONSTRAINT event_inbox FOREIGN KEY(inbox_ref) REFERENCES callback_inbox;
CREATE TABLE captured_payments (
    tenant_id uuid, payment_id uuid, order_id uuid NOT NULL, payment_attempt_id uuid NOT NULL,
    environment text NOT NULL, channel text NOT NULL, merchant_ref text NOT NULL, provider_transaction_id text NOT NULL,
    amount_minor bigint NOT NULL, currency text NOT NULL,
    disposition text NOT NULL CHECK(disposition IN ('primary','suspense','returned')),
    PRIMARY KEY(tenant_id,payment_id), UNIQUE(environment,channel,merchant_ref,provider_transaction_id),
    UNIQUE(tenant_id,payment_id,environment,channel,merchant_ref),
    FOREIGN KEY(tenant_id,order_id,amount_minor,currency) REFERENCES orders(tenant_id,order_id,amount_minor,currency),
    FOREIGN KEY(tenant_id,order_id,payment_attempt_id,environment,channel,merchant_ref)
        REFERENCES payment_attempts(tenant_id,order_id,payment_attempt_id,environment,channel,merchant_ref)
);
CREATE UNIQUE INDEX one_fulfillment ON captured_payments(tenant_id,order_id) WHERE disposition='primary';
-- A disposition may evolve, but even a complete, FK-valid replacement of
-- the parent tuple must not move a confirmed payment or reuse its identity.
CREATE TRIGGER capture_snapshot BEFORE UPDATE ON captured_payments FOR EACH ROW
    WHEN ((NEW.tenant_id,NEW.payment_id,NEW.order_id,NEW.payment_attempt_id,NEW.environment,NEW.channel,
           NEW.merchant_ref,NEW.provider_transaction_id,NEW.amount_minor,NEW.currency)
      IS DISTINCT FROM
          (OLD.tenant_id,OLD.payment_id,OLD.order_id,OLD.payment_attempt_id,OLD.environment,OLD.channel,
           OLD.merchant_ref,OLD.provider_transaction_id,OLD.amount_minor,OLD.currency))
    EXECUTE FUNCTION immutable_record();
CREATE TRIGGER retain_capture BEFORE DELETE ON captured_payments FOR EACH ROW EXECUTE FUNCTION immutable_record();
CREATE TABLE refunds (
    tenant_id uuid, refund_id uuid, payment_id uuid NOT NULL, refund_no text NOT NULL,
    environment text NOT NULL, channel text NOT NULL, merchant_ref text NOT NULL, state text NOT NULL,
    amount_minor bigint NOT NULL CHECK(amount_minor>0), PRIMARY KEY(tenant_id,refund_id),
    UNIQUE(environment,channel,merchant_ref,refund_no),
    FOREIGN KEY(tenant_id,payment_id,environment,channel,merchant_ref)
        REFERENCES captured_payments(tenant_id,payment_id,environment,channel,merchant_ref)
);
CREATE TABLE disputes (
    tenant_id uuid NOT NULL, payment_id uuid NOT NULL, provider_case_id text,
    environment text, channel text, merchant_ref text, state text NOT NULL,
    revision bigint CHECK(revision>0), amount_minor bigint NOT NULL CHECK(amount_minor>0),
    PRIMARY KEY(environment,channel,merchant_ref,provider_case_id,revision),
    FOREIGN KEY(tenant_id,payment_id,environment,channel,merchant_ref)
        REFERENCES captured_payments(tenant_id,payment_id,environment,channel,merchant_ref)
);
CREATE TABLE settlements (
    tenant_id uuid NOT NULL, payment_id uuid NOT NULL, environment text, channel text, merchant_ref text,
    batch_ref text, line_ref text, gross_minor bigint NOT NULL, fee_minor bigint NOT NULL,
    net_minor bigint NOT NULL CHECK(net_minor=gross_minor::numeric-fee_minor), currency text NOT NULL CHECK(currency='CNY'),
    PRIMARY KEY(environment,channel,merchant_ref,batch_ref,line_ref),
    FOREIGN KEY(tenant_id,payment_id,environment,channel,merchant_ref)
        REFERENCES captured_payments(tenant_id,payment_id,environment,channel,merchant_ref)
);
CREATE TABLE reconciliation_issues (
    issue_id uuid PRIMARY KEY, tenant_id uuid NOT NULL, payment_id uuid NOT NULL, reason text NOT NULL, state text NOT NULL,
    FOREIGN KEY(tenant_id,payment_id) REFERENCES captured_payments
);
CREATE TABLE invoices (
    tenant_id uuid REFERENCES tenants, invoice_id uuid, period date NOT NULL, state text NOT NULL, original_invoice_id uuid,
    CHECK(original_invoice_id<>invoice_id), PRIMARY KEY(tenant_id,invoice_id),
    FOREIGN KEY(tenant_id,original_invoice_id) REFERENCES invoices
);
CREATE TABLE invoice_allocations (
    tenant_id uuid, invoice_id uuid, order_id uuid, amount_minor bigint NOT NULL CHECK(amount_minor>0),
    PRIMARY KEY(tenant_id,invoice_id,order_id), FOREIGN KEY(tenant_id,order_id) REFERENCES orders,
    FOREIGN KEY(tenant_id,invoice_id) REFERENCES invoices
);
CREATE FUNCTION check_invoice() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE total bigint;
BEGIN
    -- Serialize against a real tuple write, as for scheduled prices. On an
    -- old snapshot the second transaction aborts before it can use a stale sum.
    UPDATE orders SET payment_status=payment_status
        WHERE tenant_id=NEW.tenant_id AND order_id=NEW.order_id AND payment_status='PAID'
        RETURNING amount_minor INTO STRICT total;
    IF NEW.amount_minor + (SELECT coalesce(sum(amount_minor),0) FROM invoice_allocations
        WHERE tenant_id=NEW.tenant_id AND order_id=NEW.order_id)>total THEN
        RAISE EXCEPTION 'invoice exceeds paid amount' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER invoice_cap BEFORE INSERT ON invoice_allocations FOR EACH ROW EXECUTE FUNCTION check_invoice();
