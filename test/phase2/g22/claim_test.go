package g22_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	p "github.com/luzhuzai/l-ai-gateway/internal/ports/phase2"
	migrate "github.com/luzhuzai/l-ai-gateway/migrations/phase2"
)

// PG lock experiment only. No engine, permit, network send or retail posting.
// One request without a task; the second tenant is a balance control.
const authoritySeed = `
INSERT INTO tenants SELECT tenant_id,'tenant' FROM gateway_requests;
INSERT INTO projects(tenant_id,project_id,name,slug,environment)
 SELECT tenant_id,project_id,'test','demo','sandbox' FROM gateway_requests;
INSERT INTO service_accounts SELECT tenant_id,project_id,principal_id,NULL,1 FROM gateway_requests;
INSERT INTO families SELECT tenant_id,project_id,principal_id,gen_random_uuid(),NULL,NULL,'UTC','month'
 FROM service_accounts ORDER BY tenant_id LIMIT 1;
INSERT INTO credentials(key_id,tenant_id,project_id,principal_id,family_id,public_prefix,verifier,verifier_version,
 auth_revision,scopes,models,max_output_tokens,require_task,read_requests,manage_tasks,expires_at)
 SELECT gen_random_uuid(),tenant_id,project_id,principal_id,family_id,prefix,sha256(convert_to(prefix,'UTF8')),1,
 7,'{chat.create}','{text}',128,false,true,false,now()+interval '1 hour'
 FROM families CROSS JOIN (VALUES ('first'),('second')) t(prefix);
SELECT set_config('lai.tenant',tenant_id::text,true),set_config('lai.project',project_id::text,true),
 set_config('lai.principal',principal_id::text,true) FROM families;
`
const bindFirst = `SELECT bind_retail(request_id,key_id,family_id,auth_revision) FROM credentials
 JOIN gateway_requests USING(tenant_id,project_id,principal_id) WHERE public_prefix='first';`

// Only the real post-lock PG check is exercised here, not directory lookup or network permission.
type rowDirectory struct{ p.CredentialDirectory }

func (rowDirectory) LockCurrent(ctx context.Context, tx p.Tx, s p.Scope, ref p.GrantRef) (p.GrantDeadline, error) {
	return p.LockGrantRow(ctx, tx, s, ref)
}

type grantRef struct {
	key, family string
	revision    int64
}

func claimFixture(t *testing.T) (*fixture, *pgx.Conn, string, grantRef) {
	t.Helper()
	f := ledger(t)
	f.upgrade(t)
	f.exec(t, history+authoritySeed+bindFirst)
	check(t, migrate.Upgrade(f.ctx, f.db, f.schema, migrate.Options{CaptureDelta: true}))
	f.upgrade(t)
	// The new request, attempt and binding must share the creation transaction.

	// Simulate a successful directory check before either transaction.
	var request string
	var ref grantRef
	check(t, f.db.QueryRow(f.ctx, `SELECT request_id,key_id,family_id,auth_revision
        FROM request_admissions JOIN credentials USING(key_id,family_id,auth_revision)
        WHERE revoked_at IS NULL AND expires_at>clock_timestamp()`).
		Scan(&request, &ref.key, &ref.family, &ref.revision))
	return f, f.peer(t), request, ref
}

func beginProbe(t *testing.T, f *fixture, c *pgx.Conn) pgx.Tx {
	t.Helper()
	tx, err := c.BeginTx(f.ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	check(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := tx.Rollback(ctx); !errors.Is(err, pgx.ErrTxClosed) {
			check(t, err)
		}
	})
	return tx
}

// Isolate the check-to-transition window using real 001/002 request and attempt rows.
func claimProbe(ctx context.Context, tx pgx.Tx, request string, ref grantRef) error {
	var tenant, project, principal, attempt string
	if err := tx.QueryRow(ctx, `SELECT tenant_id,project_id,principal_id FROM gateway_requests
        WHERE request_id=$1 AND task_id IS NULL AND status='RUNNING' FOR UPDATE`, request).
		Scan(&tenant, &project, &principal); err != nil {
		return err
	}
	if err := tx.QueryRow(ctx, `SELECT attempt_id FROM attempts WHERE request_id=$1
        AND status='RESERVED' AND billing_status='HELD' FOR UPDATE`, request).Scan(&attempt); err != nil {
		return err
	}

	// Admission is immutable. Neither a new active key nor a newer version
	// supplied by the caller may stand in for the grant recorded at Reserve.
	s := p.Scope{TenantID: domain.TenantID(tenant), ProjectID: domain.ProjectID(project), PrincipalID: domain.PrincipalID(principal), AuthRevision: ref.revision}
	g := p.GrantRef{KeyID: p.KeyID(ref.key), FamilyID: p.FamilyID(ref.family), AuthRevision: ref.revision}
	deadline, err := p.LockAdmission(ctx, p.Borrow(tx), rowDirectory{}, s, g, domain.RequestID(request))
	if err != nil {
		return err
	}
	expires := deadline.ExpiresAt
	// Re-evaluate time after acquiring the authority lock, including any wait.
	return tx.QueryRow(ctx, `UPDATE attempts SET status='SENDING'
        WHERE attempt_id=$1 AND request_id=$2 AND status='RESERVED'
        AND clock_timestamp()<$3 RETURNING attempt_id`,
		attempt, request, expires).Scan(&attempt)
}

