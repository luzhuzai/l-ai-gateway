//go:build rehearsal_integration

package rehearsal

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/access/h3"
	"github.com/luzhuzai/l-ai-gateway/internal/app"
	"github.com/luzhuzai/l-ai-gateway/internal/auth"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/testclock"
	"github.com/luzhuzai/l-ai-gateway/internal/testprovider"
	sdk "github.com/luzhuzai/l-ai-gateway/sdk/go"
)

const (
	tenant  = "00000000-0000-4000-8000-000000000001"
	project = "00000000-0000-4000-8000-000000000002"
	other   = "00000000-0000-4000-8000-000000000003"
	subject = "00000000-0000-4000-8000-000000000004"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wait[T any](t *testing.T, ctx context.Context, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-ctx.Done():
		t.Fatal("barrier timed out")
	}
	panic("unreachable")
}

type barrier struct {
	*testclock.Clock
	armed chan struct{}
}

func (b *barrier) NewTimer(d time.Duration) ports.Timer {
	timer := b.Clock.NewTimer(d)
	select {
	case b.armed <- struct{}{}:
	default:
	}
	return timer
}

type fixture struct {
	*cluster
	ctx               context.Context
	clock             *barrier
	up                *testprovider.Server
	exits             chan testprovider.Evidence
	gateway           *app.Server
	udp               *h3.Server
	address, advert   string
	h2, quic, foreign *sdk.Client
	probes            *http.Transport
	h3Open, freeze    atomic.Bool
	watchOnce         sync.Once
	settlementLog     *slog.Logger
	reviewMu          sync.Mutex // serializes a new stop with the final review check
	generation        uint64
	posts             [4]atomic.Int32
	cache, preferH3   bool
}

func (f *fixture) stopPaid() {
	f.reviewMu.Lock()
	defer f.reviewMu.Unlock()
	f.freeze.Store(true)
	f.generation++
}

// Finish and the later delivery supplement have separate synchronous
// failure signals. Each serial fixture owns the process logger until teardown.
// Ignore HTTP/SSE text and retain no records.
type settlementEvents struct {
	slog.Handler
	stopPaid func()
}

func (settlementEvents) Enabled(_ context.Context, level slog.Level) bool {
	return level == slog.LevelInfo || level == slog.LevelError
}

func (h settlementEvents) Handle(_ context.Context, r slog.Record) error {
	switch {
	case r.Level == slog.LevelError && r.Message == "delivery record unconfirmed":
		// Finish already succeeded. Invalidate the review without retrying it.
		h.stopPaid()
	case r.Level == slog.LevelInfo && r.Message == "gateway.attempt":
		r.Attrs(func(a slog.Attr) bool {
			if a.Key == "result" && a.Value.Equal(slog.StringValue("unconfirmed")) {
				h.stopPaid()
				return false
			}
			return true
		})
	}
	return nil
}

func (f *fixture) watchSettlements() {
	// Attach before the first paid request, preserving any independent
	// observer installed during setup. Losing the observer closes admission.
	f.watchOnce.Do(func() {
		events := settlementEvents{slog.DiscardHandler, f.stopPaid}
		f.settlementLog = slog.New(slog.NewMultiHandler(events, slog.Default().Handler()))
		slog.SetDefault(f.settlementLog)
	})
	if slog.Default() != f.settlementLog {
		f.stopPaid()
	}
}

// A blocked ledger lookup can surface as 503 (PG timeout) or 504 (gateway
// deadline). Freeze before forwarding either status. Preserve stream controls.
type admissionResponse struct {
	http.ResponseWriter
	stopPaid func()
}

func (w admissionResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w admissionResponse) WriteHeader(status int) {
	if status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout {
		w.stopPaid()
	}
	w.ResponseWriter.WriteHeader(status)
}

