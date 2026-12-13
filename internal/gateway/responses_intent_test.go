package gateway

import (
	"encoding/json"
	"testing"
	"time"
)

func TestResponsesInputImageIntent(t *testing.T) {
	tests := []struct {
		name string
		body string
		want bool
	}{
		{name: "direct Chinese image request", body: `{"input":"请生成一张中国风商品主图"}`, want: true},
		{name: "article with illustrations", body: `{"input":"写一篇公众号文章，并生成三张配图"}`, want: true},
		{name: "article requires illustration", body: `{"input":"写一篇公众号文章，内容要有插图"}`, want: true},
		{name: "English image request", body: `{"input":"Generate an image of a red fox in snow"}`, want: true},
		{name: "API explanation", body: `{"input":"如何调用图片生成接口？请给我代码示例"}`, want: false},
		{name: "prompt explanation", body: `{"input":"如何生成一张图片的提示词？"}`, want: false},
		{name: "ordinary text", body: `{"input":"写一篇关于春天的文章"}`, want: false},
		{name: "structured user input", body: `{"input":[{"role":"user","content":[{"type":"input_text","text":"请画一张小红书封面"}]}]}`, want: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := responsesInputRequestsImage([]byte(test.body)); got != test.want {
				t.Fatalf("image intent=%v, want %v", got, test.want)
			}
		})
	}
}

func TestForceResponsesImageToolForIntent(t *testing.T) {
	var envelope requestEnvelope
	body := []byte(`{"model":"gpt-5.6-sol","input":"请生成一张商品主图","tool_choice":"auto","tools":[{"type":"image_generation","size":"1024x1024"}]}`)
	if err := json.Unmarshal(body, &envelope); err != nil {
		t.Fatal(err)
	}
	updated, changed, err := forceResponsesImageToolForIntent(body, envelope)
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	var payload map[string]any
	if err := json.Unmarshal(updated, &payload); err != nil {
		t.Fatal(err)
	}
	choice, ok := payload["tool_choice"].(map[string]any)
	if !ok || choice["type"] != "image_generation" {
		t.Fatalf("unexpected tool choice: %#v", payload["tool_choice"])
	}
	tools, ok := payload["tools"].([]any)
	if !ok || len(tools) != 1 {
		t.Fatalf("unexpected tools: %#v", payload["tools"])
	}
	imageTool, ok := tools[0].(map[string]any)
	if !ok || imageTool["action"] != "generate" {
		t.Fatalf("image action was not forced: %#v", imageTool)
	}

	plainBody := []byte(`{"model":"gpt-5.6-sol","input":"写一篇文章","tool_choice":"auto","tools":[{"type":"image_generation"}]}`)
	if err := json.Unmarshal(plainBody, &envelope); err != nil {
		t.Fatal(err)
	}
	unchanged, changed, err := forceResponsesImageToolForIntent(plainBody, envelope)
	if err != nil || changed || string(unchanged) != string(plainBody) {
		t.Fatalf("ordinary text was unexpectedly changed: changed=%v err=%v body=%s", changed, err, unchanged)
	}

	withoutTools := []byte(`{"model":"gpt-5.6-sol","input":"请生成一张蓝色小猫插画"}`)
	if err := json.Unmarshal(withoutTools, &envelope); err != nil {
		t.Fatal(err)
	}
	updated, changed, err = forceResponsesImageToolForIntent(withoutTools, envelope)
	if err != nil || !changed {
		t.Fatalf("missing image tool was not injected: changed=%v err=%v", changed, err)
	}
	var injected map[string]any
	if err := json.Unmarshal(updated, &injected); err != nil {
		t.Fatal(err)
	}
	injectedTools, ok := injected["tools"].([]any)
	if !ok || len(injectedTools) != 1 {
		t.Fatalf("unexpected injected tools: %#v", injected["tools"])
	}
	injectedImage, ok := injectedTools[0].(map[string]any)
	if !ok || injectedImage["type"] != "image_generation" || injectedImage["action"] != "generate" {
		t.Fatalf("unexpected injected image tool: %#v", injectedImage)
	}
}

