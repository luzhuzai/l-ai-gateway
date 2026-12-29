package g22_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// The second transaction must actually wait for the first. After a serialization
// error, a fresh transaction must still reject the conflicting business fact.
func raceCommercialWrites(t *testing.T, f *fixture, level pgx.TxIsoLevel, insert, code string) {
	t.Helper()
	peer := f.peer(t)
	opts := pgx.TxOptions{IsoLevel: level}
	first, err := f.db.BeginTx(f.ctx, opts)
	check(t, err)
	defer first.Rollback(f.ctx)
	second, err := peer.BeginTx(f.ctx, opts)
	check(t, err)
	defer second.Rollback(f.ctx)
	tag, err := first.Exec(f.ctx, insert, 1)
	check(t, err)
	if tag.RowsAffected() != 1 {
		t.Fatal("missing first write")
	}
	err = commitAhead(t, f, first, peer, func(ctx context.Context) error {
		tag, err := second.Exec(ctx, insert, 2)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errors.New("missing second write")
		}
		return second.Commit(ctx)
	})
	var pg *pgconn.PgError
	if err == nil {
		t.Fatal("conflicting writes both committed")
	}
	if !errors.As(err, &pg) || (pg.Code != code && (level == pgx.ReadCommitted || pg.Code != "40001")) {
		check(t, err)
	}
	t.Logf("second write rejected with %s", pg.Code)
	if err = second.Rollback(f.ctx); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
		check(t, err)
	}
	// Repeat at the same isolation level with a new snapshot.
	retry, err := peer.BeginTx(f.ctx, opts)
	check(t, err)
	defer retry.Rollback(f.ctx)
	_, err = retry.Exec(f.ctx, insert, 2)
	if !errors.As(err, &pg) || pg.Code != code {
		check(t, err)
		t.Fatal("fresh snapshot did not reject conflicting write")
	}
}

func TestV61PriceSchedule(t *testing.T) {
	for _, level := range []pgx.TxIsoLevel{pgx.ReadCommitted, pgx.RepeatableRead, pgx.Serializable} {
		t.Run(string(level), func(t *testing.T) {
			f := ledger(t)
			f.upgrade(t)
			f.exec(t, `INSERT INTO approvals SELECT gen_random_uuid(),NULL,gen_random_uuid(),gen_random_uuid(),
 'price.publish','text',n,sha256(convert_to('fixture'||n::text,'UTF8')),now()+interval '1 hour',now()
 FROM generate_series(1,3) a(n)`)
			const price = `INSERT INTO retail_prices SELECT 'c1','text','price-'||target_version,'meter',
 20000000000*target_version,60000000000,'CNY','ceil','local','t1','d1',
 '2035-01-01 00:00:00Z'::timestamptz + CASE WHEN target_version=3 THEN interval '1 day' ELSE interval '0' END,
 '2035-01-02 00:00:00Z'::timestamptz + CASE WHEN target_version=3 THEN interval '1 day' ELSE interval '0' END,
 approval_id FROM approvals WHERE target_version=$1`
			// The serialization point must already exist before we scan intervals.
			f.reject(t, "23503", "price_head_required", price, 1)
			f.exec(t, "INSERT INTO price_heads VALUES('c1','text',NULL,1)")
			raceCommercialWrites(t, f, level, price, "23P01")
			// Adjacent half-open intervals are legal. Scheduling is not activation.
			f.exec(t, price, 3)
			f.assert(t, `SELECT count(*)=2 AND min(valid_to)=max(valid_from)
 AND (SELECT revision=1 AND active_version IS NULL FROM price_heads) FROM retail_prices`)
			f.upgrade(t)
		})
	}
}

const orderSeed = `INSERT INTO tenants VALUES(gen_random_uuid(),'buyer');
 INSERT INTO offers VALUES ('a','v1',100,'CNY'),('b','v2',100,'CNY'),('a','v2',200,'CNY');
 INSERT INTO merchants VALUES ('sandbox','card','one','app-1'),('sandbox','card','two','app-2'),
 ('production','card','one','app-prod'),('sandbox','wechat','three','app-3'),('sandbox','alipay','four','app-4');
 INSERT INTO orders SELECT tenant_id,gen_random_uuid(),'a','v1',100,'CNY','OPEN','PENDING' FROM tenants;
 INSERT INTO order_lines SELECT tenant_id,order_id,1,'benefit-a' FROM orders;`

