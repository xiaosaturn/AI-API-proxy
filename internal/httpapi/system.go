package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"relay/internal/domain"
	"relay/internal/monitor"
	"relay/internal/ratelimit"
	"relay/internal/store/postgres"
)

type systemMonitoringResponse struct {
	GeneratedAt time.Time                         `json:"generated_at"`
	Runtime     monitor.Snapshot                  `json:"runtime"`
	Database    systemDatabaseSnapshot            `json:"database"`
	Redis       ratelimit.Snapshot                `json:"redis"`
	Traffic     postgres.TrafficSnapshot          `json:"traffic"`
	Limits      systemMonitoringReference         `json:"limits"`
	PublicStats domain.PublicTokenStatsAdjustment `json:"public_stats"`
}

type systemDatabaseSnapshot struct {
	Available        bool                          `json:"available"`
	TrafficAvailable bool                          `json:"traffic_available"`
	Pool             postgres.DatabasePoolSnapshot `json:"pool"`
}

type systemMonitoringReference struct {
	RecommendedTextConcurrency  int   `json:"recommended_text_concurrency"`
	RecommendedImageConcurrency int   `json:"recommended_image_concurrency"`
	GlobalConcurrencyLimit      int   `json:"global_concurrency_limit"`
	PerUserConcurrencyLimit     int   `json:"per_user_concurrency_limit"`
	MaxRequestBodyBytes         int64 `json:"max_request_body_bytes"`
}

func (s *Server) systemMonitoring(w http.ResponseWriter, r *http.Request) {
	if s.monitor == nil {
		writeError(w, http.StatusServiceUnavailable, "monitor_unavailable", "系统监控尚未启动")
		return
	}
	publicStats, publicStatsErr := s.cachedPublicTokenStatsAdjustment(r.Context())
	if publicStatsErr != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "无法读取首页展示配置")
		return
	}
	runtimeSnapshot := s.monitor.Snapshot()
	trafficContext, cancelTraffic := context.WithTimeout(r.Context(), 2*time.Second)
	traffic, trafficErr := s.store.TrafficSnapshot(trafficContext)
	cancelTraffic()
	if traffic.TopEndpoints == nil {
		traffic.TopEndpoints = make([]postgres.EndpointTraffic, 0)
	}
	if traffic.WindowMinutes <= 0 {
		traffic.WindowMinutes = 5
	}
	if trafficErr != nil {
		slog.Warn("system monitoring traffic snapshot unavailable", "error", trafficErr)
	}
	redisSnapshot := ratelimit.Snapshot{}
	if s.limiter != nil {
		redisContext, cancelRedis := context.WithTimeout(r.Context(), time.Second)
		redisSnapshot = s.limiter.Snapshot(redisContext)
		cancelRedis()
	}
	recommendedText := runtimeSnapshot.CPUCount * 4
	if recommendedText < 8 {
		recommendedText = 8
	}
	writeJSON(w, http.StatusOK, systemMonitoringResponse{
		GeneratedAt: time.Now().UTC(),
		Runtime:     runtimeSnapshot,
		Database: systemDatabaseSnapshot{
			Available:        true,
			TrafficAvailable: trafficErr == nil,
			Pool:             s.store.DatabasePoolSnapshot(),
		},
		Redis:   redisSnapshot,
		Traffic: traffic,
		Limits: systemMonitoringReference{
			RecommendedTextConcurrency:  recommendedText,
			RecommendedImageConcurrency: 1,
			GlobalConcurrencyLimit:      s.cfg.GlobalConcurrencyLimit,
			PerUserConcurrencyLimit:     s.cfg.PerUserConcurrencyLimit,
			MaxRequestBodyBytes:         s.cfg.MaxRequestBodyBytes,
		},
		PublicStats: publicStats,
	})
}
