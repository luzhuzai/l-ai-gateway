//go:build rehearsal_integration

package rehearsal

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"

	sdk "github.com/luzhuzai/l-ai-gateway/sdk/go"
)

func withPending(t *testing.T) (*fixture, watermark) {
	t.Helper()
	f := start(t, false)
	return f, f.makePending(t)
}

func (f *fixture) makePending(t *testing.T) watermark {
	t.Helper()
	f.enableH3(t)
	// Interrupt a committed stream before the supplier usage trailer.
	ctx, cut := context.WithCancel(f.ctx)
	defer cut()
	old := f.first(t, f.quic, ctx)
	cut()
	d := wait(t, f.ctx, old)
	if !errors.Is(d.err, context.Canceled) || !d.Partial || d.events != 1 || d.Fallback || d.Protocol != "h3" {
		t.Fatal("stream cancellation did not remain partial")
	}
	exit := wait(t, f.ctx, f.exits)
	if exit.Outcome != "cancelled" || exit.Number != 1 || exit.Sent != 1 {
		t.Fatal("supplier did not observe cancellation")
	}
	f.await(t, "SELECT count(*)=1 FROM attempts WHERE billing_status='PENDING'")
	f.match(t, d.RequestID, 1)
	f.audit(t, 1, 1, 0)
	return f.checkpoint(t, d.RequestID)
}

// Lock only the disposable ledger. Keep the blocker alive past the store's
// five-second lookup deadline.
func (f *fixture) lockRequests(t *testing.T) {
	t.Helper()
	f.exec(t, "BEGIN; SET LOCAL idle_in_transaction_session_timeout='15s'; LOCK TABLE gateway_requests IN ACCESS EXCLUSIVE MODE")
}

func (f *fixture) awaitRequestLock(t *testing.T) {
	t.Helper()
	f.await(t, `SELECT EXISTS(SELECT FROM pg_locks WHERE relation='gateway_requests'::regclass
  AND mode='AccessShareLock' AND NOT granted AND pg_backend_pid()=ANY(pg_blocking_pids(pid)))`)
}

func (f *fixture) blockedLookup(t *testing.T, client *sdk.Client, proto string, status int, code string) {
	t.Helper()
	op := prepare(t, client, false)
	f.lockRequests(t)
	defer f.exec(t, "ROLLBACK")
	if f.freeze.Load() {
		t.Fatal("admission already frozen before lookup")
	}
	ctx, cancel := context.WithTimeout(f.ctx, 9*time.Second)
	defer cancel()
	done := make(chan delivery, 1)
	go func() {
		r, err := op.Do(ctx)
		done <- delivery{Result: r, err: err}
	}()
	f.awaitRequestLock(t)
	d := wait(t, ctx, done)
	if d.err == nil || d.Protocol != proto || d.Fallback || d.HTTPStatus != status ||
		d.ErrorCode != code || d.ResponseID == "" || f.up.Received() != 1 {
		t.Fatalf("expected blocked %s lookup, got %s HTTP %d %s", proto, d.Protocol, d.HTTPStatus, d.ErrorCode)
	}
	t.Logf("blocked gateway_requests lookup %s=%d %s frozen=%t", proto, status, code, f.freeze.Load())
	if !f.freeze.Load() {
		t.Error("lookup timeout returned without freezing both entrances")
	}
}

