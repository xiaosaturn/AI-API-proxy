package gateway

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	stdDraw "image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/deepteams/webp"
	imageDraw "golang.org/x/image/draw"

	"relay/internal/imagespec"
)

const (
	maxSourceImageBytes       = 48 << 20
	maxSourceImagePixels      = 64_000_000
	maxProcessedImageBytes    = 48 << 20
	maxProcessedResponseBytes = 128 << 20
)

func normalizeImageGenerationResponse(
	ctx context.Context,
	client *http.Client,
	body []byte,
	targetSize string,
	_ string,
	quality string,
	expectedCount int,
) ([]byte, error) {
	normalizedTargetSize, target, err := imagespec.NormalizeTargetSize(targetSize)
	if err != nil {
		return nil, err
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, errors.New("上游图片响应不是有效 JSON")
	}
	var items []map[string]json.RawMessage
	if err := json.Unmarshal(payload["data"], &items); err != nil || len(items) != expectedCount {
		return nil, errors.New("上游图片数量与请求不一致")
	}
	totalProcessedBytes := 0
	for index := range items {
		source, err := imageItemBytes(ctx, client, items[index])
		if err != nil {
			return nil, fmt.Errorf("第 %d 张图片无法读取: %w", index+1, err)
		}
		// Relay returns a single predictable image representation to clients.
		// Keep the requested canvas dimensions, but always encode the final
		// bytes as PNG so Codex and other clients can consume one MIME type.
		processed, err := resizeAndEncodeImage(source, target, "png", quality)
		if err != nil {
			return nil, fmt.Errorf("第 %d 张图片处理失败: %w", index+1, err)
		}
		totalProcessedBytes += len(processed)
		if totalProcessedBytes > maxProcessedResponseBytes {
			return nil, errors.New("处理后的图片总大小超过 128 MiB 限制")
		}
		imageBase64 := base64.StdEncoding.EncodeToString(processed)
		encoded, _ := json.Marshal(imageBase64)
		items[index]["b64_json"] = encoded
		items[index]["base64"] = encoded
		items[index]["image_base64"] = encoded
		items[index]["mime_type"] = json.RawMessage(`"image/png"`)
		delete(items[index], "url")
	}
	data, err := json.Marshal(items)
	if err != nil {
		return nil, errors.New("无法编码处理后的图片列表")
	}
	payload["data"] = data
	// Upstream providers may report the size of their intermediate canvas.
	// Relay has already resized the bytes to the requested target, so keep the
	// response metadata consistent with the actual returned image.
	encodedSize, _ := json.Marshal(normalizedTargetSize)
	payload["size"] = encodedSize
	return json.Marshal(payload)
}

// normalizeImageToPNG preserves the upstream canvas dimensions while making
// the wire representation deterministic for Responses and MCP-capable
// clients. The caller can then expose the same complete Base64 string in
// result, image_base64 and b64_json without returning a local attachment URI.
func normalizeImageToPNG(source []byte) ([]byte, error) {
	configuration, _, err := image.DecodeConfig(bytes.NewReader(source))
	if err != nil || configuration.Width <= 0 || configuration.Height <= 0 {
		return nil, errors.New("无法识别上游图片格式或尺寸")
	}
	return resizeAndEncodeImage(source, imagespec.Dimensions{
		Width: configuration.Width, Height: configuration.Height,
	}, "png", "high")
}

