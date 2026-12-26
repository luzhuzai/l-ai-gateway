package tasks_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/luzhuzai/l-ai-gateway/internal/app"
	"github.com/luzhuzai/l-ai-gateway/internal/auth"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/task"
	"github.com/luzhuzai/l-ai-gateway/internal/testprovider"
)

const tasks = "/gw/v1/tasks"

var owner = domain.Principal{Tenant: tenant, Project: project, ID: subject}

type fixture struct {
	ctx      context.Context
	db       *pgx.Conn
	role     string
	up       *testprovider.Server
	cfg      app.Config
	tokens   []string
	gate     chan time.Time
	release  func()
	finished chan testprovider.Evidence
}

type node struct {
	f      *fixture
	url    string
	client *http.Client
}

// Only SSE waits between deltas. Closing gate releases all remaining
// timers without sleeping. The gateway and PostgreSQL keep real deadlines.
type gateClock struct {
	ports.WallClock
	tick chan time.Time
}

type gateTimer struct{ tick chan time.Time }

func (c gateClock) NewTimer(time.Duration) ports.Timer { return gateTimer{c.tick} }
func (t gateTimer) C() <-chan time.Time                { return t.tick }
func (t gateTimer) Stop() bool                         { return true }

func start(t *testing.T) *fixture {
	f := new(fixture)
	var cancel context.CancelFunc
	f.ctx, cancel = context.WithTimeout(t.Context(), 20*time.Second)
	t.Cleanup(cancel)
	dsn := f.database(t)
	var err error
	f.gate = make(chan time.Time)
	f.finished = make(chan testprovider.Evidence, 32)
	f.release = sync.OnceFunc(func() { close(f.gate) })
	f.up, err = testprovider.Start(testprovider.Config{Seed: 31, Events: 3, Interval: time.Second, Clock: gateClock{tick: f.gate},
		Observe: func(e testprovider.Evidence) {
			if e.Outcome != "received" {
				select {
				case f.finished <- e:
				default:
				}
			}
		}})
	check(t, err)
	t.Cleanup(func() { check(t, f.up.Close()) })
	f.cfg = app.Config{Authority: "127.0.0.1", DatabaseURL: dsn, HMACKey: make([]byte, 32), FixtureEvents: 3, UpstreamKey: "fixture", UpstreamAddr: strings.TrimPrefix(f.up.URL, "http://")}
	rand.Read(f.cfg.HMACKey)
	for i, p := range []domain.Principal{owner, {Tenant: tenant, Project: other, ID: subject}, {Tenant: other, Project: project, ID: subject}, {Tenant: tenant, Project: project, ID: other}, owner} {
		prefix := fmt.Sprintf("agent%d", i)
		token, err := auth.Issue(prefix)
		check(t, err)
		sum := sha256.Sum256([]byte(token))
		f.tokens = append(f.tokens, token)
		f.cfg.Keys = append(f.cfg.Keys, app.Grant{Prefix: prefix, Digest: sum[:], Principal: p, ReadRequests: true, ManageTasks: i != 4, RequireTask: i != 4, ExpiresAt: time.Now().Add(time.Hour)})
	}
	return f
}

var policy = task.Policy{MaxBudget: 800000, MaxSteps: 6, MaxParallel: 2, MaxAttempts: 8, MaxActive: 3, CreatesPerMinute: 5}

// Exercise the exact app.New path used by cmd/gateway.
func (f *fixture) node(t *testing.T) *node {
	t.Helper()
	cert := httptest.NewTLSServer(http.NotFoundHandler())
	cert.Close()
	pair := cert.TLS.Certificates[0]
	key, err := x509.MarshalPKCS8PrivateKey(pair.PrivateKey)
	check(t, err)
	dir := t.TempDir()
	cfg := f.cfg
	cfg.CertFile = filepath.Join(dir, "cert")
	cfg.KeyFile = filepath.Join(dir, "key")
	check(t, os.WriteFile(cfg.CertFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: pair.Certificate[0]}), 0600))
	check(t, os.WriteFile(cfg.KeyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}), 0600))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	check(t, err)
	s, err := app.New(f.ctx, ln, cfg)
	check(t, err)
	ctx, cancel := context.WithCancel(f.ctx)
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx) }()
	t.Cleanup(func() { cancel(); check(t, <-done) })
	roots := x509.NewCertPool()
	roots.AddCert(cert.Certificate())
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}, ForceAttemptHTTP2: true, MaxConnsPerHost: 1}, Timeout: 10 * time.Second}
	t.Cleanup(client.CloseIdleConnections)
	t.Cleanup(f.release)
	return &node{f, "https://" + ln.Addr().String(), client}
}

