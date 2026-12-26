package anthropic_test

import (
	"context"
	"encoding/json"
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
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/anthropic"
)

func vector(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("../../../testdata/anthropic/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func setup(t *testing.T, stream bool, h http.HandlerFunc) (*anthropic.Adapter, domain.Attempt, domain.Intent) {
	t.Helper()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Request-Id", "req_lab")
		w.Header().Set("Content-Type", r.Header.Get("Accept"))
		h(w, r)
	}))
	t.Cleanup(func() {
		server.Close()
		if calls.Load() != 1 {
			t.Errorf("physical=%d", calls.Load())
		}
	})
	a, err := anthropic.New(anthropic.Config{Endpoint: server.URL + "/v1/messages", APIKey: "synthetic", Provider: "lab-b", Deployment: "b", Alias: "chat", Model: "fake-text-b"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.CloseIdleConnections)
	q := domain.Request{ID: "r", Principal: domain.Principal{Tenant: "t", Project: "p", ID: "u"}, Operation: domain.ChatCompletions, Deadline: time.Now().Add(5 * time.Second)}
	in := domain.Intent{Request: q, Model: "chat", Required: domain.Capabilities{Text: true, Stream: stream}, MaxCompletionTokens: 8, Messages: []domain.Message{{Role: domain.System, Content: "s"}, {Role: domain.User, Content: "u"}}}
	at := domain.Attempt{Lease: domain.Lease{RequestID: q.ID, Principal: q.Principal, AttemptID: "a", Deadline: q.Deadline}, Candidate: domain.Candidate{Provider: "lab-b", Deployment: "b", Model: "fake-text-b", Features: in.Required, ContextTokens: 8192, MaxOutputTokens: 8}}
	return a, at, in
}

func TestV36Cumulative(t *testing.T) {
	reply := vector(t, "cumulative.sse")
	a, at, in := setup(t, true, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, reply) })
	s, err := a.Open(t.Context(), at, in)
	if err != nil {
		t.Fatal(err)
	}
	var text string
	var usage domain.Usage
	var ends, finishes int
	err = ports.ReadStream(t.Context(), at, s, nil, func(e domain.Event) error {
		if e.ProviderRequestID != "req_lab" || e.Model != at.Candidate.Model {
			t.Error("missing provenance")
		}
		switch e.Kind {
		case domain.TextDelta:
			text += e.Text
		case domain.Finish:
			if e.FinishReason == domain.Stop {
				finishes++
			}
		case domain.UsageEvent:
			usage = e.Usage
		case domain.End:
			ends++
		}
		return nil
	})
	if err != nil || text != "甲乙" || ends != 1 || finishes != 1 || usage != (domain.Usage{PromptTokens: 3, CompletionTokens: 7, TotalTokens: 10}) {
		t.Fatalf("err=%v ends=%d finishes=%d usage=%v", err, ends, finishes, usage)
	}
}

