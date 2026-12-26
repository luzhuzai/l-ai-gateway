package main

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/testprovider"
)

func TestSchedule(t *testing.T) {
	cfg := loadConfig{Plan: plan{Scenario: scenario{Seed: 31}, Rate: 3, Warmup: 4, Requests: 100, CancelPercent: 50}, Tokens: make([]string, 4)}
	rows := cfg.schedule()
	if !reflect.DeepEqual(rows, cfg.schedule()) || rows[3].Planned != time.Second {
		t.Fatal("non-reproducible schedule")
	}
	if summarize(rows[:4], 0, cfg.Plan.offset(4)).CancelPlanned != 2 || summarize(rows[4:], cfg.Plan.offset(4), cfg.Plan.offset(104)).CancelPlanned != 50 {
		t.Fatal("wrong quota")
	}
	cfg.Plan.Scenario.Seed++
	if reflect.DeepEqual(rows, cfg.schedule()) {
		t.Fatal("seed ignored")
	}
	for i, r := range rows {
		if r.Tenant != i%4 {
			t.Fatal("uneven tenants")
		}
	}
	if dist(make([]time.Duration, 9999)).P99 != nil || dist(make([]time.Duration, 10000)).P99 == nil {
		t.Fatal("wrong percentile threshold")
	}
}

func TestV47RoleBeforeContent(t *testing.T) {
	for _, scenarioName := range []string{"split", "merge", "truncated", "no-usage", "oversize"} {
		t.Run(scenarioName, func(t *testing.T) {
			const delay = 30 * time.Millisecond
			f := testprovider.Config{Seed: 31, Events: 4, FirstDelay: delay, Role: true}
			want := "completed"
			switch scenarioName {
			case "truncated":
				f.Fault = "disconnect-after"
				want = "failed"
			case "no-usage":
				f.OmitUsage = true
				want = "failed"
			case "oversize":
				f.Fault = "oversize"
				want = "failed"
			default:
				f.Framing = scenarioName
			}
			up, err := testprovider.Start(f)
			if err != nil {
				t.Fatal(err)
			}
			defer up.Close()
			ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
			defer stop()
			h, release, tokens, err := setupHandler(ctx, nil, strings.TrimPrefix(up.URL, "http://"), 1, 4)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			g := gate{shared: h, slots: make(chan struct{}, 1)}
			pair, err := certificate(netip.MustParseAddr("127.0.0.1"))
			if err != nil {
				t.Fatal(err)
			}
			e, err := g.listen(ctx, "127.0.0.1", "h2", pair)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := e.close(); err != nil {
					t.Error(err)
				}
			}()
			c := loadConfig{Target: e.addr, Certificate: pair.Certificate[0], Path: "h2", Plan: plan{Scenario: scenario{Events: 4, Seed: 31}}}
			cl, err := c.client(tokens[0])
			if err != nil {
				t.Fatal(err)
			}
			defer cl.Close()
			start := time.Now()
			var r sample
			c.call(ctx, cl, &r, start, start.Add(time.Second))
			if r.Outcome != want || up.Received() != 1 || r.Status != 200 {
				t.Fatalf("bad result %+v", r)
			}
			if scenarioName == "oversize" {
				if r.TTFT != nil || r.Events != 0 {
					t.Fatal("role or oversized frame counted")
				}
			} else if r.Events != 4 || r.TTFT == nil || *r.TTFT < delay || *r.ScheduledTTFT != *r.Started+*r.TTFT || r.MaxGap == nil {
				t.Fatal("invalid content timing or frame sequence")
			}
			if want == "failed" && summarize([]sample{r}, 0, time.Second).TTFT.Count != 0 {
				t.Fatal("partial stream included in success distribution")
			}
		})
	}
}

func TestV48QueueExcludesWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := gate{slots: make(chan struct{}, 1), shared: http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			time.Sleep(2 * time.Second) // virtual handler time, including possible database work
		})}
		addr := "127.0.0.1:443"
		r := httptest.NewRequest("POST", "https://"+addr, nil)
		r.ProtoMajor = 2
		r.TLS = &tls.ConnectionState{NegotiatedProtocol: "h2"}
		g.slots <- struct{}{}
		go g.entry(&addr, "h2").ServeHTTP(httptest.NewRecorder(), r)
		synctest.Wait()
		time.Sleep(50 * time.Millisecond)
		<-g.slots
		synctest.Wait()
		time.Sleep(3 * time.Second)
		synctest.Wait()
		s := g.snapshot()
		if s.Queued != 1 || s.Wait != 50*time.Millisecond || s.Active != 0 || s.Abandoned != 0 {
			t.Fatalf("queue=%+v", s)
		}
	})
}

