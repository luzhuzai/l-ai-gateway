package routing_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/routing"
)

func acquire(t *testing.T, d routing.Decision, index int) *routing.Permit {
	t.Helper()
	p, err := d.Acquire(t.Context(), index)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func denied(t *testing.T, d routing.Decision, index int, want routing.Reason) {
	t.Helper()
	p, err := d.Acquire(t.Context(), index)
	var refusal routing.Rejection
	if p != nil || !errors.As(err, &refusal) || refusal.Reason != want {
		t.Fatalf("want %s, got %v", want, err)
	}
}

func TestV33BreakerWindowAndHalfOpen(t *testing.T) {
	f := setup(t)
	send := func(result routing.Result) { acquire(t, f.decide(t), 1).Finish(result, 0, 0) }
	for range 19 {
		send(routing.ProviderFailure)
	}
	for range 3 {
		send(routing.Ignored)
	}
	f.clock.Advance(30 * time.Second)
	for range 10 {
		send(routing.ProviderFailure)
	}
	for range 10 {
		send(routing.Success)
	}
	// Exactly 50% does not trip. A prior in-flight request finishes late.
	late := acquire(t, f.decide(t), 1)
	send(routing.ProviderFailure)
	probe := func() (routing.Decision, error) {
		return f.router.Pin().Decide(t.Context(), f.in, routing.Requirements{SyntheticProbe: true, FixedModel: "fake-a"})
	}
	wantProbe := func() routing.Decision {
		d, err := probe()
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	blocked := func() {
		d, err := probe()
		if err != domain.Unavailable {
			t.Fatal("expected open circuit", err)
		}
		checkRejection(t, d, "a", routing.CircuitOpen)
	}
	f.clock.Advance(15*time.Second - time.Nanosecond)
	blocked()
	f.clock.Advance(time.Nanosecond)
	checkRejection(t, f.decide(t), "a", routing.CircuitOpen)

	const parallel = 16
	start := make(chan struct{})
	results := make(chan *routing.Permit, parallel)
	for range parallel {
		d := wantProbe()
		go func() {
			<-start
			p, err := d.Acquire(t.Context(), 0)
			if err != nil && !errors.Is(err, domain.Unavailable) {
				t.Error(err)
			}
			results <- p
		}()
	}
	close(start)
	var winner *routing.Permit
	for range parallel {
		if p := <-results; p != nil {
			if winner != nil {
				t.Error("multiple probes admitted")
			}
			winner = p
		}
	}
	if winner == nil {
		t.Fatal("no probe admitted")
	}
	late.Finish(routing.Success, 0, 0)
	blocked()
	winner.Finish(routing.Ignored, 0, 0)
	acquire(t, wantProbe(), 0).Finish(routing.ProviderFailure, 0, 0)
	blocked()
	f.clock.Advance(15 * time.Second)
	first := acquire(t, wantProbe(), 0)
	first.Finish(routing.Success, 0, 0)
	first.Finish(routing.Success, 0, 0)
	checkRejection(t, f.decide(t), "a", routing.CircuitOpen)
	acquire(t, wantProbe(), 0).Finish(routing.Success, 0, 0)
	if len(f.decide(t).Choices()) != 2 {
		t.Fatal("two successful probes did not close")
	}
}

func TestV33LiveVetoAndExpiry(t *testing.T) {
	f := setup(t)
	queued := f.decide(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := queued.Acquire(ctx, 1); err != context.Canceled {
		t.Fatal(err)
	}
	f.router.BlockRegion("lab", true)
	denied(t, queued, 1, routing.RegionDenied)
	f.router.BlockRegion("lab", false)
	f.router.BlockDeployment("a", true)
	denied(t, queued, 1, routing.Disabled)
	f.router.BlockDeployment("a", false)
	f.router.SetCredential("test/key-a", time.Time{})
	denied(t, queued, 1, routing.CredentialInactive)
	checkRejection(t, f.decide(t), "a", routing.CredentialInactive)
	f.router.SetCredential("test/key-a", f.clock.Now().Add(time.Second))
	f.clock.Advance(time.Second)
	denied(t, queued, 1, routing.CredentialInactive)
	f.clock.Advance(117 * time.Second)
	denied(t, queued, 0, routing.InsufficientTime)

	f = setup(t, "2030-01-01T00:00:00Z", "2028-01-01T00:00:01Z")
	queued = f.decide(t)
	f.clock.Advance(time.Second)
	denied(t, queued, 1, routing.PriceExpired)
	checkRejection(t, f.decide(t), "a", routing.PriceExpired)
}

func TestV33SlotsCooldownCredentialIsolation(t *testing.T) {
	f := setup(t, `"ref":"b"`, `"ref":"b","max_concurrent":1`)
	waiter := f.decide(t)
	p := acquire(t, f.decide(t), 0)
	checkRejection(t, f.decide(t), "b", routing.SlotsFull)
	denied(t, waiter, 0, routing.SlotsFull)
	p.Finish(routing.Throttled, 0, 3*time.Second)
	denied(t, waiter, 0, routing.Cooldown)
	checkRejection(t, f.decide(t), "b", routing.Cooldown)
	f.clock.Advance(3 * time.Second)
	acquire(t, waiter, 0).Finish(routing.BadCredential, 0, 0)
	checkRejection(t, f.decide(t), "b", routing.CredentialInactive)
	f.router.SetCredential("test/key-b", f.clock.Now().Add(time.Hour))
	if len(f.decide(t).Choices()) != 2 {
		t.Fatal("healthy deployment remained blocked")
	}
}

func TestV32PinnedPricesAndRevocation(t *testing.T) {
	f := setup(t)
	old := f.router.Pin()
	queued := f.decide(t)
	inFlight := acquire(t, queued, 0)
	next := strings.Replace(f.data, "routes-1", "routes-2", 1)
	missing := strings.Replace(next, `"price_version":"cheap"`, `"price_version":"missing"`, 1)
	if f.store.Publish([]byte(missing)) == nil {
		t.Fatal("invalid price accepted")
	}
	verify := func(p *routing.Planner, version string, price domain.Nanos) {
		t.Helper()
		d, err := p.Decide(t.Context(), f.in, routing.Requirements{FixedModel: "fake-b"})
		if err != nil || d.Version != version || d.Choices()[0].UpperBound != price {
			t.Fatal(d.Version, err)
		}
	}
	verify(old, "routes-1", 2500)
	verify(f.router.Pin(), "routes-1", 2500)
	next = strings.Replace(next, `"price_version":"cheap"`, `"price_version":"regular"`, 1)
	if err := f.store.Publish([]byte(next)); err != nil {
		t.Fatal(err)
	}
	verify(old, "routes-1", 2500)
	verify(f.router.Pin(), "routes-2", 8_000_000)
	inFlight.Finish(routing.Success, 0, 0)
	if _, err := old.Plan(t.Context(), f.in, f.router.Pin().Snapshot()); err != domain.Unavailable {
		t.Fatal(err)
	}
	next = strings.Replace(next, "routes-2", "routes-3", 1)
	next = strings.Replace(next, `"a","enabled":true`, `"a","enabled":false`, 1)
	if err := f.store.Publish([]byte(next)); err != nil {
		t.Fatal(err)
	}
	denied(t, queued, 1, routing.Disabled)
}

func TestV33OnePermitPerChoice(t *testing.T) {
	f := setup(t)
	d := f.decide(t)
	other := d
	a := acquire(t, d, 0)
	if p, err := other.Acquire(t.Context(), 1); err == nil || p != nil {
		t.Fatal("parallel send admitted")
	}
	a.Finish(routing.Ignored, 0, 0)
	if p, err := other.Acquire(t.Context(), 0); err == nil || p != nil {
		t.Fatal("duplicate send admitted")
	}
	acquire(t, other, 1).Finish(routing.Success, 0, 0)
}

func TestV33LatestPolicyVetoesQueuedRoute(t *testing.T) {
	for _, tc := range []struct {
		old, next string
		reason    routing.Reason
	}{
		{`"test/key-a"`, `"test/rotated"`, routing.CredentialInactive},
		{`["lab"]`, `["other"]`, routing.RegionDenied},
		{`"a","enabled":true`, `"a","enabled":false`, routing.Disabled},
	} {
		t.Run(string(tc.reason), func(t *testing.T) {
			f := setup(t)
			queued := f.decide(t)
			next := strings.Replace(f.data, "routes-1", "routes-2", 1)
			if err := f.store.Publish([]byte(strings.Replace(next, tc.old, tc.next, 1))); err != nil {
				t.Fatal(err)
			}
			denied(t, queued, 1, tc.reason)
		})
	}
}

type taskContext struct {
	context.Context
	deadline time.Time
}

func (c taskContext) Deadline() (time.Time, bool) { return c.deadline, true }

func TestV33UnknownCredentialsAndShorterDeadline(t *testing.T) {
	f := setup(t)
	r, err := routing.New(f.store, f.clock, "tenant", "project", func(domain.Intent, domain.Candidate) (int64, error) { return 1, nil })
	if err != nil {
		t.Fatal(err)
	}
	d, err := r.Pin().Decide(t.Context(), f.in, routing.Requirements{})
	if err != domain.Unavailable || len(d.Choices()) != 0 {
		t.Fatal("unknown credentials allowed", err)
	}
	checkRejection(t, d, "b", routing.CredentialInactive)
	// The locked task deadline is communicated to Acquire via context.
	ctx := taskContext{t.Context(), f.clock.Now().Add(time.Second)}
	if _, err := f.decide(t).Acquire(ctx, 0); !errors.Is(err, domain.DeadlineExceeded) {
		t.Fatal("tighter deadline ignored", err)
	}
}
