package stream_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/ports/porttest"
	"github.com/luzhuzai/l-ai-gateway/internal/stream"
)

const requestID = "018f9c20-1111-7111-8111-111111111111"

type writer struct {
	header                           http.Header
	body                             bytes.Buffer
	status, headers, writes, flushes int
	deadline                         time.Time
	deadlines                        []time.Time
	onHeader                         func()
	write                            func([]byte) (int, error)
	flushErr                         error
}

func (w *writer) Header() http.Header {
	if w.header == nil {
		w.header = make(http.Header)
	}
	return w.header
}
func (w *writer) WriteHeader(code int) {
	if w.onHeader != nil {
		w.onHeader()
	}
	w.headers++
	w.status = code
}
func (w *writer) Write(p []byte) (int, error) {
	w.writes++
	if w.write != nil {
		return w.write(p)
	}
	return w.body.Write(p)
}
func (w *writer) FlushError() error { w.flushes++; return w.flushErr }
func (w *writer) SetWriteDeadline(d time.Time) error {
	w.deadline = d
	w.deadlines = append(w.deadlines, d)
	return nil
}

type wrapper struct{ http.ResponseWriter }

func (w wrapper) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func config(cancel context.CancelFunc) stream.Config {
	return stream.Config{RequestID: requestID, Model: "logical", Stream: true, Cancel: cancel, Budget: stream.NewBudget(2 << 20)}
}

func open(t *testing.T, ctx context.Context, w http.ResponseWriter, c stream.Config) *stream.Sink {
	t.Helper()
	s, err := stream.New(ctx, wrapper{wrapper{w}}, c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func emit(t *testing.T, s *stream.Sink, events ...domain.Event) {
	t.Helper()
	for _, e := range events {
		if err := s.Emit(e); err != nil {
			t.Fatalf("event %d: %v", e.Kind, err)
		}
	}
}

var (
	start  = domain.Event{Kind: domain.Start}
	text   = domain.Event{Kind: domain.TextDelta, Text: "test"}
	finish = domain.Event{Kind: domain.Finish, FinishReason: domain.Stop}
	end    = domain.Event{Kind: domain.End}
	fault  = domain.Event{Kind: domain.Fault, Reason: domain.UpstreamFailure}
)

func TestV19RoleThenFault(t *testing.T) {
	for _, tc := range []struct {
		event  domain.Event
		want   domain.Reason
		status int
	}{
		{fault, domain.UpstreamFailure, 502},
		{domain.Event{Kind: domain.ToolDelta}, domain.UnsupportedCapability, 422},
	} {
		w := new(writer)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		s := open(t, t.Context(), w, config(cancel))
		emit(t, s, start)
		if err := s.Emit(tc.event); !errors.Is(err, tc.want) {
			t.Fatalf("unexpected failure: %v", err)
		}
		if s.Committed() || len(w.header) != 0 || w.headers+w.writes+w.flushes != 0 || len(w.deadlines) != 0 {
			t.Fatal("role or failure committed a response")
		}
		if ctx.Err() == nil {
			t.Fatal("attempt still active")
		}
		w.WriteHeader(tc.status) // The engine still owns the pre-commit HTTP error.
		if err := s.Emit(text); !errors.Is(err, io.ErrClosedPipe) || w.headers != 1 || w.status != tc.status {
			t.Fatal("continued after terminal failure")
		}
	}
}

func TestInvalidConfig(t *testing.T) {
	_, cancel := context.WithCancel(t.Context())
	defer cancel()
	for _, change := range []func(*stream.Config){
		func(c *stream.Config) { c.Budget = nil },
		func(c *stream.Config) { c.Budget = stream.NewBudget(0) },
		func(c *stream.Config) { c.Cancel = nil },
		func(c *stream.Config) { c.Model = "" },
		func(c *stream.Config) { c.RequestID = "invalid" },
		func(c *stream.Config) { c.WriteTimeout = -1 },
		func(c *stream.Config) { c.MaxResponseBytes = -1 },
	} {
		c := config(cancel)
		change(&c)
		if _, err := stream.New(t.Context(), new(writer), c); err == nil {
			t.Fatal("invalid response configuration accepted")
		}
	}
}

func TestV20OneErrorNoDone(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := config(cancel)
	w := new(writer)
	s := open(t, t.Context(), w, c)
	w.onHeader = func() {
		if !s.Committed() {
			t.Error("commit flag set too late")
		}
	}
	emit(t, s, start, text)
	if !s.Committed() || w.flushes != 1 || !w.deadline.IsZero() {
		t.Fatal("first content was not flushed or idle deadline remains")
	}
	emit(t, s, domain.Event{Kind: domain.Fault, Reason: domain.Reason("private"), Text: "private"})
	for _, e := range []domain.Event{fault, finish, end, text} {
		if !errors.Is(s.Emit(e), io.ErrClosedPipe) {
			t.Fatal("accepted event after fault")
		}
	}
	b := w.body.Bytes()
	_, problem, ok := bytes.Cut(b, []byte("event: error\ndata: "))
	if !ok || !json.Valid(problem) {
		t.Fatal("invalid error event JSON")
	}
	if w.status != 200 || w.headers != 1 || w.writes != 2 || w.flushes != 2 ||
		bytes.Count(b, []byte("event: error\n")) != 1 || bytes.Contains(b, []byte("[DONE]")) ||
		!bytes.Contains(b, []byte("upstream_interrupted")) || !bytes.Contains(b, []byte(requestID)) ||
		bytes.Contains(b, []byte("private")) || !bytes.HasSuffix(b, []byte("\n\n")) {
		t.Fatal("invalid interruption response")
	}
	if ctx.Err() == nil || c.Budget.Used() != 0 {
		t.Fatal("fault retained resources")
	}
}

func TestWriteFailureIsTerminal(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		n                        int
		writeErr, flushErr, want error
	}{
		{"zero", 0, nil, nil, io.ErrShortWrite},
		{"short", 3, nil, nil, io.ErrShortWrite},
		{"partial", 3, io.ErrClosedPipe, nil, io.ErrClosedPipe},
		{"peer gone", 0, io.ErrClosedPipe, nil, io.ErrClosedPipe},
		{"flush", -1, nil, io.ErrUnexpectedEOF, io.ErrUnexpectedEOF},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			c := config(cancel)
			w := &writer{flushErr: tc.flushErr}
			s := open(t, t.Context(), w, c)
			w.write = func(p []byte) (int, error) {
				if !s.Committed() || w.deadline.IsZero() || c.Budget.Used() < int64(len(p)) {
					t.Error("uncommitted, unbounded or uncharged write")
				}
				if tc.n < 0 {
					return len(p), nil
				}
				return tc.n, tc.writeErr
			}
			if err := s.Emit(text); !errors.Is(err, tc.want) {
				t.Fatalf("error: %v", err)
			}
			wantFlushes := 0
			if tc.flushErr != nil {
				wantFlushes = 1
			}
			if !s.Committed() || ctx.Err() == nil || c.Budget.Used() != 0 || s.Emit(fault) == nil || s.Emit(end) == nil ||
				w.headers != 1 || w.writes != 1 || w.flushes != wantFlushes {
				t.Fatal("write failure did not stop delivery")
			}
		})
	}
}

