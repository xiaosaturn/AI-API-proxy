package httpapi

import (
	"context"
	"net/http"
	"time"

	"relay/internal/domain"
)

const globalTokenStatsTTL = 30 * time.Second
const maxPublicStatsAdjustment int64 = 9_000_000_000_000_000
const maxPublicStatValue int64 = 9_007_199_254_740_991

func (s *Server) cachedGlobalTokenStats(ctx context.Context) (domain.GlobalTokenStats, error) {
	s.tokenStatsMu.Lock()
	defer s.tokenStatsMu.Unlock()

	if !s.tokenStatsAt.IsZero() && time.Since(s.tokenStatsAt) < globalTokenStatsTTL {
		return s.tokenStats, nil
	}
	stats, err := s.store.GlobalTokenStats(ctx)
	if err != nil {
		// A previously generated aggregate is safer for the public homepage than
		// failing during a brief database interruption.
		if !s.tokenStatsAt.IsZero() {
			return s.tokenStats, nil
		}
		return domain.GlobalTokenStats{}, err
	}
	s.tokenStats = stats
	s.tokenStatsAt = time.Now()
	return stats, nil
}

func (s *Server) cachedPublicTokenStatsAdjustment(ctx context.Context) (domain.PublicTokenStatsAdjustment, error) {
	s.publicStatsMu.Lock()
	defer s.publicStatsMu.Unlock()

	if !s.publicStatsAt.IsZero() && time.Since(s.publicStatsAt) < globalTokenStatsTTL {
		return s.publicStatsAdjustment, nil
	}
	adjustment, err := s.store.PublicTokenStatsAdjustment(ctx)
	if err != nil {
		if !s.publicStatsAt.IsZero() {
			return s.publicStatsAdjustment, nil
		}
		return domain.PublicTokenStatsAdjustment{}, err
	}
	s.publicStatsAdjustment = adjustment
	s.publicStatsAt = time.Now()
	return adjustment, nil
}

func safePublicStatAdd(realValue, adjustment int64) int64 {
	if realValue < 0 {
		realValue = 0
	}
	if adjustment < 0 {
		adjustment = 0
	}
	if realValue >= maxPublicStatValue || adjustment > maxPublicStatValue-realValue {
		return maxPublicStatValue
	}
	return realValue + adjustment
}

func validPublicStatsAdjustment(input domain.PublicTokenStatsAdjustment) bool {
	values := []int64{input.TotalTokens, input.TodayTokens, input.OfficialCostMicrousd, input.UsersWithUsage, input.CompletedRequestsWithUsage}
	for _, value := range values {
		if value < 0 || value > maxPublicStatsAdjustment {
			return false
		}
	}
	return true
}

func (s *Server) publicTokenStats(w http.ResponseWriter, r *http.Request) {
	stats, err := s.cachedGlobalTokenStats(r.Context())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "stats_unavailable", "平台用量统计暂不可用")
		return
	}
	adjustment, err := s.cachedPublicTokenStatsAdjustment(r.Context())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "stats_unavailable", "平台用量统计暂不可用")
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=30, stale-while-revalidate=60")
	writeJSON(w, http.StatusOK, map[string]any{
		"today_tokens":                  safePublicStatAdd(stats.TodayTokens, adjustment.TodayTokens),
		"total_tokens":                  safePublicStatAdd(stats.TotalTokens, adjustment.TotalTokens),
		"total_official_cost_microusd":  safePublicStatAdd(stats.TotalOfficialCostMicrousd, adjustment.OfficialCostMicrousd),
		"users_with_usage":              safePublicStatAdd(stats.UsersWithUsage, adjustment.UsersWithUsage),
		"completed_requests_with_usage": safePublicStatAdd(stats.CompletedRequestsWithUsage, adjustment.CompletedRequestsWithUsage),
		"generated_at":                  stats.GeneratedAt,
	})
}

func (s *Server) updatePublicTokenStatsAdjustment(w http.ResponseWriter, r *http.Request) {
	var input domain.PublicTokenStatsAdjustment
	if err := decodeJSON(w, r, &input, 16<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if !validPublicStatsAdjustment(input) {
		writeError(w, http.StatusBadRequest, "invalid_adjustment", "首页展示增量必须是 0 到 9,000,000,000,000,000 之间的整数")
		return
	}

	adjustment, err := s.store.UpdatePublicTokenStatsAdjustment(r.Context(), currentUser(r).ID, input)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "保存首页展示增量失败")
		return
	}
	s.publicStatsMu.Lock()
	s.publicStatsAdjustment = adjustment
	s.publicStatsAt = time.Now()
	s.publicStatsMu.Unlock()
	writeJSON(w, http.StatusOK, adjustment)
}
