package h3_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	lquic "github.com/luzhuzai/LQUIC"
	"github.com/luzhuzai/LQUIC/http3"
	"github.com/luzhuzai/l-ai-gateway/internal/access/h3"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func certificates(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	check(t, err)
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		BasicConstraintsValid: true, IsCA: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, pub, key)
	check(t, err)
	root, err := x509.ParseCertificate(der)
	check(t, err)
	roots := x509.NewCertPool()
	roots.AddCert(root)
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), NotBefore: ca.NotBefore, NotAfter: ca.NotAfter, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	serverPub, serverKey, err := ed25519.GenerateKey(rand.Reader)
	check(t, err)
	der, err = x509.CreateCertificate(rand.Reader, leaf, root, serverPub, key)
	check(t, err)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: serverKey}, roots
}

func transport(t *testing.T, roots *x509.CertPool, q *lquic.QUICConfig) (*http3.Transport, *atomic.Int32) {
	t.Helper()
	count := new(atomic.Int32)
	tr := http3.NewTransport(&tls.Config{RootCAs: roots, VerifyConnection: func(s tls.ConnectionState) error {
		if len(s.VerifiedChains) == 0 || s.NegotiatedProtocol != "h3" || s.Version != tls.VersionTLS13 {
			return errors.New("unverified TLS/ALPN")
		}
		count.Add(1)
		return nil
	}}, q)
	tr.QPACK = &http3.QPACKConfig{NeverIndex: []string{"idempotency-key"}}
	t.Cleanup(func() { tr.Close() })
	return tr, count
}

func waitFor(t *testing.T, ctx context.Context, what string, ok func() bool) {
	t.Helper()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for !ok() {
		select {
		case <-tick.C:
		case <-ctx.Done():
			t.Fatal("timed out waiting for " + what)
		}
	}
}

func serve(t *testing.T, ctx context.Context, handler http.HandlerFunc, maxActive int) (*h3.Server, *x509.CertPool) {
	t.Helper()
	pair, roots := certificates(t)
	s, err := h3.New("127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{pair}}, handler, maxActive)
	check(t, err)
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx) }()
	t.Cleanup(func() {
		drain, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		if err := s.Shutdown(drain); err != nil {
			t.Error(err)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-drain.Done():
			t.Error("Serve did not return")
		}
		reused, err := net.ListenPacket("udp", s.Addr().String())
		if err != nil {
			t.Error(err)
		} else {
			reused.Close()
		}
	})
	return s, roots
}

func TestDeadlinesAndIdle(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	writeErr := make(chan error, 1)
	start := make(chan struct{})
	s, roots := serve(t, ctx, func(w http.ResponseWriter, r *http.Request) {
		if a, ok := r.Context().Value(http.LocalAddrContextKey).(*net.UDPAddr); !ok || !a.IP.IsLoopback() || r.TLS == nil || r.TLS.NegotiatedProtocol != "h3" || r.ProtoMajor != 3 || http3.RequestWasEarlyData(r) {
			t.Error("missing verified H3 over loopback UDP")
		}
		rc := http.NewResponseController(w)
		switch r.URL.Path {
		case "/upload":
			if err := rc.SetReadDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
				t.Error(err)
			}
			if _, err := r.Body.Read(make([]byte, 1)); !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Errorf("read: %v", err)
			}
			w.WriteHeader(408)
		case "/download":
			if err := rc.Flush(); err != nil {
				t.Error(err)
				return
			}
			select {
			case <-start:
			case <-r.Context().Done():
				return
			}
			if err := rc.SetWriteDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
				t.Error(err)
			}
			block := make([]byte, 64<<10)
			for range 256 {
				if _, err := w.Write(block); err != nil {
					writeErr <- err
					return
				}
			}
			writeErr <- errors.New("stream did not block")
		default:
			w.WriteHeader(204)
		}
	}, 4)
	addr := s.Addr().String()
	request := func(path string, body io.Reader) *http.Request {
		r, err := http.NewRequestWithContext(ctx, "POST", "https://"+addr+path, body)
		check(t, err)
		return r
	}
	tr, n := transport(t, roots, &lquic.QUICConfig{InitialMaxStreamDataBidiLocal: 4096, MaxIdleTimeout: 800 * time.Millisecond})
	pr, pw := io.Pipe()
	defer pw.Close()
	r, err := tr.RoundTrip(request("/upload", pr))
	check(t, err)
	r.Body.Close()
	if r.StatusCode != 408 {
		t.Fatalf("upload HTTP %d", r.StatusCode)
	}
	r, err = tr.RoundTrip(request("/download", nil))
	check(t, err)
	defer r.Body.Close()
	close(start)
	select {
	case err := <-writeErr:
		if !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("write: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("write still blocked")
	}
	if _, err := io.Copy(io.Discard, io.LimitReader(r.Body, 16<<20)); err == nil {
		t.Fatal("reset stream appeared complete")
	}
	r.Body.Close()
	probe := func() {
		r, err := tr.RoundTrip(request("/probe", nil))
		check(t, err)
		r.Body.Close()
		if r.StatusCode != 204 {
			t.Fatalf("probe HTTP %d", r.StatusCode)
		}
	}
	probe()
	if n.Load() != 1 {
		t.Fatal("stream timeout lost connection")
	}
	waitFor(t, ctx, "QUIC idle expiration", func() bool { _, ok := tr.ConnectionStats(addr); return !ok })
	probe()
	if n.Load() != 2 {
		t.Fatal("idle connection did not expire")
	}
}

