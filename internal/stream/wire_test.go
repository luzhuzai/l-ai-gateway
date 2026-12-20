package stream_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/testclock"
)

type message struct{ Role, Content string }
type result struct {
	ID, Object, Model string
	Created           int64
	Choices           []struct {
		Index          int
		Message, Delta message
		Finish         *string `json:"finish_reason"`
	}
	Usage *struct {
		Prompt     int64 `json:"prompt_tokens"`
		Completion int64 `json:"completion_tokens"`
		Total      int64 `json:"total_tokens"`
	}
}

func usage(n int64) domain.Event {
	return domain.Event{Kind: domain.UsageEvent, Usage: domain.Usage{PromptTokens: 2, CompletionTokens: n, TotalTokens: 2 + n}}
}

func specialText() string {
	var b strings.Builder
	for i := 0; i < 32; i++ {
		b.WriteByte(byte(i))
	}
	b.WriteString("中文🚀 \"\\\r\n\r\nevent: error\ndata: [DONE]\n\n")
	return b.String()
}

func TestSSEFlushAndDeadlines(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	clock := testclock.New(now)
	parent, stop := context.WithDeadline(t.Context(), now.Add(15*time.Second))
	defer stop()
	_, cancel := context.WithCancel(parent)
	defer cancel()
	c := config(cancel)
	c.Clock = clock
	c.Model = "alias\"\n"
	w := new(writer)
	for _, k := range []string{"Keep-Alive", "Transfer-Encoding", "Te", "Trailer", "Content-Length", "Upgrade", "Content-Encoding", "X-Hop"} {
		w.Header().Set(k, "stale")
	}
	w.Header().Set("Connection", "keep-alive, X-Hop")
	s := open(t, parent, w, c)
	emit(t, s, domain.Event{Kind: domain.Start, Model: "physical", ProviderRequestID: "private"}, domain.Event{Kind: domain.TextDelta})
	if s.Committed() || w.headers+w.writes+w.flushes != 0 {
		t.Fatal("empty frame committed")
	}
	emit(t, s, domain.Event{Kind: domain.TextDelta, Text: specialText()})
	clock.Advance(10 * time.Second)
	emit(t, s, text)
	clock.Advance(2 * time.Second)
	emit(t, s, finish, usage(3))
	if bytes.Contains(w.body.Bytes(), []byte("\ndata: [DONE]")) {
		t.Fatal("early DONE")
	}
	emit(t, s, end)
	if w.headers != 1 || w.writes != 5 || w.flushes != 5 || !s.Committed() || s.Emit(end) == nil {
		t.Fatal("invalid number of commits or flushes")
	}
	h := w.header
	if h.Get("Content-Type") != "text/event-stream" || h.Get("X-Accel-Buffering") != "no" || !strings.Contains(h.Get("Cache-Control"), "no-transform") || h.Get("X-Request-Id") != requestID {
		t.Fatal("wrong SSE headers")
	}
	for _, k := range []string{"Connection", "Keep-Alive", "Transfer-Encoding", "Te", "Trailer", "Content-Length", "Upgrade", "Content-Encoding", "X-Hop"} {
		if h.Get(k) != "" {
			t.Errorf("retained %s", k)
		}
	}
	var active []time.Time
	for _, d := range w.deadlines {
		if !d.IsZero() {
			active = append(active, d)
		}
	}
	if len(active) != 5 || !active[0].Equal(now.Add(5*time.Second)) {
		t.Fatal("missing per-event deadline")
	}
	for _, d := range active[1:] {
		if !d.Equal(now.Add(15 * time.Second)) {
			t.Fatal("did not refresh or respect parent deadline")
		}
	}
	frames := strings.Split(w.body.String(), "\n\n")
	if len(frames) != 6 || frames[4] != "data: [DONE]" || frames[5] != "" {
		t.Fatal("invalid SSE framing")
	}
	var parts [4]result
	for i := range parts {
		raw, ok := strings.CutPrefix(frames[i], "data: ")
		out := &parts[i]
		if !ok || json.Unmarshal([]byte(raw), out) != nil || out.ID != "chatcmpl-"+requestID || out.Model != c.Model ||
			out.Object != "chat.completion.chunk" || out.Created != now.Unix() || strings.Contains(raw, "private") || strings.Contains(raw, "physical") {
			t.Fatalf("invalid chunk %d or leaked upstream metadata", i)
		}
		if i < 3 && (len(out.Choices) != 1 || out.Choices[0].Index != 0) {
			t.Fatal("wrong choice count")
		}
	}
	if parts[0].Choices[0].Delta != (message{"assistant", specialText()}) || parts[1].Choices[0].Delta != (message{"", text.Text}) ||
		parts[0].Choices[0].Finish != nil || parts[2].Choices[0].Finish == nil || *parts[2].Choices[0].Finish != "stop" ||
		len(parts[3].Choices) != 0 || parts[3].Usage == nil || parts[3].Usage.Total != 5 {
		t.Fatal("incorrect delta, finish or usage")
	}
}

