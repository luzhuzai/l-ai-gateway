package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"log/slog"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/engine"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/ports/porttest"
)

func TestV43RejectedRequest(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(old)
	sum := sha256.Sum256([]byte("fixture"))
	const id = "00000000-0000-4000-8000-000000000001"
	c := Config{Authority: "lab", HMACKey: make([]byte, 32), UpstreamAddr: "127.0.0.1:1",
		UpstreamKey: "synthetic", FixtureEvents: 1, Keys: []Grant{{Prefix: "local", Digest: sum[:],
			Principal: domain.Principal{Tenant: id, Project: id, ID: id}, ExpiresAt: time.Now().Add(time.Hour)}}}
	d, closeDeps, err := c.dependencies(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer closeDeps()
	h, err := handler(d)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "https://lab/v1/chat/completions", strings.NewReader("probe-body"))
	r.Header.Set("Authorization", "Bearer probe-secret")
	r.Header.Set("Idempotency-Key", "probe-key")
	h.ServeHTTP(w, r)
	if w.Code != 401 || w.Header().Get("X-Request-Id") == "" {
		t.Fatal("expected correlated auth rejection")
	}
	for _, field := range []string{"gateway.request", "trace_id", w.Header().Get("X-Request-Id"), "unauthorized"} {
		if !strings.Contains(logs.String(), field) {
			t.Fatal("missing safe event field", field)
		}
	}
	if strings.Contains(logs.String(), "probe-") {
		t.Fatal("leaked probe")
	}
}

func TestPolicyPublication(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/anthropic/policy.json")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	p := domain.Principal{Tenant: "t", Project: "p", ID: "i"}
	m := MessagesConfig{Tenant: p.Tenant, Project: p.Project, Addr: "127.0.0.1:2", APIKey: "synthetic", ValidUntil: now.Add(time.Hour), Policy: raw}
	d := Dependencies{Engine: engine.Engine{Clock: ports.WallClock{}, Adapter: porttest.Adapter{}}}
	release, err := m.attach(&d, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	in := domain.Intent{Request: domain.Request{Principal: p, Operation: domain.ChatCompletions, ID: "req", Deadline: now.Add(time.Minute)}, Model: alias, Required: domain.Capabilities{Text: true}, MaxCompletionTokens: 8, Messages: []domain.Message{{Role: domain.User, Content: "fixture"}}}
	if d.reload == nil {
		t.Fatal("no live publication")
	}
	first, err := d.Decide(ctx, in)
	if err != nil || first.Routes[0].Candidate.Deployment != "lab-a" {
		t.Fatal("no primary route")
	}
	next := bytes.Replace(raw, []byte("fallback-lab-1"), []byte("new-lab"), 1)
	for _, bad := range [][]byte{raw, bytes.Replace(next, []byte("fake-text-a"), []byte("new-model"), 1),
		bytes.Replace(next, []byte("2000000000"), []byte("2100000000"), 1)} {
		if d.reload(bad) == nil || d.version() != first.Policy.Version {
			t.Fatal("accepted invalid publication")
		}
	}
	next = bytes.Replace(next, []byte(`"enabled":true`), []byte(`"enabled":false`), 1)
	if err = d.reload(next); err != nil {
		t.Fatal(err)
	}
	if _, err := first.Routes[0].Acquire(ctx); err == nil {
		t.Fatal("stale send escaped live revocation")
	}
	second, err := d.Decide(ctx, in)
	if err != nil || second.Policy.Version != "new-lab" || second.Routes[0].Candidate.Deployment != "lab-b" || first.Policy.Version != "fallback-lab-1" {
		t.Fatal("inconsistent publication")
	}
}
