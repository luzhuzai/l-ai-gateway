package store

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
)

// NoChargeProof identifies an independently verified, attempt-specific
// record. ID is the internal record UUID, never a supplier payload.
type NoChargeProof struct {
	ID                domain.EventID
	Lease             domain.Lease
	ProviderRef       string
	ProviderRequestID string
	Evidence          domain.Evidence
}

// NoChargeResolver is provisioned separately from the request ledger. Its
// caller can select a record but cannot supply or replace the evidence.
type NoChargeResolver struct {
	ledger *Ledger
	lookup func(context.Context, domain.EventID) (NoChargeProof, error)
}

// NewNoChargeResolver requires a trusted source that authenticates each
// record and its attempt binding. Never use a reservation snapshot, lack
// of a matching invoice, or elapsed time as proof of non-execution.
func NewNoChargeResolver(pool *pgxpool.Pool, newID ports.NewID,
	lookup func(context.Context, domain.EventID) (NoChargeProof, error)) *NoChargeResolver {
	return &NoChargeResolver{ledger: New(pool, newID), lookup: lookup}
}

// ResolveNoCharge can resolve only a terminal PENDING hold. A zero-priced
// execution is a settlement and goes through Finish or ApplyBill instead.
func (r *NoChargeResolver) ResolveNoCharge(ctx context.Context, k domain.Lease, id domain.EventID) error {
	if r == nil || r.lookup == nil || !validID(id) {
		return domain.ErrInvalidEvidence
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// A proof lookup can involve I/O. Never hold a connection or row lock
	// while waiting for it. Recheck attribution under the normal lock order.
	proof, err := r.lookup(ctx, id)
	if err != nil {
		return err
	}
	if proof.ID != id || !sameLease(proof.Lease, k) ||
		proof.Evidence.Execution != domain.NotExecuted || proof.Evidence.Cost != domain.NoCharge {
		return domain.ErrInvalidEvidence
	}
	return r.ledger.transaction(ctx, func(tx pgx.Tx) error {
		a, err := lockLease(ctx, tx, k)
		if err != nil {
			return err
		}
		if a.provider != proof.ProviderRef || a.providerID != proof.ProviderRequestID {
			return domain.ErrInvalidEvidence
		}
		if a.billing != domain.Pending && !(a.billing == domain.Released && a.meta.NoChargeProofID == id) {
			return domain.ErrInvalidTransition
		}
		o := domain.Outcome{Lease: k, Status: a.status, RequestStatus: a.request,
			ProviderRequestID: proof.ProviderRequestID, Evidence: proof.Evidence}
		b, err := classify(o, a)
		if err != nil {
			return err
		}
		if b.Status != domain.Released || a.request != domain.RequestStatus(a.status) {
			return domain.ErrInvalidEvidence
		}
		if a.billing == domain.Released {
			return nil
		}
		a.meta.NoChargeProofID = id
		return r.ledger.postFinish(ctx, tx, a, o, b)
	})
}
