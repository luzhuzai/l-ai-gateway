package httpclient

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

func TestV17Redirect(t *testing.T) {
	var external atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		external.Add(1)
	}))
	defer other.Close()
	for _, status := range []int{307, 308} {
		var received atomic.Int32
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			received.Add(1)
			w.Header().Set("Location", other.URL)
			w.WriteHeader(status)
		}))
		c, err := New(up.URL, "synthetic")
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		resp, err := c.Post(ctx, []byte("{}"), false)
		if resp != nil {
			resp.Body.Close()
		}
		cancel()
		c.CloseIdleConnections()
		up.Close()
		var f *domain.Failure
		if resp != nil || !errors.As(err, &f) || f.Reason != domain.UpstreamFailure ||
			f.Evidence.Execution != domain.PossiblySent || f.Evidence.Cost != domain.CostUnknown ||
			received.Load() != 1 || external.Load() != 0 {
			t.Fatalf("redirect %d: calls=%d external=%d error=%v", status, received.Load(), external.Load(), err)
		}
	}
}

func TestRequestCannotReplay(t *testing.T) {
	c, err := New("https://configured.invalid/v1/chat/completions", "synthetic")
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	req, err := c.request(ctx, []byte("{}"), true)
	if err != nil {
		t.Fatal(err)
	}
	defer req.Body.Close()
	if req.GetBody != nil || req.ContentLength != 2 || len(req.Header) != 3 ||
		req.Header.Get("Authorization") != "Bearer synthetic" || req.Header.Get("Accept") != "text/event-stream" ||
		req.Header.Get("Content-Type") != "application/json" || c.tr.Proxy != nil || c.tr.Protocols.HTTP2() {
		t.Fatal("unexpected replay, protocol, proxy or header policy")
	}
}

func TestPolicyAndNoSend(t *testing.T) {
	for _, endpoint := range []string{"", "/relative", "http://remote.invalid", "http://localhost", "ftp://127.0.0.1", "https://user@host", "https://host/?x=y", "https://host/#f"} {
		if _, err := New(endpoint, "synthetic"); err == nil {
			t.Fatal("accepted unsafe endpoint")
		}
	}
	for _, key := range []string{"", "a\r\nb", "a b"} {
		if _, err := New("https://configured.invalid", key); err == nil {
			t.Fatal("accepted unsafe credential")
		}
	}
	var received atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { received.Add(1) }))
	c, err := New(s.URL, "synthetic")
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	cancel()
	check := func(ctx context.Context, body []byte, cause error) {
		t.Helper()
		_, err := c.Post(ctx, body, false)
		var f *domain.Failure
		if !errors.As(err, &f) || !errors.Is(err, cause) || f.Evidence.Execution != domain.NotExecuted || f.Evidence.Cost != domain.NoCharge {
			t.Fatalf("missing pre-send evidence: %v", err)
		}
	}
	check(ctx, []byte("{}"), context.Canceled)
	ctx, cancel = context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	check(ctx, make([]byte, MaxRequestBytes+1), domain.PayloadTooLarge)
	s.Close()
	check(ctx, []byte("{}"), domain.UpstreamFailure)
	if received.Load() != 0 {
		t.Fatal("unexpected physical request")
	}
}

func TestHTTPSWithH2CapablePeer(t *testing.T) {
	var received atomic.Int32
	up := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	up.EnableHTTP2 = true
	up.StartTLS()
	defer up.Close()
	c, err := New(up.URL, "synthetic")
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseIdleConnections()
	roots := x509.NewCertPool()
	roots.AddCert(up.Certificate())
	c.tr.TLSClientConfig = &tls.Config{RootCAs: roots}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	resp, err := c.Post(ctx, []byte("{}"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.TLS == nil || len(resp.TLS.VerifiedChains) == 0 || resp.Proto != "HTTP/1.1" ||
		resp.TLS.NegotiatedProtocol == "h2" || received.Load() != 1 {
		t.Fatal("unexpected TLS protocol, trust or request count")
	}
	t.Logf("verified TLS %s ALPN=%q physical=%d", resp.Proto, resp.TLS.NegotiatedProtocol, received.Load())
}
