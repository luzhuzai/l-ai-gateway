package tasks_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/luzhuzai/l-ai-gateway/internal/identity"
	taskstore "github.com/luzhuzai/l-ai-gateway/internal/store/task"
	"github.com/luzhuzai/l-ai-gateway/internal/task"
)

// End only this test's dedicated subscription, never a pooled query.
type sessions struct {
	*taskstore.Store
	connected chan context.CancelFunc
	notified  chan struct{}
}

func (s *sessions) Listen(parent context.Context, wake func()) error {
	ctx, disconnect := context.WithCancel(parent)
	defer disconnect()
	ready := false
	return s.Store.Listen(ctx, func() {
		wake()
		if !ready {
			ready = true
			select {
			case s.connected <- disconnect:
			case <-ctx.Done():
			}
		} else {
			select {
			case s.notified <- struct{}{}:
			default:
			}
		}
	})
}

func TestPGListenerReconnect(t *testing.T) {
	f := start(t)
	pool, err := pgxpool.New(f.ctx, f.cfg.DatabaseURL)
	check(t, err)
	defer pool.Close()
	src := &sessions{Store: taskstore.New(pool, identity.NewID, true), connected: make(chan context.CancelFunc), notified: make(chan struct{}, 1)}
	check(t, src.CheckPermissions(f.ctx))
	stop := task.NewWatcher(src).Start()
	defer stop()
	for range 2 {
		var disconnect context.CancelFunc
		select {
		case disconnect = <-src.connected:
		case <-time.After(4 * time.Second):
			t.Fatal("subscription not established")
		}
		f.exec(t, "NOTIFY gateway_tasks")
		select {
		case <-src.notified:
		case <-time.After(3 * time.Second):
			t.Fatal("notification not received")
		}
		disconnect()
	}
	stop()
	f.exec(t, "REVOKE UPDATE (status) ON tasks FROM "+f.role)
	if src.CheckPermissions(f.ctx) == nil {
		t.Fatal("missing management privilege accepted")
	}
	f.audit(t, 0, 0, 0, 0, 0)
}
