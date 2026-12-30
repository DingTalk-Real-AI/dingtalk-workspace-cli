package auth

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestCrossPlatformCoverageExchangeCodeForTokenForLoginRegionUsesInternationalSite(t *testing.T) {
	cleanupKeychain(t)
	setLoginPreflightCredentials(t)

	oldClient := oauthHTTPClient
	oldGet := authKeychainGet
	t.Cleanup(func() {
		oauthHTTPClient = oldClient
		authKeychainGet = oldGet
	})
	authKeychainGet = func(string, string) (string, error) { return "", nil }

	var hosts []string
	oauthHTTPClient = &http.Client{Transport: loginPreflightRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		hosts = append(hosts, req.URL.Host)
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body: io.NopCloser(strings.NewReader(
				`{"accessToken":"intl-access","refreshToken":"intl-refresh","expiresIn":7200,"corpId":"corp_intl"}`,
			)),
		}, nil
	})}

	data, err := ExchangeCodeForTokenForLoginRegion(context.Background(), t.TempDir(), "intl-code", LoginRegionInternational)
	if err != nil {
		t.Fatalf("ExchangeCodeForTokenForLoginRegion() error = %v", err)
	}
	if len(hosts) != 1 || hosts[0] != "api.dingtalk.io" {
		t.Fatalf("exchange hosts = %v, want [api.dingtalk.io]", hosts)
	}
	if data.LoginRegion != string(LoginRegionInternational) || !data.FreshAuthorization {
		t.Fatalf("token = %#v, want international fresh authorization", data)
	}

	hosts = nil
	data, err = ExchangeCodeForToken(context.Background(), t.TempDir(), "default-code")
	if err != nil {
		t.Fatalf("ExchangeCodeForToken() error = %v", err)
	}
	if len(hosts) != 1 || hosts[0] != "api.dingtalk.com" || data.LoginRegion != "" {
		t.Fatalf("default exchange hosts = %v, region = %q", hosts, data.LoginRegion)
	}
}

func TestCrossPlatformCoverageDingTalkURLFollowsLoginRegion(t *testing.T) {
	for _, tc := range []struct {
		raw, domestic, international string
	}{
		{"https://mcp.dingtalk.com", "https://mcp.dingtalk.com", "https://mcp.dingtalk.io"},
		{"https://mcp.dingtalk.io", "https://mcp.dingtalk.com", "https://mcp.dingtalk.io"},
		{"https://pre-mcp.dingtalk.com:8443/x", "https://pre-mcp.dingtalk.com:8443/x", "https://pre-mcp.dingtalk.io:8443/x"},
		{"https://dingtalk.com", "https://dingtalk.com", "https://dingtalk.io"},
		{"http://127.0.0.1:8080", "http://127.0.0.1:8080", "http://127.0.0.1:8080"},
		{"not-a-url", "not-a-url", "not-a-url"},
	} {
		if got := DingTalkURLForLoginRegion(tc.raw, LoginRegionDefault); got != tc.domestic {
			t.Errorf("%q: domestic = %q, want %q", tc.raw, got, tc.domestic)
		}
		if got := DingTalkURLForLoginRegion(tc.raw, LoginRegionInternational); got != tc.international {
			t.Errorf("%q: international = %q, want %q", tc.raw, got, tc.international)
		}
	}
}
