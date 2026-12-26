package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/luzhuzai/l-ai-gateway/internal/app"
)

type database struct {
	grants                []app.Grant
	diag                  diagnostics
	last                  signals
	admin                 *pgx.Conn
	pool                  *pgxpool.Pool
	schema, role, version string
	created, retain       bool
}

func localTestDB(host, db string) bool {
	return db == "gateway_ledger_test" && (host == "127.0.0.1" || host == "::1" || filepath.IsAbs(host))
}

func openDB(ctx context.Context, size int) (*database, error) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	cfg, err := pgxpool.ParseConfig(dsn)
	if dsn == "" || err != nil || !localTestDB(cfg.ConnConfig.Host, cfg.ConnConfig.Database) {
		return nil, errors.New("require isolated local PG16 gateway_ledger_test")
	}
	for _, f := range cfg.ConnConfig.Fallbacks {
		if !localTestDB(f.Host, cfg.ConnConfig.Database) {
			return nil, errors.New("non-local PG fallback")
		}
	}
	cfg.ConnConfig.ConnectTimeout = 3 * time.Second
	admin, err := pgx.ConnectConfig(ctx, cfg.ConnConfig.Copy())
	if err != nil {
		return nil, errors.New("test database unavailable")
	}
	var b [10]byte
	rand.Read(b[:])
	db := &database{admin: admin, schema: "g16_" + hex.EncodeToString(b[:])}
	db.role = db.schema + "_app"
	if err := db.setup(ctx, cfg, size); err != nil {
		return nil, errors.Join(err, db.close())
	}
	return db, nil
}

func (db *database) setup(ctx context.Context, cfg *pgxpool.Config, size int) error {
	var v int
	if err := db.admin.QueryRow(ctx, "SELECT current_setting('server_version_num')::int, current_setting('server_version')").Scan(&v, &db.version); err != nil || v/10000 != 16 {
		return errors.New("need PostgreSQL 16")
	}
	if _, err := db.admin.Exec(ctx, "BEGIN; CREATE ROLE "+db.role+" NOLOGIN; CREATE SCHEMA "+db.schema+"; GRANT USAGE ON SCHEMA "+db.schema+" TO "+db.role+"; SET search_path TO "+db.schema+"; COMMIT"); err != nil {
		return errors.New("cannot provision isolated test schema")
	}
	db.created = true
	for _, name := range []string{"001_ledger.sql", "002_ledger_guards.sql", "runtime.sql"} {
		sql, err := os.ReadFile(filepath.Join("migrations", name))
		if err != nil {
			return err
		}
		if _, err = db.admin.Exec(ctx, strings.ReplaceAll(string(sql), `:"ledger_role"`, db.role)); err != nil {
			return errors.New("test migration failed: " + name)
		}
	}
	cfg.MinConns, cfg.MinIdleConns, cfg.MaxConns = 0, 0, int32(size)
	for k, v := range map[string]string{"role": db.role, "search_path": db.schema, "application_name": db.schema, "statement_timeout": "10000", "idle_in_transaction_session_timeout": "10000"} {
		cfg.ConnConfig.RuntimeParams[k] = v
	}
	var err error
	db.pool, err = pgxpool.NewWithConfig(ctx, cfg)
	if err != nil || db.pool.Ping(ctx) != nil {
		return errors.New("test runtime pool unavailable")
	}
	return nil
}

func (db *database) fund(ctx context.Context, grants []app.Grant) error {
	db.grants = grants
	for _, g := range grants {
		_, err := db.admin.Exec(ctx, `INSERT INTO budget_accounts(account_id,tenant_id,project_id,limit_nanos)
   VALUES($1,$1,NULL,9000000000000000),($2,$1,$2,9000000000000000)`, g.Principal.Tenant, g.Principal.Project)
		if err != nil {
			return errors.New("synthetic funding failed")
		}
	}
	return nil
}

func (db *database) close() error {
	if db.pool != nil {
		db.pool.Close()
	}
	ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	defer db.admin.Close(ctx)
	if db.created {
		if db.admin.PgConn().TxStatus() != 'I' {
			_, _ = db.admin.Exec(ctx, "ROLLBACK")
		}
		if db.retain {
			return errors.New("retained isolated audit schema " + db.schema + " and NOLOGIN role " + db.role)
		}
		// Only identifiers freshly created above, never user-supplied names.
		if _, err := db.admin.Exec(ctx, "DROP SCHEMA "+db.schema+" CASCADE; DROP ROLE "+db.role); err != nil {
			return errors.New("check cleanup of test schema " + db.schema)
		}
	}
	return nil
}

type waits struct {
	PoolAcquires, PoolEmptyAcquires, PoolCancelled int64
	PoolAcquireTime, PoolEmptyWait                 time.Duration
	PGSamples, BlockedSamples, PeakBlocked         int
	OldestObservedWait                             time.Duration
	ProbeReleased                                  bool
}

