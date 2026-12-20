package openai_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
)

func TestJSONFirstEventTimeout(t *testing.T) {
	var calls atomic.Int32
	stopped := make(chan struct{}, 1)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, "{")
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
			select {
			case stopped <- struct{}{}:
			default:
			}
		case <-t.Context().Done():
		}
	}))
	t.Cleanup(up.Close)
	a, at, in := setupWithTimeout(t, up.URL, false, 250*time.Millisecond)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	at.Lease.Deadline = deadline
	in.Request.Deadline = deadline
	s, err := a.Open(ctx, at, in)
	var f *domain.Failure
	if s != nil || ctx.Err() != nil || !errors.Is(err, context.DeadlineExceeded) || !errors.As(err, &f) || f.Reason != domain.DeadlineExceeded || f.Evidence.Execution != domain.PossiblySent || f.Evidence.Cost != domain.CostUnknown {
		t.Fatalf("parent=%v open=%v", ctx.Err(), err)
	}
	select {
	case <-stopped:
	case <-ctx.Done():
		t.Fatal("server still waiting")
	}
	if calls.Load() != 1 {
		t.Fatalf("physical requests=%d", calls.Load())
	}
}

// A completed JSON response can still be waiting for the single consumer.
// While it owns its buffered result, another billable POST must not start.
func TestBufferedJSONSlots(t *testing.T) {
	var calls atomic.Int32
	reply := vector(t, "completion.json")
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Write(reply)
	}))
	t.Cleanup(up.Close)
	a, at, in := setup(t, up.URL, false)
	open := func(i int) (ports.Stream, error) {
		id := strconv.Itoa(i)
		in.Request.ID = domain.RequestID(id)
		at.Lease.RequestID = in.Request.ID
		at.Lease.AttemptID = domain.AttemptID(id)
		return a.Open(t.Context(), at, in)
	}
	var first ports.Stream
	for i := 0; i < 32; i++ {
		s, err := open(i)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		if i == 0 {
			first = s
		}
	}
	s, err := open(32)
	if s != nil {
		defer s.Close()
	}
	var f *domain.Failure
	if !errors.As(err, &f) || !errors.Is(err, domain.Unavailable) || f.Evidence.Cost != domain.NoCharge || f.Evidence.Execution != domain.NotExecuted || calls.Load() != 32 {
		t.Fatalf("saturated requests=%d err=%v", calls.Load(), err)
	}
	first.Close()
	first.Close()
	s, err = open(33)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if calls.Load() != 33 {
		t.Fatalf("physical requests=%d", calls.Load())
	}
}

// The server deliberately leaves the HTTP body open after a terminal frame
// or rejection. A missing client-side Close would keep the handler alive.
func TestReleaseBodyWithoutEOF(t *testing.T) {
	for _, tc := range []struct {
		name        string
		status      int
		media, wire string
		want        error
	}{
		{"done", 200, "text/event-stream", combinedFrame + doneFrame, nil},
		{"invalid-event", 200, "text/event-stream", textFrame + "data: {\n\n", domain.UpstreamInterrupted},
		{"bad-media", 200, "application/json", "{}", domain.UnsupportedCapability},
		{"status", 503, "application/json", "{}", domain.Unavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			guard, stop := context.WithTimeout(t.Context(), 5*time.Second)
			defer stop()
			var calls atomic.Int32
			stopped := make(chan struct{})
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) != 1 {
					t.Error("replayed POST")
					return
				}
				io.Copy(io.Discard, r.Body)
				w.Header().Set("Content-Type", tc.media)
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.wire)
				w.(http.Flusher).Flush()
				select {
				case <-r.Context().Done():
					close(stopped)
				case <-guard.Done():
				}
			}))
			t.Cleanup(up.Close)
			a, at, in := setup(t, up.URL, true)
			s, err := a.Open(guard, at, in)
			if err == nil {
				err = ports.ReadStream(guard, at, s, nil, func(domain.Event) error { return nil })
			}
			if !errors.Is(err, tc.want) || calls.Load() != 1 {
				t.Fatalf("requests=%d err=%v", calls.Load(), err)
			}
			select {
			case <-stopped:
			case <-guard.Done():
				t.Fatal("body stayed open")
			}
		})
	}
}
