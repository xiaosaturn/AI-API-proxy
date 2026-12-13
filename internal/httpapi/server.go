package httpapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"relay/internal/config"
	"relay/internal/domain"
	"relay/internal/gateway"
	"relay/internal/monitor"
	"relay/internal/ratelimit"
	"relay/internal/security"
	"relay/internal/store/postgres"
	"relay/internal/upstream"
)

const (
	sessionCookie             = "relay_session"
	csrfCookie                = "relay_csrf"
	userContextKey contextKey = "user"
)

type contextKey string

type Server struct {
	cfg                   config.Config
	store                 *postgres.Store
	cipher                *security.Cipher
	limiter               *ratelimit.Limiter
	gateway               *gateway.Handler
	monitor               *monitor.Collector
	healthClient          *http.Client
	tokenStatsMu          sync.Mutex
	tokenStats            domain.GlobalTokenStats
	tokenStatsAt          time.Time
	publicStatsMu         sync.Mutex
	publicStatsAdjustment domain.PublicTokenStatsAdjustment
	publicStatsAt         time.Time
}

func New(cfg config.Config, store *postgres.Store, cipher *security.Cipher, limiter *ratelimit.Limiter, gatewayHandler *gateway.Handler, monitorCollector *monitor.Collector) *Server {
	return &Server{
		cfg:          cfg,
		store:        store,
		cipher:       cipher,
		limiter:      limiter,
		gateway:      gatewayHandler,
		monitor:      monitorCollector,
		healthClient: upstream.NewHTTPClient(15*time.Second, cfg.AllowLoopbackUpstream, cfg.AllowedPrivateUpstreamCIDRs),
	}
}