func TestJSONAndHistory(t *testing.T) {
	reply := vector(t, "message.json")
	a, at, in := setup(t, false, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/messages" || r.Header.Get("x-api-key") != "synthetic" || r.Header.Get("anthropic-version") != "2023-06-01" ||
			r.Header.Get("Authorization") != "" || r.Header.Get("Idempotency-Key") != "" || r.Header.Get("X-Idempotency-Key") != "" || r.ProtoMajor != 1 {
			t.Error("incorrect outbound headers or method")
		}
		var body struct {
			Model, System string
			Messages      []struct{ Role, Content string }
			Max           int `json:"max_tokens"`
			Stream        bool
		}
		d := json.NewDecoder(r.Body)
		d.DisallowUnknownFields()
		if d.Decode(&body) != nil || body.Model != "fake-text-b" || body.Max != 8 || body.Stream || body.System != "s" || len(body.Messages) != 3 || body.Messages[0].Content != "u" || body.Messages[1].Role != "assistant" || body.Messages[2].Content != "q" {
			t.Error("incorrect Messages conversion")
		}
		io.WriteString(w, reply)
	})
	for _, roles := range [][]domain.Role{{domain.System}, {domain.User, domain.System, domain.User}, {domain.System, domain.System, domain.User}, {domain.Assistant, domain.User}, {domain.User, domain.User}, {domain.User, domain.Assistant}, {domain.User, "tool", domain.User}} {
		bad := in
		bad.Messages = nil
		for _, role := range roles {
			bad.Messages = append(bad.Messages, domain.Message{Role: role, Content: "x"})
		}
		if !errors.Is(a.Validate(bad, at.Candidate), domain.UnsupportedCapability) {
			t.Fatal("lossy history accepted")
		}
	}
	bad := in
	bad.MaxCompletionTokens++
	if a.Validate(bad, at.Candidate) == nil {
		t.Fatal("cap exceeded")
	}
	in.Messages = append(in.Messages, domain.Message{Role: domain.Assistant, Content: "a"}, domain.Message{Role: domain.User, Content: "q"})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := a.Open(ctx, at, in)
	var f *domain.Failure
	if !errors.Is(err, context.Canceled) || !errors.As(err, &f) || f.Evidence.Execution != domain.NotExecuted || f.Evidence.Cost != domain.NoCharge {
		t.Fatal("pre-cancelled call lost its unsent evidence")
	}
	s, err := a.Open(t.Context(), at, in)
	if err != nil {
		t.Fatal(err)
	}
	var text string
	var reason domain.FinishReason
	err = ports.ReadStream(t.Context(), at, s, nil, func(e domain.Event) error {
		text += e.Text
		if e.Kind == domain.Finish {
			reason = e.FinishReason
		}
		return nil
	})
	receipt := s.(anthropic.ReceiptStream).Receipt()
	if err != nil || text != "甲乙" || reason != domain.Length || !receipt.Complete || !receipt.UsageFinal || receipt.Evidence.Usage.TotalTokens != 11 {
		t.Fatal("incomplete Messages result")
	}
}

func TestRejectIncompleteAndIncompatible(t *testing.T) {
	good := vector(t, "cumulative.sse")
	fault := vector(t, "error.sse")
	untilStop, _, _ := strings.Cut(good, "event: message_stop")
	change := func(old, next string) string { return strings.Replace(good, old, next, 1) }
	for name, reply := range map[string]string{
		"error-first": fault, "error-late": untilStop + fault, "no-stop": untilStop,
		"no-reason":     change(`"end_turn"`, "null"),
		"mismatch":      change("event: message_stop", "event: ping"),
		"gap":           change(`"index":0`, `"index":1`),
		"nested":        change(`"content_block_stop","index":0`, `"content_block_stop","index":1`),
		"tool":          change("text_delta", "input_json_delta"),
		"thinking":      change(`"type":"text"`, `"type":"thinking"`),
		"other-model":   change("fake-text-b", "other-model"),
		"missing-model": change(`"model":"fake-text-b",`, ""),
		"refused-tool":  change("end_turn", "tool_use"),
		"decreasing":    change(`"output_tokens":7`, `"output_tokens":4`),
		"overflow":      change(`"output_tokens":7`, `"output_tokens":9223372036854775807`),
		"cache":         change(`"input_tokens":3`, `"input_tokens":3,"cache_creation_input_tokens":5`),
		"cache-unknown": change(`"input_tokens":3`, `"input_tokens":3,"cache_read_input_tokens":null`),
		"duplicate":     change(`"output_tokens":7`, `"output_tokens":5,"output_tokens":7`),
		"bad-unicode":   change("甲", `\ud801`),
		"oversize":      "data: " + strings.Repeat("x", 256<<10) + "\n\n",
	} {
		t.Run(name, func(t *testing.T) {
			a, at, in := setup(t, true, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, reply) })
			s, err := a.Open(t.Context(), at, in)
			if err != nil {
				t.Fatal(err)
			}
			ends := 0
			err = ports.ReadStream(t.Context(), at, s, nil, func(e domain.Event) error {
				if e.Kind == domain.End {
					ends++
				}
				return nil
			})
			r := s.(anthropic.ReceiptStream).Receipt()
			if err == nil || strings.Contains(err.Error(), "synthetic_private") || ends != 0 || r.Complete || r.UsageFinal || r.Evidence.Cost != domain.CostUnknown {
				t.Fatal("untrusted response completed, priced or leaked")
			}
			if name == "decreasing" && (r.Evidence.Usage == nil || r.Evidence.Usage.CompletionTokens != 5) {
				t.Fatal("lost last consistent snapshot")
			}
		})
	}
}

