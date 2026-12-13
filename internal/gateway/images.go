package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"relay/internal/billing"
	"relay/internal/domain"
	"relay/internal/imagespec"
	"relay/internal/store/postgres"
)

const (
	maxImageRequestBody  = 128 << 10
	maxImageUploadBody   = 64 << 20
	maxImageResponseBody = 384 << 20
)

type imageGenerationEnvelope struct {
	Model        string `json:"model"`
	Prompt       string `json:"prompt"`
	Size         string `json:"size"`
	Quality      string `json:"quality"`
	N            int    `json:"n"`
	OutputFormat string `json:"output_format"`
	Stream       bool   `json:"stream"`
	BillingSize  string `json:"-"`
	UpstreamSize string `json:"-"`
}

type imageUploadEnvelope struct {
	Model        string
	Size         string
	Quality      string
	OutputFormat string
	N            int
	BillingSize  string
	UpstreamSize string
}

// OpenAI image clients use "auto" as the default for size and quality. The
// relay must resolve those values before reserving credit because image prices
// are stored against concrete size/quality SKUs.
func normalizePricedImageSize(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || strings.EqualFold(value, "auto") {
		return imagespec.DefaultSize
	}
	return value
}

func normalizePricedImageQuality(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || strings.EqualFold(value, "auto") {
		return imagespec.DefaultQuality
	}
	return value
}

