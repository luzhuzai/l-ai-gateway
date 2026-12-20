//go:build ledger_integration

package ledger_test

import (
	"testing"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

func (db *database) reconcile(t *testing.T) [4]int {
	t.Helper()
	results, err := db.admin.PgConn().Exec(db.ctx, string(read(t, "contracts/reconcile.sql"))).ReadAll()
	check(t, err)
	if len(results) != 6 || results[0].CommandTag.String() != "BEGIN" || results[5].CommandTag.String() != "COMMIT" {
		t.Fatal("expected transaction around four result sets")
	}
	var counts [4]int
	for i, result := range results[1:5] {
		if !result.CommandTag.Select() {
			t.Fatal("missing reconciliation query")
		}
		counts[i] = len(result.Rows)
	}
	t.Logf("reconcile rows %v", counts)
	return counts
}

func TestReconcile(t *testing.T) {
	for _, tc := range []struct {
		name, damage string
		want         [4]int
	}{
		{"balance", "UPDATE budget_accounts SET held_nanos=held_nanos+1 WHERE project_id IS NULL", [4]int{1, 0, 0, 0}},
		{"missing layer", "UPDATE budget_accounts SET project_id='" + id(90) + "' WHERE project_id IS NOT NULL AND task_id IS NULL", [4]int{1, 3, 0, 5}},
		{"task counters", "UPDATE tasks SET current_parallel=0", [4]int{0, 0, 1, 0}},
		{"event owner", `UPDATE outbox SET request_id=(SELECT request_id FROM attempts WHERE billing_status='HELD') WHERE event_kind='SETTLED'`, [4]int{0, 0, 0, 3}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, l, r := fixture(t, 50_000_000)
			o := sent(t, db, l, r)
			check(t, l.Finish(db.ctx, o))
			_, err := l.Reserve(db.ctx, next(r))
			check(t, err)
			p := distinct(next(r), 2)
			p.Request.Ref = domain.TaskRef{}
			p.Request.KeyHMAC[0]++
			pending := sent(t, db, l, p)
			pending.Evidence = domain.Evidence{Execution: domain.Executed}
			check(t, l.Finish(db.ctx, pending))
			db.counts(t, 3, 3, 5, 13)
			if got := db.reconcile(t); got != [4]int{} {
				t.Fatalf("healthy: %v", got)
			}
			db.exec(t, tc.damage)
			if got := db.reconcile(t); got != tc.want {
				t.Fatalf("damaged: got %v, want %v", got, tc.want)
			}
		})
	}
}
