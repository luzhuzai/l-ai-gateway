package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/access/common"
	"github.com/luzhuzai/l-ai-gateway/internal/access/h3"
	"github.com/luzhuzai/l-ai-gateway/internal/access/tcp"
	"github.com/luzhuzai/l-ai-gateway/internal/app"
	"github.com/luzhuzai/l-ai-gateway/internal/auth"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/quic-go/quic-go"
	qh3 "github.com/quic-go/quic-go/http3"
)

func labIP(ip netip.Addr) bool { return ip.Is4() && (ip.IsLoopback() || ip.IsPrivate()) }

func certificate(ip netip.Addr) (tls.Certificate, error) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	cert := &x509.Certificate{
		SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(48 * time.Hour),
		IPAddresses: []net.IP{ip.AsSlice()}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, pub, key)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, err
}

func setupHandler(ctx context.Context, db *database, upstream string, n, events int) (http.Handler, func(), []string, error) {
	c := app.Config{Authority: "bench.invalid", UpstreamAddr: upstream, UpstreamKey: "fixture-only", FixtureEvents: int64(events), HMACKey: make([]byte, 32)}
	rand.Read(c.HMACKey)
	var keys []auth.Key
	var tokens []string
	for i := range n {
		prefix := fmt.Sprintf("bench-%d", i)
		token, err := auth.Issue(prefix)
		if err != nil {
			return nil, nil, nil, err
		}
		tokens = append(tokens, token)
		sum := sha256.Sum256([]byte(token))
		id := func(k int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", 3*i+k) }
		principal := domain.Principal{Tenant: domain.TenantID(id(1)), Project: domain.ProjectID(id(2)), ID: domain.PrincipalID(id(3))}
		until := time.Now().Add(48 * time.Hour)
		c.Keys = append(c.Keys, app.Grant{Prefix: prefix, Digest: sum[:], Principal: principal, ReadRequests: true, ExpiresAt: until})
		keys = append(keys, auth.Key{Prefix: prefix, Digest: sum, Principal: principal, Models: []string{"chat-standard"}, MaxCompletionTokens: 1024, ExpiresAt: until})
	}
	if db != nil {
		if err := db.fund(ctx, c.Keys); err != nil {
			return nil, nil, nil, err
		}
		diagnostic, err := db.diag.config()
		if err != nil {
			return nil, nil, nil, err
		}
		c.Observability = diagnostic
		h, release, err := app.NewTaskHandler(ctx, c, db.pool, nil)
		return h, release, tokens, err
	}
	// Transport-only smoke uses the real auth/parser and a fixed synthetic
	// destination. Never forward credentials, headers or submitted text.
	store, err := auth.NewStore(keys)
	if err != nil {
		return nil, nil, nil, err
	}
	tr := &http.Transport{MaxConnsPerHost: 128, MaxIdleConnsPerHost: 128, IdleConnTimeout: 30 * time.Second}
	limits := common.DefaultLimits()
	limits.MaxActive = 128
	h, err := common.NewHandler(common.Config{Authority: c.Authority, Keys: store, HMACKey: c.HMACKey, Limits: limits}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		in, ok := common.Chat(r.Context())
		if !ok || !in.Required.Stream {
			w.WriteHeader(400)
			return
		}
		req, err := http.NewRequestWithContext(r.Context(), "POST", "http://"+upstream+"/v1/chat/completions", strings.NewReader(`{"stream":true}`))
		if err != nil {
			w.WriteHeader(500)
			return
		}
		req.GetBody = nil
		resp, err := tr.RoundTrip(req)
		if err != nil {
			w.WriteHeader(502)
			return
		}
		defer resp.Body.Close()
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(resp.StatusCode)
		rc := http.NewResponseController(w)
		var buf [4096]byte
		for {
			n, err := resp.Body.Read(buf[:])
			if n > 0 {
				if rc.SetWriteDeadline(time.Now().Add(5*time.Second)) != nil {
					return
				}
				if _, e := w.Write(buf[:n]); e != nil || rc.Flush() != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}))
	return h, tr.CloseIdleConnections, tokens, err
}

type queueStats struct {
	Arrivals, Queued, Abandoned, BadProtocol, Active, Peak int
	Wait                                                   time.Duration
	ALPN                                                   string
}

// A separately timed admission gate, before common's combined admission and
// parsing stage. This counts real waiting for a slot, never handler runtime.
type gate struct {
	shared   http.Handler
	slots    chan struct{}
	mu       sync.Mutex
	stats    queueStats
	start    time.Time
	limit    int
	arrivals map[string]time.Duration
}

func (g *gate) begin(limit int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.arrivals = make(map[string]time.Duration, limit)
	g.limit = limit
	g.start = time.Now()
}

// Bind the entry timestamp to the ID returned by the shared handler, not
// completion order. Repeated IDs and absent evidence must not earn credit.
func (g *gate) collect(rows []sample) queueStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	for i := range rows {
		row := &rows[i]
		row.GatewayArrival = nil
		if elapsed, ok := g.arrivals[row.RequestID]; ok && elapsed >= 0 {
			row.GatewayArrival = &elapsed
			delete(g.arrivals, row.RequestID)
		}
	}
	s := g.stats
	if s.Active == 0 {
		g.arrivals = nil
		g.stats = queueStats{}
	}
	return s
}

