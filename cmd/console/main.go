// Command console is the isolated Console composition root. S00 binds
// reviewed factories here. Empty slots deliberately serve no business routes.
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	app "github.com/luzhuzai/l-ai-gateway/internal/app/phase2"
)

func main() {
	check := flag.Bool("check", false, "validate registrations without listening")
	addr := flag.String("listen", "", "explicit loopback IP:port")
	cert := flag.String("cert", "", "TLS certificate file")
	key := flag.String("key", "", "TLS private key file")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	config := app.Config{Slots: app.Slots{}}
	if err := app.ListenLocal(ctx, app.Console, config, *addr, *cert, *key, *check); err != nil {
		log.Fatal("console configuration or listener failed")
	}
}
