// Package testprovider runs a loopback-only Chat fixture for adapter tests.
// Each server has one immutable scenario. There is no HTTP control surface.
package testprovider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/ports"
)

const chatPath = "/v1/chat/completions"

type Config struct {
	Listen     string // numeric loopback host:port, default 127.0.0.1:0
	Seed       uint64
	Events     int // number of content deltas, default 200
	FirstDelay time.Duration
	Interval   time.Duration
	Role       bool // empty assistant frame before the first delay
	OmitUsage  bool
	Framing    string // SSE only: "", "split" (inside UTF-8), "merge" (pairs)
	Fault      string // "", disconnect-before, disconnect-after, oversize, 307, 308, 429
	Clock      ports.Clock
	// Observe runs synchronously at receipt and sender exit. It must be
	// concurrency-safe, return promptly and never call Close.
	Observe func(Evidence)
}

// Evidence contains only server-assigned metadata. Sent counts fully flushed
// content deltas (one message for JSON), not client reads or billable tokens.
type Evidence struct {
	Number         uint64    `json:"number"`
	ReceivedAt     time.Time `json:"received_at"`
	FirstContentAt time.Time `json:"first_content_at,omitzero"`
	FinishedAt     time.Time `json:"finished_at,omitzero"`
	Sent           int       `json:"sent"`
	Outcome        string    `json:"outcome"`
}

type Server struct {
	URL string // base URL, append /v1/chat/completions

	cfg      Config
	http     *http.Server
	received atomic.Uint64
	cancel   context.CancelCauseFunc
	conns    sync.WaitGroup
	done     chan struct{}
	serveErr error
}

func Start(cfg Config) (*Server, error) {
	if cfg.Listen == "" {
		cfg.Listen = "127.0.0.1:0"
	}
	addr, err := netip.ParseAddrPort(cfg.Listen)
	if err != nil || !addr.Addr().IsLoopback() || addr.Addr().Zone() != "" {
		return nil, errors.New("listen requires a literal loopback address and port")
	}
	if cfg.Clock == nil {
		cfg.Clock = ports.WallClock{}
	}
	if cfg.Events == 0 {
		cfg.Events = 200
	}
	if cfg.Events < 1 || cfg.Events > 4096 || cfg.FirstDelay < 0 || cfg.Interval < 0 {
		return nil, errors.New("invalid event count or delay")
	}
	switch cfg.Framing {
	case "", "split", "merge":
	default:
		return nil, errors.New("invalid SSE framing")
	}
	switch cfg.Fault {
	case "", "disconnect-before", "disconnect-after", "oversize", "307", "308", "429":
	default:
		return nil, errors.New("invalid fault")
	}

	ln, err := net.ListenTCP("tcp", net.TCPAddrFromAddrPort(addr))
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	s := &Server{URL: "http://" + ln.Addr().String(), cfg: cfg, cancel: cancel, done: make(chan struct{})}
	s.http = &http.Server{
		Handler:           http.HandlerFunc(s.handle),
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          log.New(io.Discard, "", 0),
		ConnState: func(_ net.Conn, state http.ConnState) {
			switch state {
			case http.StateNew:
				s.conns.Add(1)
			case http.StateClosed:
				s.conns.Done()
			}
		},
	}
	go func() {
		defer close(s.done)
		s.serveErr = s.http.Serve(ln)
	}()
	return s, nil
}

// Received counts physical Chat POSTs including interrupted and invalid bodies.
func (s *Server) Received() uint64 { return s.received.Load() }

// Done closes when the accept loop stops. Call Close to join the handlers.
func (s *Server) Done() <-chan struct{} { return s.done }

func (s *Server) Close() error {
	s.cancel(http.ErrServerClosed)
	err := s.http.Close()
	<-s.done // no further StateNew callbacks
	s.conns.Wait()
	if !errors.Is(s.serveErr, http.ErrServerClosed) {
		return errors.Join(err, s.serveErr)
	}
	return err
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != chatPath || r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	e := Evidence{Number: s.received.Add(1), ReceivedAt: s.cfg.Clock.Now(), Outcome: "received"}
	if s.cfg.Observe != nil {
		s.cfg.Observe(e)
	}
	w.Header().Set("X-Request-Id", "fake-"+strconv.FormatUint(e.Number, 10))
	outcome, err := s.respond(w, r, &e)
	if err != nil {
		switch context.Cause(r.Context()) {
		case http.ErrServerClosed:
			outcome = "shutdown"
		case context.Canceled:
			outcome = "cancelled"
		default:
			outcome = "io-error"
		}
	}
	if s.cfg.Observe != nil {
		e.Outcome, e.FinishedAt = outcome, s.cfg.Clock.Now()
		s.cfg.Observe(e)
	}
	// net/http omits both the implicit 200 and the terminating zero chunk.
	if err != nil || outcome == "disconnect-before" || outcome == "disconnect-after" {
		panic(http.ErrAbortHandler)
	}
}

func (s *Server) respond(w http.ResponseWriter, r *http.Request, e *Evidence) (string, error) {
	// Reading an Expect: 100-continue body would send a provisional response.
	// Abort without reading and prevent net/http from waiting for that body
	// when it drains the request on close.
	if s.cfg.Fault == "disconnect-before" && r.Header.Get("Expect") != "" {
		return s.cfg.Fault, http.NewResponseController(w).SetReadDeadline(time.Now())
	}
	// Read through EOF so net/http can detect client disconnects while the
	// sender is waiting. Only the standard stream switch affects output.
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil && r.Context().Err() != nil {
		return "", err
	}
	var req *struct {
		Stream bool `json:"stream"`
	}
	if err != nil || json.Unmarshal(body, &req) != nil || req == nil {
		status := http.StatusBadRequest
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			status = http.StatusRequestEntityTooLarge
		}
		w.WriteHeader(status)
		return "invalid", nil
	}

	cfg := s.cfg
	switch cfg.Fault {
	case "disconnect-before":
		return cfg.Fault, nil
	case "307", "308":
		// Keep even an erroneously followed redirect on this counted endpoint.
		w.Header().Set("Location", s.URL+chatPath)
		status, _ := strconv.Atoi(cfg.Fault)
		w.WriteHeader(status)
		return cfg.Fault, nil
	case "429":
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusTooManyRequests)
		_, err := io.WriteString(w, `{"error":{"type":"rate_limit_error","code":"rate_limited","message":"rate limited"}}`)
		return cfg.Fault, err
	}

	out := sender{ctx: r.Context(), cfg: cfg, w: w, evidence: e}
	if err := out.send(req.Stream); err != nil {
		return "", err
	}
	if cfg.Fault == "disconnect-after" {
		return cfg.Fault, nil
	}
	return "complete", nil
}
