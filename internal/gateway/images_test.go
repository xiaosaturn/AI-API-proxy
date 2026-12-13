package gateway

import (
	"bytes"
	"io"
	"mime"
	"mime/multipart"
	"strings"
	"testing"

	"relay/internal/domain"
	"relay/internal/imagespec"
	"relay/internal/store/postgres"
)

func multipartImageBody(t *testing.T, fields map[string]string) ([]byte, string) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	file, err := writer.CreateFormFile("image", "input.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte("fake-png")); err != nil {
		t.Fatal(err)
	}
	for name, value := range fields {
		if err := writer.WriteField(name, value); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return body.Bytes(), writer.FormDataContentType()
}

func testSingleUsePolicy() *postgres.SingleUseImagePolicy {
	return &postgres.SingleUseImagePolicy{
		State: "unused", Model: postgres.SingleUseImageModel, ImageSize: "1536x1024",
		Quality: "high", ImageCount: 2, OutputFormat: "webp", MaxCostMicrousd: 330_000,
	}
}

func TestNormalizeSingleUseImageGenerationAppliesSKU(t *testing.T) {
	body, envelope, err := normalizeImageGeneration([]byte(`{"prompt":" 土星上的橘猫 "}`), testSingleUsePolicy())
	if err != nil {
		t.Fatal(err)
	}
	if envelope.Model != "gpt-image-2" || envelope.Size != "1536x1024" || envelope.Quality != "high" || envelope.N != 2 || envelope.OutputFormat != "webp" {
		t.Fatalf("unexpected normalized envelope: %+v", envelope)
	}
	for _, field := range []string{`"model":"gpt-image-2"`, `"size":"1536x1024"`, `"quality":"high"`, `"n":2`, `"output_format":"webp"`} {
		if !strings.Contains(string(body), field) {
			t.Fatalf("normalized request is missing %s: %s", field, body)
		}
	}
}

