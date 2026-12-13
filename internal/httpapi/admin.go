package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/go-chi/chi/v5"

	"relay/internal/billing"
	"relay/internal/domain"
	"relay/internal/imagespec"
	"relay/internal/security"
	"relay/internal/store/postgres"
	"relay/internal/upstream"
)

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.store.ListUsers(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "无法加载用户列表")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": users})
}

func (s *Server) updateUserNote(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Note string `json:"note"`
	}
	if err := decodeJSON(w, r, &input, 16<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	input.Note = strings.TrimSpace(input.Note)
	if len([]rune(input.Note)) > 200 {
		writeError(w, http.StatusBadRequest, "invalid_note", "用户备注不能超过 200 个字符")
		return
	}
	userID := chiURLParam(r, "userID")
	if err := s.store.UpdateUserNote(r.Context(), userID, input.Note); err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "用户不存在")
			return
		}
		writeError(w, http.StatusInternalServerError, "server_error", "更新用户备注失败")
		return
	}
	_ = s.store.Audit(r.Context(), currentUser(r).ID, "user.note_update", "user", userID, map[string]any{"note": input.Note})
	writeJSON(w, http.StatusOK, map[string]any{"note": input.Note})
}

func (s *Server) updateUserStatus(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Status string `json:"status"`
	}
	if err := decodeJSON(w, r, &input, 16<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	input.Status = strings.TrimSpace(input.Status)
	if input.Status != "active" && input.Status != "disabled" {
		writeError(w, http.StatusBadRequest, "invalid_status", "用户状态只能是 active 或 disabled")
		return
	}
	userID := chiURLParam(r, "userID")
	err := s.store.UpdateUserStatus(r.Context(), userID, input.Status)
	if errors.Is(err, postgres.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "用户不存在")
		return
	}
	if errors.Is(err, postgres.ErrAdminStatusProtected) {
		writeError(w, http.StatusConflict, "admin_status_protected", "管理员账号不能在用户列表中禁用")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "更新用户状态失败")
		return
	}
	action := "user.enable"
	if input.Status == "disabled" {
		action = "user.disable"
	}
	_ = s.store.Audit(r.Context(), currentUser(r).ID, action, "user", userID, map[string]any{
		"status": input.Status,
	})
	writeJSON(w, http.StatusOK, map[string]any{"status": input.Status})
}

func (s *Server) listWalletAdjustments(w http.ResponseWriter, r *http.Request) {
	filter, err := parseHistoryQuery(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_filter", err.Error())
		return
	}
	items, page, err := s.store.ListWalletAdjustments(r.Context(), filter)
	if errors.Is(err, postgres.ErrInvalidCursor) || errors.Is(err, postgres.ErrInvalidFilter) {
		writeError(w, http.StatusBadRequest, "invalid_filter", "筛选条件或分页位置无效")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "无法加载额度调整记录")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "pagination": page})
}

func (s *Server) listAPICallLogs(w http.ResponseWriter, r *http.Request) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status != "" && status != "success" && status != "failed" {
		writeError(w, http.StatusBadRequest, "invalid_status", "调用状态只能是 success 或 failed")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, page, err := s.store.ListAPICallLogsPage(r.Context(), status, strings.TrimSpace(r.URL.Query().Get("cursor")), limit)
	if errors.Is(err, postgres.ErrInvalidCursor) {
		writeError(w, http.StatusBadRequest, "invalid_filter", "分页位置无效")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "无法加载调用日志")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "pagination": page})
}

func (s *Server) apiCallLogDetail(w http.ResponseWriter, r *http.Request) {
	item, err := s.store.APICallLogByID(r.Context(), chi.URLParam(r, "logID"))
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "调用日志不存在")
			return
		}
		writeError(w, http.StatusInternalServerError, "server_error", "无法加载调用日志详情")
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) replayAPICallLog(w http.ResponseWriter, r *http.Request) {
	item, err := s.store.APICallLogByID(r.Context(), chi.URLParam(r, "logID"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "调用日志不存在")
		return
	}
	if item.Status != "failed" || item.RequestBody == "" || item.RequestTruncated || strings.Contains(item.RequestBody, "[已省略") || strings.Contains(item.RequestBody, "[内容过长") || strings.Contains(item.RequestBody, "multipart/form-data") {
		writeError(w, http.StatusBadRequest, "replay_not_allowed", "仅支持重放正文完整且未省略内容的失败 JSON 请求")
		return
	}
	var payload any
	if err := json.Unmarshal([]byte(item.RequestBody), &payload); err != nil {
		writeError(w, http.StatusBadRequest, "replay_not_allowed", "请求正文不是有效 JSON，不能重放")
		return
	}
	ciphertext, err := s.store.APIKeyCiphertext(r.Context(), item.UserID, item.APIKeyID)
	if err != nil {
		writeError(w, http.StatusBadRequest, "replay_not_allowed", "原 API 密钥已不可用，不能重放")
		return
	}
	secret, err := s.cipher.Decrypt(ciphertext)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "无法读取原 API 密钥")
		return
	}
	replay := httptest.NewRequest(item.Method, item.Endpoint, bytes.NewReader([]byte(item.RequestBody)))
	replay.Header.Set("Authorization", "Bearer "+secret)
	replay.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	switch item.Endpoint {
	case "/v1/responses":
		s.gateway.Responses(recorder, replay)
	case "/v1/responses/compact":
		s.gateway.ResponsesCompact(recorder, replay)
	case "/v1/chat/completions":
		s.gateway.ChatCompletions(recorder, replay)
	case "/v1/messages":
		s.gateway.Messages(recorder, replay)
	default:
		writeError(w, http.StatusBadRequest, "replay_not_allowed", "该接口暂不支持安全重放")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"replayed": true, "http_status": recorder.Code, "body": recorder.Body.String()})
}

