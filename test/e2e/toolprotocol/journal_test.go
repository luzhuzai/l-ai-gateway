package toolprotocol_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	demo "github.com/luzhuzai/l-ai-gateway/examples/tools/runtime"
	tp "github.com/luzhuzai/l-ai-gateway/internal/toolprotocol"
)

func TestV54SameRound(t *testing.T) {
	f := setup(t)
	events := two(f)
	events[0], events[1] = events[1], events[0]
	step, err := f.app.Run(t.Context(), f.plan, slices.Values(events))
	if err != nil || len(step.Pairs) != 2 || f.sends.Load() != 1 {
		t.Fatal("same round", err, f.sends.Load())
	}
	for i, p := range step.Pairs {
		if p.Role != "tool" || p.ToolCallID != events[1-i].CallID || p.ToolCallID != p.Call.ID ||
			p.Receipt != receipt || p.Reused != (i == 1) {
			t.Fatal("unpaired or unordered", i)
		}
	}
	replay, err := f.app.Run(t.Context(), f.plan, slices.Values(events))
	if err != nil || len(replay.Pairs) != 2 || !replay.Pairs[0].Reused || !replay.Pairs[1].Reused ||
		replay.RequestKey() != step.RequestKey() || replay.Ref != step.Ref || f.sends.Load() != 1 {
		t.Fatal("unstable result step", err, f.sends.Load())
	}
}

