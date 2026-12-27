//go:build rehearsal_integration

package rehearsal

import (
	"context"
	"strings"
	"testing"
	"time"

	sdk "github.com/luzhuzai/l-ai-gateway/sdk/go"
)

func prepare(t *testing.T, c *sdk.Client, stream bool) *sdk.Operation {
	t.Helper()
	op, err := c.PrepareChat("", "", sdk.ChatInput{Model: "chat-standard", Messages: []sdk.Message{{Role: "user", Content: "synthetic"}}, MaxCompletionTokens: 8, Stream: stream})
	check(t, err)
	return op
}

type delivery struct {
	sdk.Result
	err     error
	events  int
	ordered bool
}

type stream <-chan delivery

func (f *fixture) first(t *testing.T, c *sdk.Client, ctx context.Context) stream {
	t.Helper()
	op := prepare(t, c, true)
	seen := make(chan struct{})
	end := make(chan delivery, 1)
	go func() {
		d := delivery{ordered: true}
		d.Result, d.err = op.DoStream(ctx, func(_ context.Context, s string) {
			d.events++
			switch d.events {
			case 1:
				d.ordered = strings.HasPrefix(s, "1:")
				close(seen)
			case 2:
				d.ordered = d.ordered && strings.HasPrefix(s, "2:")
			default:
				d.ordered = false
			}
		})
		end <- d
	}()
	select {
	case <-seen:
	case d := <-end:
		t.Fatalf("first content missing: %s HTTP %d, %v", d.Protocol, d.HTTPStatus, d.err)
	case <-ctx.Done():
		t.Fatal("no first content")
	}
	wait(t, ctx, f.clock.armed)
	return end
}

func (s stream) complete(t *testing.T, ctx context.Context, proto string) string {
	t.Helper()
	d := wait(t, ctx, s)
	check(t, d.err)
	if !d.CanContinue() || d.Protocol != proto || d.Fallback || d.events != 2 || !d.ordered || d.Usage == nil || d.Usage.TotalTokens != 3 {
		t.Fatal("wrong protocol, missing or repeated output")
	}
	return d.RequestID
}

func (f *fixture) reject(t *testing.T, c *sdk.Client, proto string, status int) {
	t.Helper()
	before := f.up.Received()
	r, err := prepare(t, c, false).Do(f.ctx)
	if err == nil || r.HTTPStatus != status || r.Protocol != proto || r.Fallback || f.up.Received() != before ||
		r.ResponseID == "" || status == 503 && r.ErrorCode != "unavailable" || status == 429 && r.ErrorCode != "budget_exceeded" {
		t.Fatalf("expected %s rejection %d without dispatch, got %s %d %s", proto, status, r.Protocol, r.HTTPStatus, r.ErrorCode)
	}
}

func (f *fixture) match(t *testing.T, id string, number int) {
	t.Helper()
	f.count(t, 1, `SELECT count(*) FROM attempts a JOIN gateway_requests r USING(request_id)
WHERE r.request_id=$1 AND r.tenant_id=$2 AND r.project_id=$3 AND r.principal_id=$4 AND a.attempt_no=1
AND a.provider_ref='lab-a' AND a.provider_request_id='fake-'||$5::int AND a.reserved_nanos=66000 AND a.price_version='lab-1'`, id, tenant, project, subject, number)
}

func (f *fixture) differences(t *testing.T) [4]int {
	t.Helper()
	ctx, cancel := context.WithTimeout(f.ctx, 5*time.Second)
	defer cancel()
	sets, err := f.db.PgConn().Exec(ctx, file(t, "contracts/reconcile.sql")).ReadAll()
	check(t, err)
	if len(sets) != 6 {
		t.Fatal("missing reconciliation results")
	}
	var diff [4]int
	for i, set := range sets[1:5] {
		if !set.CommandTag.Select() {
			t.Fatal("missing reconciliation SELECT")
		}
		diff[i] = len(set.Rows)
	}
	return diff
}

func (f *fixture) audit(t *testing.T, n, pending, spent int) {
	t.Helper()
	if got := f.up.Received(); got != uint64(n) {
		t.Fatalf("NO-GO physical calls=%d want %d", got, n)
	}
	f.count(t, n, "SELECT count(*) FROM gateway_requests")
	f.count(t, n, "SELECT count(*) FROM attempts")
	f.count(t, n-pending, "SELECT count(*) FROM attempts WHERE billing_status='SETTLED'")
	f.count(t, pending, "SELECT count(*) FROM attempts WHERE status='CANCELLED' AND billing_status='PENDING'")
	f.count(t, 2, "SELECT count(*) FROM budget_accounts WHERE held_nanos=$1 AND spent_nanos=$2", pending*66000, spent)
	f.count(t, n, "SELECT count(*) FROM outbox WHERE event_kind='HELD'")
	f.count(t, n-pending, "SELECT count(*) FROM outbox WHERE event_kind='SETTLED'")
	var events, postings int
	check(t, f.db.QueryRow(f.ctx, `SELECT (SELECT count(*) FROM outbox),(SELECT count(*) FROM budget_postings)`).Scan(&events, &postings))
	if postings != 2*events {
		t.Fatal("missing account layer")
	}
	f.count(t, n, `SELECT count(*) FROM attempts a JOIN gateway_requests r USING(request_id)
WHERE r.status=a.status AND (
(a.status='SUCCEEDED' AND a.billing_status='SETTLED' AND a.charged_nanos=18000) OR
(a.status='CANCELLED' AND (a.billing_status='PENDING' OR a.charged_nanos=10000)))`)
	t.Logf("outbox=%d postings=%d", events, postings)
	diff := f.differences(t)
	if diff != [4]int{} {
		t.Fatalf("NO-GO reconciliation=%v", diff)
	}
	t.Logf("physical=requests=attempts=%d reserved=%d pending=%d held=%d spent=%d per parent reconcile=%v", n, n*66000, pending, pending*66000, spent, diff)
}
