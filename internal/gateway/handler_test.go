package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"relay/internal/domain"
	"relay/internal/store/postgres"
)

func TestImageRequestTimeoutAppliesToWholeRequest(t *testing.T) {
	handler := &Handler{}
	handler.SetImageRequestTimeout(25 * time.Millisecond)
	request, cancel := handler.withImageRequestTimeout(httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil))
	defer cancel()
	select {
	case <-request.Context().Done():
		if !errors.Is(request.Context().Err(), context.DeadlineExceeded) {
			t.Fatalf("unexpected image request context error: %v", request.Context().Err())
		}
	case <-time.After(time.Second):
		t.Fatal("image request timeout was not applied")
	}
}

func TestCallLogWriterCapturesGatewayOutcome(t *testing.T) {
	recorder := httptest.NewRecorder()
	writer := &callLogWriter{ResponseWriter: recorder}
	key := postgres.GatewayKey{ID: "key-id", UserID: "user-id"}
	recordCallIdentity(writer, key)
	recordCallModel(writer, "gpt-test")
	recordCallRequestID(writer, "request-id")
	writeOpenAIError(writer, http.StatusInternalServerError, "server_error", "failed")

	if writer.statusCode != http.StatusInternalServerError || writer.errorCode != "server_error" {
		t.Fatalf("unexpected captured response: status=%d error=%q", writer.statusCode, writer.errorCode)
	}
	if writer.userID != key.UserID || writer.apiKeyID != key.ID || writer.model != "gpt-test" || writer.requestID != "request-id" {
		t.Fatalf("call metadata was not captured: %+v", writer)
	}
	if writer.Unwrap() != recorder {
		t.Fatal("response writer did not expose its streaming-capable delegate")
	}
}

func TestMessagesGatewayErrorUsesAnthropicEnvelope(t *testing.T) {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	writeGatewayError(recorder, request, http.StatusUnauthorized, "invalid_api_key", "API 密钥无效")

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("unexpected status: %d", recorder.Code)
	}
	var payload struct {
		Type  string `json:"type"`
		Error struct {
			Type    string `json:"type"`
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("invalid JSON response: %v", err)
	}
	if payload.Type != "error" || payload.Error.Type != "authentication_error" || payload.Error.Code != "invalid_api_key" {
		t.Fatalf("unexpected Anthropic error envelope: %+v", payload)
	}
}

func TestGatewayKeyAccessErrorForDisabledUser(t *testing.T) {
	now := time.Now()
	status, code, message, denied := gatewayKeyAccessError(postgres.GatewayKey{
		Status:     "active",
		UserStatus: "disabled",
	}, now)
	if !denied || status != http.StatusForbidden || code != "account_disabled" {
		t.Fatalf("unexpected disabled-user result: denied=%v status=%d code=%q", denied, status, code)
	}
	if message != "你已被禁用，当前 API Key 已暂停调用，请联系管理员恢复" {
		t.Fatalf("unexpected disabled-user message: %q", message)
	}
}

func TestGatewayKeyAccessErrorAllowsEnabledUser(t *testing.T) {
	status, code, message, denied := gatewayKeyAccessError(postgres.GatewayKey{
		Status:     "active",
		UserStatus: "active",
	}, time.Now())
	if denied || status != 0 || code != "" || message != "" {
		t.Fatalf("unexpected enabled-user result: denied=%v status=%d code=%q message=%q", denied, status, code, message)
	}
}

func TestReadRequestBodyHonorsConfiguredLimit(t *testing.T) {
	handler := &Handler{maxRequestBody: 4 << 20}
	accepted := strings.Repeat("a", 3<<20)
	request := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(accepted))
	body, err := handler.readRequestBody(httptest.NewRecorder(), request)
	if err != nil || len(body) != len(accepted) {
		t.Fatalf("request larger than the former 2 MiB limit was rejected: bytes=%d err=%v", len(body), err)
	}

	rejected := strings.Repeat("b", (4<<20)+1)
	request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(rejected))
	if _, err := handler.readRequestBody(httptest.NewRecorder(), request); err == nil {
		t.Fatal("request above the configured limit was accepted")
	}
}

