package billing

import (
	"math"
	"testing"

	"relay/internal/domain"
)

func TestCostSeparatesCachedInputAndRoundsUp(t *testing.T) {
	price := domain.ModelPrice{
		InputPerMillionMicrousd:       2_000_000,
		CachedInputPerMillionMicrousd: 500_000,
		OutputPerMillionMicrousd:      8_000_000,
	}
	cost, err := Cost(domain.Usage{InputTokens: 1_000, CachedInputTokens: 250, OutputTokens: 100}, price)
	if err != nil {
		t.Fatal(err)
	}
	// 750 * $2/M + 250 * $0.50/M + 100 * $8/M = 2425 microusd.
	if cost != 2_425 {
		t.Fatalf("got %d, want 2425", cost)
	}
	cost, err = Cost(domain.Usage{InputTokens: 1}, domain.ModelPrice{InputPerMillionMicrousd: 1})
	if err != nil || cost != 1 {
		t.Fatalf("smallest non-zero amount must round up: got %d, err %v", cost, err)
	}
}

func TestCostAppliesMultiplierAfterTokenPricing(t *testing.T) {
	price := domain.ModelPrice{
		InputPerMillionMicrousd:  5_000_000,
		OutputPerMillionMicrousd: 15_000_000,
		MultiplierPPM:            500_000,
	}
	cost, err := Cost(domain.Usage{InputTokens: 1_000, OutputTokens: 200}, price)
	if err != nil {
		t.Fatal(err)
	}
	// ($0.005 input + $0.003 output) * 0.5 = $0.004.
	if cost != 4_000 {
		t.Fatalf("got %d, want 4000", cost)
	}
}

func TestCostUsesLongContextTierForWholeRequest(t *testing.T) {
	price := domain.ModelPrice{
		InputPerMillionMicrousd:                  4_000_000,
		CachedInputPerMillionMicrousd:            400_000,
		OutputPerMillionMicrousd:                 20_000_000,
		LongContextThresholdTokens:               272_000,
		LongContextInputPerMillionMicrousd:       8_000_000,
		LongContextCachedInputPerMillionMicrousd: 800_000,
		LongContextOutputPerMillionMicrousd:      30_000_000,
	}
	shortCost, err := Cost(domain.Usage{InputTokens: 272_000, OutputTokens: 1_000}, price)
	if err != nil {
		t.Fatal(err)
	}
	if shortCost != 1_108_000 {
		t.Fatalf("threshold request used wrong tier: got %d, want 1108000", shortCost)
	}
	longCost, err := Cost(domain.Usage{InputTokens: 272_001, OutputTokens: 1_000}, price)
	if err != nil {
		t.Fatal(err)
	}
	if longCost != 2_206_008 {
		t.Fatalf("long request used wrong tier: got %d, want 2206008", longCost)
	}
}

func TestCostBoundsAndOverflow(t *testing.T) {
	if _, err := Cost(domain.Usage{InputTokens: -1}, domain.ModelPrice{}); err == nil {
		t.Fatal("negative token count was accepted")
	}
	cost, err := Cost(domain.Usage{InputTokens: 10, CachedInputTokens: 20}, domain.ModelPrice{CachedInputPerMillionMicrousd: 1_000_000})
	if err != nil || cost != 10 {
		t.Fatalf("cached tokens should be capped at input tokens: got %d, err %v", cost, err)
	}
	if _, err := mulDivCeil(math.MaxInt64, 2, 1_000_000); err == nil {
		t.Fatal("overflow was not rejected")
	}
	if _, err := Cost(domain.Usage{InputTokens: 1}, domain.ModelPrice{InputPerMillionMicrousd: 1_000_000, MultiplierPPM: -1}); err == nil {
		t.Fatal("negative multiplier was accepted")
	}
	result, err := mulDivCeil(math.MaxInt64, 1, math.MaxInt64)
	if err != nil || result != 1 {
		t.Fatalf("safe max-int calculation failed: got %d, err %v", result, err)
	}
}

func TestImageCostUsesConfiguredUnitPriceAndMultiplier(t *testing.T) {
	price := domain.ModelPrice{ImagePerUnitMicrousd: 40_000, MultiplierPPM: 500_000}
	cost, err := ImageCost(2, price)
	if err != nil || cost != 40_000 {
		t.Fatalf("got %d, want 40000, err %v", cost, err)
	}

	if _, err := ImageCost(0, price); err == nil {
		t.Fatal("zero image count was accepted")
	}
	if _, err := ImageCost(1, domain.ModelPrice{}); err == nil {
		t.Fatal("zero image unit price was accepted")
	}
	if _, err := ImageCost(math.MaxInt64, price); err == nil {
		t.Fatal("image price overflow was not rejected")
	}
}
