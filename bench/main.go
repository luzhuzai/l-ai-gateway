package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"log/slog"
	"math/rand/v2"
	"net/netip"
	"os"
	"os/signal"
	"time"
)

type settings struct {
	plan
	Path, Bind, ProfileDir, LoadRunner, ProviderRunner string
	Tenants, Rounds, Slots, Pool, ProviderPort         int
	PG, Probe, KeepOnAuditFailure                      bool
}

func main() {
	var c settings
	role := flag.String("role", "gateway", "gateway, load or provider")
	flag.Uint64Var(&c.Scenario.Seed, "seed", 31, "fixture and scheduling seed")
	flag.IntVar(&c.Scenario.Events, "events", 4, "content events")
	flag.DurationVar(&c.Scenario.First, "first", 25*time.Millisecond, "first content delay after role")
	flag.DurationVar(&c.Scenario.Gap, "gap", 40*time.Millisecond, "between flushes")
	flag.StringVar(&c.Scenario.Framing, "framing", "split", "split, merge or empty")
	flag.IntVar(&c.Requests, "n", 8, "steady arrivals per stage")
	flag.IntVar(&c.Warmup, "warmup", 0, "additional warmup arrivals")
	flag.IntVar(&c.Rate, "rps", 30, "open-loop arrival rate")
	flag.IntVar(&c.Workers, "workers", 64, "maximum running client operations")
	flag.IntVar(&c.CancelPercent, "cancel", 50, "percent cancelled on first content")
	flag.BoolVar(&c.Cold, "cold", false, "new SDK per operation")
	flag.StringVar(&c.Path, "path", "all", "h2, quic-go, lquic or all")
	flag.IntVar(&c.Tenants, "tenants", 1, "run hot tenant, then uniform N tenants if >1")
	flag.IntVar(&c.Rounds, "rounds", 1, "seeded rounds")
	flag.IntVar(&c.Slots, "slots", 128, "benchmark gateway slots")
	flag.IntVar(&c.Pool, "pool", 16, "PG connections")
	flag.BoolVar(&c.PG, "pg", false, "use actual app handler and isolated PG16")
	flag.BoolVar(&c.KeepOnAuditFailure, "keep-on-audit-failure", false, "retain private PG schema and NOLOGIN role on accounting failure")
	flag.BoolVar(&c.Probe, "probe", false, "inject hot row contention in private benchmark schema")
	flag.StringVar(&c.ProfileDir, "profiles", "", "new private profile directory")
	flag.StringVar(&c.Bind, "bind", "127.0.0.1", "numeric lab IPv4")
	flag.StringVar(&c.LoadRunner, "load-runner", "", "isolated worker pipe executable")
	flag.StringVar(&c.ProviderRunner, "provider-runner", "", "isolated fixture pipe executable with loopback forwarding")
	flag.IntVar(&c.ProviderPort, "provider-port", 0, "dedicated forwarded fixture port")
	flag.Parse()
	log.SetOutput(io.Discard)
	slog.SetDefault(slog.New(slog.DiscardHandler))
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	var err error
	switch *role {
	case "load":
		err = worker(ctx)
	case "provider":
		err = provider()
	case "gateway":
		err = run(ctx, c)
	default:
		err = errors.New("unknown role")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "bench:", err)
		os.Exit(1)
	}
}

type stage struct {
	AuditFailed                             bool `json:",omitempty"`
	MatchedAttempts                         int
	ClientCancellations, CancellationMisses int
	CancelledSettled, CancelledPending      int
	CancelledChargedNanos                   int64
	Round, Tenants                          int
	Path                                    string
	Driver                                  machine
	PeakRunning                             int
	Warmup                                  *summary `json:",omitempty"`
	Steady                                  summary
	Gateway                                 queueStats
	Upstream                                upstreamStats
	Waits                                   *waits  `json:",omitempty"`
	Signals                                 signals `json:",omitempty"`
	LedgerCumulative                        *ledger `json:",omitempty"`
	Before, After                           resources
	Rows                                    []sample
	Issues                                  []string `json:",omitempty"`
}