func parseHistoryQuery(r *http.Request) (postgres.HistoryFilter, error) {
	query := r.URL.Query()
	filter := postgres.HistoryFilter{
		UserID: strings.TrimSpace(query.Get("user_id")),
		Cursor: strings.TrimSpace(query.Get("cursor")),
	}
	filter.Limit, _ = strconv.Atoi(query.Get("limit"))
	for raw, destination := range map[string]**time.Time{"from": &filter.From, "to": &filter.To} {
		value := strings.TrimSpace(query.Get(raw))
		if value == "" {
			continue
		}
		parsed, err := time.Parse(time.RFC3339, value)
		if err != nil {
			return postgres.HistoryFilter{}, errors.New("时间筛选格式不正确")
		}
		*destination = &parsed
	}
	if filter.From != nil && filter.To != nil && filter.From.After(*filter.To) {
		return postgres.HistoryFilter{}, errors.New("开始时间不能晚于结束时间")
	}
	return filter, nil
}

func (s *Server) listAdminUsage(w http.ResponseWriter, r *http.Request) {
	history, err := parseHistoryQuery(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_filter", err.Error())
		return
	}
	filter := postgres.RequestHistoryFilter{
		HistoryFilter: history,
		Status:        strings.TrimSpace(r.URL.Query().Get("status")),
		Model:         strings.TrimSpace(r.URL.Query().Get("model")),
		Endpoint:      strings.TrimSpace(r.URL.Query().Get("endpoint")),
	}
	items, page, err := s.store.ListAdminRequests(r.Context(), filter)
	if errors.Is(err, postgres.ErrInvalidCursor) || errors.Is(err, postgres.ErrInvalidFilter) {
		writeError(w, http.StatusBadRequest, "invalid_filter", "筛选条件或分页位置无效")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "无法加载全部用户用量")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "pagination": page})
}

func (s *Server) creditUser(w http.ResponseWriter, r *http.Request) {
	var input struct {
		AmountMicrousd int64  `json:"amount_microusd"`
		Note           string `json:"note"`
	}
	if err := decodeJSON(w, r, &input, 16<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if input.AmountMicrousd == 0 || input.AmountMicrousd > 100_000_000_000 || input.AmountMicrousd < -100_000_000_000 {
		writeError(w, http.StatusBadRequest, "invalid_amount", "额度调整值无效")
		return
	}
	input.Note = strings.TrimSpace(input.Note)
	if len(input.Note) < 3 || len(input.Note) > 200 {
		writeError(w, http.StatusBadRequest, "invalid_note", "请填写 3–200 个字符的调整原因")
		return
	}
	userID := chiURLParam(r, "userID")
	balance, err := s.store.CreditUser(r.Context(), currentUser(r).ID, userID, input.AmountMicrousd, input.Note)
	if err != nil {
		if errors.Is(err, postgres.ErrOrganizationDenied) {
			writeError(w, 409, "organization_wallet_required", "此用户使用公司钱包，请在公司管理中调整公司额度")
			return
		}
		if errors.Is(err, postgres.ErrInsufficientBalance) {
			writeError(w, http.StatusConflict, "insufficient_balance", "扣减后余额不能小于零")
			return
		}
		writeError(w, http.StatusInternalServerError, "server_error", "调整额度失败")
		return
	}
	_ = s.store.Audit(r.Context(), currentUser(r).ID, "wallet.adjust", "user", userID, map[string]any{"amount_microusd": input.AmountMicrousd, "note": input.Note})
	writeJSON(w, http.StatusOK, map[string]any{"balance_microusd": balance})
}

func (s *Server) resetUserPassword(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, &input, 16<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if len(input.Password) < 12 || len(input.Password) > 256 {
		writeError(w, http.StatusBadRequest, "weak_password", "新密码需要 12–256 个字符")
		return
	}
	passwordHash, err := security.HashPassword(input.Password)
	if err != nil {
		slog.ErrorContext(r.Context(), "hash reset password", "error", err)
		writeError(w, http.StatusInternalServerError, "server_error", "无法安全处理新密码")
		return
	}
	userID := chiURLParam(r, "userID")
	actorID := currentUser(r).ID
	revokedSessions, err := s.store.ResetUserPassword(r.Context(), actorID, userID, passwordHash)
	if errors.Is(err, postgres.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "用户不存在")
		return
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "reset user password", "actor_user_id", actorID, "target_user_id", userID, "error", err)
		writeError(w, http.StatusInternalServerError, "server_error", "重置密码失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions_revoked": revokedSessions})
}

