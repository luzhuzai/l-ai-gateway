package fallback_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/luzhuzai/l-ai-gateway/internal/app"
	"github.com/luzhuzai/l-ai-gateway/internal/auth"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/engine"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
	"github.com/luzhuzai/l-ai-gateway/internal/store"
	"github.com/luzhuzai/l-ai-gateway/internal/task"
)

var owner = domain.Principal{Tenant: "00000000-0000-4000-8000-000000000001", Project: "00000000-0000-4000-8000-000000000002", ID: "00000000-0000-4000-8000-000000000003"}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func file(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile("../../../" + path)
	check(t, err)
	return string(b)
}

type database struct {
	ctx   context.Context
	admin *pgx.Conn
	pool  *pgxpool.Pool
}

func (d *database) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	_, err := d.admin.Exec(d.ctx, sql, args...)
	check(t, err)
}
func (d *database) count(t *testing.T, want int, sql string, args ...any) {
	t.Helper()
	var n int
	check(t, d.admin.QueryRow(d.ctx, sql, args...).Scan(&n))
	if n != want {
		t.Fatalf("count=%d want %d in %s", n, want, sql)
	}
}

func (d *database) reconcile(t *testing.T) {
	t.Helper()
	sets, err := d.admin.PgConn().Exec(d.ctx, file(t, "contracts/reconcile.sql")).ReadAll()
	check(t, err)
	if len(sets) != 6 {
		t.Fatal("missing reconciliation")
	}
	for _, set := range sets[1:5] {
		if !set.CommandTag.Select() || len(set.Rows) != 0 {
			t.Fatal("ledger mismatch")
		}
	}
}

func isolated(t *testing.T) *database {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("PostgreSQL subtest requires local gateway_ledger_test")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	local := func(host string) bool { return filepath.IsAbs(host) || host == "127.0.0.1" || host == "::1" }
	if err != nil || cfg.ConnConfig.Database != "gateway_ledger_test" || !local(cfg.ConnConfig.Host) {
		t.Fatal("requires local gateway_ledger_test")
	}
	for _, alt := range cfg.ConnConfig.Fallbacks {
		if !local(alt.Host) {
			t.Fatal("non-local fallback")
		}
	}
	ctx, stop := context.WithTimeout(t.Context(), 20*time.Second)
	t.Cleanup(stop)
	cfg.ConnConfig.ConnectTimeout = 3 * time.Second
	admin, err := pgx.ConnectConfig(ctx, cfg.ConnConfig.Copy())
	if err != nil {
		t.Fatal("cannot open test database")
	}
	db := &database{ctx: ctx, admin: admin}
	var buf [8]byte
	rand.Read(buf[:])
	schema := "g12_" + hex.EncodeToString(buf[:])
	role := schema + "_app"
	var madeSchema, madeRole bool
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		defer admin.Close(c)
		if admin.PgConn().TxStatus() != 'I' {
			admin.Exec(c, "ROLLBACK")
		}
		if madeSchema {
			if _, err := admin.Exec(c, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
				t.Error(err)
			}
		}
		if madeRole {
			if _, err := admin.Exec(c, "DROP ROLE "+role); err != nil {
				t.Error(err)
			}
		}
	})
	db.count(t, 16, "SELECT current_setting('server_version_num')::int/10000")
	db.exec(t, "CREATE SCHEMA "+schema)
	madeSchema = true
	db.exec(t, "SET search_path TO "+schema)
	db.exec(t, "CREATE ROLE "+role+" NOLOGIN")
	madeRole = true
	for _, name := range []string{"001_ledger.sql", "002_ledger_guards.sql"} {
		db.exec(t, file(t, "migrations/"+name))
	}
	db.exec(t, "GRANT USAGE ON SCHEMA "+schema+" TO "+role)
	db.exec(t, strings.ReplaceAll(file(t, "migrations/runtime.sql"), `:"ledger_role"`, role))
	// G10 grants for this schema only.
	db.exec(t, "GRANT INSERT (task_id,tenant_id,project_id,principal_id,status,deadline_at,max_steps,max_parallel,max_attempts,created_at), UPDATE (status) ON tasks TO "+role)
	db.exec(t, "GRANT SELECT (tenant_id,project_id,principal_id,task_id,limit_nanos), INSERT (account_id,tenant_id,project_id,principal_id,task_id,limit_nanos) ON budget_accounts TO "+role)
	db.exec(t, "GRANT INSERT (event_id,request_id,event_kind,dedup_key,payload) ON outbox TO "+role)
	db.exec(t, `INSERT INTO budget_accounts(account_id,tenant_id,project_id,limit_nanos)
 VALUES($1,$1,NULL,1000000),($2,$1,$2,1000000)`, owner.Tenant, owner.Project)
	cfg.ConnConfig.RuntimeParams["role"] = role
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	cfg.MaxConns = 8
	db.pool, err = pgxpool.NewWithConfig(ctx, cfg)
	check(t, err)
	t.Cleanup(db.pool.Close)
	return db
}

