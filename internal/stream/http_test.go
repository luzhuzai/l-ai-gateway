package stream_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/stream"
)

// Stop reading one HTTP/2 response. Its DATA window fills, but a second
// stream on the same TLS connection can finish before and after the reset.
func TestV21HTTP2FlowControl(t *testing.T) {
	testHTTP2SlowStream(t, false)
}

func TestHTTP2CancelOneStream(t *testing.T) {
	testHTTP2SlowStream(t, true)
}

func testHTTP2SlowStream(t *testing.T, clientCancel bool) {
	ctx, stop := context.WithTimeout(t.Context(), 6*time.Second)
	defer stop()
	budget := stream.NewBudget(256 << 10)
	type outcome struct {
		peer                         string
		failed, cancelled, committed bool
	}
	done := make(chan outcome, 1)
	sendLarge := make(chan struct{})
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempt, cancel := context.WithCancel(r.Context())
		defer cancel()
		c := config(cancel)
		c.Budget = budget
		if r.URL.Path == "/slow" {
			c.WriteTimeout = 250 * time.Millisecond
			if clientCancel {
				// The cancellation must interrupt the write before the test
				// deadline, independently of the per-frame timer.
				c.WriteTimeout = 10 * time.Second
			}
		}
		w.Header().Set("X-Test-Peer", r.RemoteAddr)
		s, err := stream.New(r.Context(), wrapper{w}, c)
		if err != nil {
			t.Error(err)
			return
		}
		defer s.Close()
		if err = s.Emit(text); err != nil {
			t.Error(err)
			return
		}
		if r.URL.Path == "/slow" {
			select {
			case <-sendLarge:
			case <-ctx.Done():
				return
			case <-r.Context().Done():
				return
			}
			err = s.Emit(domain.Event{Kind: domain.TextDelta, Text: strings.Repeat("x", 128<<10)})
			done <- outcome{r.RemoteAddr, err != nil, attempt.Err() != nil, s.Committed()}
			return
		}
		if err = s.Emit(finish); err == nil {
			err = s.Emit(end)
		}
		if err != nil {
			t.Error(err)
		}
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()
	tr := server.Client().Transport.(*http.Transport).Clone()
	tr.HTTP2 = &http.HTTP2Config{MaxReceiveBufferPerStream: 16 << 10}
	defer tr.CloseIdleConnections()
	get := func(path string) *http.Response {
		t.Helper()
		r, err := http.NewRequestWithContext(ctx, "GET", server.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := tr.RoundTrip(r)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != 200 || res.ProtoMajor != 2 || res.TLS.NegotiatedProtocol != "h2" || len(res.TLS.VerifiedChains) == 0 {
			res.Body.Close()
			t.Fatal("expected authenticated TLS h2")
		}
		return res
	}
	slow := get("/slow")
	defer slow.Body.Close()
	peer := slow.Header.Get("X-Test-Peer")
	checkPeer := func() {
		t.Helper()
		res := get("/fast")
		defer res.Body.Close()
		data, err := io.ReadAll(io.LimitReader(res.Body, 4096))
		if err != nil || res.Header.Get("X-Test-Peer") != peer || !bytes.HasSuffix(data, []byte("data: [DONE]\n\n")) {
			t.Fatal("sibling did not complete on the same connection")
		}
	}
	close(sendLarge)
	// Read beyond the first small event to prove the large write has
	// actually started, then stop advancing this stream's DATA window.
	if _, err := io.CopyN(io.Discard, slow.Body, 1024); err != nil {
		t.Fatal(err)
	}
	checkPeer()
	if clientCancel {
		select {
		case <-done:
			t.Fatal("slow stream ended before client cancellation")
		default:
		}
		slow.Body.Close()
	}
	select {
	case got := <-done:
		if got.peer != peer || !got.failed || !got.cancelled || !got.committed {
			t.Fatalf("slow response failed=%t canceled=%t committed=%t", got.failed, got.cancelled, got.committed)
		}
	case <-ctx.Done():
		t.Fatal("blocked stream did not exit")
	}
	checkPeer()
	if budget.Used() != 0 || budget.Charged() != 0 {
		t.Fatal("leaked stream bytes")
	}
}

func TestHTTP1CancelAfterFirst(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	budget := stream.NewBudget(4096)
	result := make(chan bool, 1)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempt, abort := context.WithCancel(ctx)
		defer abort()
		c := config(abort)
		c.Budget = budget
		s, err := stream.New(r.Context(), w, c)
		if err != nil {
			t.Error(err)
			return
		}
		defer s.Close()
		if err = s.Emit(text); err != nil {
			t.Error(err)
			return
		}
		select {
		case <-r.Context().Done():
			s.Close()
			result <- attempt.Err() != nil && s.Committed() && budget.Charged() == 0 && s.Emit(end) != nil
		case <-ctx.Done():
			t.Error("HTTP/1 request was not canceled")
		}
	}))
	defer server.Close()
	req, err := http.NewRequestWithContext(ctx, "GET", server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if res.ProtoMajor != 1 || len(res.TLS.VerifiedChains) == 0 {
		res.Body.Close()
		t.Fatal("expected verified HTTP/1.1")
	}
	_, err = io.CopyN(io.Discard, res.Body, 1)
	res.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	select {
	case ok := <-result:
		if !ok {
			t.Fatal("failed to release HTTP/1.1 stream")
		}
	case <-ctx.Done():
		t.Fatal("handler did not return")
	}
}
