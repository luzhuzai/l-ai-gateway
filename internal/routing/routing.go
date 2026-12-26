// Package routing ranks eligible deployments and gates individual sends.
// Only the engine can authorize, reserve and execute a fallback attempt.
package routing

import (
	"cmp"
	"context"
	"crypto/sha256"
	"slices"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/config"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/pricing"
)

// Estimate is local, side-effect free and adapter-specific. It validates
// lossless conversion and bounds all billable input including the template.
type Estimate func(domain.Intent, domain.Candidate) (int64, error)

// Requirements are trusted server inputs, never forwarded from client headers.
// A nil Budget skips the optional precheck. Reserve remains authoritative.
type Requirements struct {
	FixedModel                             string
	Tools, StructuredOutput, ZeroRetention bool
	Portable                               bool
	SyntheticProbe                         bool
	Budget                                 *domain.Nanos
}

// Planner pins one project's policy for an entire logical request.
type Planner struct {
	router *Router
	snap   config.Snapshot
}

// New binds one server-selected store and estimator to the authenticated
// project. Reuse the router across publications to preserve live health.
func New(store *config.Store, clock ports.Clock, tenant domain.TenantID, project domain.ProjectID, estimate Estimate) (*Router, error) {
	if store == nil || clock == nil || tenant == "" || project == "" || estimate == nil {
		return nil, domain.InvalidRequest
	}
	return &Router{store: store, clock: clock, tenant: tenant, project: project, estimate: estimate,
		credentials: make(map[string]time.Time), blocked: make(map[string]bool), regions: make(map[string]bool),
		cooldown: make(map[string]time.Time), health: make(map[string]*health)}, nil
}

func (r *Router) Pin() *Planner { return &Planner{router: r, snap: r.store.Current()} }

func (p *Planner) Snapshot() *domain.Snapshot {
	if p.snap == nil {
		return nil
	}
	return p.snap.Domain()
}

// Plan implements ports.Router. Call Decide when the engine needs diagnostics,
// richer requirements or dispatch permits. Never mix two pinned versions.
func (p *Planner) Plan(ctx context.Context, in domain.Intent, s *domain.Snapshot) ([]domain.Candidate, error) {
	pinned := p.Snapshot()
	if s == nil || pinned == nil || s.Policy() != pinned.Policy() || !slices.Equal(s.Candidates(), pinned.Candidates()) {
		return nil, domain.Unavailable
	}
	d, err := p.Decide(ctx, in, Requirements{})
	if err != nil {
		return nil, err
	}
	out := make([]domain.Candidate, len(d.choices))
	for i, c := range d.choices {
		out[i] = c.Candidate
	}
	return out, nil
}

type Choice struct {
	Candidate  domain.Candidate
	InputMax   int64
	UpperBound domain.Nanos
	Score      float64
}

type Decision struct {
	Version       string
	At            time.Time
	Rejected      []Rejection
	choices       []Choice
	planner       Planner
	dispatch      *dispatch
	deadline      time.Time
	probe, stream bool
}

func (d Decision) Choices() []Choice { return slices.Clone(d.choices) }

type ranked struct {
	Choice
	dep config.Deployment
	tie [32]byte
}

func (p *Planner) filter(in domain.Intent, req Requirements, d config.Deployment) (int64, Reason) {
	c := d.Candidate
	allowed := p.snap.Allowed()
	switch {
	case !d.Enabled:
		return 0, Disabled
	case !p.snap.AllowsRegion(c.Region):
		return 0, RegionDenied
	case req.ZeroRetention && !d.ZeroRetention:
		return 0, RetentionDenied
	case !allowed.Text || in.Required.Stream && !allowed.Stream || req.Tools && !allowed.Tools || req.StructuredOutput && !allowed.StructuredOutput:
		return 0, CapabilityDenied
	case req.FixedModel != "" && c.Model != req.FixedModel:
		return 0, ModelMismatch
	case !in.Required.Text || !d.Features.Text:
		return 0, MissingText
	case in.Required.Stream && !d.Features.Stream:
		return 0, MissingStream
	case req.Tools && !d.Features.Tools:
		return 0, MissingTools
	case req.StructuredOutput && !d.Features.StructuredOutput:
		return 0, MissingStructuredOutput
	case in.MaxCompletionTokens <= 0 || in.MaxCompletionTokens > c.MaxOutputTokens:
		return 0, OutputLimit
	}
	input, err := p.router.estimate(in, c)
	if err != nil {
		return 0, Incompatible
	}
	if input <= 0 {
		return 0, Unpriced
	}
	if input > c.ContextTokens-in.MaxCompletionTokens {
		return 0, ContextLimit
	}
	return input, ""
}

