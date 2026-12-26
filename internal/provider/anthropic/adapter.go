// Package anthropic implements the text-only Messages protocol.
package anthropic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/httpclient"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/sseparse"
)

type Config struct {
	Endpoint, APIKey, Provider, Deployment, Alias, Model string
}

type Adapter struct {
	cfg Config
	tr  *http.Transport
}

var _ ports.Adapter = (*Adapter)(nil)

func New(c Config) (*Adapter, error) {
	u, err := url.Parse(c.Endpoint)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
		u.Path != "/v1/messages" || u.RawPath != "" || c.APIKey == "" || c.Model == "" || len(c.Model) > 256 ||
		!utf8.ValidString(c.Model) || c.Provider == "" || c.Deployment == "" || c.Alias == "" {
		return nil, domain.InvalidRequest
	}
	ip, _ := netip.ParseAddr(u.Hostname())
	if u.Scheme != "https" && !(u.Scheme == "http" && ip.IsLoopback() && ip.Zone() == "") {
		return nil, domain.InvalidRequest
	}
	for _, ch := range c.APIKey {
		if ch < 0x21 || ch > 0x7e {
			return nil, domain.InvalidRequest
		}
	}
	// One HTTP/1.1 RoundTrip, no proxy, redirect, SDK retries or H2 replay.
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	return &Adapter{cfg: c, tr: &http.Transport{Protocols: protocols,
		DialContext: (&net.Dialer{Timeout: 3 * time.Second}).DialContext, TLSHandshakeTimeout: 3 * time.Second,
		ResponseHeaderTimeout: 25 * time.Second, MaxResponseHeaderBytes: 32 << 10, DisableCompression: true,
		MaxIdleConnsPerHost: 16, IdleConnTimeout: 30 * time.Second}}, nil
}

func (a *Adapter) CloseIdleConnections() { a.tr.CloseIdleConnections() }

type message struct {
	Role    domain.Role `json:"role"`
	Content string      `json:"content"`
}

type request struct {
	Model     string    `json:"model"`
	System    string    `json:"system,omitempty"`
	Messages  []message `json:"messages"`
	MaxTokens int64     `json:"max_tokens"`
	Stream    bool      `json:"stream"`
}

func (a *Adapter) encode(in domain.Intent, c domain.Candidate) ([]byte, error) {
	if in.Request.Operation != domain.ChatCompletions || len(in.Messages) == 0 || in.MaxCompletionTokens <= 0 {
		return nil, domain.InvalidRequest
	}
	if c.Provider != a.cfg.Provider || c.Deployment != a.cfg.Deployment || c.Model != a.cfg.Model || c.RejectReason != "" ||
		in.Model != a.cfg.Alias || !in.Required.Text || !c.Features.Text || in.Required.Stream && !c.Features.Stream ||
		in.MaxCompletionTokens > c.MaxOutputTokens || in.MaxCompletionTokens >= c.ContextTokens {
		return nil, domain.UnsupportedCapability
	}
	req := request{Model: c.Model, MaxTokens: in.MaxCompletionTokens, Stream: in.Required.Stream}
	remaining := httpclient.MaxRequestBytes
	// Consecutive roles are merged by Messages. An assistant tail would
	// prefill a generation. Neither transformation preserves chat history.
	want := domain.User
	for i, m := range in.Messages {
		if len(m.Content) > remaining {
			return nil, domain.PayloadTooLarge
		}
		if m.Content == "" || !utf8.ValidString(m.Content) {
			return nil, domain.InvalidRequest
		}
		remaining -= len(m.Content)
		if i == 0 && m.Role == domain.System {
			req.System = m.Content
			continue
		}
		if m.Role != want {
			return nil, domain.UnsupportedCapability
		}
		remaining -= len(`{"role":"user","content":""}`)
		if remaining < 0 {
			return nil, domain.PayloadTooLarge
		}
		req.Messages = append(req.Messages, message{Role: m.Role, Content: m.Content})
		want = domain.Assistant
		if m.Role == domain.Assistant {
			want = domain.User
		}
	}
	if want != domain.Assistant {
		return nil, domain.UnsupportedCapability
	}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, domain.InvalidRequest
	}
	if len(body) > httpclient.MaxRequestBytes {
		return nil, domain.PayloadTooLarge
	}
	return body, nil
}

func (a *Adapter) Validate(in domain.Intent, c domain.Candidate) error {
	_, err := a.encode(in, c)
	return err
}