func TestMessagesErrorMapping(t *testing.T) {
	fault := vector(t, "error.sse")
	for _, tc := range []struct {
		kind string
		want domain.Reason
	}{
		{"rate_limit_error", domain.RateLimited},
		{"overloaded_error", domain.Unavailable},
		{"permission_error", domain.UpstreamFailure},
		{"unknown_error", domain.UpstreamFailure},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			reply := strings.Replace(fault, "overloaded_error", tc.kind, 1)
			a, at, in := setup(t, true, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, reply) })
			s, err := a.Open(t.Context(), at, in)
			if err != nil {
				t.Fatal(err)
			}
			err = ports.ReadStream(t.Context(), at, s, nil, func(domain.Event) error {
				t.Fatal("provider error emitted a successful event")
				return nil
			})
			var f *domain.Failure
			if !errors.As(err, &f) || f.Reason != tc.want || f.ProviderRequestID != "req_lab" || errors.Is(err, anthropic.ErrOverloaded) != (tc.kind == "overloaded_error") ||
				f.Evidence.Execution != domain.PossiblySent || f.Evidence.Cost != domain.CostUnknown || strings.Contains(err.Error(), "synthetic_private") {
				t.Fatalf("expected sanitized %s and unknown billing", tc.want)
			}
		})
	}
}

func TestNoReplayOrUnprovenRelease(t *testing.T) {
	reply := vector(t, "unsupported.json")
	for _, status := range []int{200, 307, 308, 400, 403, 429, 503, 529} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			a, at, in := setup(t, false, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Location", "/v1/messages")
				w.WriteHeader(status)
				io.WriteString(w, reply)
			})
			_, err := a.Open(t.Context(), at, in)
			var f *domain.Failure
			if !errors.As(err, &f) || f.Evidence.Execution == domain.NotExecuted || f.Evidence.Cost != domain.CostUnknown || f.ProviderRequestID != "req_lab" || strings.Contains(err.Error(), "synthetic_private") {
				t.Fatal("incorrect failure evidence")
			}
			if status == 429 && f.Reason != domain.RateLimited {
				t.Fatal("rate limit not mapped")
			}
		})
	}
}

func TestBlockedReadCancelled(t *testing.T) {
	got := make(chan struct{})
	done := make(chan struct{})
	a, at, in := setup(t, true, func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		io.Copy(io.Discard, r.Body)
		w.(http.Flusher).Flush()
		close(got)
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
			t.Error("upstream not cancelled")
		}
	})
	s, err := a.Open(t.Context(), at, in)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan error, 1)
	go func() { _, err := s.Next(ctx); result <- err }()
	<-got
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatal("lost cancellation")
	}
	<-done
}

func TestTerminalWithoutFinalUsage(t *testing.T) {
	reply := strings.Replace(vector(t, "cumulative.sse"), `,"usage":{"output_tokens":7}`, "", 1)
	reply = strings.Replace(reply, "end_turn", "refusal", 1)
	a, at, in := setup(t, true, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, reply) })
	s, err := a.Open(t.Context(), at, in)
	if err != nil {
		t.Fatal(err)
	}
	var ends, uses int
	var reason domain.FinishReason
	err = ports.ReadStream(t.Context(), at, s, nil, func(e domain.Event) error {
		switch e.Kind {
		case domain.UsageEvent:
			uses++
		case domain.End:
			ends++
		case domain.Finish:
			reason = e.FinishReason
		}
		return nil
	})
	r := s.(anthropic.ReceiptStream).Receipt()
	if err != nil || ends != 1 || reason != domain.ContentFilter || uses != 0 || !r.Complete || r.UsageFinal || r.Evidence.Usage == nil || r.Evidence.Usage.CompletionTokens != 5 {
		t.Fatal("promoted a provisional snapshot or lost the refusal")
	}
}

func TestJSONReceiptSurvivesCancel(t *testing.T) {
	reply := vector(t, "message.json")
	a, at, in := setup(t, false, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, reply) })
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s, err := a.Open(ctx, at, in)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	s.Close()
	s.Close()
	r := s.(anthropic.ReceiptStream).Receipt()
	if !r.Complete || !r.UsageFinal || r.Evidence.Usage == nil || r.Evidence.Usage.CompletionTokens != 8 {
		t.Fatal("cancellation erased verified usage")
	}
}
