// Package sdk is a single-origin, text-only gateway client. A Client is safe
// to share across tasks and goroutines. Always close it when the runtime exits.
package sdk

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	lquic "github.com/luzhuzai/LQUIC"
	quicclient "github.com/luzhuzai/LQUIC/client"
	"github.com/luzhuzai/LQUIC/http3"
)

type Config struct {
	BaseURL                   string
	Token                     string `json:"-"`
	RootCAs                   *x509.CertPool
	PreferH3                  bool
	Timeout, HandshakeTimeout time.Duration
	// Optional local fail-fast limit. The gateway enforces the authoritative
	// task limit across clients and instances.
	MaxParallelPerTask int
}

func (c Config) GoString() string { return c.String() }
func (Config) String() string     { return "sdk.Config" }

type Client struct {
	origin, address, token string
	timeout                time.Duration
	h3                     *http3.Transport
	h2                     *http.Transport
	dial                   chan struct{}
	conn                   *http.ClientConn // serialized creation only, streams run concurrently

	closed    context.Context
	cancel    context.CancelFunc
	closeOnce sync.Once
	mu        sync.Mutex
	calls     sync.WaitGroup
	limit     int
	active    map[string]int
}

func (c *Client) GoString() string { return c.String() }
func (*Client) String() string     { return "sdk.Client" }

func New(cfg Config) (*Client, error) {
	u, err := url.Parse(cfg.BaseURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		(u.EscapedPath() != "" && u.EscapedPath() != "/") || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" ||
		cfg.Token == "" || len(cfg.Token) > 4096 || cfg.Timeout < 0 || cfg.MaxParallelPerTask < 0 {
		return nil, ErrInvalid
	}
	for _, ch := range cfg.Token {
		if ch < 0x21 || ch > 0x7e {
			return nil, ErrInvalid
		}
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = 2 * time.Minute
	}
	if cfg.HandshakeTimeout == 0 {
		cfg.HandshakeTimeout = 3 * time.Second
	}
	if cfg.HandshakeTimeout < time.Millisecond {
		return nil, ErrInvalid
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	u.Path = ""
	c := &Client{origin: u.String(), address: net.JoinHostPort(u.Hostname(), port),
		token: cfg.Token, timeout: cfg.Timeout, dial: make(chan struct{}, 1),
		limit: cfg.MaxParallelPerTask, active: make(map[string]int)}
	c.closed, c.cancel = context.WithCancel(context.Background())
	base := &tls.Config{RootCAs: cfg.RootCAs, MinVersion: tls.VersionTLS13}
	if cfg.PreferH3 {
		// No early streams, session cache, redirects or Alt-Svc discovery.
		c.h3 = http3.NewTransport(base, &lquic.QUICConfig{HandshakeTimeout: cfg.HandshakeTimeout})
		c.h3.QPACK = &http3.QPACKConfig{MaxFieldSectionSize: 32 << 10, NeverIndex: []string{"authorization", "idempotency-key"}}
	}
	base.VerifyConnection = func(s tls.ConnectionState) error {
		if s.NegotiatedProtocol != "h2" {
			return ErrTransport
		}
		return nil
	}
	protocols := new(http.Protocols)
	protocols.SetHTTP2(true)
	c.h2 = &http.Transport{Protocols: protocols, TLSClientConfig: base, TLSHandshakeTimeout: cfg.HandshakeTimeout,
		DisableCompression: true, IdleConnTimeout: 90 * time.Second, MaxResponseHeaderBytes: 32 << 10}
	return c, nil
}

// Close rejects new work, cancels outstanding calls (including dial waiters)
// and releases both transports. Cancel a single stream via its own context.
func (c *Client) Close() error {
	c.closeOnce.Do(func() {
		c.mu.Lock()
		c.cancel()
		c.mu.Unlock()
		c.calls.Wait()
		if c.conn != nil {
			_ = c.conn.Close()
		}
		if c.h3 != nil {
			_ = c.h3.Close()
		}
	})
	return nil
}

func (c *Client) begin(task string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed.Err() != nil {
		return ErrClosed
	}
	if task != "" && c.limit > 0 {
		if c.active[task] >= c.limit {
			return ErrParallel
		}
		c.active[task]++
	}
	c.calls.Add(1)
	return nil
}

func (c *Client) end(task string) {
	if task != "" && c.limit > 0 {
		c.mu.Lock()
		c.active[task]--
		if c.active[task] == 0 {
			delete(c.active, task)
		}
		c.mu.Unlock()
	}
	c.calls.Done()
}

// A Transport.RoundTrip may transparently retry refused HTTP/2 streams,
// even a bodyless POST. ClientConn.RoundTrip makes one stream attempt.
func (c *Client) connection(ctx context.Context) (*http.ClientConn, error) {
	select {
	case c.dial <- struct{}{}:
		defer func() { <-c.dial }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if c.conn == nil || c.conn.Err() != nil {
		conn, err := c.h2.NewClientConn(ctx, "https", c.address)
		if err != nil {
			return nil, err
		}
		c.conn = conn
	}
	return c.conn, nil
}

type submission struct {
	observe               func(context.Context, string)
	path, key, task, step string
	body                  []byte
	stream                bool
}

func (c *Client) request(ctx context.Context, s submission) *http.Request {
	method := "GET"
	if s.key != "" {
		method = "POST"
	}
	// Paths are fixed or validated UUIDs. Set Body after construction so
	// net/http can never synthesize a GetBody replay factory.
	r, _ := http.NewRequestWithContext(ctx, method, c.origin+s.path, nil)
	if s.body != nil {
		r.Body = io.NopCloser(bytes.NewReader(s.body))
		r.ContentLength = int64(len(s.body))
		r.Header.Set("Content-Type", "application/json")
	}
	r.Header.Set("Authorization", "Bearer "+c.token)
	if s.key != "" {
		r.Header.Set("Idempotency-Key", s.key)
	}
	if s.step != "" {
		r.Header.Set("X-Task-Id", s.task)
		r.Header.Set("X-Step-Id", s.step)
	}
	if s.stream {
		r.Header.Set("Accept", "text/event-stream")
	} else {
		r.Header.Set("Accept", "application/json")
	}
	return r
}

// Only a typed failure from ConnectContext proves that LQUIC has not
// acquired a connection for this request. A stream reset, GOAWAY, missing
// response headers or a generic timeout do not establish that fact.
func canFallback(err error) bool {
	var ce *quicclient.ConnectError
	if !errors.As(err, &ce) || errors.Is(err, context.Canceled) {
		return false
	}
	var ne *net.OpError
	return ce.Stage == quicclient.StageDial || ce.Stage == quicclient.StageResolve ||
		ce.Stage == quicclient.StageHandshake && (errors.Is(err, lquic.ErrHandshakeTimeout) ||
			errors.As(err, &ne) && strings.HasPrefix(ne.Net, "udp"))
}

func (c *Client) send(ctx context.Context, s submission, a *Audit) (*http.Response, error) {
	if c.h3 != nil {
		a.Protocol = "h3"
		resp, err := c.h3.RoundTrip(c.request(ctx, s))
		if err == nil || ctx.Err() != nil || !canFallback(err) {
			return resp, err
		}
		a.Fallback = true
	}
	conn, err := c.connection(ctx)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	a.Protocol = "h2"
	return conn.RoundTrip(c.request(ctx, s))
}
