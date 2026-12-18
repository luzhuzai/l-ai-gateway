// Package store implements the gateway ledger on PostgreSQL 16.
package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
)

type Ledger struct {
	pool  *pgxpool.Pool
	newID ports.NewID
}

// New borrows a runtime-role pool. newID must be local and concurrency-safe.
func New(pool *pgxpool.Pool, newID ports.NewID) *Ledger {
	return &Ledger{pool: pool, newID: newID}
}

const timeout = 5 * time.Second

// No implicit retries: even a lost Commit response cannot confer a send permit.
func (l *Ledger) transaction(ctx context.Context, fn func(pgx.Tx) error) error {
	tx, err := l.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer func() {
		c, stop := context.WithTimeout(context.Background(), time.Second)
		defer stop()
		_ = tx.Rollback(c)
	}()
	if err := fn(tx); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.NotFound
		}
		if e, ok := errors.AsType[*pgconn.PgError](err); ok {
			switch e.Code {
			case "LG001":
				return domain.BudgetExceeded
			case "LG002":
				return domain.DeadlineExceeded
			}
		}
		return err
	}
	return tx.Commit(ctx)
}

func changed(tag pgconn.CommandTag, err error) error {
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrInvalidTransition
	}
	return nil
}

func validID[T ~string](id T) bool {
	var u pgtype.UUID
	return len(id) == 36 && u.Scan(string(id)) == nil && u.String() == string(id)
}

func validPrincipal(p domain.Principal) bool {
	return validID(p.Tenant) && validID(p.Project) && validID(p.ID)
}

type task struct {
	status   domain.TaskStatus
	deadline time.Time
}

func lockTask(ctx context.Context, tx pgx.Tx, p domain.Principal, id domain.TaskID) (task, error) {
	var t task
	if id == "" {
		return t, nil
	}
	err := tx.QueryRow(ctx, `SELECT status,deadline_at FROM tasks
		WHERE task_id=$1 AND tenant_id=$2 AND project_id=$3 AND principal_id=$4 FOR UPDATE`,
		id, p.Tenant, p.Project, p.ID).Scan(&t.status, &t.deadline)
	return t, err
}

func (t task) open(now time.Time) bool {
	return t.status == "" || t.status == domain.Active && now.Before(t.deadline)
}
