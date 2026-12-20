package main_test

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Build and run the actual command so smoke also covers flag parsing, signal
// registration and the exit status observed by a supervisor.
func TestGatewayProcess(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "gateway")
	build, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	if out, err := exec.CommandContext(build, "go", "build", "-o", exe, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v: %s", err, out)
	}

	t.Run("incomplete configuration fails closed", func(t *testing.T) {
		ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
		defer stop()
		path := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(path, []byte(`{"DatabaseURL":"sensitive-marker"}`), 0600); err != nil {
			t.Fatal(err)
		}
		out, err := exec.CommandContext(ctx, exe, "-listen", "127.0.0.1:0", "-config", path).CombinedOutput()
		if err == nil || ctx.Err() != nil || !bytes.Contains(out, []byte("configuration")) || bytes.Contains(out, []byte("sensitive-marker")) || bytes.Contains(out, []byte("listening")) {
			t.Fatal("partial config started or leaked diagnostics")
		}
	})
	t.Run("health and SIGTERM", func(t *testing.T) {
		ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
		defer stop()
		cmd := exec.CommandContext(ctx, exe, "-listen", "127.0.0.1:0", "-config", "")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if cmd.ProcessState == nil {
				stop()
				_ = cmd.Wait()
			}
			if t.Failed() {
				t.Log(stderr.String())
			}
		}()
		line, err := bufio.NewReader(io.LimitReader(stdout, 256)).ReadString('\n')
		if err != nil {
			t.Fatalf("startup: %v", err)
		}
		addr, ok := strings.CutPrefix(strings.TrimSpace(line), "listening ")
		host, port, err := net.SplitHostPort(addr)
		if !ok || err != nil || host != "127.0.0.1" || port == "0" {
			t.Fatalf("unexpected listen address %q", addr)
		}

		client := &http.Client{
			Transport: &http.Transport{}, Timeout: 2 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
		defer client.CloseIdleConnections()
		for _, tc := range []struct {
			method, path string
			want         int
		}{
			{"GET", "/livez", 200},
			{"GET", "/readyz", 503},
			{"POST", "/livez", 405},
			{"POST", "/readyz", 405},
			{"POST", "/v1/chat/completions", 404},
		} {
			req, err := http.NewRequestWithContext(ctx, tc.method, "http://"+addr+tc.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			t.Logf("%s %s %s -> %d", resp.Proto, tc.method, tc.path, resp.StatusCode)
			if resp.StatusCode != tc.want {
				t.Errorf("want %d", tc.want)
			}
		}
		client.CloseIdleConnections()
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Wait(); err != nil {
			t.Fatalf("SIGTERM: %v", err)
		}
		t.Log("SIGTERM: exit 0")
	})

	reject := func(t *testing.T, addr string) {
		t.Helper()
		ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
		defer stop()
		out, err := exec.CommandContext(ctx, exe, "-listen", addr).CombinedOutput()
		exit, ok := err.(*exec.ExitError)
		if !ok || exit.ExitCode() <= 0 || !bytes.Contains(out, []byte("listen")) {
			t.Fatalf("expected listen error: %v, %s", err, out)
		}
		t.Logf("exit %d: %s", exit.ExitCode(), out)
	}
	t.Run("invalid", func(t *testing.T) { reject(t, "127.0.0.1:65536") })
	t.Run("occupied", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		reject(t, ln.Addr().String())
	})
}