func TestV54Concurrent(t *testing.T) {
	f := setup(t)
	started := make(chan struct{})
	release := make(chan struct{})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	f.app.Simulate = func(ctx context.Context, op demo.Operation) (string, error) {
		if f.sends.Add(1) != 1 {
			return "", errors.New("duplicate write")
		}
		close(started)
		select {
		case <-release:
			return receipt, nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	result := make(chan error, 1)
	go func() {
		_, err := f.app.Run(ctx, f.plan, slices.Values(proposals(request)))
		result <- err
	}()
	select {
	case <-started:
	case err := <-result:
		t.Fatal("no owner", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	other := proposals(request)
	other[0].CallID = "call_other"
	contender := demo.Runtime{Dir: f.app.Dir, Key: f.app.Key, Current: f.app.Current, Simulate: f.app.Simulate}
	wait, err := contender.Run(ctx, f.plan, slices.Values(other))
	close(release)
	ownerErr := <-result
	if ownerErr != nil || err != demo.ErrUnknown || len(wait.Pairs) != 0 {
		t.Fatal("in-flight operation", ownerErr, err)
	}
	step, err := contender.Run(ctx, f.plan, slices.Values(other))
	if err != nil || len(step.Pairs) != 1 || !step.Pairs[0].Reused || step.Pairs[0].Receipt != receipt || f.sends.Load() != 1 {
		t.Fatal("completed operation", err, f.sends.Load())
	}
}

func TestUnknownNeverResent(t *testing.T) {
	for _, failure := range []string{"lost reply", "untrusted result", "canceled in flight"} {
		t.Run(failure, func(t *testing.T) {
			f := setup(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			original := f.app.Simulate
			f.app.Simulate = func(ctx context.Context, op demo.Operation) (string, error) {
				f.sends.Add(1)
				switch failure {
				case "lost reply":
					return "", errors.New("private upstream detail")
				case "untrusted result":
					return "untrusted result", nil
				default:
					cancel()
					<-ctx.Done()
					return "", ctx.Err()
				}
			}
			first, err := f.app.Run(ctx, f.plan, slices.Values(proposals(request)))
			if err != demo.ErrUnknown || len(first.Pairs) != 0 || f.sends.Load() != 1 {
				t.Fatal("first send", err, f.sends.Load())
			}
			next := proposals(request)
			next[0].CallID = "call_other"
			reopened := demo.Runtime{Dir: f.app.Dir, Key: f.app.Key, Current: f.app.Current, Simulate: original}
			second, err := reopened.Run(t.Context(), f.plan, slices.Values(next))
			if err != demo.ErrUnknown || len(second.Pairs) != 0 || f.sends.Load() != 1 {
				t.Fatal("ambiguous replay", err, f.sends.Load())
			}
		})
	}
}

func TestOperationBinding(t *testing.T) {
	for _, change := range []string{"priority", "principal", "task", "rotated key", "corrupt receipt", "truncated record"} {
		t.Run(change, func(t *testing.T) {
			f := setup(t)
			events := proposals(request)
			step, err := f.app.Run(t.Context(), f.plan, slices.Values(events))
			if err != nil {
				t.Fatal(err)
			}
			files, err := os.ReadDir(f.app.Dir)
			if err != nil || len(files) != 1 {
				t.Fatal("expected one claim")
			}
			path := filepath.Join(f.app.Dir, files[0].Name())
			b, err := os.ReadFile(path)
			if err != nil || len(b) == 0 {
				t.Fatal("missing receipt")
			}
			for _, marker := range []string{"T-123", events[0].Arguments, events[0].CallID, step.RequestKey(), string(f.app.Key[:])} {
				if bytes.Contains(b, []byte(marker)) {
					t.Fatal("raw input stored")
				}
			}
			want := demo.ErrConflict
			switch change {
			case "priority":
				f.plan.Operations[0].Args.Priority = "normal"
				events[0].Arguments = `{"ticket":"T-123","priority":"normal"}`
			case "principal":
				f.plan.Request.Principal.ID = receipt
				f.grant.Principal = f.plan.Request.Principal
			case "task":
				f.plan.Request.Ref.Task = receipt
				f.grant.Task = receipt
			case "rotated key":
				f.app.Key[0] ^= 1
			default:
				want = demo.ErrUnknown
				if change == "corrupt receipt" {
					b[len(b)-1] ^= 1
				} else {
					b = b[:1]
				}
				if os.WriteFile(path, b, 0600) != nil {
					t.Fatal("corruption setup failed")
				}
			}
			result, err := f.app.Run(t.Context(), f.plan, slices.Values(events))
			if err != want || len(result.Pairs) != 0 || f.sends.Load() != 1 {
				t.Fatal("unsafe replay", err, f.sends.Load())
			}
		})
	}
}

func TestIsolation(t *testing.T) {
	f := setup(t)
	for i := range 3 {
		if i == 1 {
			f.plan.Request.Principal.Project = receipt
		}
		if i == 2 {
			f.plan.Request.Principal.Tenant = operation
		}
		f.grant.Principal = f.plan.Request.Principal
		step, err := f.app.Run(t.Context(), f.plan, slices.Values(proposals(request)))
		if err != nil || len(step.Pairs) != 1 || step.Pairs[0].Reused || int(f.sends.Load()) != i+1 {
			t.Fatal("shared operation across scopes", err, f.sends.Load())
		}
	}
}

func TestCanceledBeforeClaim(t *testing.T) {
	f := setup(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stream := func(yield func(tp.Event) bool) {
		for _, e := range proposals(request) {
			if !yield(e) {
				return
			}
		}
		cancel()
	}
	if _, err := f.app.Run(ctx, f.plan, stream); !errors.Is(err, context.Canceled) || f.sends.Load() != 0 {
		t.Fatal("canceled response", err, f.sends.Load())
	}
}

func TestKnownUnknownBlocksEntireRound(t *testing.T) {
	f := setup(t)
	f.app.Simulate = func(context.Context, demo.Operation) (string, error) {
		f.sends.Add(1)
		return "", context.DeadlineExceeded
	}
	if _, err := f.app.Run(t.Context(), f.plan, slices.Values(proposals(request))); err != demo.ErrUnknown {
		t.Fatal("missing uncertain outcome", err)
	}
	events := two(f)
	f.plan.Operations[0].ID = receipt // fresh first operation, uncertain second
	if _, err := f.app.Run(t.Context(), f.plan, slices.Values(events)); err != demo.ErrUnknown || f.sends.Load() != 1 {
		t.Fatal("unresolved later operation allowed new writes", err, f.sends.Load())
	}
}

func TestRevokedDuringRound(t *testing.T) {
	f := setup(t)
	events := two(f)
	f.plan.Operations[1].ID = receipt
	f.app.Simulate = func(context.Context, demo.Operation) (string, error) {
		f.sends.Add(1)
		f.grant.Tickets = nil
		return receipt, nil
	}
	step, err := f.app.Run(t.Context(), f.plan, slices.Values(events))
	if err != demo.ErrDenied || len(step.Pairs) != 0 || f.sends.Load() != 1 {
		t.Fatal("authorization changed during batch", err, f.sends.Load())
	}
}

func TestV54ClaimRace(t *testing.T) {
	f := setup(t)
	const clients = 8
	start := make(chan struct{})
	outcomes := make(chan error, clients)
	for range clients {
		go func(app demo.Runtime) {
			<-start
			step, err := app.Run(t.Context(), f.plan, slices.Values(proposals(request)))
			if err == nil && (len(step.Pairs) != 1 || step.Pairs[0].Receipt != receipt) {
				t.Error("successful contender missing receipt")
			}
			outcomes <- err
		}(f.app)
	}
	close(start)
	var completed int
	for range clients {
		switch err := <-outcomes; err {
		case nil:
			completed++
		case demo.ErrUnknown: // still in flight
		default:
			t.Error("unexpected claim failure", err)
		}
	}
	if completed == 0 || f.sends.Load() != 1 {
		t.Fatal("claim owners", f.sends.Load(), "completed", completed)
	}
}
