// Command agent-go runs against a configured test gateway. See README.md.
package main

import (
	"context"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"time"

	"github.com/luzhuzai/l-ai-gateway/examples/agent-go/agent"
	sdk "github.com/luzhuzai/l-ai-gateway/sdk/go"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "agent stopped:", err)
		os.Exit(1)
	}
}

func run() error {
	dir := flag.String("state", "agent-run", "new private directory for this task")
	h3 := flag.Bool("h3", false, "prefer HTTP/3 for this test gateway")
	flag.Parse()
	cfg := sdk.Config{BaseURL: os.Getenv("GW"), Token: os.Getenv("GW_KEY"), PreferH3: *h3, MaxParallelPerTask: 2, Timeout: 90 * time.Second}
	if path := os.Getenv("GW_CA_FILE"); path != "" {
		pem, err := os.ReadFile(path)
		cfg.RootCAs = x509.NewCertPool()
		if err != nil || !cfg.RootCAs.AppendCertsFromPEM(pem) {
			return errors.New("invalid GW_CA_FILE")
		}
	}
	client, err := sdk.New(cfg)
	if err != nil {
		return err
	}
	defer client.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return agent.Run(ctx, client, *dir, os.Stdout)
}
