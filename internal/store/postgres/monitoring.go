package postgres

import "context"

type DatabasePoolSnapshot struct {
	MaxConns             int32 `json:"max_conns"`
	TotalConns           int32 `json:"total_conns"`
	AcquiredConns        int32 `json:"acquired_conns"`
	IdleConns            int32 `json:"idle_conns"`
	ConstructingConns    int32 `json:"constructing_conns"`
	AcquireCount         int64 `json:"acquire_count"`
	AcquireDurationMS    int64 `json:"acquire_duration_ms"`
	EmptyAcquireCount    int64 `json:"empty_acquire_count"`
	CanceledAcquireCount int64 `json:"canceled_acquire_count"`
}

type EndpointTraffic struct {
	Endpoint         string  `json:"endpoint"`
	Requests         int64   `json:"requests"`
	SuccessRate      float64 `json:"success_rate"`
	AverageLatencyMS float64 `json:"average_latency_ms"`
}

type TrafficSnapshot struct {
	WindowMinutes     int               `json:"window_minutes"`
	Requests          int64             `json:"requests"`
	Success           int64             `json:"success"`
	Failed            int64             `json:"failed"`
	SuccessRate       float64           `json:"success_rate"`
	AverageLatencyMS  float64           `json:"average_latency_ms"`
	P95LatencyMS      float64           `json:"p95_latency_ms"`
	ReservedRequests  int64             `json:"reserved_requests"`
	ReconcileRequests int64             `json:"reconcile_requests"`
	EnabledChannels   int64             `json:"enabled_channels"`
	HealthyChannels   int64             `json:"healthy_channels"`
	TopEndpoints      []EndpointTraffic `json:"top_endpoints"`
}

func newTrafficSnapshot() TrafficSnapshot {
	return TrafficSnapshot{
		WindowMinutes: 5,
		SuccessRate:   100,
		TopEndpoints:  make([]EndpointTraffic, 0),
	}
}

func (s *Store) DatabasePoolSnapshot() DatabasePoolSnapshot {
	stats := s.pool.Stat()
	return DatabasePoolSnapshot{
		MaxConns:             stats.MaxConns(),
		TotalConns:           stats.TotalConns(),
		AcquiredConns:        stats.AcquiredConns(),
		IdleConns:            stats.IdleConns(),
		ConstructingConns:    stats.ConstructingConns(),
		AcquireCount:         stats.AcquireCount(),
		AcquireDurationMS:    stats.AcquireDuration().Milliseconds(),
		EmptyAcquireCount:    stats.EmptyAcquireCount(),
		CanceledAcquireCount: stats.CanceledAcquireCount(),
	}
}

func (s *Store) TrafficSnapshot(ctx context.Context) (TrafficSnapshot, error) {
	result := newTrafficSnapshot()
	err := s.pool.QueryRow(ctx, `
		SELECT COUNT(*),
		       COUNT(*) FILTER (WHERE status='success'),
		       COUNT(*) FILTER (WHERE status='failed'),
		       COALESCE(AVG(latency_ms)::double precision,0),
		       COALESCE(percentile_cont(0.95) WITHIN GROUP (ORDER BY latency_ms)::double precision,0)
		FROM api_call_logs
		WHERE created_at >= now() - interval '5 minutes'`).Scan(
		&result.Requests, &result.Success, &result.Failed, &result.AverageLatencyMS, &result.P95LatencyMS)
	if err != nil {
		return result, err
	}
	if result.Requests > 0 {
		result.SuccessRate = float64(result.Success) * 100 / float64(result.Requests)
	} else {
		result.SuccessRate = 100
	}
	if err := s.pool.QueryRow(ctx, `
		SELECT COUNT(*) FILTER (WHERE status='reserved'),
		       COUNT(*) FILTER (WHERE status='reconcile')
		FROM requests
		WHERE status IN ('reserved','reconcile')`).Scan(&result.ReservedRequests, &result.ReconcileRequests); err != nil {
		return result, err
	}
	if err := s.pool.QueryRow(ctx, `
		SELECT COUNT(*) FILTER (WHERE enabled),
		       COUNT(*) FILTER (WHERE enabled AND last_healthy)
		FROM openai_channels`).Scan(&result.EnabledChannels, &result.HealthyChannels); err != nil {
		return result, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT endpoint,
		       COUNT(*) AS requests,
		       COUNT(*) FILTER (WHERE status='success') * 100.0 / COUNT(*) AS success_rate,
		       AVG(latency_ms)::double precision AS average_latency_ms
		FROM api_call_logs
		WHERE created_at >= now() - interval '5 minutes'
		GROUP BY endpoint
		ORDER BY requests DESC, endpoint
		LIMIT 6`)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var item EndpointTraffic
		if err := rows.Scan(&item.Endpoint, &item.Requests, &item.SuccessRate, &item.AverageLatencyMS); err != nil {
			return result, err
		}
		result.TopEndpoints = append(result.TopEndpoints, item)
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	return result, nil
}