func (h *Handler) ImagesGenerations(w http.ResponseWriter, r *http.Request) {
	r, cancel := h.withImageRequestTimeout(r)
	defer cancel()
	started := time.Now()
	key, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	if !h.acquireConcurrencySlots(key.UserID) {
		writeOpenAIError(w, http.StatusTooManyRequests, "concurrency_limit_exceeded", "当前账号并发请求数已达上限，请稍后重试")
		return
	}
	defer h.releaseConcurrencySlots(key.UserID)
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxImageRequestBody))
	if err != nil {
		writeOpenAIError(w, http.StatusRequestEntityTooLarge, "request_too_large", "图片请求体超过 128 KiB 限制")
		return
	}
	body, envelope, err := normalizeImageGeneration(body, key.SingleUseImage)
	if err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}
	recordCallModel(w, envelope.Model)
	if len(key.ModelAllowlist) > 0 && !containsString(key.ModelAllowlist, envelope.Model) {
		writeOpenAIError(w, http.StatusForbidden, "model_not_allowed", "当前 API 密钥不允许调用该模型")
		return
	}
	var imageCost int64
	var imagePrice domain.ModelPrice
	var tokenPriced bool
	if key.SingleUseImage != nil {
		imageCost = key.SingleUseImage.MaxCostMicrousd
		if imageCost <= 0 {
			writeOpenAIError(w, http.StatusConflict, "image_key_invalid", "一次性图片密钥的计费规格无效")
			return
		}
	} else {
		price, priceErr := h.store.EffectiveImageModelPrice(r.Context(), key.UserID, envelope.Model, envelope.BillingSize, envelope.Quality)
		if priceErr != nil {
			writeOpenAIError(w, http.StatusBadRequest, "image_price_not_configured", "该图片分辨率和质量尚未配置价格或未启用")
			return
		}
		imagePrice = price
		tokenPriced = imagespec.UsesImage2Canvas(envelope.Model) && price.InputPerMillionMicrousd > 0 && price.OutputPerMillionMicrousd > 0
		// The GPT Image 2 estimate uses a different grid. For 2.5 reserve
		// its own configured per-image fallback, then settle using actual usage.
		if tokenPriced && envelope.Model == imagespec.Model {
			imageCost, err = estimatedImageGenerationCost(envelope, price)
		} else {
			imageCost, err = billing.ImageCost(int64(envelope.N), price)
		}
		if err != nil || imageCost <= 0 {
			writeOpenAIError(w, http.StatusBadRequest, "image_price_not_configured", "图片规格尚未配置有效的 Token 或单张价格")
			return
		}
	}
	channels, err := h.store.OpenAIChannelsForModel(r.Context(), envelope.Model)
	if err != nil {
		writeOpenAIError(w, http.StatusServiceUnavailable, "channel_unavailable", "没有可用于该模型的 OpenAI 渠道")
		return
	}

	var reservation postgres.Reservation
	if key.SingleUseImage != nil {
		reservation, err = h.store.ReserveSingleUseImageRequest(r.Context(), key, postgres.SingleUseImageEndpoint)
	} else {
		reservation, err = h.store.ReserveRequest(r.Context(), key.UserID, key.ID, envelope.Model, postgres.SingleUseImageEndpoint, imageCost)
	}
	if err != nil {
		switch {
		case errors.Is(err, postgres.ErrEmployeeLimit):
			writeOpenAIError(w, http.StatusPaymentRequired, "employee_limit_exceeded", "员工限额不足，请联系公司管理员")
		case errors.Is(err, postgres.ErrOrganizationDenied):
			writeOpenAIError(w, http.StatusForbidden, "organization_disabled", "公司账号或模型权限已停用")
		case errors.Is(err, postgres.ErrInsufficientBalance):
			writeOpenAIError(w, http.StatusPaymentRequired, "insufficient_balance", "余额不足，请联系管理员增加额度")
		case errors.Is(err, postgres.ErrKeyBusy):
			writeOpenAIError(w, http.StatusConflict, "key_in_use", "该一次性密钥已有请求处理中，请勿并发提交")
		case errors.Is(err, postgres.ErrKeyNeedsReconcile):
			writeOpenAIError(w, http.StatusConflict, "key_needs_review", "上次请求结果待管理员核对，请联系卖家")
		case errors.Is(err, postgres.ErrKeyConsumed):
			writeOpenAIError(w, http.StatusUnauthorized, "key_already_used", "该一次性密钥已使用或失效")
		default:
			slog.Error("reserve image request failed", "user_id", key.UserID, "api_key_id", key.ID,
				"model", envelope.Model, "endpoint", postgres.SingleUseImageEndpoint, "error", err)
			writeOpenAIError(w, http.StatusInternalServerError, "server_error", "创建图片请求失败")
		}
		return
	}
	recordCallRequestID(w, reservation.RequestID)
	upstreamResponse, channel, _, err := h.executeWithFailover(r.Context(), channels, reservation.RequestID, func(channel postgres.OpenAIChannel, upstreamKey string) (*http.Request, error) {
		upstreamRequest, err := http.NewRequestWithContext(r.Context(), http.MethodPost, channel.BaseURL+"/images/generations", bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		upstreamRequest.Header.Set("Authorization", "Bearer "+upstreamKey)
		upstreamRequest.Header.Set("Content-Type", "application/json")
		upstreamRequest.Header.Set("Accept", "application/json")
		upstreamRequest.Header.Set("User-Agent", "relay-mvp/0.1")
		copyAllowedHeader(upstreamRequest.Header, r.Header, "OpenAI-Organization")
		copyAllowedHeader(upstreamRequest.Header, r.Header, "OpenAI-Project")
		upstreamRequest.Header.Set("Idempotency-Key", upstreamIdempotencyKey(r, key.ID, reservation.RequestID))
		return upstreamRequest, nil
	})
	if err != nil {
		if !isUpstreamUnavailable(err) {
			_ = h.store.FailRequest(context.WithoutCancel(r.Context()), reservation.RequestID, "server_error", time.Since(started).Milliseconds(), false)
			writeOpenAIError(w, http.StatusInternalServerError, "server_error", "记录上游渠道失败")
			return
		}
		_ = h.store.FailRequest(context.WithoutCancel(r.Context()), reservation.RequestID, "upstream_result_uncertain", time.Since(started).Milliseconds(), true)
		writeOpenAIError(w, http.StatusBadGateway, "upstream_result_uncertain", "所有 OpenAI 渠道均不可用，上游结果不确定，请联系管理员核对")
		return
	}
	defer upstreamResponse.Body.Close()
	responseBody, readErr := io.ReadAll(io.LimitReader(upstreamResponse.Body, maxImageResponseBody+1))
	if upstreamResponse.StatusCode >= 400 {
		_ = h.store.SetOpenAIHealth(context.WithoutCancel(r.Context()), channel.ID, healthyChannelStatus(upstreamResponse.StatusCode))
		errorCode := fmt.Sprintf("upstream_%d", upstreamResponse.StatusCode)
		recordCallError(w, errorCode)
		_ = h.store.FailRequest(context.WithoutCancel(r.Context()), reservation.RequestID, errorCode, time.Since(started).Milliseconds(), false)
		copyResponseHeaders(w.Header(), upstreamResponse.Header)
		w.Header().Set("X-Relay-Request-Id", reservation.RequestID)
		w.WriteHeader(upstreamResponse.StatusCode)
		_, _ = w.Write(responseBody)
		return
	}
	if readErr != nil || len(responseBody) > maxImageResponseBody {
		_ = h.store.FailRequest(context.WithoutCancel(r.Context()), reservation.RequestID, "upstream_body_invalid", time.Since(started).Milliseconds(), true)
		writeOpenAIError(w, http.StatusBadGateway, "upstream_response_error", "图片响应读取失败，密钥已暂停，请联系卖家核对")
		return
	}
	processingCtx, cancelProcessing := h.imageProcessingContext(r.Context())
	defer cancelProcessing()
	responseBody, err = normalizeImageGenerationResponse(processingCtx, h.client, responseBody, envelope.Size, envelope.OutputFormat, envelope.Quality, envelope.N)
	if err != nil {
		slog.Error("normalize generated image dimensions failed", "request_id", reservation.RequestID,
			"target_size", envelope.Size, "output_format", envelope.OutputFormat, "error", err)
		_ = h.store.FailRequest(context.WithoutCancel(r.Context()), reservation.RequestID, "image_postprocess_failed", time.Since(started).Milliseconds(), true)
		writeOpenAIError(w, http.StatusBadGateway, "image_postprocess_failed", "图片已经生成，但无法处理为要求的精确尺寸，密钥已暂停，请联系卖家核对")
		return
	}
	responseBody, err = publishImageResponse(processingCtx, h.client, h.imagePublisher, responseBody, envelope.N)
	if err != nil {
		slog.Error("publish generated image to CDN failed", "request_id", reservation.RequestID, "error", err)
		_ = h.store.FailRequest(context.WithoutCancel(r.Context()), reservation.RequestID, "image_publish_failed", time.Since(started).Milliseconds(), true)
		writeOpenAIError(w, http.StatusBadGateway, "image_publish_failed", "图片已经生成，但上传图片存储失败，密钥已暂停，请联系卖家核对")
		return
	}
	responseBody = ensureImageResponseCreated(responseBody, time.Now())
	usage, usageFound, valid := validateImageGenerationResponse(responseBody, envelope.N)
	if !valid {
		_ = h.store.FailRequest(context.WithoutCancel(r.Context()), reservation.RequestID, "image_missing", time.Since(started).Milliseconds(), true)
		writeOpenAIError(w, http.StatusBadGateway, "upstream_response_error", "上游响应中没有有效图片，密钥已暂停，请联系卖家核对")
		return
	}
	settlement, err := imageGenerationSettlement(key.SingleUseImage != nil, tokenPriced, imageCost, usage, usageFound, imagePrice, envelope.N)
	if err != nil {
		_ = h.store.FailRequest(context.WithoutCancel(r.Context()), reservation.RequestID, "cost_calculation_failed", time.Since(started).Milliseconds(), true)
		writeOpenAIError(w, http.StatusBadGateway, "cost_calculation_failed", "图片已生成但费用计算失败，密钥已暂停，请联系卖家核对")
		return
	}
	if err := h.store.FinalizeRequest(context.WithoutCancel(r.Context()), reservation.RequestID, settlement, time.Since(started).Milliseconds(), upstreamResponse.Header.Get("X-Request-Id")); err != nil {
		_ = h.store.FailRequest(context.WithoutCancel(r.Context()), reservation.RequestID, "settlement_failed", time.Since(started).Milliseconds(), true)
		writeOpenAIError(w, http.StatusBadGateway, "settlement_failed", "图片已生成但结算失败，密钥已暂停，请联系卖家核对")
		return
	}
	_ = h.store.SetOpenAIHealth(context.WithoutCancel(r.Context()), channel.ID, true)
	copyResponseHeaders(w.Header(), upstreamResponse.Header)
	w.Header().Set("X-Relay-Request-Id", reservation.RequestID)
	w.Header().Set("X-Relay-Output-Size", envelope.Size)
	w.Header().Set("X-Relay-Upstream-Size", envelope.UpstreamSize)
	w.Header().Set("X-Relay-Billing-Source", settlement.BillingSource)
	w.WriteHeader(upstreamResponse.StatusCode)
	_, _ = w.Write(responseBody)
}

