package observe

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
)

// This is the entire export allowlist. Provider identifiers are untrusted,
// even if valid: correlate by digest. Task and step appear only in traces.
type event struct {
	Name       string    `json:"name"`
	Trace      string    `json:"trace_id"`
	Request    string    `json:"request_id"`
	Attempt    string    `json:"attempt_id,omitempty"`
	Provider   string    `json:"provider_id_hash,omitempty"`
	Task       string    `json:"task_id_hash,omitempty"`
	Step       string    `json:"step_id_hash,omitempty"`
	Protocol   string    `json:"protocol"`
	Route      string    `json:"route"`
	Version    string    `json:"config_version"`
	Deployment string    `json:"deployment,omitempty"`
	Status     int       `json:"http_status,omitempty"`
	Result     string    `json:"result"`
	Reason     string    `json:"reason"`
	Start      time.Time `json:"start"`
	Duration   int64     `json:"duration_ns"`
}

func (m *Monitor) record(e event) {
	e.Duration = time.Since(e.Start).Nanoseconds()
	if m.traces != nil {
		select {
		case m.traces <- e:
		default:
			m.add("gw_telemetry_dropped_total", 1)
		}
	}
	slog.Info(e.Name, "trace_id", e.Trace, "request_id", e.Request, "attempt_id", e.Attempt,
		"protocol", e.Protocol, "route", e.Route, "config_version", e.Version, "deployment", e.Deployment,
		"status", e.Status, "result", e.Result, "reason", e.Reason, "duration_ns", e.Duration)
}

func reason(err error) string {
	if err == nil {
		return "none"
	}
	if errors.Is(err, context.Canceled) {
		return "cancelled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return string(domain.DeadlineExceeded)
	}
	var r domain.Reason
	if errors.As(err, &r) {
		switch r {
		case domain.InvalidRequest, domain.PayloadTooLarge, domain.UnsupportedCapability, domain.Unauthorized,
			domain.Forbidden, domain.NotFound, domain.RequestExists, domain.TaskExists, domain.IdempotencyConflict,
			domain.StepConflict, domain.TaskClosed, domain.BudgetExceeded, domain.TaskLimit, domain.RateLimited,
			domain.UpstreamFailure, domain.UpstreamInterrupted, domain.Unavailable, domain.DeadlineExceeded:
			return string(r)
		}
	}
	return "unavailable"
}

func route(path string) string {
	switch {
	case path == "/v1/chat/completions":
		return "chat"
	case strings.HasPrefix(path, "/gw/v1/requests/"):
		return "lookup"
	case path == "/gw/v1/tasks":
		return "create"
	case strings.HasPrefix(path, "/gw/v1/tasks/"):
		if strings.HasSuffix(path, "/cancel") {
			return "cancel"
		}
		return "task"
	}
	return "other"
}

func protocol(major int) string {
	switch major {
	case 1:
		return "h1"
	case 2:
		return "h2"
	case 3:
		return "h3"
	}
	return "other"
}

func digest(id string) string {
	if id == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:16])
}

// Request belongs to the single response writer. It never reads the body,
// copies the incoming request (which could hide trailers), or buffers output.
type Request struct {
	http.ResponseWriter
	m                *Monitor
	e                event
	attempt          event
	opened, finished bool
	cancelled        atomic.Pointer[time.Time]
	stopCancel       func()
}

func (m *Monitor) Wrap(next http.Handler, version func() string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var trace [16]byte
		rand.Read(trace[:])
		q := &Request{ResponseWriter: w, m: m, e: event{Name: "gateway.request", Trace: hex.EncodeToString(trace[:]),
			Route: route(r.URL.Path), Protocol: protocol(r.ProtoMajor), Version: version(), Start: time.Now()}}
		defer func() {
			if recover() != nil {
				q.e.Reason = "aborted"
				q.end()
				panic(http.ErrAbortHandler)
			}
			q.end()
		}()
		next.ServeHTTP(q, r)
	})
}

// Common wraps the writer after authentication; find our own outer writer
// without attaching request values to the detached settlement context.
func From(w http.ResponseWriter) *Request {
	for {
		switch x := w.(type) {
		case *Request:
			return x
		case interface{ Unwrap() http.ResponseWriter }:
			w = x.Unwrap()
		default:
			return nil
		}
	}
}

func (q *Request) Unwrap() http.ResponseWriter { return q.ResponseWriter }

func (q *Request) WriteHeader(code int) {
	if code >= 200 && q.e.Status == 0 {
		q.e.Status = code
		q.m.elapsed("gw_first_write_seconds", q.protocol(), q.e.Start)
	}
	q.ResponseWriter.WriteHeader(code)
}

func (q *Request) Write(p []byte) (int, error) {
	if q.e.Status == 0 {
		q.e.Status = 200
	}
	n, err := q.ResponseWriter.Write(p)
	if err != nil || n != len(p) {
		q.e.Reason = "write_failed"
	}
	return n, err
}

func (q *Request) FlushError() error {
	start := time.Now()
	err := http.NewResponseController(q.ResponseWriter).Flush()
	q.m.elapsed("gw_flush_seconds", q.protocol(), start)
	if err != nil {
		q.e.Reason = "write_failed"
	}
	return err
}

func (q *Request) protocol() string { return `protocol="` + q.e.Protocol + `"` }

func (q *Request) Admitted() {
	q.m.elapsed("gw_queue_seconds", q.protocol()+`,stage="admission_and_parse"`, q.e.Start)
}

func (q *Request) Stream() func() {
	key := `gw_active_streams{` + q.protocol() + `}`
	q.m.add(key, 1)
	return func() { q.m.add(key, -1) }
}

func (q *Request) Version() string { return q.e.Version }

func (q *Request) Failed(err error) {
	if err != nil && q.e.Reason == "" {
		q.e.Reason = reason(err)
	}
}

func (q *Request) Task(ref domain.TaskRef) {
	q.e.Task = digest(identity.UUID(string(ref.Task)))
	q.e.Step = digest(identity.UUID(string(ref.Step)))
}

func (q *Request) Cancel() {
	now := time.Now()
	q.cancelled.CompareAndSwap(nil, &now)
}

func (q *Request) end() {
	e := q.e
	e.Request = identity.UUID(q.Header().Get("X-Request-Id"))
	if e.Reason == "" {
		switch e.Status {
		case 200, 201, 202:
			e.Reason = "none"
		case 400:
			e.Reason = "invalid_request"
		case 401:
			e.Reason = "unauthorized"
		case 403:
			e.Reason = "forbidden"
		case 404:
			e.Reason = "not_found"
		case 413:
			e.Reason = "payload_too_large"
		case 429:
			e.Reason = "rate_limited"
		case 504:
			e.Reason = "deadline_exceeded"
		case 0:
			e.Reason = "cancelled"
		default:
			e.Reason = "unavailable"
		}
	}
	switch {
	case e.Reason == "none":
		e.Result = "success"
	case e.Status >= 400 && e.Status < 500:
		e.Result = "rejected"
	default:
		e.Result = "failed"
	}
	q.m.elapsed("gw_request_seconds", q.protocol()+`,route="`+e.Route+`"`, e.Start)
	q.m.add(`gw_requests_total{`+q.protocol()+`,route="`+e.Route+`",result="`+e.Result+`",reason="`+e.Reason+`"}`, 1)
	q.m.record(e)
}
