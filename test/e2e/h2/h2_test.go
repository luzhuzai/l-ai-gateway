//go:build h2_integration

package h2_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/identity"
	"github.com/luzhuzai/l-ai-gateway/internal/testclock"
	"github.com/luzhuzai/l-ai-gateway/internal/testprovider"
)

const (
	input     = `{"model":"chat-standard","messages":[{"role":"user","content":"` + prompt + `"}],"max_completion_tokens":8`
	ordinary  = input + "}"
	streaming = input + `,"stream":true}`
)

func TestH2(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "gateway")
	build, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	if out, err := exec.CommandContext(build, "go", "build", "-race", "-o", exe, "../../../cmd/gateway").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	t.Run("configured", func(t *testing.T) {
		f := start(t, exe, testprovider.Config{})
		f.exec(t, "REVOKE UPDATE (charged_nanos) ON attempts FROM "+f.role)
		f.want(t, "/readyz", "", 0, 503)
		f.exec(t, "GRANT UPDATE (charged_nanos) ON attempts TO "+f.role)
		f.want(t, "/readyz", "", 0, 200)
		check(t, f.up.Close())
		f.want(t, "/readyz", "", 0, 503)
		if f.up.Received() != 0 {
			t.Fatal("health check generated a chat")
		}
		t.Log("configured ready=200 missing settlement grant=503 restored=200 upstream closed=503")
	})
	for _, tc := range []struct {
		name, body, phase string
		code              int
	}{
		{"JSON", ordinary, "SENDING", 503}, {"SSE", streaming, "STREAMING", 200},
	} {
		t.Run("finish_failure_"+tc.name, func(t *testing.T) {
			f := start(t, exe, testprovider.Config{})
			// Simulate a storage failure specifically on the settlement UPDATE.
			f.exec(t, "REVOKE UPDATE (charged_nanos) ON attempts FROM "+f.role)
			r := f.want(t, chat, tc.body, 0, tc.code)
			if bytes.Contains(r.body, []byte("[DONE]")) ||
				tc.code == 503 && (!bytes.Contains(r.body, []byte("unavailable")) || bytes.Contains(r.body, []byte("choices"))) ||
				tc.code == 200 && bytes.Count(r.body, []byte("event: error")) != 1 {
				t.Fatal("incorrect terminal response")
			}
			f.want(t, chat, tc.body, 0, 409)
			if f.up.Received() != 1 {
				t.Fatal("replayed upstream after unconfirmed settlement")
			}
			f.count(t, 1, "SELECT count(*) FROM gateway_requests WHERE status='RUNNING' AND request_id=$1", r.id)
			f.count(t, 1, "SELECT count(*) FROM attempts WHERE status=$1 AND billing_status='HELD' AND provider_request_id='fake-1'", tc.phase)
			f.count(t, 1, "SELECT count(*) FROM outbox WHERE event_kind='HELD'")
			f.count(t, 2, "SELECT count(*) FROM budget_postings WHERE held_delta_nanos=$1 AND spent_delta_nanos=0", hold)
			f.count(t, 2, "SELECT count(*) FROM budget_accounts WHERE held_nanos=$1 AND spent_nanos=0", hold)
		})
	}
	t.Run("dial_failure", func(t *testing.T) {
		f := start(t, exe, testprovider.Config{})
		check(t, f.up.Close())
		r := f.want(t, chat, ordinary, 0, 502)
		if f.up.Received() != 0 {
			t.Fatal("unexpected physical POST")
		}
		state := f.want(t, lookup+r.id, "", 0, 200)
		if !bytes.Contains(state.body, []byte(`"billing_status":"RELEASED"`)) || bytes.Contains(state.body, []byte("charged_nanos")) {
			t.Fatal("unconfirmed release")
		}
		f.count(t, 1, `SELECT count(*) FROM gateway_requests r JOIN attempts a USING(request_id)
 WHERE r.request_id=$1 AND r.status='FAILED' AND a.status='FAILED' AND a.billing_status='RELEASED'
 AND a.reserved_nanos=$2 AND a.provider_request_id IS NULL AND a.finish_meta @> '{"execution":1,"proof":1}'`, r.id, hold)
		f.count(t, 2, "SELECT count(*) FROM budget_accounts WHERE held_nanos=0 AND spent_nanos=0")
		f.count(t, 2, "SELECT count(*) FROM budget_postings WHERE held_delta_nanos=$1 AND spent_delta_nanos=0", -hold)
	})
	t.Run("V22", func(t *testing.T) { concurrent(t, exe) })
	t.Run("V23", func(t *testing.T) { disconnect(t, exe) })
	t.Run("V24", func(t *testing.T) { scope(t, exe) })
	t.Run("SSE", func(t *testing.T) {
		f := start(t, exe, testprovider.Config{Role: true, Framing: "split"})
		r := f.want(t, chat, streaming, 0, 200)
		if r.media != "text/event-stream" || bytes.Count(r.body, []byte("data: [DONE]")) != 1 ||
			!bytes.HasSuffix(r.body, []byte("data: [DONE]\n\n")) || !bytes.Contains(r.body, []byte(`"finish_reason":"stop"`)) ||
			!bytes.Contains(r.body, []byte(`"total_tokens":4`)) || bytes.Contains(r.body, []byte("fake-text-a")) {
			t.Fatal("bad SSE completion")
		}
		f.verify(t, r.id, "SUCCEEDED", "SETTLED")
	})
	t.Run("missing_usage", func(t *testing.T) {
		f := start(t, exe, testprovider.Config{OmitUsage: true})
		r := f.want(t, chat, ordinary, 0, 200)
		if !json.Valid(r.body) || bytes.Contains(r.body, []byte("usage")) {
			t.Fatal("missing usage represented as known")
		}
		f.verify(t, r.id, "SUCCEEDED", "PENDING")
	})
	t.Run("interruption", func(t *testing.T) {
		f := start(t, exe, testprovider.Config{Fault: "disconnect-after"})
		r := f.want(t, chat, streaming, 0, 200)
		if bytes.Count(r.body, []byte("event: error")) != 1 || bytes.Contains(r.body, []byte("[DONE]")) {
			t.Fatal("incorrect interruption")
		}
		f.verify(t, r.id, "UNKNOWN", "PENDING")
	})
	t.Run("rejected", func(t *testing.T) {
		f := start(t, exe, testprovider.Config{})
		f.want(t, chat, strings.Replace(ordinary, ":8", ":2", 1), 0, 422)
		f.exec(t, "UPDATE budget_accounts SET limit_nanos=1 WHERE project_id IS NOT NULL")
		r := f.want(t, chat, ordinary, 0, 429)
		if !bytes.Contains(r.body, []byte("budget_exceeded")) || f.up.Received() != 0 {
			t.Fatal("budget bypass")
		}
		for _, table := range []string{"gateway_requests", "attempts", "outbox", "budget_postings"} {
			f.count(t, 0, "SELECT count(*) FROM "+table)
		}
		f.count(t, 2, "SELECT count(*) FROM budget_accounts WHERE held_nanos=0 AND spent_nanos=0")
	})
}

