package tasks_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

func TestTaskAuthorization(t *testing.T) {
	f := start(t)
	a, b := f.node(t), f.instance(t, nil, policy)
	id := a.create(t, "one")
	body := message("plan", false)
	b.do(chat, "omit", body, "", "", 0).reason(t, 403, "forbidden")
	b.do(chat, "partial", body, id, "", 0).reason(t, 400, "invalid_request")
	b.do(chat, "partial", body, "", step(1), 0).reason(t, 400, "invalid_request")
	b.do(tasks, "create", input(), "", "", 4).reason(t, 403, "forbidden")
	for _, u := range []int{1, 2, 3, 4} {
		b.do(tasks+"/"+id, "", "", "", "", u).reason(t, 404, "not_found")
		b.do(tasks+"/"+id+"/cancel", "stop", "", "", "", u).reason(t, 404, "not_found")
		if u != 4 {
			b.do(chat, "cross", body, id, step(1), u).reason(t, 404, "not_found")
			b.do(tasks, "no-policy", input(), "", "", u).reason(t, 403, "forbidden")
		}
	}
	a.get(t, id, domain.Active, 0, 0)
	f.audit(t, 0, 1, 0, 0, 0)
	// A normal key retains the ability to call without a task.
	b.do(chat, "solo", body, "", "", 4).want(t, 200)
	a.get(t, id, domain.Active, 0, 0)
	f.audit(t, 1, 2, 1, 0, cost)
}

func TestCreateIdempotency(t *testing.T) {
	f := start(t)
	a, b := f.node(t), f.node(t)
	body := input()
	start := make(chan struct{})
	results := make(chan result, 16)
	for i := range cap(results) {
		n := []*node{a, b}[i%2]
		go func() { <-start; results <- n.do(tasks, "duplicate", body, "", "", 0) }()
	}
	close(start)
	var id, request string
	var duplicates []result
	for range cap(results) {
		r := <-results
		if r.status == 201 {
			id = r.state(t, domain.Active, 0, 0)
			request = r.id
		} else {
			r.reason(t, 409, "task_exists")
			duplicates = append(duplicates, r)
		}
	}
	if len(duplicates) != 15 {
		t.Fatalf("duplicates %d", len(duplicates))
	}
	for _, r := range duplicates {
		var out struct {
			Error struct {
				Task    string `json:"task_id"`
				Request string `json:"request_id"`
			}
		}
		check(t, json.Unmarshal(r.body, &out))
		if out.Error.Task != id || out.Error.Request != request {
			t.Fatal("wrong duplicate pointer")
		}
	}
	lookup := b.do("/gw/v1/requests/"+request, "", "", "", "", 0).want(t, 200)
	if !bytes.Contains(lookup.body, []byte(id)) || !bytes.Contains(lookup.body, []byte(`"attempts":[]`)) {
		t.Fatal("missing governance request")
	}
	b.do(tasks, "duplicate", strings.Replace(body, "500000", "400000", 1), "", "", 0).reason(t, 409, "idempotency_conflict")
	f.count(t, 1, "SELECT count(*) FROM tasks")
	f.count(t, 1, "SELECT count(*) FROM budget_accounts WHERE task_id=$1 AND limit_nanos=500000", id)
	f.audit(t, 0, 1, 0, 0, 0)
}

func TestQuotas(t *testing.T) {
	f := start(t)
	limits := policy
	limits.MaxActive, limits.CreatesPerMinute = 1, 2
	a, b := f.instance(t, nil, limits), f.instance(t, nil, limits)
	body := input()
	for _, tc := range []struct{ from, to, code string }{
		{"500000", "800001", "budget_exceeded"},
		{`"max_steps":6`, `"max_steps":7`, "task_limit"},
		{`"max_attempts":8`, `"max_attempts":9`, "task_limit"},
		{`"max_parallel":2`, `"max_parallel":3`, "task_limit"},
	} {
		a.do(tasks, "deny", strings.Replace(body, tc.from, tc.to, 1), "", "", 0).reason(t, 429, tc.code)
	}
	past := body[:strings.Index(body, `"deadline_at"`)] + `"deadline_at":"2001-01-01T00:00:00Z"}`
	b.do(tasks, "deny", past, "", "", 0).reason(t, 400, "invalid_request")
	for _, account := range []string{project, tenant} {
		f.exec(t, "UPDATE budget_accounts SET limit_nanos=400000 WHERE account_id=$1", account)
		a.do(tasks, "deny", body, "", "", 0).reason(t, 429, "budget_exceeded")
		f.exec(t, "UPDATE budget_accounts SET limit_nanos=1000000 WHERE account_id=$1", account)
	}
	results := make(chan result, 2)
	gate := make(chan struct{})
	for i, n := range []*node{a, b} {
		go func() { <-gate; results <- n.do(tasks, fmt.Sprint(i), body, "", "", 0) }()
	}
	close(gate)
	r, s := <-results, <-results
	if s.status == 201 {
		r, s = s, r
	}
	id := r.want(t, 201).state(t, domain.Active, 0, 0)
	s.reason(t, 429, "task_limit")
	a.cancel(id, "stop").want(t, 200)
	tiny := strings.Replace(body, "500000", "65999", 1)
	id = b.do(tasks, "tiny", tiny, "", "", 0).want(t, 201).state(t, domain.Active, 0, 0)
	a.do(chat, "over", message("plan", false), id, step(1), 0).reason(t, 429, "budget_exceeded")
	b.get(t, id, domain.Active, 0, 0)
	a.cancel(id, "stop2").want(t, 200)
	a.do(tasks, "another", body, "", "", 0).reason(t, 429, "rate_limited")
	a.do(tasks, "tiny", tiny, "", "", 0).reason(t, 409, "task_exists")
	f.audit(t, 0, 4, 0, 0, 0)
}

func TestExpiry(t *testing.T) {
	f := start(t)
	a, b := f.node(t), f.node(t)
	id, idle := a.create(t, "one"), b.create(t, "two")
	r := b.open(chat, "stream", message("branch", true), id, step(1), 0)
	r.want(t, 200)
	// Move only the task deadline, leaving the request context and lease
	// untouched. Neither GET nor cancel is needed for the sweep to progress.
	f.exec(t, "UPDATE tasks SET deadline_at=clock_timestamp()-interval '1 second'")
	a.do(chat, "late", message("late", false), id, step(2), 0).reason(t, 409, "task_closed")
	r.interrupted(t)
	until := time.NewTimer(3 * time.Second)
	defer until.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var n int
		check(t, f.db.QueryRow(f.ctx, "SELECT count(*) FROM tasks WHERE status='EXPIRED'").Scan(&n))
		if n == 2 {
			break
		}
		select {
		case <-ticker.C:
		case <-until.C:
			t.Fatal("sweep did not expire idle and live tasks")
		}
	}
	a.get(t, idle, domain.Expired, 0, 0)
	a.cancel(id, "cancel").want(t, 200).state(t, domain.Expired, 1, 0)
	b.get(t, id, domain.Expired, 1, 0)
	f.count(t, 1, "SELECT count(*) FROM attempts WHERE status='CANCELLED' AND billing_status='PENDING'")
	f.count(t, 0, "SELECT count(*) FROM outbox WHERE event_kind='TASK_CANCEL'")
	f.audit(t, 1, 4, 1, hold, 0)
}
