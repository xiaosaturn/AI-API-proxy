package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"relay/internal/domain"
	"relay/internal/store/postgres"
)

const maxCallLogPayloadBytes = 64 << 10

type replayReadCloser struct {
	io.Reader
	io.Closer
}

type callLogWriter struct {
	http.ResponseWriter
	statusCode           int
	userID               string
	apiKeyID             string
	requestID            string
	model                string
	errorCode            string
	requestBody          string
	responseBody         strings.Builder
	requestTruncated     bool
	responseTruncated    bool
	diagnostics          *domain.CallDiagnostics
	streamCaptureHandled bool
}

func (w *callLogWriter) WriteHeader(statusCode int) {
	if w.statusCode != 0 {
		return
	}
	w.statusCode = statusCode
	w.ResponseWriter.WriteHeader(statusCode)
}

func (w *callLogWriter) Write(body []byte) (int, error) {
	if w.statusCode == 0 {
		w.WriteHeader(http.StatusOK)
	}
	if !w.streamCaptureHandled {
		w.captureResponse(body)
	}
	return w.ResponseWriter.Write(body)
}

// Unwrap lets http.ResponseController retain streaming and flushing support.
func (w *callLogWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (h *Handler) WithCallLogging(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.store == nil {
			next(w, r)
			return
		}
		started := time.Now()
		writer := &callLogWriter{ResponseWriter: w}
		writer.requestBody, writer.requestTruncated = captureRequestBody(r)
		completed := false
		defer func() {
			if !completed {
				if writer.statusCode == 0 {
					writer.statusCode = http.StatusInternalServerError
				}
				if writer.errorCode == "" {
					writer.errorCode = "server_panic"
				}
			}
			h.persistCallLog(r, writer, started)
		}()
		next(writer, r)
		completed = true
	}
}

func (h *Handler) persistCallLog(r *http.Request, writer *callLogWriter, started time.Time) {
	if writer.statusCode == 0 {
		writer.statusCode = http.StatusOK
	}
	status := "success"
	if writer.statusCode >= http.StatusBadRequest || writer.errorCode != "" {
		status = "failed"
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Second)
	defer cancel()
	item := domain.APICallLog{
		UserID: writer.userID, APIKeyID: writer.apiKeyID, RequestID: writer.requestID,
		Method: r.Method, Endpoint: r.URL.Path, Model: writer.model, Status: status,
		HTTPStatus: writer.statusCode, ErrorCode: writer.errorCode,
		LatencyMS: time.Since(started).Milliseconds(), RequestBody: writer.requestBody,
		ResponseBody: writer.responseBody.String(), RequestTruncated: writer.requestTruncated,
		ResponseTruncated: writer.responseTruncated, Diagnostics: writer.diagnostics,
	}
	if err := h.store.CreateAPICallLog(ctx, item); err != nil {
		slog.Error("create API call log failed", "method", item.Method, "endpoint", item.Endpoint,
			"http_status", item.HTTPStatus, "error", err)
	}
}

func captureRequestBody(r *http.Request) (string, bool) {
	if r.Body == nil || r.Body == http.NoBody || r.Method == http.MethodGet || r.Method == http.MethodHead {
		return "", false
	}
	contentType := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.HasPrefix(contentType, "multipart/form-data") {
		return "[multipart/form-data：已省略上传文件内容]", false
	}
	captured, err := io.ReadAll(io.LimitReader(r.Body, maxCallLogPayloadBytes+1))
	r.Body = &replayReadCloser{Reader: io.MultiReader(bytes.NewReader(captured), r.Body), Closer: r.Body}
	if err != nil {
		return "[请求正文读取失败]", true
	}
	if len(captured) > maxCallLogPayloadBytes {
		return fmt.Sprintf("[请求正文超过 %d KiB，已省略]", maxCallLogPayloadBytes>>10), true
	}
	return sanitizeLogPayload(captured), false
}

