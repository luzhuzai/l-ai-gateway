package phase2

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
)

// Read-only contract projections. No project administration, key issuance,
// pricing, or provider discovery runs in these handlers.
type project struct {
	ID          string `json:"project_id"`
	Name        string `json:"name"`
	Environment string `json:"environment"`
	revision    int64
}

const projectPageSize = 100

type projectPage struct {
	Items         []project `json:"items"`
	HasMore       bool      `json:"has_more"`
	NextCursor    string    `json:"next_cursor,omitempty"`
	invalidCursor bool
}

// Only a canonical UUID is used as a bound query parameter. The cursor is
// authenticated against the session and scope returned by that same query.
func projectPosition(r *http.Request) (after, cursor string, ok bool) {
	raw := r.URL.RawQuery
	if raw == "" {
		return "", "", true
	}
	if r.PathValue("project_id") != "" || len(raw) > 512 {
		return "", "", false
	}
	q, err := url.ParseQuery(raw)
	if err != nil || len(q) != 1 || len(q["cursor"]) != 1 {
		return "", "", false
	}
	cursor = q.Get("cursor")
	const uuidLen = 36
	b, err := base64.RawURLEncoding.Strict().DecodeString(cursor)
	if err != nil || len(b) != uuidLen+sha256.Size {
		return "", "", false
	}
	after = string(b[:uuidLen])
	return after, cursor, identity.UUID(after) == after
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// ProjectReader requires the restricted console role. Transaction-local
// settings disappear even when the pool reuses exactly the same connection.
// Its random key lasts for this reader. Replicas should share a dedicated key.
func ProjectReader(pool *pgxpool.Pool, origin string) Config {
	var key [32]byte
	rand.Read(key[:])
	return ProjectReaderWithCursorKey(pool, origin, key)
}

// ProjectReaderWithCursorKey allows continuation across replicas and restarts.
// Rotating the key invalidates existing cursors without changing sessions.
func ProjectReaderWithCursorKey(pool *pgxpool.Pool, origin string, key [32]byte) Config {
	if pool == nil || key == [32]byte{} {
		return Config{Slots: Slots{Projects: func() (Module, error) { return Module{}, ErrConfiguration }}}
	}
	auth := func(r *http.Request, s RouteSpec) (Access, string) {
		if s.Permission != "projects.read" {
			return Access{}, "forbidden"
		}
		cookie, err := r.Cookie("__Host-lai-console")
		if err != nil || cookie.Value == "" {
			return Access{}, "session_expired"
		}
		digest := sha256.Sum256([]byte(cookie.Value))
		id := r.PathValue("project_id")
		if id != "" && identity.UUID(id) != id {
			return Access{}, "not_found"
		}
		after, cursor, ok := projectPosition(r)
		if !ok {
			return Access{}, "invalid_request"
		}
		ctx := r.Context()
		tx, err := pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
		if err != nil {
			return Access{}, "authorization_unavailable"
		}
		defer tx.Rollback(ctx)
		if _, err = tx.Exec(ctx, `SELECT set_config('lai.session',$1,true)`, hex.EncodeToString(digest[:])); err != nil {
			return Access{}, "authorization_unavailable"
		}
		rows, err := tx.Query(ctx, `SELECT c.user_id,c.tenant_id,c.context_version,
    coalesce(p.project_id::text,''),coalesce(p.name,''),coalesce(p.environment,''),coalesce(p.revision,0)
    FROM console_context c LEFT JOIN console_projects p
    ON (c.user_id,c.tenant_id,c.context_version)=(p.user_id,p.tenant_id,p.context_version)
    AND ($1::text='' OR p.project_id::text=$1)
    AND ($2::text='' OR p.project_id>nullif($2,'')::uuid)
    ORDER BY p.project_id LIMIT $3`, id, after, projectPageSize+1)
		if err != nil {
			return Access{}, "authorization_unavailable"
		}
		defer rows.Close()
		a := Access{projects: projectPage{Items: []project{}}}
		for rows.Next() {
			var v project
			if rows.Scan(&a.Scope.ActorID, &a.Scope.TenantID, &a.Scope.ContextVersion, &v.ID, &v.Name, &v.Environment, &v.revision) != nil {
				return Access{}, "authorization_unavailable"
			}
			if v.ID != "" {
				a.projects.Items = append(a.projects.Items, v)
			}
		}
		if rows.Err() != nil || tx.Commit(ctx) != nil {
			return Access{}, "authorization_unavailable"
		}
		if a.Scope.ActorID == "" {
			return Access{}, "session_expired"
		}
		if id != "" {
			if len(a.projects.Items) == 1 {
				a.Scope.ProjectID = domain.ProjectID(a.projects.Items[0].ID)
			}
			return a, ""
		}
		sign := func(last string) string {
			mac := hmac.New(sha256.New, key[:])
			mac.Write(digest[:])
			fmt.Fprintf(mac, "listTenantProjects/v1/project_id:asc/%s/%s/%s/%d/%s",
				origin, a.Scope.ActorID, a.Scope.TenantID, a.Scope.ContextVersion, last)
			return base64.RawURLEncoding.EncodeToString(mac.Sum([]byte(last)))
		}
		if cursor != "" && !hmac.Equal([]byte(cursor), []byte(sign(after))) {
			// Let the guard report a stale context or invisible tenant first.
			a.projects = projectPage{invalidCursor: true}
		} else if len(a.projects.Items) > projectPageSize {
			a.projects.Items = a.projects.Items[:projectPageSize]
			a.projects.HasMore = true
			a.projects.NextCursor = sign(a.projects.Items[projectPageSize-1].ID)
		}
		return a, ""
	}
	read := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a, _ := Authorized(r.Context())
		if r.PathValue("project_id") != "" {
			if len(a.projects.Items) != 1 {
				Reject(w, "not_found")
				return
			}
			w.Header().Set("ETag", strconv.Quote(strconv.FormatInt(a.projects.Items[0].revision, 10)))
			writeJSON(w, a.projects.Items[0])
			return
		}
		if a.projects.invalidCursor {
			Reject(w, "invalid_request")
			return
		}
		writeJSON(w, a.projects)
	})
	return Config{Origin: origin, Authorize: auth, Slots: Slots{Projects: func() (Module, error) {
		return Module{Version, []RouteSpec{
			{"GET", "/console/v1/projects/{project_id}", Console, "projects.read", read},
			{"GET", "/console/v1/tenants/{tenant_id}/projects", Console, "projects.read", read},
		}}, nil
	}}}
}

