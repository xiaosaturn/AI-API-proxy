package config

import (
	"testing"
	"time"
)

func TestLoopbackUpstreamDefaultsOffAndParses(t *testing.T) {
	t.Setenv("ALLOW_LOOPBACK_UPSTREAM", "not-a-bool")
	if _, err := Load(); err == nil || err.Error() != "ALLOW_LOOPBACK_UPSTREAM: strconv.ParseBool: parsing \"not-a-bool\": invalid syntax" {
		t.Fatalf("invalid loopback option was not rejected first: %v", err)
	}
}

func TestNormalizePublicAPIBaseURL(t *testing.T) {
	t.Parallel()
	value, err := normalizePublicAPIBaseURL("https://api.xiaosaturn.com/v1/", "production")
	if err != nil || value != "https://api.xiaosaturn.com/v1" {
		t.Fatalf("valid public API URL rejected: value=%q err=%v", value, err)
	}
	for _, value := range []string{"", "http://api.xiaosaturn.com/v1", "https://api.xiaosaturn.com", "https://user@example.com/v1", "https://api.xiaosaturn.com/v1?debug=1"} {
		if _, err := normalizePublicAPIBaseURL(value, "production"); err == nil {
			t.Fatalf("invalid production public API URL accepted: %q", value)
		}
	}
}

func TestParseTrustedProxyCIDRs(t *testing.T) {
	t.Parallel()
	prefixes, err := parseTrustedProxyCIDRs("127.0.0.1/32, ::1/128")
	if err != nil || len(prefixes) != 2 {
		t.Fatalf("valid trusted proxy CIDRs rejected: prefixes=%v err=%v", prefixes, err)
	}
	if _, err := parseTrustedProxyCIDRs("127.0.0.1"); err == nil {
		t.Fatal("trusted proxy address without CIDR was accepted")
	}
}

func TestParseAllowedPrivateUpstreamCIDRs(t *testing.T) {
	t.Parallel()
	prefixes, err := parseAllowedPrivateUpstreamCIDRs("10.7.4.3/32, 11.7.4.3/32, 12.0.0.0/8, fc00::/7")
	if err != nil || len(prefixes) != 4 {
		t.Fatalf("valid private upstream CIDRs rejected: prefixes=%v err=%v", prefixes, err)
	}
	for _, value := range []string{"10.7.4.3", "10.0.0.0/7", "169.254.169.254/32", "127.0.0.1/32", "224.0.0.0/4", "2001:db8::/32"} {
		if _, err := parseAllowedPrivateUpstreamCIDRs(value); err == nil {
			t.Fatalf("invalid private upstream CIDR accepted: %q", value)
		}
	}
}

func TestParseMaxRequestBodyBytes(t *testing.T) {
	t.Parallel()
	value, err := parseMaxRequestBodyBytes("512")
	if err != nil || value != 512<<20 {
		t.Fatalf("valid request body limit rejected: value=%d err=%v", value, err)
	}
	for _, value := range []string{"", "0", "1025", "1.5", "invalid"} {
		if _, err := parseMaxRequestBodyBytes(value); err == nil {
			t.Fatalf("invalid request body limit accepted: %q", value)
		}
	}
}

func TestParseImageRequestTimeout(t *testing.T) {
	t.Parallel()
	if timeout, err := parseImageRequestTimeout("5m"); err != nil || timeout != 5*time.Minute {
		t.Fatalf("valid image request timeout rejected: timeout=%s err=%v", timeout, err)
	}
	for _, value := range []string{"", "29s", "31m", "five minutes"} {
		if _, err := parseImageRequestTimeout(value); err == nil {
			t.Fatalf("invalid image request timeout accepted: %q", value)
		}
	}
}

func TestParseReservationOutputTokenCap(t *testing.T) {
	t.Parallel()
	if cap, err := parseReservationOutputTokenCap("16384"); err != nil || cap != 16_384 {
		t.Fatalf("valid reservation output cap rejected: cap=%d err=%v", cap, err)
	}
	for _, value := range []string{"", "1023", "128001", "16k", "invalid"} {
		if _, err := parseReservationOutputTokenCap(value); err == nil {
			t.Fatalf("invalid reservation output cap accepted: %q", value)
		}
	}
}

func TestLoadCOSConfig(t *testing.T) {
	setCOSEnv := func(secretID, secretKey, region, bucket, publicURL, template string) {
		t.Setenv("TENCENTCLOUD_SECRET_ID", secretID)
		t.Setenv("TENCENTCLOUD_SECRET_KEY", secretKey)
		t.Setenv("COS_REGION", region)
		t.Setenv("COS_BUCKET", bucket)
		t.Setenv("COS_PUBLIC_BASE_URL", publicURL)
		t.Setenv("COS_OBJECT_KEY_TEMPLATE", template)
	}

	setCOSEnv("secret-id", "secret-key", "ap-nanjing", "xiaosaturn-1254446013", "https://image.xiaosaturn.com/", "Yunyi-Huang/{Y}{M}{D}/{H}{m}{s}/{rand}")
	cfg, err := loadCOSConfig("production")
	if err != nil || !cfg.Enabled || cfg.PublicBaseURL != "https://image.xiaosaturn.com" {
		t.Fatalf("valid COS configuration rejected: cfg=%+v err=%v", cfg, err)
	}

	setCOSEnv("", "", "", "", "", "")
	if cfg, err := loadCOSConfig("development"); err != nil || cfg.Enabled {
		t.Fatalf("empty development COS configuration should be disabled: cfg=%+v err=%v", cfg, err)
	}
	if _, err := loadCOSConfig("production"); err == nil {
		t.Fatal("empty production COS configuration was accepted")
	}
}

func TestLoadCOSConfigRejectsPartialOrUnsafeValues(t *testing.T) {
	base := map[string]string{
		"TENCENTCLOUD_SECRET_ID":  "secret-id",
		"TENCENTCLOUD_SECRET_KEY": "secret-key",
		"COS_REGION":              "ap-nanjing",
		"COS_BUCKET":              "xiaosaturn-1254446013",
		"COS_PUBLIC_BASE_URL":     "https://image.xiaosaturn.com",
		"COS_OBJECT_KEY_TEMPLATE": "images/{Y}{M}{D}/{rand}",
	}
	for name, value := range base {
		t.Setenv(name, value)
	}

	t.Setenv("COS_BUCKET", "missing-appid")
	if _, err := loadCOSConfig("production"); err == nil {
		t.Fatal("COS bucket without numeric appid was accepted")
	}
	t.Setenv("COS_BUCKET", base["COS_BUCKET"])
	t.Setenv("COS_PUBLIC_BASE_URL", "http://image.xiaosaturn.com")
	if _, err := loadCOSConfig("production"); err == nil {
		t.Fatal("insecure production COS public URL was accepted")
	}
	t.Setenv("COS_PUBLIC_BASE_URL", base["COS_PUBLIC_BASE_URL"])
	t.Setenv("COS_OBJECT_KEY_TEMPLATE", "images/{Y}/missing-random")
	if _, err := loadCOSConfig("production"); err == nil {
		t.Fatal("COS object template without random token was accepted")
	}
	t.Setenv("COS_OBJECT_KEY_TEMPLATE", base["COS_OBJECT_KEY_TEMPLATE"])
	t.Setenv("TENCENTCLOUD_SECRET_KEY", "")
	if _, err := loadCOSConfig("development"); err == nil {
		t.Fatal("partial COS configuration was accepted")
	}
}
