// Package experiment is an opt-in, single-writer SSE experiment for bench/priority.
package experiment

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/stream"
)

const (
	Window = 5 * time.Millisecond
	Limit  = 4 << 10
)

type Stats struct {
	Flushes, ByTime, BySize, PeakBytes int
}

// Relay consumes normalized events. The producer must stop on cancellation.
// As in stream.Sink, only a verified End may signal success. Closing the
// channel is not a substitute. No timer callback ever owns the HTTP writer.
func Relay(ctx context.Context, w http.ResponseWriter, cfg stream.Config, in <-chan domain.Event, aggregate bool) (Stats, error) {
	if w == nil || in == nil || !cfg.Stream {
		return Stats{}, errors.New("experiment: expected an SSE stream")
	}
	if cfg.Clock == nil {
		cfg.Clock = ports.WallClock{}
	}
	if cfg.WriteTimeout == 0 {
		cfg.WriteTimeout = 5 * time.Second
	}
	b := &batch{ResponseWriter: w, controller: http.NewResponseController(w), ctx: ctx, clock: cfg.Clock, enabled: aggregate}
	sink, err := stream.New(ctx, b, cfg)
	if err != nil {
		return Stats{}, err
	}
	defer sink.Close()
	defer b.discard()
	for {
		select {
		case <-ctx.Done():
			return b.stats, ctx.Err()
		case <-b.tick:
			if err := b.expire(cfg.WriteTimeout); err != nil {
				return b.stats, err
			}
		case e, ok := <-in:
			if err := ctx.Err(); err != nil {
				return b.stats, err
			}
			if !ok {
				return b.stats, io.ErrUnexpectedEOF
			}
			// Ready input cannot keep an expired window open.
			if b.timer != nil && !b.clock.Now().Before(b.due) {
				if err := b.expire(cfg.WriteTimeout); err != nil {
					return b.stats, err
				}
			}
			b.immediate = e.Kind == domain.End || e.Kind == domain.Finish || e.Kind == domain.Fault
			if err := sink.Emit(e); err != nil {
				return b.stats, err
			}
			switch e.Kind {
			case domain.End:
				return b.stats, nil
			case domain.Fault:
				return b.stats, domain.UpstreamInterrupted
			}
		}
	}
}

// Only stream.Sink writes here, one complete encoded event per Write.
// Unwrap preserves its per-frame deadline and cancellation semantics.
type batch struct {
	http.ResponseWriter
	controller         *http.ResponseController
	ctx                context.Context
	clock              ports.Clock
	enabled, immediate bool
	pending            []byte
	timer              ports.Timer
	tick               <-chan time.Time
	due                time.Time
	stats              Stats
}

func (b *batch) Unwrap() http.ResponseWriter { return b.ResponseWriter }

func (b *batch) discard() {
	if b.timer != nil {
		b.timer.Stop()
	}
	b.timer, b.tick, b.pending = nil, nil, nil
}

func (b *batch) write(p []byte) error {
	if err := b.ctx.Err(); err != nil {
		return err
	}
	n, err := b.ResponseWriter.Write(p)
	if err == nil && n != len(p) {
		return io.ErrShortWrite
	}
	return err
}

func (b *batch) Write(p []byte) (int, error) {
	if err := b.ctx.Err(); err != nil {
		return 0, err
	}
	// The sink may itself replace malformed input with a terminal fault.
	if !b.enabled || b.stats.Flushes == 0 || bytes.HasPrefix(p, []byte("event: error\n")) {
		b.discard()
		return len(p), b.write(p)
	}
	full := len(p)+len(b.pending) >= Limit
	if full {
		b.stats.BySize++
	}
	if len(p)+len(b.pending) > Limit {
		// Never split a large event or grow the queue to fit it. Both
		// writes share this frame's deadline and a single following flush.
		if len(b.pending) > 0 {
			if err := b.write(b.pending); err != nil {
				return 0, err
			}
			b.discard()
		}
		return len(p), b.write(p)
	}
	if b.pending == nil {
		if full || b.immediate {
			return len(p), b.write(p)
		}
		b.pending = make([]byte, 0, Limit)
		b.due = b.clock.Now().Add(Window)
		b.timer = b.clock.NewTimer(Window)
		b.tick = b.timer.C()
	}
	b.pending = append(b.pending, p...)
	b.stats.PeakBytes = max(b.stats.PeakBytes, len(b.pending))
	if full || b.immediate {
		defer b.discard()
		return len(p), b.write(b.pending)
	}
	return len(p), nil
}

func (b *batch) FlushError() error {
	if err := b.ctx.Err(); err != nil {
		return err
	}
	if len(b.pending) != 0 {
		return nil
	}
	if err := b.controller.Flush(); err != nil {
		return err
	}
	b.stats.Flushes++
	return nil
}

// A timeout flush is the only write outside Sink.Emit. Bound the whole
// operation and join the cancellation callback before the next event.
func (b *batch) expire(timeout time.Duration) error {
	p := b.pending
	b.discard()
	if err := b.ctx.Err(); err != nil {
		return err
	}
	until := b.clock.Now().Add(timeout)
	if d, ok := b.ctx.Deadline(); ok && d.Before(until) {
		until = d
	}
	if err := b.controller.SetWriteDeadline(until); err != nil {
		return err
	}
	done := make(chan struct{})
	stop := context.AfterFunc(b.ctx, func() {
		defer close(done)
		_ = b.controller.SetWriteDeadline(time.Now().Add(-time.Nanosecond))
	})
	// A buffered Write or Flush can report success after its deadline.
	check := func() error {
		if err := b.ctx.Err(); err != nil {
			return err
		}
		if !b.clock.Now().Before(until) {
			return os.ErrDeadlineExceeded
		}
		return nil
	}
	err := check()
	if err == nil {
		err = b.write(p)
	}
	if err == nil {
		err = check()
	}
	if err == nil {
		err = b.FlushError()
	}
	if !stop() {
		<-done
	}
	if err != nil {
		return err
	}
	if err = check(); err != nil {
		return err
	}
	b.stats.ByTime++
	return b.controller.SetWriteDeadline(time.Time{})
}
