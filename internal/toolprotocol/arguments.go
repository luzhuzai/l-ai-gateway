package toolprotocol

import (
	"encoding/json"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"
)

var ticket = regexp.MustCompile(`^T-[1-9][0-9]{0,7}$`)

type Arguments struct {
	Ticket   string `json:"ticket"`
	Priority string `json:"priority"`
}

// Token decodes escaped keys before comparison. Both values have closed
// ASCII grammars, which also reject replacement characters for lone surrogates.
func parse(raw string) (Arguments, bool) {
	var a Arguments
	if !utf8.ValidString(raw) {
		return a, false
	}
	d := json.NewDecoder(strings.NewReader(raw))
	if first, err := d.Token(); err != nil || first != json.Delim('{') {
		return a, false
	}
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return a, false
		}
		value, err := d.Token()
		s, ok := value.(string)
		if err != nil || !ok {
			return a, false
		}
		switch key {
		case "ticket":
			if a.Ticket != "" || !ticket.MatchString(s) {
				return a, false
			}
			a.Ticket = s
		case "priority":
			if a.Priority != "" || (s != "normal" && s != "high") {
				return a, false
			}
			a.Priority = s
		default:
			return a, false
		}
	}
	if end, err := d.Token(); err != nil || end != json.Delim('}') {
		return a, false
	}
	_, err := d.Token()
	return a, err == io.EOF && a.Ticket != "" && a.Priority != ""
}
