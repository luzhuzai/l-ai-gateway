package fallback_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/engine"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/ports/porttest"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/anthropic"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/httpclient"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/openai"
	"github.com/luzhuzai/l-ai-gateway/internal/testclock"
)

// This synchronous observer checks call order and request identity. The
// PostgreSQL test independently checks committed balances and postings.
type audit struct {
	engine.Ledger
	reservations          []domain.Reservation
	outcomes              []domain.Outcome
	reserveErr, finishErr error
	afterRelease          func()
}

func (l *audit) LookupRequest(context.Context, domain.Request) (domain.RequestID, error) {
	return "", domain.NotFound
}
func (l *audit) Reserve(ctx context.Context, r domain.Reservation) (domain.Lease, error) {
	if ctx.Err() != nil {
		return domain.Lease{}, ctx.Err()
	}
	if len(l.reservations) != len(l.outcomes) || int(r.Number) != len(l.reservations)+1 || r.Number > 2 {
		return domain.Lease{}, domain.ErrInvalidTransition
	}
	if r.Number == 2 {
		prior := l.outcomes[0]
		b, err := domain.ClassifyBilling(prior.Status, prior.Evidence)
		if err != nil || b.Status != domain.Released || prior.RequestStatus != domain.Running || r.Request != l.reservations[0].Request || r.AttemptID == prior.Lease.AttemptID {
			return domain.Lease{}, domain.ErrInvalidTransition
		}
		if l.reserveErr != nil {
			return domain.Lease{}, l.reserveErr
		}
	}
	l.reservations = append(l.reservations, r)
	return domain.Lease{Principal: r.Request.Principal, RequestID: r.Request.ID, AttemptID: r.AttemptID, Number: r.Number, ReservedNanos: r.ReservedNanos, PriceVersion: r.Candidate.Price.Version, Deadline: r.Request.Deadline}, nil
}
func (l *audit) Claim(ctx context.Context, k domain.Lease) (engine.FinishFunc, error) {
	return l.Finish, ctx.Err()
}
func (l *audit) MarkStreaming(ctx context.Context, k domain.Lease) error { return ctx.Err() }
func (l *audit) BindProviderRequest(ctx context.Context, k domain.Lease, id string) error {
	return ctx.Err()
}
func (l *audit) Delivery(ctx context.Context, o domain.Outcome) error { return ctx.Err() }
func (l *audit) Finish(ctx context.Context, o domain.Outcome) error {
	if l.finishErr != nil {
		return l.finishErr
	}
	if len(l.outcomes) == 1 && o.Lease == l.outcomes[0].Lease && l.outcomes[0].RequestStatus == domain.Running {
		l.outcomes[0] = o
	} else {
		l.outcomes = append(l.outcomes, o)
	}
	if o.RequestStatus == domain.Running && l.afterRelease != nil {
		l.afterRelease()
	}
	return ctx.Err()
}

type fixture struct {
	e             engine.Engine
	in            domain.Intent
	l             *audit
	sink          *porttest.Sink
	a, b          *httptest.Server
	first, second atomic.Int32
	routes        []engine.Route
	policy        domain.Policy
}

func messages(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../../../testdata/anthropic/cumulative.sse")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func start(t *testing.T, h http.HandlerFunc) *fixture {
	t.Helper()
	return startWithMessages(t, h, messages(t))
}

