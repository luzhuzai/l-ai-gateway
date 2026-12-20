package openai_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/httpclient"
	"github.com/luzhuzai/l-ai-gateway/internal/testprovider"
)

func TestV17ReusedConnectionLost(t *testing.T) {
	reply := vector(t, "completion.json")
	var calls, got, reused atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := calls.Add(1)
		if _, err := io.Copy(io.Discard, io.LimitReader(r.Body, 4096)); err != nil {
			t.Error("request read failed")
		}
		if call > 1 {
			panic(http.ErrAbortHandler)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(reply)
	}))
	defer up.Close()
	ctx := httptrace.WithClientTrace(t.Context(), &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) {
			got.Add(1)
			if info.Reused {
				reused.Add(1)
			}
		},
	})
	a, at, in := setup(t, up.URL, false)
	s, err := a.Open(ctx, at, in)
	if err != nil {
		t.Fatal(err)
	}
	if err := ports.ReadStream(ctx, at, s, nil, func(domain.Event) error { return nil }); err != nil {
		t.Fatal(err)
	}
	at.Lease.AttemptID = "a2"
	at.Lease.RequestID = "r2"
	in.Request.ID = "r2"
	s, err = a.Open(ctx, at, in)
	var f *domain.Failure
	if s != nil || !errors.As(err, &f) || f.Evidence.Execution != domain.PossiblySent || f.Evidence.Cost != domain.CostUnknown ||
		calls.Load() != 2 || got.Load() != 2 || reused.Load() != 1 {
		t.Fatalf("calls=%d connections=%d reused=%d error=%v", calls.Load(), got.Load(), reused.Load(), err)
	}
}

func TestWireRequest(t *testing.T) {
	for _, stream := range []bool{false, true} {
		reply := vector(t, "completion.json")
		ct := "application/json"
		if stream {
			reply = vector(t, "usage.sse")
			ct = "text/event-stream"
		}
		var calls atomic.Int32
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			if r.Method != "POST" || r.Proto != "HTTP/1.1" || r.URL.RequestURI() != "/v1/chat/completions" ||
				r.Header.Get("Authorization") != "Bearer synthetic" || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Accept") != ct {
				t.Error("wrong request target, credential or media type")
			}
			for name := range r.Header {
				switch name {
				case "Content-Type", "Accept", "Content-Length", "Authorization", "User-Agent":
				default:
					t.Error("unexpected header", name)
				}
			}
			body, err := io.ReadAll(io.LimitReader(r.Body, 4096))
			var input struct {
				Model    string                           `json:"model"`
				Messages []struct{ Role, Content string } `json:"messages"`
				Max      int64                            `json:"max_completion_tokens"`
				Stream   bool                             `json:"stream"`
				Options  *struct {
					Usage bool `json:"include_usage"`
				} `json:"stream_options"`
			}
			dec := json.NewDecoder(bytes.NewReader(body))
			dec.DisallowUnknownFields()
			if err != nil || dec.Decode(&input) != nil || len(input.Messages) != 3 || input.Model != "fake-text-a" ||
				input.Messages[0].Role != "system" || input.Messages[1].Role != "user" || input.Messages[2].Role != "assistant" ||
				input.Messages[1].Content != "合成" || input.Max != 8 || input.Stream != stream || (input.Options != nil) != stream ||
				stream && !input.Options.Usage {
				t.Error("incorrect provider DTO")
			}
			w.Header().Set("Content-Type", ct)
			w.Header().Set("X-Request-Id", "provider-1")
			w.Write(reply)
		}))
		a, at, in := setup(t, up.URL, stream)
		in.Messages = []domain.Message{{Role: domain.System, Content: "s"}, {Role: domain.User, Content: "合成"}, {Role: domain.Assistant, Content: "a"}}
		inbound := httptest.NewRequestWithContext(t.Context(), "POST", "/untrusted", nil)
		for _, name := range []string{"Authorization", "Idempotency-Key", "X-Idempotency-Key", "X-Task-Id", "X-Request-Id", "X-Forwarded-Host"} {
			inbound.Header.Set(name, "private-marker")
		}
		if err := a.Validate(in, at.Candidate); err != nil || calls.Load() != 0 {
			t.Fatal("validation had side effects")
		}
		s, err := a.Open(inbound.Context(), at, in)
		if err != nil {
			t.Fatal(err)
		}
		var text string
		var usage domain.Usage
		var finish domain.FinishReason
		err = ports.ReadStream(t.Context(), at, s, nil, func(e domain.Event) error {
			if e.ProviderRequestID != "provider-1" {
				return errors.New("lost request ID")
			}
			switch e.Kind {
			case domain.TextDelta:
				text += e.Text
			case domain.UsageEvent:
				usage = e.Usage
			case domain.Finish:
				finish = e.FinishReason
			}
			return nil
		})
		up.Close()
		if err != nil || calls.Load() != 1 || text != "界" || usage.TotalTokens != 5 ||
			!stream && finish != domain.Length || stream && finish != domain.Stop {
			t.Fatalf("bad normalized output, error=%v", err)
		}
	}
}