type report struct {
	Profiled, RemoteLoad, RemoteProvider        bool
	Format, Scope, Capacity, TimeUnit, Revision string
	Gateway, Provider                           machine
	Modules                                     map[string]string
	Plan                                        plan
	Path                                        string
	Rounds, Tenants                             int
	Slots, Pool                                 int
	ContentionProbe                             bool
	PGVersion                                   string `json:",omitempty"`
	Stages                                      []stage
}

func (c settings) validate() error {
	if c.KeepOnAuditFailure && !c.PG {
		return errors.New("keeping audit evidence requires -pg")
	}
	if err := c.plan.validate(); err != nil {
		return err
	}
	ip, err := netip.ParseAddr(c.Bind)
	if err != nil || !labIP(ip) || !ip.IsLoopback() && c.LoadRunner == "" {
		return errors.New("require loopback or explicit private lab runner")
	}
	if c.ProviderRunner != "" && (c.ProviderPort < 1024 || c.ProviderPort > 65535) || c.ProviderRunner == "" && c.ProviderPort != 0 {
		return errors.New("remote fixture needs a dedicated forwarded port")
	}
	if c.Tenants < 1 || c.Tenants > 64 || c.Rounds < 1 || c.Rounds > 100 || c.Slots < 1 || c.Slots > 4096 || c.Pool < 1 || c.Pool > 64 || c.Probe && (!c.PG || c.Tenants < 2) {
		return errors.New("invalid resource limits or probe mode")
	}
	if c.Path != "all" && c.Path != "quic-go" && c.Path != "h2" && c.Path != "lquic" {
		return errors.New("invalid protocol")
	}
	if c.stages()*(c.Warmup+c.Requests) > 1000000 || c.plan.offset(c.stages()*(c.Warmup+c.Requests)) > 24*time.Hour {
		return errors.New("split long runs into separate invocations")
	}
	return nil
}

func (c settings) stages() int {
	n := c.Rounds
	if c.Tenants > 1 {
		n *= 2
	}
	if c.Path == "all" {
		n *= 3
	}
	return n
}

func run(parent context.Context, c settings) (result error) {
	if err := c.validate(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(parent, c.offset((c.Warmup+c.Requests)*c.stages())+time.Duration(c.stages())*130*time.Second+30*time.Second)
	defer cancel()
	r := report{
		Format: "G16-v3", Scope: "transport_smoke", Capacity: "not_evaluated", TimeUnit: "ns",
		Revision: readTool("git", "rev-parse", "HEAD"), Gateway: host(), Modules: versions(),
		Plan: c.plan, Path: c.Path, Rounds: c.Rounds, Tenants: c.Tenants, Slots: c.Slots, ContentionProbe: c.Probe, Profiled: c.ProfileDir != "",
		RemoteLoad: c.LoadRunner != "", RemoteProvider: c.ProviderRunner != "",
	}
	up, err := startProvider(ctx, c.ProviderRunner, upstreamConfig{c.Scenario, c.ProviderPort})
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, up.close()) }()
	r.Provider = up.Host
	var db *database
	if c.PG {
		db, err = openDB(ctx, c.Pool)
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, db.close()) }()
		r.Scope, r.PGVersion, r.Pool = "app_pg_smoke", db.version, c.Pool
	}
	shared, release, tokens, err := setupHandler(ctx, db, up.Address, c.Tenants, c.Scenario.Events)
	if err != nil {
		return err
	}
	defer release()
	g := &gate{shared: shared, slots: make(chan struct{}, c.Slots)}
	pair, err := certificate(netip.MustParseAddr(c.Bind))
	if err != nil {
		return err
	}
	paths := []string{c.Path}
	if c.Path == "all" {
		paths = []string{"h2", "quic-go", "lquic"}
	}
	endpoints := make(map[string]*endpoint)
	for _, path := range paths {
		e, err := g.listen(ctx, c.Bind, path, pair)
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, e.close()) }()
		endpoints[path] = e
	}
	stop, err := profiles(c.ProfileDir)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, stop()) }()
	rng := rand.New(rand.NewPCG(c.Scenario.Seed, 4))
	counts := []int{1}
	if c.Tenants > 1 {
		counts = append(counts, c.Tenants)
	}
	// Emit even the failing stage, before tearing down its test schema.
	defer func() {
		writeErr := json.NewEncoder(os.Stdout).Encode(r)
		if db != nil && writeErr != nil {
			db.retain = true
		}
		result = errors.Join(result, writeErr)
	}()
	var previous ledger
	for round := 1; round <= c.Rounds; round++ {
		rng.Shuffle(len(paths), func(i, j int) { paths[i], paths[j] = paths[j], paths[i] })
		for _, n := range counts {
			for _, path := range paths {
				lc := loadConfig{c.plan, endpoints[path].addr, path, pair.Certificate[0], tokens[:n]}
				s, err := measure(ctx, lc, c, db, up, g, previous)
				s.Round = round
				if err != nil {
					s.Issues = append(s.Issues, "stage_incomplete")
				}
				r.Stages = append(r.Stages, s)
				if db != nil && c.KeepOnAuditFailure && s.AuditFailed {
					db.retain = true
				}
				if err != nil {
					return fmt.Errorf("%s stage: %w", path, err)
				}
				if len(s.Issues) > 0 {
					return errors.New("invalid stage, stopped load, see JSON issues")
				}
				if db != nil {
					previous = *s.LedgerCumulative
				}
			}
		}
	}
	return nil
}

