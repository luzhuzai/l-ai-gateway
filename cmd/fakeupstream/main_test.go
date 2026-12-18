package main_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/testprovider"
)

func TestFakeUpstreamProcess(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "fakeupstream")
	build, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	if err := exec.CommandContext(build, "go", "build", "-o", exe, ".").Run(); err != nil {
		t.Fatal("build:", err)
	}

	ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	cmd := exec.CommandContext(ctx, exe, "-listen", "127.0.0.1:0", "-seed", "31", "-events", "2",
		"-first-delay", "0", "-interval", "0", "-role", "-framing", "split", "-omit-usage")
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
	}()
	r := bufio.NewReader(io.LimitReader(stdout, 4096))
	line, err := r.ReadString('\n')
	base, ok := strings.CutPrefix(strings.TrimSpace(line), "listening ")
	if err != nil || !ok || !strings.HasPrefix(base, "http://127.0.0.1:") {
		t.Fatal("missing loopback address")
	}

	client := &http.Client{
		Transport: &http.Transport{}, Timeout: 3 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, "POST", base+"/v1/chat/completions",
		strings.NewReader(`{"stream":true,"messages":[{"role":"user","content":"private-marker"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer private-marker")
	req.Header.Set("Idempotency-Key", "private-marker")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if err != nil || resp.Proto != "HTTP/1.1" || resp.StatusCode != 200 || bytes.Contains(data, []byte("usage")) ||
		!bytes.Contains(data, []byte(`"role":"assistant"`)) || !bytes.HasSuffix(data, []byte("data: [DONE]\n\n")) {
		t.Fatal("unexpected command response")
	}

	for _, outcome := range []string{"received", "complete"} {
		line, err := r.ReadBytes('\n')
		var e testprovider.Evidence
		dec := json.NewDecoder(bytes.NewReader(line))
		dec.DisallowUnknownFields()
		if err != nil || bytes.Contains(line, []byte("private-marker")) || bytes.Contains(line, []byte("界")) ||
			dec.Decode(&e) != nil || e.Number != 1 || e.ReceivedAt.IsZero() || e.Outcome != outcome {
			t.Fatal("invalid or unsafe evidence")
		}
		if outcome == "complete" && (e.Sent != 2 || e.FirstContentAt.Before(e.ReceivedAt) || e.FinishedAt.Before(e.FirstContentAt)) {
			t.Fatal("bad final timing")
		}
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReadByte(); err != io.EOF {
		t.Fatal("unexpected extra output")
	}
	if err := cmd.Wait(); err != nil || stderr.Len() != 0 {
		t.Fatalf("unclean shutdown: %v", err)
	}
}
