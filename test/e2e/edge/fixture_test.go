package edge_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/access/tcp"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
)

const (
	authority  = "gateway.example.com"
	chat       = "/v1/chat/completions"
	runtimeDir = "deploy/envoy/runtime"
)

func check(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// The default gateway build must still run without the optional sidecar.
// Release checks set G18_REQUIRED and must never silently fall back to A.
func paths(t *testing.T, run func(*testing.T, bool)) {
	t.Run("A", func(t *testing.T) { run(t, false) })
	if haveEnvoy(t) {
		t.Run("D", func(t *testing.T) { run(t, true) })
	}
}

func haveEnvoy(t *testing.T) bool {
	t.Helper()
	if _, err := exec.LookPath("envoy"); errors.Is(err, exec.ErrNotFound) && os.Getenv("G18_REQUIRED") == "" {
		t.Log("D NOT RUN: envoy missing; direct transport only")
		return false
	}
	return true
}

type lab struct {
	ctx            context.Context
	dir            string
	cert           tls.Certificate
	roots          *x509.CertPool
	direct, target string
}

func newLab(t *testing.T) *lab {
	ctx, stop := context.WithTimeout(t.Context(), 25*time.Second)
	t.Cleanup(stop)
	l := &lab{ctx: ctx, dir: t.TempDir(), roots: x509.NewCertPool()}
	check(t, os.MkdirAll(filepath.Join(l.dir, runtimeDir), 0700))
	// Separate throwaway credentials for both TLS hops.
	for _, edge := range []bool{false, true} {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		check(t, err)
		c := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{authority},
			NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour),
			KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
		der, err := x509.CreateCertificate(rand.Reader, c, c, &key.PublicKey, key)
		check(t, err)
		parsed, err := x509.ParseCertificate(der)
		check(t, err)
		l.roots.AddCert(parsed)
		write := func(name, kind string, data []byte) {
			check(t, os.WriteFile(filepath.Join(l.dir, runtimeDir, name), pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: data}), 0600))
		}
		if edge {
			priv, err := x509.MarshalPKCS8PrivateKey(key)
			check(t, err)
			write("edge.pem", "CERTIFICATE", der)
			write("edge-key.pem", "PRIVATE KEY", priv)
		} else {
			l.cert = tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
			write("go-ca.pem", "CERTIFICATE", der)
		}
	}
	return l
}

func serve(t *testing.T, e ports.Entrance) {
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- e.Serve(ctx) }()
	t.Cleanup(func() {
		drain, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := e.Shutdown(drain); err != nil {
			t.Error(err)
		}
		stop()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(2 * time.Second):
			t.Error("listener did not stop")
		}
	})
}

func (l *lab) start(t *testing.T, edge bool, h http.Handler) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	check(t, err)
	t.Cleanup(func() { ln.Close() })
	s, err := tcp.New(ln, &tls.Config{Certificates: []tls.Certificate{l.cert}}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || r.TLS.NegotiatedProtocol != "h2" || r.ProtoMajor != 2 || r.Host != authority {
			t.Error("wrong Go hop protocol or authority")
			w.WriteHeader(400)
			return
		}
		h.ServeHTTP(w, r)
	}), 16)
	check(t, err)
	serve(t, s)
	l.direct = ln.Addr().String()
	l.target = l.direct
	if edge {
		l.launch(t, ln.Addr().(*net.TCPAddr).Port)
	}
}

func (l *lab) admin(method, path string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(l.ctx, time.Second)
	defer cancel()
	tr := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(l.dir, "admin.sock"))
	}}
	req, err := http.NewRequestWithContext(ctx, method, "http://localhost/"+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := tr.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, errors.New("Envoy admin operation failed")
	}
	return io.ReadAll(io.LimitReader(resp.Body, 8192))
}

