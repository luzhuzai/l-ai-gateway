package h3_test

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
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/luzhuzai/LQUIC/http3"
	"github.com/luzhuzai/l-ai-gateway/internal/app"
	"github.com/luzhuzai/l-ai-gateway/internal/auth"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
	"github.com/luzhuzai/l-ai-gateway/internal/testprovider"
)

const (
	chat      = "/v1/chat/completions"
	lookup    = "/gw/v1/requests/"
	synthetic = `{"model":"chat-standard","messages":[{"role":"user","content":"synthetic-h3-marker"}],"max_completion_tokens":8,"stream":true}`
)

type fixture struct {
	ctx              context.Context
	db               *pgx.Conn
	up               *testprovider.Server
	finished         chan testprovider.Evidence
	addr2, addr3     string
	h2               *http.Transport
	h3               *http3.Transport
	handshakes       *atomic.Int32
	token, other     string
	signal, shutdown func()
}

func start(t *testing.T, exe string, scenario testprovider.Config, enable bool) *fixture {
	t.Helper()
	f := &fixture{finished: make(chan testprovider.Evidence, 4)}
	var cancel context.CancelFunc
	f.ctx, cancel = context.WithTimeout(t.Context(), 45*time.Second)
	t.Cleanup(cancel)
	dsn := f.database(t)
	scenario.Seed, scenario.Events = 31, 2
	scenario.Observe = func(e testprovider.Evidence) {
		if e.Outcome != "received" {
			select {
			case f.finished <- e:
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
	})
	dir := t.TempDir()
	private := func(name string, b []byte) string {
		path := filepath.Join(dir, name)
		check(t, os.WriteFile(path, b, 0600))
		return path
	}
	pair, roots := certificates(t)
	key, err := x509.MarshalPKCS8PrivateKey(pair.PrivateKey)
	check(t, err)
	cfg := app.Config{Authority: "127.0.0.1", DatabaseURL: dsn, HMACKey: make([]byte, 32),
		CertFile:     private("cert.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: pair.Certificate[0]})),
		KeyFile:      private("key.pem", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key})),
		UpstreamAddr: strings.TrimPrefix(f.up.URL, "http://"), UpstreamKey: "synthetic-upstream", FixtureEvents: 2}
	rand.Read(cfg.HMACKey)
	grant := func(prefix string, p domain.Principal) string {
		token, err := auth.Issue(prefix)
		check(t, err)
		sum := sha256.Sum256([]byte(token))
		cfg.Keys = append(cfg.Keys, app.Grant{Prefix: prefix, Digest: sum[:], Principal: p, ReadRequests: true, ExpiresAt: time.Now().Add(time.Hour)})
		return token
	}
	f.token = grant("owner", domain.Principal{Tenant: tenant, Project: project, ID: subject})
	f.other = grant("other", domain.Principal{Tenant: other, Project: project, ID: subject})
	data, err := json.Marshal(cfg)
	check(t, err)
	// Allocate a numeric loopback port. A collision must fail startup,
	// never fall back to a gateway on another port.
	udp, err := net.ListenPacket("udp", "127.0.0.1:0")
	check(t, err)
	f.addr3 = udp.LocalAddr().String()
	check(t, udp.Close())
	// Keep the process alive through cleanup even on an assertion failure.
	lifetime, kill := context.WithTimeout(context.Background(), 55*time.Second)
	t.Cleanup(kill)
	cmd := exec.CommandContext(lifetime, exe, "-listen", "127.0.0.1:0", "-config", private("config.json", data))
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "GATEWAY_H3_") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	cmd.Env = append(cmd.Env, "GORACE=atexit_sleep_ms=0")
	if enable {
		cmd.Env = append(cmd.Env, "GATEWAY_H3_LISTEN="+f.addr3, "GATEWAY_H3_MAX_ACTIVE=8",
			"GATEWAY_H3_CERT_FILE="+cfg.CertFile, "GATEWAY_H3_KEY_FILE="+cfg.KeyFile)
	}
	var logs bytes.Buffer
	cmd.Stderr = &logs
	out, err := cmd.StdoutPipe()
	check(t, err)
	check(t, cmd.Start())
	f.signal = sync.OnceFunc(func() {
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Error(err)
		}
	})
	f.shutdown = sync.OnceFunc(func() {
		f.signal()
		if err := cmd.Wait(); err != nil {
			t.Errorf("gateway exit: %v", err)
		}
		for _, secret := range []string{f.token, f.other, "synthetic-h3-marker", "synthetic-operation", cfg.UpstreamKey, dsn} {
			if bytes.Contains(logs.Bytes(), []byte(secret)) {
				t.Error("sensitive data in logs")
			}
		}
		reuse, err := net.ListenPacket("udp", f.addr3)
		if err != nil {
			t.Error(err)
		} else {
			reuse.Close()
		}
	})
	t.Cleanup(f.shutdown)
	line, err := bufio.NewReader(io.LimitReader(out, 512)).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "listening 127.0.0.1:") {
		t.Fatal("gateway startup failed")
	}
	f.addr2 = strings.TrimSpace(strings.TrimPrefix(line, "listening "))
	f.h2 = &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}, ForceAttemptHTTP2: true, MaxConnsPerHost: 1}
	t.Cleanup(f.h2.CloseIdleConnections)
	f.h3, f.handshakes = transport(t, roots, nil)
	f.want(t, 2, "/readyz", "", "", 200)
	if enable {
		f.want(t, 3, "/readyz", "", "", 200)
	}
	return f
}

func (f *fixture) request(ctx context.Context, proto int, path, key, token string) (*http.Response, error) {
	var tr http.RoundTripper = f.h3
	addr, alpn := f.addr3, "h3"
	if proto == 2 {
		tr, addr, alpn = f.h2, f.addr2, "h2"
	}
	method := "GET"
	var body io.Reader
	if key != "" {
		method = "POST"
		body = strings.NewReader(synthetic)
	}
	r, err := http.NewRequestWithContext(ctx, method, "https://"+addr+path, body)
	if err != nil {
		return nil, err
	}
	r.Host = "127.0.0.1"
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if key != "" {
		r.GetBody = nil
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Idempotency-Key", "synthetic-operation-"+key)
	}
	resp, err := tr.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	if resp.ProtoMajor != proto || resp.TLS == nil || resp.TLS.NegotiatedProtocol != alpn || len(resp.TLS.VerifiedChains) == 0 ||
		path != "/readyz" && identity.UUID(resp.Header.Get("X-Request-Id")) == "" {
		resp.Body.Close()
		return nil, errors.New("missing verified ALPN, chain or request id")
	}
	return resp, nil
}

type result struct {
	code      int
	id, media string
	data      []byte
	err       error
}

func read(resp *http.Response, err error) result {
	if err != nil {
		return result{err: err}
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return result{resp.StatusCode, resp.Header.Get("X-Request-Id"), resp.Header.Get("Content-Type"), b, err}
}

func (f *fixture) want(t *testing.T, proto int, path, key, token string, code int) result {
	t.Helper()
	r := read(f.request(f.ctx, proto, path, key, token))
	check(t, r.err)
	if r.code != code {
		t.Fatalf("H%d %s HTTP %d want %d", proto, path, r.code, code)
	}
	return r
}