type client struct {
	db     *database
	server *httptest.Server
	token  string
}

func handlerConfig(t *testing.T, f *fixture, policy string) (app.Config, string) {
	t.Helper()
	token, err := auth.Issue("g12")
	check(t, err)
	sum := sha256.Sum256([]byte(token))
	expiry := time.Now().Add(time.Hour)
	cfg := app.Config{Authority: "127.0.0.1", HMACKey: make([]byte, 32), FixtureEvents: 3,
		Keys:         []app.Grant{{Prefix: "g12", Digest: sum[:], Principal: owner, ExpiresAt: expiry, ReadRequests: true, ManageTasks: true, RequireTask: true}},
		UpstreamAddr: strings.TrimPrefix(f.a.URL, "http://"), UpstreamKey: "synthetic",
		Messages: &app.MessagesConfig{Tenant: owner.Tenant, Project: owner.Project, Policy: json.RawMessage(policy),
			Addr: strings.TrimPrefix(f.b.URL, "http://"), APIKey: "synthetic-b", ValidUntil: expiry}}
	rand.Read(cfg.HMACKey)
	return cfg, token
}

func TestSeparateListeners(t *testing.T) {
	d := isolated(t)
	f := start(t, nil)
	cfg, _ := handlerConfig(t, f, file(t, "testdata/anthropic/policy.json"))
	cfg.UpstreamAddr = "127.0.0.1:9000"
	cfg.Messages.Addr = "[::ffff:127.0.0.1]:9000"
	_, release, err := app.NewTaskHandler(d.ctx, cfg, d.pool, nil)
	if err == nil {
		release()
	}
	if !errors.Is(err, domain.InvalidRequest) {
		t.Fatal("allowed two provider credentials on the same listener")
	}
}

func (d *database) serve(t *testing.T, f *fixture, policy string) *client {
	cfg, token := handlerConfig(t, f, policy)
	h, release, err := app.NewTaskHandler(d.ctx, cfg, d.pool, map[domain.Principal]task.Policy{owner: {MaxBudget: 100000, MaxSteps: 1, MaxParallel: 1, MaxAttempts: 2, MaxActive: 1, CreatesPerMinute: 2}})
	check(t, err)
	t.Cleanup(release)
	s := httptest.NewUnstartedServer(h)
	s.EnableHTTP2 = true
	s.StartTLS()
	t.Cleanup(s.Close)
	return &client{db: d, server: s, token: token}
}

const step = "00000000-0000-4000-8000-000000000004"

