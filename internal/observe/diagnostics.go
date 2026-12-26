package observe

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"runtime"
	"runtime/pprof"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/netutil"
)

type diagnostics struct {
	addr   string
	server *http.Server
}

// Profiling rates are process-wide, including when embedding multiple gateways.
// Explicit handlers avoid installing debug routes on http.DefaultServeMux.
var profiling = make(chan struct{}, 1)

func (m *Monitor) listen(ctx context.Context, c Config) (*diagnostics, error) {
	if !local(c.Listen) || len(c.TokenSHA256) != sha256.Size {
		return nil, errors.New("diagnostics require loopback and a token digest")
	}
	digest := [sha256.Size]byte(c.TokenSHA256)
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", c.Listen)
	if err != nil {
		return nil, errors.New("diagnostic listener unavailable")
	}
	scrapes := make(chan struct{}, 2)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		sum := sha256.Sum256([]byte(token))
		if !ok || len(token) < 32 || len(r.Header.Values("Authorization")) != 1 || subtle.ConstantTimeCompare(sum[:], digest[:]) != 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		switch r.URL.Path {
		case "/metrics":
			select {
			case scrapes <- struct{}{}:
				defer func() { <-scrapes }()
			default:
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			w.Header().Set("Content-Type", media)
			_, _ = w.Write(m.collect(r.Context()))
		case "/debug/pprof/block", "/debug/pprof/mutex", "/debug/pprof/profile", "/debug/pprof/allocs", "/debug/pprof/heap":
			profile(w, r, strings.TrimPrefix(r.URL.Path, "/debug/pprof/"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	s := &http.Server{Handler: handler, DisableGeneralOptionsHandler: true, ReadTimeout: 3 * time.Second, WriteTimeout: 35 * time.Second,
		IdleTimeout: 5 * time.Second, MaxHeaderBytes: 4096, ErrorLog: log.New(io.Discard, "", 0),
		BaseContext: func(net.Listener) context.Context { return ctx }}
	m.wg.Go(func() {
		if err := s.Serve(netutil.LimitListener(ln, 16)); !errors.Is(err, http.ErrServerClosed) {
			m.add("gw_telemetry_errors_total", 1)
		}
	})
	return &diagnostics{ln.Addr().String(), s}, nil
}

func (d *diagnostics) close() {
	ctx, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	if d.server.Shutdown(ctx) != nil {
		_ = d.server.Close()
	}
}

func profile(w http.ResponseWriter, r *http.Request, name string) {
	seconds, err := strconv.Atoi(r.URL.Query().Get("seconds"))
	if err != nil || seconds < 1 || seconds > 30 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	select {
	case profiling <- struct{}{}:
		defer func() { <-profiling }()
	default:
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	switch name {
	case "profile":
		if pprof.StartCPUProfile(w) != nil {
			w.WriteHeader(http.StatusConflict)
			return
		}
		defer pprof.StopCPUProfile()
	case "mutex":
		prior := runtime.SetMutexProfileFraction(5)
		defer runtime.SetMutexProfileFraction(prior)
	case "block":
		runtime.SetBlockProfileRate(1_000_000)
		defer runtime.SetBlockProfileRate(0)
	}
	timer := time.NewTimer(time.Duration(seconds) * time.Second)
	defer timer.Stop()
	select {
	case <-r.Context().Done():
		return
	case <-timer.C:
		if name != "profile" {
			_ = pprof.Lookup(name).WriteTo(w, 0)
		}
	}
}
