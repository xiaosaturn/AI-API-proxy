package httpapi

import (
	"testing"

	"relay/internal/domain"
)

func TestNormalizeImageModelPriceSupportsTokenRates(t *testing.T) {
	input := domain.ModelPrice{
		Model: "gpt-image-2", PriceType: "image", ImageSize: "1024x1024", ImageQuality: "medium",
		InputPerMillionMicrousd: 5_000_000, CachedInputPerMillionMicrousd: 1_250_000,
		OutputPerMillionMicrousd: 30_000_000, ImagePerUnitMicrousd: 53_000, MultiplierPPM: 1_000_000,
	}
	actual, code, message := normalizeModelPrice(input)
	if code != "" || message != "" || actual.OutputPerMillionMicrousd != 30_000_000 {
		t.Fatalf("valid GPT Image 2 token price rejected: %+v, %q, %q", actual, code, message)
	}
	input.OutputPerMillionMicrousd = 0
	if _, code, _ := normalizeModelPrice(input); code != "invalid_image_token_price" {
		t.Fatalf("partial image token rates returned code %q", code)
	}
}
