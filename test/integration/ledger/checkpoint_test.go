//go:build ledger_integration

package ledger_test

import (
	"context"
	"strings"
	"testing"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/store"
)

func TestProviderCheckpoint(t *testing.T) {
	db, l, r := fixture(t, 12_000_000)
	k, err := l.Reserve(db.ctx, r)
	check(t, err)
	bind := func(id string) error { return l.BindProviderRequest(db.ctx, k, id) }
	expectError(t, bind("up-1"), domain.ErrInvalidTransition)
	check(t, l.BeginSend(db.ctx, k))
	for _, bad := range []string{"", " ", "a\nb", strings.Repeat("a", 257)} {
		expectError(t, bind(bad), domain.ErrInvalidEvidence)
	}
	db.assert(t, "SELECT count(*) FROM attempts WHERE provider_request_id IS NULL AND status='SENDING'", 1)
	check(t, bind("up-1"))
	check(t, l.MarkStreaming(db.ctx, k))
	db.exec(t, "CREATE TEMP TABLE bound AS SELECT xmin::text AS version FROM attempts")
	check(t, bind("up-1"))
	expectError(t, bind("up-2"), domain.ErrInvalidEvidence)
	db.assert(t, `SELECT count(*) FROM attempts WHERE status='STREAMING' AND provider_request_id='up-1'
		AND xmin::text=(SELECT version FROM bound)`, 1)
	db.counts(t, 1, 1, 1, 3)
	db.balances(t, 3, 8_000_000, 0)
	o := domain.Outcome{Lease: k, Status: domain.AttemptUnknown, RequestStatus: domain.RequestUnknown, ProviderRequestID: "up-2"}
	expectError(t, l.Finish(db.ctx, o), domain.ErrInvalidEvidence)
	o.ProviderRequestID = ""
	check(t, l.Finish(db.ctx, o))
	db.balances(t, 3, 8_000_000, 0)
	check(t, l.ApplyBill(db.ctx, k, store.Bill{ProviderRef: r.Candidate.Provider, ProviderRequestID: "up-1", Line: "line", Amount: 300}))
	db.balances(t, 3, 0, 300)
	db.healthy(t)
}

func TestLookupRequest(t *testing.T) {
	db, l, r := fixture(t, 0)
	other := distinct(r, 3)
	other.Request.Principal.Tenant = domain.TenantID(id(40))
	db.exec(t, `INSERT INTO budget_accounts(account_id,tenant_id,project_id,limit_nanos)
		VALUES($1,$3,NULL,50000000),($2,$3,$4,50000000)`, id(41), id(42), id(40), id(2))
	inputs := []domain.Reservation{r, other}
	for _, err := range parallel(2, func(i int) error {
		_, err := l.Reserve(db.ctx, inputs[i])
		return err
	}) {
		check(t, err)
	}
	// The lookup must use an ordinary consistent read, without waiting on
	// admission locks or requiring a current price, route or request ID.
	db.exec(t, "BEGIN; SELECT request_id FROM gateway_requests FOR UPDATE")
	for _, input := range inputs {
		q := input.Request
		q.ConfigVersion, q.ID = "", ""
		id, err := l.LookupRequest(db.ctx, q)
		check(t, err)
		if id != input.Request.ID {
			t.Fatal("cross-tenant pointer")
		}
	}
	db.exec(t, "COMMIT")
	for _, tc := range []struct {
		change func(*domain.Request)
		want   error
	}{
		{func(q *domain.Request) { q.BodyHMAC[1]++ }, domain.IdempotencyConflict},
		{func(q *domain.Request) { q.KeyHMAC[1]++ }, domain.NotFound},
		{func(q *domain.Request) { q.Principal.ID = domain.PrincipalID(id(90)) }, domain.NotFound},
		{func(q *domain.Request) { q.Operation = domain.TasksCreate }, domain.InvalidRequest},
		{func(q *domain.Request) { q.KeyHMAC = domain.Digest{} }, domain.InvalidRequest},
	} {
		q := r.Request
		tc.change(&q)
		got, err := l.LookupRequest(db.ctx, q)
		expectError(t, err, tc.want)
		if got != "" {
			t.Fatal("leaked pointer")
		}
	}
	ctx, cancel := context.WithCancel(db.ctx)
	cancel()
	_, err := l.LookupRequest(ctx, r.Request)
	expectError(t, err, context.Canceled)
	db.counts(t, 2, 2, 2, 4)
	db.balances(t, 4, 8_000_000, 0)
	db.healthy(t)
}
