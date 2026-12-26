package sdk_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/luzhuzai/l-ai-gateway/sdk/go"
)

const (
	taskID      = "018f9c20-4444-7444-8444-444444444444"
	stepID      = "018f9c20-5555-7555-8555-555555555555"
	responseID  = "018f9c20-2222-7222-8222-222222222222"
	textFrame   = "data: " + `{"choices":[{"index":0,"delta":{"content":"fragment"}}]}` + "\n\n"
	finishFrame = "data: " + `{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}` + "\n\n"
	doneFrame   = "data: [DONE]\n\n"
)

func send(w http.ResponseWriter, status int, body string) {
	w.Header().Set("X-Request-Id", responseID)
	if strings.HasPrefix(body, "data:") || strings.HasPrefix(body, ":") {
		w.Header().Set("Content-Type", "text/event-stream")
	} else {
		w.Header().Set("Content-Type", "application/json")
	}
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

func TestV41(t *testing.T) {
	type wire struct{ key, task, step, body string }
	var posts atomic.Int32
	first := make(chan wire, 1)
	_, cfg := gateway(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && r.URL.Path == "/gw/v1/requests/"+requestID {
			send(w, 200, `{"request_id":"`+requestID+`","api_operation":"chat.completions","status":"UNKNOWN","attempts":[{"attempt_id":"`+responseID+`","status":"UNKNOWN","billing_status":"PENDING","reserved_nanos":66000}]}`)
			return
		}
		b, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil || r.Method != "POST" || r.URL.Path != chatPath || r.ProtoMajor != 2 {
			t.Error("bad POST")
			return
		}
		got := wire{r.Header.Get("Idempotency-Key"), r.Header.Get("X-Task-Id"), r.Header.Get("X-Step-Id"), string(b)}
		switch posts.Add(1) {
		case 1:
			first <- got
			panic(http.ErrAbortHandler) // whole upload was read, no response headers
		case 2:
			if got != <-first || got.task != taskID || got.step != stepID || got.key == "" || len(b) == 0 {
				t.Error("wire identity changed")
			}
			send(w, 409, `{"error":{"code":"request_exists","request_id":"`+requestID+`"}}`)
		case 3:
			send(w, 409, `{"error":{"code":"step_conflict","request_id":"`+responseID+`"}}`)
		default:
			t.Error("unexpected replay")
		}
	}))
	c := client(t, cfg)
	in := input()
	op, err := c.PrepareChat(taskID, stepID, in)
	check(t, err)
	got, err := op.Do(t.Context())
	if !errors.Is(err, sdk.ErrUnknownID) || got.RequestID != "" || got.OperationID == "" || got.Fallback || posts.Load() != 1 {
		t.Fatalf("unexpected result %+v %v", got.Audit, err)
	}
	in.Messages[0].Content = "changed"
	if _, err = op.Do(t.Context()); !errors.Is(err, sdk.ErrOperationState) || posts.Load() != 1 {
		t.Fatal("Do replayed")
	}
	recovered, err := op.Recover(t.Context())
	var api *sdk.APIError
	if !errors.As(err, &api) || api.Code != "request_exists" || recovered.ErrorCode != api.Code || !recovered.Recovery || recovered.OperationID != got.OperationID || recovered.RequestID != requestID || recovered.ResponseID != responseID || posts.Load() != 2 || recovered.CanContinue() {
		t.Fatalf("lost pointer %+v %v", recovered.Audit, err)
	}
	if _, err = op.Recover(t.Context()); !errors.Is(err, sdk.ErrOperationState) {
		t.Fatal("known ID was retried")
	}
	status, err := c.GetRequest(t.Context(), recovered.RequestID)
	check(t, err)
	if len(status.Attempts) != 1 || status.Attempts[0].ChargedNanos != nil || status.Attempts[0].ReservedNanos != 66000 || status.Attempts[0].BillingStatus != "PENDING" {
		t.Fatal("lost unknown charge")
	}
	other, err := c.PrepareChat(taskID, stepID, input())
	check(t, err)
	conflict, err := other.Do(t.Context())
	if !errors.As(err, &api) || api.Code != "step_conflict" || conflict.RequestID != "" || posts.Load() != 3 {
		t.Fatal("step conflict mistaken for a pointer")
	}
	if _, err = other.Recover(t.Context()); !errors.Is(err, sdk.ErrOperationState) {
		t.Fatal("recovered a conflict")
	}
}

