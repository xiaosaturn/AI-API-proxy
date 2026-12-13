package gateway

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"relay/internal/billing"
	"relay/internal/domain"
	"relay/internal/imagespec"
	"relay/internal/ratelimit"
	"relay/internal/security"
	"relay/internal/store/postgres"
	"relay/internal/upstream"
)

const defaultMaxRequestBody = 512 << 20
const maxResponseBody = 16 << 20
const defaultImagePublishTimeout = 3 * time.Minute
const defaultReservationOutputTokenCap = int64(16_384)
const maxTextReservationMicrousd = int64(2_000_000) // US$2 safety cap; settlement reconciles actual usage.
const perUserConcurrencyLimit = 4
const globalConcurrencyLimit = 60
const streamKeepaliveInterval = 10 * time.Second

const (
	// Image input is billed as tokens by the upstream, but the request carries
	// the image as a URL or Base64 payload. Do not count those transport bytes
	// as tokens; reserve a conservative per-image estimate instead.
	imageInputReservationTokens = int64(32_768)
	maxEstimatedInputTokens     = int64(512_000)
)

type Handler struct {
	store                     *postgres.Store
	cipher                    *security.Cipher
	keyHashSecret             string
	client                    *http.Client
	limiter                   *ratelimit.Limiter
	maxRequestBody            int64
	reservationOutputTokenCap int64
	upstreamBalancer          *upstreamBalancer
	imagePublisher            ImagePublisher
	imageTimeout              time.Duration
	imagePublishTimeout       time.Duration
	concurrencyMu             sync.Mutex
	userConcurrency           map[string]chan struct{}
	globalLimit               int
	userLimit                 int
}

type ImagePublisher interface {
	Publish(ctx context.Context, data []byte, contentType, extension string) (string, error)
}

func (h *Handler) acquireUserSlot(userID string) bool {
	if h.limiter != nil {
		ok, err := h.limiter.AcquireConcurrency(context.Background(), userID, h.userLimit)
		return err == nil && ok
	}
	h.concurrencyMu.Lock()
	slots := h.userConcurrency[userID]
	if slots == nil {
		slots = make(chan struct{}, h.userLimit)
		h.userConcurrency[userID] = slots
	}
	h.concurrencyMu.Unlock()
	select {
	case slots <- struct{}{}:
		return true
	default:
		return false
	}
}

func (h *Handler) acquireConcurrencySlots(userID string) bool {
	if h.limiter != nil {
		ok, err := h.limiter.AcquireConcurrency(context.Background(), "global", h.globalLimit)
		if err != nil || !ok {
			return false
		}
		ok, err = h.limiter.AcquireConcurrency(context.Background(), userID, h.userLimit)
		if err != nil || !ok {
			h.limiter.ReleaseConcurrency(context.Background(), "global")
			return false
		}
		return true
	}
	return h.acquireUserSlot(userID)
}

func (h *Handler) releaseConcurrencySlots(userID string) {
	if h.limiter != nil {
		h.limiter.ReleaseConcurrency(context.Background(), userID)
		h.limiter.ReleaseConcurrency(context.Background(), "global")
		return
	}
	h.releaseUserSlot(userID)
}

func (h *Handler) releaseUserSlot(userID string) {
	if h.limiter != nil {
		h.limiter.ReleaseConcurrency(context.Background(), userID)
		return
	}
	h.concurrencyMu.Lock()
	slots := h.userConcurrency[userID]
	h.concurrencyMu.Unlock()
	if slots != nil {
		select {
		case <-slots:
		default:
		}
	}
}

type requestTool struct {
	Type         string `json:"type"`
	Name         string `json:"name"`
	Model        string `json:"model"`
	Action       string `json:"action"`
	Size         string `json:"size"`
	Quality      string `json:"quality"`
	Background   string `json:"background"`
	Moderation   string `json:"moderation"`
	OutputFormat string `json:"output_format"`
	N            int64  `json:"n"`
	ServerLabel  string `json:"server_label"`
	ConnectorID  string `json:"connector_id"`
	SkillID      string `json:"skill_id"`
}

// jsonFieldPresence records whether a JSON field contains a non-null value
// without retaining or copying that value. This keeps compatibility detection
// cheap even when a request embeds large images or other media.
type jsonFieldPresence bool

func (p *jsonFieldPresence) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	*p = jsonFieldPresence(len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")))
	return nil
}

type requestEnvelope struct {
	Model               string            `json:"model"`
	Stream              bool              `json:"stream"`
	MaxOutputTokens     int64             `json:"max_output_tokens"`
	MaxCompletionTokens int64             `json:"max_completion_tokens"`
	MaxTokens           int64             `json:"max_tokens"`
	MaxToolCalls        int64             `json:"max_tool_calls"`
	Tools               []requestTool     `json:"tools"`
	ToolChoice          json.RawMessage   `json:"tool_choice"`
	InputPresent        jsonFieldPresence `json:"input"`
	MessagesPresent     jsonFieldPresence `json:"messages"`
}

type requestBillingPlan struct {
	textPrice    domain.ModelPrice
	imagePrice   *domain.ModelPrice
	userID       string
	imageSize    string
	imageQuality string
}

var errUsageMissing = errors.New("upstream response did not include billable usage")

type imageCallObservation struct {
	ID     string          `json:"id"`
	Type   string          `json:"type"`
	Status string          `json:"status"`
	Result json.RawMessage `json:"result"`
}

