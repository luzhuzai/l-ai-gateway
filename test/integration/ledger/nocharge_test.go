//go:build ledger_integration

package ledger_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/store"
)

func proofFor(o domain.Outcome, r domain.Reservation) store.NoChargeProof {
	return store.NoChargeProof{ID: domain.EventID(id(70)), Lease: o.Lease, ProviderRef: r.Candidate.Provider,
		ProviderRequestID: o.ProviderRequestID, Evidence: domain.Evidence{Execution: domain.NotExecuted, Cost: domain.NoCharge}}
}

// A separately provisioned verifier supplies the authoritative record. The
// holder of an observed Lease cannot submit an Outcome as that record.
func resolverFor(pool *pgxpool.Pool, proof store.NoChargeProof) *store.NoChargeResolver {
	var n atomic.Int32
	return store.NewNoChargeResolver(pool, func() (string, error) { return id(5000 + int(n.Add(1))), nil },
		func(ctx context.Context, ref domain.EventID) (store.NoChargeProof, error) {
			if _, ok := ctx.Deadline(); !ok {
				return store.NoChargeProof{}, errors.New("lookup must be bounded")
			}
			return proof, ctx.Err()
		})
}

func TestRG02LateProof(t *testing.T) {
	for _, status := range []domain.AttemptStatus{domain.AttemptCancelled, domain.AttemptFailed, domain.AttemptUnknown} {
		t.Run(string(status), func(t *testing.T) {
			db, l, r := fixture(t, 12_000_000)
			o := sent(t, db, l, r)
			o.ProviderRequestID = ""
			o.Status, o.RequestStatus = status, domain.RequestStatus(status)
			o.CancelRequested = status == domain.AttemptCancelled
			o.Evidence = domain.Evidence{Execution: domain.PossiblySent}
			check(t, l.Finish(db.ctx, o))
			db.phase(t, o.RequestStatus, o.Status, domain.Pending, 8_000_000, 0, 0, 2)
			stale := o
			stale.Evidence = domain.Evidence{Execution: domain.NotExecuted, Cost: domain.NoCharge}
			observer := independentLedger(t, db)
			expectError(t, observer.Finish(db.ctx, stale), domain.ErrInvalidTransition)
			expectError(t, observer.FinishAfterSend(db.ctx, stale), domain.ErrInvalidTransition)
			db.phase(t, o.RequestStatus, o.Status, domain.Pending, 8_000_000, 0, 0, 2)
			proof := proofFor(o, r)
			pool := independentPool(t, db)
			db.pool.Close() // original sender is no longer available
			resolver := resolverFor(pool, proof)
			for _, err := range parallel(8, func(int) error { return resolver.ResolveNoCharge(db.ctx, o.Lease, proof.ID) }) {
				check(t, err)
			}
			if pool.Stat().TotalConns() < 2 {
				t.Fatal("proof replays need multiple connections")
			}
			db.exec(t, "CREATE TEMP TABLE resolved AS SELECT xmin::text AS version FROM attempts")
			check(t, resolver.ResolveNoCharge(db.ctx, o.Lease, proof.ID))
			check(t, observer.Finish(db.ctx, o))
			db.assert(t, `SELECT count(*) FROM attempts WHERE xmin::text=(SELECT version FROM resolved)
				AND finish_meta @> '{"execution":1,"proof":1}' AND finish_meta ? 'no_charge_proof_id'`, 1)
			db.assert(t, `SELECT count(*) FROM outbox WHERE event_kind='RELEASED' AND payload ? 'no_charge_proof_id'`, 1)
			db.phase(t, o.RequestStatus, o.Status, domain.Released, 0, 0, 0, 3)
			db.healthy(t)
		})
	}
}

