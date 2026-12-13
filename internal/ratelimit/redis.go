package ratelimit

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

type Limiter struct {
	client *redis.Client
}

type Snapshot struct {
	Configured      bool   `json:"configured"`
	Available       bool   `json:"available"`
	TotalConns      uint32 `json:"total_conns"`
	IdleConns       uint32 `json:"idle_conns"`
	PendingRequests uint32 `json:"pending_requests"`
	Hits            uint32 `json:"hits"`
	Misses          uint32 `json:"misses"`
	Timeouts        uint32 `json:"timeouts"`
}

func Open(redisURL string) (*Limiter, error) {
	options, err := redis.ParseURL(redisURL)
	if err != nil {
		return nil, fmt.Errorf("parse Redis URL: %w", err)
	}
	return &Limiter{client: redis.NewClient(options)}, nil
}

func (l *Limiter) Ping(ctx context.Context) error {
	return l.client.Ping(ctx).Err()
}

func (l *Limiter) Snapshot(ctx context.Context) Snapshot {
	stats := l.client.PoolStats()
	return Snapshot{
		Configured:      true,
		Available:       l.client.Ping(ctx).Err() == nil,
		TotalConns:      stats.TotalConns,
		IdleConns:       stats.IdleConns,
		PendingRequests: stats.PendingRequests,
		Hits:            stats.Hits,
		Misses:          stats.Misses,
		Timeouts:        stats.Timeouts,
	}
}

func (l *Limiter) Close() error { return l.client.Close() }

func (l *Limiter) AllowRPM(ctx context.Context, keyID string, limit int) (bool, int64, error) {
	if limit <= 0 {
		return false, 0, errors.New("rate limit must be positive")
	}
	now := time.Now().UTC()
	window := now.Truncate(time.Minute)
	key := fmt.Sprintf("relay:rate:%s:%d", keyID, window.Unix())
	pipe := l.client.TxPipeline()
	countCommand := pipe.Incr(ctx, key)
	pipe.Expire(ctx, key, 2*time.Minute)
	if _, err := pipe.Exec(ctx); err != nil {
		return false, 0, err
	}
	count := countCommand.Val()
	return count <= int64(limit), max(0, int64(limit)-count), nil
}

// AcquireConcurrency reserves one shared in-flight slot for a user.
func (l *Limiter) AcquireConcurrency(ctx context.Context, keyID string, limit int) (bool, error) {
	if l == nil || limit <= 0 {
		return false, errors.New("invalid concurrency limit")
	}
	key := fmt.Sprintf("relay:concurrency:%s", keyID)
	n := l.client.Incr(ctx, key).Val()
	_ = l.client.Expire(ctx, key, 10*time.Minute).Err()
	if n > int64(limit) {
		_ = l.client.Decr(ctx, key).Err()
		return false, nil
	}
	return true, nil
}

func (l *Limiter) ReleaseConcurrency(ctx context.Context, keyID string) {
	if l == nil {
		return
	}
	key := fmt.Sprintf("relay:concurrency:%s", keyID)
	_ = l.client.Decr(ctx, key).Err()
}
