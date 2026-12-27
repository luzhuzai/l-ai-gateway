//go:build rehearsal_integration

package rehearsal

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestV49(t *testing.T) {
	f := start(t, false)
	f.enableH3(t)
	old := f.first(t, f.preferred(), f.ctx)
	f.count(t, 1, "SELECT count(*) FROM attempts WHERE status='STREAMING' AND billing_status='HELD'")

	// The old SDK still owns a live stream. Even a stale client must not
	// create another attempt, nor replay its rejected POST on TCP.
	f.disableH3(t)
	f.reject(t, f.quic, "h3", 503)
	next := f.first(t, f.preferred(), f.ctx)
	f.count(t, 2, "SELECT count(*) FROM attempts WHERE status='STREAMING' AND billing_status='HELD'")

	drain, cancel := context.WithTimeout(f.ctx, 5*time.Second)
	defer cancel()
	stopped := make(chan error, 1)
	go func() { stopped <- f.udp.Shutdown(drain) }()
	f.clock.Advance(time.Hour)
	a := old.complete(t, drain, "h3")
	b := next.complete(t, drain, "h2")
	check(t, wait(t, drain, stopped))
	if a == b || drain.Err() != nil {
		t.Fatal("duplicate request or drain deadline exceeded")
	}
	f.match(t, a, 1)
	f.match(t, b, 2)
	f.ingress(t, 1, 2)
	f.audit(t, 2, 0, 36000)
	t.Log("V49 cache=clear stale_h3=503 old=h3 new=h2 fallback=0 drain<=5s")
}

// Keep the provider at its first event past the drain deadline. An expired
// shutdown cannot turn a truncated answer into success or authorize a replay.
func TestV49Deadline(t *testing.T) {
	f := start(t, false)
	f.enableH3(t)
	ctx, cut := context.WithCancel(f.ctx)
	defer cut()
	old := f.first(t, f.preferred(), ctx)
	f.disableH3(t)
	drain, stop := context.WithTimeout(f.ctx, 100*time.Millisecond)
	defer stop()
	if err := f.udp.Shutdown(drain); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected expired drain, got %v", err)
	}
	cut()
	d := wait(t, f.ctx, old)
	if d.err == nil || !d.Partial || d.events != 1 || d.Fallback || d.Protocol != "h3" || d.CanContinue() {
		t.Fatal("truncated H3 stream replayed or treated as complete")
	}
	f.await(t, "SELECT count(*)=1 FROM attempts WHERE billing_status='PENDING'")
	state, err := f.preferred().GetRequest(f.ctx, d.RequestID)
	check(t, err)
	if len(state.Attempts) != 1 || state.Attempts[0].BillingStatus != "PENDING" {
		t.Fatal("missing unresolved attempt")
	}
	f.match(t, d.RequestID, 1)
	f.ingress(t, 0, 1)
	f.audit(t, 1, 1, 0)
	t.Log("V49 drain expired; partial h3, h2 status lookup only")
}
