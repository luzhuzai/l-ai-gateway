package toolprotocol_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	tp "github.com/luzhuzai/l-ai-gateway/internal/toolprotocol"
)

var source = tp.Source{RequestID: "018f9c20-1111-7111-8111-111111111111"}

func stream() []tp.Event {
	return []tp.Event{
		{Source: source, Kind: tp.Delta, CallID: "call_a", Name: "set_ticket_priority", Arguments: `{"ticket":"T-1","priority":"high"}`},
		{Source: source, Kind: tp.Finish, FinishReason: "tool_calls"},
		{Source: source, Kind: tp.Done},
	}
}

func TestV55MissingDone(t *testing.T) {
	calls, err := tp.Assemble(source, slices.Values(stream()[:2]))
	if len(calls) != 0 || !errors.Is(err, tp.ErrIncomplete) {
		t.Fatalf("missing terminal event: got %d calls, error %v", len(calls), err)
	}
}

func TestInterleaved(t *testing.T) {
	end := stream()[1:]
	events := []tp.Event{
		{Source: source, Kind: tp.Delta, ToolIndex: 1, CallID: "call_b", Name: tp.SetPriority, Arguments: `{"priority":"nor`},
		{Source: source, Kind: tp.Delta, CallID: "call_a", Name: tp.SetPriority, Arguments: `{"ticket":"T-1",`},
		{Source: source, Kind: tp.Delta, ToolIndex: 1, Arguments: `mal","ticket":"T-2"}`},
		{Source: source, Kind: tp.Delta, Arguments: `"prior\u0069ty":"high"}`},
	}
	calls, err := tp.Assemble(source, slices.Values(append(events, end...)))
	want := []tp.Call{
		{ID: "call_a", Args: tp.Arguments{Ticket: "T-1", Priority: "high"}},
		{ID: "call_b", Args: tp.Arguments{Ticket: "T-2", Priority: "normal"}},
	}
	if err != nil || !slices.Equal(calls, want) {
		t.Fatalf("incorrectly assembled %d calls, error %v", len(calls), err)
	}
}

func TestV55InvalidSequence(t *testing.T) {
	good := stream()
	mutate := func(change func([]tp.Event)) []tp.Event {
		events := stream()
		change(events)
		return events
	}
	for _, tc := range []struct {
		name   string
		events []tp.Event
		want   error
	}{
		{"empty", nil, tp.ErrIncomplete},
		{"finish only", good[1:], tp.ErrIncomplete},
		{"no finish", []tp.Event{good[0], good[2]}, tp.ErrIncomplete},
		{"refusal", mutate(func(e []tp.Event) { e[1].FinishReason = "content_filter" }), tp.ErrIncomplete},
		{"late error", append(stream(), tp.Event{Source: source, Kind: "error"}), tp.ErrIncomplete},
		{"two finishes", append(stream()[:2:2], good[1:]...), tp.ErrIncomplete},
		{"two terminals", append(stream(), good[2]), tp.ErrIncomplete},
		{"delta after finish", append(stream()[:2:2], good[0], good[2]), tp.ErrIncomplete},
		{"mixed finish", mutate(func(e []tp.Event) { e[1].Arguments = "x" }), tp.ErrIncomplete},
		{"mixed delta", mutate(func(e []tp.Event) { e[0].FinishReason = "length" }), tp.ErrIncomplete},
		{"mixed request", mutate(func(e []tp.Event) { e[1].RequestID = "018f9c20-2222-7222-8222-222222222222" }), tp.ErrSource},
		{"mixed choice", mutate(func(e []tp.Event) { e[2].ChoiceIndex = 1 }), tp.ErrSource},
		{"negative", mutate(func(e []tp.Event) { e[0].ToolIndex = -1 }), tp.ErrIndex},
		{"gap", mutate(func(e []tp.Event) { e[0].ToolIndex = 1 }), tp.ErrIndex},
		{"missing id", mutate(func(e []tp.Event) { e[0].CallID = "" }), tp.ErrCallID},
		{"bad id", mutate(func(e []tp.Event) { e[0].CallID = "call\n" }), tp.ErrCallID},
		{"repeated start", append([]tp.Event{good[0]}, good...), tp.ErrIndex},
		{"duplicate id", append([]tp.Event{{Source: source, Kind: tp.Delta, ToolIndex: 1, Name: tp.SetPriority, CallID: "call_a"}}, good...), tp.ErrCallID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls, err := tp.Assemble(source, slices.Values(tc.events))
			if len(calls) != 0 || !errors.Is(err, tc.want) {
				t.Fatalf("got %d calls and %v, want %v", len(calls), err, tc.want)
			}
		})
	}
}

func TestV55StrictArguments(t *testing.T) {
	for _, args := range []string{
		"", "null", "[]", "{}", `{"ticket":"T-1"}`,
		`{"ticket":"T-1","priority":null}`,
		`{"ticket":"T-1","priority":1}`,
		`{"ticket":["T-1"],"priority":"high"}`,
		`{"ticket":"T-1","Priority":"high"}`,
		`{"ticket":"T-1","priority":"high","prior\u0069ty":"high"}`,
		`{"ticket":"T-1","priority":"urgent"}`,
		`{"ticket":"T-1","priority":"high"}{}`,
		`{"ticket":"T-1","priority":"high"}x`,
		`{"ticket":"T-01","priority":"high"}`,
		`{"ticket":"T-123456789","priority":"high"}`,
		`{"ticket":"T-1\ud800","priority":"high"}`,
		`{"ticket":"T-` + "\xff" + `","priority":"high"}`,
	} {
		events := stream()
		events[0].Arguments = args
		calls, err := tp.Assemble(source, slices.Values(events))
		if len(calls) != 0 || !errors.Is(err, tp.ErrArguments) {
			t.Fatalf("invalid arguments returned %d calls, error %v", len(calls), err)
		}
	}
}

func TestV55Limits(t *testing.T) {
	events := stream()
	var calls []tp.Event
	size := 0
	for i := range tp.MaxCalls {
		e := events[0]
		e.ToolIndex = i
		e.CallID = fmt.Sprintf("call_%d", i)
		calls = append(calls, e)
		size += len(e.CallID) + len(e.Name) + len(e.Arguments)
	}
	tail := tp.Event{Source: source, Kind: tp.Delta, Arguments: strings.Repeat(" ", tp.MaxBytes-size)}
	events = append(append(calls, tail), events[1:]...)
	got, err := tp.Assemble(source, slices.Values(events))
	if err != nil || len(got) != tp.MaxCalls {
		t.Fatal("exact limits", len(got), err)
	}
	events[tp.MaxCalls].Arguments += " "
	if got, err := tp.Assemble(source, slices.Values(events)); len(got) != 0 || err != tp.ErrByteLimit {
		t.Fatal("aggregate bytes", len(got), err)
	}
	events[tp.MaxCalls] = tp.Event{Source: source, Kind: tp.Delta, ToolIndex: tp.MaxCalls, CallID: "overflow", Name: tp.SetPriority}
	if got, err := tp.Assemble(source, slices.Values(events)); len(got) != 0 || err != tp.ErrCallLimit {
		t.Fatal("call count", len(got), err)
	}
}

func TestV55AbsentStream(t *testing.T) {
	if got, err := tp.Assemble(source, nil); len(got) != 0 || err != tp.ErrIncomplete {
		t.Fatal("absent stream", len(got), err)
	}
}
