package config

import (
	"errors"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/pricing"
)

type HTTP3 struct {
	Enabled, Advertise, EarlyData bool
}

type Capabilities struct {
	Text, Stream, Tools, StructuredOutput bool
}

// Deployment contains only values. Provider is the accounting reference,
// matching the M1 fixture. Adapter identifies the provider protocol.
type Deployment struct {
	Candidate                       domain.Candidate
	Enabled, ZeroRetention          bool
	Adapter, BaseURL, CredentialRef string
	Features                        Capabilities
	Priority, MaxConcurrent         int
	MinRemaining                    time.Duration
}

// Snapshot exposes only read operations. Its concrete type and backing
// storage are private, including the header of the domain snapshot.
type Snapshot interface {
	Domain() *domain.Snapshot
	Limits() Limits
	HTTP3() HTTP3
	Score() Score
	Breaker() Breaker
	Allowed() Capabilities
	AllowsRegion(string) bool
	Deployments() []Deployment
	Lookup(string) (Deployment, bool)
}

type snapshot struct {
	domain      *domain.Snapshot
	limits      Limits
	http3       HTTP3
	byRef       map[string]int
	score       Score
	breaker     Breaker
	regions     []string
	allowed     Capabilities
	deployments []Deployment
	prices      map[string]domain.PriceBook
}

func (s *snapshot) Domain() *domain.Snapshot {
	view := *s.domain
	return &view
}

func (s *snapshot) HTTP3() HTTP3                    { return s.http3 }
func (s *snapshot) Limits() Limits                  { return s.limits }
func (s *snapshot) Score() Score                    { return s.score }
func (s *snapshot) Breaker() Breaker                { return s.breaker }
func (s *snapshot) Allowed() Capabilities           { return s.allowed }
func (s *snapshot) AllowsRegion(region string) bool { return slices.Contains(s.regions, region) }
func (s *snapshot) Deployments() []Deployment       { return slices.Clone(s.deployments) }
func (s *snapshot) Lookup(ref string) (Deployment, bool) {
	i, ok := s.byRef[ref]
	if !ok {
		return Deployment{}, false
	}
	return s.deployments[i], true
}

