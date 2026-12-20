// Package httpclient sends one non-replayable POST to a fixed provider endpoint.
package httpclient

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

const MaxRequestBytes = 1 << 20

type Client struct {
	endpoint string
	key      string
	tr       *http.Transport
}

// New accepts a full server-configured endpoint. Cleartext is only for
// literal loopback fixtures. No environment proxy, cookies or redirect loop.
func New(endpoint, key string) (*Client, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" ||
		u.ForceQuery || u.Fragment != "" || u.Opaque != "" || key == "" {
		return nil, domain.InvalidRequest
	}
	addr, _ := netip.ParseAddr(u.Hostname())
	if u.Scheme != "https" && !(u.Scheme == "http" && addr.IsLoopback() && addr.Zone() == "") {
		return nil, domain.InvalidRequest
	}
	for _, r := range key {
		if r < 0x21 || r > 0x7e {
			return nil, domain.InvalidRequest
		}
	}
	// Keep H1 pooling, but exclude H2 transport-level retries on GOAWAY
	// and refused streams. The gateway's ingress protocol is independent.
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	return &Client{endpoint: endpoint, key: key, tr: &http.Transport{
		Protocols:              protocols,
		DialContext:            (&net.Dialer{Timeout: 3 * time.Second}).DialContext,
		TLSHandshakeTimeout:    3 * time.Second,
		ResponseHeaderTimeout:  25 * time.Second,
		MaxResponseHeaderBytes: 32 << 10,
		DisableCompression:     true,
		MaxIdleConnsPerHost:    16,
		IdleConnTimeout:        30 * time.Second,
	}}, nil
}

func (c *Client) CloseIdleConnections() { c.tr.CloseIdleConnections() }

var safeID = regexp.MustCompile(`^[a-zA-Z0-9_.:-]{1,256}$`)

// RequestID keeps only unambiguous provider correlation identifiers.
func RequestID(h http.Header) string {
	if ids := h.Values("X-Request-Id"); len(ids) == 1 && safeID.MatchString(ids[0]) {
		return ids[0]
	}
	return ""
}

// StatusError retains only safe response metadata. RetryAfterSeconds is a
// cooldown hint, never evidence of zero cost or permission to replay.
type StatusError struct {
	Status, RetryAfterSeconds int
	Failure                   *domain.Failure
}

func (e *StatusError) Error() string { return e.Failure.Error() }
func (e *StatusError) Unwrap() error { return e.Failure }

func (c *Client) request(ctx context.Context, body []byte, stream bool) (*http.Request, error) {
	if _, ok := ctx.Deadline(); !ok || len(body) == 0 {
		return nil, domain.InvalidRequest
	}
	if len(body) > MaxRequestBytes {
		return nil, domain.PayloadTooLarge
	}
	// Wrapping the reader prevents NewRequest from synthesizing GetBody.
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, io.NopCloser(bytes.NewReader(body)))
	if err != nil {
		return nil, domain.InvalidRequest
	}
	req.ContentLength = int64(len(body))
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if stream {
		req.Header.Set("Accept", "text/event-stream")
	}
	return req, nil
}

// Post transfers a successful response body to the caller. RoundTrip performs
// no redirect handling. A positive length, nil GetBody and no idempotency
// headers also prevent replay on a stale pooled HTTP/1.1 connection.
func (c *Client) Post(ctx context.Context, body []byte, stream bool) (*http.Response, error) {
	var acquired atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { acquired.Store(true) },
	})
	r, err := c.request(ctx, body, stream)
	if err != nil {
		return nil, Unsent(err, nil)
	}
	if err := ctx.Err(); err != nil {
		return nil, Unsent(domain.UpstreamFailure, err)
	}
	resp, err := c.tr.RoundTrip(r)
	if err != nil {
		reason := domain.UpstreamFailure
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			reason = domain.DeadlineExceeded
		}
		// GotConn runs before the first possible write. Absence of a
		// successful WroteRequest callback would not prove non-execution.
		if !acquired.Load() {
			return nil, Unsent(reason, ctx.Err())
		}
		return nil, Failed(&domain.Failure{Reason: reason,
			Evidence: domain.Evidence{Execution: domain.PossiblySent}}, ctx.Err())
	}
	if resp.StatusCode == http.StatusOK {
		return resp, nil
	}
	resp.Body.Close()
	f := &domain.Failure{Reason: domain.UpstreamFailure, ProviderRequestID: RequestID(resp.Header),
		Evidence: domain.Evidence{Execution: domain.PossiblySent}}
	switch resp.StatusCode {
	case http.StatusTooManyRequests:
		f.Reason = domain.RateLimited
	case http.StatusServiceUnavailable:
		f.Reason = domain.Unavailable
	case http.StatusGatewayTimeout:
		f.Reason = domain.DeadlineExceeded
	}
	delay, parseErr := strconv.ParseUint(resp.Header.Get("Retry-After"), 10, 31)
	if parseErr != nil {
		delay = 0
	}
	return nil, &StatusError{Status: resp.StatusCode, RetryAfterSeconds: int(delay), Failure: f}
}

// Unsent is only for local failures before the transport could write.
func Unsent(err error, ctxErr error) error {
	reason, ok := err.(domain.Reason)
	if !ok {
		reason = domain.UpstreamFailure
	}
	return Failed(&domain.Failure{Reason: reason,
		Evidence: domain.Evidence{Execution: domain.NotExecuted, Cost: domain.NoCharge}}, ctxErr)
}

// Failed preserves both billing evidence and a standard context error.
func Failed(f *domain.Failure, ctxErr error) error {
	if ctxErr == nil {
		return f
	}
	if ctxErr == context.DeadlineExceeded {
		f.Reason = domain.DeadlineExceeded
	}
	return errors.Join(f, ctxErr)
}