func (db *database) monitor(ctx context.Context, probe bool, g *gate) (func() (waits, error), error) {
	baseline := db.pool.Stat()
	if probe {
		if _, err := db.admin.Exec(ctx, `BEGIN; SELECT account_id FROM budget_accounts WHERE project_id IS NULL ORDER BY account_id LIMIT 1 FOR UPDATE`); err != nil {
			return nil, errors.New("cannot arm contention probe")
		}
	}
	var w waits
	finish := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		ticker := time.NewTicker(5 * time.Millisecond)
		defer ticker.Stop()
		start := time.Now()
		var arrived time.Time
		for {
			select {
			case <-finish:
				done <- nil
				return
			case <-ctx.Done():
				done <- ctx.Err()
				return
			case <-ticker.C:
			}
			poll, cancel := context.WithTimeout(ctx, time.Second)
			var count int
			var us int64
			// Only the randomly named runtime pool. A sample counts blocked
			// backends, not all lock holders, and never returns SQL text.
			if probe && !w.ProbeReleased {
				_, _ = db.admin.Exec(poll, "SELECT pg_stat_clear_snapshot()")
			}
			err := db.admin.QueryRow(poll, `SELECT count(DISTINCT a.pid),
    COALESCE(max(extract(epoch FROM clock_timestamp()-l.waitstart)*1000000),0)::bigint
    FROM pg_stat_activity a JOIN pg_locks l ON l.pid=a.pid AND NOT l.granted
    WHERE a.datname=current_database() AND a.application_name=$1
      AND a.wait_event_type='Lock' AND cardinality(pg_blocking_pids(a.pid))>0`, db.schema).Scan(&count, &us)
			cancel()
			if err != nil {
				done <- errors.New("PG lock sampling failed")
				return
			}
			w.PGSamples++
			w.PeakBlocked = max(w.PeakBlocked, count)
			w.OldestObservedWait = max(w.OldestObservedWait, time.Duration(us)*time.Microsecond)
			if count > 0 {
				w.BlockedSamples++
			}
			if probe && !w.ProbeReleased {
				active := g.snapshot().Active
				if active > 0 && arrived.IsZero() {
					arrived = time.Now()
				}
				if (count > 0 && active > cap(g.slots)) || (!arrived.IsZero() && time.Since(arrived) > 250*time.Millisecond) || time.Since(start) > 5*time.Second {
					if _, err := db.admin.Exec(ctx, "ROLLBACK"); err != nil {
						done <- errors.New("cannot release probe")
						return
					}
					w.ProbeReleased = true
				}
			}
		}
	}()
	return func() (waits, error) {
		close(finish)
		err := <-done
		if probe && !w.ProbeReleased {
			_, _ = db.admin.Exec(ctx, "ROLLBACK")
			err = errors.Join(err, errors.New("probe did not run"))
		}
		end := db.pool.Stat()
		w.PoolAcquires = end.AcquireCount() - baseline.AcquireCount()
		w.PoolEmptyAcquires = end.EmptyAcquireCount() - baseline.EmptyAcquireCount()
		w.PoolCancelled = end.CanceledAcquireCount() - baseline.CanceledAcquireCount()
		w.PoolAcquireTime = end.AcquireDuration() - baseline.AcquireDuration()
		w.PoolEmptyWait = end.EmptyAcquireWaitTime() - baseline.EmptyAcquireWaitTime()
		return w, err
	}, nil
}

type ledger struct {
	ReconcileDifferences                                         [4]int
	ReconciliationChecked                                        bool
	Requests, Attempts, Settled, Pending, Held, Outbox, Postings int
	Reserved, PendingNanos, ChargedNanos                         int64
}

func (db *database) audit(ctx context.Context) (ledger, string) {
	var a ledger
	err := db.admin.QueryRow(ctx, `SELECT (SELECT count(*) FROM gateway_requests),count(*),
 count(*) FILTER(WHERE billing_status='SETTLED'),count(*) FILTER(WHERE billing_status='PENDING'),
 count(*) FILTER(WHERE billing_status='HELD'),(SELECT count(*) FROM outbox),(SELECT count(*) FROM budget_postings),
 coalesce(sum(reserved_nanos),0),coalesce(sum(reserved_nanos) FILTER(WHERE billing_status='PENDING'),0),
 coalesce(sum(charged_nanos),0) FROM attempts`).Scan(&a.Requests, &a.Attempts, &a.Settled, &a.Pending, &a.Held, &a.Outbox, &a.Postings, &a.Reserved, &a.PendingNanos, &a.ChargedNanos)
	if err != nil {
		return a, "ledger_totals_unavailable"
	}
	sql, err := os.ReadFile("contracts/reconcile.sql")
	if err != nil {
		return a, "reconciliation_unavailable"
	}
	results, err := db.admin.PgConn().Exec(ctx, string(sql)).ReadAll()
	if err != nil || len(results) != 6 {
		if db.admin.PgConn().TxStatus() != 'I' {
			_, _ = db.admin.Exec(ctx, "ROLLBACK")
		}
		return a, "reconciliation_unavailable"
	}
	a.ReconciliationChecked = true
	for i, r := range results[1:5] {
		a.ReconcileDifferences[i] = len(r.Rows)
		if !r.CommandTag.Select() {
			a.ReconciliationChecked = false
		}
	}
	if !a.ReconciliationChecked {
		return a, "reconciliation_unavailable"
	}
	if a.ReconcileDifferences != [4]int{} {
		return a, "reconciliation_mismatch"
	}
	if a.Held != 0 || a.Requests != a.Attempts || a.Outbox != 2*a.Attempts || a.Postings != 4*a.Attempts {
		return a, "unclosed_ledger"
	}
	return a, ""
}