var id = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,95}$`)

func unique(ids []string) bool {
	seen := make(map[string]bool)
	for _, v := range ids {
		if !id.MatchString(v) || seen[v] {
			return false
		}
		seen[v] = true
	}
	return len(ids) > 0
}

func capabilities(names []string) (Capabilities, error) {
	var c Capabilities
	if !unique(names) {
		return c, errors.New("policy: empty or duplicate capabilities")
	}
	for _, name := range names {
		switch name {
		case "text":
			c.Text = true
		case "stream":
			c.Stream = true
		case "tools":
			c.Tools = true
		case "structured_output":
			c.StructuredOutput = true
		default:
			return c, errors.New("policy: unknown capability")
		}
	}
	return c, nil
}

func (l Limits) valid() bool {
	if l.InputBytes <= 0 || l.InputBytes > MaxBytes || l.StreamEventBytes <= 0 || l.StreamEventBytes > 256<<10 ||
		l.WorkingBufferBytes <= 0 || l.WorkingBufferBytes > l.StreamEventBytes || l.RequestMS <= 0 || l.RequestMS > 3_600_000 {
		return false
	}
	for _, v := range []int{l.QueueMS, l.ConnectMS, l.FirstContentMS, l.ProgressMS, l.PerWriteMS, l.FinalizeMS} {
		if v <= 0 || v > l.RequestMS {
			return false
		}
	}
	return true
}

func (s Score) valid() bool {
	w := s.Weights
	sum := 0.0
	for _, v := range []float64{w.Price, w.TTFT, w.Risk, w.Load} {
		if v < 0 || v > 1 {
			return false
		}
		sum += v
	}
	return math.Abs(sum-1) < 1e-9 && s.TargetNanos > 0 && s.TargetTTFTMS > 0 && s.TargetTTFTMS <= 3_600_000 &&
		s.TargetErrorRatio > 0 && s.TargetErrorRatio <= 1
}

func (b Breaker) valid() bool {
	return b.WindowMS > 0 && b.WindowMS <= 300_000 && b.MinSamples > 0 && b.MinSamples <= 10000 &&
		b.FailureRatio > 0 && b.FailureRatio < 1 && b.OpenMS > 0 && b.OpenMS <= 3_600_000 &&
		b.Successes > 0 && b.Successes <= 100
}

// Parse performs the same checks for lint and publication. No network or
// secret lookup is needed. Every price, including disabled routes, is checked.
func Parse(data []byte, environment string, now time.Time) (Snapshot, error) {
	s, err := parse(data, environment, now)
	if err != nil {
		return nil, err
	}
	return s, nil
}

func parse(data []byte, environment string, now time.Time) (*snapshot, error) {
	f := policyFile{
		Breaker: Breaker{WindowMS: 30000, MinSamples: 20, FailureRatio: 0.5, OpenMS: 15000, Successes: 2},
		Score:   Score{Weights: Weights{Price: -1, TTFT: -1, Risk: -1, Load: -1}},
	}
	if err := decode(data, &f); err != nil {
		return nil, err
	}
	if environment != "test-only" || f.Environment != environment || now.IsZero() {
		return nil, errors.New("policy: requires controlled test environment and clock")
	}
	h := f.HTTP3
	if h.Enabled == nil || h.Advertise == nil || h.EarlyData == nil || *h.EarlyData || (*h.Advertise && !*h.Enabled) {
		return nil, errors.New("policy: invalid http3 settings")
	}
	if !id.MatchString(f.Version) || !id.MatchString(f.Alias) || !unique(f.Regions) ||
		f.CrossProvider == nil || f.MaxAttempts < 1 || f.MaxAttempts > 2 || len(f.Deployments) == 0 {
		return nil, errors.New("policy: invalid version, alias, scope or attempts")
	}
	if !f.Limits.valid() || !f.Score.valid() || !f.Breaker.valid() {
		return nil, errors.New("policy: invalid limits, score or breaker")
	}
	allowed, err := capabilities(f.Capabilities)
	if err != nil {
		return nil, err
	}
	s := &snapshot{
		limits: f.Limits, score: f.Score, breaker: f.Breaker, regions: f.Regions, allowed: allowed,
		http3:  HTTP3{Enabled: *h.Enabled, Advertise: *h.Advertise, EarlyData: *h.EarlyData},
		prices: make(map[string]domain.PriceBook), byRef: make(map[string]int),
	}
	for _, p := range f.Prices {
		if !id.MatchString(p.Version) || s.prices[p.Version].Version != "" || p.Currency != "USD" ||
			p.Input == nil || p.Output == nil || *p.Input < 0 || *p.Output < 0 || !p.ValidUntil.After(now) {
			return nil, errors.New("policy: invalid, duplicate or expired price book")
		}
		s.prices[p.Version] = domain.PriceBook{Version: p.Version, ValidUntil: p.ValidUntil.UTC(), InputPerMillion: *p.Input, OutputPerMillion: *p.Output}
	}
	var candidates []domain.Candidate
	for _, raw := range f.Deployments {
		if _, exists := s.Lookup(raw.Ref); exists {
			return nil, errors.New("policy: duplicate deployment")
		}
		d, err := raw.compile(s)
		if err != nil {
			return nil, err
		}
		s.byRef[raw.Ref] = len(s.deployments)
		s.deployments = append(s.deployments, d)
		if d.Enabled {
			candidates = append(candidates, d.Candidate)
		}
	}
	s.domain = domain.NewSnapshot(domain.Policy{Version: f.Version, Alias: f.Alias, MaxAttempts: f.MaxAttempts, CrossProvider: *f.CrossProvider}, candidates)
	return s, nil
}

func (f deploymentFile) compile(s *snapshot) (Deployment, error) {
	var d Deployment
	hosts := map[string]string{"openai": "https://first.invalid", "anthropic": "https://second.invalid"}
	ref, ok := strings.CutPrefix(f.CredentialRef, "test/")
	if !id.MatchString(f.Ref) || !id.MatchString(f.Model) || !id.MatchString(f.Region) || f.Enabled == nil ||
		!ok || !id.MatchString(ref) || f.BaseURL == "" || hosts[f.Adapter] != f.BaseURL || f.Priority < 0 {
		return d, errors.New("policy: invalid deployment, test origin or credential reference")
	}
	price, ok := s.prices[f.PriceVersion]
	if !ok {
		return d, errors.New("policy: unknown price version")
	}
	features, err := capabilities(f.Features)
	if err != nil {
		return d, err
	}
	minMS, slots := s.limits.ConnectMS, 128
	if f.MinRemainingMS != nil {
		minMS = *f.MinRemainingMS
	}
	if f.MaxConcurrent != nil {
		slots = *f.MaxConcurrent
	}
	if minMS <= 0 || minMS > s.limits.RequestMS || slots <= 0 || f.MaxOutputTokens <= 0 ||
		f.ContextTokens <= f.MaxOutputTokens || f.ContextTokens > math.MaxInt64-f.MaxOutputTokens {
		return d, errors.New("policy: invalid deployment limits")
	}
	// Bound each dimension independently, including per-item rounding.
	_, err = pricing.Cost(price, domain.Usage{PromptTokens: f.ContextTokens, CompletionTokens: f.MaxOutputTokens,
		TotalTokens: f.ContextTokens + f.MaxOutputTokens})
	if err != nil {
		return d, err
	}
	c := domain.Candidate{Provider: f.Ref, Deployment: f.Ref, Model: f.Model, Region: f.Region, Price: price,
		ContextTokens: f.ContextTokens, MaxOutputTokens: f.MaxOutputTokens, Features: domain.Capabilities{Text: features.Text, Stream: features.Stream}}
	return Deployment{Candidate: c, Enabled: *f.Enabled, Adapter: f.Adapter, BaseURL: f.BaseURL, CredentialRef: f.CredentialRef,
		Features: features, Priority: f.Priority, ZeroRetention: f.ZeroRetention, MinRemaining: time.Duration(minMS) * time.Millisecond, MaxConcurrent: slots}, nil
}
