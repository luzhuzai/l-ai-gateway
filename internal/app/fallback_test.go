package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/engine"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/ports/porttest"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/anthropic"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/httpclient"
	"github.com/luzhuzai/l-ai-gateway/internal/routing"
)

func TestStreamErrorHealth(t *testing.T) {
	for _, tc := range []struct {
		reason domain.Reason
		want   routing.Result
	}{
		{domain.RateLimited, routing.Throttled},
		{domain.Unavailable, routing.ProviderFailure},
	} {
		var f error = &domain.Failure{Reason: tc.reason, Evidence: domain.Evidence{Execution: domain.PossiblySent}}
		if tc.reason == domain.Unavailable {
			f = errors.Join(f, anthropic.ErrOverloaded)
		}
		if result, _ := health(t.Context(), f); result != tc.want {
			t.Errorf("unexpected health for %s", tc.reason)
		}
	}
	if result, _ := health(t.Context(), httpclient.Unsent(domain.Unavailable, nil)); result != routing.Ignored {
		t.Error("local capacity exhausted counted against provider")
	}
}

func TestPinnedFixturePolicy(t *testing.T) {
	data, err := os.ReadFile("../../testdata/anthropic/policy.json")
	if err != nil {
		t.Fatal(err)
	}
	p := domain.Principal{Tenant: "tenant", Project: "project", ID: "subject"}
	in := domain.Intent{Request: domain.Request{Principal: p, Operation: domain.ChatCompletions, ID: "request", Deadline: time.Now().Add(time.Minute)}, Model: alias, Required: domain.Capabilities{Text: true}, Messages: []domain.Message{{Role: domain.User, Content: "x"}}, MaxCompletionTokens: 8}
	for _, tc := range []struct{ name, old, next string }{
		{"both", "", ""},
		{"region", `"region":"lab","features"`, `"region":"elsewhere","features"`},
		{"opt-out", `"cross_provider_opt_in": true`, `"cross_provider_opt_in": false`},
		{"one", `"max_attempts_per_request": 2`, `"max_attempts_per_request": 1`},
		{"history", "", ""}, {"fixed", "", ""}, {"retention", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := MessagesConfig{Tenant: p.Tenant, Project: p.Project, Addr: "127.0.0.1:2", APIKey: "synthetic", ValidUntil: in.Request.Deadline,
				Policy: json.RawMessage(strings.Replace(string(data), tc.old, tc.next, 1))}
			req := in
			switch tc.name {
			case "history":
				req.Messages = append(req.Messages, domain.Message{Role: domain.System, Content: "s"})
			case "fixed":
				m.FixedModel = "fake-text-a"
			case "retention":
				m.ZeroRetention = true
			}
			d := Dependencies{Engine: engine.Engine{Adapter: porttest.Adapter{}, Clock: ports.WallClock{}}}
			closeB, err := m.attach(&d, 1)
			if err != nil {
				t.Fatal(err)
			}
			defer closeB()
			plan, err := d.Decide(t.Context(), req)
			if err != nil {
				t.Fatal(err)
			}
			if tc.name != "both" {
				if len(plan.Routes) != 1 || plan.Routes[0].Candidate.Provider != "lab-a" {
					t.Fatal("policy allowed a forbidden fallback")
				}
				return
			}
			if len(plan.Routes) != 2 || plan.Routes[1].Candidate.Provider != "lab-b" {
				t.Fatal("expected two eligible routes")
			}
			wrong := req
			wrong.Request.Principal.Project = "other"
			if _, err := d.Decide(t.Context(), wrong); !errors.Is(err, domain.Forbidden) {
				t.Fatal("wrong project admitted")
			}
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			queued, err := d.Decide(ctx, req)
			if err != nil {
				t.Fatal(err)
			}
			observe, err := plan.Routes[1].Acquire(ctx)
			if err != nil {
				t.Fatal(err)
			}
			observe(&httpclient.StatusError{Status: 429, RetryAfterSeconds: 60, Failure: &domain.Failure{Reason: domain.RateLimited}}, 0)
			if _, err := queued.Routes[1].Acquire(ctx); !errors.Is(err, domain.Unavailable) {
				t.Fatal("ignored live cooldown")
			}
		})
	}
}

func TestReadinessUsesEligibleListenerWithoutPOST(t *testing.T) {
	data, err := os.ReadFile("../../testdata/anthropic/policy.json")
	if err != nil {
		t.Fatal(err)
	}
	var posts atomic.Int32
	b := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { posts.Add(1) }))
	defer b.Close()
	a := httptest.NewServer(http.NotFoundHandler())
	a.Close()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	for _, fixed := range []string{"", "fake-text-a"} {
		principal := domain.Principal{Tenant: "t", Project: "p", ID: "u"}
		c := Config{UpstreamAddr: a.Listener.Addr().String(), FixtureEvents: 3, Messages: &MessagesConfig{
			Tenant: "t", Project: "p", Addr: b.Listener.Addr().String(), APIKey: "synthetic", ValidUntil: time.Now().Add(time.Hour), FixedModel: fixed, Policy: data}}
		d := Dependencies{Engine: engine.Engine{Adapter: porttest.Adapter{}, Clock: ports.WallClock{}}}
		release, err := c.Messages.attach(&d, 3)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		if c.readyUpstream(ctx, d, principal) != (fixed == "") || posts.Load() != 0 {
			t.Fatal("readiness ignored eligibility or sent POST")
		}
	}
}
