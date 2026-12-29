package g22_test

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/access/common"
	"github.com/luzhuzai/l-ai-gateway/internal/auth"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
)

// Feed only the Chat projection to the real v1 parser. This is not a WS or MCP server.
func TestV63DraftProjection(t *testing.T) {
	type fields = map[string]json.RawMessage
	var ws struct{ Success []struct{ Request fields } }
	var mcp struct {
		Body struct{ Params struct{ Arguments fields } }
	}
	check(t, json.Unmarshal([]byte(file(t, "docs/phase2/contracts/ws.json")), &ws))
	check(t, json.Unmarshal([]byte(file(t, "docs/phase2/contracts/mcp.json")), &mcp))
	args := mcp.Body.Params.Arguments
	if len(ws.Success) == 0 || ws.Success[0].Request == nil || args["idempotency_key"] == nil {
		t.Fatal("missing draft projection")
	}
	delete(args, "idempotency_key")
	p := domain.Principal{Tenant: tenant, Project: project, ID: principal}
	token, err := auth.Issue("projection")
	check(t, err)
	keys, err := auth.NewStore([]auth.Key{{Prefix: "projection", Digest: sha256.Sum256([]byte(token)), Principal: p,
		Models: []string{"chat-standard"}, MaxCompletionTokens: 1024, ExpiresAt: time.Now().Add(time.Hour)}})
	check(t, err)
	secret := make([]byte, 32)
	rand.Read(secret)
	key, err := identity.NewID()
	check(t, err)
	var captured domain.Request
	h, err := common.NewHandler(common.Config{Authority: "gateway.invalid", Keys: keys, HMACKey: secret,
		Limits: common.DefaultLimits(), Clock: ports.WallClock{}, NewID: identity.NewID},
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			intent, ok := common.Chat(r.Context())
			if !ok || intent.Request.Principal != p || !common.Authorized(r.Context()) {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			captured = intent.Request
			w.WriteHeader(http.StatusNoContent)
		}))
	check(t, err)
	parse := func(t *testing.T, body fields, task, step string, want int) domain.Request {
		t.Helper()
		captured = domain.Request{}
		b, err := json.Marshal(body)
		check(t, err)
		req := httptest.NewRequestWithContext(t.Context(), "POST", "https://gateway.invalid/v1/chat/completions", bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Idempotency-Key", key)
		if task != "" {
			req.Header.Set("X-Task-Id", task)
		}
		if step != "" {
			req.Header.Set("X-Step-Id", step)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want || (captured.ID != "") != (want == 204) {
			t.Fatalf("v1 admission %d, want %d", w.Code, want)
		}
		return captured
	}
	for _, sampleCase := range []struct {
		name string
		body fields
	}{{"ws", ws.Success[0].Request}, {"mcp", args}} {
		name, body := sampleCase.name, sampleCase.body
		t.Run(name, func(t *testing.T) {
			sample := parse(t, body, "", "", 204)
			delete(body, "stream")
			plain := parse(t, body, "", "", 204)
			body["stream"] = json.RawMessage("false")
			explicit := parse(t, body, "", "", 204)
			body["stream"] = json.RawMessage("true")
			stream := parse(t, body, "", "", 204)
			if sample.KeyHMAC != plain.KeyHMAC || plain.KeyHMAC != stream.KeyHMAC || plain.BodyHMAC != explicit.BodyHMAC ||
				plain.BodyHMAC == stream.BodyHMAC || (sample.BodyHMAC == stream.BodyHMAC) != (name == "ws") {
				t.Fatal("v1 stream normalization changed")
			}
			parse(t, body, tenant, "", 400)
			task := parse(t, body, tenant, project, 204)
			if task.KeyHMAC != stream.KeyHMAC || task.BodyHMAC == stream.BodyHMAC {
				t.Fatal("task binding changed")
			}
			for _, k := range []string{"tenant_id", "project_id", "principal_id", "price_version", "quote_id", "idempotency_key", "client_request_id", "approval_id", "upstream_url"} {
				body[k] = json.RawMessage(`"forbidden"`)
				parse(t, body, "", "", 400)
				delete(body, k)
			}
		})
	}
}
