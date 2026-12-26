package task

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

// Source never derives cancellation authority from a notification. Listen
// calls wake after each successful subscription and on every hint.
type Source interface {
	Listen(context.Context, func()) error
	Closed(context.Context, []domain.TaskID) ([]domain.TaskID, error)
	Sweep(context.Context) error
}

type Watcher struct {
	source Source
	mu     sync.Mutex
	live   map[domain.TaskID]map[domain.AttemptID]context.CancelFunc
}

func NewWatcher(src Source) *Watcher {
	return &Watcher{source: src, live: make(map[domain.TaskID]map[domain.AttemptID]context.CancelFunc)}
}

// Track is called once per reserved attempt before its locked send check.
// Admission bounds the number of registrations.
func (w *Watcher) Track(id domain.TaskID, attempt domain.AttemptID, cancel context.CancelFunc) func() {
	w.mu.Lock()
	if w.live[id] == nil {
		w.live[id] = make(map[domain.AttemptID]context.CancelFunc)
	}
	w.live[id][attempt] = cancel
	w.mu.Unlock()
	return func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		delete(w.live[id], attempt)
		if len(w.live[id]) == 0 {
			delete(w.live, id)
		}
	}
}

// Stop is only called for confirmed, irreversible closure or expiry.
func (w *Watcher) Stop(id domain.TaskID) {
	w.mu.Lock()
	attempts := w.live[id]
	delete(w.live, id)
	w.mu.Unlock()
	for _, cancel := range attempts {
		cancel()
	}
}

func (w *Watcher) recheck(ctx context.Context) {
	w.mu.Lock()
	ids := make([]domain.TaskID, 0, len(w.live))
	for id := range w.live {
		ids = append(ids, id)
	}
	w.mu.Unlock()
	for batch := range slices.Chunk(ids, 128) {
		if ctx.Err() != nil {
			return
		}
		closed, err := w.source.Closed(ctx, batch)
		if err != nil {
			if ctx.Err() == nil {
				slog.Warn("task state recheck failed")
			}
			continue
		}
		for _, id := range closed {
			w.Stop(id)
		}
	}
}

// Start returns a join function. Polling does not wait for LISTEN to connect.
func (w *Watcher) Start() func() { return w.start(time.Second, time.Second) }

func (w *Watcher) start(interval, retry time.Duration) func() {
	ctx, cancel := context.WithCancel(context.Background())
	wake := make(chan struct{}, 1)
	signal := func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		for ctx.Err() == nil {
			if err := w.source.Listen(ctx, signal); err != nil && ctx.Err() == nil {
				slog.Warn("task listener disconnected")
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(retry):
			}
		}
	})
	wg.Go(func() {
		tick := time.NewTicker(interval)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-wake:
				w.recheck(ctx)
			case <-tick.C:
				w.recheck(ctx)
				if err := w.source.Sweep(ctx); err != nil && ctx.Err() == nil {
					slog.Warn("task state sweep failed")
				}
			}
		}
	})
	return func() { cancel(); wg.Wait() }
}
