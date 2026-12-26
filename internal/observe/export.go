package observe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"sync"
	"time"
)

// Config is read only from the operator's private configuration.
// Exports use literal loopback collectors, without proxies or redirects.
type Config struct {
	Listen           string
	TokenSHA256      []byte
	MetricsURL       string
	TraceURL         string
	AuditDatabaseURL string
}

type Monitor struct {
	registry
	traces chan event
	wg     sync.WaitGroup
	cancel context.CancelFunc
	debug  *diagnostics
	audit  *audit
}

func local(addr string) bool {
	a, err := netip.ParseAddrPort(addr)
	return err == nil && a.Addr().IsLoopback() && a.Addr().Zone() == ""
}

func New(c Config, used func() int64) (*Monitor, error) {
	for _, raw := range []string{c.MetricsURL, c.TraceURL} {
		if raw == "" {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "http" || !local(u.Host) || u.Port() == "0" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return nil, errors.New("invalid loopback collector")
		}
	}
	m := &Monitor{registry: registry{used: used, values: map[string]float64{
		"gw_duplicate_send_total": 0, "gw_reconciliation_diff_total": 0,
		"gw_telemetry_dropped_total": 0, "gw_telemetry_errors_total": 0,
	}, times: make(map[series]histogram)}}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	if c.AuditDatabaseURL != "" {
		a, err := newAudit(ctx, c.AuditDatabaseURL)
		if err != nil {
			cancel()
			return nil, err
		}
		m.audit = a
	}
	if c.Listen != "" || len(c.TokenSHA256) != 0 {
		d, err := m.listen(ctx, c)
		if err != nil {
			m.Close()
			return nil, err
		}
		m.debug = d
	}
	if c.TraceURL != "" {
		m.traces = make(chan event, 64)
		m.wg.Go(func() {
			for ctx.Err() == nil {
				select {
				case <-ctx.Done():
					return
				case e := <-m.traces:
					b, _ := json.Marshal(e)
					m.post(ctx, c.TraceURL, "application/json", b)
				}
			}
		})
	}
	if c.MetricsURL != "" {
		m.wg.Go(func() {
			tick := time.NewTicker(time.Second)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
					m.post(ctx, c.MetricsURL, media, m.collect(ctx))
				}
			}
		})
	}
	return m, nil
}

const media = "text/plain; version=0.0.4; charset=utf-8"

func (m *Monitor) post(parent context.Context, endpoint, contentType string, b []byte) {
	ctx, stop := context.WithTimeout(parent, 500*time.Millisecond)
	defer stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(b))
	if err == nil {
		req.Header.Set("Content-Type", contentType)
		tr := &http.Transport{DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 8192}
		resp, e := tr.RoundTrip(req)
		if e == nil {
			resp.Body.Close()
			if resp.StatusCode/100 == 2 {
				return
			}
		}
	}
	m.add("gw_telemetry_errors_total", 1)
	m.add("gw_telemetry_dropped_total", 1)
}

func (m *Monitor) Addr() string {
	if m.debug == nil {
		return ""
	}
	return m.debug.addr
}

func (m *Monitor) Close() {
	m.cancel()
	if m.debug != nil {
		m.debug.close()
	}
	m.wg.Wait()
	if m.audit != nil {
		m.audit.pool.Close()
	}
}