func (s *Server) Router() http.Handler {
	router := chi.NewRouter()
	router.Use(middleware.RequestID)
	router.Use(middleware.Recoverer)
	router.Use(s.securityHeaders)
	if s.monitor != nil {
		router.Use(s.monitor.Middleware)
	}
	router.Get("/healthz", s.health)
	router.Get("/config.js", s.publicConfig)
	router.Post("/api/auth/register", s.register)
	router.Post("/api/auth/login", s.login)
	router.Get("/api/public/token-stats", s.publicTokenStats)
	router.Get("/api/public/products", s.publicProducts)
	router.Get("/api/public/examples/{example}", s.productImage(false))
	router.Post("/api/public/briefs", s.submitBrief)
	router.Get("/api/public/checkout", s.checkout)
	router.Get("/api/public/orders/{order}", s.order)
	router.Get("/api/public/orders/{order}/qr/{version}", s.order)
	router.Post("/api/public/orders/{order}/payment", s.order)
	router.Get("/api/public/orders/{order}/files/{position}", s.order)
	// Public, same-origin browser entrypoint for the image generation page.
	// Authentication and billing are still handled by the Relay bearer key.
	router.Post("/api/public/images/generations", s.gateway.WithCallLogging(s.gateway.ImagesGenerations))
	router.Post("/api/public/images/edits", s.gateway.WithCallLogging(s.gateway.ImagesEdits))

	router.Route("/api", func(api chi.Router) {
		api.Use(s.requireSession)
		api.Get("/me", s.me)
		api.With(s.requireCSRF).Post("/briefs", s.submitBrief)
		api.Get("/orders", s.myOrders)
		api.Get("/orders/{order}", s.order)
		api.Get("/orders/{order}/qr/{version}", s.order)
		api.With(s.requireCSRF).Post("/orders/{order}/payment", s.order)
		api.Get("/orders/{order}/files/{position}", s.order)
		api.With(s.requireCSRF).Post("/auth/logout", s.logout)
		api.With(s.requireCSRF).Post("/auth/password", s.changeOwnPassword)
		api.Get("/dashboard", s.dashboard)
		api.Get("/models", s.availableModels)
		api.Get("/prices", s.userPrices)
		api.Route("/referrals", func(ref chi.Router) {
			ref.Use(s.requirePersonalReferral)
			ref.Get("/", s.referralOverview)
			ref.Get("/{collection}", s.referralList)
			ref.With(s.requireCSRF).Post("/invitation", s.referralCreateInvite)
			ref.With(s.requireCSRF).Post("/exchange", s.referralExchange)
		})
		api.Get("/usage", s.usage)
		api.Get("/usage/{requestID}/images", s.usageImageURLs)
		api.Get("/keys", s.listKeys)
		api.With(s.requireCSRF).Post("/keys", s.createKey)
		api.With(s.requireCSRF).Post("/keys/{keyID}/reveal", s.revealKey)
		api.With(s.requireCSRF).Delete("/keys/{keyID}", s.revokeKey)

		api.Route("/organization", func(org chi.Router) {
			org.Use(s.requireOrganizationAdmin)
			org.Get("/summary", s.enterpriseSummary)
			org.Get("/{collection}", s.enterpriseCollection)
			org.With(s.requireCSRF).Put("/members/{userID}", s.enterpriseUpdateMember)
			org.With(s.requireCSRF).Post("/members/{userID}/{action}", s.enterpriseMemberAction)
			org.With(s.requireCSRF).Post("/invitations", s.enterpriseCreateInvitation)
			org.Get("/invitations/{invitationID}", s.enterpriseInvitation)
			org.With(s.requireCSRF).Delete("/invitations/{invitationID}", s.enterpriseInvitation)
		})
		api.Route("/admin", func(admin chi.Router) {
			admin.Use(s.requireAdmin)
			admin.Get("/products", s.adminProducts)
			admin.With(s.requireCSRF).Delete("/products/{product}", s.deleteProduct)
			admin.With(s.requireCSRF).Post("/examples", s.uploadExample)
			admin.Get("/examples/{example}", s.productImage(true))
			admin.With(s.requireCSRF).Post("/products", s.saveProduct)
			admin.With(s.requireCSRF).Put("/products/{product}", s.saveProduct)
			admin.With(s.requireCSRF).Post("/products/preview", s.previewProduct)
			admin.Get("/briefs", s.listBriefs)
			admin.Get("/market-receiver", s.receiver)
			admin.Get("/market-receiver/{version}", s.receiver)
			admin.With(s.requireCSRF).Put("/market-receiver", s.receiver)
			admin.With(s.requireCSRF).Delete("/market-receiver", s.receiver)
			admin.With(s.requireCSRF).Post("/orders/{order}/review", s.reviewPayment)
			admin.Get("/orders/{order}", s.order)
			admin.Get("/orders/{order}/files/{position}", s.order)
			admin.With(s.requireCSRF).Post("/orders/{order}/retry", s.retryOrder)
			admin.Get("/briefs/{brief}", s.briefDetail)
			admin.Get("/briefs/{brief}/photos/{position}", s.briefPhoto)
			admin.With(s.requireCSRF).Put("/briefs/{brief}", s.updateBrief)
			admin.With(s.requireCSRF).Delete("/briefs/{brief}", s.updateBrief)
			admin.Get("/referrals", s.referralOverview)
			admin.Get("/referrals/{collection}", s.referralList)
			admin.With(s.requireCSRF).Put("/referrals/settings", s.referralUpdateSettings)
			admin.With(s.requireCSRF).Put("/referrals/invitations/{userID}", s.referralUpdateInvite)
			admin.With(s.requireCSRF).Post("/referrals/recharges", s.referralRecharge)
			admin.With(s.requireCSRF).Post("/referrals/{collection}/{id}/revoke", s.referralRevoke)
			admin.Get("/organizations", s.listOrganizations)
			admin.Get("/organizations/{organizationID}/summary", s.enterpriseSummary)
			admin.Get("/organizations/{organizationID}/{collection}", s.enterpriseCollection)
			admin.With(s.requireCSRF).Post("/organizations/{organizationID}/administrator", s.appointOrganizationAdmin)
			admin.With(s.requireCSRF).Post("/organizations", s.createOrganization)
			admin.With(s.requireCSRF).Put("/organizations/{organizationID}", s.updateOrganization)
			admin.With(s.requireCSRF).Post("/organizations/{organizationID}/credits", s.creditOrganization)
			admin.Get("/system", s.systemMonitoring)
			admin.With(s.requireCSRF).Put("/public-token-stats", s.updatePublicTokenStatsAdjustment)
			admin.Get("/usage", s.listAdminUsage)
			admin.With(s.requireCSRF).Post("/usage/review-batch", s.previewRequestBatch)
			admin.With(s.requireCSRF).Post("/usage/resolve-batch", s.resolveRequestBatch)
			admin.Get("/usage/{requestID}", s.requestReviewDetail)
			admin.With(s.requireCSRF).Post("/usage/{requestID}/resolve", s.resolveRequest)
			admin.Get("/call-logs", s.listAPICallLogs)
			admin.Get("/call-logs/{logID}", s.apiCallLogDetail)
			admin.With(s.requireCSRF).Post("/call-logs/{logID}/replay", s.replayAPICallLog)
			admin.Get("/users", s.listUsers)
			admin.With(s.requireCSRF).Post("/users/{userID}/credits", s.creditUser)
			admin.With(s.requireCSRF).Put("/users/{userID}/note", s.updateUserNote)
			admin.With(s.requireCSRF).Put("/users/{userID}/status", s.updateUserStatus)
			admin.With(s.requireCSRF).Put("/users/{userID}/password", s.resetUserPassword)
			admin.Get("/wallet-adjustments", s.listWalletAdjustments)
			admin.Get("/invitations", s.listInvitations)
			admin.With(s.requireCSRF).Post("/invitations", s.createInvitation)
			admin.Get("/openai", s.listOpenAIChannels)
			admin.With(s.requireCSRF).Post("/openai", s.createOpenAIChannel)
			admin.With(s.requireCSRF).Put("/openai/{channelID}", s.updateOpenAIChannel)
			admin.With(s.requireCSRF).Post("/openai/{channelID}/check", s.checkOpenAIChannel)
			admin.With(s.requireCSRF).Delete("/openai/{channelID}", s.deleteOpenAIChannel)
			admin.Get("/prices", s.listPrices)
			admin.With(s.requireCSRF).Post("/prices", s.createPrice)
			admin.With(s.requireCSRF).Put("/prices/{priceID}", s.revisePrice)
			admin.Get("/price-overrides", s.listUserPriceOverrides)
			admin.With(s.requireCSRF).Post("/price-overrides", s.createUserPriceOverride)
			admin.With(s.requireCSRF).Delete("/price-overrides/{overrideID}", s.deleteUserPriceOverride)
			admin.Get("/image-keys", s.listSingleUseImageKeys)
			admin.With(s.requireCSRF).Post("/image-keys", s.createSingleUseImageKey)
			admin.With(s.requireCSRF).Delete("/image-keys/{keyID}", s.revokeSingleUseImageKey)
			admin.With(s.requireCSRF).Post("/image-keys/{keyID}/resolve", s.resolveSingleUseImageKey)
			admin.Get("/audit", s.auditLogs)
		})
	})

	router.Get("/v1/models", s.gateway.WithCallLogging(s.gateway.Models))
	router.Post("/v1/responses", s.gateway.WithCallLogging(s.gateway.Responses))
	router.Post("/v1/responses/compact", s.gateway.WithCallLogging(s.gateway.ResponsesCompact))
	router.Post("/v1/chat/completions", s.gateway.WithCallLogging(s.gateway.ChatCompletions))
	router.Post("/v1/messages", s.gateway.WithCallLogging(s.gateway.Messages))
	router.Post("/v1/images/generations", s.gateway.WithCallLogging(s.gateway.ImagesGenerations))
	router.Post("/v1/images/edits", s.gateway.WithCallLogging(s.gateway.ImagesEdits))
	router.Post("/v1/images/variations", s.gateway.WithCallLogging(s.gateway.ImagesVariations))

	if info, err := os.Stat(s.cfg.WebDistDir); err == nil && info.IsDir() {
		router.Handle("/*", spaHandler(s.cfg.WebDistDir))
	}
	return router
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	connectSources := "'self'"
	imageSources := "'self' data: blob:"
	if s.cfg.COS.Enabled {
		if parsed, err := url.Parse(s.cfg.COS.PublicBaseURL); err == nil && parsed.Scheme != "" && parsed.Host != "" {
			origin := parsed.Scheme + "://" + parsed.Host
			connectSources += " " + origin
			imageSources += " " + origin
		}
	}
	contentSecurityPolicy := "default-src 'self'; connect-src " + connectSources + "; img-src " + imageSources + "; style-src 'self'; script-src 'self'; font-src 'self' data:; frame-ancestors 'none'"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/v1/") || r.URL.Path == "/config.js" {
			w.Header().Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) publicConfig(w http.ResponseWriter, _ *http.Request) {
	payload, err := json.Marshal(s.cfg.PublicAPIBaseURL)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "无法加载公开配置")
		return
	}
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(append(append([]byte("document.documentElement.dataset.publicApiBaseUrl = "), payload...), ';', '\n'))
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	if !s.allowAuthAttempt(w, r) {
		return
	}
	var input struct {
		InviteCode string `json:"invite_code"`
		Email      string `json:"email"`
		Name       string `json:"name"`
		Password   string `json:"password"`
	}
	if err := decodeJSON(w, r, &input, 64<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	email := strings.ToLower(strings.TrimSpace(input.Email))
	name := strings.TrimSpace(input.Name)
	if !validEmail(email) || len(name) < 2 || len(name) > 80 {
		writeError(w, http.StatusBadRequest, "invalid_profile", "请输入有效邮箱和 2–80 个字符的用户名")
		return
	}
	passwordHash, err := security.HashPassword(input.Password)
	if err != nil {
		writeError(w, http.StatusBadRequest, "weak_password", "密码需要 12–256 个字符")
		return
	}
	rawKey, prefix, suffix, err := security.NewAPIKey()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "生成默认 API 密钥失败")
		return
	}
	keyCiphertext, err := s.cipher.Encrypt(rawKey)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "加密默认 API 密钥失败")
		return
	}
	apiKey := postgres.APIKeyMaterial{
		Digest:     security.Digest(s.cfg.KeyHashSecret, rawKey),
		Prefix:     prefix,
		Suffix:     suffix,
		Ciphertext: keyCiphertext,
	}
	user, err := s.store.CreateUserWithInvite(r.Context(), security.Digest(s.cfg.KeyHashSecret, strings.TrimSpace(input.InviteCode)), email, name, passwordHash, apiKey)
	if err != nil {
		if errors.Is(err, postgres.ErrInvalidInvitation) {
			writeError(w, http.StatusBadRequest, "invalid_invitation", "邀请码无效、已用完或已过期")
			return
		}
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			writeError(w, http.StatusConflict, "email_exists", "该邮箱已经注册")
			return
		}
		writeError(w, http.StatusInternalServerError, "server_error", "注册失败")
		return
	}
	if err := s.startSession(w, r, user.ID); err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "创建登录会话失败")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"user": user})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if !s.allowAuthAttempt(w, r) {
		return
	}
	var input struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, &input, 32<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	user, err := s.store.FindAuthUser(r.Context(), strings.ToLower(strings.TrimSpace(input.Email)))
	if err != nil || !security.VerifyPassword(user.PasswordHash, input.Password) {
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "邮箱或密码不正确")
		return
	}
	if err := s.startSession(w, r, user.ID); err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "创建登录会话失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": user.User})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		_ = s.store.DeleteSession(r.Context(), security.Digest(s.cfg.SessionHashSecret, cookie.Value))
	}
	s.clearAuthCookies(w)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"user": currentUser(r)})
}

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	dashboard, err := s.store.Dashboard(r.Context(), user.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "无法加载控制台数据")
		return
	}
	if user.Role == "admin" {
		stats, statsErr := s.cachedGlobalTokenStats(r.Context())
		if statsErr != nil {
			writeError(w, http.StatusInternalServerError, "server_error", "无法加载全站 Token 统计")
			return
		}
		dashboard.GlobalTokenStats = &stats
	}
	if user.Organization != nil {
		org, err := s.store.Organization(r.Context(), user.Organization.OrganizationID)
		if err != nil {
			organizationError(w, err)
			return
		}
		dashboard.BalanceMicrousd = min(org.BalanceMicrousd, user.Organization.AvailableMicrousd)
	}
	writeJSON(w, http.StatusOK, dashboard)
}

