package store

import (
	"context"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

type locked struct {
	meta                       facts
	task                       task
	taskID                     domain.TaskID
	request                    domain.RequestStatus
	status                     domain.AttemptStatus
	billing                    domain.BillingStatus
	charged                    domain.Nanos
	usage                      *domain.Usage
	price                      domain.PriceBook
	provider, providerID, line string
	revision                   int64
}

// Discover the immutable association without taking locks out of order.
// Recheck it and the full lease under the task, request and attempt locks.
func lockLease(ctx context.Context, tx pgx.Tx, k domain.Lease) (locked, error) {
	var a locked
	p := k.Principal
	if !validPrincipal(p) || !validID(k.RequestID) || !validID(k.AttemptID) {
		return a, domain.NotFound
	}
	err := tx.QueryRow(ctx, `SELECT coalesce(task_id::text,'') FROM gateway_requests
		WHERE request_id=$1 AND tenant_id=$2 AND project_id=$3 AND principal_id=$4 AND api_operation='chat.completions'`,
		k.RequestID, p.Tenant, p.Project, p.ID).Scan(&a.taskID)
	if err != nil {
		return a, err
	}
	a.task, err = lockTask(ctx, tx, p, a.taskID)
	if err != nil {
		return a, err
	}
	var deadline time.Time
	err = tx.QueryRow(ctx, `SELECT status,deadline_at FROM gateway_requests
		WHERE request_id=$1 AND tenant_id=$2 AND project_id=$3 AND principal_id=$4
		  AND coalesce(task_id::text,'')=$5 FOR UPDATE`, k.RequestID, p.Tenant, p.Project, p.ID, a.taskID).Scan(&a.request, &deadline)
	if err != nil {
		return a, err
	}
	if !deadline.Equal(k.Deadline) {
		return a, domain.NotFound
	}
	err = tx.QueryRow(ctx, `SELECT finish_meta,status,billing_status,charged_nanos,usage_counts,price_book,provider_ref,
			coalesce(provider_request_id,''),coalesce(bill_line,''),coalesce(bill_revision,-1)
		FROM attempts WHERE attempt_id=$1 AND request_id=$2 AND attempt_no=$3 AND reserved_nanos=$4
			AND price_version=$5 FOR UPDATE`, k.AttemptID, k.RequestID, k.Number, k.ReservedNanos, k.PriceVersion).
		Scan(&a.meta, &a.status, &a.billing, &a.charged, &a.usage, &a.price, &a.provider, &a.providerID, &a.line, &a.revision)
	return a, err
}

func (l *Ledger) BeginSend(ctx context.Context, k domain.Lease) error {
	return l.advance(ctx, k, domain.Sending)
}

// SendPermit is an in-process capability, bound to one confirmed transition
// and its original ledger. A Lease alone is available before that transition.
// It cannot be used to send again or reconstructed by a recovery worker.
type SendPermit struct {
	ledger *Ledger
	lease  domain.Lease
}

// BeginSendWithPermit replaces (never follows) BeginSend for callers that
// may need to prove a pre-write failure. A lost commit reply yields no permit.
func (l *Ledger) BeginSendWithPermit(ctx context.Context, k domain.Lease) (*SendPermit, error) {
	if err := l.BeginSend(ctx, k); err != nil {
		return nil, err
	}
	return &SendPermit{ledger: l, lease: k}, nil
}

// Finish allows the winner to report its own independent no-execution and
// no-charge evidence. The permit itself proves neither of these facts.
func (p *SendPermit) Finish(ctx context.Context, o domain.Outcome) error {
	if p == nil || p.ledger == nil || !sameLease(p.lease, o.Lease) {
		return domain.ErrInvalidTransition
	}
	return p.ledger.finish(ctx, o, sendOwnerFinish)
}

func sameLease(a, b domain.Lease) bool {
	// A persisted proof may have a different time zone for the same instant.
	a.Deadline, b.Deadline = a.Deadline.UTC(), b.Deadline.UTC()
	return a == b
}

func (l *Ledger) MarkStreaming(ctx context.Context, k domain.Lease) error {
	return l.advance(ctx, k, domain.Streaming)
}

func (l *Ledger) advance(ctx context.Context, k domain.Lease, to domain.AttemptStatus) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return l.transaction(ctx, func(tx pgx.Tx) error {
		a, err := lockLease(ctx, tx, k)
		if err != nil {
			return err
		}
		if a.request != domain.Running || a.billing != domain.Held || a.status.Transition(to) != nil {
			return domain.ErrInvalidTransition
		}
		var now time.Time
		if err = tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&now); err != nil {
			return err
		}
		if !a.task.open(now) {
			return domain.TaskClosed
		}
		if !now.Before(k.Deadline) {
			return domain.DeadlineExceeded
		}
		if to == domain.Sending && !now.Before(a.price.ValidUntil) {
			return domain.Unavailable
		}
		return changed(tx.Exec(ctx, `UPDATE attempts SET status=$2,updated_at=clock_timestamp()
			WHERE attempt_id=$1 AND status=$3 AND billing_status='HELD'`, k.AttemptID, to, a.status))
	})
}

func validSupplierID(id string) bool {
	return len(id) > 0 && len(id) <= 256 && utf8.ValidString(id) &&
		strings.TrimSpace(id) == id && strings.IndexFunc(id, unicode.IsControl) < 0
}

// BindProviderRequest checkpoints a stable provider ID before Finish. This
// never authorizes a send or changes the execution or billing state.
func (l *Ledger) BindProviderRequest(ctx context.Context, k domain.Lease, id string) error {
	if !validSupplierID(id) {
		return domain.ErrInvalidEvidence
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return l.transaction(ctx, func(tx pgx.Tx) error {
		a, err := lockLease(ctx, tx, k)
		if err != nil {
			return err
		}
		if a.providerID != "" {
			if a.providerID != id {
				return domain.ErrInvalidEvidence
			}
			return nil
		}
		if a.request != domain.Running || a.billing != domain.Held || (a.status != domain.Sending && a.status != domain.Streaming) {
			return domain.ErrInvalidTransition
		}
		return changed(tx.Exec(ctx, `UPDATE attempts SET provider_request_id=$2,updated_at=clock_timestamp()
			WHERE attempt_id=$1 AND status=$3 AND billing_status='HELD' AND provider_request_id IS NULL`, k.AttemptID, id, a.status))
	})
}
