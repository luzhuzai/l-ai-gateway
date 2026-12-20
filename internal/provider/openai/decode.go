package openai

import (
	"bytes"
	"encoding/json"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

// Pointers distinguish missing fields from the explicit zeros needed for
// choice index and token counts. Only documented text semantics are mapped.
type chunk struct {
	ID          string          `json:"id"`
	Object      string          `json:"object"`
	Model       string          `json:"model"`
	Created     int64           `json:"created"`
	Fingerprint string          `json:"system_fingerprint"`
	Tier        string          `json:"service_tier"`
	Choices     []choice        `json:"choices"`
	Usage       *usage          `json:"usage"`
	Error       json.RawMessage `json:"error"`
}

type choice struct {
	Index    *int                 `json:"index"`
	Delta    *output              `json:"delta"`
	Message  *output              `json:"message"`
	Finish   *domain.FinishReason `json:"finish_reason"`
	Logprobs json.RawMessage      `json:"logprobs"`
}

type output struct {
	Role        domain.Role       `json:"role"`
	Content     *string           `json:"content"`
	Refusal     *string           `json:"refusal"`
	Annotations []json.RawMessage `json:"annotations"`
}

type usage struct {
	Prompt     *int64 `json:"prompt_tokens"`
	Completion *int64 `json:"completion_tokens"`
	Total      *int64 `json:"total_tokens"`
	// Subtotals are already included in the two text price dimensions.
	PromptDetails     json.RawMessage `json:"prompt_tokens_details"`
	CompletionDetails json.RawMessage `json:"completion_tokens_details"`
}

func (u *usage) snapshot() (*domain.Usage, bool) {
	if u == nil {
		return nil, true
	}
	if u.Prompt == nil || u.Completion == nil || u.Total == nil || *u.Prompt < 0 || *u.Completion < 0 ||
		*u.Total < *u.Prompt || *u.Total-*u.Prompt != *u.Completion {
		return nil, false
	}
	return &domain.Usage{PromptTokens: *u.Prompt, CompletionTokens: *u.Completion, TotalTokens: *u.Total}, true
}

func (s *stream) decode(data []byte, streaming bool) domain.Reason {
	if reason := checkWire(data); reason != "" {
		return reason
	}
	var c chunk
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return domain.UnsupportedCapability
	}
	if c.Error != nil {
		return domain.UpstreamFailure
	}
	if c.Model != "" && c.Model != s.model || c.ID != "" && s.generation != "" && c.ID != s.generation ||
		len(c.ID) > 256 {
		return domain.UpstreamInterrupted
	}
	if c.ID != "" {
		s.generation = c.ID
	}
	object := "chat.completion"
	if streaming {
		object += ".chunk"
	}
	if c.Object != "" && c.Object != object || len(c.Choices) > 1 {
		return domain.UnsupportedCapability
	}
	u, ok := c.Usage.snapshot()
	if !ok || c.Choices == nil || len(c.Choices) == 0 && (!streaming || u == nil) {
		return domain.UpstreamInterrupted
	}
	if len(c.Choices) == 1 {
		q := c.Choices[0]
		if q.Index == nil || *q.Index != 0 || q.Finish != nil && !q.Finish.Valid() {
			return domain.UnsupportedCapability
		}
		out := q.Delta
		if !streaming {
			out = q.Message
		}
		if out == nil || streaming && q.Message != nil || !streaming && (q.Delta != nil || q.Finish == nil || out.Content == nil || out.Role != domain.Assistant) {
			return domain.UpstreamInterrupted
		}
		if out.Role != "" && out.Role != domain.Assistant || out.Refusal != nil || len(out.Annotations) > 0 {
			return domain.UnsupportedCapability
		}
		if out.Content != nil && *out.Content != "" {
			s.pending = append(s.pending, domain.Event{Kind: domain.TextDelta, Text: *out.Content})
		}
		if q.Finish != nil {
			s.pending = append(s.pending, domain.Event{Kind: domain.Finish, FinishReason: *q.Finish})
		}
	}
	// Even an identical value may confirm an earlier snapshot after Finish.
	if u != nil {
		s.pending = append(s.pending, domain.Event{Kind: domain.UsageEvent, Usage: *u})
	}
	return ""
}