func (s *Server) availableModels(w http.ResponseWriter, r *http.Request) {
	prices, err := s.store.ActiveModelPrices(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "无法加载可用模型")
		return
	}
	items := make([]string, 0, len(prices))
	seen := make(map[string]struct{}, len(prices))
	for _, price := range prices {
		if member := currentUser(r).Organization; member != nil && (len(member.OrganizationModels) > 0 && !slices.Contains(member.OrganizationModels, price.Model) || len(member.ModelAllowlist) > 0 && !slices.Contains(member.ModelAllowlist, price.Model)) {
			continue
		}
		if price.PriceType != "text" {
			continue
		}
		if _, exists := seen[price.Model]; exists {
			continue
		}
		seen[price.Model] = struct{}{}
		items = append(items, price.Model)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) userPrices(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	items, err := s.store.EffectivePriceMultipliers(r.Context(), user.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "无法加载计费倍率")
		return
	}
	if member := user.Organization; member != nil {
		filtered := make([]domain.EffectivePriceMultiplier, 0, len(items))
		for _, item := range items {
			if len(member.OrganizationModels) > 0 && !slices.Contains(member.OrganizationModels, item.Model) {
				continue
			}
			if len(member.ModelAllowlist) > 0 && !slices.Contains(member.ModelAllowlist, item.Model) {
				continue
			}
			filtered = append(filtered, item)
		}
		items = filtered
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) usage(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, page, err := s.store.ListUserRequestsPage(r.Context(), currentUser(r).ID, strings.TrimSpace(r.URL.Query().Get("cursor")), limit)
	if errors.Is(err, postgres.ErrInvalidCursor) {
		writeError(w, http.StatusBadRequest, "invalid_filter", "分页位置无效")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "无法加载用量明细")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "pagination": page})
}