func TestV42(t *testing.T) {
	for _, tc := range []struct{ name, tail string }{
		{"error_eof", "event: error\ndata: " + `{"error":{"code":"upstream_interrupted","message":"private"}}` + "\n\n"},
		{"eof", ""}, {"finish_only", finishFrame}, {"done_only", doneFrame},
		{"truncated_done", finishFrame + "data: [DONE]\n"},
		{"error_then_done", finishFrame + "event: error\ndata: {}\n\n" + doneFrame},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var posts atomic.Int32
			_, cfg := gateway(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				posts.Add(1)
				send(w, 200, textFrame+tc.tail)
			}))
			op, err := client(t, cfg).PrepareChat(taskID, stepID, input())
			check(t, err)
			got, err := op.Do(t.Context())
			tools := 0
			if got.CanContinue() {
				tools++
			}
			if !errors.Is(err, sdk.ErrIncomplete) || got.ErrorCode != "incomplete" || !got.Partial || !got.Committed || got.RequestID != responseID || got.Text != "fragment" || got.TTFT == nil || tools != 0 || posts.Load() != 1 {
				t.Fatalf("audit=%+v tools=%d posts=%d", got.Audit, tools, posts.Load())
			}
			if _, err := op.Recover(t.Context()); !errors.Is(err, sdk.ErrOperationState) {
				t.Fatal("replayed committed stream")
			}
		})
	}
}

func TestCreateRecoveryAndAbandon(t *testing.T) {
	spec := sdk.TaskInput{BudgetNanos: 25000000, MaxSteps: 6, MaxParallel: 2, MaxAttempts: 8, DeadlineAt: time.Now().UTC().Add(time.Minute)}
	var calls atomic.Int32
	first := make(chan string, 1)
	_, cfg := gateway(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(io.LimitReader(r.Body, 4096))
		if err != nil || r.URL.Path != "/gw/v1/tasks" || r.Header.Get("X-Task-Id") != "" {
			t.Error("bad create")
			return
		}
		data := r.Header.Get("Idempotency-Key") + string(b)
		switch calls.Add(1) {
		case 1:
			first <- data
			panic(http.ErrAbortHandler)
		case 2:
			if data != <-first {
				t.Error("deadline or key changed")
			}
			send(w, 409, `{"error":{"code":"task_exists","task_id":"`+taskID+`","request_id":"`+requestID+`"}}`)
		case 3:
			panic(http.ErrAbortHandler)
		default:
			t.Error("unexpected create")
		}
	}))
	c := client(t, cfg)
	op, err := c.PrepareCreate(spec)
	check(t, err)
	record := op.Checkpoint()
	if _, err = op.Do(t.Context()); !errors.Is(err, sdk.ErrUnknownID) {
		t.Fatal(err)
	}
	c2 := client(t, cfg)
	copy, err := c2.Restore(record, spec)
	check(t, err)
	spec.DeadlineAt = spec.DeadlineAt.Add(time.Minute)
	if _, err = c2.Restore(record, spec); err == nil {
		t.Fatal("changed deadline allowed")
	}
	if _, err = copy.Do(t.Context()); err == nil {
		t.Fatal("restored operation submitted implicitly")
	}
	got, err := copy.Recover(t.Context())
	var api *sdk.APIError
	if !errors.As(err, &api) || api.Code != "task_exists" || got.RequestID != requestID || got.TaskID != taskID {
		t.Fatal("bad task pointer")
	}
	lost, err := c.PrepareCreate(spec)
	check(t, err)
	if _, err = lost.Do(t.Context()); !errors.Is(err, sdk.ErrUnknownID) {
		t.Fatal(err)
	}
	check(t, lost.Abandon())
	if _, err = lost.Recover(t.Context()); !errors.Is(err, sdk.ErrOperationState) || calls.Load() != 3 {
		t.Fatal("abandoned operation replayed")
	}
}

func TestRedirectAndAudit(t *testing.T) {
	var leaked atomic.Int32
	target := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { leaked.Add(1) }))
	defer target.Close()
	key := make(chan string, 1)
	_, cfg := gateway(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key <- r.Header.Get("Idempotency-Key")
		w.Header().Set("Location", target.URL+chatPath)
		send(w, 307, `{"error":{"code":"synthetic-marker","message":"private"}}`)
	}))
	op, err := client(t, cfg).PrepareChat(taskID, stepID, input())
	check(t, err)
	got, err := op.Do(context.Background())
	if err == nil || got.HTTPStatus != 307 || got.Committed || leaked.Load() != 0 {
		t.Fatal("redirect followed")
	}
	audit, _ := json.Marshal(got)
	raw := <-key
	for _, s := range []string{cfg.Token, raw, input().Messages[0].Content, "private"} {
		if bytes.Contains(audit, []byte(s)) || strings.Contains(fmt.Sprint(err, got.Audit, op), s) || bytes.Contains(op.Checkpoint(), []byte(s)) {
			t.Fatal("secret in audit, checkpoint or error")
		}
	}
}

