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
	"slices"
	"testing"
	"time"
)

func TestBenchAudit(t *testing.T) {
	if os.Getenv("TEST_DATABASE_URL") == "" {
		t.Fatal("requires isolated PG16")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	bin := filepath.Join(t.TempDir(), "bench")
	if err := exec.CommandContext(ctx, "go", "build", "-o", bin, ".").Run(); err != nil {
		t.Fatal(err)
	}
	run := func(t *testing.T, dir string, args ...string) report {
		t.Helper()
		cmd := exec.CommandContext(ctx, bin, append([]string{"-pg", "-path=h2", "-rounds=3"}, args...)...)
		cmd.Dir = dir
		out, err := cmd.Output()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 {
			t.Fatalf("expected invalid run: %v", err)
		}
		var r report
		if json.Unmarshal(out, &r) != nil {
			t.Fatalf("missing failure report (%d bytes)", len(out))
		}
		for _, secret := range []string{"RequestID", "Bearer", "Authorization", "fixture-secret", "gateway_ledger_test", "fake-"} {
			if bytes.Contains(out, []byte(secret)) {
				t.Fatal("report includes private metadata")
			}
		}
		return r
	}
	t.Run("late cancellation", func(t *testing.T) {
		r := run(t, "..", "-n=10", "-rps=10", "-cancel=100", "-events=2", "-framing=merge")
		if len(r.Stages) != 1 {
			t.Fatalf("continued after invalid stage: %d stages", len(r.Stages))
		}
		s := r.Stages[0]
		if s.Steady.Cancelled != 10 || s.Upstream.Complete != 10 || s.MatchedAttempts != 10 || !slices.Equal(s.Issues, []string{"cancellation_not_propagated"}) {
			t.Fatalf("invalid cancellation classification: matches=%d issues=%v", s.MatchedAttempts, s.Issues)
		}
		a := s.LedgerCumulative
		if a == nil || a.Settled+a.Pending != 10 || s.CancelledSettled != a.Settled || s.CancelledPending != a.Pending ||
			s.CancelledChargedNanos != a.ChargedNanos || s.CancellationMisses != 10 || s.ClientCancellations != 10 {
			t.Fatal("incomplete cancellation accounting")
		}
		for _, row := range s.Rows {
			if !row.ClientCancelled || row.Attempt == nil || row.UpstreamOutcome != "complete" || s.Upstream.Outcomes[row.PhysicalNumber] != row.UpstreamOutcome {
				t.Fatal("missing per-call evidence")
			}
		}
	})
	t.Run("second reconciliation", func(t *testing.T) {
		// A private read-only fixture simulates findings in two result sets.
		dir := t.TempDir()
		migrations, err := filepath.Abs("../migrations")
		if err != nil {
			t.Fatal(err)
		}
		if err = os.Symlink(migrations, filepath.Join(dir, "migrations")); err != nil {
			t.Fatal(err)
		}
		if err = os.Mkdir(filepath.Join(dir, "contracts"), 0700); err != nil {
			t.Fatal(err)
		}
		const sql = `BEGIN READ ONLY;
SELECT 'fixture-secret' WHERE (SELECT count(*) FROM attempts)>1;
SELECT 1 WHERE false;
SELECT 1 WHERE false;
SELECT 'fixture-secret' WHERE (SELECT count(*) FROM attempts)>1;
COMMIT;`
		if err = os.WriteFile(filepath.Join(dir, "contracts", "reconcile.sql"), []byte(sql), 0600); err != nil {
			t.Fatal(err)
		}
		r := run(t, dir, "-n=1", "-rps=5", "-cancel=0")
		if len(r.Stages) != 2 || len(r.Stages[0].Issues) != 0 || r.Stages[0].MatchedAttempts != 1 {
			t.Fatal("lost prior evidence or continued after mismatch")
		}
		s := r.Stages[1]
		if !s.AuditFailed || s.Round != 2 || s.Steady.Planned != 1 || s.Steady.Completed != 1 || s.MatchedAttempts != 1 || len(s.Rows) != 1 || s.LedgerCumulative == nil ||
			s.LedgerCumulative.Attempts != 2 || s.LedgerCumulative.ReconcileDifferences != [4]int{1, 0, 0, 1} || !slices.Contains(s.Issues, "reconciliation_mismatch") {
			t.Fatal("incomplete failure evidence")
		}
	})
}
