// Cross-card JR-02 probe. Run with go test ./testdata/stream alongside
// G06 and G07. No ledger, engine, remote upstream or paid key is involved.
package stream_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/openai"
	"github.com/luzhuzai/l-ai-gateway/internal/stream"
)

// Cancel strictly between a validated result and ReadStream's next check.
type interrupted struct {
	ports.Stream
	cancel context.CancelFunc
	join   bool
	ends   int
	closed atomic.Int32
}

func (s *interrupted) Next(ctx context.Context) (domain.Event, error) {
	e, err := s.Stream.Next(ctx)
	if e.Kind == domain.End {
		s.ends++
	}
	if e.Kind == domain.End || err != nil {
		s.cancel()
		if err != nil && s.join {
			err = errors.Join(err, ctx.Err())
		}
	}
	return e, err
}

func (s *interrupted) Close() error {
	s.closed.Add(1)
	return s.Stream.Close()
}

type recorder struct{ *httptest.ResponseRecorder }

func (recorder) SetWriteDeadline(time.Time) error { return nil }

func TestJR02EvidenceAtCancellation(t *testing.T) {
	for _, tc := range []string{"failure", "joined", "end"} {
		t.Run(tc, func(t *testing.T) {
			var calls atomic.Int32
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "text/event-stream")
				w.Header().Set("X-Request-Id", "upstream-1")
				io.WriteString(w, "data: "+`{"choices":[{"index":0,"delta":{"content":"x"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`+"\n\n")
				if tc == "end" {
					io.WriteString(w, "data: [DONE]\n\n")
				} else {
					io.WriteString(w, "event: error\ndata: {}\n\n")
				}
			}))
			defer up.Close()
			a, err := openai.New(openai.Config{Endpoint: up.URL + "/v1/chat/completions", APIKey: "synthetic", Provider: "lab", Deployment: "test", Alias: "logical", Model: "test"})
			if err != nil {
				t.Fatal(err)
			}
			defer a.CloseIdleConnections()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			deadline, _ := ctx.Deadline()
			p := domain.Principal{Tenant: "tenant", Project: "project", ID: "test"}
			const id = "018f9c20-1111-7111-8111-111111111111"
			caps := domain.Capabilities{Text: true, Stream: true}
			at := domain.Attempt{Lease: domain.Lease{RequestID: id, AttemptID: "a", Principal: p, Deadline: deadline, Number: 1},
				Candidate: domain.Candidate{Provider: "lab", Deployment: "test", Model: "test", Features: caps, ContextTokens: 1024, MaxOutputTokens: 16}}
			in := domain.Intent{Request: domain.Request{ID: id, Principal: p, Operation: domain.ChatCompletions, Deadline: deadline}, Model: "logical",
				Required: caps, Messages: []domain.Message{{Role: domain.User, Content: "synthetic"}}, MaxCompletionTokens: 8}
			attempt, abort := context.WithCancel(ctx)
			defer abort()
			budget := stream.NewBudget(4096)
			w := recorder{httptest.NewRecorder()}
			sink, err := stream.New(ctx, w, stream.Config{RequestID: id, Model: in.Model, Stream: true, Budget: budget, Cancel: abort})
			if err != nil {
				t.Fatal(err)
			}
			defer sink.Close()
			src, err := a.Open(attempt, at, in)
			if err != nil {
				t.Fatal(err)
			}
			s := &interrupted{Stream: src, cancel: cancel, join: tc == "joined"}
			deliveredEnds := 0
			err = ports.ReadStream(attempt, at, s, nil, func(e domain.Event) error {
				if e.Kind == domain.End {
					deliveredEnds++
				}
				return sink.Emit(e)
			})
			sink.Close()
			r := src.(openai.ReceiptStream).Receipt()
			if !errors.Is(err, context.Canceled) || calls.Load() != 1 || s.closed.Load() != 1 || budget.Charged() != 0 ||
				!sink.Committed() || deliveredEnds != 0 || strings.Contains(w.Body.String(), "[DONE]") ||
				r.ProviderRequestID != "upstream-1" || r.Evidence.Usage == nil || r.Evidence.Usage.TotalTokens != 2 {
				t.Fatalf("lost receipt or incorrect delivery: calls=%d closes=%d ends=%d err=%v", calls.Load(), s.closed.Load(), deliveredEnds, err)
			}
			if tc == "end" {
				// Completion is preserved on the original source, separately
				// from the cancelled consumer. Never send End to that consumer.
				if s.ends != 1 || !r.Complete || !r.UsageFinal || r.Failure != nil {
					t.Fatal("validated End lost")
				}
			} else {
				var f *domain.Failure
				if s.ends != 0 || r.Complete || r.Failure == nil || !errors.As(err, &f) || f.Evidence.Usage == nil ||
					f.Evidence.Usage.TotalTokens != 2 || f.Evidence.Execution != domain.Executed || f.ProviderRequestID != r.ProviderRequestID {
					t.Errorf("failure evidence lost, canceled=%t typed=%t", errors.Is(err, context.Canceled), f != nil)
				}
			}
		})
	}
}
