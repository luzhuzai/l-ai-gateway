// Package recovery scans PostgreSQL for work. It never owns a send permit.
package recovery

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/store"
)

const MaxBatch = 256
const queryTimeout = 5 * time.Second

type accounting interface {
	ReleaseExpiredReservation(context.Context, domain.Lease) error
	Finish(context.Context, domain.Outcome) error
	ApplyBill(context.Context, domain.Lease, store.Bill) error
}

type Worker struct {
	pool                       *pgxpool.Pool
	ledger                     accounting
	recoveryAfter, outboxAfter atomic.Pointer[queuePosition]
}

// A failed item consumes a slot. Continue past it next time, then wrap
// at the original database time so new arrivals cannot defer its retry
// forever. These per-process hints do not grant ownership or change state.
type queuePosition struct {
	ID         string
	At, Cutoff time.Time
}

func scanBatch[T any](cursor *atomic.Pointer[queuePosition], fetch func(*queuePosition) ([]T, error)) ([]T, error) {
	after := cursor.Load()
	batch, err := fetch(after)
	if err == nil && after != nil && len(batch) == 0 {
		cursor.CompareAndSwap(after, nil)
		return fetch(nil)
	}
	return batch, err
}

func New(pool *pgxpool.Pool, newID ports.NewID) *Worker {
	return &Worker{pool: pool, ledger: store.New(pool, newID)}
}

const leaseQuery = `SELECT r.tenant_id::text,r.project_id::text,r.principal_id::text,
 r.request_id::text,a.attempt_id::text,a.attempt_no,a.reserved_nanos,a.price_version,r.deadline_at,a.status,statement_timestamp()
 FROM attempts a JOIN gateway_requests r USING(request_id) `

type candidate struct {
	lease     domain.Lease
	status    domain.AttemptStatus
	scannedAt time.Time
}

func (w *Worker) candidates(parent context.Context, filter string, args ...any) ([]candidate, error) {
	ctx, cancel := context.WithTimeout(parent, queryTimeout)
	defer cancel()
	rows, err := w.pool.Query(ctx, leaseQuery+filter, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (candidate, error) {
		var c candidate
		k := &c.lease
		err := row.Scan(&k.Principal.Tenant, &k.Principal.Project, &k.Principal.ID, &k.RequestID, &k.AttemptID,
			&k.Number, &k.ReservedNanos, &k.PriceVersion, &k.Deadline, &c.status, &c.scannedAt)
		return c, err
	})
}

// The scan is advisory. Release the cursor before any mutation. The ledger
// locks task, request, attempt and accounts in order and checks the lease
// (including the exact stored deadline) again under those locks.
func (w *Worker) Recover(ctx context.Context, limit int) error {
	if limit < 1 || limit > MaxBatch {
		return domain.InvalidRequest
	}
	var cutoff time.Time
	batch, err := scanBatch(&w.recoveryAfter, func(after *queuePosition) ([]candidate, error) {
		const due = `WHERE r.status='RUNNING' AND a.billing_status='HELD' AND r.deadline_at<=statement_timestamp()`
		const order = " ORDER BY r.deadline_at,a.attempt_id LIMIT $1"
		if after == nil {
			cutoff = time.Time{}
			return w.candidates(ctx, due+order, limit)
		}
		cutoff = after.Cutoff
		return w.candidates(ctx, due+` AND (r.deadline_at,a.attempt_id)>($2,$3) AND r.deadline_at<=$4`+order,
			limit, after.At, after.ID, cutoff)
	})
	if err != nil {
		return err
	}
	var failures error
	for _, c := range batch {
		if err := ctx.Err(); err != nil {
			return errors.Join(failures, err)
		}
		if err := w.recoverOne(ctx, c); err != nil {
			failures = errors.Join(failures, err)
			if cutoff.IsZero() {
				cutoff = c.scannedAt
			}
			w.recoveryAfter.Store(&queuePosition{ID: string(c.lease.AttemptID), At: c.lease.Deadline, Cutoff: cutoff})
		}
	}
	return failures
}

func (w *Worker) recoverOne(ctx context.Context, c candidate) error {
	var err error
	switch c.status {
	case domain.Reserved:
		err = w.ledger.ReleaseExpiredReservation(ctx, c.lease)
	case domain.Sending, domain.Streaming:
		err = w.ledger.Finish(ctx, domain.Outcome{Lease: c.lease, Status: domain.AttemptUnknown, RequestStatus: domain.RequestUnknown,
			Reason: domain.DeadlineExceeded, Evidence: domain.Evidence{Execution: domain.PossiblySent}})
	default:
		return domain.ErrInvalidTransition
	}
	if !errors.Is(err, domain.ErrInvalidTransition) {
		return err
	}
	// A concurrent executor may have committed a different terminal state.
	// Only acknowledge a lost race after checking that the live hold is gone.
	read, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	var ended bool
	if readErr := w.pool.QueryRow(read, `SELECT billing_status<>'HELD' FROM attempts
 WHERE attempt_id=$1 AND request_id=$2`, c.lease.AttemptID, c.lease.RequestID).Scan(&ended); readErr != nil {
		return readErr
	}
	if ended {
		return nil
	}
	return err
}

// PendingAge uses the original PENDING event. Later delivery metadata or
// supplementary receipts may advance attempts.updated_at without settling.
type PendingAge struct {
	Count  int64
	Oldest time.Duration
	Alert  bool
}

func (w *Worker) Pending(ctx context.Context, cycle time.Duration) (PendingAge, error) {
	if cycle <= 0 {
		return PendingAge{}, domain.InvalidRequest
	}
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	var p PendingAge
	var since, now time.Time
	var events int64
	err := w.pool.QueryRow(ctx, `SELECT count(*),count(o.event_id),coalesce(min(o.created_at),statement_timestamp()),statement_timestamp()
 FROM attempts a LEFT JOIN outbox o ON o.event_id=a.ledger_event_id AND o.attempt_id=a.attempt_id
 AND o.request_id=a.request_id AND o.event_kind='PENDING' WHERE a.billing_status='PENDING'`).Scan(&p.Count, &events, &since, &now)
	if err != nil {
		return PendingAge{}, err
	}
	if p.Count != events {
		return PendingAge{}, domain.ErrInvalidEvidence
	}
	p.Oldest = max(0, now.Sub(since))
	p.Alert = p.Count > 0 && p.Oldest >= cycle
	return p, nil
}
