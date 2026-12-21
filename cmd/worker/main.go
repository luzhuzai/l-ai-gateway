// Command worker runs bounded ledger recovery jobs. It has no provider client.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
	"github.com/luzhuzai/l-ai-gateway/internal/recovery"
	pg "github.com/luzhuzai/l-ai-gateway/internal/store/recovery"
)

type options struct {
	job, dir, bill  string
	limit           int
	cycle, interval time.Duration
}

func main() {
	var o options
	flag.StringVar(&o.job, "job", "sweep", "sweep, import or reviews")
	flag.StringVar(&o.dir, "dir", "", "optional shared persistent directory for database outages")
	flag.StringVar(&o.bill, "bill", "", "one verified supplier record (JSON file, import only)")
	flag.IntVar(&o.limit, "limit", 64, "max rows per sweep stage (1-256)")
	flag.DurationVar(&o.cycle, "pending-cycle", 24*time.Hour, "alert when a pending hold reaches this age")
	flag.DurationVar(&o.interval, "interval", 0, "delay between sweeps (0 for one batch)")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if flag.NArg() != 0 || run(ctx, o) != nil {
		// Database and filesystem errors can contain connection or evidence data.
		slog.Error("worker job failed")
		os.Exit(1)
	}
}

func run(ctx context.Context, o options) error {
	if o.limit < 1 || o.limit > pg.MaxBatch || o.cycle <= 0 || o.interval < 0 || o.interval > 0 && o.job != "sweep" ||
		(o.job == "import") != (o.bill != "") {
		return domain.InvalidRequest
	}
	dir := recovery.Directory(o.dir)
	if o.job != "sweep" && o.job != "import" && o.job != "reviews" {
		return domain.InvalidRequest
	}
	dsn := os.Getenv("WORKER_DATABASE_URL")
	if dsn == "" {
		return domain.InvalidRequest
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return err
	}
	cfg.ConnConfig.ConnectTimeout = 4 * time.Second
	cfg.MaxConns = 4
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	w := pg.New(pool, identity.NewID)
	if o.job == "reviews" {
		read, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		out := json.NewEncoder(os.Stdout)
		return w.Reviews(read, dir, func(r recovery.Review) error { return out.Encode(r) })
	}
	if o.job == "import" {
		info, err := os.Stat(o.bill)
		if err != nil || !info.Mode().IsRegular() {
			return domain.InvalidRequest
		}
		file, err := os.Open(o.bill)
		if err != nil {
			return err
		}
		defer file.Close()
		bill, err := recovery.DecodeBill(file)
		if err != nil {
			return err
		}
		write, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		reason, err := w.Import(write, bill, dir)
		if err == nil && reason != "" {
			slog.Warn("manual review queued", "reason", reason)
		}
		return err
	}
	for {
		err := sweep(ctx, w, dir, o)
		if o.interval == 0 {
			return err
		}
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			slog.Error("incomplete sweep, retrying next cycle")
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(o.interval):
		}
	}
}

func sweep(ctx context.Context, w *pg.Worker, dir recovery.Directory, o options) error {
	// A blocked recovery batch must not consume the ageing probe or
	// publication budget. Each stage still observes process cancellation.
	scan, cancel := context.WithTimeout(ctx, 30*time.Second)
	recoverErr := w.Recover(scan, o.limit)
	cancel()
	p, ageErr := w.Pending(ctx, o.cycle)
	if ageErr == nil {
		level := slog.LevelInfo
		if p.Alert {
			level = slog.LevelWarn
		}
		slog.Log(ctx, level, "pending holds", "count", p.Count, "gw_pending_oldest_seconds", p.Oldest.Seconds(), "alert", p.Alert)
	}
	replay, done := context.WithTimeout(ctx, 30*time.Second)
	replayErr := w.Replay(replay, dir, o.limit)
	done()
	delivery, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	dispatchErr := w.Dispatch(delivery, o.limit, dir)
	return errors.Join(recoverErr, ageErr, replayErr, dispatchErr)
}
