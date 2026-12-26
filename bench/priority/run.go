package main

import (
	"context"
	"crypto/tls"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	lquic "github.com/luzhuzai/LQUIC"
	"github.com/luzhuzai/LQUIC/http3"
	"github.com/luzhuzai/l-ai-gateway/internal/access/h3"
)

func run(parent context.Context, m mode) (row sample, err error) {
	row.Mode = m
	if err := parent.Err(); err != nil {
		return row, err
	}
	ctx, stop := context.WithTimeout(parent, 15*time.Second)
	defer stop()
	ctx, fail := context.WithCancelCause(ctx)
	defer fail(nil)
	f := &fixture{mode: m, ready: make(chan struct{}), release: make(chan struct{}), fail: fail}
	pair, roots, err := certificate()
	if err != nil {
		return row, err
	}
	s, err := h3.New("127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{pair}}, f, 8)
	if err != nil {
		return row, err
	}
	authority := s.Addr().String()
	token, err := f.setup(authority)
	if err != nil {
		return row, errors.Join(err, s.Shutdown(ctx))
	}
	serve, halt := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Serve(serve) }()
	var handshakes atomic.Int32
	cfg := &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13, VerifyConnection: func(cs tls.ConnectionState) error {
		if cs.NegotiatedProtocol != "h3" {
			return errors.New("bad ALPN")
		}
		handshakes.Add(1)
		return nil
	}}
	tr := http3.NewTransport(cfg, &lquic.QUICConfig{HandshakeTimeout: 3 * time.Second})
	tr.QPACK = &http3.QPACKConfig{MaxFieldSectionSize: 32 << 10, NeverIndex: []string{"authorization", "idempotency-key"}}
	c := client{tr, "https://" + authority, token}
	// The public priority update function has no context parameter. Only
	// cancellation of the entire trial interrupts its private transport.
	closed := make(chan error, 1)
	unwatch := context.AfterFunc(ctx, func() { closed <- tr.Close() })
	defer func() {
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if unwatch() {
			closed <- tr.Close()
		}
		err = errors.Join(err, <-closed, s.Shutdown(shutdown))
		halt()
		select {
		case serveErr := <-done:
			err = errors.Join(err, serveErr)
		case <-shutdown.Done():
			err = errors.Join(err, shutdown.Err())
		}
		row.Handshakes = handshakes.Load()
		f.mu.Lock()
		row.SSE.Hint, row.Download.Hint, row.ProbeHint = f.chatHint, f.downloadHint, f.probeHint
		row.Active, row.Dispatched, row.Batch = f.active, f.dispatched, f.batch
		f.mu.Unlock()
		err = errors.Join(err, context.Cause(ctx))
		if err == nil {
			err = row.validate()
		}
	}()
	if status, e := c.status(c.request(ctx, "/warm", "")); e != nil || status != http.StatusNoContent {
		return row, errors.New("H3 warmup failed")
	}
	row.ALPN = "h3"
	before, err := processCPU()
	if err != nil {
		return row, err
	}
	err = c.mix(ctx, f, &row)
	after, cpuErr := processCPU()
	row.CPU = after - before
	return row, errors.Join(err, cpuErr)
}

func (c client) mix(ctx context.Context, f *fixture, row *sample) error {
	chat := c.request(ctx, chatPath, "chat")
	file := c.request(ctx, "/download", "")
	if row.Mode.Priority {
		http3.SetRequestPriority(chat.Header, 1, false)
		http3.SetRequestPriority(file.Header, 6, false)
	}
	var update func(http3.Priority) error
	if row.Mode.Claim {
		file, update = http3.WithPriorityUpdates(file)
	}
	var wg sync.WaitGroup
	launch := func(r *http.Request, flow *flow) {
		wg.Go(func() {
			if err := c.receive(r, flow); err != nil {
				f.fail(err)
			}
		})
	}
	launch(chat, &row.SSE)
	launch(file, &row.Download)
	for range 2 {
		select {
		case <-f.ready:
		case <-ctx.Done():
			wg.Wait()
			return context.Cause(ctx)
		}
	}
	if row.Mode.Claim {
		// The update is sent on the active download. Successful submission
		// gives no evidence of which priority the peer ultimately applied.
		if err := update(http3.Priority{Urgency: 0}); err != nil {
			f.fail(err)
		} else {
			row.UpdateSent = true
			probe := c.request(ctx, chatPath, "overflow")
			http3.SetRequestPriority(probe.Header, 0, false)
			status, err := c.status(probe)
			row.ProbeStatus = status
			if err != nil || status != 429 {
				f.fail(errors.New("expected a quota rejection"))
			}
		}
	}
	f.start = time.Now()
	close(f.release)
	wg.Wait()
	if err := context.Cause(ctx); err != nil {
		return err
	}
	a, b := row.SSE, row.Download
	// Compare each complete parsed event to its scheduled source time.
	// A lower adjacent gap alone can conceal added batching latency.
	for i, at := range a.parsed {
		lag := at.Sub(planned(f.start, i))
		row.MeanEventLag += lag
		row.MaxEventLag = max(row.MaxEventLag, lag)
	}
	row.MeanEventLag /= events
	first, last := a.start.Add(a.First), a.last
	if t := b.start.Add(b.First); t.After(first) {
		first = t
	}
	if b.last.Before(last) {
		last = b.last
	}
	row.Overlap = max(0, last.Sub(first))
	return nil
}

func (r sample) validate() error {
	if r.ALPN != "h3" || r.Handshakes != 1 || r.Overlap <= 0 || r.Dispatched != 1 || r.Active != 0 || r.CPU <= 0 ||
		!r.SSE.Complete || !r.Download.Complete || r.SSE.Units != events || r.Download.Units != blocks {
		return errors.New("missing concurrent H3 delivery or drain evidence")
	}
	hi, lo := "", ""
	if r.Mode.Priority {
		hi, lo = "u=1", "u=6"
	}
	if r.SSE.Hint != hi || r.Download.Hint != lo {
		return errors.New("priority hints not observed as configured")
	}
	if r.Mode.Claim && (!r.UpdateSent || r.ProbeStatus != 429 || r.ProbeHint != "u=0") {
		return errors.New("missing quota evidence")
	}
	if !r.Mode.Claim && (r.ProbeHint != "" || r.UpdateSent || r.ProbeStatus != 0) {
		return errors.New("unexpected priority probe")
	}
	if r.Mode.Aggregate {
		if r.Batch.PeakBytes == 0 || r.Batch.Flushes >= events+3 {
			return errors.New("aggregation not observed")
		}
	} else if r.Batch.PeakBytes != 0 || r.Batch.Flushes != events+3 {
		return errors.New("baseline did not flush each event")
	}
	return nil
}
