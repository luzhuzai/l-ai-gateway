package ports_test

import (
	"errors"
	"io"
	"testing"
	"testing/synctest"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/ports/porttest"
)

func TestWallClock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var c ports.Clock = ports.WallClock{}
		deadline := c.Now().Add(time.Minute)
		stopped := c.NewTimer(time.Second)
		if !stopped.Stop() {
			t.Fatal("timer not stopped")
		}
		if tick := <-c.NewTimer(time.Minute).C(); !tick.Equal(deadline) {
			t.Fatalf("tick %v, want %v", tick, deadline)
		}
		select {
		case <-stopped.C():
			t.Fatal("stopped timer fired")
		default:
		}
	})
}

func TestInjectedIDs(t *testing.T) {
	want := []string{"018f9c20-1111-7111-8111-111111111111", "018f9c20-2222-7222-8222-222222222222"}
	var next ports.NewID = porttest.IDs(want...)
	for _, id := range want {
		got, err := next()
		if err != nil || got != id {
			t.Fatalf("id sequence: %q %v", got, err)
		}
	}
	if _, err := next(); !errors.Is(err, io.EOF) {
		t.Fatal("unexpected ID reuse")
	}
}
