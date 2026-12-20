package openai_test

import (
	"bytes"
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
	"github.com/luzhuzai/l-ai-gateway/internal/provider/openai"
)

func setup(t *testing.T, base string, stream bool) (*openai.Adapter, domain.Attempt, domain.Intent) {
	t.Helper()
	return setupWithTimeout(t, base, stream, 0)
}

func setupWithTimeout(t *testing.T, base string, stream bool, timeout time.Duration) (*openai.Adapter, domain.Attempt, domain.Intent) {
	t.Helper()
	a, err := openai.New(openai.Config{JSONTimeout: timeout, Endpoint: base + "/v1/chat/completions", APIKey: "synthetic", Provider: "lab", Deployment: "lab-a", Alias: "chat-standard", Model: "fake-text-a"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.CloseIdleConnections)
	p := domain.Principal{Tenant: "tenant", Project: "project", ID: "user"}
	limit := time.Now().Add(5 * time.Second)
	at := domain.Attempt{Lease: domain.Lease{RequestID: "r", AttemptID: "a", Principal: p, Deadline: limit, Number: 1},
		Candidate: domain.Candidate{Provider: "lab", Deployment: "lab-a", Model: "fake-text-a", Features: domain.Capabilities{Text: true, Stream: true}, ContextTokens: 8192, MaxOutputTokens: 1024}}
	in := domain.Intent{Request: domain.Request{ID: "r", Principal: p, Operation: domain.ChatCompletions, Deadline: limit}, Model: "chat-standard",
		Required: domain.Capabilities{Text: true, Stream: stream}, Messages: []domain.Message{{Role: domain.User, Content: "synthetic"}}, MaxCompletionTokens: 8}
	return a, at, in
}

func vector(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("../../../testdata/openai/" + name)
	if err != nil {
		t.Fatal(err)
	}
	// Complete the final SSE separator after the fixture's last line.
	if strings.HasSuffix(name, ".sse") {
		b = append(b, '\n')
	}
	return b
}

func next(t *testing.T, s ports.Stream, k domain.EventKind) domain.Event {
	t.Helper()
	e, err := s.Next(t.Context())
	if err != nil || e.Kind != k || e.Model != "fake-text-a" || e.Position != 0 {
		t.Fatalf("expected kind %d, got %d, err=%v", k, e.Kind, err)
	}
	return e
}

func TestV16SnapshotsWaitForDone(t *testing.T) {
	prefix, tail, ok := bytes.Cut(vector(t, "usage.sse"), []byte("data: [DONE]"))
	if !ok {
		t.Fatal("missing end vector")
	}
	// Split within a UTF-8 rune at the HTTP chunk boundary. The remaining
	// deltas, finish and snapshots are coalesced in a single write.
	cut := bytes.Index(prefix, []byte("界")) + 1
	if cut == 0 {
		t.Fatal("missing UTF-8 fixture")
	}
	var calls atomic.Int32
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.Header().Set("X-Request-ID", "req-1")
		w.Write(prefix[:cut])
		w.(http.Flusher).Flush()
		w.Write(prefix[cut:])
		w.(http.Flusher).Flush()
		select {
		case <-release:
			w.Write(append([]byte("data: [DONE]"), tail...))
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	a, at, in := setup(t, server.URL, true)
	s, err := a.Open(t.Context(), at, in)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if e := next(t, s, domain.Start); e.ProviderRequestID != "req-1" || e.CanCommit() {
		t.Fatal("bad start")
	}
	if e := next(t, s, domain.TextDelta); e.Text != "界" {
		t.Fatal("role counted as text")
	}
	if e := next(t, s, domain.UsageEvent); e.Usage.TotalTokens != 4 {
		t.Fatal("missing first snapshot")
	}
	if e := next(t, s, domain.Finish); e.FinishReason != domain.Stop {
		t.Fatal("missing finish")
	}
	if e := next(t, s, domain.UsageEvent); e.Usage.TotalTokens != 5 || e.Usage.CompletionTokens != 2 {
		t.Fatal("snapshot was summed")
	}
	close(release)
	next(t, s, domain.End)
	if _, err := s.Next(t.Context()); err != io.EOF || calls.Load() != 1 {
		t.Fatalf("not a single completion: %v", err)
	}
}

func TestV18Interrupted(t *testing.T) {
	for _, name := range []string{"interrupted.sse", "usage.sse"} {
		data, _, _ := bytes.Cut(vector(t, name), []byte("data: [DONE]"))
		var calls atomic.Int32
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("X-Request-Id", "req-2")
			w.Write(data)
		}))
		a, at, in := setup(t, up.URL, true)
		s, err := a.Open(t.Context(), at, in)
		if err != nil {
			t.Fatal(err)
		}
		var ends, text int
		err = ports.ReadStream(t.Context(), at, s, nil, func(e domain.Event) error {
			if e.Kind == domain.End {
				ends++
			}
			if e.Kind == domain.TextDelta {
				text++
			}
			return nil
		})
		up.Close()
		var f *domain.Failure
		if !errors.As(err, &f) || !errors.Is(err, domain.UpstreamInterrupted) || f.ProviderRequestID != "req-2" ||
			f.Evidence.Execution != domain.Executed || f.Evidence.Cost != domain.CostUnknown || f.Evidence.Amount != nil || ends != 0 || text == 0 || calls.Load() != 1 {
			t.Fatalf("invalid interruption: ends=%d text=%d calls=%d err=%v", ends, text, calls.Load(), err)
		}
		u := f.Evidence.Usage
		if name == "interrupted.sse" && u != nil || name == "usage.sse" && (u == nil || u.TotalTokens != 5) {
			t.Fatal("lost or fabricated usage")
		}
	}
}
