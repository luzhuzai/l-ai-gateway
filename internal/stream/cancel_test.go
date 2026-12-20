package stream_test

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/stream"
)

// Only the per-response deadline setter may interrupt the network operation.
// Neither the test nor the Sink closes the connection to wake the writer.
type pipeWriter struct {
	*writer
	conn       net.Conn
	blockFlush bool
}

func (w pipeWriter) SetWriteDeadline(d time.Time) error { return w.conn.SetWriteDeadline(d) }
func (w pipeWriter) Write(p []byte) (int, error) {
	w.writes++
	if w.blockFlush {
		return len(p), nil
	}
	return w.conn.Write(p)
}
func (w pipeWriter) FlushError() error {
	w.flushes++
	_, err := w.conn.Write([]byte{0})
	return err
}

func TestCancelBlockedIO(t *testing.T) {
	for _, flush := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var aborted atomic.Int32
			c := config(func() { aborted.Add(1) })
			left, right := net.Pipe()
			defer left.Close()
			defer right.Close()
			w := pipeWriter{new(writer), left, flush}
			s := open(t, ctx, w, c)
			done := make(chan error, 1)
			go func() { done <- s.Emit(text) }()
			synctest.Wait()
			if !s.Committed() || c.Budget.Used() == 0 {
				t.Error("no blocked write")
			}
			now := time.Now()
			cancel()
			err := <-done
			s.Close()
			if !errors.Is(err, context.Canceled) && !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Errorf("write error=%v", err)
			}
			if time.Since(now) != 0 || aborted.Load() != 1 || c.Budget.Charged() != 0 || w.writes != 1 || (w.flushes == 1) != flush {
				t.Errorf("flush=%v cancel waited %v, aborts=%d charge=%d", flush, time.Since(now), aborted.Load(), c.Budget.Charged())
			}
		})
	}
}

func TestCancelIdleAndDrain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		root, stop := context.WithCancel(t.Context())
		defer stop()
		const count = 128
		budget := stream.NewBudget(1 << 20)
		var aborted atomic.Int32
		var sinks []*stream.Sink
		for i := range count {
			c := config(func() { aborted.Add(1) })
			c.Stream = i%2 == 0
			c.Budget = budget
			s := open(t, root, new(writer), c)
			sinks = append(sinks, s)
			emit(t, s, text)
		}
		if budget.Used() == 0 || budget.Charged() <= budget.Used() {
			t.Error("missing JSON or terminal reservation")
		}
		stop()
		synctest.Wait()
		if aborted.Load() != count || budget.Used() != 0 || budget.Charged() != 0 {
			t.Errorf("cancel did not drain idle sinks: aborts=%d used=%d charged=%d", aborted.Load(), budget.Used(), budget.Charged())
		}
		for _, s := range sinks {
			s.Close()
			s.Close()
		}
		if aborted.Load() != count || budget.Charged() != 0 {
			t.Error("duplicate cleanup")
		}
	})
}

func TestCancelBeforeFirst(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	c := config(func() {})
	w := new(writer)
	s := open(t, ctx, w, c)
	emit(t, s, start, usage(1))
	cancel()
	if !errors.Is(s.Emit(text), context.Canceled) || s.Committed() || w.headers+w.writes+w.flushes != 0 || c.Budget.Charged() != 0 {
		t.Fatal("wrote after early cancellation")
	}
}

func TestCancellationAndEnd(t *testing.T) {
	for range 32 {
		ctx, cancel := context.WithCancel(t.Context())
		var aborted atomic.Int32
		c := config(func() { aborted.Add(1) })
		w := new(writer)
		s := open(t, ctx, w, c)
		emit(t, s, text, finish)
		gate := make(chan struct{})
		var wg sync.WaitGroup
		for range 2 {
			wg.Go(func() { <-gate; cancel() })
		}
		close(gate)
		err := s.Emit(end)
		wg.Wait()
		cancel()
		s.Close()
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		n := bytes.Count(w.body.Bytes(), []byte("data: [DONE]"))
		if n > 1 || (err == nil && n != 1) || w.headers != 1 || aborted.Load() > 1 || c.Budget.Charged() != 0 || s.Emit(end) == nil || s.Emit(fault) == nil {
			t.Fatalf("done=%d err=%v aborts=%d charge=%d", n, err, aborted.Load(), c.Budget.Charged())
		}
	}
}

type timedOutReader struct {
	failure *domain.Failure
	closed  atomic.Int32
}

func (r *timedOutReader) Next(ctx context.Context) (domain.Event, error) {
	<-ctx.Done()
	return domain.Event{}, r.failure
}

func (r *timedOutReader) Close() error {
	r.closed.Add(1)
	return nil
}

// Keep the G02 failure contract in the default suite even when the G06
// loopback probes in testdata/stream are not being run.
func TestReadDeadlinePreservesFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := &timedOutReader{failure: &domain.Failure{Reason: domain.UpstreamInterrupted,
			Evidence: domain.Evidence{Execution: domain.Executed}}}
		a := domain.Attempt{Lease: domain.Lease{Deadline: time.Now().Add(time.Second)}}
		c := config(func() {})
		s := open(t, t.Context(), new(writer), c)
		err := ports.ReadStream(t.Context(), a, src, nil, s.Emit)
		var f *domain.Failure
		if !errors.Is(err, context.DeadlineExceeded) || !errors.As(err, &f) || f != src.failure ||
			src.closed.Load() != 1 || s.Committed() || c.Budget.Charged() != 0 {
			t.Fatalf("read deadline lost evidence or committed: err=%v closes=%d", err, src.closed.Load())
		}
	})
}
