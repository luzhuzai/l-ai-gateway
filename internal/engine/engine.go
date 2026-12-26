// Package engine owns serial attempts for each authenticated chat.
package engine

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/pricing"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/anthropic"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/httpclient"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/openai"
)

// Claim performs BeginSend once. Its returned function carries the winning
// sender's authority to attest a proven pre-write failure.
type FinishFunc func(context.Context, domain.Outcome) error

type Ledger interface {
	ports.Ledger
	LookupRequest(context.Context, domain.Request) (domain.RequestID, error)
	Claim(context.Context, domain.Lease) (FinishFunc, error)
	BindProviderRequest(context.Context, domain.Lease, string) error
	Delivery(context.Context, domain.Outcome) error
}

type Engine struct {
	Ledger     Ledger
	Adapter    ports.Adapter
	Clock      ports.Clock
	NewID      ports.NewID
	Authorized func(context.Context) bool
	Router     ports.Router
	Snapshot   *domain.Snapshot
	InputMax   int64
	// Decide pins an M2 policy once. The legacy Router remains single-attempt.
	Decide func(context.Context, domain.Intent) (Plan, error)
}

// The sink follows the shorter task deadline but can cancel just the
// upstream child while still delivering a final error to the caller.
type OpenSink func(context.Context, context.CancelFunc) (ports.Sink, error)

func (e *Engine) Run(parent context.Context, in domain.Intent, openSink OpenSink) error {
	ctx, stop := context.WithDeadline(parent, in.Request.Deadline)
	defer stop()
	in.Request.Deadline, _ = ctx.Deadline()
	id, err := e.Ledger.LookupRequest(ctx, in.Request)
	if err == nil {
		return &domain.Conflict{Reason: domain.RequestExists, RequestID: id}
	}
	if !errors.Is(err, domain.NotFound) {
		return err
	}
	plan, err := e.plan(ctx, in)
	if err != nil {
		return err
	}
	in.Request.ConfigVersion = plan.Policy.Version
	first := plan.Routes[0]
	k, err := e.reserve(ctx, in, first, 1)
	if err != nil {
		return err
	}

	// Both attempts and the sole sink inherit the locked task deadline.
	ctx, cancel := context.WithDeadline(ctx, k.Deadline)
	defer cancel()
	in.Request.Deadline = k.Deadline
	upstream, abort := context.WithCancel(ctx)
	defer abort()
	sink, err := openSink(ctx, abort)
	a := e.attempt(k, first, sink)
	if err == nil {
		err = a.send(upstream, in)
	}
	if err != nil && a.retryable && len(plan.Routes) > 1 {
		return a.fallback(upstream, in, plan, err)
	}
	return a.end(ctx, err)
}

func (e *Engine) attempt(k domain.Lease, r Route, sink ports.Sink) *attempt {
	return &attempt{engine: e, route: r, at: domain.Attempt{Lease: k, Candidate: r.Candidate}, sink: sink, finish: e.Ledger.Finish,
		out: domain.Outcome{Lease: k, Evidence: domain.Evidence{Execution: domain.NotExecuted, Cost: domain.NoCharge}}}
}

type attempt struct {
	route                           Route
	retryable                       bool
	started                         time.Time
	ttft                            time.Duration
	engine                          *Engine
	at                              domain.Attempt
	sink                            ports.Sink
	finish                          FinishFunc
	out                             domain.Outcome
	streaming, complete, usageFinal bool
}

func (a *attempt) check(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !a.engine.Authorized(ctx) {
		return domain.Unauthorized
	}
	return nil
}

func (a *attempt) send(ctx context.Context, in domain.Intent) error {
	if err := a.check(ctx); err != nil {
		return err
	}
	finish, err := a.engine.Ledger.Claim(ctx, a.at.Lease)
	if err != nil {
		// The ordinary Finish can only release a still-RESERVED attempt.
		// An uncertain SENDING commit never grants a send or a release.
		return err
	}
	a.finish = finish
	if err = a.check(ctx); err != nil {
		return err
	}
	var observation error
	if a.route.Acquire != nil {
		observe, err := a.route.Acquire(ctx)
		if err != nil {
			return err
		}
		defer func() { observe(observation, a.ttft) }()
		// Acquire may have waited for routing state. A local veto still
		// owns a slot, but is neither a provider failure nor a success.
		observation = domain.Unavailable
		if err = a.check(ctx); err != nil {
			return err
		}
		if a.sink.Committed() {
			return domain.UpstreamInterrupted
		}
		a.started = a.engine.Clock.Now()
		if a.at.Lease.Deadline.Sub(a.started) < a.route.MinDuration {
			return domain.DeadlineExceeded
		}
	}
	a.out.Evidence = domain.Evidence{Execution: domain.PossiblySent}
	s, err := a.route.Adapter.Open(ctx, a.at, in)
	if err != nil {
		observation = err
		var failure *domain.Failure
		if errors.As(err, &failure) {
			a.out.ProviderRequestID, a.out.Evidence = failure.ProviderRequestID, failure.Evidence
			// Only a transport failure before a stream exists can qualify. Preserve
			// the original reason here, before sanitizing provider errors for HTTP.
			var status *httpclient.StatusError
			a.retryable = (failure.Reason == domain.UpstreamFailure || failure.Reason == domain.Unavailable || failure.Reason == domain.RateLimited) &&
				!errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) &&
				(!errors.As(err, &status) || status.Status == 429 || status.Status == 503)
		}
		return upstreamReason(err)
	}

	// ReadStream owns Close, including cancellation during a blocked Next.
	// Keep End private until the single accounting transaction has committed.
	var consumeErr error
	err = ports.ReadStream(ctx, a.at, s, nil, func(v domain.Event) error {
		consumeErr = a.consume(ctx, in.Required.Stream, v)
		return consumeErr
	})
	// A complete JSON response can precede the very first Next. A late
	// cancellation or downstream error must not erase a final receipt.
	switch source := s.(type) {
	case anthropic.ReceiptStream:
		r := source.Receipt()
		a.out.ProviderRequestID, a.out.Evidence = r.ProviderRequestID, r.Evidence
		a.complete, a.usageFinal = r.Complete, r.UsageFinal
	case openai.ReceiptStream:
		r := source.Receipt()
		a.out.ProviderRequestID, a.out.Evidence = r.ProviderRequestID, r.Evidence
		a.complete, a.usageFinal = r.Complete, r.UsageFinal
	}
	observation = err
	if consumeErr != nil {
		observation = domain.Unavailable
		return consumeErr
	}
	if err != nil {
		return upstreamReason(err)
	}
	if !a.complete {
		observation = domain.UpstreamInterrupted
		return domain.UpstreamInterrupted
	}
	return nil
}

