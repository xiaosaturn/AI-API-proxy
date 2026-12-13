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
	return tokenCost(usage.InputTokens-cached, inputRate, cached, cachedInputRate, usage.OutputTokens, outputRate, price.MultiplierPPM)
}

// Image25Cost splits the direct Images API input into text and reference images.
// Unlike Responses, direct Images requests have no cached-input discount.
// Apply the account multiplier once, after summing all three components.
func Image25Cost(usage domain.Usage, imageTokens int64, price domain.ModelPrice) (int64, error) {
	const imageInputRate = 8_000_000 // micro-USD per million image input tokens
	if imageTokens < 0 || imageTokens > usage.InputTokens || usage.OutputTokens < 0 {
		return 0, errors.New("invalid image token usage")
	}
	return tokenCost(usage.InputTokens-imageTokens, price.InputPerMillionMicrousd, imageTokens, imageInputRate,
		usage.OutputTokens, price.OutputPerMillionMicrousd, price.MultiplierPPM)
}

func tokenCost(input, inputRate, secondary, secondaryRate, output, outputRate, multiplier int64) (int64, error) {
	inputCost, err := mulDivCeil(input, inputRate, tokensPerMillion)
	if err != nil {
		return 0, err
	}
	secondaryCost, err := mulDivCeil(secondary, secondaryRate, tokensPerMillion)
	if err != nil {
		return 0, err
	}
	outputCost, err := mulDivCeil(output, outputRate, tokensPerMillion)
	if err != nil {
		return 0, err
	}
	if inputCost > math.MaxInt64-secondaryCost || inputCost+secondaryCost > math.MaxInt64-outputCost {
		return 0, errors.New("calculated cost overflows int64")
	}
	baseCost := inputCost + secondaryCost + outputCost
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
