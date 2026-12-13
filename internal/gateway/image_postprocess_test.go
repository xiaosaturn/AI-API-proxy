package gateway

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"

	"relay/internal/imagespec"
)

type recordingImagePublisher struct {
	contents     [][]byte
	contentTypes []string
	extensions   []string
}

func (p *recordingImagePublisher) Publish(_ context.Context, data []byte, contentType, extension string) (string, error) {
	p.contents = append(p.contents, append([]byte(nil), data...))
	p.contentTypes = append(p.contentTypes, contentType)
	p.extensions = append(p.extensions, extension)
	return "https://image.xiaosaturn.com/test/image-" + extension + "." + extension, nil
}

func testSourcePNG(t *testing.T, width, height int) []byte {
	t.Helper()
	source := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			source.SetNRGBA(x, y, color.NRGBA{R: uint8(x % 251), G: uint8(y % 251), B: 180, A: 255})
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, source); err != nil {
		t.Fatal(err)
	}
	return encoded.Bytes()
}

func testSourceJPEG(t *testing.T, width, height int) []byte {
	t.Helper()
	source := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			source.SetRGBA(x, y, color.RGBA{R: uint8(x % 251), G: uint8(y % 251), B: 180, A: 255})
		}
	}
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, source, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	return encoded.Bytes()
}

func TestResizeAndEncodeImageProducesExactDimensions(t *testing.T) {
	source := testSourcePNG(t, 300, 400)
	target := imagespec.Dimensions{Width: 768, Height: 1024}
	for _, outputFormat := range []string{"png", "jpeg", "webp"} {
		t.Run(outputFormat, func(t *testing.T) {
			processed, err := resizeAndEncodeImage(source, target, outputFormat, "medium")
			if err != nil {
				t.Fatal(err)
			}
			configuration, actualFormat, err := image.DecodeConfig(bytes.NewReader(processed))
			if err != nil {
				t.Fatal(err)
			}
			if configuration.Width != target.Width || configuration.Height != target.Height || actualFormat != outputFormat {
				t.Fatalf("unexpected output: %dx%d %s", configuration.Width, configuration.Height, actualFormat)
			}
		})
	}
}

