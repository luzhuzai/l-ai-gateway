// Package ports defines the shared contracts for gateway implementations.
// Callers bound all I/O with context deadlines. Only the engine may initiate
// another attempt. Adapters, transports and ledger recovery must never retry it.
package ports

import (
	"context"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

type Router interface {
	Plan(context.Context, domain.Intent, *domain.Snapshot) ([]domain.Candidate, error)
}

// Each mutation is a separate short transaction. Only a confirmed, successful
// BeginSend grants its caller a single send. An ambiguous result grants none.
type Ledger interface {
	Reserve(context.Context, domain.Reservation) (domain.Lease, error)
	BeginSend(context.Context, domain.Lease) error
	MarkStreaming(context.Context, domain.Lease) error
	Finish(context.Context, domain.Outcome) error
	GetRequest(context.Context, domain.Principal, domain.RequestID) (domain.RequestState, error)
}

type Adapter interface {
	// Validate is local and free of side effects.
	Validate(domain.Intent, domain.Candidate) error
	// Open owns cleanup on failure. On success the engine owns the stream.
	Open(context.Context, domain.Attempt, domain.Intent) (Stream, error)
}

// Stream has one reader. Close is idempotent, safe concurrently with Next and
// unblocks reads. EOF without a validated End is an interruption.
type Stream interface {
	Next(context.Context) (domain.Event, error)
	Close() error
}

// Sink is bound to the request context and write deadline at construction.
// One writer calls Emit synchronously. Implementations must mark committed
// before the first write or flush, even if it fails. Never retain borrowed data.
type Sink interface {
	Emit(domain.Event) error
	Committed() bool
}

// NewID returns a UUID string. The caller assigns the specific domain ID type.
type NewID func() (string, error)

type Clock interface {
	Now() time.Time
	NewTimer(time.Duration) Timer
}

// Timer is single use. The owner stops it on early return.
type Timer interface {
	C() <-chan time.Time
	Stop() bool
}

// Entrance is constructed with the shared handler in app, before serving.
// Shutdown stops admission and drains. The owner waits for Serve to return.
type Entrance interface {
	Serve(context.Context) error
	Shutdown(context.Context) error
}
