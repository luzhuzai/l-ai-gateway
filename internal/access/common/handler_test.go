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
	otherProject, otherSubject := key("project", tenantA), key("subject", tenantA)
	otherProject.Principal.Project = taskID
	otherSubject.Principal.ID = stepID
	keys := []auth.Key{key("one", tenantA), key("two", tenantB), otherProject, otherSubject, key("rotated", tenantA)}
	var got []domain.Request
	h := handler(t, config(t, keys...), func(w http.ResponseWriter, r *http.Request) {
		intent, ok := common.Chat(r.Context())
		if !ok || intent.Request.Operation != domain.ChatCompletions || intent.Request.ID == "" ||
			string(intent.Request.ID) != w.Header().Get("X-Request-Id") || intent.Request.ID == subject {
			t.Fatal("missing or forged request identity")
		}
		if len(r.Header) != 0 {
			t.Error("forwarded client headers")
		}
		if r.Body != http.NoBody || r.GetBody != nil {
			t.Error("raw body still available")
		}
		got = append(got, intent.Request)
		w.WriteHeader(204)
	})
	for i, k := range keys {
		r := request(k.Prefix, chat)
		for _, name := range []string{"Cookie", "X-Idempotency-Key", "X-Tenant-Id", "X-Project-Id", "X-Principal-Id", "X-Envoy-Retry-On",
			"X-Envoy-Max-Retries", "X-Envoy-Upstream-Rq-Timeout-Ms", "X-Provider", "X-Request-Id"} {
			r.Header.Set(name, subject)
		}
		if w := serve(h, r); w.Code != 204 || len(got) != i+1 || got[i].Principal != k.Principal {
			t.Fatalf("incorrect identity or status %d", w.Code)
		}
	}
	for i, q := range got {
		if q.KeyHMAC == (domain.Digest{}) || q.BodyHMAC != got[0].BodyHMAC {
			t.Fatal("missing key digest or credential-dependent body digest")
		}
		for _, prior := range got[:i] {
			if q.ID == prior.ID || (q.KeyHMAC == prior.KeyHMAC) != (q.Principal == prior.Principal) {
				t.Fatal("request ID reused or key digest inconsistent with authenticated scope")
			}
		}
	}
}
