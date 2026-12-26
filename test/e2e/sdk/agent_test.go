package sdk_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/examples/agent-go/agent"
	sdk "github.com/luzhuzai/l-ai-gateway/sdk/go"
)

func TestAgentWorkflow(t *testing.T) {
	for _, broken := range []bool{false, true} {
		name := "complete"
		if broken {
			name = "partial_plan"
		}
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "run")
			ctx, stop := context.WithTimeout(t.Context(), 8*time.Second)
			defer stop()
			var mu sync.Mutex
			keys, steps := map[string]bool{}, map[string]bool{}
			var chats, lookups, cancels, states int
			both := make(chan struct{})
			_, cfg := gateway(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				mu.Lock()
				defer mu.Unlock()
				if r.Method == "POST" {
					k := r.Header.Get("Idempotency-Key")
					if k == "" || keys[k] {
						t.Error("invalid key reuse")
					}
					keys[k] = true
				}
				switch r.URL.Path {
				case "/gw/v1/tasks":
					send(w, 201, `{"task_id":"`+taskID+`","status":"ACTIVE","max_parallel":2}`)
				case chatPath:
					step := r.Header.Get("X-Step-Id")
					if r.Header.Get("X-Task-Id") != taskID || step == "" || steps[step] {
						t.Error("lost task association")
					}
					steps[step] = true
					chats++
					switch chats {
					case 1:
						if broken {
							send(w, 200, textFrame+"event: error\ndata: {}\n\n")
							return
						}
					case 2:
						mu.Unlock()
						select {
						case <-both:
						case <-ctx.Done():
							t.Error("branches did not overlap")
						}
						mu.Lock()
					case 3:
						close(both)
					case 4:
					default:
						t.Error("unexpected chat")
					}
					send(w, 200, textFrame+finishFrame+doneFrame)
				case "/gw/v1/requests/" + responseID:
					lookups++
					send(w, 200, `{"request_id":"`+responseID+`","api_operation":"chat.completions","status":"SUCCEEDED","attempts":[]}`)
				case "/gw/v1/tasks/" + taskID + "/cancel":
					cancels++
					if r.Method != "POST" || r.ContentLength != 0 {
						t.Error("invalid cancel")
					}
					send(w, 202, `{"task_id":"`+taskID+`","status":"CANCELLING"}`)
				case "/gw/v1/tasks/" + taskID:
					states++
					send(w, 200, `{"task_id":"`+taskID+`","status":"CANCELLED"}`)
				default:
					t.Error("unknown operation")
				}
			}))
			cfg.MaxParallelPerTask = 2
			c := client(t, cfg)
			var log bytes.Buffer
			err := agent.Run(ctx, c, dir, &log)
			if broken != errors.Is(err, sdk.ErrIncomplete) || (!broken && err != nil) {
				t.Fatalf("unexpected agent result: %v", err)
			}
			if err := agent.Run(ctx, c, dir, &log); err == nil {
				t.Fatal("reused run directory")
			}
			mu.Lock()
			defer mu.Unlock()
			want := 4
			if broken {
				want = 1
			}
			if chats != want || lookups < 1 || cancels != 1 || states != 1 {
				t.Fatalf("chats=%d lookups=%d cancels=%d states=%d", chats, lookups, cancels, states)
			}
			files, err := os.ReadDir(dir)
			check(t, err)
			if len(files) < want+2 {
				t.Fatal("missing durable operation records")
			}
			all := log.String()
			for _, f := range files {
				b, err := os.ReadFile(filepath.Join(dir, f.Name()))
				check(t, err)
				all += string(b)
			}
			for k := range keys {
				if strings.Contains(all, k) {
					t.Fatal("key recorded")
				}
			}
			if strings.Contains(all, cfg.Token) || strings.Contains(all, "fragment") || !strings.Contains(log.String(), `"ttft_ns"`) || !strings.Contains(log.String(), `"elapsed_ns"`) {
				t.Fatal("missing timing or leaked payload")
			}
			for line := range strings.Lines(log.String()) {
				if !json.Valid([]byte(line)) {
					t.Fatal("invalid audit JSON")
				}
			}
		})
	}
}
