package config

import (
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Environment                 string
	HTTPAddr                    string
	DatabaseURL                 string
	RedisURL                    string
	CookieSecure                bool
	AllowLoopbackUpstream       bool
	AllowedPrivateUpstreamCIDRs []netip.Prefix
	KeyHashSecret               string
	SessionHashSecret           string
	EncryptionKey               []byte
	BootstrapAdminEmail         string
	BootstrapAdminPassword      string
	BootstrapInviteCode         string
	OpenAIBaseURL               string
	PublicAPIBaseURL            string
	TrustedProxyCIDRs           []netip.Prefix
	WebDistDir                  string
	SessionTTL                  time.Duration
	UpstreamTimeout             time.Duration
	ImageRequestTimeout         time.Duration
	MaxRequestBodyBytes         int64
	ReservationOutputTokenCap   int64
	MarketDailyLimit            int
	GlobalConcurrencyLimit      int
	PerUserConcurrencyLimit     int
	COS                         COSConfig
}

type COSConfig struct {
	Enabled           bool
	SecretID          string
	SecretKey         string
	Region            string
	Bucket            string
	PublicBaseURL     string
	ObjectKeyTemplate string
}

var disallowedExplicitUpstreamPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("::/128"),
	netip.MustParsePrefix("::1/128"),
	netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("ff00::/8"),
	netip.MustParsePrefix("2001:db8::/32"),
}

