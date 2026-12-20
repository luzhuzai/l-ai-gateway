package ports

import (
	"context"
	"errors"
	"io"
	"sync"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

// ResumeFunc reopens a provider's existing generation strictly after the cursor.
// Bind it to the original provider account and deployment. Only adapters with
// verified read-only continuation may supply this function. Never call Open,
// start a new generation or reconstruct a cursor by counting local chunks.
type ResumeFunc func(context.Context, domain.Attempt, domain.StreamCursor) (Stream, error)

// Bind the callback to this stream, never to the next connection. The reader
// and the cancellation path wait for the same Close to finish.
func closeOnCancel(ctx context.Context, stream Stream) func() error {
	closeOnce := sync.OnceValue(stream.Close)
	stop := context.AfterFunc(ctx, func() { _ = closeOnce() })
	return func() error {
		stop()
		return closeOnce()
	}
}

// ReadStream owns first and any resumed stream. The engine passes a synchronous
// consumer that writes to the sole sink and persists success before emitting
// End. A consumer error (including a partial write) is always final.
func ReadStream(parent context.Context, a domain.Attempt, first Stream, resume ResumeFunc, consume func(domain.Event) error) error {
	ctx, cancel := context.WithDeadline(parent, a.Lease.Deadline)
	defer cancel()
	if first == nil {
		return domain.UpstreamInterrupted
	}
	current := first
	release := closeOnCancel(ctx, current)
	defer func() { _ = release() }()

	var seq domain.Sequence
	var cursor domain.StreamCursor
	var delivered, resumed bool
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		e, err := current.Next(ctx)
		if cancelled := ctx.Err(); cancelled != nil {
			// Cancellation stops delivery and resumption, but cannot erase
			// execution or usage evidence returned by the same read.
			var failure *domain.Failure
			if errors.As(err, &failure) {
				if errors.Is(err, cancelled) {
					return err
				}
				return errors.Join(cancelled, err)
			}
			return cancelled
		}
		if err != nil {
			// Only an upstream transport interruption can request a new read.
			if !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
				return err
			}
			if resume == nil || resumed || !delivered || cursor.Position == 0 ||
				a.Lease.AttemptID == "" || a.Lease.RequestID == "" ||
				a.Candidate.Provider == "" || a.Candidate.Deployment == "" {
				return domain.UpstreamInterrupted
			}
			if err := release(); err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			resumed = true
			current, err = resume(ctx, a, cursor)
			if current != nil {
				release = closeOnCancel(ctx, current)
			}
			if err != nil {
				return err
			}
			if current == nil {
				return domain.UpstreamInterrupted
			}
			continue
		}

		if e.Model != "" && e.Model != a.Candidate.Model {
			return domain.UpstreamInterrupted
		}
		// Legacy adapters can omit metadata but cannot resume. Once resumed,
		// require an unbroken sequence with full provenance on every event.
		if e.Model == "" || e.ProviderRequestID == "" || e.Position == 0 {
			if resumed {
				return domain.UpstreamInterrupted
			}
			resume = nil
		} else if e.Position != cursor.Position+1 && (resumed || resume != nil) {
			return domain.UpstreamInterrupted
		}
		if err := seq.Accept(e); err != nil {
			return err
		}
		if err := consume(e); err != nil {
			return err
		}
		switch e.Kind {
		case domain.End:
			return nil
		case domain.Fault:
			if e.Reason != "" {
				return e.Reason
			}
			return domain.UpstreamFailure
		}
		delivered = delivered || e.CanCommit()
		cursor = domain.StreamCursor{Model: e.Model, ProviderRequestID: e.ProviderRequestID, Position: e.Position}
	}
}
