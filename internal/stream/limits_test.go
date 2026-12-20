package stream_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/stream"
	"github.com/luzhuzai/l-ai-gateway/internal/testclock"
)

func TestV21SlowWriter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		attempt, cancel := context.WithCancel(t.Context())
		defer cancel()
		c := config(cancel)
		w := new(writer)
		s := open(t, t.Context(), w, c)
		entered := make(chan struct{})
		w.write = func(p []byte) (int, error) {
			if d := time.Until(w.deadline); d != 5*time.Second {
				t.Errorf("write deadline in %v", d)
			}
			close(entered)
			<-time.After(time.Until(w.deadline))
			return 0, os.ErrDeadlineExceeded
		}
		done := make(chan error, 1)
		go func() { done <- s.Emit(text) }()
		<-entered
		held := c.Budget.Used()
		if held <= 0 || held > 64<<10 || !s.Committed() {
			t.Error("unexpected reservation or commit state")
		}
		if !errors.Is(s.Emit(end), stream.ErrConcurrent) {
			t.Error("accepted concurrent writer")
		}
		other, stop := context.WithCancel(t.Context())
		defer stop()
		c.Cancel = stop
		peer := new(writer)
		sibling := open(t, t.Context(), peer, c)
		emit(t, sibling, text)
		if c.Budget.Used() != held {
			t.Error("idle SSE retained a buffer")
		}
		if err := <-done; !errors.Is(err, os.ErrDeadlineExceeded) || attempt.Err() == nil || c.Budget.Used() != 0 {
			t.Fatal("timeout did not cancel and release")
		}
		if w.headers != 1 || w.writes != 1 || w.flushes != 0 || !s.Committed() || s.Emit(fault) == nil {
			t.Fatal("retry after timeout")
		}
		if other.Err() != nil {
			t.Fatal("sibling canceled")
		}
		emit(t, sibling, finish, end)
		if peer.flushes != 3 || c.Budget.Used() != 0 {
			t.Fatal("sibling did not finish")
		}
	})
}

func TestV21FrameLimit(t *testing.T) {
	for _, v := range []string{strings.Repeat("x", 256<<10+1), strings.Repeat("\x00", 50<<10)} {
		ctx, cancel := context.WithCancel(t.Context())
		c := config(cancel)
		s := open(t, t.Context(), new(writer), c)
		err := s.Emit(domain.Event{Kind: domain.TextDelta, Text: v})
		if !errors.Is(err, stream.ErrTooLarge) || ctx.Err() == nil || s.Committed() || c.Budget.Used() != 0 {
			t.Error("oversize wire frame escaped cap or retained bytes")
		}
		cancel()
	}
}

func TestBufferedResponseLimit(t *testing.T) {
	attempt, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := config(cancel)
	c.Stream = false
	c.MaxResponseBytes = 1024
	w := new(writer)
	s := open(t, t.Context(), w, c)
	chunk := domain.Event{Kind: domain.TextDelta, Text: strings.Repeat("a", 512)}
	emit(t, s, chunk)
	if c.Budget.Used() == 0 || w.headers+w.writes+w.flushes != 0 {
		t.Fatal("unaccounted buffer or premature write")
	}
	if !errors.Is(s.Emit(chunk), stream.ErrTooLarge) || s.Committed() || attempt.Err() == nil || c.Budget.Used() != 0 || s.Emit(end) == nil {
		t.Fatal("exceeded total response limit")
	}
}

func TestSharedBudget(t *testing.T) {
	attempt, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := config(cancel)
	c.Budget = stream.NewBudget(1350)
	c.Stream = false
	buf := open(t, t.Context(), new(writer), c)
	chunk := domain.Event{Kind: domain.TextDelta, Text: strings.Repeat("x", 700)}
	emit(t, buf, chunk)
	held := c.Budget.Used()
	if held < 700 || held > 1350 {
		t.Fatal("JSON buffer not accounted")
	}
	denied, stop := context.WithCancel(t.Context())
	defer stop()
	c.Cancel = stop
	c.Stream = true
	s := open(t, t.Context(), new(writer), c)
	if !errors.Is(s.Emit(chunk), stream.ErrBudget) || s.Committed() || denied.Err() == nil || c.Budget.Used() != held {
		t.Fatal("SSE exceeded shared budget or released another request's bytes")
	}
	// The final size would fit, but old and new buffers must coexist while copying.
	if !errors.Is(buf.Emit(text), stream.ErrBudget) || buf.Committed() || attempt.Err() == nil || c.Budget.Used() != 0 {
		t.Fatal("buffer growth exceeded peak budget or did not release")
	}
	_, cancelNew := context.WithCancel(t.Context())
	defer cancelNew()
	c.Cancel = cancelNew
	emit(t, open(t, t.Context(), new(writer), c), chunk, finish, end)
	if c.Budget.Used() != 0 {
		t.Fatal("leaked capacity")
	}
}

