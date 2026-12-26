//go:build sdk_integration

package sdk_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/luzhuzai/l-ai-gateway/examples/agent-go/agent"
	"github.com/luzhuzai/l-ai-gateway/internal/app"
	"github.com/luzhuzai/l-ai-gateway/internal/auth"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/task"
	"github.com/luzhuzai/l-ai-gateway/internal/testprovider"
	sdk "github.com/luzhuzai/l-ai-gateway/sdk/go"
)

const tenant = "00000000-0000-4000-8000-000000000001"
const project = "00000000-0000-4000-8000-000000000002"

func sqlFile(t *testing.T, name string) string {
	b, err := os.ReadFile(filepath.Join("../../..", name))
	check(t, err)
	return string(b)
}

func database(t *testing.T, ctx context.Context) (*pgx.Conn, *pgxpool.Pool) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	cfg, err := pgxpool.ParseConfig(dsn)
	local := func(s string) bool { return filepath.IsAbs(s) || s == "127.0.0.1" || s == "::1" || s == "localhost" }
	if dsn == "" || err != nil || cfg.ConnConfig.Database != "gateway_ledger_test" || !local(cfg.ConnConfig.Host) {
		t.Fatal("requires isolated local gateway_ledger_test")
	}
	for _, alt := range cfg.ConnConfig.Fallbacks {
		if !local(alt.Host) {
			t.Fatal("nonlocal database fallback")
		}
	}
	cfg.ConnConfig.ConnectTimeout = 3 * time.Second
	db, err := pgx.ConnectConfig(ctx, cfg.ConnConfig)
	if err != nil {
		t.Fatal("isolated database unavailable")
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		_ = db.Close(cleanup)
	})
	var version int
	check(t, db.QueryRow(ctx, "SELECT current_setting('server_version_num')::int").Scan(&version))
	if version/10000 != 16 {
		t.Fatal("requires PostgreSQL 16")
	}
	var nonce [8]byte
	rand.Read(nonce[:])
	schema := "g14_" + hex.EncodeToString(nonce[:])
	_, err = db.Exec(ctx, "CREATE SCHEMA "+schema)
	check(t, err)
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if db.PgConn().TxStatus() != 'I' {
			_, _ = db.Exec(cleanup, "ROLLBACK")
		}
		_, err := db.Exec(cleanup, "DROP SCHEMA "+schema+" CASCADE")
		check(t, err)
	})
	_, err = db.Exec(ctx, "SET search_path TO "+schema)
	check(t, err)
	for _, file := range []string{"migrations/001_ledger.sql", "migrations/002_ledger_guards.sql"} {
		_, err = db.Exec(ctx, sqlFile(t, file))
		check(t, err)
	}
	_, err = db.Exec(ctx, `INSERT INTO budget_accounts(account_id,tenant_id,project_id,limit_nanos)
	VALUES($1,$1,NULL,30000000),($2,$1,$2,30000000)`, tenant, project)
	check(t, err)
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	check(t, err)
	t.Cleanup(pool.Close)
	return db, pool
}

// Discard the first Chat response after real settlement. Keep the original
// controller's per-stream deadlines, but send no headers or data to the SDK.
type lostResponse struct{ http.ResponseWriter }

func (w lostResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (lostResponse) WriteHeader(int)               {}
func (lostResponse) Write(p []byte) (int, error)   { return len(p), nil }
func (lostResponse) Flush()                        {}

// Forward the gateway's actual conflict headers but withhold the pointer
// until the caller's read deadline cancels the stream.
type stalledBody struct {
	http.ResponseWriter
	ctx context.Context
}

func (w stalledBody) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w stalledBody) Write([]byte) (int, error) {
	if err := http.NewResponseController(w.ResponseWriter).Flush(); err != nil {
		return 0, err
	}
	<-w.ctx.Done()
	return 0, w.ctx.Err()
}

type gateClock struct {
	ports.WallClock
	gate chan time.Time
}
type gateTimer struct{ gate chan time.Time }

func (c gateClock) NewTimer(time.Duration) ports.Timer { return gateTimer{c.gate} }
func (g gateTimer) C() <-chan time.Time                { return g.gate }
func (gateTimer) Stop() bool                           { return true }