func (h *Handler) ImagesEdits(w http.ResponseWriter, r *http.Request) {
	h.proxyImageUpload(w, r, "/images/edits")
}

func (h *Handler) ImagesVariations(w http.ResponseWriter, r *http.Request) {
	h.proxyImageUpload(w, r, "/images/variations")
}

func (h *Handler) proxyImageUpload(w http.ResponseWriter, r *http.Request, endpoint string) {
	r, cancel := h.withImageRequestTimeout(r)
	defer cancel()
	started := time.Now()
	key, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	if !h.acquireConcurrencySlots(key.UserID) {
		writeOpenAIError(w, http.StatusTooManyRequests, "concurrency_limit_exceeded", "当前账号并发请求数已达上限，请稍后重试")
		return
	}
	defer h.releaseConcurrencySlots(key.UserID)
	if key.SingleUseImage != nil && endpoint != "/images/edits" {
		writeOpenAIError(w, http.StatusForbidden, "endpoint_not_allowed", "该一次性密钥仅可调用图片生成或编辑接口")
		return
	}
	contentType := r.Header.Get("Content-Type")
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxImageUploadBody))
	if err != nil {
		writeOpenAIError(w, http.StatusRequestEntityTooLarge, "request_too_large", "图片上传请求体超过 64 MiB 限制")
		return
	}
	envelope, err := parseImageUploadRequest(body, contentType, endpoint)
	if err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}
	if key.SingleUseImage != nil {
		envelope, err = applySingleUseImageUploadPolicy(envelope, key.SingleUseImage)
		if err != nil {
			writeOpenAIError(w, http.StatusBadRequest, "image_key_invalid", err.Error())
			return
		}
	}
	upstreamBody := body
	if endpoint == "/images/edits" && imagespec.UsesImage2Canvas(envelope.Model) {
		upstreamBody, err = rewriteMultipartFields(body, contentType, map[string]string{
			"model":         envelope.Model,
			"size":          envelope.UpstreamSize,
			"quality":       envelope.Quality,
			"output_format": envelope.OutputFormat,
			"n":             strconv.Itoa(envelope.N),
		})
		if err != nil || len(upstreamBody) > maxImageUploadBody {
			writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "无法规范化图片编辑请求")
			return
		}
	}
	recordCallModel(w, envelope.Model)
	if len(key.ModelAllowlist) > 0 && !containsString(key.ModelAllowlist, envelope.Model) {
		writeOpenAIError(w, http.StatusForbidden, "model_not_allowed", "当前 API 密钥不允许调用该模型")
		return
	}
	var imageCost int64
	var imagePrice domain.ModelPrice
	if key.SingleUseImage != nil {
		imageCost = key.SingleUseImage.MaxCostMicrousd
		if imageCost <= 0 {
			writeOpenAIError(w, http.StatusConflict, "image_key_invalid", "一次性图片密钥的计费规格无效")
			return
		}
	} else {
		price, priceErr := h.store.EffectiveImageModelPrice(r.Context(), key.UserID, envelope.Model, envelope.BillingSize, envelope.Quality)
		if priceErr != nil {
			writeOpenAIError(w, http.StatusBadRequest, "image_price_not_configured", "该图片分辨率和质量尚未配置价格或未启用")
			return
		}
		imagePrice = price
		imageCost, err = billing.ImageCost(int64(envelope.N), price)
		if err != nil {
			writeOpenAIError(w, http.StatusBadRequest, "image_price_not_configured", "图片规格尚未配置有效的单张价格")
			return
		}
	}
	channels, err := h.store.OpenAIChannelsForModel(r.Context(), envelope.Model)
	if err != nil {
		writeOpenAIError(w, http.StatusServiceUnavailable, "channel_unavailable", "没有可用于该模型的 OpenAI 渠道")
		return
	}
	requestEndpoint := "/v1" + endpoint
	var reservation postgres.Reservation
	if key.SingleUseImage != nil {
		reservation, err = h.store.ReserveSingleUseImageRequest(r.Context(), key, requestEndpoint)
	} else {
		reservation, err = h.store.ReserveRequest(r.Context(), key.UserID, key.ID, envelope.Model, requestEndpoint, imageCost)
	}
	if err != nil {
		switch {
		case errors.Is(err, postgres.ErrEmployeeLimit):
			writeOpenAIError(w, http.StatusPaymentRequired, "employee_limit_exceeded", "员工限额不足，请联系公司管理员")
		case errors.Is(err, postgres.ErrOrganizationDenied):
			writeOpenAIError(w, http.StatusForbidden, "organization_disabled", "公司账号或模型权限已停用")
		case errors.Is(err, postgres.ErrInsufficientBalance):
			writeOpenAIError(w, http.StatusPaymentRequired, "insufficient_balance", "余额不足，请联系管理员增加额度")
		case errors.Is(err, postgres.ErrKeyBusy):
			writeOpenAIError(w, http.StatusConflict, "key_in_use", "该一次性密钥已有请求处理中，请勿并发提交")
		case errors.Is(err, postgres.ErrKeyNeedsReconcile):
			writeOpenAIError(w, http.StatusConflict, "key_needs_review", "上次请求结果待管理员核对，请联系卖家")
		case errors.Is(err, postgres.ErrKeyConsumed):
			writeOpenAIError(w, http.StatusUnauthorized, "key_already_used", "该一次性密钥已使用或失效")
		default:
			slog.Error("reserve image request failed", "user_id", key.UserID, "api_key_id", key.ID,
				"model", envelope.Model, "endpoint", requestEndpoint, "error", err)
			writeOpenAIError(w, http.StatusInternalServerError, "server_error", "创建图片请求失败")
		}
		return
	}
	recordCallRequestID(w, reservation.RequestID)
	upstreamResponse, channel, _, err := h.executeWithFailover(r.Context(), channels, reservation.RequestID, func(channel postgres.OpenAIChannel, upstreamKey string) (*http.Request, error) {
		upstreamRequest, err := http.NewRequestWithContext(r.Context(), http.MethodPost, channel.BaseURL+endpoint, bytes.NewReader(upstreamBody))
		if err != nil {
			return nil, err
		}
		upstreamRequest.Header.Set("Authorization", "Bearer "+upstreamKey)
		upstreamRequest.Header.Set("Content-Type", contentType)
		upstreamRequest.Header.Set("Accept", "application/json")
		upstreamRequest.Header.Set("User-Agent", "relay-mvp/0.1")
		copyAllowedHeader(upstreamRequest.Header, r.Header, "OpenAI-Organization")
		copyAllowedHeader(upstreamRequest.Header, r.Header, "OpenAI-Project")
		upstreamRequest.Header.Set("Idempotency-Key", upstreamIdempotencyKey(r, key.ID, reservation.RequestID))
		return upstreamRequest, nil
	})
	if err != nil {
		if !isUpstreamUnavailable(err) {
			_ = h.store.FailRequest(context.WithoutCancel(r.Context()), reservation.RequestID, "server_error", time.Since(started).Milliseconds(), false)
			writeOpenAIError(w, http.StatusInternalServerError, "server_error", "记录上游渠道失败")
			return
		}
		_ = h.store.FailRequest(context.WithoutCancel(r.Context()), reservation.RequestID, "upstream_result_uncertain", time.Since(started).Milliseconds(), true)
		writeOpenAIError(w, http.StatusBadGateway, "upstream_result_uncertain", "所有 OpenAI 渠道均不可用，上游图片结果不确定，请联系管理员核对")
		return
	}
	defer upstreamResponse.Body.Close()
	responseBody, readErr := io.ReadAll(io.LimitReader(upstreamResponse.Body, maxImageResponseBody+1))
	copyResponseHeaders(w.Header(), upstreamResponse.Header)
	w.Header().Set("X-Relay-Request-Id", reservation.RequestID)
	if upstreamResponse.StatusCode >= 400 {
		_ = h.store.SetOpenAIHealth(context.WithoutCancel(r.Context()), channel.ID, healthyChannelStatus(upstreamResponse.StatusCode))
		errorCode := fmt.Sprintf("upstream_%d", upstreamResponse.StatusCode)
		recordCallError(w, errorCode)
		_ = h.store.FailRequest(context.WithoutCancel(r.Context()), reservation.RequestID, errorCode, time.Since(started).Milliseconds(), false)
		w.WriteHeader(upstreamResponse.StatusCode)
		_, _ = w.Write(responseBody)
		return
	}
	if readErr != nil || len(responseBody) > maxImageResponseBody {
		_ = h.store.FailRequest(context.WithoutCancel(r.Context()), reservation.RequestID, "upstream_body_invalid", time.Since(started).Milliseconds(), true)
		writeOpenAIError(w, http.StatusBadGateway, "upstream_response_error", "图片响应读取失败，请联系管理员核对")
		return
	}
	processingCtx, cancelProcessing := h.imageProcessingContext(r.Context())
	defer cancelProcessing()
	if endpoint == "/images/edits" && imagespec.UsesImage2Canvas(envelope.Model) {
		responseBody, err = normalizeImageGenerationResponse(processingCtx, h.client, responseBody, envelope.Size, envelope.OutputFormat, envelope.Quality, envelope.N)
		if err != nil {
			slog.Error("normalize edited image dimensions failed", "request_id", reservation.RequestID,
				"target_size", envelope.Size, "upstream_size", envelope.UpstreamSize,
				"output_format", envelope.OutputFormat, "error", err)
			_ = h.store.FailRequest(context.WithoutCancel(r.Context()), reservation.RequestID, "image_postprocess_failed", time.Since(started).Milliseconds(), true)
			writeOpenAIError(w, http.StatusBadGateway, "image_postprocess_failed", "图片已经编辑完成，但无法处理为要求的精确尺寸，请联系管理员核对")
			return
		}
	}
	responseBody, err = publishImageResponse(processingCtx, h.client, h.imagePublisher, responseBody, envelope.N)
	if err != nil {
		slog.Error("publish image response to CDN failed", "request_id", reservation.RequestID, "endpoint", endpoint, "error", err)
		_ = h.store.FailRequest(context.WithoutCancel(r.Context()), reservation.RequestID, "image_publish_failed", time.Since(started).Milliseconds(), true)
		writeOpenAIError(w, http.StatusBadGateway, "image_publish_failed", "图片已经生成，但上传图片存储失败，请联系管理员核对")
		return
	}
	responseBody = ensureImageResponseCreated(responseBody, time.Now())
	usage, usageFound, valid := validateImageGenerationResponse(responseBody, envelope.N)
	if !valid {
		_ = h.store.FailRequest(context.WithoutCancel(r.Context()), reservation.RequestID, "image_missing", time.Since(started).Milliseconds(), true)
		writeOpenAIError(w, http.StatusBadGateway, "upstream_response_error", "上游响应中没有有效图片，请联系管理员核对")
		return
	}
	tokenPriced := envelope.Model == imagespec.Model25 && imagePrice.InputPerMillionMicrousd > 0 && imagePrice.OutputPerMillionMicrousd > 0
	if tokenPriced && usage.InputTokens > 0 && usage.details == nil {
		// An edit includes reference images. A combined input total cannot
		// distinguish the two rates, so use the configured fallback.
		usageFound = false
	}
	settlement, err := imageGenerationSettlement(key.SingleUseImage != nil, tokenPriced, imageCost, usage, usageFound, imagePrice, envelope.N)
	if err != nil {
		_ = h.store.FailRequest(context.WithoutCancel(r.Context()), reservation.RequestID, "cost_calculation_failed", time.Since(started).Milliseconds(), true)
		writeOpenAIError(w, http.StatusBadGateway, "cost_calculation_failed", "图片已生成但费用计算失败，请联系管理员核对")
		return
	}
	if tokenPriced {
		w.Header().Set("X-Relay-Billing-Source", settlement.BillingSource)
	}
	if err := h.store.FinalizeRequest(context.WithoutCancel(r.Context()), reservation.RequestID, settlement, time.Since(started).Milliseconds(), upstreamResponse.Header.Get("X-Request-Id")); err != nil {
		_ = h.store.FailRequest(context.WithoutCancel(r.Context()), reservation.RequestID, "settlement_failed", time.Since(started).Milliseconds(), true)
		writeOpenAIError(w, http.StatusBadGateway, "settlement_failed", "图片已生成但结算失败，请联系管理员核对")
		return
	}
	_ = h.store.SetOpenAIHealth(context.WithoutCancel(r.Context()), channel.ID, true)
	if endpoint == "/images/edits" && imagespec.UsesImage2Canvas(envelope.Model) {
		w.Header().Set("X-Relay-Output-Size", envelope.Size)
		w.Header().Set("X-Relay-Upstream-Size", envelope.UpstreamSize)
	}
	w.WriteHeader(upstreamResponse.StatusCode)
	_, _ = w.Write(responseBody)
}

