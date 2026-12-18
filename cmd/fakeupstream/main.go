// Command fakeupstream serves a fixed, synthetic Chat scenario on loopback.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/testprovider"
)

func main() {
	var cfg testprovider.Config
	flag.StringVar(&cfg.Listen, "listen", "127.0.0.1:0", "literal loopback host:port")
	flag.Uint64Var(&cfg.Seed, "seed", 1, "per-request replay seed")
	flag.IntVar(&cfg.Events, "events", 200, "content events per response (1-4096)")
	flag.DurationVar(&cfg.FirstDelay, "first-delay", 300*time.Millisecond, "delay before the first content")
	flag.DurationVar(&cfg.Interval, "interval", 40*time.Millisecond, "delay between SSE batches")
	flag.BoolVar(&cfg.Role, "role", false, "send an initial empty assistant SSE frame")
	flag.BoolVar(&cfg.OmitUsage, "omit-usage", false, "omit usage from JSON and SSE")
	flag.StringVar(&cfg.Framing, "framing", "", "split UTF-8 (split) or pair SSE events (merge)")
	flag.StringVar(&cfg.Fault, "fault", "", "disconnect-before, disconnect-after, oversize, 307, 308 or 429")
	flag.Parse()
	if flag.NArg() != 0 || cfg.Listen == "" || cfg.Events < 1 {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(cfg); err != nil {
		fmt.Fprintln(os.Stderr, "fakeupstream:", err)
		os.Exit(1)
	}
}

func run(cfg testprovider.Config) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	output := log.New(os.Stdout, "", 0)
	cfg.Observe = func(e testprovider.Evidence) {
		line, err := json.Marshal(e)
		if err == nil {
			output.Print(string(line))
		}
	}
	s, err := testprovider.Start(cfg)
	if err != nil {
		return err
	}
	output.Println("listening", s.URL)
	select {
	case <-ctx.Done():
	case <-s.Done():
	}
	return s.Close()
}
