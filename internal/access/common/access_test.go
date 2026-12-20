package common_test

import (
	"bytes"
	"context"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/access/common"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/ports/porttest"
)

type lookupLedger struct {
	ports.Ledger
	duringRead func()
	resultID   domain.RequestID
}

func (l lookupLedger) GetRequest(context.Context, domain.Principal, domain.RequestID) (domain.RequestState, error) {
	l.duringRead()
	return domain.RequestState{ID: l.resultID, Status: domain.Running}, nil
}

func TestLookupBeforeDisclosure(t *testing.T) {
	for _, tc := range []struct {
		name     string
		resultID domain.RequestID
		revoke   bool
	}{
		{"revoked during read", subject, true},
		{"different request returned", taskID, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config(t)
			read := false
			l := lookupLedger{resultID: tc.resultID, duringRead: func() {
				read = true
				if tc.revoke {
					cfg.Keys.Revoke("one")
				}
			}}
			h := handler(t, cfg, func(w http.ResponseWriter, r *http.Request) {
				state, err := common.LookupRequest(r.Context(), l)
				if !errors.Is(err, domain.NotFound) || state.ID != "" || state.Status != "" {
					t.Error("disclosed status without matching request and active credential")
				}
				w.WriteHeader(404)
			})
			r := httptest.NewRequest("GET", "https://"+authority+"/gw/v1/requests/"+subject, nil)
			r.Header.Set("Authorization", "Bearer "+token("one"))
			if w := serve(h, r); w.Code != 404 || !read {
				t.Fatal("expected a scoped read followed by 404")
			}
		})
	}
}

