package task

import (
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

func TestPolicy(t *testing.T) {
	now := time.Unix(1000, 0)
	p := Policy{MaxBudget: 100, MaxSteps: 6, MaxParallel: 2, MaxAttempts: 8, MaxActive: 2, CreatesPerMinute: 4}
	spec := Spec{BudgetNanos: 100, DeadlineAt: now.Add(time.Minute), MaxSteps: 6, MaxParallel: 2, MaxAttempts: 8}
	if err := p.Check(spec, now); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		edit func(*Spec)
		want domain.Reason
	}{
		{func(s *Spec) { s.BudgetNanos++ }, domain.BudgetExceeded},
		{func(s *Spec) { s.MaxSteps++ }, domain.TaskLimit},
		{func(s *Spec) { s.MaxAttempts++ }, domain.TaskLimit},
		{func(s *Spec) { s.MaxParallel++ }, domain.TaskLimit},
		{func(s *Spec) { s.DeadlineAt = now }, domain.InvalidRequest},
		{func(s *Spec) { s.MaxSteps = 0 }, domain.InvalidRequest},
	} {
		s := spec
		tc.edit(&s)
		if err := p.Check(s, now); err != tc.want {
			t.Errorf("got %v want %v", err, tc.want)
		}
	}
	if (Policy{}).Check(spec, now) != domain.Forbidden {
		t.Fatal("no policy allowed create")
	}
}