func (s *Server) createInvitation(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Note          string `json:"note"`
		MaxUses       int    `json:"max_uses"`
		ExpiresInDays int    `json:"expires_in_days"`
	}
	if err := decodeJSON(w, r, &input, 16<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if input.MaxUses < 1 || input.MaxUses > 1000 || input.ExpiresInDays < 1 || input.ExpiresInDays > 365 {
		writeError(w, http.StatusBadRequest, "invalid_invitation", "使用次数需要 1–1000，有效期需要 1–365 天")
		return
	}
	code, err := security.NewInviteCode()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "生成邀请码失败")
		return
	}
	ciphertext, err := s.cipher.Encrypt(code)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "加密邀请码失败")
		return
	}
	expiresAt := time.Now().Add(time.Duration(input.ExpiresInDays) * 24 * time.Hour)
	invitationID, err := s.store.CreateInvitation(r.Context(), security.Digest(s.cfg.KeyHashSecret, code), ciphertext, strings.TrimSpace(input.Note), input.MaxUses, &expiresAt, currentUser(r).ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "保存邀请码失败")
		return
	}
	_ = s.store.Audit(r.Context(), currentUser(r).ID, "invitation.create", "invitation", invitationID, map[string]any{"max_uses": input.MaxUses, "expires_at": expiresAt})
	writeJSON(w, http.StatusCreated, map[string]any{"code": code, "expires_at": expiresAt})
}

func (s *Server) listInvitations(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListInvitations(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "无法加载邀请码列表")
		return
	}
	type invitationResponse struct {
		ID        string     `json:"id"`
		Code      string     `json:"code"`
		Note      string     `json:"note"`
		MaxUses   int        `json:"max_uses"`
		UsedCount int        `json:"used_count"`
		ExpiresAt *time.Time `json:"expires_at,omitempty"`
		CreatedBy string     `json:"created_by"`
		CreatedAt time.Time  `json:"created_at"`
	}
	response := make([]invitationResponse, 0, len(items))
	for _, item := range items {
		if item.CodeCiphertext == "" {
			writeError(w, http.StatusInternalServerError, "invitation_unavailable", "存在尚未迁移的邀请码")
			return
		}
		code, err := s.cipher.Decrypt(item.CodeCiphertext)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "invitation_decryption_failed", "邀请码解密失败")
			return
		}
		response = append(response, invitationResponse{
			ID: item.ID, Code: code, Note: item.Note, MaxUses: item.MaxUses, UsedCount: item.UsedCount,
			ExpiresAt: item.ExpiresAt, CreatedBy: item.CreatedByEmail, CreatedAt: item.CreatedAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": response})
}

func (s *Server) listOpenAIChannels(w http.ResponseWriter, r *http.Request) {
	channels, err := s.store.ListOpenAIChannels(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "无法加载 OpenAI 渠道列表")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": channels})
}

type openAIChannelInput struct {
	Name           string   `json:"name"`
	APIKey         string   `json:"api_key"`
	BaseURL        string   `json:"base_url"`
	Enabled        bool     `json:"enabled"`
	Priority       int      `json:"priority"`
	Weight         *int     `json:"weight"`
	ModelAllowlist []string `json:"model_allowlist"`
}

func normalizeOpenAIChannelInput(ctx context.Context, input openAIChannelInput, apiKeyRequired, allowLoopback bool, allowedPrivateCIDRs []netip.Prefix, defaultWeight int) (openAIChannelInput, error) {
	input.Name = strings.TrimSpace(input.Name)
	input.APIKey = strings.TrimSpace(input.APIKey)
	if len(input.Name) < 2 || len(input.Name) > 80 {
		return input, errors.New("渠道名称需要 2–80 个字符")
	}
	if apiKeyRequired && !validUpstreamAPIKey(input.APIKey) {
		return input, errors.New("请输入有效的渠道 API Key")
	}
	if !apiKeyRequired && input.APIKey != "" && !validUpstreamAPIKey(input.APIKey) {
		return input, errors.New("请输入有效的渠道 API Key")
	}
	if input.Priority == 0 {
		input.Priority = 100
	}
	if input.Priority < 1 || input.Priority > 10_000 {
		return input, errors.New("优先级需要在 1–10000 之间")
	}
	if input.Weight == nil {
		input.Weight = &defaultWeight
	}
	if *input.Weight < 0 || *input.Weight > 1000 {
		return input, errors.New("流量权重需要在 0–1000 之间")
	}
	baseURL, err := upstream.NormalizeBaseURL(input.BaseURL, allowLoopback, allowedPrivateCIDRs)
	if err != nil {
		return input, err
	}
	if err := upstream.ValidateBaseURLHost(ctx, baseURL, allowLoopback, allowedPrivateCIDRs); err != nil {
		return input, err
	}
	input.BaseURL = baseURL
	models := make([]string, 0, len(input.ModelAllowlist))
	seen := make(map[string]struct{}, len(input.ModelAllowlist))
	for _, raw := range input.ModelAllowlist {
		model := strings.TrimSpace(raw)
		if model == "" {
			continue
		}
		if len(model) > 120 || len(models) >= 100 {
			return input, errors.New("模型范围最多 100 项，每项不超过 120 个字符")
		}
		if _, exists := seen[model]; exists {
			continue
		}
		seen[model] = struct{}{}
		models = append(models, model)
	}
	input.ModelAllowlist = models
	return input, nil
}

func (s *Server) createOpenAIChannel(w http.ResponseWriter, r *http.Request) {
	var input openAIChannelInput
	if err := decodeJSON(w, r, &input, 32<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	input, err := normalizeOpenAIChannelInput(r.Context(), input, true, s.cfg.AllowLoopbackUpstream, s.cfg.AllowedPrivateUpstreamCIDRs, 100)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_channel", err.Error())
		return
	}
	ciphertext, err := s.cipher.Encrypt(input.APIKey)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "加密渠道 API Key 失败")
		return
	}
	channel, err := s.store.CreateOpenAIChannel(r.Context(), postgres.OpenAIChannel{
		Name: input.Name, Ciphertext: ciphertext, KeyHint: formatKeyHint(input.APIKey), BaseURL: input.BaseURL,
		Enabled: input.Enabled, Priority: input.Priority, Weight: *input.Weight, ModelAllowlist: input.ModelAllowlist,
	})
	if errors.Is(err, postgres.ErrDuplicateChannelName) {
		writeError(w, http.StatusConflict, "channel_name_exists", "渠道名称已经存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "保存 OpenAI 渠道失败")
		return
	}
	healthy := s.checkOpenAI(r.Context(), channel.BaseURL, input.APIKey)
	_ = s.store.SetOpenAIHealth(context.WithoutCancel(r.Context()), channel.ID, healthy)
	channel.Healthy = healthy
	checkedAt := time.Now()
	channel.LastChecked = &checkedAt
	_ = s.store.Audit(r.Context(), currentUser(r).ID, "openai_channel.create", "openai_channel", channel.ID, map[string]any{
		"name": channel.Name, "enabled": channel.Enabled, "healthy": healthy, "base_url": channel.BaseURL,
		"priority": channel.Priority, "weight": channel.Weight, "model_allowlist": channel.ModelAllowlist,
	})
	writeJSON(w, http.StatusCreated, channel)
}