func TestV50LedgerTimeout(t *testing.T) {
	for _, tc := range []struct {
		name      string
		pgTimeout time.Duration
		status    int
		code      string
	}{
		{"pg_first", time.Second, 503, "unavailable"},
		{"gateway_first", 12 * time.Second, 504, "deadline_exceeded"},
	} {
		for _, proto := range []string{"h2", "h3"} {
			peer := "h3"
			if proto == "h3" {
				peer = "h2"
			}
			t.Run(tc.name+"/"+proto+"_to_"+peer, func(t *testing.T) {
				f := startWithStatementTimeout(t, false, tc.pgTimeout)
				mark := f.makePending(t)
				first, other := f.h2, f.quic
				if proto == "h3" {
					first, other = other, first
				}
				f.blockedLookup(t, first, proto, tc.status, tc.code)
				// Rollback has released the lock. No readiness probe or review
				// can establish a missing freeze before the other entrance.
				f.reject(t, other, peer, 503)
				f.probe(t, "/readyz", 200)
				f.reject(t, first, proto, 503)
				if proto == "h2" {
					f.ingress(t, 2, 2)
				} else {
					f.ingress(t, 1, 3)
				}
				f.match(t, mark.request, 1)
				f.audit(t, 1, 1, 0)
				e := f.inspect(t, mark, 10000)
				if !e.watermark || e.unresolved != 1 || f.resume(e) {
					t.Fatal("lookup recovery lost the pending attempt or reopened admission")
				}
				t.Logf("V50 unlocked %s=503 ready=200 %s=503", peer, proto)
			})
		}
	}
}

// Only one protocol observes the outage. No readiness request runs between
// stop and restart. Test the other protocol first after PG is back.
func TestV50BetweenPolls(t *testing.T) {
	for _, proto := range []string{"h2", "h3"} {
		t.Run(proto, func(t *testing.T) {
			f, mark := withPending(t)
			first, other, peer := f.h2, f.quic, "h3"
			if proto == "h3" {
				first, other, peer = f.quic, f.h2, "h2"
			}
			f.down(t)
			if f.freeze.Load() {
				t.Fatal("fault injection itself froze admission")
			}
			f.reject(t, first, proto, 503)
			if !f.freeze.Load() {
				t.Fatal("paid 503 returned without freezing both entrances")
			}
			f.cluster.up(t)
			f.probe(t, "/readyz", 200)
			f.reject(t, other, peer, 503)
			f.reject(t, first, proto, 503)
			state, err := f.h2.GetRequest(f.ctx, mark.request)
			check(t, err)
			if len(state.Attempts) != 1 || state.Attempts[0].AttemptID != mark.attempt ||
				state.Attempts[0].BillingStatus != "PENDING" || state.Attempts[0].ReservedNanos != 66000 {
				t.Fatal("original pending attempt changed during the outage")
			}
			if proto == "h2" {
				f.ingress(t, 2, 2)
			} else {
				f.ingress(t, 1, 3)
			}
			f.audit(t, 1, 1, 0)
			t.Logf("V50 first=%s 503, no outage probe, ready=200, h2=503 h3=503 lookup=200", proto)
		})
	}
}

func TestV50SettlementSignal(t *testing.T) {
	old := slog.Default()
	t.Cleanup(func() { slog.SetDefault(old) })
	var observed bytes.Buffer
	slog.SetDefault(slog.New(slog.NewTextHandler(&observed, nil)))
	f := new(fixture)
	f.watchSettlements()
	slog.Info("gateway.request", "result", "unconfirmed")
	slog.Info("gateway.attempt", "result", "cancelled", "reason", "unconfirmed")
	slog.Info("delivery record unconfirmed")
	slog.Error("unrelated", "reason", "delivery record unconfirmed")
	if f.freeze.Load() || observed.Len() == 0 {
		t.Fatal("unrelated events froze admission or displaced the existing observer")
	}
	slog.SetDefault(slog.New(slog.DiscardHandler))
	f.watchSettlements()
	if !f.freeze.Load() {
		t.Fatal("paid admission stayed open without a settlement observer")
	}
}

// Discard a dead pool connection on the app's private readiness path.
// A public 503 here could mask a missing freeze after the restart.
func (f *fixture) restartLedger(t *testing.T) {
	t.Helper()
	f.cluster.up(t)
	f.gateway.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(f.ctx, "GET", "/readyz", nil))
}

