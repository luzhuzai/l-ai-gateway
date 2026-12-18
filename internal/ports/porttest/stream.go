// Package porttest provides bounded, in-process fixtures for port consumers.
// It never initiates network calls or persists input/output content.
package porttest

import (
	"context"
	"io"
	"slices"
	"sync"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
)

// Router returns preplanned candidates from a synthetic snapshot.
type Router struct{}

func (Router) Plan(ctx context.Context, _ domain.Intent, s *domain.Snapshot) ([]domain.Candidate, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s == nil {
		return nil, domain.Unavailable
	}
	plan := slices.DeleteFunc(s.Candidates(), func(c domain.Candidate) bool { return c.RejectReason != "" })
	if len(plan) == 0 {
		return nil, domain.Unavailable
	}
	return plan, nil
}

// Adapter replays a finite script, including a deliberately missing End.
type Adapter struct {
	Events               []domain.Event
	ValidateErr, OpenErr error
}

func (a Adapter) Validate(domain.Intent, domain.Candidate) error { return a.ValidateErr }

func (a Adapter) Open(ctx context.Context, _ domain.Attempt, _ domain.Intent) (ports.Stream, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if a.OpenErr != nil {
		return nil, a.OpenErr
	}
	return &stream{ctx: ctx, events: slices.Clone(a.Events)}, nil
}

type stream struct {
	mu     sync.Mutex
	ctx    context.Context
	events []domain.Event
	closed bool
}

func (s *stream) Next(ctx context.Context) (domain.Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return domain.Event{}, err
	}
	if err := s.ctx.Err(); err != nil {
		return domain.Event{}, err
	}
	if s.closed {
		return domain.Event{}, io.ErrClosedPipe
	}
	if len(s.events) == 0 {
		return domain.Event{}, io.EOF
	}
	e := s.events[0]
	s.events = s.events[1:]
	return e, nil
}

func (s *stream) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.events = nil
	return nil
}

// Sink models the streaming commit boundary. Write is a synchronous test hook.
type Sink struct {
	Write             func(domain.Event) error
	seq               domain.Sequence
	committed, failed bool
}

func (s *Sink) Committed() bool { return s.committed }

func (s *Sink) Emit(e domain.Event) error {
	if s.failed {
		return io.ErrClosedPipe
	}
	if err := s.seq.Accept(e); err != nil {
		s.failed = true
		return err
	}
	if !s.committed {
		if e.Kind == domain.Fault {
			if e.Reason != "" {
				return e.Reason
			}
			return domain.UpstreamFailure
		}
		if !e.CanCommit() {
			return nil
		}
		s.committed = true
	}
	if s.Write != nil {
		if err := s.Write(e); err != nil {
			s.failed = true
			return err
		}
	}
	return nil
}