func (s *Server) updateOpenAIChannel(w http.ResponseWriter, r *http.Request) {
	channelID := chi.URLParam(r, "channelID")
	existing, err := s.store.OpenAIChannelByID(r.Context(), channelID)
	if errors.Is(err, postgres.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "OpenAI 渠道不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "无法加载 OpenAI 渠道")
		return
	}
	var input openAIChannelInput
	if err := decodeJSON(w, r, &input, 32<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	input, err = normalizeOpenAIChannelInput(r.Context(), input, false, s.cfg.AllowLoopbackUpstream, s.cfg.AllowedPrivateUpstreamCIDRs, existing.Weight)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_channel", err.Error())
		return
	}
	plainKey := input.APIKey
	if plainKey == "" {
		plainKey, err = s.cipher.Decrypt(existing.Ciphertext)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "server_error", "解密渠道 API Key 失败")
			return
		}
	} else {
		existing.Ciphertext, err = s.cipher.Encrypt(plainKey)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "server_error", "加密渠道 API Key 失败")
			return
		}
		existing.KeyHint = formatKeyHint(plainKey)
	}
	existing.Name = input.Name
	existing.BaseURL = input.BaseURL
	existing.Enabled = input.Enabled
	existing.Priority = input.Priority
	existing.Weight = *input.Weight
	existing.ModelAllowlist = input.ModelAllowlist
	channel, err := s.store.UpdateOpenAIChannel(r.Context(), existing)
	if errors.Is(err, postgres.ErrDuplicateChannelName) {
		writeError(w, http.StatusConflict, "channel_name_exists", "渠道名称已经存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "保存 OpenAI 渠道失败")
		return
	}
	healthy := s.checkOpenAI(r.Context(), channel.BaseURL, plainKey)
	_ = s.store.SetOpenAIHealth(context.WithoutCancel(r.Context()), channel.ID, healthy)
	channel.Healthy = healthy
	checkedAt := time.Now()
	channel.LastChecked = &checkedAt
	_ = s.store.Audit(r.Context(), currentUser(r).ID, "openai_channel.update", "openai_channel", channel.ID, map[string]any{
		"name": channel.Name, "enabled": channel.Enabled, "healthy": healthy, "base_url": channel.BaseURL,
		"priority": channel.Priority, "weight": channel.Weight, "model_allowlist": channel.ModelAllowlist,
	})
	writeJSON(w, http.StatusOK, channel)
}

func (s *Server) checkOpenAIChannel(w http.ResponseWriter, r *http.Request) {
	channelID := chi.URLParam(r, "channelID")
	channel, err := s.store.OpenAIChannelByID(r.Context(), channelID)
	if errors.Is(err, postgres.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "OpenAI 渠道不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "无法加载 OpenAI 渠道")
		return
	}
	plainKey, err := s.cipher.Decrypt(channel.Ciphertext)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "解密渠道 API Key 失败")
		return
	}
	healthy := s.checkOpenAI(r.Context(), channel.BaseURL, plainKey)
	_ = s.store.SetOpenAIHealth(context.WithoutCancel(r.Context()), channel.ID, healthy)
	channel.Healthy = healthy
	checkedAt := time.Now()
	channel.LastChecked = &checkedAt
	_ = s.store.Audit(r.Context(), currentUser(r).ID, "openai_channel.check", "openai_channel", channel.ID, map[string]any{"healthy": healthy})
	writeJSON(w, http.StatusOK, channel)
}