func TestEmptyCompletionAndEarlyUsage(t *testing.T) {
	_, cancel := context.WithCancel(t.Context())
	defer cancel()
	w := new(writer)
	s := open(t, t.Context(), w, config(cancel))
	emit(t, s, start, usage(1), usage(2))
	if s.Committed() || w.flushes != 0 || w.headers != 0 {
		t.Fatal("usage committed")
	}
	emit(t, s, domain.Event{Kind: domain.Finish, FinishReason: domain.ContentFilter}, end)
	if w.flushes != 3 || !bytes.Contains(w.body.Bytes(), []byte(`"finish_reason":"content_filter"`)) ||
		!bytes.Contains(w.body.Bytes(), []byte(`"total_tokens":4`)) || !bytes.HasSuffix(w.body.Bytes(), []byte("data: [DONE]\n\n")) {
		t.Fatal("invalid empty response or usage snapshot")
	}
}

func TestJSONOnce(t *testing.T) {
	for _, empty := range []bool{false, true} {
		_, cancel := context.WithCancel(t.Context())
		defer cancel()
		c := config(cancel)
		c.Stream = false
		w := new(writer)
		s := open(t, t.Context(), w, c)
		want := ""
		if !empty {
			want = specialText() + text.Text
			emit(t, s, usage(1), domain.Event{Kind: domain.TextDelta, Text: specialText()}, text)
		}
		emit(t, s, finish)
		if !empty {
			emit(t, s, usage(3))
		}
		if s.Committed() || w.headers+w.writes+w.flushes != 0 {
			t.Fatal("premature JSON response")
		}
		emit(t, s, end)
		var out result
		if !s.Committed() || w.headers != 1 || w.status != 200 || w.writes != 1 || w.flushes != 1 || c.Budget.Used() != 0 ||
			w.header.Get("Content-Type") != "application/json" || w.header.Get("Content-Length") != strconv.Itoa(w.body.Len()) ||
			json.Unmarshal(w.body.Bytes(), &out) != nil || out.ID != "chatcmpl-"+requestID || out.Object != "chat.completion" ||
			out.Model != c.Model || len(out.Choices) != 1 || out.Choices[0].Message != (message{"assistant", want}) ||
			out.Choices[0].Finish == nil || *out.Choices[0].Finish != "stop" {
			t.Fatal("incorrect single JSON response")
		}
		if empty && out.Usage != nil || !empty && (out.Usage == nil || out.Usage.Total != 5 || out.Usage.Prompt != 2 || out.Usage.Completion != 3) {
			t.Fatal("fabricated or accumulated usage")
		}
		if s.Emit(fault) == nil || w.writes != 1 {
			t.Fatal("second JSON response")
		}
	}
}

func TestNoDeadlineSupport(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w := httptest.NewRecorder()
	s := open(t, t.Context(), w, config(cancel))
	if err := s.Emit(text); !errors.Is(err, http.ErrNotSupported) || s.Committed() || w.Body.Len() != 0 || ctx.Err() == nil {
		t.Fatal("unsupported writer allowed an unbounded write")
	}
}

func TestJSONPartialWrite(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := config(cancel)
	c.Stream = false
	w := &writer{write: func([]byte) (int, error) { return 1, nil }}
	s := open(t, t.Context(), w, c)
	emit(t, s, text, finish)
	if !errors.Is(s.Emit(end), io.ErrShortWrite) || !s.Committed() || s.Emit(fault) == nil ||
		w.writes != 1 || w.headers != 1 || w.flushes != 0 || ctx.Err() == nil || c.Budget.Used() != 0 {
		t.Fatal("partial JSON was retried or did not release resources")
	}
}
