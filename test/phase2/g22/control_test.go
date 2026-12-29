package g22_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	app "github.com/luzhuzai/l-ai-gateway/internal/app/phase2"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	p "github.com/luzhuzai/l-ai-gateway/internal/ports/phase2"
)

func (f *fixture) rolePool(t *testing.T, role string) *pgxpool.Pool {
	cfg := f.config.Copy()
	cfg.MaxConns = 1
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, "SET ROLE "+f.schema+"_p2_"+role+";SET search_path TO "+f.schema+",pg_temp")
		return err
	}
	pool, err := pgxpool.NewWithConfig(f.ctx, cfg)
	check(t, err)
	t.Cleanup(pool.Close)
	return pool
}

func TestV62ConsoleIsolation(t *testing.T) {
	f := ledger(t)
	f.upgrade(t)
	f.exec(t, `INSERT INTO tenants VALUES($1,'one'),($2,'two')`, tenant, other)
	f.exec(t, `INSERT INTO projects(tenant_id,project_id,name,slug,environment)
 VALUES($1,$2,'visible','a','sandbox'),($1,$3,'hidden','b','sandbox'),($3,$4,'foreign','c','production')`, tenant, project, other, principal)
	f.exec(t, "INSERT INTO users(user_id,display_name) VALUES($1,'member')", principal)
	f.exec(t, "INSERT INTO tenant_memberships VALUES($1,$2),($3,$2)", tenant, principal, other)
	f.exec(t, `INSERT INTO role_bindings(tenant_id,project_id,user_id,role_id)
 VALUES($1,$2,$3,'Viewer'),($4,$3,$3,'Viewer')`, tenant, project, principal, other)
	for token, org := range map[string]string{"session-a": tenant, "session-b": other} {
		digest := sha256.Sum256([]byte(token))
		f.exec(t, `INSERT INTO sessions VALUES(gen_random_uuid(),$1,$2,1,$3,2,$1,now()+interval '1 hour',NULL)`, digest[:], principal, org)
	}
	f.reject(t, "23503", "role_bindings_tenant_id_project_id_fkey", `INSERT INTO role_bindings VALUES($1,$2,$2,'Viewer')`, tenant, principal)
	pool := f.rolePool(t, "console")
	h, err := app.Build(app.Console, app.ProjectReader(pool, "https://console.invalid"))
	check(t, err)
	detail := "/console/v1/projects/"
	list := "/console/v1/tenants/" + tenant + "/projects"
	run := func(token, path, ver string, want int, visible string) {
		t.Helper()
		req := httptest.NewRequestWithContext(f.ctx, "GET", "https://console.invalid"+path, nil)
		req.AddCookie(&http.Cookie{Name: "__Host-lai-console", Value: token})
		req.Header.Set("X-Context-Version", ver)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		var response map[string]any
		check(t, json.Unmarshal(w.Body.Bytes(), &response))
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Request-Id") == "" {
			t.Fatalf("got %d want %d", w.Code, want)
		}
		if want != 200 {
			e, ok := response["error"].(map[string]any)
			if !ok || len(response) != 1 || len(e) != 4 || e["request_id"] != w.Header().Get("X-Request-Id") ||
				want == 404 && e["code"] != "not_found" || strings.Contains(w.Body.String(), principal) {
				t.Fatal("unsafe refusal")
			}
			return
		}
		if path == list {
			rows := response["items"].([]any)
			if len(rows) != 1 || rows[0].(map[string]any)["project_id"] != visible || len(rows[0].(map[string]any)) != 3 {
				t.Fatal("list scope")
			}
		} else if response["project_id"] != visible || len(response) != 3 || w.Header().Get("ETag") != `"1"` {
			t.Fatal("project scope")
		}
	}
	run("session-a", detail+project, "2", 200, project)
	run("session-a", detail+principal, "2", 404, "")
	run("session-a", detail+other, "2", 404, "")
	run("session-a", list, "2", 200, project)
	run("session-b", list, "2", 404, "")
	run("session-b", detail+principal, "2", 200, principal)
	run("session-a", detail+project, "1", 409, "")
	run("missing", detail+project, "2", 401, "")
	f.exec(t, "UPDATE role_bindings SET revoked_at=clock_timestamp()")
	run("session-a", detail+project, "2", 404, "")
	var clean bool
	check(t, pool.QueryRow(f.ctx, `SELECT NOT EXISTS(SELECT FROM console_context)
 AND NOT EXISTS(SELECT FROM console_projects) AND NOT has_table_privilege('credentials','SELECT')
 AND NOT has_table_privilege('gateway_requests','INSERT') AND NOT has_table_privilege('retail_holds','INSERT')
 AND NOT has_schema_privilege(current_schema(),'CREATE')`).Scan(&clean))
	if !clean || pool.Stat().NewConnsCount() != 1 {
		t.Fatal("connection or privilege leak")
	}
	f.assert(t, "SELECT NOT EXISTS(SELECT FROM attempts) AND NOT EXISTS(SELECT FROM retail_holds) AND NOT EXISTS(SELECT FROM journal_entries)")
}

