package stream_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/stream"
)

// The slow peer takes every remaining byte after the first stream commits.
// Neither a failure nor a durable End may need another byte from the pool.
func TestV20TerminalUnderPressure(t *testing.T) {
	for _, tc := range []struct {
		name string
		last domain.Event
		fail bool
	}{
		{"fault", fault, true},
		{"end", end, false},
		{"rejected delta", text, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				attempt, cancel := context.WithCancel(t.Context())
				defer cancel()
				c := config(cancel)
				const limit = 4096
				c.Budget = stream.NewBudget(limit)
				w := new(writer)
				a := open(t, t.Context(), w, c)
				emit(t, a, text)
				if tc.last != text {
					emit(t, a, finish)
				}
				before := w.writes
				overhead := bytes.Index(w.body.Bytes(), []byte("\n\n")) + 2 - len(text.Text)
				available := limit - int(c.Budget.Charged())
				release := make(chan struct{})
				result := make(chan error, 1)
				_, stop := context.WithCancel(t.Context())
				defer stop()
				c.Cancel = stop
				peer := open(t, t.Context(), &writer{write: func(p []byte) (int, error) {
					<-release
					return len(p), nil
				}}, c)
				go func() {
					result <- peer.Emit(domain.Event{Kind: domain.TextDelta, Text: strings.Repeat("x", available-overhead)})
				}()
				synctest.Wait()
				if c.Budget.Charged() != limit || c.Budget.Used() != int64(available) || !peer.Committed() {
					t.Error("peer did not exhaust the budget")
				}
				err := a.Emit(tc.last)
				var want error
				if tc.last == text {
					want = stream.ErrBudget
				}
				if !errors.Is(err, want) || w.headers != 1 || w.writes != before+1 || w.flushes != before+1 ||
					(attempt.Err() != nil) != tc.fail || !errors.Is(a.Emit(end), io.ErrClosedPipe) {
					t.Errorf("terminal delivery failed: err=%v writes=%d", err, w.writes)
				}
				nerr, done := bytes.Count(w.body.Bytes(), []byte("event: error\n")), bytes.Count(w.body.Bytes(), []byte("data: [DONE]\n\n"))
				if nerr+done != 1 || (nerr == 1) != tc.fail || c.Budget.Used() != int64(available) || c.Budget.Charged() != int64(available) {
					t.Errorf("terminal counts error=%d done=%d or peer charge changed", nerr, done)
				}
				close(release)
				if err := <-result; err != nil {
					t.Fatal(err)
				}
				peer.Close()
				if c.Budget.Used() != 0 || c.Budget.Charged() != 0 {
					t.Error("budget retained")
				}
			})
		})
	}
}

// A writer may have a deadline method without supporting Flush.
type deadlineOnly struct{ http.ResponseWriter }

func (deadlineOnly) SetWriteDeadline(time.Time) error { return nil }

func TestNoFlushBeforeCommit(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := config(cancel)
	w := new(writer)
	s := open(t, t.Context(), deadlineOnly{w}, c)
	err := s.Emit(text)
	if !errors.Is(err, http.ErrNotSupported) || s.Committed() || w.headers+w.writes != 0 || ctx.Err() == nil || c.Budget.Used() != 0 || c.Budget.Charged() != 0 {
		t.Fatalf("missing flush detected too late: committed=%t writes=%d err=%v", s.Committed(), w.writes, err)
	}
}

