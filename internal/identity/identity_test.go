package identity_test

import (
	"strings"
	"testing"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
)

func TestUUID(t *testing.T) {
	id, err := identity.NewID()
	if err != nil || len(id) != 36 || id[14] != '4' || !strings.ContainsRune("89ab", rune(id[19])) ||
		identity.UUID(strings.ToUpper(id)) != id {
		t.Fatal("bad UUID v4")
	}
	for _, bad := range []string{"", id + " ", id[:35] + "g", strings.Replace(id, "-", "0", 1), id[:35]} {
		if identity.UUID(bad) != "" {
			t.Fatal("invalid UUID accepted")
		}
	}
}

func TestDomainSeparation(t *testing.T) {
	if _, err := identity.NewDigester(nil); err == nil {
		t.Fatal("missing secret")
	}
	key := []byte(strings.Repeat("1", 32))
	d, err := identity.NewDigester(key)
	if err != nil {
		t.Fatal(err)
	}
	p := domain.Principal{Tenant: "a", Project: "b", ID: "c"}
	first := d.Key(p, domain.ChatCompletions, "one")
	key[0]++
	d2, _ := identity.NewDigester(key)
	if first != d.Key(p, domain.ChatCompletions, "one") ||
		first == d2.Key(p, domain.ChatCompletions, "one") ||
		first == d.Key(p, domain.TasksCreate, "one") || first == d.Key(p, domain.ChatCompletions, "two") {
		t.Fatal("scope, secret or operation not bound")
	}
	for _, other := range []domain.Principal{{Tenant: "a", Project: "bb", ID: "c"}, {Tenant: "a", Project: "b", ID: "cc"}} {
		if first == d.Key(other, domain.ChatCompletions, "one") {
			t.Fatal("principal not bound")
		}
	}
	body := d.Body("/one", domain.TaskRef{}, []byte("one"))
	if body == first || body == d.Body("/two", domain.TaskRef{}, []byte("one")) ||
		body == d.Body("/one", domain.TaskRef{Task: "t", Step: "s"}, []byte("one")) {
		t.Fatal("request digest omitted operation input")
	}
}
