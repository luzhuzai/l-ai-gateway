package httpclient

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

// Deliver real HTTP headers and a body prefix, then keep Write blocked until
// Transport closes this request's connection. No dependence on TCP buffer sizes.
type uploadConn struct {
	net.Conn
	remaining int
	closed    chan struct{}
	once      sync.Once
}

func (c *uploadConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p[:min(c.remaining, len(p))])
	c.remaining -= n
	if err == nil && n < len(p) {
		<-c.closed
		return n, net.ErrClosed
	}
	return n, err
}

func (c *uploadConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return c.Conn.Close()
}

func TestCancelTransportStages(t *testing.T) {
	for _, stage := range []string{"pool", "upload", "headers"} {
		t.Run(stage, func(t *testing.T) {
			guard, stop := context.WithTimeout(t.Context(), 5*time.Second)
			defer stop()
			var calls atomic.Int32
			arrived, stopped := make(chan struct{}), make(chan struct{})
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) != 1 {
					t.Error("unexpected second POST")
					return
				}
				defer close(stopped)
				if stage == "upload" {
					if _, err := io.CopyN(io.Discard, r.Body, 1); err != nil {
						t.Error("no upload prefix")
						return
					}
					close(arrived)
					n, err := io.Copy(io.Discard, r.Body)
					if err == nil || n+1 >= r.ContentLength {
						t.Error("expected interrupted upload")
					}
					return
				}
				io.Copy(io.Discard, r.Body)
				if stage == "pool" {
					w.WriteHeader(200)
					w.(http.Flusher).Flush()
				}
				close(arrived)
				select {
				case <-r.Context().Done():
				case <-guard.Done():
					t.Error("server did not observe close")
				}
			}))
			t.Cleanup(up.Close)
			c, err := New(up.URL, "synthetic")
			if err != nil {
				t.Fatal(err)
			}
			defer c.CloseIdleConnections()
			if stage == "upload" {
				dial := c.tr.DialContext
				c.tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
					conn, err := dial(ctx, network, addr)
					if err != nil {
						return nil, err
					}
					return &uploadConn{Conn: conn, remaining: 8192, closed: make(chan struct{})}, nil
				}
			}
			ctx, cancel := context.WithCancel(guard)
			defer cancel()
			var held *http.Response
			ready := arrived
			if stage == "pool" {
				// A test-only connection limit makes the acquisition wait deterministic.
				c.tr.MaxConnsPerHost = 1
				held, err = c.Post(guard, []byte("{}"), true)
				if err != nil {
					t.Fatal(err)
				}
				defer held.Body.Close()
				ready = make(chan struct{})
				ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GetConn: func(string) { close(ready) }})
			}
			result := make(chan error, 1)
			go func() {
				resp, err := c.Post(ctx, make([]byte, 128<<10), false)
				if resp != nil {
					resp.Body.Close()
				}
				result <- err
			}()
			select {
			case <-ready:
				cancel()
			case <-guard.Done():
				t.Fatal("request never reached stage")
			}
			select {
			case err = <-result:
			case <-guard.Done():
				t.Fatal("Post stuck")
			}
			var f *domain.Failure
			if !errors.Is(err, context.Canceled) || !errors.As(err, &f) {
				t.Fatalf("missing cancellation evidence: %v", err)
			}
			if stage == "pool" {
				if f.Evidence.Execution != domain.NotExecuted || f.Evidence.Cost != domain.NoCharge {
					t.Fatal("queued request marked sent")
				}
				held.Body.Close()
			} else if f.Evidence.Execution != domain.PossiblySent || f.Evidence.Cost != domain.CostUnknown {
				t.Fatal("lost send uncertainty")
			}
			select {
			case <-stopped:
			case <-guard.Done():
				t.Fatal("upstream still active")
			}
			up.Close()
			if calls.Load() != 1 {
				t.Fatalf("physical requests=%d", calls.Load())
			}
		})
	}
}
