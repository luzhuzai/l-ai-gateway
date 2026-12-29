package phase2

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/luzhuzai/l-ai-gateway/internal/auth"
	p "github.com/luzhuzai/l-ai-gateway/internal/ports/phase2"
)

// ImportStatic runs under the migration owner in the caller's transaction.
// Input must come from a verified active snapshot, never request history.
// Re-import compares every permission. There is no update or revival path.
func ImportStatic(ctx context.Context, tx pgx.Tx, k auth.Key, ref p.GrantRef) error {
	if _, err := auth.NewStore([]auth.Key{k}); err != nil {
		return err
	}
	if ref.AuthRevision < 1 || ref.KeyID == "" || ref.FamilyID == "" || !k.Principal.Valid() || k.MaxCompletionTokens < 0 {
		return ErrDrift
	}
	var scopes []string
	if len(k.Models) > 0 {
		scopes = append(scopes, "chat.create")
	}
	if k.ReadRequests {
		scopes = append(scopes, "requests.read")
	}
	if k.ManageTasks {
		scopes = append(scopes, "tasks.manage")
	}
	if len(scopes) == 0 {
		return ErrDrift
	}
	args := []any{ref.KeyID, k.Principal.Tenant, k.Principal.Project, k.Principal.ID, ref.FamilyID, k.Prefix, k.Digest[:], ref.AuthRevision, scopes, append([]string{}, k.Models...), k.MaxCompletionTokens, k.RequireTask, k.ReadRequests, k.ManageTasks, k.ExpiresAt}
	_, err := tx.Exec(ctx, `INSERT INTO credentials(key_id,tenant_id,project_id,principal_id,family_id,public_prefix,verifier,
 verifier_version,auth_revision,scopes,models,max_output_tokens,require_task,read_requests,manage_tasks,expires_at)
 SELECT $1,$2,$3,$4,$5,$6,$7,1,$8,$9,$10,$11,$12,$13,$14,$15 WHERE $15::timestamptz>clock_timestamp()
 ON CONFLICT DO NOTHING`, args...)
	if err != nil {
		return err
	}
	var match bool
	err = tx.QueryRow(ctx, `SELECT true FROM credentials c JOIN families f USING(tenant_id,project_id,principal_id,family_id)
 JOIN service_accounts a USING(tenant_id,project_id,principal_id) JOIN projects p USING(tenant_id,project_id)
 JOIN tenants t USING(tenant_id)
 WHERE c.key_id=$1 AND c.tenant_id=$2 AND c.project_id=$3 AND c.principal_id=$4 AND c.family_id=$5
 AND public_prefix=$6 AND verifier=$7 AND verifier_version=1 AND c.auth_revision=$8
 AND scopes=$9 AND models=$10 AND max_output_tokens=$11 AND require_task=$12 AND read_requests=$13
 AND manage_tasks=$14 AND expires_at=$15 AND expires_at>clock_timestamp() AND cardinality(ip_cidrs)=0
 AND c.revoked_at IS NULL AND f.revoked_at IS NULL AND a.disabled_at IS NULL AND t.disabled_at IS NULL
 AND p.archived_at IS NULL FOR UPDATE OF c`, args...).Scan(&match)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrDrift
	}
	return err
}
