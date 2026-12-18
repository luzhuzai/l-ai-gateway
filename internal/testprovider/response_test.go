package testprovider_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/luzhuzai/l-ai-gateway/internal/testclock"
	"github.com/luzhuzai/l-ai-gateway/internal/testprovider"
)

// Inspect HTTP chunk boundaries directly. A TCP Read can coalesce writes
// and the Go client normally strips chunk framing.
func TestWireFraming(t *testing.T) {
	for _, mode := range []string{"split", "merge"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := start(t, testprovider.Config{Events: 2, Framing: mode})
			conn := dial(t, s)
			if _, err := fmt.Fprintf(conn, "POST %s HTTP/1.1\r\nHost: localhost\r\nContent-Length: %d\r\n\r\n%s", chat, len(stream), stream); err != nil {
				t.Fatal(err)
			}
			r := bufio.NewReader(io.LimitReader(conn, 8192))
			for {
				line, err := r.ReadString('\n')
				if err != nil {
					t.Fatal(err)
				}
				if line == "\r\n" {
					break
				}
			}
			next := func() []byte {
				line, err := r.ReadString('\n')
				n, parseErr := strconv.ParseUint(strings.TrimSpace(line), 16, 12)
				if err != nil || parseErr != nil || n == 0 {
					t.Fatal("invalid chunk size")
				}
				data := make([]byte, n+2)
				if _, err := io.ReadFull(r, data); err != nil || string(data[n:]) != "\r\n" {
					t.Fatal("bad chunk")
				}
				return data[:n]
			}
			first := next()
			if mode == "merge" {
				if bytes.Count(first, []byte("\n\n")) != 2 {
					t.Fatal("first HTTP chunk must contain two events")
				}
			} else {
				second := next()
				if utf8.Valid(first) || utf8.Valid(second) || !utf8.Valid(append(first, second...)) {
					t.Fatal("UTF-8 was not split across HTTP chunks")
				}
			}
		})
	}
}

func TestRoleAndBenchmarkSchedule(t *testing.T) {
	const first, interval = 300 * time.Millisecond, 40 * time.Millisecond
	clock := &observedClock{testclock.New(time.Unix(1, 0)), make(chan scheduled, 200)}
	records := make(chan testprovider.Evidence, 2)
	s, client := start(t, testprovider.Config{
		Role: true, FirstDelay: first, Interval: interval, Clock: clock,
		Observe: func(e testprovider.Evidence) { records <- e },
	})
	resp := post(t, t.Context(), client, s.URL+chat, stream)
	r := bufio.NewReader(io.LimitReader(resp.Body, 128<<10))
	if c := decode(t, event(t, r)); len(c.Choices) != 1 ||
		c.Choices[0].Delta.Role != "assistant" || c.Choices[0].Delta.Content != "" {
		t.Fatal("expected empty assistant role before delay")
	}
	begin := receive(t, records)
	for i := 1; i <= 200; i++ {
		delay := interval
		if i == 1 {
			delay = first
		}
		if got := receive(t, clock.armed).delay; got != delay {
			t.Fatalf("event %d scheduled after %v, want %v", i, got, delay)
		}
		clock.Advance(delay)
		if c := decode(t, event(t, r)); len(c.Choices) != 1 || !strings.HasPrefix(c.Choices[0].Delta.Content, fmt.Sprintf("%d:", i)) {
			t.Fatalf("out of order at %d", i)
		}
	}
	end := receive(t, records)
	if end.Sent != 200 || end.FirstContentAt.Sub(begin.ReceivedAt) != first ||
		end.FinishedAt.Sub(end.FirstContentAt) != 199*interval || end.Outcome != "complete" {
		t.Fatalf("bad timing: %+v", end)
	}
}

