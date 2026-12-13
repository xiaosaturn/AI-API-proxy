package postgres_test

import (
	"context"
	"os"
	"testing"

	"relay/internal/store/postgres"
)

func TestGlobalTokenStatsAreInternallyConsistent(t *testing.T) {
	if os.Getenv("AIAPI_RUN_TOKEN_STATS_TEST") != "1" {
		t.Skip("set AIAPI_RUN_TOKEN_STATS_TEST=1 to run the read-only token statistics test")
	}
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Fatal("DATABASE_URL is required")
	}

	ctx := context.Background()
	store, err := postgres.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	stats, err := store.GlobalTokenStats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stats.TotalTokens != stats.TotalInputTokens+stats.TotalOutputTokens {
		t.Fatalf("total tokens mismatch: got %d, want %d", stats.TotalTokens, stats.TotalInputTokens+stats.TotalOutputTokens)
	}
	if stats.TodayTokens != stats.TodayInputTokens+stats.TodayOutputTokens {
		t.Fatalf("today tokens mismatch: got %d, want %d", stats.TodayTokens, stats.TodayInputTokens+stats.TodayOutputTokens)
	}
	if stats.TotalCachedInputTokens > stats.TotalInputTokens || stats.TodayCachedInputTokens > stats.TodayInputTokens {
		t.Fatal("cached input tokens exceeded total input tokens")
	}
	if stats.TotalOfficialCostMicrousd < 0 || stats.TodayOfficialCostMicrousd < 0 {
		t.Fatal("official cost estimate must not be negative")
	}
}
