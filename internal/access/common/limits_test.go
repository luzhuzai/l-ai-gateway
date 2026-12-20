package common_test

import (
	"context"
	"io"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/access/common"
	"github.com/luzhuzai/l-ai-gateway/internal/testclock"
)

func TestSlowBodyAndBoundedWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := config(t)
		cfg.Limits.MaxActive, cfg.Limits.MaxWaiting = 1, 1
		calls := 0
		h := handler(t, cfg, func(w http.ResponseWriter, r *http.Request) {
			calls++
			w.WriteHeader(204)
		})
		rd, wr := io.Pipe()
		defer wr.Close()
		r := request("one", chat)
		r.Body, r.ContentLength = rd, -1
		first := make(chan int, 1)
		go func() { first <- serve(h, r).Code }()
		synctest.Wait()
		ctx, cancel := context.WithCancel(t.Context())
		second := make(chan int, 1)
		go func() { second <- serve(h, request("one", chat).WithContext(ctx)).Code }()
		synctest.Wait()
		start := time.Now()
		if w := serve(h, request("one", chat)); w.Code != 429 || w.Header().Get("Retry-After") == "" || !time.Now().Equal(start) {
			t.Fatal("queue overflow should reject immediately")
		}
		cancel()
		<-second
		if w := serve(h, request("one", chat)); w.Code != 429 || time.Since(start) != cfg.Limits.QueueTimeout {
			t.Fatal("incorrect wait bound")
		}
		if status := <-first; status != 504 || time.Since(start) != cfg.Limits.BodyTimeout || calls != 0 {
			t.Fatalf("slow body dispatched or not timed out: %d", status)
		}
		if w := serve(h, request("one", chat)); w.Code != 204 || calls != 1 {
			t.Fatal("slot leaked")
		}
	})
}

func TestCancellationAndUnwrap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := config(t)
		cfg.Limits.MaxActive = 1
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		entered := make(chan struct{})
		h := handler(t, cfg, func(w http.ResponseWriter, r *http.Request) {
			i, ok := common.Chat(r.Context())
			deadline, _ := ctx.Deadline()
			if !ok || !i.Request.Deadline.Equal(deadline) {
				t.Error("extended caller deadline")
			}
			if _, ok := w.(interface{ Unwrap() http.ResponseWriter }); !ok {
				t.Error("missing Unwrap")
			}
			if err := http.NewResponseController(w).Flush(); err != nil {
				t.Error(err)
			}
			close(entered)
			<-r.Context().Done()
		})
		done := make(chan struct{})
		go func() { defer close(done); serve(h, request("one", chat).WithContext(ctx)) }()
		<-entered
		start := time.Now()
		cancel()
		<-done
		if !start.Equal(time.Now()) {
			t.Fatal("cancel did not propagate")
		}
	})
}

func TestUploadBoundByRequestDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := config(t)
		cfg.Limits.RequestTimeout = time.Second
		h := handler(t, cfg, func(http.ResponseWriter, *http.Request) { t.Error("incomplete upload dispatched") })
		rd, wr := io.Pipe()
		defer rd.Close()
		defer wr.Close()
		r := request("one", chat)
		r.Body = rd
		start := time.Now()
		if w := serve(h, r); w.Code != 504 || time.Since(start) != cfg.Limits.RequestTimeout {
			t.Fatalf("slow upload got %d after %v", w.Code, time.Since(start))
		}
	})
}

func TestTokenBuckets(t *testing.T) {
	for _, level := range []string{"global", "tenant", "credential"} {
		t.Run(level, func(t *testing.T) {
			clock := testclock.New(time.Time{})
			cfg := config(t, key("one", tenantA), key("two", tenantA), key("three", tenantB))
			cfg.Clock = clock
			single := common.Rate{PerSecond: 1, Burst: 1}
			switch level {
			case "global":
				cfg.Limits.Global = single
			case "tenant":
				cfg.Limits.Tenant = single
			case "credential":
				cfg.Limits.Credential = single
			}
			h := handler(t, cfg, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
			expect := func(prefix string, status int) {
				t.Helper()
				if w := serve(h, request(prefix, chat)); w.Code != status {
					t.Fatalf("got %d want %d", w.Code, status)
				}
			}
			if level == "global" {
				expect("unknown", 401)
			} else {
				expect("one", 204)
			}
			expect("one", 429)
			if level == "credential" {
				expect("two", 204)
			} else {
				expect("two", 429)
			}
			if level != "global" {
				expect("three", 204)
			}
			clock.Advance(time.Second)
			expect("one", 204)
		})
	}
}

func TestExpiryDuringUpload(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		k := key("one", tenantA)
		k.ExpiresAt = time.Now().Add(time.Second)
		cfg := config(t, k)
		clock := testclock.New(time.Now())
		cfg.Clock = clock
		h := handler(t, cfg, func(http.ResponseWriter, *http.Request) { t.Error("expired key dispatched") })
		rd, wr := io.Pipe()
		defer wr.Close()
		r := request("one", chat)
		r.Body = rd
		done := make(chan int, 1)
		go func() { done <- serve(h, r).Code }()
		synctest.Wait()
		clock.Advance(time.Second)
		if _, err := io.WriteString(wr, chat); err != nil {
			t.Fatal(err)
		}
		wr.Close()
		if status := <-done; status != 401 {
			t.Fatalf("got %d want 401", status)
		}
	})
}

func TestRevocationWhileQueued(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := config(t, key("one", tenantA), key("queued", tenantB))
		cfg.Limits.MaxActive, cfg.Limits.MaxWaiting = 1, 1
		release := make(chan struct{})
		calls := 0
		h := handler(t, cfg, func(w http.ResponseWriter, r *http.Request) {
			calls++
			<-release
			w.WriteHeader(204)
		})
		first := make(chan int, 1)
		go func() { first <- serve(h, request("one", chat)).Code }()
		synctest.Wait()

		// The second caller passed authentication, but has not sent a body.
		rd, wr := io.Pipe()
		defer rd.Close()
		defer wr.Close()
		r := request("queued", chat)
		r.Body = rd
		second := make(chan int, 1)
		go func() { second <- serve(h, r).Code }()
		synctest.Wait()
		cfg.Keys.Revoke("queued")
		start := time.Now()
		close(release)
		if <-first != 204 {
			t.Fatal("first request failed")
		}
		if status := <-second; status != 401 || calls != 1 || !time.Now().Equal(start) {
			t.Fatalf("revoked caller got %d after %v, want immediate 401", status, time.Since(start))
		}
		if w := serve(h, request("one", chat)); w.Code != 204 || calls != 2 {
			t.Fatal("lost slot after rejecting revoked caller")
		}
	})
}