func (g *gate) snapshot() queueStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}

func (g *gate) entry(authority *string, protocol string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		arrived := time.Now()
		g.mu.Lock()
		g.stats.Arrivals++
		if r.Host != *authority || r.TLS == nil || r.TLS.NegotiatedProtocol != protocol || r.ProtoMajor != int(protocol[1]-'0') {
			g.stats.BadProtocol++
			g.mu.Unlock()
			w.WriteHeader(400)
			return
		}
		g.stats.ALPN = r.TLS.NegotiatedProtocol
		g.stats.Active++
		g.stats.Peak = max(g.stats.Active, g.stats.Peak)
		g.mu.Unlock()
		defer func() {
			id := w.Header().Get("X-Request-Id")
			g.mu.Lock()
			defer g.mu.Unlock()
			g.stats.Active--
			if id != "" && g.arrivals != nil {
				if _, duplicate := g.arrivals[id]; duplicate {
					g.arrivals[id] = -1
				} else if len(g.arrivals) < g.limit {
					g.arrivals[id] = arrived.Sub(g.start)
				}
			}
		}()
		select {
		case g.slots <- struct{}{}:
		default:
			start := time.Now()
			timer := time.NewTimer(time.Second)
			defer timer.Stop()
			got := false
			select {
			case g.slots <- struct{}{}:
				got = true
			case <-r.Context().Done():
			case <-timer.C:
			}
			g.mu.Lock()
			g.stats.Queued++
			g.stats.Wait += time.Since(start)
			if !got {
				g.stats.Abandoned++
			}
			g.mu.Unlock()
			if !got {
				w.WriteHeader(429)
				return
			}
		}
		defer func() { <-g.slots }()
		// The SDK dials distinct ports. Validate each exact authority above,
		// then map only those listeners to the shared fixture's authority.
		r.Host = "bench.invalid"
		g.shared.ServeHTTP(w, r)
	})
}

type endpoint struct {
	addr     string
	shutdown func(context.Context) error
	done     chan error
	cancel   context.CancelFunc
	socket   io.Closer
}

func (g *gate) listen(ctx context.Context, bind, path string, pair tls.Certificate) (*endpoint, error) {
	base := &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS13}
	addr := net.JoinHostPort(bind, "0")
	e := &endpoint{done: make(chan error, 1)}
	var entrance ports.Entrance
	switch path {
	case "h2":
		ln, err := net.Listen("tcp4", addr)
		if err != nil {
			return nil, err
		}
		e.addr = ln.Addr().String()
		entrance, err = tcp.New(ln, base, g.entry(&e.addr, "h2"), 256)
		if err != nil {
			ln.Close()
			return nil, err
		}
	case "lquic":
		server, err := h3.New(addr, base, g.entry(&e.addr, "h3"), 256)
		if err != nil {
			return nil, err
		}
		e.addr = server.Addr().String()
		entrance = server
	case "quic-go":
		sock, err := net.ListenPacket("udp4", addr)
		if err != nil {
			return nil, err
		}
		e.socket = sock
		e.addr = sock.LocalAddr().String()
		server := &qh3.Server{
			TLSConfig: base, Handler: g.entry(&e.addr, "h3"), MaxHeaderBytes: 16 << 10, IdleTimeout: 90 * time.Second,
			QUICConfig: &quic.Config{Allow0RTT: false, MaxIncomingStreams: 256, HandshakeIdleTimeout: 5 * time.Second, MaxIdleTimeout: 90 * time.Second},
		}
		e.shutdown = server.Shutdown
		e.cancel = func() { _ = server.Close() }
		go func() { e.done <- server.Serve(sock) }()
		return e, nil
	default:
		return nil, errors.New("unknown path")
	}
	run, cancel := context.WithCancel(ctx)
	e.shutdown = entrance.Shutdown
	e.cancel = cancel
	go func() { e.done <- entrance.Serve(run) }()
	return e, nil
}

func (e *endpoint) close() error {
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	err := e.shutdown(ctx)
	e.cancel()
	if e.socket != nil {
		err = errors.Join(err, e.socket.Close())
	}
	select {
	case serveErr := <-e.done:
		if !errors.Is(serveErr, http.ErrServerClosed) {
			err = errors.Join(err, serveErr)
		}
	case <-ctx.Done():
		return errors.Join(ctx.Err(), err)
	}
	return err
}
