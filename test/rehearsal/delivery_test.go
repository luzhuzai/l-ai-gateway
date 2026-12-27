//go:build rehearsal_integration

package rehearsal

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

// The non-streaming handler settles before writing HTTP 200. Pause it at
// that boundary. This independent observer never changes admission.
type deliveryBarrier struct {
	slog.Handler
	ctx             context.Context
	settled, failed chan string
	release         chan struct{}
}

func (b *deliveryBarrier) Enabled(_ context.Context, level slog.Level) bool {
	return level == slog.LevelInfo || level == slog.LevelError
}

func (b *deliveryBarrier) Handle(_ context.Context, r slog.Record) error {
	finish := r.Level == slog.LevelInfo && r.Message == "gateway.attempt"
	failure := r.Level == slog.LevelError && r.Message == "delivery record unconfirmed"
	if !finish && !failure {
		return nil
	}
	var id string
	var success bool
	r.Attrs(func(a slog.Attr) bool {
		switch a.Key {
		case "attempt_id":
			id = a.Value.String()
		case "result":
			success = a.Value.Equal(slog.StringValue("success"))
		}
		return true
	})
	if failure {
		select {
		case b.failed <- id:
		case <-b.ctx.Done():
		}
	} else if success {
		select {
		case b.settled <- id:
			select {
			case <-b.release:
			case <-b.ctx.Done():
			}
		case <-b.ctx.Done():
		}
	}
	return nil
}

// With only the fixture's own observer, a delivery failure must invalidate
// a previously passing review, even if admission was already frozen.
func TestV50DeliveryPermit(t *testing.T) {
	old := slog.Default()
	t.Cleanup(func() { slog.SetDefault(old) })
	slog.SetDefault(slog.New(slog.DiscardHandler))
	f := new(fixture)
	f.watchSettlements()
	f.stopPaid()
	prior := evidence{generation: f.generation, foreignHTTP: 404, physical: 1, requests: 1, attempts: 1, charges: 1,
		spent: 18000, expected: 18000, ready: true, watermark: true, reconciled: true}
	slog.Error("delivery record unconfirmed", "attempt_id", domain.AttemptID("00000000-0000-4000-8000-000000000005"))
	if prior.decision() != local || f.resume(prior) || !f.freeze.Load() {
		t.Fatal("delivery failure did not invalidate a prior review")
	}
}

func TestV50Delivery(t *testing.T) {
	for _, fault := range []string{"pg_timeout", "pg_restart"} {
		for _, dir := range []struct{ from, to string }{{"h2", "h3"}, {"h3", "h2"}} {
			t.Run(fault+"/"+dir.from+"_to_"+dir.to, func(t *testing.T) {
				f := startWithStatementTimeout(t, false, time.Second)
				ctx, cancel := context.WithTimeout(f.ctx, 20*time.Second)
				defer cancel()
				b := &deliveryBarrier{Handler: slog.DiscardHandler, ctx: ctx,
					settled: make(chan string, 1), failed: make(chan string, 1), release: make(chan struct{})}
				slog.SetDefault(slog.New(b))
				mark := f.makePending(t)
				first, other := f.h2, f.quic
				if dir.from == "h3" {
					first, other = other, first
				}
				op := prepare(t, first, false)
				done := make(chan delivery, 1)
				go func() {
					r, err := op.Do(ctx)
					done <- delivery{Result: r, err: err}
				}()
				id := wait(t, ctx, b.settled)
				f.audit(t, 2, 1, 18000)
				var event string
				check(t, f.db.QueryRow(ctx, `SELECT ledger_event_id::text FROM attempts
 WHERE attempt_id=$1 AND status='SUCCEEDED' AND billing_status='SETTLED' AND charged_nanos=18000`, id).Scan(&event))
				if fault == "pg_timeout" {
					f.lockRequests(t)
				} else {
					f.down(t)
				}
				if f.freeze.Load() {
					t.Fatal("admission froze before the delivery attempt")
				}
				close(b.release)
				if fault == "pg_timeout" {
					f.awaitRequestLock(t)
				}
				d := wait(t, ctx, done)
				check(t, d.err)
				if wait(t, ctx, b.failed) != id || d.Protocol != dir.from || d.Fallback || d.HTTPStatus != 200 || !d.CanContinue() {
					t.Fatal("delivery fault did not match the settled HTTP 200")
				}
				if !f.freeze.Load() {
					t.Error("delivery failure left both entrances open")
				}
				if fault == "pg_timeout" {
					f.exec(t, "ROLLBACK")
				} else {
					f.restartLedger(t)
				}
				// No review or public probe before the opposite protocol.
				f.reject(t, other, dir.to, 503)
				f.probe(t, "/readyz", 200)
				f.reject(t, first, dir.from, 503)
				if dir.from == "h2" {
					f.ingress(t, 2, 2)
				} else {
					f.ingress(t, 1, 3)
				}
				f.match(t, mark.request, 1)
				f.match(t, d.RequestID, 2)
				f.count(t, 1, `SELECT count(*) FROM attempts a JOIN outbox o ON o.event_id=a.ledger_event_id
 WHERE a.request_id=$1 AND a.attempt_id=$2 AND a.ledger_event_id=$3 AND o.event_kind='SETTLED'
 AND a.finish_meta->>'committed'='false' AND a.charged_nanos=18000`, d.RequestID, id, event)
				f.audit(t, 2, 1, 18000)
				e := f.inspect(t, mark, 28000)
				if !e.watermark || e.unresolved != 1 || e.charges != 1 || f.resume(e) {
					t.Fatal("delivery failure bypassed the pending review")
				}
				t.Logf("V50 %s=200 delivery unconfirmed, %s=503 ready=200 %s=503 original settlement unchanged", dir.from, dir.to, dir.from)
			})
		}
	}
}
