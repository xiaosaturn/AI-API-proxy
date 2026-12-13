package gateway

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
)

// errImageDataMissing means the upstream emitted an image status item without
// any image bytes, a data URL, or a downloadable URL. A status message such as
// "image rendered inline" cannot be converted back into Base64 by Relay.
var errImageDataMissing = errors.New("上游图片响应没有返回可用的 Base64 图片数据；result 只是状态文本，无法恢复图片")

// normalizeResponsesUpstreamBody removes Relay-only compatibility fields before
// forwarding a Responses request. Some OpenAI-compatible upstreams reject
// max_tool_calls even though clients commonly send it with image tools. Relay
// still reads the field from the original envelope for reservation and billing.
func normalizeResponsesUpstreamBody(body []byte) ([]byte, error) {
	if !bytes.Contains(body, []byte(`"max_tool_calls"`)) {
		return body, nil
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, errors.New("请求 JSON 格式不正确")
	}
	if _, present := payload["max_tool_calls"]; !present {
		return body, nil
	}
	delete(payload, "max_tool_calls")
	return json.Marshal(payload)
}

// normalizeResponsesUpstreamRequest restores image-generation results that
// Relay previously returned as CDN URLs. Compatible upstreams commonly expect
// the result field in a subsequent Responses input item to contain Base64.
func (h *Handler) normalizeResponsesUpstreamRequest(ctx context.Context, body []byte) ([]byte, error) {
	body, err := normalizeResponsesUpstreamBody(body)
	if err != nil {
		return nil, err
	}
	var value any
	if err := json.Unmarshal(body, &value); err != nil {
		return nil, errors.New("请求 JSON 格式不正确")
	}
	changed, err := h.restoreResponsesImageResults(ctx, &value)
	if err != nil {
		return nil, err
	}
	if !changed {
		return body, nil
	}
	return json.Marshal(value)
}

func (h *Handler) restoreResponsesImageResults(ctx context.Context, value *any) (bool, error) {
	if value == nil || *value == nil {
		return false, nil
	}
	switch typed := (*value).(type) {
	case []any:
		changed := false
		for i := range typed {
			didChange, err := h.restoreResponsesImageResults(ctx, &typed[i])
			if err != nil {
				return false, err
			}
			changed = changed || didChange
		}
		return changed, nil
	case map[string]any:
		changed := false
		if itemType, ok := typed["type"].(string); ok && itemType == "image_generation_call" {
			if result, ok := typed["result"].(string); ok && strings.HasPrefix(strings.ToLower(strings.TrimSpace(result)), "https://") {
				rawURL, _ := json.Marshal(result)
				source, err := imageItemBytes(ctx, h.client, map[string]json.RawMessage{"url": rawURL})
				if err != nil {
					return false, fmt.Errorf("历史图片结果无法转换为上游 Base64: %w", err)
				}
				typed["result"] = base64.StdEncoding.EncodeToString(source)
				changed = true
			}
		}
		for key, child := range typed {
			didChange, err := h.restoreResponsesImageResults(ctx, &child)
			if err != nil {
				return false, err
			}
			if didChange {
				typed[key] = child
				changed = true
			}
		}
		return changed, nil
	default:
		return false, nil
	}
}

// rewriteResponsesImageBody normalizes completed Responses image tool results
// for both Codex and browser clients. The standard Responses contract requires
// result to remain the Base64 image payload; Codex decodes result directly and
// does not treat it as a URL. Some compatible upstreams return a CDN URL in
// result instead, so that URL is always downloaded and converted back to
// Base64. When COS is enabled, a URL is also published for browser clients.
func (h *Handler) rewriteResponsesImageBody(ctx context.Context, body []byte, targetSize string) ([]byte, bool, error) {
	if h == nil || len(body) == 0 {
		return body, false, nil
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		// Non-JSON SSE lines are expected; callers treat these as unchanged.
		return body, false, nil
	}
	rewritten, changed, err := h.rewriteResponsesImagePayload(ctx, payload, targetSize)
	if err != nil || !changed {
		return body, changed, err
	}
	encoded, err := json.Marshal(rewritten)
	if err != nil {
		return nil, false, errors.New("无法编码 Responses 图片响应")
	}
	return encoded, true, nil
}

