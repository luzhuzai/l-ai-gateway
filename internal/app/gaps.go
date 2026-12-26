package app

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
)

// G09 handles live holds. A process can also die between two transactions,
// after releasing attempt one and before admitting attempt two. Reuse the
// ledger's conditional supplement under its task/request/attempt locks.
// Never obtain a send permit, infer cost, or touch a pending hold.
func closeGaps(parent context.Context, pool *pgxpool.Pool, l ports.Ledger, tenant domain.TenantID, project domain.ProjectID) error {
	ctx, stop := context.WithTimeout(parent, 3*time.Second)
	defer stop()
	rows, err := pool.Query(ctx, `SELECT r.principal_id::text,r.request_id::text,r.deadline_at,
 a.attempt_id::text,a.reserved_nanos,a.price_version
 FROM gateway_requests r JOIN attempts a USING(request_id)
 WHERE r.tenant_id=$1 AND r.project_id=$2 AND r.api_operation='chat.completions'
 AND r.status='RUNNING' AND r.deadline_at<=statement_timestamp()
 AND a.attempt_no=1 AND a.status='FAILED' AND a.billing_status='RELEASED'
 AND NOT EXISTS (SELECT FROM attempts n WHERE n.request_id=r.request_id AND n.attempt_no>1)
 ORDER BY r.deadline_at,r.request_id LIMIT 64`, tenant, project)
	if err != nil {
		return err
	}
	leases, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.Lease, error) {
		k := domain.Lease{Principal: domain.Principal{Tenant: tenant, Project: project}, Number: 1}
		err := row.Scan(&k.Principal.ID, &k.RequestID, &k.Deadline, &k.AttemptID, &k.ReservedNanos, &k.PriceVersion)
		return k, err
	})
	if err != nil {
		return err
	}
	var failures error
	for _, k := range leases {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err = l.Finish(ctx, domain.Outcome{Lease: k, Status: domain.AttemptFailed, RequestStatus: domain.RequestFailed,
			Evidence: domain.Evidence{Execution: domain.NotExecuted, Cost: domain.NoCharge}})
		failures = errors.Join(failures, err)
	}
	return failures
}

func watchGaps(pool *pgxpool.Pool, l ports.Ledger, tenant domain.TenantID, project domain.ProjectID) func() {
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			if err := closeGaps(ctx, pool, l, tenant, project); err != nil && ctx.Err() == nil {
				slog.Warn("fallback gap scan failed")
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return func() { stop(); <-done }
}
