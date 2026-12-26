package h3_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/testclock"
	"github.com/luzhuzai/l-ai-gateway/internal/testprovider"
)

func TestGateway(t *testing.T) {
	if os.Getenv("TEST_DATABASE_URL") == "" {
		t.Skip("V37–V39 require local PostgreSQL 16 gateway_ledger_test via TEST_DATABASE_URL")
	}
	exe := filepath.Join(t.TempDir(), "gateway")
	ctx, stop := context.WithTimeout(t.Context(), time.Minute)
	defer stop()
	if out, err := exec.CommandContext(ctx, "go", "build", "-race", "-o", exe, "../../../cmd/gateway").CombinedOutput(); err != nil {
		t.Fatalf("gateway build: %v %s", err, out)
	}
	t.Run("default_off", func(t *testing.T) {
		f := start(t, exe, testprovider.Config{}, false)
		socket, err := net.ListenPacket("udp", f.addr2)
		check(t, err)
		socket.Close()
		f.audit(t, 0, 0)
	})
	t.Run("V37", func(t *testing.T) { siblings(t, exe) })
	t.Run("V38", func(t *testing.T) { sameKey(t, exe) })
	t.Run("interrupted", func(t *testing.T) {
		f := start(t, exe, testprovider.Config{Fault: "disconnect-after"}, true)
		for _, proto := range []int{2, 3} {
			r := f.want(t, proto, chat, "broken"+strconv.Itoa(proto), f.token, 200)
			errorFrame(t, r)
			f.count(t, 1, "SELECT count(*) FROM attempts WHERE request_id=$1 AND status='UNKNOWN' AND billing_status='PENDING'", r.id)
		}
		f.audit(t, 0, 2)
	})
	t.Run("upload_timeout", func(t *testing.T) {
		t.Parallel()
		f := start(t, exe, testprovider.Config{}, true)
		reader, writer := io.Pipe()
		defer writer.Close()
		req, err := http.NewRequestWithContext(f.ctx, "POST", "https://"+f.addr3+chat, reader)
		check(t, err)
		req.Host = "127.0.0.1"
		req.Header.Set("Authorization", "Bearer "+f.token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", "synthetic-operation-upload")
		started := time.Now()
		r := read(f.h3.RoundTrip(req))
		check(t, r.err)
		elapsed := time.Since(started)
		if elapsed < 15*time.Second || elapsed > 20*time.Second || r.code != 504 || !bytes.Contains(r.data, []byte("deadline_exceeded")) {
			t.Fatalf("blocked upload HTTP %d after %v", r.code, elapsed)
		}
		f.want(t, 3, "/readyz", "", "", 200)
		if f.handshakes.Load() != 1 {
			t.Fatal("read timeout closed connection")
		}
		f.audit(t, 0, 0)
	})
	t.Run("V39_drain", func(t *testing.T) { t.Parallel(); drain(t, exe) })
	t.Run("V39_first_timeout", func(t *testing.T) { t.Parallel(); timeout(t, exe, true) })
	t.Run("V39_idle_timeout", func(t *testing.T) { t.Parallel(); timeout(t, exe, false) })
}

// Advance only the G03 timers marked as barriers. Real network, gateway,
// billing and process deadlines continue to run on wall time.
const pause = time.Hour

type gate struct {
	ports.WallClock
	manual *testclock.Clock
	armed  chan struct{}
}

func newGate() *gate {
	return &gate{manual: testclock.New(time.Unix(100, 0)), armed: make(chan struct{}, 4)}
}

func (g *gate) NewTimer(d time.Duration) ports.Timer {
	if d != pause {
		return g.WallClock.NewTimer(d)
	}
	timer := g.manual.NewTimer(d)
	select {
	case g.armed <- struct{}{}:
	default:
	}
	return timer
}

func (g *gate) wait(t *testing.T, ctx context.Context) {
	t.Helper()
	select {
	case <-g.armed:
	case <-ctx.Done():
		t.Fatal("G03 did not reach barrier")
	}
}

func (f *fixture) evidence(t *testing.T, number uint64, outcome string, sent int) {
	t.Helper()
	select {
	case v := <-f.finished:
		if v.Number != number || v.Outcome != outcome || v.Sent != sent {
			t.Fatalf("upstream %d: %s sent=%d", v.Number, v.Outcome, v.Sent)
		}
	case <-f.ctx.Done():
		t.Fatal("upstream did not exit")
	}
}

func (f *fixture) first(t *testing.T, key string) (string, io.ReadCloser) {
	t.Helper()
	r, err := f.request(f.ctx, 3, chat, key, f.token)
	check(t, err)
	t.Cleanup(func() { r.Body.Close() })
	b := bufio.NewReader(r.Body)
	line, err := b.ReadString('\n')
	check(t, err)
	if r.StatusCode != 200 || r.Header.Get("Content-Type") != "text/event-stream" || !strings.Contains(line, `"content":"1:`) {
		t.Fatalf("missing first content, HTTP %d", r.StatusCode)
	}
	return r.Header.Get("X-Request-Id"), struct {
		io.Reader
		io.Closer
	}{b, r.Body}
}

func complete(t *testing.T, b []byte) {
	t.Helper()
	if !bytes.Contains(b, []byte(`"finish_reason":"stop"`)) || !bytes.Contains(b, []byte(`"total_tokens":3`)) || bytes.Contains(b, []byte("event: error")) ||
		bytes.Count(b, []byte("[DONE]")) != 1 || !bytes.HasSuffix(b, []byte("data: [DONE]\n\n")) {
		t.Fatal("incomplete or repeated SSE terminal")
	}
}

func errorFrame(t *testing.T, r result) {
	t.Helper()
	if r.media != "text/event-stream" || bytes.Count(r.data, []byte("event: error\ndata: ")) != 1 || bytes.Contains(r.data, []byte("[DONE]")) ||
		!bytes.Contains(r.data, []byte("upstream_interrupted")) || !bytes.Contains(r.data, []byte(r.id)) {
		t.Fatal("incorrect SSE interruption")
	}
}

func siblings(t *testing.T, exe string) {
	g := newGate()
	f := start(t, exe, testprovider.Config{Clock: g, Interval: pause, Role: true}, true)
	first, a := f.first(t, "cancel")
	g.wait(t, f.ctx)
	second, b := f.first(t, "sibling")
	g.wait(t, f.ctx)
	f.count(t, 2, "SELECT count(*) FROM attempts WHERE status='STREAMING' AND billing_status='HELD'")
	check(t, a.Close())
	f.evidence(t, 1, "cancelled", 1)
	g.manual.Advance(pause)
	data, err := io.ReadAll(io.LimitReader(b, 1<<20))
	check(t, err)
	complete(t, data)
	f.evidence(t, 2, "complete", 2)
	state := f.want(t, 3, lookup+second, "", f.token, 200)
	if !bytes.Contains(state.data, []byte(`"billing_status":"SETTLED"`)) {
		t.Fatal("missing successful sibling")
	}
	if _, ok := f.h3.ConnectionStats(f.addr3); !ok || f.handshakes.Load() != 1 {
		t.Fatalf("expected one pooled QUIC connection, handshakes=%d", f.handshakes.Load())
	}
	f.audit(t, 1, 1)
	f.count(t, 1, `SELECT count(*) FROM attempts WHERE request_id=$1 AND provider_request_id='fake-1' AND status='CANCELLED'
 AND billing_status='PENDING' AND finish_meta @> '{"committed":true,"cancel_requested":true,"streamed":true}'`, first)
	f.count(t, 1, "SELECT count(*) FROM attempts WHERE request_id=$1 AND provider_request_id='fake-2' AND status='SUCCEEDED'", second)
	t.Log("verified h3 TLS1.3 handshakes=1 active=2 cancelled=1 complete=1 subsequent lookup=200")
}

func sameKey(t *testing.T, exe string) {
	g := newGate()
	f := start(t, exe, testprovider.Config{Clock: g, FirstDelay: pause}, true)
	for _, proto := range []int{2, 3} {
		f.want(t, proto, chat, "unauth", "", 401)
	}
	responses := make(chan result, 2)
	open := make(chan struct{})
	var ready, done sync.WaitGroup
	ready.Add(2)
	ctx, cancel := context.WithCancel(f.ctx)
	defer func() { cancel(); done.Wait() }()
	for _, proto := range []int{2, 3} {
		done.Go(func() {
			ready.Done()
			<-open
			responses <- read(f.request(ctx, proto, chat, "shared", f.token))
		})
	}
	ready.Wait()
	close(open)
	conflict := <-responses
	check(t, conflict.err)
	var problem struct {
		Error struct {
			Code string
			ID   string `json:"request_id"`
		}
	}
	check(t, json.Unmarshal(conflict.data, &problem))
	if conflict.code != 409 || problem.Error.Code != "request_exists" {
		t.Fatalf("conflict HTTP %d", conflict.code)
	}
	g.wait(t, f.ctx)
	f.count(t, 1, "SELECT count(*) FROM attempts WHERE request_id=$1 AND billing_status='HELD'", problem.Error.ID)
	g.manual.Advance(pause)
	win := <-responses
	check(t, win.err)
	if win.code != 200 || win.id != problem.Error.ID {
		t.Fatal("missing winner or wrong conflict pointer")
	}
	complete(t, win.data)
	for _, proto := range []int{2, 3} {
		f.want(t, proto, lookup+win.id, "", f.other, 404)
		f.want(t, proto, lookup+win.id, "", f.token, 200)
	}
	// An unknown-length GET carrying DATA must still fail shared validation.
	r, err := http.NewRequestWithContext(ctx, "GET", "https://"+f.addr3+lookup+win.id, io.NopCloser(strings.NewReader("x")))
	check(t, err)
	r.Host = "127.0.0.1"
	r.Header.Set("Authorization", "Bearer "+f.token)
	bad := read(f.h3.RoundTrip(r))
	check(t, bad.err)
	if bad.code != 400 {
		t.Fatalf("GET with DATA: HTTP %d", bad.code)
	}
	f.audit(t, 1, 0)
	t.Log("verified h2+h3 same key success=1 conflict=1 same original id, missing auth=401 cross-tenant=404")
}

func drain(t *testing.T, exe string) {
	g := newGate()
	const slow = 5250 * time.Millisecond
	f := start(t, exe, testprovider.Config{Clock: g, Role: true, FirstDelay: slow, Interval: pause}, true)
	started := time.Now()
	id, stream := f.first(t, "drain")
	elapsed := time.Since(started)
	if elapsed < slow || elapsed >= 25*time.Second {
		t.Fatalf("time to first content %v", elapsed)
	}
	g.wait(t, f.ctx)
	f.count(t, 1, "SELECT count(*) FROM attempts WHERE request_id=$1 AND status='STREAMING' AND billing_status='HELD'", id)
	started = time.Now()
	f.signal()
	// A draining peer is removed from the reusable pool on GOAWAY.
	waitFor(t, f.ctx, "GOAWAY", func() bool { _, ok := f.h3.ConnectionStats(f.addr3); return !ok })
	g.manual.Advance(pause)
	b, err := io.ReadAll(io.LimitReader(stream, 1<<20))
	check(t, err)
	complete(t, b)
	f.evidence(t, 1, "complete", 2)
	f.shutdown()
	drained := time.Since(started)
	if drained >= 5*time.Second {
		t.Fatalf("SIGTERM drain %v", drained)
	}
	f.audit(t, 1, 0)
	t.Logf("first content=%v SIGTERM to exit=%v", elapsed, drained)
}

func timeout(t *testing.T, exe string, first bool) {
	c := testprovider.Config{Clock: newGate(), Role: true}
	limit, code, sent := 20*time.Second, 200, 1
	if first {
		c.FirstDelay = pause
		limit, code, sent = 25*time.Second, 504, 0
	} else {
		c.Interval = pause
	}
	f := start(t, exe, c, true)
	started := time.Now()
	r := f.want(t, 3, chat, "timeout", f.token, code)
	elapsed := time.Since(started)
	if elapsed < limit || elapsed > limit+5*time.Second {
		t.Fatalf("elapsed=%v expected %v", elapsed, limit)
	}
	if first {
		if r.media != "application/json" || !bytes.Contains(r.data, []byte("deadline_exceeded")) {
			t.Fatal("wrong pre-commit timeout")
		}
	} else {
		errorFrame(t, r)
	}
	f.evidence(t, 1, "cancelled", sent)
	f.audit(t, 0, 1)
	f.count(t, 1, "SELECT count(*) FROM attempts WHERE request_id=$1 AND status='CANCELLED' AND billing_status='PENDING'", r.id)
	t.Logf("limit=%v elapsed=%v HTTP %d", limit, elapsed, code)
}
