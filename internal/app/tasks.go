package app

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/luzhuzai/l-ai-gateway/internal/access/common"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/engine"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
	"github.com/luzhuzai/l-ai-gateway/internal/observe"
	taskstore "github.com/luzhuzai/l-ai-gateway/internal/store/task"
	"github.com/luzhuzai/l-ai-gateway/internal/task"
)

// NewTaskHandler uses one pool, authorization boundary and engine for all
// routes. Drain the handler and call release before closing the borrowed pool.
func NewTaskHandler(ctx context.Context, c Config, pool *pgxpool.Pool, policies map[domain.Principal]task.Policy) (http.Handler, func(), error) {
	deps, release, err := c.taskDependencies(ctx, pool, policies)
	if err != nil {
		return nil, nil, err
	}
	h, err := handler(deps)
	if err != nil {
		release()
		return nil, nil, err
	}
	return h, release, nil
}

type taskLedger struct {
	engine.Ledger
	store    *taskstore.Store
	watch    *task.Watcher
	policies map[domain.Principal]task.Policy
}

// The current Grant has a ManageTasks switch but no numeric limits.
// Use the documented Agent profile and share each principal's creation
// quota across all its credentials. Parent account ceilings still apply.
func (c Config) taskPolicies() map[domain.Principal]task.Policy {
	policies := make(map[domain.Principal]task.Policy)
	for _, g := range c.Keys {
		if !g.ManageTasks {
			continue
		}
		p := g.Principal
		p.Tenant = domain.TenantID(identity.UUID(string(p.Tenant)))
		p.Project = domain.ProjectID(identity.UUID(string(p.Project)))
		p.ID = domain.PrincipalID(identity.UUID(string(p.ID)))
		policies[p] = task.Policy{MaxBudget: 25_000_000, MaxSteps: 6, MaxParallel: 2, MaxAttempts: 8, MaxActive: 8, CreatesPerMinute: 30}
	}
	return policies
}

func (c Config) taskDependencies(ctx context.Context, pool *pgxpool.Pool, policies map[domain.Principal]task.Policy) (Dependencies, func(), error) {
	if pool == nil {
		return Dependencies{}, nil, domain.InvalidRequest
	}
	for p, v := range policies {
		if !p.Valid() || !v.Valid() {
			return Dependencies{}, nil, domain.InvalidRequest
		}
	}
	d, release, err := c.dependencies(pool)
	if err != nil {
		return Dependencies{}, nil, err
	}
	manage := slices.ContainsFunc(c.Keys, func(g Grant) bool { return g.ManageTasks })
	store := taskstore.New(pool, d.NewID, manage)
	if err := store.CheckPermissions(ctx); err != nil {
		release()
		return Dependencies{}, nil, err
	}
	watch := task.NewWatcher(store)
	d.Ledger = &taskLedger{Ledger: d.Ledger, store: store, watch: watch, policies: maps.Clone(policies)}
	stop := watch.Start()
	return d, func() { stop(); release() }, nil
}

func registerTasks(mux *http.ServeMux, deps Dependencies) error {
	l, ok := deps.Ledger.(*taskLedger)
	if !ok {
		return nil
	}
	handle := func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		q, in, ok := common.Task(ctx)
		if !ok || !common.Authorized(ctx) {
			reject(w, domain.Unauthorized)
			return
		}
		span := observe.From(w)
		q.ConfigVersion = span.Version()
		start := time.Now()
		st, err := l.store.Apply(ctx, q, task.Spec(in), l.policies[q.Principal])
		span.TaskTransaction(start)
		if err == nil {
			span.Task(domain.TaskRef{Task: st.ID})
		}
		if err == nil && st.Status != domain.Active {
			l.watch.Stop(st.ID)
		}
		if !common.Authorized(ctx) {
			reject(w, domain.Unauthorized)
			return
		}
		span.Failed(err)
		if conflict, ok := errors.AsType[*domain.Conflict](err); ok && conflict.Reason == domain.TaskExists {
			write(w, http.StatusConflict, map[string]any{"error": map[string]any{
				"type": "conflict", "code": conflict.Reason, "message": "Task already exists",
				"task_id": conflict.TaskID, "request_id": conflict.RequestID}})
			return
		}
		if err != nil {
			reject(w, err)
			return
		}
		status := http.StatusOK
		if q.Operation == domain.TasksCreate {
			status = http.StatusCreated
		}
		if q.Operation == domain.TasksCancel && st.Status == domain.Cancelling {
			status = http.StatusAccepted
		}
		write(w, status, st)
	}
	mux.HandleFunc("POST /gw/v1/tasks", handle)
	mux.HandleFunc("GET /gw/v1/tasks/{task_id}", handle)
	mux.HandleFunc("POST /gw/v1/tasks/{task_id}/cancel", handle)
	return nil
}

// Run wraps the embedded Engine.Run on a request-local copy of Dependencies.
// The child context reaches the sink, the provider and outcome classification.
// The engine retains its independent settlement context.
func (d Dependencies) Run(parent context.Context, in domain.Intent, open engine.OpenSink) error {
	return d.run(parent, in, nil, open)
}

func (d Dependencies) run(parent context.Context, in domain.Intent, span *observe.Request, open engine.OpenSink) error {
	run := func(ctx context.Context) error {
		if span != nil {
			d.Engine = span.Engine(d.Engine)
		}
		return d.Engine.Run(ctx, in, open)
	}
	id := in.Request.Ref.Task
	if id == "" {
		return run(parent)
	}
	l, ok := d.Ledger.(*taskLedger)
	if !ok {
		return domain.Unavailable
	}
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	tracked := &taskCall{taskLedger: l, id: id, cancel: func() {
		if span != nil {
			span.Cancel()
		}
		cancel(domain.TaskClosed)
	}}
	defer tracked.release()
	d.Ledger = tracked
	err := run(ctx)
	if err != nil && errors.Is(context.Cause(ctx), domain.TaskClosed) {
		return domain.TaskClosed
	}
	return err
}

type taskCall struct {
	*taskLedger
	id      domain.TaskID
	cancel  context.CancelFunc
	untrack func()
}

func (c *taskCall) release() {
	if c.untrack != nil {
		c.untrack()
	}
}

func (c *taskCall) Claim(ctx context.Context, k domain.Lease) (engine.FinishFunc, error) {
	c.release()
	c.untrack = c.watch.Track(c.id, k.AttemptID, c.cancel)
	// Close the registration gap. The authoritative BeginSend still checks
	// ACTIVE and clock_timestamp under the very same row lock as cancellation.
	closed, err := c.store.Closed(ctx, []domain.TaskID{c.id})
	if err != nil {
		return nil, err
	}
	if len(closed) > 0 {
		c.watch.Stop(c.id)
		return nil, domain.TaskClosed
	}
	finish, err := c.Ledger.Claim(ctx, k)
	if errors.Is(err, domain.TaskClosed) {
		c.watch.Stop(c.id)
	}
	return finish, err
}
