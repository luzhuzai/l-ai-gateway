package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/pricing"
)

// Only persist normalized facts. In particular neither a cancellation nor a
// downstream write failure is a cost proof.
type facts struct {
	Execution      domain.Execution `json:"execution"`
	Cost           domain.CostProof `json:"proof"`
	Cancel         bool             `json:"cancel_requested"`
	Committed      bool             `json:"committed"`
	DeliveryFailed bool             `json:"delivery_failed"`
	Streamed       bool             `json:"streamed"`
}

func classify(o domain.Outcome, a locked) (domain.Billing, error) {
	b, err := domain.ClassifyBilling(o.Status, o.Evidence)
	if err != nil {
		return b, err
	}
	if b.Status == domain.Settled && o.Evidence.Cost == domain.VerifiedUsage {
		actual, err := pricing.Cost(a.price, *o.Evidence.Usage)
		if err != nil {
			return domain.Billing{}, err
		}
		if actual != *b.ChargedNanos {
			return domain.Billing{}, domain.ErrInvalidEvidence
		}
	}
	if a.providerID != "" && o.ProviderRequestID != "" && a.providerID != o.ProviderRequestID {
		return domain.Billing{}, domain.ErrInvalidEvidence
	}
	if a.status == domain.Reserved && b.Status != domain.Released {
		return domain.Billing{}, domain.ErrInvalidEvidence
	}
	if o.Evidence.Execution == domain.NotExecuted && (a.status == domain.Streaming || a.meta.Streamed || a.meta.Execution == domain.Executed) {
		return domain.Billing{}, domain.ErrInvalidEvidence
	}
	return b, nil
}

func canEnd(a locked, o domain.Outcome, b domain.Billing, now time.Time) error {
	if a.request != domain.Running || a.status.Transition(o.Status) != nil {
		return domain.ErrInvalidTransition
	}
	if o.RequestStatus == domain.Running {
		// RUNNING is the engine's fallback decision. Recheck only facts
		// available to the ledger. Reserve checks the new candidate's budget.
		if !a.task.open(now) || !now.Before(o.Lease.Deadline) || o.Status != domain.AttemptFailed ||
			o.CancelRequested || o.DeliveryFailed || o.Committed || b.Status != domain.Released ||
			o.Evidence.Execution != domain.NotExecuted || o.Evidence.Cost != domain.NoCharge {
			return domain.ErrInvalidTransition
		}
		switch o.Reason {
		case domain.UpstreamFailure, domain.Unavailable, domain.RateLimited:
			return nil
		default:
			return domain.ErrInvalidTransition
		}
	}
	if o.RequestStatus != domain.RequestStatus(o.Status) {
		return domain.ErrInvalidTransition
	}
	return a.request.Transition(o.RequestStatus)
}

