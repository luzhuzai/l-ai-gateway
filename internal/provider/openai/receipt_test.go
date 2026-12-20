package openai_test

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
)

const (
	textFrame     = "data: " + `{"choices":[{"index":0,"delta":{"content":"界"}}]}` + "\n\n"
	finishFrame   = "data: " + `{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}` + "\n\n"
	usageFrame    = "data: " + `{"choices":[],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}` + "\n\n"
	combinedFrame = "data: " + `{"choices":[{"index":0,"delta":{"content":"界"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}` + "\n\n"
	doneFrame     = "data: [DONE]\n\n"
)

// Count at the server before touching the body. Check after all handlers exit.
func openReply(t *testing.T, ctx context.Context, streaming bool, reply string) (domain.Attempt, openai.ReceiptStream) {
	t.Helper()
	var calls atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("X-Request-Id", "receipt-1")
		w.Header().Set("Content-Type", r.Header.Get("Accept"))
		io.WriteString(w, reply)
	}))
	t.Cleanup(func() {
		up.Close()
		if calls.Load() != 1 {
			t.Errorf("physical requests=%d", calls.Load())
		}
	})
	a, at, in := setup(t, up.URL, streaming)
	s, err := a.Open(ctx, at, in)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return at, s.(openai.ReceiptStream)
}

func TestCancellationKeepsDecodedEvidence(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stream bool
		reply  string
	}{
		{"json", false, string(vector(t, "completion.json"))},
		{"sse-same-frame", true, combinedFrame + doneFrame},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			_, s := openReply(t, ctx, tc.stream, tc.reply)
			if tc.stream {
				next(t, s, domain.Start)
				next(t, s, domain.TextDelta)
			}
			cancel()
			_, err := s.Next(ctx)
			var f *domain.Failure
			if !errors.Is(err, context.Canceled) || !errors.As(err, &f) || f.ProviderRequestID != "receipt-1" {
				t.Fatal("missing cancellation evidence")
			}
			e := f.Evidence
			if e.Execution != domain.Executed || e.Usage == nil || e.Usage.TotalTokens != 5 || e.Cost != domain.CostUnknown || e.Amount != nil {
				t.Fatalf("execution=%d usage=%v cost=%d", e.Execution, e.Usage, e.Cost)
			}
		})
	}
}

func TestContradictoryUsage(t *testing.T) {
	for name, counts := range map[string]string{
		"regression":    `{"prompt_tokens":3,"completion_tokens":0,"total_tokens":3}`,
		"reset":         `{"prompt_tokens":0,"completion_tokens":0,"total_tokens":0}`,
		"prompt-change": `{"prompt_tokens":4,"completion_tokens":2,"total_tokens":6}`,
	} {
		t.Run(name, func(t *testing.T) {
			bad := "data: " + `{"choices":[],"usage":` + counts + "}\n\n"
			at, s := openReply(t, t.Context(), true, textFrame+finishFrame+usageFrame+bad+doneFrame)
			var uses, ends int
			err := ports.ReadStream(t.Context(), at, s, nil, func(e domain.Event) error {
				if e.Kind == domain.UsageEvent {
					uses++
				}
				if e.Kind == domain.End {
					ends++
				}
				return nil
			})
			var f *domain.Failure
			if !errors.Is(err, domain.UpstreamInterrupted) || !errors.As(err, &f) || ends != 0 || uses != 1 || f.Evidence.Usage == nil || f.Evidence.Usage.TotalTokens != 5 || f.Evidence.Cost != domain.CostUnknown {
				t.Fatalf("snapshots=%d ends=%d error=%v", uses, ends, err)
			}
		})
	}
}

func TestBOMFirstDelta(t *testing.T) {
	at, s := openReply(t, t.Context(), true, "\ufeff"+textFrame+finishFrame+usageFrame+doneFrame)
	var text, ends int
	err := ports.ReadStream(t.Context(), at, s, nil, func(e domain.Event) error {
		if e.Kind == domain.TextDelta && e.Text == "界" {
			text++
		}
		if e.Kind == domain.End {
			ends++
		}
		return nil
	})
	if err != nil || text != 1 || ends != 1 {
		t.Fatalf("text=%d ends=%d error=%v", text, ends, err)
	}
}

