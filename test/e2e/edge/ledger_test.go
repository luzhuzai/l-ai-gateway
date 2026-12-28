package edge_test

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/luzhuzai/LQUIC/http3"
	"github.com/luzhuzai/l-ai-gateway/internal/access/h3"
	"github.com/luzhuzai/l-ai-gateway/internal/app"
	"github.com/luzhuzai/l-ai-gateway/internal/auth"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
	"github.com/luzhuzai/l-ai-gateway/internal/testclock"
	"github.com/luzhuzai/l-ai-gateway/internal/testprovider"
)

func file(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("../../..", path))
	check(t, err)
	return string(b)
}

// One private schema and NOLOGIN runtime role per path. Admin only provisions
// the fixture and reads evidence, never handles gateway traffic.
func database(t *testing.T, ctx context.Context) (*pgx.Conn, *pgxpool.Pool) {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(os.Getenv("TEST_DATABASE_URL"))
	local := func(host string) bool { return host == "127.0.0.1" || host == "::1" || filepath.IsAbs(host) }
	if err != nil || cfg.ConnConfig.Database != "gateway_ledger_test" || !local(cfg.ConnConfig.Host) {
		t.Fatal("require local gateway_ledger_test")
	}
	for _, alt := range cfg.ConnConfig.Fallbacks {
		if !local(alt.Host) {
			t.Fatal("non-local database fallback")
		}
	}
	cfg.ConnConfig.ConnectTimeout = 3 * time.Second
	db, err := pgx.ConnectConfig(ctx, cfg.ConnConfig.Copy())
	if err != nil {
		t.Fatal("isolated PG connection failed")
	}
	var suffix [8]byte
	rand.Read(suffix[:])
	schema := "g18_" + hex.EncodeToString(suffix[:])
	role := schema + "_app"
	var created, granted bool
	t.Cleanup(func() {
		c, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		defer db.Close(c)
		if db.PgConn().TxStatus() != 'I' {
			_, _ = db.Exec(c, "ROLLBACK")
		}
		if created {
			if _, err := db.Exec(c, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
				t.Error(err)
			}
		}
		if granted {
			if _, err := db.Exec(c, "DROP ROLE "+role); err != nil {
				t.Error(err)
			}
		}
	})
	if !strings.HasPrefix(db.PgConn().ParameterStatus("server_version"), "16.") {
		t.Fatal("need PG16")
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		_, err := db.Exec(ctx, sql, args...)
		check(t, err)
	}
	exec("CREATE SCHEMA " + schema)
	created = true
	exec("CREATE ROLE " + role + " NOLOGIN")
	granted = true
	exec("SET search_path TO " + schema)
	exec(file(t, "migrations/001_ledger.sql"))
	exec(file(t, "migrations/002_ledger_guards.sql"))
	exec("GRANT USAGE ON SCHEMA " + schema + " TO " + role)
	exec(strings.ReplaceAll(file(t, "migrations/runtime.sql"), `:"ledger_role"`, role))
	exec(`INSERT INTO budget_accounts(account_id,tenant_id,project_id,limit_nanos)
 VALUES($1,$1,NULL,66000),($2,$1,$2,66000)`, tenant, project)
	cfg.ConnConfig.RuntimeParams["role"] = role
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	check(t, err)
	t.Cleanup(pool.Close)
	return db, pool
}

type fixture struct {
	*lab
	db             *pgx.Conn
	up             *testprovider.Server
	owner, foreign string
	handler        http.Handler
	ended          chan testprovider.Evidence
	returned       chan error
}

