package common

import (
	"bytes"
	"encoding/json"
	"io"
	"unicode/utf8"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

// Keep wire fields in lexicographic order for gateway/body/v1. Always
// serialize stream. Messages remain in the exact order supplied.
type chatInput struct {
	MaxTokens int64     `json:"max_completion_tokens"`
	Messages  []message `json:"messages"`
	Model     string    `json:"model"`
	Stream    bool      `json:"stream"`
}

type message struct {
	Content string      `json:"content"`
	Role    domain.Role `json:"role"`
}

// Consume only the supported grammar. Token decodes escaped member names
// before comparison. No recursion into unsupported values or unknown fields.
func object(d *json.Decoder, field func(string, json.Token) bool) bool {
	if !take(d, '{') {
		return false
	}
	seen := make(map[string]bool)
	for d.More() {
		name, err := d.Token()
		s, ok := name.(string)
		if err != nil || !ok || seen[s] {
			return false
		}
		seen[s] = true
		value, err := d.Token()
		if err != nil || value == nil || !field(s, value) {
			return false
		}
	}
	return take(d, '}')
}

func take(d *json.Decoder, delim json.Delim) bool {
	t, err := d.Token()
	return err == nil && t == delim
}

func (c *chatInput) messages(d *json.Decoder) bool {
	for d.More() {
		var m message
		ok := object(d, func(name string, value json.Token) bool {
			s, ok := value.(string)
			if !ok || s == "" {
				return false
			}
			switch name {
			case "content":
				m.Content = s
			case "role":
				m.Role = domain.Role(s)
				return m.Role == domain.System || m.Role == domain.User || m.Role == domain.Assistant
			default:
				return false
			}
			return true
		})
		if !ok || m.Role == "" || m.Content == "" {
			return false
		}
		c.Messages = append(c.Messages, m)
	}
	return take(d, ']')
}

func parseChat(data []byte) (chatInput, bool) {
	var c chatInput
	if !validUnicode(data) {
		return c, false
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	ok := object(d, func(name string, value json.Token) bool {
		switch name {
		case "max_completion_tokens":
			n, ok := value.(json.Number)
			if !ok {
				return false
			}
			var err error
			c.MaxTokens, err = n.Int64()
			return err == nil
		case "messages":
			return value == json.Delim('[') && c.messages(d)
		case "model":
			c.Model, _ = value.(string)
			return c.Model != ""
		case "stream":
			var ok bool
			c.Stream, ok = value.(bool)
			return ok
		}
		return false
	})
	if !ok || c.MaxTokens < 1 || c.Model == "" || len(c.Messages) == 0 {
		return c, false
	}
	_, err := d.Token()
	return c, err == io.EOF
}

// encoding/json replaces invalid UTF-8 and lone UTF-16 surrogates with U+FFFD.
// Reject them before different inputs can collapse to the same digest.
// The decoder checks the remaining escape syntax.
func validUnicode(data []byte) bool {
	if !utf8.Valid(data) {
		return false
	}
	for {
		i := bytes.IndexByte(data, '\\')
		if i < 0 {
			return true
		}
		data = data[i:]
		if len(data) < 2 {
			return false
		}
		if len(data) < 6 || data[1] != 'u' || (data[2] != 'D' && data[2] != 'd') {
			data = data[2:]
			continue
		}
		switch data[3] {
		case '8', '9', 'a', 'A', 'b', 'B':
			if len(data) < 12 || data[6] != '\\' || data[7] != 'u' || (data[8] != 'D' && data[8] != 'd') ||
				!bytes.ContainsAny(data[9:10], "cdefCDEF") {
				return false
			}
			data = data[12:]
		case 'c', 'C', 'd', 'D', 'e', 'E', 'f', 'F':
			return false
		default:
			data = data[6:]
		}
	}
}

func (c chatInput) intent(q domain.Request) domain.Intent {
	i := domain.Intent{Request: q, Model: c.Model, MaxCompletionTokens: c.MaxTokens,
		Required: domain.Capabilities{Text: true, Stream: c.Stream}, Messages: make([]domain.Message, len(c.Messages))}
	for j, m := range c.Messages {
		i.Messages[j] = domain.Message{Role: m.Role, Content: m.Content}
	}
	return i
}