// Drive the actual guard with the resolved OpenAPI parameters. Only the
// permission decision and the final business handler are test doubles.
func TestV63Schemas(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, "ruby", "contracts.rb").CombinedOutput()
	if err != nil {
		t.Fatalf("contract vectors: %s", b)
	}
	var routes []struct {
		Method, Path, Permission string
		Context                  bool
	}
	check(t, json.Unmarshal(b, &routes))
	const origin = "https://console.invalid"
	module := app.Module{Version: app.Version}
	tenantOps := 0
	for _, op := range routes {
		if op.Context {
			tenantOps++
		}
		module.Routes = append(module.Routes, app.RouteSpec{
			Domain: app.Console, Method: op.Method, Path: op.Path, Permission: op.Permission,
			Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }),
		})
	}
	h, err := app.Build(app.Console, app.Config{
		Origin: origin, Slots: app.Slots{Identity: func() (app.Module, error) { return module, nil }},
		Authorize: func(*http.Request, app.RouteSpec) (app.Access, string) {
			return app.Access{Scope: p.Scope{TenantID: tenant, ProjectID: project, ActorID: principal, ContextVersion: 2},
				CSRF: sha256.Sum256([]byte("fixture"))}, ""
		},
	})
	check(t, err)
	paths := strings.NewReplacer("{tenant_id}", tenant, "{project_id}", project, "{order_id}", other, "{key_id}", other)
	for _, op := range routes {
		for _, version := range []string{"", "1", "2"} {
			req := httptest.NewRequestWithContext(ctx, op.Method, origin+paths.Replace(op.Path), nil)
			req.AddCookie(&http.Cookie{Name: "__Host-lai-console", Value: "fixture"})
			req.Header.Set("Origin", origin)
			req.Header.Set("X-CSRF-Token", "fixture")
			req.Header.Set("If-Match", `"1"`)
			req.Header.Set("Idempotency-Key", "fixture")
			if version != "" {
				req.Header.Set("X-Context-Version", version)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			want := 204
			if op.Context && version != "2" {
				want = 409
			}
			if w.Code != want || want == 409 && !strings.Contains(w.Body.String(), `"code":"context_changed"`) {
				t.Errorf("%s %s version=%q: got %d, contract expects %d", op.Method, op.Path, version, w.Code, want)
			}
		}
	}
	if len(routes) != 22 || tenantOps != 16 {
		t.Fatalf("console operations=%d with context=%d", len(routes), tenantOps)
	}
}

