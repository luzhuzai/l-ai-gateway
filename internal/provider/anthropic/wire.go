package anthropic

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/sseparse"
)

// encoding/json would silently replace lone surrogates, merge duplicate
// fields, and match case variants of billing and protocol fields.
func validWire(b []byte) bool {
	if !utf8.Valid(b) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if !validValue(d, 0) {
		return false
	}
	if _, err := d.Token(); err != io.EOF {
		return false
	}
	for {
		i := bytes.IndexByte(b, '\\')
		if i < 0 {
			return true
		}
		b = b[i+1:] // syntax already checked
		if b[0] != 'u' {
			b = b[1:]
			continue
		}
		n, _ := strconv.ParseUint(string(b[1:5]), 16, 16)
		b = b[5:]
		if utf16.IsSurrogate(rune(n)) {
			if len(b) < 6 || b[0] != '\\' || b[1] != 'u' {
				return false
			}
			m, _ := strconv.ParseUint(string(b[2:6]), 16, 16)
			if utf16.DecodeRune(rune(n), rune(m)) == utf8.RuneError {
				return false
			}
			b = b[6:]
		}
	}
}

func validValue(d *json.Decoder, depth int) bool {
	if depth > 8 {
		return false
	}
	v, err := d.Token()
	if err != nil {
		return false
	}
	delim, ok := v.(json.Delim)
	if !ok {
		return true
	}
	seen := map[string]bool{}
	for i := 0; d.More(); i++ {
		if i >= 1024 {
			return false
		}
		if delim == '{' {
			k, err := d.Token()
			name, ok := k.(string)
			if err != nil || !ok || seen[name] || len(name) > 64 {
				return false
			}
			for _, r := range name {
				if r > 127 || r >= 'A' && r <= 'Z' {
					return false
				}
			}
			seen[name] = true
		}
		if !validValue(d, depth+1) {
			return false
		}
	}
	_, err = d.Token()
	return err == nil
}

func decode(data []byte, v any) bool {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	return d.Decode(v) == nil
}

type block struct {
	Type      string            `json:"type"`
	Text      *string           `json:"text"`
	Citations []json.RawMessage `json:"citations"`
}

type counts struct {
	Input      *int64          `json:"input_tokens"`
	Output     *int64          `json:"output_tokens"`
	CacheRead  json.RawMessage `json:"cache_read_input_tokens"`
	CacheWrite json.RawMessage `json:"cache_creation_input_tokens"`
}

type response struct {
	Type     string      `json:"type"`
	ID       string      `json:"id"`
	Model    string      `json:"model"`
	Role     domain.Role `json:"role"`
	Content  []block     `json:"content"`
	Stop     *string     `json:"stop_reason"`
	Sequence *string     `json:"stop_sequence"`
	Usage    *counts     `json:"usage"`
}

func (m response) valid(model string) bool {
	return m.Type == "message" && m.Role == domain.Assistant && m.Model == model && len(m.ID) <= 256 && m.Sequence == nil && m.Content != nil
}

func (b block) valid() bool { return b.Type == "text" && b.Text != nil && len(b.Citations) == 0 }

// Input comes from message_start. Only a message_delta snapshot can
// finalize output. Keep earlier observations on a contradiction.
func (s *stream) observe(c *counts, start bool) domain.Reason {
	if c == nil {
		return ""
	}
	// The text-only tariff supports absent cache dimensions or explicit
	// zeroes. Decoding null into an int64 would silently price it as zero.
	if c.CacheRead != nil && string(c.CacheRead) != "0" || c.CacheWrite != nil && string(c.CacheWrite) != "0" {
		return domain.UnsupportedCapability
	}
	if c.Input != nil && (*c.Input < 0 || !start && (s.input == nil || *c.Input != *s.input)) {
		return domain.UpstreamInterrupted
	}
	if start {
		s.input = c.Input
	}
	if c.Output == nil {
		return ""
	}
	n := *c.Output
	if n < 0 || n < s.output || s.textSeen && n == 0 {
		return domain.UpstreamInterrupted
	}
	if s.input != nil {
		if n > math.MaxInt64-*s.input {
			return domain.UpstreamInterrupted
		}
		s.usage = &domain.Usage{PromptTokens: *s.input, CompletionTokens: n, TotalTokens: *s.input + n}
	}
	s.output = n
	return ""
}

func (s *stream) finish(stop *string) domain.Reason {
	if stop == nil {
		return domain.UpstreamInterrupted
	}
	if s.stop != "" {
		if s.stop != *stop {
			return domain.UpstreamInterrupted
		}
		return ""
	}
	var f domain.FinishReason
	switch *stop {
	case "end_turn":
		f = domain.Stop
	case "max_tokens":
		f = domain.Length
	case "refusal":
		f = domain.ContentFilter
	default:
		return domain.UnsupportedCapability
	}
	s.stop = *stop
	s.pending = append(s.pending, domain.Event{Kind: domain.Finish, FinishReason: f})
	return ""
}