func startRevocation(t *testing.T, f *fixture, other *pgx.Conn, ref grantRef) pgx.Tx {
	t.Helper()
	tx := beginProbe(t, f, other)
	var next int64
	check(t, tx.QueryRow(f.ctx, `UPDATE credentials SET auth_revision=auth_revision+1,revoked_at=clock_timestamp()
        WHERE key_id=$1 AND family_id=$2 AND auth_revision=$3 AND revoked_at IS NULL RETURNING auth_revision`,
		ref.key, ref.family, ref.revision).Scan(&next))
	if next != ref.revision+1 {
		t.Fatal("revision did not advance")
	}
	return tx
}

// Wait for the actual row lock, then commit revocation. READ COMMITTED must
// recheck the updated tuple, even though the statement saw the old revision.
func revokeAheadOfClaim(t *testing.T, f *fixture, tx, revocation pgx.Tx, request string, ref grantRef) {
	t.Helper()
	result := commitAhead(t, f, revocation, tx.Conn(), func(ctx context.Context) error {
		return claimProbe(ctx, tx, request, ref)
	})
	if !errors.Is(result, pgx.ErrNoRows) {
		check(t, result)
		t.Fatal("Claim succeeded after revocation")
	}
}

func TestR22ClaimOrders(t *testing.T) {
	for _, first := range []string{"revoke", "claim"} {
		t.Run(first+"_first", func(t *testing.T) {
			f, other, request, ref := claimFixture(t)
			tx := beginProbe(t, f, f.db)
			if first == "revoke" {
				revocation := startRevocation(t, f, other, ref)
				revokeAheadOfClaim(t, f, tx, revocation, request, ref)
				check(t, tx.Rollback(f.ctx))
				f.assert(t, "SELECT status='RESERVED' FROM attempts WHERE request_id=$1", request)
			} else {
				check(t, claimProbe(f.ctx, tx, request, ref))
				// NOWAIT establishes a deterministic barrier while Claim is uncommitted.
				challenger := &fixture{ctx: f.ctx, db: other}
				challenger.assert(t, "SELECT status='RESERVED' FROM attempts WHERE request_id=$1", request)
				challenger.reject(t, "55P03", "", `SELECT 1 FROM credentials WHERE key_id=$1 FOR UPDATE NOWAIT`, ref.key)
				check(t, tx.Commit(f.ctx))
				revocation := startRevocation(t, f, other, ref)
				check(t, revocation.Commit(f.ctx))
				f.assert(t, "SELECT status='SENDING' FROM attempts WHERE request_id=$1", request)
				retry := beginProbe(t, f, f.db)
				if err := claimProbe(f.ctx, retry, request, ref); !errors.Is(err, pgx.ErrNoRows) {
					check(t, err)
					t.Fatal("second Claim succeeded")
				}
				check(t, retry.Rollback(f.ctx))
			}
			f.assert(t, `SELECT auth_revision=8 AND revoked_at IS NOT NULL FROM credentials WHERE key_id=$1`, ref.key)
			f.assert(t, `SELECT (SELECT count(*) FROM attempts)=2 AND (SELECT count(*) FROM budget_postings)=4
                AND (SELECT count(*) FROM budget_accounts WHERE held_nanos=8000000 AND spent_nanos=0)=4`)
			f.reconcile(t)
		})
	}
}

func TestR22ClaimBinding(t *testing.T) {
	f, _, request, ref := claimFixture(t)
	f.reject(t, "23514", "", "UPDATE credentials SET principal_id=gen_random_uuid(),auth_revision=auth_revision+1 WHERE key_id=$1", ref.key)
	f.reject(t, "23514", "immutable_record", "UPDATE request_admissions SET key_id=(SELECT key_id FROM credentials WHERE public_prefix='second')")
	f.reject(t, "23514", "immutable_record", "DELETE FROM request_admissions")
	for _, kind := range []string{"key", "family", "revision", "stale", "refreshed", "expired", "missing", "revoked"} {
		t.Run(kind, func(t *testing.T) {
			tx := beginProbe(t, f, f.db)
			got := ref
			target := request
			var err error
			switch kind {
			case "key":
				err = tx.QueryRow(f.ctx, "SELECT key_id FROM credentials WHERE key_id<>$1", ref.key).Scan(&got.key)
			case "family":
				err = tx.QueryRow(f.ctx, "SELECT gen_random_uuid()").Scan(&got.family)
			case "revision":
				got.revision++
			case "stale", "refreshed":
				if kind == "refreshed" {
					got.revision++
				}
				_, err = tx.Exec(f.ctx, "UPDATE credentials SET auth_revision=auth_revision+1 WHERE key_id=$1", ref.key)
			case "expired":
				_, err = tx.Exec(f.ctx, "UPDATE credentials SET expires_at=clock_timestamp(),auth_revision=auth_revision+1 WHERE key_id=$1", ref.key)
			case "missing":
				err = tx.QueryRow(f.ctx, "SELECT request_id FROM gateway_requests WHERE request_id<>$1", request).Scan(&target)
			case "revoked":
				_, err = tx.Exec(f.ctx, "UPDATE credentials SET revoked_at=clock_timestamp(),auth_revision=auth_revision+1 WHERE key_id=$1", ref.key)
			}
			check(t, err)
			if err := claimProbe(f.ctx, tx, target, got); !errors.Is(err, pgx.ErrNoRows) {
				check(t, err)
				t.Fatal("Claim accepted mismatched grant")
			}
			check(t, tx.Rollback(f.ctx))
			f.assert(t, "SELECT status='RESERVED' FROM attempts WHERE request_id=$1", request)
		})
	}
}
