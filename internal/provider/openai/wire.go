package openai

import (
	"bytes"
	"encoding/json"
	"io"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

// encoding/json normally merges duplicate fields and replaces lone UTF-16
// surrogates. Both are unsafe for usage snapshots and exact text delivery.
func checkWire(data []byte) domain.Reason {
	if !utf8.Valid(data) || !validEscapes(data) {
		return domain.UpstreamInterrupted
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if reason := checkValue(d, 0); reason != "" {
		return reason
	}
	if _, err := d.Token(); err != io.EOF {
		return domain.UpstreamInterrupted
	}
	return ""
}

func checkValue(d *json.Decoder, depth int) domain.Reason {
	if depth > 16 {
		return domain.UnsupportedCapability
	}
	v, err := d.Token()
	if err != nil {
		return domain.UpstreamInterrupted
	}
	delim, ok := v.(json.Delim)
	if !ok {
		return ""
	}
	seen := make(map[string]bool)
	for d.More() {
		if delim == '{' {
			k, err := d.Token()
			name, ok := k.(string)
			if err != nil || !ok || seen[name] {
				return domain.UpstreamInterrupted
			}
			// The DTO decoder also matches keys case-insensitively.
			for _, r := range name {
				if r > 127 || 'A' <= r && r <= 'Z' {
					return domain.UnsupportedCapability
				}
			}
			seen[name] = true
		}
		if reason := checkValue(d, depth+1); reason != "" {
			return reason
		}
		// The only top-level array in this protocol is choices. Reject
		// before allocating an arbitrarily large slice of choice structs.
		if depth == 1 && delim == '[' && d.More() {
			return domain.UnsupportedCapability
		}
	}
	if _, err := d.Token(); err != nil {
		return domain.UpstreamInterrupted
	}
	return ""
}

func validEscapes(b []byte) bool {
	for {
		i := bytes.IndexByte(b, '\\')
		if i < 0 {
			return true
		}
		b = b[i+1:]
		if len(b) == 0 {
			return false
		}
		if b[0] != 'u' {
			b = b[1:]
			continue
		}
		if len(b) < 5 {
			return false
		}
		n, err := strconv.ParseUint(string(b[1:5]), 16, 16)
		if err != nil {
			return false
		}
		b = b[5:]
		if !utf16.IsSurrogate(rune(n)) {
			continue
		}
		if len(b) < 6 || b[0] != '\\' || b[1] != 'u' {
			return false
		}
		m, err := strconv.ParseUint(string(b[2:6]), 16, 16)
		if err != nil || utf16.DecodeRune(rune(n), rune(m)) == utf8.RuneError {
			return false
		}
		b = b[6:]
	}
}
