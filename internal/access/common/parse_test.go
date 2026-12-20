package common_test

import (
	"bufio"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/luzhuzai/l-ai-gateway/internal/access/common"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
)

func TestV10ChunkedTrailer(t *testing.T) {
	calls := 0
	h := handler(t, config(t), func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(204)
	})
	// HTTP/1 populates undeclared trailers on the original request only
	// when the chunked reader reaches EOF.
	for _, tc := range []struct {
		trailer string
		want    int
	}{
		{"Idempotency-Key: different\r\n", 400},
		{"X-Step-Id: " + stepID + "\r\n", 400},
		{"", 204},
	} {
		var wire strings.Builder
		fmt.Fprintf(&wire, "POST %s HTTP/1.1\r\nHost: %s\r\nTransfer-Encoding: chunked\r\n", chatPath, authority)
		if err := request("one", chat).Header.Write(&wire); err != nil {
			t.Fatal("writing synthetic headers")
		}
		fmt.Fprintf(&wire, "\r\n%x\r\n%s\r\n0\r\n%s\r\n", len(chat), chat, tc.trailer)
		r, err := http.ReadRequest(bufio.NewReader(strings.NewReader(wire.String())))
		if err != nil {
			t.Fatal("invalid test fixture")
		}
		r.RemoteAddr = "192.0.2.1:443"
		w := serve(h, r)
		r.Body.Close()
		if w.Code != tc.want {
			t.Errorf("chunked upload got %d, want %d", w.Code, tc.want)
		}
	}
	if calls != 1 {
		t.Fatalf("dispatched %d chunked uploads, want 1", calls)
	}
}

func TestV10RejectBeforeDispatch(t *testing.T) {
	calls := 0
	h := handler(t, config(t), func(http.ResponseWriter, *http.Request) { calls++ })
	limit := chat + strings.Repeat(" ", (1<<20)-len(chat))
	for _, tc := range []struct {
		name   string
		body   string
		change func(*http.Request)
		want   int
	}{
		{"too large", limit + " ", nil, 413},
		{"unknown length", limit + " ", func(r *http.Request) { r.ContentLength = -1 }, 413},
		{"nested duplicate", strings.Replace(chat, `"role"`, `"role":"assistant","r\u006fle"`, 1), nil, 400},
		{"duplicate", strings.Replace(chat, `"model"`, `"model":"other","model"`, 1), nil, 400},
		{"unknown", chat[:len(chat)-1] + `,"temperature":0}`, nil, 400},
		{"unknown nested", strings.Replace(chat, `"role"`, `"name":"extra","role"`, 1), nil, 400},
		{"case", strings.Replace(chat, "model", "Model", 1), nil, 400},
		{"step only", chat, func(r *http.Request) { r.Header.Set("X-Step-Id", stepID) }, 400},
		{"task only", chat, func(r *http.Request) { r.Header.Set("X-Task-Id", taskID) }, 400},
		{"bad uuid", chat, func(r *http.Request) { r.Header.Set("X-Task-Id", taskID); r.Header.Set("X-Step-Id", "bad") }, 400},
		{"trailing", chat + "{}", nil, 400},
		{"stream null", chat[:len(chat)-1] + `,"stream":null}`, nil, 400},
		{"empty messages", `{"model":"text","messages":[],"max_completion_tokens":1}`, nil, 400},
		{"empty content", strings.Replace(chat, "synthetic-marker", "", 1), nil, 400},
		{"non text", strings.Replace(chat, `"synthetic-marker"`, "[]", 1), nil, 400},
		{"bad role", strings.Replace(chat, "user", "tool", 1), nil, 400},
		{"no model", strings.Replace(chat, `"model":"text",`, "", 1), nil, 400},
		{"invalid UTF8", strings.Replace(chat, "synthetic-marker", "\xff", 1), nil, 400},
		{"unpaired surrogate", strings.Replace(chat, "synthetic-marker", `\ud800`, 1), nil, 400},
		{"no tokens", strings.Replace(chat, "12", "0", 1), nil, 400},
		{"overflow", strings.Replace(chat, "12", "9223372036854775808", 1), nil, 400},
		{"fraction", strings.Replace(chat, "12", "1.5", 1), nil, 400},
		{"model policy", strings.Replace(chat, "text", "private", 1), nil, 403},
		{"token policy", strings.Replace(chat, "12", "65", 1), nil, 403},
		{"query", chat, func(r *http.Request) { r.URL.RawQuery = "model=x" }, 400},
		{"bad host", chat, func(r *http.Request) { r.Host = "foreign.test" }, 400},
		{"wrong method", chat, func(r *http.Request) { r.Method = "GET" }, 400},
		{"media type", chat, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }, 400},
		{"duplicate charset", chat, func(r *http.Request) { r.Header.Set("Content-Type", "application/json; charset=utf-8; CHARSET=utf-8") }, 400},
		{"unknown continuation", chat, func(r *http.Request) { r.Header.Set("Content-Type", "application/json; extra*1=value") }, 400},
		{"ambiguous charset", chat, func(r *http.Request) {
			r.Header.Set("Content-Type", "application/json; charset=ascii; charset*=utf-8''utf-8")
		}, 400},
		{"compressed", chat, func(r *http.Request) { r.Header.Set("Content-Encoding", "gzip") }, 400},
		{"missing idempotency", chat, func(r *http.Request) { r.Header.Del("Idempotency-Key") }, 400},
		{"long idempotency", chat, func(r *http.Request) { r.Header.Set("Idempotency-Key", strings.Repeat("a", 129)) }, 400},
		{"joined header", chat, func(r *http.Request) { r.Header.Set("Idempotency-Key", "a,b") }, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := request("one", tc.body)
			if tc.change != nil {
				tc.change(r)
			}
			w := serve(h, r)
			var problem struct {
				Error struct {
					Code domain.Reason
					ID   string `json:"request_id"`
				}
			}
			expected := map[int]domain.Reason{400: domain.InvalidRequest, 403: domain.Forbidden, 413: domain.PayloadTooLarge}
			if w.Code != tc.want || json.Unmarshal(w.Body.Bytes(), &problem) != nil || problem.Error.Code != expected[tc.want] ||
				identity.UUID(problem.Error.ID) == "" || w.Header().Get("X-Request-Id") != problem.Error.ID {
				t.Fatalf("got %d/%s want %d and structured error", w.Code, problem.Error.Code, tc.want)
			}
		})
	}
	for _, name := range []string{"Content-Type", "Authorization", "Idempotency-Key", "X-Task-Id", "X-Step-Id", "Content-Length", "Origin", "X-Forwarded-For"} {
		r := request("one", chat)
		r.Header.Set("X-Task-Id", taskID)
		r.Header.Set("X-Step-Id", stepID)
		r.Header.Set("Content-Length", strconv.Itoa(len(chat)))
		r.Header.Set("Origin", "https://"+authority)
		r.Header.Set("X-Forwarded-For", "192.0.2.1")
		r.Header.Add(name, r.Header.Get(name))
		if w := serve(h, r); w.Code != 400 {
			t.Errorf("duplicate %s got %d", name, w.Code)
		}
	}
	if calls != 0 {
		t.Fatalf("%d invalid requests dispatched", calls)
	}
	r := request("one", limit)
	r.Header.Set("Content-Type", `Application/JSON; Charset="UTF-8"`)
	if w := serve(h, r); w.Code != 200 || calls != 1 {
		t.Fatalf("exact limit rejected: %d", w.Code)
	}
}

