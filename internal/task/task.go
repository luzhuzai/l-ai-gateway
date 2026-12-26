// Package task governs the lifetime of authenticated, multi-step work.
// It never executes application tools or mutates attempt accounting.
package task

import (
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

type Spec struct {
	BudgetNanos domain.Nanos `json:"budget_nanos"`
	DeadlineAt  time.Time    `json:"deadline_at"`
	MaxAttempts int32        `json:"max_attempts"`
	MaxParallel int32        `json:"max_parallel"`
	MaxSteps    int32        `json:"max_steps"`
}

type State struct {
	Spec
	ID              domain.TaskID     `json:"task_id"`
	Status          domain.TaskStatus `json:"status"`
	StepsUsed       int32             `json:"steps_used"`
	AttemptsUsed    int32             `json:"attempts_used"`
	CurrentParallel int32             `json:"current_parallel"`
}

// Policy is selected by the full authenticated principal, across rotated keys.
type Policy struct {
	MaxBudget                          domain.Nanos
	MaxSteps, MaxParallel, MaxAttempts int32
	MaxActive, CreatesPerMinute        int32
}

func (p Policy) Valid() bool {
	return p.MaxBudget > 0 && p.MaxSteps > 0 && p.MaxParallel > 0 && p.MaxAttempts > 0 && p.MaxActive > 0 && p.CreatesPerMinute > 0
}

// Check is called after the duplicate lookup, using database time.
func (p Policy) Check(s Spec, now time.Time) error {
	switch {
	case !p.Valid():
		return domain.Forbidden
	case s.BudgetNanos < 1 || s.MaxSteps < 1 || s.MaxAttempts < 1 || s.MaxParallel < 1 || !s.DeadlineAt.After(now):
		return domain.InvalidRequest
	case s.BudgetNanos > p.MaxBudget:
		return domain.BudgetExceeded
	case s.MaxSteps > p.MaxSteps || s.MaxAttempts > p.MaxAttempts || s.MaxParallel > p.MaxParallel:
		return domain.TaskLimit
	}
	return nil
}
