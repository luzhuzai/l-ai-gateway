//go:build parity_integration

package parity_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/luzhuzai/LQUIC/http3"
	"github.com/luzhuzai/l-ai-gateway/internal/app"
	"github.com/luzhuzai/l-ai-gateway/internal/auth"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
	"github.com/luzhuzai/l-ai-gateway/internal/observe"
	"github.com/luzhuzai/l-ai-gateway/internal/testclock"
	"github.com/luzhuzai/l-ai-gateway/internal/testprovider"
)

const (
	chat  = "/v1/chat/completions"
	tasks = "/gw/v1/tasks"
	input = `{"model":"chat-standard","messages":[{"role":"user","content":"probe-body"}],"max_completion_tokens":8,"stream":true}`
	step  = "00000000-0000-4000-8000-000000000005"
)

type fixture struct {
	auditURL              string
	ctx                   context.Context
	db                    *pgx.Conn
	up                    *testprovider.Server
	secondary             atomic.Int32
	cfg                   app.Config
	roots                 *x509.CertPool
	token, foreign, admin string
	drain                 []func()
	finished              chan testprovider.Evidence
}

func setup(t *testing.T, pause bool) *fixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	t.Cleanup(cancel)
	f := &fixture{ctx: ctx, finished: make(chan testprovider.Evidence, 8)}
	dsn := f.database(t)
	scenario := testprovider.Config{Seed: 31, Events: 2, Observe: func(e testprovider.Evidence) {
		if e.Outcome != "received" {
			select {
			case f.finished <- e:
			default:
			}
		}
	}}
	if pause {
		scenario.Interval = time.Hour
		scenario.Clock = testclock.New(time.Unix(100, 0))
	}
	var err error
	f.up, err = testprovider.Start(scenario)
	check(t, err)
	t.Cleanup(func() { check(t, f.up.Close()) })
	sse := regexp.MustCompile(`"text":"[^"]+"`).ReplaceAllString(file(t, "testdata/anthropic/cumulative.sse"), `"text":"probe-reply"`)
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		num := f.secondary.Add(1)
		if r.Method != "POST" || r.URL.Path != "/v1/messages" {
			t.Error("unexpected secondary dispatch")
		}
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Request-Id", fmt.Sprintf("probe-provider-%d", num))
		_, _ = io.WriteString(w, sse)
	}))
	t.Cleanup(second.Close)
	// Trust exactly the test certificate on both transports.
	cert := httptest.NewTLSServer(http.NotFoundHandler())
	cert.Close()
	f.roots = x509.NewCertPool()
	f.roots.AddCert(cert.Certificate())
	pair := cert.TLS.Certificates[0]
	dir := t.TempDir()
	write := func(name, kind string, data []byte) string {
		path := filepath.Join(dir, name)
		check(t, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: data}), 0600))
		return path
	}
	key, err := x509.MarshalPKCS8PrivateKey(pair.PrivateKey)
	check(t, err)
	f.admin, err = auth.Issue("probe-admin")
	check(t, err)
	hash := sha256.Sum256([]byte(f.admin))
	f.cfg = app.Config{Authority: "127.0.0.1", DatabaseURL: dsn, HMACKey: make([]byte, 32), FixtureEvents: 2,
		CertFile: write("cert", "CERTIFICATE", pair.Certificate[0]), KeyFile: write("key", "PRIVATE KEY", key),
		UpstreamKey: "probe-upstream", UpstreamAddr: strings.TrimPrefix(f.up.URL, "http://"),
		Observability: observe.Config{Listen: "127.0.0.1:0", TokenSHA256: hash[:], AuditDatabaseURL: f.auditURL},
		Messages: &app.MessagesConfig{Tenant: tenant, Project: project, Policy: []byte(file(t, "testdata/anthropic/policy.json")),
			Addr: second.Listener.Addr().String(), APIKey: "probe-secondary", ValidUntil: time.Now().Add(time.Hour)}}
	rand.Read(f.cfg.HMACKey)
	issue := func(prefix string, id domain.TenantID) string {
		token, err := auth.Issue(prefix)
		check(t, err)
		sum := sha256.Sum256([]byte(token))
		f.cfg.Keys = append(f.cfg.Keys, app.Grant{Prefix: prefix, Digest: sum[:], Principal: domain.Principal{Tenant: id, Project: project, ID: subject}, ReadRequests: true, ManageTasks: true, ExpiresAt: time.Now().Add(time.Hour)})
		return token
	}
	f.token = issue("probe-owner", tenant)
	f.foreign = issue("probe-foreign", other)
	t.Setenv("GATEWAY_H3_LISTEN", "127.0.0.1:0")
	t.Setenv("GATEWAY_H3_MAX_ACTIVE", "16")
	t.Setenv("GATEWAY_H3_CERT_FILE", f.cfg.CertFile)
	t.Setenv("GATEWAY_H3_KEY_FILE", f.cfg.KeyFile)
	return f
}