const paidOrder = orderSeed + `
 INSERT INTO payment_attempts SELECT tenant_id,order_id,gen_random_uuid(),'paid','sandbox','card','one','tx1' FROM orders;
 INSERT INTO captured_payments SELECT tenant_id,gen_random_uuid(),order_id,payment_attempt_id,environment,channel,
 merchant_ref,'receipt',100,'CNY','primary' FROM payment_attempts;
 UPDATE orders SET payment_status='PAID',fulfillment_status='GRANTED';`

func TestV61InvoiceLimit(t *testing.T) {
	for _, level := range []pgx.TxIsoLevel{pgx.ReadCommitted, pgx.RepeatableRead, pgx.Serializable} {
		t.Run(string(level), func(t *testing.T) {
			f := ledger(t)
			f.upgrade(t)
			f.exec(t, paidOrder+`INSERT INTO invoices SELECT tenant_id,gen_random_uuid(),current_date,'PENDING',NULL
 FROM tenants CROSS JOIN generate_series(1,3)`)
			const allocate = `INSERT INTO invoice_allocations SELECT tenant_id,invoice_id,order_id,60
 FROM orders JOIN invoices USING(tenant_id) ORDER BY invoice_id LIMIT 1 OFFSET ($1::int-1)`
			raceCommercialWrites(t, f, level, allocate, "23514")
			f.assert(t, `SELECT count(*)=1 AND sum(amount_minor)=60 FROM invoice_allocations`)
			// An allocation that rolled back must not consume capacity.
			f.exec(t, `BEGIN; INSERT INTO invoice_allocations SELECT tenant_id,invoice_id,order_id,40
 FROM orders JOIN invoices USING(tenant_id) ORDER BY invoice_id LIMIT 1 OFFSET 1; ROLLBACK`)
			f.exec(t, `INSERT INTO invoice_allocations SELECT tenant_id,invoice_id,order_id,40
 FROM orders JOIN invoices USING(tenant_id) ORDER BY invoice_id LIMIT 1 OFFSET 2`)
			f.reject(t, "23514", "", allocate, 2)
			f.assert(t, `SELECT count(*)=2 AND sum(a.amount_minor)=100 AND max(p.amount_minor)=100
 FROM invoice_allocations a JOIN captured_payments p USING(tenant_id,order_id) WHERE disposition='primary'`)
			f.upgrade(t)
		})
	}
}

func TestV62OrderSnapshot(t *testing.T) {
	f := ledger(t)
	f.upgrade(t)
	f.exec(t, paidOrder)
	f.reject(t, "23514", "immutable_record", "UPDATE orders SET sku='b',offer_version='v2'")
	f.reject(t, "23514", "immutable_record", "UPDATE orders SET amount_minor=200,offer_version='v2'")
	f.reject(t, "23514", "immutable_record", "UPDATE orders SET currency='USD'")
	f.reject(t, "23514", "immutable_record", "DELETE FROM orders")
	f.exec(t, "UPDATE orders SET fulfillment_status='HELD'")
	f.assert(t, `SELECT count(*)=1 FROM orders JOIN order_lines USING(tenant_id,order_id)
 JOIN captured_payments USING(tenant_id,order_id,amount_minor,currency)
 WHERE sku='a' AND offer_version='v1' AND amount_minor=100 AND currency='CNY'
 AND payment_status='PAID' AND fulfillment_status='HELD' AND benefit='benefit-a' AND disposition='primary'`)
	f.upgrade(t)
}

func TestV62OrderMerchant(t *testing.T) {
	f := ledger(t)
	f.upgrade(t)
	f.exec(t, orderSeed+`
 INSERT INTO payment_attempts SELECT tenant_id,order_id,gen_random_uuid(),'closed','sandbox','card','one','tx1' FROM orders;`)
	const checkout = `INSERT INTO payment_attempts SELECT tenant_id,order_id,gen_random_uuid(),'open',$1,$2,$3,'tx2' FROM orders`
	f.reject(t, "23503", "attempt_merchant", checkout, "sandbox", "card", "two")
	f.reject(t, "23503", "attempt_merchant", checkout, "production", "card", "one")
	f.reject(t, "23503", "attempt_merchant", checkout, "sandbox", "wechat", "three")
	f.exec(t, checkout, "sandbox", "card", "one")
	f.assert(t, "SELECT count(*)=2 AND bool_and(merchant_ref='one') FROM payment_attempts")
	f.reject(t, "23514", "immutable_record", "UPDATE payment_attempts SET merchant_ref='two'")
	f.reject(t, "23514", "immutable_record", "UPDATE merchants SET app_ref='replacement'")
	f.upgrade(t)
}