// Break Finish after the first SSE event. Check admission before restarting
// PG or probing readiness, then try the other protocol first.
func TestV50Committed(t *testing.T) {
	for _, direction := range []struct{ from, to string }{{"h2", "h3"}, {"h3", "h2"}} {
		t.Run(direction.from+"_to_"+direction.to, func(t *testing.T) {
			f := start(t, false)
			f.enableH3(t)
			first, other := f.h2, f.quic
			if direction.from == "h3" {
				first, other = other, first
			}
			old := f.first(t, first, f.ctx)
			var id string
			check(t, f.db.QueryRow(f.ctx, "SELECT request_id::text FROM attempts WHERE status='STREAMING' AND billing_status='HELD'").Scan(&id))
			mark := f.checkpoint(t, id)
			f.down(t)
			if f.freeze.Load() {
				t.Fatal("fault injection itself froze admission")
			}
			f.clock.Advance(time.Hour)
			d := wait(t, f.ctx, old)
			exit := wait(t, f.ctx, f.exits)
			if exit.Number != 1 || exit.Outcome != "complete" || exit.Sent != 2 ||
				!errors.Is(d.err, sdk.ErrIncomplete) || d.HTTPStatus != 200 || !d.Committed || !d.Partial ||
				d.CanContinue() || d.Fallback || d.Protocol != direction.from || d.RequestID != id || d.events != 2 || !d.ordered {
				t.Fatalf("expected supplier completion and partial SSE, got %s %d events=%d err=%v", d.Protocol, d.HTTPStatus, d.events, d.err)
			}
			if !f.freeze.Load() {
				t.Error("unconfirmed settlement left paid admission open after committed SSE")
			}

			f.restartLedger(t)
			f.probe(t, "/readyz", 200)
			f.match(t, id, 1)
			f.count(t, 1, "SELECT count(*) FROM attempts WHERE attempt_id=$1 AND status='STREAMING' AND billing_status='HELD'", mark.attempt)
			f.count(t, 2, "SELECT count(*) FROM budget_accounts WHERE held_nanos=66000 AND spent_nanos=0")
			f.reject(t, other, direction.to, 503)
			f.reject(t, first, direction.from, 503)
			held := f.inspect(t, mark, 18000)
			if !held.watermark || held.physical != 1 || held.requests != 1 || held.attempts != 1 ||
				held.unresolved != 1 || held.charges != 0 || held.spent != 0 || held.diff != [4]int{} || f.resume(held) {
				t.Fatal("unsettled stream admitted work or lost its hold")
			}
			t.Logf("V50 %s SSE=200 partial, STREAMING/HELD=66000, no outage probe, %s=503 %s=503", direction.from, direction.to, direction.from)

			// Advance the private request past deadline. A sweep can recover
			// the attempt, but only a matched statement can resolve its cost.
			worker := f.worker(t)
			f.exec(t, "UPDATE gateway_requests SET deadline_at=clock_timestamp()-interval '1 minute' WHERE request_id=$1", id)
			worker.run(t, "-job=sweep")
			f.count(t, 1, "SELECT count(*) FROM attempts WHERE attempt_id=$1 AND status='UNKNOWN' AND billing_status='PENDING'", mark.attempt)
			f.count(t, 2, "SELECT count(*) FROM budget_accounts WHERE held_nanos=66000 AND spent_nanos=0")
			pending := f.inspect(t, mark, 18000)
			if !pending.watermark || pending.backlog != 0 || pending.unresolved != 1 || pending.diff != [4]int{} || f.resume(pending) {
				t.Fatal("worker sweep without cost evidence allowed recovery")
			}
			f.reject(t, other, direction.to, 503)
			f.ingress(t, 2, 2)
			bill := t.TempDir() + "/bill.json"
			check(t, os.WriteFile(bill, []byte(`{"kind":"line","provider_ref":"lab-a","provider_request_id":"fake-1","line":"g17-line","revision":1,"amount_nanos":18000}`), 0600))
			worker.run(t, "-job=import", "-bill="+bill)
			worker.run(t, "-job=sweep")
			f.count(t, 1, "SELECT count(*) FROM attempts WHERE attempt_id=$1 AND status='UNKNOWN' AND billing_status='SETTLED' AND charged_nanos=18000 AND bill_revision=1", mark.attempt)
			f.count(t, 2, "SELECT count(*) FROM budget_accounts WHERE held_nanos=0 AND spent_nanos=18000")
			f.count(t, 3, "SELECT count(*) FROM outbox")
			f.count(t, 6, "SELECT count(*) FROM budget_postings")
			if !f.resume(f.inspect(t, mark, 18000)) || f.freeze.Load() {
				t.Fatal("fresh review did not clear the settlement freeze")
			}
			t.Log("V50 UNKNOWN/PENDING=66000 remained frozen, verified UNKNOWN/SETTLED=18000 held=0 outbox=3 postings=6")
		})
	}
}