func TestV11SemanticDigest(t *testing.T) {
	const a = `{"model":"text","messages":[{"role":"system","content":"a"},{"role":"user","content":"b"}],"max_completion_tokens":12}`
	const b = `{ "max_completion_tokens":12,"messages":[{"content":"\u0061","role":"system"},{"content":"b","role":"user"}],"stream":false,"model":"text"}`
	const swapped = `{"model":"text","messages":[{"role":"user","content":"b"},{"role":"system","content":"a"}],"max_completion_tokens":12}`
	var got domain.Intent
	h := handler(t, config(t), func(w http.ResponseWriter, r *http.Request) {
		got, _ = common.Chat(r.Context())
	})
	digest := func(body, task, step string) domain.Digest {
		t.Helper()
		r := request("one", body)
		if task != "" {
			r.Header.Set("X-Task-Id", task)
			r.Header.Set("X-Step-Id", step)
		}
		if w := serve(h, r); w.Code != 200 || got.Request.BodyHMAC == (domain.Digest{}) || !got.Required.Text || got.MaxCompletionTokens < 1 {
			t.Fatalf("missing normalized chat, status %d", w.Code)
		}
		return got.Request.BodyHMAC
	}
	first := digest(a, "", "")
	// Independently derived using sorted compact JSON and the v1 domain.
	const golden = "f4ad2074c134f33a83e374c9903d4b80c81a8e39da13b666351b6d69ed7e82cf"
	if got.Required.Stream || hex.EncodeToString(first[:]) != golden {
		t.Fatal("changed v1 digest or default stream")
	}
	if first != digest(b, "", "") || got.Required.Stream {
		t.Fatal("default stream, escapes or field order changed digest")
	}
	if first == digest(swapped, "", "") || first == digest(strings.Replace(a, "12", "13", 1), "", "") ||
		first == digest(strings.Replace(b, "false", "true", 1), "", "") || !got.Required.Stream {
		t.Fatal("business change not covered")
	}
	escaped := digest(strings.Replace(b, `\u0061`, `\ud83d\ude80`, 1), "", "")
	if escaped == first || escaped != digest(strings.Replace(a, `"a"`, `"🚀"`, 1), "", "") ||
		first == digest(strings.Replace(a, "system", "assistant", 1), "", "") {
		t.Fatal("message content, Unicode escape or role canonicalization failed")
	}
	linked := digest(a, taskID, stepID)
	if first == linked || linked != digest(b, strings.ToUpper(taskID), stepID) || linked == digest(a, taskID, subject) || linked == digest(a, subject, stepID) {
		t.Fatal("association headers not canonicalized or not covered")
	}
}
