package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/luzhuzai/LQUIC/http3"
	"github.com/luzhuzai/l-ai-gateway/internal/access/common"
	"github.com/luzhuzai/l-ai-gateway/internal/auth"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/stream"
	"github.com/luzhuzai/l-ai-gateway/internal/stream/experiment"
)

const chatPath = "/v1/chat/completions"

func certificate() (tls.Certificate, *x509.CertPool, error) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, pub, key)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, roots, nil
}

type fixture struct {
	mode                              mode
	business                          http.Handler
	ready, release                    chan struct{}
	start                             time.Time // published by closing release
	fail                              context.CancelCauseFunc
	mu                                sync.Mutex
	active, dispatched                int32
	chatHint, downloadHint, probeHint string
	batch                             experiment.Stats
}

func (f *fixture) setup(authority string) (string, error) {
	token, err := auth.Issue("priority")
	if err != nil {
		return "", err
	}
	keys, err := auth.NewStore([]auth.Key{{
		Prefix: "priority", Digest: sha256.Sum256([]byte(token)), ExpiresAt: time.Now().Add(time.Hour),
		Principal: domain.Principal{Tenant: "00000000-0000-4000-8000-000000000001", Project: "00000000-0000-4000-8000-000000000002", ID: "00000000-0000-4000-8000-000000000003"},
		Models:    []string{"chat-standard"}, MaxCompletionTokens: events,
	}})
	if err != nil {
		return "", err
	}
	limits := common.DefaultLimits()
	limits.MaxActive, limits.MaxWaiting = 1, 0
	key := make([]byte, 32)
	rand.Read(key)
	f.business, err = common.NewHandler(common.Config{Authority: authority, Keys: keys, HMACKey: key, Limits: limits}, http.HandlerFunc(f.chat))
	return token, err
}

// Record only the parsed urgency at the transport boundary. No scheduling
// field is supplied to the business handler or used to grant a slot.
func (f *fixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.ProtoMajor != 3 || r.TLS == nil || r.TLS.NegotiatedProtocol != "h3" {
		f.fail(errors.New("expected negotiated h3"))
		return
	}
	var hint string
	if v := r.Header.Values("Priority"); len(v) != 0 {
		hint = fmt.Sprintf("u=%d", http3.ParsePriority(v).Urgency)
	}
	f.mu.Lock()
	f.active++
	switch r.URL.Path {
	case chatPath:
		if f.dispatched == 0 {
			f.chatHint = hint
		} else {
			f.probeHint = hint
		}
	case "/download":
		f.downloadHint = hint
	}
	f.mu.Unlock()
	defer func() { f.mu.Lock(); f.active--; f.mu.Unlock() }()
	switch r.URL.Path {
	case "/warm":
		w.WriteHeader(http.StatusNoContent)
	case "/download":
		if f.join(r.Context()) {
			f.download(w, r)
		}
	case chatPath:
		f.business.ServeHTTP(w, r)
	default:
		http.NotFound(w, r)
	}
}

// No data before both handlers have reached this barrier. The quota probe
// must complete while the authenticated chat holds its slot.
func (f *fixture) join(ctx context.Context) bool {
	select {
	case f.ready <- struct{}{}:
	case <-ctx.Done():
		return false
	}
	select {
	case <-f.release:
		return true
	case <-ctx.Done():
		return false
	}
}

func (f *fixture) chat(w http.ResponseWriter, r *http.Request) {
	in, ok := common.Chat(r.Context())
	f.mu.Lock()
	f.dispatched++
	count := f.dispatched
	f.mu.Unlock()
	if !ok || !in.Required.Stream || !common.Authorized(r.Context()) || len(r.Header) != 0 || count != 1 {
		f.fail(errors.New("unexpected chat dispatch"))
		return
	}
	if !f.join(r.Context()) {
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	out := make(chan domain.Event)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer close(out)
		produce(ctx, f.start, out)
	}()
	budget := stream.NewBudget(1 << 20)
	cfg := stream.Config{RequestID: in.Request.ID, Model: in.Model, Stream: true, Cancel: cancel, Budget: budget}
	stats, err := experiment.Relay(r.Context(), w, cfg, out, f.mode.Aggregate)
	cancel()
	<-done
	if err != nil || budget.Charged() != 0 || budget.Used() != 0 {
		f.fail(errors.New("SSE write or drain failed"))
	}
	f.mu.Lock()
	f.batch = stats
	f.mu.Unlock()
}

func content(i int) string { return fmt.Sprintf("synthetic-%04d-界", i) }

func planned(start time.Time, i int) time.Time {
	return start.Add(time.Duration(i/burst) * period)
}

func produce(ctx context.Context, start time.Time, out chan<- domain.Event) {
	send := func(e domain.Event) bool {
		select {
		case out <- e:
			return true
		case <-ctx.Done():
			return false
		}
	}
	for i := range events {
		if i > 0 && i%burst == 0 {
			// Fixed planned offsets, independent of the prior batch's cost.
			timer := time.NewTimer(time.Until(planned(start, i)))
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				return
			}
		}
		if !send(domain.Event{Kind: domain.TextDelta, Text: content(i)}) {
			return
		}
	}
	if send(domain.Event{Kind: domain.Finish, FinishReason: domain.Stop}) &&
		send(domain.Event{Kind: domain.UsageEvent, Usage: domain.Usage{CompletionTokens: events, TotalTokens: events}}) {
		send(domain.Event{Kind: domain.End})
	}
}

func (f *fixture) download(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/octet-stream")
	rc := http.NewResponseController(w)
	var buf [blockSize]byte
	for i := range blocks {
		binary.BigEndian.PutUint32(buf[:], uint32(i))
		if r.Context().Err() != nil || rc.SetWriteDeadline(time.Now().Add(5*time.Second)) != nil {
			f.fail(errors.New("download cancelled or deadline unavailable"))
			return
		}
		if n, err := w.Write(buf[:]); err != nil || n != len(buf) || rc.Flush() != nil {
			f.fail(errors.New("download write failed"))
			return
		}
	}
}
