package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"runtime/pprof"
	"strconv"
	"strings"
	"time"
)

type machine struct {
	OS, Arch, CPU, Go string
	CPUs, Procs, PID  int
}

func readTool(name string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func host() machine {
	cpu := "unknown"
	if runtime.GOOS == "darwin" {
		cpu = readTool("sysctl", "-n", "machdep.cpu.brand_string")
	} else if raw, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		for line := range strings.SplitSeq(string(raw), "\n") {
			if key, v, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(key) == "model name" {
				cpu = strings.TrimSpace(v)
				break
			}
		}
	}
	return machine{runtime.GOOS, runtime.GOARCH, cpu, runtime.Version(), runtime.NumCPU(), runtime.GOMAXPROCS(0), os.Getpid()}
}

func versions() map[string]string {
	v := map[string]string{}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, dep := range info.Deps {
			switch dep.Path {
			case "github.com/luzhuzai/LQUIC", "github.com/jackc/pgx/v5", "github.com/quic-go/quic-go":
				v[dep.Path] = dep.Version
			}
		}
	}
	return v
}

type resources struct {
	HeapBytes, AllocatedBytes, GCs uint64
	RSSKiB                         *int64 `json:",omitempty"`
	Goroutines                     int
}

func snapshot() resources {
	s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}, {Name: "/gc/heap/allocs:bytes"}, {Name: "/gc/cycles/total:gc-cycles"}}
	metrics.Read(s)
	r := resources{HeapBytes: s[0].Value.Uint64(), AllocatedBytes: s[1].Value.Uint64(), GCs: s[2].Value.Uint64(), Goroutines: runtime.NumGoroutine()}
	if n, err := strconv.ParseInt(readTool("ps", "-o", "rss=", "-p", strconv.Itoa(os.Getpid())), 10, 64); err == nil {
		r.RSSKiB = &n
	}
	return r
}

// The controller owns only the gateway. Never start an HTTP profiling
// listener. Files are private and each invocation needs a fresh directory.
func profiles(dir string) (func() error, error) {
	if dir == "" {
		return func() error { return nil }, nil
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return nil, err
	}
	create := func(name string) (*os.File, error) {
		return os.OpenFile(filepath.Join(dir, name+".pprof"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	}
	cpu, err := create("cpu")
	if err != nil {
		return nil, err
	}
	if err = pprof.StartCPUProfile(cpu); err != nil {
		cpu.Close()
		return nil, err
	}
	prior := runtime.SetMutexProfileFraction(5)
	runtime.SetBlockProfileRate(1000000)
	return func() error {
		pprof.StopCPUProfile()
		runtime.SetMutexProfileFraction(prior)
		runtime.SetBlockProfileRate(0)
		result := cpu.Close()
		for _, name := range []string{"allocs", "heap", "mutex", "block", "goroutine"} {
			f, err := create(name)
			if err != nil {
				return errors.Join(result, err)
			}
			result = errors.Join(result, pprof.Lookup(name).WriteTo(f, 0), f.Close())
		}
		return result
	}, nil
}
