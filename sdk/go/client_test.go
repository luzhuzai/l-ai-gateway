package sdk

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	lquic "github.com/luzhuzai/LQUIC"
	quicclient "github.com/luzhuzai/LQUIC/client"
	"github.com/luzhuzai/LQUIC/http3"
)

const (
	taskID = "018f9c20-4444-7444-8444-444444444444"
	stepID = "018f9c20-5555-7555-8555-555555555555"
)

func local(t *testing.T, origin, token string) *Client {
	t.Helper()
	c, err := New(Config{BaseURL: origin, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func message() ChatInput {
	return ChatInput{Model: "model", Messages: []Message{{Role: "user", Content: "synthetic-text"}}, MaxCompletionTokens: 10, Stream: true}
}

func TestCheckpointBinding(t *testing.T) {
	c := local(t, "https://example.invalid", "fixture-token")
	op, err := c.PrepareChat(taskID, stepID, message())
	if err != nil {
		t.Fatal(err)
	}
	b := op.Checkpoint()
	restored, err := c.Restore(b, message())
	if err != nil || restored.key != op.key || restored.ID() != op.ID() || op.ID() == op.key || !bytes.Equal(restored.body, op.body) {
		t.Fatal("identity did not survive restore")
	}
	for _, s := range []string{op.key, c.token, message().Messages[0].Content} {
		if bytes.Contains(b, []byte(s)) || strings.Contains(fmt.Sprintf("%+v %#v %#v", op, op, c), s) {
			t.Error("secret or content disclosed")
		}
	}
	in := message()
	in.Messages[0].Content += "!"
	if _, err = c.Restore(b, in); !errors.Is(err, ErrInvalid) {
		t.Fatal("changed input")
	}
	for _, other := range []*Client{local(t, c.origin, "rotated-token"), local(t, "https://other.invalid", c.token)} {
		if _, err = other.Restore(b, message()); !errors.Is(err, ErrInvalid) {
			t.Fatal("credential or origin changed")
		}
	}
	for _, id := range []string{taskID, stepID, op.ID()} {
		modified := bytes.Replace(b, []byte(id), []byte("018f9c20-6666-7666-8666-666666666666"), 1)
		if _, err = c.Restore(modified, message()); !errors.Is(err, ErrInvalid) {
			t.Fatal("altered checkpoint")
		}
	}
	if _, err = op.Recover(t.Context()); !errors.Is(err, ErrOperationState) {
		t.Fatal("recovery before first submission")
	}
}

func TestRequestShape(t *testing.T) {
	c := local(t, "https://example.invalid", "fixture")
	chat, _ := c.PrepareChat(taskID, stepID, message())
	create, _ := c.PrepareCreate(TaskInput{BudgetNanos: 1, MaxSteps: 1, MaxAttempts: 1, MaxParallel: 1, DeadlineAt: time.Unix(1800000000, 0).UTC()})
	cancel, _ := c.PrepareCancel(taskID)
	seen := map[string]bool{}
	for _, op := range []*Operation{chat, create, cancel} {
		r := c.request(t.Context(), op.submission)
		k := r.Header.Get("Idempotency-Key")
		if r.GetBody != nil || r.Method != "POST" || k == "" || seen[k] || r.ContentLength != int64(len(op.body)) || (r.Body == nil) != (op == cancel) {
			t.Fatal("replayable POST, duplicate key or wrong length")
		}
		seen[k] = true
		if (r.Header.Get("X-Task-Id") != "") != (op == chat) || (r.Header.Get("X-Step-Id") != "") != (op == chat) {
			t.Fatal("association on wrong route")
		}
	}
	for _, ids := range [][2]string{{taskID, ""}, {"", stepID}, {"x", stepID}} {
		if _, err := c.PrepareChat(ids[0], ids[1], message()); !errors.Is(err, ErrInvalid) {
			t.Fatal("invalid reference")
		}
	}
	in := message()
	in.Messages[0].Content = strings.Repeat("x", maxInput)
	if _, err := c.PrepareChat("", "", in); !errors.Is(err, ErrInvalid) {
		t.Fatal("oversized POST")
	}
	for _, origin := range []string{"http://example.invalid", "https://a@b.invalid", "https://example.invalid/path", "https://example.invalid?token=x"} {
		if _, err := New(Config{BaseURL: origin, Token: "fixture"}); !errors.Is(err, ErrInvalid) {
			t.Fatal("invalid origin")
		}
	}
}

func TestFallbackEvidence(t *testing.T) {
	handshake := func(err error) error { return &quicclient.ConnectError{Stage: quicclient.StageHandshake, Err: err} }
	udp := &net.OpError{Op: "read", Net: "udp", Err: net.ErrClosed}
	for _, err := range []error{http3.ErrRequestRejected, context.Canceled, context.DeadlineExceeded, io.EOF, net.ErrClosed, udp, lquic.ErrHandshakeTimeout, handshake(context.Canceled), handshake(x509.UnknownAuthorityError{})} {
		if canFallback(err) {
			t.Fatal("ambiguous or TLS failure allowed replay")
		}
	}
	for _, err := range []error{handshake(lquic.ErrHandshakeTimeout), handshake(udp), &quicclient.ConnectError{Stage: quicclient.StageDial, Err: net.ErrClosed}} {
		if !canFallback(err) {
			t.Fatal("missing connect evidence")
		}
	}
}

func TestDecodeFailsClosed(t *testing.T) {
	for _, body := range []string{
		`{"task_id":"` + taskID + `","status":"private-marker"}`,
		`{"task_id":"` + stepID + `","status":"ACTIVE"}`,
		`{"task_id":"` + taskID + `","status":"ACTIVE","current_parallel":-1}`,
	} {
		res := Result{Audit: Audit{HTTPStatus: 200, ResponseID: stepID, Operation: "tasks.get", TaskID: taskID}}
		resp := &http.Response{Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{"Content-Type": {"application/json"}}}
		if err := res.decode(t.Context(), resp, submission{}); !errors.Is(err, ErrResponse) {
			t.Error("invalid task response")
		}
	}
	var usage Usage
	for _, body := range []string{`{}`, `{"total_tokens":0}`, `{"prompt_tokens":1,"completion_tokens":2,"total_tokens":2}`} {
		if json.Unmarshal([]byte(body), &usage) == nil {
			t.Error("missing or inconsistent counts treated as real usage")
		}
	}
}

func TestStreamBounds(t *testing.T) {
	for _, data := range []string{
		strings.Repeat("x", 257<<10),
		strings.Repeat("data: "+`{"choices":[{"index":0,"delta":{"content":"`+strings.Repeat("x", 128<<10)+`"}}]}`+"\n\n", 33),
		"data: " + `{"choices":[{"index":0,"delta":{"tool_calls":[]},"finish_reason":"stop"}]}` + "\n\ndata: [DONE]\n\n",
	} {
		res := Result{Audit: Audit{StartedAt: time.Now()}}
		if !errors.Is(res.completion(t.Context(), strings.NewReader(data), submission{stream: true}), ErrIncomplete) || len(res.Text) > maxResponse {
			t.Fatal("unsafe stream accepted")
		}
	}
}
