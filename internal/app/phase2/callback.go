package phase2

import (
	"context"
	"crypto/sha256"
	"io"
	"net/http"
	"regexp"
	"time"
)

type Merchant struct{ Environment, Channel, Ref, App string }
type Notice struct {
	Merchant                                         Merchant
	EventID, TradeNo, TransactionID, Currency, State string
	AmountMinor                                      int64
}
type Verifier interface {
	Verify(context.Context, Merchant, http.Header, []byte) (Notice, error)
	Acknowledge(http.ResponseWriter)
}
type Inbox interface {
	// Store must commit, deduplicate and isolate conflicting facts before returning nil.
	Store(context.Context, Notice, [32]byte) error
}
type Channel struct {
	Merchant Merchant
	Verifier Verifier
}

var merchantRef = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

// Callbacks is an independent listener. The channel adapter owns the native
// signature/decryption and response format. No generic JSON transformation.
func Callbacks(channels []Channel, inbox Inbox, maxBytes int64) (http.Handler, error) {
	if len(channels) == 0 || inbox == nil || maxBytes < 1 || maxBytes > 1<<20 {
		return nil, ErrConfiguration
	}
	mux := http.NewServeMux()
	seen := map[string]bool{}
	for _, ch := range channels {
		m := ch.Merchant
		path := "/callbacks/v1/payments/" + m.Channel + "/" + m.Ref
		if seen[path] || ch.Verifier == nil || m.App == "" || !merchantRef.MatchString(m.Ref) ||
			(m.Environment != "sandbox" && m.Environment != "production") ||
			(m.Channel != "alipay" && m.Channel != "wechat" && m.Channel != "card") {
			return nil, ErrConfiguration
		}
		seen[path] = true
		mux.HandleFunc("POST "+path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			if r.URL.EscapedPath() != path || r.URL.RawQuery != "" {
				w.WriteHeader(400)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			deadline, _ := ctx.Deadline()
			_ = http.NewResponseController(w).SetReadDeadline(deadline)
			stop := context.AfterFunc(ctx, func() { _ = r.Body.Close() })
			defer stop()
			raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBytes))
			if err != nil || len(raw) == 0 {
				w.WriteHeader(400)
				return
			}
			digest := sha256.Sum256(raw)
			n, err := ch.Verifier.Verify(ctx, m, r.Header.Clone(), raw)
			if err != nil || ctx.Err() != nil || n.Merchant != m || n.TradeNo == "" || n.TransactionID == "" || n.AmountMinor <= 0 || n.Currency != "CNY" || n.State == "" {
				w.WriteHeader(400)
				return
			}
			if inbox.Store(ctx, n, digest) != nil || ctx.Err() != nil {
				w.WriteHeader(503)
				return
			}
			ch.Verifier.Acknowledge(w)
		})
	}
	return mux, nil
}
