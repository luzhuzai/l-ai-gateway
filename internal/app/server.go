package app

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/luzhuzai/l-ai-gateway/internal/access/tcp"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/observe"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
)

// Server owns its entrances and keeps storage open until all request
// owners (including detached, time-bounded finalizers) have returned.
type Server struct {
	entrances               []ports.Entrance
	close                   func()
	ready                   func(context.Context) bool
	business                http.Handler
	reload                  func([]byte) error
	diagnosticsAddr, h3Addr string

	mu      sync.Mutex
	running bool
	active  sync.WaitGroup
}

// New takes ownership of ln even if configuration fails.
func New(ctx context.Context, ln net.Listener, c Config) (*Server, error) {
	s := new(Server)
	success := false
	defer func() {
		if !success {
			ln.Close()
			if s.close != nil {
				s.close()
			}
		}
	}()
	cert, err := c.certificate()
	if err != nil || c.DatabaseURL == "" {
		return nil, domain.InvalidRequest
	}
	cfg, err := pgxpool.ParseConfig(c.DatabaseURL)
	if err != nil {
		return nil, domain.InvalidRequest
	}
	cfg.ConnConfig.ConnectTimeout = 3 * time.Second
	cfg.MaxConns = 16
	timer := new(observe.PoolTimer)
	cfg.ConnConfig.Tracer = timer
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, domain.Unavailable
	}
	s.close = pool.Close
	deps, release, err := c.taskDependencies(ctx, pool, c.taskPolicies())
	if err != nil {
		return nil, err
	}
	s.close = func() { release(); pool.Close() }
	timer.Monitor.Store(deps.monitor)
	s.reload = deps.reload
	s.diagnosticsAddr = deps.monitor.Addr()
	s.business, err = handler(deps)
	if err != nil {
		return nil, err
	}

	s.ready = func(parent context.Context) bool {
		now := deps.Clock.Now()
		if now.Before(cert.Leaf.NotBefore) || !now.Before(cert.Leaf.NotAfter) {
			return false
		}
		for _, key := range c.Keys {
			if c.Messages != nil && (key.Principal.Tenant != c.Messages.Tenant || key.Principal.Project != c.Messages.Project) {
				continue
			}
			if deps.Access.Keys.Active(key.Prefix, now) && key.ReadRequests {
				probe, stop := context.WithTimeout(parent, time.Second)
				defer stop()
				if checkLedger(probe, pool) != nil {
					return false
				}
				return c.readyUpstream(probe, deps, key.Principal)
			}
		}
		return false
	}
	if !s.ready(ctx) {
		return nil, errors.New("gateway dependencies not ready")
	}
	entrance, err := tcp.New(ln, &tls.Config{Certificates: []tls.Certificate{cert}}, s, 256)
	if err != nil {
		return nil, err
	}
	s.entrances = []ports.Entrance{entrance}
	h3, err := newH3(s, deps)
	if err != nil {
		return nil, err
	}
	if h3 != nil {
		s.entrances = append(s.entrances, h3)
		s.h3Addr = h3.Addr().String()
	}
	success = true
	return s, nil
}

// ReloadPolicy is a trusted in-process operation. Transport, credentials
// and admission limits remain startup settings. No data-plane admin routes.
func (s *Server) ReloadPolicy(data []byte) error {
	if s.reload == nil {
		return domain.InvalidRequest
	}
	return s.reload(data)
}

func (s *Server) DiagnosticsAddr() string { return s.diagnosticsAddr }
func (s *Server) H3Addr() string          { return s.h3Addr }

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	if !s.running {
		s.mu.Unlock()
		http.Error(w, "not ready", 503)
		return
	}
	s.active.Add(1)
	s.mu.Unlock()
	defer s.active.Done()
	switch r.URL.Path {
	case "/livez", "/readyz":
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.WriteHeader(405)
			return
		}
		if r.URL.Path == "/readyz" && !s.ready(r.Context()) {
			http.Error(w, "not ready", 503)
			return
		}
		w.WriteHeader(200)
	default:
		s.business.ServeHTTP(w, r)
	}
}

func (s *Server) Serve(ctx context.Context) error {
	defer s.close()
	run, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, len(s.entrances))
	s.mu.Lock()
	for _, e := range s.entrances {
		go func() { done <- e.Serve(run) }()
	}
	s.running = true
	s.mu.Unlock()
	var result error
	remaining := len(s.entrances)
	select {
	case <-ctx.Done():
	case err := <-done:
		remaining--
		result = errors.Join(errors.New("entrance stopped"), err)
	}
	s.mu.Lock()
	s.running = false
	s.mu.Unlock()
	drain, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	shutdown := make(chan error, len(s.entrances))
	for _, e := range s.entrances {
		go func() { shutdown <- e.Shutdown(drain) }()
	}
	for range s.entrances {
		result = errors.Join(result, <-shutdown)
	}
	cancel()
	for range remaining {
		result = errors.Join(result, <-done)
	}
	s.active.Wait()
	return result
}
