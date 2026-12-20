package common

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

// Leave per-write deadlines and FlushError accessible to the stream owner.
type response struct{ http.ResponseWriter }

func (w response) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func readBody(parent context.Context, w http.ResponseWriter, r *http.Request, timeout time.Duration) ([]byte, domain.Reason) {
	if r.Body == nil {
		return nil, domain.InvalidRequest
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	deadline, _ := ctx.Deadline()
	rc := http.NewResponseController(w)
	err := rc.SetReadDeadline(deadline)
	if err != nil && !errors.Is(err, http.ErrNotSupported) {
		return nil, domain.Unavailable
	}
	// A blocked Read may outlive the request context. Prefer a per-stream
	// deadline. For handlers without controller support use Body.Close.
	deadlines := err == nil
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(done)
		if deadlines {
			_ = rc.SetReadDeadline(time.Now())
		} else {
			_ = r.Body.Close()
		}
	})
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if !stop() {
		<-done
	}
	var tooLarge *http.MaxBytesError
	var timeoutErr net.Error
	switch {
	case errors.As(err, &tooLarge):
		return nil, domain.PayloadTooLarge
	case ctx.Err() != nil || (errors.As(err, &timeoutErr) && timeoutErr.Timeout()):
		return nil, domain.DeadlineExceeded
	case err != nil || (r.ContentLength >= 0 && int64(len(data)) != r.ContentLength) || len(r.Trailer) != 0:
		return nil, domain.InvalidRequest
	}
	if deadlines {
		// The upload deadline must not outlive the upload on a long stream.
		_ = rc.SetReadDeadline(time.Time{})
	}
	return data, ""
}

var failureStatus = map[domain.Reason]int{
	domain.InvalidRequest: 400, domain.Unauthorized: 401, domain.Forbidden: 403, domain.NotFound: 404,
	domain.PayloadTooLarge: 413, domain.RateLimited: 429, domain.Unavailable: 503, domain.DeadlineExceeded: 504,
}

func reject(w http.ResponseWriter, r *http.Request, reason domain.Reason) {
	// net/http may otherwise drain a small unfinished HTTP/1 upload before
	// flushing the error. Never close an entire multiplexed connection.
	if r.ProtoMajor == 1 && r.ContentLength != 0 {
		w.Header().Set("Connection", "close")
		_ = http.NewResponseController(w).SetReadDeadline(time.Now())
	}
	status := failureStatus[reason]
	if status == 429 {
		w.Header().Set("Retry-After", "1")
	}
	if status == 401 {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{
		"type": "gateway_error", "code": string(reason), "message": http.StatusText(status), "request_id": w.Header().Get("X-Request-Id"),
	}})
}
