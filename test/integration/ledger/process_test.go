//go:build ledger_integration

package ledger_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/store"
)

// Observe both PostgreSQL backends waiting in order, not just two callers
// scheduled concurrently in Go. The fixture owns the head of the chain.
func (db *database) waitForChain(t *testing.T) {
	t.Helper()
	for {
		var queued bool
		check(t, db.admin.QueryRow(db.ctx, `SELECT EXISTS(
			SELECT FROM pg_locks a JOIN pg_locks b ON a.pid=ANY(pg_blocking_pids(b.pid))
			WHERE NOT a.granted AND NOT b.granted AND pg_backend_pid()=ANY(pg_blocking_pids(a.pid)))`).Scan(&queued))
		if queued {
			t.Log("observed two queued PostgreSQL backends")
			return
		}
	}
}

// Re-enter this test binary in a separate process with the same runtime role.
// The child acts on a synthetic lease only. It never allocates a new event.
func TestProcessRace(t *testing.T) {
	const env = "G05_LEDGER_RACE_SCHEMA"
	if schema := os.Getenv(env); schema != "" {
		var o domain.Outcome
		check(t, json.NewDecoder(os.Stdin).Decode(&o))
		cfg := localConfig(t)
		configureRuntime(cfg, schema)
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		pool, err := pgxpool.NewWithConfig(ctx, cfg)
		check(t, err)
		defer pool.Close()
		l := store.New(pool, func() (string, error) { return "", errors.New("unexpected posting") })
		if o.Status == "" {
			check(t, l.BeginSend(ctx, o.Lease))
		} else {
			check(t, l.Finish(ctx, o))
		}
		return
	}

	db, l, r := fixture(t, 12_000_000)
	k, err := l.Reserve(db.ctx, r)
	check(t, err)
	var schema string
	check(t, db.admin.QueryRow(db.ctx, "SELECT current_schema()").Scan(&schema))
	exe, err := os.Executable()
	check(t, err)
	compete := func(o domain.Outcome, parent func() error, want error) {
		t.Helper()
		input, err := json.Marshal(o)
		check(t, err)
		cmd := exec.CommandContext(db.ctx, exe, "-test.run=^TestProcessRace$", "-test.timeout=15s")
		cmd.Env = append(os.Environ(), env+"="+schema)
		cmd.Stdin = bytes.NewReader(input)
		db.exec(t, "BEGIN; SELECT task_id FROM tasks FOR UPDATE")
		check(t, cmd.Start())
		childDone := make(chan error, 1)
		go func() { childDone <- cmd.Wait() }()
		db.waitForBlock(t)
		result := make(chan error, 1)
		go func() { result <- parent() }()
		db.waitForChain(t)
		db.exec(t, "COMMIT")
		check(t, <-childDone)
		expectError(t, <-result, want)
	}
	compete(domain.Outcome{Lease: k}, func() error { return l.BeginSend(db.ctx, k) }, domain.ErrInvalidTransition)
	db.assert(t, "SELECT count(*) FROM attempts WHERE status='SENDING'", 1)
	db.counts(t, 1, 1, 1, 3)
	o := domain.Outcome{Lease: k, Status: domain.AttemptSucceeded, RequestStatus: domain.RequestSucceeded,
		Evidence: domain.Evidence{Execution: domain.Executed}}
	check(t, l.Finish(db.ctx, o))
	o.Evidence.Cost = domain.VerifiedUsage
	o.Evidence.Usage = &domain.Usage{PromptTokens: 1900, CompletionTokens: 200, TotalTokens: 2100}
	stale := o
	stale.Evidence.Usage = &domain.Usage{PromptTokens: 1900, CompletionTokens: 100, TotalTokens: 2000}
	stale.Evidence.Amount = new(domain.Nanos(4_600_000))
	compete(o, func() error { return l.Finish(db.ctx, stale) }, domain.ErrInvalidEvidence)
	db.balances(t, 3, 8_000_000, 0)
	o.Evidence.Amount = new(domain.Nanos(5_400_000))
	check(t, l.Finish(db.ctx, o))
	db.balances(t, 3, 0, 5_400_000)
	db.counts(t, 1, 1, 3, 9)
	db.healthy(t)
}
