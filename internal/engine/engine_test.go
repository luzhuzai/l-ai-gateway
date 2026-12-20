package engine

import (
	"context"
	"errors"
	"io"
	"testing"
	"testing/synctest"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/ports/porttest"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/openai"
)

type testLedger struct {
	*porttest.Ledger
	finishErr error
	outcomes  []domain.Outcome
	delivery  []domain.Outcome
}

func (l *testLedger) LookupRequest(context.Context, domain.Request) (domain.RequestID, error) {
	return "", domain.NotFound
}

func (l *testLedger) Claim(ctx context.Context, k domain.Lease) (FinishFunc, error) {
	return l.Finish, l.BeginSend(ctx, k)
}

func (l *testLedger) BindProviderRequest(context.Context, domain.Lease, string) error { return nil }

func (l *testLedger) Finish(ctx context.Context, o domain.Outcome) error {
	l.outcomes = append(l.outcomes, o)
	if d, ok := ctx.Deadline(); !ok || time.Until(d) > 3*time.Second || ctx.Err() != nil {
		return errors.New("invalid cleanup context")
	}
	if l.finishErr != nil {
		return l.finishErr
	}
	return l.Ledger.Finish(ctx, o)
}

func (l *testLedger) Delivery(ctx context.Context, o domain.Outcome) error {
	l.delivery = append(l.delivery, o)
	return ctx.Err()
}

func fixture() (Engine, domain.Intent, *testLedger) {
	clock := ports.WallClock{}
	l := &testLedger{Ledger: porttest.NewLedger(clock)}
	in := domain.Intent{Request: domain.Request{ID: "request", Operation: domain.ChatCompletions,
		Principal: domain.Principal{Tenant: "tenant", Project: "project", ID: "subject"}, Deadline: time.Now().Add(time.Minute)},
		Model: "chat", Required: domain.Capabilities{Text: true, Stream: true}, MaxCompletionTokens: 8}
	e := Engine{Ledger: l, Clock: clock, NewID: porttest.IDs("attempt"), Authorized: func(context.Context) bool { return true },
		Router: porttest.Router{}, InputMax: 1, Snapshot: domain.NewSnapshot(domain.Policy{Version: "v1"}, []domain.Candidate{{Provider: "lab", Model: "fake", ContextTokens: 8192, MaxOutputTokens: 1024,
			Price: domain.PriceBook{Version: "lab-1", ValidUntil: in.Request.Deadline, InputPerMillion: 2_000_000_000, OutputPerMillion: 8_000_000_000}}}),
		Adapter: porttest.Adapter{Events: []domain.Event{
			{Kind: domain.TextDelta, Text: "x"}, {Kind: domain.Finish, FinishReason: domain.Stop}, {Kind: domain.End},
		}}}
	return e, in, l
}

func use(s ports.Sink) OpenSink {
	return func(context.Context, context.CancelFunc) (ports.Sink, error) { return s, nil }
}

func TestFinishBarrier(t *testing.T) {
	e, in, l := fixture()
	l.finishErr = errors.New("commit not confirmed")
	ends, faults := 0, 0
	sink := &porttest.Sink{Write: func(v domain.Event) error {
		switch v.Kind {
		case domain.End:
			ends++
		case domain.Fault:
			faults++
		}
		return nil
	}}
	err := e.Run(t.Context(), in, use(sink))
	if !errors.Is(err, domain.Unavailable) || len(l.outcomes) != 1 || !sink.Committed() || ends != 0 || faults != 1 {
		t.Fatalf("err=%v finish=%d end=%d fault=%d", err, len(l.outcomes), ends, faults)
	}
}

type openFunc func(context.Context, domain.Attempt, domain.Intent) (ports.Stream, error)

func (openFunc) Validate(domain.Intent, domain.Candidate) error { return nil }

func (fn openFunc) Open(ctx context.Context, a domain.Attempt, i domain.Intent) (ports.Stream, error) {
	return fn(ctx, a, i)
}

