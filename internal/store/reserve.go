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

type requestRow struct {
	id       domain.RequestID
	status   domain.RequestStatus
	config   string
	deadline time.Time
}

func validIdentity(q domain.Request) bool {
	return validPrincipal(q.Principal) && q.Operation == domain.ChatCompletions && q.Ref.ValidFor(q.Operation) &&
		(q.Ref.Task == "" || validID(q.Ref.Task) && validID(q.Ref.Step)) &&
		q.KeyHMAC != (domain.Digest{}) && q.BodyHMAC != (domain.Digest{})
}

// LookupRequest is only for an authenticated, authorized request. A miss is
// advisory: Reserve still arbitrates concurrent inserts and step conflicts.
func (l *Ledger) LookupRequest(ctx context.Context, q domain.Request) (domain.RequestID, error) {
	if !validIdentity(q) {
		return "", domain.InvalidRequest
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	row, err := lookup(ctx, l.pool, q, false)
	if err != nil {
		return "", err
	}
	if row.id == "" {
		return "", domain.NotFound
	}
	return row.id, nil
}

type rowQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// Prefer key conflicts over step conflicts, even when both constraints match.
func lookup(ctx context.Context, db rowQuerier, q domain.Request, lock bool) (requestRow, error) {
	var row requestRow
	var sameKey, sameBody, sameRef bool
	p := q.Principal
	sql := `SELECT request_id::text,status,config_version,deadline_at,
			key_hmac=$4,body_hmac=$5,
			task_id IS NOT DISTINCT FROM nullif($6,'')::uuid AND step_id IS NOT DISTINCT FROM nullif($7,'')::uuid
		FROM gateway_requests
		WHERE tenant_id=$1 AND project_id=$2 AND principal_id=$3 AND api_operation='chat.completions'
		  AND (key_hmac=$4 OR (task_id=nullif($6,'')::uuid AND step_id=nullif($7,'')::uuid))
		ORDER BY (key_hmac=$4) DESC LIMIT 1`
	if lock {
		sql += " FOR UPDATE"
	}
	err := db.QueryRow(ctx, sql,
		p.Tenant, p.Project, p.ID, q.KeyHMAC[:], q.BodyHMAC[:], q.Ref.Task, q.Ref.Step).
		Scan(&row.id, &row.status, &row.config, &row.deadline, &sameKey, &sameBody, &sameRef)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return requestRow{}, nil
	case err != nil:
		return row, err
	case !sameKey:
		return row, domain.StepConflict
	case !sameBody || !sameRef:
		return row, domain.IdempotencyConflict
	default:
		return row, nil
	}
}

func duplicate(row requestRow) error {
	return &domain.Conflict{Reason: domain.RequestExists, RequestID: row.id}
}