func Load() (Config, error) {
	cfg := Config{
		Environment:            env("APP_ENV", "development"),
		HTTPAddr:               env("HTTP_ADDR", ":12568"),
		DatabaseURL:            os.Getenv("DATABASE_URL"),
		RedisURL:               env("REDIS_URL", "redis://localhost:6379/0"),
		KeyHashSecret:          os.Getenv("APP_KEY_HASH_SECRET"),
		SessionHashSecret:      os.Getenv("SESSION_HASH_SECRET"),
		BootstrapAdminEmail:    strings.ToLower(strings.TrimSpace(os.Getenv("BOOTSTRAP_ADMIN_EMAIL"))),
		BootstrapAdminPassword: os.Getenv("BOOTSTRAP_ADMIN_PASSWORD"),
		BootstrapInviteCode:    strings.TrimSpace(os.Getenv("BOOTSTRAP_INVITE_CODE")),
		OpenAIBaseURL:          strings.TrimRight(env("OPENAI_BASE_URL", "https://api.openai.com/v1"), "/"),
		PublicAPIBaseURL:       strings.TrimSpace(os.Getenv("PUBLIC_API_BASE_URL")),
		WebDistDir:             env("WEB_DIST_DIR", "web/dist"),
		SessionTTL:             7 * 24 * time.Hour,
		UpstreamTimeout:        10 * time.Minute,
		ImageRequestTimeout:    5 * time.Minute,
	}

	var err error
	cfg.CookieSecure, err = strconv.ParseBool(env("COOKIE_SECURE", "false"))
	if err != nil {
		return Config{}, fmt.Errorf("COOKIE_SECURE: %w", err)
	}
	cfg.AllowLoopbackUpstream, err = strconv.ParseBool(env("ALLOW_LOOPBACK_UPSTREAM", "false"))
	if err != nil {
		return Config{}, fmt.Errorf("ALLOW_LOOPBACK_UPSTREAM: %w", err)
	}
	cfg.AllowedPrivateUpstreamCIDRs, err = parseAllowedPrivateUpstreamCIDRs(os.Getenv("ALLOW_PRIVATE_UPSTREAM_CIDRS"))
	if err != nil {
		return Config{}, err
	}
	cfg.MaxRequestBodyBytes, err = parseMaxRequestBodyBytes(env("MAX_REQUEST_BODY_MIB", "512"))
	if err != nil {
		return Config{}, err
	}
	cfg.ImageRequestTimeout, err = parseImageRequestTimeout(env("IMAGE_REQUEST_TIMEOUT", "5m"))
	if err != nil {
		return Config{}, err
	}
	cfg.ReservationOutputTokenCap, err = parseReservationOutputTokenCap(env("RESERVATION_OUTPUT_TOKEN_CAP", "16384"))
	if err != nil {
		return Config{}, err
	}
	cfg.MarketDailyLimit, err = strconv.Atoi(env("MARKETPLACE_AI_DAILY_LIMIT", "30"))
	if err != nil || cfg.MarketDailyLimit < 0 || cfg.MarketDailyLimit > 10000 {
		return Config{}, errors.New("MARKETPLACE_AI_DAILY_LIMIT must be 0–10000")
	}
	cfg.GlobalConcurrencyLimit, err = parsePositiveInt(env("GLOBAL_CONCURRENCY_LIMIT", "60"), "GLOBAL_CONCURRENCY_LIMIT")
	if err != nil {
		return Config{}, err
	}
	cfg.PerUserConcurrencyLimit, err = parsePositiveInt(env("PER_USER_CONCURRENCY_LIMIT", "4"), "PER_USER_CONCURRENCY_LIMIT")
	if err != nil {
		return Config{}, err
	}
	if cfg.DatabaseURL == "" {
		return Config{}, errors.New("DATABASE_URL is required")
	}
	if len(cfg.KeyHashSecret) < 32 {
		return Config{}, errors.New("APP_KEY_HASH_SECRET must be at least 32 characters")
	}
	if len(cfg.SessionHashSecret) < 32 {
		return Config{}, errors.New("SESSION_HASH_SECRET must be at least 32 characters")
	}

	keyHex := os.Getenv("APP_ENCRYPTION_KEY")
	cfg.EncryptionKey, err = hex.DecodeString(keyHex)
	if err != nil || len(cfg.EncryptionKey) != 32 {
		return Config{}, errors.New("APP_ENCRYPTION_KEY must be exactly 32 bytes encoded as 64 hex characters")
	}
	if cfg.Environment == "production" && isAllZero(cfg.EncryptionKey) {
		return Config{}, errors.New("APP_ENCRYPTION_KEY cannot be the example zero key in production")
	}
	cfg.PublicAPIBaseURL, err = normalizePublicAPIBaseURL(cfg.PublicAPIBaseURL, cfg.Environment)
	if err != nil {
		return Config{}, err
	}
	cfg.TrustedProxyCIDRs, err = parseTrustedProxyCIDRs(os.Getenv("TRUSTED_PROXY_CIDRS"))
	if err != nil {
		return Config{}, err
	}
	cfg.COS, err = loadCOSConfig(cfg.Environment)
	if err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func loadCOSConfig(environment string) (COSConfig, error) {
	cfg := COSConfig{
		SecretID:          strings.TrimSpace(os.Getenv("TENCENTCLOUD_SECRET_ID")),
		SecretKey:         strings.TrimSpace(os.Getenv("TENCENTCLOUD_SECRET_KEY")),
		Region:            strings.TrimSpace(os.Getenv("COS_REGION")),
		Bucket:            strings.TrimSpace(os.Getenv("COS_BUCKET")),
		PublicBaseURL:     strings.TrimRight(strings.TrimSpace(os.Getenv("COS_PUBLIC_BASE_URL")), "/"),
		ObjectKeyTemplate: strings.TrimSpace(env("COS_OBJECT_KEY_TEMPLATE", "images/{Y}{M}{D}/{H}{m}{s}/{rand}")),
	}
	required := []string{cfg.SecretID, cfg.SecretKey, cfg.Region, cfg.Bucket, cfg.PublicBaseURL}
	configured := false
	complete := true
	for _, value := range required {
		configured = configured || value != ""
		complete = complete && value != ""
	}
	if !configured {
		if environment == "production" {
			return COSConfig{}, errors.New("Tencent Cloud COS configuration is required in production")
		}
		return COSConfig{}, nil
	}
	if !complete {
		return COSConfig{}, errors.New("TENCENTCLOUD_SECRET_ID, TENCENTCLOUD_SECRET_KEY, COS_REGION, COS_BUCKET, and COS_PUBLIC_BASE_URL must be configured together")
	}
	if !validCOSName(cfg.Region, false) {
		return COSConfig{}, errors.New("COS_REGION contains invalid characters")
	}
	lastDash := strings.LastIndex(cfg.Bucket, "-")
	if !validCOSName(cfg.Bucket, false) || lastDash <= 0 || lastDash == len(cfg.Bucket)-1 || !allDigits(cfg.Bucket[lastDash+1:]) {
		return COSConfig{}, errors.New("COS_BUCKET must use the bucket-appid format")
	}
	parsed, err := url.Parse(cfg.PublicBaseURL)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return COSConfig{}, errors.New("COS_PUBLIC_BASE_URL must be a complete HTTP(S) URL without credentials, query parameters, or fragments")
	}
	if environment == "production" && parsed.Scheme != "https" {
		return COSConfig{}, errors.New("COS_PUBLIC_BASE_URL must use HTTPS in production")
	}
	if err := validateCOSObjectKeyTemplate(cfg.ObjectKeyTemplate); err != nil {
		return COSConfig{}, err
	}
	cfg.Enabled = true
	return cfg, nil
}

func validCOSName(value string, allowUnderscore bool) bool {
	if value == "" {
		return false
	}
	for _, character := range value {
		if (character >= 'a' && character <= 'z') || (character >= '0' && character <= '9') || character == '-' || (allowUnderscore && character == '_') {
			continue
		}
		return false
	}
	return true
}

func allDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, character := range value {
		if character < '0' || character > '9' {
			return false
		}
	}
	return true
}