func startWithMessages(t *testing.T, h http.HandlerFunc, reply string) *fixture {
	t.Helper()
	f := &fixture{l: new(audit), sink: new(porttest.Sink)}
	f.a = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.first.Add(1)
		io.Copy(io.Discard, r.Body)
		if h == nil {
			t.Error("unexpected first POST")
			return
		}
		h(w, r)
	}))
	t.Cleanup(f.a.Close)
	f.b = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.second.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != "/v1/messages" || r.ProtoMajor != 1 {
			t.Error("unexpected Messages dispatch")
		}
		w.Header().Set("Content-Type", r.Header.Get("Accept"))
		w.Header().Set("Request-Id", "req_b")
		io.WriteString(w, reply)
	}))
	t.Cleanup(f.b.Close)
	if h == nil {
		f.a.Close()
	}
	a, err := openai.New(openai.Config{Provider: "a", Deployment: "a", Model: "fake-text-a", Alias: "chat", APIKey: "synthetic", Endpoint: f.a.URL + "/v1/chat/completions"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.CloseIdleConnections)
	b, err := anthropic.New(anthropic.Config{Provider: "b", Deployment: "b", Model: "fake-text-b", Alias: "chat", APIKey: "synthetic", Endpoint: f.b.URL + "/v1/messages"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.CloseIdleConnections)
	f.in = domain.Intent{Request: domain.Request{ID: "r", Principal: domain.Principal{Tenant: "t", Project: "p", ID: "u"}, Operation: domain.ChatCompletions, Ref: domain.TaskRef{Task: "task", Step: "step"}, Deadline: time.Now().Add(5 * time.Second)}, Model: "chat", Required: domain.Capabilities{Text: true, Stream: true}, MaxCompletionTokens: 8, Messages: []domain.Message{{Role: domain.User, Content: "u"}}}
	f.policy = domain.Policy{Version: "v1", Alias: "chat", MaxAttempts: 2, CrossProvider: true}
	for i, adapter := range []ports.Adapter{a, b} {
		ref := []string{"a", "b"}[i]
		c := domain.Candidate{Provider: ref, Deployment: ref, Model: "fake-text-" + ref, Region: "lab", Features: f.in.Required, ContextTokens: 8192, MaxOutputTokens: 8, Price: domain.PriceBook{Version: ref, ValidUntil: time.Now().Add(time.Hour), InputPerMillion: 2_000_000_000, OutputPerMillion: 8_000_000_000}}
		f.routes = append(f.routes, engine.Route{Candidate: c, Adapter: adapter, InputMax: int64(1 + i*2), UpperBound: domain.Nanos(66000 + i*4000), MinDuration: time.Second, Acquire: func(ctx context.Context) (engine.Observe, error) { return func(error, time.Duration) {}, ctx.Err() }})
	}
	f.e = engine.Engine{Clock: ports.WallClock{}, Ledger: f.l, NewID: porttest.IDs("a1", "a2"), Authorized: func(context.Context) bool { return true }, Decide: func(context.Context, domain.Intent) (engine.Plan, error) {
		return engine.Plan{Policy: f.policy, Routes: f.routes}, nil
	}}
	return f
}

func (f *fixture) run(ctx context.Context) error {
	return f.e.Run(ctx, f.in, func(context.Context, context.CancelFunc) (ports.Sink, error) { return f.sink, nil })
}

func TestV34ReleaseBeforeReserve(t *testing.T) {
	f := start(t, nil)
	if err := f.run(t.Context()); err != nil {
		t.Fatal(err)
	}
	l := f.l
	if len(l.reservations) != 2 || len(l.outcomes) != 2 || l.reservations[0].ReservedNanos != 66000 || l.reservations[1].ReservedNanos != 70000 || l.reservations[1].Request.Deadline != f.in.Request.Deadline || l.reservations[1].Request.Ref != f.in.Request.Ref {
		t.Fatal("reservation order, identity, price or deadline")
	}
	o := l.outcomes[1]
	b, err := domain.ClassifyBilling(o.Status, o.Evidence)
	if err != nil || b.Status != domain.Settled || *b.ChargedNanos != 62000 || o.RequestStatus != domain.RequestSucceeded || o.ProviderRequestID != "req_b" || f.first.Load() != 0 || f.second.Load() != 1 {
		t.Fatal("incorrect billing or physical sends")
	}
}

func TestFallbackKeepsEarlierCallerDeadline(t *testing.T) {
	f := start(t, nil)
	deadline := f.in.Request.Deadline.Add(-time.Second)
	ctx, cancel := context.WithDeadline(t.Context(), deadline)
	defer cancel()
	clock := testclock.New(deadline.Add(-4 * time.Second))
	f.e.Clock = clock
	f.l.afterRelease = func() { clock.Advance(2 * time.Second) }
	for i := range f.routes {
		acquire := f.routes[i].Acquire
		f.routes[i].Acquire = func(ctx context.Context) (engine.Observe, error) {
			if got, ok := ctx.Deadline(); !ok || !got.Equal(deadline) || !f.l.reservations[i].Request.Deadline.Equal(deadline) {
				t.Fatalf("attempt %d reset the caller deadline", i+1)
			}
			return acquire(ctx)
		}
	}
	check(t, f.run(ctx))
	if len(f.l.reservations) != 2 || f.first.Load() != 0 || f.second.Load() != 1 {
		t.Fatal("expected one fallback within remaining time")
	}
}

func TestV35NoReplay(t *testing.T) {
	for _, status := range []int{400, 401, 403, 429, 500, 503} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			f := start(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) })
			if err := f.run(t.Context()); err == nil || errors.Is(err, domain.BudgetExceeded) {
				t.Fatal("wrong upstream failure")
			}
			f.pending(t)
		})
	}
}

