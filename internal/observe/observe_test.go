package observe

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

func TestPrivateDiagnostics(t *testing.T) {
	token := strings.Repeat("x", 40)
	sum := sha256.Sum256([]byte(token))
	for _, c := range []Config{
		{Listen: "0.0.0.0:0", TokenSHA256: sum[:]}, {Listen: "127.0.0.1:0"},
		{TraceURL: "http://example.invalid:80"}, {MetricsURL: "http://[::]:8080"},
		{TraceURL: "http://127.0.0.1:80/?data=probe"},
	} {
		if m, err := New(c, nil); err == nil {
			m.Close()
			t.Fatal("unsafe configuration accepted")
		}
	}
	m, err := New(Config{Listen: "127.0.0.1:0", TokenSHA256: sum[:]}, func() int64 { return 17 })
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	get := func(path, key string, want int) []byte {
		t.Helper()
		ctx, stop := context.WithTimeout(t.Context(), 4*time.Second)
		defer stop()
		r, err := http.NewRequestWithContext(ctx, "GET", "http://"+m.Addr()+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if key != "" {
			r.Header.Set("Authorization", "Bearer "+key)
		}
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		if err != nil || resp.StatusCode != want {
			t.Fatalf("diagnostic HTTP %d wanted %d", resp.StatusCode, want)
		}
		return b
	}
	get("/metrics", "", 401)
	get("/debug/pprof/block?seconds=1", strings.Repeat("y", 40), 401)
	get("/debug/pprof/cmdline", token, 404)
	get("/debug/pprof/block?seconds=31", token, 400)
	b := get("/metrics", token, 200)
	for _, s := range []string{"gw_stream_buffer_bytes 17", "gw_gc_pause_seconds_count", "gw_alloc_bytes_total"} {
		if !bytes.Contains(b, []byte(s)) {
			t.Fatal("missing", s)
		}
	}
	if b := get("/debug/pprof/block?seconds=1", token, 200); !bytes.HasPrefix(b, []byte{0x1f, 0x8b}) {
		t.Fatal("invalid block profile")
	}
}

func TestV43ExceptionalPaths(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(old)
	m, err := New(Config{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	m.traces = make(chan event, 128)
	h := m.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Request-Id", "probe-id")
		From(w).Failed(errors.Join(errors.New("probe-provider"), domain.Reason(r.URL.Path)))
		if r.Method == "POST" {
			panic("probe-panic")
		}
		w.WriteHeader(502)
	}), func() string { return "lab" })
	for i := range 100 {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", fmt.Sprintf("/probe-%d", i), nil))
	}
	func() {
		defer func() {
			if recover() != http.ErrAbortHandler {
				t.Fatal("panic was not sanitized")
			}
		}()
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/probe-post", nil))
	}()
	if len(m.traces) != 101 || len(m.values) != 6 || strings.Contains(logs.String()+string(m.snapshot()), "probe-") {
		t.Fatal("unexpected cardinality or unsafe logs/metrics")
	}
	for len(m.traces) > 0 {
		e := <-m.traces
		if strings.Contains(fmt.Sprint(e), "probe-") || e.Result != "failed" {
			t.Fatal("unsafe or misclassified trace")
		}
	}
}

func TestV45BoundedExporter(t *testing.T) {
	entered := make(chan struct{}, 1)
	block := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case entered <- struct{}{}:
		default:
		}
		select {
		case <-block:
		case <-r.Context().Done():
		}
	}))
	defer s.Close()
	defer close(block)
	m, err := New(Config{TraceURL: s.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	old := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	defer slog.SetDefault(old)
	m.record(event{})
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("no trace sent")
	}
	for range 1000 {
		m.record(event{})
	}
	if len(m.traces) != 64 || !bytes.Contains(m.snapshot(), []byte("gw_telemetry_dropped_total 936\n")) {
		t.Fatal("export queue grew or lost drop count")
	}
}
