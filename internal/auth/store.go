// Package auth verifies locally issued, high-entropy gateway credentials.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
)

var prefixPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// Issue returns a credential once. Provision only the prefix and SHA-256
// digest of the full credential. Use a distinct prefix for each rotation.
func Issue(prefix string) (string, error) {
	if !prefixPattern.MatchString(prefix) {
		return "", errors.New("auth: invalid prefix")
	}
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return "", err
	}
	return prefix + "." + base64.RawURLEncoding.EncodeToString(secret[:]), nil
}

type Key struct {
	Prefix              string
	Digest              [sha256.Size]byte
	ExpiresAt           time.Time
	Principal           domain.Principal
	Models              []string
	MaxCompletionTokens int64
	RequireTask         bool
	ReadRequests        bool
	ManageTasks         bool
}

// Allows checks a parsed chat against this grant. Callers still need Active
// before sending, and task ownership is checked against the ledger.
func (k Key) Allows(i domain.Intent) bool {
	q := i.Request
	return q.Operation == domain.ChatCompletions && k.Principal.Valid() && q.Principal == k.Principal &&
		q.Ref.ValidFor(q.Operation) && (!k.RequireTask || q.Ref.Task != "") &&
		i.MaxCompletionTokens > 0 && i.MaxCompletionTokens <= k.MaxCompletionTokens && slices.Contains(k.Models, i.Model)
}

// Store accepts overlapping credentials for rotation. Revocation is immediate
// for subsequent lookups. Existing requests must recheck before sending.
type Store struct {
	mu   sync.RWMutex
	keys map[string]Key
}

func NewStore(keys []Key) (*Store, error) {
	if len(keys) == 0 {
		return nil, errors.New("auth: no keys configured")
	}
	s := &Store{keys: make(map[string]Key, len(keys))}
	for _, k := range keys {
		p := &k.Principal
		p.Tenant = domain.TenantID(identity.UUID(string(p.Tenant)))
		p.Project = domain.ProjectID(identity.UUID(string(p.Project)))
		p.ID = domain.PrincipalID(identity.UUID(string(p.ID)))
		_, duplicate := s.keys[k.Prefix]
		if duplicate || !prefixPattern.MatchString(k.Prefix) || k.Digest == ([sha256.Size]byte{}) ||
			!p.Valid() || k.ExpiresAt.IsZero() || slices.Contains(k.Models, "") ||
			(len(k.Models) > 0 && k.MaxCompletionTokens <= 0) {
			return nil, errors.New("auth: invalid or duplicate key record")
		}
		k.Models = slices.Clone(k.Models)
		s.keys[k.Prefix] = k
	}
	return s, nil
}

func (s *Store) Revoke(prefix string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.keys, prefix)
}

func (s *Store) Lookup(value string, now time.Time) (Key, bool) {
	prefix, secret, ok := strings.Cut(value, ".")
	if !ok || len(secret) != 43 || !prefixPattern.MatchString(prefix) {
		return Key{}, false
	}
	if _, err := base64.RawURLEncoding.Strict().DecodeString(secret); err != nil {
		return Key{}, false
	}
	sum := sha256.Sum256([]byte(value))
	s.mu.RLock()
	k, found := s.keys[prefix]
	s.mu.RUnlock()
	if subtle.ConstantTimeCompare(k.Digest[:], sum[:]) != 1 || !found || !now.Before(k.ExpiresAt) {
		return Key{}, false
	}
	k.Models = slices.Clone(k.Models)
	return k, true
}

// Active rechecks a previously authenticated prefix without retaining the
// bearer token. Prefixes cannot be reassigned within a Store.
func (s *Store) Active(prefix string, now time.Time) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	k, ok := s.keys[prefix]
	return ok && now.Before(k.ExpiresAt)
}