func parseImageUploadRequest(body []byte, contentType, endpoint string) (imageUploadEnvelope, error) {
	var envelope imageUploadEnvelope
	mediaType, parameters, err := mime.ParseMediaType(contentType)
	if err != nil || mediaType != "multipart/form-data" || strings.TrimSpace(parameters["boundary"]) == "" {
		return envelope, errors.New("请求必须使用 multipart/form-data")
	}
	reader := multipart.NewReader(bytes.NewReader(body), parameters["boundary"])
	fields := make(map[string]string)
	hasImage := false
	for {
		part, nextErr := reader.NextPart()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			return envelope, errors.New("无法解析 multipart/form-data 请求体")
		}
		name := part.FormName()
		if part.FileName() != "" {
			if name == "image" || name == "image[]" {
				hasImage = true
			}
			_, _ = io.Copy(io.Discard, part)
			_ = part.Close()
			continue
		}
		value, readErr := io.ReadAll(io.LimitReader(part, 64<<10))
		_ = part.Close()
		if readErr != nil {
			return envelope, errors.New("无法读取图片请求参数")
		}
		fields[name] = strings.TrimSpace(string(value))
	}
	if !hasImage {
		return envelope, errors.New("image 图片文件不能为空")
	}
	if endpoint == "/images/edits" && fields["prompt"] == "" {
		return envelope, errors.New("prompt 字段不能为空")
	}
	if endpoint == "/images/variations" {
		envelope.Model = fields["model"]
		if envelope.Model == "" {
			envelope.Model = "dall-e-2"
		}
		if envelope.Model != "dall-e-2" {
			return envelope, errors.New("图片变体接口仅支持 dall-e-2")
		}
		envelope.Quality = "medium"
	} else {
		envelope.Model = fields["model"]
		if envelope.Model == "" {
			envelope.Model = imagespec.Model
		}
		envelope.Quality = normalizePricedImageQuality(fields["quality"])
		if !imagespec.ValidQuality(envelope.Quality) {
			return envelope, errors.New("图片质量只能是 low、medium 或 high")
		}
	}
	envelope.Size = strings.TrimSpace(fields["size"])
	if endpoint == "/images/variations" {
		if envelope.Size == "" {
			envelope.Size = imagespec.DefaultSize
		}
		if !imagespec.ValidVariationSize(envelope.Size) {
			return envelope, errors.New("图片变体尺寸只能是 256x256、512x512 或 1024x1024")
		}
		envelope.OutputFormat = imagespec.DefaultFormat
		envelope.BillingSize = envelope.Size
		envelope.UpstreamSize = envelope.Size
	} else {
		envelope.OutputFormat = strings.ToLower(strings.TrimSpace(fields["output_format"]))
		if envelope.OutputFormat == "" {
			envelope.OutputFormat = imagespec.DefaultFormat
		}
		if !imagespec.ValidFormat(envelope.OutputFormat) {
			return envelope, errors.New("图片格式只能是 png、jpeg 或 webp")
		}
		if imagespec.UsesImage2Canvas(envelope.Model) {
			targetSize, _, sizeErr := imagespec.NormalizeTargetSize(envelope.Size)
			if sizeErr != nil {
				return envelope, sizeErr
			}
			envelope.Size = targetSize
			billingSize, billingErr := imagespec.PricedSize(envelope.Size)
			if billingErr != nil {
				return envelope, billingErr
			}
			envelope.BillingSize = billingSize
			upstreamSize, upstreamErr := imagespec.OfficialSize(envelope.Size)
			if upstreamErr != nil {
				return envelope, upstreamErr
			}
			envelope.UpstreamSize = upstreamSize
		} else {
			envelope.Size = normalizePricedImageSize(envelope.Size)
			if !imagespec.ValidSize(envelope.Size) {
				return envelope, errors.New("当前图片模型只支持 1024x1024、1536x1024 或 1024x1536")
			}
			envelope.BillingSize = envelope.Size
			envelope.UpstreamSize = envelope.Size
		}
	}
	envelope.N = imagespec.DefaultCount
	if fields["n"] != "" {
		count, parseErr := strconv.Atoi(fields["n"])
		if parseErr != nil {
			return envelope, errors.New("n 必须是整数")
		}
		envelope.N = count
	}
	if !imagespec.ValidCount(envelope.N) {
		return envelope, fmt.Errorf("图片数量需要在 1–%d 之间", imagespec.MaxCount)
	}
	if endpoint == "/images/edits" && !imagespec.ValidTargetCount(envelope.Size, envelope.N) {
		return envelope, fmt.Errorf("当前尺寸每次最多允许输出 %d 总像素，请减小图片数量或尺寸", imagespec.MaxTotalPixels)
	}
	if strings.EqualFold(fields["stream"], "true") {
		return envelope, errors.New("图片上传接口暂不支持 stream=true")
	}
	return envelope, nil
}

