// Package toolprotocol assembles normalized tools.next/1 events. It has no
// provider, authorization or execution hooks.
package toolprotocol

import (
	"errors"
	"iter"
	"regexp"
	"strings"

	"github.com/luzhuzai/l-ai-gateway/internal/identity"
)

const (
	MaxCalls    = 8
	MaxBytes    = 16 << 10
	SetPriority = "set_ticket_priority"

	Delta  = "delta"
	Finish = "finish"
	Done   = "done"
)

var (
	ErrIncomplete  = errors.New("incomplete_tool_stream")
	ErrSource      = errors.New("invalid_tool_source")
	ErrIndex       = errors.New("invalid_tool_index")
	ErrCallID      = errors.New("invalid_tool_call_id")
	ErrCallLimit   = errors.New("tool_call_limit")
	ErrByteLimit   = errors.New("tool_byte_limit")
	ErrUnknownTool = errors.New("unknown_tool")
	ErrArguments   = errors.New("invalid_tool_arguments")

	validID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

type Source struct {
	RequestID   string
	ChoiceIndex int
}

// Event is adapter output, not a wire decoder. Only the adapter can attest
// Done. It must surface errors as non-success events and never synthesize
// Done on EOF.
type Event struct {
	Source
	Kind                    string
	ToolIndex               int
	CallID, Name, Arguments string
	FinishReason            string
}

// Call can only represent set_ticket_priority in this revision.
type Call struct {
	ID   string
	Args Arguments
}

type fragment struct {
	id   string
	args strings.Builder
}

type assembly struct {
	parts            [MaxCalls]fragment
	count, remaining int
}

func (a *assembly) add(e Event) error {
	if e.ToolIndex < 0 {
		return ErrIndex
	}
	if e.ToolIndex >= MaxCalls {
		return ErrCallLimit
	}
	for _, s := range []string{e.CallID, e.Name, e.Arguments} {
		if len(s) > a.remaining {
			return ErrByteLimit
		}
		a.remaining -= len(s)
	}
	f := &a.parts[e.ToolIndex]
	if f.id == "" {
		if e.Name != SetPriority {
			return ErrUnknownTool
		}
		if !validID.MatchString(e.CallID) {
			return ErrCallID
		}
		for i := range a.parts {
			if a.parts[i].id == e.CallID {
				return ErrCallID
			}
		}
		f.id = strings.Clone(e.CallID)
		a.count++
	} else if e.Name != "" || e.CallID != "" || e.Arguments == "" {
		return ErrIndex
	}
	f.args.WriteString(e.Arguments)
	return nil
}

// Assemble accepts a single selected choice. Never expose a valid prefix,
// even if every argument parsed before a late failure.
func Assemble(src Source, events iter.Seq[Event]) ([]Call, error) {
	if src.RequestID == "" || identity.UUID(src.RequestID) != src.RequestID || src.ChoiceIndex < 0 {
		return nil, ErrSource
	}
	if events == nil {
		return nil, ErrIncomplete
	}
	a := assembly{remaining: MaxBytes}
	var finished, done bool
	for e := range events {
		if e.Source != src {
			return nil, ErrSource
		}
		if done {
			return nil, ErrIncomplete
		}
		switch e.Kind {
		case Delta:
			if finished || e.FinishReason != "" {
				return nil, ErrIncomplete
			}
			if err := a.add(e); err != nil {
				return nil, err
			}
		case Finish:
			if finished || a.count == 0 || e != (Event{Source: src, Kind: Finish, FinishReason: "tool_calls"}) {
				return nil, ErrIncomplete
			}
			finished = true
		case Done:
			if !finished || e != (Event{Source: src, Kind: Done}) {
				return nil, ErrIncomplete
			}
			done = true
		default:
			return nil, ErrIncomplete
		}
	}
	if !done {
		return nil, ErrIncomplete
	}
	calls := make([]Call, a.count)
	for i := range calls {
		f := &a.parts[i]
		if f.id == "" {
			return nil, ErrIndex
		}
		args, ok := parse(f.args.String())
		if !ok {
			return nil, ErrArguments
		}
		calls[i] = Call{ID: f.id, Args: args}
	}
	return calls, nil
}
