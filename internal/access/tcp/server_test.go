package tcp_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/access/tcp"
)

func TestTLSAndDrain(t *testing.T) {
	// Reuse the standard library's loopback certificate with explicit trust.
	fixture := httptest.NewTLSServer(http.NotFoundHandler())
	fixture.Close()
	roots := x509.NewCertPool()
	roots.AddCert(fixture.Certificate())
	base := fixture.TLS.Clone()
	base.NextProtos = []string{"h3"}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || !(r.ProtoMajor == 2 && r.TLS.NegotiatedProtocol == "h2") && !(r.ProtoMajor == 1 && r.TLS.NegotiatedProtocol == "http/1.1") {
			t.Error("wrong server protocol")
		}
		w.WriteHeader(204)
	})
	s, err := tcp.New(ln, base, h, 2)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx) }()
	for _, alpn := range []string{"http/1.1", "h2"} {
		var protocols http.Protocols
		protocols.SetHTTP1(alpn == "http/1.1")
		protocols.SetHTTP2(alpn == "h2")
		tr := &http.Transport{Protocols: &protocols, TLSClientConfig: &tls.Config{RootCAs: roots, NextProtos: []string{alpn}}}
		defer tr.CloseIdleConnections()
		req, err := http.NewRequestWithContext(ctx, "GET", "https://"+ln.Addr().String()+"/", nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := tr.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		_, err = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != 204 || resp.TLS.NegotiatedProtocol != alpn || len(resp.TLS.VerifiedChains) == 0 {
			t.Fatalf("TLS failed for %s", alpn)
		}
		t.Logf("verified ALPN %s", resp.TLS.NegotiatedProtocol)
	}
	if !slices.Equal(base.NextProtos, []string{"h3"}) {
		t.Error("shared config mutated")
	}
	if err := s.Shutdown(ctx); err != nil {
		t.Fatal(err)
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
