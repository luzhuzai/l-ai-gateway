//go:build ledger_integration

package ledger_test

import (
	"testing"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/store"
)

func TestDelivery(t *testing.T) {
	for _, mode := range []string{"JSON", "DONE", "pending"} {
		t.Run(mode, func(t *testing.T) {
			db, l, r := fixture(t, 12_000_000)
			o := sent(t, db, l, r)
			switch mode {
			case "JSON":
				o.ProviderRequestID = ""
			case "DONE":
				check(t, l.MarkStreaming(db.ctx, o.Lease))
				o.Committed = true
			case "pending":
				o.Evidence.Amount = nil
			}
			check(t, l.Finish(db.ctx, o))
			late := o
			late.ProviderRequestID = "up-1"
			late.CancelRequested, late.Committed, late.DeliveryFailed = true, true, true
			late.Reason = domain.DeadlineExceeded
			b := store.Bill{ProviderRef: r.Candidate.Provider, ProviderRequestID: late.ProviderRequestID, Line: "line", Revision: 4, Amount: 6_000_000}
			if mode != "pending" {
				check(t, l.Finish(db.ctx, late))
				db.assert(t, `SELECT count(*) FROM attempts WHERE provider_request_id='up-1' AND
					finish_meta @> '{"committed":true,"cancel_requested":true,"delivery_failed":true}'`, 1)
				db.counts(t, 1, 1, 2, 6)
				db.balances(t, 3, 0, 5_400_000)
			}
			for _, err := range parallel(6, func(i int) error {
				if i%2 == 0 {
					return l.ApplyBill(db.ctx, o.Lease, b)
				}
				return l.Finish(db.ctx, late)
			}) {
				check(t, err)
			}
			db.exec(t, "CREATE TEMP TABLE initial AS SELECT xmin::text AS version FROM attempts")
			check(t, l.Finish(db.ctx, o))
			check(t, l.Finish(db.ctx, late))
			late.ProviderRequestID = "other"
			expectError(t, l.Finish(db.ctx, late), domain.ErrInvalidEvidence)
			db.assert(t, `SELECT count(*) FROM attempts WHERE xmin::text=(SELECT version FROM initial)
				AND status='SUCCEEDED' AND billing_status='SETTLED' AND bill_revision=4
				AND finish_meta @> '{"proof":3,"reason":"verified_bill","committed":true,"delivery_failed":true,
					"cancel_requested":true,"delivery_reason":"deadline_exceeded"}'`, 1)
			db.assert(t, "SELECT current_parallel FROM tasks", 0)
			db.counts(t, 1, 1, 3, 9)
			db.balances(t, 3, 0, 6_000_000)
			db.healthy(t)
		})
	}
}

func TestExecutionConflict(t *testing.T) {
	for _, order := range []string{"not executed first", "bill first", "concurrent"} {
		t.Run(order, func(t *testing.T) {
			db, l, r := fixture(t, 12_000_000)
			o, permit := sentWithPermit(t, db, l, r)
			o.Status, o.RequestStatus = domain.AttemptFailed, domain.RequestFailed
			o.Evidence = domain.Evidence{}
			check(t, l.Finish(db.ctx, o))
			o.Evidence.Execution = domain.NotExecuted
			b := store.Bill{ProviderRef: r.Candidate.Provider, ProviderRequestID: o.ProviderRequestID, Line: "line", Amount: 9_000_000}
			expectError(t, l.Finish(db.ctx, o), domain.ErrInvalidTransition)
			record := func() error { return permit.Finish(db.ctx, o) }
			bill := func() error { return l.ApplyBill(db.ctx, o.Lease, b) }
			var billed bool
			switch order {
			case "not executed first":
				check(t, record())
				expectError(t, bill(), domain.ErrInvalidEvidence)
				late := o
				late.Evidence = domain.Evidence{Cost: domain.VerifiedBill, Amount: &b.Amount}
				expectError(t, l.Finish(db.ctx, late), domain.ErrInvalidEvidence)
				late.Evidence.Cost = domain.VerifiedUsage
				expectError(t, l.Finish(db.ctx, late), domain.ErrInvalidEvidence)
			case "bill first":
				check(t, bill())
				expectError(t, record(), domain.ErrInvalidEvidence)
				billed = true
			case "concurrent":
				billed = one(t, parallel(2, func(i int) error {
					if i == 0 {
						return bill()
					}
					return record()
				}), domain.ErrInvalidEvidence) == 0
			}
			if billed {
				db.balances(t, 3, 0, 9_000_000)
				db.counts(t, 1, 1, 3, 9)
			} else {
				db.balances(t, 3, 8_000_000, 0)
				db.counts(t, 1, 1, 2, 6)
			}
			db.assert(t, `SELECT count(*) FROM attempts WHERE finish_meta @> '{"execution":1,"proof":3}'`, 0)
			db.healthy(t)
		})
	}
}

