package sdk_test

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/luzhuzai/LQUIC/http3"
	"github.com/luzhuzai/l-ai-gateway/internal/access/h3"
	sdk "github.com/luzhuzai/l-ai-gateway/sdk/go"
)

// TCP port allocation does not reserve its UDP counterpart. Only retry
// fixture setup on EADDRINUSE, before constructing any SDK client.
func paired[T any](t *testing.T, handler http.Handler, bind func(*httptest.Server) (T, error)) (T, sdk.Config) {
	t.Helper()
	for i := 0; ; i++ {
		tcp, cfg := gateway(t, handler)
		udp, err := bind(tcp)
		if i < 7 && errors.Is(err, syscall.EADDRINUSE) {
			tcp.Close()
			continue
		}
		check(t, err)
		cfg.PreferH3 = true
		return udp, cfg
	}
}

func blackhole(t *testing.T, handler http.Handler) (net.PacketConn, sdk.Config) {
	t.Helper()
	udp, cfg := paired(t, handler, func(s *httptest.Server) (net.PacketConn, error) {
		return net.ListenPacket("udp", s.Listener.Addr().String())
	})
	t.Cleanup(func() { check(t, udp.Close()) })
	return udp, cfg
}

// Bind both protocols to one authority. Any unintended TCP replay of a
// failed HTTP/3 stream reaches this same counter.
func dual(t *testing.T, handler http.Handler) sdk.Config {
	t.Helper()
	s, cfg := paired(t, handler, func(tcp *httptest.Server) (*h3.Server, error) {
		return h3.New(tcp.Listener.Addr().String(), tcp.TLS, handler, 8)
	})
	done := make(chan error, 1)
	serveCtx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	go func() { done <- s.Serve(serveCtx) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		check(t, s.Shutdown(ctx))
		select {
		case err := <-done:
			check(t, err)
		case <-ctx.Done():
			t.Fatal("H3 still running")
		}
		udp, err := net.ListenPacket("udp", s.Addr().String())
		check(t, err)
		check(t, udp.Close())
	})
	return cfg
}

func TestH3AfterUploadNeverFallsBack(t *testing.T) {
	var udp, tcp atomic.Int32
	cfg := dual(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, err := io.Copy(io.Discard, r.Body)
		if err != nil || n == 0 {
			t.Error("upload was not read")
		}
		if r.ProtoMajor == 3 {
			udp.Add(1)
		} else {
			tcp.Add(1)
		}
		panic(http.ErrAbortHandler)
	}))
	op, err := client(t, cfg).PrepareChat(taskID, stepID, input())
	check(t, err)
	got, err := op.Do(t.Context())
	if !errors.Is(err, sdk.ErrUnknownID) || got.Protocol != "h3" || got.Fallback || udp.Load() != 1 || tcp.Load() != 0 {
		t.Fatalf("audit=%+v err=%v udp=%d tcp=%d", got.Audit, err, udp.Load(), tcp.Load())
	}
}

func wait[T any](t *testing.T, ctx context.Context, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-ctx.Done():
		t.Fatal("barrier timeout")
		var zero T
		return zero
	}
}

func TestMultiplexCancelAndClose(t *testing.T) {
	for _, proto := range []string{"h2", "h3"} {
		t.Run(proto, func(t *testing.T) {
			ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
			defer stop()
			var calls atomic.Int32
			remote := make(chan string, 4)
			aborted := make(chan struct{}, 4)
			release := make(chan struct{})
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.TLS == nil || r.TLS.Version != tls.VersionTLS13 || r.TLS.NegotiatedProtocol != proto || http3.RequestWasEarlyData(r) {
					t.Error("unexpected TLS/ALPN or early data")
				}
				_, _ = io.Copy(io.Discard, r.Body)
				calls.Add(1)
				remote <- r.RemoteAddr
				send(w, 200, textFrame)
				if err := http.NewResponseController(w).Flush(); err != nil {
					t.Error(err)
					return
				}
				select {
				case <-r.Context().Done():
					aborted <- struct{}{}
				case <-release:
					_, _ = io.WriteString(w, finishFrame+doneFrame)
				case <-ctx.Done():
				}
			})
			var cfg sdk.Config
			if proto == "h3" {
				cfg = dual(t, handler)
			} else {
				_, cfg = gateway(t, handler)
			}
			cfg.MaxParallelPerTask = 2
			c := client(t, cfg)
			type outcome struct {
				r   sdk.Result
				err error
			}
			start := func(parent context.Context) (*sdk.Operation, <-chan outcome) {
				step, err := sdk.NewID()
				check(t, err)
				op, err := c.PrepareChat(taskID, step, input())
				check(t, err)
				started := make(chan struct{}, 1)
				result := make(chan outcome, 1)
				go func() {
					got, err := op.DoStream(parent, func(context.Context, string) { started <- struct{}{} })
					result <- outcome{got, err}
				}()
				wait(t, ctx, started)
				return op, result
			}
			first, cancel := context.WithCancel(ctx)
			defer cancel()
			op, a := start(first)
			_, b := start(ctx)
			addr := wait(t, ctx, remote)
			if wait(t, ctx, remote) != addr {
				t.Fatal("parallel streams did not reuse connection")
			}
			if _, err := op.Do(ctx); !errors.Is(err, sdk.ErrOperationState) {
				t.Fatal("concurrent Do allowed")
			}
			third, err := c.PrepareChat(taskID, stepID, input())
			check(t, err)
			if _, err := third.Do(ctx); !errors.Is(err, sdk.ErrParallel) || calls.Load() != 2 {
				t.Fatal("third branch reached gateway")
			}
			cancel()
			one := wait(t, ctx, a)
			if !errors.Is(one.err, context.Canceled) || !one.r.Partial || one.r.TTFT == nil || one.r.Text != "fragment" {
				t.Fatalf("cancel %+v %v", one.r.Audit, one.err)
			}
			wait(t, ctx, aborted)
			close(release)
			two := wait(t, ctx, b)
			check(t, two.err)
			if !two.r.CanContinue() || two.r.Protocol != proto || two.r.Fallback {
				t.Fatal("sibling disrupted")
			}
			last, err := third.Do(ctx)
			check(t, err)
			if !last.CanContinue() || wait(t, ctx, remote) != addr || calls.Load() != 3 {
				t.Fatal("connection or task slot not reused")
			}
			check(t, c.Close())
			check(t, c.Close())
			if _, err = c.GetTask(ctx, taskID); !errors.Is(err, sdk.ErrClosed) {
				t.Fatal("call after Close")
			}
		})
	}
}

