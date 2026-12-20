// Package common authenticates and admits requests for the shared business mux.
package common

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"slices"
	"strings"

	"github.com/luzhuzai/l-ai-gateway/internal/auth"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
)

type Config struct {
	Authority      string // exact public host, including port when non-default
	TrustedProxies []netip.Prefix
	Keys           *auth.Store
	HMACKey        []byte
	Limits         Limits
	Clock          ports.Clock
	NewID          ports.NewID
}

type gateway struct {
	authority string
	proxies   []netip.Prefix
	keys      *auth.Store
	digests   *identity.Digester
	newID     ports.NewID
	admission *admission
	next      http.Handler
}

// NewHandler wraps the business mux once for all transports. Mount health
// probes separately. Only parsed values and the derived context reach the mux.
func NewHandler(c Config, next http.Handler) (http.Handler, error) {
	if c.Authority == "" || strings.ContainsAny(c.Authority, " /?#@,\r\n\t") || c.Keys == nil || next == nil || !c.Limits.valid() {
		return nil, errors.New("common: invalid gateway configuration")
	}
	for _, p := range c.TrustedProxies {
		if !p.IsValid() || p.Bits() == 0 {
			return nil, errors.New("common: invalid or unrestricted proxy prefix")
		}
	}
	d, err := identity.NewDigester(c.HMACKey)
	if err != nil {
		return nil, err
	}
	if c.Clock == nil {
		c.Clock = ports.WallClock{}
	}
	if c.NewID == nil {
		c.NewID = identity.NewID
	}
	return &gateway{authority: c.Authority, proxies: slices.Clone(c.TrustedProxies), keys: c.Keys,
		digests: d, newID: c.NewID, admission: newAdmission(c.Limits, c.Clock), next: next}, nil
}

type contextKey struct{}
type access struct {
	gateway *gateway
	prefix  string
	ip      netip.Addr
	intent  domain.Intent
	target  domain.RequestID
	task    *TaskInput
}

func from(ctx context.Context) *access {
	a, _ := ctx.Value(contextKey{}).(*access)
	return a
}

// Authorized rechecks cancellation, expiry and revocation before each send.
func Authorized(ctx context.Context) bool {
	a := from(ctx)
	return a != nil && ctx.Err() == nil && a.gateway.keys.Active(a.prefix, a.gateway.admission.clock.Now())
}

func ClientIP(ctx context.Context) netip.Addr {
	if a := from(ctx); a != nil {
		return a.ip
	}
	return netip.Addr{}
}

// Chat returns a transient, read-only intent. App supplies ConfigVersion and
// applies the task deadline before reserving funds.
func Chat(ctx context.Context) (domain.Intent, bool) {
	if a := from(ctx); a != nil && a.intent.Request.Operation == domain.ChatCompletions {
		return a.intent, true
	}
	return domain.Intent{}, false
}

// LookupRequest binds both lookup arguments to this authenticated request.
// The ledger must query by all three principal fields and return NotFound on mismatch.
func LookupRequest(ctx context.Context, ledger ports.Ledger) (domain.RequestState, error) {
	a := from(ctx)
	if a == nil || a.target == "" || !Authorized(ctx) {
		return domain.RequestState{}, domain.NotFound
	}
	state, err := ledger.GetRequest(ctx, a.intent.Request.Principal, a.target)
	if err != nil {
		return domain.RequestState{}, err
	}
	// A read can outlive the credential. Never expose a stale grant or a
	// result for a different request, even if the ledger reports success.
	if state.ID != a.target || !Authorized(ctx) {
		return domain.RequestState{}, domain.NotFound
	}
	return state, nil
}

func (g *gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id, err := g.newID()
	id = identity.UUID(id)
	if err != nil || id == "" {
		// Maintain the response correlation contract even if injected ID
		// generation failed. Never dispatch using the fallback ID.
		id, _ = identity.NewID()
		w.Header().Set("X-Request-Id", id)
		reject(w, r, domain.Unavailable)
		return
	}
	w.Header().Set("X-Request-Id", id)
	w.Header().Set("Cache-Control", "no-store")
	if !g.admission.allowGlobal() {
		reject(w, r, domain.RateLimited)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), g.admission.limits.RequestTimeout)
	defer cancel()
	// Keep the original request through EOF. net/http can assign Trailer
	// while reading the body, which a WithContext copy would not observe.
	if reason := g.handle(ctx, w, r, domain.RequestID(id)); reason != "" && !errors.Is(ctx.Err(), context.Canceled) {
		reject(w, r, reason)
	}
}