func TestReceiptSurvivesReadStream(t *testing.T) {
	for _, mode := range []string{"before-read", "after-text", "sink-error", "end", "sse-end", "sse-before-done"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			streaming := mode == "sse-end" || mode == "sse-before-done"
			reply := string(vector(t, "completion.json"))
			if streaming {
				reply = combinedFrame + doneFrame
			}
			at, s := openReply(t, ctx, streaming, reply)
			if mode == "before-read" {
				cancel()
			}
			var ends int
			err := ports.ReadStream(ctx, at, s, nil, func(e domain.Event) error {
				if e.Kind == domain.TextDelta {
					switch mode {
					case "after-text", "sse-before-done":
						cancel()
					case "sink-error":
						return io.ErrShortWrite
					}
				}
				if e.Kind == domain.End {
					ends++
					if !s.Receipt().Complete {
						t.Fatal("receipt must be visible before End delivery")
					}
					cancel()
				}
				return nil
			})
			switch mode {
			case "sink-error":
				if !errors.Is(err, io.ErrShortWrite) || ends != 0 {
					t.Fatal("lost delivery failure")
				}
			case "end", "sse-end":
				if err != nil || ends != 1 {
					t.Fatalf("late cancel: ends=%d err=%v", ends, err)
				}
			default:
				if !errors.Is(err, context.Canceled) || ends != 0 {
					t.Fatal("expected cancellation without End")
				}
			}
			s.Close()
			r := s.Receipt()
			complete := mode != "sse-before-done"
			e := r.Evidence
			if r.ProviderRequestID != "receipt-1" || r.Complete != complete || r.UsageFinal != complete || e.Execution != domain.Executed || e.Usage == nil || e.Usage.TotalTokens != 5 || e.Cost != domain.CostUnknown || e.Amount != nil {
				t.Fatal("receipt lost or promoted an incomplete stream")
			}
			e.Usage.TotalTokens = 0
			if s.Receipt().Evidence.Usage.TotalTokens != 5 {
				t.Fatal("mutable receipt alias")
			}
		})
	}
}

func TestUsageFinality(t *testing.T) {
	for _, tc := range []struct {
		name, reply string
		uses        int
		final       bool
		wantErr     error
	}{
		{"early", usageFrame + textFrame + finishFrame + doneFrame, 1, false, nil},
		{"confirmed-duplicate", usageFrame + textFrame + finishFrame + usageFrame + doneFrame, 1, true, nil},
		{"combined", combinedFrame + doneFrame, 1, true, nil},
		{"missing", textFrame + finishFrame + doneFrame, 0, false, nil},
		{"no-done", combinedFrame, 1, false, domain.UpstreamInterrupted},
		{"late-malformed", combinedFrame + "data: {\n\n" + doneFrame, 1, false, domain.UpstreamInterrupted},
		{"late-provider-error", combinedFrame + "event: error\ndata: {}\n\n" + doneFrame, 1, false, domain.UpstreamFailure},
		{"late-oversize", combinedFrame + "data: " + strings.Repeat("x", 256<<10) + "\n\n" + doneFrame, 1, false, domain.PayloadTooLarge},
		{"zero-after-text", textFrame + finishFrame + "data: " + `{"choices":[],"usage":{"prompt_tokens":0,"completion_tokens":0,"total_tokens":0}}` + "\n\n" + doneFrame, 0, false, domain.UpstreamInterrupted},
		{"bom-error", "\ufeffevent: error\ndata: {}\n\n" + doneFrame, 0, false, domain.UpstreamFailure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			at, s := openReply(t, t.Context(), true, tc.reply)
			uses, ends := 0, 0
			err := ports.ReadStream(t.Context(), at, s, nil, func(e domain.Event) error {
				if e.Kind == domain.UsageEvent {
					uses++
				}
				if e.Kind == domain.End {
					ends++
				} else if s.Receipt().UsageFinal {
					t.Fatal("trusted usage before DONE")
				}
				return nil
			})
			r := s.Receipt()
			if !errors.Is(err, tc.wantErr) || r.UsageFinal != tc.final || r.Complete != (tc.wantErr == nil) || r.Complete != (ends == 1) || uses != tc.uses || (r.Evidence.Usage == nil) != (uses == 0) {
				t.Fatalf("uses=%d ends=%d complete=%v final=%v err=%v", uses, ends, r.Complete, r.UsageFinal, err)
			}
			if !tc.final {
				status := domain.AttemptSucceeded
				if err != nil {
					status = domain.AttemptFailed
				}
				b, err := domain.ClassifyBilling(status, r.Evidence)
				if err != nil || b.Status != domain.Pending || b.ChargedNanos != nil {
					t.Fatal("unknown cost released or settled")
				}
			}
		})
	}
}

