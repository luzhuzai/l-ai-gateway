package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"slices"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
)

// Audit contains no payload, credential or idempotency key. ResponseID
// identifies this HTTP exchange. RequestID identifies the logical POST.
type Audit struct {
	OperationID  string         `json:"operation_id,omitempty"`
	Operation    string         `json:"operation"`
	TaskID       string         `json:"task_id,omitempty"`
	StepID       string         `json:"step_id,omitempty"`
	RequestID    string         `json:"request_id,omitempty"`
	ResponseID   string         `json:"response_id,omitempty"`
	Protocol     string         `json:"protocol,omitempty"`
	HTTPStatus   int            `json:"http_status,omitempty"`
	ErrorCode    string         `json:"error_code,omitempty"`
	Fallback     bool           `json:"fallback"`
	Recovery     bool           `json:"recovery"`
	Committed    bool           `json:"committed"`
	Partial      bool           `json:"partial"`
	StartedAt    time.Time      `json:"started_at"`
	HeadersAfter *time.Duration `json:"headers_ns,omitempty"`
	TTFT         *time.Duration `json:"ttft_ns,omitempty"`
	Elapsed      time.Duration  `json:"elapsed_ns"`
}

type Task struct {
	TaskInput
	TaskID          string `json:"task_id"`
	Status          string `json:"status"`
	StepsUsed       int32  `json:"steps_used"`
	AttemptsUsed    int32  `json:"attempts_used"`
	CurrentParallel int32  `json:"current_parallel"`
}

type Usage struct {
	PromptTokens     int64 `json:"prompt_tokens"`
	CompletionTokens int64 `json:"completion_tokens"`
	TotalTokens      int64 `json:"total_tokens"`
}

// UnmarshalJSON distinguishes missing counts from confirmed zero usage.
func (u *Usage) UnmarshalJSON(data []byte) error {
	var v struct {
		Prompt     *int64 `json:"prompt_tokens"`
		Completion *int64 `json:"completion_tokens"`
		Total      *int64 `json:"total_tokens"`
	}
	if json.Unmarshal(data, &v) != nil || v.Prompt == nil || v.Completion == nil || v.Total == nil ||
		*v.Prompt < 0 || *v.Completion < 0 || *v.Total < *v.Prompt || *v.Total-*v.Prompt != *v.Completion {
		return ErrResponse
	}
	*u = Usage{*v.Prompt, *v.Completion, *v.Total}
	return nil
}

type Attempt struct {
	AttemptID     string `json:"attempt_id"`
	Status        string `json:"status"`
	BillingStatus string `json:"billing_status"`
	ReservedNanos int64  `json:"reserved_nanos"`
	ChargedNanos  *int64 `json:"charged_nanos,omitempty"`
	Usage         *Usage `json:"usage,omitempty"`
}

type RequestState struct {
	RequestID string    `json:"request_id"`
	Operation string    `json:"api_operation"`
	TaskID    string    `json:"task_id,omitempty"`
	StepID    string    `json:"step_id,omitempty"`
	Status    string    `json:"status"`
	Attempts  []Attempt `json:"attempts"`
}

type Result struct {
	Audit
	Text         string `json:"-"`
	FinishReason string `json:"finish_reason,omitempty"`
	Usage        *Usage `json:"usage,omitempty"`
	Task         *Task  `json:"task,omitempty"`
	request      RequestState
}

func (r Result) GoString() string { return r.String() }
func (r Result) String() string {
	b, _ := json.Marshal(r.Audit)
	return string(b)
}

// CanContinue guards the application workflow. Even a complete "length"
// or "content_filter" result cannot authorize the next action.
func (r Result) CanContinue() bool { return r.Committed && !r.Partial && r.FinishReason == "stop" }

// APIError never echoes free-form server messages.
type APIError struct {
	Status int
	Code   string
}

func (e *APIError) Error() string { return "gateway: " + e.Code }

