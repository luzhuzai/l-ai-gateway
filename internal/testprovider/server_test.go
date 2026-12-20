package testprovider_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"
	"time"
	"unicode/utf8"

	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/testclock"
	"github.com/luzhuzai/l-ai-gateway/internal/testprovider"
)

const (
	chat   = "/v1/chat/completions"
	stream = `{"model":"fake-text-a","messages":[{"role":"user","content":"synthetic"}],"max_completion_tokens":256,"stream":true}`
)

func start(t *testing.T, cfg testprovider.Config) (*testprovider.Server, *http.Client) {
	t.Helper()
	s, err := testprovider.Start(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	client := &http.Client{
		Transport: &http.Transport{}, Timeout: 5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	t.Cleanup(client.CloseIdleConnections)
	return s, client
}

func post(t *testing.T, ctx context.Context, client *http.Client, url, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, "POST", url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func event(t *testing.T, r *bufio.Reader) []byte {
	t.Helper()
	line, err := r.ReadBytes('\n')
	if err != nil || !bytes.HasPrefix(line, []byte("data: ")) || !utf8.Valid(line) {
		t.Fatalf("bad SSE data line, size %d, error %v", len(line), err)
	}
	if b, err := r.ReadByte(); err != nil || b != '\n' {
		t.Fatal("missing SSE separator")
	}
	return line[len("data: ") : len(line)-1]
}

type chunk struct {
	Choices []struct {
		Delta  struct{ Role, Content string }
		Finish string `json:"finish_reason"`
	}
	Usage *struct {
		Completion int `json:"completion_tokens"`
	}
}

func decode(t *testing.T, data []byte) chunk {
	t.Helper()
	var c chunk
	if err := json.Unmarshal(data, &c); err != nil {
		t.Fatal("invalid chunk")
	}
	return c
}

func TestV06SeededSplit(t *testing.T) {
	s, client := start(t, testprovider.Config{
		Seed: 31, Events: 5, Framing: "split", Clock: testclock.New(time.Unix(1, 0)),
	})
	var first [][]byte
	for n := 1; n <= 2; n++ {
		resp := post(t, t.Context(), client, s.URL+chat, stream)
		if resp.StatusCode != 200 || resp.Proto != "HTTP/1.1" || resp.Header.Get("Content-Type") != "text/event-stream" ||
			resp.Header.Get("X-Request-Id") != fmt.Sprintf("fake-%d", n) {
			t.Fatal("unexpected stream headers")
		}
		r := bufio.NewReader(iotest.OneByteReader(io.LimitReader(resp.Body, 64<<10)))
		for i := 1; i <= 5; i++ {
			data := event(t, r)
			c := decode(t, data)
			if len(c.Choices) != 1 || !strings.HasPrefix(c.Choices[0].Delta.Content, fmt.Sprintf("%d:", i)) ||
				!strings.Contains(c.Choices[0].Delta.Content, "界") {
				t.Fatalf("wrong text at event %d", i)
			}
			if n == 1 {
				first = append(first, data)
			} else if !bytes.Equal(first[i-1], data) {
				t.Fatalf("seed replay diverged at event %d", i)
			}
		}
		if c := decode(t, event(t, r)); len(c.Choices) != 1 || c.Choices[0].Finish != "stop" {
			t.Fatal("missing finish")
		}
		if c := decode(t, event(t, r)); len(c.Choices) != 0 || c.Usage == nil || c.Usage.Completion != 5 {
			t.Fatal("missing usage")
		}
		if string(event(t, r)) != "[DONE]" {
			t.Fatal("missing end")
		}
		if _, err := r.ReadByte(); err != io.EOF {
			t.Fatalf("expected clean EOF, got %v", err)
		}
		resp.Body.Close()
	}
	if got := s.Received(); got != 2 {
		t.Fatalf("physical requests = %d, want 2", got)
	}
}

const waitLimit = 5 * time.Second

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(waitLimit):
		t.Fatal("timeout waiting for server signal")
		var zero T
		return zero
	}
}

func dial(t *testing.T, s *testprovider.Server) net.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	c, err := (&net.Dialer{}).DialContext(ctx, "tcp", strings.TrimPrefix(s.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	if err := c.SetDeadline(time.Now().Add(waitLimit)); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestV07ReceivedBeforeDisconnect(t *testing.T) {
	records := make(chan testprovider.Evidence, 2)
	s, _ := start(t, testprovider.Config{
		Fault: "disconnect-before", Observe: func(e testprovider.Evidence) { records <- e },
	})
	c := dial(t, s)
	// Withhold the entire body until the receipt is observable.
	if _, err := fmt.Fprintf(c, "POST %s HTTP/1.1\r\nHost: localhost\r\nContent-Length: %d\r\n\r\n", chat, len(stream)); err != nil {
		t.Fatal(err)
	}
	got := receive(t, records)
	if got.Number != 1 || got.Outcome != "received" || s.Received() != 1 {
		t.Fatal("request not counted before body read")
	}
	if _, err := io.WriteString(c, stream); err != nil {
		t.Fatal(err)
	}
	if n, err := c.Read(make([]byte, 1)); n != 0 || err != io.EOF {
		t.Fatalf("expected no HTTP response, got %d byte(s), error %v", n, err)
	}
	end := receive(t, records)
	if end.Number != got.Number || end.Outcome != "disconnect-before" || end.Sent != 0 ||
		!end.FirstContentAt.IsZero() || end.FinishedAt.Before(got.ReceivedAt) || s.Received() != 1 {
		t.Fatalf("lost receipt or unexpected output: %+v", end)
	}
}

func TestV07DisconnectBeforeContinue(t *testing.T) {
	records := make(chan testprovider.Evidence, 2)
	s, _ := start(t, testprovider.Config{
		Fault: "disconnect-before", Observe: func(e testprovider.Evidence) { records <- e },
	})
	c := dial(t, s)
	// A client waiting for 100 Continue sends no body until the server replies.
	if _, err := fmt.Fprintf(c, "POST %s HTTP/1.1\r\nHost: localhost\r\nExpect: 100-continue\r\nContent-Length: %d\r\n\r\n", chat, len(stream)); err != nil {
		t.Fatal(err)
	}
	if n, err := c.Read(make([]byte, 1)); n != 0 || err != io.EOF {
		t.Fatalf("expected disconnect without even a provisional response, got %d byte(s), error %v", n, err)
	}
	begin, end := receive(t, records), receive(t, records)
	if begin.Outcome != "received" || begin.Number != 1 || end.Number != begin.Number ||
		end.Outcome != "disconnect-before" || end.Sent != 0 || !end.FirstContentAt.IsZero() || s.Received() != 1 {
		t.Fatalf("unexpected disconnect evidence: %+v, %+v", begin, end)
	}
}

// Wait for registration before advancing virtual time, including when the
// client reads a flushed event before the writer schedules the next one.
type observedClock struct {
	*testclock.Clock
	armed chan scheduled
}

type scheduled struct {
	ports.Timer
	delay time.Duration
}

func (c *observedClock) NewTimer(d time.Duration) ports.Timer {
	timer := c.Clock.NewTimer(d)
	c.armed <- scheduled{timer, d}
	return timer
}

func TestV08CancelAfterThirdEvent(t *testing.T) {
	const interval = 40 * time.Millisecond
	clock := &observedClock{testclock.New(time.Unix(1, 0)), make(chan scheduled, 4)}
	records := make(chan testprovider.Evidence, 2)
	s, client := start(t, testprovider.Config{
		Events: 200, Interval: interval, Clock: clock,
		Observe: func(e testprovider.Evidence) { records <- e },
	})
	// A client timeout must not be mistaken for the explicit cancel below.
	client.Timeout = 3 * waitLimit
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	resp := post(t, ctx, client, s.URL+chat, stream)
	receipt := receive(t, records)
	r := bufio.NewReader(io.LimitReader(resp.Body, 64<<10))
	for i := 1; i <= 3; i++ {
		if i > 1 {
			receive(t, clock.armed)
			clock.Advance(interval)
		}
		c := decode(t, event(t, r))
		if len(c.Choices) != 1 || c.Choices[0].Delta.Content == "" {
			t.Fatalf("missing content %d", i)
		}
	}
	cancel()
	last := receive(t, clock.armed)
	end := receive(t, records)
	if end.Outcome != "cancelled" || end.Sent != 3 || end.Number != receipt.Number ||
		end.FinishedAt.Sub(receipt.ReceivedAt) != 2*interval || s.Received() != 1 {
		t.Fatalf("cancellation not observed: %+v", end)
	}
	if last.Stop() {
		t.Fatal("sender left a pending timer")
	}
}

func TestCancelDuringFirstDelay(t *testing.T) {
	const delay = 300 * time.Millisecond
	clock := &observedClock{testclock.New(time.Unix(1, 0)), make(chan scheduled, 2)}
	records := make(chan testprovider.Evidence, 4)
	s, client := start(t, testprovider.Config{
		Role: true, Events: 1, FirstDelay: delay, Clock: clock,
		Observe: func(e testprovider.Evidence) { records <- e },
	})
	client.Timeout = 3 * waitLimit
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	first := post(t, ctx, client, s.URL+chat, stream)
	r := bufio.NewReader(io.LimitReader(first.Body, 8192))
	if c := decode(t, event(t, r)); len(c.Choices) != 1 || c.Choices[0].Delta.Role != "assistant" || c.Choices[0].Delta.Content != "" {
		t.Fatal("expected only a role before the delay")
	}
	firstID, timer := receive(t, records).Number, receive(t, clock.armed)
	second := post(t, t.Context(), client, s.URL+chat, stream)
	secondID := receive(t, records).Number
	receive(t, clock.armed)

	// Both senders are waiting for the same tick. Only the first should exit.
	cancel()
	end := receive(t, records)
	if end.Number != firstID || end.Outcome != "cancelled" || end.Sent != 0 ||
		!end.FirstContentAt.IsZero() || timer.Stop() {
		t.Fatalf("cancelled role-only stream left content or a timer: %+v", end)
	}
	clock.Advance(delay)
	if !bytes.HasSuffix(readBody(t, second), []byte("data: [DONE]\n\n")) {
		t.Fatal("cancellation interrupted the other stream")
	}
	end = receive(t, records)
	if end.Number != secondID || firstID == secondID || end.Outcome != "complete" ||
		end.Sent != 1 || end.FirstContentAt.Sub(end.ReceivedAt) != delay || s.Received() != 2 {
		t.Fatalf("unexpected second stream evidence: %+v", end)
	}
}

func TestRejectUnsafeConfig(t *testing.T) {
	for _, cfg := range []testprovider.Config{
		{Listen: ":0"}, {Listen: "0.0.0.0:0"}, {Listen: "[::]:0"}, {Listen: "localhost:0"},
		{Listen: "192.0.2.1:0"}, {Listen: "127.0.0.1:65536"}, {Fault: "unknown"}, {Framing: "unknown"},
		{Events: -1}, {Events: 4097}, {FirstDelay: -1}, {Interval: -1},
	} {
		if s, err := testprovider.Start(cfg); err == nil {
			s.Close()
			t.Errorf("accepted invalid config %+v", cfg)
		}
	}
}

func TestNoHTTPControls(t *testing.T) {
	s, client := start(t, testprovider.Config{Events: 2, Seed: 31})
	ref := readBody(t, post(t, t.Context(), client, s.URL+chat, stream))
	for _, path := range []string{"/control", "/stats", chat + "/429"} {
		if resp := post(t, t.Context(), client, s.URL+path, "{}"); resp.StatusCode != 404 {
			t.Fatalf("unexpected route %s", path)
		}
	}
	req, err := http.NewRequestWithContext(t.Context(), "POST", s.URL+chat+"?scenario=disconnect-before&fault=429&seed=32",
		strings.NewReader(`{"stream":true,"fault":"307","scenario":"oversize","events":1,"seed":33,"model":"disconnect-after"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Test-Scenario", "429")
	req.Header.Set("X-Fault", "disconnect-after")
	req.Header.Set("X-Request-Id", "untrusted")
	req.Header.Set("Expect", "100-continue")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("X-Request-Id") != "fake-2" ||
		!bytes.Equal(readBody(t, resp), ref) || s.Received() != 2 {
		t.Fatal("client influenced scenario, ID or physical count")
	}
}

func TestInvalidBodiesCounted(t *testing.T) {
	s, client := start(t, testprovider.Config{})
	for i, tc := range []struct {
		body   string
		status int
	}{
		{"{", 400}, {"{}{}", 400}, {"null", 400}, {`{"stream":42}`, 400},
		{strings.Repeat(" ", 1<<20) + "{}", 413},
	} {
		resp := post(t, t.Context(), client, s.URL+chat, tc.body)
		if resp.StatusCode != tc.status || s.Received() != uint64(i+1) {
			t.Fatalf("case %d: got %d, count %d", i, resp.StatusCode, s.Received())
		}
	}
}

func TestCloseJoinsSenders(t *testing.T) {
	const n = 8
	clock := &observedClock{testclock.New(time.Unix(1, 0)), make(chan scheduled, n)}
	records := make(chan testprovider.Evidence, 2*n)
	s, client := start(t, testprovider.Config{
		Role: true, FirstDelay: time.Minute, Clock: clock,
		Observe: func(e testprovider.Evidence) { records <- e },
	})
	var pending []ports.Timer
	for range n {
		resp := post(t, t.Context(), client, s.URL+chat, stream)
		if resp.StatusCode != 200 || receive(t, records).Outcome != "received" {
			t.Fatal("failed to start stream")
		}
		pending = append(pending, receive(t, clock.armed))
	}
	// Keep all client bodies open. Only shutdown can release these senders.
	closed := make(chan error, 1)
	go func() { closed <- s.Close() }()
	if err := receive(t, closed); err != nil {
		t.Fatal(err)
	}
	if len(records) != n || s.Received() != n {
		t.Fatal("Close returned without joining all handlers")
	}
	seen := make(map[uint64]bool)
	for _, timer := range pending {
		end := <-records
		if timer.Stop() || end.Outcome != "shutdown" || end.Sent != 0 || !end.FirstContentAt.IsZero() ||
			end.Number < 1 || end.Number > n || seen[end.Number] {
			t.Fatalf("leaked timer or incorrect sender exit: %+v", end)
		}
		seen[end.Number] = true
	}
}
