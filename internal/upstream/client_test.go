package upstream

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

func TestNormalizeBaseURL(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		input         string
		allowLoopback bool
		want          string
		wantErr       bool
	}{
		{name: "official", input: "https://api.openai.com/v1/", want: "https://api.openai.com/v1"},
		{name: "compatible", input: "https://api.example.com/openai/v1", want: "https://api.example.com/openai/v1"},
		{name: "http", input: "http://api.example.com/v1", wantErr: true},
		{name: "localhost", input: "https://localhost:8443/v1", wantErr: true},
		{name: "loopback disabled", input: "http://127.0.0.1:9000/v1", wantErr: true},
		{name: "loopback enabled", input: "http://127.0.0.1:9000/v1/", allowLoopback: true, want: "http://127.0.0.1:9000/v1"},
		{name: "ipv6 loopback enabled", input: "http://[::1]:9000/v1", allowLoopback: true, want: "http://[::1]:9000/v1"},
		{name: "private still blocked when loopback enabled", input: "http://192.168.1.10:9000/v1", allowLoopback: true, wantErr: true},
		{name: "private ipv4", input: "https://192.168.1.10/v1", wantErr: true},
		{name: "metadata", input: "https://169.254.169.254/latest", wantErr: true},
		{name: "userinfo", input: "https://user:pass@example.com/v1", wantErr: true},
		{name: "query", input: "https://api.example.com/v1?token=value", wantErr: true},
		{name: "fragment", input: "https://api.example.com/v1#models", wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got, err := NormalizeBaseURL(test.input, test.allowLoopback)
			if test.wantErr {
				if err == nil {
					t.Fatalf("NormalizeBaseURL(%q) expected an error", test.input)
				}
				return
			}
			if err != nil {
				t.Fatalf("NormalizeBaseURL(%q): %v", test.input, err)
			}
			if got != test.want {
				t.Fatalf("NormalizeBaseURL(%q) = %q, want %q", test.input, got, test.want)
			}
		})
	}
}

func TestValidateBaseURLHostAllowsOnlyExactLoopback(t *testing.T) {
	t.Parallel()
	if err := ValidateBaseURLHost(t.Context(), "http://127.0.0.1:9000/v1", true); err != nil {
		t.Fatalf("enabled loopback URL was rejected: %v", err)
	}
	if err := ValidateBaseURLHost(t.Context(), "http://127.0.0.1:9000/v1", false); err == nil {
		t.Fatal("disabled loopback URL was accepted")
	}
	if err := ValidateBaseURLHost(t.Context(), "http://192.168.1.10:9000/v1", true); err == nil {
		t.Fatal("private non-loopback URL was accepted")
	}
}

func TestPrivateUpstreamAllowlist(t *testing.T) {
	t.Parallel()
	allowlist := []netip.Prefix{
		netip.MustParsePrefix("10.7.4.3/32"),
		netip.MustParsePrefix("11.7.4.3/32"),
		netip.MustParsePrefix("12.7.4.3/32"),
	}
	baseURL, err := NormalizeBaseURL("http://11.7.4.3:8628/v1", false, allowlist)
	if err != nil || baseURL != "http://11.7.4.3:8628/v1" {
		t.Fatalf("allowed explicit internal URL rejected: baseURL=%q err=%v", baseURL, err)
	}
	if err := ValidateBaseURLHost(t.Context(), baseURL, false, allowlist); err != nil {
		t.Fatalf("allowed private host rejected: %v", err)
	}
	if _, err := NormalizeBaseURL("http://10.7.4.4:8628/v1", false, allowlist); err == nil {
		t.Fatal("private address outside allowlist was accepted")
	}
}

func TestHTTPClientLoopbackPolicy(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	response, err := NewHTTPClient(time.Second, true).Get(server.URL)
	if err != nil {
		t.Fatalf("enabled loopback client could not connect: %v", err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("unexpected loopback response status: %d", response.StatusCode)
	}
	if _, err := NewHTTPClient(time.Second, false).Get(server.URL); err == nil {
		t.Fatal("disabled loopback client connected successfully")
	}
}
