package recovery

import (
	"context"
	"errors"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/recovery"
	"github.com/luzhuzai/l-ai-gateway/internal/store"
)

// Import accepts only previously verified supplier records. Never resolve
// an aggregate, an ambiguous ID or a missing binding by amount or timing.
// A nonempty reason with a nil error identifies a durable manual review.
func (w *Worker) Import(ctx context.Context, b recovery.Bill, dir recovery.Directory) (string, error) {
	if !b.Valid() {
		return "", domain.ErrInvalidEvidence
	}
	review := func(reason string) (string, error) {
		return reason, w.enqueue(ctx, recovery.Review{Reason: reason, Bill: b}, dir)
	}
	if b.Kind == "aggregate" {
		return review("aggregate")
	}
	if b.ProviderRequestID == "" || b.Line == "" {
		return review("missing_reference")
	}
	rows, err := w.candidates(ctx, `WHERE a.provider_ref=$1 AND a.provider_request_id=$2 LIMIT 2`, b.ProviderRef, b.ProviderRequestID)
	if unavailable(ctx, err) {
		// Without the ledger we cannot identify an attempt. A file can
		// request review but can never authorize settlement on replay.
		return review("database_unavailable")
	}
	if err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return review("unmatched")
	}
	if len(rows) > 1 {
		return review("ambiguous")
	}
	// ApplyBill rechecks account, request, line, revision and billing phase
	// under the original ledger locks. The posting trigger owns the delta.
	err = w.ledger.ApplyBill(ctx, rows[0].lease, store.Bill{ProviderRef: b.ProviderRef, ProviderRequestID: b.ProviderRequestID,
		Line: b.Line, Revision: b.Revision, Amount: b.Amount})
	switch {
	case errors.Is(err, domain.ErrInvalidEvidence):
		return review("conflicting_evidence")
	case errors.Is(err, domain.ErrInvalidTransition):
		return review("ineligible_attempt")
	default:
		return "", err
	}
}
