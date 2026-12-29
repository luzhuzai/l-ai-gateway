package g22_test

import (
	"bytes"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/luzhuzai/l-ai-gateway/sdk/go"
)

// A synthetic error vector for the unmodified G14 decoder, not a G28 or G30 route.
func TestV63QuoteRejection(t *testing.T) {
	const chatStatus, chatCode = 403, "forbidden"
	for _, tc := range []struct {
		name   string
		status int
		code   string
	}{
		{"unmapped_control", 409, "quote_changed"},
		{"v1_chat", chatStatus, chatCode},
		{"v1_fresh", chatStatus, chatCode},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.ProtoMajor != 2 || r.Method != "POST" || r.URL.Path != "/v1/chat/completions" {
					t.Error("wrong vector endpoint")
					w.WriteHeader(400)
					return
				}
				calls.Add(1)
				id, err := sdk.NewID()
				if err != nil {
					t.Error("ID generation failed")
					return
				}
				w.Header().Set("X-Request-Id", id)
				w.Header().Set("Content-Type", "application/json")
				kind := "gateway_error"
				if tc.status == 409 {
					kind = "conflict"
				}
				w.WriteHeader(tc.status)
				if json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{
					"type": kind, "code": tc.code, "message": http.StatusText(tc.status), "request_id": id,
				}}) != nil {
					t.Error("error vector write failed")
				}
			}))
			s.EnableHTTP2 = true
			s.StartTLS()
			defer s.Close()
			roots := x509.NewCertPool()
			roots.AddCert(s.Certificate())
			c, err := sdk.New(sdk.Config{BaseURL: s.URL, Token: "synthetic", RootCAs: roots, Timeout: 5 * time.Second})
			check(t, err)
			defer c.Close()
			input := sdk.ChatInput{Model: "chat-standard", MaxCompletionTokens: 8, Messages: []sdk.Message{{Role: "user", Content: "fixture"}}}
			op, err := c.PrepareChat("", "", input)
			check(t, err)
			if tc.name == "v1_fresh" {
				result, err := op.Do(t.Context())
				var api *sdk.APIError
				if !errors.As(err, &api) || api.Status != 403 || api.Code != "forbidden" || result.Committed ||
					result.CanContinue() || result.ResponseID == "" || result.RequestID != result.ResponseID ||
					errors.Is(err, sdk.ErrUnknownID) || calls.Load() != 1 {
					t.Fatal("wrong G14 correlation ID or non-terminal fresh refusal")
				}
				if _, err := op.Recover(t.Context()); !errors.Is(err, sdk.ErrOperationState) || calls.Load() != 1 {
					t.Fatal("fresh refusal was retried")
				}
				return
			}
			// The checkpoint stands for an unresolved call. No implicit retry.
			restored, err := c.Restore(op.Checkpoint(), input)
			check(t, err)
			result, err := restored.Recover(t.Context())
			var api *sdk.APIError
			if !errors.As(err, &api) || api.Status != tc.status || result.ResponseID == "" || result.RequestID != "" ||
				result.Committed || result.CanContinue() || calls.Load() != 1 {
				t.Fatal("wrong recovery pointer or repeated HTTP operation")
			}
			if tc.name == "unmapped_control" {
				if api.Code != "unexpected_response" || !errors.Is(err, sdk.ErrUnknownID) {
					t.Fatal("G14 unknown conflict semantics changed")
				}
				return
			}
			if api.Code != "forbidden" || api.Status != 403 || errors.Is(err, sdk.ErrUnknownID) {
				t.Fatalf("v1 quote rejection decoded as %d %s", api.Status, api.Code)
			}
			if _, err := restored.Recover(t.Context()); !errors.Is(err, sdk.ErrOperationState) || calls.Load() != 1 {
				t.Fatal("refusal must terminate this recovery")
			}
		})
	}
}

func closedNotFound(raw []byte, current string) bool {
	// Compare tokens to reject duplicate keys, unknown fields and trailing
	// values without making object member order part of the contract.
	d := json.NewDecoder(bytes.NewReader(raw))
	take := func(want any) bool {
		got, err := d.Token()
		return err == nil && got == want
	}
	if current == "" || !take(json.Delim('{')) || !take("error") || !take(json.Delim('{')) {
		return false
	}
	fields := map[string]string{"type": "gateway_error", "code": "not_found", "message": "Not Found", "request_id": current}
	for d.More() {
		k, err := d.Token()
		key, ok := k.(string)
		if err != nil || !ok {
			return false
		}
		value, ok := fields[key]
		if !ok || !take(value) {
			return false
		}
		delete(fields, key)
	}
	if len(fields) != 0 || !take(json.Delim('}')) || !take(json.Delim('}')) {
		return false
	}
	_, err := d.Token()
	return err == io.EOF
}

func TestV62ErrorShape(t *testing.T) {
	good := `{"error":{"type":"gateway_error","code":"not_found","message":"Not Found","request_id":"` + other + `"}}`
	if !closedNotFound([]byte(good), other) {
		t.Fatal("missing positive control")
	}
	for _, bad := range []string{
		`{"attempts":[{}],` + good[1:],
		`{"error":{"task_id":"` + tenant + `",` + good[len(`{"error":{`):],
		`{"error":{"code":"foreign",` + good[len(`{"error":{`):],
		good + `{}`,
	} {
		if closedNotFound([]byte(bad), other) {
			t.Fatal("error shape accepted hidden data")
		}
	}
	if closedNotFound([]byte(good), tenant) {
		t.Fatal("error shape accepted foreign pointer")
	}
}

// Inspect the real H2 response before the SDK discards fields on non-2xx.
func checkHidden(t *testing.T, f *fixture, s *httptest.Server, token, request, attempt, task, step string, input sdk.ChatInput) {
	t.Helper()
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		endpoint := s.URL + "/gw/v1/requests/" + request
		var body io.Reader
		if method == http.MethodPost {
			endpoint = s.URL + "/v1/chat/completions"
			b, err := json.Marshal(input)
			check(t, err)
			body = bytes.NewReader(b)
		}
		req, err := http.NewRequestWithContext(f.ctx, method, endpoint, body)
		check(t, err)
		req.Header.Set("Authorization", "Bearer "+token)
		if method == http.MethodPost {
			key, err := sdk.NewID()
			check(t, err)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Task-Id", task)
			req.Header.Set("X-Step-Id", step)
			req.Header.Set("Idempotency-Key", key)
		}
		resp, err := s.Client().Do(req)
		check(t, err)
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 4097))
		check(t, resp.Body.Close())
		check(t, err)
		id := resp.Header.Get("X-Request-Id")
		if resp.ProtoMajor != 2 || resp.StatusCode != 404 || len(raw) > 4096 || len(resp.Header.Values("X-Request-Id")) != 1 ||
			id == "" || id == request || id == attempt || id == task || id == step || !closedNotFound(raw, id) {
			t.Fatalf("%s leaked data or changed the 404 envelope", method)
		}
	}
}