func TestScopedLookup(t *testing.T) {
	owner, other, projectKey, denied := key("one", tenantA), key("other", tenantA), key("project", tenantA), key("denied", tenantA)
	other.Principal.ID = stepID
	projectKey.Principal.Project = taskID
	denied.ReadRequests = false
	cfg := config(t, owner, other, projectKey, denied, key("tenant", tenantB))
	l := porttest.NewLedger(ports.WallClock{})
	_, err := l.Reserve(t.Context(), domain.Reservation{
		Request:   domain.Request{ID: subject, Principal: owner.Principal, Operation: domain.ChatCompletions, ConfigVersion: "c1", Deadline: time.Now().Add(time.Minute)},
		AttemptID: stepID, Number: 1, Candidate: domain.Candidate{Price: domain.PriceBook{Version: "p1"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	h := handler(t, cfg, func(w http.ResponseWriter, r *http.Request) {
		state, err := common.LookupRequest(r.Context(), l)
		if errors.Is(err, domain.NotFound) {
			w.WriteHeader(404)
			return
		}
		if err != nil || state.ID != subject {
			t.Fatal("invalid status lookup")
		}
		w.WriteHeader(200)
	})
	for _, tc := range []struct {
		p, id string
		want  int
	}{
		{"one", strings.ToUpper(subject), 200}, {"other", subject, 404}, {"tenant", subject, 404},
		{"project", subject, 404}, {"denied", subject, 404}, {"one", taskID, 404}, {"one", "bad", 400},
	} {
		r := httptest.NewRequest("GET", "https://"+authority+"/gw/v1/requests/"+tc.id, nil)
		r.Header.Set("Authorization", "Bearer "+token(tc.p))
		r.Header.Set("X-Principal-Id", subject)
		if w := serve(h, r); w.Code != tc.want {
			t.Errorf("status %d want %d", w.Code, tc.want)
		}
	}
}

func TestAuthPolicyAndRedaction(t *testing.T) {
	expired, special := key("expired", tenantA), key("task", tenantA)
	expired.ExpiresAt = time.Unix(10, 0)
	special.RequireTask = true
	cfg := config(t, expired, special, key("revoked", tenantA), key("one", tenantA))
	cfg.Keys.Revoke("revoked")
	var logs bytes.Buffer
	old := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(old)
	calls := 0
	h := handler(t, cfg, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if !common.Authorized(r.Context()) {
			t.Error("valid key rejected")
		}
		cfg.Keys.Revoke("task")
		if common.Authorized(r.Context()) {
			t.Error("revocation missed")
		}
		w.WriteHeader(204)
	})
	for _, tc := range []struct {
		prefix string
		change func(*http.Request)
		want   int
	}{
		{"expired", nil, 401}, {"revoked", nil, 401}, {"unknown", nil, 401}, {"task", nil, 403},
		{"one", func(r *http.Request) { r.Header.Del("Authorization") }, 401},
		{"one", func(r *http.Request) { r.Header.Set("Authorization", "Bearer one."+strings.Repeat("B", 42)+"A") }, 401},
		{"one", func(r *http.Request) { r.Header.Set("Origin", "https://external.test") }, 403},
		{"one", func(r *http.Request) { r.Header["authorization"] = []string{r.Header.Get("Authorization")} }, 400},
		{"task", func(r *http.Request) { r.Header.Set("X-Task-Id", taskID); r.Header.Set("X-Step-Id", stepID) }, 204},
	} {
		r := request(tc.prefix, chat)
		if tc.change != nil {
			tc.change(r)
		}
		w := serve(h, r)
		if w.Code != tc.want || w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("status %d want %d", w.Code, tc.want)
		}
		for _, secret := range []string{token(tc.prefix), "synthetic-marker", "same-operation", "Bearer "} {
			if strings.Contains(logs.String(), secret) || strings.Contains(w.Body.String(), secret) {
				t.Fatal("sensitive value disclosed")
			}
		}
	}
	if calls != 1 {
		t.Fatal("unauthorized dispatch")
	}
}

func TestTrustedProxy(t *testing.T) {
	cfg := config(t)
	cfg.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}
	var ip netip.Addr
	h := handler(t, cfg, func(w http.ResponseWriter, r *http.Request) {
		ip = common.ClientIP(r.Context())
		if r.Header.Get("X-Forwarded-For") != "" {
			t.Error("forwarded raw chain")
		}
	})
	cfg.TrustedProxies[0] = netip.MustParsePrefix("0.0.0.0/0")
	for _, tc := range []struct{ peer, chain, want string }{
		{"198.51.100.1", "203.0.113.1", "198.51.100.1"},
		{"192.0.2.1", "203.0.113.1, 198.51.100.1, 192.0.2.2", "198.51.100.1"},
		{"192.0.2.1", "203.0.113.1", "203.0.113.1"},
	} {
		r := request("one", chat)
		r.RemoteAddr = tc.peer + ":443"
		r.Header.Set("X-Forwarded-For", tc.chain)
		if w := serve(h, r); w.Code != 200 || ip.String() != tc.want {
			t.Errorf("source %v, status %d", ip, w.Code)
		}
	}
}

func TestConfigurationAndIDFailure(t *testing.T) {
	for _, change := range []func(*common.Config){
		func(c *common.Config) { c.Authority = "" },
		func(c *common.Config) { c.Keys = nil },
		func(c *common.Config) { c.HMACKey = nil },
		func(c *common.Config) { c.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0")} },
		func(c *common.Config) { c.Limits.MaxActive = 0 },
		func(c *common.Config) { c.Limits.MaxWaiting = -1 },
		func(c *common.Config) { c.Limits.BodyTimeout = 0 },
		func(c *common.Config) { c.Limits.Global.Burst = 0 },
	} {
		cfg := config(t)
		change(&cfg)
		if _, err := common.NewHandler(cfg, http.NotFoundHandler()); err == nil {
			t.Fatal("invalid configuration accepted")
		}
	}
	cfg := config(t)
	cfg.NewID = porttest.IDs(taskID, "invalid")
	calls := 0
	h := handler(t, cfg, func(w http.ResponseWriter, r *http.Request) { calls++; w.WriteHeader(204) })
	if w := serve(h, request("one", chat)); w.Code != 204 || w.Header().Get("X-Request-Id") != taskID {
		t.Fatal("injected ID ignored")
	}
	for range 2 {
		w := serve(h, request("one", chat))
		if w.Code != 503 || w.Header().Get("X-Request-Id") == "" || calls != 1 {
			t.Fatal("failed to stop on ID failure")
		}
	}
}