func (s *Server) deleteOpenAIChannel(w http.ResponseWriter, r *http.Request) {
	channelID := chi.URLParam(r, "channelID")
	err := s.store.DeleteOpenAIChannel(r.Context(), channelID)
	if errors.Is(err, postgres.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "OpenAI 渠道不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "删除 OpenAI 渠道失败")
		return
	}
	_ = s.store.Audit(r.Context(), currentUser(r).ID, "openai_channel.delete", "openai_channel", channelID, map[string]any{})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) checkOpenAI(ctx context.Context, baseURL, apiKey string) bool {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/models", nil)
	if err != nil {
		return false
	}
	request.Header.Set("Authorization", "Bearer "+apiKey)
	request.Header.Set("User-Agent", "relay-mvp/0.1 health-check")
	response, err := s.healthClient.Do(request)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	return response.StatusCode >= 200 && response.StatusCode < 300
}

func validUpstreamAPIKey(value string) bool {
	if len(value) < 8 || len(value) > 512 {
		return false
	}
	for _, character := range value {
		if unicode.IsSpace(character) || unicode.IsControl(character) {
			return false
		}
	}
	return true
}

func (s *Server) listPrices(w http.ResponseWriter, r *http.Request) {
	prices, err := s.store.ActiveModelPrices(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "无法加载价格")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": prices})
}

func (s *Server) createPrice(w http.ResponseWriter, r *http.Request) {
	var input domain.ModelPrice
	if err := decodeJSON(w, r, &input, 32<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	input, code, message := normalizeModelPrice(input)
	if code != "" {
		writeError(w, http.StatusBadRequest, code, message)
		return
	}
	price, err := s.store.CreateModelPrice(r.Context(), input)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "保存价格失败")
		return
	}
	_ = s.store.Audit(r.Context(), currentUser(r).ID, "model_price.create", "model_price", price.ID, modelPriceAuditMetadata(price))
	writeJSON(w, http.StatusCreated, price)
}

func normalizeModelPrice(input domain.ModelPrice) (domain.ModelPrice, string, string) {
	input.Model = strings.TrimSpace(input.Model)
	input.PriceType = strings.TrimSpace(input.PriceType)
	input.ImageSize = strings.TrimSpace(input.ImageSize)
	input.ImageQuality = strings.TrimSpace(input.ImageQuality)
	if input.PriceType == "" {
		if input.ImagePerUnitMicrousd > 0 {
			input.PriceType = "image"
		} else {
			input.PriceType = "text"
		}
	}
	if input.Model == "" || len(input.Model) > 120 ||
		input.MultiplierPPM < 1 ||
		input.MultiplierPPM > 100_000_000 {
		return input, "invalid_price", "模型名称或价格无效"
	}
	switch input.PriceType {
	case "text":
		if input.InputPerMillionMicrousd < 0 || input.CachedInputPerMillionMicrousd < 0 ||
			input.OutputPerMillionMicrousd < 0 || input.ImagePerUnitMicrousd != 0 ||
			input.ImageSize != "" || input.ImageQuality != "" {
			return input, "invalid_text_price", "文本价格只能填写输入、缓存输入和输出 Token 价格"
		}
		longContextDisabled := input.LongContextThresholdTokens == 0 &&
			input.LongContextInputPerMillionMicrousd == 0 &&
			input.LongContextCachedInputPerMillionMicrousd == 0 &&
			input.LongContextOutputPerMillionMicrousd == 0
		longContextEnabled := input.LongContextThresholdTokens > 0 &&
			input.LongContextInputPerMillionMicrousd > 0 &&
			input.LongContextCachedInputPerMillionMicrousd > 0 &&
			input.LongContextOutputPerMillionMicrousd > 0
		if !longContextDisabled && !longContextEnabled {
			return input, "invalid_long_context_price", "长上下文阈值和输入、缓存输入、输出价格需要同时填写"
		}
	case "image":
		if input.ImagePerUnitMicrousd <= 0 || !imagespec.ValidSize(input.ImageSize) ||
			!imagespec.ValidQuality(input.ImageQuality) || input.LongContextThresholdTokens != 0 ||
			input.LongContextInputPerMillionMicrousd != 0 || input.LongContextCachedInputPerMillionMicrousd != 0 ||
			input.LongContextOutputPerMillionMicrousd != 0 {
			return input, "invalid_image_price", "请填写有效的图片参考规格、质量和缺少 usage 时的单张回退价格"
		}
		tokenRatesDisabled := input.InputPerMillionMicrousd == 0 && input.CachedInputPerMillionMicrousd == 0 && input.OutputPerMillionMicrousd == 0
		tokenRatesEnabled := input.InputPerMillionMicrousd > 0 && input.CachedInputPerMillionMicrousd >= 0 && input.OutputPerMillionMicrousd > 0
		if !tokenRatesDisabled && !tokenRatesEnabled {
			return input, "invalid_image_token_price", "图片 Token 计费需要同时填写文本输入和图片输出价格"
		}
	default:
		return input, "invalid_price_type", "价格类型只能是 text 或 image"
	}
	input.Active = true
	return input, "", ""
}

