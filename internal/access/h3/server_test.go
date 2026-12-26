package h3

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"slices"
	"testing"
	"time"
)

func TestServerLimits(t *testing.T) {
	base := &tls.Config{NextProtos: []string{"h2"}, GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return nil, nil }}
	s, err := New("127.0.0.1:0", base, http.NotFoundHandler(), 7)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown(t.Context())
	h := s.server
	if h.TLSConfig == base || !slices.Equal(base.NextProtos, []string{"h2"}) || !slices.Equal(h.TLSConfig.NextProtos, []string{"h3"}) || h.TLSConfig.MinVersion != tls.VersionTLS13 {
		t.Fatal("TLS and ALPN must be isolated from TCP")
	}
	if h.MaxConcurrentRequests != 7 || h.QPACK.MaxFieldSectionSize != 16<<10 || h.ReadHeaderTimeout != 5*time.Second || h.ReadBodyTimeout != 15*time.Second || h.WriteTimeout != 125*time.Second ||
		h.QUICConfig.MaxIdleTimeout != 90*time.Second || h.QPACK.MaxTableCapacity != 0 || !slices.Contains(h.QPACK.NeverIndex, "idempotency-key") {
		t.Fatal("wrong H3 limits")
	}
}

func TestInvalidConfig(t *testing.T) {
	base := &tls.Config{Certificates: []tls.Certificate{{}}}
	badTLS := base.Clone()
	badTLS.MaxVersion = tls.VersionTLS12
	override := base.Clone()
	override.GetConfigForClient = func(*tls.ClientHelloInfo) (*tls.Config, error) { return base, nil }
	for _, tc := range []struct {
		cfg *tls.Config
		n   int
	}{{base, 0}, {base, -1}, {nil, 1}, {&tls.Config{}, 1}, {badTLS, 1}, {override, 1}} {
		if s, err := New("127.0.0.1:0", tc.cfg, http.NotFoundHandler(), tc.n); err == nil {
			s.Shutdown(t.Context())
			t.Error("invalid config accepted")
		}
	}
}

func TestStopBeforeServe(t *testing.T) {
	for _, graceful := range []bool{true, false} {
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		s, err := New("127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{{}}}, http.NotFoundHandler(), 1)
		if err != nil {
			t.Fatal(err)
		}
		addr := s.Addr().String()
		run, stop := context.WithCancel(ctx)
		defer stop()
		if graceful {
			if err := s.Shutdown(ctx); err != nil {
				t.Fatal(err)
			}
		} else {
			stop()
		}
		done := make(chan error, 1)
		go func() { done <- s.Serve(run) }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal("Serve did not stop")
		}
		reused, err := net.ListenPacket("udp", addr)
		if err != nil {
			t.Fatal(err)
		}
		reused.Close()
	}
}
