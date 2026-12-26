package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/testprovider"
)

// Private pipe protocol. No credential appears in argv, results or logs.
// An optional operator-provided executable can bridge stdin/stdout to an
// isolated lab host. It never receives the PG environment.
func child(ctx context.Context, runner, role string) (*exec.Cmd, error) {
	if runner == "" {
		path, err := os.Executable()
		if err != nil {
			return nil, err
		}
		runner = path
	}
	cmd := exec.CommandContext(ctx, runner, "-role="+role)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	if p := os.Getenv("GOMAXPROCS"); p != "" {
		cmd.Env = append(cmd.Env, "GOMAXPROCS="+p)
	}
	cmd.WaitDelay = 3 * time.Second
	return cmd, nil
}

func worker(ctx context.Context) error {
	var cfg loadConfig
	in := json.NewDecoder(io.LimitReader(os.Stdin, 1<<20))
	if err := in.Decode(&cfg); err != nil {
		return errors.New("invalid worker input")
	}
	out := json.NewEncoder(os.Stdout)
	report, err := cfg.run(ctx, func() error {
		if err := out.Encode("ready"); err != nil {
			return err
		}
		var start bool
		if err := in.Decode(&start); err != nil || !start {
			return errors.New("missing start barrier")
		}
		return nil
	})
	if err != nil {
		return err
	}
	return out.Encode(report)
}

func runLoad(ctx context.Context, runner string, c loadConfig, g *gate) (loadReport, error) {
	ctx, cancel := context.WithTimeout(ctx, c.Plan.offset(c.Plan.Warmup+c.Plan.Requests)+120*time.Second)
	defer cancel()
	cmd, err := child(ctx, runner, "load")
	if err != nil {
		return loadReport{}, err
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return loadReport{}, err
	}
	defer stdin.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return loadReport{}, err
	}
	if cmd.Start() != nil {
		return loadReport{}, errors.New("cannot start load worker")
	}
	unwatch := context.AfterFunc(ctx, func() { stdin.Close(); stdout.Close() })
	defer unwatch()
	in := json.NewDecoder(io.LimitReader(stdout, 320<<20))
	out := json.NewEncoder(stdin)
	var ready string
	if out.Encode(c) != nil || in.Decode(&ready) != nil || ready != "ready" {
		cancel()
		_ = cmd.Wait()
		return loadReport{}, errors.New("load worker did not reach start barrier")
	}
	// The gateway starts its monotonic timer before releasing the worker.
	// Arrival elapsed on this timer bounds dispatch elapsed from above,
	// including any delay delivering the start message. No wall-clock sync.
	g.begin(c.Plan.Warmup + c.Plan.Requests)
	if out.Encode(true) != nil {
		cancel()
		_ = cmd.Wait()
		return loadReport{}, errors.New("cannot release load worker")
	}
	stdin.Close()
	var result loadReport
	if in.Decode(&result) != nil || len(result.Rows) != c.Plan.Warmup+c.Plan.Requests {
		cancel()
		_ = cmd.Wait()
		return loadReport{}, errors.New("incomplete load worker report")
	}
	if cmd.Wait() != nil {
		return loadReport{}, errors.New("load worker failed")
	}
	return result, nil
}

type upstreamStats struct {
	Physical, Complete, Cancelled, Other int
	Flushed                              int
	Outcomes                             map[int]string
}

type upstreamConfig struct {
	Scenario scenario
	Port     int
}

type ready struct {
	Address string
	Host    machine
}

func provider() error {
	in, out := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	var cfg upstreamConfig
	if err := in.Decode(&cfg); err != nil {
		return errors.New("invalid fixture input")
	}
	var mu sync.Mutex
	var stats upstreamStats
	s := cfg.Scenario
	up, err := testprovider.Start(testprovider.Config{
		Listen: "127.0.0.1:" + strconv.Itoa(cfg.Port), Seed: s.Seed, Events: s.Events, Role: true,
		FirstDelay: s.First, Interval: s.Gap, Framing: s.Framing,
		Observe: func(e testprovider.Evidence) {
			mu.Lock()
			defer mu.Unlock()
			switch e.Outcome {
			case "received":
				stats.Physical++
				return
			case "complete":
				stats.Complete++
			case "cancelled":
				stats.Cancelled++
			default:
				stats.Other++
			}
			stats.Flushed += e.Sent
			// Number is assigned at receipt, independently of completion order.
			if stats.Outcomes == nil {
				stats.Outcomes = make(map[int]string)
			}
			if e.Number <= 1_000_000 {
				stats.Outcomes[int(e.Number)] = e.Outcome
			}
		}})
	if err != nil {
		return errors.New("fixture listener unavailable")
	}
	defer up.Close()
	if err := out.Encode(ready{strings.TrimPrefix(up.URL, "http://"), host()}); err != nil {
		return err
	}
	for {
		var poll bool
		if err := in.Decode(&poll); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		mu.Lock()
		snapshot := stats
		if poll && stats.Physical == stats.Complete+stats.Cancelled+stats.Other {
			stats = upstreamStats{}
		} else {
			// Until drain, the map is still being written by the provider.
			snapshot.Outcomes = nil
		}
		mu.Unlock()
		if err := out.Encode(snapshot); err != nil {
			return err
		}
	}
}

type fixture struct {
	ready
	cmd    *exec.Cmd
	input  io.WriteCloser
	output *json.Decoder
	reader io.ReadCloser
}

func startProvider(ctx context.Context, runner string, cfg upstreamConfig) (*fixture, error) {
	cmd, err := child(ctx, runner, "provider")
	if err != nil {
		return nil, err
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, errors.New("cannot start fixture process")
	}
	f := &fixture{cmd: cmd, input: in, reader: out, output: json.NewDecoder(out)}
	limit, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	unwatch := context.AfterFunc(limit, func() { out.Close() })
	defer unwatch()
	if json.NewEncoder(in).Encode(cfg) != nil || f.output.Decode(&f.ready) != nil {
		_ = f.close()
		return nil, errors.New("fixture did not start")
	}
	addr, err := netip.ParseAddrPort(f.Address)
	if err != nil || addr.Addr().String() != "127.0.0.1" || addr.Port() == 0 || (runner != "" && int(addr.Port()) != cfg.Port) {
		_ = f.close()
		return nil, errors.New("invalid fixture address")
	}
	return f, nil
}

func (f *fixture) close() error {
	timer := time.AfterFunc(5*time.Second, func() { _ = f.cmd.Process.Kill() })
	defer timer.Stop()
	f.input.Close()
	return f.cmd.Wait()
}

func (f *fixture) drain(ctx context.Context, g *gate) (upstreamStats, error) {
	unwatch := context.AfterFunc(ctx, func() { f.reader.Close() })
	defer unwatch()
	ticker := time.NewTicker(2 * time.Millisecond)
	defer ticker.Stop()
	for {
		if g.snapshot().Active == 0 {
			var u upstreamStats
			if json.NewEncoder(f.input).Encode(true) != nil || f.output.Decode(&u) != nil {
				return u, errors.New("fixture stats unavailable")
			}
			if u.Physical == u.Cancelled+u.Complete+u.Other {
				return u, nil
			}
		}
		select {
		case <-ctx.Done():
			return upstreamStats{}, ctx.Err()
		case <-ticker.C:
		}
	}
}
