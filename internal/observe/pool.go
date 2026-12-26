package observe

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PoolTimer is installed before the pool is opened. Attach the registry
// once the app owns both. Never inspect SQL, query arguments or DB errors.
type PoolTimer struct{ Monitor atomic.Pointer[Monitor] }
type acquireStart struct{}

func (*PoolTimer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	return ctx
}

func (*PoolTimer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func (*PoolTimer) TraceAcquireStart(ctx context.Context, _ *pgxpool.Pool, _ pgxpool.TraceAcquireStartData) context.Context {
	return context.WithValue(ctx, acquireStart{}, time.Now())
}

func (p *PoolTimer) TraceAcquireEnd(ctx context.Context, _ *pgxpool.Pool, _ pgxpool.TraceAcquireEndData) {
	if m := p.Monitor.Load(); m != nil {
		m.elapsed("gw_queue_seconds", `stage="pool_acquire",protocol="shared"`, ctx.Value(acquireStart{}).(time.Time))
	}
}