func TestV63Registration(t *testing.T) {
	route := app.RouteSpec{Method: "POST", Path: "/ops/v1/routing-plans/{plan_id}/publish", Domain: app.Ops, Permission: "routing.publish", Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.Cookies()) != 0 || r.Header.Get("X-CSRF-Token") != "" {
			t.Error("auth leaked")
		}
		w.WriteHeader(202)
	})}
	config := app.Config{Origin: "https://ops.invalid"}
	module := app.Module{Version: app.Version, Routes: []app.RouteSpec{route}}
	config.Slots.Catalog = func() (app.Module, error) { return module, nil }
	invalid := func() {
		t.Helper()
		if _, err := app.Build(app.Ops, config); !errors.Is(err, app.ErrConfiguration) {
			t.Fatal("invalid module accepted")
		}
	}
	invalid()
	elevated := false
	config.Authorize = func(*http.Request, app.RouteSpec) (app.Access, string) {
		return app.Access{Scope: p.Scope{ActorID: "ops"}, CSRF: sha256.Sum256([]byte("synthetic")), Approved: true, Elevated: elevated}, ""
	}
	module.Version = "unknown"
	invalid()
	module.Version = app.Version
	for _, path := range []string{route.Path, strings.Replace(route.Path, "plan_id", "other", 1), "/v1/chat/completions", "/console/v1/me", "/ops/v1/{all...}"} {
		r := route
		r.Path = path
		module.Routes = []app.RouteSpec{route, r}
		invalid()
	}
	module.Routes = []app.RouteSpec{route}
	config.Slots.Billing = &app.BillingDependencies{}
	invalid()
	config.Slots.Billing = nil
	h, err := app.Build(app.Ops, config)
	check(t, err)
	run := func(cookie, origin, csrf, tag string, want int) {
		t.Helper()
		r := httptest.NewRequest("POST", config.Origin+"/ops/v1/routing-plans/"+project+"/publish", nil)
		r.AddCookie(&http.Cookie{Name: "__Host-lai-" + cookie, Value: "test"})
		r.Header.Set("Origin", origin)
		r.Header.Set("X-CSRF-Token", csrf)
		r.Header.Set("If-Match", tag)
		r.Header.Set("Idempotency-Key", "test")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("write guard %d want %d", w.Code, want)
		}
	}
	run("console", config.Origin, "synthetic", `"1"`, 401)
	run("ops", "https://wrong.invalid", "synthetic", `"1"`, 403)
	run("ops", config.Origin, "wrong", `"1"`, 403)
	run("ops", config.Origin, "synthetic", `"1"`, 403)
	elevated = true
	run("ops", config.Origin, "synthetic", "*", 412)
	run("ops", config.Origin, "synthetic", `"1"`, 202)
	if p.ChatRejection(p.ErrQuoteChanged) != domain.Forbidden || p.ChatRejection(domain.IdempotencyConflict) != domain.IdempotencyConflict ||
		p.ChatRejection(errors.Join(p.ErrQuoteChanged, io.EOF)) == domain.Forbidden {
		t.Fatal("v1 error mapping")
	}
}

type vector struct {
	calls          string
	fail, conflict bool
}

const payload = "  { \"id\":1 }\r\n"

func (v *vector) Verify(_ context.Context, m app.Merchant, h http.Header, b []byte) (app.Notice, error) {
	v.calls += "V"
	if string(b) != payload || h.Get("X-Test") != "signed" {
		return app.Notice{}, io.ErrUnexpectedEOF
	}
	if v.conflict {
		m.Ref = "unexpected"
	}
	return app.Notice{Merchant: m, TransactionID: "fixture", TradeNo: "ref", Currency: "CNY", AmountMinor: 1, State: "confirmed"}, nil
}
func (v *vector) Store(_ context.Context, _ app.Notice, d [32]byte) error {
	v.calls += "S"
	if d != sha256.Sum256([]byte(payload)) || v.fail {
		return io.ErrShortWrite
	}
	return nil
}
func (v *vector) Acknowledge(w http.ResponseWriter) { v.calls += "A"; w.WriteHeader(204) }
func TestV63CallbackBoundary(t *testing.T) {
	v := &vector{}
	h, err := app.Callbacks([]app.Channel{{Merchant: app.Merchant{Environment: "sandbox", Channel: "wechat", Ref: "test", App: "fixture"}, Verifier: v}}, v, int64(len(payload)))
	check(t, err)
	run := func(data, want string, status int) {
		t.Helper()
		v.calls = ""
		r := httptest.NewRequest("POST", "https://local.invalid/callbacks/v1/payments/wechat/test", strings.NewReader(data))
		r.Header.Set("X-Test", "signed")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status || v.calls != want {
			t.Fatal("raw verification / durable acknowledgment order")
		}
	}
	run(payload+" ", "", 400)
	run(strings.TrimSpace(payload), "V", 400)
	v.conflict = true
	run(payload, "V", 400)
	v.conflict = false
	v.fail = true
	run(payload, "VS", 503)
	v.fail = false
	run(payload, "VSA", 204)
}