// Exercise the real application with an external admission policy on both
// entrances. No control endpoints or dynamic H3 flags are added to the app.
func (f *fixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h3Open := f.h3Open.Load()
	chat := r.Method == "POST" && r.URL.Path == "/v1/chat/completions"
	if chat && (r.ProtoMajor == 2 || r.ProtoMajor == 3) {
		f.posts[r.ProtoMajor].Add(1)
		f.watchSettlements()
	}
	if r.ProtoMajor == 2 {
		if h3Open {
			w.Header().Set("Alt-Svc", f.advert)
		} else {
			w.Header().Set("Alt-Svc", "clear")
		}
	}
	if r.ProtoMajor != 2 && !(r.ProtoMajor == 3 && h3Open) || chat && f.freeze.Load() {
		id, err := identity.NewID()
		if err != nil {
			panic(http.ErrAbortHandler)
		}
		w.Header().Set("X-Request-Id", id)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(503)
		_, _ = fmt.Fprintf(w, `{"error":{"type":"gateway_error","code":"unavailable","message":"Unavailable","request_id":"%s"}}`, id)
		return
	}
	// A stale H3 selection rejected above says nothing about the ledger.
	if chat || r.URL.Path == "/readyz" || strings.HasPrefix(r.URL.Path, "/gw/v1/requests/") {
		w = admissionResponse{w, f.stopPaid}
	}
	f.gateway.ServeHTTP(w, r)
}

func (f *fixture) ingress(t *testing.T, h2, h3 int32) {
	t.Helper()
	a, b := f.posts[2].Load(), f.posts[3].Load()
	if a != h2 || b != h3 {
		t.Fatalf("NO-GO: entrance POSTs h2=%d h3=%d want %d/%d", a, b, h2, h3)
	}
	t.Logf("entrance POSTs including rejections h2=%d h3=%d", a, b)
}

func start(t *testing.T, blockedUDP bool) *fixture {
	t.Helper()
	return startWithStatementTimeout(t, blockedUDP, 0)
}

func startWithStatementTimeout(t *testing.T, blockedUDP bool, statementTimeout time.Duration) *fixture {
	t.Helper()
	old := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	t.Cleanup(func() { slog.SetDefault(old) })
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	t.Cleanup(cancel)
	f := &fixture{cluster: privateDB(t), ctx: ctx, clock: &barrier{testclock.New(time.Unix(100, 0)), make(chan struct{}, 4)}, exits: make(chan testprovider.Evidence, 8)}
	var err error
	f.up, err = testprovider.Start(testprovider.Config{Seed: 31, Events: 2, Interval: time.Hour, Clock: f.clock, Observe: func(e testprovider.Evidence) {
		if e.Outcome != "received" {
			select {
			case f.exits <- e:
			default:
			}
		}
	}})
	check(t, err)
	t.Cleanup(func() { check(t, f.up.Close()) })
	secondary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("unexpected second deployment call")
		w.WriteHeader(503)
	}))
	t.Cleanup(secondary.Close)

	// Pair TCP and UDP before a single paid operation can be created.
	var front *httptest.Server
	var drop net.PacketConn
	for i := 0; ; i++ {
		front = httptest.NewUnstartedServer(f)
		front.EnableHTTP2 = true
		front.StartTLS()
		f.address = front.Listener.Addr().String()
		if blockedUDP {
			drop, err = net.ListenPacket("udp", f.address)
		} else {
			f.udp, err = h3.New(f.address, front.TLS, f, 16)
		}
		if err == nil {
			break
		}
		front.Close()
		if i >= 7 || !errors.Is(err, syscall.EADDRINUSE) {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		tcp, err := net.Listen("tcp", f.address)
		check(t, err)
		check(t, tcp.Close())
		udp, err := net.ListenPacket("udp", f.address)
		check(t, err)
		check(t, udp.Close())
		if f.db != nil {
			var sessions, locks int
			check(t, f.db.QueryRow(ctx, `SELECT
(SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND pid<>pg_backend_pid() AND backend_type='client backend'),
(SELECT count(*) FROM pg_locks WHERE locktype='advisory')`).Scan(&sessions, &locks))
			if sessions != 0 || locks != 0 {
				t.Errorf("sessions=%d locks=%d after drain", sessions, locks)
			}
			t.Logf("TCP/UDP released, additional sessions=%d advisory locks=%d", sessions, locks)
		}
	})
	t.Cleanup(front.Close)
	if drop != nil {
		t.Cleanup(func() { check(t, drop.Close()) })
	}
	_, port, _ := net.SplitHostPort(f.address)
	f.advert = fmt.Sprintf(`h3=":%s"; ma=300`, port)
	roots := x509.NewCertPool()
	roots.AddCert(front.Certificate())
	f.probes = &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}, ForceAttemptHTTP2: true}
	t.Cleanup(f.probes.CloseIdleConnections)
	// The app's private TCP listener is only used for startup. The public
	// test authority is the paired listener above. Never inherit an H3 bind.
	t.Setenv("GATEWAY_H3_LISTEN", "")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	check(t, err)
	dir := t.TempDir()
	write := func(name, kind string, b []byte) string {
		path := dir + "/" + name
		check(t, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: b}), 0600))
		return path
	}
	cert := front.TLS.Certificates[0]
	key, err := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	check(t, err)
	secret := func(label string) string {
		s, err := auth.Issue(label)
		check(t, err)
		return s
	}
	cfg := app.Config{Authority: f.address, DatabaseURL: f.dsn + " role=gateway", HMACKey: make([]byte, 32),
		CertFile: write("cert", "CERTIFICATE", cert.Certificate[0]), KeyFile: write("key", "PRIVATE KEY", key),
		UpstreamAddr: strings.TrimPrefix(f.up.URL, "http://"), UpstreamKey: secret("provider"), FixtureEvents: 2,
		Messages: &app.MessagesConfig{Tenant: tenant, Project: project, Addr: secondary.Listener.Addr().String(),
			APIKey: secret("secondary"), Policy: []byte(file(t, "testdata/anthropic/policy.json")),
			FixedModel: "fake-text-a", ValidUntil: time.Now().Add(time.Hour)}}
	if statementTimeout > 0 {
		cfg.DatabaseURL += fmt.Sprintf(" statement_timeout=%d", statementTimeout.Milliseconds())
	}
	rand.Read(cfg.HMACKey)
	grant := func(prefix string, id domain.TenantID) string {
		token := secret(prefix)
		digest := sha256.Sum256([]byte(token))
		cfg.Keys = append(cfg.Keys, app.Grant{Prefix: prefix, Digest: digest[:], ReadRequests: true, ExpiresAt: time.Now().Add(time.Hour),
			Principal: domain.Principal{Tenant: id, Project: project, ID: subject}})
		return token
	}
	owner, foreign := grant("owner", tenant), grant("other", other)
	f.gateway, err = app.New(ctx, ln, cfg)
	check(t, err)
	run, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- f.gateway.Serve(run) }()
	t.Cleanup(func() {
		stop()
		timeout, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		check(t, wait(t, timeout, done))
	})
	if f.udp != nil {
		end := make(chan error, 1)
		go func() { end <- f.udp.Serve(run) }()
		t.Cleanup(func() {
			timeout, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer cancel()
			check(t, f.udp.Shutdown(timeout))
			check(t, wait(t, timeout, end))
		})
	}
	client := func(token string, h3 bool) *sdk.Client {
		c, err := sdk.New(sdk.Config{BaseURL: front.URL, RootCAs: roots, Token: token, PreferH3: h3, Timeout: 10 * time.Second, HandshakeTimeout: time.Second})
		check(t, err)
		t.Cleanup(func() { check(t, c.Close()) })
		return c
	}
	f.h2, f.quic, f.foreign = client(owner, false), client(owner, true), client(foreign, false)
	f.probe(t, "/livez", 200)
	f.probe(t, "/readyz", 200)
	return f
}

