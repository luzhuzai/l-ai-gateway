// Package app assembles one authorized business handler for all entrances.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/access/common"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/engine"
	"github.com/luzhuzai/l-ai-gateway/internal/observe"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/stream"
)

type Dependencies struct {
	engine.Engine
	monitor *observe.Monitor
	version func() string
	reload  func([]byte) error
	Access  common.Config
	Budget  *stream.Budget
	NewSink func(context.Context, http.ResponseWriter, stream.Config) (*stream.Sink, error)
}

func handler(deps Dependencies) (http.Handler, error) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/chat/completions", deps.chat)
	mux.HandleFunc("GET /gw/v1/requests/{request_id}", deps.lookup)
	if err := registerTasks(mux, deps); err != nil {
		return nil, err
	}
	commonHandler, err := common.NewHandler(deps.Access, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		observe.From(w).Admitted()
		mux.ServeHTTP(w, r)
	}))
	if err != nil {
		return nil, err
	}
	return deps.monitor.Wrap(guardUpload(commonHandler), deps.version), nil
}

func (d Dependencies) chat(w http.ResponseWriter, r *http.Request) {
	in, ok := common.Chat(r.Context())
	if !ok {
		reject(w, domain.InvalidRequest)
		return
	}
	q := observe.From(w)
	var sink *stream.Sink
	var finished func()
	defer func() {
		if sink != nil {
			sink.Close()
		}
		if finished != nil {
			finished()
		}
	}()
	err := d.run(r.Context(), in, q, func(ctx context.Context, abort context.CancelFunc) (ports.Sink, error) {
		var err error
		sink, err = d.NewSink(ctx, w, stream.Config{RequestID: in.Request.ID, Model: in.Model, Stream: in.Required.Stream,
			Clock: d.Clock, Cancel: abort, Budget: d.Budget})
		if err != nil {
			return nil, domain.Unavailable
		}
		if in.Required.Stream {
			finished = q.Stream()
		}
		return sink, nil
	})
	if err != nil && sink != nil && sink.Committed() {
		q.Failed(err)
		return
	}
	if err != nil {
		// A slow duplicate lookup can outlive the grant that authorized it.
		if errors.Is(err, domain.RequestExists) && !common.Authorized(r.Context()) {
			err = domain.Unauthorized
		}
		reject(w, err)
	}
}

func (d Dependencies) lookup(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	s, err := common.LookupRequest(r.Context(), d.Ledger)
	observe.From(w).Lookup(start)
	if err != nil {
		reject(w, err)
		return
	}
	attempts := make([]map[string]any, 0, len(s.Attempts))
	for _, v := range s.Attempts {
		item := map[string]any{"attempt_id": v.ID, "status": v.Status, "billing_status": v.Billing.Status, "reserved_nanos": v.ReservedNanos}
		if v.Billing.Status == domain.Settled && v.Billing.ChargedNanos != nil {
			item["charged_nanos"] = *v.Billing.ChargedNanos
		}
		if u := v.Usage; u != nil {
			item["usage"] = map[string]int64{"prompt_tokens": u.PromptTokens, "completion_tokens": u.CompletionTokens, "total_tokens": u.TotalTokens}
		}
		attempts = append(attempts, item)
	}
	body := map[string]any{"request_id": s.ID, "api_operation": s.Operation, "status": s.Status, "attempts": attempts}
	if s.Ref.Task != "" {
		body["task_id"] = s.Ref.Task
	}
	if s.Ref.Step != "" {
		body["step_id"] = s.Ref.Step
	}
	write(w, http.StatusOK, body)
}

var statuses = map[domain.Reason]int{
	domain.InvalidRequest: 400, domain.Unauthorized: 401, domain.Forbidden: 403, domain.NotFound: 404,
	domain.RequestExists: 409, domain.IdempotencyConflict: 409, domain.StepConflict: 409, domain.TaskClosed: 409,
	domain.PayloadTooLarge: 413, domain.UnsupportedCapability: 422, domain.BudgetExceeded: 429, domain.TaskLimit: 429, domain.RateLimited: 429,
	domain.UpstreamFailure: 502, domain.UpstreamInterrupted: 502, domain.Unavailable: 503, domain.DeadlineExceeded: 504,
}

func reject(w http.ResponseWriter, err error) {
	var reason domain.Reason
	if errors.Is(err, context.DeadlineExceeded) {
		reason = domain.DeadlineExceeded
	} else if !errors.As(err, &reason) || statuses[reason] == 0 {
		reason = domain.Unavailable
	}
	status := statuses[reason]
	kind := "gateway_error"
	if status == 409 {
		kind = "conflict"
	}
	if status == 502 {
		kind = "upstream_error"
	}
	if status == 401 {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}
	id := w.Header().Get("X-Request-Id")
	var conflict *domain.Conflict
	if errors.As(err, &conflict) && conflict.Reason == domain.RequestExists {
		id = string(conflict.RequestID)
	}
	observe.From(w).Failed(reason)
	write(w, status, map[string]any{"error": map[string]any{"type": kind, "code": reason, "message": http.StatusText(status), "request_id": id}})
}

func write(w http.ResponseWriter, status int, body any) {
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(5 * time.Second))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