func TestNormalizeSingleUseImageGenerationRejectsSKUExpansion(t *testing.T) {
	for name, body := range map[string]string{
		"model":   `{"model":"gpt-image-1","prompt":"cat"}`,
		"size":    `{"prompt":"cat","size":"1024x1024"}`,
		"quality": `{"prompt":"cat","quality":"medium"}`,
		"count":   `{"prompt":"cat","n":1}`,
		"format":  `{"prompt":"cat","output_format":"png"}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := normalizeImageGeneration([]byte(body), testSingleUsePolicy()); err == nil {
				t.Fatal("expanded SKU was accepted")
			}
		})
	}
}

func TestNormalizeRegularImageGenerationAcceptsArbitraryTargetSize(t *testing.T) {
	body, envelope, err := normalizeImageGeneration([]byte(`{"prompt":"cat","size":"768x1024","quality":"low","n":4,"output_format":"jpeg"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if envelope.N != 4 || envelope.Size != "768x1024" || envelope.BillingSize != "1024x1536" || envelope.UpstreamSize != "768x1024" || envelope.Quality != "low" || envelope.OutputFormat != "jpeg" {
		t.Fatalf("unexpected regular image envelope: %+v", envelope)
	}
	if !strings.Contains(string(body), `"size":"768x1024"`) {
		t.Fatalf("normalized custom request did not use the official-compatible target size: %s", body)
	}
	if _, _, err := normalizeImageGeneration([]byte(`{"prompt":"cat","size":"123x456"}`), nil); err == nil {
		t.Fatal("unsafe custom resolution was accepted")
	}
}

func TestNormalizeRegularImageGenerationMapsAutoToPricedDefaults(t *testing.T) {
	body, envelope, err := normalizeImageGeneration([]byte(`{"prompt":"cat","size":"auto","quality":"auto"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if envelope.Size != "1024x1024" || envelope.BillingSize != "1024x1024" || envelope.UpstreamSize != "1024x1024" || envelope.Quality != "medium" {
		t.Fatalf("unexpected auto defaults: %+v", envelope)
	}
	for _, field := range []string{`"size":"1024x1024"`, `"quality":"medium"`} {
		if !strings.Contains(string(body), field) {
			t.Fatalf("normalized auto request is missing %s: %s", field, body)
		}
	}
}

func TestNormalizeRegularImageGenerationMapsNonOfficialTargetToLegalCanvas(t *testing.T) {
	body, envelope, err := normalizeImageGeneration([]byte(`{"prompt":"公众号封面","size":"912x384","quality":"medium"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if envelope.UpstreamSize == envelope.Size || envelope.UpstreamSize == "" {
		t.Fatalf("expected a mapped official canvas: %+v", envelope)
	}
	if !strings.Contains(string(body), `"size":"`+envelope.UpstreamSize+`"`) {
		t.Fatalf("normalized request did not use mapped canvas %s: %s", envelope.UpstreamSize, body)
	}
}

func TestImageGenerationAndEditAcceptAllCommonTargetSizes(t *testing.T) {
	for _, group := range imagespec.CommonTargetSizeGroups {
		for _, size := range group.Sizes {
			t.Run(group.Name+"/generation/"+size, func(t *testing.T) {
				_, envelope, err := normalizeImageGeneration([]byte(`{"prompt":"catalog test","size":"`+size+`"}`), nil)
				if err != nil || envelope.Size != size || envelope.UpstreamSize != size {
					t.Fatalf("generation preset %s = %+v, %v", size, envelope, err)
				}
			})
			t.Run(group.Name+"/edit/"+size, func(t *testing.T) {
				body, contentType := multipartImageBody(t, map[string]string{"prompt": "catalog test", "size": size})
				envelope, err := parseImageUploadRequest(body, contentType, "/images/edits")
				if err != nil || envelope.Size != size || envelope.UpstreamSize != size {
					t.Fatalf("edit preset %s = %+v, %v", size, envelope, err)
				}
			})
		}
	}
}

func TestImageGenerationAndEditRejectNonMultipleOf16Targets(t *testing.T) {
	for _, size := range []string{"1080x1440", "900x383", "1920x1080"} {
		t.Run("generation/"+size, func(t *testing.T) {
			if _, _, err := normalizeImageGeneration([]byte(`{"prompt":"invalid canvas","size":"`+size+`"}`), nil); err == nil || !strings.Contains(err.Error(), "16") {
				t.Fatalf("generation accepted non-16 target %s: %v", size, err)
			}
		})
		t.Run("edit/"+size, func(t *testing.T) {
			body, contentType := multipartImageBody(t, map[string]string{"prompt": "invalid canvas", "size": size})
			if _, err := parseImageUploadRequest(body, contentType, "/images/edits"); err == nil || !strings.Contains(err.Error(), "16") {
				t.Fatalf("edit accepted non-16 target %s: %v", size, err)
			}
		})
	}
}

func TestValidateImageGenerationResponseRequiresImageButAllowsMissingUsage(t *testing.T) {
	valid := []byte(`{"data":[{"b64_json":"aGVsbG8="}],"usage":{"input_tokens":12,"output_tokens":34}}`)
	usage, usageFound, ok := validateImageGenerationResponse(valid, 1)
	if !ok || !usageFound || usage.InputTokens != 12 || usage.OutputTokens != 34 {
		t.Fatalf("valid image response rejected: %+v, %v", usage, ok)
	}
	usage, usageFound, ok = validateImageGenerationResponse([]byte(`{"data":[{"b64_json":"aGVsbG8="}]}`), 1)
	if !ok || usageFound || usage.InputTokens != 0 || usage.CachedInputTokens != 0 || usage.OutputTokens != 0 {
		t.Fatalf("valid image response without usage was rejected: %+v, %v", usage, ok)
	}
	if _, _, ok := validateImageGenerationResponse([]byte(`{"data":[],"usage":{"input_tokens":1,"output_tokens":1}}`), 1); ok {
		t.Fatal("response without an image was accepted")
	}
}

func TestImageGenerationTokenEstimateAndSettlement(t *testing.T) {
	price := domain.ModelPrice{
		InputPerMillionMicrousd: 5_000_000, CachedInputPerMillionMicrousd: 1_250_000,
		OutputPerMillionMicrousd: 30_000_000, MultiplierPPM: 1_000_000,
	}
	envelope := imageGenerationEnvelope{Prompt: "", UpstreamSize: "1024x1024", Quality: "medium", N: 1}
	estimate, err := estimatedImageGenerationCost(envelope, price)
	if err != nil || estimate != 53_960 {
		t.Fatalf("estimated image cost = %d, %v; want 53960", estimate, err)
	}

	actualUsage := imageUsage{Usage: domain.Usage{InputTokens: 100, OutputTokens: 1756}}
	actual, err := imageGenerationSettlement(false, true, estimate, actualUsage, true, price, 1)
	if err != nil || actual.ImageCostMicrousd != 53_180 || actual.BillingSource != "image_token_usage" {
		t.Fatalf("actual settlement = %+v, %v", actual, err)
	}
	fallback, err := imageGenerationSettlement(false, true, estimate, imageUsage{}, false, price, 1)
	if err != nil || fallback.ImageCostMicrousd != estimate || fallback.BillingSource != "image_token_estimate" {
		t.Fatalf("fallback settlement = %+v, %v", fallback, err)
	}
	fixed, err := imageGenerationSettlement(true, true, 88_000, actualUsage, true, price, 1)
	if err != nil || fixed.ImageCostMicrousd != 88_000 || fixed.BillingSource != "fixed_image" {
		t.Fatalf("single-use settlement = %+v, %v", fixed, err)
	}
}

func TestParseImageEditUpload(t *testing.T) {
	body, contentType := multipartImageBody(t, map[string]string{
		"model": "gpt-image-2", "prompt": "remove the background", "size": "1920x512", "quality": "high", "output_format": "webp", "n": "2",
	})
	envelope, err := parseImageUploadRequest(body, contentType, "/images/edits")
	if err != nil {
		t.Fatal(err)
	}
	if envelope.Model != "gpt-image-2" || envelope.Size != "1920x512" || envelope.BillingSize != "1536x1024" ||
		envelope.UpstreamSize == "" || envelope.Quality != "high" || envelope.OutputFormat != "webp" || envelope.N != 2 {
		t.Fatalf("unexpected edit envelope: %+v", envelope)
	}
	if envelope.UpstreamSize == envelope.Size || !imagespec.ValidOfficialSize(envelope.UpstreamSize) {
		t.Fatalf("custom target was not mapped to a close legal landscape canvas: %+v", envelope)
	}
}

func TestParseImageEditUploadMapsAutoToPricedDefaults(t *testing.T) {
	body, contentType := multipartImageBody(t, map[string]string{
		"model": "gpt-image-2", "prompt": "remove the background", "size": "auto", "quality": "auto",
	})
	envelope, err := parseImageUploadRequest(body, contentType, "/images/edits")
	if err != nil {
		t.Fatal(err)
	}
	if envelope.Size != "1024x1024" || envelope.BillingSize != "1024x1024" || envelope.UpstreamSize != "1024x1024" ||
		envelope.Quality != "medium" || envelope.OutputFormat != "png" {
		t.Fatalf("unexpected edit auto defaults: %+v", envelope)
	}
}

func TestSingleUseImageEditAppliesPaidOrderSpecification(t *testing.T) {
	body, contentType := multipartImageBody(t, map[string]string{
		"prompt": "将商品放入自然场景", "size": "1024x1024", "quality": "low", "output_format": "png", "n": "1",
	})
	envelope, err := parseImageUploadRequest(body, contentType, "/images/edits")
	if err != nil {
		t.Fatal(err)
	}
	envelope, err = applySingleUseImageUploadPolicy(envelope, testSingleUsePolicy())
	if err != nil {
		t.Fatal(err)
	}
	if envelope.Model != "gpt-image-2" || envelope.Size != "1536x1024" || envelope.UpstreamSize != "1536x1024" ||
		envelope.BillingSize != "1536x1024" || envelope.Quality != "high" || envelope.OutputFormat != "webp" || envelope.N != 2 {
		t.Fatalf("single-use edit did not apply paid SKU: %+v", envelope)
	}
}

func TestSingleUseImageEditRejectsInvalidPaidSpecification(t *testing.T) {
	envelope := imageUploadEnvelope{}
	policy := testSingleUsePolicy()
	policy.ImageSize = "1000x1000"
	if _, err := applySingleUseImageUploadPolicy(envelope, policy); err == nil {
		t.Fatal("invalid paid edit size was accepted")
	}
}

func TestParseImageEditUploadAcceptsResolutionAliases(t *testing.T) {
	for alias, expected := range map[string]string{
		"1k": "1024x1024", "2K": "2048x2048", "2k-landscape": "2048x1152",
		"2k-portrait": "1152x2048", "4k": "3840x2160", "4k-portrait": "2160x3840",
	} {
		t.Run(alias, func(t *testing.T) {
			body, contentType := multipartImageBody(t, map[string]string{"prompt": "edit", "size": alias})
			envelope, err := parseImageUploadRequest(body, contentType, "/images/edits")
			if err != nil || envelope.Size != expected || !strings.Contains(envelope.BillingSize, "x") || !strings.Contains(envelope.UpstreamSize, "x") {
				t.Fatalf("alias %q = %+v, %v; want target %s", alias, envelope, err, expected)
			}
		})
	}
}

func TestRewriteMultipartFieldsPreservesImageAndNormalizesOptions(t *testing.T) {
	body, contentType := multipartImageBody(t, map[string]string{
		"prompt": "keep this", "size": "4k", "quality": "auto", "custom": "untouched",
	})
	rewritten, err := rewriteMultipartFields(body, contentType, map[string]string{
		"model": "gpt-image-2", "size": "3840x2160", "quality": "medium", "output_format": "png", "n": "1",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, parameters, err := mime.ParseMediaType(contentType)
	if err != nil {
		t.Fatal(err)
	}
	reader := multipart.NewReader(bytes.NewReader(rewritten), parameters["boundary"])
	fields := map[string]string{}
	var imageData string
	for {
		part, nextErr := reader.NextPart()
		if nextErr == io.EOF {
			break
		}
		if nextErr != nil {
			t.Fatal(nextErr)
		}
		value, readErr := io.ReadAll(part)
		_ = part.Close()
		if readErr != nil {
			t.Fatal(readErr)
		}
		if part.FileName() != "" {
			imageData = string(value)
		} else {
			fields[part.FormName()] = string(value)
		}
	}
	if imageData != "fake-png" || fields["prompt"] != "keep this" || fields["custom"] != "untouched" ||
		fields["model"] != "gpt-image-2" || fields["size"] != "3840x2160" || fields["quality"] != "medium" ||
		fields["output_format"] != "png" || fields["n"] != "1" {
		t.Fatalf("unexpected rewritten multipart: fields=%+v image=%q", fields, imageData)
	}
}

func TestParseImageVariationUploadUsesLegacyBillingQuality(t *testing.T) {
	body, contentType := multipartImageBody(t, map[string]string{"size": "512x512", "n": "1"})
	envelope, err := parseImageUploadRequest(body, contentType, "/images/variations")
	if err != nil {
		t.Fatal(err)
	}
	if envelope.Model != "dall-e-2" || envelope.Size != "512x512" || envelope.Quality != "medium" || envelope.N != 1 {
		t.Fatalf("unexpected variation envelope: %+v", envelope)
	}
}

func TestParseImageUploadRejectsWrongShape(t *testing.T) {
	body, contentType := multipartImageBody(t, map[string]string{"prompt": "edit", "size": "123x456"})
	if _, err := parseImageUploadRequest(body, contentType, "/images/edits"); err == nil {
		t.Fatal("unsupported edit size was accepted")
	}
	body, contentType = multipartImageBody(t, map[string]string{"model": "gpt-image-2"})
	if _, err := parseImageUploadRequest(body, contentType, "/images/variations"); err == nil {
		t.Fatal("unsupported variation model was accepted")
	}
}

func TestMarketplaceImage25KeepsModelAndCanvas(t *testing.T) {
	for _, size := range []string{"1024x1024", "1024x1536", "1536x1024", "2048x1152"} {
		t.Run(size, func(t *testing.T) {
			req := []byte(`{"model":"gpt-image-2.5","prompt":"招聘海报","quality":"medium","size":"` + size + `"}`)
			body, gen, err := normalizeImageGeneration(req, nil)
			if err != nil || gen.Model != "gpt-image-2.5" || gen.UpstreamSize != size || !bytes.Contains(body, []byte(`"model":"gpt-image-2.5"`)) {
				t.Fatalf("generation: %+v %v", gen, err)
			}
			form, ct := multipartImageBody(t, map[string]string{"prompt": "edit", "model": "gpt-image-2.5", "quality": "medium", "size": size})
			edit, err := parseImageUploadRequest(form, ct, "/images/edits")
			if err != nil || edit.Model != gen.Model || edit.UpstreamSize != size || edit.BillingSize != gen.BillingSize {
				t.Fatalf("edit: %+v %v", edit, err)
			}
		})
	}
	if _, _, err := normalizeImageGeneration([]byte(`{"model":"gpt-image-2.5","prompt":"poster"}`), testSingleUsePolicy()); err == nil {
		t.Fatal("a key restricted to gpt-image-2 must not allow 2.5")
	}
	if _, _, err := normalizeImageGeneration([]byte(`{"model":"gpt-image-2.5-unknown","prompt":"poster"}`), nil); err == nil {
		t.Fatal("unknown model accepted")
	}
}

func TestImage25BillingDetails(t *testing.T) {
	price := domain.ModelPrice{Model: imagespec.Model25, InputPerMillionMicrousd: 5_000_000, CachedInputPerMillionMicrousd: 1_250_000, OutputPerMillionMicrousd: 30_000_000, MultiplierPPM: 500_000}
	for _, tc := range []struct {
		name, details, source string
		want                  int64
	}{
		{"text and image", `{"image_tokens":8,"text_tokens":3,"cached_tokens":2}`, "image_token_usage", 70},
		{"image count only", `{"image_tokens":8}`, "image_token_usage", 70},
		{"text count only", `{"text_tokens":3}`, "image_token_usage", 70},
		{"no discount on direct generation", `{"cached_tokens":10}`, "image_token_usage", 58},
		{"conflicting split", `{"image_tokens":9,"text_tokens":3}`, "image_token_estimate", 6585},
		{"negative count", `{"image_tokens":-1}`, "image_token_estimate", 6585},
		{"excess count", `{"image_tokens":12}`, "image_token_estimate", 6585},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(`{"data":[{"b64_json":"aGVsbG8="}],"usage":{"input_tokens":11,"output_tokens":2,"input_tokens_details":` + tc.details + `}}`)
			usage, found, ok := validateImageGenerationResponse(body, 1)
			if !ok || !found {
				t.Fatal("missing usage")
			}
			settled, err := imageGenerationSettlement(false, true, 6585, usage, found, price, 1)
			if err != nil || settled.BillingSource != tc.source || settled.ImageCostMicrousd != tc.want {
				t.Fatalf("%+v, %v", settled, err)
			}
		})
	}
}
