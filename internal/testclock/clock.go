// Package testclock supplies a manually advanced clock without timer goroutines.
package testclock

import (
	"sync"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/ports"
)

type Clock struct {
	mu     sync.Mutex
	now    time.Time
	timers map[*timer]time.Time
}

func New(start time.Time) *Clock {
	return &Clock{now: start, timers: make(map[*timer]time.Time)}
}

func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *Clock) NewTimer(d time.Duration) ports.Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &timer{clock: c, tick: make(chan time.Time, 1)}
	if d <= 0 {
		t.tick <- c.now
	} else {
		c.timers[t] = c.now.Add(d)
	}
	return t
}

// Advance delivers every due tick before returning.
func (c *Clock) Advance(d time.Duration) {
	if d < 0 {
		panic("testclock: time cannot run backwards")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	for t, at := range c.timers {
		if !at.After(c.now) {
			delete(c.timers, t)
			t.tick <- at
		}
	}
}

type timer struct {
	clock *Clock
	tick  chan time.Time
}

func (t *timer) C() <-chan time.Time { return t.tick }

func (t *timer) Stop() bool {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	_, active := t.clock.timers[t]
	delete(t.clock.timers, t)
	return active
}