func TestAdmissionAndForcedStop(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	t.Cleanup(cancel)
	exited := make(chan struct{})
	var calls atomic.Int32
	s, roots := serve(t, ctx, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/hold" {
			w.WriteHeader(204)
			return
		}
		defer close(exited)
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Error(err)
			return
		}
		<-r.Context().Done()
	}, 1)
	req := func(path string) *http.Request {
		r, err := http.NewRequestWithContext(ctx, "GET", "https://"+s.Addr().String()+path, nil)
		check(t, err)
		return r
	}
	tr, _ := transport(t, roots, nil)
	r, err := tr.RoundTrip(req("/hold"))
	check(t, err)
	defer r.Body.Close()
	if r, err := tr.RoundTrip(req("/")); !errors.Is(err, http3.ErrRequestRejected) {
		if r != nil {
			r.Body.Close()
		}
		t.Fatalf("concurrency limit: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("admitted %d", calls.Load())
	}
	drain, stop := context.WithTimeout(ctx, 100*time.Millisecond)
	defer stop()
	if err := s.Shutdown(drain); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("drain: %v", err)
	}
	select {
	case <-exited:
	case <-ctx.Done():
		t.Fatal("forced shutdown left handler running")
	}
}

func TestNoBody(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	s, roots := serve(t, ctx, func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength != 0 {
			w.WriteHeader(400)
			return
		}
		w.WriteHeader(204)
	}, 4)
	tr, _ := transport(t, roots, nil)
	for _, tc := range []struct{ method, path string }{
		{"GET", "/gw/v1/requests/00000000-0000-4000-8000-000000000001"},
		{"POST", "/gw/v1/tasks/00000000-0000-4000-8000-000000000001/cancel"},
	} {
		for _, withData := range []bool{true, false} {
			var body io.Reader
			want := 204
			if withData {
				body = io.NopCloser(strings.NewReader("x"))
				want = 400
			}
			req, err := http.NewRequestWithContext(ctx, tc.method, "https://"+s.Addr().String()+tc.path, body)
			check(t, err)
			r := read(tr.RoundTrip(req))
			check(t, r.err)
			if r.code != want {
				t.Errorf("%s with DATA=%t: HTTP %d want %d", tc.method, withData, r.code, want)
			}
		}
	}
}

func TestCertificateAndFieldLimit(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	s, roots := serve(t, ctx, func(w http.ResponseWriter, r *http.Request) {
		t.Error("untrusted or oversize request reached handler")
		w.WriteHeader(204)
	}, 4)
	req := func() *http.Request {
		r, err := http.NewRequestWithContext(ctx, "GET", "https://"+s.Addr().String()+"/", nil)
		check(t, err)
		return r
	}
	bad, _ := transport(t, x509.NewCertPool(), &lquic.QUICConfig{HandshakeTimeout: time.Second})
	if r, err := bad.RoundTrip(req()); err == nil {
		r.Body.Close()
		t.Fatal("untrusted CA accepted")
	} else if !strings.Contains(err.Error(), "x509: certificate signed by unknown authority") {
		t.Fatalf("expected untrusted certificate, got %v", err)
	}
	tr, _ := transport(t, roots, nil)
	for range 2 {
		large := req()
		large.Header.Set("X-Expanded", strings.Repeat("a", 16<<10))
		// Before peer SETTINGS arrive the server rejects with 431. After
		// SETTINGS the transport can reject the field section at encode time.
		if r, err := tr.RoundTrip(large); err == nil {
			r.Body.Close()
			if r.StatusCode != 431 {
				t.Fatalf("oversize HTTP %d", r.StatusCode)
			}
			t.Log("oversize HTTP 431")
		} else if !strings.Contains(err.Error(), "field section") {
			t.Fatalf("unexpected header error: %v", err)
		}
	}
}
