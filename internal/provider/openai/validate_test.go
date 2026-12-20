package openai

import (
	"errors"
	"strings"
	"testing"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/httpclient"
)

func validationInput() (*Adapter, domain.Candidate, domain.Intent) {
	a := &Adapter{alias: "alias", model: strings.Repeat("<", 256), provider: "p", deployment: "lab"}
	c := domain.Candidate{Provider: a.provider, Deployment: a.deployment, Model: a.model, Features: domain.Capabilities{Text: true, Stream: true}, ContextTokens: 8192, MaxOutputTokens: 200}
	in := domain.Intent{Request: domain.Request{Operation: domain.ChatCompletions}, Model: a.alias, Required: c.Features, Messages: []domain.Message{{Role: domain.Assistant, Content: "x"}}, MaxCompletionTokens: 100}
	return a, c, in
}

func TestValidateMatchesEncodedLimit(t *testing.T) {
	a, c, in := validationInput()
	b, err := a.encode(in, c)
	if err != nil {
		t.Fatal(err)
	}
	exact := httpclient.MaxRequestBytes - len(b) + 1
	for _, tc := range []struct {
		content string
		over    bool
	}{
		{strings.Repeat("x", exact), false},
		{strings.Repeat("x", exact+1), true},
		{strings.Repeat("\x00", exact/6), false},
		{strings.Repeat("&", exact/6+1), true},
	} {
		in.Messages[0].Content = tc.content
		err := a.Validate(in, c)
		_, postErr := a.encode(in, c)
		if err != postErr || errors.Is(err, domain.PayloadTooLarge) != tc.over {
			t.Fatalf("over=%v validate=%v encode=%v", tc.over, err, postErr)
		}
	}
}

func BenchmarkValidate(b *testing.B) {
	a, c, in := validationInput()
	a.model = "fake-text-a"
	c.Model = a.model
	in.Messages[0].Content = strings.Repeat("界", 1024)
	b.ReportAllocs()
	for b.Loop() {
		if err := a.Validate(in, c); err != nil {
			b.Fatal(err)
		}
	}
}