func (f *fixture) pending(t *testing.T) {
	t.Helper()
	if len(f.l.reservations) != 1 || len(f.l.outcomes) != 1 || f.first.Load() != 1 || f.second.Load() != 0 {
		t.Fatal("unexpected replay or reserve")
	}
	o := f.l.outcomes[0]
	b, err := domain.ClassifyBilling(o.Status, o.Evidence)
	if err != nil || b.Status != domain.Pending || b.ChargedNanos != nil {
		t.Fatal("unknown cost released")
	}
}

func TestV35SentTimeoutAndCancel(t *testing.T) {
	for _, mode := range []string{"timeout", "cancel", "postgres-timeout"} {
		t.Run(mode, func(t *testing.T) {
			var db *database
			if mode == "postgres-timeout" {
				db = isolated(t)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan struct{})
			f := start(t, func(w http.ResponseWriter, r *http.Request) {
				defer close(done)
				w.Header().Set("Content-Type", "application/json")
				w.(http.Flusher).Flush()
				if mode == "cancel" {
					cancel()
				}
				select {
				case <-r.Context().Done():
				case <-time.After(4 * time.Second):
					t.Error("upstream did not see cancellation")
				}
			})
			// A real socket stalls after headers. Its per-attempt timeout leaves
			// enough time for B, so the total deadline cannot mask an unsafe switch.
			a, err := openai.New(openai.Config{Provider: "a", Deployment: "a", Model: "fake-text-a", Alias: "chat", APIKey: "synthetic", Endpoint: f.a.URL + "/v1/chat/completions", JSONTimeout: 300 * time.Millisecond})
			check(t, err)
			defer a.CloseIdleConnections()
			f.routes[0].Adapter = a
			f.in.Required.Stream = false
			if db != nil {
				db.bindTask(t, f, nil)
			}
			err = f.run(ctx)
			if err == nil || mode != "cancel" && !errors.Is(err, domain.DeadlineExceeded) {
				t.Fatal("missed failure")
			}
			if db != nil {
				if f.first.Load() != 1 || f.second.Load() != 0 {
					t.Fatal("unexpected dispatch")
				}
				db.count(t, 1, "SELECT count(*) FROM gateway_requests WHERE status='CANCELLED'")
				db.count(t, 1, "SELECT count(*) FROM tasks WHERE steps_used=1 AND attempts_used=1 AND current_parallel=0")
				db.count(t, 1, `SELECT count(*) FROM attempts WHERE status='CANCELLED' AND billing_status='PENDING'
 AND reserved_nanos=66000 AND charged_nanos=0 AND finish_meta->>'cancel_requested'='true'`)
				db.count(t, 3, "SELECT count(*) FROM budget_accounts WHERE held_nanos=66000 AND spent_nanos=0")
				db.count(t, 6, "SELECT count(*) FROM budget_postings")
				db.reconcile(t)
			} else {
				f.pending(t)
				if !f.l.outcomes[0].CancelRequested {
					t.Fatal("missing cancellation evidence")
				}
			}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("handler still active")
			}
		})
	}
}

func TestStreamFailuresAndRefusal(t *testing.T) {
	const finish = `data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}` + "\n\n"
	for _, tc := range []struct {
		name, reply   string
		committed, ok bool
	}{
		{"disconnect", partial, true, false},
		{"finish-without-done", partial + finish, true, false},
		{"error-before", "event: error\ndata: {}\n\n", false, false},
		{"error-after", partial + "event: error\ndata: {}\n\n", true, false},
		{"refusal", `data: {"choices":[{"index":0,"delta":{"refusal":"blocked"},"finish_reason":null}]}` + "\n\n", false, false},
		{"tool", `data: {"choices":[{"index":0,"delta":{"tool_calls":[]},"finish_reason":null}]}` + "\n\n", false, false},
		{"filter", strings.Replace(finish, "stop", "content_filter", 1) + "data: [DONE]\n\n", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := start(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, tc.reply)
			})
			var faults, ends int
			f.sink.Write = func(v domain.Event) error {
				if v.Kind == domain.Fault {
					faults++
				}
				if v.Kind == domain.End {
					ends++
				}
				return nil
			}
			err := f.run(t.Context())
			f.pending(t)
			if (err == nil) != tc.ok || f.sink.Committed() != tc.committed || (ends == 1) != tc.ok || (faults == 1) != (tc.committed && !tc.ok) {
				t.Fatalf("err=%v committed=%t faults=%d ends=%d", err, f.sink.Committed(), faults, ends)
			}
		})
	}
}

