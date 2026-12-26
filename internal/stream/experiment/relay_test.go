package experiment

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/stream"
	"github.com/luzhuzai/l-ai-gateway/internal/testclock"
)

type clock struct {
	ports.WallClock
	timers []ports.Timer
}

func (c *clock) NewTimer(d time.Duration) ports.Timer {
	timer := c.WallClock.NewTimer(d)
	c.timers = append(c.timers, timer)
	return timer
}

type recorder struct {
	*httptest.ResponseRecorder
	flush []int
}

func (w *recorder) SetWriteDeadline(time.Time) error { return nil }
func (w *recorder) FlushError() error {
	w.flush = append(w.flush, w.Body.Len())
	return nil
}

type fixture struct {
	*recorder
	budget *stream.Budget
	cancel context.CancelFunc
	in     chan domain.Event
	done   chan error
	stats  Stats
	clock  clock
}

func start(t *testing.T, aggregate bool) *fixture {
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	f := &fixture{recorder: &recorder{ResponseRecorder: httptest.NewRecorder()}, cancel: cancel,
		budget: stream.NewBudget(1 << 20), in: make(chan domain.Event), done: make(chan error, 1)}
	cfg := stream.Config{Stream: true, Model: "synthetic", RequestID: "018f9c20-1111-7111-8111-111111111111",
		Cancel: func() {}, Budget: f.budget, Clock: &f.clock}
	go func() {
		var err error
		f.stats, err = Relay(ctx, f.recorder, cfg, f.in, aggregate)
		f.done <- err
	}()
	return f
}

func (f *fixture) emit(e domain.Event) {
	f.in <- e
	synctest.Wait()
}

func delta(s string) domain.Event { return domain.Event{Kind: domain.TextDelta, Text: s} }

var finish = domain.Event{Kind: domain.Finish, FinishReason: domain.Stop}
var end = domain.Event{Kind: domain.End}

func TestV57Window(t *testing.T) {
	for _, action := range []string{"cancel", "end", "eof", "fault"} {
		t.Run(action, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := start(t, true)
				f.emit(domain.Event{Kind: domain.Start})
				f.emit(delta(""))
				if len(f.flush) != 0 {
					t.Fatal("metadata committed the stream")
				}
				f.emit(delta("first"))
				first := f.Body.Len()
				if len(f.flush) != 1 || first == 0 {
					t.Fatal("first content was withheld")
				}
				f.emit(delta("pending"))
				time.Sleep(4 * time.Millisecond) // virtual time
				if f.Body.Len() != first || len(f.flush) != 1 {
					t.Fatal("pending event escaped the window")
				}
				at := time.Now()
				var want error
				switch action {
				case "cancel":
					f.cancel()
					want = context.Canceled
				case "eof":
					close(f.in)
					want = io.ErrUnexpectedEOF
				case "fault":
					f.emit(domain.Event{Kind: domain.Fault, Reason: domain.UpstreamInterrupted})
					want = domain.UpstreamInterrupted
				case "end":
					f.emit(finish)
					f.emit(end)
				}
				if err := <-f.done; !errors.Is(err, want) || time.Since(at) != 0 {
					t.Fatalf("late or wrong terminal: %v", err)
				}
				if len(f.clock.timers) != 1 || f.clock.timers[0].Stop() {
					t.Fatal("pending timer not stopped")
				}
				n := f.Body.Len()
				time.Sleep(time.Second)
				if f.Body.Len() != n || f.budget.Charged() != 0 || f.budget.Used() != 0 || f.stats.Flushes != len(f.flush) {
					t.Fatal("delivery or buffer retained after return")
				}
				if (action == "cancel" || action == "eof") && (n != first || len(f.flush) != 1) {
					t.Fatal("aborted batch delivered")
				}
				wantDone := 0
				if action == "end" {
					wantDone = 1
				}
				if bytes.Count(f.Body.Bytes(), []byte("[DONE]")) != wantDone {
					t.Fatal("wrong success marker count")
				}
				if action == "fault" && !strings.Contains(f.Body.String(), "event: error") {
					t.Fatal("missing fault")
				}
				if action == "end" && (!strings.Contains(f.Body.String(), "pending") || f.flush[len(f.flush)-1] != n) {
					t.Fatal("end did not drain and flush immediately")
				}
			})
		})
	}
}

func TestV57FirstDeadlineAndFreshWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t, true)
		f.emit(delta("first"))
		for i := range 5 {
			if len(f.flush) != 1 {
				t.Fatalf("early flush on %d", i)
			}
			f.emit(delta("界"))
			time.Sleep(time.Millisecond)
		}
		synctest.Wait()
		if len(f.flush) != 2 || strings.Count(f.Body.String(), "界") != 5 {
			t.Fatal("sliding window or incomplete event")
		}
		f.emit(delta("next"))
		time.Sleep(Window - time.Nanosecond)
		synctest.Wait()
		if len(f.flush) != 2 {
			t.Fatal("stale timer")
		}
		f.emit(finish)
		f.emit(domain.Event{Kind: domain.UsageEvent})
		f.emit(end)
		if err := <-f.done; err != nil || f.stats.ByTime != 1 || f.stats.BySize != 0 || f.stats.Flushes != 4 ||
			len(f.clock.timers) != 3 || f.clock.timers[2].Stop() {
			t.Fatalf("final window: %+v, %v", f.stats, err)
		}
	})
}