func TestResponsesInputImageIntentChecksStructuredTail(t *testing.T) {
	body := []byte(`{"input":[{"role":"user","content":[{"type":"input_text","text":"请生成一张电商主图"}]},{"type":"function_call_output","output":"tool metadata"}]}`)
	if !responsesInputRequestsImage(body) {
		t.Fatal("image request in structured input was not detected")
	}
	if responsesInputRequestsImage([]byte(`{"messages":[{"role":"user","content":"写一篇普通文章"}]}`)) {
		t.Fatal("ordinary messages request incorrectly requested an image")
	}
}

func TestResponsesImageRequestedIgnoresToolCatalogForPlainText(t *testing.T) {
	var envelope requestEnvelope
	if err := json.Unmarshal([]byte(`{"tools":[{"type":"image_generation"}],"tool_choice":"auto"}`), &envelope); err != nil {
		t.Fatal(err)
	}
	if responsesImageRequested([]byte(`{"input":"请写一篇文章"}`), envelope) {
		t.Fatal("plain text request incorrectly requested image generation")
	}
	if !responsesImageRequested([]byte(`{"input":"请写一篇文章"}`), requestEnvelope{ToolChoice: json.RawMessage(`{"type":"image_generation"}`)}) {
		t.Fatal("explicit image tool choice was not recognized")
	}
	if !responsesImageRequested([]byte(`{"input":"请处理这张图"}`), requestEnvelope{Tools: []requestTool{{Type: "image_generation", Action: "edit"}}}) {
		t.Fatal("explicit image edit action was not recognized")
	}
}

// 新版 Codex 自带 image_gen__imagegen，会自行请求 /v1/images/generations。
// Relay 此时不能替上游注入托管图片工具，否则图片会被计费但 Codex 不渲染。
func TestCodexOwnImageToolIsNotHijacked(t *testing.T) {
	body := []byte(`{"model":"gpt-5.6-sol","tool_choice":"auto","tools":[],"input":[` +
		`{"type":"additional_tools","role":"developer","tools":[{"type":"custom","name":"exec","description":"### ` + "`image_gen__imagegen`" + `"}]},` +
		`{"type":"message","role":"user","content":[{"type":"input_text","text":"请生成一张小猫的图片"}]}]}`)
	var envelope requestEnvelope
	if err := json.Unmarshal(body, &envelope); err != nil {
		t.Fatal(err)
	}
	if responsesImageRequested(body, envelope) {
		t.Fatal("Codex 自带图片工具的请求被误判为需要托管生图")
	}
	unchanged, changed, err := forceResponsesImageToolForIntent(body, envelope)
	if err != nil || changed || string(unchanged) != string(body) {
		t.Fatalf("请求被改写: changed=%v err=%v body=%s", changed, err, unchanged)
	}

	// 客户端显式声明 image_generation 工具或 tool_choice 时仍按原逻辑处理。
	explicit := []byte(`{"tool_choice":{"type":"image_generation"},"input":"image_gen__imagegen"}`)
	if err := json.Unmarshal(explicit, &envelope); err != nil {
		t.Fatal(err)
	}
	if !responsesImageRequested(explicit, envelope) {
		t.Fatal("显式 tool_choice 不应被忽略")
	}

	// 没有自带图片工具的客户端保持原有的意图注入行为。
	plain := []byte(`{"tool_choice":"auto","input":"请生成一张小猫的图片"}`)
	envelope = requestEnvelope{}
	if err := json.Unmarshal(plain, &envelope); err != nil {
		t.Fatal(err)
	}
	if !responsesImageRequested(plain, envelope) {
		t.Fatal("无自带图片工具的客户端应保留关键词意图识别")
	}
}

func TestEnsureImageResponseCreated(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	got := ensureImageResponseCreated([]byte(`{"data":[{"b64_json":"AAAA"}]}`), now)
	var payload struct {
		Created int64 `json:"created"`
		Data    []any `json:"data"`
	}
	if err := json.Unmarshal(got, &payload); err != nil || payload.Created != 1_800_000_000 || len(payload.Data) != 1 {
		t.Fatalf("created 未补齐: %s err=%v", got, err)
	}
	existing := []byte(`{"created":123,"data":[]}`)
	if string(ensureImageResponseCreated(existing, now)) != string(existing) {
		t.Fatal("已有 created 不应被改写")
	}
	if string(ensureImageResponseCreated([]byte(`not json`), now)) != "not json" {
		t.Fatal("非 JSON 响应应原样返回")
	}
}