// Finish accepts the engine's independent cleanup context (not the transport
// context). The store additionally caps each call. Replays never release a
// parallel slot twice, including when a later bill has superseded the receipt.
func (l *Ledger) Finish(ctx context.Context, o domain.Outcome) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return l.transaction(ctx, func(tx pgx.Tx) error {
		k := o.Lease
		a, err := lockLease(ctx, tx, k)
		if err != nil {
			return err
		}
		b, err := classify(o, a)
		if err != nil {
			return err
		}
		first := a.billing == domain.Held
		if first {
			var now time.Time
			if err = tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&now); err != nil {
				return err
			}
			if err = canEnd(a, o, b, now); err != nil {
				return err
			}
		} else {
			if a.status != o.Status {
				return domain.ErrInvalidTransition
			}
			if a.billing == b.Status {
				if b.ChargedNanos != nil && a.revision < 0 && *b.ChargedNanos != a.charged {
					return domain.ErrInvalidEvidence
				}
				return nil
			}
			if b.Status == domain.Pending {
				return nil
			}
		}
		if err = a.billing.Transition(b.Status); err != nil {
			return err
		}
		event, err := l.newID()
		if err != nil {
			return err
		}
		meta := facts{Execution: o.Evidence.Execution, Cost: o.Evidence.Cost, Cancel: o.CancelRequested || a.meta.Cancel,
			Streamed:  a.status == domain.Streaming || a.meta.Streamed,
			Committed: o.Committed || a.meta.Committed, DeliveryFailed: o.DeliveryFailed || a.meta.DeliveryFailed}
		err = changed(tx.Exec(ctx, `UPDATE attempts SET status=$2, billing_status=$3,
			charged_nanos=coalesce($4::bigint,0), usage_counts=coalesce($5::jsonb,usage_counts),
			provider_request_id=coalesce(provider_request_id,nullif($6,'')),ledger_event_id=$7,
			finish_meta=$8,updated_at=clock_timestamp()
			WHERE attempt_id=$1 AND status=$9 AND billing_status=$10`,
			k.AttemptID, o.Status, b.Status, b.ChargedNanos, o.Evidence.Usage, o.ProviderRequestID, event, meta, a.status, a.billing))
		if err != nil || !first {
			return err
		}
		if o.RequestStatus != domain.Running {
			err = changed(tx.Exec(ctx, `UPDATE gateway_requests SET status=$2 WHERE request_id=$1 AND status='RUNNING'`,
				k.RequestID, o.RequestStatus))
			if err != nil {
				return err
			}
		}
		if a.taskID != "" {
			return changed(tx.Exec(ctx, `UPDATE tasks SET current_parallel=current_parallel-1
				WHERE task_id=$1 AND current_parallel>0`, a.taskID))
		}
		return nil
	})
}

// Bill is one verified, cumulative supplier line, never an aggregate invoice.
// The provider account and request ID must match the existing local attempt.
type Bill struct {
	ProviderRef, ProviderRequestID, Line string
	Revision                             int64
	Amount                               domain.Nanos
}

// ApplyBill resolves a pending hold or appends the signed difference against
// the last accepted charge. Older revisions are acknowledged without writes.
func (l *Ledger) ApplyBill(ctx context.Context, k domain.Lease, b Bill) error {
	if b.Revision < 0 || b.Amount < 0 || b.Line == "" || len(b.Line) > 256 || b.ProviderRequestID == "" || b.ProviderRef == "" {
		return domain.ErrInvalidEvidence
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return l.transaction(ctx, func(tx pgx.Tx) error {
		a, err := lockLease(ctx, tx, k)
		if err != nil {
			return err
		}
		if a.billing != domain.Pending && a.billing != domain.Settled {
			return domain.ErrInvalidTransition
		}
		if b.ProviderRef != a.provider || b.ProviderRequestID != a.providerID || a.line != "" && b.Line != a.line {
			return domain.ErrInvalidEvidence
		}
		if b.Revision == a.revision && b.Amount != a.charged {
			return domain.ErrInvalidEvidence
		}
		if b.Revision <= a.revision {
			return nil
		}
		event, err := l.newID()
		if err != nil {
			return err
		}
		err = changed(tx.Exec(ctx, `UPDATE attempts SET charged_nanos=$2,bill_line=$3,bill_revision=$4,
			billing_status='SETTLED',ledger_event_id=$5,updated_at=clock_timestamp(),
			finish_meta=finish_meta || jsonb_build_object('proof',$6::int,'reason','verified_bill')
			WHERE attempt_id=$1 AND billing_status=$7 AND (bill_revision IS NULL OR bill_revision<$4)`,
			k.AttemptID, b.Amount, b.Line, b.Revision, event, int(domain.VerifiedBill), a.billing))
		if e, ok := errors.AsType[*pgconn.PgError](err); ok && e.Code == "23505" && e.ConstraintName == "attempts_provider_ref_bill_line_key" {
			return domain.ErrInvalidEvidence
		}
		return err
	})
}
