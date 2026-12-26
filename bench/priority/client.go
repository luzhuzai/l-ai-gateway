package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/luzhuzai/LQUIC/http3"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/sseparse"
)

// The production SDK owns a private transport and has no download or
// urgency API. This fixture client has one origin, no retries or fallback.
type client struct {
	transport     *http3.Transport
	origin, token string
}

func (c client) request(ctx context.Context, path, key string) *http.Request {
	method := "GET"
	var body io.Reader
	if path == chatPath {
		method = "POST"
		body = strings.NewReader(`{"model":"chat-standard","messages":[{"role":"user","content":"synthetic"}],"max_completion_tokens":200,"stream":true}`)
	}
	r, _ := http.NewRequestWithContext(ctx, method, c.origin+path, body)
	r.GetBody = nil
	if path == chatPath {
		r.Header.Set("Authorization", "Bearer "+c.token)
		r.Header.Set("Idempotency-Key", key)
		r.Header.Set("Content-Type", "application/json")
	}
	return r
}

func (c client) status(r *http.Request) (int, error) {
	resp, err := c.transport.RoundTrip(r)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests && (resp.Header.Get("Retry-After") == "" || resp.Header.Get("X-Request-Id") == "") {
		return resp.StatusCode, errors.New("quota response missing gateway headers")
	}
	n, err := io.Copy(io.Discard, io.LimitReader(resp.Body, 4097))
	if n > 4096 {
		return 0, errors.New("unexpected probe size")
	}
	return resp.StatusCode, err
}

func (c client) receive(r *http.Request, f *flow) (err error) {
	f.start = time.Now()
	defer func() { f.finish(time.Now(), err == nil) }()
	resp, err := c.transport.RoundTrip(r)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return errors.New("unexpected data stream status")
	}
	if r.URL.Path == chatPath {
		if resp.Header.Get("Content-Type") != "text/event-stream" {
			return errors.New("expected SSE")
		}
		return readSSE(resp.Body, f)
	}
	var buf, want [blockSize]byte
	for i := range blocks {
		binary.BigEndian.PutUint32(want[:], uint32(i))
		if _, err := io.ReadFull(resp.Body, buf[:]); err != nil || buf != want {
			return errors.New("invalid download sequence")
		}
		f.progress(time.Now())
	}
	if _, err = io.ReadFull(resp.Body, buf[:1]); err != io.EOF {
		return errors.New("bad download end")
	}
	return nil
}

func readSSE(body io.Reader, f *flow) error {
	reader := sseparse.New(body)
	f.parsed = make([]time.Time, events)
	for i := range events + 3 {
		frame, err := reader.Next()
		if err != nil {
			return errors.New("incomplete SSE")
		}
		valid := validFrame(i, frame)
		frame.Release()
		if !valid {
			return errors.New("invalid SSE sequence")
		}
		if i < events {
			f.parsed[i] = time.Now()
			f.progress(f.parsed[i])
		}
	}
	extra, err := reader.Next()
	extra.Release()
	if err != io.EOF {
		return errors.New("unexpected SSE tail")
	}
	return nil
}

func validFrame(i int, frame sseparse.Event) bool {
	if frame.Name != "" {
		return false
	}
	if i == events+2 {
		return bytes.Equal(frame.Data, []byte("[DONE]"))
	}
	var v struct {
		Choices []struct {
			Delta  struct{ Content string }
			Finish *string `json:"finish_reason"`
		}
		Usage *struct {
			Total int `json:"total_tokens"`
		}
		Error json.RawMessage
	}
	if json.Unmarshal(frame.Data, &v) != nil || v.Error != nil {
		return false
	}
	if i == events+1 {
		return len(v.Choices) == 0 && v.Usage != nil && v.Usage.Total == events
	}
	if len(v.Choices) != 1 || v.Usage != nil {
		return false
	}
	ch := v.Choices[0]
	if i == events {
		return ch.Finish != nil && *ch.Finish == "stop" && ch.Delta.Content == ""
	}
	return ch.Finish == nil && ch.Delta.Content == content(i)
}