// ModelProjection consumes only the authenticated intersection supplied by
// the catalog. A credential prefix alone is never a grant.
func ModelProjection() (Module, error) {
	return Module{Version, []RouteSpec{{"GET", "/v1/models", Gateway, "models.read", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a, _ := Authorized(r.Context())
		data := make([]map[string]any, 0, len(a.Models))
		for _, id := range a.Models {
			data = append(data, map[string]any{"object": "model", "id": id, "capabilities": []string{"text"}})
		}
		writeJSON(w, map[string]any{"object": "list", "data": data})
	})}}}, nil
}

type showcase struct {
	Slug    string   `json:"slug"`
	Title   string   `json:"title"`
	Summary string   `json:"summary"`
	Logo    string   `json:"logo_asset"`
	Docs    string   `json:"docs_slug"`
	Models  []string `json:"model_aliases"`
}

var showcaseSlug = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)
var showcaseAlias = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

// Reject malformed stored projections before writing any fields. Truncating
// or deduplicating would change the exact revision approved for publication.
func (s showcase) valid() bool {
	if !showcaseSlug.MatchString(s.Slug) || !showcaseSlug.MatchString(s.Docs) || !showcaseAlias.MatchString(s.Logo) ||
		s.Title == "" || utf8.RuneCountInString(s.Title) > 80 || strings.ContainsAny(s.Title, "<>") ||
		s.Summary == "" || utf8.RuneCountInString(s.Summary) > 500 || strings.ContainsAny(s.Summary, "<>") ||
		s.Models == nil || len(s.Models) > 100 {
		return false
	}
	seen := make(map[string]bool, len(s.Models))
	for _, model := range s.Models {
		if seen[model] || !showcaseAlias.MatchString(model) {
			return false
		}
		seen[model] = true
	}
	return true
}

// PublicReader exposes only the six fields of the currently published revision.
// The public role cannot inspect the backing tables or a withdrawn revision.
func PublicReader(pool *pgxpool.Pool) Factory {
	return func() (Module, error) {
		if pool == nil {
			return Module{}, ErrConfiguration
		}
		read := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var item showcase
			err := pool.QueryRow(r.Context(), `SELECT slug,title,summary,logo_asset,docs_slug,model_aliases FROM showcase WHERE slug=$1`,
				r.PathValue("slug")).Scan(&item.Slug, &item.Title, &item.Summary, &item.Logo, &item.Docs, &item.Models)
			if err == pgx.ErrNoRows {
				Reject(w, "not_found")
				return
			}
			if err != nil || !item.valid() {
				Reject(w, "unavailable")
				return
			}
			writeJSON(w, item)
		})
		return Module{Version, []RouteSpec{{"GET", "/public/v1/showcase/{slug}", Public, "public.read", read}}}, nil
	}
}