func TestFallbackClose(t *testing.T) {
	for _, mode := range []string{"budget", "cancel", "race", "successor"} {
		t.Run(mode, func(t *testing.T) {
			db, l, r := fixture(t, 12_000_000)
			o, permit := sentWithPermit(t, db, l, r)
			o.Status, o.RequestStatus, o.Reason = domain.AttemptFailed, domain.Running, domain.Unavailable
			o.Evidence = domain.Evidence{Execution: domain.NotExecuted, Cost: domain.NoCharge}
			expectError(t, l.Finish(db.ctx, o), domain.ErrInvalidTransition)
			check(t, permit.Finish(db.ctx, o))
			r.Number, r.AttemptID = 2, domain.AttemptID(id(17))
			closeGap := o
			closeGap.RequestStatus = domain.RequestFailed
			closeGap.CancelRequested = mode != "budget"
			closeRequest := func() error { return l.Finish(db.ctx, closeGap) }
			reserve := func() error { _, err := l.Reserve(db.ctx, r); return err }
			var successor bool
			switch mode {
			case "budget":
				r.ReservedNanos = 13_000_000
				expectError(t, reserve(), domain.BudgetExceeded)
				r.ReservedNanos = 8_000_000
				check(t, closeRequest())
			case "cancel":
				closeGap.RequestStatus = domain.RequestCancelled
				check(t, closeRequest())
			case "successor":
				check(t, reserve())
				successor = true
			case "race":
				successor = one(t, parallel(2, func(i int) error {
					if i == 0 {
						return reserve()
					}
					return closeRequest()
				}), domain.ErrInvalidTransition) == 0
			}
			check(t, l.Finish(db.ctx, o))
			if successor {
				expectError(t, closeRequest(), domain.ErrInvalidTransition)
				db.assert(t, "SELECT count(*) FROM gateway_requests WHERE status='RUNNING'", 1)
				db.assert(t, "SELECT steps_used,attempts_used,current_parallel FROM tasks", 1, 2, 1)
				db.counts(t, 1, 2, 3, 9)
				db.balances(t, 3, 8_000_000, 0)
			} else {
				check(t, closeRequest())
				expectError(t, reserve(), domain.ErrInvalidTransition)
				s, err := l.GetRequest(db.ctx, o.Lease.Principal, o.Lease.RequestID)
				check(t, err)
				if s.Status != closeGap.RequestStatus {
					t.Fatal(s.Status)
				}
				if closeGap.CancelRequested {
					db.assert(t, "SELECT count(*) FROM attempts WHERE (finish_meta->>'cancel_requested')::bool", 1)
				}
				db.assert(t, "SELECT steps_used,attempts_used,current_parallel FROM tasks", 1, 1, 0)
				db.counts(t, 1, 1, 2, 6)
				db.balances(t, 3, 0, 0)
			}
			db.healthy(t)
		})
	}
}