// applySingleUseImageUploadPolicy makes the paid order specification the
// authority for edit requests. Browser clients only need to send the product
// image and prompt; changing multipart options cannot expand the order.
func applySingleUseImageUploadPolicy(envelope imageUploadEnvelope, policy *postgres.SingleUseImagePolicy) (imageUploadEnvelope, error) {
	if policy == nil {
		return envelope, nil
	}
	if policy.Model != imagespec.Model {
		return envelope, errors.New("该密钥的图片模型不支持编辑")
	}
	targetSize, _, err := imagespec.NormalizeTargetSize(policy.ImageSize)
	if err != nil {
		return envelope, errors.New("该密钥的图片尺寸配置无效")
	}
	if !imagespec.ValidQuality(policy.Quality) {
		return envelope, errors.New("该密钥的图片质量配置无效")
	}
	if !imagespec.ValidFormat(policy.OutputFormat) {
		return envelope, errors.New("该密钥的输出格式配置无效")
	}
	if !imagespec.ValidTargetCount(targetSize, policy.ImageCount) {
		return envelope, errors.New("该密钥的图片数量或总像素配置无效")
	}
	billingSize, err := imagespec.PricedSize(targetSize)
	if err != nil {
		return envelope, errors.New("该密钥的图片计费尺寸配置无效")
	}
	upstreamSize, err := imagespec.OfficialSize(targetSize)
	if err != nil {
		return envelope, errors.New("该密钥的上游图片尺寸配置无效")
	}
	envelope.Model = policy.Model
	envelope.Size = targetSize
	envelope.Quality = policy.Quality
	envelope.OutputFormat = policy.OutputFormat
	envelope.N = policy.ImageCount
	envelope.BillingSize = billingSize
	envelope.UpstreamSize = upstreamSize
	return envelope, nil
}

