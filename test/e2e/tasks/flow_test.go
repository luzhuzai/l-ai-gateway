package tasks_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
	"github.com/luzhuzai/l-ai-gateway/internal/store"
	"github.com/luzhuzai/l-ai-gateway/internal/task"
)

const chat = "/v1/chat/completions"

func message(content string, stream bool) string {
	return fmt.Sprintf(`{"model":"chat-standard","messages":[{"role":"user","content":%q}],"max_completion_tokens":8,"stream":%t}`, content, stream)
}

func step(i int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", i) }

func (r result) state(t *testing.T, status domain.TaskStatus, steps, live int32) string {
	t.Helper()
	var st task.State
	check(t, json.Unmarshal(r.body, &st))
	if identity.UUID(string(st.ID)) == "" || st.Status != status || st.StepsUsed != steps ||
		st.AttemptsUsed != steps || st.CurrentParallel != live || st.DeadlineAt.IsZero() ||
		st.BudgetNanos <= 0 || st.MaxAttempts <= 0 || st.MaxSteps <= 0 || st.MaxParallel <= 0 {
		t.Fatalf("state=%s steps=%d attempts=%d live=%d", st.Status, st.StepsUsed, st.AttemptsUsed, st.CurrentParallel)
	}
	return string(st.ID)
}

func (r result) reason(t *testing.T, status int, code string) {
	t.Helper()
	r.want(t, status)
	var out struct{ Error struct{ Code string } }
	check(t, json.Unmarshal(r.body, &out))
	if out.Error.Code != code {
		t.Fatalf("got %q want %q", out.Error.Code, code)
	}
}

func (n *node) create(t *testing.T, key string) string {
	t.Helper()
	return n.do(tasks, key, input(), "", "", 0).want(t, 201).state(t, domain.Active, 0, 0)
}

func (n *node) get(t *testing.T, id string, status domain.TaskStatus, steps, live int32) {
	t.Helper()
	if n.do(tasks+"/"+id, "", "", "", "", 0).want(t, 200).state(t, status, steps, live) != id {
		t.Fatal("wrong task")
	}
}

func (n *node) cancel(id, key string) result {
	return n.do(tasks+"/"+id+"/cancel", key, "", "", "", 0)
}

func (r response) complete(t *testing.T) {
	t.Helper()
	out := r.read().want(t, 200)
	if bytes.Count(out.body, []byte("[DONE]")) != 1 {
		t.Fatal("missing complete stream")
	}
}

func (r response) interrupted(t *testing.T) {
	t.Helper()
	out := r.read().want(t, 200)
	if !bytes.Contains(out.body, []byte("data:")) || bytes.Contains(out.body, []byte("[DONE]")) {
		t.Fatal("unexpected terminal frame")
	}
}

// The application fixture alone invokes a fixed local, read-only tool.
// Generated text never selects actions or tool arguments.
func readOnlyTool(branch int) string { return fmt.Sprintf("fixture-branch-%d", branch) }

func TestV28(t *testing.T) {
	f := start(t)
	a, b := f.node(t), f.node(t)
	id := a.create(t, "create")
	a.do(chat, "plan", message("plan", false), id, step(1), 0).want(t, 200)
	start := make(chan struct{})
	results := make(chan response, 3)
	for i, n := range []*node{a, b, b} {
		go func() {
			content := readOnlyTool(i)
			<-start
			results <- n.open(chat, fmt.Sprint(i), message(content, true), id, step(i+2), 0)
		}()
	}
	close(start)
	var live []response
	for range 3 {
		r := <-results
		check(t, r.err)
		if r.status == 200 {
			live = append(live, r)
		} else {
			r.read().reason(t, 429, "task_limit")
		}
	}
	if len(live) != 2 {
		t.Fatalf("active=%d", len(live))
	}
	a.get(t, id, domain.Active, 3, 2)
	f.audit(t, 3, 4, 3, 2*hold, cost)
	f.count(t, 2, "SELECT count(*) FROM attempts WHERE status='STREAMING' AND billing_status='HELD'")
	f.release()
	for _, r := range live {
		r.complete(t)
	}
	b.do(chat, "summary", message("summary", false), id, step(5), 0).want(t, 200)
	b.get(t, id, domain.Active, 4, 0)
	f.audit(t, 4, 5, 4, 0, 4*cost)
}

func TestV29(t *testing.T) {
	f := start(t)
	a, b := f.node(t), f.node(t)
	id := a.create(t, "one")
	one := a.do(chat, "step-key", message("plan", false), id, step(1), 0).want(t, 200)
	b.do(chat, "changed", message("plan", false), id, step(1), 0).reason(t, 409, "step_conflict")
	dup := b.do(chat, "step-key", message("plan", false), id, step(1), 0)
	dup.reason(t, 409, "request_exists")
	if !bytes.Contains(dup.body, []byte(one.id)) {
		t.Fatal("missing original request")
	}
	b.do(chat, "step-key", message("changed", false), id, step(1), 0).reason(t, 409, "idempotency_conflict")
	b.get(t, id, domain.Active, 1, 0)
	b.cancel(id, "stop").want(t, 200).state(t, domain.TaskCancelled, 1, 0)
	f.audit(t, 1, 3, 1, 0, cost)
}

// Deny only LISTEN on B. Ordinary queries, including the one-second batch,
// still use real sessions. No NOTIFY can make it into this node.
type offlineListener struct{ denied, checks atomic.Int32 }

func (l *offlineListener) TraceQueryStart(ctx context.Context, c *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	if strings.HasPrefix(d.SQL, "LISTEN ") {
		l.denied.Add(1)
		ctx, cancel := context.WithCancel(ctx)
		cancel()
		return ctx
	}
	if strings.Contains(d.SQL, "task_id=ANY") {
		l.checks.Add(1)
	}
	return ctx
}

func (*offlineListener) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func TestV30(t *testing.T) {
	f := start(t)
	lost := new(offlineListener)
	a, b := f.node(t), f.instance(t, lost, policy)
	id, otherID := a.create(t, "one"), b.create(t, "two")
	b.do(chat, "plan", message("plan", false), id, step(1), 0).want(t, 200)
	r := b.open(chat, "part", message("part", true), id, step(2), 0)
	r.want(t, 200)
	otherStream := b.open(chat, "other", message("other", true), otherID, step(2), 0)
	otherStream.want(t, 200)
	before := lost.checks.Load()
	a.cancel(id, "cancel").want(t, 202).state(t, domain.Cancelling, 2, 1)
	b.do(chat, "late", message("late", false), id, step(3), 0).reason(t, 409, "task_closed")
	r.interrupted(t)
	if lost.denied.Load() == 0 || lost.checks.Load() <= before {
		t.Fatal("lost notification or batch not exercised")
	}
	a.cancel(id, "cancel").want(t, 200).state(t, domain.TaskCancelled, 2, 0)
	a.cancel(otherID, "cancel").reason(t, 409, "idempotency_conflict")
	b.get(t, otherID, domain.Active, 1, 1)
	b.do(chat, "later", message("late", false), id, step(4), 0).reason(t, 409, "task_closed")
	f.count(t, 1, `SELECT count(*) FROM attempts WHERE request_id=$1 AND status='CANCELLED'
 AND billing_status='PENDING' AND finish_meta->>'cancel_requested'='true'`, r.id)
	f.count(t, 1, "SELECT count(*) FROM outbox WHERE event_kind='TASK_CANCEL' AND payload->>'task_id'=$1", id)
	f.count(t, 1, "SELECT count(*) FROM budget_accounts WHERE task_id=$1 AND held_nanos=$2 AND spent_nanos=$3", id, hold, cost)
	f.release()
	otherStream.complete(t)
	b.get(t, otherID, domain.Active, 1, 0)
	f.audit(t, 3, 6, 3, hold, 2*cost)
	// A later, verified bill releases just the unknown hold. Replaying it
	// neither charges again nor reopens the cancelled task.
	pool, err := pgxpool.New(f.ctx, f.cfg.DatabaseURL)
	check(t, err)
	defer pool.Close()
	ledger := store.New(pool, identity.NewID)
	lease := domain.Lease{Principal: owner, RequestID: domain.RequestID(r.id)}
	bill := store.Bill{Line: "synthetic-line", Revision: 1, Amount: 10000}
	check(t, f.db.QueryRow(f.ctx, `SELECT a.attempt_id::text,a.attempt_no,a.reserved_nanos,a.price_version,r.deadline_at,a.provider_ref,a.provider_request_id
 FROM attempts a JOIN gateway_requests r USING(request_id) WHERE request_id=$1`, r.id).
		Scan(&lease.AttemptID, &lease.Number, &lease.ReservedNanos, &lease.PriceVersion, &lease.Deadline, &bill.ProviderRef, &bill.ProviderRequestID))
	for range 2 {
		check(t, ledger.ApplyBill(f.ctx, lease, bill))
	}
	b.get(t, id, domain.TaskCancelled, 2, 0)
	f.count(t, 1, "SELECT count(*) FROM budget_accounts WHERE task_id=$1 AND held_nanos=0 AND spent_nanos=$2", id, cost+10000)
	f.audit(t, 3, 6, 3, 0, 2*cost+10000)
	for range 3 {
		select {
		case e := <-f.finished:
			if e.Number == 2 && e.Outcome != "cancelled" {
				t.Fatalf("upstream outcome=%s", e.Outcome)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("upstream not drained")
		}
	}
}
