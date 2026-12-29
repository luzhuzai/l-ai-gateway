package g22_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const issueTicket = `INSERT INTO ws_tickets(ticket_digest,tenant_id,project_id,user_id,session_id,
	context_version,origin,purpose,issued_at,expires_at)
	SELECT sha256('ticket'),$1,$2,user_id,session_id,$3,'https://console.invalid','chat',now(),now()+interval '30s'
	FROM sessions`
const consumeTicket = `SELECT tenant_id FROM consume_ws_ticket(sha256('ticket'),'https://console.invalid','chat')`
const switchTenant = `UPDATE sessions SET active_tenant_id=$1,context_version=context_version+1`

func ticketFixture(t *testing.T) *fixture {
	t.Helper()
	f := ledger(t)
	f.upgrade(t)
	f.exec(t, "INSERT INTO tenants VALUES($1,'A'),($2,'B')", tenant, other)
	f.exec(t, "INSERT INTO users(user_id,display_name) VALUES($1,'member')", principal)
	f.exec(t, "INSERT INTO tenant_memberships VALUES($1,$2),($3,$2)", tenant, principal, other)
	f.exec(t, `INSERT INTO projects(tenant_id,project_id,name,slug,environment)
		VALUES($1,$2,'one','a','sandbox'),($3,$4,'two','b','sandbox')`, tenant, project, other, principal)
	f.exec(t, `INSERT INTO sessions VALUES(gen_random_uuid(),sha256('session'),$1,1,$2,2,
		sha256('csrf'),now()+interval '1 hour',NULL)`, principal, tenant)
	return f
}

func TestV62TicketContext(t *testing.T) {
	f := ticketFixture(t)
	for _, tc := range []struct {
		name, org, projectID string
		version              int
	}{
		{"foreign_project", tenant, principal, 2},
		{"other_membership", other, principal, 2},
		{"stale_version", tenant, project, 1},
		{"future_version", tenant, project, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.exec(t, "BEGIN")
			defer f.exec(t, "ROLLBACK")
			f.reject(t, "23514", "ws_ticket_context", issueTicket, tc.org, tc.projectID, tc.version)
		})
	}
	f.exec(t, issueTicket, tenant, project, 2)
	f.reject(t, "23514", "ws_ticket_transition", "UPDATE ws_tickets SET origin='https://other.invalid',consumed_at=now()")
	f.assert(t, `SELECT NOT EXISTS(SELECT FROM consume_ws_ticket(sha256('ticket'),'https://other.invalid','chat'))`)
	f.assert(t, `SELECT NOT EXISTS(SELECT FROM consume_ws_ticket(sha256('ticket'),'https://console.invalid','other'))`)
	f.assert(t, `SELECT count(*)=1 FROM consume_ws_ticket(sha256('ticket'),'https://console.invalid','chat') w
		JOIN sessions s USING(session_id,user_id,context_version) WHERE w.tenant_id=$1 AND w.project_id=$2`, tenant, project)
	f.assert(t, "SELECT NOT EXISTS("+consumeTicket+")")
	f.reject(t, "23514", "ws_ticket_transition", "UPDATE ws_tickets SET consumed_at=NULL")
	f.reject(t, "23514", "ws_ticket_transition", "UPDATE ws_tickets SET consumed_at=now()")
	f.assert(t, "SELECT count(*)=1 AND bool_and(consumed_at>=issued_at AND consumed_at<expires_at) FROM ws_tickets")
}

func TestV62TicketRevalidation(t *testing.T) {
	for _, tc := range []struct{ name, change string }{
		{"context", "UPDATE sessions SET context_version=context_version+1"},
		{"revocation", "UPDATE sessions SET revoked_at=now()"},
		{"session_expiry", "UPDATE sessions SET expires_at=now()-interval '1 minute'"},
		{"security_version", "UPDATE users SET security_version=security_version+1"},
		{"organization", "UPDATE tenants SET disabled_at=now()"},
		{"membership", "UPDATE tenant_memberships SET disabled_at=now()"},
		{"membership_expiry", "UPDATE tenant_memberships SET expires_at=now()-interval '1 minute'"},
		{"archive", "UPDATE projects SET archived_at=now()"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := ticketFixture(t)
			f.exec(t, issueTicket, tenant, project, 2)
			f.exec(t, tc.change)
			f.reject(t, "23514", "ws_ticket_context", "UPDATE ws_tickets SET consumed_at=clock_timestamp()")
			f.assert(t, "SELECT count(*)=1 AND bool_and(consumed_at IS NULL) FROM ws_tickets")
			f.reject(t, "23514", "ws_ticket_context", issueTicket, tenant, project, 2)
		})
	}
}

