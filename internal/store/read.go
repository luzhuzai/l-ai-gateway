package store

import (
	"context"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
)

var _ ports.Ledger = (*Ledger)(nil)

// One statement gives a consistent snapshot, including governance requests
// without attempts. Only SETTLED has a meaningful (possibly zero) charge.
func (l *Ledger) GetRequest(ctx context.Context, p domain.Principal, id domain.RequestID) (domain.RequestState, error) {
	var zero domain.RequestState
	if !validPrincipal(p) || !validID(id) {
		return zero, domain.NotFound
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	rows, err := l.pool.Query(ctx, `SELECT r.api_operation,r.status,coalesce(r.task_id::text,''),coalesce(r.step_id::text,''),
		coalesce(a.attempt_id::text,''),coalesce(a.status,''),coalesce(a.billing_status,''),
		coalesce(a.reserved_nanos,0),CASE WHEN a.billing_status='SETTLED' THEN a.charged_nanos END,a.usage_counts
		FROM gateway_requests r LEFT JOIN attempts a USING(request_id)
		WHERE r.request_id=$1 AND r.tenant_id=$2 AND r.project_id=$3 AND r.principal_id=$4
		ORDER BY a.attempt_no`, id, p.Tenant, p.Project, p.ID)
	if err != nil {
		return zero, err
	}
	defer rows.Close()
	s := domain.RequestState{ID: id, Attempts: []domain.AttemptState{}}
	for rows.Next() {
		var a domain.AttemptState
		err = rows.Scan(&s.Operation, &s.Status, &s.Ref.Task, &s.Ref.Step, &a.ID, &a.Status, &a.Billing.Status,
			&a.ReservedNanos, &a.Billing.ChargedNanos, &a.Usage)
		if err != nil {
			return zero, err
		}
		if a.ID != "" {
			s.Attempts = append(s.Attempts, a)
		}
	}
	if rows.Err() != nil {
		return zero, rows.Err()
	}
	if s.Operation == "" {
		return zero, domain.NotFound
	}
	return s, nil
}