func recordCallRequestSummary(w http.ResponseWriter, bodyBytes int64, envelope requestEnvelope) {
	writer, ok := w.(*callLogWriter)
	if !ok || !writer.requestTruncated {
		return
	}
	type toolSummary struct {
		Type         string `json:"type,omitempty"`
		Name         string `json:"name,omitempty"`
		Model        string `json:"model,omitempty"`
		Action       string `json:"action,omitempty"`
		Size         string `json:"size,omitempty"`
		Quality      string `json:"quality,omitempty"`
		Background   string `json:"background,omitempty"`
		Moderation   string `json:"moderation,omitempty"`
		OutputFormat string `json:"output_format,omitempty"`
		N            int64  `json:"n,omitempty"`
		ServerLabel  string `json:"server_label,omitempty"`
		ConnectorID  string `json:"connector_id,omitempty"`
		SkillID      string `json:"skill_id,omitempty"`
	}
	tools := make([]toolSummary, 0, len(envelope.Tools))
	for _, tool := range envelope.Tools {
		tools = append(tools, toolSummary{
			Type: strings.TrimSpace(tool.Type), Name: strings.TrimSpace(tool.Name),
			Model: strings.TrimSpace(tool.Model), Action: strings.TrimSpace(tool.Action),
			Size: strings.TrimSpace(tool.Size), Quality: strings.TrimSpace(tool.Quality),
			Background: strings.TrimSpace(tool.Background), Moderation: strings.TrimSpace(tool.Moderation),
			OutputFormat: strings.TrimSpace(tool.OutputFormat), N: tool.N,
			ServerLabel: strings.TrimSpace(tool.ServerLabel), ConnectorID: strings.TrimSpace(tool.ConnectorID),
			SkillID: strings.TrimSpace(tool.SkillID),
		})
	}
	summary := struct {
		Notice          string        `json:"notice"`
		BodyBytes       int64         `json:"body_bytes"`
		Model           string        `json:"model"`
		Stream          bool          `json:"stream"`
		MaxOutputTokens int64         `json:"max_output_tokens,omitempty"`
		MaxToolCalls    int64         `json:"max_tool_calls,omitempty"`
		Tools           []toolSummary `json:"tools,omitempty"`
	}{
		Notice: "请求正文过大，仅记录安全摘要", BodyBytes: bodyBytes,
		Model: envelope.Model, Stream: envelope.Stream, MaxOutputTokens: envelope.MaxOutputTokens,
		MaxToolCalls: envelope.MaxToolCalls, Tools: tools,
	}
	encoded, err := json.MarshalIndent(summary, "", "  ")
	if err != nil {
		return
	}
	writer.requestBody = string(encoded)
}

func (w *callLogWriter) captureResponse(body []byte) {
	if len(body) == 0 || w.responseTruncated {
		return
	}
	text := sanitizeResponseChunk(body)
	// Per-event truncation must also be visible, not only the total 64 KiB cap.
	truncated := strings.Contains(text, "[内容过长，已省略") || strings.Contains(text, "正文已省略]")
	defer func() { w.responseTruncated = w.responseTruncated || truncated }()
	remaining := maxCallLogPayloadBytes - w.responseBody.Len()
	if remaining <= 0 {
		w.responseTruncated = true
		return
	}
	if len(text) > remaining {
		w.responseBody.WriteString(text[:remaining])
		w.responseTruncated = true
		return
	}
	w.responseBody.WriteString(text)
}

func sanitizeResponseChunk(body []byte) string {
	trimmed := bytes.TrimSpace(body)
	if bytes.HasPrefix(trimmed, []byte("data:")) {
		payload := bytes.TrimSpace(bytes.TrimPrefix(trimmed, []byte("data:")))
		if bytes.Equal(payload, []byte("[DONE]")) {
			return string(body)
		}
		return "data: " + sanitizeLogPayload(payload) + "\n"
	}
	return sanitizeLogPayload(body)
}

func sanitizeLogPayload(payload []byte) string {
	if len(bytes.TrimSpace(payload)) == 0 {
		return ""
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return truncateLogText(string(payload))
	}
	value = sanitizeLogValue("", value)
	encoded, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return "[日志正文格式化失败]"
	}
	return truncateLogText(string(encoded))
}

func sanitizeLogValue(key string, value any) any {
	switch typed := value.(type) {
	case map[string]any:
		for childKey, childValue := range typed {
			typed[childKey] = sanitizeLogValue(childKey, childValue)
		}
		return typed
	case []any:
		for index, childValue := range typed {
			typed[index] = sanitizeLogValue(key, childValue)
		}
		return typed
	case string:
		normalizedKey := strings.ToLower(strings.NewReplacer("_", "", "-", "").Replace(key))
		switch normalizedKey {
		case "authorization", "apikey", "password", "secret", "clientsecret", "accesstoken", "refreshtoken":
			return "[已脱敏]"
		case "base64", "b64json", "imagebase64", "partialimageb64", "imagedata", "filedata":
			return fmt.Sprintf("[已省略 Base64 数据：%d 字符]", len(typed))
		case "result":
			if len(typed) > 1024 {
				return fmt.Sprintf("[已省略图片结果：%d 字符]", len(typed))
			}
		case "imageurl":
			if strings.HasPrefix(typed, "data:") {
				return fmt.Sprintf("[已省略 data URL：%d 字符]", len(typed))
			}
		}
		return truncateLogText(typed)
	default:
		return value
	}
}

func truncateLogText(value string) string {
	const maxTextLength = 16 << 10
	if len(value) <= maxTextLength {
		return value
	}
	return value[:maxTextLength] + fmt.Sprintf("\n[内容过长，已省略 %d 字节]", len(value)-maxTextLength)
}

func recordCallIdentity(w http.ResponseWriter, key postgres.GatewayKey) {
	if writer, ok := w.(*callLogWriter); ok {
		writer.userID = key.UserID
		writer.apiKeyID = key.ID
	}
}

func recordCallModel(w http.ResponseWriter, model string) {
	if writer, ok := w.(*callLogWriter); ok {
		writer.model = model
	}
}

func recordCallRequestID(w http.ResponseWriter, requestID string) {
	if writer, ok := w.(*callLogWriter); ok {
		writer.requestID = requestID
	}
}

func recordCallError(w http.ResponseWriter, errorCode string) {
	if writer, ok := w.(*callLogWriter); ok {
		writer.errorCode = errorCode
	}
}