func modelPriceAuditMetadata(price domain.ModelPrice) map[string]any {
	return map[string]any{
		"model": price.Model, "price_type": price.PriceType, "multiplier_ppm": price.MultiplierPPM,
		"input_per_million_microusd":                     price.InputPerMillionMicrousd,
		"cached_input_per_million_microusd":              price.CachedInputPerMillionMicrousd,
		"output_per_million_microusd":                    price.OutputPerMillionMicrousd,
		"long_context_threshold_tokens":                  price.LongContextThresholdTokens,
		"long_context_input_per_million_microusd":        price.LongContextInputPerMillionMicrousd,
		"long_context_cached_input_per_million_microusd": price.LongContextCachedInputPerMillionMicrousd,
		"long_context_output_per_million_microusd":       price.LongContextOutputPerMillionMicrousd,
		"image_per_unit_microusd":                        price.ImagePerUnitMicrousd, "image_size": price.ImageSize,
		"image_quality": price.ImageQuality,
	}
}

func (s *Server) revisePrice(w http.ResponseWriter, r *http.Request) {
	priceID := chi.URLParam(r, "priceID")
	original, err := s.store.ModelPriceByID(r.Context(), priceID)
	if errors.Is(err, postgres.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "价格记录不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "无法加载价格记录")
		return
	}
	if !original.Active {
		writeError(w, http.StatusConflict, "price_superseded", "该价格已被其他版本替换，请刷新后重试")
		return
	}
	var input domain.ModelPrice
	if err := decodeJSON(w, r, &input, 32<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	input.Model = original.Model
	input.PriceType = original.PriceType
	input.ImageSize = original.ImageSize
	input.ImageQuality = original.ImageQuality
	if original.PriceType == "text" {
		input.ImagePerUnitMicrousd = 0
	}
	input, code, message := normalizeModelPrice(input)
	if code != "" {
		writeError(w, http.StatusBadRequest, code, message)
		return
	}
	price, err := s.store.ReviseModelPrice(r.Context(), original.ID, input)
	if errors.Is(err, postgres.ErrPriceSuperseded) {
		writeError(w, http.StatusConflict, "price_superseded", "该价格已被其他版本替换，请刷新后重试")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "修改价格失败")
		return
	}
	metadata := modelPriceAuditMetadata(price)
	metadata["replaces_price_id"] = original.ID
	_ = s.store.Audit(r.Context(), currentUser(r).ID, "model_price.revise", "model_price", price.ID, metadata)
	writeJSON(w, http.StatusCreated, price)
}

func (s *Server) listUserPriceOverrides(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ActiveUserPriceOverrides(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "无法加载用户专属倍率")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func normalizeUserPriceOverride(input domain.UserPriceOverride) (domain.UserPriceOverride, string) {
	input.UserID = strings.TrimSpace(input.UserID)
	input.Model = strings.TrimSpace(input.Model)
	input.PriceType = strings.TrimSpace(input.PriceType)
	input.ImageSize = strings.TrimSpace(input.ImageSize)
	input.ImageQuality = strings.TrimSpace(input.ImageQuality)
	if input.UserID == "" || input.Model == "" || len(input.Model) > 120 ||
		input.MultiplierPPM < 1 || input.MultiplierPPM > 100_000_000 {
		return input, "用户、模型或倍率无效"
	}
	switch input.PriceType {
	case "text":
		input.ImageSize = ""
		input.ImageQuality = ""
	case "image":
		if !imagespec.ValidSize(input.ImageSize) || !imagespec.ValidQuality(input.ImageQuality) {
			return input, "图片价格规格无效"
		}
	default:
		return input, "价格类型只能是 text 或 image"
	}
	input.Active = true
	return input, ""
}

func (s *Server) createUserPriceOverride(w http.ResponseWriter, r *http.Request) {
	var input domain.UserPriceOverride
	if err := decodeJSON(w, r, &input, 32<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	input, message := normalizeUserPriceOverride(input)
	if message != "" {
		writeError(w, http.StatusBadRequest, "invalid_price_override", message)
		return
	}
	var priceErr error
	if input.PriceType == "text" {
		_, priceErr = s.store.ActiveModelPrice(r.Context(), input.Model)
	} else {
		_, priceErr = s.store.ActiveImageModelPrice(r.Context(), input.Model, input.ImageSize, input.ImageQuality)
	}
	if errors.Is(priceErr, postgres.ErrNotFound) {
		writeError(w, http.StatusBadRequest, "price_not_found", "请先为该模型和规格添加全局价格")
		return
	}
	if priceErr != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "无法核对全局价格")
		return
	}
	item, err := s.store.CreateUserPriceOverride(r.Context(), input, currentUser(r).ID)
	if errors.Is(err, postgres.ErrOrganizationDenied) {
		writeError(w, 409, "organization_price_required", "公司员工统一使用公司价格，请在公司管理中设置倍率")
		return
	}
	if errors.Is(err, postgres.ErrNotFound) {
		writeError(w, http.StatusNotFound, "user_not_found", "用户不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "保存用户专属倍率失败")
		return
	}
	_ = s.store.Audit(r.Context(), currentUser(r).ID, "user_price_override.create", "user_price_override", item.ID, map[string]any{
		"user_id": item.UserID, "model": item.Model, "price_type": item.PriceType,
		"image_size": item.ImageSize, "image_quality": item.ImageQuality,
		"multiplier_ppm": item.MultiplierPPM,
	})
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) deleteUserPriceOverride(w http.ResponseWriter, r *http.Request) {
	overrideID := chi.URLParam(r, "overrideID")
	item, err := s.store.DisableUserPriceOverride(r.Context(), overrideID)
	if errors.Is(err, postgres.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "用户专属倍率不存在或已停用")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "停用用户专属倍率失败")
		return
	}
	_ = s.store.Audit(r.Context(), currentUser(r).ID, "user_price_override.delete", "user_price_override", item.ID, map[string]any{
		"user_id": item.UserID, "model": item.Model, "price_type": item.PriceType,
		"image_size": item.ImageSize, "image_quality": item.ImageQuality,
		"multiplier_ppm": item.MultiplierPPM,
	})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) auditLogs(w http.ResponseWriter, r *http.Request) {
	history, err := parseHistoryQuery(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_filter", err.Error())
		return
	}
	filter := postgres.AuditHistoryFilter{
		HistoryFilter: history,
		Action:        strings.TrimSpace(r.URL.Query().Get("action")),
		TargetType:    strings.TrimSpace(r.URL.Query().Get("target_type")),
	}
	logs, page, err := s.store.ListAuditLogs(r.Context(), filter)
	if errors.Is(err, postgres.ErrInvalidCursor) || errors.Is(err, postgres.ErrInvalidFilter) {
		writeError(w, http.StatusBadRequest, "invalid_filter", "筛选条件或分页位置无效")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "无法加载审计日志")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": logs, "pagination": page})
}

