package stream_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/stream"
)

// Include encoding, byte accounting and the Sink's deadline checks. Exclude
// networking, protocol buffers, request setup and the first response headers.
type discardWriter struct{ h http.Header }

func (w discardWriter) Header() http.Header            { return w.h }
func (discardWriter) WriteHeader(int)                  {}
func (discardWriter) Write(p []byte) (int, error)      { return len(p), nil }
func (discardWriter) SetWriteDeadline(time.Time) error { return nil }
func (discardWriter) FlushError() error                { return nil }

func BenchmarkSSE(b *testing.B) {
	for _, tc := range []struct{ name, value string }{
		{"16B", strings.Repeat("x", 16)},
		{"256B", strings.Repeat("x", 256)},
		{"4KiB", strings.Repeat("x", 4096)},
		{"64KiB", strings.Repeat("x", 64<<10)},
		{"escaped", strings.Repeat("\x00\n\t\"", 64)},
	} {
		b.Run(tc.name, func(b *testing.B) {
			s, err := stream.New(b.Context(), discardWriter{make(http.Header)}, config(func() {}))
			if err != nil {
				b.Fatal(err)
			}
			defer s.Close()
			if err := s.Emit(text); err != nil {
				b.Fatal(err)
			}
			e := domain.Event{Kind: domain.TextDelta, Text: tc.value}
			b.ReportAllocs()
			b.SetBytes(int64(len(tc.value)))
			for b.Loop() {
				if err := s.Emit(e); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
