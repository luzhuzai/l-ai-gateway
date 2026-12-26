package engine

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/pricing"
)

// Observe releases the dispatch slot and reports upstream health, never
// billing evidence. Acquire rechecks live eligibility immediately before Open.
type Observe func(error, time.Duration)

type Route struct {
	Candidate   domain.Candidate
	Adapter     ports.Adapter
	InputMax    int64
	UpperBound  domain.Nanos
	MinDuration time.Duration
	Acquire     func(context.Context) (Observe, error)
}

type Plan struct {
	Policy domain.Policy
	Routes []Route
}

func (e *Engine) plan(ctx context.Context, in domain.Intent) (Plan, error) {
	if e.Decide != nil {
		p, err := e.Decide(ctx, in)
		if err != nil {
			return Plan{}, err
		}
		if p.Policy.Version == "" || p.Policy.Alias != in.Model || p.Policy.MaxAttempts < 1 || len(p.Routes) == 0 {
			return Plan{}, domain.Unavailable
		}
		p.Routes = p.Routes[:min(len(p.Routes), int(p.Policy.MaxAttempts), 2)]
		for _, r := range p.Routes {
			if r.Acquire == nil || r.Adapter == nil || r.MinDuration <= 0 {
				return Plan{}, domain.Unavailable
			}
		}
		return p, nil
	}
	candidates, err := e.Router.Plan(ctx, in, e.Snapshot)
	if err != nil {
		return Plan{}, err
	}
	if len(candidates) != 1 {
		return Plan{}, domain.Unavailable
	}
	return Plan{Policy: e.Snapshot.Policy(), Routes: []Route{{Candidate: candidates[0], Adapter: e.Adapter, InputMax: e.InputMax}}}, nil
}

func (e *Engine) reserve(ctx context.Context, in domain.Intent, r Route, n int32) (domain.Lease, error) {
	if err := ctx.Err(); err != nil {
		return domain.Lease{}, err
	}
	if err := r.Adapter.Validate(in, r.Candidate); err != nil {
		return domain.Lease{}, err
	}
	now := e.Clock.Now()
	if in.Request.Deadline.Sub(now) < r.MinDuration {
		return domain.Lease{}, domain.DeadlineExceeded
	}
	hold, err := pricing.UpperBound(r.Candidate, r.InputMax, in.MaxCompletionTokens, now)
	if err != nil {
		return domain.Lease{}, err
	}
	// A plan must bind both the input bound and its price. Recompute at
	// admission to catch stale prices and accidental deployment mixups.
	if r.Acquire != nil && hold != r.UpperBound {
		return domain.Lease{}, domain.Unavailable
	}
	id, err := e.NewID()
	if err != nil {
		return domain.Lease{}, domain.Unavailable
	}
	return e.Ledger.Reserve(ctx, domain.Reservation{Request: in.Request, AttemptID: domain.AttemptID(id), Number: n, Candidate: r.Candidate, ReservedNanos: hold})
}

// Only an adapter Open failure can enter here. No stream, including a
// metadata-only stream, is ever spliced into the next supplier's output.
func (a *attempt) fallback(ctx context.Context, in domain.Intent, p Plan, cause error) error {
	next := p.Routes[1]
	o := a.outcome(ctx, cause)
	old, c := a.at.Candidate, next.Candidate
	billing, err := domain.ClassifyBilling(o.Status, o.Evidence)
	allowed := old.Deployment != c.Deployment && (p.Policy.CrossProvider || old.Provider == c.Provider)
	if err != nil || billing.Status != domain.Released || o.Status != domain.AttemptFailed || o.Committed || o.CancelRequested || o.DeliveryFailed ||
		!allowed || a.check(ctx) != nil || o.Lease.Deadline.Sub(a.engine.Clock.Now()) < next.MinDuration {
		return a.end(ctx, cause)
	}
	compatible := next.Adapter.Validate(in, c) == nil
	if !compatible {
		return a.end(ctx, cause)
	}

	// The winning send permit must confirm the release. Never reserve again
	// on an ambiguous commit. A timed-out orphan is closed by gap recovery.
	o.RequestStatus = domain.Running
	releaseErr := cleanup(a.finish, o)
	if errors.Is(releaseErr, domain.ErrInvalidTransition) {
		// G05 vetoes RUNNING under the task lock if cancellation or expiry
		// won the race. End the same attempt with the original permit and
		// no-send evidence. This path cannot reserve or dispatch a successor.
		return a.end(ctx, cause)
	}
	if releaseErr != nil {
		slog.Error("fallback release unconfirmed", "attempt_id", o.Lease.AttemptID)
		return domain.Unavailable
	}
	var k domain.Lease
	if err = a.check(ctx); err == nil {
		k, err = a.engine.reserve(ctx, in, next, 2)
	}
	if err != nil {
		return a.closeGap(ctx, o, err)
	}

	b := a.engine.attempt(k, next, a.sink)
	if !k.Deadline.Equal(o.Lease.Deadline) || k.Number != 2 || k.RequestID != o.Lease.RequestID || k.Principal != o.Lease.Principal || k.AttemptID == o.Lease.AttemptID {
		return b.end(ctx, domain.Unavailable)
	}
	// Recheck after the budget transaction, which may have waited on locks.
	// A stale or short hold cannot authorize a Claim, even with a valid plan.
	deadline, _ := ctx.Deadline()
	gate := domain.Fallback{Previous: o, Cancelled: ctx.Err() != nil, Released: releaseErr == nil && billing.Status == domain.Released,
		PolicyAllows: allowed, Compatible: compatible, BudgetAvailable: k.ReservedNanos == next.UpperBound && k.PriceVersion == c.Price.Version,
		AttemptsLeft: min(p.Policy.MaxAttempts, 2) - o.Lease.Number, Now: a.engine.Clock.Now(), Deadline: deadline, MinDuration: next.MinDuration}
	if !domain.CanFallback(gate) {
		return b.end(ctx, domain.Unavailable)
	}
	err = b.send(ctx, in)
	return b.end(ctx, err)
}

// Idempotent supplement. The request lock and successor check prevent
// closing a newer attempt even if its Reserve commit reply was lost.
func (a *attempt) closeGap(ctx context.Context, o domain.Outcome, err error) error {
	o.RequestStatus = domain.RequestFailed
	if ctx.Err() != nil || errors.Is(err, domain.TaskClosed) || errors.Is(err, domain.DeadlineExceeded) {
		o.RequestStatus = domain.RequestCancelled
		o.CancelRequested = true
	}
	if cleanup(a.finish, o) != nil {
		slog.Error("fallback closure unconfirmed", "attempt_id", o.Lease.AttemptID)
		return domain.Unavailable
	}
	return err
}
