package common_test

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/access/common"
	"github.com/luzhuzai/l-ai-gateway/internal/access/tcp"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

// Exercise the actual TCP adapter with one shared admission pool, including
// cancellation of a single HTTP/2 stream while its sibling is active.
func TestSharedTLS(t *testing.T) {
	ctx, stop := context.WithTimeout(t.Context(), 8*time.Second)
	defer stop()
	fixture := httptest.NewTLSServer(http.NotFoundHandler())
	fixture.Close()
	roots := x509.NewCertPool()
	roots.AddCert(fixture.Certificate())
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cfg := config(t)
	cfg.Limits.MaxActive, cfg.Limits.MaxWaiting = 2, 0
	entered := make(chan string, 2)
	canceled, release := make(chan struct{}), make(chan struct{})
	seen := make(chan domain.Request, 2)
	h := handler(t, cfg, func(w http.ResponseWriter, r *http.Request) {
		i, ok := common.Chat(r.Context())
		if !ok || i.Request.Principal.Tenant != tenantA || len(r.Header) != 0 || r.Body != http.NoBody {
			t.Error("unsanitized or unauthenticated request")
			w.WriteHeader(500)
			return
		}
		switch i.Request.Ref.Step {
		case stepID:
			entered <- r.RemoteAddr
			select {
			case <-r.Context().Done():
				close(canceled)
			case <-ctx.Done():
				t.Error("cancellation missing")
			}
			return
		case subject:
			entered <- r.RemoteAddr
			select {
			case <-release:
			case <-r.Context().Done():
				t.Error("sibling canceled")
			case <-ctx.Done():
				t.Error("sibling stuck")
			}
		default:
			seen <- i.Request
		}
		w.WriteHeader(204)
	})
	s, err := tcp.New(ln, fixture.TLS, h, 2)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx) }()
	defer func() {
		if err := s.Shutdown(ctx); err != nil {
			t.Error(err)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-ctx.Done():
			t.Error("server still running")
		}
	}()
	transport := func(h2 bool) *http.Transport {
		var proto http.Protocols
		proto.SetHTTP1(!h2)
		proto.SetHTTP2(h2)
		return &http.Transport{Protocols: &proto, TLSClientConfig: &tls.Config{RootCAs: roots}}
	}
	h1, h2 := transport(false), transport(true)
	defer h1.CloseIdleConnections()
	defer h2.CloseIdleConnections()
	t.Run("options", func(t *testing.T) {
		// OPTIONS * must pass through the same admission and authentication
		// checks even though net/http can answer it directly.
		for _, tr := range []*http.Transport{h1, h2} {
			r, err := http.NewRequestWithContext(ctx, "OPTIONS", "https://"+ln.Addr().String(), nil)
			if err != nil {
				t.Fatal(err)
			}
			r.Host, r.URL.Path = authority, "*"
			res, err := tr.RoundTrip(r)
			if err != nil {
				t.Fatal(err)
			}
			_, err = io.Copy(io.Discard, res.Body)
			res.Body.Close()
			if err != nil || res.StatusCode != 401 || res.Header.Get("X-Request-Id") == "" ||
				res.Header.Get("Access-Control-Allow-Origin") != "" {
				t.Errorf("%s OPTIONS * got %d, want correlated authentication failure", res.Proto, res.StatusCode)
			}
		}
	})
	send := func(ctx context.Context, tr *http.Transport, step string) error {
		r, err := http.NewRequestWithContext(ctx, "POST", "https://"+ln.Addr().String()+chatPath, strings.NewReader(chat))
		if err != nil {
			return err
		}
		r.Host = authority
		r.Header = request("one", chat).Header
		r.Header.Set("X-Tenant-Id", tenantB)
		if step != "" {
			r.Header.Set("X-Task-Id", taskID)
			r.Header.Set("X-Step-Id", step)
			r.Header.Set("Idempotency-Key", step)
		}
		res, err := tr.RoundTrip(r)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		want := 204
		if step == project {
			want = 429
		}
		if res.StatusCode != want || res.Header.Get("X-Request-Id") == "" ||
			(res.ProtoMajor == 2) != (tr == h2) || len(res.TLS.VerifiedChains) == 0 {
			return errors.New("unexpected status, missing ID or wrong transport")
		}
		return nil
	}
	for _, tr := range []*http.Transport{h1, h2} {
		if err := send(ctx, tr, ""); err != nil {
			t.Fatal(err)
		}
	}
	a, b := <-seen, <-seen
	if a.ID == b.ID || a.KeyHMAC != b.KeyHMAC || a.BodyHMAC != b.BodyHMAC {
		t.Fatal("transport-dependent identity")
	}
	wait := func() string {
		select {
		case addr := <-entered:
			return addr
		case <-ctx.Done():
			t.Fatal("missing stream")
			return ""
		}
	}
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	first, second := make(chan error, 1), make(chan error, 1)
	go func() { first <- send(child, h2, stepID) }()
	peer := wait()
	go func() { second <- send(ctx, h2, subject) }()
	if peer != wait() {
		t.Fatal("H2 connection changed")
	}
	if err := send(ctx, h1, project); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Fatal("client stream not canceled")
	}
	select {
	case <-canceled:
	case <-ctx.Done():
		t.Fatal("handler missed cancel")
	}
	close(release)
	if err := <-second; err != nil {
		t.Fatal(err)
	}
}

// A client rejected on headers alone may never send the promised body.
// HTTP/1 must reply without spending a body-read timeout draining it.
func TestRejectBeforeUpload(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	h := handler(t, config(t), func(w http.ResponseWriter, r *http.Request) { t.Error("unexpected dispatch") })
	s := httptest.NewTLSServer(h)
	defer s.Close()
	roots := x509.NewCertPool()
	roots.AddCert(s.Certificate())
	dialer := tls.Dialer{Config: &tls.Config{RootCAs: roots, NextProtos: []string{"http/1.1"}}}
	conn, err := dialer.DialContext(ctx, "tcp", s.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	_, err = io.WriteString(conn, "POST "+chatPath+" HTTP/1.1\r\nHost: "+authority+"\r\nContent-Length: 100\r\n\r\n")
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 401 || !res.Close {
		t.Fatal("unauthorized upload should not block or reuse the connection")
	}
}
