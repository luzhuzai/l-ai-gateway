// Package taskstore persists governance requests alongside the G05 ledger.
package taskstore

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/task"
)

type Store struct {
	pool   *pgxpool.Pool
	newID  ports.NewID
	manage bool
}

func New(pool *pgxpool.Pool, newID ports.NewID, manage bool) *Store {
	return &Store{pool: pool, newID: newID, manage: manage}
}

// CheckPermissions fails startup for a management grant on the old G05
// runtime role. Chat-only instances can still observe remote cancellation.
func (s *Store) CheckPermissions(parent context.Context) error {
	if !s.manage {
		return nil
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	var ok bool
	err := s.pool.QueryRow(ctx, `SELECT bool_and(has_column_privilege(rel,col,priv))
 FROM (VALUES
 ('tasks','UPDATE','status'),
 ('tasks','INSERT','task_id tenant_id project_id principal_id status deadline_at max_steps max_parallel max_attempts created_at'),
 ('budget_accounts','SELECT','tenant_id project_id principal_id task_id limit_nanos'),
 ('budget_accounts','INSERT','account_id tenant_id project_id principal_id task_id limit_nanos'),
 ('outbox','INSERT','event_id request_id event_kind dedup_key payload')
 ) AS perms(rel,priv,cols), unnest(string_to_array(cols,' ')) AS col`).Scan(&ok)
	if err != nil || !ok {
		return errors.New("task management permissions unavailable")
	}
	return nil
}

// Apply accepts the sanitized common.Task operation. GET has no operation
// and never creates a request. Never expose a result on uncertain commit.
func (s *Store) Apply(parent context.Context, q domain.Request, spec task.Spec, policy task.Policy) (task.State, error) {
	ctx, stop := context.WithTimeout(parent, 5*time.Second)
	defer stop()
	var state task.State
	var notify bool
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return task.State{}, err
	}
	defer func() {
		c, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = tx.Rollback(c)
	}()
	switch q.Operation {
	case domain.TasksCreate:
		state, err = s.create(ctx, tx, q, spec, policy)
	case "", domain.TasksCancel:
		state, notify, err = s.locked(ctx, tx, q)
	default:
		err = domain.InvalidRequest
	}
	if err != nil {
		// A different task may simultaneously bind this cancellation key.
		// Roll back before looking for the winner. Never retry a mutation.
		if e, ok := errors.AsType[*pgconn.PgError](err); ok && e.Code == "23505" && e.TableName == "gateway_requests" {
			if rb := tx.Rollback(ctx); rb != nil {
				return task.State{}, rb
			}
			if _, conflict := existing(ctx, s.pool, q); conflict != nil {
				return task.State{}, conflict
			}
		}
		return task.State{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return task.State{}, err
	}
	if notify {
		s.broadcast(ctx)
	}
	return state, nil
}

type querier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func existing(ctx context.Context, db querier, q domain.Request) (bool, error) {
	p := q.Principal
	var c domain.Conflict
	var same bool
	err := db.QueryRow(ctx, `SELECT request_id::text,task_id::text,body_hmac=$6
 FROM gateway_requests WHERE tenant_id=$1 AND project_id=$2 AND principal_id=$3
 AND api_operation=$4 AND key_hmac=$5`, p.Tenant, p.Project, p.ID, q.Operation, q.KeyHMAC[:], q.BodyHMAC[:]).Scan(&c.RequestID, &c.TaskID, &same)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return false, nil
	case err != nil:
		return false, err
	case !same || (q.Operation == domain.TasksCancel && c.TaskID != q.Ref.Task):
		return true, domain.IdempotencyConflict
	case q.Operation == domain.TasksCreate:
		c.Reason = domain.TaskExists
		return true, &c
	}
	return true, nil
}

func record(ctx context.Context, tx pgx.Tx, q domain.Request) error {
	p := q.Principal
	_, err := tx.Exec(ctx, `INSERT INTO gateway_requests(request_id,tenant_id,project_id,principal_id,
 api_operation,key_hmac,body_hmac,task_id,status,config_version,deadline_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,'SUCCEEDED',$9,$10)`, q.ID, p.Tenant, p.Project, p.ID, q.Operation, q.KeyHMAC[:], q.BodyHMAC[:], q.Ref.Task, q.ConfigVersion, q.Deadline)
	return err
}

