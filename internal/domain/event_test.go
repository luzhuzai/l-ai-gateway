package domain

import (
	"errors"
	"testing"
)

func TestEventSequence(t *testing.T) {
	for _, tc := range []struct {
		name    string
		events  []Event
		wantErr error
	}{
		{"empty completion", []Event{{Kind: Finish, FinishReason: Stop}, {Kind: End}}, nil},
		{"text", []Event{{Kind: Start}, {Kind: TextDelta, Text: "x"}, {Kind: Finish, FinishReason: Length}, {Kind: UsageEvent, Usage: Usage{TotalTokens: 1, CompletionTokens: 1}}, {Kind: End}}, nil},
		{"bare end", []Event{{Kind: End}}, UpstreamInterrupted},
		{"bad reason", []Event{{Kind: Finish, FinishReason: "other"}}, UpstreamInterrupted},
		{"after finish", []Event{{Kind: Finish, FinishReason: Stop}, {Kind: TextDelta, Text: "x"}}, UpstreamInterrupted},
		{"duplicate end", []Event{{Kind: Finish, FinishReason: Stop}, {Kind: End}, {Kind: End}}, UpstreamInterrupted},
		{"after fault", []Event{{Kind: Fault}, {Kind: End}}, UpstreamInterrupted},
		{"tool unsupported", []Event{{Kind: ToolDelta}}, UnsupportedCapability},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var seq Sequence
			var err error
			for _, e := range tc.events {
				if err = seq.Accept(e); err != nil {
					break
				}
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("got %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestBrokenSequenceStaysBroken(t *testing.T) {
	var seq Sequence
	if err := seq.Accept(Event{Kind: Finish, FinishReason: Stop}); err != nil {
		t.Fatal(err)
	}
	if err := seq.Accept(Event{Kind: TextDelta, Text: "x"}); err == nil {
		t.Fatal("late text")
	}
	if err := seq.Accept(Event{Kind: End}); err == nil {
		t.Fatal("success after invalid frame")
	}
}

func TestSequenceRejectsModelSwitch(t *testing.T) {
	var seq Sequence
	if err := seq.Accept(Event{Kind: TextDelta, Model: "m1", Text: "a"}); err != nil {
		t.Fatal(err)
	}
	if err := seq.Accept(Event{Kind: TextDelta, Model: "m2", Text: "b"}); !errors.Is(err, UpstreamInterrupted) {
		t.Fatal("another model wrote into the same stream")
	}
}