func (c *client) call(t *testing.T, path, key, body, id string, want int) (string, string) {
	t.Helper()
	method := "POST"
	if key == "" {
		method = "GET"
	}
	r, err := http.NewRequestWithContext(c.db.ctx, method, c.server.URL+path, strings.NewReader(body))
	check(t, err)
	r.GetBody = nil
	r.Host = "127.0.0.1"
	r.Header.Set("Authorization", "Bearer "+c.token)
	if key != "" {
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Idempotency-Key", key)
	}
	if id != "" {
		r.Header.Set("X-Task-Id", id)
		r.Header.Set("X-Step-Id", step)
	}
	resp, err := c.server.Client().Do(r)
	check(t, err)
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	check(t, err)
	if resp.TLS == nil || resp.TLS.NegotiatedProtocol != "h2" || resp.StatusCode != want {
		t.Fatalf("%s got HTTP %d, want %d over h2", path, resp.StatusCode, want)
	}
	return identity.UUID(resp.Header.Get("X-Request-Id")), string(b)
}

func TestPostgres(t *testing.T) {
	for _, mode := range []string{"V34", "V34-json", "B-throttle", "B-overload", "B-interrupted", "B-no-usage",
		"V35-429", "V35-504", "stream-disconnect", "refusal", "budget", "task-limit", "region", "opt-out", "nonportable"} {
		t.Run(mode, func(t *testing.T) {
			db := isolated(t)
			policy := file(t, "testdata/anthropic/policy.json")
			var h http.HandlerFunc
			want, attempts, held, spent, first, second := 200, 1, 0, 0, int32(0), int32(0)
			budget, limit := 81000, 2
			status, billing := "FAILED", "RELEASED"
			reply := messages(t)
			text := `{"model":"chat-standard","messages":[{"role":"user","content":"synthetic"}],"max_completion_tokens":8,"stream":true}`
			var outputTokens string
			switch mode {
			case "V34":
				attempts, spent, second, status, outputTokens = 2, 72000, 1, "SUCCEEDED", "7"
			case "V34-json":
				attempts, spent, second, status, outputTokens = 2, 81000, 1, "SUCCEEDED", "8"
				reply = file(t, "testdata/anthropic/message.json")
				text = strings.Replace(text, `"stream":true`, `"stream":false`, 1)
			case "B-throttle", "B-overload", "B-interrupted", "B-no-usage":
				attempts, held, second, status = 2, 81000, 1, "UNKNOWN"
				fault := file(t, "testdata/anthropic/error.sse")
				switch mode {
				case "B-throttle":
					want, reply = 429, strings.Replace(fault, "overloaded_error", "rate_limit_error", 1)
				case "B-overload":
					want, reply = 503, fault
				case "B-interrupted":
					prefix, _, _ := strings.Cut(reply, "event: message_stop")
					reply, outputTokens = prefix+fault, "7"
				case "B-no-usage":
					reply = strings.Replace(reply, `,"usage":{"output_tokens":7}`, "", 1)
					status, outputTokens = "SUCCEEDED", "5"
				}
			case "nonportable":
				text = strings.Replace(text, `}]`, `},{"role":"system","content":"s"}]`, 1)
				want = 502
			case "region":
				policy = strings.Replace(policy, `"region":"lab","features"`, `"region":"denied","features"`, 1)
				want = 502
			case "opt-out":
				policy = strings.Replace(policy, `"cross_provider_opt_in": true`, `"cross_provider_opt_in": false`, 1)
				want = 502
			case "V35-504":
				first, held, status, billing, want = 1, 66000, "CANCELLED", "PENDING", 504
				h = func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(504) }
			case "refusal":
				first, held, status, billing, want = 1, 66000, "UNKNOWN", "PENDING", 502
				h = func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "text/event-stream")
					io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"refusal":"blocked"},"finish_reason":null}]}`+"\n\n")
				}
			case "V35-429", "stream-disconnect":
				first, held, status, billing = 1, 66000, "UNKNOWN", "PENDING"
				if mode == "V35-429" {
					want = 429
					h = func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(429) }
				} else {
					h = func(w http.ResponseWriter, r *http.Request) {
						w.Header().Set("Content-Type", "text/event-stream")
						io.WriteString(w, partial)
					}
				}
			case "budget":
				budget, want = 80999, 429
			case "task-limit":
				limit, want = 1, 429
			}
			f := startWithMessages(t, h, reply)
			c := db.serve(t, f, policy)
			end := time.Now().UTC().Add(45 * time.Second).Truncate(time.Second)
			_, body := c.call(t, "/gw/v1/tasks", "create", fmt.Sprintf(`{"budget_nanos":%d,"max_steps":1,"max_parallel":1,"max_attempts":%d,"deadline_at":"%s"}`, budget, limit, end.Format(time.RFC3339)), "", 201)
			var taskState task.State
			check(t, json.Unmarshal([]byte(body), &taskState))
			id := string(taskState.ID)
			const chat = "/v1/chat/completions"
			c.call(t, chat, "tool", strings.Replace(text, `"stream"`, `"tools":[],"stream"`, 1), id, 400)
			rid, out := c.call(t, chat, "call", text, id, want)
			for scenario, code := range map[string]string{"V35-429": "rate_limited", "budget": "budget_exceeded", "task-limit": "task_limit", "V35-504": "deadline_exceeded", "B-throttle": "rate_limited", "B-overload": "unavailable"} {
				if mode == scenario && !strings.Contains(out, code) {
					t.Fatal("incorrect failure reason")
				}
			}
			if mode == "V34" && (strings.Count(out, "[DONE]") != 1 || !strings.Contains(out, `"completion_tokens":7`) || strings.Contains(out, "fake-text")) {
				t.Fatal("bad terminal output")
			}
			if mode == "V34-json" && (!json.Valid([]byte(out)) || !strings.Contains(out, `"finish_reason":"length"`) || !strings.Contains(out, `"completion_tokens":8`)) {
				t.Fatal("bad JSON projection")
			}
			if mode == "B-no-usage" && (strings.Count(out, "[DONE]") != 1 || strings.Contains(out, "completion_tokens")) {
				t.Fatal("provisional usage sent as final")
			}
			if (mode == "stream-disconnect" || mode == "B-interrupted") && (strings.Contains(out, "[DONE]") || strings.Count(out, "event: error") != 1) {
				t.Fatal("incorrect interruption")
			}
			c.call(t, chat, "call", text, id, 409)
			c.call(t, chat, "other", text, id, 409)
			_, state := c.call(t, "/gw/v1/requests/"+rid, "", "", "", 200)
			charges := 0
			if spent > 0 {
				charges = 1
			}
			if strings.Count(state, `"attempt_id"`) != attempts || strings.Count(state, `"charged_nanos"`) != charges || strings.Contains(out+state, "synthetic_private") {
				t.Fatal("incorrect audit projection")
			}
			db.count(t, 1, `SELECT count(*) FROM gateway_requests WHERE api_operation='chat.completions'`)
			db.count(t, 1, `SELECT count(*) FROM gateway_requests WHERE request_id=$1 AND task_id=$2 AND step_id=$3 AND status=$4 AND deadline_at=$5 AND config_version='fallback-lab-1'`, rid, id, step, status, end)
			db.count(t, 1, `SELECT count(*) FROM tasks WHERE steps_used=1 AND attempts_used=$1 AND current_parallel=0`, attempts)
			db.count(t, attempts, "SELECT count(*) FROM attempts")
			db.count(t, 1, `SELECT count(*) FROM attempts WHERE request_id=$1 AND attempt_no=1 AND provider_ref='lab-a' AND reserved_nanos=66000 AND charged_nanos=0 AND billing_status=$2 AND price_version='lab-1'`, rid, billing)
			if billing == "RELEASED" {
				db.count(t, 1, `SELECT count(*) FROM attempts WHERE attempt_no=1 AND status='FAILED' AND finish_meta->>'execution'='1' AND finish_meta->>'proof'='1'`)
			}
			if attempts == 2 {
				billB := "SETTLED"
				if held > 0 {
					billB = "PENDING"
				}
				db.count(t, 1, `SELECT count(*) FROM attempts WHERE request_id=$1 AND attempt_no=2 AND provider_ref='lab-b' AND provider_request_id='req_b'
 AND reserved_nanos=81000 AND charged_nanos=$2 AND price_version='lab-2' AND status=$3 AND billing_status=$4
 AND coalesce(usage_counts->>'CompletionTokens','')=$5`, rid, spent, status, billB, outputTokens)
				db.count(t, 1, `SELECT count(*) FROM outbox a JOIN outbox b USING(request_id) JOIN attempts n ON n.attempt_id=b.attempt_id WHERE a.event_kind='RELEASED' AND b.event_kind='HELD' AND n.attempt_no=2 AND a.created_at<=b.created_at`)
			}
			db.count(t, 3, `SELECT count(*) FROM budget_accounts WHERE held_nanos=$1 AND spent_nanos=$2`, held, spent)
			db.count(t, attempts*2, "SELECT count(*) FROM outbox WHERE attempt_id IS NOT NULL")
			db.count(t, attempts*6, "SELECT count(*) FROM budget_postings")
			db.reconcile(t)
			if f.first.Load() != first || f.second.Load() != second {
				t.Fatalf("physical=%d/%d", f.first.Load(), f.second.Load())
			}
			t.Logf("h2 physical=%d/%d chat=1 step=1 attempts=%d held=%d spent=%d postings=%d reconcile=[0 0 0 0]", first, second, attempts, held, spent, attempts*6)
		})
	}
}

const partial = "data: " + `{"choices":[{"index":0,"delta":{"content":"x"},"finish_reason":null}]}` + "\n\n"

type failureLedger struct {
	*store.Ledger
	beforeRelease func()
}

func (l failureLedger) Claim(ctx context.Context, k domain.Lease) (engine.FinishFunc, error) {
	permit, err := l.BeginSendWithPermit(ctx, k)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, o domain.Outcome) error {
		if o.RequestStatus == domain.Running && l.beforeRelease != nil {
			l.beforeRelease()
		}
		return permit.Finish(ctx, o)
	}, nil
}

func (l failureLedger) Delivery(context.Context, domain.Outcome) error {
	return domain.ErrInvalidTransition // no response can be delivered
}

func (d *database) bindTask(t *testing.T, f *fixture, beforeRelease func()) {
	t.Helper()
	const taskID = "00000000-0000-4000-8000-000000000010"
	d.exec(t, `INSERT INTO tasks(task_id,tenant_id,project_id,principal_id,status,deadline_at,max_steps,max_parallel,max_attempts)
 VALUES($1,$2,$3,$4,'ACTIVE',clock_timestamp()+interval '1 minute',1,1,2)`, taskID, owner.Tenant, owner.Project, owner.ID)
	d.exec(t, `INSERT INTO budget_accounts(account_id,tenant_id,project_id,principal_id,task_id,limit_nanos)
 VALUES($1,$2,$3,$4,$1,81000)`, taskID, owner.Tenant, owner.Project, owner.ID)
	f.in.Request = domain.Request{ID: "00000000-0000-4000-8000-000000000011", Principal: owner, Operation: domain.ChatCompletions,
		Ref: domain.TaskRef{Task: taskID, Step: step}, Deadline: f.in.Request.Deadline, KeyHMAC: domain.Digest{1}, BodyHMAC: domain.Digest{2}}
	f.e.NewID = identity.NewID
	f.e.Ledger = failureLedger{store.New(d.pool, identity.NewID), beforeRelease}
}

// Force task cancellation after selecting fallback but before G05 locks
// the task for release. The owner still has positive no-send evidence.
func TestTaskClosedDuringRelease(t *testing.T) {
	d := isolated(t)
	f := start(t, nil)
	ctx, stop := context.WithCancel(d.ctx)
	defer stop()
	d.bindTask(t, f, func() {
		d.exec(t, "UPDATE tasks SET status='CANCELLING' WHERE task_id=$1", f.in.Request.Ref.Task)
		stop()
	})
	if err := f.run(ctx); err == nil || ctx.Err() == nil || f.first.Load() != 0 || f.second.Load() != 0 {
		t.Fatal("cancellation missed or generation sent")
	}
	d.count(t, 1, "SELECT count(*) FROM gateway_requests WHERE status='CANCELLED'")
	d.count(t, 1, "SELECT count(*) FROM attempts WHERE status='CANCELLED' AND billing_status='RELEASED'")
	d.count(t, 1, "SELECT count(*) FROM tasks WHERE current_parallel=0 AND steps_used=1 AND attempts_used=1")
	d.count(t, 3, "SELECT count(*) FROM budget_accounts WHERE held_nanos=0 AND spent_nanos=0")
	d.count(t, 6, "SELECT count(*) FROM budget_postings")
	d.reconcile(t)
}

// Recreate the durable boundary after a process exits with no live hold.
// A database notification is a synchronization barrier for the restart scan.
func TestRestartBetweenAttempts(t *testing.T) {
	d := isolated(t)
	f := start(t, nil)
	l := store.New(d.pool, identity.NewID)
	q := domain.Request{ID: "00000000-0000-4000-8000-000000000011", Principal: owner, Operation: domain.ChatCompletions, ConfigVersion: "fallback-lab-1",
		Deadline: time.Now().Add(time.Minute), KeyHMAC: domain.Digest{1}, BodyHMAC: domain.Digest{2}}
	k, err := l.Reserve(d.ctx, domain.Reservation{Request: q, AttemptID: "00000000-0000-4000-8000-000000000012", Number: 1, Candidate: f.routes[0].Candidate, ReservedNanos: 66000})
	check(t, err)
	permit, err := l.BeginSendWithPermit(d.ctx, k)
	check(t, err)
	check(t, permit.Finish(d.ctx, domain.Outcome{Lease: k, Status: domain.AttemptFailed, RequestStatus: domain.Running,
		Reason: domain.UpstreamFailure, Evidence: domain.Evidence{Execution: domain.NotExecuted, Cost: domain.NoCharge}}))
	d.exec(t, `UPDATE gateway_requests SET deadline_at=clock_timestamp()-interval '1 second' WHERE request_id=$1`, q.ID)
	d.exec(t, `CREATE FUNCTION closed_gap() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN PERFORM pg_notify(current_schema()||'_gap',''); RETURN NEW; END; $$;
 CREATE TRIGGER closed AFTER UPDATE OF status ON gateway_requests FOR EACH ROW EXECUTE FUNCTION closed_gap()`)
	var channel string
	check(t, d.admin.QueryRow(d.ctx, "SELECT current_schema()||'_gap'").Scan(&channel))
	d.exec(t, "LISTEN "+pgx.Identifier{channel}.Sanitize())
	d.serve(t, f, file(t, "testdata/anthropic/policy.json"))
	ctx, stop := context.WithTimeout(d.ctx, 4*time.Second)
	defer stop()
	_, err = d.admin.WaitForNotification(ctx)
	check(t, err)
	d.count(t, 1, "SELECT count(*) FROM gateway_requests WHERE status='FAILED'")
	d.count(t, 1, "SELECT count(*) FROM attempts WHERE status='FAILED' AND billing_status='RELEASED'")
	d.count(t, 2, "SELECT count(*) FROM budget_accounts WHERE held_nanos=0 AND spent_nanos=0")
	d.count(t, 4, "SELECT count(*) FROM budget_postings")
	d.reconcile(t)
	if f.first.Load() != 0 || f.second.Load() != 0 {
		t.Fatal("recovery initiated a generation")
	}
}
