package gateway

import (
	"bytes"
	"encoding/json"
	"strings"
)

// responsesImageIntentKeywords are deliberately paired with an action and a
// visual noun below instead of matching every occurrence of "image". Codex
// includes the image tool in ordinary requests, so tool presence alone is not
// evidence that the user wants an image.
var responsesImageActionKeywords = []string{
	"生成", "生图", "画", "绘制", "制作", "做一张", "做个", "做张", "创建", "编辑", "修改", "改图", "修图", "抠图", "去背景", "要有", "来一张", "给我一张", "配图", "配一张", "附图", "附上", "加入图片", "加一张", "带插图",
	"generate", "create", "draw", "make", "edit", "modify", "remove background", "include", "with an image", "with illustrations",
}

var responsesImageNounKeywords = []string{
	"图片", "图像", "图", "插图", "插画", "配图", "海报", "封面", "主图", "商品图", "电商图", "照片", "头像", "壁纸", "图标", "小红书", "公众号",
	"image", "picture", "illustration", "poster", "cover", "product photo", "thumbnail", "wallpaper", "avatar",
}

var responsesImageExplanationKeywords = []string{
	"怎么调用", "如何调用", "怎么使用", "如何使用", "怎么生成", "如何生成", "接口", "api", "参数", "文档", "代码", "示例", "提示词", "是什么", "什么意思", "配置",
	"how to", "how do i", "api", "parameter", "documentation", "code example", "prompt", "configure",
}

func hasImageGenerationTool(envelope requestEnvelope) bool {
	for _, tool := range envelope.Tools {
		if strings.EqualFold(strings.TrimSpace(tool.Type), "image_generation") {
			return true
		}
	}
	return false
}

func explicitImageToolChoice(choice json.RawMessage) bool {
	trimmed := bytes.TrimSpace(choice)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return false
	}
	var value struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(trimmed, &value) == nil && strings.EqualFold(strings.TrimSpace(value.Type), "image_generation")
}

func toolChoiceIsAuto(choice json.RawMessage) bool {
	trimmed := bytes.TrimSpace(choice)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return true
	}
	var value string
	return json.Unmarshal(trimmed, &value) == nil && strings.EqualFold(strings.TrimSpace(value), "auto")
}

// responsesImageRequested is used for billing as well as routing. It only
// considers the current input or an explicit image tool choice, not the mere
// presence of the image tool in Codex's tool catalog.
func responsesImageRequested(body []byte, envelope requestEnvelope) bool {
	if explicitImageToolChoice(envelope.ToolChoice) || imageToolActionRequested(envelope) {
		return true
	}
	// 新版 Codex 自带 image_gen 工具：模型调用它时，Codex 会自行请求
	// /v1/images/generations 并把图片落盘、渲染到聊天里。如果这里再根据关键词
	// 替上游注入托管的 image_generation 工具，上游会直接返回 image_generation_call，
	// Codex 不会渲染这类条目，结果是图片被计费却看不到。
	if clientHandlesImageGeneration(body) && !hasImageGenerationTool(envelope) {
		return false
	}
	return responsesInputRequestsImage(body)
}

// codexImageGenToolName 是新版 Codex 在 additional_tools 的 exec 工具说明里
// 暴露图片能力时使用的工具名（tools.image_gen__imagegen）。
var codexImageGenToolName = []byte("image_gen__imagegen")

// clientHandlesImageGeneration 判断客户端是否自带图片工具并会自行请求图片接口。
func clientHandlesImageGeneration(body []byte) bool {
	return bytes.Contains(body, codexImageGenToolName)
}

func imageToolActionRequested(envelope requestEnvelope) bool {
	for _, tool := range envelope.Tools {
		if !strings.EqualFold(strings.TrimSpace(tool.Type), "image_generation") {
			continue
		}
		action := strings.ToLower(strings.TrimSpace(tool.Action))
		if action == "generate" || action == "edit" {
			return true
		}
	}
	return false
}