// rewriteMultipartFields preserves uploaded files and unknown fields while
// replacing Relay-normalized options before forwarding the edit upstream.
func rewriteMultipartFields(body []byte, contentType string, replacements map[string]string) ([]byte, error) {
	mediaType, parameters, err := mime.ParseMediaType(contentType)
	if err != nil || mediaType != "multipart/form-data" || strings.TrimSpace(parameters["boundary"]) == "" {
		return nil, errors.New("请求必须使用 multipart/form-data")
	}
	reader := multipart.NewReader(bytes.NewReader(body), parameters["boundary"])
	var rewritten bytes.Buffer
	writer := multipart.NewWriter(&rewritten)
	if err := writer.SetBoundary(parameters["boundary"]); err != nil {
		return nil, errors.New("multipart boundary 无效")
	}
	seen := make(map[string]bool, len(replacements))
	for {
		part, nextErr := reader.NextPart()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			return nil, errors.New("无法解析 multipart/form-data 请求体")
		}
		outputPart, createErr := writer.CreatePart(part.Header)
		if createErr != nil {
			_ = part.Close()
			return nil, errors.New("无法重建 multipart/form-data 请求体")
		}
		name := part.FormName()
		replacement, replace := replacements[name]
		if replace && part.FileName() == "" {
			_, _ = io.Copy(io.Discard, part)
			_, createErr = io.WriteString(outputPart, replacement)
			seen[name] = true
		} else {
			_, createErr = io.Copy(outputPart, part)
		}
		_ = part.Close()
		if createErr != nil {
			return nil, errors.New("无法重建 multipart/form-data 请求体")
		}
	}
	for name, value := range replacements {
		if !seen[name] {
			if err := writer.WriteField(name, value); err != nil {
				return nil, errors.New("无法写入规范化图片参数")
			}
		}
	}
	if err := writer.Close(); err != nil {
		return nil, errors.New("无法完成 multipart/form-data 请求体")
	}
	return rewritten.Bytes(), nil
}