func measure(ctx context.Context, lc loadConfig, c settings, db *database, up *fixture, g *gate, previous ledger) (stage, error) {
	s := stage{Path: lc.Path, Tenants: len(lc.Tokens), Before: snapshot(), Steady: summary{Planned: c.Requests}}
	if c.Warmup > 0 {
		s.Warmup = &summary{Planned: c.Warmup}
	}
	var stop func() (waits, error)
	var err error
	if db != nil {
		stop, err = db.monitor(ctx, c.Probe, g)
		if err != nil {
			return s, err
		}
	}
	data, err := runLoad(ctx, c.LoadRunner, lc, g)
	drain, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	u, drainErr := up.drain(drain, g)
	if stop != nil {
		w, e := stop()
		s.Waits = &w
		err = errors.Join(err, e)
	}
	s.Gateway, s.Upstream = g.collect(data.Rows), u
	s.After = snapshot()
	if len(data.Rows) != c.Warmup+c.Requests {
		return s, errors.Join(err, drainErr, errors.New("load rows unavailable"))
	}
	// IDs travel only over the private load pipe. Clear on all return paths,
	// including an audit, matching or diagnostics error.
	defer func() {
		for i := range data.Rows {
			data.Rows[i].RequestID = ""
		}
	}()
	s.Rows, s.Driver, s.PeakRunning = data.Rows, data.Host, data.Peak
	if c.Warmup > 0 {
		w := summarize(data.Rows[:c.Warmup], 0, c.offset(c.Warmup))
		s.Warmup = &w
	}
	s.Steady = summarize(data.Rows[c.Warmup:], c.offset(c.Warmup), c.offset(len(data.Rows)))
	for _, row := range data.Rows {
		if row.Started == nil {
			continue
		}
		if *row.Started+row.Elapsed > c.offset(len(data.Rows)) {
			s.Steady.OutstandingAtEnd++
		}
		if s.Warmup != nil && *row.Started < c.offset(c.Warmup) && *row.Started+row.Elapsed > c.offset(c.Warmup) {
			s.Warmup.OutstandingAtEnd++
		}
	}
	if db != nil {
		a, issue := db.audit(ctx)
		s.LedgerCumulative = &a
		if issue != "" {
			s.Issues = append(s.Issues, issue)
		}
		// A difference in a read-only reconciliation set must not discard
		// the individual attempt evidence needed to investigate it.
		matched, matchErr := db.match(ctx, s.Rows, previous.Attempts, u)
		s.MatchedAttempts = matched
		if matchErr != nil {
			s.Issues = append(s.Issues, "attempt_comparison_unavailable")
		}
		if matched != u.Physical || matched != s.Gateway.Arrivals {
			s.Issues = append(s.Issues, "unmatched_attempt")
		}
		s.checkLedger(previous, c.Scenario.Events)
		s.AuditFailed = len(s.Issues) > 0
		current, diagErr := db.diag.read(ctx)
		if diagErr != nil {
			s.Issues = append(s.Issues, "metrics_unavailable")
		} else {
			s.Signals = current.since(db.last)
			db.last = current
		}
	}
	s.check(c)
	return s, errors.Join(err, drainErr)
}

