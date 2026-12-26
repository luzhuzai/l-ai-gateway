// Command policycheck lints an offline test fixture without resolving origins
// or credentials. It never publishes a configuration.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/config"
)

func main() {
	path := flag.String("file", "", "test policy JSON file")
	flag.Parse()
	if *path == "" || flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: policycheck -file policy.json")
		os.Exit(2)
	}
	if err := check(*path, time.Now(), os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func check(path string, now time.Time, out io.Writer) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("policy: cannot open file")
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, config.MaxBytes+1))
	if err != nil {
		return fmt.Errorf("policy: cannot read file")
	}
	s, err := config.Parse(b, "test-only", now)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "OK environment=test-only version=%s deployments=%d\n", s.Domain().Policy().Version, len(s.Deployments()))
	return err
}
