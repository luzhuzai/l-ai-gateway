package sseparse

import (
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

func TestBOMBoundaries(t *testing.T) {
	for _, prefix := range []string{"\ufeff", ""} {
		wire := prefix + "data: 界\ufeff\r\n\r\ndata: \ufeff\n\n"
		r := New(iotest.OneByteReader(strings.NewReader(wire)))
		for _, want := range []string{"界\ufeff", "\ufeff"} {
			e, err := r.Next()
			if err != nil || string(e.Data) != want {
				t.Fatal("split BOM or embedded character lost")
			}
		}
	}
	for _, prefix := range []string{"\n", "\ufeff", ": ping\n\n"} {
		r := New(strings.NewReader(prefix + "\ufeffdata: ignored\n\n"))
		if _, err := r.Next(); !errors.Is(err, io.EOF) {
			t.Fatal("stripped more than one initial BOM")
		}
	}
}

func TestExpansionLifetime(t *testing.T) {
	// Occupy all but one slot without allocating 64 MiB of synthetic data.
	if len(expansions) != 0 {
		t.Fatal("previous reader leaked quota")
	}
	for i := 0; i < cap(expansions)-1; i++ {
		expansions <- struct{}{}
	}
	defer func() {
		for i := 0; i < cap(expansions)-1; i++ {
			<-expansions
		}
	}()
	large := "data: " + strings.Repeat("x", workingBytes) + "\n\n"
	e, err := New(strings.NewReader(large)).Next()
	if err != nil || len(e.Data) != workingBytes {
		t.Fatalf("first event: %v", err)
	}
	defer e.Release()
	if _, err := New(strings.NewReader(large)).Next(); !errors.Is(err, ErrCapacity) {
		t.Fatalf("outstanding frame escaped quota: %v", err)
	}
	copyOfEvent := e
	e.Release()
	copyOfEvent.Release()
	if len(expansions) != cap(expansions)-1 {
		t.Fatal("release did not return exactly one slot")
	}
	for _, wire := range []string{large[:len(large)-2], strings.Repeat("x", MaxEventBytes+1), ": " + large, "data: " + string([]byte{0xff}) + large, large} {
		event, err := New(strings.NewReader(wire)).Next()
		if wire == large && err != nil {
			t.Fatal(err)
		}
		event.Release()
		if len(expansions) != cap(expansions)-1 {
			t.Fatal("leaked slot after decoding or skipping frame")
		}
	}
}

func BenchmarkFrame(b *testing.B) {
	for _, size := range []int{70, 65536} {
		name := "small"
		if size > 100 {
			name = "expanded"
		}
		b.Run(name, func(b *testing.B) {
			frame := "data: " + strings.Repeat("x", size) + "\n\n"
			src := strings.NewReader(frame)
			r := New(src)
			b.ReportAllocs()
			b.SetBytes(int64(len(frame)))
			for b.Loop() {
				src.Reset(frame)
				e, err := r.Next()
				ok := len(e.Data) == size
				e.Release()
				if err != nil || !ok {
					b.Fatal(err)
				}
			}
		})
	}
}
