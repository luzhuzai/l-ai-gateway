package edge_test

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/access/common"
	"github.com/luzhuzai/l-ai-gateway/internal/auth"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

const (
	tenant  = "00000000-0000-4000-8000-000000000001"
	project = "00000000-0000-4000-8000-000000000002"
	subject = "00000000-0000-4000-8000-000000000003"
	other   = "00000000-0000-4000-8000-000000000004"
	input   = `{"model":"chat-standard","messages":[{"role":"user","content":"synthetic"}],"max_completion_tokens":8,"stream":true}`
)

var forged = map[string]string{
	"X-Envoy-Internal": "true", "X-Envoy-Retry-On": "5xx,reset,retriable-status-codes",
	"X-Envoy-Max-Retries": "4", "X-Envoy-Retriable-Status-Codes": "429,503", "X-Envoy-Retry-Grpc-On": "unavailable",
	"X-Envoy-Hedge-On-Per-Try-Timeout": "true", "X-Envoy-Upstream-Rq-Timeout-Ms": "1",
	"X-Envoy-Upstream-Rq-Per-Try-Timeout-Ms": "1", "X-Envoy-Upstream-Stream-Duration-Ms": "1",
	"X-Envoy-Expected-Rq-Timeout-Ms": "1", "X-Envoy-Attempt-Count": "9", "X-Envoy-Original-Path": "/readyz",
	"X-Envoy-Force-Trace": "true", "X-Envoy-Future-Option": "1", "Grpc-Timeout": "1m",
	"X-Forwarded-For": "192.0.2.1, 127.0.0.1", "X-Forwarded-Client-Cert": "By=forged",
	"X-Forwarded-User": other, "X-Forwarded-Host": "forged.invalid", "Forwarded": "for=192.0.2.1",
	"X-Forwarded-Proto": "http", "X-Forwarded-Port": "80", "X-Provider": "free", "X-Timeout-Ms": "1",
	"X-Real-Ip": "192.0.2.1", "X-Tenant-Id": other, "X-Principal-Id": other, "X-Project-Id": other,
	"X-Request-Id": other, "X-Budget-Nanos": "99999999", "X-Gateway-Route": "free",
	"X-Authenticated-User": other, "Proxy-Authorization": "forged", "Cookie": "test=forged",
}

func spoof(r *http.Request) *http.Request {
	for name, value := range forged {
		r.Header.Set(name, value)
	}
	return r
}

func TestV52(t *testing.T) {
	t.Run("HeadersAndSingleSend", headersAndSingleSend)
	withLedger(t, "CrossEntrance", crossEntrance)
	if haveEnvoy(t) {
		t.Run("UntrustedGo", untrustedGo)
	}
}

func untrustedGo(t *testing.T) {
	l := newLab(t)
	// Replace only the CA mount. A TLS failure must not switch to a
	// plaintext or public endpoint, or allow any HTTP request into Go.
	dir := filepath.Join(l.dir, runtimeDir)
	wrong, err := os.ReadFile(filepath.Join(dir, "edge.pem"))
	check(t, err)
	check(t, os.WriteFile(filepath.Join(dir, "go-ca.pem"), wrong, 0600))
	l.start(t, true, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("untrusted Go hop received HTTP") }))
	conn := l.connect(t, l.target)
	send(t, conn, request(t, l.ctx, "", "probe", chat, strings.NewReader(input)), 503)
}

func headersAndSingleSend(t *testing.T) {
	paths(t, func(t *testing.T, edge bool) {
		l := newLab(t)
		token, err := auth.Issue("synthetic")
		check(t, err)
		owner := domain.Principal{Tenant: tenant, Project: project, ID: subject}
		keys, err := auth.NewStore([]auth.Key{{Prefix: "synthetic", Digest: sha256.Sum256([]byte(token)), Principal: owner,
			ExpiresAt: time.Now().Add(time.Hour), Models: []string{"chat-standard"}, MaxCompletionTokens: 8}})
		check(t, err)
		var hits, admitted atomic.Int32
		hmacKey := make([]byte, 32)
		rand.Read(hmacKey)
		handler, err := common.NewHandler(common.Config{Authority: authority, Keys: keys, HMACKey: hmacKey, Limits: common.DefaultLimits()}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			admitted.Add(1)
			intent, ok := common.Chat(r.Context())
			if !ok || intent.Request.Principal != owner || !common.ClientIP(r.Context()).IsLoopback() ||
				len(r.Header) != 0 || intent.Request.Ref.Task != tenant || intent.Request.Ref.Step != project {
				t.Error("invalid principal, source, task or control metadata")
			}
			w.WriteHeader(503) // Retryable even if the client only asked for 5xx.
		}))
		check(t, err)
		l.start(t, edge, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			if edge {
				for name := range forged {
					if r.Header.Get(name) != "" {
						t.Errorf("control header reached Go: %s", name)
					}
				}
			}
			handler.ServeHTTP(w, r)
		}))
		conn := l.connect(t, l.target)
		if edge {
			for _, path := range []string{"/readyz", "/metrics", "/stats", "/debug/pprof/"} {
				send(t, conn, request(t, l.ctx, "", "", path, nil), 404)
			}
			if hits.Load() != 0 {
				t.Fatal("management path reached Go")
			}
		}
		for i, tc := range []struct {
			token string
			want  int
		}{{"", 401}, {token, 503}} {
			r := spoof(request(t, l.ctx, tc.token, "synthetic", chat, strings.NewReader(input)))
			r.Header.Set("X-Task-Id", tenant)
			r.Header.Set("X-Step-Id", project)
			resp := send(t, conn, r, tc.want)
			_, err = io.Copy(io.Discard, resp.Body)
			check(t, err)
			if id := resp.Header.Get("X-Request-Id"); id == "" || id == other || hits.Load() != int32(i+1) || admitted.Load() != int32(i) {
				t.Fatalf("unexpected ID or replay: arrivals=%d admitted=%d", hits.Load(), admitted.Load())
			}
		}
	})
}

