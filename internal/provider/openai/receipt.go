package openai

import (
	"context"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
)

// ReceiptStream exposes upstream observations independently of delivery.
// Keep the original stream when calling ports.ReadStream. Receipt remains
// available after Close, cancellation, or a downstream consumer error.
type ReceiptStream interface {
	ports.Stream
	Receipt() Receipt
}

var _ ReceiptStream = (*stream)(nil)

// Receipt contains no model content. Evidence.Usage is the last consistent
// observation. Only UsageFinal indicates a terminal snapshot, never a price
// or proof of no charge. Complete describes the provider, not the sink.
type Receipt struct {
	ProviderRequestID string
	Evidence          domain.Evidence
	Complete          bool
	UsageFinal        bool
	// Failure preserves the upstream Next error even if ReadStream returns
	// the caller's cancellation instead. Delivery errors don't change it.
	Failure *domain.Failure
}

func (s *stream) Receipt() Receipt {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := domain.Evidence{Execution: domain.PossiblySent}
	if s.textSeen || s.finished {
		e.Execution = domain.Executed
	}
	if s.usage != nil {
		e.Usage = new(*s.usage)
	}
	r := Receipt{ProviderRequestID: s.id, Evidence: e, Complete: s.complete, UsageFinal: s.complete && s.finalSeen}
	if s.failure != "" {
		r.Failure = &domain.Failure{Reason: s.failure, ProviderRequestID: s.id, Evidence: e}
	}
	return r
}

// Validate one complete wire unit before making its events available. A
// consumer can stop between any two events, including within a single chunk.
func (s *stream) acceptFrame(ctx context.Context) domain.Reason {
	for i := range s.pending {
		e := &s.pending[i]
		e.Model, e.ProviderRequestID = s.model, s.id
		if s.seq.Accept(*e) != nil {
			return domain.UpstreamInterrupted
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, e := range s.pending {
		switch e.Kind {
		case domain.TextDelta:
			s.textSeen = true
		case domain.Finish:
			s.finished = true
		case domain.UsageEvent:
			u, prev := e.Usage, s.usage
			// Chat has a fixed prompt and cumulative completion counts.
			// Keep the earlier evidence on contradiction, never take a max.
			if s.textSeen && u.CompletionTokens == 0 ||
				prev != nil && (u.PromptTokens != prev.PromptTokens || u.CompletionTokens < prev.CompletionTokens) {
				return domain.UpstreamInterrupted
			}
			s.finalSeen = s.finished
			if prev != nil && *prev == u {
				continue
			}
			s.usage = new(u)
		case domain.End:
			if ctx.Err() != nil || s.ctx.Err() != nil {
				return domain.UpstreamInterrupted
			}
			s.complete = true
		}
		s.pending[n] = e
		n++
	}
	s.pending = s.pending[:n]
	return ""
}
