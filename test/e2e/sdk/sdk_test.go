package sdk_test

import (
	"context"
	"crypto/x509"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/testprovider"
	sdk "github.com/luzhuzai/l-ai-gateway/sdk/go"
)

const (
	chatPath  = "/v1/chat/completions"
	requestID = "018f9c20-1111-7111-8111-111111111111"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func gateway(t *testing.T, handler http.Handler) (*httptest.Server, sdk.Config) {
	t.Helper()
	s := httptest.NewUnstartedServer(handler)
	s.EnableHTTP2 = true
	s.StartTLS()
	t.Cleanup(s.Close)
	roots := x509.NewCertPool()
	roots.AddCert(s.Certificate())
	return s, sdk.Config{BaseURL: s.URL, Token: "synthetic-token", RootCAs: roots, Timeout: 5 * time.Second}
}

func client(t *testing.T, cfg sdk.Config) *sdk.Client {
	t.Helper()
	c, err := sdk.New(cfg)
	check(t, err)
	t.Cleanup(func() { check(t, c.Close()) })
	return c
}

func input() sdk.ChatInput {
	return sdk.ChatInput{Model: "chat-standard", Messages: []sdk.Message{{Role: "user", Content: "synthetic-marker"}}, MaxCompletionTokens: 8, Stream: true}
}

func TestV40(t *testing.T) {
	up, err := testprovider.Start(testprovider.Config{Seed: 31, Events: 2, Framing: "split"})
	check(t, err)
	defer up.Close()
	var posts atomic.Int32
	udp, cfg := blackhole(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 2 || r.Method != "POST" || r.URL.Path != chatPath || r.Header.Get("Idempotency-Key") == "" || r.Header.Get("Authorization") != "Bearer synthetic-token" {
			t.Error("unexpected request")
			return
		}
		posts.Add(1)
		ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, "POST", up.URL+chatPath, r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			t.Error(err)
			return
		}
		defer resp.Body.Close()
		w.Header().Set("X-Request-Id", requestID)
		w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
		_, _ = io.Copy(w, resp.Body)
	}))
	// No QUIC handshake can finish on this UDP socket.
	cfg.HandshakeTimeout = 150 * time.Millisecond
	c := client(t, cfg)
	op, err := c.PrepareChat("", "", input())
	check(t, err)
	got, err := op.Do(t.Context())
	check(t, err)
	if !got.Fallback || got.Protocol != "h2" || got.RequestID != requestID || got.Partial || got.TTFT == nil || got.Text == "" || posts.Load() != 1 || up.Received() != 1 {
		t.Fatalf("audit=%+v posts=%d physical=%d", got.Audit, posts.Load(), up.Received())
	}
	check(t, udp.SetReadDeadline(time.Now().Add(time.Second)))
	_, _, err = udp.ReadFrom(make([]byte, 1500))
	check(t, err)
}
