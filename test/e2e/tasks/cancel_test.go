package tasks_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

// Block B at the G05 BeginSend transaction, after registration and the
// initial unlocked recheck. A must close admission before B can proceed.
type beforeSend struct {
	offlineListener
	once             sync.Once
	entered, proceed chan struct{}
}

func (g *beforeSend) TraceQueryStart(ctx context.Context, c *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	if strings.HasPrefix(d.SQL, "SELECT coalesce(task_id::text") {
		g.once.Do(func() {
			close(g.entered)
			select {
			case <-ctx.Done():
			case <-g.proceed:
			}
		})
	}
	return g.offlineListener.TraceQueryStart(ctx, c, d)
}

func TestCancelBeforeBeginSend(t *testing.T) {
	f := start(t)
	gate := &beforeSend{entered: make(chan struct{}), proceed: make(chan struct{})}
	a, b := f.node(t), f.instance(t, gate, policy)
	resume := sync.OnceFunc(func() { close(gate.proceed) })
	defer resume()
	id := a.create(t, "create")
	resultCh := make(chan result, 1)
	go func() { resultCh <- b.do(chat, "send", message("plan", false), id, step(1), 0) }()
	select {
	case <-gate.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("BeginSend barrier missed")
	}
	f.count(t, 1, "SELECT count(*) FROM attempts WHERE status='RESERVED' AND billing_status='HELD'")
	a.cancel(id, "cancel").want(t, 202).state(t, domain.Cancelling, 1, 1)
	resume()
	(<-resultCh).reason(t, 409, "task_closed")
	a.get(t, id, domain.TaskCancelled, 1, 0)
	f.count(t, 1, "SELECT count(*) FROM attempts WHERE status='CANCELLED' AND billing_status='RELEASED'")
	f.audit(t, 0, 3, 1, 0, 0)
}

func TestCancelEventRollbackAndReplay(t *testing.T) {
	f := start(t)
	a, b := f.node(t), f.node(t)
	id := a.create(t, "create")
	first := b.open(chat, "one", message("one", true), id, step(1), 0)
	first.want(t, 200)
	second := b.open(chat, "two", message("two", true), id, step(2), 0)
	second.want(t, 200)
	f.exec(t, "REVOKE INSERT (payload) ON outbox FROM "+f.role)
	a.cancel(id, "cancel").reason(t, 503, "unavailable")
	b.get(t, id, domain.Active, 2, 2)
	f.count(t, 0, "SELECT count(*) FROM gateway_requests WHERE api_operation='tasks.cancel'")
	f.exec(t, "GRANT INSERT (payload) ON outbox TO "+f.role)
	// Spoofed or out-of-order hints cannot stop ACTIVE work.
	f.exec(t, "NOTIFY gateway_tasks, 'CANCELLED'")
	f.exec(t, "NOTIFY gateway_tasks, 'EXPIRED'")
	a.cancel(id, "cancel").want(t, 202).state(t, domain.Cancelling, 2, 2)
	first.interrupted(t)
	second.interrupted(t)
	b.cancel(id, "cancel").want(t, 200).state(t, domain.TaskCancelled, 2, 0)
	a.cancel(id, "again").want(t, 200).state(t, domain.TaskCancelled, 2, 0)
	f.count(t, 1, "SELECT count(*) FROM outbox WHERE event_kind='TASK_CANCEL' AND attempt_id IS NULL")
	f.count(t, 2, "SELECT count(*) FROM attempts WHERE status='CANCELLED' AND billing_status='PENDING'")
	f.audit(t, 2, 5, 2, 2*hold, 0)
}

func TestConcurrentCancelKey(t *testing.T) {
	f := start(t)
	a, b := f.node(t), f.node(t)
	one, two := a.create(t, "one"), b.create(t, "two")
	gate := make(chan struct{})
	results := make(chan result, 2)
	go func() { <-gate; results <- a.cancel(one, "same") }()
	go func() { <-gate; results <- b.cancel(two, "same") }()
	close(gate)
	r, s := <-results, <-results
	if s.status == 200 {
		r, s = s, r
	}
	id := r.want(t, 200).state(t, domain.TaskCancelled, 0, 0)
	s.reason(t, 409, "idempotency_conflict")
	if id == one {
		a.get(t, two, domain.Active, 0, 0)
	} else {
		b.get(t, one, domain.Active, 0, 0)
	}
	f.count(t, 1, "SELECT count(*) FROM outbox WHERE event_kind='TASK_CANCEL'")
	f.audit(t, 0, 3, 0, 0, 0)
}
