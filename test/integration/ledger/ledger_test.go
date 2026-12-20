//go:build ledger_integration

package ledger_test

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/pricing"
	"github.com/luzhuzai/l-ai-gateway/internal/store"
)

func id(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }

func fixture(t *testing.T, taskLimit int64) (*database, *store.Ledger, domain.Reservation) {
	t.Helper()
	return seedLedger(t, setup(t), taskLimit)
}

func seedLedger(t *testing.T, db *database, taskLimit int64) (*database, *store.Ledger, domain.Reservation) {
	t.Helper()
	var now time.Time
	check(t, db.admin.QueryRow(db.ctx, "SELECT clock_timestamp()").Scan(&now))
	deadline := now.Add(time.Hour)
	db.exec(t, `INSERT INTO budget_accounts(account_id,tenant_id,project_id,limit_nanos)
		VALUES($1,$3,NULL,50000000),($2,$3,$4,50000000)`, id(11), id(12), id(1), id(2))
	var ref domain.TaskRef
	if taskLimit > 0 {
		db.exec(t, `INSERT INTO tasks(task_id,tenant_id,project_id,principal_id,status,deadline_at,max_steps,max_parallel,max_attempts)
			VALUES ($1,$2,$3,$4,'ACTIVE',$5,10,5,20)`, id(4), id(1), id(2), id(3), deadline)
		db.exec(t, `INSERT INTO budget_accounts(account_id,tenant_id,project_id,principal_id,task_id,limit_nanos)
			VALUES($1,$2,$3,$4,$5,$6)`, id(13), id(1), id(2), id(3), id(4), taskLimit)
		ref = domain.TaskRef{Task: domain.TaskID(id(4)), Step: domain.StepID(id(5))}
	}
	c := domain.Candidate{Provider: "account-a", Model: "model", ContextTokens: 4096, MaxOutputTokens: 500,
		Price: domain.PriceBook{Version: "p1", ValidUntil: deadline, InputPerMillion: 2_000_000_000, OutputPerMillion: 8_000_000_000}}
	h, err := pricing.UpperBound(c, 2000, 500, now)
	check(t, err)
	p := domain.Principal{Tenant: domain.TenantID(id(1)), Project: domain.ProjectID(id(2)), ID: domain.PrincipalID(id(3))}
	r := domain.Reservation{Request: domain.Request{ID: domain.RequestID(id(6)), Principal: p, Operation: domain.ChatCompletions, Ref: ref,
		KeyHMAC: domain.Digest{1}, BodyHMAC: domain.Digest{2}, ConfigVersion: "v1", Deadline: deadline},
		Number: 1, AttemptID: domain.AttemptID(id(7)), ReservedNanos: h, Candidate: c}
	var n atomic.Int32
	return db, store.New(db.pool, func() (string, error) { return id(1000 + int(n.Add(1))), nil }), r
}

func distinct(r domain.Reservation, n int) domain.Reservation {
	r.Request.ID = domain.RequestID(id(100 + n))
	r.AttemptID = domain.AttemptID(id(300 + n))
	return r
}

func next(r domain.Reservation) domain.Reservation {
	r = distinct(r, 1)
	r.Request.KeyHMAC[1]++
	r.Request.BodyHMAC[1]++
	if r.Request.Ref.Task != "" {
		r.Request.Ref.Step = domain.StepID(id(8))
	}
	return r
}

func (db *database) assert(t *testing.T, query string, want ...int64) {
	t.Helper()
	got := make([]int64, len(want))
	ptrs := make([]any, len(want))
	for i := range got {
		ptrs[i] = &got[i]
	}
	check(t, db.admin.QueryRow(db.ctx, query).Scan(ptrs...))
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("%s: got %v want %v", query, got, want)
		}
	}
}

func (db *database) balances(t *testing.T, layers, held, spent int64) {
	t.Helper()
	db.assert(t, `SELECT count(*), min(held_nanos),max(held_nanos),min(spent_nanos),max(spent_nanos) FROM budget_accounts`, layers, held, held, spent, spent)
}

func (db *database) counts(t *testing.T, requests, attempts, events, postings int64) {
	t.Helper()
	db.assert(t, `SELECT (SELECT count(*) FROM gateway_requests),(SELECT count(*) FROM attempts),
		(SELECT count(*) FROM outbox),(SELECT count(*) FROM budget_postings)`, requests, attempts, events, postings)
}

func parallel(n int, fn func(int) error) []error {
	var ready, done sync.WaitGroup
	start := make(chan struct{})
	results := make([]error, n)
	ready.Add(n)
	for i := range n {
		done.Go(func() {
			ready.Done()
			<-start
			results[i] = fn(i)
		})
	}
	ready.Wait()
	close(start)
	done.Wait()
	return results
}

func one(t *testing.T, errs []error, loser error) int {
	t.Helper()
	winner := -1
	for i, err := range errs {
		if err == nil && winner < 0 {
			winner = i
			continue
		}
		if !errors.Is(err, loser) {
			t.Fatalf("caller %d: got %v, expected %v", i, err, loser)
		}
	}
	if winner < 0 {
		t.Fatal("no winner")
	}
	return winner
}

func TestV12SameKey(t *testing.T) {
	db, l, r := fixture(t, 0)
	var leases [100]domain.Lease
	errs := parallel(len(leases), func(i int) error {
		var err error
		leases[i], err = l.Reserve(db.ctx, distinct(r, i))
		return err
	})
	lease := leases[one(t, errs, domain.RequestExists)]
	for _, err := range errs {
		if err == nil {
			continue
		}
		conflict, ok := errors.AsType[*domain.Conflict](err)
		if !ok || conflict.RequestID != lease.RequestID {
			t.Fatal("missing winner pointer")
		}
	}
	one(t, parallel(100, func(int) error { return l.BeginSend(db.ctx, lease) }), domain.ErrInvalidTransition)
	if db.pool.Stat().TotalConns() < 2 {
		t.Fatal("only one connection")
	}
	t.Logf("connections=%d reservations=1 conflicts=99 send permits=1", db.pool.Stat().TotalConns())
	r.Request.BodyHMAC[0]++
	if _, err := l.Reserve(db.ctx, r); !errors.Is(err, domain.IdempotencyConflict) {
		t.Fatal(err)
	}
	db.counts(t, 1, 1, 1, 2)
	db.balances(t, 2, 8_000_000, 0)
	db.assert(t, "SELECT count(*) FROM attempts WHERE status='SENDING'", 1)
}

func TestV13TaskRace(t *testing.T) {
	db, l, r := fixture(t, 12_000_000)
	inputs := []domain.Reservation{r, next(r)}
	one(t, parallel(2, func(i int) error { _, err := l.Reserve(db.ctx, inputs[i]); return err }), domain.BudgetExceeded)
	db.counts(t, 1, 1, 1, 3)
	db.balances(t, 3, 8_000_000, 0)
	db.assert(t, "SELECT steps_used,attempts_used,current_parallel FROM tasks", 1, 1, 1)
}
