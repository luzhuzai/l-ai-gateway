// Package h3 serves the gateway's shared HTTP handler over LQUIC.
package h3

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"time"

	lquic "github.com/luzhuzai/LQUIC"
	"github.com/luzhuzai/LQUIC/http3"
	"github.com/luzhuzai/LQUIC/server"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
)

type Server struct {
	server   *http3.Server
	endpoint *server.Server
}

var _ ports.Entrance = (*Server)(nil)

// New binds UDP before the gateway declares readiness. The caller must
// Shutdown even if Serve has not yet started.
func New(addr string, base *tls.Config, shared http.Handler, maxActive int) (*Server, error) {
	if _, err := netip.ParseAddrPort(addr); err != nil || base == nil || shared == nil || maxActive <= 0 ||
		base.GetConfigForClient != nil || (len(base.Certificates) == 0 && base.GetCertificate == nil) ||
		(base.MaxVersion != 0 && base.MaxVersion < tls.VersionTLS13) {
		return nil, errors.New("h3: invalid UDP address, TLS config, handler or request limit")
	}
	q := &lquic.QUICConfig{
		HandshakeTimeout: 5 * time.Second,
		MaxIdleTimeout:   90 * time.Second,
	}
	// NewServer clones the TLS config and selects only ALPN h3.
	h := http3.NewServer(http3.RejectEarlyData(emptyGET(shared)), base, q)
	h.TLSConfig.MinVersion = tls.VersionTLS13
	h.MaxConcurrentRequests = maxActive
	h.SettingsTimeout = 5 * time.Second
	h.ReadHeaderTimeout = 5 * time.Second
	h.ReadBodyTimeout = 15 * time.Second
	// This clock starts at dispatch, before first content. The shared sink
	// refreshes a separate five-second deadline for each frame and flush.
	h.WriteTimeout = 125 * time.Second
	// No dynamic table for incoming fields. NeverIndex governs our encoder.
	h.QPACK = &http3.QPACKConfig{MaxFieldSectionSize: 16 << 10, NeverIndex: []string{"idempotency-key"}}

	// Leave Enable0RTT off and EarlyDataPolicy nil, including on resumption.
	ep, err := server.New(server.Config{Addr: addr, TLSConfig: h.TLSConfig, QUICConfig: q, MaxConnections: 256})
	if err != nil {
		return nil, err
	}
	if err := ep.Start(); err != nil {
		return nil, err
	}
	return &Server{server: h, endpoint: ep}, nil
}

func (s *Server) Addr() net.Addr { return s.endpoint.Addr() }

// LQUIC reports -1 for a GET without Content-Length, even with FIN.
// Match net/http only on confirmed EOF. Never hide DATA or read past
// one byte to decide whether the shared no-body checks should apply.
func emptyGET(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.ContentLength < 0 {
			var b [1]byte
			if _, err := io.ReadFull(r.Body, b[:]); err == io.EOF {
				r.ContentLength = 0
				r.Body = http.NoBody
			} else if err != nil {
				// A failed read cannot establish a bodyless request.
				panic(http.ErrAbortHandler)
			}
		}
		next.ServeHTTP(w, r)
	})
}

// Serve cancellation is a hard stop. Shutdown interrupts Accept before
// the last stream is acknowledged, so Serve must not close UDP on GOAWAY.
func (s *Server) Serve(ctx context.Context) error {
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		s.server.Close()
		s.endpoint.Close() // cancellation may race attachment in Serve
		close(done)
	})
	err := s.server.Serve(s.endpoint)
	if !stop() {
		<-done
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return errors.Join(err, s.server.Close(), s.endpoint.Close())
}

func (s *Server) Shutdown(ctx context.Context) error {
	err := s.server.Shutdown(ctx)
	// A timed-out Shutdown leaves connections live. Close also covers
	// a pre-bound endpoint that Serve has not attached yet.
	return errors.Join(err, s.endpoint.Close())
}
