//go:build parity_integration

package parity_test

import (
	"bufio"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestClientCancelSamples(t *testing.T) {
	const calls = 120
	capture(t)
	for _, p := range []int{2, 3} {
		t.Run(fmt.Sprintf("h%d", p), func(t *testing.T) {
			f := setup(t, true)
			// Each disconnected stream keeps its reservation until reconciliation.
			f.exec(t, "UPDATE budget_accounts SET limit_nanos=$1", calls*hold)
			n := f.start(t)
			for i := range calls {
				resp, err := n.open(p, chat, "disconnect"+strconv.Itoa(i), input, "", f.token)
				check(t, err)
				line, err := bufio.NewReader(resp.Body).ReadString('\n')
				closeErr := resp.Body.Close()
				check(t, err)
				check(t, closeErr)
				if resp.StatusCode != 200 || !strings.Contains(line, `"content":"1:`) {
					t.Fatalf("stream %d did not reach first content", i)
				}
				select {
				case e := <-f.finished:
					if e.Outcome != "cancelled" || e.Sent != 1 || e.Number != uint64(i+1) {
						t.Fatalf("unexpected provider exit for stream %d", i)
					}
				case <-f.ctx.Done():
					t.Fatal("upstream cancellation timed out")
				}
			}
			// Wait on the independent stream gauge, never on the metric under test.
			tick := time.NewTicker(5 * time.Millisecond)
			defer tick.Stop()
			zero := fmt.Sprintf("gw_active_streams{protocol=\"h%d\"} 0\n", p)
			m := n.metrics(t)
			for !strings.Contains(m, zero) {
				select {
				case <-tick.C:
					m = n.metrics(t)
				case <-f.ctx.Done():
					t.Fatal("stream owners did not drain")
				}
			}
			f.audit(t, calls, 0, calls, 0)
			f.count(t, calls, `SELECT count(*) FROM attempts WHERE finish_meta @> '{"committed":true,"cancel_requested":true,"streamed":true}'`)
			const prefix = `gw_cancel_seconds_count{stage="upstream_return"} `
			samples := 0
			for line := range strings.SplitSeq(m, "\n") {
				if raw, ok := strings.CutPrefix(line, prefix); ok {
					var err error
					samples, err = strconv.Atoi(raw)
					check(t, err)
				}
			}
			if !strings.Contains(m, "gw_telemetry_dropped_total 0\n") {
				t.Fatal("unexpected telemetry drops")
			}
			t.Logf("h%d cancelled=%d samples=%d dropped=0", p, calls, samples)
			if samples != calls {
				t.Errorf("missing or duplicated upstream cancellation samples: got %d want %d", samples, calls)
			}
		})
	}
}