func (s *Server) listKeys(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListAPIKeys(r.Context(), currentUser(r).ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "无法加载 API 密钥")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) createKey(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	if m := u.Organization; m != nil && (u.Status != "active" || m.Status != "active" || m.OrganizationStatus != "active") {
		organizationError(w, postgres.ErrOrganizationDenied)
		return
	}
	var input struct {
		Name     string `json:"name"`
		RPMLimit int    `json:"rpm_limit"`
	}
	if err := decodeJSON(w, r, &input, 16<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	input.Name = strings.TrimSpace(input.Name)
	if len(input.Name) < 2 || len(input.Name) > 80 {
		writeError(w, http.StatusBadRequest, "invalid_name", "密钥名称需要 2–80 个字符")
		return
	}
	if input.RPMLimit == 0 {
		input.RPMLimit = 60
	}
	if input.RPMLimit < 1 || input.RPMLimit > 10000 {
		writeError(w, http.StatusBadRequest, "invalid_rate_limit", "RPM 限制需要在 1–10000 之间")
		return
	}
	raw, prefix, suffix, err := security.NewAPIKey()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "生成密钥失败")
		return
	}
	ciphertext, err := s.cipher.Encrypt(raw)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "加密密钥失败")
		return
	}
	key, err := s.store.CreateAPIKey(r.Context(), currentUser(r).ID, input.Name, security.Digest(s.cfg.KeyHashSecret, raw), prefix, suffix, ciphertext, input.RPMLimit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "保存密钥失败")
		return
	}
	_ = s.store.Audit(r.Context(), currentUser(r).ID, "api_key.create", "api_key", key.ID, map[string]any{"name": key.Name})
	writeJSON(w, http.StatusCreated, map[string]any{"key": key, "secret": raw})
}