func normalizeImageGeneration(body []byte, policy *postgres.SingleUseImagePolicy) ([]byte, imageGenerationEnvelope, error) {
	var envelope imageGenerationEnvelope
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, envelope, errors.New("请求体必须是有效的 JSON")
	}
	envelope.Prompt = strings.TrimSpace(envelope.Prompt)
	if envelope.Prompt == "" {
		return nil, envelope, errors.New("prompt 字段不能为空")
	}
	if len(envelope.Prompt) > 32_000 {
		return nil, envelope, errors.New("prompt 不能超过 32000 个字节")
	}
	if envelope.Stream {
		return nil, envelope, errors.New("图片生成暂不支持 stream=true")
	}

	if policy != nil {
		if envelope.Model != "" && envelope.Model != policy.Model {
			return nil, envelope, fmt.Errorf("该密钥仅可使用 %s", policy.Model)
		}
		policySize, _, sizeErr := imagespec.NormalizeTargetSize(policy.ImageSize)
		if sizeErr != nil {
			return nil, envelope, errors.New("该密钥的图片尺寸配置无效")
		}
		if envelope.Size != "" {
			requestedSize, _, requestedErr := imagespec.NormalizeTargetSize(envelope.Size)
			if requestedErr != nil || requestedSize != policySize {
				return nil, envelope, fmt.Errorf("该密钥仅可生成 %s 图片", policySize)
			}
		}
		if envelope.Quality != "" && envelope.Quality != policy.Quality {
			return nil, envelope, fmt.Errorf("该密钥仅可使用 %s 质量", policy.Quality)
		}
		if envelope.N != 0 && envelope.N != policy.ImageCount {
			return nil, envelope, fmt.Errorf("该密钥每次必须生成 %d 张图片", policy.ImageCount)
		}
		if envelope.OutputFormat != "" && envelope.OutputFormat != policy.OutputFormat {
			return nil, envelope, fmt.Errorf("该密钥仅支持 %s 输出", policy.OutputFormat)
		}
		envelope.Model = policy.Model
		envelope.Size = policySize
		envelope.Quality = policy.Quality
		envelope.N = policy.ImageCount
		envelope.OutputFormat = policy.OutputFormat
	} else {
		if envelope.Model == "" {
			envelope.Model = imagespec.Model
		}
		if !imagespec.ValidModel(envelope.Model) {
			return nil, envelope, errors.New("当前图片接口不支持该图片模型")
		}
		targetSize, _, sizeErr := imagespec.NormalizeTargetSize(envelope.Size)
		if sizeErr != nil {
			return nil, envelope, sizeErr
		}
		envelope.Size = targetSize
		envelope.Quality = normalizePricedImageQuality(envelope.Quality)
		if envelope.N == 0 {
			envelope.N = imagespec.DefaultCount
		}
		if !imagespec.ValidCount(envelope.N) {
			return nil, envelope, fmt.Errorf("图片数量需要在 1–%d 之间", imagespec.MaxCount)
		}
		if envelope.OutputFormat == "" {
			envelope.OutputFormat = imagespec.DefaultFormat
		}
		if !imagespec.ValidQuality(envelope.Quality) {
			return nil, envelope, errors.New("图片质量只能是 low、medium 或 high")
		}
		if !imagespec.ValidFormat(envelope.OutputFormat) {
			return nil, envelope, errors.New("图片格式只能是 png、jpeg 或 webp")
		}
	}
	if !imagespec.ValidTargetCount(envelope.Size, envelope.N) {
		return nil, envelope, fmt.Errorf("当前尺寸每次最多允许输出 %d 总像素，请减小图片数量或尺寸", imagespec.MaxTotalPixels)
	}
	billingSize, sizeErr := imagespec.PricedSize(envelope.Size)
	if sizeErr != nil {
		return nil, envelope, sizeErr
	}
	envelope.BillingSize = billingSize
	envelope.UpstreamSize = billingSize
	if imagespec.UsesImage2Canvas(envelope.Model) {
		upstreamSize, upstreamErr := imagespec.OfficialSize(envelope.Size)
		if upstreamErr != nil {
			return nil, envelope, upstreamErr
		}
		envelope.UpstreamSize = upstreamSize
	}

	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, envelope, errors.New("请求体必须是 JSON 对象")
	}
	payload["model"] = envelope.Model
	payload["prompt"] = envelope.Prompt
	// GPT Image 2 receives the exact target when it already satisfies OpenAI's
	// arbitrary-size rules, otherwise the closest legal canvas. Relay verifies
	// and post-processes the result to the exact client-facing target.
	payload["size"] = envelope.UpstreamSize
	payload["quality"] = envelope.Quality
	payload["n"] = envelope.N
	payload["output_format"] = envelope.OutputFormat
	delete(payload, "stream")
	normalized, err := json.Marshal(payload)
	return normalized, envelope, err
}

