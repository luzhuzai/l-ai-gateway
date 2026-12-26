package task

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

type feed struct {
	first atomic.Bool
	calls atomic.Int32
	hint  chan struct{}
}

func (f *feed) Listen(ctx context.Context, wake func()) error {
	if !f.first.Swap(true) {
		return errors.New("lost connection")
	}
	wake()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-f.hint:
			wake()
		}
	}
}

func (f *feed) Closed(ctx context.Context, ids []domain.TaskID) ([]domain.TaskID, error) {
	f.calls.Add(1)
	if len(ids) > 128 {
		return nil, errors.New("unbounded batch")
	}
	var closed []domain.TaskID
	for _, id := range ids {
		if id != "keep" {
			closed = append(closed, id)
		}
	}
	return closed, nil
}

func (f *feed) Sweep(ctx context.Context) error { return nil }

func TestRecheckAndIsolation(t *testing.T) {
	f := &feed{hint: make(chan struct{}, 1)}
	w := NewWatcher(f)
	var stopped atomic.Int32
	var leaked atomic.Bool
	for i := range 257 {
		release := w.Track(domain.TaskID(fmt.Sprint(i)), "a", func() { stopped.Add(1) })
		defer release()
	}
	defer w.Track("0", "b", func() { stopped.Add(1) })()
	defer w.Track("keep", "a", func() { leaked.Store(true) })()
	release := w.Track("0", "gone", func() { leaked.Store(true) })
	release()
	release()
	w.recheck(t.Context())
	w.recheck(t.Context())
	if stopped.Load() != 258 || leaked.Load() || f.calls.Load() != 4 {
		t.Fatalf("stops=%d leak=%v calls=%d", stopped.Load(), leaked.Load(), f.calls.Load())
	}
}

func TestReconnect(t *testing.T) {
	f := &feed{hint: make(chan struct{}, 1)}
	w := NewWatcher(f)
	done := make(chan struct{})
	defer w.Track("closed", "a", func() { close(done) })()
	// An immediate reconnect must recheck all local tasks, well before
	// the deliberately distant periodic poll.
	stop := w.start(time.Hour, time.Millisecond)
	defer stop()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("missing reconnect recheck")
	}
	f.hint <- struct{}{}
}
