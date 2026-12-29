// Package phase2 assembles explicit, isolated listeners. Business factories
// are bound by the integrator, never registered by init.
package phase2

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/identity"
	p "github.com/luzhuzai/l-ai-gateway/internal/ports/phase2"
)

type Domain string

const (
	Console Domain = "console"
	Ops     Domain = "ops"
	Public  Domain = "public"
	Gateway Domain = "gateway"
	Version        = "2.0.0"
)

type RouteSpec struct {
	Method, Path string
	Domain       Domain
	Permission   string
	Handler      http.Handler
}
type Module struct {
	Version string
	Routes  []RouteSpec
}
type Factory func() (Module, error)

// A nil slot is disabled. Enabled factories validate their own dependencies.
// G29 and G30 are local participants and never get standalone HTTP routes.
type Slots struct {
	Identity, Projects, Keys, Portal, Workspace, Catalog, Playground Factory
	Retail                                                           p.RetailParticipant
	Billing                                                          *BillingDependencies
}
type BillingDependencies struct {
	Directory p.CredentialDirectory
	Pricing   p.Pricing
}
type Access struct {
	Scope              p.Scope
	Grant              p.GrantRef
	CSRF               [32]byte
	Elevated, Approved bool
	Models             []string
	projects           projectPage
}
type accessKey struct{}

func Authorized(ctx context.Context) (Access, bool) {
	a, ok := ctx.Value(accessKey{}).(Access)
	return a, ok
}

// Authorize must verify the requested permission against authoritative state.
// Sensitive handlers must consume approval and compare ETags in their write transaction.
type Authorize func(*http.Request, RouteSpec) (Access, string)
type Config struct {
	Origin    string
	Authorize Authorize
	Slots     Slots
}

var ErrConfiguration = errors.New("phase2: invalid or incomplete registration")
var segment = regexp.MustCompile(`^([a-z0-9_-]+|\{[a-z][a-z0-9_]*\})$`)
var operationKey = regexp.MustCompile(`^[A-Za-z0-9._~-]{1,128}$`)
var strongTag = regexp.MustCompile(`^"[A-Za-z0-9._~-]{1,128}"$`)

func validRoute(d Domain, r RouteSpec) bool {
	if r.Domain != d || r.Handler == nil || r.Permission == "" || !strings.HasPrefix(r.Path, "/") {
		return false
	}
	for _, s := range strings.Split(r.Path[1:], "/") {
		if !segment.MatchString(s) {
			return false
		}
	}
	switch r.Method {
	case "GET", "POST", "PUT", "PATCH", "DELETE":
	default:
		return false
	}
	switch d {
	case Public:
		return r.Method == "GET" && r.Path == "/public/v1/showcase/{slug}" && r.Permission == "public.read"
	case Gateway:
		return r.Method == "GET" && r.Path == "/v1/models" && r.Permission == "models.read" ||
			r.Method == "POST" && r.Path == "/gw/v1/quotes" && r.Permission == "quotes.read"
	case Console, Ops:
		return strings.HasPrefix(r.Path, "/"+string(d)+"/v1/") && !strings.HasPrefix(r.Path, "/"+string(d)+"/v1/{")
	}
	return false
}

// Build rejects overlapping method/path patterns, including differently named
// parameters. Do not allow ServeMux to resolve those by registration order.
func Build(d Domain, c Config) (handler http.Handler, err error) {
	if d != Public && d != Console && d != Gateway && d != Ops {
		return nil, ErrConfiguration
	}
	s := c.Slots
	// No commercial engine bridge in this revision. Do not silently run a paid
	// request through a non-commercial handler even if the ports are present.
	if s.Billing != nil {
		return nil, ErrConfiguration
	}
	mux := http.NewServeMux()
	var seen []RouteSpec
	for _, factory := range []Factory{s.Identity, s.Projects, s.Keys, s.Portal, s.Workspace, s.Catalog, s.Playground} {
		if factory == nil {
			continue
		}
		mod, e := factory()
		if e != nil {
			return nil, e
		}
		if mod.Version != Version || len(mod.Routes) == 0 {
			return nil, ErrConfiguration
		}
		for _, r := range mod.Routes {
			if !validRoute(d, r) || d != Public && c.Authorize == nil {
				return nil, ErrConfiguration
			}
			if d == Console || d == Ops {
				u, e := url.Parse(c.Origin)
				if e != nil || u.Scheme != "https" || u.Host == "" || "https://"+u.Host != c.Origin {
					return nil, ErrConfiguration
				}
			}
			for _, old := range seen {
				if overlap(old, r) {
					return nil, ErrConfiguration
				}
			}
			seen = append(seen, r)
			if !register(mux, r, guard(c, r)) {
				return nil, ErrConfiguration
			}
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		id, e := identity.NewID()
		if e != nil {
			w.WriteHeader(503)
			return
		}
		w.Header().Set("X-Request-Id", id)
		_, pattern := mux.Handler(r)
		if pattern == "" || !strings.HasPrefix(pattern, r.Method+" ") || r.URL.EscapedPath() != r.URL.Path {
			Reject(w, "not_found")
			return
		}
		mux.ServeHTTP(w, r)
	}), nil
}
func register(m *http.ServeMux, r RouteSpec, h http.Handler) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	m.Handle(r.Method+" "+r.Path, h)
	return true
}
func overlap(a, b RouteSpec) bool {
	x, y := strings.Split(a.Path, "/"), strings.Split(b.Path, "/")
	if a.Method != b.Method || len(x) != len(y) {
		return false
	}
	for i, v := range x {
		if v != y[i] && !strings.HasPrefix(v, "{") && !strings.HasPrefix(y[i], "{") {
			return false
		}
	}
	return true
}

