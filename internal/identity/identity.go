// Package identity normalizes wire IDs and derives ledger identifiers.
package identity

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

var uuid = regexp.MustCompile(`^[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}$`)

// UUID returns the canonical spelling, or "" for malformed input.
func UUID(s string) string {
	if !uuid.MatchString(s) {
		return ""
	}
	return strings.ToLower(s)
}

func NewID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:]), nil
}

// Digester uses a stable secret independent of rotating bearer credentials.
// Changing the version or secret requires dual lookup for existing requests.
type Digester struct{ secret []byte }

func NewDigester(secret []byte) (*Digester, error) {
	if len(secret) < sha256.Size {
		return nil, errors.New("identity: HMAC key must be at least 32 bytes")
	}
	return &Digester{secret: append([]byte(nil), secret...)}, nil
}

// All fields preceding the last one are UUIDs, fixed operations or validated
// paths. None can contain NUL. The final field can contain arbitrary bytes.
func (d *Digester) sum(fields []string, last []byte) (out domain.Digest) {
	m := hmac.New(sha256.New, d.secret)
	for _, field := range fields {
		m.Write([]byte(field))
		m.Write([]byte{0})
	}
	m.Write(last)
	m.Sum(out[:0])
	return out
}

func (d *Digester) Key(p domain.Principal, op domain.Operation, raw string) domain.Digest {
	return d.sum([]string{"gateway/key/v1", string(p.Tenant), string(p.Project), string(p.ID), string(op)}, []byte(raw))
}

func (d *Digester) Body(path string, ref domain.TaskRef, canonical []byte) domain.Digest {
	return d.sum([]string{"gateway/body/v1", path, string(ref.Task), string(ref.Step)}, canonical)
}
