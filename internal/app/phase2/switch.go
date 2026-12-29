package phase2

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	p "github.com/luzhuzai/l-ai-gateway/internal/ports/phase2"
)

// Enabled reads the latest local approval in the caller's transaction.
// No cache fallback or historical re-enable. A disabled write path may not
// disable recovery, lookup, revocation or payment receipt.
func Enabled(ctx context.Context, tx p.Tx, tenant p.TenantID, env, feature string, minimum int64) (bool, error) {
	if tx == nil || tenant == "" || (env != "sandbox" && env != "production") || !segment.MatchString(feature) || feature[0] == '{' || minimum < 1 {
		return false, ErrConfiguration
	}
	if _, err := tx.Exec(ctx, `SELECT set_config('lai.tenant',$1,true)`, string(tenant)); err != nil {
		return false, err
	}
	var enabled bool
	err := tx.QueryRow(ctx, `SELECT enabled FROM current_features WHERE tenant_id=$1 AND environment=$2 AND feature=$3 AND revision>=$4`, tenant, env, feature, minimum).Scan(&enabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return enabled && err == nil, err
}