func TestLedger(t *testing.T) {
	for _, name := range []string{"V40", "V41", "V41_recovery", "V42", "parallel", "agent"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			db, pool := database(t, ctx)
			gate := make(chan time.Time)
			release := sync.OnceFunc(func() { close(gate) })
			defer release()
			uc := testprovider.Config{Seed: 31, Events: 2, Framing: "split"}
			if name == "V42" {
				uc.Fault = "disconnect-after"
			}
			if name == "parallel" {
				uc.Clock = gateClock{gate: gate}
				uc.Interval = time.Second
			}
			up, err := testprovider.Start(uc)
			check(t, err)
			t.Cleanup(func() { check(t, up.Close()) })
			var posts atomic.Int32
			mux := http.NewServeMux()
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == chatPath {
					n := posts.Add(1)
					switch {
					case n == 1 && (name == "V41" || name == "V41_recovery"):
						mux.ServeHTTP(lostResponse{w}, r)
						panic(http.ErrAbortHandler)
					case n == 2 && name == "V41_recovery":
						_, _ = io.Copy(io.Discard, r.Body)
						send(w, 503, `{"error":{"code":"unavailable"}}`)
						return
					case n == 3 && name == "V41_recovery":
						w = stalledBody{w, r.Context()}
					}
				}
				mux.ServeHTTP(w, r)
			})
			var cfg sdk.Config
			if name == "V40" {
				_, cfg = blackhole(t, handler)
				cfg.HandshakeTimeout = 200 * time.Millisecond
			} else {
				cfg = dual(t, handler)
			}
			cfg.Token, err = auth.Issue("sdk")
			check(t, err)
			digest := sha256.Sum256([]byte(cfg.Token))
			p := domain.Principal{Tenant: tenant, Project: project, ID: stepID}
			config := app.Config{Authority: strings.TrimPrefix(cfg.BaseURL, "https://"), HMACKey: make([]byte, 32), FixtureEvents: 2,
				UpstreamKey: "fixture", UpstreamAddr: strings.TrimPrefix(up.URL, "http://"),
				Keys: []app.Grant{{Prefix: "sdk", Digest: digest[:], Principal: p, ReadRequests: true, RequireTask: true, ManageTasks: true, ExpiresAt: time.Now().Add(time.Hour)}}}
			rand.Read(config.HMACKey)
			h, stop, err := app.NewTaskHandler(ctx, config, pool, map[domain.Principal]task.Policy{p: {MaxBudget: 25_000_000, MaxSteps: 6, MaxParallel: 2, MaxAttempts: 8, MaxActive: 2, CreatesPerMinute: 5}})
			check(t, err)
			t.Cleanup(stop)
			mux.Handle("/", h)
			c := client(t, cfg)
			switch name {
			case "agent":
				check(t, agent.Run(ctx, c, filepath.Join(t.TempDir(), "state"), io.Discard))
				audit(t, ctx, db, up, 4, 6, 0, 72000)
				return
			}
			create, err := c.PrepareCreate(sdk.TaskInput{BudgetNanos: 500000, MaxParallel: 2, MaxSteps: 6, MaxAttempts: 8, DeadlineAt: time.Now().UTC().Add(time.Minute)})
			check(t, err)
			created, err := create.Do(ctx)
			check(t, err)
			taskID := created.TaskID
			if name == "parallel" {
				other := cfg
				other.PreferH3 = false
				tcp := client(t, other)
				results := make(chan error, 2)
				first := make(chan struct{}, 2)
				for _, cli := range []*sdk.Client{c, tcp} {
					id, err := sdk.NewID()
					check(t, err)
					op, err := cli.PrepareChat(taskID, id, input())
					check(t, err)
					go func() {
						var once sync.Once
						_, err := op.DoStream(ctx, func(context.Context, string) { once.Do(func() { first <- struct{}{} }) })
						results <- err
					}()
				}
				wait(t, ctx, first)
				wait(t, ctx, first)
				state, err := tcp.GetTask(ctx, taskID)
				check(t, err)
				op, err := c.PrepareChat(taskID, stepID, input())
				check(t, err)
				got, err := op.Do(ctx)
				var api *sdk.APIError
				if state.CurrentParallel != 2 || !errors.As(err, &api) || api.Code != "task_limit" || got.HTTPStatus != 429 {
					t.Fatal("gateway parallel limit")
				}
				audit(t, ctx, db, up, 2, 3, 132000, 0)
				release()
				check(t, wait(t, ctx, results))
				check(t, wait(t, ctx, results))
				audit(t, ctx, db, up, 2, 3, 0, 36000)
				return
			}
			op, err := c.PrepareChat(taskID, stepID, input())
			check(t, err)
			result, err := op.Do(ctx)
			if posts.Load() != 1 || up.Received() != 1 {
				t.Fatal("unexpected initial POST count")
			}
			if name != "V40" && (result.Protocol != "h3" || result.Fallback) {
				t.Fatal("expected native h3")
			}
			held, spent := 0, 18000
			switch name {
			case "V40":
				check(t, err)
				if !result.Fallback || result.Protocol != "h2" || !result.CanContinue() {
					t.Fatal("unsafe fallback")
				}
			case "V41", "V41_recovery":
				if !errors.Is(err, sdk.ErrUnknownID) || result.RequestID != "" {
					t.Fatal("expected lost pointer")
				}
				wantPosts := int32(3)
				if name == "V41_recovery" {
					for _, status := range []int{503, 409} {
						probe, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
						got, err := op.Recover(probe)
						cancel()
						if !errors.Is(err, sdk.ErrUnknownID) || got.RequestID != "" || got.ResponseID == "" ||
							got.Protocol != "h3" || got.Fallback || got.HTTPStatus != status ||
							(status == 409 && !errors.Is(err, context.DeadlineExceeded)) {
							t.Fatalf("failed recovery: audit=%+v err=%v", got.Audit, err)
						}
						wantPosts++
					}
				}
				result, err = op.Recover(ctx)
				var api *sdk.APIError
				if !errors.As(err, &api) || api.Code != "request_exists" || result.RequestID == result.ResponseID {
					t.Fatal("bad pointer")
				}
				conflict, err := c.PrepareChat(taskID, stepID, input())
				check(t, err)
				_, err = conflict.Do(ctx)
				if !errors.As(err, &api) || api.Code != "step_conflict" || posts.Load() != wantPosts {
					t.Fatal("bad step conflict")
				}
			case "V42":
				if !errors.Is(err, sdk.ErrIncomplete) || !result.Partial || result.TTFT == nil || result.CanContinue() {
					t.Fatal("partial allowed continuation")
				}
				held, spent = 66000, 0
			}
			q, err := c.GetRequest(ctx, result.RequestID)
			check(t, err)
			if q.TaskID != taskID || q.StepID != stepID || len(q.Attempts) != 1 {
				t.Fatal("wrong original request")
			}
			if name == "V41_recovery" && q.Status != "SUCCEEDED" {
				t.Fatal("original request not settled successfully")
			}
			a := q.Attempts[0]
			if a.ReservedNanos != 66000 || (held == 0 && (a.BillingStatus != "SETTLED" || a.ChargedNanos == nil || *a.ChargedNanos != 18000)) ||
				(held > 0 && (a.BillingStatus != "PENDING" || a.ChargedNanos != nil)) {
				t.Fatal("bad billing evidence")
			}
			audit(t, ctx, db, up, 1, 2, held, spent)
		})
	}
}

