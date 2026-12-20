//go:build ledger_integration

package ledger_test

import (
	"context"
	"errors"
	"io"
	"net"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/store"
)

// Discard a real PostgreSQL CommandComplete after the server has committed.
// The next connection must observe the effects without relying on this client.
type lostCommit struct {
	net.Conn
	armed   *atomic.Bool
	matched int
}

func (c *lostCommit) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	const tag = "COMMIT\x00"
	for _, b := range p[:n] {
		if b != tag[c.matched] {
			c.matched = 0
		}
		if b == tag[c.matched] {
			c.matched++
		}
		if c.matched == len(tag) {
			c.matched = 0
			if c.armed.CompareAndSwap(true, false) {
				_ = c.Close()
				return 0, io.ErrUnexpectedEOF
			}
		}
	}
	return n, err
}

func TestCommitUnknown(t *testing.T) {
	db, l, r := fixture(t, 16_000_000)
	cfg := db.pool.Config()
	cfg.MaxConns = 1
	var armed atomic.Bool
	cfg.ConnConfig.AfterNetConnect = func(_ context.Context, _ *pgconn.Config, c net.Conn) (net.Conn, error) {
		return &lostCommit{Conn: c, armed: &armed}, nil
	}
	pool, err := pgxpool.NewWithConfig(db.ctx, cfg)
	check(t, err)
	defer pool.Close()
	var seq atomic.Int32
	faulty := store.New(pool, func() (string, error) { return id(2000 + int(seq.Add(1))), nil })
	lost := func(fn func() error) {
		t.Helper()
		armed.Store(true)
		if err := fn(); err == nil || armed.Load() {
			t.Fatalf("expected failed commit acknowledgement: %v", err)
		}
		// pgx destroys broken connections asynchronously. Reacquiring
		// the sole slot is a barrier for the destruction and release.
		check(t, pool.Ping(db.ctx))
		if pool.Stat().AcquiredConns() != 0 {
			t.Fatal("connection still acquired")
		}
	}
	lost(func() error {
		k, err := faulty.Reserve(db.ctx, r)
		if k != (domain.Lease{}) {
			t.Fatal("unconfirmed lease returned")
		}
		return err
	})
	_, err = l.Reserve(db.ctx, distinct(r, 5))
	if c, ok := errors.AsType[*domain.Conflict](err); !ok || c.RequestID != r.Request.ID || c.Reason != domain.RequestExists {
		t.Fatal("missing committed winner")
	}
	db.counts(t, 1, 1, 1, 3)
	db.balances(t, 3, 8_000_000, 0)

	// Use a separately confirmed lease for testing a lost send permit.
	r = next(r)
	k, err := l.Reserve(db.ctx, r)
	check(t, err)
	lost(func() error {
		permit, err := faulty.BeginSendWithPermit(db.ctx, k)
		if permit != nil {
			t.Fatal("unconfirmed send permit returned")
		}
		return err
	})
	expectError(t, l.BeginSend(db.ctx, k), domain.ErrInvalidTransition)
	db.assert(t, "SELECT count(*) FROM attempts WHERE status='SENDING' AND billing_status='HELD'", 1)
	o := domain.Outcome{Lease: k, Status: domain.AttemptUnknown, RequestStatus: domain.RequestUnknown,
		ProviderRequestID: "lost", Evidence: domain.Evidence{Execution: domain.PossiblySent}}
	lost(func() error { return faulty.Finish(db.ctx, o) })
	check(t, l.Finish(db.ctx, o))
	db.balances(t, 3, 16_000_000, 0)
	db.counts(t, 2, 2, 3, 9)
	b := store.Bill{ProviderRef: r.Candidate.Provider, ProviderRequestID: "lost", Line: "line", Revision: 1, Amount: 4_000_000}
	lost(func() error { return faulty.ApplyBill(db.ctx, k, b) })
	check(t, l.ApplyBill(db.ctx, k, b))
	b.Revision, b.Amount = 2, 3_000_000
	lost(func() error { return faulty.ApplyBill(db.ctx, k, b) })
	check(t, l.ApplyBill(db.ctx, k, b))
	db.balances(t, 3, 8_000_000, 3_000_000)
	db.counts(t, 2, 2, 5, 15)
	db.assert(t, "SELECT steps_used,attempts_used,current_parallel FROM tasks", 2, 2, 1)
	db.healthy(t)
}
