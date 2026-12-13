package gateway

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"relay/internal/store/postgres"
)

// Keep a bad or overloaded provider from blocking a request when another
// configured OpenAI channel can serve the same model. The admin UI can still
// configure more channels; only one request is ever attempted per channel.
// Bound the total number of upstream attempts for one client request. Attempts
// rotate across the ordered channels so a transiently overloaded provider does
// not consume all retries by itself.
const maxUpstreamAttempts = 5

type weightedRouteState struct {
	current map[string]int64
}

// upstreamBalancer performs smooth weighted round-robin for normal traffic.
// A failed channel is temporarily removed from primary selection, but remains
// a last-resort fallback so a stale health state cannot permanently isolate it.
type upstreamBalancer struct {
	mu           sync.Mutex
	routes       map[string]*weightedRouteState
	ejectedUntil map[string]time.Time
	cooldown     time.Duration
	now          func() time.Time
}

func newUpstreamBalancer(cooldown time.Duration) *upstreamBalancer {
	return &upstreamBalancer{
		routes:       make(map[string]*weightedRouteState),
		ejectedUntil: make(map[string]time.Time),
		cooldown:     cooldown,
		now:          time.Now,
	}
}

func (b *upstreamBalancer) order(channels []postgres.OpenAIChannel) []postgres.OpenAIChannel {
	if len(channels) <= 1 {
		return append([]postgres.OpenAIChannel(nil), channels...)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	active := make([]postgres.OpenAIChannel, 0, len(channels))
	for _, channel := range channels {
		if channel.Weight <= 0 || b.ejectedUntil[channel.ID].After(now) {
			continue
		}
		active = append(active, channel)
	}
	// A zero-weight standby becomes primary while every traffic-bearing channel
	// is cooling down. If every channel is cooling down, probe weighted channels
	// again rather than making the relay unavailable until the timer expires.
	if len(active) == 0 {
		for _, channel := range channels {
			if !b.ejectedUntil[channel.ID].After(now) {
				active = append(active, channel)
			}
		}
	}
	if len(active) == 0 {
		for _, channel := range channels {
			if channel.Weight > 0 {
				active = append(active, channel)
			}
		}
	}
	var selectedID string
	if len(active) > 0 {
		key := weightedRouteKey(active)
		state := b.routes[key]
		if state == nil {
			state = &weightedRouteState{current: make(map[string]int64)}
			b.routes[key] = state
		}
		var total, selectedCurrent int64
		for index, channel := range active {
			weight := int64(max(channel.Weight, 0))
			total += weight
			state.current[channel.ID] += weight
			if index == 0 || state.current[channel.ID] > selectedCurrent {
				selectedID = channel.ID
				selectedCurrent = state.current[channel.ID]
			}
		}
		state.current[selectedID] -= total
	}
	if selectedID == "" {
		selectedID = channels[0].ID
	}
	ordered := make([]postgres.OpenAIChannel, 0, len(channels))
	for _, channel := range channels {
		if channel.ID == selectedID {
			ordered = append(ordered, channel)
			break
		}
	}
	remaining := make([]postgres.OpenAIChannel, 0, len(channels)-1)
	for _, channel := range channels {
		if channel.ID != selectedID {
			remaining = append(remaining, channel)
		}
	}
	// Healthy/available fallbacks are attempted before channels still in their
	// cooldown. Priority only orders failover; it does not skew normal traffic.
	sort.SliceStable(remaining, func(i, j int) bool {
		leftEjected := b.ejectedUntil[remaining[i].ID].After(now)
		rightEjected := b.ejectedUntil[remaining[j].ID].After(now)
		if leftEjected != rightEjected {
			return !leftEjected
		}
		if remaining[i].Priority != remaining[j].Priority {
			return remaining[i].Priority < remaining[j].Priority
		}
		return remaining[i].CreatedAt.Before(remaining[j].CreatedAt)
	})
	return append(ordered, remaining...)
}

func weightedRouteKey(channels []postgres.OpenAIChannel) string {
	var builder strings.Builder
	for _, channel := range channels {
		builder.WriteString(channel.ID)
		builder.WriteByte(':')
		builder.WriteString(fmt.Sprint(channel.Weight))
		builder.WriteByte(';')
	}
	return builder.String()
}

func (b *upstreamBalancer) markFailure(channelID string) {
	if b == nil || channelID == "" {
		return
	}
	b.mu.Lock()
	b.ejectedUntil[channelID] = b.now().Add(b.cooldown)
	b.mu.Unlock()
}

func (b *upstreamBalancer) markSuccess(channelID string) {
	if b == nil || channelID == "" {
		return
	}
	b.mu.Lock()
	delete(b.ejectedUntil, channelID)
	b.mu.Unlock()
}

type upstreamUnavailableError struct {
	last error
}

func (e *upstreamUnavailableError) Error() string {
	if e == nil || e.last == nil {
		return "no usable upstream channel"
	}
	return fmt.Sprintf("all upstream channels unavailable: %v", e.last)
}

func (e *upstreamUnavailableError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.last
}

// executeWithFailover selects the primary channel by weight. Transport
// failures and provider-side transient statuses are retried, rotating through
// the remaining channels in failover-priority order. Once a response is
// returned to the caller, no further channel is attempted because streaming
// or generation side effects may have started.
func (h *Handler) executeWithFailover(
	ctx context.Context,
	channels []postgres.OpenAIChannel,
	requestID string,
	build func(postgres.OpenAIChannel, string) (*http.Request, error),
) (*http.Response, postgres.OpenAIChannel, string, error) {
	var lastErr error
	if h.upstreamBalancer != nil {
		channels = h.upstreamBalancer.order(channels)
	}
	if len(channels) == 0 {
		return nil, postgres.OpenAIChannel{}, "", &upstreamUnavailableError{last: errors.New("no usable upstream channel")}
	}
	attempts := maxUpstreamAttempts
	for index := 0; index < attempts; index++ {
		channel := channels[index%len(channels)]
		if ctx.Err() != nil {
			lastErr = ctx.Err()
			break
		}
		upstreamKey, err := h.cipher.Decrypt(channel.Ciphertext)
		if err != nil {
			lastErr = fmt.Errorf("decrypt channel %s: %w", channel.ID, err)
			h.upstreamBalancer.markFailure(channel.ID)
			_ = h.store.SetOpenAIHealth(context.WithoutCancel(ctx), channel.ID, false)
			continue
		}
		if err := h.store.SetRequestChannel(ctx, requestID, channel.ID); err != nil {
			return nil, postgres.OpenAIChannel{}, "", err
		}
		request, err := build(channel, upstreamKey)
		if err != nil {
			lastErr = err
			h.upstreamBalancer.markFailure(channel.ID)
			_ = h.store.SetOpenAIHealth(context.WithoutCancel(ctx), channel.ID, false)
			continue
		}
		response, err := h.client.Do(request)
		if err != nil {
			lastErr = err
			if ctx.Err() == nil {
				h.upstreamBalancer.markFailure(channel.ID)
			}
			_ = h.store.SetOpenAIHealth(context.WithoutCancel(ctx), channel.ID, false)
			continue
		}
		if retryableChannelStatus(response.StatusCode) && index+1 < attempts && ctx.Err() == nil {
			lastErr = fmt.Errorf("upstream returned HTTP %d", response.StatusCode)
			h.upstreamBalancer.markFailure(channel.ID)
			_ = h.store.SetOpenAIHealth(context.WithoutCancel(ctx), channel.ID, false)
			closeRetryResponse(response)
			continue
		}
		healthy := healthyChannelStatus(response.StatusCode)
		if healthy {
			h.upstreamBalancer.markSuccess(channel.ID)
		} else {
			h.upstreamBalancer.markFailure(channel.ID)
		}
		_ = h.store.SetOpenAIHealth(context.WithoutCancel(ctx), channel.ID, healthy)
		return response, channel, upstreamKey, nil
	}
	return nil, postgres.OpenAIChannel{}, "", &upstreamUnavailableError{last: lastErr}
}

func healthyChannelStatus(status int) bool {
	return status < http.StatusInternalServerError && status != http.StatusUnauthorized &&
		status != http.StatusPaymentRequired && status != http.StatusForbidden && status != http.StatusNotFound &&
		status != http.StatusMethodNotAllowed
}

func retryableChannelStatus(status int) bool {
	switch status {
	case http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden, http.StatusNotFound, http.StatusMethodNotAllowed,
		http.StatusRequestTimeout, http.StatusConflict, http.StatusTooEarly, http.StatusTooManyRequests:
		return true
	default:
		return status >= http.StatusInternalServerError
	}
}

func closeRetryResponse(response *http.Response) {
	if response == nil || response.Body == nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
	_ = response.Body.Close()
}

func upstreamIdempotencyKey(request *http.Request, keyID, requestID string) string {
	if request != nil {
		if clientKey := request.Header.Get("Idempotency-Key"); clientKey != "" {
			return keyID + ":" + clientKey
		}
	}
	return requestID
}

func isUpstreamUnavailable(err error) bool {
	var unavailable *upstreamUnavailableError
	return errors.As(err, &unavailable)
}