// Keep the audit vocabulary closed even on untrusted response bodies.
func errorCode(err error) string {
	var api *APIError
	switch {
	case err == nil:
		return ""
	case errors.As(err, &api):
		return api.Code
	case errors.Is(err, ErrClosed):
		return "client_closed"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, ErrUnknownID):
		return "unknown_id"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline_exceeded"
	case errors.Is(err, ErrParallel):
		return "local_task_limit"
	case errors.Is(err, ErrIncomplete):
		return "incomplete"
	default:
		return "invalid_response"
	}
}

func (c *Client) GetTask(ctx context.Context, id string) (Task, error) {
	id = identity.UUID(id)
	if id == "" {
		return Task{}, ErrInvalid
	}
	res := Result{Audit: Audit{Operation: "tasks.get", TaskID: id}}
	if err := c.execute(ctx, submission{path: tasksPath + "/" + id}, &res); err != nil {
		return Task{}, err
	}
	return *res.Task, nil
}

func (c *Client) GetRequest(ctx context.Context, id string) (RequestState, error) {
	id = identity.UUID(id)
	if id == "" {
		return RequestState{}, ErrInvalid
	}
	res := Result{Audit: Audit{Operation: "requests.get", RequestID: id}}
	if err := c.execute(ctx, submission{path: "/gw/v1/requests/" + id}, &res); err != nil {
		return RequestState{}, err
	}
	return res.request, nil
}

func (c *Client) execute(parent context.Context, s submission, res *Result) error {
	res.StartedAt = time.Now()
	defer func() { res.Elapsed = time.Since(res.StartedAt) }()
	task := ""
	if s.step != "" {
		task = s.task
	}
	if err := c.begin(task); err != nil {
		return err
	}
	defer c.end(task)
	ctx, cancel := context.WithTimeout(parent, c.timeout)
	defer cancel()
	stop := context.AfterFunc(c.closed, cancel)
	defer stop()
	if err := ctx.Err(); err != nil {
		return err
	}

	resp, err := c.send(ctx, s, &res.Audit)
	if err != nil {
		if c.closed.Err() != nil {
			return ErrClosed
		}
		// A deadline while waiting for headers can hide a fully executed
		// operation. Cancellation of an initial submission is terminal.
		cause := ErrTransport
		if ctx.Err() != nil {
			cause = ctx.Err()
		}
		if s.key != "" && cause != context.Canceled {
			return errors.Join(cause, ErrUnknownID)
		}
		return cause
	}
	defer resp.Body.Close()
	d := time.Since(res.StartedAt)
	res.HeadersAfter = &d
	res.HTTPStatus = resp.StatusCode
	if ids := resp.Header.Values("X-Request-Id"); len(ids) == 1 {
		res.ResponseID = identity.UUID(ids[0])
	}
	// A failed recovery can be rejected before the gateway looks up the
	// original key. Its correlation ID belongs only to this HTTP exchange.
	if s.key != "" && resp.StatusCode != http.StatusConflict && (!res.Recovery || resp.StatusCode/100 == 2) {
		res.RequestID = res.ResponseID
	}
	err = res.decode(ctx, resp, s)
	if err != nil {
		if c.closed.Err() != nil {
			return errors.Join(err, ErrClosed)
		}
		if ctx.Err() != nil {
			return errors.Join(err, ctx.Err())
		}
	}
	return err
}

// A task ID supplied by the caller on a Chat is not a recovered pointer.
// A complete task_exists reply, however, can point directly to the task.
func (res *Result) recoveryInconclusive(err error) bool {
	if res.RequestID != "" || res.Committed || (res.Operation == "tasks.create" && res.TaskID != "") {
		return false
	}
	var api *APIError
	if !errors.As(err, &api) {
		return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)
	}
	switch api.Status {
	case http.StatusConflict:
		// A truncated reply or a duplicate missing its pointer does not
		// establish a definitive step, key or task conflict.
		return api.Code == "unexpected_response" || api.Code == "request_exists" || api.Code == "task_exists"
	case http.StatusTooManyRequests:
		return api.Code == "rate_limited"
	default:
		return api.Status == http.StatusRequestTimeout || api.Status/100 == 5
	}
}

const maxResponse = 4 << 20

func readJSON(r io.Reader, dst any) error {
	b, err := io.ReadAll(io.LimitReader(r, maxResponse+1))
	if err != nil || len(b) > maxResponse || json.Unmarshal(b, dst) != nil {
		return ErrResponse
	}
	return nil
}

