package routing_test

import (
	"math"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/routing"
)

func TestDeterministicTiesAndPlanOwnership(t *testing.T) {
	f := setup(t, `"price_version":"cheap"`, `"price_version":"regular"`)
	seen := map[string]bool{}
	for i := range 64 {
		f.in.Request.ID = domain.RequestID(strconv.Itoa(i))
		d := f.decide(t)
		c := d.Choices()
		if !slices.Equal(c, f.decide(t).Choices()) || len(c) != 2 || c[0].Score != c[1].Score {
			t.Fatal("unstable tie")
		}
		seen[c[0].Candidate.Deployment] = true
		c[0].Candidate.Price.Version = "changed"
		if d.Choices()[0].Candidate.Price.Version != "regular" {
			t.Fatal("exposed mutable decision")
		}
	}
	if len(seen) != 2 {
		t.Fatal("request id did not spread equal scores")
	}
	p := f.router.Pin()
	plan, err := p.Plan(t.Context(), f.in, p.Snapshot())
	if err != nil || len(plan) != 1 {
		t.Fatal("port assumed portable history", err)
	}
}

func TestPriorityPortabilityAndCandidateLimit(t *testing.T) {
	f := setup(t, `"ref":"b"`, `"ref":"b","priority":1`)
	if f.decide(t).Choices()[0].Candidate.Deployment != "a" {
		t.Fatal("score outranked priority")
	}
	f = setup(t, `"cross_provider_opt_in": true`, `"cross_provider_opt_in": false`)
	d := f.decide(t)
	if len(d.Choices()) != 1 {
		t.Fatal("cross provider fallback without opt-in")
	}
	checkRejection(t, d, "a", routing.CrossProviderDenied)
	f = setup(t, `"max_attempts_per_request": 2`, `"max_attempts_per_request": 1`)
	d = f.decide(t)
	if len(d.Choices()) != 1 || d.Choices()[0].Candidate.Deployment != "b" {
		t.Fatal("cap applied before sort")
	}
	checkRejection(t, d, "a", routing.CandidateLimit)
	f.input["b"] = 0
	checkRejection(t, f.decide(t), "b", routing.Unpriced)
	f.input["b"] = math.MaxInt64
	checkRejection(t, f.decide(t), "b", routing.ContextLimit)
}

func TestColdStartAndFiveMinuteBuckets(t *testing.T) {
	f := setup(t, `"ref":"a"`, `"ref":"a","max_concurrent":2`)
	check := func(want float64) {
		t.Helper()
		got := f.decide(t).Choices()[1].Score
		if math.Abs(got-want) > 1e-10 {
			t.Fatalf("score %f, want %f", got, want)
		}
	}
	check(.45) // 0.4 * 0.5 + 0.3 * 0.5 + 0.2 * 0.5
	active := acquire(t, f.decide(t), 1)
	check(.50)
	active.Finish(routing.Ignored, time.Hour, 0)
	for range 19 {
		acquire(t, f.decide(t), 1).Finish(routing.Success, 800*time.Millisecond, 0)
	}
	check(.45)
	acquire(t, f.decide(t), 1).Finish(routing.Success, 800*time.Millisecond, 0)
	check(.44)
	for range 2 {
		acquire(t, f.decide(t), 1).Finish(routing.ProviderFailure, 0, 0)
	}
	check(.64) // risk clipped to one
	f.in.Required.Stream = true
	check(.45)
	f.in.Required.Stream = false
	f.input["a"] = 5000
	check(.60) // longer input uses its own cold prior
	f.input["a"] = 2000
	f.clock.Advance(5 * time.Minute)
	f.in.Request.Deadline = f.clock.Now().Add(time.Minute)
	check(.45)
}

func TestV31DisabledRouteDoesNotMaskUnsupported(t *testing.T) {
	f := setup(t, `"a","enabled":true`, `"a","enabled":false`)
	d, err := f.router.Pin().Decide(t.Context(), f.in, routing.Requirements{Tools: true})
	if err != domain.UnsupportedCapability {
		t.Fatal("disabled route masked tools error", err, d.Rejected)
	}
}