func (l *Ledger) Reserve(ctx context.Context, r domain.Reservation) (domain.Lease, error) {
	q := r.Request
	if !validIdentity(q) || !validID(q.ID) || !validID(r.AttemptID) || q.ConfigVersion == "" ||
		r.Number < 1 || r.ReservedNanos < 0 || r.Candidate.Provider == "" || r.Candidate.Model == "" {
		return domain.Lease{}, domain.InvalidRequest
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var lease domain.Lease
	err := l.transaction(ctx, func(tx pgx.Tx) error {
		var err error
		lease, err = l.reserve(ctx, tx, r)
		return err
	})
	if err == nil {
		return lease, nil
	}
	// A concurrent insert may have won between SELECT and INSERT. PostgreSQL
	// has aborted our transaction: only re-read, never retry admission.
	if e, ok := errors.AsType[*pgconn.PgError](err); ok && e.Code == "23505" && e.TableName == "gateway_requests" {
		err = l.transaction(ctx, func(tx pgx.Tx) error {
			if _, err := lockTask(ctx, tx, q.Principal, q.Ref.Task); err != nil {
				return err
			}
			row, err := lookup(ctx, tx, q, true)
			if err != nil {
				return err
			}
			if row.id != "" {
				return duplicate(row)
			}
			return domain.ErrInvalidTransition
		})
	}
	return domain.Lease{}, err
}

func (l *Ledger) reserve(ctx context.Context, tx pgx.Tx, r domain.Reservation) (domain.Lease, error) {
	q, c := r.Request, r.Candidate
	p := q.Principal
	var zero domain.Lease
	t, err := lockTask(ctx, tx, p, q.Ref.Task)
	if err != nil {
		return zero, err
	}
	row, err := lookup(ctx, tx, q, true)
	if err != nil {
		return zero, err
	}
	deadline := domain.EarliestDeadline(q.Deadline, time.Time{}, t.deadline).Truncate(time.Microsecond)
	first := r.Number == 1
	if first {
		if row.id != "" {
			return zero, duplicate(row)
		}
		err = changed(tx.Exec(ctx, `INSERT INTO gateway_requests(request_id,tenant_id,project_id,principal_id,
				api_operation,key_hmac,body_hmac,task_id,step_id,status,config_version,deadline_at)
			VALUES($1,$2,$3,$4,'chat.completions',$5,$6,nullif($7,'')::uuid,nullif($8,'')::uuid,'RUNNING',$9,$10)`,
			q.ID, p.Tenant, p.Project, p.ID, q.KeyHMAC[:], q.BodyHMAC[:], q.Ref.Task, q.Ref.Step, q.ConfigVersion, deadline))
		if err != nil {
			return zero, err
		}
	} else {
		if row.id != q.ID || row.status != domain.Running || row.config != q.ConfigVersion || !row.deadline.Equal(deadline) {
			return zero, domain.ErrInvalidTransition
		}
		var eligible bool
		err = tx.QueryRow(ctx, `SELECT attempt_no=$2 AND status='FAILED' AND billing_status='RELEASED'
			FROM attempts WHERE request_id=$1 ORDER BY attempt_no DESC LIMIT 1 FOR UPDATE`, q.ID, r.Number-1).Scan(&eligible)
		if err != nil {
			return zero, err
		}
		if !eligible {
			return zero, domain.ErrInvalidTransition
		}
	}

	var now time.Time
	if err = tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&now); err != nil {
		return zero, err
	}
	if !t.open(now) {
		return zero, domain.TaskClosed
	}
	if !now.Before(deadline) {
		return zero, domain.DeadlineExceeded
	}
	// The port carries the engine's computed H, not the original token caps.
	// Reject even a syntactically valid H below the cheapest possible bound.
	floor, err := pricing.UpperBound(c, 1, 1, now)
	if err != nil {
		return zero, err
	}
	if r.ReservedNanos < floor {
		return zero, domain.InvalidRequest
	}

	if q.Ref.Task != "" {
		tag, err := tx.Exec(ctx, `UPDATE tasks SET steps_used=steps_used+$2::bool::int,attempts_used=attempts_used+1,
			current_parallel=current_parallel+1 WHERE task_id=$1 AND (NOT $2 OR steps_used<max_steps)
			AND attempts_used<max_attempts AND current_parallel<max_parallel`, q.Ref.Task, first)
		if err != nil {
			return zero, err
		}
		if tag.RowsAffected() != 1 {
			return zero, domain.TaskLimit
		}
	}
	event, err := l.newID()
	if err != nil {
		return zero, err
	}
	// The AFTER trigger acquires the account locks and posts the hold.
	err = changed(tx.Exec(ctx, `INSERT INTO attempts(attempt_id,request_id,attempt_no,provider_ref,model_name,
		price_version,price_book,reserved_nanos,status,billing_status,ledger_event_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'RESERVED','HELD',$9)`,
		r.AttemptID, q.ID, r.Number, c.Provider, c.Model, c.Price.Version, c.Price, r.ReservedNanos, event))
	if err != nil {
		return zero, err
	}
	return domain.Lease{Principal: p, RequestID: q.ID, AttemptID: r.AttemptID, Number: r.Number,
		ReservedNanos: r.ReservedNanos, PriceVersion: c.Price.Version, Deadline: deadline}, nil
}
