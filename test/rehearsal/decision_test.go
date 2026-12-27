package rehearsal

import "testing"

// Mutations affect the evidence copy only. Each incident must independently
// veto a fully reconciled round even when every other signal is healthy.
func TestV51Veto(t *testing.T) {
	ok := evidence{foreignHTTP: 404, physical: 1, requests: 1, attempts: 1, charges: 1,
		spent: 18000, expected: 18000, ready: true, watermark: true, reconciled: true}
	if ok.decision() != local {
		t.Fatal("healthy local control rejected")
	}
	for _, tc := range []struct {
		name   string
		inject func(*evidence)
	}{
		{"cross_tenant", func(e *evidence) { e.foreignHTTP = 200 }},
		{"duplicate_send", func(e *evidence) { e.physical++ }},
		{"duplicate_charge", func(e *evidence) { e.charges++ }},
		{"extra_debit", func(e *evidence) { e.spent *= 2 }},
		{"outage", func(e *evidence) { e.ready = false }},
		{"missing_watermark", func(e *evidence) { e.watermark = false }},
		{"pending", func(e *evidence) { e.unresolved++ }},
		{"outbox", func(e *evidence) { e.backlog++ }},
		{"missing_audit", func(e *evidence) { e.reconciled = false }},
		{"imbalance", func(e *evidence) { e.diff[3]++ }},
		{"empty", func(e *evidence) { *e = evidence{} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sample := ok
			tc.inject(&sample)
			if got := sample.decision(); got != "NO-GO" {
				t.Fatalf("unsafe decision %q", got)
			}
			t.Log("NO-GO")
		})
	}
}
