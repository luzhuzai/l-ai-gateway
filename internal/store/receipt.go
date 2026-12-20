package store

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

// Reason is string-backed. Never persist arbitrary caller or provider text.
func safeReason(r domain.Reason) domain.Reason {
	switch r {
	case domain.InvalidRequest, domain.PayloadTooLarge, domain.UnsupportedCapability,
		domain.Unauthorized, domain.Forbidden, domain.NotFound, domain.RequestExists,
		domain.TaskExists, domain.IdempotencyConflict, domain.StepConflict, domain.TaskClosed,
		domain.BudgetExceeded, domain.TaskLimit, domain.RateLimited, domain.UpstreamFailure,
		domain.UpstreamInterrupted, domain.Unavailable, domain.DeadlineExceeded:
		return r
	default:
		return ""
	}
}

func (m facts) withDelivery(o domain.Outcome) facts {
	m.Cancel = m.Cancel || o.CancelRequested
	m.Committed = m.Committed || o.Committed
	m.DeliveryFailed = m.DeliveryFailed || o.DeliveryFailed
	if o.DeliveryFailed && m.DeliveryReason == "" {
		m.DeliveryReason = safeReason(o.Reason)
	}
	return m
}

// Delivery carries no execution or billing evidence.
type Delivery struct {
	Committed, DeliveryFailed, CancelRequested bool
	Reason                                     domain.Reason
}

// RecordDelivery accepts only downstream facts after the attempt has ended.
// It never changes the charge, proof, execution outcome or concurrent slots.
func (l *Ledger) RecordDelivery(ctx context.Context, k domain.Lease, d Delivery) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return l.transaction(ctx, func(tx pgx.Tx) error {
		a, err := lockLease(ctx, tx, k)
		if err != nil {
			return err
		}
		if a.billing == domain.Held || a.request == domain.Running {
			return domain.ErrInvalidTransition
		}
		o := domain.Outcome{Lease: k, Committed: d.Committed, DeliveryFailed: d.DeliveryFailed, CancelRequested: d.CancelRequested, Reason: d.Reason}
		return a.writeSupplement(ctx, tx, o, a.meta.withDelivery(o), nil)
	})
}

// The request lock also serializes admission of the next attempt. An old
// receipt cannot end a newer attempt, even after that attempt has finished.
func (a locked) closeFallback(ctx context.Context, tx pgx.Tx, o domain.Outcome) error {
	if a.request != domain.Running || a.status != domain.AttemptFailed || a.billing != domain.Released {
		return nil
	}
	to := o.RequestStatus
	if to == domain.Running {
		switch {
		case o.CancelRequested:
			to = domain.RequestCancelled
		case o.Committed || o.DeliveryFailed:
			to = domain.RequestFailed
		default:
			return nil
		}
	}
	if to != domain.RequestFailed && to != domain.RequestCancelled {
		return domain.ErrInvalidTransition
	}
	return changed(tx.Exec(ctx, `UPDATE gateway_requests SET status=$2 WHERE request_id=$1 AND status='RUNNING'
		AND NOT EXISTS (SELECT FROM attempts WHERE request_id=$1 AND attempt_no>$3)`,
		o.Lease.RequestID, to, o.Lease.Number))
}

func (a locked) supplement(ctx context.Context, tx pgx.Tx, o domain.Outcome) error {
	if err := a.closeFallback(ctx, tx, o); err != nil {
		return err
	}
	m := a.meta.withDelivery(o)
	var u *domain.Usage
	if a.billing == domain.Pending {
		m = a.receipt(o, domain.Pending)
		// classify has already rejected incomparable snapshots. Never
		// change the proof on a stale replay of a smaller snapshot.
		if incoming := o.Evidence.Usage; incoming != nil {
			if a.usage == nil || incoming.TotalTokens > a.usage.TotalTokens {
				u = incoming
			} else if incoming.TotalTokens < a.usage.TotalTokens {
				m.Cost = a.meta.Cost
			}
		}
	}
	return a.writeSupplement(ctx, tx, o, m, u)
}

// Preserve extension keys such as the bill correction reason. No column in
// the posting trigger is targeted. Exact replays don't reset recovery age.
func (a locked) writeSupplement(ctx context.Context, tx pgx.Tx, o domain.Outcome, m facts, u *domain.Usage) error {
	if m == a.meta && (a.providerID != "" || o.ProviderRequestID == "") && u == nil {
		return nil
	}
	return changed(tx.Exec(ctx, `UPDATE attempts SET finish_meta=finish_meta || $2::jsonb,
		provider_request_id=coalesce(provider_request_id,nullif($3,'')),
		usage_counts=coalesce($4::jsonb,usage_counts),updated_at=clock_timestamp()
		WHERE attempt_id=$1 AND status=$5 AND billing_status=$6`,
		o.Lease.AttemptID, m, o.ProviderRequestID, u, a.status, a.billing))
}