func TestV61RollbackSwitch(t *testing.T) {
	f := ledger(t)
	f.upgrade(t)
	f.exec(t, `INSERT INTO tenants VALUES($1,'one'),($2,'two')`, tenant, other)
	pool := f.rolePool(t, "billing")
	read := func(org p.TenantID, env string, min int64, want bool) {
		t.Helper()
		tx, err := pool.Begin(f.ctx)
		check(t, err)
		defer tx.Rollback(f.ctx)
		got, err := app.Enabled(f.ctx, p.Borrow(tx), org, env, "commercial", min)
		check(t, err)
		if got != want {
			t.Fatal("switch leaked or rolled back")
		}
	}
	write := func(rev int, enabled, valid bool) {
		t.Helper()
		f.exec(t, `WITH approval AS (INSERT INTO approvals
    SELECT gen_random_uuid(),$1::uuid,gen_random_uuid(),gen_random_uuid(),'feature.enable','sandbox/commercial',
      $2::bigint,sha256(convert_to($1::uuid::text||'/sandbox/commercial/'||$2::bigint::text||'/on','UTF8')),
      now()+interval '1 hour',CASE WHEN $4 THEN now() END RETURNING approval_id)
    INSERT INTO feature_revisions SELECT 'sandbox',$1,'commercial',$2,$3,approval_id FROM approval`, tenant, rev, enabled, valid)
	}
	read(tenant, "sandbox", 1, false)
	write(1, true, true)
	read(tenant, "sandbox", 1, true)
	read(tenant, "sandbox", 2, false)
	read(other, "sandbox", 1, false)
	read(tenant, "production", 1, false)
	write(3, false, true)
	write(2, true, true)
	read(tenant, "sandbox", 1, false)
	write(4, true, false)
	read(tenant, "sandbox", 1, false)
	f.reject(t, "23514", "immutable_record", "DELETE FROM feature_revisions")
}

func showcaseFixture(t *testing.T, slug string) (*fixture, http.Handler) {
	t.Helper()
	f := ledger(t)
	f.upgrade(t)
	f.exec(t, "INSERT INTO tenants VALUES($1,'private')", tenant)
	f.exec(t, `INSERT INTO projects(tenant_id,project_id,name,slug,environment) VALUES($1,$2,'private','demo','sandbox')`, tenant, project)
	f.exec(t, "INSERT INTO public_slugs VALUES($1,$2,$3)", slug, tenant, project)
	h, err := app.Build(app.Public, app.Config{Slots: app.Slots{Portal: app.PublicReader(f.rolePool(t, "public"))}})
	check(t, err)
	return f, h
}

func TestV62PublicProjection(t *testing.T) {
	f, h := showcaseFixture(t, "demo")
	f.exec(t, `INSERT INTO public_revisions VALUES($1,$2,1,'demo','title','visible text','logo','docs','{chat}',sha256('fixture'))`, tenant, project)
	read := func(want int) {
		t.Helper()
		r := httptest.NewRequest("GET", "https://public.invalid/public/v1/showcase/demo", nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("visibility failed")
		}
		if want == 200 {
			var v map[string]any
			check(t, json.Unmarshal(w.Body.Bytes(), &v))
			if len(v) != 6 || strings.Contains(w.Body.String(), "private") {
				t.Fatal("private fields")
			}
			for _, k := range []string{"slug", "title", "summary", "logo_asset", "docs_slug", "model_aliases"} {
				if v[k] == nil {
					t.Fatal("missing projection field")
				}
			}
		}
	}
	read(404)
	f.exec(t, "UPDATE projects SET published_revision=1")
	read(200)
	f.exec(t, "UPDATE projects SET published_revision=NULL,revision=revision+1")
	read(404)
	f.reject(t, "23514", "immutable_record", "UPDATE public_revisions SET title='replacement'")
}