func setup(t *testing.T, edge, pause bool) *fixture {
	t.Helper()
	f := &fixture{lab: newLab(t), ended: make(chan testprovider.Evidence, 2), returned: make(chan error, 2)}
	db, pool := database(t, f.ctx)
	f.db = db
	scenario := testprovider.Config{Seed: 31, Events: 2, Framing: "split", Observe: func(e testprovider.Evidence) {
		if e.Outcome != "received" {
			select {
			case f.ended <- e:
			default:
				t.Error("unexpected extra dispatch")
			}
		}
	}}
	if pause {
		scenario.Interval = time.Hour
		scenario.Clock = testclock.New(time.Unix(100, 0))
	}
	up, err := testprovider.Start(scenario)
	check(t, err)
	t.Cleanup(func() { check(t, up.Close()) })
	f.up = up
	cfg := app.Config{Authority: authority, HMACKey: make([]byte, 32), FixtureEvents: 2, UpstreamKey: "fixture-only", UpstreamAddr: strings.TrimPrefix(up.URL, "http://")}
	rand.Read(cfg.HMACKey)
	issue := func(prefix string, id domain.TenantID) string {
		token, err := auth.Issue(prefix)
		check(t, err)
		sum := sha256.Sum256([]byte(token))
		cfg.Keys = append(cfg.Keys, app.Grant{Prefix: prefix, Digest: sum[:], Principal: domain.Principal{Tenant: id, Project: project, ID: subject}, ReadRequests: true, ExpiresAt: time.Now().Add(time.Hour)})
		return token
	}
	f.owner = issue("edge-owner", tenant)
	f.foreign = issue("edge-foreign", other)
	handler, release, err := app.NewTaskHandler(f.ctx, cfg, pool, nil)
	check(t, err)
	t.Cleanup(release)
	f.handler = handler
	f.start(t, edge, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w, r)
		if pause && r.Method == "POST" {
			select {
			case f.returned <- r.Context().Err():
			default:
				t.Error("extra handler return")
			}
		}
	}))
	return f
}

func (f *fixture) audit(t *testing.T, cancelled bool) {
	t.Helper()
	held, spent, status, billing := 0, 18000, "SUCCEEDED", "SETTLED"
	if cancelled {
		held, spent, status, billing = 66000, 0, "CANCELLED", "PENDING"
	}
	count := func(want int, sql string, args ...any) {
		t.Helper()
		var got int
		check(t, f.db.QueryRow(f.ctx, sql, args...).Scan(&got))
		if got != want {
			t.Fatalf("unexpected ledger count %d, want %d", got, want)
		}
	}
	if f.up.Received() != 1 {
		t.Fatalf("physical sends %d", f.up.Received())
	}
	count(1, "SELECT count(*) FROM gateway_requests")
	count(1, "SELECT count(*) FROM attempts")
	count(1, `SELECT count(*) FROM gateway_requests r JOIN attempts a USING(request_id)
 WHERE r.tenant_id=$1 AND r.project_id=$2 AND r.principal_id=$3 AND a.status=$4 AND r.status=a.status
 AND a.billing_status=$5 AND a.attempt_no=1 AND a.reserved_nanos=66000 AND a.charged_nanos=$6`, tenant, project, subject, status, billing, spent)
	if cancelled {
		count(1, `SELECT count(*) FROM attempts WHERE finish_meta @> '{"committed":true,"cancel_requested":true,"streamed":true}'`)
	}
	count(2, "SELECT count(*) FROM budget_accounts WHERE held_nanos=$1 AND spent_nanos=$2", held, spent)
	count(4, "SELECT count(*) FROM budget_postings")
	sets, err := f.db.PgConn().Exec(f.ctx, file(t, "contracts/reconcile.sql")).ReadAll()
	check(t, err)
	if len(sets) != 6 {
		t.Fatal("incomplete reconciliation")
	}
	for _, set := range sets[1:5] {
		if !set.CommandTag.Select() || len(set.Rows) != 0 {
			t.Fatal("reconciliation difference")
		}
	}
	t.Logf("physical=1 requests=1 attempts=1 %s held/parent=%d spent/parent=%d reconcile=[0 0 0 0]", billing, held, spent)
}

func withLedger(t *testing.T, name string, run func(*testing.T, bool)) {
	if os.Getenv("TEST_DATABASE_URL") == "" {
		if os.Getenv("G18_REQUIRED") != "" {
			t.Fatal("G18 requires isolated PostgreSQL 16 TEST_DATABASE_URL")
		}
		t.Log("PG/UDP NOT RUN: no TEST_DATABASE_URL")
		return
	}
	t.Run(name, func(t *testing.T) { paths(t, run) })
}