// forceResponsesImageToolForIntent makes an explicit image request deterministic.
// The Responses image tool defaults to action=auto, which allows a compatible
// upstream (and in particular a Codex adapter) to answer with text even though
// an image tool was advertised. For a clear image request we set both the tool
// choice and the image tool action; an explicit non-auto client choice remains
// authoritative.
func forceResponsesImageToolForIntent(body []byte, envelope requestEnvelope) ([]byte, bool, error) {
	if !responsesImageRequested(body, envelope) {
		return body, false, nil
	}
	if !toolChoiceIsAuto(envelope.ToolChoice) && !explicitImageToolChoice(envelope.ToolChoice) {
		return body, false, nil
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, false, err
	}
	var tools []map[string]json.RawMessage
	if rawTools, ok := payload["tools"]; ok {
		_ = json.Unmarshal(rawTools, &tools)
	}
	foundImageTool := false
	for index := range tools {
		var toolType string
		if err := json.Unmarshal(tools[index]["type"], &toolType); err != nil || !strings.EqualFold(strings.TrimSpace(toolType), "image_generation") {
			continue
		}
		foundImageTool = true
		var action string
		_ = json.Unmarshal(tools[index]["action"], &action)
		if strings.TrimSpace(action) == "" || strings.EqualFold(strings.TrimSpace(action), "auto") {
			tools[index]["action"] = json.RawMessage(`"generate"`)
		}
	}
	if !foundImageTool {
		// Codex/CLIProxyAPI may add the image tool only inside the upstream
		// adapter. Injecting it here is necessary when the client sends only
		// natural-language input.
		tools = append(tools, map[string]json.RawMessage{
			"type":   json.RawMessage(`"image_generation"`),
			"action": json.RawMessage(`"generate"`),
		})
	}
	if encodedTools, err := json.Marshal(tools); err == nil {
		payload["tools"] = encodedTools
	}
	if toolChoiceIsAuto(envelope.ToolChoice) {
		payload["tool_choice"] = json.RawMessage(`{"type":"image_generation"}`)
	}
	updated, err := json.Marshal(payload)
	if err != nil {
		return nil, false, err
	}
	return updated, true, nil
}

func responsesInputRequestsImage(body []byte) bool {
	// Codex documents $imagegen as an explicit image-generation invocation.
	// It is intentionally checked before natural-language heuristics because it
	// may be embedded in a structured multi-turn input.
	if bytes.Contains(bytes.ToLower(body), []byte("$imagegen")) {
		return true
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		return false
	}
	for _, field := range []string{"input", "messages"} {
		raw, ok := payload[field]
		if !ok {
			continue
		}
		var value any
		if err := json.Unmarshal(raw, &value); err != nil {
			continue
		}
		texts := responseUserInputTexts(value)
		// A Codex request can contain a long tool catalog and several historical
		// turns. Check the most recent user text first, then a small tail of the
		// user messages so a structured follow-up is not lost to trailing tool
		// metadata.
		for index, checked := len(texts)-1, 0; index >= 0 && checked < 8; index, checked = index-1, checked+1 {
			if looksLikeImageRequest(texts[index]) {
				return true
			}
		}
	}
	return false
}

func responseUserInputTexts(value any) []string {
	switch typed := value.(type) {
	case string:
		if strings.TrimSpace(typed) == "" {
			return nil
		}
		return []string{typed}
	case []any:
		var texts []string
		for _, item := range typed {
			texts = append(texts, responseUserInputTexts(item)...)
		}
		return texts
	case map[string]any:
		if role, ok := typed["role"].(string); ok && !strings.EqualFold(strings.TrimSpace(role), "user") {
			return nil
		}
		var texts []string
		if text, ok := typed["text"].(string); ok && strings.TrimSpace(text) != "" {
			texts = append(texts, text)
		}
		for _, key := range []string{"content", "input"} {
			if child, ok := typed[key]; ok {
				texts = append(texts, responseUserInputTexts(child)...)
			}
		}
		return texts
	default:
		return nil
	}
}

func looksLikeImageRequest(value string) bool {
	text := strings.ToLower(strings.Join(strings.Fields(value), " "))
	if text == "" {
		return false
	}
	var hasAction, hasNoun bool
	for _, keyword := range responsesImageActionKeywords {
		if strings.Contains(text, strings.ToLower(keyword)) {
			hasAction = true
			break
		}
	}
	for _, keyword := range responsesImageNounKeywords {
		if strings.Contains(text, strings.ToLower(keyword)) {
			hasNoun = true
			break
		}
	}
	if !hasAction || !hasNoun {
		return false
	}
	// Explanatory questions such as "如何调用图片生成接口" should not
	// trigger a billable image call unless they also contain an explicit
	// generation command such as "请生成" or "generate an image".
	for _, keyword := range responsesImageExplanationKeywords {
		if strings.Contains(text, strings.ToLower(keyword)) &&
			!strings.Contains(text, "请生成") &&
			!strings.Contains(text, "generate an image") &&
			!strings.Contains(text, "create an image") {
			return false
		}
	}
	return true
}
