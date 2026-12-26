package routing

import (
	"context"
	"sync"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/config"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
)

// Router is shared across requests and policy generations for one project.
// Live revocations are separate from the pinned policy and survive rollback.
type Router struct {
	store    *config.Store
	clock    ports.Clock
	tenant   domain.TenantID
	project  domain.ProjectID
	estimate Estimate

	mu               sync.Mutex
	credentials      map[string]time.Time
	blocked, regions map[string]bool
	cooldown         map[string]time.Time
	health           map[string]*health
}

// SetCredential requires positive evidence of validity. A zero expiry revokes
// the credential for every deployment using that reference.
func (r *Router) SetCredential(ref string, validUntil time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.credentials[ref] = validUntil
}

func (r *Router) BlockDeployment(ref string, blocked bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.blocked[ref] = blocked
}

func (r *Router) BlockRegion(region string, blocked bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.regions[region] = blocked
}

// Caller holds mu. The latest policy can veto a send; it can never replace
// the selected candidate, deadline, credential or price under a queued request.
func (r *Router) unavailable(live config.Snapshot, d config.Deployment, now, deadline time.Time, synthetic bool) Reason {
	c := d.Candidate
	current, ok := live.Lookup(c.Deployment)
	h := r.health[c.Deployment]
	switch {
	case r.regions[c.Region] || !live.AllowsRegion(c.Region):
		return RegionDenied
	case !ok || !current.Enabled || r.blocked[c.Deployment] || current.Candidate.Region != c.Region || current.Adapter != d.Adapter:
		return Disabled
	case current.CredentialRef != d.CredentialRef || !r.credentials[d.CredentialRef].After(now):
		return CredentialInactive
	case !c.Price.ValidUntil.After(now):
		return PriceExpired
	case deadline.Sub(now) < d.MinRemaining:
		return InsufficientTime
	case now.Before(r.cooldown[d.Adapter]):
		return Cooldown
	case h != nil && h.active >= min(d.MaxConcurrent, current.MaxConcurrent):
		return SlotsFull
	case h != nil && !h.openUntil.IsZero() && (!synthetic || now.Before(h.openUntil) || h.probing):
		return CircuitOpen
	}
	return ""
}

// Result describes provider health only. Ignored includes caller cancellation,
// unclassified errors and locally aborted sends.
type Result uint8

const (
	Ignored Result = iota
	Success
	ProviderFailure
	Throttled
	BadCredential
)

// Copies of a decision share serial admission state under the router lock.
// The engine still has to prove fallback eligibility and claim every send.
type dispatch struct {
	next   int
	active *Permit
}

type Permit struct {
	router     *Router
	dep        config.Deployment
	breaker    config.Breaker
	key        sampleKey
	generation uint64
	probe      bool
	dispatch   *dispatch
}

// Acquire is the final local check immediately before Open, after queueing,
// authorization and a confirmed ledger claim. Planning consumes no slots.
// The caller must Finish once, including on cancellation or local failure.
func (d Decision) Acquire(ctx context.Context, index int) (*Permit, error) {
	if index < 0 || index >= len(d.choices) {
		return nil, domain.InvalidRequest
	}
	choice := d.choices[index]
	c := choice.Candidate
	dep, _ := d.planner.snap.Lookup(c.Deployment)
	r := d.planner.router
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if d.dispatch.active != nil || index < d.dispatch.next {
		return nil, domain.Unavailable
	}
	limit, _ := ctx.Deadline()
	deadline := domain.EarliestDeadline(d.deadline, limit, time.Time{})
	if reason := r.unavailable(r.store.Current(), dep, r.clock.Now(), deadline, d.probe); reason != "" {
		return nil, Rejection{c.Deployment, reason}
	}
	h := r.health[c.Deployment]
	if h == nil {
		h = &health{stats: make(map[sampleKey]*window)}
		r.health[c.Deployment] = h
	}
	h.active++
	h.probing = !h.openUntil.IsZero()
	d.dispatch.next = index + 1
	d.dispatch.active = &Permit{dispatch: d.dispatch, router: r, dep: dep, breaker: d.planner.snap.Breaker(), key: bucket(c.Region, d.stream, choice.InputMax),
		generation: h.generation, probe: h.probing}
	return d.dispatch.active, nil
}

// Finish releases the slot and records at most one observation. A 429 cools
// the provider, while a rejected credential is isolated to its reference.
func (p *Permit) Finish(result Result, ttft, retryAfter time.Duration) {
	r := p.router
	r.mu.Lock()
	defer r.mu.Unlock()
	if p.dispatch.active != p {
		return
	}
	p.dispatch.active = nil
	h := r.health[p.dep.Candidate.Deployment]
	h.active--
	if p.probe {
		h.probing = false
	}
	now := r.clock.Now()
	switch result {
	case Throttled:
		until := now.Add(max(retryAfter, time.Second))
		if until.After(r.cooldown[p.dep.Adapter]) {
			r.cooldown[p.dep.Adapter] = until
		}
	case BadCredential:
		delete(r.credentials, p.dep.CredentialRef)
	default:
		h.observe(p, now, result, ttft)
	}
}