func (f *fixture) probe(t *testing.T, path string, want int) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(f.ctx, 3*time.Second)
	defer cancel()
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for {
		req, err := http.NewRequestWithContext(ctx, "GET", "https://"+f.address+path, nil)
		check(t, err)
		resp, err := f.probes.RoundTrip(req)
		check(t, err)
		check(t, resp.Body.Close())
		if resp.ProtoMajor != 2 || resp.TLS.NegotiatedProtocol != "h2" {
			t.Fatal("probe not on H2")
		}
		if resp.StatusCode == want {
			return resp.Header.Get("Alt-Svc")
		}
		// After a PG restart the pool can still have dead sessions. Only
		// repeat a GET, never the canary, and never thaw on a 200.
		if resp.StatusCode != 503 || want != 200 {
			t.Fatalf("%s got %d want %d", path, resp.StatusCode, want)
		}
		wait(t, ctx, tick.C)
	}
}

func (f *fixture) enableH3(t *testing.T) {
	f.h3Open.Store(true)
	f.preferH3 = true
	f.cache = f.probe(t, "/readyz", 200) == f.advert
	if !f.cache {
		t.Fatal("missing Alt-Svc advertisement")
	}
}

func (f *fixture) disableH3(t *testing.T) {
	f.preferH3 = false
	f.h3Open.Store(false)
	if f.probe(t, "/readyz", 200) != "clear" {
		t.Fatal("stale Alt-Svc")
	}
	f.cache = false
}

func (f *fixture) preferred() *sdk.Client {
	if f.preferH3 && f.cache {
		return f.quic
	}
	return f.h2
}