func TestStatusIsNotCostProof(t *testing.T) {
	for _, status := range []int{429, 503, 500, 401} {
		var calls atomic.Int32
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.Header().Set("Retry-After", "3")
			w.Header().Set("X-Request-Id", "safe-id")
			w.WriteHeader(status)
			io.WriteString(w, "private-marker")
		}))
		a, at, in := setup(t, up.URL, true)
		s, err := a.Open(t.Context(), at, in)
		up.Close()
		var f *domain.Failure
		var h *httpclient.StatusError
		if s != nil || calls.Load() != 1 || !errors.As(err, &f) || !errors.As(err, &h) ||
			h.Status != status || h.RetryAfterSeconds != 3 || f.ProviderRequestID != "safe-id" ||
			(status == 429) != errors.Is(err, domain.RateLimited) || strings.Contains(err.Error(), "private-marker") ||
			f.Evidence.Execution != domain.PossiblySent || f.Evidence.Cost != domain.CostUnknown {
			t.Fatalf("status %d lost evidence", status)
		}
		b, err := domain.ClassifyBilling(domain.AttemptFailed, f.Evidence)
		if err != nil || b.Status != domain.Pending || b.ChargedNanos != nil {
			t.Fatal("HTTP error released hold")
		}
	}
}

func TestLoopbackProvider(t *testing.T) {
	for _, tc := range []struct {
		framing, fault string
		stream, omit   bool
		want           error
	}{
		{"split", "", true, false, nil}, {"merge", "", true, true, nil}, {"", "", false, true, nil},
		{"", "oversize", true, false, domain.PayloadTooLarge},
		{"", "disconnect-after", true, false, domain.UpstreamInterrupted},
		{"", "disconnect-after", false, false, domain.UpstreamInterrupted},
		{"", "disconnect-before", true, false, domain.UpstreamFailure},
	} {
		up, err := testprovider.Start(testprovider.Config{Seed: 31, Role: true, Events: 3, Framing: tc.framing, Fault: tc.fault, OmitUsage: tc.omit})
		if err != nil {
			t.Fatal(err)
		}
		a, at, in := setup(t, up.URL, tc.stream)
		s, err := a.Open(t.Context(), at, in)
		var text, usage, end int
		if err == nil {
			err = ports.ReadStream(t.Context(), at, s, nil, func(e domain.Event) error {
				switch e.Kind {
				case domain.TextDelta:
					text += strings.Count(e.Text, "界")
				case domain.UsageEvent:
					usage++
				case domain.End:
					end++
				}
				return nil
			})
		}
		if closeErr := up.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		if !errors.Is(err, tc.want) || up.Received() != 1 || err != nil && (end != 0 || usage != 0) ||
			err == nil && (text != 3 || end != 1 || (usage == 0) != tc.omit) {
			t.Fatalf("framing=%s fault=%s stream=%t calls=%d text=%d usage=%d end=%d err=%v", tc.framing, tc.fault, tc.stream, up.Received(), text, usage, end, err)
		}
	}
}

func TestCancelAndClose(t *testing.T) {
	for _, how := range []string{"parent", "next", "close"} {
		t.Run(how, func(t *testing.T) {
			stopped := make(chan struct{})
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(stopped)
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, "event: ping\ndata: {}\n\n")
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			}))
			defer up.Close()
			a, at, in := setup(t, up.URL, true)
			parent, cancel := context.WithCancel(t.Context())
			defer cancel()
			s, err := a.Open(parent, at, in)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			next(t, s, domain.Start)
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			result := make(chan error, 1)
			go func() { _, err := s.Next(ctx); result <- err }()
			switch how {
			case "parent":
				cancel()
			case "next":
				stop()
			case "close":
				s.Close()
				s.Close()
			}
			select {
			case err := <-result:
				var f *domain.Failure
				if !errors.Is(err, context.Canceled) || !errors.As(err, &f) || f.Evidence.Cost != domain.CostUnknown {
					t.Fatalf("cancellation lost: %v", err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("reader stuck")
			}
			select {
			case <-stopped:
			case <-time.After(3 * time.Second):
				t.Fatal("upstream still running")
			}
		})
	}
}