func publishImageResponse(
	ctx context.Context,
	client *http.Client,
	publisher ImagePublisher,
	body []byte,
	expectedCount int,
) ([]byte, error) {
	if publisher == nil {
		return body, nil
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, errors.New("上游图片响应不是有效 JSON")
	}
	var items []map[string]json.RawMessage
	if err := json.Unmarshal(payload["data"], &items); err != nil || len(items) != expectedCount {
		return nil, errors.New("上游图片数量与请求不一致")
	}
	for index := range items {
		source, err := imageItemBytes(ctx, client, items[index])
		if err != nil {
			return nil, fmt.Errorf("第 %d 张图片无法读取: %w", index+1, err)
		}
		_, detectedFormat, err := image.DecodeConfig(bytes.NewReader(source))
		if err != nil {
			return nil, fmt.Errorf("第 %d 张图片格式无法识别", index+1)
		}
		contentType, extension, ok := publishedImageFormat(detectedFormat)
		if !ok {
			return nil, fmt.Errorf("第 %d 张图片格式不支持上传", index+1)
		}
		publicURL, err := publisher.Publish(ctx, source, contentType, extension)
		if err != nil {
			// The complete PNG Base64 payload is already available. COS is an
			// optional browser convenience and must not turn a valid API image
			// response into an attachment or a failed request.
			slog.Warn("publish image to CDN failed; returning Base64", "index", index+1, "error", err)
			encodedBase64, _ := json.Marshal(base64.StdEncoding.EncodeToString(source))
			items[index]["b64_json"] = encodedBase64
			items[index]["base64"] = encodedBase64
			items[index]["image_base64"] = encodedBase64
			items[index]["mime_type"] = json.RawMessage(`"image/png"`)
			continue
		}
		parsed, err := url.Parse(strings.TrimSpace(publicURL))
		if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil {
			return nil, fmt.Errorf("第 %d 张图片的 CDN URL 无效", index+1)
		}
		encodedURL, _ := json.Marshal(parsed.String())
		items[index]["url"] = encodedURL
		// Keep the complete Base64 payload in the client response. The public
		// URL remains an optional convenience for browser clients, while Codex
		// and MCP-capable consumers use the deterministic PNG fields below.
		encodedBase64, _ := json.Marshal(base64.StdEncoding.EncodeToString(source))
		items[index]["b64_json"] = encodedBase64
		items[index]["base64"] = encodedBase64
		items[index]["image_base64"] = encodedBase64
		items[index]["mime_type"] = json.RawMessage(`"image/png"`)
	}
	data, err := json.Marshal(items)
	if err != nil {
		return nil, errors.New("无法编码 CDN 图片列表")
	}
	payload["data"] = data
	return json.Marshal(payload)
}

// ensureImageResponseCreated 补齐 OpenAI 图片响应必需的 created 字段。
// Codex 的 image_gen 工具按 {created:u64, data:[...]} 严格解码，部分兼容上游不返回
// created，会导致 "failed to decode image generation response"。
func ensureImageResponseCreated(body []byte, now time.Time) []byte {
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		return body
	}
	var created int64
	if raw, ok := payload["created"]; ok && json.Unmarshal(raw, &created) == nil && created > 0 {
		return body
	}
	payload["created"] = json.RawMessage(strconv.FormatInt(now.Unix(), 10))
	encoded, err := json.Marshal(payload)
	if err != nil {
		return body
	}
	return encoded
}

func publishedImageFormat(format string) (contentType, extension string, ok bool) {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "png":
		return "image/png", "png", true
	case "jpeg", "jpg":
		return "image/jpeg", "jpg", true
	case "webp":
		return "image/webp", "webp", true
	default:
		return "", "", false
	}
}

func imageItemBytes(ctx context.Context, client *http.Client, item map[string]json.RawMessage) ([]byte, error) {
	return imageItemBytesLimited(ctx, client, item, maxSourceImageBytes)
}

