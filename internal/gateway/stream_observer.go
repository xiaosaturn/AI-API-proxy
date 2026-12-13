package gateway

import (
	"bytes"
	"encoding/json"
	"math"
	"strings"

	"relay/internal/domain"
)

// Bound accounting inspection without limiting or buffering the forwarded stream.
// An oversized event is skipped and diagnosed; it is never billed from partial JSON.
const maxObservedEventBytes = 16 << 20

type streamObserver struct {
	d             domain.CallDiagnostics
	line          []byte
	lineBytes     int
	lineLastByte  byte
	data          []byte
	event         string
	oversized     bool
	images        map[string]struct{}
	messageInput  bool
	messageOutput bool
	onEvent       func([]byte)
}

func newStreamObserver(endpoint string) *streamObserver {
	protocol := "chat"
	if strings.Contains(endpoint, "/responses") {
		protocol = "responses"
	}
	if strings.HasSuffix(endpoint, "/messages") {
		protocol = "messages"
	}
	return &streamObserver{d: domain.CallDiagnostics{Version: 1, Protocol: protocol, SettlementStatus: "pending"}, images: make(map[string]struct{})}
}

// Feed accepts arbitrarily fragmented wire bytes. SSE data lines are joined per
// event, rather than assuming a network read or one data line is a complete event.
func (s *streamObserver) Feed(chunk []byte) {
	for len(chunk) > 0 {
		n := bytes.IndexByte(chunk, '\n')
		if n < 0 {
			s.appendLine(chunk)
			return
		}
		s.appendLine(chunk[:n])
		s.consumeLine()
		chunk = chunk[n+1:]
	}
}

func (s *streamObserver) appendLine(part []byte) {
	s.lineBytes += len(part)
	if len(part) > 0 {
		s.lineLastByte = part[len(part)-1]
	}
	if len(s.line)+len(s.data)+len(part) > maxObservedEventBytes {
		s.oversized = true
		s.d.ObservationError = "event_too_large"
		s.line = nil
		s.data = nil
	}
	if !s.oversized {
		s.line = append(s.line, part...)
	}
}

func (s *streamObserver) consumeLine() {
	defer func() { s.lineBytes = 0 }()
	line := bytes.TrimSuffix(s.line, []byte{'\r'})
	if s.oversized {
		if s.lineBytes == 0 || (s.lineBytes == 1 && s.lineLastByte == '\r') {
			s.dispatch()
		}
		s.line = nil
		return
	}
	if len(line) == 0 {
		s.dispatch()
		s.line = s.line[:0]
		return
	}
	if bytes.HasPrefix(line, []byte("event:")) {
		s.event = safeDiagnosticString(strings.TrimSpace(string(line[6:])))
	} else if bytes.HasPrefix(line, []byte("data:")) {
		value := bytes.TrimPrefix(line[5:], []byte{' '})
		s.data = append(s.data, value...)
		s.data = append(s.data, '\n')
	}
	s.line = s.line[:0]
}

func (s *streamObserver) Finish() {
	if len(s.line) > 0 {
		s.consumeLine()
	}
	s.dispatch()
}

func (s *streamObserver) dispatch() {
	if s.oversized {
		if s.onEvent != nil {
			s.onEvent([]byte("[SSE 事件超过诊断上限，正文已省略]"))
		}
	} else if len(s.data) > 0 {
		body := bytes.TrimSpace(s.data)
		if s.onEvent != nil {
			if json.Valid(body) || bytes.Equal(body, []byte("[DONE]")) {
				s.onEvent(append([]byte("data: "), body...))
			} else {
				s.onEvent([]byte("[SSE JSON 无法解析，正文已省略]"))
			}
		}
		s.observe(body)
	}
	s.data = s.data[:0]
	s.event = ""
	s.oversized = false
}