func readBody(t *testing.T, resp *http.Response) []byte {
	t.Helper()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestJSONAndStream(t *testing.T) {
	var previous string
	for _, cfg := range []testprovider.Config{
		{Seed: 31, Events: 3},
		{Seed: 32, Events: 3, OmitUsage: true, Framing: "merge"},
	} {
		s, client := start(t, cfg)
		resp := post(t, t.Context(), client, s.URL+chat, "{}")
		var out struct {
			Object  string
			Choices []struct {
				Message struct{ Role, Content string }
				Finish  string `json:"finish_reason"`
			}
			Usage *struct {
				Total int `json:"total_tokens"`
			}
		}
		data := readBody(t, resp)
		if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/json" ||
			json.Unmarshal(data, &out) != nil || out.Object != "chat.completion" || len(out.Choices) != 1 ||
			out.Choices[0].Message.Role != "assistant" || out.Choices[0].Finish != "stop" ||
			(out.Usage == nil) != cfg.OmitUsage || (out.Usage != nil && out.Usage.Total != 4) {
			t.Fatal("bad JSON completion")
		}
		sse := post(t, t.Context(), client, s.URL+chat, stream)
		r := bufio.NewReader(io.LimitReader(sse.Body, 8192))
		var text string
		for range cfg.Events {
			c := decode(t, event(t, r))
			if len(c.Choices) != 1 {
				t.Fatal("missing text choice")
			}
			text += c.Choices[0].Delta.Content
		}
		if text != out.Choices[0].Message.Content || text == previous {
			t.Fatal("seeded content mismatch")
		}
		previous = text
		if c := decode(t, event(t, r)); len(c.Choices) != 1 || c.Choices[0].Finish != "stop" {
			t.Fatal("missing stop")
		}
		if !cfg.OmitUsage && decode(t, event(t, r)).Usage == nil {
			t.Fatal("missing usage")
		}
		if string(event(t, r)) != "[DONE]" {
			t.Fatal("expected end immediately after final event")
		}
	}
}

func TestDisconnectAfter(t *testing.T) {
	s, client := start(t, testprovider.Config{Fault: "disconnect-after", Events: 2})
	for _, body := range []string{stream, "{}"} {
		resp := post(t, t.Context(), client, s.URL+chat, body)
		b, err := io.ReadAll(io.LimitReader(resp.Body, 8192))
		if err != io.ErrUnexpectedEOF || len(b) == 0 || bytes.Contains(b, []byte("usage")) ||
			bytes.Contains(b, []byte("[DONE]")) || bytes.Contains(b, []byte("stop")) || json.Valid(b) {
			t.Fatalf("expected truncated response, size %d, error %v", len(b), err)
		}
		if body == stream && bytes.Count(b, []byte("\n\n")) != 2 {
			t.Fatal("wrong interruption point")
		}
	}
}

func TestOversize(t *testing.T) {
	s, client := start(t, testprovider.Config{Events: 1, Fault: "oversize"})
	resp := post(t, t.Context(), client, s.URL+chat, stream)
	data := event(t, bufio.NewReader(io.LimitReader(resp.Body, 512<<10)))
	if len(data) <= 256<<10 || len(data) > 257<<10 || !json.Valid(data) {
		t.Fatalf("expected one oversize event, got %d bytes", len(data))
	}
}

func TestRedirectAndRateLimit(t *testing.T) {
	for _, status := range []int{307, 308, 429} {
		s, client := start(t, testprovider.Config{Fault: strconv.Itoa(status)})
		resp := post(t, t.Context(), client, s.URL+chat, stream)
		if resp.StatusCode != status || s.Received() != 1 {
			t.Fatalf("expected a single %d response", status)
		}
		if status == 429 {
			if resp.Header.Get("Retry-After") != "1" || !json.Valid(readBody(t, resp)) {
				t.Fatal("bad rate limit response")
			}
		} else if resp.Header.Get("Location") != s.URL+chat {
			t.Fatal("redirect left counted loopback endpoint")
		}
	}
}

func TestProviderVectors(t *testing.T) {
	var v struct {
		Seed                uint64
		Events              int
		JSON, Limited       json.RawMessage
		Stream, Interrupted []json.RawMessage
	}
	data, err := os.ReadFile("../../testdata/provider/vectors.json")
	if err != nil || json.Unmarshal(data, &v) != nil || v.Events != 2 || len(v.Stream) != 5 || len(v.Interrupted) != 2 {
		t.Fatal("missing or malformed provider vectors")
	}
	for _, tc := range []struct {
		fault string
		body  string
		want  json.RawMessage
		sse   []json.RawMessage
		end   error
	}{
		{"", "{}", v.JSON, nil, nil},
		{"429", "{}", v.Limited, nil, nil},
		{"", stream, nil, v.Stream, nil},
		{"disconnect-after", stream, nil, v.Interrupted, io.ErrUnexpectedEOF},
	} {
		s, client := start(t, testprovider.Config{Seed: v.Seed, Events: v.Events, Fault: tc.fault})
		resp := post(t, t.Context(), client, s.URL+chat, tc.body)
		got, err := io.ReadAll(io.LimitReader(resp.Body, 8192))
		var want bytes.Buffer
		want.Write(tc.want)
		for _, payload := range tc.sse {
			if string(payload) == `"[DONE]"` {
				payload = []byte("[DONE]")
			}
			fmt.Fprintf(&want, "data: %s\n\n", payload)
		}
		if err != tc.end || !bytes.Equal(got, want.Bytes()) {
			t.Fatalf("wire vector changed (fault %q, frames %d, read error %v)", tc.fault, len(tc.sse), err)
		}
	}
}