// A failed lookup-by-resubmission cannot prove which request was registered.
// A subsequent explicit recovery must still use exactly the original POST.
func TestV41RecoveryFailures(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		abandon bool
	}{
		{"unavailable", 503, false},
		{"conflict_body_timeout", 409, false},
		{"abandon_after_timeout", 409, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
			defer stop()
			var posts atomic.Int32
			type wire struct{ key, task, step, body string }
			var first atomic.Pointer[wire]
			_, cfg := gateway(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "GET" {
					if r.URL.Path != "/gw/v1/requests/"+requestID {
						http.NotFound(w, r)
						return
					}
					send(w, 200, `{"request_id":"`+requestID+`","api_operation":"chat.completions","status":"SUCCEEDED","attempts":[]}`)
					return
				}
				b, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
				if err != nil || r.Method != "POST" || r.URL.Path != chatPath {
					t.Error("unexpected request")
					return
				}
				got := wire{r.Header.Get("Idempotency-Key"), r.Header.Get("X-Task-Id"), r.Header.Get("X-Step-Id"), string(b)}
				n := posts.Add(1)
				if n == 1 {
					first.Store(&got)
					panic(http.ErrAbortHandler)
				}
				if original := first.Load(); original == nil || got != *original {
					t.Error("changed recovery submission")
				}
				switch n {
				case 2:
					if tc.status == 503 {
						send(w, 503, `{"error":{"code":"unavailable","request_id":"`+responseID+`"}}`)
						return
					}
					send(w, 409, `{"error":{"code":"request_exists",`)
					if err := http.NewResponseController(w).Flush(); err != nil {
						t.Error(err)
						return
					}
					select {
					case <-r.Context().Done():
					case <-ctx.Done():
					}
				case 3:
					send(w, 409, `{"error":{"code":"request_exists","request_id":"`+requestID+`"}}`)
				default:
					t.Error("unexpected replay")
				}
			}))
			c := client(t, cfg)
			op, err := c.PrepareChat(taskID, stepID, input())
			check(t, err)
			if _, err = op.Do(ctx); !errors.Is(err, sdk.ErrUnknownID) {
				t.Fatal("expected lost initial response")
			}
			probe, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
			got, err := op.Recover(probe)
			cancel()
			var api *sdk.APIError
			if !errors.As(err, &api) || api.Status != tc.status || !errors.Is(err, sdk.ErrUnknownID) ||
				got.RequestID != "" || got.ResponseID != responseID || !got.Recovery ||
				got.OperationID != op.ID() || got.HTTPStatus != tc.status || posts.Load() != 2 {
				t.Errorf("lost unresolved outcome: audit=%+v err=%v posts=%d", got.Audit, err, posts.Load())
			}
			if tc.status == 409 && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatal("lost read deadline")
			}
			if tc.status == 503 && (api == nil || api.Code != "unavailable" || got.ErrorCode != "unavailable") {
				t.Fatal("lost gateway failure")
			}
			if _, err = op.Do(ctx); !errors.Is(err, sdk.ErrOperationState) {
				t.Fatal("Do reopened")
			}
			wantPosts := int32(2)
			if tc.abandon {
				check(t, op.Abandon())
			} else {
				wantPosts++
				known, err := op.Recover(ctx)
				if !errors.As(err, &api) || api.Code != "request_exists" || errors.Is(err, sdk.ErrUnknownID) || known.RequestID != requestID {
					t.Fatalf("failed to recover original pointer: %v", err)
				}
				state, err := c.GetRequest(ctx, known.RequestID)
				check(t, err)
				if state.Status != "SUCCEEDED" {
					t.Fatal("wrong request")
				}
			}
			if _, err = op.Recover(ctx); !errors.Is(err, sdk.ErrOperationState) || posts.Load() != wantPosts {
				t.Fatal("terminal operation resubmitted")
			}
		})
	}
}

// Restored handles enter the same unresolved state. A definitive conflict or
// an actual generation must close it, even if the generation is incomplete.
func TestV41RecoveryBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		body    string
		pending bool
	}{
		{"step_conflict", 409, `{"error":{"code":"step_conflict"}}`, false},
		{"key_conflict", 409, `{"error":{"code":"idempotency_conflict"}}`, false},
		{"task_closed", 409, `{"error":{"code":"task_closed"}}`, false},
		{"missing_pointer", 409, `{"error":{"code":"request_exists"}}`, true},
		{"rate_limited", 429, `{"error":{"code":"rate_limited"}}`, true},
		{"budget_exceeded", 429, `{"error":{"code":"budget_exceeded"}}`, false},
		{"new_generation", 200, textFrame + finishFrame + doneFrame, false},
		{"committed_partial", 200, textFrame, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var posts atomic.Int32
			_, cfg := gateway(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				posts.Add(1)
				send(w, tc.status, tc.body)
			}))
			c := client(t, cfg)
			original, err := c.PrepareChat(taskID, stepID, input())
			check(t, err)
			op, err := c.Restore(original.Checkpoint(), input())
			check(t, err)
			res, err := op.Recover(t.Context())
			if tc.status == 200 {
				if res.RequestID != responseID || !res.Committed || res.Partial != (tc.name == "committed_partial") ||
					res.Partial != errors.Is(err, sdk.ErrIncomplete) || res.CanContinue() != (err == nil) {
					t.Fatal("wrong completion outcome")
				}
			} else if res.RequestID != "" || err == nil {
				t.Fatal("failure promoted response ID")
			}
			if errors.Is(err, sdk.ErrUnknownID) != tc.pending || (op.Abandon() == nil) != tc.pending {
				t.Fatal("wrong recovery state")
			}
			if _, err = op.Recover(t.Context()); !errors.Is(err, sdk.ErrOperationState) || posts.Load() != 1 {
				t.Fatal("terminal recovery replayed")
			}
		})
	}
}