// G36 may offer multiple channels on one order. Bind the server-approved
// merchants before returning 201, even when checkout starts much later.
func TestV62OrderChannels(t *testing.T) {
	f := ledger(t)
	f.upgrade(t)
	f.exec(t, orderSeed+`
 INSERT INTO order_merchants(tenant_id,order_id,environment,channel,merchant_ref)
 SELECT tenant_id,order_id,environment,channel,merchant_ref FROM orders JOIN merchants USING(environment)
 WHERE merchant_ref IN ('one','three')`)
	f.reject(t, "23514", "immutable_record", "UPDATE orders SET environment='production'")
	f.reject(t, "23514", "immutable_record", "UPDATE orders SET created_xid=pg_current_xact_id()")
	f.reject(t, "23514", "immutable_record", "UPDATE order_merchants SET merchant_ref='two' WHERE channel='card'")
	f.reject(t, "23514", "immutable_record", "DELETE FROM order_merchants")
	f.exec(t, "BEGIN; UPDATE orders SET fulfillment_status='HELD'")
	f.reject(t, "23514", "merchant_at_creation", `INSERT INTO order_merchants
 SELECT tenant_id,order_id,'sandbox','alipay','four' FROM orders`)
	f.exec(t, "ROLLBACK")
	f.reject(t, "23503", "attempt_merchant", `INSERT INTO payment_attempts
 SELECT tenant_id,order_id,gen_random_uuid(),'open','sandbox','card','two','wrong' FROM orders`)
	f.exec(t, `INSERT INTO payment_attempts SELECT tenant_id,order_id,gen_random_uuid(),'open',environment,
 channel,merchant_ref,'txn-'||channel FROM order_merchants;
 UPDATE payment_attempts SET state='paid';
 INSERT INTO captured_payments SELECT tenant_id,gen_random_uuid(),order_id,payment_attempt_id,environment,channel,
 merchant_ref,'receipt-'||channel,100,'CNY',CASE WHEN channel='card' THEN 'primary' ELSE 'suspense' END
 FROM payment_attempts;`)
	f.reject(t, "23505", "one_fulfillment", "UPDATE captured_payments SET disposition='primary' WHERE disposition='suspense'")
	f.assert(t, `SELECT count(*)=2 AND count(DISTINCT channel)=2 AND count(*) FILTER(WHERE disposition='primary')=1
 AND count(*) FILTER(WHERE disposition='suspense')=1 AND NOT EXISTS(SELECT FROM entitlement_lots)
 AND NOT EXISTS(SELECT FROM journal_entries) FROM captured_payments`)
	f.assert(t, `SELECT count(*)=9 AND bool_and(NOT has_any_column_privilege(rolname,'order_merchants','INSERT,UPDATE')
 AND NOT has_table_privilege(rolname,'order_merchants','DELETE,TRUNCATE'))
 FROM pg_roles WHERE starts_with(rolname,current_schema()||'_p2_')`)
	f.upgrade(t)
}

func TestV62OrderMerchantScope(t *testing.T) {
	f := ledger(t)
	f.upgrade(t)
	f.exec(t, `INSERT INTO tenants VALUES($1,'one'),($2,'two')`, tenant, other)
	f.exec(t, `INSERT INTO offers VALUES ('a','v1',100,'CNY');
 INSERT INTO merchants VALUES ('sandbox','card','one','app-1'),('sandbox','card','two','app-2');`)
	f.exec(t, "BEGIN")
	f.exec(t, `INSERT INTO orders SELECT tenant_id,$1,'a','v1',100,'CNY','OPEN','PENDING' FROM tenants`, project)
	f.exec(t, `INSERT INTO order_merchants
 SELECT tenant_id,order_id,environment,'card',name FROM orders JOIN tenants USING(tenant_id)`)
	f.exec(t, "COMMIT")
	const attempts = `INSERT INTO payment_attempts
 SELECT o.tenant_id,o.order_id,gen_random_uuid(),'open',o.environment,'card',m.merchant_ref,'trade'
 FROM orders o JOIN order_merchants m ON o.order_id=m.order_id AND (o.tenant_id=m.tenant_id)=$1`
	f.reject(t, "23503", "attempt_merchant", attempts, false)
	f.exec(t, attempts, true)
	f.assert(t, `SELECT count(*)=2 AND count(DISTINCT order_id)=1 AND bool_and(merchant_ref=name)
 AND NOT EXISTS(SELECT FROM captured_payments) FROM payment_attempts JOIN tenants USING(tenant_id)`)
	f.upgrade(t)
}

