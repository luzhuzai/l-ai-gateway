//go:build bench_integration

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Real SDK, one connection, 100 credits, 120 calls in 400 ms. Even the
// earliest provider response cannot free a stream before the window ends.
func TestV46StreamCredit(t *testing.T) {
	if os.Getenv("TEST_DATABASE_URL") == "" {
		t.Fatal("requires isolated PG16")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	binary := filepath.Join(t.TempDir(), "bench")
	if err := exec.CommandContext(ctx, "go", "build", "-o", binary, ".").Run(); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, binary, "-pg", "-path=lquic", "-n=120", "-rps=300", "-workers=128", "-slots=128", "-cancel=0", "-first=900ms", "-gap=40ms")
	cmd.Dir = ".."
	out, err := cmd.Output()
	var r report
	if json.Unmarshal(out, &r) != nil || len(r.Stages) != 1 {
		t.Fatal("no stage evidence")
	}
	s := r.Stages[0]
	if s.Steady.Completed != 120 || s.Gateway.Arrivals != 120 || s.Gateway.Peak > 100 || s.Gateway.Queued != 0 || s.MatchedAttempts != 120 || s.LedgerCumulative == nil || s.LedgerCumulative.Settled != 120 {
		t.Fatal("expected credit saturation without request or accounting failures")
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 || s.Steady.LoadValid || s.Steady.Launched != 120 || s.Steady.Sent != 100 || s.Steady.Late != 20 || s.Steady.Unconfirmed != 0 || s.Steady.InvalidReason != "under_99_percent" {
		t.Fatalf("incorrect window verdict: sent=%d valid=%t exit=%v", s.Steady.Sent, s.Steady.LoadValid, err)
	}
	// An independently forged success must also fail raw-row verification.
	r.Stages[0].Issues = nil
	r.Stages[0].Steady.Sent = 120
	r.Stages[0].Steady.Late = 0
	r.Stages[0].Steady.ArrivalsInWindow = 120
	r.Stages[0].Steady.InvalidReason = ""
	r.Stages[0].Steady.LoadValid = true
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	check := exec.CommandContext(ctx, "python3", "check.py", "-")
	check.Stdin = bytes.NewReader(raw)
	output, err := check.CombinedOutput()
	if err == nil || !bytes.Contains(output, []byte("window")) {
		t.Fatal("checker failed to independently detect late sends")
	}
}