func TestV62TicketSwitch(t *testing.T) {
	f := ticketFixture(t)
	f.exec(t, issueTicket, tenant, project, 2)
	f.reject(t, "23514", "immutable_record", "UPDATE sessions SET active_tenant_id=$1", other)
	f.exec(t, switchTenant, other)
	f.reject(t, "23514", "ws_ticket_context", consumeTicket)
	f.exec(t, switchTenant, tenant)
	f.reject(t, "23514", "immutable_record", "UPDATE sessions SET context_version=2")
	f.reject(t, "23514", "ws_ticket_context", consumeTicket)
	f.assert(t, "SELECT count(*)=1 AND bool_and(consumed_at IS NULL AND context_version=2) FROM ws_tickets")
}

func TestV62TicketLifetime(t *testing.T) {
	f := ticketFixture(t)
	f.assert(t, `SELECT NOT has_function_privilege($1, 'consume_ws_ticket(bytea,text,text)', 'EXECUTE')
		AND NOT has_table_privilege($1,'ws_tickets','UPDATE')`, f.schema+"_p2_console")
	expired := strings.Replace(issueTicket, "now(),now()+interval '30s'", "now()-interval '40s',now()-interval '10s'", 1)
	f.reject(t, "23514", "ws_ticket_context", expired, tenant, project, 2)
	future := strings.Replace(issueTicket, "now(),now()+interval '30s'", "now()+interval '10s',now()+interval '20s'", 1)
	f.reject(t, "23514", "ws_ticket_context", future, tenant, project, 2)
	// Seed a ticket that expired before the test without relying on a timer.
	f.exec(t, "ALTER TABLE ws_tickets DISABLE TRIGGER ws_ticket_guard")
	f.exec(t, expired, tenant, project, 2)
	f.exec(t, "ALTER TABLE ws_tickets ENABLE TRIGGER ws_ticket_guard")
	f.assert(t, "SELECT NOT EXISTS("+consumeTicket+")")
	f.reject(t, "23514", "ws_ticket_context", "UPDATE ws_tickets SET consumed_at=issued_at")
	f.assert(t, "SELECT count(*)=1 AND bool_and(consumed_at IS NULL) FROM ws_tickets")
	f.upgrade(t)
}

func TestV62TicketLocks(t *testing.T) {
	for _, order := range []string{"switch_before_issue", "switch_before_consume", "double_consume"} {
		t.Run(order, func(t *testing.T) {
			f := ticketFixture(t)
			peer := f.peer(t)
			if order != "switch_before_issue" {
				f.exec(t, issueTicket, tenant, project, 2)
			}
			first := beginProbe(t, f, peer)
			var got string
			if order == "double_consume" {
				check(t, first.QueryRow(f.ctx, consumeTicket).Scan(&got))
				if got != tenant {
					t.Fatal("wrong tenant returned")
				}
				f.reject(t, "55P03", "", "SELECT 1 FROM sessions FOR NO KEY UPDATE NOWAIT")
			} else {
				_, err := first.Exec(f.ctx, switchTenant, other)
				check(t, err)
			}
			err := commitAhead(t, f, first, f.db, func(ctx context.Context) error {
				if order == "switch_before_issue" {
					_, err := f.db.Exec(ctx, issueTicket, tenant, project, 2)
					return err
				}
				return f.db.QueryRow(ctx, consumeTicket).Scan(&got)
			})
			if order == "double_consume" {
				if !errors.Is(err, pgx.ErrNoRows) {
					t.Fatalf("second consume got %T", err)
				}
				f.assert(t, "SELECT count(*)=1 AND bool_and(consumed_at IS NOT NULL) FROM ws_tickets")
				return
			}
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.Code != "23514" || pg.ConstraintName != "ws_ticket_context" {
				t.Fatalf("switch did not invalidate operation, got %T", err)
			}
			f.assert(t, "SELECT NOT EXISTS(SELECT FROM ws_tickets WHERE consumed_at IS NOT NULL)")
		})
	}
}
