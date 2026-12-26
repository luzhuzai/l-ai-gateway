package routing_test

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/config"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/routing"
	"github.com/luzhuzai/l-ai-gateway/internal/testclock"
)

var _ ports.Router = (*routing.Planner)(nil)

type fixture struct {
	clock  *testclock.Clock
	store  *config.Store
	router *routing.Router
	in     domain.Intent
	data   string
	input  map[string]int64
}

func setup(t *testing.T, edits ...string) *fixture {
	t.Helper()
	b, err := os.ReadFile("../../testdata/routing/policy.json")
	if err != nil {
		t.Fatal(err)
	}
	data := string(b)
	for i := 0; i < len(edits); i += 2 {
		if !strings.Contains(data, edits[i]) {
			t.Fatal("fixture mismatch", i)
		}
		data = strings.Replace(data, edits[i], edits[i+1], 1)
	}
	clock := testclock.New(time.Date(2028, 1, 1, 0, 0, 0, 0, time.UTC))
	store, err := config.NewStore("test-only", clock)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Publish([]byte(data)); err != nil {
		t.Fatal(err)
	}
	input := map[string]int64{"a": 2000, "b": 2000}
	r, err := routing.New(store, clock, "tenant", "project", func(_ domain.Intent, c domain.Candidate) (int64, error) {
		return input[c.Deployment], nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range store.Current().Deployments() {
		r.SetCredential(d.CredentialRef, clock.Now().Add(time.Hour))
	}
	in := domain.Intent{Request: domain.Request{ID: "request", Principal: domain.Principal{Tenant: "tenant", Project: "project", ID: "user"},
		Deadline: clock.Now().Add(120 * time.Second), Operation: domain.ChatCompletions}, Model: "chat-standard",
		Required: domain.Capabilities{Text: true}, MaxCompletionTokens: 500}
	return &fixture{clock, store, r, in, data, input}
}

func (f *fixture) decide(t *testing.T) routing.Decision {
	t.Helper()
	d, err := f.router.Pin().Decide(t.Context(), f.in, routing.Requirements{Portable: true})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func checkRejection(t *testing.T, d routing.Decision, ref string, reason routing.Reason) {
	t.Helper()
	for _, r := range d.Rejected {
		if r.Deployment == ref && r.Reason == reason {
			return
		}
	}
	t.Fatalf("missing %s %s, got %v", ref, reason, d.Rejected)
}

func TestV31HardFiltersPrecedePrice(t *testing.T) {
	for _, tc := range []struct {
		reason routing.Reason
		edit   []string
		req    routing.Requirements
	}{
		{routing.RegionDenied, []string{`"region":"lab","features":["text","stream"]`, `"region":"other","features":["text","stream"]`}, routing.Requirements{}},
		{routing.MissingTools, nil, routing.Requirements{Tools: true}},
		{routing.MissingStructuredOutput, nil, routing.Requirements{StructuredOutput: true}},
		{routing.RetentionDenied, nil, routing.Requirements{ZeroRetention: true}},
		{routing.ModelMismatch, nil, routing.Requirements{FixedModel: "fake-a"}},
		{routing.MissingStream, []string{`"features":["text","stream"]`, `"features":["text"]`}, routing.Requirements{}},
		{routing.MissingText, []string{`"features":["text","stream"]`, `"features":["stream"]`}, routing.Requirements{}},
		{routing.OutputLimit, []string{`"cheap","context_tokens":8192,"max_output_tokens":1024`, `"cheap","context_tokens":8192,"max_output_tokens":499`}, routing.Requirements{}},
		{routing.ContextLimit, []string{`"cheap","context_tokens":8192`, `"cheap","context_tokens":2499`}, routing.Requirements{}},
		{routing.Disabled, []string{`"b","enabled":true`, `"b","enabled":false`}, routing.Requirements{}},
		{routing.InsufficientTime, []string{`"b","enabled":true`, `"b","min_remaining_ms":60000,"enabled":true`}, routing.Requirements{}},
	} {
		t.Run(string(tc.reason), func(t *testing.T) {
			f := setup(t, tc.edit...)
			f.in.Required.Stream = true
			f.in.Request.Deadline = f.clock.Now().Add(30 * time.Second)
			d, err := f.router.Pin().Decide(t.Context(), f.in, tc.req)
			choices := d.Choices()
			if err != nil || len(choices) != 1 || choices[0].Candidate.Deployment != "a" || choices[0].UpperBound != 8_000_000 ||
				d.Version != "routes-1" || !d.At.Equal(f.clock.Now()) {
				t.Fatal(err, d.Rejected)
			}
			checkRejection(t, d, "b", tc.reason)
		})
	}
}

func TestV31NoCandidate(t *testing.T) {
	for _, tc := range []struct {
		name  string
		edits []string
		req   routing.Requirements
		code  domain.Reason
	}{
		{"region 403", []string{`["lab"]`, `["other"]`}, routing.Requirements{}, domain.Forbidden},
		{"tools 422", nil, routing.Requirements{Tools: true, FixedModel: "fake-b"}, domain.UnsupportedCapability},
		{"budget 429", nil, routing.Requirements{Budget: new(domain.Nanos(100))}, domain.BudgetExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t, tc.edits...)
			d, err := f.router.Pin().Decide(t.Context(), f.in, tc.req)
			if !errors.Is(err, tc.code) || len(d.Choices()) != 0 || len(d.Rejected) != 2 {
				t.Fatal(err, d.Rejected)
			}
		})
	}
	f := setup(t)
	p := f.router.Pin()
	for _, field := range []string{"project", "tenant", "alias", "version"} {
		in := f.in
		switch field {
		case "project":
			in.Request.Principal.Project = "another"
		case "tenant":
			in.Request.Principal.Tenant = "another"
		case "alias":
			in.Model = "other"
		case "version":
			in.Request.ConfigVersion = "different"
		}
		if _, err := p.Plan(t.Context(), in, p.Snapshot()); !errors.Is(err, domain.Forbidden) {
			t.Fatal(field, err)
		}
	}
	f.in.Request.Deadline = f.clock.Now().Add(3*time.Second - time.Nanosecond)
	if _, err := p.Plan(t.Context(), f.in, p.Snapshot()); err != domain.DeadlineExceeded {
		t.Fatal(err)
	}
}

func TestV33QueuedFallback(t *testing.T) {
	f := setup(t)
	queued := f.decide(t)
	if len(queued.Choices()) != 2 || queued.Choices()[1].Candidate.Deployment != "a" {
		t.Fatal("no fallback")
	}
	for range 20 {
		permit, err := f.decide(t).Acquire(t.Context(), 1)
		if err != nil {
			t.Fatal(err)
		}
		permit.Finish(routing.ProviderFailure, 0, 0)
	}
	permit, err := queued.Acquire(t.Context(), 1)
	if permit != nil || !errors.Is(err, domain.Unavailable) || err.Error() != string(routing.CircuitOpen) {
		t.Fatal("would send to open circuit", err)
	}
	checkRejection(t, f.decide(t), "a", routing.CircuitOpen)
}