func TestProtocolFailure(t *testing.T) {
	for _, events := range [][]domain.Event{
		{end}, {start, start}, {{Kind: domain.Finish, FinishReason: "unknown"}},
		{text, finish, text}, {text, finish, finish}, {text, {Kind: domain.TextDelta, Text: "\xff"}},
		{text, {Kind: domain.UsageEvent, Usage: domain.Usage{TotalTokens: 1}}},
		{{Kind: domain.TextDelta, Text: "a", Model: "a"}, {Kind: domain.TextDelta, Text: "b", Model: "b"}},
	} {
		ctx, cancel := context.WithCancel(t.Context())
		c := config(cancel)
		w := new(writer)
		s := open(t, t.Context(), w, c)
		emit(t, s, events[:len(events)-1]...)
		err := s.Emit(events[len(events)-1])
		if !errors.Is(err, domain.UpstreamInterrupted) || ctx.Err() == nil || !errors.Is(s.Emit(end), io.ErrClosedPipe) ||
			c.Budget.Used() != 0 || bytes.Contains(w.body.Bytes(), []byte("[DONE]")) {
			t.Fatal("invalid sequence completed")
		}
		if s.Committed() != (bytes.Count(w.body.Bytes(), []byte("event: error")) == 1) || w.headers > 1 {
			t.Fatal("invalid failure framing")
		}
		cancel()
	}
}

func TestV20ReadStreamEOF(t *testing.T) {
	attempt, cancel := context.WithCancel(t.Context())
	defer cancel()
	a := domain.Attempt{Lease: domain.Lease{Deadline: time.Now().Add(time.Minute)}}
	reader, err := (porttest.Adapter{Events: []domain.Event{start, text, finish}}).Open(t.Context(), a, domain.Intent{})
	if err != nil {
		t.Fatal(err)
	}
	w := new(writer)
	s := open(t, t.Context(), w, config(cancel))
	err = ports.ReadStream(attempt, a, reader, nil, s.Emit)
	if !errors.Is(err, domain.UpstreamInterrupted) {
		t.Fatal("bare EOF after finish did not interrupt")
	}
	if _, err := reader.Next(t.Context()); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal("reader not closed")
	}
	emit(t, s, domain.Event{Kind: domain.Fault, Reason: domain.UpstreamInterrupted})
	if w.headers != 1 || w.flushes != 3 || bytes.Count(w.body.Bytes(), []byte("event: error")) != 1 ||
		bytes.Contains(w.body.Bytes(), []byte("[DONE]")) || s.Emit(end) == nil {
		t.Fatal("successful End manufactured after EOF")
	}
}