func concurrent(t *testing.T, exe string) {
	f := start(t, exe, testprovider.Config{})
	const n = 100
	var ready, done sync.WaitGroup
	ready.Add(n)
	gate := make(chan struct{})
	var responses [n]response
	for i := range n {
		done.Go(func() {
			ready.Done()
			<-gate
			responses[i] = f.do(chat, ordinary, 0)
		})
	}
	ready.Wait()
	close(gate)
	done.Wait()
	var winner string
	var pointers []string
	for _, r := range responses {
		check(t, r.err)
		switch r.code {
		case 200:
			var out struct {
				Model, Object string
				Choices       []struct {
					Finish  string `json:"finish_reason"`
					Message struct{ Role, Content string }
				}
				Usage struct {
					Total int `json:"total_tokens"`
				}
			}
			check(t, json.Unmarshal(r.body, &out))
			if winner != "" || r.media != "application/json" || out.Model != "chat-standard" || out.Object != "chat.completion" ||
				len(out.Choices) != 1 || out.Choices[0].Finish != "stop" || out.Choices[0].Message.Role != "assistant" ||
				out.Choices[0].Message.Content == "" || out.Usage.Total != 4 {
				t.Fatal("invalid or repeated success")
			}
			winner = r.id
		case 409:
			var conflict struct {
				Error struct {
					Code string
					ID   string `json:"request_id"`
				}
			}
			check(t, json.Unmarshal(r.body, &conflict))
			if conflict.Error.Code != "request_exists" {
				t.Fatal("incorrect conflict")
			}
			pointers = append(pointers, conflict.Error.ID)
		default:
			t.Fatalf("unexpected HTTP %d", r.code)
		}
	}
	if winner == "" || len(pointers) != 99 {
		t.Fatalf("conflicts=%d", len(pointers))
	}
	for _, id := range pointers {
		if id != winner {
			t.Fatal("conflicting pointers")
		}
	}
	t.Log("concurrent=100 success=1 conflicts=99 original pointers=99")
	changed := f.want(t, chat, streaming, 0, 409)
	if !bytes.Contains(changed.body, []byte("idempotency_conflict")) {
		t.Fatal("changed body not rejected")
	}
	f.verify(t, winner, "SUCCEEDED", "SETTLED")
}

