package sdk

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/luzhuzai/l-ai-gateway/internal/identity"
)

var (
	ErrInvalid        = errors.New("sdk: invalid configuration, input or checkpoint")
	ErrClosed         = errors.New("sdk: client closed")
	ErrParallel       = errors.New("sdk: local task concurrency limit")
	ErrOperationState = errors.New("sdk: operation not eligible for this action")
	ErrTransport      = errors.New("sdk: transport failure")
	ErrUnknownID      = errors.New("sdk: original request ID unknown, verify operation before recovery")
	ErrIncomplete     = errors.New("sdk: incomplete completion")
	ErrResponse       = errors.New("sdk: invalid gateway response")
)

type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type ChatInput struct {
	Model               string    `json:"model"`
	Messages            []Message `json:"messages"`
	MaxCompletionTokens int64     `json:"max_completion_tokens"`
	Stream              bool      `json:"stream"`
}

type TaskInput struct {
	BudgetNanos int64     `json:"budget_nanos"`
	DeadlineAt  time.Time `json:"deadline_at"`
	MaxSteps    int32     `json:"max_steps"`
	MaxParallel int32     `json:"max_parallel"`
	MaxAttempts int32     `json:"max_attempts"`
}

const (
	tasksPath = "/gw/v1/tasks"
	chatPath  = "/v1/chat/completions"
	maxInput  = 1 << 20
)

// NewID allocates an independent application or task step UUID.
func NewID() (string, error) { return identity.NewID() }

type checkpoint struct {
	ID, API, Task, Step string
	Binding             []byte
}

// Operation freezes a single POST. Copies share the same one-shot guard.
type Operation struct {
	client *Client
	submission
	record checkpoint
	state  *atomic.Int32
}

func (o *Operation) ID() string      { return o.record.ID }
func (o Operation) GoString() string { return o.String() }
func (o Operation) String() string   { return "sdk.Operation(" + o.ID() + ")" }

func (c *Client) PrepareChat(task, step string, in ChatInput) (*Operation, error) {
	return c.prepare(checkpoint{API: "chat.completions", Task: task, Step: step}, in)
}
func (c *Client) PrepareCreate(in TaskInput) (*Operation, error) {
	return c.prepare(checkpoint{API: "tasks.create"}, in)
}
func (c *Client) PrepareCancel(task string) (*Operation, error) {
	return c.prepare(checkpoint{API: "tasks.cancel", Task: task}, nil)
}

// Use separate domains for the wire key and checkpoint. A random operation
// UUID alone never discloses the key. Rotation requires manual reconciliation.
func (c *Client) mac(label string, fields ...string) []byte {
	h := hmac.New(sha256.New, []byte(c.token))
	h.Write([]byte(label))
	h.Write([]byte{0})
	h.Write([]byte(c.origin))
	for _, s := range fields {
		h.Write([]byte{0})
		h.Write([]byte(s))
	}
	return h.Sum(nil)
}

func (c *Client) prepare(rec checkpoint, input any) (*Operation, error) {
	if c.closed.Err() != nil {
		return nil, ErrClosed
	}
	s := submission{task: identity.UUID(rec.Task), step: identity.UUID(rec.Step)}
	if rec.Task != "" && s.task == "" || rec.Step != "" && s.step == "" {
		return nil, ErrInvalid
	}
	rec.Task, rec.Step = s.task, s.step
	switch in := input.(type) {
	case ChatInput:
		if rec.API != "chat.completions" || (s.task == "") != (s.step == "") || in.Model == "" || !utf8.ValidString(in.Model) ||
			len(in.Messages) == 0 || in.MaxCompletionTokens < 1 {
			return nil, ErrInvalid
		}
		size := len(in.Model)
		for _, m := range in.Messages {
			size += len(m.Content) + 24
			if size > maxInput || m.Content == "" || !utf8.ValidString(m.Content) ||
				(m.Role != "assistant" && m.Role != "user" && m.Role != "system") {
				return nil, ErrInvalid
			}
		}
		s.path, s.stream = chatPath, in.Stream
	case TaskInput:
		if rec.API != "tasks.create" || s.task != "" || s.step != "" || in.BudgetNanos < 1 || in.MaxAttempts < 1 ||
			in.MaxSteps < 1 || in.MaxParallel < 1 || in.DeadlineAt.IsZero() {
			return nil, ErrInvalid
		}
		s.path = tasksPath
	case nil:
		if rec.API != "tasks.cancel" || s.task == "" || s.step != "" {
			return nil, ErrInvalid
		}
		s.path = tasksPath + "/" + s.task + "/cancel"
	default:
		return nil, ErrInvalid
	}
	var err error
	if input != nil {
		s.body, err = json.Marshal(input)
		if err != nil || len(s.body) > maxInput {
			return nil, ErrInvalid
		}
	}
	if rec.ID == "" {
		rec.ID, err = NewID()
		if err != nil {
			return nil, err
		}
	}
	s.key = hex.EncodeToString(c.mac("sdk/key/v1", rec.ID))
	rec.Binding = c.mac("sdk/checkpoint/v1", rec.ID, rec.API, s.path, s.task, s.step, string(s.body))
	return &Operation{client: c, submission: s, record: rec, state: new(atomic.Int32)}, nil
}

