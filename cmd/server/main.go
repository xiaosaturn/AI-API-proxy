package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"relay/internal/config"
	"relay/internal/gateway"
	"relay/internal/httpapi"
	"relay/internal/imagecdn"
	"relay/internal/monitor"
	"relay/internal/ratelimit"
	"relay/internal/security"
	"relay/internal/store/postgres"
	"relay/internal/upstream"
)

func main() {
	if err := run(); err != nil {
		slog.Error("server stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx := context.Background()
	store, err := postgres.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		return err
	}
	cipher, err := security.NewCipher(cfg.EncryptionKey)
	if err != nil {
		return err
	}

	var limiter *ratelimit.Limiter
	if cfg.RedisURL != "" {
		limiter, err = ratelimit.Open(cfg.RedisURL)
		if err != nil {
			return err
		}
		if err := limiter.Ping(ctx); err != nil {
			if cfg.Environment == "production" {
				return err
			}
			slog.Warn("Redis unavailable; development server will run without distributed rate limiting", "error", err)
			_ = limiter.Close()
			limiter = nil
		} else {
			defer limiter.Close()
		}
	}

	if cfg.BootstrapAdminEmail != "" && cfg.BootstrapAdminPassword != "" {
		passwordHash, err := security.HashPassword(cfg.BootstrapAdminPassword)
		if err != nil {
			return err
		}
		admin, err := store.CreateBootstrapAdmin(ctx, cfg.BootstrapAdminEmail, "系统管理员", passwordHash)
		if err != nil {
			return err
		}
		if cfg.BootstrapInviteCode != "" {
			ciphertext, err := cipher.Encrypt(cfg.BootstrapInviteCode)
			if err != nil {
				return err
			}
			if err := store.CreateBootstrapInvite(ctx, security.Digest(cfg.KeyHashSecret, cfg.BootstrapInviteCode), ciphertext, "bootstrap preview invite", admin.ID); err != nil {
				return err
			}
		}
	}
	if err := provisionDefaultAPIKeys(ctx, store, cipher, cfg.KeyHashSecret); err != nil {
		return err
	}
	stopContext, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	recoveryContext, stopRecovery := context.WithCancel(stopContext)
	recoveryDone := make(chan struct{})
	go func() {
		defer close(recoveryDone)
		runReservationRecovery(recoveryContext, store, time.Minute, reservationStaleAge(cfg.UpstreamTimeout, cfg.ImageRequestTimeout))
	}()
	defer func() { stopRecovery(); <-recoveryDone }()
	monitorCollector := monitor.New()
	monitorCollector.Start(stopContext, 5*time.Second)

	gatewayHandler := gateway.NewWithMaxRequestBody(store, cipher, cfg.KeyHashSecret, cfg.UpstreamTimeout, limiter, cfg.AllowLoopbackUpstream, cfg.MaxRequestBodyBytes, cfg.AllowedPrivateUpstreamCIDRs)
	gatewayHandler.SetConcurrencyLimits(cfg.GlobalConcurrencyLimit, cfg.PerUserConcurrencyLimit)
	gatewayHandler.SetImageRequestTimeout(cfg.ImageRequestTimeout)
	gatewayHandler.SetReservationOutputTokenCap(cfg.ReservationOutputTokenCap)
	go func() {
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			if err := store.PurgeBriefs(stopContext); err != nil && stopContext.Err() == nil {
				slog.Warn("marketplace brief cleanup failed", "error", err)
			}
			select {
			case <-stopContext.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	go runChannelHealthProbes(stopContext, store, cipher, cfg)
	if cfg.COS.Enabled {
		imagePublisher, err := imagecdn.NewCOSPublisher(cfg.COS)
		if err != nil {
			return err
		}
		gatewayHandler.SetImagePublisher(imagePublisher)
	}
	productionDone := make(chan struct{})
	go func() {
		defer close(productionDone)
		gatewayHandler.RunProduction(stopContext, cfg.MarketDailyLimit)
	}()
	defer func() { stop(); <-productionDone }()
	api := httpapi.New(cfg, store, cipher, limiter, gatewayHandler, monitorCollector)
	server := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           api.Router(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       cfg.UpstreamTimeout,
		WriteTimeout:      0,
		IdleTimeout:       90 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-stopContext.Done()
		shutdownContext, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownContext)
	}()
	slog.Info("relay server listening", "addr", cfg.HTTPAddr)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	// ListenAndServe returns as soon as shutdown starts. Keep the database open
	// until the existing bounded graceful-shutdown window has finished.
	<-shutdownDone
	return nil
}

func runChannelHealthProbes(ctx context.Context, store *postgres.Store, cipher *security.Cipher, cfg config.Config) {
	client := upstream.NewHTTPClient(15*time.Second, cfg.AllowLoopbackUpstream, cfg.AllowedPrivateUpstreamCIDRs)
	previous := make(map[string]bool)
	probe := func() {
		channels, err := store.ListOpenAIChannels(ctx)
		if err != nil {
			slog.Warn("channel health probe list failed", "error", err)
			return
		}
		for _, channel := range channels {
			if !channel.Enabled {
				continue
			}
			key, err := cipher.Decrypt(channel.Ciphertext)
			healthy := false
			if err == nil {
				req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(channel.BaseURL, "/")+"/models", nil)
				if reqErr == nil {
					req.Header.Set("Authorization", "Bearer "+key)
					resp, doErr := client.Do(req)
					if doErr == nil {
						healthy = resp.StatusCode >= 200 && resp.StatusCode < 300
						resp.Body.Close()
					}
				}
			}
			_ = store.SetOpenAIHealth(context.WithoutCancel(ctx), channel.ID, healthy)
			if old, seen := previous[channel.ID]; seen && old != healthy {
				slog.Warn("openai channel health changed", "channel", channel.Name, "healthy", healthy)
			}
			previous[channel.ID] = healthy
		}
	}
	probe()
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			probe()
		case <-ctx.Done():
			return
		}
	}
}

func provisionDefaultAPIKeys(ctx context.Context, store *postgres.Store, cipher *security.Cipher, hashSecret string) error {
	userIDs, err := store.ActiveUserIDsWithoutAPIKeys(ctx)
	if err != nil {
		return err
	}
	for _, userID := range userIDs {
		raw, prefix, suffix, err := security.NewAPIKey()
		if err != nil {
			return err
		}
		ciphertext, err := cipher.Encrypt(raw)
		if err != nil {
			return err
		}
		created, err := store.EnsureDefaultAPIKey(ctx, userID, postgres.APIKeyMaterial{
			Digest:     security.Digest(hashSecret, raw),
			Prefix:     prefix,
			Suffix:     suffix,
			Ciphertext: ciphertext,
		})
		if err != nil {
			return err
		}
		if created {
			slog.Info("created default API key for existing user", "user_id", userID)
		}
	}
	return nil
}
