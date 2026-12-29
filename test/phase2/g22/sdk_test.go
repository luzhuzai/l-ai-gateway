package g22_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/luzhuzai/l-ai-gateway/internal/access/h3"
	"github.com/luzhuzai/l-ai-gateway/internal/app"
	p2 "github.com/luzhuzai/l-ai-gateway/internal/app/phase2"
	"github.com/luzhuzai/l-ai-gateway/internal/auth"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
	"github.com/luzhuzai/l-ai-gateway/internal/testprovider"
	migrate "github.com/luzhuzai/l-ai-gateway/migrations/phase2"
	sdk "github.com/luzhuzai/l-ai-gateway/sdk/go"
)

const (
	tenant    = "00000000-0000-4000-8000-000000000001"
	project   = "00000000-0000-4000-8000-000000000002"
	principal = "00000000-0000-4000-8000-000000000003"
	other     = "00000000-0000-4000-8000-000000000004"
)

// Keep the same SDK, transport authority, PG role and provider during cutover.
func TestV62V63SDK(t *testing.T) {
	for _, mode := range []string{"upgrade", "h3_new"} {
		t.Run(mode, func(t *testing.T) { sdkMatrix(t, mode == "h3_new", false) })
	}
}
func TestV63TruncatedStream(t *testing.T) {
	for _, proto := range []string{"h2", "h3"} {
		t.Run(proto, func(t *testing.T) { sdkMatrix(t, proto == "h3", true) })
	}
}
func sdkMatrix(t *testing.T, udp, truncate bool) {
	f := ledger(t)
	f.exec(t, `INSERT INTO budget_accounts(account_id,tenant_id,project_id,limit_nanos)
        VALUES($1,$1,NULL,30000000),($2,$1,$2,30000000)`, tenant, project)
	taskID, err := sdk.NewID()
	check(t, err)
	stepID, err := sdk.NewID()
	check(t, err)
	f.exec(t, `INSERT INTO tasks(task_id,tenant_id,project_id,principal_id,status,deadline_at,max_steps,max_parallel,max_attempts)
        VALUES($1,$2,$3,$4,'ACTIVE',now()+interval '1 hour',3,2,4)`, taskID, tenant, project, principal)
	f.exec(t, `INSERT INTO budget_accounts(account_id,tenant_id,project_id,principal_id,task_id,limit_nanos)
        VALUES(gen_random_uuid(),$1,$2,$3,$4,500000)`, tenant, project, principal, taskID)
	provider := testprovider.Config{Seed: 31, Events: 2, Framing: "split"}
	if truncate {
		provider.Fault = "disconnect-after"
	}
	upstream, err := testprovider.Start(provider)
	check(t, err)
	t.Cleanup(func() { check(t, upstream.Close()) })
	mux := http.NewServeMux()
	server := httptest.NewUnstartedServer(mux)
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()
	server.Client().CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	conf := app.Config{Authority: server.Listener.Addr().String(), HMACKey: make([]byte, 32),
		FixtureEvents: 2, UpstreamAddr: strings.TrimPrefix(upstream.URL, "http://"), UpstreamKey: "fixture"}
	rand.Read(conf.HMACKey)
	owner := domain.Principal{Tenant: tenant, Project: project, ID: principal}
	var clients []*sdk.Client
	var tokens []string
	for i, p := range []domain.Principal{owner, owner,
		{Tenant: other, Project: project, ID: principal},
		{Tenant: tenant, Project: other, ID: principal},
		{Tenant: tenant, Project: project, ID: other}} {
		prefix := fmt.Sprintf("fixture%d", i)
		token, err := auth.Issue(prefix)
		check(t, err)
		digest := sha256.Sum256([]byte(token))
		conf.Keys = append(conf.Keys, app.Grant{Prefix: prefix, Digest: digest[:], Principal: p,
			ReadRequests: true, ExpiresAt: time.Now().Add(time.Hour)})
		c, err := sdk.New(sdk.Config{BaseURL: server.URL, Token: token, PreferH3: udp, RootCAs: roots, Timeout: 5 * time.Second})
		check(t, err)
		t.Cleanup(func() { check(t, c.Close()) })
		clients = append(clients, c)
		tokens = append(tokens, token)
	}
	h, stop, err := app.NewTaskHandler(f.ctx, conf, f.runtime(t), nil)
	check(t, err)
	t.Cleanup(stop)
	var upgraded, isolated atomic.Bool
	isolated.Store(true)
	store, err := auth.NewStore([]auth.Key{{Prefix: conf.Keys[0].Prefix, Digest: sha256.Sum256([]byte(tokens[0])), Principal: owner, ExpiresAt: conf.Keys[0].ExpiresAt, Models: []string{"chat-standard"}, MaxCompletionTokens: 8}})
	check(t, err)
	extra, err := p2.NewGateway(h, func(context.Context) bool { return isolated.Load() }, p2.Config{
		Slots: p2.Slots{Catalog: p2.ModelProjection}, Authorize: func(r *http.Request, s p2.RouteSpec) (p2.Access, string) {
			k, ok := store.Lookup(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), time.Now())
			if !ok || s.Permission != "models.read" {
				return p2.Access{}, "forbidden"
			}
			var a p2.Access
			a.Scope.TenantID = k.Principal.Tenant
			a.Scope.ProjectID = k.Principal.Project
			a.Scope.PrincipalID = k.Principal.ID
			a.Models = k.Models
			return a, ""
		}})
	check(t, err)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if upgraded.Load() {
			extra.ServeHTTP(w, r)
			return
		}
		h.ServeHTTP(w, r)
	})
	protocol := "h2"
	if udp {
		f.upgrade(t)
		upgraded.Store(true)
		u, err := h3.New(conf.Authority, server.TLS, mux, 16)
		check(t, err)
		run, cancel := context.WithCancel(f.ctx)
		done := make(chan error, 1)
		go func() { done <- u.Serve(run) }()
		defer func() {
			cancel()
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("H3 shutdown")
			}
		}()
		protocol = "h3"
	}
	input := sdk.ChatInput{Model: "chat-standard", MaxCompletionTokens: 8, Messages: []sdk.Message{{Role: "user", Content: "fixture"}}}
	original, rotated := clients[0], clients[1]
	if truncate {
		if !udp {
			f.upgrade(t)
			upgraded.Store(true)
		}
		input.Stream = true
		op, err := original.PrepareChat(taskID, stepID, input)
		check(t, err)
		res, err := op.Do(f.ctx)
		if !errors.Is(err, sdk.ErrIncomplete) || res.Protocol != protocol || !res.Partial || !res.Committed || res.CanContinue() || upstream.Received() != 1 {
			t.Fatalf("stream protocol=%s partial=%v committed=%v error=%T sent=%d", res.Protocol, res.Partial, res.Committed, err, upstream.Received())
		}
		f.assert(t, `SELECT count(*)=1 AND bool_and(billing_status='PENDING' AND reserved_nanos=66000 AND charged_nanos=0)
    AND (SELECT count(*)=3 AND bool_and(held_nanos=66000 AND spent_nanos=0) FROM budget_accounts)
    AND NOT EXISTS(SELECT FROM retail_holds) FROM attempts`)
		f.reconcile(t)
		return
	}
	op, err := original.PrepareChat(taskID, stepID, input)
	check(t, err)
	checkpoint := op.Checkpoint()
	first, err := op.Do(f.ctx)
	check(t, err)
	if !first.CanContinue() || first.HTTPStatus != 200 || first.Protocol != protocol || first.RequestID == "" ||
		first.RequestID != first.ResponseID || first.Usage == nil || first.Usage.TotalTokens != 3 || upstream.Received() != 1 {
		t.Fatal("v1 response changed")
	}
	check(t, migrate.Upgrade(f.ctx, f.db, f.schema, migrate.Options{CaptureDelta: udp}))
	f.upgrade(t)
	upgraded.Store(true)
	models, err := http.NewRequestWithContext(f.ctx, "GET", server.URL+"/v1/models", nil)
	check(t, err)
	models.Header.Set("Authorization", "Bearer "+tokens[0])
	resp, err := server.Client().Do(models)
	check(t, err)
	var list struct{ Data []struct{ ID string } }
	check(t, json.NewDecoder(resp.Body).Decode(&list))
	resp.Body.Close()
	if resp.StatusCode != 200 || len(list.Data) != 1 || list.Data[0].ID != "chat-standard" {
		t.Fatal("model projection")
	}
	isolated.Store(false)
	denied, err := http.NewRequestWithContext(f.ctx, "GET", server.URL+"/gw/v1/requests/"+first.RequestID, nil)
	check(t, err)
	denied.Header.Set("Authorization", "Bearer "+tokens[0])
	denied.Header.Set("X-Request-Id", first.RequestID)
	denial, err := server.Client().Do(denied)
	check(t, err)
	var failure struct {
		Error map[string]string
	}
	err = json.NewDecoder(io.LimitReader(denial.Body, 4096)).Decode(&failure)
	denial.Body.Close()
	id := identity.UUID(denial.Header.Get("X-Request-Id"))
	if err != nil || denial.StatusCode != 503 || denial.Header.Get("Content-Type") != "application/json" ||
		denial.Header.Get("Cache-Control") != "no-store" || id == "" || id == first.RequestID ||
		len(failure.Error) != 4 || failure.Error["request_id"] != id || failure.Error["type"] != "gateway_error" ||
		failure.Error["code"] != "unavailable" || failure.Error["message"] == "" {
		t.Error("isolation refusal lost the v1 error or independent response ID")
	}
	var api *sdk.APIError
	if _, err := original.GetRequest(f.ctx, first.RequestID); !errors.As(err, &api) || api.Status != 503 || api.Code != "unavailable" {
		t.Error("SDK lookup did not decode isolation refusal")
	}
	blocked, err := original.PrepareChat("", "", input)
	check(t, err)
	refusal, err := blocked.Do(f.ctx)
	if !errors.As(err, &api) || api.Status != 503 || api.Code != "unavailable" || refusal.Protocol != protocol ||
		refusal.ResponseID == "" || refusal.ResponseID == first.RequestID || refusal.ResponseID == id ||
		refusal.Committed || refusal.CanContinue() || upstream.Received() != 1 {
		t.Error("SDK submission did not stop at the isolation fence")
	}
	f.assert(t, `SELECT (SELECT count(*) FROM gateway_requests)=1 AND (SELECT count(*) FROM attempts)=1
		AND (SELECT count(*) FROM budget_postings)=6 AND NOT EXISTS(SELECT FROM retail_holds)
		AND (SELECT count(*)=3 AND bool_and(held_nanos=0 AND spent_nanos=18000) FROM budget_accounts)`)
	f.reconcile(t)
	isolated.Store(true)
	replay, err := original.Restore(checkpoint, input)
	check(t, err)
	dup, err := replay.Recover(f.ctx)
	if !errors.As(err, &api) || api.Status != 409 || api.Code != "request_exists" || dup.RequestID != first.RequestID ||
		dup.ResponseID == "" || dup.ResponseID == dup.RequestID || upstream.Received() != 1 {
		t.Fatal("same-body replay must carry original pointer and distinct response ID")
	}
	if _, err := rotated.Restore(checkpoint, input); !errors.Is(err, sdk.ErrInvalid) {
		t.Fatal("G14 checkpoint binding changed across credentials")
	}
	state, err := rotated.GetRequest(f.ctx, dup.RequestID)
	check(t, err)
	if state.RequestID != first.RequestID || state.Operation != "chat.completions" || state.Status != "SUCCEEDED" ||
		state.TaskID != taskID || state.StepID != stepID || len(state.Attempts) != 1 {
		t.Fatal("query pointer changed")
	}
	a := state.Attempts[0]
	if a.Status != "SUCCEEDED" || a.BillingStatus != "SETTLED" || a.ReservedNanos != 66000 ||
		a.ChargedNanos == nil || *a.ChargedNanos != 18000 || a.Usage == nil || *a.Usage != *first.Usage {
		t.Fatal("v1 typed cost or usage changed")
	}
	f.assert(t, `SELECT count(*)=1 FROM attempts WHERE request_id=$1 AND attempt_id=$2`, state.RequestID, a.AttemptID)
	newOperation, err := rotated.PrepareChat(taskID, stepID, input)
	check(t, err)
	if _, err := newOperation.Do(f.ctx); !errors.As(err, &api) || api.Status != 409 || api.Code != "step_conflict" {
		t.Fatal("a new operation reused the existing task step")
	}
	t.Run("V62_InvisibleOwner", func(t *testing.T) {
		for i, c := range clients[2:] {
			got, err := c.GetRequest(f.ctx, first.RequestID)
			if !errors.As(err, &api) || api.Status != 404 || api.Code != "not_found" || got.RequestID != "" || len(got.Attempts) != 0 {
				t.Fatalf("ownership dimension %d did not fail closed", i)
			}
			// A fresh step makes the task owner check independent of step uniqueness.
			fresh, err := sdk.NewID()
			check(t, err)
			checkHidden(t, f, server, tokens[i+2], first.RequestID, a.AttemptID, taskID, fresh, input)
			forbidden, err := c.PrepareChat(taskID, fresh, input)
			check(t, err)
			if _, err := forbidden.Do(f.ctx); !errors.As(err, &api) || api.Status != 404 || api.Code != "not_found" {
				t.Fatalf("accepted foreign task on dimension %d", i)
			}
		}
	})
	f.assert(t, `SELECT steps_used=1 AND attempts_used=1 AND current_parallel=0 FROM tasks WHERE task_id=$1`, taskID)
	if upstream.Received() != 1 {
		t.Fatal("unauthorized or duplicate request caused dispatch")
	}
	// A separate HTTP operation with an explicit, stable key can cross prefixes.
	// Exercise the v1 writer after the expansion and the different-body branch.
	key, err := sdk.NewID()
	check(t, err)
	post := func(token string, body any, want int, code string) string {
		t.Helper()
		b, err := json.Marshal(body)
		check(t, err)
		r, err := http.NewRequestWithContext(f.ctx, "POST", server.URL+"/v1/chat/completions", bytes.NewReader(b))
		check(t, err)
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Idempotency-Key", key)
		resp, err := server.Client().Do(r)
		check(t, err)
		defer resp.Body.Close()
		id := resp.Header.Get("X-Request-Id")
		if resp.StatusCode != want || id == "" || resp.ProtoMajor != 2 {
			t.Fatalf("HTTP %d, want %d", resp.StatusCode, want)
		}
		if code == "" {
			return id
		}
		var out struct {
			Error struct {
				Code string
				ID   string `json:"request_id"`
			}
		}
		check(t, json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&out))
		if out.Error.Code != code || (code == "idempotency_conflict" && out.Error.ID != id) {
			t.Fatal("v1 conflict code changed")
		}
		return out.Error.ID
	}
	second := post(tokens[0], input, 200, "")
	if second == first.RequestID || post(tokens[1], input, 409, "request_exists") != second {
		t.Fatal("rotation broke replay")
	}
	input.MaxCompletionTokens++
	if post(tokens[1], input, 409, "idempotency_conflict") == second {
		t.Fatal("body conflict exposed a recovery pointer")
	}
	if upstream.Received() != 2 {
		t.Fatal("wrong number of physical sends")
	}
	f.assert(t, `SELECT (SELECT count(*) FROM gateway_requests)=2 AND (SELECT count(*) FROM attempts)=2
        AND (SELECT count(*) FROM budget_postings)=10
        AND (SELECT count(*) FROM budget_accounts WHERE task_id IS NOT NULL AND held_nanos=0 AND spent_nanos=18000)=1 AND NOT EXISTS(SELECT FROM retail_holds)
        AND (SELECT count(*) FROM budget_accounts WHERE held_nanos=0 AND spent_nanos=36000)=2`)
	upgraded.Store(false)
	rollback, err := original.GetRequest(f.ctx, second)
	check(t, err)
	if rollback.RequestID != second || len(rollback.Attempts) != 1 || upstream.Received() != 2 {
		t.Fatal("rollback reader")
	}
	check(t, migrate.Upgrade(f.ctx, f.db, f.schema, migrate.Options{CaptureDelta: true}))
	f.assert(t, `SELECT count(*)=2 AND bool_and(origin='legacy_internal') AND NOT EXISTS (SELECT FROM journal_lines) FROM request_origins`)
	f.reconcile(t)

	// The unwrapped v1 handler can still write after rollback. Capture that
	// delta explicitly, then recover through the upgraded handler without a resend.
	t.Run("V61_RollbackWrite", func(t *testing.T) {
		input.MaxCompletionTokens = 8
		write, err := original.PrepareChat("", "", input)
		check(t, err)
		saved := write.Checkpoint()
		result, err := write.Do(f.ctx)
		check(t, err)
		if result.Protocol != protocol || !result.CanContinue() || result.RequestID == "" || upstream.Received() != 3 {
			t.Fatal("v1 rollback write")
		}
		before, err := original.GetRequest(f.ctx, result.RequestID)
		check(t, err)
		if len(before.Attempts) != 1 || before.Attempts[0].AttemptID == "" {
			t.Fatal("missing rollback attempt")
		}
		err = migrate.Upgrade(f.ctx, f.db, f.schema, migrate.Options{})
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != "23514" || pg.ConstraintName != "capture_required" {
			t.Fatal("unclassified rollback delta was not blocked")
		}
		check(t, migrate.Upgrade(f.ctx, f.db, f.schema, migrate.Options{CaptureDelta: true}))
		f.upgrade(t)
		upgraded.Store(true)
		restored, err := original.Restore(saved, input)
		check(t, err)
		recovered, err := restored.Recover(f.ctx)
		if !errors.As(err, &api) || api.Status != 409 || api.Code != "request_exists" ||
			recovered.RequestID != result.RequestID || recovered.ResponseID == result.RequestID || recovered.ResponseID == "" {
			t.Fatal("rollback replay lost the original pointer")
		}
		after, err := rotated.GetRequest(f.ctx, recovered.RequestID)
		check(t, err)
		if after.RequestID != before.RequestID || len(after.Attempts) != 1 ||
			after.Attempts[0].AttemptID != before.Attempts[0].AttemptID || upstream.Received() != 3 {
			t.Fatal("rollback attempt changed or sent twice")
		}
		f.assert(t, `SELECT count(*)=3 AND bool_and(origin='legacy_internal')
 AND (SELECT count(*)=3 FROM gateway_requests)
 AND (SELECT count(*)=3 AND bool_and(billing_status='SETTLED' AND charged_nanos=18000) FROM attempts)
 AND (SELECT count(*)=14 FROM budget_postings)
 AND (SELECT count(*)=2 FROM budget_accounts WHERE task_id IS NULL AND held_nanos=0 AND spent_nanos=54000)
 AND (SELECT count(*)=1 FROM budget_accounts WHERE task_id IS NOT NULL AND held_nanos=0 AND spent_nanos=18000)
 AND NOT EXISTS(SELECT FROM retail_holds) AND NOT EXISTS(SELECT FROM journal_entries) FROM request_origins`)
		f.reconcile(t)
	})
}
