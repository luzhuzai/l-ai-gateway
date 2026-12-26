package app

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/config"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/engine"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/anthropic"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/httpclient"
	"github.com/luzhuzai/l-ai-gateway/internal/routing"
)

// MessagesConfig is opt-in and project-scoped. The two synthetic deployments
// have fixed input counts (G03 one, lab-b three). No public provider or
// caller-controlled origin is eligible for these fixture prices and bounds.
type MessagesConfig struct {
	Tenant        domain.TenantID
	Project       domain.ProjectID
	Policy        json.RawMessage
	Addr, APIKey  string
	ValidUntil    time.Time // expiry of the fixture credential pair
	FixedModel    string
	ZeroRetention bool
}

func compatible(snap config.Snapshot) bool {
	first, okA := snap.Lookup("lab-a")
	second, okB := snap.Lookup("lab-b")
	return okA && okB && len(snap.Deployments()) == 2 && snap.Domain().Policy().Alias == alias &&
		first.Adapter == "openai" && first.CredentialRef == "test/key-a" && first.Candidate.Model == candidate.Model &&
		second.Adapter == "anthropic" && second.CredentialRef == "test/key-b" && second.Candidate.Model == "fake-text-b"
}

func (m MessagesConfig) attach(d *Dependencies, events int64) (func(), error) {
	addr, err := netip.ParseAddrPort(m.Addr)
	if err != nil || !addr.Addr().IsLoopback() || addr.Addr().Zone() != "" || addr.Port() == 0 || !m.ValidUntil.After(d.Clock.Now()) {
		return nil, domain.InvalidRequest
	}
	store, err := config.NewStore("test-only", d.Clock)
	if err != nil {
		return nil, err
	}
	if err = store.Publish(m.Policy); err != nil {
		return nil, err
	}
	snap := store.Current()
	if !compatible(snap) {
		return nil, domain.InvalidRequest
	}
	second, _ := snap.Lookup("lab-b")
	b, err := anthropic.New(anthropic.Config{Endpoint: "http://" + addr.String() + "/v1/messages", APIKey: m.APIKey, Provider: second.Candidate.Provider,
		Deployment: second.Candidate.Deployment, Alias: alias, Model: second.Candidate.Model})
	if err != nil {
		return nil, err
	}
	adapters := map[string]ports.Adapter{"lab-a": d.Adapter, "lab-b": b}
	estimate := func(in domain.Intent, c domain.Candidate) (int64, error) {
		adapter := adapters[c.Deployment]
		if adapter == nil || c.Region != "lab" {
			return 0, domain.UnsupportedCapability
		}
		if err := adapter.Validate(in, c); err != nil {
			return 0, err
		}
		if c.Deployment == "lab-b" {
			return 3, nil
		}
		if in.MaxCompletionTokens < events {
			return 0, domain.UnsupportedCapability
		}
		return 1, nil
	}
	router, err := routing.New(store, d.Clock, m.Tenant, m.Project, estimate)
	if err != nil {
		b.CloseIdleConnections()
		return nil, err
	}
	for _, dep := range snap.Deployments() {
		router.SetCredential(dep.CredentialRef, m.ValidUntil)
	}
	d.Snapshot = snap.Domain()
	limits := snap.Limits()
	d.Access.Limits.RequestTimeout = min(d.Access.Limits.RequestTimeout, time.Duration(limits.RequestMS)*time.Millisecond)
	d.Access.Limits.QueueTimeout = min(d.Access.Limits.QueueTimeout, time.Duration(limits.QueueMS)*time.Millisecond)
	// Pin the deployment metadata alongside the planner. Do not hold
	// the publication lock over planning, dispatch, DB or network I/O.
	var publication sync.RWMutex
	clock := d.Clock
	d.version = func() string { return store.Current().Domain().Policy().Version }
	d.reload = func(data []byte) error {
		next, err := config.Parse(data, "test-only", clock.Now())
		if err != nil || !compatible(next) || next.Limits() != limits || next.HTTP3() != snap.HTTP3() {
			return domain.InvalidRequest
		}
		publication.Lock()
		defer publication.Unlock()
		return store.Publish(data)
	}
	d.Decide = func(ctx context.Context, in domain.Intent) (engine.Plan, error) {
		publication.RLock()
		planner, pinned := router.Pin(), store.Current()
		publication.RUnlock()
		second, _ := pinned.Lookup("lab-b")
		// Both deployed adapters accept text only. The Messages validation also
		// rules out role merging, assistant prefill and non-leading system text.
		portable := b.Validate(in, second.Candidate) == nil
		decision, err := planner.Decide(ctx, in, routing.Requirements{Portable: portable, FixedModel: m.FixedModel, ZeroRetention: m.ZeroRetention})
		plan := engine.Plan{Policy: planner.Snapshot().Policy()}
		if err != nil {
			return plan, err
		}
		for i, v := range decision.Choices() {
			dep, ok := pinned.Lookup(v.Candidate.Deployment)
			if !ok || dep.Candidate != v.Candidate {
				return engine.Plan{}, domain.Unavailable
			}
			plan.Routes = append(plan.Routes, engine.Route{Candidate: v.Candidate, InputMax: v.InputMax, UpperBound: v.UpperBound,
				MinDuration: dep.MinRemaining, Adapter: adapters[v.Candidate.Deployment],
				Acquire: func(ctx context.Context) (engine.Observe, error) {
					permit, err := decision.Acquire(ctx, i)
					if err != nil {
						return nil, err
					}
					return func(err error, ttft time.Duration) {
						result, delay := health(ctx, err)
						permit.Finish(result, ttft, delay)
					}, nil
				}})
		}
		return plan, nil
	}
	return b.CloseIdleConnections, nil
}