func crossEntrance(t *testing.T, edge bool) {
	f := setup(t, edge, false)
	front, inside := f.connect(t, f.target), f.connect(t, f.direct)
	udp, err := h3.New("127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{f.cert}}, f.handler, 16)
	check(t, err)
	serve(t, udp)
	quic := http3.NewTransport(&tls.Config{RootCAs: f.roots, ServerName: authority}, nil)
	t.Cleanup(func() { quic.Close() })
	call := func(tr http.RoundTripper, token, key, path string, status int, reason string) string {
		t.Helper()
		var body io.Reader
		if key != "" {
			body = strings.NewReader(input)
		}
		r := spoof(request(t, f.ctx, token, key, path, body))
		proto := "h2"
		if tr == quic {
			proto = "h3"
			r.URL.Host = udp.Addr().String()
			r.Host = authority
		}
		resp, err := tr.RoundTrip(r)
		check(t, err)
		defer resp.Body.Close()
		id := resp.Header.Get("X-Request-Id")
		if resp.TLS == nil || len(resp.TLS.VerifiedChains) == 0 || resp.TLS.NegotiatedProtocol != proto || int(proto[1]-'0') != resp.ProtoMajor ||
			resp.StatusCode != status || id == other || identity.UUID(id) == "" {
			t.Fatalf("want %s %d, got %s %d or invalid identity", proto, status, resp.Proto, resp.StatusCode)
		}
		if reason != "" {
			var v struct{ Error struct{ Code string } }
			check(t, json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&v))
			if v.Error.Code != reason {
				t.Fatalf("want rejection %s", reason)
			}
		} else if key == "" {
			var state struct {
				ID       string `json:"request_id"`
				Status   string
				Attempts []struct {
					Billing string `json:"billing_status"`
				}
			}
			check(t, json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&state))
			if path != "/gw/v1/requests/"+state.ID || state.Status != "SUCCEEDED" || len(state.Attempts) != 1 || state.Attempts[0].Billing != "SETTLED" {
				t.Fatal("unexpected lookup result")
			}
		}
		_, err = io.Copy(io.Discard, resp.Body)
		check(t, err)
		return id
	}
	id := call(front, f.owner, "bound", chat, 200, "")
	for _, tr := range []http.RoundTripper{inside, quic, front} {
		call(tr, "", "unauth", chat, 401, "unauthorized")
		call(tr, f.foreign, "", "/gw/v1/requests/"+id, 404, "not_found")
		call(tr, f.owner, "", "/gw/v1/requests/"+id, 200, "")
		call(tr, f.owner, "bound", chat, 409, "request_exists")
		call(tr, f.owner, "over", chat, 429, "budget_exceeded")
	}
	f.audit(t, false)
}

func streamCancel(t *testing.T, edge bool) {
	f := setup(t, edge, true)
	conn := f.connect(t, f.target)
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	resp := send(t, conn, spoof(request(t, ctx, f.owner, "cancel", chat, strings.NewReader(input))), 200)
	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	check(t, err)
	if resp.Header.Get("Content-Type") != "text/event-stream" || !strings.Contains(line, `"content":"1:`) {
		t.Fatal("missing first content")
	}
	select {
	case <-f.ended:
		t.Fatal("upstream already ended")
	default:
	}
	start := time.Now()
	cancel()
	resp.Body.Close()
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	select {
	case e := <-f.ended:
		if e.Outcome != "cancelled" || e.Sent != 1 || e.Number != 1 {
			t.Fatal("G03 did not observe one cancelled stream")
		}
		t.Logf("client reset to provider exit observation %s", time.Since(start))
	case <-deadline.C:
		t.Fatal("G03 did not observe cancellation")
	}
	select {
	case err := <-f.returned:
		if err != context.Canceled {
			t.Error("Go request did not observe cancellation")
		}
	case <-deadline.C:
		t.Fatal("Go handler did not exit")
	}
	f.audit(t, true)
}