func TestMessagesFirstNeverSwitchesAfterResponse(t *testing.T) {
	good := messages(t)
	fault := file(t, "testdata/anthropic/error.sse")
	prefix, _, _ := strings.Cut(good, "event: message_stop")
	for _, tc := range []struct {
		name, reply string
		want        domain.Reason
	}{
		{"overload", fault, domain.Unavailable},
		{"throttle", strings.Replace(fault, "overloaded_error", "rate_limit_error", 1), domain.RateLimited},
		{"disconnect", prefix, domain.UpstreamInterrupted},
		{"tool", strings.Replace(good, "text_delta", "input_json_delta", 1), domain.UpstreamFailure},
		{"refusal", strings.Replace(good, "end_turn", "refusal", 1), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := startWithMessages(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected fallback") }, tc.reply)
			f.routes[0], f.routes[1] = f.routes[1], f.routes[0]
			var finish domain.FinishReason
			f.sink.Write = func(v domain.Event) error {
				if v.Kind == domain.Finish {
					finish = v.FinishReason
				}
				return nil
			}
			err := f.run(t.Context())
			if f.first.Load() != 0 || f.second.Load() != 1 || len(f.l.reservations) != 1 || len(f.l.outcomes) != 1 {
				t.Fatal("Messages response triggered a second attempt")
			}
			o := f.l.outcomes[0]
			bill, billErr := domain.ClassifyBilling(o.Status, o.Evidence)
			check(t, billErr)
			if tc.want == "" {
				if err != nil || finish != domain.ContentFilter || bill.Status != domain.Settled || *bill.ChargedNanos != 62000 {
					t.Fatal("lost content refusal or final charge")
				}
			} else if !errors.Is(err, tc.want) || bill.Status != domain.Pending {
				t.Fatalf("err=%v billing=%s", err, bill.Status)
			}
		})
	}
}

func TestFallbackBarriers(t *testing.T) {
	for _, mode := range []string{"off", "one", "budget", "task-closed", "release-unknown", "cancel-between", "revoke-between", "clock", "incompatible", "blocked-at-send", "second-unsent", "third"} {
		t.Run(mode, func(t *testing.T) {
			f := start(t, nil)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			want := 1
			switch mode {
			case "off":
				f.policy.CrossProvider = false
			case "one":
				f.policy.MaxAttempts = 1
			case "budget":
				f.l.reserveErr = domain.BudgetExceeded
			case "task-closed":
				f.l.reserveErr = domain.TaskClosed
			case "release-unknown":
				f.l.finishErr = io.ErrUnexpectedEOF
			case "cancel-between":
				f.l.afterRelease = cancel
			case "revoke-between":
				f.l.afterRelease = func() { f.e.Authorized = func(context.Context) bool { return false } }
			case "clock":
				clock := testclock.New(f.in.Request.Deadline.Add(-5 * time.Second))
				f.e.Clock = clock
				f.l.afterRelease = func() { clock.Advance(4500 * time.Millisecond) }
			case "incompatible":
				f.in.Messages = append(f.in.Messages, domain.Message{Role: domain.System, Content: "s"})
			case "blocked-at-send":
				want = 2
				f.routes[1].Acquire = func(context.Context) (engine.Observe, error) { return nil, domain.Forbidden }
			case "second-unsent":
				want = 2
				f.b.Close()
			case "third":
				want = 2
				f.policy.MaxAttempts = 3
				f.routes = append(f.routes, f.routes[1])
				f.routes[1].Adapter = porttest.Adapter{OpenErr: httpclient.Unsent(domain.UpstreamFailure, nil)}
			}
			if err := f.run(ctx); err == nil {
				t.Fatal("unexpected success")
			}
			if len(f.l.reservations) != want || f.first.Load() != 0 || f.second.Load() != 0 {
				t.Fatal("unauthorized reserve or send")
			}
			if mode != "release-unknown" {
				if len(f.l.outcomes) != want || f.l.outcomes[want-1].RequestStatus == domain.Running {
					t.Fatal("request left open")
				}
				for _, o := range f.l.outcomes {
					if b, err := domain.ClassifyBilling(o.Status, o.Evidence); err != nil || b.Status != domain.Released {
						t.Fatal("lost unsent proof")
					}
				}
			}
		})
	}
}

