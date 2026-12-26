package observe

import (
	"context"
	"errors"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/engine"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/anthropic"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/openai"
)

// Decorate the request-local engine after installing the task watcher.
// Retain the original send permit and both providers' terminal receipts.
func (q *Request) Engine(e engine.Engine) engine.Engine {
	e.Ledger = &ledger{e.Ledger, q}
	if decide := e.Decide; decide != nil {
		e.Decide = func(ctx context.Context, in domain.Intent) (engine.Plan, error) {
			p, err := decide(ctx, in)
			if p.Policy.Version != "" {
				q.e.Version = p.Policy.Version
			}
			for i := range p.Routes {
				p.Routes[i].Adapter = adapter{p.Routes[i].Adapter, q}
			}
			return p, err
		}
	} else {
		e.Adapter = adapter{e.Adapter, q}
	}
	return e
}

type ledger struct {
	engine.Ledger
	q *Request
}

func (q *Request) transaction(kind string, start time.Time) {
	q.m.elapsed("gw_ledger_seconds", `operation="`+kind+`"`, start)
}

func (q *Request) TaskTransaction(start time.Time) {
	q.transaction("task", start)
	if q.e.Route == "cancel" {
		q.m.elapsed("gw_cancel_seconds", `stage="task_apply"`, start)
	}
}

func (q *Request) Lookup(start time.Time) { q.transaction("lookup", start) }

func (l *ledger) LookupRequest(ctx context.Context, r domain.Request) (domain.RequestID, error) {
	defer l.q.transaction("idempotency", time.Now())
	return l.Ledger.LookupRequest(ctx, r)
}

func (l *ledger) Reserve(ctx context.Context, r domain.Reservation) (domain.Lease, error) {
	start := time.Now()
	k, err := l.Ledger.Reserve(ctx, r)
	q := l.q
	q.transaction("reserve", start)
	if err == nil {
		q.Task(r.Request.Ref)
		q.attempt = q.e
		q.opened, q.finished = false, false
		a := &q.attempt
		a.Name, a.Start = "gateway.attempt", start
		a.Request = identity.UUID(string(k.RequestID))
		a.Attempt = identity.UUID(string(k.AttemptID))
		switch r.Candidate.Deployment {
		case "lab-a", "lab-b":
			a.Deployment = r.Candidate.Deployment
		default:
			a.Deployment = "other"
		}
	}
	return k, err
}

func (l *ledger) Claim(ctx context.Context, k domain.Lease) (engine.FinishFunc, error) {
	defer l.q.transaction("claim", time.Now())
	finish, err := l.Ledger.Claim(ctx, k)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, o domain.Outcome) error { return l.finish(ctx, o, finish) }, nil
}

func (l *ledger) BindProviderRequest(ctx context.Context, k domain.Lease, id string) error {
	defer l.q.transaction("bind", time.Now())
	return l.Ledger.BindProviderRequest(ctx, k, id)
}

func (l *ledger) MarkStreaming(ctx context.Context, k domain.Lease) error {
	defer l.q.transaction("streaming", time.Now())
	return l.Ledger.MarkStreaming(ctx, k)
}

func (l *ledger) Delivery(ctx context.Context, o domain.Outcome) error {
	defer l.q.transaction("delivery", time.Now())
	return l.Ledger.Delivery(ctx, o)
}

func (l *ledger) Finish(ctx context.Context, o domain.Outcome) error {
	return l.finish(ctx, o, l.Ledger.Finish)
}

func (l *ledger) finish(ctx context.Context, o domain.Outcome, fn engine.FinishFunc) error {
	q := l.q
	if q.stopCancel != nil {
		q.stopCancel()
		q.stopCancel = nil
		if t := q.cancelled.Load(); t != nil {
			q.m.elapsed("gw_cancel_seconds", `stage="upstream_return"`, *t)
		}
	}
	start := time.Now()
	err := fn(ctx, o)
	q.transaction("finish", start)
	if errors.Is(err, domain.ErrInvalidEvidence) {
		q.m.add("gw_reconciliation_diff_total", 1)
	}
	// A cancellation can veto a RUNNING release. The engine closes the
	// same attempt with its original permit. Don't double count supplements.
	if q.finished || o.RequestStatus == domain.Running && errors.Is(err, domain.ErrInvalidTransition) {
		return err
	}
	q.finished = true
	a := q.attempt
	a.Provider = digest(o.ProviderRequestID)
	a.Reason = "none"
	if o.Reason != "" {
		a.Reason = reason(o.Reason)
	}
	switch o.Status {
	case domain.AttemptSucceeded:
		a.Result = "success"
	case domain.AttemptCancelled:
		a.Result = "cancelled"
	case domain.AttemptFailed:
		a.Result = "failed"
	default:
		a.Result = "unknown"
	}
	if err != nil {
		a.Result = "unconfirmed"
	}
	q.m.add(`gw_attempts_total{`+q.protocol()+`,deployment="`+a.Deployment+`",result="`+a.Result+`",reason="`+a.Reason+`"}`, 1)
	q.m.record(a)
	return err
}

type adapter struct {
	ports.Adapter
	q *Request
}

func (a adapter) Open(ctx context.Context, at domain.Attempt, in domain.Intent) (ports.Stream, error) {
	q := a.q
	if q.opened {
		q.m.add("gw_duplicate_send_total", 1)
	}
	q.opened = true
	stop := context.AfterFunc(ctx, q.Cancel)
	q.stopCancel = func() {
		// A failed stop does not join the callback. Publish synchronously
		// before finish reads the timestamp, preserving any earlier signal.
		// The parent can also be cancelled before it dispatches AfterFunc.
		if !stop() || ctx.Err() != nil {
			q.Cancel()
		}
	}
	labels := q.protocol() + `,deployment="` + q.attempt.Deployment + `"`
	q.m.add("gw_adapter_open_total{"+labels+"}", 1)
	start := time.Now()
	s, err := a.Adapter.Open(ctx, at, in)
	if err != nil {
		if ctx.Err() != nil {
			q.Cancel()
		}
		return s, err
	}
	measured := &reader{Stream: s, ctx: ctx, q: q,
		first: func() { q.m.elapsed("gw_provider_first_content_seconds", labels, start) }}
	switch v := s.(type) {
	case openai.ReceiptStream:
		return receipt[openai.Receipt]{measured, v.Receipt}, nil
	case anthropic.ReceiptStream:
		return receipt[anthropic.Receipt]{measured, v.Receipt}, nil
	}
	return measured, nil
}

type reader struct {
	ports.Stream
	ctx   context.Context
	q     *Request
	first func()
}

func (s *reader) Close() error {
	// ReadStream may reach Close before our cancellation callback runs.
	// Include upstream teardown in the sample even on a single processor.
	if s.ctx.Err() != nil {
		s.q.Cancel()
	}
	return s.Stream.Close()
}

func (s *reader) Next(ctx context.Context) (domain.Event, error) {
	e, err := s.Stream.Next(ctx)
	if s.first != nil && err == nil && e.Kind == domain.TextDelta && e.Text != "" {
		s.first()
		s.first = nil
	}
	return e, err
}

type receipt[T any] struct {
	*reader
	get func() T
}

func (s receipt[T]) Receipt() T { return s.get() }