func TestParseResponsesAndChatUsage(t *testing.T) {
	tests := []struct {
		name string
		body string
		want domain.Usage
	}{
		{"responses", `{"usage":{"input_tokens":20,"output_tokens":7,"input_tokens_details":{"cached_tokens":4}}}`, domain.Usage{InputTokens: 20, CachedInputTokens: 4, OutputTokens: 7}},
		{"chat", `{"usage":{"prompt_tokens":12,"completion_tokens":5,"prompt_tokens_details":{"cached_tokens":3}}}`, domain.Usage{InputTokens: 12, CachedInputTokens: 3, OutputTokens: 5}},
		{"responses event", `{"response":{"usage":{"input_tokens":9,"output_tokens":2}}}`, domain.Usage{InputTokens: 9, OutputTokens: 2}},
		{"messages with cache", `{"type":"message","usage":{"input_tokens":10,"cache_read_input_tokens":20,"cache_creation_input_tokens":5,"output_tokens":7}}`, domain.Usage{InputTokens: 35, CachedInputTokens: 20, OutputTokens: 7}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := parseUsage([]byte(test.body))
			if !ok || got != test.want {
				t.Fatalf("got %+v, %v; want %+v", got, ok, test.want)
			}
		})
	}
	if _, ok := parseUsage([]byte(`{"id":"no-usage"}`)); ok {
		t.Fatal("response without usage was accepted")
	}
	if _, ok := parseUsage([]byte(`{"usage":{"input_tokens":0,"output_tokens":0}}`)); ok {
		t.Fatal("zero-token usage was accepted as billable usage")
	}
}

func TestParseSSEUsageAndIncludeStreamUsage(t *testing.T) {
	line := []byte("data: {\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":2}}\n")
	usage, ok := parseSSEUsage(line)
	if !ok || usage.InputTokens != 3 || usage.OutputTokens != 2 {
		t.Fatalf("unexpected SSE usage: %+v, %v", usage, ok)
	}
	if _, ok := parseSSEUsage([]byte("data: [DONE]\n")); ok {
		t.Fatal("DONE marker reported usage")
	}
	updated, err := includeChatStreamUsage([]byte(`{"model":"example","stream":true,"stream_options":{"other":true}}`))
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(updated, &payload); err != nil {
		t.Fatal(err)
	}
	options := payload["stream_options"].(map[string]any)
	if options["include_usage"] != true || options["other"] != true {
		t.Fatalf("stream options were not preserved: %s", updated)
	}
}

func TestResolveUpstreamEndpointSupportsChatPayloadOnResponsesRoute(t *testing.T) {
	tests := []struct {
		name              string
		endpoint          string
		body              string
		wantEndpoint      string
		wantCompatibility bool
	}{
		{
			name:              "messages payload on responses route",
			endpoint:          "/responses",
			body:              `{"model":"gpt-test","messages":[{"role":"user","content":"hello"}]}`,
			wantEndpoint:      "/chat/completions",
			wantCompatibility: true,
		},
		{
			name:         "standard responses input",
			endpoint:     "/responses",
			body:         `{"model":"gpt-test","input":"hello"}`,
			wantEndpoint: "/responses",
		},
		{
			name:         "ambiguous payload stays on requested route",
			endpoint:     "/responses",
			body:         `{"model":"gpt-test","input":"hello","messages":[]}`,
			wantEndpoint: "/responses",
		},
		{
			name:         "null messages does not enable compatibility",
			endpoint:     "/responses",
			body:         `{"model":"gpt-test","messages":null}`,
			wantEndpoint: "/responses",
		},
		{
			name:         "chat route is unchanged",
			endpoint:     "/chat/completions",
			body:         `{"model":"gpt-test","messages":[]}`,
			wantEndpoint: "/chat/completions",
		},
		{
			name:         "compact route is unchanged",
			endpoint:     "/responses/compact",
			body:         `{"model":"gpt-test","messages":[]}`,
			wantEndpoint: "/responses/compact",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var envelope requestEnvelope
			if err := json.Unmarshal([]byte(test.body), &envelope); err != nil {
				t.Fatal(err)
			}
			gotEndpoint, gotCompatibility := resolveUpstreamEndpoint(test.endpoint, envelope)
			if gotEndpoint != test.wantEndpoint || gotCompatibility != test.wantCompatibility {
				t.Fatalf("got endpoint=%q compatibility=%v; want endpoint=%q compatibility=%v", gotEndpoint, gotCompatibility, test.wantEndpoint, test.wantCompatibility)
			}
		})
	}
}

func TestMessagesSSEUsagePartsCanBeMerged(t *testing.T) {
	input, ok := parseSSEUsage([]byte(`data: {"usage":{"input_tokens":11,"output_tokens":0}}`))
	if !ok {
		t.Fatal("message_start usage was not parsed")
	}
	output, ok := parseSSEUsage([]byte(`data: {"usage":{"output_tokens":7}}`))
	if !ok {
		t.Fatal("message_delta usage was not parsed")
	}
	merged := domain.Usage{InputTokens: input.InputTokens, OutputTokens: output.OutputTokens}
	if merged.InputTokens != 11 || merged.OutputTokens != 7 {
		t.Fatalf("unexpected merged usage: %+v", merged)
	}
}

