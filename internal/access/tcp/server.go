// Package tcp runs the shared gateway handler over TLS HTTP/1.1 and HTTP/2.
package tcp

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/ports"
)

type Server struct {
	listener *listener
	http     *http.Server
}

var _ ports.Entrance = (*Server)(nil)

// New takes ownership of ln on success. Use GetCertificate for dynamic
// certificates so no per-client config can override TCP protocol selection.
func New(ln net.Listener, base *tls.Config, shared http.Handler, maxConnections int) (*Server, error) {
	if ln == nil || base == nil || shared == nil || maxConnections <= 0 || base.GetConfigForClient != nil ||
		(len(base.Certificates) == 0 && base.GetCertificate == nil) || (base.MaxVersion != 0 && base.MaxVersion < tls.VersionTLS12) {
		return nil, errors.New("tcp: invalid listener, TLS config, handler or connection limit")
	}
	cfg := base.Clone()
	cfg.MinVersion = max(cfg.MinVersion, tls.VersionTLS12)
	cfg.NextProtos = []string{"h2", "http/1.1"}
	var protocols http.Protocols
	protocols.SetHTTP1(true)
	protocols.SetHTTP2(true)
	return &Server{
		listener: &listener{Listener: ln, slots: make(chan struct{}, maxConnections), closed: make(chan struct{})},
		http: &http.Server{
			TLSConfig: cfg, Protocols: &protocols, Handler: shared,
			// A stream reset also needs the connection writer. Bound a stalled
			// socket independently of per-stream deadlines and idle SSE gaps.
			HTTP2:                        &http.HTTP2Config{WriteByteTimeout: 5 * time.Second},
			DisableGeneralOptionsHandler: true, // apply shared limits and auth to OPTIONS * too
			ReadHeaderTimeout:            5 * time.Second, ReadTimeout: 20 * time.Second,
			WriteTimeout: 125 * time.Second, IdleTimeout: 90 * time.Second, MaxHeaderBytes: 16 << 10,
			// net/http diagnostics may include untrusted handshakes or panic values.
			ErrorLog: log.New(io.Discard, "", 0),
		},
	}, nil
}

// Serve cancellation is a hard stop. For graceful drain call Shutdown first.
func (s *Server) Serve(ctx context.Context) error {
	defer s.listener.Close()
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		s.http.Close()
		close(done)
	})
	err := s.http.ServeTLS(s.listener, "", "")
	if !stop() {
		<-done
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	s.http.Close()
	return err
}

func (s *Server) Shutdown(ctx context.Context) error {
	err := s.http.Shutdown(ctx)
	s.listener.Close() // also covers shutdown before Serve
	if err != nil {
		s.http.Close()
	}
	return err
}

// Bound connections before any handshake goroutine or HTTP parsing starts.
// Closing the listener must also interrupt an Accept waiting for a slot.
type listener struct {
	net.Listener
	slots  chan struct{}
	closed chan struct{}
	once   sync.Once
}

func (l *listener) Accept() (net.Conn, error) {
	select {
	case <-l.closed:
		return nil, net.ErrClosed
	case l.slots <- struct{}{}:
	}
	conn, err := l.Listener.Accept()
	if err != nil {
		<-l.slots
		return nil, err
	}
	return &limitedConn{Conn: conn, release: sync.OnceFunc(func() { <-l.slots })}, nil
}

func (l *listener) Close() (err error) {
	l.once.Do(func() {
		close(l.closed)
		err = l.Listener.Close()
	})
	return err
}

type limitedConn struct {
	net.Conn
	release func()
}

func (c *limitedConn) Close() error {
	err := c.Conn.Close()
	c.release()
	return err
}
