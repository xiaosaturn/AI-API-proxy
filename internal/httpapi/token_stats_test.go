package httpapi

import (
	"testing"

	"relay/internal/domain"
)

func TestSafePublicStatAdd(t *testing.T) {
	tests := []struct {
		name       string
		realValue  int64
		adjustment int64
		want       int64
	}{
		{name: "adds adjustment", realValue: 120, adjustment: 30, want: 150},
		{name: "ignores negative real", realValue: -10, adjustment: 5, want: 5},
		{name: "ignores negative adjustment", realValue: 10, adjustment: -5, want: 10},
		{name: "caps at javascript safe integer", realValue: maxPublicStatValue - 2, adjustment: 5, want: maxPublicStatValue},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := safePublicStatAdd(test.realValue, test.adjustment); got != test.want {
				t.Fatalf("safePublicStatAdd(%d,%d)=%d, want %d", test.realValue, test.adjustment, got, test.want)
			}
		})
	}
}

func TestValidPublicStatsAdjustment(t *testing.T) {
	valid := domain.PublicTokenStatsAdjustment{
		TotalTokens: maxPublicStatsAdjustment,
		TodayTokens: 1,
	}
	if !validPublicStatsAdjustment(valid) {
		t.Fatal("valid public statistics adjustment was rejected")
	}
	valid.UsersWithUsage = -1
	if validPublicStatsAdjustment(valid) {
		t.Fatal("negative public statistics adjustment was accepted")
	}
	valid.UsersWithUsage = 0
	valid.OfficialCostMicrousd = maxPublicStatsAdjustment + 1
	if validPublicStatsAdjustment(valid) {
		t.Fatal("oversized public statistics adjustment was accepted")
	}
}
