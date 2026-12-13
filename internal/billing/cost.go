package billing

import (
	"errors"
	"math"

	"relay/internal/domain"
)

const (
	tokensPerMillion   = int64(1_000_000)
	multiplierScalePPM = int64(1_000_000)
)

func Cost(usage domain.Usage, price domain.ModelPrice) (int64, error) {
	if usage.InputTokens < 0 || usage.CachedInputTokens < 0 || usage.OutputTokens < 0 {
		return 0, errors.New("token usage cannot be negative")
	}
	inputRate := price.InputPerMillionMicrousd
	cachedInputRate := price.CachedInputPerMillionMicrousd
	outputRate := price.OutputPerMillionMicrousd
	if price.LongContextThresholdTokens > 0 && usage.InputTokens > price.LongContextThresholdTokens {
		inputRate = price.LongContextInputPerMillionMicrousd
		cachedInputRate = price.LongContextCachedInputPerMillionMicrousd
		outputRate = price.LongContextOutputPerMillionMicrousd
	}
	cached := min(usage.CachedInputTokens, usage.InputTokens)
	regularInput := usage.InputTokens - cached
	inputCost, err := mulDivCeil(regularInput, inputRate, tokensPerMillion)
	if err != nil {
		return 0, err
	}
	cachedCost, err := mulDivCeil(cached, cachedInputRate, tokensPerMillion)
	if err != nil {
		return 0, err
	}
	outputCost, err := mulDivCeil(usage.OutputTokens, outputRate, tokensPerMillion)
	if err != nil {
		return 0, err
	}
	if inputCost > math.MaxInt64-cachedCost || inputCost+cachedCost > math.MaxInt64-outputCost {
		return 0, errors.New("calculated cost overflows int64")
	}
	baseCost := inputCost + cachedCost + outputCost
	multiplier := price.MultiplierPPM
	// Keep in-memory callers created before multiplier support at the historical
	// 1x behavior. Persisted prices always have a positive database value.
	if multiplier == 0 {
		multiplier = multiplierScalePPM
	}
	return mulDivCeil(baseCost, multiplier, multiplierScalePPM)
}

// ImageCost calculates fixed per-image billing. Image generation responses do
// not always include token usage, so image models use their configured unit
// price and apply the same multiplier as token-priced models.
func ImageCost(units int64, price domain.ModelPrice) (int64, error) {
	if units <= 0 {
		return 0, errors.New("image units must be positive")
	}
	if price.ImagePerUnitMicrousd <= 0 {
		return 0, errors.New("image unit price must be positive")
	}
	if units > math.MaxInt64/price.ImagePerUnitMicrousd {
		return 0, errors.New("calculated image cost overflows int64")
	}
	baseCost := units * price.ImagePerUnitMicrousd
	multiplier := price.MultiplierPPM
	if multiplier == 0 {
		multiplier = multiplierScalePPM
	}
	return mulDivCeil(baseCost, multiplier, multiplierScalePPM)
}

func mulDivCeil(a, b, divisor int64) (int64, error) {
	if a == 0 || b == 0 {
		return 0, nil
	}
	if a < 0 || b < 0 || divisor <= 0 {
		return 0, errors.New("invalid monetary calculation")
	}
	if a > math.MaxInt64/b {
		return 0, errors.New("monetary multiplication overflows int64")
	}
	product := a * b
	result := product / divisor
	if product%divisor != 0 {
		result++
	}
	return result, nil
}
