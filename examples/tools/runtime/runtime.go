// Package runtime demonstrates application-side handling of tools.next/1.
// It does not implement a gateway, model client or real ticket service.
package runtime

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"iter"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
	tp "github.com/luzhuzai/l-ai-gateway/internal/toolprotocol"
)

var (
	ErrDenied   = errors.New("tool_not_authorized")
	ErrPlan     = errors.New("invalid_tool_plan")
	ErrRounds   = errors.New("tool_round_limit")
	ErrBudget   = errors.New("tool_budget_denied")
	ErrRoute    = errors.New("nonportable_tool_history")
	ErrConflict = errors.New("operation_conflict")
	ErrUnknown  = errors.New("operation_unknown_check_business_status")
	ErrStore    = errors.New("operation_store_unavailable")
)

type Route struct{ Provider, Deployment, Model string }

type Operation struct {
	ID   string
	Args tp.Arguments
}

// Plan comes from the trusted planner. It persists NextStep once per
// follow-up and assigns a stable business operation to each tool index.
type Plan struct {
	Request        domain.Request
	Origin, Target Route
	NextStep       domain.StepID
	Operations     []Operation
}

// Grant is a local snapshot of the application's remaining allowances.
// The simulator has zero monetary cost and runs serially.
type Grant struct {
	Principal             domain.Principal
	Task                  domain.TaskID
	CallsLeft, RoundsLeft int
	BudgetOK              bool
	Tickets               map[string]bool
}

type Runtime struct {
	Dir      string
	Key      [32]byte `json:"-"`
	Current  func() Grant
	Simulate func(context.Context, Operation) (string, error)
}

type Pair struct {
	Call                      tp.Call
	Role, ToolCallID, Receipt string
	Reused                    bool
}

// Step is an in-memory paired history for a new request. No POST is made.
type Step struct {
	Ref   domain.TaskRef
	Route Route
	Pairs []Pair
	key   string
}

func (s Step) RequestKey() string { return s.key }

func uuid[T ~string](s T) bool { return s != "" && identity.UUID(string(s)) == string(s) }

func (r Runtime) authorize(ctx context.Context, p Plan, calls []tp.Call) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.Current == nil || r.Simulate == nil {
		return ErrDenied
	}
	g := r.Current()
	if g.Principal != p.Request.Principal || g.Task != p.Request.Ref.Task {
		return ErrDenied
	}
	if g.RoundsLeft < 1 {
		return ErrRounds
	}
	if !g.BudgetOK {
		return ErrBudget
	}
	if len(calls) > g.CallsLeft {
		return tp.ErrCallLimit
	}
	for _, call := range calls {
		if !g.Tickets[call.Args.Ticket] {
			return ErrDenied
		}
	}
	return ctx.Err()
}

// Run validates the entire round before the first claim. Only typed,
// pre-approved operations reach the simulator, never model text or call IDs.
func (r Runtime) Run(ctx context.Context, p Plan, events iter.Seq[tp.Event]) (Step, error) {
	q := p.Request
	if q.Operation != domain.ChatCompletions || !uuid(q.Principal.Tenant) || !uuid(q.Principal.Project) || !uuid(q.Principal.ID) ||
		!uuid(q.Ref.Task) || !uuid(q.Ref.Step) || !uuid(p.NextStep) || q.Ref.Step == p.NextStep || q.Deadline.IsZero() {
		return Step{}, ErrPlan
	}
	if p.Origin.Provider == "" || p.Origin.Deployment == "" || p.Origin.Model == "" || p.Target != p.Origin {
		return Step{}, ErrRoute
	}
	ctx, cancel := context.WithDeadline(ctx, q.Deadline)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return Step{}, err
	}
	calls, err := tp.Assemble(tp.Source{RequestID: string(q.ID)}, events)
	if err != nil {
		return Step{}, err
	}
	if len(calls) != len(p.Operations) {
		return Step{}, ErrPlan
	}
	if err := r.authorize(ctx, p, calls); err != nil {
		return Step{}, err
	}
	if r.Dir == "" || r.Key == [32]byte{} {
		return Step{}, ErrStore
	}

	seen := make(map[string]tp.Arguments)
	records := make([]record, len(calls))
	for i, call := range calls {
		op := p.Operations[i]
		if !uuid(op.ID) || op.Args != call.Args {
			return Step{}, ErrPlan
		}
		if args, ok := seen[op.ID]; ok && args != op.Args {
			return Step{}, ErrConflict
		}
		seen[op.ID] = op.Args
		records[i] = r.bind(q, op)
		records[i].receipt, err = records[i].lookup()
		if err != nil {
			return Step{}, err
		}
	}

	next := Step{Ref: domain.TaskRef{Task: q.Ref.Task, Step: p.NextStep}, Route: p.Target}
	for i, rec := range records {
		if err := r.authorize(ctx, p, calls); err != nil {
			return Step{}, err
		}
		receipt, reused, err := rec.apply(ctx, r.Simulate)
		if err != nil {
			return Step{}, err
		}
		next.Pairs = append(next.Pairs, Pair{Call: calls[i], Role: "tool", ToolCallID: calls[i].ID, Receipt: receipt, Reused: reused})
	}
	if err := r.authorize(ctx, p, calls); err != nil {
		return Step{}, err
	}
	next.key = hex.EncodeToString(r.mac("tools.next/step", string(q.Principal.Tenant),
		string(q.Principal.Project), string(q.Principal.ID), string(q.Ref.Task), string(p.NextStep)))
	return next, nil
}

// Inputs are validated UUIDs, closed ASCII values and fixed labels.
func (r Runtime) mac(fields ...string) []byte {
	m := hmac.New(sha256.New, r.Key[:])
	for _, field := range fields {
		m.Write([]byte(field))
		m.Write([]byte{0})
	}
	return m.Sum(nil)
}
