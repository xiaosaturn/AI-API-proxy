package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"relay/internal/domain"
)

const completedSSE = "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":100,\"input_tokens_details\":{\"cached_tokens\":20},\"output_tokens\":40}}}\n\n"

func TestStreamObserverProtocols(t *testing.T) {
	for _, tc := range []struct {
		name, endpoint, body string
		complete, final      bool
		in, cache, out       int64
	}{
		{"responses final", "/v1/responses", completedSSE, true, true, 100, 20, 40},
		{"responses partial usage not final", "/v1/responses", "data: {\"type\":\"response.in_progress\",\"response\":{\"usage\":{\"input_tokens\":100,\"output_tokens\":2}}}\n\n", false, false, 100, 0, 2},
		{"responses incomplete", "/v1/responses", "data: {\"type\":\"response.incomplete\",\"response\":{\"usage\":{\"input_tokens\":10,\"output_tokens\":5}}}\n\n", false, true, 10, 0, 5},
		{"responses complete no usage", "/v1/responses", "data: {\"type\":\"response.completed\",\"response\":{}}\n\n", true, false, 0, 0, 0},
		{"zero usage is explicit", "/v1/responses", "data: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":0,\"output_tokens\":0}}}\n\n", true, true, 0, 0, 0},
		{"chat final", "/v1/chat/completions", "data: {\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":2}}\n\ndata: [DONE]\n\n", true, true, 10, 0, 2},
		{"chat terminal not enough", "/v1/chat/completions", "data: {\"choices\":[{\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", true, false, 0, 0, 0},
		{"chat error then done", "/v1/chat/completions", "data: {\"error\":{\"code\":\"overloaded\"}}\n\ndata: [DONE]\n\n", false, false, 0, 0, 0},
		{"messages merged", "/v1/messages", "event: message_start\ndata: {\"message\":{\"usage\":{\"input_tokens\":10,\"cache_read_input_tokens\":20,\"cache_creation_input_tokens\":5,\"output_tokens\":0}}}\n\nevent: message_delta\ndata: {\"usage\":{\"output_tokens\":7}}\n\nevent: message_stop\ndata: {}\n\n", true, true, 35, 20, 7},
		{"messages start not enough", "/v1/messages", "data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":10,\"output_tokens\":0}}}\n\n", false, false, 10, 0, 0},
		{"multiline CRLF", "/v1/responses", "event: response.completed\r\ndata: {\"response\":{\r\ndata: \"usage\":{\"input_tokens\":3,\"output_tokens\":4}}}\r\n\r\n", true, true, 3, 0, 4},
		{"EOF after terminal JSON", "/v1/responses", strings.TrimRight(completedSSE, "\n"), true, true, 100, 20, 40},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, chunkSize := range []int{1, 7, 32768} {
				s := newStreamObserver(tc.endpoint)
				for i := 0; i < len(tc.body); i += chunkSize {
					s.Feed([]byte(tc.body[i:min(i+chunkSize, len(tc.body))]))
				}
				s.Finish()
				if s.d.Complete != tc.complete || s.d.UsageFinal != tc.final || s.d.Usage != (domain.Usage{InputTokens: tc.in, CachedInputTokens: tc.cache, OutputTokens: tc.out}) {
					t.Fatalf("chunk %d: %+v", chunkSize, s.d)
				}
			}
		})
	}
}

func TestStreamObserverBoundedAndIndependentOfLogs(t *testing.T) {
	for _, newline := range []string{"\n", "\r\n"} {
		s := newStreamObserver("/v1/responses")
		s.Feed([]byte("data: " + strings.Repeat("x", maxObservedEventBytes+1) + newline + newline))
		s.Feed([]byte(completedSSE))
		s.Finish()
		if !s.d.UsageFinal || s.d.ObservationError != "event_too_large" {
			t.Fatalf("failed to recover oversized event: %+v", s.d)
		}
	}
	w := &callLogWriter{ResponseWriter: httptest.NewRecorder()}
	s := newStreamObserver("/v1/responses")
	s.onEvent = w.captureResponse
	w.diagnostics = &s.d
	text := strings.Repeat("x", 20<<10)
	body, _ := json.Marshal(map[string]any{"type": "response.output_text.delta", "delta": text, "password": "secret-test"})
	s.Feed(append(append([]byte("data: "), body...), []byte("\n\n")...))
	s.Feed([]byte(completedSSE))
	if !w.responseTruncated || !w.diagnostics.UsageFinal || w.diagnostics.Usage.OutputTokens != 40 {
		t.Fatal("truncation lost final evidence")
	}
	if strings.Contains(w.responseBody.String(), "secret-test") {
		t.Fatal("secret leaked")
	}
	if len(w.responseBody.String()) > maxCallLogPayloadBytes {
		t.Fatal("body cap exceeded")
	}
}

func TestSanitizeLogPayloadRedactsBase64BeforeKeepingImageURL(t *testing.T) {
	payload, err := json.Marshal(map[string]any{
		"type":         "image_generation_call",
		"base64":       strings.Repeat("A", 100_000),
		"image_base64": strings.Repeat("B", 100_000),
		"result":       strings.Repeat("C", 100_000),
		"url":          "https://image.xiaosaturn.com/images/test.png",
	})
	if err != nil {
		t.Fatal(err)
	}
	sanitized := sanitizeLogPayload(payload)
	if strings.Contains(sanitized, strings.Repeat("A", 100)) || strings.Contains(sanitized, strings.Repeat("B", 100)) {
		t.Fatal("image Base64 leaked into call logs")
	}
	if !strings.Contains(sanitized, "https://image.xiaosaturn.com/images/test.png") {
		t.Fatalf("image URL was lost after Base64 redaction: %s", sanitized)
	}
}

func TestStreamTransportClassification(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		ctx    context.Context
		err    error
		client bool
		want   string
	}{
		{ctx, io.ErrUnexpectedEOF, false, "client_disconnected"},
		{context.Background(), context.DeadlineExceeded, false, "upstream_timeout"},
		{context.Background(), io.ErrUnexpectedEOF, false, "upstream_read_error"},
		{context.Background(), nil, true, "client_disconnected"},
		{context.Background(), nil, false, ""},
	} {
		if got := streamTransportError(tc.ctx, tc.err, tc.client); got != tc.want {
			t.Fatalf("got %s want %s", got, tc.want)
		}
	}
	if databaseErrorCode(errors.New("password private error")) != "database_error" {
		t.Fatal("raw error leaked")
	}
}
