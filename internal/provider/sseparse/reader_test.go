package sseparse

import (
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

func TestFraming(t *testing.T) {
	wire := ": ping\r\n\r\nid: 8\r\nevent: message\r\ndata: 世\r\ndata:  界\r\n\r\ndata:next\n\ndata:\n\n"
	for _, in := range []io.Reader{strings.NewReader(wire), iotest.OneByteReader(strings.NewReader(wire))} {
		r := New(in)
		for i, want := range []string{"世\n 界", "next", ""} {
			e, err := r.Next()
			if err != nil || string(e.Data) != want || (i == 0) != (e.Name == "message") {
				t.Fatalf("bad frame %d: %v", i, err)
			}
		}
		if _, err := r.Next(); err != io.EOF {
			t.Fatal("expected clean EOF")
		}
	}
}

func TestBounds(t *testing.T) {
	for _, tc := range []struct {
		data string
		want error
	}{
		{"data: partial", io.ErrUnexpectedEOF},
		{"data: [DONE]\n", io.ErrUnexpectedEOF},
		{"data: \xff\n\n", ErrInvalid},
		{strings.Repeat(":", MaxEventBytes+1), ErrTooLarge},
		{strings.Repeat(": x\n", MaxEventBytes/4) + "\n", ErrTooLarge},
		{"data: " + strings.Repeat("x", MaxEventBytes-8) + "\n\n", nil},
		{"data: " + strings.Repeat("x", MaxEventBytes-7) + "\n\n", ErrTooLarge},
	} {
		event, err := New(strings.NewReader(tc.data)).Next()
		event.Release()
		if !errors.Is(err, tc.want) {
			t.Fatalf("size %d got %v, want %v", len(tc.data), err, tc.want)
		}
	}
}