type node struct {
	*fixture
	s   *app.Server
	tcp string
	h2  *http.Transport
	h3  *http3.Transport
}

func (f *fixture) start(t *testing.T) *node {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	check(t, err)
	s, err := app.New(f.ctx, ln, f.cfg)
	check(t, err)
	n := &node{fixture: f, s: s, tcp: ln.Addr().String(), h2: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: f.roots}, ForceAttemptHTTP2: true},
		h3: http3.NewTransport(&tls.Config{RootCAs: f.roots}, nil)}
	n.h3.QPACK = &http3.QPACKConfig{NeverIndex: []string{"idempotency-key"}}
	ctx, cancel := context.WithCancel(f.ctx)
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx) }()
	stop := sync.OnceFunc(func() {
		n.h2.CloseIdleConnections()
		n.h3.Close()
		cancel()
		select {
		case err := <-done:
			check(t, err)
		case <-time.After(7 * time.Second):
			t.Fatal("replica did not drain")
		}
		udp, err := net.ListenPacket("udp", s.H3Addr())
		check(t, err)
		udp.Close()
		for _, addr := range []string{n.tcp, s.DiagnosticsAddr()} {
			socket, err := net.Listen("tcp", addr)
			check(t, err)
			socket.Close()
		}
	})
	t.Cleanup(stop)
	f.drain = append(f.drain, stop)
	for _, p := range []int{2, 3} {
		n.want(t, p, "/readyz", "", "", "", 200, "")
	}
	return n
}

func (n *node) open(p int, path, key, body, id, token string) (*http.Response, error) {
	return n.openStep(p, path, key, body, id, step, token)
}

func (n *node) openStep(p int, path, key, body, id, stepID, token string) (*http.Response, error) {
	var tr http.RoundTripper = n.h2
	addr, alpn := n.tcp, "h2"
	if p == 3 {
		tr, addr, alpn = n.h3, n.s.H3Addr(), "h3"
	}
	method := "GET"
	if key != "" {
		method = "POST"
	}
	r, err := http.NewRequestWithContext(n.ctx, method, "https://"+addr+path, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	r.Host = "127.0.0.1"
	r.GetBody = nil
	r.Header.Set("Authorization", "Bearer "+token)
	if key != "" {
		r.Header.Set("Idempotency-Key", "probe-idem-"+key)
	}
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if id != "" {
		r.Header.Set("X-Task-Id", id)
		r.Header.Set("X-Step-Id", stepID)
	}
	resp, err := tr.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	if resp.ProtoMajor != p || resp.TLS == nil || resp.TLS.NegotiatedProtocol != alpn || len(resp.TLS.VerifiedChains) == 0 ||
		path != "/readyz" && identity.UUID(resp.Header.Get("X-Request-Id")) == "" {
		resp.Body.Close()
		return nil, errors.New("missing verified ALPN, chain or request ID")
	}
	return resp, nil
}

type result struct {
	status int
	id     string
	data   []byte
	err    error
}

func read(r *http.Response, err error) result {
	if err != nil {
		return result{err: err}
	}
	defer r.Body.Close()
	data, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	return result{r.StatusCode, r.Header.Get("X-Request-Id"), data, err}
}

func (v result) expect(t *testing.T, status int, reason string) result {
	t.Helper()
	check(t, v.err)
	if v.status != status {
		t.Fatalf("HTTP %d want %d", v.status, status)
	}
	if reason != "" {
		var body struct{ Error struct{ Code string } }
		if json.Unmarshal(v.data, &body) != nil || body.Error.Code != reason {
			t.Fatal("different rejection, want", reason)
		}
	}
	return v
}
func (n *node) want(t *testing.T, p int, path, key, body, id string, status int, reason string) result {
	t.Helper()
	return read(n.open(p, path, key, body, id, n.token)).expect(t, status, reason)
}

func (n *node) metrics(t *testing.T) string {
	t.Helper()
	r, err := http.NewRequestWithContext(n.ctx, "GET", "http://"+n.s.DiagnosticsAddr()+"/metrics", nil)
	check(t, err)
	r.Header.Set("Authorization", "Bearer "+n.admin)
	return string(read(http.DefaultClient.Do(r)).expect(t, 200, "").data)
}
