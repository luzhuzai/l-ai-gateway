package toolprotocol_test

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	demo "github.com/luzhuzai/l-ai-gateway/examples/tools/runtime"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	tp "github.com/luzhuzai/l-ai-gateway/internal/toolprotocol"
)

const (
	request   = "018f9c20-1111-7111-8111-111111111111"
	operation = "018f9c20-2222-7222-8222-222222222222"
	receipt   = "018f9c20-3333-7333-8333-333333333333"
)

type fixture struct {
	app   demo.Runtime
	plan  demo.Plan
	grant demo.Grant
	sends atomic.Int32
}

func setup(t *testing.T) *fixture {
	t.Helper()
	f := new(fixture)
	r := domain.Request{
		ID: request, Operation: domain.ChatCompletions, Deadline: time.Now().Add(time.Minute),
		Principal: domain.Principal{
			Tenant:  "018f9c20-4444-7444-8444-444444444444",
			Project: "018f9c20-5555-7555-8555-555555555555",
			ID:      "018f9c20-6666-7666-8666-666666666666",
		},
		Ref: domain.TaskRef{Task: "018f9c20-7777-7777-8777-777777777777", Step: "018f9c20-8888-7888-8888-888888888888"},
	}
	route := demo.Route{Provider: "lab", Deployment: "local", Model: "synthetic"}
	f.plan = demo.Plan{
		Request: r, Origin: route, Target: route,
		NextStep:   "018f9c20-9999-7999-8999-999999999999",
		Operations: []demo.Operation{{ID: operation, Args: tp.Arguments{Ticket: "T-123", Priority: "high"}}},
	}
	f.grant = demo.Grant{Principal: r.Principal, Task: r.Ref.Task, Tickets: map[string]bool{"T-123": true}, CallsLeft: 2, RoundsLeft: 1, BudgetOK: true}
	f.app = demo.Runtime{
		Dir:     t.TempDir(),
		Current: func() demo.Grant { return f.grant },
		Simulate: func(ctx context.Context, op demo.Operation) (string, error) {
			f.sends.Add(1)
			if _, ok := ctx.Deadline(); !ok || ctx.Err() != nil || op.ID != operation || op.Args.Ticket != "T-123" || op.Args.Priority != "high" {
				t.Error("unexpected or unbounded action")
			}
			return receipt, nil
		},
	}
	f.app.Key[31] = 1 // deterministic synthetic fixture
	return f
}

func proposals(id string) []tp.Event {
	src := tp.Source{RequestID: id}
	return []tp.Event{
		{Source: src, Kind: tp.Delta, CallID: "call_a", Name: tp.SetPriority, Arguments: `{"ticket":"T-123","priority":"high"}`},
		{Source: src, Kind: tp.Finish, FinishReason: "tool_calls"},
		{Source: src, Kind: tp.Done},
	}
}

func TestV54Reopen(t *testing.T) {
	f := setup(t)
	first, err := f.app.Run(t.Context(), f.plan, slices.Values(proposals(request)))
	if err != nil || len(first.Pairs) != 1 || first.Pairs[0].Reused || first.Pairs[0].Receipt != receipt || f.sends.Load() != 1 {
		t.Fatal("first suggestion", err, f.sends.Load())
	}
	if first.Ref.Task != f.plan.Request.Ref.Task || first.Ref.Step != f.plan.NextStep || first.Ref.Step == f.plan.Request.Ref.Step || first.RequestKey() == "" {
		t.Fatal("result must be a separate step")
	}
	// A new model request and pairing ID, with the same planned business ID.
	next := f.plan
	next.Request.ID = "018f9c20-aaaa-7aaa-8aaa-aaaaaaaaaaaa"
	next.Request.Ref.Step = first.Ref.Step
	next.NextStep = "018f9c20-bbbb-7bbb-8bbb-bbbbbbbbbbbb"
	second := proposals(string(next.Request.ID))
	second[0].CallID = "call_b"
	second[0].Arguments = `{ "priority":"high", "ticket":"T-\u003123" }`
	reopened := demo.Runtime{Dir: f.app.Dir, Key: f.app.Key, Current: f.app.Current, Simulate: f.app.Simulate}
	result, err := reopened.Run(t.Context(), next, slices.Values(second))
	if err != nil || len(result.Pairs) != 1 || f.sends.Load() != 1 {
		t.Fatal("reopen", err, f.sends.Load())
	}
	pair := result.Pairs[0]
	if !pair.Reused || pair.Receipt != first.Pairs[0].Receipt || pair.Role != "tool" || pair.ToolCallID != "call_b" || pair.Call.ID != pair.ToolCallID ||
		result.Ref.Step != next.NextStep || result.RequestKey() == first.RequestKey() {
		t.Fatal("wrong receipt, correlation or step")
	}

	f.grant.Tickets = nil
	denied, err := reopened.Run(t.Context(), next, slices.Values(second))
	if !errors.Is(err, demo.ErrDenied) || len(denied.Pairs) != 0 || f.sends.Load() != 1 {
		t.Fatal("revoked permission on cache hit", err, f.sends.Load())
	}
}
