// Package pricing implements the two disjoint text dimensions of the v1 tariff.
package pricing

import (
	"errors"
	"time"

	"github.com/shopspring/decimal"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

var ErrOverflow = errors.New("price exceeds int64 nanos")

// UpperBound takes the fully templated worst-case input (including uncached
// tokens) and the output cap actually enforced by the provider. The engine
// passes the result as Reservation.ReservedNanos for this candidate only.
func UpperBound(c domain.Candidate, inputMax, outputCap int64, now time.Time) (domain.Nanos, error) {
	if c.RejectReason != "" || now.IsZero() || !c.Price.ValidUntil.After(now) ||
		inputMax <= 0 || outputCap <= 0 || outputCap > c.MaxOutputTokens ||
		c.ContextTokens < outputCap || inputMax > c.ContextTokens-outputCap {
		return 0, domain.UnsupportedCapability
	}
	return Cost(c.Price, domain.Usage{PromptTokens: inputMax, CompletionTokens: outputCap, TotalTokens: inputMax + outputCap})
}

const usdScale = 9

// Cost is the compatibility boundary for reservations and ledger postings.
// CostUSD has already rounded every item to an integral number of nanos.
func Cost(b domain.PriceBook, u domain.Usage) (domain.Nanos, error) {
	usd, err := CostUSD(b, u)
	if err != nil {
		return 0, err
	}
	nanos := usd.Shift(usdScale).BigInt()
	if !nanos.IsInt64() {
		return 0, ErrOverflow
	}
	return domain.Nanos(nanos.Int64()), nil
}

// CostUSD prices a cumulative snapshot in arbitrary-precision decimal USD.
// Convert the pinned price book exactly, including for settlement after expiry.
func CostUSD(b domain.PriceBook, u domain.Usage) (decimal.Decimal, error) {
	if b.Version == "" || b.InputPerMillion < 0 || b.OutputPerMillion < 0 || b.Fixed < 0 || b.Minimum < 0 {
		return decimal.Zero, domain.UnsupportedCapability
	}
	if u.PromptTokens < 0 || u.CompletionTokens < 0 || u.TotalTokens < u.PromptTokens ||
		u.TotalTokens-u.PromptTokens != u.CompletionTokens {
		return decimal.Zero, domain.ErrInvalidEvidence
	}
	usd := func(n domain.Nanos) decimal.Decimal { return decimal.New(int64(n), -usdScale) }
	item := func(tokens int64, rate domain.Nanos) decimal.Decimal {
		// Scale the token count by 10^-6 exactly. Round each dimension
		// separately, before adding the fixed fee and applying the minimum.
		millions := decimal.New(tokens, -6)
		return usd(rate).Mul(millions).RoundCeil(usdScale)
	}
	total := item(u.PromptTokens, b.InputPerMillion).
		Add(item(u.CompletionTokens, b.OutputPerMillion)).
		Add(usd(b.Fixed))
	return decimal.Max(total, usd(b.Minimum)), nil
}
