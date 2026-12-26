package app

import (
	"crypto/tls"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"

	"github.com/luzhuzai/l-ai-gateway/internal/access/h3"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
)

// An empty listen address disables UDP. The G08 hook receives neither the
// TCP certificate nor its file paths. Use the same private files and the
// same authority checks without changing the strict M1 configuration file.
func newH3(handler http.Handler, deps Dependencies) (ports.Entrance, error) {
	addr := os.Getenv("GATEWAY_H3_LISTEN")
	if addr == "" {
		return nil, nil
	}
	maxActive, err := strconv.Atoi(os.Getenv("GATEWAY_H3_MAX_ACTIVE"))
	if err != nil || maxActive <= 0 {
		return nil, errors.New("h3: GATEWAY_H3_MAX_ACTIVE must be positive")
	}
	c := Config{
		Authority: deps.Access.Authority,
		CertFile:  os.Getenv("GATEWAY_H3_CERT_FILE"),
		KeyFile:   os.Getenv("GATEWAY_H3_KEY_FILE"),
	}
	cert, err := c.certificate()
	now := deps.Clock.Now()
	if err != nil || now.Before(cert.Leaf.NotBefore) || !now.Before(cert.Leaf.NotAfter) {
		return nil, errors.New("h3: invalid certificate for gateway authority")
	}
	return h3.New(addr, &tls.Config{Certificates: []tls.Certificate{cert}}, guardUpload(handler), maxActive)
}

// LQUIC aborts the read direction at the upload deadline. AfterAbort
// also cancels r.Context, so the common handler can suppress its 504 as
// if the client had disconnected. Don't let HTTP/3 finish with an implicit
// 200. Only the handler goroutine reads the body and commits the response.
func guardUpload(shared http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			shared.ServeHTTP(w, r)
			return
		}
		body := &uploadBody{ReadCloser: r.Body}
		r.Body = body
		reply := &uploadResponse{ResponseWriter: w}
		shared.ServeHTTP(reply, r)
		if !reply.committed && body.timedOut {
			reject(w, domain.DeadlineExceeded)
		}
	})
}

type uploadBody struct {
	io.ReadCloser
	timedOut bool
}

func (b *uploadBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if errors.Is(err, os.ErrDeadlineExceeded) {
		b.timedOut = true
	}
	return n, err
}

type uploadResponse struct {
	http.ResponseWriter
	committed bool
}

func (w *uploadResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *uploadResponse) WriteHeader(status int) {
	if status >= 200 {
		w.committed = true
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *uploadResponse) Write(p []byte) (int, error) {
	w.committed = true
	return w.ResponseWriter.Write(p)
}

func (w *uploadResponse) FlushError() error {
	w.committed = true
	return http.NewResponseController(w.ResponseWriter).Flush()
}