func (h *Handler) rewriteResponsesImagePayload(ctx context.Context, payload map[string]json.RawMessage, targetSize string) (map[string]json.RawMessage, bool, error) {
	changed := false
	if rawType := payload["type"]; len(rawType) > 0 {
		var itemType string
		if err := json.Unmarshal(rawType, &itemType); err == nil && (itemType == "image" || itemType == "image_generation_call") {
			updated, didChange, err := h.rewriteResponsesImageItem(ctx, mustMarshalJSON(payload), targetSize)
			if err != nil {
				return payload, false, err
			}
			if didChange {
				var item map[string]json.RawMessage
				if err := json.Unmarshal(updated, &item); err != nil {
					return payload, false, errors.New("无法编码 Responses 图片项")
				}
				return item, true, nil
			}
		}
	}
	if raw := payload["output"]; len(raw) > 0 {
		updated, didChange, err := h.rewriteResponsesImageItems(ctx, raw, targetSize)
		if err != nil {
			return payload, false, err
		}
		if didChange {
			payload["output"] = updated
			changed = true
		}
	}
	if raw := payload["item"]; len(raw) > 0 {
		updated, didChange, err := h.rewriteResponsesImageItem(ctx, raw, targetSize)
		if err != nil {
			return payload, false, err
		}
		if didChange {
			payload["item"] = updated
			changed = true
		}
	}
	if raw := payload["response"]; len(raw) > 0 {
		var nested map[string]json.RawMessage
		if err := json.Unmarshal(raw, &nested); err == nil {
			updated, didChange, err := h.rewriteResponsesImagePayload(ctx, nested, targetSize)
			if err != nil {
				return payload, false, err
			}
			if didChange {
				encoded, marshalErr := json.Marshal(updated)
				if marshalErr != nil {
					return payload, false, errors.New("无法编码 Responses 图片响应")
				}
				payload["response"] = encoded
				changed = true
			}
		}
	}
	return payload, changed, nil
}

func (h *Handler) rewriteResponsesImageItems(ctx context.Context, raw json.RawMessage, targetSize string) (json.RawMessage, bool, error) {
	var items []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return raw, false, nil
	}
	changed := false
	for index := range items {
		updated, didChange, err := h.rewriteResponsesImageItem(ctx, mustMarshalJSON(items[index]), targetSize)
		if err != nil {
			return raw, false, fmt.Errorf("第 %d 张 Responses 图片处理失败: %w", index+1, err)
		}
		if didChange {
			var item map[string]json.RawMessage
			if err := json.Unmarshal(updated, &item); err != nil {
				return raw, false, errors.New("无法编码 Responses 图片项")
			}
			items[index] = item
			changed = true
		}
	}
	if !changed {
		return raw, false, nil
	}
	encoded, err := json.Marshal(items)
	if err != nil {
		return raw, false, errors.New("无法编码 Responses 图片列表")
	}
	return encoded, true, nil
}

func mustMarshalJSON(value any) []byte {
	encoded, _ := json.Marshal(value)
	return encoded
}

func setResponsesImageBase64(item map[string]json.RawMessage, pngBytes []byte) {
	encoded := base64.StdEncoding.EncodeToString(pngBytes)
	rawEncoded, _ := json.Marshal(encoded)
	item["result"] = rawEncoded
	item["base64"] = rawEncoded
	item["image_base64"] = rawEncoded
	item["mime_type"] = json.RawMessage(`"image/png"`)
}

func firstImageDataField(item map[string]json.RawMessage) json.RawMessage {
	for _, field := range []string{"data", "image_base64", "b64_json", "base64"} {
		raw := item[field]
		if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			continue
		}
		return raw
	}
	return nil
}

func (h *Handler) rewriteResponsesImageItem(ctx context.Context, raw json.RawMessage, targetSize string) (json.RawMessage, bool, error) {
	var item map[string]json.RawMessage
	if err := json.Unmarshal(raw, &item); err != nil {
		return raw, false, nil
	}
	var itemType string
	if err := json.Unmarshal(item["type"], &itemType); err != nil {
		return raw, false, nil
	}
	if itemType == "image" {
		return h.rewriteMCPImageItem(ctx, item, targetSize)
	}
	if itemType != "image_generation_call" {
		return raw, false, nil
	}
	var result string
	if err := json.Unmarshal(item["result"], &result); err != nil || strings.TrimSpace(result) == "" {
		return raw, false, nil
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(result)), "attachment://") {
		return raw, false, errors.New("上游只返回 attachment:// 图片引用，未提供可转换的图片数据")
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(result)), "https://") {
		// Some OpenAI-compatible adapters put a CDN URL in result instead of
		// the Responses contract's Base64 payload. Codex decodes result as
		// Base64, so normalize the URL back to Base64 at the Relay boundary and
		// keep the URL as a convenience field for browser clients.
		rawURL, _ := json.Marshal(strings.TrimSpace(result))
		source, err := imageItemBytes(ctx, h.client, map[string]json.RawMessage{"url": rawURL})
		if err != nil {
			return raw, false, fmt.Errorf("上游图片 URL 无法转换为 Base64: %w", err)
		}
		pngSource, err := normalizeImageToPNG(source)
		if err != nil {
			return raw, false, fmt.Errorf("上游图片无法转换为 PNG: %w", err)
		}
		setResponsesImageBase64(item, pngSource)
		item["url"] = rawURL
		if normalized := strings.TrimSpace(targetSize); normalized != "" {
			encodedSize, _ := json.Marshal(normalized)
			item["size"] = encodedSize
		}
		encoded, err := json.Marshal(item)
		if err != nil {
			return raw, false, errors.New("无法编码 Responses 图片项")
		}
		return encoded, true, nil
	}
	source, err := imageItemBytes(ctx, h.client, map[string]json.RawMessage{"b64_json": item["result"]})
	if err != nil {
		return raw, false, err
	}
	pngSource, err := normalizeImageToPNG(source)
	if err != nil {
		return raw, false, fmt.Errorf("图片无法转换为 PNG: %w", err)
	}
	setResponsesImageBase64(item, pngSource)
	if h.imagePublisher != nil {
		publicURL, publishErr := h.imagePublisher.Publish(ctx, pngSource, "image/png", "png")
		if publishErr != nil {
			slog.Warn("publish Responses image to CDN failed; returning Base64", "error", publishErr)
			encoded, marshalErr := json.Marshal(item)
			if marshalErr != nil {
				return raw, false, errors.New("无法编码 Responses 图片项")
			}
			return encoded, true, nil
		}
		parsed, parseErr := url.Parse(strings.TrimSpace(publicURL))
		if parseErr != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil {
			return raw, false, errors.New("CDN URL 无效")
		}
		encodedURL, _ := json.Marshal(parsed.String())
		item["url"] = encodedURL
	}
	if normalized := strings.TrimSpace(targetSize); normalized != "" {
		encodedSize, _ := json.Marshal(normalized)
		item["size"] = encodedSize
	}
	encoded, err := json.Marshal(item)
	if err != nil {
		return raw, false, errors.New("无法编码 Responses 图片项")
	}
	return encoded, true, nil
}

