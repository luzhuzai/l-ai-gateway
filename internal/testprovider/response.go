package testprovider

import (
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"net/http"
	"strings"
	"time"
)

// Only the HTTP handler writes. No producer, queue or background timers
// survive its return, including on cancellation between two events.
type sender struct {
	ctx      context.Context
	cfg      Config
	w        http.ResponseWriter
	evidence *Evidence
}

func (s *sender) wait(d time.Duration) error {
	if d == 0 {
		return s.ctx.Err()
	}
	timer := s.cfg.Clock.NewTimer(d)
	defer timer.Stop()
	select {
	case <-s.ctx.Done():
		return s.ctx.Err()
	case <-timer.C():
		return s.ctx.Err()
	}
}

func (s *sender) flush(data []byte) error {
	if err := s.ctx.Err(); err != nil {
		return err
	}
	rc := http.NewResponseController(s.w)
	// Socket deadlines use wall time even with a manual scenario clock.
	if err := rc.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return err
	}
	if _, err := s.w.Write(data); err != nil {
		return err
	}
	return rc.Flush()
}

func (s *sender) content(data []byte, count int) error {
	if err := s.flush(data); err != nil {
		return err
	}
	if s.evidence.Sent == 0 {
		s.evidence.FirstContentAt = s.cfg.Clock.Now()
	}
	s.evidence.Sent += count
	return nil
}

// Wire templates interpolate only synthetic numbers and the fixed alphabet
// generated below. Neither request data nor the physical counter is replayed.
const (
	metadata = `"id":"chatcmpl-fixture","created":1797552000,"model":"fake-text-a",`
	prefix   = "data: {" + metadata + `"object":"chat.completion.chunk","choices":`
	delta    = prefix + `[{"index":0,"delta":{"content":"%s"},"finish_reason":null}]}` + "\n\n"
	role     = prefix + `[{"index":0,"delta":{"role":"assistant","content":""},"finish_reason":null}]}` + "\n\n"
	finish   = prefix + `[{"index":0,"delta":{},"finish_reason":"stop"}]}` + "\n\n"
	done     = "data: [DONE]\n\n"
)

func (s *sender) send(stream bool) error {
	cfg := s.cfg
	if stream {
		s.w.Header().Set("Content-Type", "text/event-stream")
		if cfg.Role {
			if err := s.flush([]byte(role)); err != nil {
				return err
			}
		}
	} else {
		s.w.Header().Set("Content-Type", "application/json")
	}
	if err := s.wait(cfg.FirstDelay); err != nil {
		return err
	}

	rng := rand.NewPCG(cfg.Seed, 1)
	text := func(i int) string {
		part := fmt.Sprintf("%d:%08x界", i, uint32(rng.Uint64()))
		if i == 1 && cfg.Fault == "oversize" {
			part += strings.Repeat("x", 256<<10)
		}
		return part
	}
	usage := ""
	if !cfg.OmitUsage {
		usage = fmt.Sprintf(`,"usage":{"prompt_tokens":1,"completion_tokens":%d,"total_tokens":%d}`, cfg.Events, cfg.Events+1)
	}
	if !stream {
		var message strings.Builder
		for i := 1; i <= cfg.Events; i++ {
			message.WriteString(text(i))
		}
		data := fmt.Appendf(nil, "{"+metadata+`"object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"%s"},"finish_reason":"stop"}]%s}`, message.String(), usage)
		if cfg.Fault == "disconnect-after" {
			return s.flush(data[:len(data)/2])
		}
		return s.content(data, 1)
	}

	for i := 1; i <= cfg.Events; {
		if i > 1 {
			if err := s.wait(cfg.Interval); err != nil {
				return err
			}
		}
		data := fmt.Appendf(nil, delta, text(i))
		n := 1
		switch cfg.Framing {
		case "split":
			cut := bytes.Index(data, []byte("界")) + 1
			if err := s.flush(data[:cut]); err != nil {
				return err
			}
			data = data[cut:]
		case "merge":
			if i < cfg.Events {
				data = fmt.Appendf(data, delta, text(i+1))
				n++
			}
		}
		if err := s.content(data, n); err != nil {
			return err
		}
		i += n
	}
	if cfg.Fault == "disconnect-after" {
		return nil // abort before finish, usage or [DONE]
	}
	if err := s.flush([]byte(finish)); err != nil {
		return err
	}
	if usage != "" {
		if err := s.flush([]byte(prefix + "[]" + usage + "}\n\n")); err != nil {
			return err
		}
	}
	return s.flush([]byte(done))
}
