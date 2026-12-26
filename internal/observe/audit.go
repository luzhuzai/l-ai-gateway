package observe

import (
	"context"
	"errors"
	"net/netip"
	"path/filepath"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/luzhuzai/l-ai-gateway/internal/identity"
	"github.com/luzhuzai/l-ai-gateway/internal/store/recovery"
)

// Optional, separate monitoring role. Never query with the request pool or
// grant the gateway additional access to postings or outbox payloads.
type audit struct {
	pool *pgxpool.Pool
	mu   sync.Mutex
	next time.Time
}

func newAudit(ctx context.Context, dsn string) (*audit, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	invalid := errors.New("invalid local audit database configuration")
	localHost := func(s string) bool {
		addr, err := netip.ParseAddr(s)
		return filepath.IsAbs(s) || err == nil && addr.IsLoopback() && addr.Zone() == ""
	}
	if err != nil || !localHost(cfg.ConnConfig.Host) {
		return nil, invalid
	}
	for _, alt := range cfg.ConnConfig.Fallbacks {
		if !localHost(alt.Host) {
			return nil, invalid
		}
	}
	cfg.MinConns, cfg.MinIdleConns, cfg.MaxConns = 0, 0, 1
	cfg.ConnConfig.ConnectTimeout = time.Second
	cfg.ConnConfig.RuntimeParams["default_transaction_read_only"] = "on"
	cfg.ConnConfig.RuntimeParams["statement_timeout"] = "1000"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, invalid
	}
	return &audit{pool: pool}, nil
}

// This aggregate check compares posted net changes to current balances.
// Acceptance separately runs all four contract checks at a fixed snapshot.
const differences = `WITH posted AS (
 SELECT account_id,sum(held_delta_nanos) AS held,sum(spent_delta_nanos) AS spent
 FROM budget_postings GROUP BY account_id)
 SELECT count(*) FROM budget_accounts b LEFT JOIN posted p USING(account_id)
 WHERE b.held_nanos<>coalesce(p.held,0) OR b.spent_nanos<>coalesce(p.spent,0)`

func (m *Monitor) collect(parent context.Context) []byte {
	if a := m.audit; a != nil && a.mu.TryLock() {
		if !time.Now().Before(a.next) {
			a.next = time.Now().Add(15 * time.Second)
			ctx, stop := context.WithTimeout(parent, time.Second)
			p, err := recovery.New(a.pool, identity.NewID).Pending(ctx, 24*time.Hour)
			var n int64
			if err == nil {
				err = a.pool.QueryRow(ctx, differences).Scan(&n)
			}
			stop()
			m.mu.Lock()
			if err != nil {
				m.values["gw_audit_up"] = 0
				m.values["gw_telemetry_errors_total"]++
				delete(m.values, "gw_pending_oldest_seconds")
				delete(m.values, "gw_pending_attempts")
			} else {
				m.values["gw_audit_up"] = 1
				m.values["gw_reconciliation_diff_total"] += float64(n)
				m.values["gw_pending_oldest_seconds"] = p.Oldest.Seconds()
				m.values["gw_pending_attempts"] = float64(p.Count)
			}
			m.mu.Unlock()
		}
		a.mu.Unlock()
	}
	return m.snapshot()
}
