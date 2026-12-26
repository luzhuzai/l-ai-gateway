package sdk

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/sseparse"
)

type output struct {
	Role    string          `json:"role"`
	Content *string         `json:"content"`
	Tools   json.RawMessage `json:"tool_calls"`
}

type chunk struct {
	Error   json.RawMessage `json:"error"`
	Choices []struct {
		Index   *int                 `json:"index"`
		Delta   *output              `json:"delta"`
		Message *output              `json:"message"`
		Finish  *domain.FinishReason `json:"finish_reason"`
	} `json:"choices"`
	Usage *Usage `json:"usage"`
}

func (res *Result) completion(ctx context.Context, body io.Reader, s submission) error {
	var text strings.Builder
	defer func() { res.Text = text.String() }()
	if !s.stream {
		var c chunk
		if readJSON(body, &c) != nil || !res.accept(&text, c, false) {
			return ErrIncomplete
		}
		return nil
	}
	reader := sseparse.New(body)
	for {
		frame, err := reader.Next()
		if err != nil {
			return ErrIncomplete
		}
		offset := text.Len()
		done, valid := res.event(&text, frame)
		frame.Release()
		if text.Len() > offset && s.observe != nil {
			s.observe(ctx, text.String()[offset:])
		}
		if !valid || ctx.Err() != nil {
			return ErrIncomplete
		}
		if done {
			return nil
		}
	}
}

func (res *Result) event(text *strings.Builder, frame sseparse.Event) (done, valid bool) {
	switch frame.Name {
	case "ping":
		return false, true
	case "", "message":
	default:
		return false, false // includes event: error even if followed by [DONE]
	}
	if bytes.Equal(frame.Data, []byte("[DONE]")) {
		return true, res.FinishReason != ""
	}
	if len(frame.Data) == 0 {
		return false, true
	}
	var c chunk
	return false, json.Unmarshal(frame.Data, &c) == nil && res.accept(text, c, true)
}

func (res *Result) accept(text *strings.Builder, c chunk, stream bool) bool {
	if c.Error != nil || c.Choices == nil || len(c.Choices) > 1 {
		return false
	}
	if c.Usage != nil {
		res.Usage = c.Usage
	}
	if len(c.Choices) == 0 {
		return stream && c.Usage != nil
	}
	v := c.Choices[0]
	if v.Index == nil || *v.Index != 0 || res.FinishReason != "" || (v.Finish != nil && !v.Finish.Valid()) {
		return false
	}
	part := v.Delta
	if stream {
		if part == nil || v.Message != nil || (part.Role != "" && part.Role != "assistant") {
			return false
		}
	} else {
		part = v.Message
		if v.Delta != nil || v.Finish == nil || part == nil || part.Role != "assistant" || part.Content == nil {
			return false
		}
	}
	if part.Tools != nil {
		return false
	}
	if part.Content != nil && *part.Content != "" {
		if len(*part.Content) > maxResponse-text.Len() {
			return false
		}
		if res.TTFT == nil {
			d := time.Since(res.StartedAt)
			res.TTFT = &d
		}
		text.WriteString(*part.Content)
	}
	if v.Finish != nil {
		res.FinishReason = string(*v.Finish)
	}
	return true
}
