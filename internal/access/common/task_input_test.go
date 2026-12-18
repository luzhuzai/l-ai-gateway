package common_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/luzhuzai/l-ai-gateway/internal/access/common"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

// Only exercise the input boundary. No task endpoints or state mutations.
func TestTaskInputScope(t *testing.T) {
	k := key("agent", tenantA)
	k.ManageTasks = true
	const path = "/gw/v1/tasks"
	const body = `{"deadline_at":"2099-01-01T00:00:00Z","budget_nanos":100,"max_parallel":1,"max_attempts":2,"max_steps":2}`
	var requests []domain.Request
	h := handler(t, config(t, k, key("one", tenantA)), func(w http.ResponseWriter, r *http.Request) {
		q, in, ok := common.Task(r.Context())
		if !ok || q.Principal != k.Principal || (q.Operation == domain.TasksCreate && in.BudgetNanos != 100) {
			t.Fatal("incorrect task input")
		}
		requests = append(requests, q)
		w.WriteHeader(204)
	})
	for _, tc := range []struct {
		method, suffix, body, prefix string
		want                         int
	}{
		{"POST", "", body, "agent", 204},
		{"POST", "/" + taskID + "/cancel", "", "agent", 204},
		{"POST", "/" + subject + "/cancel", "", "agent", 204},
		{"GET", "/" + taskID, "", "agent", 204},
		{"GET", "/" + taskID, "", "one", 404},
		{"POST", "", body, "one", 403},
		{"POST", "/" + taskID + "/cancel", body, "agent", 400},
		{"POST", "", strings.Replace(body, "100", "0", 1), "agent", 400},
		{"POST", "", strings.Replace(body, `"max_steps":2`, `"max_steps":2147483648`, 1), "agent", 400},
		{"POST", "", strings.Replace(body, `"max_steps"`, `"max_steps":1,"max_steps"`, 1), "agent", 400},
	} {
		r := httptest.NewRequest(tc.method, "https://"+authority+path+tc.suffix, strings.NewReader(tc.body))
		r.Header.Set("Authorization", "Bearer "+token(tc.prefix))
		if tc.method == "POST" {
			r.Header.Set("Idempotency-Key", "same-operation")
		}
		if tc.body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		if w := serve(h, r); w.Code != tc.want {
			t.Fatalf("status %d want %d", w.Code, tc.want)
		}
	}
	if len(requests) != 4 || requests[0].KeyHMAC == requests[1].KeyHMAC || requests[1].KeyHMAC != requests[2].KeyHMAC ||
		requests[1].BodyHMAC == requests[2].BodyHMAC || requests[3].Ref.Task != taskID {
		t.Fatal("operation scope or path missing")
	}
}