func TestV21ExactWireLimit(t *testing.T) {
	_, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := config(cancel)
	probe := new(writer)
	first := open(t, t.Context(), probe, c)
	emit(t, first, text)
	overhead := probe.body.Len() - len(text.Text)
	first.Close()
	attempt, stop := context.WithCancel(t.Context())
	defer stop()
	c.Cancel = stop
	c.Budget = stream.NewBudget(stream.MaxFrameBytes)
	w := new(writer)
	s := open(t, t.Context(), w, c)
	emit(t, s, domain.Event{Kind: domain.TextDelta, Text: strings.Repeat("x", stream.MaxFrameBytes-overhead)})
	if w.body.Len() != stream.MaxFrameBytes || c.Budget.Used() != 0 {
		t.Fatal("exact frame rejected or retained")
	}
	err := s.Emit(domain.Event{Kind: domain.TextDelta, Text: strings.Repeat("x", stream.MaxFrameBytes)})
	if !errors.Is(err, stream.ErrTooLarge) || !s.Committed() || attempt.Err() == nil || c.Budget.Used() != 0 ||
		w.headers != 1 || w.flushes != 2 || strings.Count(w.body.String(), "event: error") != 1 || s.Emit(end) == nil {
		t.Fatal("oversize frame after commit did not terminate safely")
	}
}

func TestAbandonBufferedOutput(t *testing.T) {
	for _, cancelled := range []bool{true, false} {
		parent, stop := context.WithCancel(t.Context())
		defer stop()
		attempt, cancel := context.WithCancel(parent)
		defer cancel()
		c := config(cancel)
		c.Stream = false
		w := new(writer)
		s := open(t, parent, w, c)
		emit(t, s, text)
		if cancelled {
			stop()
			if !errors.Is(s.Emit(finish), context.Canceled) {
				t.Fatal("missed cancellation")
			}
		}
		s.Close()
		s.Close()
		if attempt.Err() == nil || c.Budget.Used() != 0 || s.Committed() || w.writes != 0 || s.Emit(end) == nil {
			t.Fatal("abandoned response leaked")
		}
	}
}

func TestCancelOrTimeoutBeforeFlush(t *testing.T) {
	for _, expire := range []bool{false, true} {
		parent, stop := context.WithCancel(t.Context())
		defer stop()
		attempt, cancel := context.WithCancel(t.Context())
		defer cancel()
		c := config(cancel)
		clock := testclock.New(time.Now())
		c.Clock = clock
		want := context.Canceled
		if expire {
			want = os.ErrDeadlineExceeded
		}
		w := &writer{write: func(p []byte) (int, error) {
			// A buffered Write can succeed even when the deadline expires.
			if expire {
				clock.Advance(5 * time.Second)
			} else {
				stop()
			}
			return len(p), nil
		}}
		s := open(t, parent, w, c)
		err := s.Emit(text)
		if !errors.Is(err, want) || w.flushes != 0 || !s.Committed() || w.writes != 1 || attempt.Err() == nil || c.Budget.Used() != 0 {
			t.Errorf("expired=%t: error=%v flushes=%d", expire, err, w.flushes)
		}
	}
}

func TestConcurrentBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Exactly two frames fit. Keep the successful writers blocked until
		// every other contender has failed without committing.
		const clients = 12
		_, cancel := context.WithCancel(t.Context())
		defer cancel()
		c := config(cancel)
		probe := new(writer)
		emit(t, open(t, t.Context(), probe, c), text, finish, end)
		frameSize := int64(strings.Index(probe.body.String(), "\n\n") + 2)
		budget := stream.NewBudget(2 * frameSize)
		release := make(chan struct{})
		results := make(chan error, clients)
		for range clients {
			_, stop := context.WithCancel(t.Context())
			defer stop()
			cfg := config(stop)
			cfg.Budget = budget
			w := &writer{write: func(p []byte) (int, error) { <-release; return len(p), nil }}
			s := open(t, t.Context(), w, cfg)
			go func() {
				err := s.Emit(text)
				if s.Committed() != (err == nil) {
					t.Error("budget rejection committed")
				}
				results <- err
			}()
		}
		synctest.Wait()
		if len(results) != clients-2 || budget.Used() != 2*frameSize {
			t.Error("unexpected admission count")
		}
		close(release)
		success := 0
		for range clients {
			if err := <-results; err == nil {
				success++
			} else if !errors.Is(err, stream.ErrBudget) {
				t.Error(err)
			}
		}
		if success != 2 || budget.Used() != 0 {
			t.Fatal("concurrent budget imbalance")
		}
	})
}
