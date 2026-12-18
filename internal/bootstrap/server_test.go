package bootstrap

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"
)

type observedListener struct {
	net.Listener
	closed chan struct{}
}

func (l observedListener) Close() error {
	err := l.Listener.Close()
	close(l.closed)
	return err
}

func TestDrain(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	run, stop := context.WithCancel(ctx)
	defer stop()
	entered, closed, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		select {
		case <-release:
			w.WriteHeader(http.StatusNoContent)
		case <-r.Context().Done():
		case <-ctx.Done():
		}
	})
	done := make(chan error, 1)
	go func() { done <- Serve(run, observedListener{ln, closed}, handler) }()
	result := make(chan int, 1)
	go func() {
		req, err := http.NewRequestWithContext(ctx, "GET", "http://"+ln.Addr().String(), nil)
		if err == nil {
			resp, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}}).Do(req)
			if err == nil {
				resp.Body.Close()
				result <- resp.StatusCode
				return
			}
		}
		result <- 0
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("handler did not start")
	}
	stop()
	select {
	case <-closed:
	case <-ctx.Done():
		t.Fatal("listener stayed open")
	}
	select {
	case err := <-done:
		t.Fatalf("returned before in-flight request finished: %v", err)
	default:
	}
	close(release)
	if status := <-result; status != http.StatusNoContent {
		t.Errorf("in-flight request: got %d", status)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("server did not exit")
	}
}