func (a *Adapter) post(ctx context.Context, body []byte, media string) (*http.Response, string, error) {
	var got atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { got.Store(true) }})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.cfg.Endpoint, io.NopCloser(bytes.NewReader(body)))
	if err != nil {
		return nil, "", httpclient.Unsent(domain.InvalidRequest, nil)
	}
	req.ContentLength = int64(len(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", media)
	req.Header.Set("x-api-key", a.cfg.APIKey)
	req.Header.Set("anthropic-version", "2023-06-01")
	if err := ctx.Err(); err != nil {
		return nil, "", httpclient.Unsent(domain.UpstreamFailure, err)
	}
	resp, err := a.tr.RoundTrip(req)
	if err != nil {
		reason := domain.UpstreamFailure
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			reason = domain.DeadlineExceeded
		}
		if !got.Load() {
			return nil, "", httpclient.Unsent(reason, ctx.Err())
		}
		return nil, "", httpclient.Failed(&domain.Failure{Reason: reason, Evidence: domain.Evidence{Execution: domain.PossiblySent}}, ctx.Err())
	}
	id := httpclient.RequestID(http.Header{"X-Request-Id": resp.Header.Values("Request-Id")})
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		f := &domain.Failure{Reason: domain.UpstreamFailure, ProviderRequestID: id, Evidence: domain.Evidence{Execution: domain.PossiblySent}}
		switch resp.StatusCode {
		case 429:
			f.Reason = domain.RateLimited
		case 503, 529:
			f.Reason = domain.Unavailable
		case 504:
			f.Reason = domain.DeadlineExceeded
		}
		delay, err := strconv.ParseUint(resp.Header.Get("Retry-After"), 10, 31)
		if err != nil {
			delay = 0
		}
		return nil, id, &httpclient.StatusError{Status: resp.StatusCode, RetryAfterSeconds: int(delay), Failure: f}
	}
	kind, p, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	enc := resp.Header.Get("Content-Encoding")
	if err != nil || kind != media || len(resp.Header.Values("Content-Type")) != 1 || p["charset"] != "" && !strings.EqualFold(p["charset"], "utf-8") ||
		len(resp.Header.Values("Content-Encoding")) > 1 || enc != "" && !strings.EqualFold(enc, "identity") {
		resp.Body.Close()
		return nil, id, &domain.Failure{Reason: domain.UnsupportedCapability, ProviderRequestID: id, Evidence: domain.Evidence{Execution: domain.PossiblySent}}
	}
	return resp, id, nil
}

var jsonSlots = make(chan struct{}, 32)

func (a *Adapter) Open(parent context.Context, at domain.Attempt, in domain.Intent) (ports.Stream, error) {
	k := at.Lease
	if k.RequestID == "" || k.AttemptID == "" || !k.Principal.Valid() || k.Principal != in.Request.Principal || k.RequestID != in.Request.ID ||
		k.Deadline.IsZero() || in.Request.Deadline.IsZero() {
		return nil, httpclient.Unsent(domain.InvalidRequest, nil)
	}
	body, err := a.encode(in, at.Candidate)
	if err != nil {
		return nil, httpclient.Unsent(err, nil)
	}
	start := time.Now()
	deadline := domain.EarliestDeadline(k.Deadline, in.Request.Deadline, start.Add(120*time.Second))
	ctx, cancel := context.WithDeadline(parent, deadline)
	s := &stream{ctx: ctx, cancel: cancel, model: a.cfg.Model, progressBy: start.Add(25 * time.Second)}
	media := "text/event-stream"
	wire := ctx
	if !in.Required.Stream {
		media = "application/json"
		select {
		case jsonSlots <- struct{}{}:
			s.buffered = true
		default:
			cancel()
			return nil, httpclient.Unsent(domain.Unavailable, parent.Err())
		}
		var stop context.CancelFunc
		wire, stop = context.WithDeadline(ctx, s.progressBy)
		defer stop()
	}
	resp, id, err := a.post(wire, body, media)
	if err != nil {
		s.Close()
		return nil, err
	}
	s.id = id
	s.body = resp.Body
	if in.Required.Stream {
		s.reader = sseparse.New(resp.Body)
	} else {
		data, err := io.ReadAll(io.LimitReader(resp.Body, httpclient.MaxRequestBytes+1))
		resp.Body.Close()
		s.body = nil
		if err != nil || wire.Err() != nil {
			return nil, s.fail(domain.UpstreamInterrupted, wire.Err())
		}
		if len(data) > httpclient.MaxRequestBytes {
			return nil, s.fail(domain.PayloadTooLarge, nil)
		}
		if reason := s.decodeJSON(data); reason != "" {
			return nil, s.fail(reason, wire.Err())
		}
		s.stopRelease = context.AfterFunc(ctx, s.release)
	}
	return s, nil
}