func withReconciledOutage(t *testing.T) (*fixture, watermark, worker) {
	t.Helper()
	f, mark := withPending(t)
	f.down(t)
	f.probe(t, "/livez", 200)
	// Before the next readiness poll, the real handler must already
	// refuse dispatch when the reservation transaction cannot start.
	if f.freeze.Load() {
		t.Fatal("expected the entrance to still be open")
	}
	f.reject(t, f.h2, "h2", 503)
	f.probe(t, "/readyz", 503)
	f.reject(t, f.h2, "h2", 503)
	f.reject(t, f.quic, "h3", 503)
	f.cluster.up(t)
	f.probe(t, "/readyz", 200)
	f.reject(t, f.h2, "h2", 503)

	// An outbox acknowledgement and a fresh worker are not cost evidence.
	worker := f.worker(t)
	worker.crashAndRestart(t, f)
	f.audit(t, 1, 1, 0)
	f.count(t, 2, "SELECT count(*) FROM recovery_events")
	pending := f.inspect(t, mark, 10000)
	if !pending.watermark || pending.unresolved != 1 || pending.backlog != 0 || f.resume(pending) {
		t.Fatal("pending attempt allowed recovery")
	}
	f.reject(t, f.quic, "h3", 503)
	// Two processes import the same synthetic statement revision.
	bill := t.TempDir() + "/bill.json"
	check(t, os.WriteFile(bill, []byte(`{"kind":"line","provider_ref":"lab-a","provider_request_id":"fake-1","line":"g17-line","revision":1,"amount_nanos":10000}`), 0600))
	for range 2 {
		worker.run(t, "-job=import", "-bill="+bill)
	}
	worker.run(t, "-job=sweep")
	f.count(t, 3, "SELECT count(*) FROM recovery_events")
	f.count(t, 1, `SELECT count(*) FROM attempts WHERE status='CANCELLED' AND billing_status='SETTLED' AND charged_nanos=10000 AND bill_revision=1`)
	f.audit(t, 1, 0, 10000)
	return f, mark, worker
}

// Change only the WAL evidence after the original pending cost has settled.
// Try opposite entrances first so a failure on one cannot mask the other.
func TestV50WAL(t *testing.T) {
	for _, tc := range []struct{ name, lsn, first string }{
		{"zero", "0/0", "h2"},
		{"padded_zero", "00000000/00000000", "h3"},
		{"malformed", "not-an-lsn", "h2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, mark, _ := withReconciledOutage(t)
			invalid := mark
			invalid.lsn = tc.lsn
			e := f.inspect(t, invalid, 10000)
			if f.resume(e) || e.watermark || !f.freeze.Load() {
				t.Errorf("invalid WAL %s allowed recovery", tc.lsn)
			}
			if tc.first == "h2" {
				f.reject(t, f.h2, "h2", 503)
				f.reject(t, f.quic, "h3", 503)
			} else {
				f.reject(t, f.quic, "h3", 503)
				f.reject(t, f.h2, "h2", 503)
			}
			f.ingress(t, 4, 4)
			f.audit(t, 1, 0, 10000)
			if !f.resume(f.inspect(t, mark, 10000)) || f.freeze.Load() {
				t.Fatal("original verified WAL position remained blocked")
			}
			t.Logf("V50 WAL %s h2=503 h3=503 valid_checkpoint=accepted", tc.lsn)
		})
	}
}

