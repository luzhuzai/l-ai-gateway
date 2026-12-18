package porttest

import (
	"context"
	"sync"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
)

// Ledger models one logical chat request and one attempt per fixture. It
// exercises conditional transitions and scoped reads, not account balances,
// HMAC deduplication, multi-attempt routing or PostgreSQL transactions.
type Ledger struct {
	mu      sync.Mutex
	clock   ports.Clock
	lease   domain.Lease
	ref     domain.TaskRef
	request domain.RequestStatus
	attempt domain.AttemptState
}

func NewLedger(clock ports.Clock) *Ledger { return &Ledger{clock: clock} }

func (l *Ledger) Reserve(ctx context.Context, r domain.Reservation) (domain.Lease, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return domain.Lease{}, err
	}
	q := r.Request
	if !q.Principal.Valid() || q.ID == "" || q.Operation != domain.ChatCompletions ||
		!q.Ref.ValidFor(q.Operation) || q.ConfigVersion == "" || r.AttemptID == "" ||
		r.Number != 1 || r.ReservedNanos < 0 || r.Candidate.Price.Version == "" || r.Candidate.RejectReason != "" {
		return domain.Lease{}, domain.InvalidRequest
	}
	if l.request != "" {
		return domain.Lease{}, domain.ErrInvalidTransition
	}
	if !l.clock.Now().Before(q.Deadline) {
		return domain.Lease{}, domain.DeadlineExceeded
	}
	l.lease = domain.Lease{Principal: q.Principal, RequestID: q.ID, AttemptID: r.AttemptID,
		Number: r.Number, ReservedNanos: r.ReservedNanos, PriceVersion: r.Candidate.Price.Version, Deadline: q.Deadline}
	l.ref = q.Ref
	l.request = domain.Running
	l.attempt = domain.AttemptState{ID: r.AttemptID, Status: domain.Reserved,
		ReservedNanos: r.ReservedNanos, Billing: domain.Billing{Status: domain.Held}}
	return l.lease, nil
}

func (l *Ledger) check(ctx context.Context, lease domain.Lease, to domain.AttemptStatus) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if l.request == "" || l.lease != lease {
		return domain.NotFound
	}
	return l.attempt.Status.Transition(to)
}

func (l *Ledger) BeginSend(ctx context.Context, lease domain.Lease) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.check(ctx, lease, domain.Sending); err != nil {
		return err
	}
	if !l.clock.Now().Before(lease.Deadline) {
		return domain.DeadlineExceeded
	}
	l.attempt.Status = domain.Sending
	return nil
}

func (l *Ledger) MarkStreaming(ctx context.Context, lease domain.Lease) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.check(ctx, lease, domain.Streaming); err != nil {
		return err
	}
	l.attempt.Status = domain.Streaming
	return nil
}

func (l *Ledger) Finish(ctx context.Context, o domain.Outcome) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.check(ctx, o.Lease, o.Status); err != nil {
		return err
	}
	// With exactly one attempt, request and attempt must end together.
	if o.RequestStatus != domain.RequestStatus(o.Status) {
		return domain.ErrInvalidTransition
	}
	if err := l.request.Transition(o.RequestStatus); err != nil {
		return err
	}
	b, err := domain.ClassifyBilling(o.Status, o.Evidence)
	if err != nil {
		return err
	}
	if err := l.attempt.Billing.Status.Transition(b.Status); err != nil {
		return err
	}
	l.request = o.RequestStatus
	l.attempt.Status, l.attempt.Billing = o.Status, b
	if o.Evidence.Usage != nil {
		l.attempt.Usage = new(*o.Evidence.Usage)
	}
	return nil
}

func (l *Ledger) GetRequest(ctx context.Context, p domain.Principal, id domain.RequestID) (domain.RequestState, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return domain.RequestState{}, err
	}
	if l.request == "" || p != l.lease.Principal || id != l.lease.RequestID {
		return domain.RequestState{}, domain.NotFound
	}
	a := l.attempt
	if a.Usage != nil {
		a.Usage = new(*a.Usage)
	}
	if a.Billing.ChargedNanos != nil {
		a.Billing.ChargedNanos = new(*a.Billing.ChargedNanos)
	}
	return domain.RequestState{ID: id, Operation: domain.ChatCompletions,
		Ref: l.ref, Status: l.request, Attempts: []domain.AttemptState{a}}, nil
}