func (g *gateway) handle(ctx context.Context, w http.ResponseWriter, r *http.Request, id domain.RequestID) domain.Reason {
	h, ok := headers(r)
	if !ok || !strings.EqualFold(r.Host, g.authority) || r.URL.RawQuery != "" || r.URL.ForceQuery ||
		r.URL.RawPath != "" || r.URL.User != nil || r.URL.Fragment != "" {
		return domain.InvalidRequest
	}
	if origin := h.Get("Origin"); origin != "" && !strings.EqualFold(origin, "https://"+g.authority) {
		return domain.Forbidden
	}
	ip, ok := g.source(r.RemoteAddr, h.Get("X-Forwarded-For"))
	if !ok {
		return domain.InvalidRequest
	}
	scheme, token, ok := strings.Cut(h.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return domain.Unauthorized
	}
	key, ok := g.keys.Lookup(token, g.admission.clock.Now())
	if !ok {
		return domain.Unauthorized
	}
	if !g.admission.allow(key) {
		return domain.RateLimited
	}
	if r.ContentLength > maxBody {
		return domain.PayloadTooLarge
	}
	ref, ok := association(h)
	if !ok || (ref.Task != "" && r.URL.Path != chatPath) {
		return domain.InvalidRequest
	}
	if (r.Method == "POST" && !idempotency.MatchString(h.Get("Idempotency-Key"))) ||
		(r.Method != "POST" && h.Get("Idempotency-Key") != "") {
		return domain.InvalidRequest
	}
	if !g.admission.acquire(ctx) {
		if ctx.Err() != nil {
			return domain.DeadlineExceeded
		}
		return domain.RateLimited
	}
	defer g.admission.release()
	if ctx.Err() != nil {
		return domain.DeadlineExceeded
	}
	// A queued credential may have expired or been revoked. Do not spend
	// an upload timeout holding the slot for an unauthorized caller.
	if !g.keys.Active(key.Prefix, g.admission.clock.Now()) {
		return domain.Unauthorized
	}
	deadline, _ := ctx.Deadline()
	a := &access{gateway: g, prefix: key.Prefix, ip: ip}
	a.intent.Request = domain.Request{ID: id, Principal: key.Principal, Ref: ref, Deadline: deadline}
	if reason := g.parse(ctx, w, r, h, key, a); reason != "" {
		return reason
	}

	ctx = context.WithValue(ctx, contextKey{}, a)
	if ctx.Err() != nil {
		return domain.DeadlineExceeded
	}
	if !Authorized(ctx) {
		return domain.Unauthorized
	}
	r = r.WithContext(ctx)
	r.Header = make(http.Header)
	r.Body, r.GetBody, r.ContentLength, r.TransferEncoding, r.Trailer = http.NoBody, nil, 0, nil, nil
	g.next.ServeHTTP(response{w}, r)
	return ""
}

func (g *gateway) parse(ctx context.Context, w http.ResponseWriter, r *http.Request, h http.Header, key auth.Key, a *access) domain.Reason {
	switch path := r.URL.Path; {
	case path == chatPath:
		if r.Method != "POST" || !validJSONType(h.Get("Content-Type")) {
			return domain.InvalidRequest
		}
		q := a.intent.Request
		if key.RequireTask && q.Ref.Task == "" {
			return domain.Forbidden
		}
		data, reason := readBody(ctx, w, r, g.admission.limits.BodyTimeout)
		if reason != "" {
			return reason
		}
		chat, ok := parseChat(data)
		if !ok {
			return domain.InvalidRequest
		}
		q.Operation = domain.ChatCompletions
		a.intent = chat.intent(q)
		if !key.Allows(a.intent) {
			return domain.Forbidden
		}
		return g.sign(&a.intent.Request, h, path, chat)
	case strings.HasPrefix(path, requestPath):
		if !key.ReadRequests {
			return domain.NotFound
		}
		a.target = domain.RequestID(identity.UUID(strings.TrimPrefix(path, requestPath)))
		if r.Method != "GET" || a.target == "" || r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
			return domain.InvalidRequest
		}
		return ""
	case path == tasksPath || strings.HasPrefix(path, tasksPath+"/"):
		if !key.ManageTasks {
			if path == tasksPath && r.Method == "POST" {
				return domain.Forbidden
			}
			return domain.NotFound
		}
		return g.taskInput(ctx, w, r, h, a)
	default:
		return domain.NotFound
	}
}

func (g *gateway) sign(q *domain.Request, h http.Header, path string, body any) domain.Reason {
	var canonical []byte
	if body != nil {
		var err error
		canonical, err = json.Marshal(body)
		if err != nil {
			return domain.InvalidRequest
		}
	}
	q.KeyHMAC = g.digests.Key(q.Principal, q.Operation, h.Get("Idempotency-Key"))
	q.BodyHMAC = g.digests.Body(path, q.Ref, canonical)
	return ""
}