func TestV50(t *testing.T) {
	f, mark, worker := withReconciledOutage(t)
	unknown := mark
	unknown.lsn = ""
	if f.resume(f.inspect(t, unknown, 10000)) {
		t.Fatal("unknown WAL position admitted")
	}
	f.reject(t, f.h2, "h2", 503)
	stale := mark
	stale.lsn = "FFFFFFFF/FFFFFFFF"
	if f.resume(f.inspect(t, stale, 10000)) {
		t.Fatal("lagging ledger admitted")
	}
	f.reject(t, f.quic, "h3", 503)
	gap := mark
	gap.keyDigest = nil
	if f.resume(f.inspect(t, gap, 10000)) {
		t.Fatal("missing dedup proof admitted")
	}
	f.reject(t, f.h2, "h2", 503)
	verified := f.inspect(t, mark, 10000)
	if !f.resume(verified) {
		t.Fatal("verified primary remained closed")
	}
	// A fresh outage must invalidate even a previously successful review.
	f.down(t)
	f.probe(t, "/readyz", 503)
	f.cluster.up(t)
	f.probe(t, "/readyz", 200)
	if !f.freeze.Load() || f.resume(verified) {
		t.Fatal("a previous review reopened admission after another outage")
	}
	f.reject(t, f.h2, "h2", 503)
	if !f.resume(f.inspect(t, mark, 10000)) {
		t.Fatal("fresh review did not clear the second freeze")
	}
	next, err := prepare(t, f.h2, false).Do(f.ctx)
	check(t, err)
	if !next.CanContinue() || next.Fallback || next.Protocol != "h2" {
		t.Fatal("recovery canary failed")
	}
	f.match(t, next.RequestID, 2)
	worker.run(t, "-job=sweep")
	f.count(t, 5, "SELECT count(*) FROM recovery_events")
	f.ingress(t, 7, 4)
	f.audit(t, 2, 0, 28000)
	t.Log("V50 offline=503 ready_after_restart=200 pending/unknown/lagging/dedup_gap/stale_review=503 worker_crash=1 duplicate_import=1 verified_canary=200")
}

func (f *fixture) await(t *testing.T, sql string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(f.ctx, 5*time.Second)
	defer cancel()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		var ok bool
		check(t, f.db.QueryRow(ctx, sql).Scan(&ok))
		if ok {
			return
		}
		wait(t, ctx, tick.C)
	}
}

type watermark struct {
	system, lsn, request, attempt string
	keyDigest, bodyDigest         []byte
}

func (f *fixture) checkpoint(t *testing.T, request string) watermark {
	t.Helper()
	m := watermark{request: request}
	check(t, f.db.QueryRow(f.ctx, `SELECT system_identifier::text, pg_current_wal_flush_lsn()::text,
attempt_id::text, key_hmac, body_hmac FROM pg_control_system(), attempts JOIN gateway_requests USING(request_id)
WHERE request_id=$1`, request).Scan(&m.system, &m.lsn, &m.attempt, &m.keyDigest, &m.bodyDigest))
	return m
}