func disconnect(t *testing.T, exe string) {
	f := start(t, exe, testprovider.Config{Role: true, Clock: testclock.New(time.Unix(100, 0)), Interval: time.Second})
	start := time.Now()
	r, err := f.request(chat, streaming, 0)
	check(t, err)
	defer r.Body.Close()
	reader := bufio.NewReader(r.Body)
	line, err := reader.ReadString('\n')
	check(t, err)
	if r.StatusCode != 200 || !strings.HasPrefix(line, "data: ") || !strings.Contains(line, `"content":"1:`) {
		t.Fatal("no first content")
	}
	t.Logf("first content after %v", time.Since(start))
	id := r.Header.Get("X-Request-Id")
	// The manual clock never advances. The next token cannot race cancellation.
	f.count(t, 1, `SELECT count(*) FROM attempts WHERE status='STREAMING' AND billing_status='HELD' AND provider_request_id='fake-1'`)
	live := f.want(t, lookup+id, "", 0, 200)
	for _, field := range []string{`"status":"RUNNING"`, `"status":"STREAMING"`, `"billing_status":"HELD"`} {
		if !bytes.Contains(live.body, []byte(field)) {
			t.Fatal("missing in-flight state")
		}
	}
	check(t, r.Body.Close())
	select {
	case v := <-f.finished:
		if v.Outcome != "cancelled" || v.Sent != 1 {
			t.Fatalf("outcome=%s sent=%d", v.Outcome, v.Sent)
		}
		t.Log("upstream cancelled after one delta")
	case <-f.ctx.Done():
		t.Fatal("upstream not cancelled")
	}
	f.verify(t, id, "CANCELLED", "PENDING")
	f.count(t, 1, `SELECT count(*) FROM attempts WHERE finish_meta @> '{"cancel_requested":true,"committed":true,"streamed":true}'`)
}

func scope(t *testing.T, exe string) {
	f := start(t, exe, testprovider.Config{})
	r := f.want(t, chat, ordinary, 0, 200)
	f.expectLog = true
	for _, key := range []int{1, 2, 3} {
		denied := f.want(t, lookup+r.id, "", key, 404)
		if !bytes.Contains(denied.body, []byte("not_found")) || bytes.Contains(denied.body, []byte(r.id)) ||
			bytes.Contains(denied.body, []byte("attempts")) {
			t.Fatal("lookup disclosed request")
		}
	}
	f.verify(t, r.id, "SUCCEEDED", "SETTLED")
}

func (f *fixture) verify(t *testing.T, id, status, billing string) {
	t.Helper()
	type attempt struct {
		ID       string `json:"attempt_id"`
		Status   string
		Billing  string `json:"billing_status"`
		Reserved int    `json:"reserved_nanos"`
		Charged  *int   `json:"charged_nanos"`
		Usage    *struct {
			Prompt     int `json:"prompt_tokens"`
			Completion int `json:"completion_tokens"`
			Total      int `json:"total_tokens"`
		}
	}
	var state struct {
		ID        string `json:"request_id"`
		Operation string `json:"api_operation"`
		Status    string
		Attempts  []attempt
	}
	// Client cancellation can reach G03 before the detached PG commit.
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		r := f.want(t, lookup+id, "", 0, 200)
		if bytes.Contains(r.body, []byte(prompt)) || bytes.Contains(r.body, []byte("content")) {
			t.Fatal("lookup replayed content")
		}
		check(t, json.Unmarshal(r.body, &state))
		if state.Status != "RUNNING" {
			if billing == "PENDING" && (bytes.Contains(r.body, []byte("charged_nanos")) || bytes.Contains(r.body, []byte("usage"))) {
				t.Fatal("pending lookup should omit unavailable fields")
			}
			break
		}
		select {
		case <-ticker.C:
		case <-f.ctx.Done():
			t.Fatal("no terminal state")
		}
	}
	if state.ID != id || state.Operation != "chat.completions" || state.Status != status || len(state.Attempts) != 1 {
		t.Fatalf("request status=%s attempts=%d", state.Status, len(state.Attempts))
	}
	a := state.Attempts[0]
	if identity.UUID(a.ID) == "" || a.Status != status || a.Billing != billing || a.Reserved != hold {
		t.Fatalf("attempt status=%s billing=%s reserve=%d", a.Status, a.Billing, a.Reserved)
	}
	f.count(t, 1, "SELECT count(*) FROM attempts WHERE request_id=$1 AND attempt_id=$2", id, a.ID)
	if billing == "SETTLED" {
		if a.Charged == nil || *a.Charged != cost || a.Usage == nil || a.Usage.Prompt != 1 || a.Usage.Completion != 3 || a.Usage.Total != 4 {
			t.Fatal("incorrect charge or usage")
		}
		f.audit(t, id, status, billing, 0, cost)
	} else {
		if a.Charged != nil || a.Usage != nil {
			t.Fatal("unverified charge or usage")
		}
		f.audit(t, id, status, billing, hold, 0)
	}
}