func TestV57CancellationWinsReadyTick(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	clock := testclock.New(time.Unix(1, 0))
	w := &recorder{ResponseRecorder: httptest.NewRecorder()}
	b := batch{ResponseWriter: w, controller: http.NewResponseController(w), ctx: ctx, clock: clock, enabled: true}
	for range 2 {
		if _, err := b.Write([]byte("data: event\n\n")); err != nil {
			t.Fatal(err)
		}
		if err := b.FlushError(); err != nil {
			t.Fatal(err)
		}
	}
	clock.Advance(Window)
	cancel()
	// Exercise the select outcome in which a ready timer wins over Done.
	select {
	case <-b.tick:
		if err := b.expire(time.Second); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	default:
		t.Fatal("missing timer")
	}
	if b.timer != nil || b.pending != nil || b.tick != nil || len(w.flush) != 1 || w.Body.Len() != w.flush[0] {
		t.Fatal("cancelled batch retained or delivered")
	}
}

func TestV57EncodedSizeAndWireParity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		plain, grouped := start(t, false), start(t, true)
		send := func(e domain.Event) { plain.emit(e); grouped.emit(e) }
		send(delta("first"))
		send(delta("x"))
		frameBytes := plain.flush[1] - plain.flush[0]
		// Make the two later wire frames total exactly 4096 bytes.
		send(delta(strings.Repeat("y", Limit-2*frameBytes+1)))
		if len(grouped.flush) != 2 || grouped.flush[1]-grouped.flush[0] != Limit {
			t.Fatal("missed byte threshold")
		}
		send(delta("small"))
		send(delta(strings.Repeat("界", Limit)))
		if len(grouped.flush) != 3 {
			t.Fatal("split or delayed an oversized frame")
		}
		send(finish)
		send(end)
		if err := <-plain.done; err != nil {
			t.Fatal(err)
		}
		if err := <-grouped.done; err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(grouped.Body.Bytes(), plain.Body.Bytes()) || grouped.stats.PeakBytes != Limit || grouped.stats.BySize != 2 ||
			plain.stats.Flushes != 7 || len(plain.clock.timers) != 0 {
			t.Fatal("wire mismatch, unexpected buffering or wrong trigger")
		}
	})
}

type blocked struct {
	*recorder
	conn net.Conn
}

func (w blocked) SetWriteDeadline(d time.Time) error { return w.conn.SetWriteDeadline(d) }
func (w blocked) Write(p []byte) (int, error) {
	if len(w.flush) == 0 {
		return w.recorder.Write(p)
	}
	return w.conn.Write(p)
}

func TestV57CancelDuringTimerWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		left, right := net.Pipe()
		defer left.Close()
		defer right.Close()
		w := blocked{&recorder{ResponseRecorder: httptest.NewRecorder()}, left}
		in := make(chan domain.Event)
		done := make(chan error, 1)
		cfg := stream.Config{Stream: true, Model: "test", RequestID: "018f9c20-1111-7111-8111-111111111111", Budget: stream.NewBudget(4096), Cancel: func() {}}
		go func() { _, err := Relay(ctx, w, cfg, in, true); done <- err }()
		in <- delta("first")
		in <- delta("blocked")
		synctest.Wait()
		time.Sleep(Window)
		synctest.Wait()
		at := time.Now()
		cancel()
		err := <-done
		if !errors.Is(err, os.ErrDeadlineExceeded) || time.Since(at) != 0 || len(w.flush) != 1 || cfg.Budget.Charged() != 0 {
			t.Fatalf("late abort or extra delivery: %v", err)
		}
	})
}

// A buffering writer can report success after its deadline. In that case
// the timer path must not issue a later Flush or claim a successful batch.
type late struct{ *recorder }

func (w late) Write(p []byte) (int, error) {
	if len(w.flush) != 0 {
		time.Sleep(2 * time.Second)
	}
	return w.recorder.Write(p)
}

func TestV57TimerWriteOverDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := late{&recorder{ResponseRecorder: httptest.NewRecorder()}}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		in := make(chan domain.Event, 2)
		in <- delta("first")
		in <- delta("slow")
		cfg := stream.Config{Stream: true, Model: "test", RequestID: "018f9c20-1111-7111-8111-111111111111", Budget: stream.NewBudget(4096), Cancel: func() {}, WriteTimeout: time.Second}
		stats, err := Relay(ctx, w, cfg, in, true)
		if !errors.Is(err, os.ErrDeadlineExceeded) || len(w.flush) != 1 || stats.ByTime != 0 || cfg.Budget.Charged() != 0 {
			t.Fatalf("late success: err=%v stats=%+v", err, stats)
		}
	})
}
