// Package stream delivers normalized Chat events to one HTTP response.
package stream

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
)

const MaxFrameBytes = 256 << 10

var ErrConcurrent = errors.New("stream: concurrent emit")

type Config struct {
	RequestID        domain.RequestID
	Model            string // authorized logical alias, never the physical event model
	Stream           bool
	Budget           *Budget            // shared across all requests
	Cancel           context.CancelFunc // cancel this attempt, never the connection or parent request
	WriteTimeout     time.Duration      // zero selects 5 seconds
	MaxResponseBytes int                // encoded non-streaming response, zero selects 1 MiB
	Clock            ports.Clock
}

// Sink has one synchronous producer. No goroutine queues or writes events.
type Sink struct {
	mu         sync.Mutex
	committed  atomic.Bool
	closed     bool
	ctx        context.Context
	cancel     context.CancelFunc
	clock      ports.Clock
	timeout    time.Duration
	writer     http.ResponseWriter
	controller *http.ResponseController

	// Only deadline control may overlap blocked I/O. The response writer
	// remains owned by Emit. Close joins the request cancellation callback.
	ioMu    sync.Mutex
	writing bool
	unwatch func() bool
	drained chan struct{}

	id, model    string
	created      string
	stream       bool
	seq          domain.Sequence
	usage        domain.Usage
	hasUsage     bool
	jsonFinished bool
	buf          buffer
}

var _ ports.Sink = (*Sink)(nil)

// New binds the sink to the downstream request. Defer Close immediately,
// including when the upstream reader returns without a terminal event. Like
// net/http, the underlying writer must allow a per-request deadline to be
// advanced during blocked I/O. Wrappers should delegate it via Unwrap.
func New(ctx context.Context, w http.ResponseWriter, c Config) (*Sink, error) {
	id := identity.UUID(string(c.RequestID))
	if ctx == nil || w == nil || c.Budget == nil || c.Budget.limit <= 0 || c.Cancel == nil ||
		id == "" || c.Model == "" || len(c.Model) > MaxFrameBytes || !utf8.ValidString(c.Model) ||
		c.WriteTimeout < 0 || c.MaxResponseBytes < 0 {
		return nil, errors.New("stream: invalid configuration")
	}
	if c.Clock == nil {
		c.Clock = ports.WallClock{}
	}
	if c.WriteTimeout == 0 {
		c.WriteTimeout = 5 * time.Second
	}
	limit := c.MaxResponseBytes
	if c.Stream {
		limit = MaxFrameBytes
	} else if limit == 0 {
		limit = 1 << 20
	}
	return &Sink{ctx: ctx, writer: w, controller: http.NewResponseController(w),
		cancel: c.Cancel, clock: c.Clock, timeout: c.WriteTimeout,
		id: id, model: c.Model, created: strconv.FormatInt(c.Clock.Now().Unix(), 10), stream: c.Stream,
		buf: buffer{budget: c.Budget, limit: limit}}, nil
}

func (s *Sink) Committed() bool { return s.committed.Load() }

// Close abandons unfinished input without manufacturing a successful End.
func (s *Sink) Close() error {
	s.mu.Lock()
	s.stop(true)
	done := s.drained
	s.unlock()
	if done != nil {
		<-done
	}
	return nil
}

// Register once, on first use, under mu. Never hold ioMu while waiting
// for the writer to release mu.
func (s *Sink) watchCancel() {
	s.drained = make(chan struct{})
	s.unwatch = context.AfterFunc(s.ctx, func() {
		defer close(s.drained)
		s.ioMu.Lock()
		if s.writing {
			// Expire only this response. If the transport rejects a deadline
			// change, the original bounded write deadline remains in force.
			_ = s.controller.SetWriteDeadline(time.Now().Add(-time.Nanosecond))
		}
		s.ioMu.Unlock()

		s.mu.Lock()
		s.stop(true)
		s.unlock()
	})
}

// A sealed Sink may still be writing its single error event. Release
// all resources at the end of that operation, never before it.
func (s *Sink) unlock() {
	if s.closed {
		s.buf.release()
		if s.unwatch != nil {
			if s.unwatch() {
				close(s.drained)
			}
			s.unwatch = nil
		}
	}
	s.mu.Unlock()
}

func (s *Sink) stop(abort bool) {
	if s.closed {
		return
	}
	s.closed = true
	if abort {
		s.cancel()
	}
}

// Emit is called by the engine's single consumer. Only pass End after
// persistence. An EOF from ReadStream must be reported as Fault, never End.
func (s *Sink) Emit(e domain.Event) error {
	if !s.mu.TryLock() {
		if err := s.ctx.Err(); err != nil {
			return err
		}
		return ErrConcurrent
	}
	defer s.unlock()
	if err := s.ctx.Err(); err != nil {
		s.stop(true)
		return err
	}
	if s.closed {
		return io.ErrClosedPipe
	}
	if err := s.seq.Accept(e); err != nil {
		return s.interrupt(err)
	}
	switch e.Kind {
	case domain.Start:
		return nil
	case domain.Fault:
		reason := e.Reason
		switch reason {
		case domain.UpstreamInterrupted, domain.UnsupportedCapability, domain.DeadlineExceeded:
		default:
			reason = domain.UpstreamFailure
		}
		if s.Committed() {
			return s.interrupt(nil)
		}
		return s.interrupt(reason)
	case domain.TextDelta:
		if e.Text == "" {
			return nil
		}
		if len(e.Text) > s.buf.limit-len(s.buf.data) {
			return s.interrupt(ErrTooLarge)
		}
		if !utf8.ValidString(e.Text) {
			return s.interrupt(domain.UpstreamInterrupted)
		}
	case domain.UsageEvent:
		u := e.Usage
		if u.PromptTokens < 0 || u.CompletionTokens < 0 || u.TotalTokens < u.PromptTokens || u.TotalTokens-u.PromptTokens != u.CompletionTokens {
			return s.interrupt(domain.UpstreamInterrupted)
		}
		if !s.stream || !s.Committed() {
			s.usage, s.hasUsage = u, true
			if !s.jsonFinished {
				return nil
			}
		}
	}

	if s.drained == nil && s.ctx.Done() != nil {
		s.watchCancel()
	}
	var err error
	if s.stream {
		err = s.frame(e)
		if err == nil && s.hasUsage {
			s.hasUsage = false
			err = s.frame(domain.Event{Kind: domain.UsageEvent, Usage: s.usage})
		}
	} else {
		err = s.aggregate(e)
	}
	if err != nil {
		return s.interrupt(err)
	}
	if e.Kind == domain.End {
		s.stop(false)
	}
	return nil
}

// Write failures already sealed the sink. Only a still-writable committed
// response may carry one sanitized interruption event.
func (s *Sink) interrupt(cause error) error {
	if s.closed {
		return cause
	}
	s.stop(true)
	if s.Committed() && s.ctx.Err() == nil {
		if err := s.frame(domain.Event{Kind: domain.Fault}); err != nil {
			return errors.Join(cause, err)
		}
	}
	return cause
}