// Checkpoint returns identity and an authenticated binding, without text,
// bearer or raw key. Persist before Do alongside the application plan.
// The application must persist final/abandoned decisions separately.
func (o *Operation) Checkpoint() []byte {
	b, _ := json.Marshal(o.record)
	return b
}

// Restore requires the same origin, credential and original input (ChatInput,
// TaskInput including the original deadline, or nil for cancel). Only restore
// unresolved operations. The returned handle permits Recover, never Do.
func (c *Client) Restore(data []byte, input any) (*Operation, error) {
	var rec checkpoint
	if len(data) > 1024 || json.Unmarshal(data, &rec) != nil || identity.UUID(rec.ID) == "" {
		return nil, ErrInvalid
	}
	op, err := c.prepare(rec, input)
	if err != nil {
		return nil, err
	}
	if !hmac.Equal(rec.Binding, op.record.Binding) {
		return nil, ErrInvalid
	}
	op.state.Store(unresolved)
	return op, nil
}

const (
	fresh int32 = iota
	sending
	unresolved
	terminal
)

func (o *Operation) Do(ctx context.Context) (Result, error) { return o.run(ctx, fresh, nil) }

// Recover is an explicit decision to allow execution if the first POST never
// arrived. Call only while the intent is live and deduplication is guaranteed.
// An inconclusive recovery preserves ErrUnknownID alongside the failure.
// With a known ID use GetRequest or GetTask. Otherwise abandon or reconcile.
func (o *Operation) Recover(ctx context.Context) (Result, error) { return o.run(ctx, unresolved, nil) }

func (o *Operation) Abandon() error {
	if !o.state.CompareAndSwap(unresolved, terminal) {
		return ErrOperationState
	}
	return nil
}

// DoStream delivers only non-empty text on the calling goroutine. The
// observer must return promptly on cancellation and must not call Client.Close.
// Deltas are provisional until the final Result has been checked.
func (o *Operation) DoStream(ctx context.Context, observe func(context.Context, string)) (Result, error) {
	if !o.stream || observe == nil {
		return Result{}, ErrInvalid
	}
	return o.run(ctx, fresh, observe)
}

func (o *Operation) run(ctx context.Context, from int32, observe func(context.Context, string)) (Result, error) {
	if !o.state.CompareAndSwap(from, sending) {
		return Result{}, ErrOperationState
	}
	res := Result{Audit: Audit{OperationID: o.ID(), Operation: o.record.API, TaskID: o.task, StepID: o.step, Recovery: from == unresolved}}
	s := o.submission
	s.observe = observe
	err := o.client.execute(ctx, s, &res)
	next := terminal
	if errors.Is(err, ErrUnknownID) {
		next = unresolved
	} else if from == unresolved && err != nil && res.recoveryInconclusive(err) {
		// Only a new explicit Recover or Abandon may act on the original POST.
		err = errors.Join(err, ErrUnknownID)
		next = unresolved
	} else if errors.Is(err, ErrParallel) {
		// Rejected locally before either transport was called.
		next = from
	}
	res.ErrorCode = errorCode(err)
	o.state.Store(next)
	return res, err
}