func (f *fixture) instance(t *testing.T, tracer pgx.QueryTracer, limits task.Policy) *node {
	cfg, err := pgxpool.ParseConfig(f.cfg.DatabaseURL)
	check(t, err)
	cfg.MaxConns = 8
	cfg.ConnConfig.Tracer = tracer
	pool, err := pgxpool.NewWithConfig(f.ctx, cfg)
	check(t, err)
	t.Cleanup(pool.Close)
	h, release, err := app.NewTaskHandler(f.ctx, f.cfg, pool, map[domain.Principal]task.Policy{owner: limits})
	check(t, err)
	t.Cleanup(release)
	s := httptest.NewUnstartedServer(h)
	s.EnableHTTP2 = true
	s.StartTLS()
	t.Cleanup(s.Close)
	t.Cleanup(f.release)
	client := s.Client()
	client.Timeout = 10 * time.Second
	return &node{f, s.URL, client}
}

type result struct {
	status int
	id     string
	body   []byte
	err    error
}

func (n *node) do(path, key, body, id, step string, user int) result {
	return n.open(path, key, body, id, step, user).read()
}

type response struct {
	result
	stream io.ReadCloser
}

func (r response) read() result {
	if r.err != nil {
		return r.result
	}
	defer r.stream.Close()
	r.body, r.err = io.ReadAll(io.LimitReader(r.stream, 1<<20))
	return r.result
}

func (n *node) open(path, key, body, task, step string, user int) response {
	method := "GET"
	if key != "" {
		method = "POST"
	}
	r, err := http.NewRequestWithContext(n.f.ctx, method, n.url+path, strings.NewReader(body))
	if err != nil {
		return response{result: result{err: err}}
	}
	r.Host = "127.0.0.1"
	r.Header.Set("Authorization", "Bearer "+n.f.tokens[user])
	for name, value := range map[string]string{"Idempotency-Key": key, "X-Task-Id": task, "X-Step-Id": step} {
		if value != "" {
			r.Header.Set(name, value)
		}
	}
	r.GetBody = nil
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	resp, err := n.client.Do(r)
	if err != nil {
		return response{result: result{err: err}}
	}

	id := identity.UUID(resp.Header.Get("X-Request-Id"))
	if resp.ProtoMajor != 2 || resp.TLS == nil || resp.TLS.NegotiatedProtocol != "h2" || len(resp.TLS.VerifiedChains) == 0 || id == "" {
		resp.Body.Close()
		return response{result: result{err: io.ErrUnexpectedEOF}}
	}
	return response{result{status: resp.StatusCode, id: id}, resp.Body}
}

func (r result) want(t *testing.T, status int) result {
	t.Helper()
	check(t, r.err)
	if r.status != status {
		t.Fatalf("got HTTP %d, want %d", r.status, status)
	}
	return r
}

func input() string {
	return `{"budget_nanos":500000,"max_steps":6,"max_parallel":2,"max_attempts":8,"deadline_at":"` + time.Now().UTC().Add(5*time.Minute).Format(time.RFC3339) + `"}`
}

func TestCreateTask(t *testing.T) {
	f := start(t)
	n := f.node(t)
	r := n.do(tasks, "one", input(), "", "", 0).want(t, 201)
	var state struct {
		ID     string `json:"task_id"`
		Status string
	}
	check(t, json.Unmarshal(r.body, &state))
	if identity.UUID(state.ID) == "" || state.Status != "ACTIVE" {
		t.Fatal("missing active task")
	}
	f.count(t, 1, "SELECT count(*) FROM tasks")
	f.audit(t, 0, 1, 0, 0, 0)
}
