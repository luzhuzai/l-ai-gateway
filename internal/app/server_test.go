package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/ports"
)

type entrance struct {
	started, shutdown, finish chan struct{}
}

func (e entrance) Serve(ctx context.Context) error {
	close(e.started)
	select {
	case <-e.finish:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (e entrance) Shutdown(ctx context.Context) error {
	close(e.shutdown)
	select {
	case <-e.finish:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestEntrancesDrainBeforeStorageClose(t *testing.T) {
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	run, signal := context.WithCancel(ctx)
	defer signal()
	a := entrance{make(chan struct{}), make(chan struct{}), make(chan struct{})}
	b := entrance{make(chan struct{}), make(chan struct{}), make(chan struct{})}
	entered, release, closed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	s := &Server{entrances: []ports.Entrance{a, b}, close: func() { close(closed) },
		ready: func(context.Context) bool { return true },
		business: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
			}
		})}
	probe := func(want int) {
		t.Helper()
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequestWithContext(ctx, "GET", "/readyz", nil))
		if w.Code != want {
			t.Fatalf("ready=%d want %d", w.Code, want)
		}
	}
	wait := func(ch chan struct{}) {
		t.Helper()
		select {
		case <-ch:
		case <-ctx.Done():
			t.Fatal("drain timeout")
		}
	}
	probe(503)
	result := make(chan error, 1)
	go func() { result <- s.Serve(run) }()
	wait(a.started)
	wait(b.started)
	probe(200)
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(ctx, "GET", "/", nil))
	}()
	wait(entered)
	signal()
	// Both calls must start without depending on the other one's return.
	wait(a.shutdown)
	wait(b.shutdown)
	probe(503)
	close(a.finish)
	close(b.finish)
	select {
	case <-closed:
		t.Fatal("storage closed with active handler")
	default:
	}
	close(release)
	wait(done)
	wait(closed)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

func TestUnexpectedExitStopsSibling(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	a := entrance{make(chan struct{}), make(chan struct{}), make(chan struct{})}
	b := entrance{make(chan struct{}), make(chan struct{}), make(chan struct{})}
	s := &Server{entrances: []ports.Entrance{a, b}, close: func() {}}
	close(a.finish)
	result := make(chan error, 1)
	go func() { result <- s.Serve(ctx) }()
	select {
	case <-b.shutdown:
		close(b.finish)
	case <-ctx.Done():
		t.Fatal("sibling still accepting")
	}
	if err := <-result; err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("lost entrance error")
	}
}