type attemptEvidence struct {
	Status, BillingStatus       string
	ReservedNanos, ChargedNanos int64
}

// Match the locally generated request IDs to the exact fixture POST sequence
// range for this stage. Neither IDs nor credentials go to the retained file.
func (db *database) match(ctx context.Context, rows []sample, previous int, u upstreamStats) (int, error) {
	var ids []string
	var index []int
	for i := range rows {
		if rows[i].Outcome != "missed" && rows[i].RequestID != "" {
			index = append(index, i)
			ids = append(ids, rows[i].RequestID)
		}
	}
	if len(ids) == 0 {
		return 0, nil
	}
	found, err := db.admin.Query(ctx, `SELECT x.n,r.tenant_id::text, r.project_id::text, r.principal_id::text,
   coalesce(a.provider_request_id,''),a.status,a.billing_status,a.reserved_nanos,a.charged_nanos
 FROM unnest($1::text[]) WITH ORDINALITY AS x(id,n)
 JOIN gateway_requests r ON r.request_id=x.id::uuid
 JOIN attempts a ON a.request_id=r.request_id
 WHERE a.attempt_no=1 AND a.status=r.status AND a.price_version='lab-1' AND r.config_version='mock-0001'`, ids)
	if err != nil {
		return 0, errors.New("attempt comparison unavailable")
	}
	defer found.Close()
	seen := make(map[int]bool)
	for found.Next() {
		var i int
		var tenant, project, principal, provider, status, billing string
		var reserved, charged int64
		if err := found.Scan(&i, &tenant, &project, &principal, &provider, &status, &billing, &reserved, &charged); err != nil {
			return len(seen), errors.New("cannot read comparison")
		}
		n, err := strconv.Atoi(strings.TrimPrefix(provider, "fake-"))
		if err != nil || provider != "fake-"+strconv.Itoa(n) || n <= previous || n > previous+u.Physical || seen[n] || u.Outcomes[n] == "" {
			continue
		}
		row := &rows[index[i-1]]
		p := db.grants[row.Tenant].Principal
		if tenant != string(p.Tenant) || project != string(p.Project) || principal != string(p.ID) {
			continue
		}
		// Bind by identity first. A client cancellation can race a
		// successful terminal record and cannot determine the bill.
		row.PhysicalNumber = n
		row.UpstreamOutcome = u.Outcomes[n]
		row.Attempt = &attemptEvidence{Status: status, BillingStatus: billing, ReservedNanos: reserved, ChargedNanos: charged}
		seen[n] = true
	}
	if found.Err() != nil {
		return len(seen), errors.New("attempt comparison failed")
	}
	return len(seen), nil
}

// Validate amounts and terminal states after matching. Compare this stage's
// rows to the change in cumulative ledger totals, never to provider callbacks.
func (s *stage) checkLedger(prev ledger, events int) {
	a := *s.LedgerCumulative
	cost := int64(2000 + 8000*events)
	var settled, pending int
	invalid := false
	for _, row := range s.Rows {
		b := row.Attempt
		if b == nil {
			continue
		}
		if b.ReservedNanos != cost {
			invalid = true
		}
		switch b.BillingStatus {
		case "SETTLED":
			settled++
			if b.ChargedNanos != cost || b.Status != "SUCCEEDED" && b.Status != "CANCELLED" {
				invalid = true
			}
			if row.ClientCancelled {
				s.CancelledSettled++
				if b.ChargedNanos > math.MaxInt64-s.CancelledChargedNanos {
					invalid = true
				} else {
					s.CancelledChargedNanos += b.ChargedNanos
				}
			}
		case "PENDING":
			pending++
			if b.ChargedNanos != 0 || b.Status != "CANCELLED" {
				invalid = true
			}
			if row.ClientCancelled {
				s.CancelledPending++
			}
		default:
			invalid = true
		}
	}
	if invalid || a.Attempts-prev.Attempts != s.Upstream.Physical ||
		a.Settled-prev.Settled != settled || a.Pending-prev.Pending != pending ||
		a.Reserved != int64(a.Attempts)*cost || a.ChargedNanos != int64(a.Settled)*cost ||
		a.PendingNanos != int64(a.Pending)*cost || a.Attempts != a.Settled+a.Pending {
		s.Issues = append(s.Issues, "physical_or_billing_mismatch")
	}
}