type observedUsage struct {
	Input         *int64 `json:"input_tokens"`
	Output        *int64 `json:"output_tokens"`
	Prompt        *int64 `json:"prompt_tokens"`
	Completion    *int64 `json:"completion_tokens"`
	CacheRead     *int64 `json:"cache_read_input_tokens"`
	CacheCreation *int64 `json:"cache_creation_input_tokens"`
	InputDetails  *struct {
		Cached int64 `json:"cached_tokens"`
	} `json:"input_tokens_details"`
	PromptDetails *struct {
		Cached int64 `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
}

type observedPayload struct {
	Type     string           `json:"type"`
	Status   string           `json:"status"`
	Usage    *observedUsage   `json:"usage"`
	Response *observedPayload `json:"response"`
	Message  *observedPayload `json:"message"`
	Error    json.RawMessage  `json:"error"`
}

func (u *observedUsage) values() (domain.Usage, bool, bool) {
	var v domain.Usage
	if u == nil {
		return v, false, false
	}
	in, out := u.Input, u.Output
	if in == nil {
		in = u.Prompt
	}
	if out == nil {
		out = u.Completion
	}
	if in != nil {
		v.InputTokens = *in
	}
	if out != nil {
		v.OutputTokens = *out
	}
	if u.InputDetails != nil {
		v.CachedInputTokens = u.InputDetails.Cached
	}
	if u.PromptDetails != nil {
		v.CachedInputTokens = u.PromptDetails.Cached
	}
	// Messages input_tokens excludes cache reads/writes; our input includes them.
	if in != nil && (u.CacheRead != nil || u.CacheCreation != nil) {
		if u.CacheRead != nil {
			if *u.CacheRead < 0 || v.InputTokens > math.MaxInt64-*u.CacheRead {
				return domain.Usage{}, false, false
			}
			v.CachedInputTokens = *u.CacheRead
			v.InputTokens += *u.CacheRead
		}
		if u.CacheCreation != nil {
			if *u.CacheCreation < 0 || v.InputTokens > math.MaxInt64-*u.CacheCreation {
				return domain.Usage{}, false, false
			}
			v.InputTokens += *u.CacheCreation
		}
	}
	valid := v.InputTokens >= 0 && v.OutputTokens >= 0 && v.CachedInputTokens >= 0 && (in == nil || v.CachedInputTokens <= v.InputTokens)
	return v, in != nil && valid, out != nil && valid
}

func (s *streamObserver) observe(body []byte) {
	if bytes.Equal(body, []byte("[DONE]")) {
		s.d.LastEvent = "[DONE]"
		if s.d.Protocol == "chat" && s.d.TerminalEvent != "error" {
			s.d.TerminalEvent = "[DONE]"
			s.d.Complete = true
		}
		return
	}
	var p observedPayload
	if json.Unmarshal(body, &p) != nil {
		s.d.ObservationError = "invalid_event_json"
		return
	}
	event := p.Type
	if event == "" {
		event = s.event
	}
	if event != "" {
		s.d.LastEvent = safeDiagnosticString(event)
	}
	if event == "error" || (len(p.Error) > 0 && string(p.Error) != "null") {
		s.d.TerminalEvent = "error"
		s.d.TransportError = "upstream_stream_error"
		return
	}
	for _, id := range parseCompletedImageCalls(body) {
		if len(s.images) < 1000 {
			s.images[safeDiagnosticString(id)] = struct{}{}
		} else {
			s.d.ObservationError = "image_count_limit"
		}
	}
	s.d.ImageCount = int64(len(s.images))
	u := p.Usage
	if p.Response != nil {
		u = p.Response.Usage
	}
	if p.Message != nil {
		u = p.Message.Usage
	}
	v, hasIn, hasOut := u.values()
	if hasIn || hasOut {
		s.d.UsageFound = true
		if !s.d.UsageFinal {
			if hasIn {
				s.d.Usage.InputTokens = v.InputTokens
				s.d.Usage.CachedInputTokens = v.CachedInputTokens
			}
			if hasOut {
				s.d.Usage.OutputTokens = v.OutputTokens
			}
		}
	}
	switch s.d.Protocol {
	case "responses":
		if event == "response.completed" || event == "response.failed" || event == "response.incomplete" {
			s.d.TerminalEvent = event
			s.d.Complete = event == "response.completed" && (p.Response == nil || p.Response.Status == "" || p.Response.Status == "completed")
			s.d.Usage = v
			s.d.UsageFinal = hasIn && hasOut
			if !s.d.Complete {
				s.d.TransportError = "upstream_response_incomplete"
			}
		}
	case "messages":
		if event == "message_start" && hasIn {
			s.d.Usage = v
			s.messageInput = true
		}
		if event == "message_delta" && hasOut {
			s.d.Usage.OutputTokens = v.OutputTokens
			s.messageOutput = true
		}
		if event == "message_stop" {
			s.d.Complete = true
			s.d.TerminalEvent = event
			s.d.UsageFinal = s.messageInput && s.messageOutput
		}
	default:
		if hasIn && hasOut {
			s.d.Usage = v
			s.d.UsageFinal = true
		}
	}
}

// Whitelist identifiers only: upstream-controlled messages must never copy secrets
// or arbitrary request content into the diagnostic summary.
func safeDiagnosticString(value string) string {
	if len(value) > 160 {
		return "invalid_identifier"
	}
	for _, ch := range value {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || strings.ContainsRune("._:/-[]", ch)) {
			return "invalid_identifier"
		}
	}
	return value
}