func single(r *http.Request, name string) string {
	values := r.Header.Values(name)
	if len(values) != 1 {
		return ""
	}
	return values[0]
}
func guard(c Config, route RouteSpec) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		r = r.Clone(ctx)
		if route.Domain == Public {
			r.Header = make(http.Header)
			route.Handler.ServeHTTP(w, r)
			return
		}
		unsafe := r.Method != "GET"
		browser := route.Domain != Gateway
		if browser {
			if r.TLS == nil || "https://"+r.Host != c.Origin || len(r.Header.Values("Authorization")) != 0 ||
				len(r.CookiesNamed("__Host-lai-"+string(route.Domain))) != 1 {
				Reject(w, "session_expired")
				return
			}
			if unsafe && single(r, "Origin") != c.Origin {
				Reject(w, "forbidden")
				return
			}
		} else if !strings.HasPrefix(single(r, "Authorization"), "Bearer ") || len(r.Header.Values("Cookie")) != 0 {
			Reject(w, "session_expired")
			return
		}
		a, code := c.Authorize(r, route)
		if code != "" {
			Reject(w, code)
			return
		}
		if browser && a.Scope.ActorID == "" || !browser && (a.Scope.TenantID == "" || a.Scope.ProjectID == "" || a.Scope.PrincipalID == "") {
			Reject(w, "forbidden")
			return
		}
		if route.Domain == Console && route.Path != "/console/v1/me" && !strings.HasPrefix(route.Path, "/console/v1/me/") && route.Path != "/console/v1/session/switch" {
			if a.Scope.TenantID == "" || a.Scope.ContextVersion <= 0 || single(r, "X-Context-Version") != strconv.FormatInt(a.Scope.ContextVersion, 10) {
				Reject(w, "context_changed")
				return
			}
			if t := r.PathValue("tenant_id"); t != "" && t != string(a.Scope.TenantID) {
				Reject(w, "not_found")
				return
			}
			if v := r.PathValue("project_id"); v != "" && v != string(a.Scope.ProjectID) {
				Reject(w, "not_found")
				return
			}
		}
		if unsafe {
			if !operationKey.MatchString(single(r, "Idempotency-Key")) {
				Reject(w, "invalid_request")
				return
			}
			if browser {
				token := single(r, "X-CSRF-Token")
				digest := sha256.Sum256([]byte(token))
				if token == "" || subtle.ConstantTimeCompare(digest[:], a.CSRF[:]) != 1 {
					Reject(w, "forbidden")
					return
				}
				if route.Domain == Ops && (!a.Approved || !a.Elevated) {
					Reject(w, "step_up_required")
					return
				}
				if needsMatch(route) && !strongTag.MatchString(single(r, "If-Match")) {
					Reject(w, "version_mismatch")
					return
				}
			}
		}
		for _, h := range []string{"Authorization", "Cookie", "X-CSRF-Token"} {
			r.Header.Del(h)
		}
		route.Handler.ServeHTTP(w, r.WithContext(context.WithValue(ctx, accessKey{}, a)))
	})
}
func needsMatch(r RouteSpec) bool {
	if r.Method != "POST" || r.Domain == Ops {
		return true
	}
	for _, end := range []string{"/publish", "/withdraw", "/rotate", "/revoke", "/deactivation", "/revoke-all", "/switch"} {
		if strings.HasSuffix(r.Path, end) {
			return true
		}
	}
	return false
}

func Reject(w http.ResponseWriter, code string) {
	status, kind := 503, "service"
	switch code {
	case "invalid_request":
		status, kind = 400, "validation"
	case "session_expired":
		status, kind = 401, "auth"
	case "forbidden", "step_up_required":
		status, kind = 403, "auth"
	case "not_found":
		status, kind = 404, "auth"
	case "context_changed", "owner_transfer_required", "idempotency_conflict", "key_exists", "quote_changed":
		status, kind = 409, "conflict"
	case "version_mismatch":
		status, kind = 412, "conflict"
	case "unsupported_capability":
		status, kind = 422, "validation"
	case "rate_limited", "budget_exceeded":
		status, kind = 429, "limit"
	case "authorization_unavailable", "unavailable":
	default:
		code = "unavailable"
	}
	writeError(w, status, kind, code)
}

func writeError(w http.ResponseWriter, status int, kind, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"type": kind, "code": code, "message": http.StatusText(status), "request_id": w.Header().Get("X-Request-Id")}})
}

// NewGateway composes both transports above the unchanged legacy handler.
// The caller must explicitly attest that this listener serves only isolated
// non-commercial identities. A missing or failed fence never forwards to v1.
func NewGateway(legacy http.Handler, nonCommercial func(context.Context) bool, c Config) (http.Handler, error) {
	if legacy == nil || nonCommercial == nil {
		return nil, ErrConfiguration
	}
	extra, err := Build(Gateway, c)
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" || r.URL.Path == "/gw/v1/quotes" {
			extra.ServeHTTP(w, r)
			return
		}
		if !nonCommercial(r.Context()) {
			// No legacy admission ran. Correlate only this exchange, never
			// echo the client header or the operation ID in a lookup path.
			id, _ := identity.NewID()
			w.Header().Set("X-Request-Id", id)
			w.Header().Set("Cache-Control", "no-store")
			writeError(w, http.StatusServiceUnavailable, "gateway_error", "unavailable")
			return
		}
		legacy.ServeHTTP(w, r)
	}), nil
}
