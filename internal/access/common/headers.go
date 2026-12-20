package common

import (
	"mime"
	"net/http"
	"net/netip"
	"regexp"
	"strconv"
	"strings"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
)

const (
	chatPath    = "/v1/chat/completions"
	requestPath = "/gw/v1/requests/"
	maxBody     = 1 << 20
)

var idempotency = regexp.MustCompile(`^[A-Za-z0-9._~-]{1,128}$`)

// Select singletons explicitly. No client identity, routing, retry, timeout,
// cookie or forwarding headers are copied to the application.
func headers(r *http.Request) (http.Header, bool) {
	h := make(http.Header)
	for raw, values := range r.Header {
		name := http.CanonicalHeaderKey(raw)
		switch name {
		case "Authorization", "Content-Type", "Content-Length", "Idempotency-Key", "Origin",
			"X-Task-Id", "X-Step-Id", "X-Forwarded-For":
			if len(values) != 1 || h[name] != nil || values[0] == "" {
				return nil, false
			}
			h[name] = values
		case "Host", "Content-Encoding", "Transfer-Encoding", "Trailer":
			return nil, false
		}
	}
	if len(r.Trailer) != 0 {
		return nil, false
	}
	if length := h.Get("Content-Length"); length != "" &&
		(length != strconv.FormatInt(r.ContentLength, 10) || r.ContentLength < 0 || len(r.TransferEncoding) > 0) {
		return nil, false
	}
	return h, true
}

func validJSONType(s string) bool {
	// Only one optional charset is supported. ParseMediaType coalesces
	// duplicates and can drop or replace parameters via MIME continuations.
	if strings.Count(s, ";") > 1 || strings.Contains(s, "*") {
		return false
	}
	typ, params, err := mime.ParseMediaType(s)
	return err == nil && typ == "application/json" &&
		(len(params) == 0 || (len(params) == 1 && strings.EqualFold(params["charset"], "utf-8")))
}

func association(h http.Header) (domain.TaskRef, bool) {
	task, step := h.Get("X-Task-Id"), h.Get("X-Step-Id")
	if task == "" && step == "" {
		return domain.TaskRef{}, true
	}
	ref := domain.TaskRef{Task: domain.TaskID(identity.UUID(task)), Step: domain.StepID(identity.UUID(step))}
	return ref, ref.Task != "" && ref.Step != ""
}

func (g *gateway) trusted(ip netip.Addr) bool {
	for _, p := range g.proxies {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// Only a trusted direct peer can vouch for the last hop. Stop at the first
// untrusted hop even if it supplied additional entries to its left.
func (g *gateway) source(remote, forwarded string) (netip.Addr, bool) {
	peer, err := netip.ParseAddrPort(remote)
	if err != nil {
		return netip.Addr{}, false
	}
	ip := peer.Addr().Unmap()
	if forwarded == "" || !g.trusted(ip) {
		return ip, true
	}
	for {
		i := strings.LastIndexByte(forwarded, ',')
		next, err := netip.ParseAddr(strings.TrimSpace(forwarded[i+1:]))
		if err != nil || next.Zone() != "" {
			return netip.Addr{}, false
		}
		ip = next.Unmap()
		if i < 0 || !g.trusted(ip) {
			return ip, true
		}
		forwarded = forwarded[:i]
	}
}
