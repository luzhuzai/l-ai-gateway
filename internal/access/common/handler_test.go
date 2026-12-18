package common_test

import (
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/access/common"
	"github.com/luzhuzai/l-ai-gateway/internal/auth"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

const (
	authority = "gateway.example.test"
	chatPath  = "/v1/chat/completions"
	tenantA   = "018f9c20-1111-7111-8111-111111111111"
	tenantB   = "018f9c20-2222-7222-8222-222222222222"
	project   = "018f9c20-3333-7333-8333-333333333333"
	subject   = "018f9c20-4444-7444-8444-444444444444"
	taskID    = "018f9c20-5555-7555-8555-555555555555"
	stepID    = "018f9c20-6666-7666-8666-666666666666"
	chat      = `{"model":"text","messages":[{"role":"user","content":"synthetic-marker"}],"max_completion_tokens":12}`
)

func token(prefix string) string { return prefix + "." + strings.Repeat("A", 43) }

func key(prefix, tenant string) auth.Key {
	return auth.Key{
		Prefix: prefix, Digest: sha256.Sum256([]byte(token(prefix))),
		ExpiresAt: time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC),
		Principal: domain.Principal{Tenant: domain.TenantID(tenant), Project: project, ID: subject},
		Models:    []string{"text"}, MaxCompletionTokens: 64, ReadRequests: true,
	}
}

func config(t *testing.T, keys ...auth.Key) common.Config {
	t.Helper()
	if len(keys) == 0 {
		keys = []auth.Key{key("one", tenantA)}
	}
	store, err := auth.NewStore(keys)
	if err != nil {
		t.Fatal(err)
	}
	return common.Config{Authority: authority, Keys: store, HMACKey: []byte(strings.Repeat("k", 32)), Limits: common.DefaultLimits()}
}

func handler(t *testing.T, cfg common.Config, next http.HandlerFunc) http.Handler {
	t.Helper()
	h, err := common.NewHandler(cfg, next)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func request(prefix, body string) *http.Request {
	r := httptest.NewRequest("POST", "https://"+authority+chatPath, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+token(prefix))
	r.Header.Set("Idempotency-Key", "same-operation")
	r.Header.Set("Content-Type", "application/json")
	return r
}

func serve(h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestV09AuthenticatedScope(t *testing.T) {
	keys := []auth.Key{key("one", tenantA), key("two", tenantB), key("rotated", tenantA)}
	var got []domain.Request
	h := handler(t, config(t, keys...), func(w http.ResponseWriter, r *http.Request) {
		intent, ok := common.Chat(r.Context())
		if !ok || intent.Request.Operation != domain.ChatCompletions || intent.Request.ID == "" ||
			string(intent.Request.ID) != w.Header().Get("X-Request-Id") || intent.Request.ID == subject {
			t.Fatal("missing or forged request identity")
		}
		for _, name := range []string{"Authorization", "Cookie", "Idempotency-Key", "X-Tenant-Id", "X-Project-Id",
			"X-Principal-Id", "X-Envoy-Retry-On", "X-Envoy-Max-Retries", "X-Envoy-Upstream-Rq-Timeout-Ms", "X-Provider", "X-Request-Id"} {
			if r.Header.Get(name) != "" {
				t.Errorf("forwarded %s", name)
			}
		}
		if r.Body != http.NoBody || r.GetBody != nil {
			t.Error("raw body still available")
		}
		got = append(got, intent.Request)
		w.WriteHeader(204)
	})
	for _, k := range keys {
		r := request(k.Prefix, chat)
		for _, name := range []string{"Cookie", "X-Tenant-Id", "X-Project-Id", "X-Principal-Id", "X-Envoy-Retry-On",
			"X-Envoy-Max-Retries", "X-Envoy-Upstream-Rq-Timeout-Ms", "X-Provider", "X-Request-Id"} {
			r.Header.Set(name, subject)
		}
		if w := serve(h, r); w.Code != 204 || got[len(got)-1].Principal != k.Principal {
			t.Fatalf("incorrect identity or status %d", w.Code)
		}
	}
	if len(got) != 3 || got[0].KeyHMAC == got[1].KeyHMAC || got[0].KeyHMAC != got[2].KeyHMAC ||
		got[0].ID == got[2].ID || got[0].KeyHMAC == (domain.Digest{}) {
		t.Fatal("deduplication must follow authenticated scope across key rotation")
	}
}