func TestEstimateReservationUsesConservativeInputAndOutputLimit(t *testing.T) {
	price := domain.ModelPrice{InputPerMillionMicrousd: 1_000_000, OutputPerMillionMicrousd: 2_000_000}
	body := []byte(strings.Repeat("x", 100))
	amount, err := estimateReservation(body, requestEnvelope{MaxOutputTokens: 10}, price)
	if err != nil {
		t.Fatal(err)
	}
	// 132 input microusd plus 20 output microusd.
	if amount != 152 {
		t.Fatalf("got %d, want 152", amount)
	}
	if _, err := estimateReservation(body, requestEnvelope{MaxOutputTokens: 128_001}, price); err == nil {
		t.Fatal("oversized output limit was accepted")
	}
}

func TestEstimateReservationCapsOnlyPreauthorizationOutput(t *testing.T) {
	price := domain.ModelPrice{InputPerMillionMicrousd: 1_000_000, OutputPerMillionMicrousd: 1_000_000}
	body := []byte(`{"input":"hello"}`)
	amount, err := estimateReservation(body, requestEnvelope{MaxOutputTokens: 128_000}, price, 16_384)
	if err != nil {
		t.Fatal(err)
	}
	// JSON map overhead 1 + key 3 + value 3 + fixed overhead 32, plus the
	// configured 16,384 output-token preauthorization cap.
	if amount != 16_423 {
		t.Fatalf("got %d, want 16423", amount)
	}
	if _, err := estimateReservation(body, requestEnvelope{MaxOutputTokens: 128_001}, price, 16_384); err == nil {
		t.Fatal("output cap incorrectly bypassed the public request limit")
	}
}

func TestEstimatedTextTokensDiscountsASCIIButNotCJK(t *testing.T) {
	if got := estimatedTextTokens(strings.Repeat("x", 100)); got != 50 {
		t.Fatalf("ASCII estimate=%d, want 50", got)
	}
	if got := estimatedTextTokens("中文测试"); got != 4 {
		t.Fatalf("CJK estimate=%d, want 4", got)
	}
	if got := estimatedTextTokens(""); got != 1 {
		t.Fatalf("empty estimate=%d, want 1", got)
	}
}

func TestEstimateReservationDoesNotCountImageBase64BytesAsTokens(t *testing.T) {
	price := domain.ModelPrice{InputPerMillionMicrousd: 1_000_000, OutputPerMillionMicrousd: 2_000_000}
	body := []byte(`{"model":"gpt-5.6-terra","input":[{"role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,` + strings.Repeat("A", 8<<20) + `"}]}]}`)
	amount, err := estimateReservation(body, requestEnvelope{MaxOutputTokens: 10}, price)
	if err != nil {
		t.Fatal(err)
	}
	if amount >= 100_000 {
		t.Fatalf("image transport bytes were counted as tokens: got reservation %d", amount)
	}
	if amount <= imageInputReservationTokens {
		t.Fatalf("image input was not included in reservation: got %d", amount)
	}
}

func TestResponseImageToolBillingAndCompletionParsing(t *testing.T) {
	var envelope requestEnvelope
	if err := json.Unmarshal([]byte(`{"model":"gpt-5.6-sol","tools":[{"type":"image_generation","size":"auto","quality":"auto"}]}`), &envelope); err != nil {
		t.Fatal(err)
	}
	size, quality, enabled, err := responseImageToolSpec(envelope)
	if err != nil || !enabled || size != "1024x1024" || quality != "medium" {
		t.Fatalf("unexpected image tool spec: size=%q quality=%q enabled=%v err=%v", size, quality, enabled, err)
	}
	completed := parseCompletedImageCalls([]byte(`data: {"type":"response.image_generation_call.completed","item_id":"img_1"}`))
	if len(completed) != 1 || completed[0] != "img_1" {
		t.Fatalf("image completion event was not detected: %#v", completed)
	}
	completed = parseCompletedImageCalls([]byte(`{"output":[{"id":"img_2","type":"image_generation_call","status":"completed","result":"aGVsbG8="}]}`))
	if len(completed) != 1 || completed[0] != "img_2" {
		t.Fatalf("buffered image output was not detected: %#v", completed)
	}
	if completed := parseCompletedImageCalls([]byte(`data: {"type":"response.image_generation_call.in_progress","item_id":"img_3"}`)); len(completed) != 0 {
		t.Fatalf("in-progress image was incorrectly billed: %#v", completed)
	}
}