type imageInputDetails struct {
	ImageTokens *int64 `json:"image_tokens"`
	TextTokens  *int64 `json:"text_tokens"`
}

type imageUsage struct {
	domain.Usage
	details *imageInputDetails
}

// Some upstreams return only one of the two component counts.
func (u imageUsage) imageInputs() (int64, bool) {
	d := u.details
	if d == nil || (d.ImageTokens == nil && d.TextTokens == nil) {
		return 0, true // Text-only generation, or no inputs.
	}
	if d.TextTokens != nil && (*d.TextTokens < 0 || *d.TextTokens > u.InputTokens) {
		return 0, false
	}
	if d.ImageTokens == nil {
		return u.InputTokens - *d.TextTokens, true
	}
	n := *d.ImageTokens
	return n, n >= 0 && n <= u.InputTokens && (d.TextTokens == nil || *d.TextTokens == u.InputTokens-n)
}

func validateImageGenerationResponse(body []byte, expectedCount int) (usage imageUsage, usageFound, ok bool) {
	parsedUsage, found := parseUsage(body)
	var response struct {
		RawUsage json.RawMessage `json:"usage"`
		Data     []struct {
			B64JSON string `json:"b64_json"`
			URL     string `json:"url"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &response); err != nil || len(response.Data) != expectedCount {
		return usage, false, false
	}
	for _, image := range response.Data {
		if strings.TrimSpace(image.B64JSON) == "" && strings.TrimSpace(image.URL) == "" {
			return usage, false, false
		}
	}
	var data struct {
		Details *imageInputDetails `json:"input_tokens_details"`
	}
	// Bad optional billing metadata must not invalidate a delivered image.
	if json.Unmarshal(response.RawUsage, &data) != nil || (data.Details != nil && data.Details.ImageTokens == nil && data.Details.TextTokens == nil) {
		data.Details = nil
	}
	return imageUsage{Usage: parsedUsage, details: data.Details}, found, true
}

func estimatedImageGenerationCost(envelope imageGenerationEnvelope, price domain.ModelPrice) (int64, error) {
	outputTokens, err := imagespec.OutputTokens(envelope.UpstreamSize, envelope.Quality)
	if err != nil {
		return 0, err
	}
	inputTokens := int64(max(utf8.RuneCountInString(envelope.Prompt), len(envelope.Prompt)/4) + 256)
	return billing.Cost(domain.Usage{
		InputTokens:  inputTokens,
		OutputTokens: outputTokens * int64(envelope.N),
	}, price)
}

func imageGenerationSettlement(singleUse, tokenPriced bool, estimatedCost int64, usage imageUsage, usageFound bool, price domain.ModelPrice, count int) (domain.RequestSettlement, error) {
	settlement := domain.RequestSettlement{
		Usage: usage.Usage, ImageCostMicrousd: estimatedCost, ImageCount: int64(count), BillingSource: "fixed_image",
	}
	if singleUse || !tokenPriced {
		return settlement, nil
	}
	settlement.BillingSource = "image_token_estimate"
	if !usageFound || usage.OutputTokens <= 0 {
		return settlement, nil
	}
	var actualCost int64
	var err error
	if price.Model == imagespec.Model25 {
		imageTokens, valid := usage.imageInputs()
		if !valid {
			return settlement, nil
		}
		actualCost, err = billing.Image25Cost(usage.Usage, imageTokens, price)
	} else {
		actualCost, err = billing.Cost(usage.Usage, price)
	}
	if err != nil || actualCost <= 0 {
		return domain.RequestSettlement{}, errors.New("calculate actual image token cost")
	}
	settlement.ImageCostMicrousd = actualCost
	settlement.BillingSource = "image_token_usage"
	return settlement, nil
}

func containsString(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}