// Both orders are valid parents, including their amount and merchant. A
// composite FK alone cannot distinguish a reassignment from an original receipt.
func TestV62ReceiptSnapshot(t *testing.T) {
	f := ledger(t)
	f.upgrade(t)
	f.exec(t, paidOrder)
	f.exec(t, `INSERT INTO tenants VALUES(gen_random_uuid(),'other');
 INSERT INTO orders SELECT tenant_id,gen_random_uuid(),'a','v1',100,'CNY','OPEN','PENDING' FROM tenants WHERE name='other';
 INSERT INTO order_lines SELECT tenant_id,order_id,1,'benefit-a' FROM orders WHERE payment_status='OPEN';
 INSERT INTO payment_attempts SELECT tenant_id,order_id,gen_random_uuid(),'open','sandbox','card','one','tx2'
 FROM orders WHERE payment_status='OPEN'`)
	f.reject(t, "23514", "immutable_record", `UPDATE captured_payments SET
 (tenant_id,order_id,payment_attempt_id)=(SELECT tenant_id,order_id,payment_attempt_id
 FROM payment_attempts WHERE merchant_trade_no='tx2')`)
	f.reject(t, "23514", "immutable_record", "UPDATE captured_payments SET payment_id=gen_random_uuid()")
	f.reject(t, "23514", "immutable_record", "UPDATE captured_payments SET provider_transaction_id='other'")
	f.reject(t, "23514", "immutable_record", "DELETE FROM captured_payments")
	f.upgrade(t)
	f.exec(t, `BEGIN; SELECT set_config('lai.tenant',tenant_id::text,true) FROM tenants WHERE name='other';
 SET LOCAL ROLE `+f.schema+"_p2_fulfill")
	f.assert(t, "SELECT (SELECT count(*)=1 FROM orders) AND NOT EXISTS(SELECT FROM captured_payments)")
	f.exec(t, "COMMIT")
	f.assert(t, `SELECT count(*)=1 FROM captured_payments JOIN payment_attempts USING(tenant_id,order_id,payment_attempt_id)
 JOIN orders USING(tenant_id,order_id) JOIN tenants USING(tenant_id)
 WHERE name='buyer' AND payment_status='PAID' AND merchant_trade_no='tx1'
 AND provider_transaction_id='receipt' AND disposition='primary'`)
	// A distinct receipt can still be recorded and its suspense resolved.
	f.exec(t, `INSERT INTO payment_attempts SELECT tenant_id,order_id,gen_random_uuid(),'paid','sandbox','card','one','tx3'
 FROM orders WHERE payment_status='PAID';
 INSERT INTO captured_payments SELECT tenant_id,gen_random_uuid(),order_id,payment_attempt_id,
 environment,channel,merchant_ref,'excess',100,'CNY','suspense' FROM payment_attempts WHERE merchant_trade_no='tx3';
 UPDATE captured_payments SET disposition='returned' WHERE disposition='suspense'`)
	f.assert(t, `SELECT count(*)=2 AND count(*) FILTER(WHERE disposition='primary')=1
 AND count(*) FILTER(WHERE disposition='returned')=1 FROM captured_payments`)
}

