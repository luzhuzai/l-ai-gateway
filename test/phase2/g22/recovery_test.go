package g22_test

import (
	"errors"
	"strings"
	"testing"

	migrate "github.com/luzhuzai/l-ai-gateway/migrations/phase2"
)

func installRecovery(t *testing.T, f *fixture) {
	t.Helper()
	worker := f.schema + "_reconciler"
	f.exec(t, "CREATE ROLE "+worker+" NOLOGIN")
	f.role = worker
	f.exec(t, "GRANT USAGE ON SCHEMA "+f.schema+" TO "+worker)
	f.exec(t, strings.ReplaceAll(file(t, "migrations/runtime.sql"), `:"ledger_role"`, worker))
	f.exec(t, "REVOKE INSERT ON gateway_requests,attempts FROM "+worker)
	f.exec(t, strings.ReplaceAll(file(t, "internal/store/recovery/queues.sql"), `:"worker_role"`, worker))
}

func TestV61RecoveryQueues(t *testing.T) {
	for _, order := range []string{"before", "after"} {
		t.Run(order, func(t *testing.T) {
			f := ledger(t)
			f.exec(t, history)
			f.exec(t, `UPDATE attempts SET status='SENDING';
				UPDATE attempts SET status='UNKNOWN',billing_status='PENDING',ledger_event_id=gen_random_uuid();
				UPDATE gateway_requests SET status='UNKNOWN'`)
			f.reconcile(t)
			if order == "after" {
				f.upgrade(t)
			}
			installRecovery(t, f)
			f.exec(t, "SET ROLE "+f.role)
			f.exec(t, `INSERT INTO recovery_events(event_id,payload)
				SELECT event_id,jsonb_build_object('event_id',event_id) FROM outbox ORDER BY event_id LIMIT 1;
				INSERT INTO recovery_reviews(review_id,payload)
				VALUES(sha256('review'),jsonb_build_object('reason','aggregate','bill',1))`)
			f.exec(t, "RESET ROLE")
			const queues = `SELECT jsonb_build_array(to_jsonb(e),to_jsonb(r)) FROM recovery_events e CROSS JOIN recovery_reviews r`
			f.exec(t, "CREATE TEMP TABLE original_queues AS "+queues)
			f.upgrade(t)
			f.upgrade(t)
			f.assert(t, "SELECT recovery_worker=$1 FROM phase2_migrations", f.role)
			f.assert(t, "SELECT ("+queues+") IS NOT DISTINCT FROM (SELECT * FROM original_queues)")
			f.assert(t, `SELECT count(*)=2 AND bool_and(billing_status='PENDING' AND reserved_nanos=8000000)
				AND (SELECT count(*)=4 AND bool_and(held_nanos=8000000 AND spent_nanos=0) FROM budget_accounts)
				AND (SELECT count(*)=2 AND bool_and(origin='legacy_internal') FROM request_origins)
				AND NOT EXISTS(SELECT FROM retail_holds) FROM attempts`)
			f.reconcile(t)
		})
	}
}

func TestV61RecoveryDrift(t *testing.T) {
	for _, tc := range []struct {
		name, drift string
		installed   bool
	}{
		{"partial", "DROP TABLE recovery_reviews", false},
		{"column", "ALTER TABLE recovery_reviews ALTER COLUMN payload DROP NOT NULL", false},
		{"check", "ALTER TABLE recovery_reviews DROP CONSTRAINT recovery_reviews_payload_check", false},
		{"foreign_key", "ALTER TABLE recovery_events DROP CONSTRAINT recovery_events_event_id_fkey", false},
		{"unlogged", "ALTER TABLE recovery_reviews SET UNLOGGED", false},
		{"public", "GRANT SELECT ON recovery_events TO PUBLIC", false},
		{"owner", "REVOKE DELETE ON recovery_reviews FROM CURRENT_USER", false},
		{"grant_option", "GRANT SELECT ON recovery_events TO WORKER WITH GRANT OPTION", false},
		{"worker_privilege", "ALTER ROLE WORKER BYPASSRLS", false},
		{"wrong_grant", "GRANT UPDATE ON recovery_reviews TO WORKER", false},
		{"missing_insert", "REVOKE INSERT(payload) ON recovery_events FROM WORKER", false},
		{"outbox", "REVOKE UPDATE(published_at) ON outbox FROM WORKER", false},
		{"send", "GRANT INSERT ON attempts TO WORKER", false},
		{"unknown", "CREATE TABLE recovery_other (id bigint)", false},
		{"lost_queues", "DROP TABLE recovery_events,recovery_reviews", true},
		{"worker_changed", "UPDATE phase2_migrations SET recovery_worker='unrecognized'", true},
		{"index", "DROP INDEX recovery_reviews_order", true},
		{"extra_grant", "GRANT INSERT(received_at) ON recovery_events TO WORKER", true},
		{"unknown_view", "CREATE VIEW recovery_other AS SELECT 1", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := ledger(t)
			installRecovery(t, f)
			if tc.installed {
				f.upgrade(t)
			}
			f.exec(t, strings.ReplaceAll(tc.drift, "WORKER", f.role))
			if err := migrate.Upgrade(f.ctx, f.db, f.schema, migrate.Options{}); !errors.Is(err, migrate.ErrDrift) {
				t.Fatalf("expected drift, got %T", err)
			}
			f.assert(t, "SELECT (to_regclass('phase2_migrations') IS NOT NULL)=$1", tc.installed)
		})
	}
}
