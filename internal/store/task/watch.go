package taskstore

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

// The outbox and state have committed already. Hints need no identifiers,
// and notification failure cannot roll back cancellation.
func (s *Store) broadcast(parent context.Context) {
	ctx, cancel := context.WithTimeout(parent, 250*time.Millisecond)
	defer cancel()
	if _, err := s.pool.Exec(ctx, "NOTIFY gateway_tasks"); err != nil {
		slog.Warn("task notification failed")
	}
}

// Listen owns a dedicated session. Never put LISTEN state back in the pool.
func (s *Store) Listen(parent context.Context, wake func()) error {
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	c, err := s.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	conn := c.Hijack()
	defer func() {
		ctx, stop := context.WithTimeout(context.Background(), time.Second)
		defer stop()
		_ = conn.Close(ctx)
	}()
	if _, err = conn.Exec(ctx, "LISTEN gateway_tasks"); err != nil {
		return err
	}
	cancel()
	wake()
	for parent.Err() == nil {
		wait, stop := context.WithTimeout(parent, 30*time.Second)
		_, err = conn.WaitForNotification(wait)
		stop()
		if errors.Is(err, context.DeadlineExceeded) {
			continue
		}
		if err != nil {
			return err
		}
		wake()
	}
	return parent.Err()
}

// Local IDs originate only from successful reservations. ACTIVE past its
// deadline is closed even if the maintenance transaction has not run yet.
func (s *Store) Closed(parent context.Context, ids []domain.TaskID) ([]domain.TaskID, error) {
	ctx, cancel := context.WithTimeout(parent, 750*time.Millisecond)
	defer cancel()
	rows, err := s.pool.Query(ctx, `SELECT task_id::text FROM tasks
 WHERE task_id=ANY($1::uuid[]) AND (status<>'ACTIVE' OR deadline_at<=clock_timestamp())`, ids)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[domain.TaskID])
}

// Sweep also covers idle tasks and calls finalized by another instance
// or the recovery worker. No attempt, hold or charge is changed here.
func (s *Store) Sweep(parent context.Context) error {
	if !s.manage {
		return nil
	}
	ctx, cancel := context.WithTimeout(parent, 500*time.Millisecond)
	defer cancel()
	_, err := s.pool.Exec(ctx, `WITH due AS (
 SELECT task_id FROM tasks WHERE (status='ACTIVE' AND deadline_at<=statement_timestamp())
 OR (status='CANCELLING' AND current_parallel=0)
 ORDER BY deadline_at,task_id LIMIT 128 FOR UPDATE
 )
 UPDATE tasks t SET status=CASE WHEN t.status='ACTIVE' THEN 'EXPIRED' ELSE 'CANCELLED' END
 FROM due WHERE t.task_id=due.task_id`)
	return err
}
