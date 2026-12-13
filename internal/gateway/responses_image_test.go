package gateway

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNormalizeResponsesUpstreamRequestRestoresCDNImageResult(t *testing.T) {
	source := testSourcePNG(t, 16, 16)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(source)
	}))
	defer server.Close()
	handler := &Handler{client: server.Client()}
	body, _ := json.Marshal(map[string]any{
		"model": "gpt-6-astra",
		"input": []any{map[string]any{"type": "image_generation_call", "result": server.URL + "/image.png"}},
	})
	updated, err := handler.normalizeResponsesUpstreamRequest(context.Background(), body)
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(updated, &payload); err != nil {
		t.Fatal(err)
	}
	input := payload["input"].([]any)
	item := input[0].(map[string]any)
	encoded, ok := item["result"].(string)
	if !ok || encoded != base64.StdEncoding.EncodeToString(source) {
		t.Fatalf("image URL was not restored to Base64: %v", item["result"])
	}
}

func TestNormalizeResponsesUpstreamBodyRemovesOnlyTopLevelMaxToolCalls(t *testing.T) {
	body := []byte(`{"model":"gpt-5.6-sol","max_tool_calls":2,"input":"hello","metadata":{"max_tool_calls":9}}`)
	updated, err := normalizeResponsesUpstreamBody(body)
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(updated, &payload); err != nil {
		t.Fatal(err)
	}
	if _, present := payload["max_tool_calls"]; present {
		t.Fatalf("top-level max_tool_calls was forwarded: %s", updated)
	}
	metadata, ok := payload["metadata"].(map[string]any)
	if !ok || metadata["max_tool_calls"] != float64(9) {
		t.Fatalf("nested max_tool_calls was unexpectedly removed: %s", updated)
	}
	unchanged, err := normalizeResponsesUpstreamBody([]byte(`{"model":"gpt-5.6-sol","input":"hello"}`))
	if err != nil || string(unchanged) != `{"model":"gpt-5.6-sol","input":"hello"}` {
		t.Fatalf("body without compatibility field changed: %s err=%v", unchanged, err)
	}
}

func TestRewriteResponsesImageBodyPublishesURLAndPreservesBase64(t *testing.T) {
	source := testSourcePNG(t, 320, 240)
	body, err := json.Marshal(map[string]any{
		"id": "resp_test",
		"output": []map[string]any{{
			"id": "img_test", "type": "image_generation_call", "status": "completed",
			"result": base64.StdEncoding.EncodeToString(source),
		}},
		"usage": map[string]any{"input_tokens": 4, "output_tokens": 5},
	})
	if err != nil {
		t.Fatal(err)
	}
	handler := &Handler{imagePublisher: &recordingImagePublisher{}}
	rewritten, changed, err := handler.rewriteResponsesImageBody(context.Background(), body, "1024x1024")
	if err != nil || !changed {
		t.Fatalf("image response was not rewritten: changed=%v err=%v", changed, err)
	}
	var response struct {
		Output []struct {
			Type   string `json:"type"`
			Result string `json:"result"`
			Base64 string `json:"base64"`
			URL    string `json:"url"`
			Size   string `json:"size"`
		} `json:"output"`
	}
	if err := json.Unmarshal(rewritten, &response); err != nil {
		t.Fatal(err)
	}
	item := response.Output[0]
	if item.Type != "image_generation_call" || item.Result != base64.StdEncoding.EncodeToString(source) || item.Base64 != item.Result || !strings.HasPrefix(item.URL, "https://image.xiaosaturn.com/") || item.Size != "1024x1024" {
		t.Fatalf("unexpected rewritten Responses image item: %+v", item)
	}
	if !strings.Contains(string(rewritten), base64.StdEncoding.EncodeToString(source)) {
		t.Fatal("Base64 image result was not retained for Responses compatibility")
	}
}

