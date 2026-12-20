package openai

import (
	"context"
	"errors"
	"io"
	"testing"
	"testing/synctest"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/sseparse"
)

// An in-memory pipe gives synctest a durable blocking point in Next. Real
// connections and their physical counts are exercised in the HTTP tests.
func TestV16BlockedReader(t *testing.T) {
	for _, mode := range []string{"done", "cancel", "close", "deadline"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				pr, pw := io.Pipe()
				defer pw.Close()
				ctx, cancel := context.WithCancel(t.Context())
				s := &stream{ctx: ctx, cancel: cancel, body: pr, reader: sseparse.New(pr), progressBy: time.Now().Add(25 * time.Second)}
				defer s.Close()
				get, stop := context.WithCancel(t.Context())
				defer stop()
				type result struct {
					e   domain.Event
					err error
				}
				got := make(chan result, 1)
				go func() {
					for {
						e, err := s.Next(get)
						got <- result{e, err}
						if err != nil || e.Kind == domain.End {
							return
						}
					}
				}()
				const finish = `data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}` + "\n\n"
				if _, err := io.WriteString(pw, finish); err != nil {
					t.Fatal(err)
				}
				if res := <-got; res.err != nil || res.e.Kind != domain.Finish {
					t.Fatal("no finish")
				}
				synctest.Wait()
				if len(got) != 0 {
					t.Fatal("ended before sentinel")
				}
				switch mode {
				case "done":
					io.WriteString(pw, "data: [DONE]\n\n")
				case "cancel":
					stop()
				case "close":
					s.Close()
					s.Close()
				case "deadline": // Waiting on got advances virtual time.
				}
				res := <-got
				if mode == "done" {
					if res.err != nil || res.e.Kind != domain.End {
						t.Fatal("no end")
					}
				} else if mode == "deadline" {
					if !errors.Is(res.err, context.DeadlineExceeded) || !errors.Is(res.err, domain.DeadlineExceeded) {
						t.Fatalf("deadline: %v", res.err)
					}
				} else if !errors.Is(res.err, context.Canceled) {
					t.Fatalf("cancel: %v", res.err)
				}
				synctest.Wait()
			})
		})
	}
}
