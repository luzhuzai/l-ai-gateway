package openai

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/httpclient"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/sseparse"
)

// One reader owns SSE decoding. Close may interrupt a blocked Next.
// Buffered JSON is published once and can be dropped by cancellation.
type stream struct {
	ctx       context.Context
	cancel    context.CancelFunc
	body      io.ReadCloser
	closeOnce sync.Once

	reader                *sseparse.Reader
	model, id, generation string
	seq                   domain.Sequence
	pending               []domain.Event // at most one decoded frame plus Start/End
	offset                int
	terminal              bool
	progressBy            time.Time

	stopRelease func() bool // non-nil only on successful JSON Open

	mu                                      sync.Mutex // observations and published JSON queue, never held across I/O
	usage                                   *domain.Usage
	failure                                 domain.Reason
	textSeen, finished, finalSeen, complete bool
}

func (s *stream) Close() error {
	s.closeOnce.Do(func() {
		if s.stopRelease != nil {
			s.stopRelease()
		}
		s.cancel()
		if s.stopRelease != nil {
			s.releaseJSON()
		}
		if s.body != nil {
			s.body.Close()
		}
	})
	return nil
}

func (s *stream) releaseJSON() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending != nil {
		s.pending = nil
		<-jsonReads
	}
}

func (s *stream) fail(reason domain.Reason, ctxErr error) error {
	s.terminal = true
	if s.stopRelease == nil {
		s.pending = nil
	}
	r := s.Receipt()
	f := &domain.Failure{Reason: reason, ProviderRequestID: s.id, Evidence: r.Evidence}
	err := httpclient.Failed(f, ctxErr)
	if !r.Complete {
		s.mu.Lock()
		s.failure = f.Reason
		s.mu.Unlock()
	}
	s.Close()
	return err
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
		// A shorter Next context must interrupt even a blocked socket read.
		// Role, ping and usage-only frames cannot extend progress deadlines.
		readCtx, stop := context.WithDeadline(ctx, s.progressBy)
		defer stop()
		interrupt := context.AfterFunc(readCtx, func() { _ = s.Close() })
		reason := s.readEvents(readCtx)
		interrupt()
		if err := readCtx.Err(); err != nil {
			return domain.Event{}, s.fail(domain.UpstreamInterrupted, err)
		}
		if reason != "" || s.ctx.Err() != nil {
			if reason == "" {
				reason = domain.UpstreamInterrupted
			}
			return domain.Event{}, s.fail(reason, s.ctx.Err())
		}
	}
	e, ok := s.pop()
	if !ok {
		return domain.Event{}, s.fail(domain.UpstreamInterrupted, s.ctx.Err())
	}
	if e.CanCommit() {
		s.progressBy = time.Now().Add(20 * time.Second)
	}
	if e.Kind == domain.End {
		s.terminal = true
		s.Close()
	}
	return e, nil
}

func (s *stream) pop() (domain.Event, bool) {
	if s.stopRelease != nil {
		s.mu.Lock()
		defer s.mu.Unlock()
	}
	if len(s.pending) == 0 {
		return domain.Event{}, false
	}
	e := s.pending[s.offset]
	s.pending[s.offset] = domain.Event{}
	s.offset++
	if s.offset == len(s.pending) {
		s.pending = s.pending[:0]
		s.offset = 0
	}
	return e, true
}

func (s *stream) readEvents(ctx context.Context) domain.Reason {
	for len(s.pending) == 0 {
		frame, err := s.reader.Next()
		if err != nil {
			switch {
			case errors.Is(err, sseparse.ErrTooLarge):
				return domain.PayloadTooLarge
			case errors.Is(err, sseparse.ErrCapacity):
				return domain.Unavailable
			default:
				return domain.UpstreamInterrupted
			}
		}
		reason := s.decodeFrame(ctx, frame)
		frame.Release()
		if reason != "" {
			return reason
		}
	}
	return ""
}

func (s *stream) decodeFrame(ctx context.Context, frame sseparse.Event) domain.Reason {
	switch frame.Name {
	case "ping":
		return ""
	case "error":
		return domain.UpstreamFailure
	case "", "message":
	default:
		return domain.UnsupportedCapability
	}
	if bytes.Equal(frame.Data, []byte("[DONE]")) {
		s.pending = append(s.pending, domain.Event{Kind: domain.End})
		return s.acceptFrame(ctx)
	}
	if len(frame.Data) == 0 {
		return ""
	}
	if reason := s.decode(frame.Data, true); reason != "" {
		return reason
	}
	return s.acceptFrame(ctx)
}
