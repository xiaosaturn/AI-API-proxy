package gateway

import (
	"net/http"
	"testing"
	"time"

	"relay/internal/store/postgres"
)

func TestRetryableChannelStatus(t *testing.T) {
	for _, status := range []int{
		http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden, http.StatusNotFound, http.StatusMethodNotAllowed,
		http.StatusRequestTimeout, http.StatusConflict, http.StatusTooManyRequests, http.StatusBadGateway,
	} {
		if !retryableChannelStatus(status) {
			t.Fatalf("status %d should trigger channel failover", status)
		}
	}
	for _, status := range []int{http.StatusBadRequest, http.StatusUnprocessableEntity, http.StatusOK} {
		if retryableChannelStatus(status) {
			t.Fatalf("status %d should not trigger channel failover", status)
		}
	}
}

func TestUpstreamBalancerSmoothWeightedRoundRobin(t *testing.T) {
	balancer := newUpstreamBalancer(30 * time.Second)
	channels := []postgres.OpenAIChannel{
		{ID: "tokyo-1", Priority: 1, Weight: 3},
		{ID: "tokyo-2", Priority: 2, Weight: 1},
	}
	counts := map[string]int{}
	for range 40 {
		ordered := balancer.order(channels)
		counts[ordered[0].ID]++
	}
	if counts["tokyo-1"] != 30 || counts["tokyo-2"] != 10 {
		t.Fatalf("weighted distribution=%v, want 30/10", counts)
	}
}

func TestUpstreamBalancerUsesStandbyDuringCooldown(t *testing.T) {
	now := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	balancer := newUpstreamBalancer(30 * time.Second)
	balancer.now = func() time.Time { return now }
	channels := []postgres.OpenAIChannel{
		{ID: "primary", Priority: 1, Weight: 100},
		{ID: "standby", Priority: 2, Weight: 0},
	}
	if got := balancer.order(channels)[0].ID; got != "primary" {
		t.Fatalf("initial primary=%q, want primary", got)
	}
	balancer.markFailure("primary")
	if got := balancer.order(channels)[0].ID; got != "standby" {
		t.Fatalf("cooldown primary=%q, want standby", got)
	}
	now = now.Add(31 * time.Second)
	if got := balancer.order(channels)[0].ID; got != "primary" {
		t.Fatalf("recovered primary=%q, want primary", got)
	}
}

func TestUpstreamBalancerOrdersFallbackByPriority(t *testing.T) {
	balancer := newUpstreamBalancer(30 * time.Second)
	channels := []postgres.OpenAIChannel{
		{ID: "selected", Priority: 20, Weight: 100},
		{ID: "fallback-later", Priority: 30, Weight: 0},
		{ID: "fallback-first", Priority: 10, Weight: 0},
	}
	ordered := balancer.order(channels)
	if len(ordered) != 3 || ordered[0].ID != "selected" || ordered[1].ID != "fallback-first" || ordered[2].ID != "fallback-later" {
		t.Fatalf("unexpected fallback order: %+v", ordered)
	}
}
