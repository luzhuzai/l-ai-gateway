package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/auth"
	"github.com/luzhuzai/l-ai-gateway/internal/observe"
)

// NewTaskHandler does not expose Monitor.Addr. Choose a free loopback port,
// then require the monitor to bind it successfully before any scrape.
type diagnostics struct{ address, token string }

func (d *diagnostics) config() (observe.Config, error) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return observe.Config{}, err
	}
	d.address = ln.Addr().String()
	if err = ln.Close(); err != nil {
		return observe.Config{}, err
	}
	d.token, err = auth.Issue("bench-diag")
	digest := sha256.Sum256([]byte(d.token))
	return observe.Config{Listen: d.address, TokenSHA256: digest[:]}, err
}

type timingSeries struct {
	Count int64
	Sum   time.Duration
}

type signals map[string]timingSeries

// Only aggregate the fixed G15 series for this one instance. Successive
// scrapes are taken after draining, never by subtracting quantiles.
func (d diagnostics) read(parent context.Context) (signals, error) {
	ctx, stop := context.WithTimeout(parent, 2*time.Second)
	defer stop()
	req, err := http.NewRequestWithContext(ctx, "GET", "http://"+d.address+"/metrics", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+d.token)
	tr := &http.Transport{DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 8192}
	resp, err := tr.RoundTrip(req)
	if err != nil {
		return nil, errors.New("metrics unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, errors.New("metrics rejected")
	}
	return readSignals(resp.Body)
}

func readSignals(r io.Reader) (signals, error) {
	totals := signals{}
	scan := bufio.NewScanner(io.LimitReader(r, 2<<20))
	for scan.Scan() {
		line := scan.Text()
		series, raw, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		key, labels, ok := strings.Cut(series, "{")
		if !ok {
			continue
		}
		name := strings.TrimSuffix(strings.TrimSuffix(key, "_count"), "_sum")
		switch name {
		case "gw_queue_seconds":
			if !strings.Contains(labels, `stage="admission_and_parse"`) {
				continue
			}
			name = "admission_and_parse"
		case "gw_cancel_seconds":
			if !strings.Contains(labels, `stage="upstream_return"`) {
				continue
			}
			name = "cancel_to_upstream_return"
		case "gw_ledger_seconds":
			if !strings.Contains(labels, `operation="reserve"`) {
				continue
			}
			name = "reserve_transaction"
		case "gw_provider_first_content_seconds", "gw_first_write_seconds", "gw_flush_seconds":
		default:
			continue
		}
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			return nil, errors.New("invalid timing sample")
		}
		s := totals[name]
		if strings.HasSuffix(key, "_count") {
			s.Count += int64(v)
		} else if strings.HasSuffix(key, "_sum") {
			s.Sum += time.Duration(math.Round(v * 1e9))
		}
		totals[name] = s
	}
	return totals, scan.Err()
}

func (s signals) since(prev signals) signals {
	delta := signals{}
	for k, v := range s {
		delta[k] = timingSeries{v.Count - prev[k].Count, v.Sum - prev[k].Sum}
	}
	return delta
}