func upstreamReason(err error) domain.Reason {
	switch {
	case errors.Is(err, domain.DeadlineExceeded), errors.Is(err, context.DeadlineExceeded):
		return domain.DeadlineExceeded
	case errors.Is(err, domain.RateLimited):
		return domain.RateLimited
	case errors.Is(err, domain.Unavailable):
		return domain.Unavailable
	case errors.Is(err, domain.UpstreamInterrupted):
		return domain.UpstreamInterrupted
	default:
		return domain.UpstreamFailure
	}
}

func (a *attempt) consume(ctx context.Context, stream bool, v domain.Event) error {
	if v.ProviderRequestID != "" && a.out.ProviderRequestID == "" {
		a.out.ProviderRequestID = v.ProviderRequestID
		if err := a.engine.Ledger.BindProviderRequest(ctx, a.at.Lease, v.ProviderRequestID); err != nil {
			return domain.Unavailable
		}
	}
	switch v.Kind {
	case domain.End:
		a.complete = true
		return nil
	case domain.Fault:
		return domain.UpstreamInterrupted
	case domain.UsageEvent:
		a.out.Evidence.Usage = &v.Usage
	}
	if v.CanCommit() {
		if v.Kind == domain.TextDelta && a.ttft == 0 && !a.started.IsZero() {
			a.ttft = a.engine.Clock.Now().Sub(a.started)
		}
		a.out.Evidence.Execution = domain.Executed
		if stream && !a.streaming {
			if err := a.engine.Ledger.MarkStreaming(ctx, a.at.Lease); err != nil {
				return err
			}
			a.streaming = true
		}
	}
	if err := a.sink.Emit(v); err != nil {
		a.out.DeliveryFailed = true
		return domain.Unavailable
	}
	return nil
}

func (a *attempt) outcome(ctx context.Context, err error) domain.Outcome {
	o := a.out
	if a.sink != nil {
		o.Committed = a.sink.Committed()
	}
	o.CancelRequested = ctx.Err() != nil || o.DeliveryFailed || errors.Is(err, domain.DeadlineExceeded)
	if err != nil {
		if !errors.As(err, &o.Reason) {
			o.Reason = domain.Unavailable
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			o.Reason = domain.DeadlineExceeded
		}
	}
	switch {
	case a.complete:
		o.Status = domain.AttemptSucceeded
		o.DeliveryFailed = err != nil
		if a.usageFinal && o.Evidence.Usage != nil {
			cost, priceErr := pricing.Cost(a.at.Candidate.Price, *o.Evidence.Usage)
			if priceErr == nil {
				o.Evidence.Cost, o.Evidence.Amount = domain.VerifiedUsage, &cost
			} else {
				slog.Error("usage cannot be priced", "attempt_id", o.Lease.AttemptID)
			}
		}
	case o.CancelRequested:
		o.Status = domain.AttemptCancelled
	case o.Evidence.Execution == domain.NotExecuted:
		o.Status = domain.AttemptFailed
	default:
		o.Status = domain.AttemptUnknown
	}
	o.RequestStatus = domain.RequestStatus(o.Status)
	return o
}

func cleanup(fn FinishFunc, o domain.Outcome) error {
	ctx, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()
	return fn(ctx, o)
}

func (a *attempt) end(ctx context.Context, err error) error {
	o := a.outcome(ctx, err)
	if cleanup(a.finish, o) != nil {
		slog.Error("attempt finish unconfirmed", "request_id", o.Lease.RequestID, "attempt_id", o.Lease.AttemptID)
		err = domain.Unavailable
	}
	if err != nil {
		if o.Committed && !a.out.DeliveryFailed && ctx.Err() == nil {
			_ = a.sink.Emit(domain.Event{Kind: domain.Fault, Reason: domain.UpstreamInterrupted})
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return domain.DeadlineExceeded
		}
		return err
	}

	// Delivery is a supplement only. Never call Finish again after End.
	err = ctx.Err()
	if err == nil {
		err = a.sink.Emit(domain.Event{Kind: domain.End})
	}
	if err != nil || o.Committed != a.sink.Committed() {
		d := domain.Outcome{Lease: o.Lease, Committed: a.sink.Committed(), DeliveryFailed: err != nil, CancelRequested: ctx.Err() != nil}
		if err != nil {
			d.Reason = domain.Unavailable
		}
		if cleanup(a.engine.Ledger.Delivery, d) != nil {
			slog.Error("delivery record unconfirmed", "attempt_id", o.Lease.AttemptID)
		}
	}
	return err
}