// A dispatch permit can wait on live routing state. Recheck the caller's
// grant and the original deadline before giving the adapter any work.
func TestFinalDispatchCheck(t *testing.T) {
	for _, mode := range []string{"revoke", "too-late", "cancel", "committed"} {
		t.Run(mode, func(t *testing.T) {
			f := start(t, nil)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			clock := testclock.New(f.in.Request.Deadline.Add(-5 * time.Second))
			f.e.Clock = clock
			var observations int
			f.routes[1].Acquire = func(context.Context) (engine.Observe, error) {
				switch mode {
				case "revoke":
					f.e.Authorized = func(context.Context) bool { return false }
				case "too-late":
					clock.Advance(4500 * time.Millisecond)
				case "cancel":
					cancel()
				case "committed":
					check(t, f.sink.Emit(domain.Event{Kind: domain.TextDelta, Text: "x"}))
				}
				return func(err error, _ time.Duration) {
					observations++
					if err == nil {
						t.Error("local veto reported as provider success")
					}
				}, nil
			}
			err := f.run(ctx)
			if err == nil || observations != 1 || len(f.l.outcomes) != 2 || f.first.Load() != 0 || f.second.Load() != 0 {
				t.Fatalf("err=%v observations=%d outcomes=%d physical=%d/%d", err, observations, len(f.l.outcomes), f.first.Load(), f.second.Load())
			}
			for _, o := range f.l.outcomes {
				if b, err := domain.ClassifyBilling(o.Status, o.Evidence); err != nil || b.Status != domain.Released {
					t.Fatal("unsent attempt retained a hold")
				}
			}
		})
	}
}

func TestZeroCostAloneDoesNotOverrideDenial(t *testing.T) {
	for _, reason := range []domain.Reason{domain.Forbidden, domain.UnsupportedCapability, domain.BudgetExceeded, domain.InvalidRequest, domain.TaskClosed, domain.Unauthorized, domain.UpstreamInterrupted} {
		t.Run(string(reason), func(t *testing.T) {
			f := start(t, nil)
			f.routes[0].Adapter = porttest.Adapter{OpenErr: httpclient.Unsent(reason, nil)}
			if err := f.run(t.Context()); err == nil || len(f.l.reservations) != 1 || f.second.Load() != 0 {
				t.Fatal("denial bypassed")
			}
		})
	}
}

// These synthetic adapter receipts exercise a possible future no-charge
// guarantee. Neither HTTP adapter infers such a guarantee from the status.
func TestIndependentProof(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    int
		execution domain.Execution
		cost      domain.CostProof
		calls     int32
	}{
		{"proof-429", 429, domain.NotExecuted, domain.NoCharge, 1},
		{"proof-503", 503, domain.NotExecuted, domain.NoCharge, 1},
		{"no-price-proof", 503, domain.NotExecuted, domain.CostUnknown, 0},
		{"no-execution-proof", 429, domain.PossiblySent, domain.NoCharge, 0},
		{"forbidden", 403, domain.NotExecuted, domain.NoCharge, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := start(t, nil)
			f.routes[0].Adapter = porttest.Adapter{OpenErr: &httpclient.StatusError{Status: tc.status, Failure: &domain.Failure{Reason: domain.UpstreamFailure, Evidence: domain.Evidence{Execution: tc.execution, Cost: tc.cost}}}}
			err := f.run(t.Context())
			if (err == nil) != (tc.calls == 1) || f.first.Load() != 0 || f.second.Load() != tc.calls || len(f.l.reservations) != 1+int(tc.calls) {
				t.Fatal("incorrect proof gate")
			}
		})
	}
}