func (s *Server) revealKey(w http.ResponseWriter, r *http.Request) {
	keyID := chi.URLParam(r, "keyID")
	ciphertext, err := s.store.APIKeyCiphertext(r.Context(), currentUser(r).ID, keyID)
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "该密钥无法查看，请重新创建")
			return
		}
		writeError(w, http.StatusInternalServerError, "server_error", "无法加载 API 密钥")
		return
	}
	secret, err := s.cipher.Decrypt(ciphertext)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "无法解密 API 密钥")
		return
	}
	_ = s.store.Audit(r.Context(), currentUser(r).ID, "api_key.reveal", "api_key", keyID, map[string]any{})
	writeJSON(w, http.StatusOK, map[string]string{"secret": secret})
}

func (s *Server) revokeKey(w http.ResponseWriter, r *http.Request) {
	keyID := chi.URLParam(r, "keyID")
	if err := s.store.RevokeAPIKey(r.Context(), currentUser(r).ID, keyID); err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "API 密钥不存在")
			return
		}
		writeError(w, http.StatusInternalServerError, "server_error", "吊销密钥失败")
		return
	}
	_ = s.store.Audit(r.Context(), currentUser(r).ID, "api_key.revoke", "api_key", keyID, map[string]any{})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) requireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(sessionCookie)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "请先登录")
			return
		}
		user, err := s.store.UserBySession(r.Context(), security.Digest(s.cfg.SessionHashSecret, cookie.Value))
		if err != nil {
			s.clearAuthCookies(w)
			writeError(w, http.StatusUnauthorized, "unauthorized", "登录会话已失效")
			return
		}
		if user.MustChangePassword && r.URL.Path != "/api/me" && r.URL.Path != "/api/auth/password" && r.URL.Path != "/api/auth/logout" {
			writeError(w, 403, "password_change_required", "请先修改初始密码")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userContextKey, user)))
	})
}

