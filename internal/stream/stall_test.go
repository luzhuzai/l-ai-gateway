package stream_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/access/tcp"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/stream"
)

// Use a pipe so that no OS send buffer can absorb a stalled connection.
type pipeListener struct {
	net.Conn
	accepted bool
	closed   chan struct{}
	next     chan struct{}
	once     sync.Once
}

func (l *pipeListener) Accept() (net.Conn, error) {
	if !l.accepted {
		l.accepted = true
		return l.Conn, nil
	}
	close(l.next) // With one connection slot, Accept cannot recur until release.
	<-l.closed
	return nil, net.ErrClosed
}
func (l *pipeListener) Addr() net.Addr { return l.LocalAddr() }
func (l *pipeListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

type pausedReader struct {
	net.Conn
	pause, resume chan struct{}
}

type timedConn struct {
	net.Conn
	timeout chan time.Time
}

func (c timedConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	if errors.Is(err, os.ErrDeadlineExceeded) {
		select {
		case c.timeout <- time.Now():
		default:
		}
	}
	return n, err
}

func (p pausedReader) Read(b []byte) (int, error) {
	select {
	case <-p.pause:
		<-p.resume
	default:
	}
	return p.Conn.Read(b)
}

// Unlike a depleted stream window, no connection writes can make progress,
// including a queued RST_STREAM. Exercise the actual G04 TLS server.
func TestV21HTTP2ConnectionStall(t *testing.T) {
	fixture := httptest.NewTLSServer(http.NotFoundHandler())
	fixture.Close()
	roots := x509.NewCertPool()
	roots.AddCert(fixture.Certificate())
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		server, client := net.Pipe()
		timeout := make(chan time.Time, 1)
		ln := &pipeListener{Conn: timedConn{server, timeout}, closed: make(chan struct{}), next: make(chan struct{})}
		p := pausedReader{client, make(chan struct{}), make(chan struct{})}
		budget := stream.NewBudget(stream.MaxFrameBytes)
		exited := make(chan struct{})
		h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer close(exited)
			attempt, abort := context.WithCancel(r.Context())
			defer abort()
			c := config(abort)
			c.Budget = budget
			c.WriteTimeout = time.Second
			s, err := stream.New(r.Context(), w, c)
			if err != nil {
				t.Error(err)
				return
			}
			defer s.Close()
			if err = s.Emit(text); err != nil {
				t.Error(err)
				return
			}
			select {
			case <-p.pause:
			case <-ctx.Done():
				return
			}
			err = s.Emit(domain.Event{Kind: domain.TextDelta, Text: strings.Repeat("x", 128<<10)})
			if err == nil || !s.Committed() || attempt.Err() == nil || budget.Used() != 0 {
				t.Errorf("stalled write did not abort: err=%v bytes=%d", err, budget.Used())
			}
		})
		srv, err := tcp.New(ln, fixture.TLS, h, 1)
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- srv.Serve(ctx) }()
		defer func() {
			close(p.resume)
			client.Close()
			cancel()
			if err := <-done; err != nil {
				t.Error(err)
			}
		}()
		var protocols http.Protocols
		protocols.SetHTTP2(true)
		tr := &http.Transport{Protocols: &protocols, TLSClientConfig: &tls.Config{RootCAs: roots},
			DialContext: func(context.Context, string, string) (net.Conn, error) { return p, nil }}
		defer tr.CloseIdleConnections()
		req, err := http.NewRequestWithContext(ctx, "GET", "https://127.0.0.1/", nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := tr.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.ProtoMajor != 2 || res.TLS.NegotiatedProtocol != "h2" || len(res.TLS.VerifiedChains) == 0 {
			t.Fatal("unverified h2")
		}
		start := time.Now()
		close(p.pause)
		synctest.Wait()
		if budget.Used() == 0 {
			t.Fatal("writer never blocked")
		}
		select {
		case at := <-timeout:
			t.Logf("connection write timed out after %v", at.Sub(start))
			if at.Sub(start) > 5*time.Second {
				t.Errorf("connection write timeout took %v", at.Sub(start))
			}
		case <-time.After(6 * time.Second):
			t.Errorf("no connection write timeout, still holding %d bytes", budget.Used())
			return
		}
		// TLS Close may itself wait up to five seconds to send close_notify.
		select {
		case <-exited:
			t.Logf("handler drained after %v", time.Since(start))
			if budget.Used() != 0 || budget.Charged() != 0 {
				t.Fatal("stalled connection retained bytes")
			}
			synctest.Wait()
			select {
			case <-ln.next:
			default:
				t.Fatal("listener did not recover the only connection slot")
			}
		case <-time.After(6 * time.Second):
			t.Errorf("stream deadline expired but handler still holds %d bytes", budget.Used())
		}
	})
}
