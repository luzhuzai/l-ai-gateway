package domain

type FinishReason string
type EventKind uint8

const (
	Stop          FinishReason = "stop"
	Length        FinishReason = "length"
	ContentFilter FinishReason = "content_filter"
)

const (
	Start EventKind = iota + 1
	TextDelta
	ToolDelta // Reserved. Text v1 rejects it.
	UsageEvent
	Finish
	End
	Fault
)

// Event is an in-process value. Text must not be put into a ledger or logs.
type Event struct {
	Kind              EventKind
	ProviderRequestID string
	Model             string // physical model, never the client alias
	Position          uint64 // provider-confirmed, one-based position, zero if unavailable
	Text              string
	Usage             Usage
	FinishReason      FinishReason
	Reason            Reason
}

// StreamCursor identifies the last completely consumed event of one generation.
// It is not an authorization to generate again.
type StreamCursor struct {
	Model             string
	ProviderRequestID string
	Position          uint64
}

// Sequence validates normalized events without buffering the response. A
// Finish can be followed by usage. Only End confirms protocol completion.
type Sequence struct {
	started, finished, terminal bool
	model, providerRequestID    string
}

func (r FinishReason) Valid() bool {
	return r == Stop || r == Length || r == ContentFilter
}

func (s *Sequence) Accept(e Event) error {
	if s.terminal {
		return UpstreamInterrupted
	}
	err := s.accept(e)
	if err != nil || e.Kind == End || e.Kind == Fault {
		s.terminal = true
	}
	return err
}

func (s *Sequence) accept(e Event) error {
	if e.Model != "" {
		if s.model != "" && s.model != e.Model {
			return UpstreamInterrupted
		}
		s.model = e.Model
	}
	if e.ProviderRequestID != "" {
		if s.providerRequestID != "" && s.providerRequestID != e.ProviderRequestID {
			return UpstreamInterrupted
		}
		s.providerRequestID = e.ProviderRequestID
	}
	switch e.Kind {
	case Start:
		if s.started {
			return UpstreamInterrupted
		}
	case TextDelta:
		if s.finished {
			return UpstreamInterrupted
		}
	case UsageEvent:
		// Usage may arrive independently of text.
	case Finish:
		if s.finished || !e.FinishReason.Valid() {
			return UpstreamInterrupted
		}
		s.finished = true
	case End:
		if !s.finished {
			return UpstreamInterrupted
		}
	case Fault:
		// A failure can interrupt the stream at any time.
	case ToolDelta:
		return UnsupportedCapability
	default:
		return UpstreamInterrupted
	}
	s.started = true
	return nil
}

// CanCommit applies after Accept. Empty completions require a valid Finish.
func (e Event) CanCommit() bool {
	return e.Kind == TextDelta && e.Text != "" || e.Kind == Finish && e.FinishReason.Valid()
}
