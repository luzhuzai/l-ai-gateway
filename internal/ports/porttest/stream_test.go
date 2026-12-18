package porttest

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
)

func TestStreamAndSink(t *testing.T) {
	ctx := t.Context()
	candidates, err := (Router{}).Plan(ctx, domain.Intent{}, domain.NewSnapshot(domain.Policy{}, []domain.Candidate{{Model: "test"}}))
	if err != nil || len(candidates) != 1 {
		t.Fatal("no candidate")
	}
	adapter := Adapter{Events: []domain.Event{{Kind: domain.Start}, {Kind: domain.UsageEvent}, {Kind: domain.TextDelta},
		{Kind: domain.Finish, FinishReason: domain.Stop}, {Kind: domain.End}}}
	stream, err := adapter.Open(ctx, domain.Attempt{Candidate: candidates[0]}, domain.Intent{})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	s := &Sink{}
	for i := range adapter.Events {
		e, err := stream.Next(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Emit(e); err != nil {
			t.Fatal(err)
		}
		if s.Committed() != (i >= 3) {
			t.Fatalf("wrong commit boundary at %d", i)
		}
	}
	if s.Emit(domain.Event{Kind: domain.End}) == nil {
		t.Fatal("second end")
	}
	if _, err := stream.Next(ctx); !errors.Is(err, io.EOF) {
		t.Fatal("missing EOF")
	}
}

func TestWriteFailure(t *testing.T) {
	s := &Sink{}
	s.Write = func(domain.Event) error {
		if !s.Committed() {
			t.Fatal("not committed before first write")
		}
		return io.ErrShortWrite
	}
	if !errors.Is(s.Emit(domain.Event{Kind: domain.TextDelta, Text: "x"}), io.ErrShortWrite) || !s.Committed() {
		t.Fatal("failed write must keep committed flag")
	}
	if s.Emit(domain.Event{Kind: domain.Finish, FinishReason: domain.Stop}) == nil {
		t.Fatal("continued after error")
	}
}

func TestStreamCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	stream, err := (Adapter{}).Open(ctx, domain.Attempt{}, domain.Intent{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Next(ctx); !errors.Is(err, io.EOF) {
		t.Fatal("empty stream fabricated End")
	}
	cancel()
	if _, err := stream.Next(t.Context()); !errors.Is(err, context.Canceled) {
		t.Fatal("lost attempt cancellation")
	}
	for range 2 {
		if err := stream.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

var (
	_ ports.Ledger  = (*Ledger)(nil)
	_ ports.Adapter = Adapter{}
	_ ports.Router  = Router{}
	_ ports.Sink    = (*Sink)(nil)
)

func TestStreamFault(t *testing.T) {
	fault := domain.Event{Kind: domain.Fault, Reason: domain.UpstreamInterrupted}
	s := &Sink{}
	if err := s.Emit(domain.Event{Kind: domain.Start}); err != nil {
		t.Fatal(err)
	}
	if err := s.Emit(fault); !errors.Is(err, domain.UpstreamInterrupted) || s.Committed() {
		t.Fatal("fault before content must preserve HTTP error mapping")
	}
	var writes []domain.EventKind
	s = &Sink{Write: func(e domain.Event) error { writes = append(writes, e.Kind); return nil }}
	for _, e := range []domain.Event{{Kind: domain.TextDelta, Text: "x"}, fault} {
		if err := s.Emit(e); err != nil {
			t.Fatal(err)
		}
	}
	if s.Emit(domain.Event{Kind: domain.End}) == nil || len(writes) != 2 || writes[1] != domain.Fault {
		t.Fatal("fault must close the stream without a success marker")
	}
}

func TestAdapterFailure(t *testing.T) {
	a := Adapter{OpenErr: &domain.Failure{Reason: domain.UpstreamFailure,
		Evidence: domain.Evidence{Execution: domain.PossiblySent}}}
	s, err := a.Open(t.Context(), domain.Attempt{}, domain.Intent{})
	var failure *domain.Failure
	if s != nil || !errors.Is(err, domain.UpstreamFailure) || !errors.As(err, &failure) ||
		failure.Evidence.Execution != domain.PossiblySent || failure.Evidence.Cost != domain.CostUnknown {
		t.Fatal("lost failure evidence")
	}
}