func (res *Result) decode(ctx context.Context, resp *http.Response, s submission) error {
	status := res.HTTPStatus
	if status < 200 || status >= 300 {
		return res.failure(resp.Body)
	}
	typ, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if res.Operation == "chat.completions" && status == 200 {
		res.Committed = true
		res.Partial = true
		if res.RequestID == "" || (s.stream && typ != "text/event-stream") || (!s.stream && typ != "application/json") {
			return ErrIncomplete
		}
		if err := res.completion(ctx, resp.Body, s); err != nil {
			return err
		}
		res.Partial = false
		return nil
	}
	if typ != "application/json" || res.ResponseID == "" {
		return ErrResponse
	}
	switch res.Operation {
	case "requests.get":
		q := &res.request
		if status != 200 || readJSON(resp.Body, q) != nil || q.RequestID != res.RequestID || q.Attempts == nil ||
			!slices.Contains([]string{"ACCEPTED", "RUNNING", "SUCCEEDED", "FAILED", "CANCELLED", "UNKNOWN"}, q.Status) ||
			!slices.Contains([]string{"chat.completions", "tasks.create", "tasks.cancel"}, q.Operation) ||
			(q.TaskID != "" && identity.UUID(q.TaskID) == "") || (q.StepID != "" && identity.UUID(q.StepID) == "") {
			return ErrResponse
		}
		for _, a := range q.Attempts {
			if identity.UUID(a.AttemptID) == "" || a.ReservedNanos < 0 ||
				!domain.AttemptStatus(a.Status).ValidPair(domain.BillingStatus(a.BillingStatus)) ||
				(a.ChargedNanos != nil && (a.BillingStatus != "SETTLED" || *a.ChargedNanos < 0)) {
				return ErrResponse
			}
		}
		return nil
	case "tasks.create":
		if status != 201 {
			return ErrResponse
		}
	case "tasks.get":
		if status != 200 {
			return ErrResponse
		}
	case "tasks.cancel":
		if status != 200 && status != 202 {
			return ErrResponse
		}
	default:
		return ErrResponse
	}
	var t Task
	if readJSON(resp.Body, &t) != nil || identity.UUID(t.TaskID) == "" || (res.TaskID != "" && t.TaskID != res.TaskID) ||
		!slices.Contains([]string{"ACTIVE", "CANCELLING", "CANCELLED", "EXPIRED", "COMPLETED"}, t.Status) ||
		t.StepsUsed < 0 || t.StepsUsed > t.MaxSteps || t.AttemptsUsed < 0 || t.AttemptsUsed > t.MaxAttempts ||
		t.CurrentParallel < 0 || t.CurrentParallel > t.MaxParallel {
		return ErrResponse
	}
	res.Task = &t
	res.TaskID = t.TaskID
	return nil
}

func (res *Result) failure(r io.Reader) error {
	var out struct {
		Error struct {
			Code      string `json:"code"`
			RequestID string `json:"request_id"`
			TaskID    string `json:"task_id"`
		} `json:"error"`
	}
	if readJSON(r, &out) != nil {
		return &APIError{Status: res.HTTPStatus, Code: "unexpected_response"}
	}
	e := out.Error
	switch e.Code {
	case "invalid_request", "unauthorized", "forbidden", "not_found", "payload_too_large", "unsupported_capability",
		"task_limit", "budget_exceeded", "rate_limited", "unavailable", "deadline_exceeded", "upstream_failure", "upstream_interrupted",
		"request_exists", "task_exists", "idempotency_conflict", "step_conflict", "task_closed":
	default:
		e.Code = "unexpected_response"
	}
	if res.HTTPStatus == 409 {
		switch {
		case e.Code == "request_exists" && res.Operation == "chat.completions":
			res.RequestID = identity.UUID(e.RequestID)
		case e.Code == "task_exists" && res.Operation == "tasks.create":
			res.RequestID = identity.UUID(e.RequestID)
			res.TaskID = identity.UUID(e.TaskID)
		}
	}
	return &APIError{Status: res.HTTPStatus, Code: e.Code}
}
