package main

import (
	"context"
	"errors"
	"testing"
	"time"

	sdk "github.com/luzhuzai/l-ai-gateway/sdk/go"
)

func TestV46Underdrive(t *testing.T) {
	for _, tc := range []struct {
		planned, sent int
		valid         bool
	}{
		{100, 98, false}, {100, 99, true}, {101, 99, false}, {101, 100, true}, {1, 0, false}, {0, 0, false}, {1, 2, false},
	} {
		if onTarget(tc.planned, tc.sent) != tc.valid {
			t.Errorf("planned=%d sent=%d", tc.planned, tc.sent)
		}
	}
}

func TestV47FailureDenominators(t *testing.T) {
	d := time.Millisecond
	a := sdk.Result{Audit: sdk.Audit{HTTPStatus: 200, TTFT: &d}}
	rows := []sample{
		{Outcome: classify(a, sdk.ErrIncomplete, false, true), TTFT: &d},
		{Outcome: classify(sdk.Result{}, context.DeadlineExceeded, false, true)},
		{Outcome: classify(a, context.Canceled, true, true), TTFT: &d},
		{Outcome: classify(sdk.Result{Audit: sdk.Audit{HTTPStatus: 429}}, errors.New("rejected"), false, true)},
		{Outcome: "missed"},
	}
	s := summarize(rows, 0, time.Second)
	if s.Completed != 0 || s.Failed != 1 || s.Timeout != 1 || s.Rejected != 1 || s.Cancelled != 1 || s.Missed != 1 || s.TTFT.Count != 0 || s.NoContent != 2 || s.LoadValid {
		t.Fatalf("wrong denominators: %+v", s)
	}
}

func TestV46DoNotHideMisses(t *testing.T) {
	rows := make([]sample, 100)
	d := time.Millisecond
	for i := range rows {
		rows[i] = sample{Outcome: "completed", Started: &d, GatewayArrival: &d, Protocol: "h3", TTFT: &d, ScheduledTTFT: &d, Status: 200}
	}
	rows[32] = sample{Outcome: "missed"}
	rows[91] = sample{Outcome: "missed"}
	s := summarize(rows, 0, time.Second)
	if s.Planned != 100 || s.Sent != 98 || s.Missed != 2 || s.LoadValid || s.InvalidReason != "under_99_percent" || s.TTFT.Count != 98 {
		t.Fatalf("successful requests hid underdrive %+v", s)
	}
}

func TestV46SendWindow(t *testing.T) {
	begin, end := time.Second, 2*time.Second
	last := end - time.Nanosecond
	rows := make([]sample, 100)
	for i := range rows {
		rows[i] = sample{Planned: begin, Started: &begin, GatewayArrival: &last, Protocol: "h3", Outcome: "completed", TTFT: &begin, ScheduledTTFT: &begin, Status: 200}
	}
	// Arrival exactly at the upper bound cannot rescue the previous window.
	rows[0].GatewayArrival = &end
	if s := summarize(rows, begin, end); !s.LoadValid || s.Sent != 99 || s.Late != 1 || s.Completed != 100 || s.ArrivalsInWindow != 99 {
		t.Fatalf("wrong 99%% boundary: %+v", s)
	}
	rows[1].GatewayArrival = nil
	if s := summarize(rows, begin, end); s.LoadValid || s.Unconfirmed != 1 || s.Sent != 98 || s.Late != 1 {
		t.Fatalf("missing observation: %+v", s)
	}
	rows[0].GatewayArrival = &last
	if s := summarize(rows, begin, end); s.LoadValid || s.Sent != 99 || s.InvalidReason != "unconfirmed_deliveries" {
		t.Fatal("credited unmatched delivery at threshold")
	}
	// H2's write can be confirmed before cutoff even if arrival is later.
	r := rows[0]
	r.Protocol, r.GatewayArrival, r.TransportWritten = "h2", &end, &last
	if s := summarize([]sample{r}, begin, end); !s.LoadValid || s.ArrivalsInWindow != 0 {
		t.Fatal("confused transport write with gateway entry")
	}
	r.TransportWritten = &end
	if s := summarize([]sample{r}, begin, end); s.LoadValid || s.Late != 1 {
		t.Fatal("credited a late H2 write")
	}
	r.TransportWritten = nil
	if s := summarize([]sample{r}, begin, end); s.LoadValid || s.Unconfirmed != 1 {
		t.Fatal("credited a missing H2 write")
	}
}

func TestDocumentedRateSteps(t *testing.T) {
	c := settings{plan: plan{Scenario: scenario{Events: 200, First: 300 * time.Millisecond, Gap: 40 * time.Millisecond}, Workers: 2048},
		Path: "all", Bind: "127.0.0.1", Tenants: 1, Slots: 128, Pool: 16, Rounds: 1, PG: true}
	for _, rate := range []int{10, 20, 40, 80, 160} {
		c.Rate, c.Warmup, c.Requests = rate, 120*rate, 600*rate
		if err := c.validate(); err != nil {
			t.Fatalf("%d rps: %v", rate, err)
		}
	}
	c.Rounds = 3
	if c.validate() == nil {
		t.Fatal("three 160 RPS rounds exceed one million planned positions")
	}
}

// Both calls were cancelled by the client after the fixture finished.
// Only one final usage receipt made it to settlement.
func TestCancellationAccounting(t *testing.T) {
	const cost = 18000
	s := stage{
		Rows: []sample{
			{ClientCancelled: true, UpstreamOutcome: "complete", Attempt: &attemptEvidence{Status: "SUCCEEDED", BillingStatus: "SETTLED", ReservedNanos: cost, ChargedNanos: cost}},
			{ClientCancelled: true, UpstreamOutcome: "complete", Attempt: &attemptEvidence{Status: "CANCELLED", BillingStatus: "PENDING", ReservedNanos: cost}},
		},
		Upstream:         upstreamStats{Physical: 2, Complete: 2},
		LedgerCumulative: &ledger{Attempts: 3, Settled: 2, Pending: 1, Reserved: 3 * cost, ChargedNanos: 2 * cost, PendingNanos: cost},
	}
	prev := ledger{Attempts: 1, Settled: 1}
	s.checkLedger(prev, 2)
	if len(s.Issues) != 0 || s.CancelledSettled != 1 || s.CancelledPending != 1 || s.CancelledChargedNanos != cost {
		t.Fatal("client outcome determined accounting")
	}
	s.Rows[0].Attempt.ChargedNanos--
	s.checkLedger(prev, 2)
	if len(s.Issues) != 1 || s.Issues[0] != "physical_or_billing_mismatch" {
		t.Fatal("amount mismatch hidden by cumulative totals")
	}
}
