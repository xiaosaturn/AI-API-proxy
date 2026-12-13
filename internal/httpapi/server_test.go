package httpapi

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"relay/internal/config"
	"relay/internal/domain"
	"relay/internal/gateway"
)

func TestValidEmail(t *testing.T) {
	for _, value := range []string{"user@example.com", "a.b+tag@sub.example.org"} {
		if !validEmail(value) {
			t.Fatalf("valid email rejected: %q", value)
		}
	}
	for _, value := range []string{"", "a@b", "a b@example.com", "a@@example.com"} {
		if validEmail(value) {
			t.Fatalf("invalid email accepted: %q", value)
		}
	}
}

func TestDecodeModelPriceJSON(t *testing.T) {
	body := `{
		"model":"gpt-image-2",
		"price_type":"image",
		"input_per_million_microusd":0,
		"cached_input_per_million_microusd":0,
		"output_per_million_microusd":0,
		"image_per_unit_microusd":40000,
		"image_size":"1024x1024",
		"image_quality":"medium",
		"multiplier_ppm":500000,
		"active":true
	}`
	request := httptest.NewRequest(http.MethodPost, "/api/admin/prices", strings.NewReader(body))
	response := httptest.NewRecorder()
	var price domain.ModelPrice
	if err := decodeJSON(response, request, &price, 32<<10); err != nil {
		t.Fatalf("current image price JSON was rejected: %v", err)
	}
	if price.PriceType != "image" || price.ImageSize != "1024x1024" || price.ImageQuality != "medium" {
		t.Fatalf("unexpected decoded image price: %+v", price)
	}
}

func TestParseHistoryQuery(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/api/admin/usage?user_id=00000000-0000-0000-0000-000000000001&limit=50&cursor=next&from=2026-08-01T00:00:00Z&to=2026-08-22T12:30:00Z", nil)
	filter, err := parseHistoryQuery(request)
	if err != nil {
		t.Fatal(err)
	}
	if filter.UserID == "" || filter.Cursor != "next" || filter.Limit != 50 || filter.From == nil || filter.To == nil {
		t.Fatalf("unexpected history filter: %+v", filter)
	}
	invalid := httptest.NewRequest(http.MethodGet, "/api/admin/audit?from=2026-08-23T00:00:00Z&to=2026-08-22T00:00:00Z", nil)
	if _, err := parseHistoryQuery(invalid); err == nil {
		t.Fatal("reversed history time range was accepted")
	}
}

func TestNormalizeUserPriceOverride(t *testing.T) {
	item, message := normalizeUserPriceOverride(domain.UserPriceOverride{
		UserID: "user-id", Model: "gpt-5", PriceType: "text", ImageSize: "1024x1024",
		ImageQuality: "high", MultiplierPPM: 500_000,
	})
	if message != "" || item.ImageSize != "" || item.ImageQuality != "" || !item.Active {
		t.Fatalf("valid text override was not normalized: item=%+v message=%q", item, message)
	}
	if _, message := normalizeUserPriceOverride(domain.UserPriceOverride{
		UserID: "user-id", Model: "gpt-image-2", PriceType: "image",
		ImageSize: "invalid", ImageQuality: "high", MultiplierPPM: 500_000,
	}); message == "" {
		t.Fatal("invalid image override was accepted")
	}
}

func TestValidUpstreamAPIKey(t *testing.T) {
	t.Parallel()
	if !validUpstreamAPIKey("third-party-key-123") {
		t.Fatal("valid third-party API key was rejected")
	}
	for _, value := range []string{"short", "key with spaces", "key\nwith-control"} {
		if validUpstreamAPIKey(value) {
			t.Fatalf("invalid upstream API key %q was accepted", value)
		}
	}
}

func TestSPAHandlerFallsBackToIndex(t *testing.T) {
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "index.html"), []byte("<main>relay console</main>"), 0o600); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/admin/prices", nil)
	response := httptest.NewRecorder()
	spaHandler(directory).ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "relay console") {
		t.Fatalf("SPA fallback failed: status=%d body=%q", response.Code, response.Body.String())
	}
}

func TestPublicConfig(t *testing.T) {
	t.Parallel()
	server := &Server{cfg: config.Config{PublicAPIBaseURL: "https://api.xiaosaturn.com/v1"}}
	request := httptest.NewRequest(http.MethodGet, "/config.js", nil)
	response := httptest.NewRecorder()
	server.securityHeaders(http.HandlerFunc(server.publicConfig)).ServeHTTP(response, request)
	if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("public config response invalid: status=%d cache=%q", response.Code, response.Header().Get("Cache-Control"))
	}
	if body := response.Body.String(); !strings.Contains(body, `dataset.publicApiBaseUrl = "https://api.xiaosaturn.com/v1"`) {
		t.Fatalf("public API URL missing from config script: %q", body)
	}
}

func TestPublicImageGenerationRouteRequiresRelayKey(t *testing.T) {
	t.Parallel()
	server := &Server{
		cfg: config.Config{WebDistDir: t.TempDir(), COS: config.COSConfig{
			Enabled: true, PublicBaseURL: "https://image.xiaosaturn.com",
		}},
		gateway: gateway.New(nil, nil, "test-secret", time.Minute, nil, false),
	}
	request := httptest.NewRequest(http.MethodPost, "/api/public/images/generations", strings.NewReader(`{"prompt":"test"}`))
	response := httptest.NewRecorder()
	server.Router().ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized || !strings.Contains(response.Body.String(), "invalid_api_key") {
		t.Fatalf("public image route did not enforce API key: status=%d body=%q", response.Code, response.Body.String())
	}
	if policy := response.Header().Get("Content-Security-Policy"); !strings.Contains(policy, "img-src 'self' data: blob:") {
		t.Fatalf("image preview CSP is missing blob support: %q", policy)
	} else if !strings.Contains(policy, "connect-src 'self' https://image.xiaosaturn.com") || !strings.Contains(policy, "img-src 'self' data: blob: https://image.xiaosaturn.com") {
		t.Fatalf("image CDN CSP is missing: %q", policy)
	}
}

func TestPublicImageEditRouteRequiresRelayKey(t *testing.T) {
	t.Parallel()
	server := &Server{
		cfg:     config.Config{WebDistDir: t.TempDir()},
		gateway: gateway.New(nil, nil, "test-secret", time.Minute, nil, false),
	}
	request := httptest.NewRequest(http.MethodPost, "/api/public/images/edits", nil)
	response := httptest.NewRecorder()
	server.Router().ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized || !strings.Contains(response.Body.String(), "invalid_api_key") {
		t.Fatalf("public image edit route did not enforce API key: status=%d body=%q", response.Code, response.Body.String())
	}
}

func TestClientIPTrustsOnlyConfiguredProxy(t *testing.T) {
	t.Parallel()
	trusted := netip.MustParsePrefix("127.0.0.1/32")
	server := &Server{cfg: config.Config{TrustedProxyCIDRs: []netip.Prefix{trusted}}}
	request := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
	request.RemoteAddr = "127.0.0.1:42100"
	request.Header.Set("X-Real-IP", "203.0.113.8")
	if got := server.clientIP(request); got != "203.0.113.8" {
		t.Fatalf("trusted proxy client IP not used: %q", got)
	}
	request.RemoteAddr = "198.51.100.9:42100"
	if got := server.clientIP(request); got != "198.51.100.9" {
		t.Fatalf("untrusted proxy header was used: %q", got)
	}
}