func TestCloseInterruptsStream(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	exited := make(chan struct{})
	_, cfg := gateway(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(exited)
		send(w, 200, textFrame)
		_ = http.NewResponseController(w).Flush()
		select {
		case <-r.Context().Done():
		case <-ctx.Done():
		}
	}))
	c := client(t, cfg)
	op, err := c.PrepareChat("", "", input())
	check(t, err)
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		got, err := op.DoStream(ctx, func(context.Context, string) { close(ready) })
		if !got.Partial {
			t.Error("missing partial on Close")
		}
		done <- err
	}()
	wait(t, ctx, ready)
	check(t, c.Close())
	if err := wait(t, ctx, done); !errors.Is(err, sdk.ErrClosed) {
		t.Fatal(err)
	}
	wait(t, ctx, exited)
}

func TestEmptyTerminalAndJSON(t *testing.T) {
	const empty = ": beat\n\ndata: " + `{"choices":[{"index":0,"delta":{"role":"assistant","content":""}}]}` + "\n\n"
	const usage = "data: " + `{"choices":[],"usage":{"prompt_tokens":1,"completion_tokens":0,"total_tokens":1}}` + "\n\n"
	_, cfg := gateway(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") == "text/event-stream" {
			send(w, 200, empty+finishFrame+usage+doneFrame)
			return
		}
		send(w, 200, `{"id":"chatcmpl-fake","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"length"}]}`)
	}))
	c := client(t, cfg)
	for _, stream := range []bool{true, false} {
		in := input()
		in.Stream = stream
		op, err := c.PrepareChat("", "", in)
		check(t, err)
		got, err := op.Do(t.Context())
		check(t, err)
		if got.Partial || got.HeadersAfter == nil || *got.HeadersAfter > got.Elapsed || got.RequestID != responseID {
			t.Fatalf("wrong audit %+v", got.Audit)
		}
		if stream {
			if got.TTFT != nil || got.Text != "" || got.Usage == nil || got.FinishReason != "stop" {
				t.Fatal("spurious first content")
			}
		} else if got.CanContinue() || got.Text != "ok" || got.TTFT == nil || *got.TTFT < *got.HeadersAfter || *got.TTFT > got.Elapsed {
			t.Fatal("invalid JSON result")
		}
	}
}

func TestCancelWhileDialing(t *testing.T) {
	var posts atomic.Int32
	udp, cfg := blackhole(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { posts.Add(1) }))
	cfg.HandshakeTimeout = 3 * time.Second
	c := client(t, cfg)
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	dial, cancel := context.WithCancel(ctx)
	defer cancel()
	op, err := c.PrepareChat("", "", input())
	check(t, err)
	done := make(chan error, 1)
	go func() {
		got, err := op.Do(dial)
		if got.Fallback {
			t.Error("fallback after cancellation")
		}
		done <- err
	}()
	check(t, udp.SetReadDeadline(time.Now().Add(2*time.Second)))
	_, _, err = udp.ReadFrom(make([]byte, 1500))
	check(t, err)
	cancel()
	if err = wait(t, ctx, done); !errors.Is(err, context.Canceled) || posts.Load() != 0 {
		t.Fatal("dial cancellation failed")
	}
}

func TestDeadlineAfterWrite(t *testing.T) {
	var posts atomic.Int32
	_, cfg := gateway(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		posts.Add(1)
		<-r.Context().Done()
	}))
	cfg.Timeout = 400 * time.Millisecond
	op, err := client(t, cfg).PrepareChat(taskID, stepID, input())
	check(t, err)
	got, err := op.Do(t.Context())
	if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, sdk.ErrUnknownID) || got.ErrorCode != "unknown_id" || got.RequestID != "" || got.TTFT != nil || got.Fallback || posts.Load() != 1 {
		t.Fatalf("missing unknown outcome at deadline %+v err=%v", got.Audit, err)
	}
	check(t, op.Abandon())
}
