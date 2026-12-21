package recovery

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/recovery"
)

func (w *Worker) queued(ctx context.Context, after *queuePosition) ([]queuePosition, error) {
	const query = `SELECT event_id::text, created_at, coalesce($2::timestamptz,statement_timestamp())
 FROM outbox WHERE published_at IS NULL
 AND event_kind IN ('HELD','PENDING','SETTLED','RELEASED','CORRECTED')`
	const order = " ORDER BY created_at,event_id LIMIT $1"
	var rows pgx.Rows
	var err error
	if after == nil {
		rows, err = w.pool.Query(ctx, query+order, MaxBatch, nil)
	} else {
		rows, err = w.pool.Query(ctx, query+` AND (created_at,event_id)>($3,$4) AND created_at<=$2`+order,
			MaxBatch, after.Cutoff, after.At, after.ID)
	}
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[queuePosition])
}

func (w *Worker) Dispatch(ctx context.Context, limit int, dir recovery.Directory) error {
	if limit < 1 || limit > MaxBatch {
		return domain.InvalidRequest
	}
	scan, cancel := context.WithTimeout(ctx, queryTimeout)
	batch, err := scanBatch(&w.outboxAfter, func(after *queuePosition) ([]queuePosition, error) {
		return w.queued(scan, after)
	})
	cancel()
	if err != nil {
		return err
	}
	var failures error
	for _, pos := range batch {
		if err := ctx.Err(); err != nil {
			return errors.Join(failures, err)
		}
		claimed, err := w.deliver(ctx, pos.ID, dir)
		if err != nil {
			failures = errors.Join(failures, err)
			w.outboxAfter.Store(&pos)
		}
		if claimed {
			limit--
			if limit == 0 {
				break
			}
		}
	}
	return failures
}

// A session lock survives statement commit but disappears on disconnect.
// No transaction or row lock spans delivery. Requires direct PG sessions.
// A hash collision merely serializes two unrelated IDs.
func (w *Worker) deliver(parent context.Context, id string, dir recovery.Directory) (bool, error) {
	ctx, cancel := context.WithTimeout(parent, queryTimeout)
	defer cancel()
	conn, err := w.pool.Acquire(ctx)
	if err != nil {
		return false, err
	}
	var claimed bool
	err = conn.QueryRow(ctx, "SELECT pg_try_advisory_lock(hashtextextended($1, 9))", id).Scan(&claimed)
	if err != nil {
		// If the reply was lost, never put a possibly locked session back.
		discard(conn)
		return false, err
	}
	if !claimed {
		conn.Release()
		return false, nil
	}
	defer unlock(conn, id)

	e, err := eventByID(ctx, conn, id, false)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	if e.OverReservation {
		slog.Warn("charge exceeds reservation", "attempt_id", e.Attempt)
	}
	// Separate commits make the consumer durable before the marker. Borrow
	// the claim session so a batch cannot exhaust its own connection pool.
	if err = saveEvent(ctx, conn, e); err != nil {
		if dir != "" && unavailable(parent, err) {
			if spill := dir.Publish(parent, e); spill != nil {
				return true, errors.Join(err, spill)
			}
			slog.Warn("database unavailable, event buffered for replay")
		}
		// A file alone never authorizes a published_at marker.
		return true, err
	}
	tag, err := conn.Exec(ctx, `UPDATE outbox SET published_at=clock_timestamp()
 WHERE event_id=$1 AND published_at IS NULL`, id)
	if err == nil && tag.RowsAffected() != 1 {
		err = domain.ErrInvalidTransition
	}
	return true, err
}

func eventByID(ctx context.Context, db queueDB, id string, includePublished bool) (recovery.Event, error) {
	var e recovery.Event
	err := db.QueryRow(ctx, `SELECT o.event_id::text,o.request_id::text,o.attempt_id::text,o.event_kind,
 a.reserved_nanos,(o.payload->>'previous_nanos')::bigint,(o.payload->>'charged_nanos')::bigint,
 (o.payload->>'revision')::bigint,(o.payload->>'over_reservation')::boolean
 FROM outbox o LEFT JOIN attempts a USING(attempt_id,request_id)
 WHERE o.event_id=$1 AND ($2::boolean OR o.published_at IS NULL)`, id, includePublished).
		Scan(&e.ID, &e.Request, &e.Attempt, &e.Kind, &e.Reserved, &e.Previous, &e.Charged, &e.Revision, &e.OverReservation)
	return e, err
}

func unlock(conn *pgxpool.Conn, id string) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var released bool
	if err := conn.QueryRow(ctx, "SELECT pg_advisory_unlock(hashtextextended($1, 9))", id).Scan(&released); err != nil || !released {
		discard(conn)
		return
	}
	conn.Release()
}

func discard(conn *pgxpool.Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = conn.Hijack().Close(ctx)
}