func (s *Server) requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if currentUser(r).Role != "admin" {
			writeError(w, http.StatusForbidden, "forbidden", "需要管理员权限")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) requireCSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(csrfCookie)
		header := r.Header.Get("X-CSRF-Token")
		if err != nil || header == "" || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(header)) != 1 {
			writeError(w, http.StatusForbidden, "csrf_failed", "CSRF 校验失败，请刷新页面后重试")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func currentUser(r *http.Request) domain.User {
	user, _ := r.Context().Value(userContextKey).(domain.User)
	return user
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, userID string) error {
	token, err := security.NewSessionToken()
	if err != nil {
		return err
	}
	csrf, err := security.NewCSRFToken()
	if err != nil {
		return err
	}
	expires := time.Now().Add(s.cfg.SessionTTL)
	if err := s.store.CreateSession(r.Context(), userID, security.Digest(s.cfg.SessionHashSecret, token), expires); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: token, Path: "/", HttpOnly: true, Secure: s.cfg.CookieSecure, SameSite: http.SameSiteStrictMode, Expires: expires, MaxAge: int(s.cfg.SessionTTL.Seconds())})
	http.SetCookie(w, &http.Cookie{Name: csrfCookie, Value: csrf, Path: "/", HttpOnly: false, Secure: s.cfg.CookieSecure, SameSite: http.SameSiteStrictMode, Expires: expires, MaxAge: int(s.cfg.SessionTTL.Seconds())})
	return nil
}

func (s *Server) clearAuthCookies(w http.ResponseWriter) {
	for _, name := range []string{sessionCookie, csrfCookie} {
		http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: "/", HttpOnly: name == sessionCookie, Secure: s.cfg.CookieSecure, SameSite: http.SameSiteStrictMode, MaxAge: -1, Expires: time.Unix(1, 0)})
	}
}

func (s *Server) allowAuthAttempt(w http.ResponseWriter, r *http.Request) bool {
	if s.limiter == nil {
		return true
	}
	remoteIP := s.clientIP(r)
	key := "auth:" + remoteIP
	allowed, _, err := s.limiter.AllowRPM(r.Context(), key, 20)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "rate_limit_unavailable", "登录保护服务暂不可用")
		return false
	}
	if !allowed {
		writeError(w, http.StatusTooManyRequests, "rate_limit_exceeded", "尝试次数过多，请稍后再试")
		return false
	}
	return true
}

func (s *Server) clientIP(r *http.Request) string {
	remoteIP := r.RemoteAddr
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		remoteIP = host
	}
	remoteAddr, err := netip.ParseAddr(strings.Trim(remoteIP, "[]"))
	if err != nil {
		return remoteIP
	}
	trusted := false
	for _, prefix := range s.cfg.TrustedProxyCIDRs {
		if prefix.Contains(remoteAddr) {
			trusted = true
			break
		}
	}
	if !trusted {
		return remoteAddr.String()
	}
	forwarded := strings.TrimSpace(strings.Split(r.Header.Get("X-Real-IP"), ",")[0])
	if forwardedAddr, err := netip.ParseAddr(strings.Trim(forwarded, "[]")); err == nil {
		return forwardedAddr.String()
	}
	return remoteAddr.String()
}

func validEmail(value string) bool {
	if len(value) < 5 || len(value) > 254 || strings.ContainsAny(value, "\r\n\t ") {
		return false
	}
	parts := strings.Split(value, "@")
	return len(parts) == 2 && parts[0] != "" && strings.Contains(parts[1], ".")
}

func decodeJSON(w http.ResponseWriter, r *http.Request, destination any, maxBytes int64) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return errors.New("请求 JSON 格式不正确")
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("请求体只能包含一个 JSON 对象")
	}
	return nil
}

func spaHandler(root string) http.Handler {
	files := http.FileServer(http.Dir(root))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clean := filepath.Clean(strings.TrimPrefix(r.URL.Path, "/"))
		if clean == "." {
			clean = "index.html"
		}
		if _, err := fs.Stat(os.DirFS(root), clean); err != nil {
			r.URL.Path = "/"
		}
		files.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}

func formatKeyHint(key string) string {
	if len(key) <= 8 {
		return "••••"
	}
	return key[:7] + "••••" + key[len(key)-4:]
}