// With ingress closed and the worker stopped, independently bind the original
// dedup record, WAL, signed-off fixture amount, supplier calls and postings.
func (f *fixture) inspect(t *testing.T, m watermark, expected int) evidence {
	t.Helper()
	// Take the generation before any checks. Never hold the lock across I/O.
	f.reviewMu.Lock()
	generation := f.generation
	f.reviewMu.Unlock()
	e := evidence{generation: generation, physical: int(f.up.Received()), expected: expected}
	f.probe(t, "/readyz", 200)
	e.ready = true
	_, err := f.foreign.GetRequest(f.ctx, m.request)
	var api *sdk.APIError
	if errors.As(err, &api) && api.Code == "not_found" {
		e.foreignHTTP = api.Status
	}
	// Cast the validated CASE result. A cast of the raw parameter inside
	// a branch can be evaluated at plan time, even for invalid input.
	check(t, f.db.QueryRow(f.ctx, `
WITH wal AS (
  SELECT (CASE WHEN pg_input_is_valid($2, 'pg_lsn') THEN $2 END)::pg_lsn AS required_lsn
)
SELECT NOT pg_is_in_recovery() AND system_identifier::text=$1
  AND coalesce(required_lsn > '0/0'::pg_lsn AND pg_current_wal_flush_lsn() >= required_lsn, false)
  AND EXISTS(SELECT FROM gateway_requests JOIN attempts USING(request_id)
     WHERE request_id=$3 AND attempt_id=$4 AND tenant_id=$5 AND project_id=$6 AND principal_id=$7
       AND api_operation='chat.completions' AND config_version='fallback-lab-1'
       AND key_hmac=$8 AND body_hmac=$9 AND provider_request_id='fake-1'),
  (SELECT count(*) FROM gateway_requests), (SELECT count(*) FROM attempts),
  (SELECT count(*) FROM outbox WHERE event_kind='SETTLED'),
  (SELECT spent_nanos FROM budget_accounts WHERE account_id=$5),
  (SELECT count(*) FROM attempts WHERE billing_status<>'SETTLED'),
  (SELECT count(*) FROM outbox o LEFT JOIN recovery_events e USING(event_id)
    WHERE published_at IS NULL OR e.event_id IS NULL) + (SELECT count(*) FROM recovery_reviews)
FROM pg_control_system() CROSS JOIN wal`, m.system, m.lsn, m.request, m.attempt, tenant, project, subject, m.keyDigest, m.bodyDigest).
		Scan(&e.watermark, &e.requests, &e.attempts, &e.charges, &e.spent, &e.unresolved, &e.backlog))
	e.diff = f.differences(t)
	e.reconciled = true
	t.Logf("watermark=%t foreign=%d physical=%d requests=%d attempts=%d charges=%d spent=%d unresolved=%d backlog=%d diff=%v verdict=%s",
		e.watermark, e.foreignHTTP, e.physical, e.requests, e.attempts, e.charges, e.spent, e.unresolved, e.backlog, e.diff, e.decision())
	return e
}

func (f *fixture) resume(e evidence) bool {
	if e.decision() != local {
		f.stopPaid()
		return false
	}
	f.reviewMu.Lock()
	defer f.reviewMu.Unlock()
	if e.generation != f.generation || !f.freeze.Load() {
		return false
	}
	f.freeze.Store(false)
	return true
}

type worker struct {
	ctx      context.Context
	bin, dsn string
}

func (f *fixture) worker(t *testing.T) worker {
	t.Helper()
	w := worker{f.ctx, t.TempDir() + "/worker", f.dsn + " role=worker"}
	cmd := exec.CommandContext(f.ctx, "go", "build", "-o", w.bin, "../../cmd/worker")
	cmd.Stderr = os.Stderr
	check(t, cmd.Run())
	return w
}

func (w worker) command(args ...string) *exec.Cmd {
	cmd := exec.CommandContext(w.ctx, w.bin, args...)
	cmd.Env = []string{"WORKER_DATABASE_URL=" + w.dsn}
	return cmd
}

func (w worker) run(t *testing.T, args ...string) {
	t.Helper()
	check(t, w.command(args...).Run())
}

func (w worker) crashAndRestart(t *testing.T, f *fixture) {
	t.Helper()
	cmd := w.command("-interval=1h")
	check(t, cmd.Start())
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	f.await(t, "SELECT count(*)=2 FROM outbox WHERE published_at IS NOT NULL")
	check(t, cmd.Process.Kill())
	if cmd.Wait() == nil || cmd.ProcessState.ExitCode() != -1 {
		t.Fatal("worker was not interrupted")
	}
	w.run(t, "-job=sweep")
}