func (s *Server) listSingleUseImageKeys(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListSingleUseImageKeys(r.Context(), currentUser(r).ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "无法加载一次性图片密钥")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) createSingleUseImageKey(w http.ResponseWriter, r *http.Request) {
	var input struct {
		OrderReference string `json:"order_reference"`
		ExpiresInDays  int    `json:"expires_in_days"`
		ImageSize      string `json:"image_size"`
		Quality        string `json:"quality"`
		ImageCount     int    `json:"image_count"`
		OutputFormat   string `json:"output_format"`
	}
	if err := decodeJSON(w, r, &input, 16<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	input.OrderReference = strings.TrimSpace(input.OrderReference)
	if len(input.OrderReference) < 2 || len(input.OrderReference) > 120 {
		writeError(w, http.StatusBadRequest, "invalid_order_reference", "订单编号需要 2–120 个字符")
		return
	}
	if input.ExpiresInDays == 0 {
		input.ExpiresInDays = 7
	}
	if input.ExpiresInDays < 1 || input.ExpiresInDays > 365 {
		writeError(w, http.StatusBadRequest, "invalid_expiry", "有效期需要在 1–365 天之间")
		return
	}
	input.ImageSize = strings.TrimSpace(input.ImageSize)
	input.Quality = strings.TrimSpace(input.Quality)
	input.OutputFormat = strings.TrimSpace(input.OutputFormat)
	if input.ImageSize == "" {
		input.ImageSize = imagespec.DefaultSize
	}
	if input.Quality == "" {
		input.Quality = imagespec.DefaultQuality
	}
	if input.ImageCount == 0 {
		input.ImageCount = imagespec.DefaultCount
	}
	if input.OutputFormat == "" {
		input.OutputFormat = imagespec.DefaultFormat
	}
	normalizedSize, _, sizeErr := imagespec.NormalizeTargetSize(input.ImageSize)
	if sizeErr != nil || !imagespec.ValidQuality(input.Quality) ||
		!imagespec.ValidTargetCount(input.ImageSize, input.ImageCount) || !imagespec.ValidFormat(input.OutputFormat) {
		writeError(w, http.StatusBadRequest, "invalid_image_spec", "图片宽高需要在 256–4096 px 之间且都能被 16 整除，并请选择有效的数量、质量和输出格式")
		return
	}
	input.ImageSize = normalizedSize
	billingSize, err := imagespec.PricedSize(input.ImageSize)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_image_spec", "无法匹配该尺寸对应的上游生成规格")
		return
	}
	price, err := s.store.ActiveImageModelPrice(r.Context(), imagespec.Model, billingSize, input.Quality)
	if err != nil {
		writeError(w, http.StatusConflict, "image_price_not_configured", fmt.Sprintf("请先配置上游规格 %s、%s 质量对应的 gpt-image-2 图片价格", billingSize, input.Quality))
		return
	}
	upstreamSize, err := imagespec.OfficialSize(input.ImageSize)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_image_spec", "无法匹配符合 GPT Image 2 官方规则的生成画布")
		return
	}
	var imageCost int64
	if price.OutputPerMillionMicrousd > 0 {
		outputTokens, tokenErr := imagespec.OutputTokens(upstreamSize, input.Quality)
		if tokenErr == nil {
			imageCost, tokenErr = billing.Cost(domain.Usage{OutputTokens: outputTokens * int64(input.ImageCount)}, price)
		}
		err = tokenErr
	} else {
		imageCost, err = billing.ImageCost(int64(input.ImageCount), price)
	}
	if err != nil || imageCost <= 0 {
		writeError(w, http.StatusConflict, "image_price_not_configured", "该图片规格的 Token 或单张价格无法完成计费")
		return
	}
	if _, err := s.store.OpenAIChannelForModel(r.Context(), postgres.SingleUseImageModel); err != nil {
		writeError(w, http.StatusConflict, "openai_channel_unavailable", "请先配置允许 gpt-image-2 的 OpenAI 渠道")
		return
	}
	raw, prefix, suffix, err := security.NewAPIKey()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "生成图片密钥失败")
		return
	}
	ciphertext, err := s.cipher.Encrypt(raw)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "加密图片密钥失败")
		return
	}
	expiresAt := time.Now().Add(time.Duration(input.ExpiresInDays) * 24 * time.Hour)
	item, err := s.store.CreateSingleUseImageKey(r.Context(), currentUser(r).ID, input.OrderReference, postgres.APIKeyMaterial{
		Digest: security.Digest(s.cfg.KeyHashSecret, raw), Prefix: prefix, Suffix: suffix, Ciphertext: ciphertext,
	}, expiresAt, postgres.SingleUseImageSpec{
		Model: imagespec.Model, ImageSize: input.ImageSize, Quality: input.Quality,
		ImageCount: input.ImageCount, OutputFormat: input.OutputFormat, MaxCostMicrousd: imageCost,
	})
	if err != nil {
		if errors.Is(err, postgres.ErrDuplicateOrderReference) {
			writeError(w, http.StatusConflict, "order_reference_exists", "该订单编号已经创建过密钥")
			return
		}
		writeError(w, http.StatusInternalServerError, "server_error", "保存图片密钥失败")
		return
	}
	_ = s.store.Audit(r.Context(), currentUser(r).ID, "image_key.create", "api_key", item.ID, map[string]any{
		"order_reference": item.OrderReference, "model": item.Model, "size": item.ImageSize,
		"billing_size": billingSize, "upstream_size": upstreamSize,
		"quality": item.Quality, "image_count": item.ImageCount, "output_format": item.OutputFormat,
		"max_cost_microusd": item.MaxCostMicrousd, "expires_at": expiresAt,
	})
	writeJSON(w, http.StatusCreated, map[string]any{"key": item, "secret": raw})
}

