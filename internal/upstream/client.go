package upstream

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("::/128"),
	netip.MustParsePrefix("::1/128"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("ff00::/8"),
	netip.MustParsePrefix("2001:db8::/32"),
}

func NormalizeBaseURL(raw string, allowLoopback bool, allowedPrivateCIDRs ...[]netip.Prefix) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 2048 {
		return "", errors.New("Base URL 长度无效")
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.Hostname() == "" {
		return "", errors.New("Base URL 必须是完整的 HTTPS 地址")
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Opaque != "" {
		return "", errors.New("Base URL 不能包含账号、查询参数或片段")
	}
	if port := parsed.Port(); port != "" {
		value, err := strconv.Atoi(port)
		if err != nil || value < 1 || value > 65535 {
			return "", errors.New("Base URL 端口无效")
		}
	}
	hostname := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	if hostname == "localhost" || strings.HasSuffix(hostname, ".localhost") || strings.HasSuffix(hostname, ".local") {
		return "", errors.New("Base URL 不能指向本机或内网")
	}
	address, addressErr := netip.ParseAddr(hostname)
	privateCIDRs := firstAllowedPrivateCIDRs(allowedPrivateCIDRs)
	isAllowedInternal := addressErr == nil && allowedInternalAddress(address, allowLoopback, privateCIDRs)
	if !strings.EqualFold(parsed.Scheme, "https") && !(isAllowedInternal && strings.EqualFold(parsed.Scheme, "http")) {
		if isAllowedInternal {
			return "", errors.New("允许的内网 Base URL 只能使用 HTTP 或 HTTPS")
		}
		return "", errors.New("公网 Base URL 必须使用 HTTPS；内网 HTTP 请配置 ALLOW_PRIVATE_UPSTREAM_CIDRS；本机回环请开启 ALLOW_LOOPBACK_UPSTREAM")
	}
	if addressErr == nil && blockedAddress(address) && !isAllowedInternal {
		return "", errors.New("Base URL 不能指向本机、内网或保留地址")
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	parsed.Host = strings.ToLower(parsed.Host)
	return strings.TrimRight(parsed.String(), "/"), nil
}

func ValidateBaseURLHost(ctx context.Context, baseURL string, allowLoopback bool, allowedPrivateCIDRs ...[]netip.Prefix) error {
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Hostname() == "" {
		return errors.New("Base URL 主机无效")
	}
	_, err = resolveAllowedAddresses(ctx, parsed.Hostname(), allowLoopback, firstAllowedPrivateCIDRs(allowedPrivateCIDRs))
	return err
}

func NewHTTPClient(timeout time.Duration, allowLoopback bool, allowedPrivateCIDRs ...[]netip.Prefix) *http.Client {
	privateCIDRs := firstAllowedPrivateCIDRs(allowedPrivateCIDRs)
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, fmt.Errorf("解析上游地址: %w", err)
		}
		addresses, err := resolveAllowedAddresses(ctx, host, allowLoopback, privateCIDRs)
		if err != nil {
			return nil, err
		}
		var lastErr error
		for _, candidate := range addresses {
			connection, err := dialer.DialContext(ctx, network, net.JoinHostPort(candidate.String(), port))
			if err == nil {
				return connection, nil
			}
			lastErr = err
		}
		return nil, lastErr
	}
	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func resolveAllowedAddresses(ctx context.Context, host string, allowLoopback bool, privateCIDRs []netip.Prefix) ([]netip.Addr, error) {
	if address, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil {
		address = address.Unmap()
		if allowedInternalAddress(address, allowLoopback, privateCIDRs) {
			return []netip.Addr{address}, nil
		}
		if blockedAddress(address) {
			return nil, errors.New("上游地址是本机、内网或保留地址")
		}
		return []netip.Addr{address}, nil
	}
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, fmt.Errorf("解析上游域名: %w", err)
	}
	if len(addresses) == 0 {
		return nil, errors.New("上游域名没有可用地址")
	}
	for _, candidate := range addresses {
		if blockedAddress(candidate) && !allowedInternalAddress(candidate, allowLoopback, privateCIDRs) {
			return nil, errors.New("上游域名解析到了本机、内网或保留地址")
		}
	}
	return addresses, nil
}

func firstAllowedPrivateCIDRs(values [][]netip.Prefix) []netip.Prefix {
	if len(values) == 0 {
		return nil
	}
	return values[0]
}

func allowedInternalAddress(address netip.Addr, allowLoopback bool, privateCIDRs []netip.Prefix) bool {
	address = address.Unmap()
	if allowLoopback && address.IsLoopback() {
		return true
	}
	for _, prefix := range privateCIDRs {
		if prefix.Contains(address) {
			return true
		}
	}
	return false
}

func blockedAddress(address netip.Addr) bool {
	address = address.Unmap()
	if !address.IsGlobalUnicast() || address.IsPrivate() || address.IsLoopback() || address.IsLinkLocalUnicast() {
		return true
	}
	for _, prefix := range blockedPrefixes {
		if prefix.Contains(address) {
			return true
		}
	}
	return false
}