func TestReservedRace(t *testing.T) {
	for _, mode := range []string{"send", "cancel", "race"} {
		t.Run(mode, func(t *testing.T) {
			db, l, r := fixture(t, 12_000_000)
			k, err := l.Reserve(db.ctx, r)
			check(t, err)
			free := domain.Outcome{Lease: k, Status: domain.AttemptCancelled, RequestStatus: domain.RequestCancelled,
				CancelRequested: true, Evidence: domain.Evidence{Execution: domain.NotExecuted, Cost: domain.NoCharge}}
			send := func() error { return l.BeginSend(db.ctx, k) }
			cancel := func() error { return l.Finish(db.ctx, free) }
			var granted bool
			switch mode {
			case "send", "cancel":
				// Queue both backends on the task row in a known order.
				first, second := send, cancel
				granted = mode == "send"
				if !granted {
					first, second = second, first
				}
				db.exec(t, "BEGIN; SELECT task_id FROM tasks FOR UPDATE")
				winner, loser := make(chan error, 1), make(chan error, 1)
				go func() { winner <- first() }()
				db.waitForBlock(t)
				go func() { loser <- second() }()
				db.waitForChain(t)
				db.exec(t, "COMMIT")
				check(t, <-winner)
				expectError(t, <-loser, domain.ErrInvalidTransition)
			case "race":
				granted = one(t, parallel(2, func(i int) error {
					if i == 0 {
						return send()
					}
					return cancel()
				}), domain.ErrInvalidTransition) == 0
			}
			if granted {
				expectError(t, cancel(), domain.ErrInvalidTransition)
				db.balances(t, 3, 8_000_000, 0)
				check(t, l.Finish(db.ctx, domain.Outcome{Lease: k, Status: domain.AttemptSucceeded, RequestStatus: domain.RequestSucceeded,
					Evidence: domain.Evidence{Execution: domain.Executed, Cost: domain.VerifiedUsage,
						Usage: &domain.Usage{PromptTokens: 1, TotalTokens: 1}, Amount: new(domain.Nanos(2000))}}))
				db.balances(t, 3, 0, 2000)
			} else {
				expectError(t, send(), domain.ErrInvalidTransition)
				check(t, cancel())
				db.balances(t, 3, 0, 0)
			}
			db.assert(t, "SELECT current_parallel FROM tasks", 0)
			db.counts(t, 1, 1, 2, 6)
			db.healthy(t)
		})
	}
}

func TestCancelAndSettle(t *testing.T) {
	db, l, r := fixture(t, 12_000_000)
	o := sent(t, db, l, r)
	o.Status, o.RequestStatus = domain.AttemptCancelled, domain.RequestCancelled
	cancel := o
	cancel.CancelRequested = true
	cancel.Evidence = domain.Evidence{Execution: domain.PossiblySent}
	for _, err := range parallel(8, func(i int) error {
		if i%2 == 0 {
			return l.Finish(db.ctx, cancel)
		}
		return l.Finish(db.ctx, o)
	}) {
		check(t, err)
	}
	db.assert(t, `SELECT count(*) FROM attempts WHERE status='CANCELLED' AND billing_status='SETTLED'
		AND finish_meta @> '{"cancel_requested":true,"execution":3,"proof":2}'`, 1)
	db.assert(t, "SELECT count(*) FROM outbox WHERE event_kind='SETTLED'", 1)
	db.assert(t, "SELECT count(*) FROM budget_postings WHERE held_delta_nanos < 0", 3)
	db.assert(t, "SELECT steps_used,attempts_used,current_parallel FROM tasks", 1, 1, 0)
	db.balances(t, 3, 0, 5_400_000)
	db.healthy(t)
}