func TestNormalizeImageGenerationResponsePreservesMetadata(t *testing.T) {
	source := testSourcePNG(t, 220, 300)
	payload := map[string]any{
		"created": 123,
		"data": []map[string]any{{
			"b64_json":       base64.StdEncoding.EncodeToString(source),
			"revised_prompt": "refined",
		}},
		"usage": map[string]any{"input_tokens": 12, "output_tokens": 34},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	processed, err := normalizeImageGenerationResponse(context.Background(), nil, body, "768x1024", "png", "high", 1)
	if err != nil {
		t.Fatal(err)
	}
	var response struct {
		Created int    `json:"created"`
		Size    string `json:"size"`
		Data    []struct {
			B64JSON       string `json:"b64_json"`
			Base64        string `json:"base64"`
			RevisedPrompt string `json:"revised_prompt"`
			URL           string `json:"url"`
		} `json:"data"`
		Usage struct {
			InputTokens  int64 `json:"input_tokens"`
			OutputTokens int64 `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(processed, &response); err != nil {
		t.Fatal(err)
	}
	decoded, err := base64.StdEncoding.DecodeString(response.Data[0].B64JSON)
	if err != nil {
		t.Fatal(err)
	}
	configuration, _, err := image.DecodeConfig(bytes.NewReader(decoded))
	if err != nil {
		t.Fatal(err)
	}
	if response.Created != 123 || response.Size != "768x1024" || response.Data[0].Base64 != response.Data[0].B64JSON || response.Data[0].RevisedPrompt != "refined" || response.Data[0].URL != "" ||
		response.Usage.InputTokens != 12 || response.Usage.OutputTokens != 34 ||
		configuration.Width != 768 || configuration.Height != 1024 {
		t.Fatalf("unexpected normalized response: %+v, dimensions=%+v", response, configuration)
	}
}

func TestNormalizeImageGenerationResponseAcceptsBase64Field(t *testing.T) {
	source := testSourcePNG(t, 256, 256)
	body, err := json.Marshal(map[string]any{
		"data": []map[string]any{{"base64": base64.StdEncoding.EncodeToString(source)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	processed, err := normalizeImageGenerationResponse(context.Background(), nil, body, "256x256", "png", "high", 1)
	if err != nil {
		t.Fatal(err)
	}
	var response struct {
		Data []struct {
			Base64  string `json:"base64"`
			B64JSON string `json:"b64_json"`
		} `json:"data"`
	}
	if err := json.Unmarshal(processed, &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Data) != 1 || response.Data[0].Base64 == "" || response.Data[0].Base64 != response.Data[0].B64JSON {
		t.Fatalf("base64 input was not normalized: %+v", response.Data)
	}
}

func TestPublishImageResponsePreservesBase64AlongsideCDNURL(t *testing.T) {
	source := testSourcePNG(t, 320, 240)
	body, err := json.Marshal(map[string]any{
		"created": 123,
		"data": []map[string]any{{
			"b64_json":       base64.StdEncoding.EncodeToString(source),
			"revised_prompt": "refined",
		}},
		"usage": map[string]any{"input_tokens": 12, "output_tokens": 34},
	})
	if err != nil {
		t.Fatal(err)
	}
	publisher := &recordingImagePublisher{}
	published, err := publishImageResponse(context.Background(), nil, publisher, body, 1)
	if err != nil {
		t.Fatal(err)
	}
	var response struct {
		Created int `json:"created"`
		Data    []struct {
			B64JSON       string `json:"b64_json"`
			Base64        string `json:"base64"`
			URL           string `json:"url"`
			RevisedPrompt string `json:"revised_prompt"`
		} `json:"data"`
		Usage struct {
			InputTokens int64 `json:"input_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(published, &response); err != nil {
		t.Fatal(err)
	}
	if len(publisher.contents) != 1 || publisher.contentTypes[0] != "image/png" || publisher.extensions[0] != "png" {
		t.Fatalf("unexpected publisher input: content=%d types=%v extensions=%v", len(publisher.contents), publisher.contentTypes, publisher.extensions)
	}
	configuration, format, err := image.DecodeConfig(bytes.NewReader(publisher.contents[0]))
	if err != nil || configuration.Width != 320 || configuration.Height != 240 || format != "png" {
		t.Fatalf("unexpected published image: config=%+v format=%q err=%v", configuration, format, err)
	}
	if response.Created != 123 || len(response.Data) != 1 || response.Data[0].B64JSON != base64.StdEncoding.EncodeToString(source) || response.Data[0].Base64 != response.Data[0].B64JSON ||
		response.Data[0].URL != "https://image.xiaosaturn.com/test/image-png.png" ||
		response.Data[0].RevisedPrompt != "refined" || response.Usage.InputTokens != 12 {
		t.Fatalf("unexpected published response: %+v", response)
	}
}

func TestCenteredCoverCropKeepsTargetAspectRatio(t *testing.T) {
	crop := centeredCoverCrop(image.Rect(0, 0, 1122, 1402), imagespec.Dimensions{Width: 1024, Height: 1024})
	if crop.Dx() != crop.Dy() || crop.Min.X != 0 || crop.Min.Y <= 0 {
		t.Fatalf("unexpected square crop: %v", crop)
	}
	crop = centeredCoverCrop(image.Rect(0, 0, 1122, 1402), imagespec.Dimensions{Width: 1536, Height: 1024})
	if crop.Dx()*1024 != crop.Dy()*1536 || crop.Min.Y <= 0 {
		t.Fatalf("unexpected landscape crop: %v", crop)
	}
}
