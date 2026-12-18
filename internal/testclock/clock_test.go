package testclock

import (
	"testing"
	"time"
)

func TestManualTimers(t *testing.T) {
	start := time.Unix(1, 0)
	c := New(start)
	first := c.NewTimer(time.Second)
	stopped := c.NewTimer(time.Second)
	if !stopped.Stop() || stopped.Stop() {
		t.Fatal("stop must remove exactly once")
	}
	c.Advance(time.Millisecond)
	select {
	case <-first.C():
		t.Fatal("early tick")
	default:
	}
	c.Advance(2 * time.Second)
	select {
	case at := <-first.C():
		if !at.Equal(start.Add(time.Second)) {
			t.Fatal("wrong tick time")
		}
	default:
		t.Fatal("missed timer")
	}
	if first.Stop() {
		t.Fatal("stopped a fired timer")
	}
	select {
	case <-stopped.C():
		t.Fatal("stopped timer fired")
	default:
	}
	select {
	case <-c.NewTimer(0).C():
	default:
		t.Fatal("expired timer did not fire immediately")
	}
	if len(c.timers) != 0 {
		t.Fatal("timers retained")
	}
}
