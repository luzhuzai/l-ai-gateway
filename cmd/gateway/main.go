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

	"github.com/luzhuzai/l-ai-gateway/internal/bootstrap"
)

func main() {
	addr := flag.String("listen", "127.0.0.1:8080", "TCP host:port (port 0 selects a free port)")
	flag.Parse()
	if *addr == "" || flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: gateway [-listen host:port]")
		os.Exit(2)
	}
	if err := run(*addr); err != nil {
		fmt.Fprintln(os.Stderr, "gateway:", err)
		os.Exit(1)
	}
}

func run(addr string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	start, cancel := context.WithTimeout(ctx, 5*time.Second)
	ln, err := (&net.ListenConfig{}).Listen(start, "tcp", addr)
	cancel()
	if err != nil {
		return fmt.Errorf("listen %q: %w", addr, err)
	}
	fmt.Println("listening", ln.Addr())
	return bootstrap.Serve(ctx, ln, bootstrap.HealthHandler())
}
