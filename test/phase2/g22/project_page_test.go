package g22_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	app "github.com/luzhuzai/l-ai-gateway/internal/app/phase2"
)

func TestV62ProjectPages(t *testing.T) {
	f := ledger(t)
	f.upgrade(t)
	f.exec(t, "INSERT INTO tenants VALUES($1,'one'),($2,'two')", tenant, other)
	f.exec(t, "INSERT INTO users(user_id,display_name) VALUES($1,'owner'),($2,'member')", principal, project)
	f.exec(t, `INSERT INTO tenant_memberships SELECT tenant_id,user_id FROM tenants CROSS JOIN users;
 INSERT INTO role_bindings(tenant_id,user_id,role_id) SELECT tenant_id,user_id,'Owner' FROM tenant_memberships;`)
	f.exec(t, `INSERT INTO projects(tenant_id,project_id,name,slug,environment)
 SELECT $1,gen_random_uuid(),'name'||i,'p'||i,'sandbox' FROM generate_series(1,201) s(i)`, tenant)
	var ids []string
	check(t, f.db.QueryRow(f.ctx, `SELECT array_agg(project_id::text ORDER BY project_id) FROM projects`).Scan(&ids))
	for token, user := range map[string]string{"first": principal, "second": principal, "member": project} {
		digest := sha256.Sum256([]byte(token))
		f.exec(t, `INSERT INTO sessions VALUES(gen_random_uuid(),$1,$2,1,$3,1,$1,now()+interval '1 hour',NULL)`, digest[:], user, tenant)
	}
	pool := f.rolePool(t, "console")
	const origin = "https://console.invalid"
	h, err := app.Build(app.Console, app.ProjectReader(pool, origin))
	check(t, err)
	const list = "/console/v1/tenants/" + tenant + "/projects"
	getPage := func(t *testing.T, handler http.Handler, path, token, version string, want int) ([]string, string) {
		t.Helper()
		r := httptest.NewRequestWithContext(f.ctx, "GET", origin+path, nil)
		r.AddCookie(&http.Cookie{Name: "__Host-lai-console", Value: token})
		r.Header.Set("X-Context-Version", version)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Request-Id") == "" {
			t.Fatalf("got %d want %d, check response headers", w.Code, want)
		}
		if want != 200 {
			var e struct {
				Error struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			check(t, json.Unmarshal(w.Body.Bytes(), &e))
			if e.Error.Code != map[int]string{400: "invalid_request", 401: "session_expired", 404: "not_found", 409: "context_changed"}[want] ||
				strings.Contains(w.Body.String(), "items") || strings.Contains(w.Body.String(), "cursor") {
				t.Fatal("unexpected refusal")
			}
			return nil, ""
		}
		var page struct {
			Items []struct {
				ID string `json:"project_id"`
			} `json:"items"`
			More *bool  `json:"has_more"`
			Next string `json:"next_cursor"`
		}
		check(t, json.Unmarshal(w.Body.Bytes(), &page))
		if page.Items == nil || page.More == nil || *page.More != (page.Next != "") || len(page.Next) > 512 ||
			(*page.More && len(page.Items) != 100) || (!*page.More && strings.Contains(w.Body.String(), `"next_cursor"`)) {
			t.Fatal("inconsistent or missing project continuation")
		}
		var result []string
		for _, p := range page.Items {
			result = append(result, p.ID)
		}
		return result, page.Next
	}
	get := func(path, token, version string, want int) ([]string, string) {
		t.Helper()
		return getPage(t, h, path, token, version, want)
	}
	first, c1 := get(list, "first", "1", 200)
	page2 := list + "?cursor=" + url.QueryEscape(c1)
	second, c2 := get(page2, "first", "1", 200)
	page3 := list + "?cursor=" + url.QueryEscape(c2)
	last, end := get(page3, "first", "1", 200)
	if len(first) != 100 || len(second) != 100 || len(last) != 1 || end != "" || !slices.Equal(slices.Concat(first, second, last), ids) {
		t.Fatal("project pages skipped, repeated or reordered rows")
	}
	get(page2, "first", "2", 409)
	get(page2, "second", "1", 400)
	get(page2, "member", "1", 400)
	get(page2, "missing", "1", 401)
	get(strings.Replace(page2, tenant, other, 1), "first", "1", 404)
	get("/console/v1/projects/"+ids[0]+"?cursor="+url.QueryEscape(c1), "first", "1", 400)
	tampered, err := base64.RawURLEncoding.DecodeString(c1)
	check(t, err)
	// Replace the boundary UUID with another visible UUID, retaining the tag.
	copy(tampered, ids[150])
	for _, suffix := range []string{"cursor=", "cursor=%zz", "cursor=x", "cursor=" + strings.Repeat("x", 513),
		"cursor=" + base64.RawURLEncoding.EncodeToString(tampered), "cursor=" + url.QueryEscape(c1) + "&cursor=" + url.QueryEscape(c2),
		"cursor=" + url.QueryEscape(c1) + "&sort=name"} {
		get(list+"?"+suffix, "first", "1", 400)
	}
	t.Run("replicas", func(t *testing.T) {
		if _, err := app.Build(app.Console, app.ProjectReaderWithCursorKey(pool, origin, [32]byte{})); err != app.ErrConfiguration {
			t.Fatal("empty cursor key must fail registration")
		}
		reader := func(key [32]byte) http.Handler {
			t.Helper()
			replica, err := app.Build(app.Console, app.ProjectReaderWithCursorKey(pool, origin, key))
			check(t, err)
			return replica
		}
		key := sha256.Sum256([]byte("test-replicas"))
		_, cursor := getPage(t, reader(key), list, "first", "1", 200)
		path := list + "?cursor=" + url.QueryEscape(cursor)
		rows, _ := getPage(t, reader(key), path, "first", "1", 200)
		if !slices.Equal(rows, second) {
			t.Fatal("replica resumed at the wrong project")
		}
		getPage(t, reader(sha256.Sum256([]byte("test-rotation"))), path, "first", "1", 400)
	})
	// Archive both the boundary and the very last project between reads.
	// Keyset paging still finds all 100 remaining rows and no phantom next page.
	f.exec(t, "UPDATE projects SET archived_at=now() WHERE project_id IN ($1,$2)", ids[99], ids[200])
	rows, end := get(page2, "first", "1", 200)
	if !slices.Equal(rows, ids[100:200]) || end != "" {
		t.Fatal("lost boundary or spurious continuation")
	}
	f.exec(t, "UPDATE role_bindings SET revoked_at=now() WHERE user_id=$1", principal)
	rows, end = get(page2, "first", "1", 200)
	if len(rows) != 0 || end != "" {
		t.Fatal("cursor retained revoked project access")
	}
	digest := sha256.Sum256([]byte("first"))
	f.exec(t, "UPDATE sessions SET active_tenant_id=$1,context_version=2 WHERE token_digest=$2", other, digest[:])
	get(page2, "first", "1", 409)
	get(strings.Replace(page2, tenant, other, 1), "first", "2", 400)
	f.exec(t, "UPDATE sessions SET active_tenant_id=$1,context_version=3 WHERE token_digest=$2", tenant, digest[:])
	get(page2, "first", "3", 400)
	f.exec(t, "UPDATE sessions SET revoked_at=now() WHERE token_digest=$1", digest[:])
	get(page2, "first", "3", 401)
	if pool.Stat().NewConnsCount() != 1 {
		t.Fatal("expected one reused console connection")
	}
}