// Cancel in the gap between Next and the consumer's second ctx.Err check.
type cancelAfterNext struct {
	ports.Stream
	cancel context.CancelFunc
}

func (s cancelAfterNext) Next(ctx context.Context) (domain.Event, error) {
	e, err := s.Stream.Next(ctx)
	if err != nil || e.Kind == domain.End {
		s.cancel()
	}
	return e, err
}

func TestReceiptAtCancellationBoundary(t *testing.T) {
	for _, tc := range []struct {
		name, tail string
		complete   bool
	}{
		{"failed", "event: error\ndata: {}\n\n", false},
		{"completed", doneFrame, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			at, s := openReply(t, ctx, true, combinedFrame+tc.tail)
			err := ports.ReadStream(ctx, at, cancelAfterNext{s, cancel}, nil, func(e domain.Event) error {
				if e.Kind == domain.End {
					t.Fatal("end should not reach cancelled sink")
				}
				return nil
			})
			r := s.Receipt()
			if !errors.Is(err, context.Canceled) || r.Complete != tc.complete || r.UsageFinal != tc.complete || r.Evidence.Usage == nil || r.Evidence.Usage.TotalTokens != 5 {
				t.Fatal("lost or fabricated terminal evidence")
			}
			if tc.complete {
				if r.Failure != nil {
					t.Fatal("late cancel changed provider success")
				}
			} else if r.Failure == nil || r.Failure.Reason != domain.UpstreamFailure || r.Failure.ProviderRequestID != "receipt-1" || r.Failure.Evidence.Execution != domain.Executed {
				t.Fatal("lost typed failure racing with cancellation")
			}
		})
	}
}

func TestCancelWaitingForUsageIsolated(t *testing.T) {
	guard, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	var calls atomic.Int32
	stopped := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		if n == 1 {
			io.WriteString(w, textFrame+finishFrame)
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				close(stopped)
			case <-guard.Done():
			}
			return
		}
		io.WriteString(w, textFrame)
		w.(http.Flusher).Flush()
		select {
		case <-stopped:
			io.WriteString(w, finishFrame+usageFrame+doneFrame)
		case <-guard.Done():
		}
	}))
	t.Cleanup(up.Close)
	a, at, in := setup(t, up.URL, true)
	ctx, cancel := context.WithCancel(guard)
	defer cancel()
	first, err := a.Open(ctx, at, in)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	next(t, first, domain.Start)
	next(t, first, domain.TextDelta)
	next(t, first, domain.Finish)
	result := make(chan error, 1)
	go func() { _, err := first.Next(ctx); result <- err }()
	at.Lease.AttemptID = "a2"
	at.Lease.RequestID = "r2"
	in.Request.ID = "r2"
	second, err := a.Open(guard, at, in)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	cancel()
	var ends int
	err = ports.ReadStream(guard, at, second, nil, func(e domain.Event) error {
		if e.Kind == domain.End {
			ends++
		}
		return nil
	})
	if err != nil || ends != 1 || calls.Load() != 2 {
		t.Fatalf("second ends=%d calls=%d error=%v", ends, calls.Load(), err)
	}
	select {
	case err := <-result:
		var f *domain.Failure
		if !errors.Is(err, context.Canceled) || !errors.As(err, &f) || f.Evidence.Execution != domain.Executed || f.Evidence.Cost != domain.CostUnknown || f.Evidence.Usage != nil {
			t.Fatal("incorrect cancellation after finish")
		}
	case <-guard.Done():
		t.Fatal("waiting for usage did not exit")
	}
}
