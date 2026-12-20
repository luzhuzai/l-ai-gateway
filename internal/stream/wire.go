package stream

import (
	"strconv"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

// A nil destination counts exactly the same bytes as the encoding pass.
// Variable text must be escaped by content before it reaches raw.
type wire struct {
	data  []byte
	size  int
	plain bool // all variable strings in this measured event need no escaping
}

func (w *wire) raw(v string) {
	if w.data == nil {
		w.size += len(v)
		return
	}
	w.data = append(w.data, v...)
}

func (w *wire) number(n int64) {
	if w.data != nil {
		w.data = strconv.AppendInt(w.data, n, 10)
		return
	}
	var digits [20]byte
	w.size += len(strconv.AppendInt(digits[:0], n, 10))
}

// content appends the interior of a JSON string. Input has already passed
// UTF-8 validation. No model output can insert a literal SSE line break.
func (w *wire) content(v string) {
	// Only the very same event is emitted after measurement, under Sink.mu.
	if w.data == nil {
		w.size += len(v)
	} else if w.plain {
		w.raw(v)
		return
	}
	const hex = "0123456789abcdef"
	start := 0
	for i := 0; i < len(v); i++ {
		c := v[i]
		if c >= 0x20 && c != '"' && c != '\\' {
			continue
		}
		var short byte
		switch c {
		case '"', '\\':
			short = c
		case '\n':
			short = 'n'
		case '\r':
			short = 'r'
		case '\t':
			short = 't'
		}
		if w.data == nil {
			w.plain = false
			// The input byte was counted above. Add only the expansion.
			if short != 0 {
				w.size++
			} else {
				w.size += 5
			}
			continue
		}
		w.data = append(w.data, v[start:i]...)
		if short != 0 {
			w.data = append(w.data, '\\', short)
		} else {
			w.data = append(w.data, '\\', 'u', '0', '0', hex[c>>4], hex[c&15])
		}
		start = i + 1
	}
	if w.data != nil {
		w.data = append(w.data, v[start:]...)
	}
}

func (w *wire) prefix(s *Sink) {
	w.raw(`{"id":"chatcmpl-`)
	w.raw(s.id)
	w.raw(`","object":"chat.completion`)
	if s.stream {
		w.raw(".chunk")
	}
	w.raw(`","created":`)
	w.raw(s.created)
	w.raw(`,"model":"`)
	w.content(s.model)
	w.raw(`","choices":[`)
}

func (w *wire) usage(u domain.Usage) {
	w.raw(`,"usage":{"prompt_tokens":`)
	w.number(u.PromptTokens)
	w.raw(`,"completion_tokens":`)
	w.number(u.CompletionTokens)
	w.raw(`,"total_tokens":`)
	w.number(u.TotalTokens)
	w.raw("}")
}

const (
	doneFrame   = "data: [DONE]\n\n"
	faultPrefix = "event: error\ndata: " + `{"error":{"type":"upstream_error","code":"upstream_interrupted","message":"上游响应中断","request_id":"`
	faultSuffix = "\"}}\n\n"
	// New accepts only canonical 36-byte request UUIDs.
	terminalBytes = max(len(doneFrame), len(faultPrefix)+36+len(faultSuffix))
)

func (w *wire) event(s *Sink, e domain.Event) {
	switch e.Kind {
	case domain.End:
		w.raw(doneFrame)
	case domain.Fault:
		w.raw(faultPrefix)
		w.raw(s.id)
		w.raw(faultSuffix)
	default:
		w.raw("data: ")
		w.prefix(s)
		if e.Kind == domain.UsageEvent {
			w.raw("]")
			w.usage(e.Usage)
		} else {
			w.raw(`{"index":0,"delta":{`)
			first := !s.Committed()
			if first {
				w.raw(`"role":"assistant"`)
			}
			if e.Kind == domain.TextDelta {
				if first {
					w.raw(",")
				}
				w.raw(`"content":"`)
				w.content(e.Text)
				w.raw(`"},"finish_reason":null`)
			} else {
				w.raw(`},"finish_reason":"`)
				w.raw(string(e.FinishReason))
				w.raw(`"`)
			}
			w.raw("}]")
		}
		w.raw("}\n\n")
	}
}

// Only one frame is live at a time. The first charge covers both the frame
// and its future replacement by either terminal event, even at the hard cap.
func (s *Sink) frame(e domain.Event) error {
	measure := wire{plain: true}
	measure.event(s, e)
	if err := s.buf.grow(max(measure.size, terminalBytes)); err != nil {
		return err
	}
	dst := wire{data: s.buf.data, plain: measure.plain}
	dst.event(s, e)
	s.buf.data = dst.data
	terminal := e.Kind == domain.Fault || e.Kind == domain.End
	if err := s.write(terminal); err != nil {
		return err
	}
	if !terminal {
		s.buf.drop(terminalBytes)
	}
	return nil
}

func (w *wire) jsonPart(s *Sink, e domain.Event) {
	first := len(s.buf.data) == 0
	if first {
		w.prefix(s)
		w.raw(`{"index":0,"message":{"role":"assistant","content":"`)
	}
	switch e.Kind {
	case domain.TextDelta:
		w.content(e.Text)
	case domain.Finish:
		w.raw(`"},"finish_reason":"`)
		w.raw(string(e.FinishReason))
		w.raw(`"}]`)
	case domain.End:
		w.jsonTail(s)
	}
}

func (w *wire) jsonTail(s *Sink) {
	if s.hasUsage {
		w.usage(s.usage)
	}
	w.raw("}")
}

// The buffer contains the final wire bytes, not a second copy of the text.
func (s *Sink) aggregate(e domain.Event) error {
	measure := wire{plain: true}
	measure.jsonPart(s, e)
	// End is offered only after persistence. Reserve the closing bytes on
	// Finish and recheck on every later usage snapshot, before that barrier.
	if e.Kind == domain.Finish {
		s.jsonFinished = true
	}
	if s.jsonFinished && e.Kind != domain.End {
		measure.jsonTail(s)
	}
	if err := s.buf.grow(measure.size); err != nil {
		return err
	}
	dst := wire{data: s.buf.data, plain: measure.plain}
	dst.jsonPart(s, e)
	s.buf.data = dst.data
	if e.Kind != domain.End {
		return nil
	}
	return s.write(true)
}
