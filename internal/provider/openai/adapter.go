// Package openai implements the text-only Chat Completions adapter.
package openai

import (
	"context"
	"encoding/json"
	"io"
	"mime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/httpclient"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/sseparse"
)

// Config binds one server-selected alias and deployment to its complete
// chat endpoint and credential. Never derive these fields from HTTP headers.
type Config struct {
	Endpoint, APIKey                   string
	Provider, Deployment, Alias, Model string
	// JSONTimeout bounds Open through a complete non-stream response.
	// Zero selects 25 seconds. Never extends the caller or lease deadline.
	JSONTimeout time.Duration
}

type Adapter struct {
	client                             *httpclient.Client
	provider, deployment, alias, model string
	jsonTimeout                        time.Duration
}

var _ ports.Adapter = (*Adapter)(nil)

func New(cfg Config) (*Adapter, error) {
	if cfg.Provider == "" || cfg.Deployment == "" || cfg.Alias == "" || cfg.Model == "" ||
		len(cfg.Model) > 256 || !utf8.ValidString(cfg.Model) || cfg.JSONTimeout < 0 {
		return nil, domain.InvalidRequest
	}
	if cfg.JSONTimeout == 0 {
		cfg.JSONTimeout = 25 * time.Second
	}
	c, err := httpclient.New(cfg.Endpoint, cfg.APIKey)
	if err != nil {
		return nil, err
	}
	return &Adapter{client: c, provider: cfg.Provider, deployment: cfg.Deployment,
		alias: cfg.Alias, model: cfg.Model, jsonTimeout: cfg.JSONTimeout}, nil
}

func (a *Adapter) CloseIdleConnections() { a.client.CloseIdleConnections() }

type message struct {
	Role    domain.Role `json:"role"`
	Content string      `json:"content"`
}

type streamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

type request struct {
	Model     string         `json:"model"`
	Messages  []message      `json:"messages"`
	MaxTokens int64          `json:"max_completion_tokens"`
	Stream    bool           `json:"stream"`
	Options   *streamOptions `json:"stream_options,omitempty"`
}

// validate returns a conservative bound for the JSON size. Encoding a
// source byte costs at most six bytes (a Unicode escape). This also covers
// each role and its punctuation using the minimum per-message envelope.
func (a *Adapter) validate(in domain.Intent, c domain.Candidate) (int, error) {
	if in.Request.Operation != domain.ChatCompletions || len(in.Messages) == 0 || in.MaxCompletionTokens <= 0 {
		return 0, domain.InvalidRequest
	}
	if in.Model != a.alias || c.Model != a.model || c.Provider != a.provider || c.Deployment != a.deployment ||
		c.RejectReason != "" || !in.Required.Text || !c.Features.Text || in.Required.Stream && !c.Features.Stream ||
		in.MaxCompletionTokens > c.MaxOutputTokens || in.MaxCompletionTokens >= c.ContextTokens {
		return 0, domain.UnsupportedCapability
	}
	// Bound the source before allocating the DTO, then bound the actual
	// serialized size including JSON escapes and stream options.
	const envelope = len(`{"role":"user","content":""}`)
	remaining := httpclient.MaxRequestBytes
	for _, m := range in.Messages {
		if m.Role != domain.User && m.Role != domain.System && m.Role != domain.Assistant {
			return 0, domain.UnsupportedCapability
		}
		if len(m.Content) > remaining-envelope {
			return 0, domain.PayloadTooLarge
		}
		remaining -= len(m.Content) + envelope
		if m.Content == "" || !utf8.ValidString(m.Content) {
			return 0, domain.InvalidRequest
		}
	}
	// The fixed Chat envelope including options and max int64 is < 256 bytes.
	return 256 + 6*(len(a.model)+httpclient.MaxRequestBytes-remaining), nil
}

func (a *Adapter) Validate(in domain.Intent, c domain.Candidate) error {
	bound, err := a.validate(in, c)
	if err != nil || bound <= httpclient.MaxRequestBytes {
		return err
	}
	// A loose upper bound must never reject a valid near-limit request.
	_, err = a.marshal(in)
	return err
}

func (a *Adapter) encode(in domain.Intent, c domain.Candidate) ([]byte, error) {
	if _, err := a.validate(in, c); err != nil {
		return nil, err
	}
	return a.marshal(in)
}