type usageContainer struct {
	Usage *struct {
		InputTokens              int64 `json:"input_tokens"`
		OutputTokens             int64 `json:"output_tokens"`
		PromptTokens             int64 `json:"prompt_tokens"`
		CompletionTokens         int64 `json:"completion_tokens"`
		CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
		CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
		InputDetails             *struct {
			CachedTokens int64 `json:"cached_tokens"`
		} `json:"input_tokens_details"`
		PromptDetails *struct {
			CachedTokens int64 `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
	} `json:"usage"`
	Response *usageContainer `json:"response"`
}

func New(store *postgres.Store, cipher *security.Cipher, hashSecret string, timeout time.Duration, limiter *ratelimit.Limiter, allowLoopbackUpstream bool, allowedPrivateCIDRs ...[]netip.Prefix) *Handler {
	return NewWithMaxRequestBody(store, cipher, hashSecret, timeout, limiter, allowLoopbackUpstream, defaultMaxRequestBody, allowedPrivateCIDRs...)
}

func NewWithMaxRequestBody(store *postgres.Store, cipher *security.Cipher, hashSecret string, timeout time.Duration, limiter *ratelimit.Limiter, allowLoopbackUpstream bool, maxRequestBody int64, allowedPrivateCIDRs ...[]netip.Prefix) *Handler {
	if maxRequestBody <= 0 {
		maxRequestBody = defaultMaxRequestBody
	}
	return &Handler{
		store:                     store,
		cipher:                    cipher,
		keyHashSecret:             hashSecret,
		client:                    upstream.NewHTTPClient(timeout, allowLoopbackUpstream, allowedPrivateCIDRs...),
		limiter:                   limiter,
		maxRequestBody:            maxRequestBody,
		reservationOutputTokenCap: defaultReservationOutputTokenCap,
		upstreamBalancer:          newUpstreamBalancer(30 * time.Second),
		imageTimeout:              timeout,
		imagePublishTimeout:       defaultImagePublishTimeout,
		userConcurrency:           make(map[string]chan struct{}),
		globalLimit:               globalConcurrencyLimit,
		userLimit:                 perUserConcurrencyLimit,
	}
}

func (h *Handler) SetConcurrencyLimits(global, perUser int) {
	if global > 0 {
		h.globalLimit = global
	}
	if perUser > 0 {
		h.userLimit = perUser
	}
}

func (h *Handler) SetImagePublisher(publisher ImagePublisher) {
	h.imagePublisher = publisher
}

func (h *Handler) SetImageRequestTimeout(timeout time.Duration) {
	if timeout > 0 {
		h.imageTimeout = timeout
	}
}

// imageProcessingContext gives post-processing its own budget. The upstream
// generation deadline is intentionally not reused: an upstream image can be
// returned at the end of the five-minute generation window and still needs
// time to download, resize, and publish to COS.
func (h *Handler) imageProcessingContext(parent context.Context) (context.Context, context.CancelFunc) {
	timeout := h.imagePublishTimeout
	if timeout <= 0 {
		timeout = defaultImagePublishTimeout
	}
	return context.WithTimeout(context.WithoutCancel(parent), timeout)
}

func (h *Handler) SetReservationOutputTokenCap(cap int64) {
	if cap > 0 && cap <= 128_000 {
		h.reservationOutputTokenCap = cap
	}
}

func (h *Handler) withImageRequestTimeout(r *http.Request) (*http.Request, context.CancelFunc) {
	if h.imageTimeout <= 0 {
		return r, func() {}
	}
	ctx, cancel := context.WithTimeout(r.Context(), h.imageTimeout)
	return r.WithContext(ctx), cancel
}

func (h *Handler) Models(w http.ResponseWriter, r *http.Request) {
	key, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	if !h.acquireConcurrencySlots(key.UserID) {
		writeOpenAIError(w, http.StatusTooManyRequests, "concurrency_limit_exceeded", "当前账号并发请求数已达上限，请稍后重试")
		return
	}
	defer h.releaseConcurrencySlots(key.UserID)
	prices, err := h.store.ActiveModelPrices(r.Context())
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "server_error", "无法加载模型列表")
		return
	}
	models := make([]map[string]any, 0, len(prices))
	seen := make(map[string]struct{}, len(prices))
	for _, price := range prices {
		if key.SingleUseImage != nil && price.Model != key.SingleUseImage.Model {
			continue
		}
		if len(key.ModelAllowlist) > 0 && !slices.Contains(key.ModelAllowlist, price.Model) {
			continue
		}
		if _, exists := seen[price.Model]; exists {
			continue
		}
		seen[price.Model] = struct{}{}
		models = append(models, map[string]any{
			"id":       price.Model,
			"object":   "model",
			"created":  price.CreatedAt.Unix(),
			"owned_by": "openai",
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": models})
}

func (h *Handler) Responses(w http.ResponseWriter, r *http.Request) {
	h.proxy(w, r, "/responses")
}

func (h *Handler) ResponsesCompact(w http.ResponseWriter, r *http.Request) {
	h.proxy(w, r, "/responses/compact")
}

func (h *Handler) ChatCompletions(w http.ResponseWriter, r *http.Request) {
	h.proxy(w, r, "/chat/completions")
}

func (h *Handler) Messages(w http.ResponseWriter, r *http.Request) {
	h.proxy(w, r, "/messages")
}

func writeGatewayError(w http.ResponseWriter, r *http.Request, status int, code, message string) {
	if r != nil && r.URL.Path == "/v1/messages" {
		recordCallError(w, code)
		errorType := code
		switch code {
		case "invalid_api_key":
			errorType = "authentication_error"
		case "account_disabled", "organization_disabled", "model_not_allowed", "endpoint_not_allowed":
			errorType = "permission_error"
		case "rate_limit_exceeded":
			errorType = "rate_limit_error"
		case "upstream_unavailable", "channel_unavailable":
			errorType = "api_error"
		}
		writeJSON(w, status, map[string]any{
			"type": "error",
			"error": map[string]string{
				"type":    errorType,
				"code":    code,
				"message": message,
			},
		})
		return
	}
	writeOpenAIError(w, status, code, message)
}

func (h *Handler) proxy(w http.ResponseWriter, r *http.Request, endpoint string) {
	started := time.Now()
	key, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	if key.SingleUseImage != nil {
		writeGatewayError(w, r, http.StatusForbidden, "endpoint_not_allowed", "该一次性密钥仅可调用图片生成或编辑接口")
		return
	}
	body, err := h.readRequestBody(w, r)
	if err != nil {
		writeGatewayError(w, r, http.StatusRequestEntityTooLarge, "request_too_large", fmt.Sprintf("请求体超过 %d MiB 限制", h.maxRequestBody>>20))
		return
	}
	var envelope requestEnvelope
	if err := json.Unmarshal(body, &envelope); err != nil {
		writeGatewayError(w, r, http.StatusBadRequest, "invalid_request_error", "请求 JSON 格式不正确")
		return
	}
	recordCallRequestSummary(w, int64(len(body)), envelope)
	if strings.TrimSpace(envelope.Model) == "" {
		writeGatewayError(w, r, http.StatusBadRequest, "invalid_request_error", "model 字段不能为空")
		return
	}
	if endpoint == "/messages" && !bool(envelope.MessagesPresent) {
		writeGatewayError(w, r, http.StatusBadRequest, "invalid_request_error", "messages 字段不能为空")
		return
	}
	upstreamEndpoint, chatCompatibility := resolveUpstreamEndpoint(endpoint, envelope)
	if chatCompatibility {
		w.Header().Set("X-Relay-Compatibility", "chat-completions")
	}
	recordCallModel(w, envelope.Model)
	if len(key.ModelAllowlist) > 0 && !slices.Contains(key.ModelAllowlist, envelope.Model) {
		writeGatewayError(w, r, http.StatusForbidden, "model_not_allowed", "当前 API 密钥不允许调用该模型")
		return
	}
	price, err := h.store.EffectiveModelPrice(r.Context(), key.UserID, envelope.Model)
	if err != nil {
		writeGatewayError(w, r, http.StatusBadRequest, "model_not_configured", "该模型尚未配置价格或未启用")
		return
	}
	billingPlan := requestBillingPlan{
		textPrice:    price,
		userID:       key.UserID,
		imageSize:    imagespec.DefaultSize,
		imageQuality: imagespec.DefaultQuality,
	}
	var imageMaxCalls int64
	if endpoint == "/responses" && !chatCompatibility {
		imageSize, imageQuality, enabled, imageErr := responseImageToolSpec(envelope)
		if imageErr != nil {
			writeGatewayError(w, r, http.StatusBadRequest, "invalid_request_error", imageErr.Error())
			return
		}
		imageRequested := responsesImageRequested(body, envelope)
		// Some Codex-compatible clients omit tools entirely and rely on the
		// upstream adapter to add image_generation. An explicit image intent is
		// still billable and must reserve the default image price before relay
		// injects the tool into the upstream request.
		if imageRequested && !enabled {
			imageSize = imagespec.DefaultSize
			imageQuality = imagespec.DefaultQuality
			enabled = true
		}
		// Codex advertises the image tool on most requests, even when the
		// current input is ordinary text. Only reserve image cost when the
		// current input asks for an image or the client explicitly selected the
		// image tool; otherwise a text-only request would freeze image budget.
		if enabled && !imageRequested {
			enabled = false
		}
		if enabled {
			if key.OrganizationID != "" && len(key.ModelAllowlist) > 0 && !slices.Contains(key.ModelAllowlist, imagespec.Model) {
				writeGatewayError(w, r, http.StatusForbidden, "model_not_allowed", "公司权限未允许 Responses 图片工具使用的图片模型")
				return
			}
			imagePrice, priceErr := h.store.EffectiveImageModelPrice(r.Context(), key.UserID, imagespec.Model, imageSize, imageQuality)
			if priceErr != nil {
				writeGatewayError(w, r, http.StatusBadRequest, "image_price_not_configured", "Responses 图片工具的尺寸和质量尚未配置价格")
				return
			}
			billingPlan.imagePrice = &imagePrice
			billingPlan.imageSize = imageSize
			billingPlan.imageQuality = imageQuality
			imageMaxCalls = envelope.MaxToolCalls
			if imageMaxCalls <= 0 {
				imageMaxCalls = 1
			}
			imageMaxCalls = min(imageMaxCalls, int64(imagespec.MaxCount))
		}
	}
	channels, err := h.store.OpenAIChannelsForModel(r.Context(), envelope.Model)
	if err != nil {
		writeGatewayError(w, r, http.StatusServiceUnavailable, "channel_unavailable", "没有可用于该模型的上游渠道")
		return
	}
	if upstreamEndpoint == "/chat/completions" && envelope.Stream {
		body, err = includeChatStreamUsage(body)
		if err != nil {
			writeGatewayError(w, r, http.StatusBadRequest, "invalid_request_error", "无法处理流式请求参数")
			return
		}
	}
	// Keep Relay's billing limit, but do not forward this optional field to
	// compatible upstreams that reject it as an unsupported parameter.
	upstreamBody := body
	if endpoint == "/responses" {
		upstreamBody, err = h.normalizeResponsesUpstreamRequest(r.Context(), body)
		if err != nil {
			writeGatewayError(w, r, http.StatusBadRequest, "invalid_request_error", err.Error())
			return
		}
		upstreamBody, _, err = forceResponsesImageToolForIntent(upstreamBody, envelope)
		if err != nil {
			writeGatewayError(w, r, http.StatusBadRequest, "invalid_request_error", "请求 JSON 格式不正确")
			return
		}
	}
	reservationAmount, err := estimateReservation(body, envelope, price, h.reservationOutputTokenCap)
	if err != nil {
		writeGatewayError(w, r, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}
	if billingPlan.imagePrice != nil {
		imageReservation, imageErr := billing.ImageCost(imageMaxCalls, *billingPlan.imagePrice)
		if imageErr != nil {
			writeGatewayError(w, r, http.StatusBadRequest, "image_price_not_configured", "Responses 图片工具价格配置无效")
			return
		}
		reservationAmount, err = addCosts(reservationAmount, imageReservation)
		if err != nil {
			writeGatewayError(w, r, http.StatusBadRequest, "invalid_request_error", "请求预留费用过高")
			return
		}
	}
	reservation, err := h.store.ReserveRequest(r.Context(), key.UserID, key.ID, envelope.Model, "/v1"+endpoint, reservationAmount)
	if err != nil {
		if errors.Is(err, postgres.ErrEmployeeLimit) {
			writeGatewayError(w, r, http.StatusPaymentRequired, "employee_limit_exceeded", "员工可用限额不足，请联系公司管理员")
			return
		}
		if errors.Is(err, postgres.ErrOrganizationDenied) {
			writeGatewayError(w, r, http.StatusForbidden, "organization_disabled", "公司账号或模型权限已停用")
			return
		}
		if errors.Is(err, postgres.ErrInsufficientBalance) {
			writeGatewayError(w, r, http.StatusPaymentRequired, "insufficient_balance", "余额不足，请联系管理员增加额度")
			return
		}
		slog.Error("reserve request failed", "user_id", key.UserID, "api_key_id", key.ID,
			"model", envelope.Model, "endpoint", "/v1"+endpoint, "error", err)
		writeGatewayError(w, r, http.StatusInternalServerError, "server_error", "创建额度预留失败")
		return
	}
	recordCallRequestID(w, reservation.RequestID)

	upstreamResponse, channel, _, err := h.executeWithFailover(r.Context(), channels, reservation.RequestID, func(channel postgres.OpenAIChannel, upstreamKey string) (*http.Request, error) {
		upstreamRequest, err := http.NewRequestWithContext(r.Context(), http.MethodPost, channel.BaseURL+upstreamEndpoint, bytes.NewReader(upstreamBody))
		if err != nil {
			return nil, err
		}
		upstreamRequest.Header.Set("Authorization", "Bearer "+upstreamKey)
		upstreamRequest.Header.Set("Content-Type", "application/json")
		upstreamRequest.Header.Set("Accept", r.Header.Get("Accept"))
		upstreamRequest.Header.Set("User-Agent", "relay-mvp/0.1")
		copyAllowedHeader(upstreamRequest.Header, r.Header, "OpenAI-Beta")
		copyAllowedHeader(upstreamRequest.Header, r.Header, "X-Client-Request-Id")
		if upstreamEndpoint == "/messages" {
			upstreamRequest.Header.Set("X-Api-Key", upstreamKey)
			copyAllowedHeader(upstreamRequest.Header, r.Header, "Anthropic-Version")
			copyAllowedHeader(upstreamRequest.Header, r.Header, "Anthropic-Beta")
			if upstreamRequest.Header.Get("Anthropic-Version") == "" {
				upstreamRequest.Header.Set("Anthropic-Version", "2023-06-01")
			}
		}
		upstreamRequest.Header.Set("Idempotency-Key", upstreamIdempotencyKey(r, key.ID, reservation.RequestID))
		return upstreamRequest, nil
	})
	if err != nil {
		code, status, message := "upstream_unavailable", http.StatusBadGateway, "所有 OpenAI 渠道暂时不可用"
		if !isUpstreamUnavailable(err) {
			code, status, message = "server_error", http.StatusInternalServerError, "记录上游渠道失败"
			slog.Error("execute upstream failover failed", "request_id", reservation.RequestID, "error", err)
		}
		_ = h.store.FailRequest(context.WithoutCancel(r.Context()), reservation.RequestID, code, time.Since(started).Milliseconds(), false)
		writeGatewayError(w, r, status, code, message)
		return
	}
	defer upstreamResponse.Body.Close()
	copyResponseHeaders(w.Header(), upstreamResponse.Header)
	w.Header().Set("X-Relay-Request-Id", reservation.RequestID)
	if upstreamResponse.StatusCode >= 400 {
		responseBody, _ := io.ReadAll(io.LimitReader(upstreamResponse.Body, maxResponseBody))
		_ = h.store.SetOpenAIHealth(context.WithoutCancel(r.Context()), channel.ID, healthyChannelStatus(upstreamResponse.StatusCode))
		errorCode := fmt.Sprintf("upstream_%d", upstreamResponse.StatusCode)
		recordCallError(w, errorCode)
		_ = h.store.FailRequest(context.WithoutCancel(r.Context()), reservation.RequestID, errorCode, time.Since(started).Milliseconds(), false)
		w.WriteHeader(upstreamResponse.StatusCode)
		_, _ = w.Write(responseBody)
		return
	}
	_ = h.store.SetOpenAIHealth(context.WithoutCancel(r.Context()), channel.ID, true)
	if envelope.Stream || strings.Contains(upstreamResponse.Header.Get("Content-Type"), "text/event-stream") {
		h.streamResponse(w, r, upstreamResponse, reservation.RequestID, billingPlan, started)
		return
	}
	h.bufferedResponse(w, r, upstreamResponse, reservation.RequestID, billingPlan, started)
}

func (h *Handler) readRequestBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	limit := h.maxRequestBody
	if limit <= 0 {
		limit = defaultMaxRequestBody
	}
	return io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
}

func (h *Handler) authenticate(w http.ResponseWriter, r *http.Request) (postgres.GatewayKey, bool) {
	authorization := strings.TrimSpace(r.Header.Get("Authorization"))
	raw := ""
	if strings.HasPrefix(strings.ToLower(authorization), "bearer ") {
		raw = strings.TrimSpace(authorization[len("Bearer "):])
	} else if r.URL.Path == "/v1/messages" {
		// Native Anthropic clients send the gateway key as x-api-key rather than
		// Authorization: Bearer. Only enable this alias on the Messages route;
		// upstream credentials are still never accepted as Relay keys.
		raw = strings.TrimSpace(r.Header.Get("X-Api-Key"))
	}
	if raw == "" {
		writeGatewayError(w, r, http.StatusUnauthorized, "invalid_api_key", "缺少 Bearer 或 x-api-key API 密钥")
		return postgres.GatewayKey{}, false
	}
	if !strings.HasPrefix(raw, security.APIKeyPrefix) {
		writeGatewayError(w, r, http.StatusUnauthorized, "invalid_api_key", "API 密钥无效")
		return postgres.GatewayKey{}, false
	}
	digest := security.Digest(h.keyHashSecret, raw)
	key, err := h.store.GatewayKeyByDigest(r.Context(), digest)
	if err != nil {
		writeGatewayError(w, r, http.StatusUnauthorized, "invalid_api_key", "API 密钥无效或已失效")
		return postgres.GatewayKey{}, false
	}
	if status, code, message, denied := gatewayKeyAccessError(key, time.Now()); denied {
		recordCallIdentity(w, key)
		writeGatewayError(w, r, status, code, message)
		return postgres.GatewayKey{}, false
	}
	recordCallIdentity(w, key)
	var member *domain.OrganizationMember
	var memberErr error
	if key.OrganizationID != "" {
		member, memberErr = h.store.OrganizationMemberForUser(r.Context(), key.UserID)
		if member == nil && memberErr == nil {
			memberErr = postgres.ErrOrganizationDenied
		}
	}
	if memberErr != nil {
		writeGatewayError(w, r, http.StatusServiceUnavailable, "organization_unavailable", "公司权限暂时无法确认")
		return postgres.GatewayKey{}, false
	}
	if member != nil {
		if member.OrganizationStatus != "active" || member.Status != "active" {
			writeGatewayError(w, r, http.StatusForbidden, "organization_disabled", "你已被禁用：公司或员工账号已停用，请联系公司管理员")
			return postgres.GatewayKey{}, false
		}
		if member.MustChangePassword {
			writeGatewayError(w, r, http.StatusForbidden, "password_change_required", "请先登录网站修改初始密码")
			return postgres.GatewayKey{}, false
		}
		for _, allowed := range [][]string{member.OrganizationModels, member.ModelAllowlist} {
			if len(allowed) == 0 {
				continue
			}
			if len(key.ModelAllowlist) == 0 {
				key.ModelAllowlist = allowed
				continue
			}
			intersection := []string{}
			for _, model := range key.ModelAllowlist {
				if slices.Contains(allowed, model) {
					intersection = append(intersection, model)
				}
			}
			if len(intersection) == 0 {
				key.ModelAllowlist = []string{"__no_authorized_model__"}
			} else {
				key.ModelAllowlist = intersection
			}
		}
	}
	if h.limiter != nil {
		allowed, remaining, err := h.limiter.AllowRPM(r.Context(), key.ID, key.RPMLimit)
		if err != nil {
			writeGatewayError(w, r, http.StatusServiceUnavailable, "rate_limit_unavailable", "限流服务暂不可用")
			return postgres.GatewayKey{}, false
		}
		w.Header().Set("X-RateLimit-Limit-Requests", fmt.Sprint(key.RPMLimit))
		w.Header().Set("X-RateLimit-Remaining-Requests", fmt.Sprint(remaining))
		if !allowed {
			writeGatewayError(w, r, http.StatusTooManyRequests, "rate_limit_exceeded", "请求频率超过当前 API 密钥限制")
			return postgres.GatewayKey{}, false
		}
	}
	h.store.TouchAPIKey(context.WithoutCancel(r.Context()), key.ID)
	return key, true
}

func gatewayKeyAccessError(key postgres.GatewayKey, now time.Time) (int, string, string, bool) {
	if key.UserStatus == "disabled" {
		return http.StatusForbidden, "account_disabled", "你已被禁用，当前 API Key 已暂停调用，请联系管理员恢复", true
	}
	if key.Status != "active" || (key.ExpiresAt != nil && key.ExpiresAt.Before(now)) {
		return http.StatusUnauthorized, "invalid_api_key", "API 密钥无效或已失效", true
	}
	return 0, "", "", false
}

func (h *Handler) bufferedResponse(w http.ResponseWriter, r *http.Request, upstream *http.Response, requestID string, plan requestBillingPlan, started time.Time) {
	d := diagnosticFor(w, r.URL.Path, upstream.Header.Get("X-Request-Id"))
	responseLimit := int64(maxResponseBody)
	if plan.imagePrice != nil {
		responseLimit = maxImageResponseBody
	}
	body, err := io.ReadAll(io.LimitReader(upstream.Body, responseLimit+1))
	if err != nil || int64(len(body)) > responseLimit {
		d.TransportError = "upstream_body_invalid"
		h.markUncertain(w, r, requestID, "upstream_body_invalid", started, d)
		writeGatewayError(w, r, http.StatusBadGateway, "upstream_response_error", "上游响应读取失败")
		return
	}
	if r.URL.Path == "/v1/responses" {
		processingCtx, cancelProcessing := h.imageProcessingContext(r.Context())
		rewritten, _, rewriteErr := h.rewriteResponsesImageBody(processingCtx, body, plan.imageSize)
		cancelProcessing()
		if rewriteErr != nil {
			d.ImageCount = int64(len(parseCompletedImageCalls(body)))
			if errors.Is(rewriteErr, errImageDataMissing) {
				h.markUncertain(w, r, requestID, "image_response_invalid", started, d)
				writeGatewayError(w, r, http.StatusBadGateway, "image_response_invalid", rewriteErr.Error())
				return
			}
			h.markUncertain(w, r, requestID, "image_publish_failed", started, d)
			writeGatewayError(w, r, http.StatusBadGateway, "image_publish_failed", "图片已经生成，但上传图片存储失败，密钥已暂停，请联系管理员核对")
			return
		}
		body = rewritten
	}
	d.Complete = true
	d.TerminalEvent = "json_response"
	d.Usage, d.UsageFound = parseUsage(body)
	d.UsageFinal = d.UsageFound
	d.ImageCount = int64(len(parseCompletedImageCalls(body)))
	h.settleObserved(w, r, requestID, plan, started, d)
	w.WriteHeader(upstream.StatusCode)
	_, _ = w.Write(body)
}

func (h *Handler) streamResponse(w http.ResponseWriter, r *http.Request, upstream *http.Response, requestID string, plan requestBillingPlan, started time.Time) {
	defer upstream.Body.Close()
	observer := newStreamObserver(r.URL.Path)
	if w.Header().Get("X-Relay-Compatibility") == "chat-completions" {
		observer = newStreamObserver("/v1/chat/completions")
	}
	d := &observer.d
	d.UpstreamRequestID = safeDiagnosticString(upstream.Header.Get("X-Request-Id"))
	if writer, ok := w.(*callLogWriter); ok {
		writer.diagnostics = d
		writer.streamCaptureHandled = true
		observer.onEvent = writer.captureResponse
	}
	// Keep long-running Responses and Chat Completions requests alive while the
	// upstream is thinking. The comment is valid SSE and is ignored by clients,
	// but gives Caddy/Nginx and Codex a regular downstream byte to observe.
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", "text/event-stream")
	}
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(upstream.StatusCode)
	controller := http.NewResponseController(w)
	flush := func() error {
		err := controller.Flush()
		if errors.Is(err, http.ErrNotSupported) {
			return nil
		}
		return err
	}
	if err := flush(); err != nil {
		d.TransportError = "client_disconnected"
		h.markUncertain(w, r, requestID, d.TransportError, started, d)
		return
	}
	reader := bufio.NewReaderSize(upstream.Body, 32*1024)
	type streamReadResult struct {
		line []byte
		err  error
	}
	readResults := make(chan streamReadResult, 1)
	readDone := make(chan struct{})
	defer close(readDone)
	go func() {
		for {
			line, err := reader.ReadSlice('\n')
			result := streamReadResult{line: append([]byte(nil), line...), err: err}
			select {
			case readResults <- result:
			case <-readDone:
				return
			}
			if err != nil && !errors.Is(err, bufio.ErrBufferFull) {
				return
			}
		}
	}()
	var pendingLine []byte
	responseLimit := int64(maxResponseBody)
	if plan.imagePrice != nil {
		responseLimit = maxImageResponseBody
	}
	writeStreamChunk := func(raw []byte) bool {
		chunk := raw
		if r.URL.Path == "/v1/responses" {
			processingCtx, cancelProcessing := h.imageProcessingContext(r.Context())
			rewritten, rewriteErr := h.rewriteResponsesSSELine(processingCtx, raw, plan.imageSize)
			cancelProcessing()
			if rewriteErr != nil {
				// Never forward an attachment:// reference or an upstream URL when
				// the image bytes could not be normalized. The stream has already
				// started, so return a structured SSE error and terminate it.
				d.TransportError = "image_response_invalid"
				errorPayload, _ := json.Marshal(map[string]any{
					"type": "error",
					"error": map[string]string{
						"type":    "image_response_invalid",
						"code":    "image_response_invalid",
						"message": rewriteErr.Error(),
					},
				})
				chunk = append([]byte("data: "), errorPayload...)
				chunk = append(chunk, '\n', '\n')
				observer.Feed(chunk)
				if n, writeErr := w.Write(chunk); writeErr != nil || n != len(chunk) {
					return false
				}
				_ = flush()
				return false
			} else {
				chunk = rewritten
			}
		}
		observer.Feed(chunk)
		n, writeErr := w.Write(chunk)
		if writeErr != nil || n != len(chunk) {
			d.TransportError = "client_disconnected"
			return false
		}
		if flushErr := flush(); flushErr != nil {
			d.TransportError = "client_disconnected"
			return false
		}
		return true
	}
	writeKeepalive := func() bool {
		const keepalive = ": relay-keepalive\n\n"
		if n, err := io.WriteString(w, keepalive); err != nil || n != len(keepalive) {
			d.TransportError = "client_disconnected"
			return false
		}
		if err := flush(); err != nil {
			d.TransportError = "client_disconnected"
			return false
		}
		return true
	}
	keepalive := time.NewTicker(streamKeepaliveInterval)
	defer keepalive.Stop()
	streamDone := false
	for !streamDone {
		select {
		case <-r.Context().Done():
			d.TransportError = "client_disconnected"
			streamDone = true
		case <-keepalive.C:
			if !d.Complete && !writeKeepalive() {
				streamDone = true
			}
		case result := <-readResults:
			line, err := result.line, result.err
			if len(line) > 0 {
				pendingLine = append(pendingLine, line...)
				if int64(len(pendingLine)) > responseLimit {
					d.TransportError = "upstream_body_invalid"
					streamDone = true
				}
				if !streamDone && bytes.HasSuffix(line, []byte{'\n'}) {
					if !writeStreamChunk(pendingLine) {
						streamDone = true
					}
					pendingLine = pendingLine[:0]
				}
			}
			if !streamDone && err != nil && !errors.Is(err, bufio.ErrBufferFull) {
				if len(pendingLine) > 0 && d.TransportError == "" {
					if !writeStreamChunk(pendingLine) {
						streamDone = true
					}
					pendingLine = pendingLine[:0]
				}
				if errors.Is(err, io.EOF) {
					err = nil
				}
				if code := streamTransportError(r.Context(), err, false); code != "" {
					d.TransportError = code
				}
				streamDone = true
			}
		}
	}
	observer.Finish()
	// Close promptly on downstream failure: never continue generating in the
	// background. Final evidence already received can still be settled safely.
	_ = upstream.Body.Close()
	if !d.Complete {
		if d.TransportError == "" {
			d.TransportError = "upstream_stream_incomplete"
		}
		h.markUncertain(w, r, requestID, d.TransportError, started, d)
		return
	}
	if d.TransportError != "" {
		recordCallError(w, d.TransportError)
	}
	h.settleObserved(w, r, requestID, plan, started, d)
}

func (h *Handler) settlementCost(ctx context.Context, plan requestBillingPlan, usage domain.Usage, usageFound bool, imageCount int64) (domain.RequestSettlement, error) {
	return settlementCostWithFallback(ctx, plan, usage, usageFound, imageCount, h.store.EffectiveImageModelPrice)
}

func settlementCostWithFallback(
	ctx context.Context,
	plan requestBillingPlan,
	usage domain.Usage,
	usageFound bool,
	imageCount int64,
	loadImagePrice func(context.Context, string, string, string, string) (domain.ModelPrice, error),
) (domain.RequestSettlement, error) {
	if imageCount > 0 && plan.imagePrice == nil {
		size := strings.TrimSpace(plan.imageSize)
		if size == "" {
			size = imagespec.DefaultSize
		}
		quality := strings.TrimSpace(plan.imageQuality)
		if quality == "" {
			quality = imagespec.DefaultQuality
		}
		price, err := loadImagePrice(ctx, plan.userID, imagespec.Model, size, quality)
		if err != nil {
			return domain.RequestSettlement{}, fmt.Errorf("load fallback image price for %s/%s: %w", size, quality, err)
		}
		plan.imagePrice = &price
	}
	return plan.settlementCost(usage, usageFound, imageCount)
}

func responseImageToolSpec(envelope requestEnvelope) (size, quality string, enabled bool, err error) {
	for _, tool := range envelope.Tools {
		if tool.Type != "image_generation" {
			continue
		}
		size = normalizePricedImageSize(tool.Size)
		quality = normalizePricedImageQuality(tool.Quality)
		if !imagespec.ValidSize(size) {
			return "", "", false, errors.New("Responses 图片工具的 size 暂不支持")
		}
		if !imagespec.ValidQuality(quality) {
			return "", "", false, errors.New("Responses 图片工具的 quality 暂不支持")
		}
		return size, quality, true, nil
	}
	return "", "", false, nil
}

func (plan requestBillingPlan) settlementCost(usage domain.Usage, usageFound bool, imageCount int64) (domain.RequestSettlement, error) {
	settlement := domain.RequestSettlement{Usage: usage, ImageCount: imageCount}
	var err error
	if usageFound {
		settlement.TextCostMicrousd, err = billing.Cost(usage, plan.textPrice)
		if err != nil {
			return domain.RequestSettlement{}, err
		}
	}
	if imageCount > 0 {
		if plan.imagePrice == nil {
			return domain.RequestSettlement{}, errors.New("image output was returned without an image billing price")
		}
		settlement.ImageCostMicrousd, err = billing.ImageCost(imageCount, *plan.imagePrice)
		if err != nil {
			return domain.RequestSettlement{}, err
		}
	}
	if !usageFound {
		if imageCount == 0 {
			return domain.RequestSettlement{}, errUsageMissing
		}
		settlement.BillingSource = "image_only"
		return settlement, nil
	}
	if imageCount > 0 {
		settlement.BillingSource = "token_and_image"
	} else {
		settlement.BillingSource = "token_usage"
	}
	return settlement, nil
}

func addCosts(left, right int64) (int64, error) {
	if left < 0 || right < 0 || left > math.MaxInt64-right {
		return 0, errors.New("cost overflows int64")
	}
	return left + right, nil
}

func parseCompletedImageCalls(body []byte) []string {
	trimmed := bytes.TrimSpace(body)
	if bytes.HasPrefix(trimmed, []byte("data:")) {
		trimmed = bytes.TrimSpace(bytes.TrimPrefix(trimmed, []byte("data:")))
	}
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("[DONE]")) {
		return nil
	}
	var payload struct {
		Type     string                 `json:"type"`
		ItemID   string                 `json:"item_id"`
		Item     imageCallObservation   `json:"item"`
		Output   []imageCallObservation `json:"output"`
		Response *struct {
			Output []imageCallObservation `json:"output"`
		} `json:"response"`
	}
	if err := json.Unmarshal(trimmed, &payload); err != nil {
		return nil
	}
	seen := make(map[string]struct{})
	if payload.Type == "response.image_generation_call.completed" && payload.ItemID != "" {
		seen[payload.ItemID] = struct{}{}
	}
	addImageCall := func(item imageCallObservation, fallback string) {
		if item.Type != "image_generation_call" || (item.Status != "completed" && len(item.Result) == 0) {
			return
		}
		key := item.ID
		if key == "" {
			key = fallback
		}
		seen[key] = struct{}{}
	}
	addImageCall(payload.Item, "item")
	for index, item := range payload.Output {
		addImageCall(item, fmt.Sprintf("output-%d", index))
	}
	if payload.Response != nil {
		for index, item := range payload.Response.Output {
			addImageCall(item, fmt.Sprintf("response-output-%d", index))
		}
	}
	result := make([]string, 0, len(seen))
	for key := range seen {
		result = append(result, key)
	}
	return result
}

func parseUsage(body []byte) (domain.Usage, bool) {
	var container usageContainer
	if err := json.Unmarshal(body, &container); err != nil {
		return domain.Usage{}, false
	}
	if container.Usage == nil && container.Response != nil {
		container = *container.Response
	}
	if container.Usage == nil {
		return domain.Usage{}, false
	}
	input := container.Usage.InputTokens
	output := container.Usage.OutputTokens
	cached := int64(0)
	if input == 0 {
		input = container.Usage.PromptTokens
	}
	if output == 0 {
		output = container.Usage.CompletionTokens
	}
	if container.Usage.InputDetails != nil {
		cached = container.Usage.InputDetails.CachedTokens
	} else if container.Usage.PromptDetails != nil {
		cached = container.Usage.PromptDetails.CachedTokens
	}
	// Anthropic Messages reports cache reads and cache writes separately, while
	// its input_tokens value excludes both. Keep billing consistent with the
	// streaming observer by adding both to total input and discounting reads.
	if container.Usage.CacheReadInputTokens > 0 {
		cached = container.Usage.CacheReadInputTokens
		input += container.Usage.CacheReadInputTokens
	}
	if container.Usage.CacheCreationInputTokens > 0 {
		input += container.Usage.CacheCreationInputTokens
	}
	usage := domain.Usage{InputTokens: input, CachedInputTokens: cached, OutputTokens: output}
	if usage.InputTokens == 0 && usage.CachedInputTokens == 0 && usage.OutputTokens == 0 {
		return domain.Usage{}, false
	}
	return usage, true
}

func parseSSEUsage(line []byte) (domain.Usage, bool) {
	trimmed := bytes.TrimSpace(line)
	if !bytes.HasPrefix(trimmed, []byte("data:")) {
		return domain.Usage{}, false
	}
	payload := bytes.TrimSpace(bytes.TrimPrefix(trimmed, []byte("data:")))
	if bytes.Equal(payload, []byte("[DONE]")) {
		return domain.Usage{}, false
	}
	return parseUsage(payload)
}

func estimateReservation(body []byte, envelope requestEnvelope, price domain.ModelPrice, outputCaps ...int64) (int64, error) {
	maxOutput := envelope.MaxOutputTokens
	if maxOutput <= 0 {
		maxOutput = envelope.MaxCompletionTokens
	}
	if maxOutput <= 0 {
		maxOutput = envelope.MaxTokens
	}
	if maxOutput <= 0 {
		// Most interactive requests finish well below 2K output tokens. Keep
		// the implicit reservation modest; callers can opt into a larger
		// reservation explicitly with max_output_tokens/max_tokens.
		maxOutput = 2048
	}
	if maxOutput > 128_000 {
		return 0, errors.New("输出 Token 上限不能超过 128000")
	}
	reservationOutput := maxOutput
	outputCap := defaultReservationOutputTokenCap
	if len(outputCaps) > 0 && outputCaps[0] > 0 {
		outputCap = outputCaps[0]
	}
	if reservationOutput > outputCap {
		reservationOutput = outputCap
	}
	// The request may contain large Base64 images. Estimating input from raw
	// body bytes treats every encoded byte as a Token and can reject users who
	// have enough balance. Estimate text content and image inputs separately;
	// unused reservation is returned after real usage arrives.
	estimatedInput := estimateReservationInputTokens(body)
	cost, err := billing.Cost(domain.Usage{InputTokens: estimatedInput, OutputTokens: reservationOutput}, price)
	if err != nil {
		return 0, err
	}
	if cost > maxTextReservationMicrousd {
		cost = maxTextReservationMicrousd
	}
	return max(1, cost), nil
}

func estimateReservationInputTokens(body []byte) int64 {
	var payload any
	if err := json.Unmarshal(body, &payload); err != nil {
		// estimateReservation is normally called after the request JSON has been
		// decoded. Keep a safe fallback for direct callers and older integrations.
		return int64(len(body) + 32)
	}
	tokens := estimateJSONInputTokens(payload, "") + 32
	if tokens < 1 {
		return 1
	}
	if tokens > maxEstimatedInputTokens {
		return maxEstimatedInputTokens
	}
	return tokens
}

func estimateJSONInputTokens(value any, key string) int64 {
	switch typed := value.(type) {
	case string:
		if isImageInputValue(key, typed) {
			return imageInputReservationTokens
		}
		return estimatedTextTokens(typed)
	case []any:
		tokens := int64(1)
		for _, item := range typed {
			tokens += estimateJSONInputTokens(item, key)
		}
		return tokens
	case map[string]any:
		tokens := int64(1)
		for childKey, child := range typed {
			tokens += estimatedTextTokens(childKey)
			tokens += estimateJSONInputTokens(child, childKey)
		}
		return tokens
	default:
		return 1
	}
}

// English prose and source code commonly use multiple ASCII characters per
// token, while CJK text is much closer to one rune per token. Counting every
// ASCII rune as a token can over-reserve long Codex conversations by 2-4x, so
// keep a conservative two-characters-per-token estimate without discounting
// non-ASCII text.
func estimatedTextTokens(value string) int64 {
	var ascii, nonASCII int64
	for _, character := range value {
		if character <= unicode.MaxASCII {
			ascii++
		} else {
			nonASCII++
		}
	}
	return max(1, nonASCII+(ascii+1)/2)
}

func isImageInputValue(key, value string) bool {
	trimmed := strings.TrimSpace(value)
	lowerValue := strings.ToLower(trimmed)
	if strings.HasPrefix(lowerValue, "data:image/") {
		return true
	}
	lowerKey := strings.ToLower(strings.TrimSpace(key))
	if !strings.Contains(lowerKey, "image") {
		return false
	}
	return strings.HasPrefix(lowerValue, "http://") || strings.HasPrefix(lowerValue, "https://") || len(trimmed) > 1024
}

func includeChatStreamUsage(body []byte) ([]byte, error) {
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	streamOptions, _ := payload["stream_options"].(map[string]any)
	if streamOptions == nil {
		streamOptions = make(map[string]any)
	}
	streamOptions["include_usage"] = true
	payload["stream_options"] = streamOptions
	return json.Marshal(payload)
}

func resolveUpstreamEndpoint(requested string, envelope requestEnvelope) (string, bool) {
	if requested == "/responses" && bool(envelope.MessagesPresent) && !bool(envelope.InputPresent) {
		return "/chat/completions", true
	}
	return requested, false
}

func copyAllowedHeader(destination, source http.Header, name string) {
	if value := strings.TrimSpace(source.Get(name)); value != "" {
		destination.Set(name, value)
	}
}

func copyResponseHeaders(destination, source http.Header) {
	for _, name := range []string{
		"Content-Type",
		"Cache-Control",
		"OpenAI-Processing-Ms",
		"X-Request-Id",
		"Request-Id",
		"Retry-After",
		"Anthropic-Ratelimit-Requests-Limit",
		"Anthropic-Ratelimit-Requests-Remaining",
		"Anthropic-Ratelimit-Requests-Reset",
		"Anthropic-Ratelimit-Tokens-Limit",
		"Anthropic-Ratelimit-Tokens-Remaining",
		"Anthropic-Ratelimit-Tokens-Reset",
	} {
		if value := source.Get(name); value != "" {
			destination.Set(name, value)
		}
	}
	destination.Set("X-Content-Type-Options", "nosniff")
}

func writeOpenAIError(w http.ResponseWriter, status int, code, message string) {
	recordCallError(w, code)
	writeJSON(w, status, map[string]any{"error": map[string]any{"message": message, "type": code, "code": code}})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