// The reader cannot finish the upload until Go consumes the first byte.
// A body-buffering filter (including retry buffering) breaks this barrier.
func TestStreamingUpload(t *testing.T) {
	paths(t, func(t *testing.T, edge bool) {
		l := newLab(t)
		first := make(chan struct{})
		l.start(t, edge, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var b [1]byte
			if _, err := io.ReadFull(r.Body, b[:]); err != nil {
				t.Error(err)
				return
			}
			close(first)
			if _, err := io.Copy(io.Discard, r.Body); err != nil {
				t.Error(err)
				return
			}
			w.WriteHeader(204)
		}))
		conn := l.connect(t, l.target)
		ctx, cancel := context.WithTimeout(l.ctx, 4*time.Second)
		defer cancel()
		body, writer := io.Pipe()
		done := make(chan error, 1)
		go func() {
			_, err := io.WriteString(writer, "{")
			if err == nil {
				select {
				case <-first:
					// Graceful drain must preserve a started stream through EOF.
					if edge {
						_, err = l.admin("POST", "drain_listeners?graceful&skip_exit")
					}
					if err == nil {
						_, err = io.WriteString(writer, "}")
					}
				case <-ctx.Done():
					err = ctx.Err()
				}
			}
			writer.CloseWithError(err)
			done <- err
		}()
		send(t, conn, spoof(request(t, ctx, "", "upload", chat, body)), 204)
		check(t, <-done)
	})
}

func TestV53(t *testing.T) {
	t.Run("SlowReader", slowReader)
	withLedger(t, "StreamCancel", streamCancel)
}

func slowReader(t *testing.T) {
	paths(t, func(t *testing.T, edge bool) {
		l := newLab(t)
		allow, pressure, quit := make(chan struct{}), make(chan struct{}), make(chan struct{})
		l.start(t, edge, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == "GET" {
				w.WriteHeader(204)
				return
			}
			defer close(quit)
			if _, err := io.Copy(io.Discard, r.Body); err != nil {
				t.Error(err)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			rc := http.NewResponseController(w)
			write := func(frame string) bool {
				if rc.SetWriteDeadline(time.Now().Add(5*time.Second)) != nil {
					return false
				}
				_, err := io.WriteString(w, frame)
				return err == nil && rc.Flush() == nil
			}
			if !write("data: first\n\n") {
				t.Error("first flush failed")
				return
			}
			select {
			case <-allow:
			case <-r.Context().Done():
				return
			}
			// The client stops reading. Send one full H2 credit window,
			// then keep trying to write while a sibling uses this connection.
			frame := "data: " + strings.Repeat("a", 16376) + "\n\n"
			for i := 0; i < 1024; i++ {
				if !write(frame) {
					if r.Context().Err() == nil {
						t.Error("writer exited before stream cancellation")
					}
					return
				}
				if i == 3 {
					close(pressure)
				}
			}
			t.Error("unread stream consumed 16 MiB without backpressure")
		}))
		conn := l.connect(t, l.target)
		ctx, cancel := context.WithCancel(l.ctx)
		defer cancel()
		resp := send(t, conn, request(t, ctx, "", "slow", chat, strings.NewReader(input)), 200)
		line, err := bufio.NewReader(resp.Body).ReadString('\n')
		check(t, err)
		if line != "data: first\n" {
			t.Fatal("missing first event")
		}
		close(allow)
		select {
		case <-pressure:
		case <-l.ctx.Done():
			t.Fatal("slow reader did not reach flow-control window")
		}
		sibling := func() { send(t, conn, request(t, l.ctx, "", "", "/gw/v1/requests/"+subject, nil), 204) }
		sibling()
		cancel()
		resp.Body.Close()
		select {
		case <-quit:
		case <-time.After(2 * time.Second):
			t.Fatal("Go writer not released")
		}
		sibling()
	})
}