// Only Close wakes Next, which makes a missing cancellation callback observable.
type blocked struct{ closed chan struct{} }

func (b blocked) Next(context.Context) (domain.Event, error) {
	<-b.closed
	return domain.Event{}, io.EOF
}
func (b blocked) Close() error { close(b.closed); return nil }

func TestDeadlineClosesReadAndRetainsHold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e, in, l := fixture()
		b := blocked{make(chan struct{})}
		e.Adapter = openFunc(func(ctx context.Context, a domain.Attempt, i domain.Intent) (ports.Stream, error) {
			deadline, ok := ctx.Deadline()
			if !ok || !deadline.Equal(a.Lease.Deadline) || !deadline.Equal(i.Request.Deadline) {
				t.Error("attempt deadline missing")
			}
			return b, nil
		})
		sink := new(porttest.Sink)
		err := e.Run(t.Context(), in, use(sink))
		if !errors.Is(err, domain.DeadlineExceeded) || sink.Committed() || len(l.outcomes) != 1 || !l.outcomes[0].CancelRequested {
			t.Fatal("deadline did not terminate exactly once")
		}
		state, err := l.GetRequest(t.Context(), in.Request.Principal, in.Request.ID)
		if err != nil || state.Status != domain.RequestCancelled || state.Attempts[0].Billing.Status != domain.Pending {
			t.Fatal("cleanup cancelled with request or released unknown cost")
		}
	})
}

func TestRevokedBeforeOpen(t *testing.T) {
	e, in, l := fixture()
	checks := 0
	e.Authorized = func(context.Context) bool { checks++; return checks == 1 }
	e.Adapter = openFunc(func(context.Context, domain.Attempt, domain.Intent) (ports.Stream, error) {
		t.Fatal("opened after revocation")
		return nil, nil
	})
	err := e.Run(t.Context(), in, use(new(porttest.Sink)))
	if !errors.Is(err, domain.Unauthorized) || checks != 2 || len(l.outcomes) != 1 {
		t.Fatal("missing post-claim authorization check")
	}
	state, err := l.GetRequest(t.Context(), in.Request.Principal, in.Request.ID)
	if err != nil || state.Attempts[0].Billing.Status != domain.Released {
		t.Fatal("no-send reservation not released")
	}
}

type completeStream struct{ ports.Stream }

func (completeStream) Receipt() openai.Receipt {
	return openai.Receipt{Complete: true, UsageFinal: true, ProviderRequestID: "receipt",
		Evidence: domain.Evidence{Execution: domain.Executed, Usage: &domain.Usage{PromptTokens: 1, CompletionTokens: 3, TotalTokens: 4}}}
}

func TestLateWriteFailure(t *testing.T) {
	e, in, l := fixture()
	script := e.Adapter
	e.Adapter = openFunc(func(ctx context.Context, a domain.Attempt, i domain.Intent) (ports.Stream, error) {
		s, err := script.Open(ctx, a, i)
		return completeStream{s}, err
	})
	calls := 0
	sink := &porttest.Sink{Write: func(v domain.Event) error {
		if v.Kind == domain.End {
			calls++
			if len(l.outcomes) != 1 {
				t.Fatal("End before Finish")
			}
			return io.ErrClosedPipe
		}
		return nil
	}}
	err := e.Run(t.Context(), in, use(sink))
	if !errors.Is(err, io.ErrClosedPipe) || calls != 1 || len(l.outcomes) != 1 || len(l.delivery) != 1 || !l.delivery[0].DeliveryFailed {
		t.Fatal("missing delivery supplement or repeated finish")
	}
	state, err := l.GetRequest(t.Context(), in.Request.Principal, in.Request.ID)
	if err != nil || state.Status != domain.RequestSucceeded || state.Attempts[0].Billing.Status != domain.Settled ||
		*state.Attempts[0].Billing.ChargedNanos != 26_000 {
		t.Fatal("lost verified cost")
	}
}
