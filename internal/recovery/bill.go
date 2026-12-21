// Package recovery defines the worker's bounded input and durable local sinks.
package recovery

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

// Bill is normalized, independently verified evidence from the operator.
// Amount is the cumulative USD nanos for one revision, never a delta.
type Bill struct {
	Kind              string       `json:"kind"`
	ProviderRef       string       `json:"provider_ref"`
	ProviderRequestID string       `json:"provider_request_id,omitempty"`
	Line              string       `json:"line,omitempty"`
	Revision          int64        `json:"revision"`
	Amount            domain.Nanos `json:"amount_nanos"`
}

func (b Bill) Valid() bool {
	if (b.Kind != "line" && b.Kind != "aggregate") || b.ProviderRef == "" || b.Revision < 0 || b.Amount < 0 {
		return false
	}
	for _, s := range []string{b.ProviderRef, b.ProviderRequestID, b.Line} {
		if len(s) > 256 || !utf8.ValidString(s) || strings.TrimSpace(s) != s || strings.IndexFunc(s, unicode.IsControl) >= 0 || strings.ContainsRune(s, utf8.RuneError) {
			return false
		}
	}
	return true
}

const maxRecord = 8192

// Reject duplicate keys, nulls and trailing values. Missing numeric fields
// must never be interpreted as evidence for a zero-cost settlement.
func DecodeBill(r io.Reader) (Bill, error) {
	var b Bill
	data, err := io.ReadAll(io.LimitReader(r, maxRecord+1))
	if err != nil || len(data) > maxRecord || !utf8.Valid(data) {
		return Bill{}, domain.ErrInvalidEvidence
	}
	d := json.NewDecoder(bytes.NewReader(data))
	t, err := d.Token()
	if err != nil || t != json.Delim('{') {
		return Bill{}, domain.ErrInvalidEvidence
	}
	fields := map[string]any{"kind": &b.Kind, "provider_ref": &b.ProviderRef, "provider_request_id": &b.ProviderRequestID,
		"line": &b.Line, "amount_nanos": &b.Amount, "revision": &b.Revision}
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		var value json.RawMessage
		if err != nil || !ok || fields[name] == nil || d.Decode(&value) != nil || bytes.Equal(value, []byte("null")) || json.Unmarshal(value, fields[name]) != nil {
			return Bill{}, domain.ErrInvalidEvidence
		}
		delete(fields, name)
	}
	if t, err = d.Token(); err != nil || t != json.Delim('}') || d.Decode(new(any)) != io.EOF || fields["amount_nanos"] != nil || fields["revision"] != nil || !b.Valid() {
		return Bill{}, domain.ErrInvalidEvidence
	}
	return b, nil
}
