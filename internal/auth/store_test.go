package auth_test

import (
	"crypto/sha256"
	"strings"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/auth"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

func TestLookupAndRevoke(t *testing.T) {
	now := time.Unix(100, 0)
	value, err := auth.Issue("gateway")
	if err != nil {
		t.Fatal(err)
	}
	const id = "018F9C20-1111-7111-8111-111111111111"
	k := auth.Key{Prefix: "gateway", Digest: sha256.Sum256([]byte(value)),
		Principal: domain.Principal{Tenant: id, Project: id, ID: id}, Models: []string{"text"}, MaxCompletionTokens: 10,
		ExpiresAt: now.Add(time.Minute)}
	store, err := auth.NewStore([]auth.Key{k})
	if err != nil {
		t.Fatal(err)
	}
	k.Models[0] = "changed"
	for range 2 {
		got, ok := store.Lookup(value, now)
		if !ok || string(got.Principal.ID) != strings.ToLower(id) || got.Models[0] != "text" {
			t.Fatal("wrong or mutable grant")
		}
		got.Models[0] = "changed"
	}
	for _, bad := range []string{"", "gateway", value + " ", strings.Replace(value, "gateway", "wrong", 1), value[:8] + strings.Repeat("!", 43)} {
		if _, ok := store.Lookup(bad, now); ok {
			t.Fatal("invalid token accepted")
		}
	}
	if _, ok := store.Lookup(value, k.ExpiresAt); ok {
		t.Fatal("expiry inclusive")
	}
	store.Revoke(k.Prefix)
	if _, ok := store.Lookup(value, now); ok {
		t.Fatal("revoked token accepted")
	}
	if _, err := auth.NewStore([]auth.Key{k, k}); err == nil {
		t.Fatal("duplicate key index")
	}
	k.Principal.Project = ""
	if _, err := auth.NewStore([]auth.Key{k}); err == nil {
		t.Fatal("missing project")
	}
}
