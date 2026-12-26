package sdk_test

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/luzhuzai/l-ai-gateway/sdk/go"
)

// A real REFUSED_STREAM is retryable by net/http's pooled transport even
// when a bodyless cancellation has no GetBody. Count HEADERS on the wire,
// including attempts that never reach an HTTP handler.
func TestH2RefusedStreamNoReplay(t *testing.T) {
	var streams atomic.Int32
	s := httptest.NewUnstartedServer(http.NotFoundHandler())
	s.EnableHTTP2 = true
	s.Config.TLSNextProto = map[string]func(*http.Server, *tls.Conn, http.Handler){
		"h2": func(_ *http.Server, conn *tls.Conn, _ http.Handler) {
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
			if _, err := io.CopyN(io.Discard, conn, 24); err != nil {
				return
			} // client preface
			if _, err := conn.Write([]byte{0, 0, 0, 4, 0, 0, 0, 0, 0}); err != nil {
				return
			} // SETTINGS
			for {
				var h [9]byte
				if _, err := io.ReadFull(conn, h[:]); err != nil {
					return
				}
				length := int64(binary.BigEndian.Uint32(h[:4]) >> 8)
				if _, err := io.CopyN(io.Discard, conn, length); err != nil {
					return
				}
				kind, flags := h[3], h[4]
				if kind == 1 {
					streams.Add(1)
				}
				if (kind == 1 || kind == 0) && flags&1 != 0 {
					rst := []byte{0, 0, 4, 3, 0, 0, 0, 0, 0, 0, 0, 0, 7}
					copy(rst[5:9], h[5:9])
					if _, err := conn.Write(rst); err != nil {
						return
					}
				}
			}
		},
	}
	s.StartTLS()
	t.Cleanup(s.Close)
	roots := x509.NewCertPool()
	roots.AddCert(s.Certificate())
	c := client(t, sdk.Config{BaseURL: s.URL, Token: "fixture", RootCAs: roots, Timeout: 2 * time.Second})
	cancel, err := c.PrepareCancel(taskID)
	check(t, err)
	chat, err := c.PrepareChat(taskID, stepID, input())
	check(t, err)
	for i, op := range []*sdk.Operation{cancel, chat} {
		got, err := op.Do(t.Context())
		if !errors.Is(err, sdk.ErrUnknownID) || !errors.Is(err, sdk.ErrTransport) || got.Fallback || got.HTTPStatus != 0 || int(streams.Load()) != i+1 {
			t.Fatalf("streams=%d err=%v audit=%+v", streams.Load(), err, got.Audit)
		}
	}
}
