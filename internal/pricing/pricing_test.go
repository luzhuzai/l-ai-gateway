package pricing

import (
	"math"
	"math/big"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

func TestTextPrice(t *testing.T) {
	now := time.Unix(100, 0)
	c := domain.Candidate{ContextTokens: 2500, MaxOutputTokens: 500, Price: domain.PriceBook{
		Version: "p", ValidUntil: now.Add(time.Hour), InputPerMillion: 2_000_000_000, OutputPerMillion: 8_000_000_000}}
	if h, err := UpperBound(c, 2000, 500, now); err != nil || h != 8_000_000 {
		t.Fatalf("bound %d: %v", h, err)
	}
	if a, err := Cost(c.Price, domain.Usage{PromptTokens: 1900, CompletionTokens: 200, TotalTokens: 2100}); err != nil || a != 5_400_000 {
		t.Fatalf("actual %d: %v", a, err)
	}
	for _, v := range [][2]int64{{-1, 1}, {1, 0}, {1, 501}, {2001, 500}, {math.MaxInt64, 1}} {
		if _, err := UpperBound(c, v[0], v[1], now); err == nil {
			t.Fatal(v)
		}
	}
	if _, err := UpperBound(c, 1, 1, c.Price.ValidUntil); err == nil {
		t.Fatal("expired book admitted")
	}
	c.RejectReason = domain.UnsupportedCapability
	if _, err := UpperBound(c, 1, 1, now); err == nil {
		t.Fatal("rejected candidate admitted")
	}
}

func TestWideProductsAndRounding(t *testing.T) {
	b := domain.PriceBook{Version: "v", InputPerMillion: math.MaxInt64}
	u := domain.Usage{PromptTokens: 1_000_000, TotalTokens: 1_000_000}
	if cost, err := Cost(b, u); err != nil || cost != math.MaxInt64 {
		t.Fatalf("intermediate overflow %d: %v", cost, err)
	}
	b.Fixed = 1
	if _, err := Cost(b, u); err == nil {
		t.Fatal("final overflow")
	}
	b.Fixed = 0
	u.PromptTokens++
	u.TotalTokens++
	if _, err := Cost(b, u); err == nil {
		t.Fatal("multiplication overflow")
	}
	b = domain.PriceBook{Version: "v", Fixed: 3, InputPerMillion: 1, OutputPerMillion: 1}
	u = domain.Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2}
	if cost, err := Cost(b, u); err != nil || cost != 5 {
		t.Fatalf("per-item ceiling: %d %v", cost, err)
	}
	b.Minimum = 10
	if cost, err := Cost(b, u); err != nil || cost != 10 {
		t.Fatalf("minimum: %d %v", cost, err)
	}
	b.Fixed = -1
	if _, err := Cost(b, u); err == nil {
		t.Fatal("negative fee")
	}
	b.Fixed = 1
	u.TotalTokens = 3
	if _, err := Cost(b, u); err == nil {
		t.Fatal("inconsistent snapshot")
	}
}

func TestCostUSD(t *testing.T) {
	for _, tc := range []struct {
		name                          string
		input, output, fixed, minimum domain.Nanos
		in, out                       int64
		usd                           string
		nanos                         domain.Nanos
	}{
		{"bound", 2_000_000_000, 8_000_000_000, 0, 0, 2000, 500, "0.008000000", 8_000_000},
		{"actual", 2_000_000_000, 8_000_000_000, 0, 0, 1900, 200, "0.005400000", 5_400_000},
		{"tenths", 100_000_000, 200_000_000, 0, 0, 1_000_000, 1_000_000, "0.300000000", 300_000_000},
		{"ceil each dimension", 1, 1, 3, 0, 1, 1, "0.000000005", 5},
		{"minimum", 1, 1, 3, 10, 1, 1, "0.000000010", 10},
		{"max", math.MaxInt64, 0, 0, 0, 1_000_000, 0, "9223372036.854775807", math.MaxInt64},
		{"overflow only at ledger", math.MaxInt64, 0, 1, 0, 1_000_000, 0, "9223372036.854775808", -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			book := domain.PriceBook{Version: "p", InputPerMillion: tc.input, OutputPerMillion: tc.output, Fixed: tc.fixed, Minimum: tc.minimum}
			u := domain.Usage{PromptTokens: tc.in, CompletionTokens: tc.out, TotalTokens: tc.in + tc.out}
			usd, err := CostUSD(book, u)
			if err != nil || usd.StringFixed(9) != tc.usd {
				t.Fatalf("USD %s, want %s: %v", usd, tc.usd, err)
			}
			n, err := Cost(book, u)
			if tc.nanos < 0 {
				if err != ErrOverflow {
					t.Fatalf("want overflow, got %d, %v", n, err)
				}
			} else if err != nil || n != tc.nanos {
				t.Fatalf("nanos %d, want %d: %v", n, tc.nanos, err)
			}
		})
	}
}

// Independent integer oracle at both sides of the storage boundary.
func TestExtremeTariff(t *testing.T) {
	for _, count := range []int64{0, 1, 999_999, 1_000_000, 1_000_001, math.MaxInt64 - 1} {
		for _, rate := range []domain.Nanos{0, 1, 999_999, 1_000_000, 1_000_001, math.MaxInt64} {
			book := domain.PriceBook{Version: "v", InputPerMillion: rate, OutputPerMillion: 1, Fixed: 1}
			u := domain.Usage{PromptTokens: count, CompletionTokens: 1, TotalTokens: count + 1}
			wide := new(big.Int).Mul(big.NewInt(count), big.NewInt(int64(rate)))
			wide.Add(wide, big.NewInt(999_999)).Quo(wide, big.NewInt(1_000_000))
			wide.Add(wide, big.NewInt(2))
			got, err := Cost(book, u)
			if wide.IsInt64() {
				if err != nil || int64(got) != wide.Int64() {
					t.Fatalf("count=%d rate=%d got %d, %v want %s", count, rate, got, err, wide)
				}
			} else if err != ErrOverflow {
				t.Fatalf("count=%d rate=%d missing overflow: %v", count, rate, err)
			}
		}
	}
	if _, err := Cost(domain.PriceBook{}, domain.Usage{}); err != domain.UnsupportedCapability {
		t.Fatal("missing price version accepted")
	}
}
