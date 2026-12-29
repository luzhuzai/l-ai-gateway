package phase2

import (
	"context"
	"crypto/tls"
	"errors"
	"net/http"
	"net/netip"
	"time"
)

// ListenLocal exposes exactly one control domain over TLS. It never shares
// the gateway, callback or public listener. No implicit listener or credentials.
func ListenLocal(ctx context.Context, d Domain, c Config, addr, cert, key string, checkOnly bool) error {
	if d != Ops && d != Console {
		return ErrConfiguration
	}
	h, err := Build(d, c)
	if err != nil || checkOnly {
		return err
	}
	ip, err := netip.ParseAddrPort(addr)
	if err != nil || !ip.Addr().IsLoopback() || ip.Port() == 0 || cert == "" || key == "" {
		return ErrConfiguration
	}
	srv := http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 8 * time.Second,
		WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16384, TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13}}
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServeTLS(cert, key) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		stop, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := srv.Shutdown(stop)
		if err != nil {
			_ = srv.Close()
		}
		if serveErr := <-done; !errors.Is(serveErr, http.ErrServerClosed) {
			return errors.Join(err, serveErr)
		}
		return err
	}
}
