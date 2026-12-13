package postgres

import (
	"context"
	"time"

	"relay/internal/domain"
)

func (s *Store) PublicTokenStatsAdjustment(ctx context.Context) (domain.PublicTokenStatsAdjustment, error) {
	var adjustment domain.PublicTokenStatsAdjustment
	err := s.pool.QueryRow(ctx, `
		SELECT total_tokens,today_tokens,official_cost_microusd,users_with_usage,completed_requests,updated_at
		FROM public_token_stats_adjustments
		WHERE singleton=true`).Scan(
		&adjustment.TotalTokens,
		&adjustment.TodayTokens,
		&adjustment.OfficialCostMicrousd,
		&adjustment.UsersWithUsage,
		&adjustment.CompletedRequestsWithUsage,
		&adjustment.UpdatedAt,
	)
	return adjustment, err
}

func (s *Store) UpdatePublicTokenStatsAdjustment(ctx context.Context, actorID string, adjustment domain.PublicTokenStatsAdjustment) (domain.PublicTokenStatsAdjustment, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.PublicTokenStatsAdjustment{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	err = tx.QueryRow(ctx, `
		INSERT INTO public_token_stats_adjustments(
			singleton,total_tokens,today_tokens,official_cost_microusd,users_with_usage,completed_requests,updated_by,updated_at
		) VALUES(true,$1,$2,$3,$4,$5,$6,now())
		ON CONFLICT(singleton) DO UPDATE SET
			total_tokens=EXCLUDED.total_tokens,
			today_tokens=EXCLUDED.today_tokens,
			official_cost_microusd=EXCLUDED.official_cost_microusd,
			users_with_usage=EXCLUDED.users_with_usage,
			completed_requests=EXCLUDED.completed_requests,
			updated_by=EXCLUDED.updated_by,
			updated_at=now()
		RETURNING total_tokens,today_tokens,official_cost_microusd,users_with_usage,completed_requests,updated_at`,
		adjustment.TotalTokens,
		adjustment.TodayTokens,
		adjustment.OfficialCostMicrousd,
		adjustment.UsersWithUsage,
		adjustment.CompletedRequestsWithUsage,
		actorID,
	).Scan(
		&adjustment.TotalTokens,
		&adjustment.TodayTokens,
		&adjustment.OfficialCostMicrousd,
		&adjustment.UsersWithUsage,
		&adjustment.CompletedRequestsWithUsage,
		&adjustment.UpdatedAt,
	)
	if err != nil {
		return domain.PublicTokenStatsAdjustment{}, err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO audit_logs(actor_user_id,action,target_type,target_id,metadata)
		VALUES($1,'public_stats.adjustment_update','public_stats','homepage',jsonb_build_object(
			'total_tokens',$2::bigint,
			'today_tokens',$3::bigint,
			'official_cost_microusd',$4::bigint,
			'users_with_usage',$5::bigint,
			'completed_requests_with_usage',$6::bigint
		))`, actorID, adjustment.TotalTokens, adjustment.TodayTokens, adjustment.OfficialCostMicrousd,
		adjustment.UsersWithUsage, adjustment.CompletedRequestsWithUsage)
	if err != nil {
		return domain.PublicTokenStatsAdjustment{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.PublicTokenStatsAdjustment{}, err
	}
	return adjustment, nil
}

// GlobalTokenStats aggregates completed usage across every user. Base model
// rates are used without the platform/user multiplier, so the official-cost
// fields remain comparable with OpenAI's standard 1x pricing.
func (s *Store) GlobalTokenStats(ctx context.Context) (domain.GlobalTokenStats, error) {
	var stats domain.GlobalTokenStats
	err := s.pool.QueryRow(ctx, `
		WITH official_prices AS (
			SELECT DISTINCT ON (model)
				model,
				input_per_million_microusd,
				cached_input_per_million_microusd,
				output_per_million_microusd,
				long_context_threshold_tokens,
				long_context_input_per_million_microusd,
				long_context_cached_input_per_million_microusd,
				long_context_output_per_million_microusd
			FROM model_prices
			WHERE active=true
			  AND (
				price_type='text'
				OR (price_type='image' AND (input_per_million_microusd > 0 OR output_per_million_microusd > 0))
			  )
			ORDER BY model,
				CASE WHEN price_type='text' THEN 0 ELSE 1 END,
				created_at DESC
		), completed AS (
			SELECT r.*,
				(
					GREATEST(r.input_tokens - LEAST(r.cached_input_tokens,r.input_tokens),0)::numeric
						* COALESCE(CASE WHEN p.long_context_threshold_tokens > 0 AND r.input_tokens > p.long_context_threshold_tokens
							THEN p.long_context_input_per_million_microusd ELSE p.input_per_million_microusd END,0)
					+ LEAST(r.cached_input_tokens,r.input_tokens)::numeric
						* COALESCE(CASE WHEN p.long_context_threshold_tokens > 0 AND r.input_tokens > p.long_context_threshold_tokens
							THEN p.long_context_cached_input_per_million_microusd ELSE p.cached_input_per_million_microusd END,0)
					+ r.output_tokens::numeric
						* COALESCE(CASE WHEN p.long_context_threshold_tokens > 0 AND r.input_tokens > p.long_context_threshold_tokens
							THEN p.long_context_output_per_million_microusd ELSE p.output_per_million_microusd END,0)
				) AS official_cost_numerator
			FROM requests r
			LEFT JOIN official_prices p ON p.model=r.model
			WHERE r.status='completed'
		)
		SELECT
			COALESCE(SUM(input_tokens) FILTER (WHERE created_at >= date_trunc('day',now() AT TIME ZONE 'Asia/Shanghai') AT TIME ZONE 'Asia/Shanghai'),0),
			COALESCE(SUM(cached_input_tokens) FILTER (WHERE created_at >= date_trunc('day',now() AT TIME ZONE 'Asia/Shanghai') AT TIME ZONE 'Asia/Shanghai'),0),
			COALESCE(SUM(output_tokens) FILTER (WHERE created_at >= date_trunc('day',now() AT TIME ZONE 'Asia/Shanghai') AT TIME ZONE 'Asia/Shanghai'),0),
			COALESCE(SUM(input_tokens + output_tokens) FILTER (WHERE created_at >= date_trunc('day',now() AT TIME ZONE 'Asia/Shanghai') AT TIME ZONE 'Asia/Shanghai'),0),
			CEIL(COALESCE(SUM(official_cost_numerator) FILTER (WHERE created_at >= date_trunc('day',now() AT TIME ZONE 'Asia/Shanghai') AT TIME ZONE 'Asia/Shanghai'),0) / 1000000)::bigint,
			COALESCE(SUM(cost_microusd) FILTER (WHERE created_at >= date_trunc('day',now() AT TIME ZONE 'Asia/Shanghai') AT TIME ZONE 'Asia/Shanghai'),0),
			COALESCE(SUM(input_tokens),0),
			COALESCE(SUM(cached_input_tokens),0),
			COALESCE(SUM(output_tokens),0),
			COALESCE(SUM(input_tokens + output_tokens),0),
			CEIL(COALESCE(SUM(official_cost_numerator),0) / 1000000)::bigint,
			COALESCE(SUM(cost_microusd),0),
			COUNT(DISTINCT user_id) FILTER (WHERE input_tokens + output_tokens > 0),
			COUNT(*) FILTER (WHERE input_tokens + output_tokens > 0)
		FROM completed`).Scan(
		&stats.TodayInputTokens,
		&stats.TodayCachedInputTokens,
		&stats.TodayOutputTokens,
		&stats.TodayTokens,
		&stats.TodayOfficialCostMicrousd,
		&stats.TodayBilledMicrousd,
		&stats.TotalInputTokens,
		&stats.TotalCachedInputTokens,
		&stats.TotalOutputTokens,
		&stats.TotalTokens,
		&stats.TotalOfficialCostMicrousd,
		&stats.TotalBilledMicrousd,
		&stats.UsersWithUsage,
		&stats.CompletedRequestsWithUsage,
	)
	if err != nil {
		return domain.GlobalTokenStats{}, err
	}
	stats.GeneratedAt = time.Now().UTC()
	return stats, nil
}
