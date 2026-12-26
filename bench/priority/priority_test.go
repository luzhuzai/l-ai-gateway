package main

import (
	"context"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/stream/experiment"
)

func TestV56NoProgress(t *testing.T) {
	start := time.Unix(100, 0)
	var f flow
	f.start = start
	f.progress(start.Add(starvation))
	f.progress(start.Add(starvation + time.Millisecond))
	f.progress(start.Add(3 * starvation))
	f.finish(start.Add(4*starvation), false)
	if f.First != starvation || f.MaxGap != 2*starvation-time.Millisecond || f.Starved != 3 || f.Complete {
		t.Fatalf("initial, between-block or final stall hidden: %+v", f)
	}
	var stalled flow
	stalled.start = start
	stalled.finish(start.Add(time.Second), false)
	if stalled.Starved != 1 || stalled.MaxSilence != time.Second || stalled.Units != 0 {
		t.Fatal("zero progress was lost")
	}
}

func TestV56SameConnection(t *testing.T) {
	for _, m := range []mode{{}, {Aggregate: true}, {Priority: true}, {Priority: true, Aggregate: true}, {Priority: true, Claim: true}} {
		t.Run(m.name(), func(t *testing.T) {
			row, err := run(t.Context(), m)
			if err != nil {
				t.Fatalf("%v, %+v", err, row)
			}
			if row.Handshakes != 1 || row.ALPN != "h3" || row.Overlap <= 0 || row.Active != 0 || row.CPU <= 0 ||
				!row.SSE.Complete || !row.Download.Complete || row.SSE.Units != events || row.Download.Units != blocks ||
				row.MeanEventLag <= 0 || row.MeanEventLag > row.MaxEventLag {
				t.Fatalf("incomplete pair: %+v", row)
			}
			if m.Priority {
				if row.SSE.Hint != "u=1" || row.Download.Hint != "u=6" {
					t.Fatal("wrong wire priorities")
				}
			} else if row.SSE.Hint != "" || row.Download.Hint != "" {
				t.Fatal("priority switch did not disable headers")
			}
			if m.Claim {
				if !row.UpdateSent || row.ProbeStatus != 429 || row.ProbeHint != "u=0" || row.Dispatched != 1 {
					t.Fatal("untrusted priority bypassed quota")
				}
			} else if row.UpdateSent || row.ProbeStatus != 0 {
				t.Fatal("claim leaked into comparison")
			}
			b := row.Batch
			if m.Aggregate {
				if b.PeakBytes < 1 || b.PeakBytes > experiment.Limit || b.Flushes >= events+3 {
					t.Fatalf("no batching: %+v", b)
				}
			} else if b.Flushes != events+3 || b.PeakBytes != 0 {
				t.Fatalf("baseline changed: %+v", b)
			}
			// Successful HTTP responses alone do not prove concurrency,
			// connection reuse, a full download or the configured factor.
			for _, change := range []func(*sample){
				func(s *sample) { s.Overlap = 0 },
				func(s *sample) { s.Handshakes++ },
				func(s *sample) { s.Download.Units-- },
				func(s *sample) { s.Mode.Priority = !s.Mode.Priority },
				func(s *sample) { s.Mode.Aggregate = !s.Mode.Aggregate },
				func(s *sample) { s.ProbeStatus = 200 },
			} {
				bad := row
				change(&bad)
				if bad.validate() == nil {
					t.Fatal("invalid sample credited")
				}
			}
		})
	}
}

func TestCancelledRunFails(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := run(ctx, mode{}); err == nil {
		t.Fatal("cancellation reported as a successful sample")
	}
}
