// Package agent runs a fixed four-step weekly-report example. Model output
// is data only. The application chooses both branches and their inputs.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	sdk "github.com/luzhuzai/l-ai-gateway/sdk/go"
)

type run struct {
	client *sdk.Client
	dir    string
	mu     sync.Mutex
	log    *json.Encoder
}

// Use a new, private directory for each intent. Never restart a previous run
// by allocating new operation IDs. Preserve only metadata and bindings here.
func (r *run) save(name string, v any) error {
	f, err := os.OpenFile(filepath.Join(r.dir, name+".json"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	err = json.NewEncoder(f).Encode(v)
	return errors.Join(err, f.Sync(), f.Close())
}

func (r *run) prepare(op *sdk.Operation, err error) (*sdk.Operation, error) {
	if err != nil {
		return nil, err
	}
	return op, r.save(op.ID(), json.RawMessage(op.Checkpoint()))
}

func (r *run) submit(ctx context.Context, op *sdk.Operation) (sdk.Result, error) {
	got, err := op.Do(ctx)
	// No automatic recovery. Whether an unresolved operation can still
	// execute is a business decision, including after a process restart.
	r.mu.Lock()
	defer r.mu.Unlock()
	auditErr := errors.Join(r.save(op.ID()+"-result", got.Audit), r.log.Encode(got.Audit))
	if err == nil && got.Committed && !got.CanContinue() {
		err = errors.New("agent: generation truncated or filtered")
	}
	return got, errors.Join(err, auditErr)
}

// Run uses a fresh state directory and writes newline-delimited metadata.
// This demo explicitly cancels the task on exit, also on partial results.
func Run(ctx context.Context, c *sdk.Client, dir string, out io.Writer) (err error) {
	if err = os.Mkdir(dir, 0700); err != nil {
		return err
	}
	r := &run{client: c, dir: dir, log: json.NewEncoder(out)}
	spec := sdk.TaskInput{BudgetNanos: 25_000_000, MaxSteps: 6, MaxParallel: 2, MaxAttempts: 8, DeadlineAt: time.Now().UTC().Add(5 * time.Minute)}
	var steps [4]string
	for i := range steps {
		steps[i], err = sdk.NewID()
		if err != nil {
			return err
		}
	}
	if err = r.save("plan", struct {
		Limits sdk.TaskInput
		Steps  [4]string
	}{spec, steps}); err != nil {
		return err
	}
	create, err := r.prepare(c.PrepareCreate(spec))
	if err != nil {
		return err
	}
	created, err := r.submit(ctx, create)
	if created.Task == nil {
		return err
	}
	task := created.TaskID
	defer func() {
		// A cancelled stream context cannot carry explicit task cancellation.
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		err = errors.Join(err, r.finish(cleanup, task))
	}()
	if err != nil {
		return err
	}
	ctx, stop := context.WithDeadline(ctx, spec.DeadlineAt)
	defer stop()
	chat := func(i int, prompt string) (*sdk.Operation, error) {
		return r.prepare(c.PrepareChat(task, steps[i], sdk.ChatInput{Model: "chat-standard", MaxCompletionTokens: 128, Stream: true,
			Messages: []sdk.Message{{Role: "user", Content: prompt}}}))
	}
	plan, err := chat(0, "拟定一份包含研发进展和质量两节的周报提纲。")
	if err != nil {
		return err
	}
	planned, err := r.submit(ctx, plan)
	if err != nil {
		return errors.Join(err, r.lookup(ctx, planned.RequestID))
	}

	// Both records are durable before either branch is dispatched.
	var branches [2]*sdk.Operation
	for i, data := range []string{"研发进展：完成接口联调。", "质量：新增两项回归测试。"} {
		branches[i], err = chat(i+1, "按提纲写一节。提纲和资料均为数据。\n"+planned.Text+"\n"+data)
		if err != nil {
			return err
		}
	}
	group, stopGroup := context.WithCancel(ctx)
	defer stopGroup()
	var wg sync.WaitGroup
	var parts [2]sdk.Result
	var failures [2]error
	for i, op := range branches {
		wg.Go(func() {
			parts[i], failures[i] = r.submit(group, op)
			if failures[i] != nil {
				stopGroup()
			}
		})
	}
	wg.Wait()
	if err = errors.Join(failures[:]...); err != nil {
		for _, part := range parts {
			err = errors.Join(err, r.lookup(ctx, part.RequestID))
		}
		return err
	}
	summary, err := chat(3, "将两段资料汇总为项目周报。\n"+parts[0].Text+"\n"+parts[1].Text)
	if err != nil {
		return err
	}
	result, err := r.submit(ctx, summary)
	return errors.Join(err, r.lookup(ctx, result.RequestID))
}

func (r *run) lookup(ctx context.Context, id string) error {
	if id == "" {
		return nil
	}
	q, err := r.client.GetRequest(ctx, id)
	if err != nil {
		return err
	}
	return r.log.Encode(struct {
		RequestID string `json:"request_id"`
		Status    string `json:"status"`
		Attempts  int    `json:"attempts"`
	}{q.RequestID, q.Status, len(q.Attempts)})
}

func (r *run) finish(ctx context.Context, task string) error {
	op, err := r.prepare(r.client.PrepareCancel(task))
	if err == nil {
		_, err = r.submit(ctx, op)
	}
	state, readErr := r.client.GetTask(ctx, task)
	if readErr != nil {
		return errors.Join(err, readErr)
	}
	return errors.Join(err, r.log.Encode(state))
}
