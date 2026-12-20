package openai_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
)

func TestLocalRejection(t *testing.T) {
	var received atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received.Add(1)
		w.WriteHeader(500)
	}))
	defer up.Close()
	a, at, in := setup(t, up.URL, true)
	for name, change := range map[string]func(*domain.Intent, *domain.Candidate){
		"alias":      func(i *domain.Intent, c *domain.Candidate) { i.Model = "other" },
		"deployment": func(i *domain.Intent, c *domain.Candidate) { c.Deployment = "other" },
		"account":    func(i *domain.Intent, c *domain.Candidate) { c.Provider = "other" },
		"model":      func(i *domain.Intent, c *domain.Candidate) { c.Model = "other" },
		"stream":     func(i *domain.Intent, c *domain.Candidate) { c.Features.Stream = false },
		"role": func(i *domain.Intent, c *domain.Candidate) {
			i.Messages = []domain.Message{{Role: "tool", Content: "x"}}
		},
		"cap":   func(i *domain.Intent, c *domain.Candidate) { i.MaxCompletionTokens = c.MaxOutputTokens + 1 },
		"zero":  func(i *domain.Intent, c *domain.Candidate) { i.MaxCompletionTokens = 0 },
		"empty": func(i *domain.Intent, c *domain.Candidate) { i.Messages = nil },
		"escaped": func(i *domain.Intent, c *domain.Candidate) {
			i.Messages = []domain.Message{{Role: domain.User, Content: strings.Repeat("\x00", 200000)}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			at, in := at, in
			change(&in, &at.Candidate)
			if a.Validate(in, at.Candidate) == nil {
				t.Fatal("invalid candidate accepted")
			}
			s, err := a.Open(t.Context(), at, in)
			var f *domain.Failure
			if s != nil || !errors.As(err, &f) || f.Evidence.Execution != domain.NotExecuted || f.Evidence.Cost != domain.NoCharge {
				t.Fatal("bad local rejection")
			}
		})
	}
	mismatch := at
	mismatch.Lease.Principal.Project = "other"
	if s, err := a.Open(t.Context(), mismatch, in); s != nil || !errors.Is(err, domain.InvalidRequest) {
		t.Fatal("cross-project lease accepted")
	}
	at.Lease.Deadline = time.Unix(1, 0)
	if s, err := a.Open(t.Context(), at, in); s != nil || !errors.Is(err, domain.DeadlineExceeded) {
		t.Fatal("expired lease accepted")
	}
	if received.Load() != 0 {
		t.Fatal("rejected request reached provider")
	}
}

func TestRejectedResponses(t *testing.T) {
	const finish = `data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}` + "\n\n"
	const done = "data: [DONE]\n\n"
	const late = `data: {"choices":[{"index":0,"delta":{"content":"late"}}],"usage":{"prompt_tokens":0,"completion_tokens":0,"total_tokens":0}}` + "\n\n"
	const duplicate = `data: {"choices":[],"usage":{"prompt_tokens":7,"completion_tokens":2,"total_tokens":9,"total_tokens":0,"prompt_tokens":0,"completion_tokens":0}}` + "\n\n"
	for _, tc := range []struct {
		name, data string
		stream     bool
		reason     domain.Reason
	}{
		{"bare end", done, true, domain.UpstreamInterrupted},
		{"late text", finish + late + done, true, domain.UpstreamInterrupted},
		{"duplicate usage fields", finish + duplicate + done, true, domain.UpstreamInterrupted},
		{"duplicate finish", finish + finish + done, true, domain.UpstreamInterrupted},
		{"partial end", finish + "data: [DONE]\n", true, domain.UpstreamInterrupted},
		{"provider failure", finish + "event: error\ndata: private-marker\n\n" + done, true, domain.UpstreamFailure},
		{"protocol", "event: other\ndata: {}\n\n" + finish + done, true, domain.UnsupportedCapability},
		{"tool", string(vector(t, "unsupported.json")), false, domain.UnsupportedCapability},
		{"missing reason", `{"choices":[{"index":0,"message":{"role":"assistant","content":"x"}}]}`, false, domain.UpstreamInterrupted},
		{"oversize", strings.Repeat(" ", 1<<20) + "{}", false, domain.PayloadTooLarge},
		{"multiple", `{"choices":[{},{}]}`, false, domain.UnsupportedCapability},
		{"wrong model", `{"model":"other","choices":[]}`, false, domain.UpstreamInterrupted},
		{"missing count", `{"choices":[],"usage":{"total_tokens":0}}`, false, domain.UpstreamInterrupted},
		{"totals", `{"choices":[{"index":0,"message":{"role":"assistant","content":""},"finish_reason":"stop"}],"usage":{"prompt_tokens":2,"completion_tokens":1,"total_tokens":0}}`, false, domain.UpstreamInterrupted},
		{"surrogate", `{"choices":[{"index":0,"message":{"role":"assistant","content":"\ud800"},"finish_reason":"stop"}]}`, false, domain.UpstreamInterrupted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				ct := "application/json"
				if tc.stream {
					ct = "text/event-stream"
				}
				w.Header().Set("Content-Type", ct)
				io.WriteString(w, tc.data)
			}))
			defer up.Close()
			a, at, in := setup(t, up.URL, tc.stream)
			s, err := a.Open(t.Context(), at, in)
			if err == nil {
				err = ports.ReadStream(t.Context(), at, s, nil, func(e domain.Event) error {
					if e.Kind == domain.End || e.Kind == domain.UsageEvent || e.Kind == domain.TextDelta {
						t.Error("delivered invalid data")
					}
					return nil
				})
			}
			var f *domain.Failure
			if !errors.As(err, &f) || !errors.Is(err, tc.reason) || f.Evidence.Usage != nil || f.Evidence.Cost != domain.CostUnknown || strings.Contains(err.Error(), "private-marker") {
				t.Fatalf("invalid evidence or result: %v", err)
			}
		})
	}
}