// The owner may persist success before offering End. Any capacity failure
// for already known JSON bytes must be reported on Finish or the tail usage.
func TestJSONCapacityBeforeEnd(t *testing.T) {
	for _, withUsage := range []bool{false, true} {
		_, stop := context.WithCancel(t.Context())
		defer stop()
		c := config(stop)
		c.Stream = false
		probe := new(writer)
		s := open(t, t.Context(), probe, c)
		emit(t, s, text, finish)
		if withUsage {
			emit(t, s, usage(3))
		}
		emit(t, s, end)
		for _, delta := range []int{-1, 0} {
			attempt, cancel := context.WithCancel(t.Context())
			defer cancel()
			c.Cancel = cancel
			c.MaxResponseBytes = probe.body.Len() + delta
			w := new(writer)
			s := open(t, t.Context(), w, c)
			emit(t, s, text)
			last := finish
			if withUsage {
				emit(t, s, finish)
				last = usage(3)
			}
			err := s.Emit(last)
			if w.headers+w.writes != 0 || s.Committed() {
				t.Fatal("committed before End")
			}
			if delta < 0 {
				if !errors.Is(err, stream.ErrTooLarge) || attempt.Err() == nil || c.Budget.Charged() != 0 {
					t.Errorf("usage=%v late size rejection: err=%v charged=%d", withUsage, err, c.Budget.Charged())
				}
				s.Close()
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			if c.Budget.Charged() != int64(c.MaxResponseBytes) {
				t.Fatal("missing tail capacity")
			}
			emit(t, s, end)
			if w.writes != 1 || w.body.Len() != probe.body.Len() || c.Budget.Charged() != 0 {
				t.Error("exact size did not finish cleanly")
			}
		}
	}
}

func TestTerminalFlushFailure(t *testing.T) {
	for _, last := range []domain.Event{end, fault} {
		attempt, abort := context.WithCancel(t.Context())
		c := config(abort)
		w := new(writer)
		s := open(t, t.Context(), w, c)
		emit(t, s, text, finish)
		w.flushErr = io.ErrClosedPipe
		err := s.Emit(last)
		s.Close()
		if !errors.Is(err, w.flushErr) || attempt.Err() == nil || !s.Committed() ||
			s.Emit(end) == nil || s.Emit(fault) == nil || w.headers != 1 || w.writes != 3 || w.flushes != 3 ||
			c.Budget.Used() != 0 || c.Budget.Charged() != 0 {
			t.Errorf("terminal flush error=%v writes=%d charged=%d", err, w.writes, c.Budget.Charged())
		}
		if bytes.Contains(w.body.Bytes(), []byte("[DONE]")) != (last == end) || bytes.Contains(w.body.Bytes(), []byte("event: error")) != (last == fault) {
			t.Error("terminal flush failure was followed by a second termination")
		}
		abort()
	}
}

func TestV21EscapedWireAccounting(t *testing.T) {
	_, stop := context.WithCancel(t.Context())
	defer stop()
	c := config(stop)
	probe := new(writer)
	s := open(t, t.Context(), probe, c)
	emit(t, s, text)
	space := stream.MaxFrameBytes - probe.body.Len() + len(text.Text)
	s.Close()
	// A control character expands to six bytes. Fill the remaining space
	// exactly so that a one-byte underestimate would force append to grow.
	content := strings.Repeat("\x00", space/6) + strings.Repeat("x", space%6)
	for _, over := range []bool{false, true} {
		_, abort := context.WithCancel(t.Context())
		c.Cancel = abort
		c.Budget = stream.NewBudget(stream.MaxFrameBytes)
		w := &writer{write: func(p []byte) (int, error) {
			if len(p) != stream.MaxFrameBytes || cap(p) != len(p) || int64(cap(p)) != c.Budget.Charged() {
				t.Error("incorrect frame charge")
			}
			return len(p), nil
		}}
		s := open(t, t.Context(), w, c)
		value := content
		if over {
			value += "x"
		}
		err := s.Emit(domain.Event{Kind: domain.TextDelta, Text: value})
		if (over && !errors.Is(err, stream.ErrTooLarge)) || (!over && err != nil) || s.Committed() == over {
			t.Errorf("over=%t err=%v committed=%t", over, err, s.Committed())
		}
		s.Close()
		abort()
		if c.Budget.Charged() != 0 {
			t.Error("charge not released")
		}
	}
}
