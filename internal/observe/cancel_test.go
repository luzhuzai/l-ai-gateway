package observe

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports/porttest"
)

func TestCancelAtFinish(t *testing.T) {
	for _, tc := range []string{"client", "open_cancelled", "after_close", "task", "normal", "provider_error"} {
		t.Run(tc, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m, err := New(Config{}, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer m.Close()
				q := &Request{m: m, attempt: event{Start: time.Now()}}
				l := ledger{q: q}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if tc == "open_cancelled" {
					cancel()
				}
				base := porttest.Adapter{}
				if tc == "provider_error" {
					base.OpenErr = domain.UpstreamFailure
				}
				s, err := (adapter{base, q}).Open(ctx, domain.Attempt{}, domain.Intent{})
				if tc == "open_cancelled" || tc == "provider_error" {
					if err == nil {
						t.Fatal("expected Open to fail")
					}
				} else if err != nil {
					t.Fatal(err)
				}
				want := uint64(1)
				if tc == "task" {
					q.Cancel()
					// Virtual time only. A later notification must keep the first timestamp.
					time.Sleep(time.Second)
				}
				if tc == "normal" || tc == "provider_error" {
					want = 0
				} else if tc != "after_close" {
					// Do not yield to the asynchronous callback before finishing.
					cancel()
				}
				if s != nil {
					if err := s.Close(); err != nil {
						t.Fatal(err)
					}
				}
				if tc == "after_close" {
					cancel() // only the stop/finish boundary can observe this synchronously
				}
				if (tc == "client" || tc == "open_cancelled") && q.cancelled.Load() == nil {
					t.Error("cancellation start missing at upstream return")
				}
				finish := func(context.Context, domain.Outcome) error { return nil }
				if err := l.finish(t.Context(), domain.Outcome{}, finish); err != nil {
					t.Fatal(err)
				}
				cancel() // ordinary deferred teardown must not create a sample
				synctest.Wait()
				if err := l.finish(t.Context(), domain.Outcome{}, finish); err != nil {
					t.Fatal(err)
				}
				h := m.times[series{"gw_cancel_seconds", `stage="upstream_return"`}]
				if h.count != want || tc == "task" && h.sum != 1 {
					t.Fatalf("samples=%d want=%d sum=%g", h.count, want, h.sum)
				}
			})
		})
	}
}