func TestSettlementCostUsesExactUsageOrImageOnly(t *testing.T) {
	imagePrice := domain.ModelPrice{ImagePerUnitMicrousd: 40_000}
	plan := requestBillingPlan{
		textPrice:  domain.ModelPrice{InputPerMillionMicrousd: 1_000_000, OutputPerMillionMicrousd: 2_000_000},
		imagePrice: &imagePrice,
	}
	settlement, err := plan.settlementCost(domain.Usage{}, false, 2)
	if err != nil || settlement.TextCostMicrousd != 0 || settlement.ImageCostMicrousd != 80_000 || settlement.BillingSource != "image_only" {
		t.Fatalf("missing usage image-only settlement=%+v err=%v", settlement, err)
	}
	settlement, err = plan.settlementCost(domain.Usage{InputTokens: 1_000, OutputTokens: 100}, true, 1)
	if err != nil || settlement.TextCostMicrousd != 1_200 || settlement.ImageCostMicrousd != 40_000 || settlement.BillingSource != "token_and_image" {
		t.Fatalf("exact composite settlement=%+v err=%v", settlement, err)
	}
	if _, err := plan.settlementCost(domain.Usage{}, false, 0); !errors.Is(err, errUsageMissing) {
		t.Fatalf("missing text usage error=%v, want errUsageMissing", err)
	}
}

func TestSettlementCostLoadsDefaultImagePriceForUnexpectedImageOutput(t *testing.T) {
	plan := requestBillingPlan{
		textPrice: domain.ModelPrice{InputPerMillionMicrousd: 1_000_000, OutputPerMillionMicrousd: 2_000_000},
		userID:    "user-id",
	}
	loaded := false
	settlement, err := settlementCostWithFallback(context.Background(), plan, domain.Usage{}, false, 1,
		func(_ context.Context, userID, model, size, quality string) (domain.ModelPrice, error) {
			loaded = true
			if userID != "user-id" || model != "gpt-image-2" || size != "1024x1024" || quality != "medium" {
				t.Fatalf("unexpected fallback price lookup: user=%q model=%q size=%q quality=%q", userID, model, size, quality)
			}
			return domain.ModelPrice{ImagePerUnitMicrousd: 53_000}, nil
		})
	if err != nil || !loaded || settlement.TextCostMicrousd != 0 || settlement.ImageCostMicrousd != 53_000 || settlement.BillingSource != "image_only" {
		t.Fatalf("fallback image settlement=%+v loaded=%v err=%v", settlement, loaded, err)
	}
}

func TestCallLogPayloadsAreReplayableAndRedacted(t *testing.T) {
	requestJSON := `{"model":"gpt-5.6-sol","input":"hello","api_key":"secret-value"}`
	request := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(requestJSON))
	request.Header.Set("Content-Type", "application/json")
	captured, truncated := captureRequestBody(request)
	if truncated || strings.Contains(captured, "secret-value") || !strings.Contains(captured, "gpt-5.6-sol") {
		t.Fatalf("request log was not safely captured: %s", captured)
	}
	replayed, err := io.ReadAll(request.Body)
	if err != nil || string(replayed) != requestJSON {
		t.Fatalf("downstream request body changed: %q err=%v", replayed, err)
	}

	recorder := httptest.NewRecorder()
	writer := &callLogWriter{ResponseWriter: recorder}
	response := `data: {"type":"response.output_item.done","item":{"type":"image_generation_call","result":"` + strings.Repeat("a", 2048) + `"}}`
	if _, err := writer.Write([]byte(response)); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(writer.responseBody.String(), strings.Repeat("a", 128)) || !strings.Contains(writer.responseBody.String(), "已省略图片结果") {
		t.Fatalf("image response was not redacted: %s", writer.responseBody.String())
	}
}

func TestOversizedCallLogRecordsSafeRequestSummary(t *testing.T) {
	secretInput := strings.Repeat("sensitive-input-", 6_000)
	requestJSON := `{"model":"gpt-5.6-sol","stream":true,"max_tool_calls":2,"tools":[{"type":"image_generation","size":"auto","quality":"auto"},{"type":"skill","name":"imagegen","skill_id":"image-skill"}],"input":"` + secretInput + `"}`
	request := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(requestJSON))
	request.Header.Set("Content-Type", "application/json")
	captured, truncated := captureRequestBody(request)
	if !truncated || !strings.Contains(captured, "已省略") {
		t.Fatalf("oversized request was not initially omitted: truncated=%v body=%q", truncated, captured)
	}
	replayed, err := io.ReadAll(request.Body)
	if err != nil || string(replayed) != requestJSON {
		t.Fatalf("oversized downstream request body changed: bytes=%d err=%v", len(replayed), err)
	}
	var envelope requestEnvelope
	if err := json.Unmarshal(replayed, &envelope); err != nil {
		t.Fatal(err)
	}
	writer := &callLogWriter{ResponseWriter: httptest.NewRecorder(), requestBody: captured, requestTruncated: true}
	recordCallRequestSummary(writer, int64(len(replayed)), envelope)
	if strings.Contains(writer.requestBody, "sensitive-input") ||
		!strings.Contains(writer.requestBody, `"body_bytes"`) ||
		!strings.Contains(writer.requestBody, `"image_generation"`) ||
		!strings.Contains(writer.requestBody, `"image-skill"`) {
		t.Fatalf("unsafe or incomplete request summary: %s", writer.requestBody)
	}
}
