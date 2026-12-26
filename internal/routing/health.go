package routing

import (
	"math"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/config"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

// Aggregate samples into time bins. Space depends on the time window,
// never on the number of requests. Boundaries are [start, end).
type totals struct {
	count, failures, timed int64
	latencyMS              float64
}

type bin struct {
	at time.Time
	totals
}

type window struct {
	bins []bin
	totals
}

func (w *window) expire(cutoff time.Time) {
	for len(w.bins) > 0 && !w.bins[0].at.After(cutoff) {
		b := w.bins[0]
		w.count -= b.count
		w.failures -= b.failures
		w.timed -= b.timed
		w.latencyMS -= b.latencyMS
		w.bins = w.bins[1:]
	}
}

func (w *window) add(at time.Time, failed bool, ttft time.Duration) {
	if len(w.bins) == 0 || at.After(w.bins[len(w.bins)-1].at) {
		w.bins = append(w.bins, bin{at: at})
	}
	for _, t := range []*totals{&w.totals, &w.bins[len(w.bins)-1].totals} {
		t.count++
		if failed {
			t.failures++
		}
		if ttft > 0 {
			t.timed++
			t.latencyMS += float64(ttft) / float64(time.Millisecond)
		}
	}
}

type sampleKey struct {
	region string
	stream bool
	length int
}

func bucket(region string, stream bool, input int64) sampleKey {
	k := sampleKey{region: region, stream: stream}
	if input > 1024 {
		k.length++
	}
	if input > 4096 {
		k.length++
	}
	return k
}

type health struct {
	active     int
	stats      map[sampleKey]*window
	recent     window
	openUntil  time.Time
	generation uint64
	probing    bool
	successes  int
}

func (h *health) score(s config.Score, price domain.Nanos, dep config.Deployment, key sampleKey, now time.Time) float64 {
	// Cold-start prior is half the target for each unobserved dimension.
	ttft, risk, load := 0.5, 0.5, 0.0
	if h != nil {
		load = float64(h.active) / float64(dep.MaxConcurrent)
		if w := h.stats[key]; w != nil {
			w.expire(now.Add(-5 * time.Minute))
			if w.timed >= 20 {
				ttft = w.latencyMS / float64(w.timed) / float64(s.TargetTTFTMS)
			}
			if w.count >= 20 {
				risk = float64(w.failures) / float64(w.count) / s.TargetErrorRatio
			}
		}
	}
	w := s.Weights
	clamp := func(x float64) float64 { return math.Max(0, math.Min(1, x)) }
	return w.Price*clamp(float64(price)/float64(s.TargetNanos)) + w.TTFT*clamp(ttft) + w.Risk*clamp(risk) + w.Load*clamp(load)
}

func (h *health) open(now time.Time, c config.Breaker) {
	h.openUntil = now.Add(time.Duration(c.OpenMS) * time.Millisecond)
	h.generation++
	h.successes = 0
	h.recent = window{}
}

func (h *health) observe(p *Permit, now time.Time, result Result, ttft time.Duration) {
	if result != Success && result != ProviderFailure {
		return
	}
	failed := result == ProviderFailure
	w := h.stats[p.key]
	if w == nil {
		w = &window{}
		h.stats[p.key] = w
	}
	w.expire(now.Add(-5 * time.Minute))
	w.add(now.Truncate(time.Second), failed, ttft)

	// A late result from a closed generation cannot count as a probe.
	if p.generation != h.generation {
		return
	}
	c := p.breaker
	if p.probe {
		if failed {
			h.open(now, c)
			return
		}
		h.successes++
		if h.successes >= c.Successes {
			h.openUntil = time.Time{}
			h.generation++
			h.successes = 0
		}
		return
	}
	h.recent.expire(now.Add(-time.Duration(c.WindowMS) * time.Millisecond))
	h.recent.add(now.Truncate(time.Millisecond), failed, 0)
	if h.recent.count >= int64(c.MinSamples) && float64(h.recent.failures)/float64(h.recent.count) > c.FailureRatio {
		h.open(now, c)
	}
}