func (a *Adapter) marshal(in domain.Intent) ([]byte, error) {
	req := request{Model: a.model, MaxTokens: in.MaxCompletionTokens, Stream: in.Required.Stream}
	if req.Stream {
		req.Options = &streamOptions{IncludeUsage: true}
	}
	req.Messages = make([]message, len(in.Messages))
	for i, m := range in.Messages {
		req.Messages[i] = message{Role: m.Role, Content: m.Content}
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

// Open is called only after the engine's successful BeginSend. A lease
// match protects against accidental mixups, not concurrent senders.
func (a *Adapter) Open(parent context.Context, at domain.Attempt, in domain.Intent) (ports.Stream, error) {
	l := at.Lease
	if l.RequestID == "" || l.AttemptID == "" || !l.Principal.Valid() || l.Principal != in.Request.Principal ||
		l.RequestID != in.Request.ID || l.Deadline.IsZero() || in.Request.Deadline.IsZero() {
		return nil, httpclient.Unsent(domain.InvalidRequest, nil)
	}
	// Claim the buffered-response slot before a billable POST. A saturated
	// client must not incur a charge only to discard the response.
	var transferred bool
	if !in.Required.Stream {
		select {
		case jsonReads <- struct{}{}:
			defer func() {
				if !transferred {
					<-jsonReads
				}
			}()
		default:
			return nil, httpclient.Unsent(domain.Unavailable, parent.Err())
		}
	}
	start := time.Now()
	deadline := domain.EarliestDeadline(l.Deadline, in.Request.Deadline, start.Add(120*time.Second))
	ctx, cancel := context.WithDeadline(parent, deadline)
	body, err := a.encode(in, at.Candidate)
	if err != nil {
		cancel()
		return nil, httpclient.Unsent(err, nil)
	}
	// ResponseHeaderTimeout ends at headers. Give the HTTP exchange its
	// own deadline so a partial JSON body cannot occupy a slot indefinitely.
	wireCtx := ctx
	if !in.Required.Stream {
		var stop context.CancelFunc
		wireCtx, stop = context.WithDeadline(ctx, start.Add(a.jsonTimeout))
		defer stop()
	}
	resp, err := a.client.Post(wireCtx, body, in.Required.Stream)
	if err != nil {
		cancel()
		return nil, err
	}
	s := &stream{ctx: ctx, cancel: cancel, body: resp.Body, model: a.model, id: httpclient.RequestID(resp.Header),
		progressBy: start.Add(25 * time.Second)}
	media, params, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	want := "application/json"
	if in.Required.Stream {
		want = "text/event-stream"
	}
	encoding := resp.Header.Get("Content-Encoding")
	if err != nil || media != want || len(resp.Header.Values("Content-Type")) != 1 ||
		params["charset"] != "" && !strings.EqualFold(params["charset"], "utf-8") ||
		len(resp.Header.Values("Content-Encoding")) > 1 || encoding != "" && !strings.EqualFold(encoding, "identity") {
		return nil, s.fail(domain.UnsupportedCapability, wireCtx.Err())
	}
	if !in.Required.Stream {
		// Start, one text, Finish, optional Usage and End.
		s.pending = make([]domain.Event, 0, 5)
	}
	s.pending = append(s.pending, domain.Event{Kind: domain.Start})
	if in.Required.Stream {
		s.reader = sseparse.New(resp.Body)
	} else {
		if reason := s.readJSON(); reason != "" {
			return nil, s.fail(reason, wireCtx.Err())
		}
	}
	if reason := s.acceptFrame(wireCtx); reason != "" {
		return nil, s.fail(reason, wireCtx.Err())
	}
	if !in.Required.Stream {
		resp.Body.Close()
		s.body = nil
		// A caller may stop before the first Next. Keep the slot until
		// Close or cancellation drops the buffered result.
		transferred = true
		s.stopRelease = context.AfterFunc(ctx, s.releaseJSON)
	}
	return s, nil
}

const maxJSONBytes = 1 << 20

// Bound concurrent non-stream reads and results awaiting consumption.
var jsonReads = make(chan struct{}, 32)

func (s *stream) readJSON() domain.Reason {
	b, err := io.ReadAll(io.LimitReader(s.body, maxJSONBytes+1))
	if err != nil {
		return domain.UpstreamInterrupted
	}
	if len(b) > maxJSONBytes {
		return domain.PayloadTooLarge
	}
	if reason := s.decode(b, false); reason != "" {
		return reason
	}
	s.pending = append(s.pending, domain.Event{Kind: domain.End})
	return ""
}