func (p *Planner) Decide(ctx context.Context, in domain.Intent, req Requirements) (Decision, error) {
	var d Decision
	if err := ctx.Err(); err != nil {
		return d, err
	}
	if p.snap == nil {
		return d, domain.Unavailable
	}
	policy := p.Snapshot().Policy()
	q, r := in.Request, p.router
	d.Version = policy.Version
	if !q.Principal.Valid() || q.Principal.Tenant != r.tenant || q.Principal.Project != r.project || in.Model != policy.Alias ||
		q.ConfigVersion != "" && q.ConfigVersion != policy.Version {
		return d, domain.Forbidden
	}
	if q.ID == "" || q.Operation != domain.ChatCompletions || !q.Ref.ValidFor(q.Operation) {
		return d, domain.InvalidRequest
	}
	ctxDeadline, _ := ctx.Deadline()
	serverDeadline := r.clock.Now().Add(time.Duration(p.snap.Limits().RequestMS) * time.Millisecond)
	d.deadline = domain.EarliestDeadline(q.Deadline, ctxDeadline, serverDeadline)
	d.planner, d.probe, d.stream = *p, req.SyntheticProbe, in.Required.Stream
	d.dispatch = &dispatch{}

	// Validate the adapter outside the health lock. Never retain Intent or
	// message content in a decision or in routing statistics.
	var eligible []ranked
	reject := func(ref string, reason Reason) { d.Rejected = append(d.Rejected, Rejection{ref, reason}) }
	for _, dep := range p.snap.Deployments() {
		if err := ctx.Err(); err != nil {
			return d, err
		}
		input, reason := p.filter(in, req, dep)
		if reason != "" {
			reject(dep.Candidate.Deployment, reason)
			continue
		}
		eligible = append(eligible, ranked{Choice: Choice{Candidate: dep.Candidate, InputMax: input}, dep: dep})
	}
	eligible, err := d.score(ctx, eligible, q, in.MaxCompletionTokens, req.Budget)
	if err != nil {
		return d, err
	}
	if len(eligible) == 0 {
		stage, code := 0, domain.Unavailable
		for _, item := range d.Rejected {
			if n, c := item.Reason.failure(); n > stage {
				stage, code = n, c
			}
		}
		return d, code
	}
	slices.SortFunc(eligible, func(a, b ranked) int {
		if n := cmp.Compare(a.dep.Priority, b.dep.Priority); n != 0 {
			return n
		}
		if n := cmp.Compare(a.Score, b.Score); n != 0 {
			return n
		}
		if n := slices.Compare(a.tie[:], b.tie[:]); n != 0 {
			return n
		}
		return cmp.Compare(a.Candidate.Deployment, b.Candidate.Deployment)
	})
	for _, item := range eligible {
		switch {
		case item.dep.Adapter != eligible[0].dep.Adapter && (!policy.CrossProvider || !req.Portable):
			reject(item.Candidate.Deployment, CrossProviderDenied)
		case len(d.choices) >= int(policy.MaxAttempts):
			reject(item.Candidate.Deployment, CandidateLimit)
		default:
			d.choices = append(d.choices, item.Choice)
		}
	}
	return d, nil
}

// Use one clock reading and a consistent view of live availability and
// measurements for all scores. The stable tie key excludes all content.
func (d *Decision) score(ctx context.Context, items []ranked, q domain.Request, output int64, budget *domain.Nanos) ([]ranked, error) {
	r := d.planner.router
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d.At = r.clock.Now()
	live := r.store.Current()
	sc := d.planner.snap.Score()
	out := items[:0]
	for _, item := range items {
		c := item.Candidate
		reason := r.unavailable(live, item.dep, d.At, d.deadline, d.probe)
		if reason == "" {
			amount, err := pricing.UpperBound(c, item.InputMax, output, d.At)
			switch {
			case err != nil:
				reason = Unpriced
			case budget != nil && amount > *budget:
				reason = InsufficientBudget
			default:
				item.UpperBound = amount
			}
		}
		if reason != "" {
			d.Rejected = append(d.Rejected, Rejection{c.Deployment, reason})
			continue
		}
		item.Score = r.health[c.Deployment].score(sc, item.UpperBound, item.dep, bucket(c.Region, d.stream, item.InputMax), d.At)
		item.tie = sha256.Sum256([]byte(string(q.Principal.Project) + "\x00" + string(q.ID) + "\x00" + c.Deployment))
		out = append(out, item)
	}
	return out, nil
}