func TestOwnerCancellation(t *testing.T) {
	db, l, r := fixture(t, 12_000_000)
	k, err := l.Reserve(db.ctx, r)
	check(t, err)
	o := domain.Outcome{Lease: k, Status: domain.AttemptCancelled, RequestStatus: domain.RequestCancelled,
		CancelRequested: true, Evidence: domain.Evidence{Execution: domain.NotExecuted, Cost: domain.NoCharge}}
	expectError(t, l.FinishAfterSend(db.ctx, o), domain.ErrInvalidTransition)
	permit, err := l.BeginSendWithPermit(db.ctx, k)
	check(t, err)
	expectError(t, l.FinishAfterSend(db.ctx, o), domain.ErrInvalidTransition)
	for _, err := range parallel(3, func(int) error { return permit.Finish(db.ctx, o) }) {
		check(t, err)
	}
	db.counts(t, 1, 1, 2, 6)
	db.balances(t, 3, 0, 0)
	db.assert(t, "SELECT current_parallel FROM tasks", 0)
	db.healthy(t)
}

func TestDeliveryOnly(t *testing.T) {
	db, l, r := fixture(t, 12_000_000)
	o := sent(t, db, l, r)
	d := store.Delivery{Committed: true}
	expectError(t, l.RecordDelivery(db.ctx, o.Lease, d), domain.ErrInvalidTransition)
	o.Reason = domain.Reason("untrusted")
	check(t, l.Finish(db.ctx, o))
	bad := o.Lease
	bad.Number++
	expectError(t, l.RecordDelivery(db.ctx, bad, d), domain.NotFound)
	check(t, l.RecordDelivery(db.ctx, o.Lease, d))
	db.assert(t, `SELECT count(*) FROM attempts WHERE finish_meta @> '{"committed":true,"delivery_failed":false}'
		AND NOT (finish_meta ? 'outcome_reason')`, 1)
	d.DeliveryFailed, d.Reason = true, domain.Reason("untrusted")
	check(t, l.RecordDelivery(db.ctx, o.Lease, d))
	db.assert(t, `SELECT count(*) FROM attempts WHERE finish_meta @> '{"committed":true,"delivery_failed":true}'
		AND NOT (finish_meta ? 'delivery_reason')`, 1)
	db.assert(t, "SELECT count(*) FROM outbox WHERE payload::text LIKE '%untrusted%'", 0)
	db.counts(t, 1, 1, 2, 6)
	db.balances(t, 3, 0, 5_400_000)
	db.healthy(t)
}

func TestExpiredReservation(t *testing.T) {
	db, l, r := fixture(t, 16_000_000)
	k, err := l.Reserve(db.ctx, r)
	check(t, err)
	expectError(t, l.ReleaseExpiredReservation(db.ctx, k), domain.ErrInvalidTransition)
	live := sent(t, db, l, next(r))
	// Set the stored and presented deadlines consistently without sleeping.
	check(t, db.admin.QueryRow(db.ctx, `UPDATE gateway_requests SET deadline_at=clock_timestamp()-interval '1 minute'
		WHERE request_id=$1 RETURNING deadline_at`, k.RequestID).Scan(&k.Deadline))
	check(t, db.admin.QueryRow(db.ctx, `UPDATE gateway_requests SET deadline_at=clock_timestamp()-interval '1 minute'
		WHERE request_id=$1 RETURNING deadline_at`, live.Lease.RequestID).Scan(&live.Lease.Deadline))
	expectError(t, l.ReleaseExpiredReservation(db.ctx, live.Lease), domain.ErrInvalidTransition)
	for _, err := range parallel(3, func(int) error { return l.ReleaseExpiredReservation(db.ctx, k) }) {
		check(t, err)
	}
	expectError(t, l.BeginSend(db.ctx, k), domain.ErrInvalidTransition)
	db.assert(t, "SELECT current_parallel FROM tasks", 1)
	db.counts(t, 2, 2, 3, 9)
	db.balances(t, 3, 8_000_000, 0)
	check(t, l.Finish(db.ctx, live))
	db.balances(t, 3, 0, 5_400_000)
	db.healthy(t)
}