func TestV62ShowcaseBounds(t *testing.T) {
	slug := strings.Repeat("a", 64)
	f, h := showcaseFixture(t, slug)
	title, summary := strings.Repeat("界", 80), strings.Repeat("文", 500)
	logo := strings.Repeat("A", 64)
	models := []string{logo, slug}
	for i := 2; i < 100; i++ {
		models = append(models, "model_"+strconv.Itoa(i))
	}
	const insert = `INSERT INTO public_revisions VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,sha256('fixture'))`
	for i, tc := range []struct {
		name, title, summary, logo, docs string
		aliases                          []string
		invalid                          string
	}{
		{"maxima", title, summary, logo, slug, models, ""},
		{"minima", "a", "b", "_", "c", []string{}, ""},
		{"empty_title", "", "b", "a", "c", models, "title"},
		{"long_title", title + "a", "b", "a", "c", models, "title"},
		{"empty_summary", "a", "", "a", "c", models, "summary"},
		{"long_summary", "a", summary + "b", "a", "c", models, "summary"},
		{"markup", "a", "<b>", "a", "c", models, "summary"},
		{"long_logo", "a", "b", logo + "a", "c", models, "logo_asset"},
		{"long_docs", "a", "b", "a", slug + "c", models, "docs_slug"},
		{"duplicate", "a", "b", "a", "c", []string{"chat", "other", "chat"}, "model_aliases"},
		{"too_many", "a", "b", "a", "c", append(models, "last"), "model_aliases"},
		{"long_alias", "a", "b", "a", "c", []string{logo + "a"}, "model_aliases"},
		{"empty_alias", "a", "b", "a", "c", []string{""}, "model_aliases"},
		{"comma", "a", "b", "a", "c", []string{"chat,other"}, "model_aliases"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := []any{tenant, project, i + 1, slug, tc.title, tc.summary, tc.logo, tc.docs, tc.aliases}
			if tc.invalid != "" {
				f.reject(t, "23514", "public_revisions_"+tc.invalid+"_check", insert, args...)
				return
			}
			f.exec(t, insert, args...)
			f.exec(t, "UPDATE projects SET published_revision=$1", i+1)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequestWithContext(f.ctx, "GET", "https://public.invalid/public/v1/showcase/"+slug, nil))
			var got struct {
				Slug, Title, Summary string
				Logo                 string   `json:"logo_asset"`
				Docs                 string   `json:"docs_slug"`
				Models               []string `json:"model_aliases"`
			}
			check(t, json.Unmarshal(w.Body.Bytes(), &got))
			if w.Code != 200 || got.Slug != slug || got.Title != tc.title || got.Summary != tc.summary ||
				got.Logo != tc.logo || got.Docs != tc.docs || got.Models == nil || !slices.Equal(got.Models, tc.aliases) {
				t.Fatal("valid public projection changed")
			}
		})
	}
	// A SQL array can represent shapes and elements outside the JSON schema.
	for _, aliases := range []string{"ARRAY['ok',NULL]", "ARRAY[['a','b']]"} {
		f.reject(t, "23514", "public_revisions_model_aliases_check", strings.Replace(insert, "$9", aliases, 1),
			tenant, project, 100, slug, "a", "b", "a", "c")
	}
	f.assert(t, "SELECT count(*)=2 FROM public_revisions")
}

func TestV62ShowcaseReadGuard(t *testing.T) {
	f, h := showcaseFixture(t, "demo")
	// Simulate pre-constraint data in this fixture only. Keep the production
	// view and restricted role so an invalid row really reaches PublicReader.
	f.exec(t, `ALTER TABLE public_revisions DROP CONSTRAINT public_revisions_title_check,
		DROP CONSTRAINT public_revisions_model_aliases_check`)
	f.exec(t, `INSERT INTO public_revisions VALUES
		($1,$2,1,'demo',repeat('x',81),'private','logo','docs','{chat}',sha256('fixture')),
		($1,$2,2,'demo','title','private','logo','docs','{chat,chat}',sha256('fixture'))`, tenant, project)
	for _, revision := range []int{1, 2} {
		f.exec(t, "UPDATE projects SET published_revision=$1", revision)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequestWithContext(f.ctx, "GET", "https://public.invalid/public/v1/showcase/demo", nil))
		if w.Code != 503 || w.Header().Get("Cache-Control") != "no-store" ||
			!strings.Contains(w.Body.String(), `"code":"unavailable"`) || strings.Contains(w.Body.String(), "private") {
			t.Errorf("invalid revision %d returned HTTP %d", revision, w.Code)
		}
	}
}
