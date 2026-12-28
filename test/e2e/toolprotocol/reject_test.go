package toolprotocol_test

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	demo "github.com/luzhuzai/l-ai-gateway/examples/tools/runtime"
	tp "github.com/luzhuzai/l-ai-gateway/internal/toolprotocol"
)

// Keep a valid first call so a streaming or per-call executor would be caught.
func two(f *fixture) []tp.Event {
	f.plan.Operations = append(f.plan.Operations, f.plan.Operations[0])
	events := proposals(request)
	second := events[0]
	second.ToolIndex = 1
	second.CallID = "call_b"
	return slices.Insert(events, 1, second)
}

func TestV55(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*fixture, []tp.Event)
		want   error
	}{
		{"truncated", func(_ *fixture, e []tp.Event) { e[1].Arguments = `{"ticket":` }, tp.ErrArguments},
		{"length", func(_ *fixture, e []tp.Event) { e[2].FinishReason = "length" }, tp.ErrIncomplete},
		{"error after finish", func(_ *fixture, e []tp.Event) { e[3].Kind = "error" }, tp.ErrIncomplete},
		{"unknown tool", func(_ *fixture, e []tp.Event) { e[1].Name = "other" }, tp.ErrUnknownTool},
		{"byte cap", func(_ *fixture, e []tp.Event) { e[1].Arguments = strings.Repeat(" ", tp.MaxBytes) }, tp.ErrByteLimit},
		{"index cap", func(_ *fixture, e []tp.Event) { e[1].ToolIndex = tp.MaxCalls }, tp.ErrCallLimit},
		{"allowance", func(f *fixture, _ []tp.Event) { f.grant.CallsLeft = 1 }, tp.ErrCallLimit},
		{"rounds", func(f *fixture, _ []tp.Event) { f.grant.RoundsLeft = 0 }, demo.ErrRounds},
		{"budget", func(f *fixture, _ []tp.Event) { f.grant.BudgetOK = false }, demo.ErrBudget},
		{"no grant", func(f *fixture, _ []tp.Event) { f.app.Current = nil }, demo.ErrDenied},
		{"default off", func(f *fixture, _ []tp.Event) { f.app.Simulate = nil }, demo.ErrDenied},
		{"other principal", func(f *fixture, _ []tp.Event) { f.grant.Principal.ID = operation }, demo.ErrDenied},
		{"other task", func(f *fixture, _ []tp.Event) { f.grant.Task = operation }, demo.ErrDenied},
		{"target denied", func(f *fixture, e []tp.Event) {
			e[1].Arguments = `{"ticket":"T-456","priority":"high"}`
			f.plan.Operations[1] = demo.Operation{ID: receipt, Args: tp.Arguments{Ticket: "T-456", Priority: "high"}}
		}, demo.ErrDenied},
		{"different action", func(_ *fixture, e []tp.Event) { e[1].Arguments = `{"ticket":"T-123","priority":"normal"}` }, demo.ErrPlan},
		{"business id conflict", func(f *fixture, e []tp.Event) {
			e[1].Arguments = `{"ticket":"T-123","priority":"normal"}`
			f.plan.Operations[1].Args.Priority = "normal"
		}, demo.ErrConflict},
		{"missing operation id", func(f *fixture, _ []tp.Event) { f.plan.Operations[1].ID = "" }, demo.ErrPlan},
		{"unpaired", func(f *fixture, _ []tp.Event) { f.plan.Operations = f.plan.Operations[:1] }, demo.ErrPlan},
		{"same step", func(f *fixture, _ []tp.Event) { f.plan.NextStep = f.plan.Request.Ref.Step }, demo.ErrPlan},
		{"cross model", func(f *fixture, _ []tp.Event) { f.plan.Target.Model = "new" }, demo.ErrRoute},
		{"cross provider", func(f *fixture, _ []tp.Event) { f.plan.Target.Provider = "new" }, demo.ErrRoute},
		{"cross deployment", func(f *fixture, _ []tp.Event) { f.plan.Target.Deployment = "new" }, demo.ErrRoute},
		{"expired", func(f *fixture, _ []tp.Event) { f.plan.Request.Deadline = time.Unix(1, 0) }, context.DeadlineExceeded},
		{"empty key", func(f *fixture, _ []tp.Event) { f.app.Key = [32]byte{} }, demo.ErrStore},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			events := two(f)
			tc.change(f, events)
			reject(t, f, events, tc.want)
		})
	}
}

func TestV55UntrustedFields(t *testing.T) {
	for name, args := range map[string]string{
		"authorize": `{"ticket":"T-123","priority":"high","authorized":true}`,
		"command":   `{"ticket":"T-123","priority":"high","command":"untrusted"}`,
		"address":   `{"ticket":"T-123","priority":"high","url":"untrusted"}`,
		"operation": `{"ticket":"T-123","priority":"high","operation_id":"untrusted"}`,
		"injection": `{"ticket":"T-123; untrusted","priority":"high"}`,
		"duplicate": `{"ticket":"T-123","ti\u0063ket":"T-123","priority":"high"}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			events := two(f)
			events[1].Arguments = args
			reject(t, f, events, tp.ErrArguments)
		})
	}
}

func reject(t *testing.T, f *fixture, events []tp.Event, want error) {
	t.Helper()
	step, err := f.app.Run(t.Context(), f.plan, slices.Values(events))
	if !errors.Is(err, want) || err.Error() != want.Error() || f.sends.Load() != 0 || len(step.Pairs) != 0 || step.RequestKey() != "" {
		t.Fatalf("want %v, got %v, %d sends", want, err, f.sends.Load())
	}
	files, err := os.ReadDir(f.app.Dir)
	if err != nil || len(files) != 0 {
		t.Fatal("invalid batch left operation state")
	}
}