func (l *lab) launch(t *testing.T, port int) {
	t.Helper()
	bin, err := exec.LookPath("envoy")
	check(t, err)
	bin, err = filepath.Abs(bin)
	check(t, err)
	pin := exec.CommandContext(l.ctx, "sh", "../../../deploy/envoy/pin.sh", bin)
	if output, err := pin.CombinedOutput(); err != nil {
		t.Fatalf("Envoy pin: %v %s", err, output)
	}
	// Validate the unmodified public bootstrap before using ephemeral
	// loopback listeners. Never bind a wildcard or a privileged test port.
	cfg := bootstrap(t)
	validate := func(name string) {
		cmd := exec.CommandContext(l.ctx, bin, "--mode", "validate", "-c", name, "-l", "error")
		cmd.Dir = l.dir
		if err := cmd.Run(); err != nil {
			t.Fatalf("Envoy rejected %s: %v", name, err)
		}
	}
	original, err := filepath.Abs(configPath)
	check(t, err)
	validate(original)
	res := cfg["static_resources"].(object)
	public := socket(only(t, res, "listeners"))
	public["address"], public["port_value"] = "127.0.0.1", 0
	assign := only(t, res, "clusters")["load_assignment"].(object)
	endpoint := only(t, only(t, assign, "endpoints"), "lb_endpoints")["endpoint"].(object)
	socket(endpoint)["port_value"] = port
	cfg["admin"].(object)["address"].(object)["pipe"].(object)["path"] = "admin.sock"
	data, err := json.Marshal(cfg)
	check(t, err)
	check(t, os.WriteFile(filepath.Join(l.dir, "lab.yaml"), data, 0600))
	validate("lab.yaml")

	ctx, stop := context.WithTimeout(context.Background(), 35*time.Second)
	cmd := exec.CommandContext(ctx, bin, "--disable-hot-restart", "--concurrency", "1", "--drain-time-s", "145", "--drain-strategy", "immediate", "-c", "lab.yaml", "-l", "error")
	cmd.Dir = l.dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	if err := cmd.Start(); err != nil {
		stop()
		t.Fatal(err)
	}
	done := make(chan struct{})
	var exit error
	go func() { exit = cmd.Wait(); close(done) }()
	t.Cleanup(func() {
		defer stop()
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Error(err)
		}
		select {
		case <-done:
			if exit != nil {
				t.Error(exit)
			}
		case <-time.After(4 * time.Second):
			stop()
			<-done
			t.Error("Envoy did not stop")
		}
	})
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-done:
			t.Fatalf("Envoy exited during startup: %v", exit)
		case <-l.ctx.Done():
			t.Fatal("Envoy readiness timed out")
		case <-tick.C:
			resp, err := l.admin("GET", "listeners?format=json")
			if err != nil {
				continue
			}
			var result struct {
				Listeners []struct {
					Local struct {
						Socket struct {
							Address string
							Port    int `json:"port_value"`
						} `json:"socket_address"`
					} `json:"local_address"`
				} `json:"listener_statuses"`
			}
			err = json.Unmarshal(resp, &result)
			if err != nil || len(result.Listeners) != 1 {
				continue
			}
			addr := result.Listeners[0].Local.Socket
			if addr.Address != "127.0.0.1" || addr.Port == 0 {
				t.Fatal("invalid test listener")
			}
			l.target = (&net.TCPAddr{IP: net.ParseIP(addr.Address), Port: addr.Port}).String()
			return
		}
	}
}

func (l *lab) connect(t *testing.T, addr string) *http.ClientConn {
	t.Helper()
	var protocols http.Protocols
	protocols.SetHTTP2(true)
	tr := &http.Transport{Protocols: &protocols, TLSClientConfig: &tls.Config{RootCAs: l.roots, ServerName: authority, MinVersion: tls.VersionTLS13},
		HTTP2: &http.HTTP2Config{MaxReceiveBufferPerStream: 65536}, DisableCompression: true}
	c, err := tr.NewClientConn(l.ctx, "https", addr)
	check(t, err)
	t.Cleanup(func() { c.Close() })
	return c
}

func request(t *testing.T, ctx context.Context, token, key, path string, body io.Reader) *http.Request {
	t.Helper()
	method := "GET"
	if key != "" {
		method = "POST"
	}
	r, err := http.NewRequestWithContext(ctx, method, "https://"+authority+path, body)
	check(t, err)
	r.GetBody = nil
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
		r.Header.Set("Content-Type", "application/json")
	}
	return r
}

func send(t *testing.T, tr http.RoundTripper, r *http.Request, want int) *http.Response {
	t.Helper()
	resp, err := tr.RoundTrip(r)
	check(t, err)
	t.Cleanup(func() { resp.Body.Close() })
	if resp.StatusCode != want || resp.TLS == nil || resp.TLS.NegotiatedProtocol != "h2" || resp.ProtoMajor != 2 {
		t.Fatalf("expected H2 status %d, got %s %d", want, resp.Proto, resp.StatusCode)
	}
	return resp
}