func audit(t *testing.T, ctx context.Context, db *pgx.Conn, up *testprovider.Server, physical, requests, held, spent int) {
	t.Helper()
	var nr, na, accounts int
	check(t, db.QueryRow(ctx, `SELECT (SELECT count(*) FROM gateway_requests),(SELECT count(*) FROM attempts),
	 (SELECT count(*) FROM budget_accounts WHERE held_nanos=$1 AND spent_nanos=$2)`, held, spent).Scan(&nr, &na, &accounts))
	if int(up.Received()) != physical || nr != requests || na != physical || accounts != 3 {
		t.Fatalf("physical=%d requests=%d attempts=%d matching accounts=%d", up.Received(), nr, na, accounts)
	}
	sets, err := db.PgConn().Exec(ctx, sqlFile(t, "contracts/reconcile.sql")).ReadAll()
	check(t, err)
	if len(sets) != 6 {
		t.Fatal("missing reconciliation set")
	}
	for _, set := range sets[1:5] {
		if !set.CommandTag.Select() || len(set.Rows) != 0 {
			t.Fatal("reconciliation difference")
		}
	}
	t.Logf("physical=%d requests=%d attempts=%d held=%d spent=%d per layer reconcile=[0 0 0 0]", physical, nr, na, held, spent)
}
