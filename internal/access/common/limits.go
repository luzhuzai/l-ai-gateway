package common

import (
	"context"
	"sync"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/auth"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
)

type Rate struct {
	PerSecond, Burst int
}

// MaxActive also bounds the number of buffered request bodies. Waiting
// callers have no allocated body buffer, ledger reservation or upstream.
type Limits struct {
	MaxActive, MaxWaiting                     int
	QueueTimeout, BodyTimeout, RequestTimeout time.Duration
	Global, Tenant, Credential                Rate
}

func DefaultLimits() Limits {
	return Limits{
		MaxActive: 32, MaxWaiting: 32,
		QueueTimeout: 100 * time.Millisecond, BodyTimeout: 15 * time.Second, RequestTimeout: 120 * time.Second,
		Global: Rate{500, 500}, Tenant: Rate{200, 200}, Credential: Rate{100, 100},
	}
}

func (l Limits) valid() bool {
	for _, r := range []Rate{l.Global, l.Tenant, l.Credential} {
		if r.PerSecond < 1 || r.Burst < 1 {
			return false
		}
	}
	return l.MaxActive > 0 && l.MaxWaiting >= 0 && l.QueueTimeout > 0 && l.BodyTimeout > 0 && l.RequestTimeout > 0
}

type bucket struct {
	started bool
	last    time.Time
	tokens  float64
}

func (b *bucket) refill(now time.Time, r Rate) {
	if !b.started {
		b.started = true
		b.tokens = float64(r.Burst)
		b.last = now
	} else if now.After(b.last) {
		b.tokens = min(float64(r.Burst), b.tokens+now.Sub(b.last).Seconds()*float64(r.PerSecond))
		b.last = now
	}
}

type admission struct {
	limits          Limits
	clock           ports.Clock
	active, waiting chan struct{}

	mu      sync.Mutex
	global  bucket
	tenants map[domain.TenantID]bucket
	keys    map[string]bucket
}

func newAdmission(l Limits, c ports.Clock) *admission {
	return &admission{limits: l, clock: c, active: make(chan struct{}, l.MaxActive), waiting: make(chan struct{}, l.MaxWaiting),
		tenants: make(map[domain.TenantID]bucket), keys: make(map[string]bucket)}
}

func (a *admission) allowGlobal() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.global.refill(a.clock.Now(), a.limits.Global)
	if a.global.tokens < 1 {
		return false
	}
	a.global.tokens--
	return true
}

// Map cardinalities are bounded by configured keys. Allocate nothing for
// unknown prefixes, forged tenants or arbitrary source addresses.
func (a *admission) allow(k auth.Key) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.clock.Now()
	t, b := a.tenants[k.Principal.Tenant], a.keys[k.Prefix]
	t.refill(now, a.limits.Tenant)
	b.refill(now, a.limits.Credential)
	if t.tokens < 1 || b.tokens < 1 {
		return false
	}
	t.tokens--
	b.tokens--
	a.tenants[k.Principal.Tenant], a.keys[k.Prefix] = t, b
	return true
}

func (a *admission) acquire(ctx context.Context) bool {
	select {
	case a.active <- struct{}{}:
		return true
	default:
	}
	select {
	case a.waiting <- struct{}{}:
		defer func() { <-a.waiting }()
	default:
		return false
	}
	until := a.clock.Now().Add(a.limits.QueueTimeout)
	timer := a.clock.NewTimer(a.limits.QueueTimeout)
	defer timer.Stop()
	select {
	case a.active <- struct{}{}:
		// A freed slot and the timer can become ready together.
		if !a.clock.Now().Before(until) {
			a.release()
			return false
		}
		return true
	case <-timer.C():
	case <-ctx.Done():
	}
	return false
}

func (a *admission) release() { <-a.active }
