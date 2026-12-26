package anthropic

import (
	"cmp"
	"context"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/httpclient"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/sseparse"
)

// ErrOverloaded distinguishes a supplier's SSE overload event from local
// buffer exhaustion. Both report Unavailable to the caller.
var ErrOverloaded = errors.New("messages: provider overloaded")

type ReceiptStream interface {
	ports.Stream
	Receipt() Receipt
}

type Receipt struct {
	ProviderRequestID, StopReason string
	Evidence                      domain.Evidence
	Complete, UsageFinal          bool
}

// One reader. Close can interrupt I/O without acquiring the evidence lock.
type stream struct {
	ctx         context.Context
	cancel      context.CancelFunc
	body        io.ReadCloser
	reader      *sseparse.Reader
	closeOnce   sync.Once
	buffered    bool
	stopRelease func() bool
	progressBy  time.Time
	model, id   string
	terminal    bool

	mu                                                 sync.Mutex
	pending                                            []domain.Event
	started, active, deltas, textSeen, final, complete bool
	index                                              int
	stop                                               string
	input                                              *int64
	output                                             int64
	usage                                              *domain.Usage
}

func (s *stream) Receipt() Receipt {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := domain.Evidence{Execution: domain.PossiblySent}
	if s.textSeen || s.stop != "" {
		e.Execution = domain.Executed
	}
	if s.usage != nil {
		e.Usage = new(*s.usage)
	}
	return Receipt{ProviderRequestID: s.id, StopReason: s.stop, Evidence: e, Complete: s.complete, UsageFinal: s.complete && s.final}
}

func (s *stream) release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.buffered {
		s.pending = nil
		s.buffered = false
		<-jsonSlots
	}
}

func (s *stream) Close() error {
	s.closeOnce.Do(func() {
		if s.stopRelease != nil {
			s.stopRelease()
		}
		s.cancel()
		if s.body != nil {
			s.body.Close()
		}
		s.release()
	})
	return nil
}

func (s *stream) fail(reason domain.Reason, cause error) error {
	s.terminal = true
	r := s.Receipt()
	s.Close()
	return httpclient.Failed(&domain.Failure{Reason: reason, ProviderRequestID: s.id, Evidence: r.Evidence}, cause)
}

func (s *stream) read(ctx context.Context) error {
	read, stop := context.WithDeadline(ctx, s.progressBy)
	defer stop()
	interrupt := context.AfterFunc(read, func() { s.Close() })
	defer interrupt()
	for {
		f, err := s.reader.Next()
		if err != nil {
			reason := domain.UpstreamInterrupted
			if errors.Is(err, sseparse.ErrTooLarge) {
				reason = domain.PayloadTooLarge
			}
			if errors.Is(err, sseparse.ErrCapacity) {
				reason = domain.Unavailable
			}
			return s.fail(reason, cmp.Or(read.Err(), s.ctx.Err()))
		}
		if read.Err() != nil || s.ctx.Err() != nil {
			f.Release()
			return s.fail(domain.UpstreamInterrupted, cmp.Or(read.Err(), s.ctx.Err()))
		}
		s.mu.Lock()
		reason := s.frame(f)
		ready := len(s.pending) > 0
		s.mu.Unlock()
		f.Release()
		if reason == domain.Unavailable {
			return errors.Join(s.fail(reason, nil), ErrOverloaded)
		}
		if reason != "" {
			return s.fail(reason, nil)
		}
		if ready {
			return nil
		}
	}
}

func (s *stream) Next(ctx context.Context) (domain.Event, error) {
	if s.terminal {
		return domain.Event{}, io.EOF
	}
	if err := ctx.Err(); err != nil {
		return domain.Event{}, s.fail(domain.UpstreamInterrupted, err)
	}
	if err := s.ctx.Err(); err != nil {
		return domain.Event{}, s.fail(domain.UpstreamInterrupted, err)
	}
	if s.reader != nil && len(s.pending) == 0 {
		if err := s.read(ctx); err != nil {
			return domain.Event{}, err
		}
	}
	s.mu.Lock()
	if len(s.pending) == 0 {
		s.mu.Unlock()
		return domain.Event{}, s.fail(domain.UpstreamInterrupted, s.ctx.Err())
	}
	e := s.pending[0]
	s.pending[0] = domain.Event{}
	s.pending = s.pending[1:]
	s.mu.Unlock()
	e.Model, e.ProviderRequestID = s.model, s.id
	if e.CanCommit() {
		s.progressBy = time.Now().Add(20 * time.Second)
	}
	if e.Kind == domain.End {
		s.terminal = true
		s.Close()
	}
	return e, nil
}
