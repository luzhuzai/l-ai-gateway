//go:build h2_integration

package h2_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/luzhuzai/l-ai-gateway/internal/app"
	"github.com/luzhuzai/l-ai-gateway/internal/auth"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
	"github.com/luzhuzai/l-ai-gateway/internal/testprovider"
)

const (
	chat      = "/v1/chat/completions"
	lookup    = "/gw/v1/requests/"
	prompt    = "synthetic-content-marker"
	operation = "synthetic-unique-key"
)

type fixture struct {
	ctx       context.Context
	db        *pgx.Conn
	role      string
	up        *testprovider.Server
	finished  chan testprovider.Evidence
	url       string
	client    *http.Client
	tokens    []string
	expectLog bool
}

func private(t *testing.T, path string, b []byte) string {
	t.Helper()
	check(t, os.WriteFile(path, b, 0600))
	return path
}

func start(t *testing.T, exe string, scenario testprovider.Config) *fixture {
	t.Helper()
	f := &fixture{finished: make(chan testprovider.Evidence, 1)}
	var stop context.CancelFunc
	f.ctx, stop = context.WithTimeout(t.Context(), 20*time.Second)
	t.Cleanup(stop)
	dsn := f.database(t)
	scenario.Seed, scenario.Events = 31, 3
	scenario.Observe = func(v testprovider.Evidence) {
		if v.Outcome != "received" {
			select {
			case f.finished <- v:
			default:
			}
		}
	}
	var err error
	f.up, err = testprovider.Start(scenario)
	check(t, err)
	t.Cleanup(func() {
		if err := f.up.Close(); err != nil {
			t.Error(err)
		}
		if f.up.Received() > 1 {
			t.Errorf("duplicate physical POSTs: %d", f.up.Received())
		}
	})

	dir := t.TempDir()
	cert := httptest.NewTLSServer(http.NotFoundHandler())
	cert.Close()
	pair := cert.TLS.Certificates[0]
	key, err := x509.MarshalPKCS8PrivateKey(pair.PrivateKey)
	check(t, err)
	roots := x509.NewCertPool()
	roots.AddCert(cert.Certificate())
	cfg := app.Config{Authority: "127.0.0.1", DatabaseURL: dsn, HMACKey: make([]byte, 32),
		CertFile:     private(t, filepath.Join(dir, "cert.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: pair.Certificate[0]})),
		KeyFile:      private(t, filepath.Join(dir, "key.pem"), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key})),
		UpstreamAddr: strings.TrimPrefix(f.up.URL, "http://"), FixtureEvents: 3, UpstreamKey: "fixture-upstream-marker"}
	rand.Read(cfg.HMACKey)
	for i, p := range []domain.Principal{
		{Tenant: tenant, Project: project, ID: subject}, {Tenant: tenant, Project: other, ID: subject},
		{Tenant: other, Project: project, ID: subject}, {Tenant: tenant, Project: project, ID: other},
	} {
		prefix := []string{"owner", "project", "tenant", "subject"}[i]
		token, err := auth.Issue(prefix)
		check(t, err)
		sum := sha256.Sum256([]byte(token))
		cfg.Keys = append(cfg.Keys, app.Grant{Prefix: prefix, Digest: sum[:], Principal: p, ReadRequests: true, ExpiresAt: time.Now().Add(time.Hour)})
		f.tokens = append(f.tokens, token)
	}
	data, err := json.Marshal(cfg)
	check(t, err)
	path := private(t, filepath.Join(dir, "config.json"), data)

	// Keep the process alive through test cleanup, even if t.Context is done.
	lifetime, kill := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(kill)
	cmd := exec.CommandContext(lifetime, exe, "-listen", "127.0.0.1:0", "-config", path)
	cmd.Env = append(os.Environ(), "GORACE=atexit_sleep_ms=0")
	var logs bytes.Buffer
	cmd.Stderr = &logs
	out, err := cmd.StdoutPipe()
	check(t, err)
	check(t, cmd.Start())
	reader := bufio.NewReader(io.LimitReader(out, 1<<20))
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		stdout, readErr := io.ReadAll(reader)
		if readErr != nil || len(stdout) > 0 {
			t.Error("unexpected gateway stdout")
		}
		if err := cmd.Wait(); err != nil {
			t.Errorf("gateway shutdown: %v", err)
		}
		for _, s := range append(f.tokens, prompt, operation, cfg.UpstreamKey, dsn, "Authorization", "Bearer ") {
			if bytes.Contains(logs.Bytes(), []byte(s)) {
				t.Error("sensitive data in gateway logs")
			}
		}
		if f.expectLog && !bytes.Contains(logs.Bytes(), []byte("not_found")) {
			t.Error("missing negative lookup log")
		}
	})
	line, err := reader.ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "listening 127.0.0.1:") {
		t.Fatal("configured gateway did not start")
	}
	f.url = "https://" + strings.TrimSpace(strings.TrimPrefix(line, "listening "))
	f.client = &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}, ForceAttemptHTTP2: true, MaxConnsPerHost: 1},
		Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	t.Cleanup(f.client.CloseIdleConnections)
	f.want(t, "/readyz", "", 0, 200)
	return f
}

func (f *fixture) request(path, body string, key int) (*http.Response, error) {
	method := "GET"
	if body != "" {
		method = "POST"
	}
	r, err := http.NewRequestWithContext(f.ctx, method, f.url+path, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	r.Host = "127.0.0.1"
	r.Header.Set("Authorization", "Bearer "+f.tokens[key])
	if body != "" {
		r.GetBody = nil
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Idempotency-Key", operation)
	}
	resp, err := f.client.Do(r)
	if err != nil {
		return nil, err
	}
	if resp.ProtoMajor != 2 || resp.TLS == nil || resp.TLS.NegotiatedProtocol != "h2" || len(resp.TLS.VerifiedChains) == 0 ||
		path != "/readyz" && identity.UUID(resp.Header.Get("X-Request-Id")) == "" {
		resp.Body.Close()
		return nil, errors.New("missing H2, verified certificate or correlation ID")
	}
	return resp, nil
}

type response struct {
	code      int
	id, media string
	body      []byte
	err       error
}

func (f *fixture) do(path, body string, key int) response {
	r, err := f.request(path, body, key)
	if err != nil {
		return response{err: err}
	}
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	return response{r.StatusCode, r.Header.Get("X-Request-Id"), r.Header.Get("Content-Type"), b, err}
}

func (f *fixture) want(t *testing.T, path, body string, key, code int) response {
	t.Helper()
	r := f.do(path, body, key)
	check(t, r.err)
	if r.code != code {
		t.Fatalf("got HTTP %d want %d", r.code, code)
	}
	return r
}