func TestV62HoldSnapshot(t *testing.T) {
	f, _, _, _ := claimFixture(t)
	f.exec(t, `INSERT INTO price_heads VALUES('c1','text',NULL,1);
 INSERT INTO approvals SELECT gen_random_uuid(),NULL,gen_random_uuid(),gen_random_uuid(),'price.publish','text',
 n,sha256('fixture'),now()+interval '1 hour',now() FROM generate_series(1,2) a(n);
 INSERT INTO retail_prices SELECT 'c1','text','p'||target_version,'tokens-v1',20000000000*target_version,
 60000000000,'CNY','ceil','local','t1','d1',now()+(target_version-1.5)*interval '1 day',
 now()+(target_version-0.5)*interval '1 day',approval_id FROM approvals;
 UPDATE price_heads SET active_version='p1';
 INSERT INTO retail_holds(tenant_id,project_id,principal_id,request_id,contract_version,model,price_version,upper_nanos,state)
 SELECT tenant_id,project_id,principal_id,request_id,'c1','text','p1',50000000,'HELD' FROM request_admissions`)
	f.reject(t, "23514", "immutable_record", "UPDATE retail_holds SET state='PENDING',upper_nanos=70000000")
	f.exec(t, "UPDATE retail_holds SET state='PENDING'")
	f.reject(t, "23514", "immutable_record", "UPDATE retail_holds SET price_version='p2',upper_nanos=70000000")
	f.reject(t, "23514", "immutable_record", "UPDATE retail_holds SET price_version='p2'")
	f.reject(t, "23514", "immutable_record", "UPDATE retail_holds SET upper_nanos=40000000")
	f.reject(t, "23514", "immutable_record", "DELETE FROM retail_holds")
	f.upgrade(t)
	f.exec(t, `BEGIN; SELECT set_config('lai.tenant',tenant_id::text,true),set_config('lai.project',project_id::text,true),
 set_config('lai.principal',principal_id::text,true) FROM request_admissions; SET LOCAL ROLE `+f.schema+"_p2_billing")
	f.assert(t, `SELECT count(*)=1 AND bool_and(state='PENDING' AND price_version='p1' AND upper_nanos=50000000
 AND currency='CNY' AND settled_nanos IS NULL) FROM customer_usage`)
	f.exec(t, "COMMIT")
	// Exercise the settlement columns only. This fixture does not post a charge.
	f.exec(t, "UPDATE retail_holds SET state='SETTLED',settled_nanos=32000000")
	f.reject(t, "23514", "immutable_record", "UPDATE retail_holds SET upper_nanos=70000000")
	f.assert(t, `SELECT count(*)=1 AND bool_and(price_version='p1' AND upper_nanos=50000000 AND settled_nanos=32000000)
 AND NOT EXISTS(SELECT FROM journal_entries) FROM retail_holds`)
	f.assert(t, `SELECT count(*)=2 AND bool_and(reserved_nanos=8000000 AND charged_nanos IS NULL) FROM v1_request_cost`)
	f.reconcile(t)
}

func TestV62OrderLineSnapshot(t *testing.T) {
	f := ledger(t)
	f.upgrade(t)
	f.exec(t, paidOrder)
	f.exec(t, `INSERT INTO order_lines SELECT * FROM order_lines ON CONFLICT DO NOTHING`)
	const appendLine = `INSERT INTO order_lines SELECT tenant_id,order_id,3,'benefit-a' FROM orders WHERE payment_status=$1`
	f.reject(t, "23514", "line_at_creation", appendLine, "PAID")
	f.reject(t, "23503", "order_lines_tenant_id_order_id_fkey",
		`INSERT INTO order_lines SELECT gen_random_uuid(),order_id,1,'benefit-a' FROM orders`)
	// Multiple lines are valid within creation. Even an OPEN order is closed
	// to new lines after commit, including after a write to the parent row.
	f.exec(t, `INSERT INTO orders SELECT tenant_id,gen_random_uuid(),'b','v2',100,'CNY','OPEN','PENDING' FROM tenants;
 INSERT INTO order_lines SELECT tenant_id,order_id,n,'benefit-'||n FROM orders CROSS JOIN generate_series(1,2) a(n)
 WHERE payment_status='OPEN'`)
	f.exec(t, "BEGIN; UPDATE orders SET fulfillment_status='HELD' WHERE payment_status='OPEN'")
	f.reject(t, "23514", "line_at_creation", appendLine, "OPEN")
	f.exec(t, "ROLLBACK")
	f.reject(t, "23514", "immutable_record", "UPDATE order_lines SET benefit='extra'")
	f.reject(t, "23514", "immutable_record", "DELETE FROM order_lines")
	f.upgrade(t)
	f.assert(t, `SELECT count(*)=3 AND count(*) FILTER(WHERE payment_status='PAID' AND fulfillment_status='GRANTED')=1
 AND count(*) FILTER(WHERE payment_status='OPEN')=2 AND (SELECT count(*)=1 AND sum(amount_minor)=100 FROM captured_payments)
 AND NOT EXISTS(SELECT FROM entitlement_lots) FROM order_lines JOIN orders USING(tenant_id,order_id)`)
}