func (s *Store) create(ctx context.Context, tx pgx.Tx, q domain.Request, spec task.Spec, policy task.Policy) (task.State, error) {
	var zero task.State
	p := q.Principal
	// There may be no task rows yet. Serialize only this principal's creates,
	// then read quotas in a new READ COMMITTED statement.
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,10))`, string(p.Tenant)+"/"+string(p.Project)+"/"+string(p.ID))
	if err != nil {
		return zero, err
	}
	if _, err = existing(ctx, tx, q); err != nil {
		return zero, err
	}
	var now time.Time
	if err = tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&now); err != nil {
		return zero, err
	}
	spec.DeadlineAt = spec.DeadlineAt.UTC().Truncate(time.Microsecond)
	if err = policy.Check(spec, now); err != nil {
		return zero, err
	}
	var active, recent int64
	err = tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE (status='ACTIVE' AND deadline_at>$4)
 OR (status='CANCELLING' AND current_parallel>0)),
 count(*) FILTER (WHERE created_at>$4::timestamptz-interval '1 minute')
 FROM tasks WHERE tenant_id=$1 AND project_id=$2 AND principal_id=$3`, p.Tenant, p.Project, p.ID, now).Scan(&active, &recent)
	if err != nil {
		return zero, err
	}
	if recent >= int64(policy.CreatesPerMinute) {
		return zero, domain.RateLimited
	}
	if active >= int64(policy.MaxActive) {
		return zero, domain.TaskLimit
	}
	// Check both hard ceilings. Only Reserve may place a hold.
	var allowed bool
	err = tx.QueryRow(ctx, `SELECT count(*)=2 AND min(limit_nanos)>=$3 FROM budget_accounts
 WHERE tenant_id=$1 AND (project_id IS NULL OR project_id=$2) AND task_id IS NULL`, p.Tenant, p.Project, spec.BudgetNanos).Scan(&allowed)
	if err != nil {
		return zero, err
	}
	if !allowed {
		return zero, domain.BudgetExceeded
	}
	id, err := s.newID()
	if err != nil {
		return zero, err
	}
	account, err := s.newID()
	if err != nil {
		return zero, err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO tasks(task_id,tenant_id,project_id,principal_id,status,deadline_at,max_steps,max_parallel,max_attempts,created_at)
 SELECT $1,$2,$3,$4,'ACTIVE',$5,$6,$7,$8,clock_timestamp() WHERE $5::timestamptz>clock_timestamp()`,
		id, p.Tenant, p.Project, p.ID, spec.DeadlineAt, spec.MaxSteps, spec.MaxParallel, spec.MaxAttempts)
	if err != nil {
		return zero, err
	}
	if tag.RowsAffected() != 1 {
		return zero, domain.InvalidRequest
	}
	q.Ref.Task = domain.TaskID(id)
	if err = record(ctx, tx, q); err != nil {
		return zero, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO budget_accounts(account_id,tenant_id,project_id,principal_id,task_id,limit_nanos)
 VALUES($1,$2,$3,$4,$5,$6)`, account, p.Tenant, p.Project, p.ID, id, spec.BudgetNanos)
	if err != nil {
		return zero, err
	}
	return task.State{Spec: spec, ID: q.Ref.Task, Status: domain.Active}, nil
}

// This is the same tasks row locked by Reserve, BeginSend and Finish.
// Read time *after* acquiring it. An earlier statement may have waited.
func (s *Store) locked(ctx context.Context, tx pgx.Tx, q domain.Request) (task.State, bool, error) {
	p := q.Principal
	var st task.State
	err := tx.QueryRow(ctx, `SELECT t.task_id::text,t.status,t.deadline_at,t.max_steps,t.max_attempts,t.max_parallel,
 t.steps_used,t.attempts_used,t.current_parallel,b.limit_nanos
 FROM tasks t JOIN budget_accounts b USING(tenant_id,project_id,principal_id,task_id)
 WHERE t.task_id=$1 AND t.tenant_id=$2 AND t.project_id=$3 AND t.principal_id=$4 FOR UPDATE OF t`,
		q.Ref.Task, p.Tenant, p.Project, p.ID).Scan(&st.ID, &st.Status, &st.DeadlineAt, &st.MaxSteps, &st.MaxAttempts, &st.MaxParallel,
		&st.StepsUsed, &st.AttemptsUsed, &st.CurrentParallel, &st.BudgetNanos)
	if errors.Is(err, pgx.ErrNoRows) {
		return st, false, domain.NotFound
	}
	if err != nil {
		return st, false, err
	}
	st.DeadlineAt = st.DeadlineAt.UTC()
	cancel := q.Operation == domain.TasksCancel
	if cancel {
		found, err := existing(ctx, tx, q)
		if err != nil {
			return st, false, err
		}
		if !found {
			if err = record(ctx, tx, q); err != nil {
				return st, false, err
			}
		}
	}
	var now time.Time
	if err = tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&now); err != nil {
		return st, false, err
	}
	old := st.Status
	starting := false
	switch {
	case old == domain.Active && !now.Before(st.DeadlineAt):
		st.Status = domain.Expired
	case old == domain.Active && cancel:
		starting = true
		st.Status = domain.Cancelling
	}
	if st.Status == domain.Cancelling && st.CurrentParallel == 0 {
		st.Status = domain.TaskCancelled
	}
	if st.Status == old {
		return st, false, nil
	}
	if err = old.Transition(st.Status); err != nil {
		return st, false, err
	}
	_, err = tx.Exec(ctx, `UPDATE tasks SET status=$2 WHERE task_id=$1`, st.ID, st.Status)
	if err != nil {
		return st, false, err
	}
	if starting {
		id, err := s.newID()
		if err != nil {
			return st, false, err
		}
		_, err = tx.Exec(ctx, `INSERT INTO outbox(event_id,request_id,event_kind,dedup_key,payload)
 VALUES ($1,$2,'TASK_CANCEL',$3,jsonb_build_object('task_id',$4::text))`, id, q.ID, "TASK_CANCEL/"+string(st.ID), st.ID)
		if err != nil {
			return st, false, err
		}
	}
	return st, st.CurrentParallel > 0, nil
}