func imageItemBytesLimited(ctx context.Context, client *http.Client, item map[string]json.RawMessage, limit int) ([]byte, error) {
	var encoded string
	for _, field := range []string{"b64_json", "base64", "image_base64", "data"} {
		raw := item[field]
		if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			continue
		}
		var candidate string
		if json.Unmarshal(raw, &candidate) == nil && strings.TrimSpace(candidate) != "" {
			encoded = candidate
			break
		}
	}
	encoded = strings.Map(func(character rune) rune {
		if character == ' ' || character == '\n' || character == '\r' || character == '\t' {
			return -1
		}
		return character
	}, encoded)
	if strings.HasPrefix(strings.ToLower(encoded), "data:") {
		if comma := strings.IndexByte(encoded, ','); comma >= 0 {
			encoded = encoded[comma+1:]
		}
	}
	if encoded != "" {
		if base64.StdEncoding.DecodedLen(len(encoded)) > limit {
			return nil, fmt.Errorf("上游图片超过 %d MiB 限制", limit>>20)
		}
		decoded, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil || len(decoded) == 0 {
			return nil, errors.New("上游图片 Base64 数据无效")
		}
		return decoded, nil
	}

	var sourceURL string
	if raw := item["url"]; len(raw) > 0 {
		_ = json.Unmarshal(raw, &sourceURL)
	}
	parsed, err := url.Parse(strings.TrimSpace(sourceURL))
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil {
		return nil, errors.New("上游图片 URL 无效或不安全")
	}
	if client == nil {
		return nil, errors.New("未配置上游图片下载客户端")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, errors.New("无法创建上游图片下载请求")
	}
	request.Header.Set("Accept", "image/*")
	response, err := client.Do(request)
	if err != nil {
		return nil, errors.New("无法下载上游图片")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("上游图片下载返回 HTTP %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, int64(limit)+1))
	if err != nil || len(data) == 0 || len(data) > limit {
		return nil, errors.New("上游图片下载内容无效或过大")
	}
	return data, nil
}

func resizeAndEncodeImage(source []byte, target imagespec.Dimensions, outputFormat, quality string) ([]byte, error) {
	configuration, sourceFormat, err := image.DecodeConfig(bytes.NewReader(source))
	if err != nil || configuration.Width <= 0 || configuration.Height <= 0 {
		return nil, errors.New("无法识别上游图片格式或尺寸")
	}
	if configuration.Width > 16_384 || configuration.Height > 16_384 ||
		int64(configuration.Width)*int64(configuration.Height) > maxSourceImagePixels {
		return nil, errors.New("上游图片像素数量超过安全限制")
	}
	normalizedFormat := strings.ToLower(strings.TrimSpace(outputFormat))
	if sourceFormat == normalizedFormat && configuration.Width == target.Width && configuration.Height == target.Height {
		return append([]byte(nil), source...), nil
	}
	decoded, _, err := image.Decode(bytes.NewReader(source))
	if err != nil {
		return nil, errors.New("无法解码上游图片")
	}
	sourceBounds := decoded.Bounds()
	crop := centeredCoverCrop(sourceBounds, target)
	destination := image.NewNRGBA(image.Rect(0, 0, target.Width, target.Height))
	imageDraw.CatmullRom.Scale(destination, destination.Bounds(), decoded, crop, stdDraw.Src, nil)

	var output bytes.Buffer
	switch normalizedFormat {
	case "png":
		err = (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&output, destination)
	case "jpeg":
		background := image.NewRGBA(destination.Bounds())
		stdDraw.Draw(background, background.Bounds(), &image.Uniform{C: color.White}, image.Point{}, stdDraw.Src)
		stdDraw.Draw(background, background.Bounds(), destination, image.Point{}, stdDraw.Over)
		err = jpeg.Encode(&output, background, &jpeg.Options{Quality: rasterQuality(quality)})
	case "webp":
		err = webp.Encode(&output, destination, &webp.EncoderOptions{Quality: float32(rasterQuality(quality)), Method: 4})
	default:
		return nil, errors.New("不支持要求的输出图片格式")
	}
	if err != nil || output.Len() == 0 {
		return nil, errors.New("无法编码处理后的图片")
	}
	if output.Len() > maxProcessedImageBytes {
		return nil, errors.New("处理后的单张图片超过 48 MiB 限制")
	}
	processedConfig, _, err := image.DecodeConfig(bytes.NewReader(output.Bytes()))
	if err != nil || processedConfig.Width != target.Width || processedConfig.Height != target.Height {
		return nil, errors.New("处理后的图片尺寸校验失败")
	}
	return output.Bytes(), nil
}

func centeredCoverCrop(bounds image.Rectangle, target imagespec.Dimensions) image.Rectangle {
	width := bounds.Dx()
	height := bounds.Dy()
	cropWidth := width
	cropHeight := height
	if int64(width)*int64(target.Height) > int64(target.Width)*int64(height) {
		cropWidth = int(mathRoundDiv(int64(height)*int64(target.Width), int64(target.Height)))
	} else if int64(width)*int64(target.Height) < int64(target.Width)*int64(height) {
		cropHeight = int(mathRoundDiv(int64(width)*int64(target.Height), int64(target.Width)))
	}
	left := bounds.Min.X + (width-cropWidth)/2
	top := bounds.Min.Y + (height-cropHeight)/2
	return image.Rect(left, top, left+cropWidth, top+cropHeight)
}

func mathRoundDiv(numerator, denominator int64) int64 {
	return (numerator + denominator/2) / denominator
}

func rasterQuality(value string) int {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "low":
		return 76
	case "high":
		return 94
	default:
		return 88
	}
}