func TestOnlyLab(t *testing.T) {
	for _, addr := range []string{"0.0.0.0", "::", "192.0.2.10", "224.0.0.1"} {
		if labIP(netip.MustParseAddr(addr)) {
			t.Fatal("non-lab bind")
		}
	}
	if localTestDB("localhost", "gateway_ledger_test") || localTestDB("192.0.2.1", "gateway_ledger_test") || localTestDB("127.0.0.1", "postgres") {
		t.Fatal("non-test PG")
	}
	c := settings{plan: plan{Scenario: scenario{Events: 4}, Requests: 8, Rate: 30, Workers: 2}, Path: "all", Bind: "10.1.2.3", Tenants: 1, Slots: 4, Pool: 2, Rounds: 1}
	if c.validate() == nil {
		t.Fatal("non-loopback default")
	}
	c.Bind = "127.0.0.1"
	if c.validate() != nil {
		t.Fatal("local smoke unavailable")
	}
	c.Probe = true
	if c.validate() == nil {
		t.Fatal("probe without isolated PG")
	}
}

func TestV48SignalsSeparateWaits(t *testing.T) {
	const scrape = `gw_queue_seconds_sum{protocol="h2",stage="admission_and_parse"} 0.01
gw_queue_seconds_count{protocol="h2",stage="admission_and_parse"} 3
gw_queue_seconds_sum{protocol="h3",stage="admission_and_parse"} 0.02
gw_queue_seconds_count{protocol="h3",stage="admission_and_parse"} 2
gw_queue_seconds_sum{protocol="shared",stage="pool_acquire"} 10
gw_ledger_seconds_sum{operation="reserve"} 0.4
gw_cancel_seconds_count{stage="task_apply"} 8
gw_cancel_seconds_count{stage="upstream_return"} 4
`
	s, err := readSignals(strings.NewReader(scrape))
	if err != nil {
		t.Fatal(err)
	}
	d := s.since(signals{"admission_and_parse": {1, time.Millisecond}})
	if d["admission_and_parse"] != (timingSeries{4, 29 * time.Millisecond}) || d["reserve_transaction"].Sum != 400*time.Millisecond || d["cancel_to_upstream_return"].Count != 4 {
		t.Fatalf("unrelated series mixed in %v", d)
	}
}

func TestV48HotProbeRequiresAllSignals(t *testing.T) {
	st := stage{Tenants: 1, Gateway: queueStats{Queued: 5}, Waits: &waits{PoolEmptyWait: time.Millisecond, PeakBlocked: 2}}
	for _, field := range []string{"none", "lock", "pool", "queue"} {
		t.Run(field, func(t *testing.T) {
			c := st
			copyOfWaits := *c.Waits
			c.Waits = &copyOfWaits
			switch field {
			case "lock":
				c.Waits.PeakBlocked = 0
			case "pool":
				c.Waits.PoolEmptyWait = 0
			case "queue":
				c.Gateway.Queued = 0
			}
			c.check(settings{Probe: true})
			if slices.Contains(c.Issues, "missing_contention_signal") != (field != "none") {
				t.Fatal(c.Issues)
			}
		})
	}
}

func TestV46ArrivalMatching(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		addr := "127.0.0.1:443"
		g := gate{slots: make(chan struct{}, 1), shared: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(time.Second) // virtual handler time
			w.Header().Set("X-Request-Id", r.URL.Path)
		})}
		g.begin(4)
		for _, id := range []string{"/a", "/b", "/dup", "/dup"} {
			r := httptest.NewRequest("POST", "https://"+addr+id, nil)
			r.ProtoMajor = 2
			r.TLS.NegotiatedProtocol = "h2"
			g.entry(&addr, "h2").ServeHTTP(httptest.NewRecorder(), r)
		}
		rows := []sample{{RequestID: "/b"}, {RequestID: "/a"}, {RequestID: "/dup"}, {RequestID: "/missing"}}
		s := g.collect(rows)
		if s.Arrivals != 4 || rows[0].GatewayArrival == nil || *rows[0].GatewayArrival != time.Second ||
			rows[1].GatewayArrival == nil || *rows[1].GatewayArrival != 0 || rows[2].GatewayArrival != nil || rows[3].GatewayArrival != nil {
			t.Fatal("arrival proof must use entry time and match a unique request")
		}
	})
}