func health(ctx context.Context, err error) (routing.Result, time.Duration) {
	if ctx.Err() != nil || errors.Is(err, context.Canceled) {
		return routing.Ignored, 0
	}
	if err == nil {
		return routing.Success, 0
	}
	var status *httpclient.StatusError
	if errors.As(err, &status) {
		switch {
		case status.Status == 429:
			return routing.Throttled, time.Duration(status.RetryAfterSeconds) * time.Second
		case status.Status == 401:
			return routing.BadCredential, 0
		case status.Status >= 500:
			return routing.ProviderFailure, 0
		default:
			return routing.Ignored, 0
		}
	}
	if errors.Is(err, domain.RateLimited) {
		return routing.Throttled, 0
	}
	if errors.Is(err, anthropic.ErrOverloaded) || errors.Is(err, domain.UpstreamFailure) || errors.Is(err, domain.UpstreamInterrupted) || errors.Is(err, domain.DeadlineExceeded) {
		return routing.ProviderFailure, 0
	}
	return routing.Ignored, 0
}

// The probe only dials eligible fixture listeners. Its short I/O timeout
// is independent of the simulated request's planning horizon.
func (c Config) readyUpstream(ctx context.Context, d Dependencies, p domain.Principal) bool {
	dial := func(addr string) bool {
		conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
		if err != nil {
			return false
		}
		conn.Close()
		return true
	}
	now := d.Clock.Now()
	if c.Messages == nil {
		return now.Before(candidate.Price.ValidUntil) && dial(c.UpstreamAddr)
	}
	in := domain.Intent{Request: domain.Request{ID: "probe", Principal: p, Operation: domain.ChatCompletions, Deadline: now.Add(120 * time.Second)},
		Model: alias, Required: domain.Capabilities{Text: true}, MaxCompletionTokens: c.FixtureEvents, Messages: []domain.Message{{Role: domain.User, Content: "probe"}}}
	// Pure local planning, no dispatch permit, reservation or provider request.
	plan, err := d.Decide(context.Background(), in)
	if err != nil {
		return false
	}
	for _, r := range plan.Routes {
		addr := c.UpstreamAddr
		if r.Candidate.Deployment == "lab-b" {
			addr = c.Messages.Addr
		}
		if dial(addr) {
			return true
		}
	}
	return false
}