func TestNoChargeScope(t *testing.T) {
	db, l, r := fixture(t, 12_000_000)
	o := sent(t, db, l, r)
	o.Status, o.RequestStatus = domain.AttemptCancelled, domain.RequestCancelled
	o.CancelRequested = true
	o.Evidence = domain.Evidence{Execution: domain.PossiblySent}
	p := proofFor(o, r)
	resolver := resolverFor(db.pool, p)
	expectError(t, resolver.ResolveNoCharge(db.ctx, o.Lease, p.ID), domain.ErrInvalidEvidence)
	check(t, l.BindProviderRequest(db.ctx, o.Lease, p.ProviderRequestID))
	expectError(t, resolver.ResolveNoCharge(db.ctx, o.Lease, p.ID), domain.ErrInvalidTransition)
	check(t, l.Finish(db.ctx, o))
	ctx, cancel := context.WithCancel(db.ctx)
	cancel()
	expectError(t, resolver.ResolveNoCharge(ctx, o.Lease, p.ID), context.Canceled)
	for _, change := range []func(*store.NoChargeProof){
		func(v *store.NoChargeProof) { v.ID = domain.EventID(id(71)) },
		func(v *store.NoChargeProof) { v.Lease.Principal.Tenant = domain.TenantID(id(91)) },
		func(v *store.NoChargeProof) { v.Lease.AttemptID = domain.AttemptID(id(92)) },
		func(v *store.NoChargeProof) { v.Lease.ReservedNanos++ },
		func(v *store.NoChargeProof) { v.ProviderRef = "other" },
		func(v *store.NoChargeProof) { v.ProviderRequestID = "other" },
		func(v *store.NoChargeProof) { v.ProviderRequestID = "" },
		func(v *store.NoChargeProof) { v.Evidence.Execution = domain.ExecutionUnknown },
		func(v *store.NoChargeProof) { v.Evidence.Execution = domain.Executed },
		func(v *store.NoChargeProof) { v.Evidence.Cost = domain.CostUnknown },
		func(v *store.NoChargeProof) { v.Evidence.Usage = &domain.Usage{} },
		func(v *store.NoChargeProof) { v.Evidence.Amount = new(domain.Nanos) },
	} {
		bad := p
		change(&bad)
		expectError(t, resolverFor(db.pool, bad).ResolveNoCharge(db.ctx, o.Lease, p.ID), domain.ErrInvalidEvidence)
	}
	db.phase(t, o.RequestStatus, o.Status, domain.Pending, 8_000_000, 0, 0, 2)
	check(t, resolver.ResolveNoCharge(db.ctx, o.Lease, p.ID))
	db.phase(t, o.RequestStatus, o.Status, domain.Released, 0, 0, 0, 3)
	db.healthy(t)
}

func TestCancelledSettlement(t *testing.T) {
	for _, mode := range []string{"zero bill", "actual usage", "streamed", "usage recorded"} {
		t.Run(mode, func(t *testing.T) {
			db, l, r := fixture(t, 12_000_000)
			o, permit := sentWithPermit(t, db, l, r)
			o.Status, o.RequestStatus = domain.AttemptCancelled, domain.RequestCancelled
			o.CancelRequested = true
			late := o
			o.Evidence = domain.Evidence{Execution: domain.Executed}
			switch mode {
			case "streamed":
				check(t, l.MarkStreaming(db.ctx, o.Lease))
				o.Evidence.Execution = domain.PossiblySent
			case "usage recorded":
				o.Evidence = late.Evidence
				o.Evidence.Execution = domain.PossiblySent
				o.Evidence.Amount = nil
			}
			check(t, l.Finish(db.ctx, o))
			p := proofFor(o, r)
			expectError(t, resolverFor(db.pool, p).ResolveNoCharge(db.ctx, o.Lease, p.ID), domain.ErrInvalidEvidence)
			free := o
			free.Evidence = p.Evidence
			expectError(t, permit.Finish(db.ctx, free), domain.ErrInvalidEvidence)
			db.phase(t, o.RequestStatus, o.Status, domain.Pending, 8_000_000, 0, 0, 2)
			want := int64(5_400_000)
			if mode == "zero bill" {
				b := store.Bill{ProviderRef: p.ProviderRef, ProviderRequestID: p.ProviderRequestID, Line: "executed", Revision: 1, Amount: 0}
				for range 3 {
					check(t, l.ApplyBill(db.ctx, o.Lease, b))
				}
				want = 0
			} else {
				for range 3 {
					check(t, l.Finish(db.ctx, late))
				}
			}
			state, err := l.GetRequest(db.ctx, o.Lease.Principal, o.Lease.RequestID)
			check(t, err)
			if charge := state.Attempts[0].Billing.ChargedNanos; charge == nil || int64(*charge) != want {
				t.Fatal("settled charge missing")
			}
			db.phase(t, o.RequestStatus, o.Status, domain.Settled, 0, want, 0, 3)
			db.assert(t, "SELECT count(*) FROM outbox WHERE event_kind='RELEASED'", 0)
			db.healthy(t)
		})
	}
}