func (h *Handler) rewriteMCPImageItem(ctx context.Context, item map[string]json.RawMessage, targetSize string) (json.RawMessage, bool, error) {
	if rawAttachment := item["attachment"]; len(rawAttachment) > 0 {
		var attachment string
		if err := json.Unmarshal(rawAttachment, &attachment); err == nil && strings.HasPrefix(strings.ToLower(strings.TrimSpace(attachment)), "attachment://") {
			if len(item["data"]) == 0 && len(item["image_base64"]) == 0 && len(item["b64_json"]) == 0 {
				return mustMarshalJSON(item), false, errors.New("上游只返回 attachment:// 图片引用，未提供可转换的图片数据")
			}
		}
	}
	rawData := firstImageDataField(item)
	if len(rawData) == 0 {
		// A type=image item with an explicit result/base64 field is a completed
		// image result, not a metadata event. Do not forward it with null data.
		var result string
		_ = json.Unmarshal(item["result"], &result)
		if _, hasBase64 := item["base64"]; hasBase64 || strings.TrimSpace(result) != "" {
			return mustMarshalJSON(item), false, errImageDataMissing
		}
		return mustMarshalJSON(item), false, nil
	}
	source, err := imageItemBytes(ctx, h.client, map[string]json.RawMessage{"b64_json": rawData})
	if err != nil {
		return mustMarshalJSON(item), false, fmt.Errorf("MCP 图片数据不是有效 Base64: %w", err)
	}
	pngSource, err := normalizeImageToPNG(source)
	if err != nil {
		return mustMarshalJSON(item), false, fmt.Errorf("MCP 图片无法转换为 PNG: %w", err)
	}
	encoded := base64.StdEncoding.EncodeToString(pngSource)
	rawEncoded, _ := json.Marshal(encoded)
	item["data"] = rawEncoded
	item["base64"] = rawEncoded
	item["image_base64"] = rawEncoded
	item["mimeType"] = json.RawMessage(`"image/png"`)
	item["mime_type"] = json.RawMessage(`"image/png"`)
	delete(item, "attachment")
	if normalized := strings.TrimSpace(targetSize); normalized != "" {
		encodedSize, _ := json.Marshal(normalized)
		item["size"] = encodedSize
	}
	encodedItem, err := json.Marshal(item)
	if err != nil {
		return mustMarshalJSON(item), false, errors.New("无法编码 MCP 图片项")
	}
	return encodedItem, true, nil
}

// rewriteResponsesSSELine rewrites a complete Responses SSE data line while
// leaving event names, comments, and non-JSON lines byte-for-byte unchanged.
func (h *Handler) rewriteResponsesSSELine(ctx context.Context, line []byte, targetSize string) ([]byte, error) {
	trimmed := bytes.TrimSpace(line)
	if !bytes.HasPrefix(trimmed, []byte("data:")) {
		return line, nil
	}
	payload := bytes.TrimSpace(bytes.TrimPrefix(trimmed, []byte("data:")))
	if len(payload) == 0 || bytes.Equal(payload, []byte("[DONE]")) || !json.Valid(payload) {
		return line, nil
	}
	rewritten, changed, err := h.rewriteResponsesImageBody(ctx, payload, targetSize)
	if err != nil || !changed {
		return line, err
	}
	newline := []byte{}
	if len(line) > 0 && line[len(line)-1] == '\n' {
		newline = []byte{'\n'}
	}
	return append(append([]byte("data: "), rewritten...), newline...), nil
}