func TestRewriteResponsesImageBodyNormalizesURLResultToBase64(t *testing.T) {
	source := testSourcePNG(t, 16, 16)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(source)
	}))
	defer server.Close()
	body, err := json.Marshal(map[string]any{
		"output": []map[string]any{{
			"type": "image_generation_call", "status": "completed", "result": server.URL + "/image.png",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	handler := &Handler{client: server.Client(), imagePublisher: &recordingImagePublisher{}}
	rewritten, changed, err := handler.rewriteResponsesImageBody(context.Background(), body, "1024x1024")
	if err != nil || !changed {
		t.Fatalf("URL image result was not normalized: changed=%v err=%v", changed, err)
	}
	var response struct {
		Output []struct {
			Result string `json:"result"`
			URL    string `json:"url"`
		} `json:"output"`
	}
	if err := json.Unmarshal(rewritten, &response); err != nil {
		t.Fatal(err)
	}
	item := response.Output[0]
	if item.Result != base64.StdEncoding.EncodeToString(source) || item.URL != server.URL+"/image.png" {
		t.Fatalf("unexpected normalized image result: %+v", item)
	}
}

func TestRewriteResponsesImageBodyNormalizesURLResultWithoutPublisher(t *testing.T) {
	source := testSourcePNG(t, 16, 16)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(source)
	}))
	defer server.Close()
	body, err := json.Marshal(map[string]any{
		"output": []map[string]any{{
			"type": "image_generation_call", "status": "completed", "result": server.URL + "/image.png",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	handler := &Handler{client: server.Client()}
	rewritten, changed, err := handler.rewriteResponsesImageBody(context.Background(), body, "1024x1024")
	if err != nil || !changed {
		t.Fatalf("URL image result was not normalized without a publisher: changed=%v err=%v", changed, err)
	}
	var response struct {
		Output []struct {
			Result string `json:"result"`
			URL    string `json:"url"`
		} `json:"output"`
	}
	if err := json.Unmarshal(rewritten, &response); err != nil {
		t.Fatal(err)
	}
	item := response.Output[0]
	if item.Result != base64.StdEncoding.EncodeToString(source) || item.URL != server.URL+"/image.png" {
		t.Fatalf("unexpected normalized result without publisher: %+v", item)
	}
}

func TestRewriteResponsesImageBodyReturnsPNGBase64Fields(t *testing.T) {
	source := testSourceJPEG(t, 40, 24)
	body, err := json.Marshal(map[string]any{
		"output": []map[string]any{{
			"type": "image_generation_call", "status": "completed",
			"result": base64.StdEncoding.EncodeToString(source),
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	handler := &Handler{}
	rewritten, changed, err := handler.rewriteResponsesImageBody(context.Background(), body, "1024x1024")
	if err != nil || !changed {
		t.Fatalf("JPEG image was not normalized: changed=%v err=%v", changed, err)
	}
	var response struct {
		Output []struct {
			Result      string `json:"result"`
			ImageBase64 string `json:"image_base64"`
			MIMEType    string `json:"mime_type"`
		} `json:"output"`
	}
	if err := json.Unmarshal(rewritten, &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Output) != 1 || response.Output[0].MIMEType != "image/png" || response.Output[0].Result == "" || response.Output[0].Result != response.Output[0].ImageBase64 {
		t.Fatalf("unexpected PNG fields: %+v", response.Output)
	}
	pngBytes, err := base64.StdEncoding.DecodeString(response.Output[0].ImageBase64)
	if err != nil {
		t.Fatal(err)
	}
	_, format, err := image.DecodeConfig(bytes.NewReader(pngBytes))
	if err != nil || format != "png" {
		t.Fatalf("image_base64 is not a PNG: format=%q err=%v", format, err)
	}
}

func TestRewriteResponsesMCPImageContentReturnsPNGData(t *testing.T) {
	source := testSourceJPEG(t, 24, 18)
	body, err := json.Marshal(map[string]any{
		"type": "image", "data": base64.StdEncoding.EncodeToString(source), "mimeType": "image/jpeg",
	})
	if err != nil {
		t.Fatal(err)
	}
	rewritten, changed, err := (&Handler{}).rewriteResponsesImageBody(context.Background(), body, "1024x1024")
	if err != nil || !changed {
		t.Fatalf("MCP image was not normalized: changed=%v err=%v", changed, err)
	}
	var response struct {
		Type        string `json:"type"`
		Data        string `json:"data"`
		Base64      string `json:"base64"`
		ImageBase64 string `json:"image_base64"`
		MIMEType    string `json:"mimeType"`
		Attachment  string `json:"attachment"`
	}
	if err := json.Unmarshal(rewritten, &response); err != nil {
		t.Fatal(err)
	}
	if response.Type != "image" || response.MIMEType != "image/png" || response.Attachment != "" || response.Data == "" || response.Data != response.Base64 || response.Data != response.ImageBase64 {
		t.Fatalf("unexpected MCP image response: %+v", response)
	}
	pngBytes, err := base64.StdEncoding.DecodeString(response.Data)
	if err != nil {
		t.Fatal(err)
	}
	_, format, err := image.DecodeConfig(bytes.NewReader(pngBytes))
	if err != nil || format != "png" {
		t.Fatalf("MCP data is not PNG: format=%q err=%v", format, err)
	}
}

func TestRewriteResponsesImageBodyRejectsAttachmentOnly(t *testing.T) {
	body := []byte(`{"type":"image","attachment":"attachment://generated_image.png"}`)
	if _, changed, err := (&Handler{}).rewriteResponsesImageBody(context.Background(), body, "1024x1024"); err == nil || changed {
		t.Fatalf("attachment-only image was forwarded: changed=%v err=%v", changed, err)
	}
}

func TestRewriteResponsesImageBodyRejectsInlineStatusWithoutBytes(t *testing.T) {
	body := []byte(`{"type":"image","result":"image rendered inline","mime_type":"image/png","base64":null,"url":null}`)
	if _, changed, err := (&Handler{}).rewriteResponsesImageBody(context.Background(), body, "1024x1024"); !errors.Is(err, errImageDataMissing) || changed {
		t.Fatalf("inline status-only image was forwarded: changed=%v err=%v", changed, err)
	}
}

func TestRewriteResponsesSSELinePublishesURLAndPreservesBase64(t *testing.T) {
	source := testSourcePNG(t, 16, 16)
	lineBody, err := json.Marshal(map[string]any{
		"type": "response.output_item.done",
		"item": map[string]any{"type": "image_generation_call", "status": "completed", "result": base64.StdEncoding.EncodeToString(source)},
	})
	if err != nil {
		t.Fatal(err)
	}
	handler := &Handler{imagePublisher: &recordingImagePublisher{}}
	line, err := handler.rewriteResponsesSSELine(context.Background(), append([]byte("data: "), append(lineBody, '\n')...), "1024x1024")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(line), `"url":"https://image.xiaosaturn.com/`) || !strings.Contains(string(line), base64.StdEncoding.EncodeToString(source)) {
		t.Fatalf("SSE image result was not kept compatible: %s", line)
	}
}
