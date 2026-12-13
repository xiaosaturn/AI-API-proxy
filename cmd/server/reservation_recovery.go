package main

import (
	"context"
	"log/slog"
	"time"
)

type staleReservationStore interface {
	MarkStaleReservations(context.Context, time.Duration) (int64, error)
}

func reservationStaleAge(upstreamTimeout, imageTimeout time.Duration) time.Duration {
	return max(15*time.Minute, max(upstreamTimeout, imageTimeout)+5*time.Minute)
}

func runReservationRecovery(ctx context.Context, store staleReservationStore, interval, olderThan time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		count, err := store.MarkStaleReservations(checkCtx, olderThan)
		cancel()
		if err != nil && ctx.Err() == nil {
			slog.Warn("stale reservation recovery failed", "error", err)
		} else if count > 0 {
			slog.Warn("stale reservations marked for manual reconciliation", "count", count)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
