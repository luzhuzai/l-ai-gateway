package ports_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/ports/porttest"
)

func original() domain.Attempt {
	return domain.Attempt{
		Lease:     domain.Lease{AttemptID: "a1", RequestID: "r1", Deadline: time.Now().Add(30 * time.Second)},
		Candidate: domain.Candidate{Provider: "lab", Deployment: "d1", Model: "text-v1"},
	}
}

func frame(n uint64, text string) domain.Event {
	return domain.Event{Kind: domain.TextDelta, Model: "text-v1", ProviderRequestID: "g1", Position: n, Text: text}
}

func script(t *testing.T, events ...domain.Event) ports.Stream {
	t.Helper()
	s, err := (porttest.Adapter{Events: events}).Open(t.Context(), domain.Attempt{}, domain.Intent{})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

type responseStream struct {
	io.ReadCloser
	dec *json.Decoder
}

func (s responseStream) Next(context.Context) (domain.Event, error) {
	var e domain.Event
	err := s.dec.Decode(&e)
	return e, err
}

// Use a real second HTTP request. Only the first call can create a generation.
func TestResumeSameModel(t *testing.T) {
	var creates, reads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		enc := json.NewEncoder(w)
		switch {
		case r.Method == "POST" && r.URL.Path == "/text-v1":
			creates.Add(1)
			_ = enc.Encode(frame(1, "a"))
			// Upstream closes without Finish or End.
		case r.Method == "GET" && r.URL.Path == "/text-v1/g1" && r.URL.Query().Get("after") == "1":
			reads.Add(1)
			_ = enc.Encode(frame(2, "b"))
			finish := frame(3, "")
			finish.Kind, finish.FinishReason = domain.Finish, domain.Stop
			_ = enc.Encode(finish)
			end := frame(4, "")
			end.Kind = domain.End
			_ = enc.Encode(end)
		default:
			w.WriteHeader(400)
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	client := server.Client()
	client.Timeout = 3 * time.Second
	open := func(ctx context.Context, method, path string) (ports.Stream, error) {
		req, err := http.NewRequestWithContext(ctx, method, server.URL+path, nil)
		if err != nil {
			return nil, err
		}
		r, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		return responseStream{r.Body, json.NewDecoder(io.LimitReader(r.Body, 4096))}, nil
	}
	first, err := open(ctx, "POST", "/text-v1")
	if err != nil {
		t.Fatal(err)
	}
	a := original()
	resume := func(ctx context.Context, got domain.Attempt, after domain.StreamCursor) (ports.Stream, error) {
		if got != a || after.ProviderRequestID != "g1" || after.Position != 1 || after.Model != "text-v1" {
			t.Fatal("lost original attempt or resume cursor")
		}
		return open(ctx, "GET", "/text-v1/g1?after=1")
	}
	var seen []uint64
	sink := porttest.Sink{Write: func(e domain.Event) error {
		seen = append(seen, e.Position)
		return nil
	}}
	err = ports.ReadStream(ctx, a, first, resume, sink.Emit)
	if err != nil || creates.Load() != 1 || reads.Load() != 1 || !slices.Equal(seen, []uint64{1, 2, 3, 4}) {
		t.Fatalf("error=%v creates=%d resumes=%d positions=%v", err, creates.Load(), reads.Load(), seen)
	}
}

func TestResumeRejectsInvalidSource(t *testing.T) {
	for name, change := range map[string]func(*domain.Event){
		"other model":      func(e *domain.Event) { e.Model = "text-v2" },
		"other generation": func(e *domain.Event) { e.ProviderRequestID = "g2" },
		"unidentified":     func(e *domain.Event) { e.Model = "" },
		"duplicate":        func(e *domain.Event) { e.Position = 1 },
		"gap":              func(e *domain.Event) { e.Position = 3 },
		"no cursor":        func(e *domain.Event) { e.Position = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			e := frame(2, "b")
			change(&e)
			read, write := 0, 0
			resume := func(context.Context, domain.Attempt, domain.StreamCursor) (ports.Stream, error) {
				read++
				return script(t, e), nil
			}
			err := ports.ReadStream(t.Context(), original(), script(t, frame(1, "a")), resume, func(domain.Event) error { write++; return nil })
			if !errors.Is(err, domain.UpstreamInterrupted) || read != 1 || write != 1 {
				t.Fatalf("got err=%v reads=%d writes=%d", err, read, write)
			}
		})
	}
}

func TestResumeBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		wantReads, wantWrites int
		wantErr               error
	}{
		{"cancelled", 0, 1, context.Canceled},
		{"downstream failure", 0, 1, io.ErrShortWrite},
		{"expired", 0, 0, context.DeadlineExceeded},
		{"no position", 0, 1, domain.UpstreamInterrupted},
		{"other original model", 0, 0, domain.UpstreamInterrupted},
		{"no content", 0, 1, domain.UpstreamInterrupted},
		{"second interruption", 1, 2, domain.UpstreamInterrupted},
		{"unsupported", 0, 1, domain.UpstreamInterrupted},
		{"upstream fault", 0, 1, domain.UpstreamFailure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			a, e := original(), frame(1, "a")
			read, write := 0, 0
			resume := func(c context.Context, _ domain.Attempt, _ domain.StreamCursor) (ports.Stream, error) {
				if d, ok := c.Deadline(); !ok || d.After(a.Lease.Deadline) {
					t.Fatal("deadline extended")
				}
				read++
				return script(t, frame(2, "b")), nil
			}
			switch tc.name {
			case "expired":
				a.Lease.Deadline = time.Now().Add(-time.Second)
			case "no position":
				e.Position = 0
			case "other original model":
				e.Model = "text-v2"
			case "no content":
				e.Text = ""
			case "unsupported":
				resume = nil
			case "upstream fault":
				e.Kind, e.Reason = domain.Fault, domain.UpstreamFailure
			}
			first := script(t, e)
			err := ports.ReadStream(ctx, a, first, resume, func(domain.Event) error {
				write++
				if tc.name == "cancelled" {
					cancel()
				}
				if tc.name == "downstream failure" {
					return io.ErrShortWrite
				}
				return nil
			})
			if !errors.Is(err, tc.wantErr) || read != tc.wantReads || write != tc.wantWrites {
				t.Fatalf("err=%v resumes=%d writes=%d", err, read, write)
			}
			if _, err := first.Next(t.Context()); !errors.Is(err, io.ErrClosedPipe) {
				t.Fatal("stream leaked")
			}
		})
	}
}

// A response body can be blocked in a Read that only Close will interrupt.
type blockedRead struct {
	cancel   context.CancelFunc
	closed   chan struct{}
	timedOut bool
}

func (b *blockedRead) Next(context.Context) (domain.Event, error) {
	b.cancel()
	select {
	case <-b.closed:
	case <-time.After(time.Second):
		b.timedOut = true
	}
	return domain.Event{}, io.ErrUnexpectedEOF
}

func (b *blockedRead) Close() error {
	close(b.closed)
	return nil
}

func TestResumeCancelBlockedRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		blocked := &blockedRead{cancel: cancel, closed: make(chan struct{})}
		first := script(t, frame(1, "a"))
		resume := func(context.Context, domain.Attempt, domain.StreamCursor) (ports.Stream, error) { return blocked, nil }
		err := ports.ReadStream(ctx, original(), first, resume, func(domain.Event) error { return nil })
		if !errors.Is(err, context.Canceled) || blocked.timedOut {
			t.Fatal("cancellation failed to unblock read")
		}
	})
}