func (s *stream) text(value string) {
	if value != "" {
		s.textSeen = true
		s.pending = append(s.pending, domain.Event{Kind: domain.TextDelta, Text: value})
	}
}

func (s *stream) end() {
	if s.final && s.usage != nil {
		s.pending = append(s.pending, domain.Event{Kind: domain.UsageEvent, Usage: *s.usage})
	}
	s.complete = true
	s.pending = append(s.pending, domain.Event{Kind: domain.End})
}

func (s *stream) decodeJSON(data []byte) domain.Reason {
	if !validWire(data) {
		return domain.UpstreamInterrupted
	}
	var m response
	if !decode(data, &m) || !m.valid(s.model) {
		return domain.UnsupportedCapability
	}
	var result strings.Builder
	for _, b := range m.Content {
		if !b.valid() {
			return domain.UnsupportedCapability
		}
		result.WriteString(*b.Text)
	}
	s.pending = append(s.pending, domain.Event{Kind: domain.Start})
	s.text(result.String())
	if reason := s.finish(m.Stop); reason != "" {
		return reason
	}
	if reason := s.observe(m.Usage, true); reason != "" {
		return reason
	}
	s.final = s.usage != nil
	s.end()
	return ""
}

type header struct {
	Type string `json:"type"`
}
type delta struct {
	Stop     *string `json:"stop_reason"`
	Sequence *string `json:"stop_sequence"`
}

func (s *stream) frame(f sseparse.Event) domain.Reason {
	b := f.Data
	if !validWire(b) {
		return domain.UpstreamInterrupted
	}
	var h header
	if json.Unmarshal(b, &h) != nil || h.Type == "" || f.Name != "" && f.Name != h.Type {
		return domain.UpstreamInterrupted
	}
	switch h.Type {
	case "ping":
		if !decode(b, &h) {
			return domain.UnsupportedCapability
		}
		return ""
	case "error":
		// Messages can report an error after HTTP 200. Preserve only its
		// category. It never supplies evidence of a free or unsent request.
		var v struct {
			Error header `json:"error"`
		}
		if json.Unmarshal(b, &v) != nil {
			return domain.UpstreamInterrupted
		}
		switch v.Error.Type {
		case "rate_limit_error":
			return domain.RateLimited
		case "overloaded_error":
			return domain.Unavailable
		}
		return domain.UpstreamFailure
	case "message_start":
		var v struct {
			header
			Message response `json:"message"`
		}
		if s.started {
			return domain.UpstreamInterrupted
		}
		if !decode(b, &v) || !v.Message.valid(s.model) || len(v.Message.Content) != 0 || v.Message.Stop != nil {
			return domain.UnsupportedCapability
		}
		if reason := s.observe(v.Message.Usage, true); reason != "" {
			return reason
		}
		s.started = true
		s.pending = append(s.pending, domain.Event{Kind: domain.Start})
		return ""
	}
	if !s.started {
		return domain.UpstreamInterrupted
	}
	switch h.Type {
	case "content_block_start", "content_block_delta", "content_block_stop":
		var v struct {
			header
			Index *int   `json:"index"`
			Block *block `json:"content_block"`
			Delta *block `json:"delta"`
		}
		if !decode(b, &v) {
			return domain.UnsupportedCapability
		}
		if s.deltas || v.Index == nil || *v.Index != s.index {
			return domain.UpstreamInterrupted
		}
		switch h.Type {
		case "content_block_start":
			if s.active || v.Delta != nil {
				return domain.UpstreamInterrupted
			}
			if v.Block == nil || !v.Block.valid() {
				return domain.UnsupportedCapability
			}
			s.active = true
			s.text(*v.Block.Text)
		case "content_block_delta":
			if !s.active || v.Block != nil {
				return domain.UpstreamInterrupted
			}
			if v.Delta == nil || v.Delta.Type != "text_delta" || v.Delta.Text == nil || len(v.Delta.Citations) != 0 {
				return domain.UnsupportedCapability
			}
			s.text(*v.Delta.Text)
		case "content_block_stop":
			if !s.active || v.Block != nil || v.Delta != nil {
				return domain.UpstreamInterrupted
			}
			s.active = false
			s.index++
		}
	case "message_delta":
		var v struct {
			header
			Delta *delta  `json:"delta"`
			Usage *counts `json:"usage"`
		}
		if s.active {
			return domain.UpstreamInterrupted
		}
		if !decode(b, &v) || v.Delta == nil || v.Delta.Sequence != nil {
			return domain.UnsupportedCapability
		}
		s.deltas = true
		if v.Delta.Stop != nil {
			if reason := s.finish(v.Delta.Stop); reason != "" {
				return reason
			}
		}
		if reason := s.observe(v.Usage, false); reason != "" {
			return reason
		}
		s.final = s.stop != "" && v.Usage != nil && v.Usage.Output != nil && s.usage != nil
	case "message_stop":
		if !decode(b, &h) || s.active || s.stop == "" {
			return domain.UpstreamInterrupted
		}
		s.end()
	default:
		return domain.UnsupportedCapability
	}
	return ""
}
