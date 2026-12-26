package main

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http/httptrace"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	sdk "github.com/luzhuzai/l-ai-gateway/sdk/go"
)

type scenario struct {
	Seed       uint64
	Events     int
	First, Gap time.Duration
	Framing    string
}

type plan struct {
	Scenario                                       scenario
	Requests, Warmup, Rate, Workers, CancelPercent int
	Cold                                           bool
}

func (p plan) validate() error {
	s := p.Scenario
	if p.Requests < 1 || p.Requests > 500000 || p.Warmup < 0 || p.Warmup > 100000 ||
		p.Rate < 1 || p.Rate > 50000 || p.Workers < 1 || p.Workers > 4096 ||
		p.CancelPercent < 0 || p.CancelPercent > 100 ||
		s.Events < 2 || s.Events > 1024 || s.First < 0 || s.First > time.Minute || s.Gap < 0 || s.Gap > time.Minute ||
		s.First+time.Duration(s.Events-1)*s.Gap > 90*time.Second ||
		(s.Framing != "" && s.Framing != "split" && s.Framing != "merge") {
		return errors.New("invalid schedule or fixture limits")
	}
	return nil
}

func (p plan) offset(i int) time.Duration {
	return time.Duration(i) * time.Second / time.Duration(p.Rate)
}

type loadConfig struct {
	Plan        plan
	Target      string
	Path        string
	Certificate []byte
	Tokens      []string
}

type loadReport struct {
	Host machine
	Rows []sample
	Peak int
}

// Restrict private test traffic to a numeric address. Only the generated
// certificate is trusted. There is no URL, arbitrary prompt or key flag.
func (c loadConfig) client(token string) (*sdk.Client, error) {
	addr, err := netip.ParseAddrPort(c.Target)
	roots := x509.NewCertPool()
	cert, certErr := x509.ParseCertificate(c.Certificate)
	if err != nil || !labIP(addr.Addr()) || addr.Port() == 0 || certErr != nil || cert.VerifyHostname(addr.Addr().String()) != nil {
		return nil, errors.New("invalid lab endpoint")
	}
	roots.AddCert(cert)
	return sdk.New(sdk.Config{BaseURL: "https://" + c.Target, Token: token, RootCAs: roots, PreferH3: c.Path != "h2", Timeout: 100 * time.Second})
}

// Precompute an exact quota for each interval. Worker timing cannot change
// either the selected cancellations or the round-robin tenant allocation.
func (c loadConfig) schedule() []sample {
	p := c.Plan
	rows := make([]sample, p.Warmup+p.Requests)
	for i := range rows {
		rows[i] = sample{Planned: p.offset(i), Tenant: i % len(c.Tokens), Outcome: "missed"}
	}
	for j, part := range [][]sample{rows[:p.Warmup], rows[p.Warmup:]} {
		rng := rand.New(rand.NewPCG(p.Scenario.Seed, uint64(2+j)))
		for _, k := range rng.Perm(len(part))[:len(part)*p.CancelPercent/100] {
			part[k].CancelPlanned = true
		}
	}
	return rows
}

func (c loadConfig) run(ctx context.Context, ready func() error) (loadReport, error) {
	p := c.Plan
	if err := p.validate(); err != nil {
		return loadReport{}, err
	}
	if len(c.Tokens) < 1 || len(c.Tokens) > 64 {
		return loadReport{}, errors.New("bad tenant count")
	}
	clients := make([]*sdk.Client, len(c.Tokens))
	for i, key := range c.Tokens {
		cl, err := c.client(key)
		if err != nil {
			return loadReport{}, err
		}
		clients[i] = cl
		defer cl.Close()
	}
	result := loadReport{Host: host(), Rows: c.schedule()}
	slots := make(chan struct{}, p.Workers)
	var wg sync.WaitGroup
	if err := ready(); err != nil {
		return loadReport{}, err
	}
	start := time.Now()
	end := start.Add(p.offset(len(result.Rows)))
	for i := range result.Rows {
		row := &result.Rows[i]
		at := start.Add(row.Planned)
		if delay := time.Until(at); delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
			}
		}
		if ctx.Err() != nil || !time.Now().Before(end) {
			break
		}
		select {
		case slots <- struct{}{}:
			result.Peak = max(result.Peak, len(slots))
			wg.Go(func() {
				defer func() { <-slots }()
				cl := clients[row.Tenant]
				if p.Cold {
					var err error
					cl, err = c.client(c.Tokens[row.Tenant])
					if err != nil {
						return
					}
					defer cl.Close()
				}
				c.call(ctx, cl, row, start, end)
			})
		default: // Do not let a slow server turn this into a closed-loop test.
		}
	}
	wg.Wait()
	return result, ctx.Err()
}

func (c loadConfig) call(parent context.Context, cl *sdk.Client, row *sample, start, end time.Time) {
	s := c.Plan.Scenario
	op, err := cl.PrepareChat("", "", sdk.ChatInput{Model: "chat-standard", Messages: []sdk.Message{{Role: "user", Content: "synthetic"}}, MaxCompletionTokens: int64(s.Events), Stream: true})
	if err != nil || !time.Now().Before(end) || parent.Err() != nil {
		return
	}
	ctx, stop := context.WithCancel(parent)
	defer stop()
	// The SDK passes the context to the selected transport. A client
	// trace can run concurrently and only a successful write is evidence.
	var written atomic.Pointer[time.Duration]
	if c.Path == "h2" {
		ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{WroteRequest: func(info httptrace.WroteRequestInfo) {
			if info.Err == nil {
				elapsed := time.Since(start)
				written.CompareAndSwap(nil, &elapsed)
			}
		}})
	}
	rng := rand.NewPCG(s.Seed, 1)
	var prev time.Time
	var gap time.Duration
	bad := false
	res, err := op.DoStream(ctx, func(_ context.Context, part string) {
		now := time.Now()
		if !prev.IsZero() {
			gap = max(gap, now.Sub(prev))
		}
		prev = now
		row.Events++
		if part != fmt.Sprintf("%d:%08x界", row.Events, uint32(rng.Uint64())) {
			bad = true
		}
		if row.CancelPlanned && row.Events == 1 {
			row.ClientCancelled = true
			stop()
		}
	})
	actual := res.StartedAt.Sub(start)
	row.Started = &actual
	row.TransportWritten = written.Load()
	row.RequestID = res.RequestID
	row.Protocol, row.Status, row.Fallback = res.Protocol, res.HTTPStatus, res.Fallback
	row.Elapsed, row.TTFT, row.HeadersAfter = res.Elapsed, res.TTFT, res.HeadersAfter
	if res.TTFT != nil {
		fromPlan := actual - row.Planned + *res.TTFT
		row.ScheduledTTFT = &fromPlan
	}
	if row.Events > 1 {
		row.MaxGap = &gap
	}
	if err == nil && (row.Events != s.Events || res.Usage == nil || res.Usage.PromptTokens != 1 || res.Usage.CompletionTokens != int64(s.Events)) {
		bad = true
	}
	row.Outcome = classify(res, err, row.ClientCancelled, !bad)
}