func (s *stage) check(c settings) {
	groups := []summary{s.Steady}
	if s.Warmup != nil {
		groups = append(groups, *s.Warmup)
	}
	var launched, cancelled int
	var under, unconfirmed, unexpected bool
	for _, b := range groups {
		launched += b.Launched
		cancelled += b.Cancelled
		under = under || !onTarget(b.Planned, b.Sent)
		unconfirmed = unconfirmed || b.Unconfirmed > 0 || b.Fallback > 0
		unexpected = unexpected || b.Failed+b.Timeout+b.Rejected > 0 || b.Cancelled != b.CancelPlanned || b.Completed+b.Cancelled != b.Launched
	}
	if under {
		s.Issues = append(s.Issues, "under_99_percent")
	}
	if launched != s.Gateway.Arrivals || s.Gateway.BadProtocol != 0 || s.Gateway.Active != 0 {
		unconfirmed = true
		for _, group := range []*summary{&s.Steady, s.Warmup} {
			if group != nil && group.LoadValid {
				group.LoadValid = false
				group.InvalidReason = "unconfirmed_deliveries"
			}
		}
	}
	if unconfirmed {
		s.Issues = append(s.Issues, "unconfirmed_delivery_or_protocol")
	}
	if unexpected {
		s.Issues = append(s.Issues, "unexpected_outcomes")
	}
	u := s.Upstream
	if u.Other != 0 || u.Physical != launched || u.Cancelled+u.Complete != launched || len(u.Outcomes) != u.Physical {
		s.Issues = append(s.Issues, "upstream_mismatch")
	}
	badTiming := false
	for _, row := range s.Rows {
		if row.Outcome == "missed" {
			continue
		}
		if row.ClientCancelled {
			s.ClientCancellations++
			if c.PG && row.UpstreamOutcome != "cancelled" {
				s.CancellationMisses++
			}
		}
		if row.TTFT == nil || *row.TTFT < c.Scenario.First || row.Protocol != s.Gateway.ALPN {
			badTiming = true
		}
	}
	if !c.PG {
		s.CancellationMisses = max(0, s.ClientCancellations-u.Cancelled)
	}
	if s.CancellationMisses > 0 || s.ClientCancellations != u.Cancelled || s.ClientCancellations != cancelled {
		s.Issues = append(s.Issues, "cancellation_not_propagated")
	}
	if badTiming {
		s.Issues = append(s.Issues, "timing_or_protocol")
	}
	if c.PG {
		// Gateway cancellation observations and provider disconnects are
		// separate signals. The gateway can observe a late cancellation.
		observed := s.Signals["cancel_to_upstream_return"].Count
		if observed < int64(u.Cancelled) || observed > int64(s.ClientCancellations) ||
			s.Signals["admission_and_parse"].Count != int64(u.Physical) {
			s.Issues = append(s.Issues, "missing_gateway_observations")
		}
	}
	if c.Probe && s.Tenants == 1 && (s.Waits == nil || s.Waits.PeakBlocked == 0 || s.Waits.PoolEmptyWait == 0 || s.Gateway.Queued == 0) {
		s.Issues = append(s.Issues, "missing_contention_signal")
	}
}