func (s *Server) revokeSingleUseImageKey(w http.ResponseWriter, r *http.Request) {
	keyID := chi.URLParam(r, "keyID")
	err := s.store.RevokeSingleUseImageKey(r.Context(), currentUser(r).ID, keyID)
	if err != nil {
		switch {
		case errors.Is(err, postgres.ErrNotFound):
			writeError(w, http.StatusNotFound, "not_found", "图片密钥不存在")
		case errors.Is(err, postgres.ErrKeyBusy):
			writeError(w, http.StatusConflict, "key_in_use", "密钥正在处理请求或等待核对，不能直接吊销")
		case errors.Is(err, postgres.ErrKeyConsumed):
			writeError(w, http.StatusConflict, "key_already_closed", "密钥已使用或已吊销")
		default:
			writeError(w, http.StatusInternalServerError, "server_error", "吊销图片密钥失败")
		}
		return
	}
	_ = s.store.Audit(r.Context(), currentUser(r).ID, "image_key.revoke", "api_key", keyID, map[string]any{})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) resolveSingleUseImageKey(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Action string `json:"action"`
	}
	if err := decodeJSON(w, r, &input, 8<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	input.Action = strings.TrimSpace(input.Action)
	if input.Action != "retry" && input.Action != "consume" {
		writeError(w, http.StatusBadRequest, "invalid_action", "处理方式只能是 retry 或 consume")
		return
	}
	keyID := chi.URLParam(r, "keyID")
	usage := domain.Usage{}
	cost := int64(0)
	if input.Action == "consume" {
		policy, err := s.store.SingleUseImagePolicyByID(r.Context(), currentUser(r).ID, keyID)
		if err != nil {
			writeError(w, http.StatusNotFound, "not_found", "图片密钥不存在")
			return
		}
		cost = policy.MaxCostMicrousd
		if cost <= 0 {
			writeError(w, http.StatusConflict, "invalid_price", "图片密钥的冻结价格无效")
			return
		}
	}
	if err := s.store.ResolveSingleUseImageKey(r.Context(), currentUser(r).ID, keyID, input.Action, usage, cost); err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "图片密钥不存在")
			return
		}
		if errors.Is(err, postgres.ErrKeyNeedsReconcile) {
			writeError(w, http.StatusConflict, "not_reconcilable", "该密钥当前不需要人工核对")
			return
		}
		if errors.Is(err, postgres.ErrCostLimitExceeded) {
			writeError(w, http.StatusConflict, "cost_limit_exceeded", "单张图片成本超过该订单 Key 的安全上限，请检查价格和倍率")
			return
		}
		writeError(w, http.StatusInternalServerError, "server_error", "处理待核对密钥失败")
		return
	}
	_ = s.store.Audit(r.Context(), currentUser(r).ID, "image_key.resolve", "api_key", keyID, map[string]any{
		"action": input.Action, "cost_microusd": cost,
	})
	writeJSON(w, http.StatusOK, map[string]any{"resolved": true})
}

func chiURLParam(r *http.Request, name string) string {
	return chi.URLParam(r, name)
}