func TestProofBillRace(t *testing.T) {
	for _, first := range []string{"proof", "bill"} {
		t.Run(first, func(t *testing.T) {
			db, l, r := fixture(t, 12_000_000)
			o := sent(t, db, l, r)
			o.Status, o.RequestStatus = domain.AttemptCancelled, domain.RequestCancelled
			o.CancelRequested = true
			o.Evidence = domain.Evidence{Execution: domain.PossiblySent}
			check(t, l.Finish(db.ctx, o))
			p := proofFor(o, r)
			resolver := resolverFor(db.pool, p)
			b := store.Bill{ProviderRef: p.ProviderRef, ProviderRequestID: p.ProviderRequestID, Line: "row", Revision: 1, Amount: 5_400_000}
			release := func() error { return resolver.ResolveNoCharge(db.ctx, o.Lease, p.ID) }
			charge := func() error { return l.ApplyBill(db.ctx, o.Lease, b) }
			win, lose := release, charge
			if first == "bill" {
				win, lose = charge, release
			}
			db.exec(t, "BEGIN; SELECT task_id FROM tasks FOR UPDATE")
			winner, loser := make(chan error, 1), make(chan error, 1)
			go func() { winner <- win() }()
			db.waitForBlock(t)
			go func() { loser <- lose() }()
			db.waitForChain(t)
			db.exec(t, "COMMIT")
			check(t, <-winner)
			expectError(t, <-loser, domain.ErrInvalidTransition)
			check(t, win())
			b.Revision, b.Amount = 2, 4_000_000
			if first == "proof" {
				expectError(t, charge(), domain.ErrInvalidTransition)
				db.phase(t, o.RequestStatus, o.Status, domain.Released, 0, 0, 0, 3)
			} else {
				for _, err := range parallel(6, func(i int) error {
					if i%2 == 0 {
						return charge()
					}
					if !errors.Is(release(), domain.ErrInvalidTransition) {
						return errors.New("release after bill")
					}
					return nil
				}) {
					check(t, err)
				}
				db.phase(t, o.RequestStatus, o.Status, domain.Settled, 0, 4_000_000, 0, 4)
			}
			db.assert(t, "SELECT count(*) FROM budget_postings WHERE held_delta_nanos<0", 3)
			db.healthy(t)
		})
	}
}

func TestProofLookupBeforeLock(t *testing.T) {
	db, l, r := fixture(t, 12_000_000)
	o := sent(t, db, l, r)
	o.Status, o.RequestStatus = domain.AttemptCancelled, domain.RequestCancelled
	o.CancelRequested = true
	late := o
	o.Evidence = domain.Evidence{Execution: domain.PossiblySent}
	check(t, l.Finish(db.ctx, o))
	p := proofFor(o, r)
	entered, proceed := make(chan struct{}), make(chan struct{})
	resolver := store.NewNoChargeResolver(db.pool, func() (string, error) { return id(9000), nil },
		func(ctx context.Context, ref domain.EventID) (store.NoChargeProof, error) {
			close(entered)
			select {
			case <-proceed:
				return p, nil
			case <-ctx.Done():
				return store.NoChargeProof{}, ctx.Err()
			}
		})
	result := make(chan error, 1)
	go func() { result <- resolver.ResolveNoCharge(db.ctx, o.Lease, p.ID) }()
	select {
	case <-entered:
	case <-db.ctx.Done():
		t.Fatal(db.ctx.Err())
	}
	if db.pool.Stat().AcquiredConns() != 0 {
		t.Fatal("connection held during proof lookup")
	}
	check(t, l.Finish(db.ctx, late))
	close(proceed)
	expectError(t, <-result, domain.ErrInvalidTransition)
	db.phase(t, o.RequestStatus, o.Status, domain.Settled, 0, 5_400_000, 0, 3)
	db.healthy(t)
}
