package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/app"
	"github.com/luzhuzai/l-ai-gateway/internal/bootstrap"
)

func main() {
	addr := flag.String("listen", "127.0.0.1:8080", "TCP host:port (port 0 selects a free port)")
	config := flag.String("config", "", "private JSON configuration for TLS chat (empty serves health only)")
	flag.Parse()
	if *addr == "" || flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: gateway [-listen host:port] [-config file]")
		os.Exit(2)
	}
	if err := run(*addr, *config); err != nil {
		fmt.Fprintln(os.Stderr, "gateway:", err)
		os.Exit(1)
	}
}

func run(addr, path string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var cfg app.Config
	if path != "" {
		var err error
		cfg, err = bootstrap.Load(path)
		if err != nil {
			return err
		}
	}
	start, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ln, err := (&net.ListenConfig{}).Listen(start, "tcp", addr)
	if err != nil {
		return fmt.Errorf("listen %q: %w", addr, err)
	}
	if path != "" {
		server, err := app.New(start, ln, cfg)
		if err != nil {
			return fmt.Errorf("configuration: %w", err)
		}
		fmt.Println("listening", ln.Addr())
		return server.Serve(ctx)
	}
	fmt.Println("listening", ln.Addr())
	return bootstrap.Serve(ctx, ln, bootstrap.HealthHandler())
}