func validateCOSObjectKeyTemplate(value string) error {
	value = strings.TrimSpace(value)
	if value == "" || strings.HasPrefix(value, "/") || strings.HasSuffix(value, "/") || strings.Contains(value, "\\") || strings.Contains(value, "..") || len(value) > 512 {
		return errors.New("COS_OBJECT_KEY_TEMPLATE must be a safe relative object path")
	}
	withoutTokens := value
	for _, token := range []string{"{Y}", "{M}", "{D}", "{H}", "{m}", "{s}", "{rand}", "{ext}"} {
		withoutTokens = strings.ReplaceAll(withoutTokens, token, "")
	}
	if strings.ContainsAny(withoutTokens, "{}") || !strings.Contains(value, "{rand}") {
		return errors.New("COS_OBJECT_KEY_TEMPLATE contains an unsupported token or is missing {rand}")
	}
	return nil
}

func parseMaxRequestBodyBytes(value string) (int64, error) {
	const (
		minimumMiB = 1
		maximumMiB = 1024
	)
	mebibytes, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil || mebibytes < minimumMiB || mebibytes > maximumMiB {
		return 0, fmt.Errorf("MAX_REQUEST_BODY_MIB must be an integer between %d and %d", minimumMiB, maximumMiB)
	}
	return mebibytes << 20, nil
}

func parseImageRequestTimeout(value string) (time.Duration, error) {
	timeout, err := time.ParseDuration(strings.TrimSpace(value))
	if err != nil || timeout < 30*time.Second || timeout > 30*time.Minute {
		return 0, errors.New("IMAGE_REQUEST_TIMEOUT must be a duration between 30s and 30m")
	}
	return timeout, nil
}

func parseReservationOutputTokenCap(value string) (int64, error) {
	const (
		minimum = int64(1024)
		maximum = int64(128_000)
	)
	cap, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil || cap < minimum || cap > maximum {
		return 0, fmt.Errorf("RESERVATION_OUTPUT_TOKEN_CAP must be an integer between %d and %d", minimum, maximum)
	}
	return cap, nil
}

func normalizePublicAPIBaseURL(value, environment string) (string, error) {
	value = strings.TrimRight(strings.TrimSpace(value), "/")
	if value == "" {
		if environment == "production" {
			return "", errors.New("PUBLIC_API_BASE_URL is required in production")
		}
		return "", nil
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", errors.New("PUBLIC_API_BASE_URL must be a complete HTTP(S) URL")
	}
	if environment == "production" && parsed.Scheme != "https" {
		return "", errors.New("PUBLIC_API_BASE_URL must use HTTPS in production")
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Path != "/v1" {
		return "", errors.New("PUBLIC_API_BASE_URL must end with /v1 and cannot contain credentials, query parameters, or fragments")
	}
	return value, nil
}

func parseTrustedProxyCIDRs(value string) ([]netip.Prefix, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	prefixes := make([]netip.Prefix, 0)
	for _, item := range strings.Split(value, ",") {
		prefix, err := netip.ParsePrefix(strings.TrimSpace(item))
		if err != nil {
			return nil, fmt.Errorf("TRUSTED_PROXY_CIDRS contains invalid CIDR %q", strings.TrimSpace(item))
		}
		prefixes = append(prefixes, prefix.Masked())
	}
	return prefixes, nil
}

func parseAllowedPrivateUpstreamCIDRs(value string) ([]netip.Prefix, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	prefixes := make([]netip.Prefix, 0)
	for _, item := range strings.Split(value, ",") {
		item = strings.TrimSpace(item)
		prefix, err := netip.ParsePrefix(item)
		if err != nil {
			return nil, fmt.Errorf("ALLOW_PRIVATE_UPSTREAM_CIDRS contains invalid CIDR %q", item)
		}
		prefix = prefix.Masked()
		if !isAllowedExplicitUpstreamPrefix(prefix) {
			return nil, fmt.Errorf("ALLOW_PRIVATE_UPSTREAM_CIDRS must contain explicit unicast CIDRs (at least /8 for IPv4 or /7 for IPv6) and cannot include reserved ranges: %q", item)
		}
		prefixes = append(prefixes, prefix)
	}
	return prefixes, nil
}

func isAllowedExplicitUpstreamPrefix(prefix netip.Prefix) bool {
	address := prefix.Addr()
	minimumBits := 8
	if address.Is6() {
		minimumBits = 7
	}
	if prefix.Bits() < minimumBits || !address.IsGlobalUnicast() {
		return false
	}
	for _, disallowed := range disallowedExplicitUpstreamPrefixes {
		if prefix.Contains(disallowed.Addr()) || disallowed.Contains(address) {
			return false
		}
	}
	return true
}

func env(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

func parsePositiveInt(value, name string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || n < 1 || n > 100000 {
		return 0, fmt.Errorf("%s must be an integer between 1 and 100000", name)
	}
	return n, nil
}

func isAllZero(value []byte) bool {
	for _, item := range value {
		if item != 0 {
			return false
		}
	}
	return true
}
