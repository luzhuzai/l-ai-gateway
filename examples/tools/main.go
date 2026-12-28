// Command tools runs one isolated round against an in-memory ticket.
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	demo "github.com/luzhuzai/l-ai-gateway/examples/tools/runtime"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
	tp "github.com/luzhuzai/l-ai-gateway/internal/toolprotocol"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	dir, err := os.MkdirTemp("", "tools-next-*")
	if err != nil {
		return demo.ErrStore
	}
	defer os.RemoveAll(dir) // synthetic state only
	q := domain.Request{
		ID: "018f9c20-1111-7111-8111-111111111111", Operation: domain.ChatCompletions, Deadline: time.Now().Add(5 * time.Second),
		Principal: domain.Principal{
			Tenant:  "018f9c20-2222-7222-8222-222222222222",
			Project: "018f9c20-3333-7333-8333-333333333333",
			ID:      "018f9c20-4444-7444-8444-444444444444",
		},
		Ref: domain.TaskRef{Task: "018f9c20-5555-7555-8555-555555555555", Step: "018f9c20-6666-7666-8666-666666666666"},
	}
	target := demo.Route{Provider: "lab", Deployment: "local", Model: "synthetic"}
	op := demo.Operation{ID: "018f9c20-7777-7777-8777-777777777777", Args: tp.Arguments{Ticket: "T-42", Priority: "high"}}
	plan := demo.Plan{Request: q, Origin: target, Target: target, NextStep: "018f9c20-8888-7888-8888-888888888888", Operations: []demo.Operation{op, op}}

	tickets := map[string]string{"T-42": "normal"}
	writes := 0
	app := demo.Runtime{
		Dir: dir,
		Current: func() demo.Grant {
			return demo.Grant{Principal: q.Principal, Task: q.Ref.Task, Tickets: map[string]bool{"T-42": true},
				CallsLeft: 2, RoundsLeft: 1, BudgetOK: true}
		},
		Simulate: func(ctx context.Context, op demo.Operation) (string, error) {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			tickets[op.Args.Ticket] = op.Args.Priority
			writes++
			return identity.NewID()
		},
	}
	rand.Read(app.Key[:])
	src := tp.Source{RequestID: string(q.ID)}
	events := []tp.Event{
		{Source: src, Kind: tp.Delta, CallID: "call_a", Name: tp.SetPriority, Arguments: `{"ticket":"T-42",`},
		{Source: src, Kind: tp.Delta, ToolIndex: 1, CallID: "call_b", Name: tp.SetPriority, Arguments: `{"priority":"high","ticket":"T-42"}`},
		{Source: src, Kind: tp.Delta, Arguments: `"priority":"high"}`},
		{Source: src, Kind: tp.Finish, FinishReason: "tool_calls"},
		{Source: src, Kind: tp.Done},
	}
	step, err := app.Run(context.Background(), plan, slices.Values(events))
	if err != nil {
		return err
	}
	if writes != 1 || tickets["T-42"] != "high" || len(step.Pairs) != 2 || !step.Pairs[1].Reused || step.Pairs[0].Receipt != step.Pairs[1].Receipt ||
		step.Ref.Step != plan.NextStep || step.RequestKey() == "" {
		return errors.New("unexpected simulation result")
	}
	fmt.Printf("proposals=%d simulated_writes=%d reused=1 follow_up_steps=1\n", len(step.Pairs), writes)
	return nil
}
