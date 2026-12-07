// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package auth

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/config"
)

func TestCrossPlatformCoverageDirectRefreshStaysOnSessionOrigin(t *testing.T) {
	entries := isolateAppCredentialKeychain(t)
	entries[secretAccountKey("old-app")] = "old-secret"
	initializeTestDeployment(t, `{
		"name": "private",
		"login_base_url": "https://login.new.example",
		"api_base_url": "https://api.new.example",
		"mcp_base_url": "https://mcp.new.example",
		"trusted_domains": ["*.new.example"],
		"client_id": "new-app",
		"client_secret": "new-secret",
		"require_client_secret": true
	}`)
	testseam.Swap(t, &oauthSaveTokenLocked, func(string, *TokenData) error { return nil })

	var gotURL string
	var gotBody map[string]string
	provider := &OAuthProvider{configDir: t.TempDir(), httpClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		gotURL = r.URL.String()
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"accessToken":"new","refreshToken":"next","expiresIn":7200}`)),
			Request:    r,
		}, nil
	})}}

	historical := &TokenData{ClientID: "old-app", RefreshToken: "historical-refresh", Source: "direct"}
	updated, err := provider.refreshWithRefreshToken(context.Background(), historical)
	if err != nil {
		t.Fatal(err)
	}
	if gotURL != UserAccessTokenURL {
		t.Fatalf("historical refresh URL = %q, want public %q", gotURL, UserAccessTokenURL)
	}
	if gotBody["refreshToken"] != "historical-refresh" || gotBody["clientSecret"] != "old-secret" {
		t.Fatalf("historical refresh body = %#v", gotBody)
	}
	if updated.APIBaseURL != "https://api.dingtalk.com" {
		t.Fatalf("historical refresh recorded origin %q", updated.APIBaseURL)
	}

	issued := &TokenData{ClientID: "old-app", RefreshToken: "issued-refresh", Source: "direct", APIBaseURL: "https://api.original.example"}
	if _, err := provider.refreshWithRefreshToken(context.Background(), issued); err != nil {
		t.Fatal(err)
	}
	if gotURL != "https://api.original.example/v1.0/oauth2/userAccessToken" {
		t.Fatalf("issued refresh URL = %q", gotURL)
	}
	if strings.Contains(gotURL, "api.new.example") {
		t.Fatal("refresh followed the deployment selected after the session was issued")
	}
}

func TestCrossPlatformCoverageOIDCRefreshOmitsUnboundDeploymentSecret(t *testing.T) {
	initializeTestDeployment(t, `{
		"name": "private",
		"login_base_url": "https://login.private.example",
		"api_base_url": "https://api.private.example",
		"mcp_base_url": "https://mcp.private.example",
		"trusted_domains": ["*.private.example"],
		"client_id": "shared-app",
		"client_secret": "deployment-secret",
		"require_client_secret": true
	}`)
	testseam.Swap(t, &oauthSaveTokenLocked, func(string, *TokenData) error { return nil })
	var body map[string]string
	var gotURL string
	server := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		gotURL = r.URL.String()
		_ = json.NewDecoder(r.Body).Decode(&body)
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"accessToken":"new","refreshToken":"next","expiresIn":7200,"corpId":"corp"}`)),
			Request:    r,
		}, nil
	})
	portal := "http://127.0.0.1:9"
	provider := &OAuthProvider{configDir: t.TempDir(), httpClient: &http.Client{Transport: server}}
	data := &TokenData{
		Source: "mcp", ClientID: "shared-app", RefreshToken: "oidc-refresh",
		OIDCProvider: "ant", MCPBaseURL: portal, MCPClientSecretRequired: false,
	}
	if _, err := provider.refreshWithRefreshToken(context.Background(), data); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(gotURL, portal) {
		t.Fatalf("OIDC refresh URL = %q, want portal %s", gotURL, portal)
	}
	if _, ok := body["clientSecret"]; ok || strings.Contains(strings.Join([]string{body["clientSecret"]}, ""), "deployment-secret") {
		t.Fatalf("OIDC refresh body included a deployment secret: %#v", body)
	}
}

func TestCrossPlatformCoverageDeviceFlowUsesSelectedCredential(t *testing.T) {
	initializeTestDeployment(t, `{
		"name": "private",
		"login_base_url": "https://login.private.example",
		"api_base_url": "https://api.private.example",
		"mcp_base_url": "https://mcp.private.example",
		"trusted_domains": ["*.private.example"],
		"client_id": "shared-app",
		"client_secret": "file-secret",
		"require_client_secret": true
	}`)
	var forms []url.Values
	provider := &DeviceFlowProvider{
		clientID: "shared-app",
		credentials: &AppCredentialPair{
			ClientID: "shared-app", ClientSecret: "env-secret", Source: string(CredentialSourceEnv),
		},
		baseURL: "https://login.private.example",
		Output:  io.Discard,
		httpClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if err := r.ParseForm(); err != nil {
				t.Fatal(err)
			}
			forms = append(forms, r.PostForm)
			var payload string
			if strings.Contains(r.URL.Path, "token") {
				payload = `{"success":true,"result":{"authCode":"auth-code"}}`
			} else {
				payload = `{"success":true,"result":{"deviceCode":"device","userCode":"USER","verificationUri":"https://login.private.example/verify","expiresIn":900,"interval":1}}`
			}
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(payload)), Request: r}, nil
		})},
	}
	if _, err := provider.requestDeviceCode(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.pollDeviceToken(context.Background(), "device"); err != nil {
		t.Fatal(err)
	}
	if len(forms) != 2 {
		t.Fatalf("device requests = %d", len(forms))
	}
	for i, form := range forms {
		if form.Get("client_id") != "shared-app" || form.Get("client_secret") != "env-secret" {
			t.Fatalf("request %d sent %#v", i, form)
		}
		if form.Get("client_secret") == "file-secret" {
			t.Fatal("device request sent the deployment file secret")
		}
	}
}

func TestCrossPlatformCoverageDeploymentCredentialRejectsInternationalOrigin(t *testing.T) {
	clearRuntimeCredentials()
	t.Cleanup(clearRuntimeCredentials)
	t.Setenv("DWS_CLIENT_ID", "")
	t.Setenv("DWS_CLIENT_SECRET", "")
	initializeTestDeployment(t, `{
		"name": "private",
		"login_base_url": "https://login.private.example",
		"api_base_url": "https://api.private.example",
		"mcp_base_url": "https://mcp.private.example",
		"trusted_domains": ["*.private.example"],
		"client_id": "private-app",
		"client_secret": "private-secret",
		"require_client_secret": true
	}`)

	t.Run("device", func(t *testing.T) {
		started := false
		testseam.Swap(t, &deviceLoginOnce, func(*DeviceFlowProvider, context.Context, int) (*TokenData, error) {
			started = true
			return nil, os.ErrClosed
		})
		provider := NewDeviceFlowProvider(t.TempDir(), nil)
		provider.Output = io.Discard
		provider.SetLoginRegion(LoginRegionInternational)
		if _, err := provider.Login(context.Background()); err == nil || !strings.Contains(err.Error(), "login.dingtalk.io") || started {
			t.Fatalf("device login error = %v, started = %v", err, started)
		}
	})

	t.Run("browser", func(t *testing.T) {
		calls := 0
		provider := &OAuthProvider{
			configDir:   t.TempDir(),
			LoginRegion: LoginRegionInternational,
			credentials: &AppCredentialPair{ClientID: "private-app", ClientSecret: "private-secret", Source: "deployment"},
			httpClient:  &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { calls++; return nil, os.ErrClosed })},
		}
		if _, err := provider.exchangeCode(context.Background(), "code"); err == nil || !strings.Contains(err.Error(), "api.dingtalk.io") || calls != 0 {
			t.Fatalf("browser exchange error = %v, calls = %d", err, calls)
		}
		fresh := &OAuthProvider{configDir: t.TempDir(), LoginRegion: LoginRegionInternational}
		if err := fresh.useDeploymentCredentialPair(); err == nil || fresh.credentials != nil || !strings.Contains(err.Error(), "api.dingtalk.io") {
			t.Fatalf("browser credential selection error = %v, credentials = %#v", err, fresh.credentials)
		}
	})
}

func TestCrossPlatformCoverageAppTokenCacheIsolatesAPIOrigin(t *testing.T) {
	store := map[string]string{}
	testseam.Swap(t, &appTokenKeychainGet, func(_, account string) (string, error) {
		value, ok := store[account]
		if !ok {
			return "", os.ErrNotExist
		}
		return value, nil
	})
	testseam.Swap(t, &appTokenKeychainSet, func(_, account, value string) error {
		store[account] = value
		return nil
	})
	legacy, err := json.Marshal(&AppTokenData{
		ClientID: "same-app", AccessToken: "public-token", ExpiresAt: time.Now().Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	store[appTokenPrefix+"same-app"] = string(legacy)

	calls := 0
	var urls []string
	testseam.Swap(t, &appTokenHTTPClient, &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		urls = append(urls, r.URL.String())
		return &http.Response{
			StatusCode: http.StatusOK, Header: make(http.Header), Request: r,
			Body: io.NopCloser(strings.NewReader(`{"accessToken":"private-token","expireIn":7200}`)),
		}, nil
	})})

	provider := &AppTokenProvider{AppKey: "same-app", AppSecret: "secret"}
	if got, err := provider.GetToken(context.Background()); err != nil || got != "public-token" || calls != 0 {
		t.Fatalf("public cache = %q, calls = %d, err = %v", got, calls, err)
	}

	initializeTestDeployment(t, `{
		"name": "private",
		"login_base_url": "https://login.private.example",
		"api_base_url": "https://api.private.example",
		"mcp_base_url": "https://mcp.dingtalk.com",
		"trusted_domains": ["*.private.example"]
	}`)
	if got, err := provider.GetToken(context.Background()); err != nil || got != "private-token" || calls != 1 {
		t.Fatalf("private fetch = %q, calls = %d, err = %v", got, calls, err)
	}
	if len(urls) != 1 || urls[0] != "https://api.private.example/v1.0/oauth2/accessToken" {
		t.Fatalf("token URL = %#v", urls)
	}
	if got, err := provider.GetToken(context.Background()); err != nil || got != "private-token" || calls != 1 {
		t.Fatalf("private cache = %q, calls = %d, err = %v", got, calls, err)
	}
	if !strings.Contains(store[appTokenPrefix+"same-app"], "public-token") {
		t.Fatal("private fetch overwrote the public app token")
	}

	if err := os.Unsetenv(config.DeploymentFileEnv); err != nil {
		t.Fatal(err)
	}
	if err := config.InitializeDeployment(); err != nil {
		t.Fatal(err)
	}
	if got, err := provider.GetToken(context.Background()); err != nil || got != "public-token" || calls != 1 {
		t.Fatalf("public cache after switching back = %q, calls = %d, err = %v", got, calls, err)
	}
}

func TestCrossPlatformCoveragePublicDeviceFlowOmitsClientSecret(t *testing.T) {
	t.Setenv(config.DeploymentFileEnv, "")
	if err := os.Unsetenv(config.DeploymentFileEnv); err != nil {
		t.Fatal(err)
	}
	if err := config.InitializeDeployment(); err != nil {
		t.Fatal(err)
	}
	var forms []url.Values
	provider := &DeviceFlowProvider{
		clientID:    "public-app",
		credentials: &AppCredentialPair{ClientID: "public-app", ClientSecret: "flag-secret", Source: "flag"},
		baseURL:     "https://login.dingtalk.com",
		Output:      io.Discard,
		httpClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if err := r.ParseForm(); err != nil {
				t.Fatal(err)
			}
			forms = append(forms, r.PostForm)
			payload := `{"success":true,"result":{"deviceCode":"device","userCode":"USER","verificationUri":"https://login.dingtalk.com/verify","expiresIn":900,"interval":1}}`
			if strings.Contains(r.URL.Path, "token") {
				payload = `{"success":true,"result":{"authCode":"auth-code"}}`
			}
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(payload)), Request: r}, nil
		})},
	}
	if _, err := provider.requestDeviceCode(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.pollDeviceToken(context.Background(), "device"); err != nil {
		t.Fatal(err)
	}
	if len(forms) != 2 {
		t.Fatalf("forms = %d", len(forms))
	}
	for _, form := range forms {
		if form.Get("client_secret") != "" {
			t.Fatalf("public device form included client_secret: %v", form)
		}
	}
}

func TestCrossPlatformCoverageDeviceFormRejectsCrossOriginSecretRedirect(t *testing.T) {
	hits := 0
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits++ }))
	defer other.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", other.URL)
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	defer origin.Close()
	provider := &DeviceFlowProvider{httpClient: origin.Client(), Output: io.Discard}
	_, err := provider.postForm(context.Background(), origin.URL, url.Values{"client_id": {"app"}, "client_secret": {"secret"}})
	if err == nil || hits != 0 {
		t.Fatalf("redirect error = %v, cross-origin hits = %d", err, hits)
	}
}

func TestCrossPlatformCoverageDeploymentSecretStaysOffPublicRefresh(t *testing.T) {
	isolateAppCredentialKeychain(t)
	testseam.Swap(t, &oauthSaveTokenLocked, func(string, *TokenData) error { return nil })
	dir := t.TempDir()
	initializeTestDeployment(t, `{
		"name": "private",
		"login_base_url": "https://login.private.example",
		"api_base_url": "https://api.private.example",
		"mcp_base_url": "https://mcp.private.example",
		"trusted_domains": ["*.private.example"],
		"client_id": "private-app",
		"client_secret": "private-secret",
		"require_client_secret": true
	}`)
	loggedIn := &OAuthProvider{configDir: dir, credentials: &AppCredentialPair{ClientID: "private-app", ClientSecret: "private-secret", Source: "deployment"}}
	loggedIn.persistAppConfigIfNeeded()
	if _, err := os.Stat(GetAppConfigPath(dir)); !os.IsNotExist(err) {
		t.Fatalf("private credentials were written to app.json: %v", err)
	}

	sawSecret := false
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["clientSecret"] == "private-secret" {
			sawSecret = true
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"accessToken":"new","refreshToken":"next","expiresIn":7200}`)), Request: r}, nil
	})
	if err := os.Unsetenv(config.DeploymentFileEnv); err != nil {
		t.Fatal(err)
	}
	if err := config.InitializeDeployment(); err != nil {
		t.Fatal(err)
	}
	public := &OAuthProvider{configDir: dir, httpClient: &http.Client{Transport: transport}}
	if _, err := public.refreshWithRefreshToken(context.Background(), &TokenData{ClientID: "private-app", RefreshToken: "old", Source: "direct"}); err == nil || sawSecret {
		t.Fatalf("public refresh error = %v, saw secret = %v", err, sawSecret)
	}

	initializeTestDeployment(t, `{
		"name": "private",
		"login_base_url": "https://login.private.example",
		"api_base_url": "https://api.private.example",
		"mcp_base_url": "https://mcp.private.example",
		"trusted_domains": ["*.private.example"],
		"client_id": "private-app",
		"client_secret": "private-secret",
		"require_client_secret": true
	}`)
	sawSecret = false
	international := &OAuthProvider{configDir: dir, LoginRegion: LoginRegionInternational, httpClient: &http.Client{Transport: transport}}
	if _, err := international.refreshWithRefreshToken(context.Background(), &TokenData{ClientID: "private-app", RefreshToken: "old", Source: "direct"}); err == nil || sawSecret {
		t.Fatalf("international refresh error = %v, saw secret = %v", err, sawSecret)
	}
}

func TestCrossPlatformCoverageMCPRefreshDoesNotFollowNewDeployment(t *testing.T) {
	initializeTestDeployment(t, `{
		"name": "private",
		"login_base_url": "https://login.private.example",
		"api_base_url": "https://api.private.example",
		"mcp_base_url": "https://mcp.private.example",
		"trusted_domains": ["*.private.example"],
		"client_id": "shared-app",
		"client_secret": "deployment-secret",
		"require_client_secret": true
	}`)
	testseam.Swap(t, &oauthSaveTokenLocked, func(string, *TokenData) error { return nil })
	var gotURL string
	var body map[string]string
	provider := &OAuthProvider{configDir: t.TempDir(), httpClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		gotURL = r.URL.String()
		body = map[string]string{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"accessToken":"new","refreshToken":"next","expiresIn":7200}`)), Request: r}, nil
	})}}
	if _, err := provider.refreshWithRefreshToken(context.Background(), &TokenData{Source: "mcp", ClientID: "shared-app", RefreshToken: "old-refresh"}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(gotURL, "mcp.private.example") || !strings.HasPrefix(gotURL, DefaultMCPBaseURL) || body["clientSecret"] != "" {
		t.Fatalf("historical MCP refresh url=%q body=%#v", gotURL, body)
	}
	if _, err := provider.refreshWithRefreshToken(context.Background(), &TokenData{Source: "mcp", ClientID: "shared-app", RefreshToken: "old-refresh", MCPBaseURL: "https://mcp.other.example"}); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(gotURL, "https://mcp.other.example") || body["clientSecret"] != "" {
		t.Fatalf("other portal refresh url=%q body=%#v", gotURL, body)
	}
}

func TestCrossPlatformCoverageSameOriginRefreshUsesDeploymentSecret(t *testing.T) {
	isolateAppCredentialKeychain(t)
	testseam.Swap(t, &oauthSaveTokenLocked, func(string, *TokenData) error { return nil })
	initializeTestDeployment(t, `{
		"name": "private",
		"login_base_url": "https://login.private.example",
		"api_base_url": "https://api.private.example",
		"mcp_base_url": "https://mcp.private.example",
		"trusted_domains": ["*.private.example"],
		"client_id": "private-app",
		"client_secret": "private-secret",
		"require_client_secret": true
	}`)
	var gotURL string
	var body map[string]string
	provider := &OAuthProvider{configDir: t.TempDir(), httpClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		gotURL = r.URL.String()
		_ = json.NewDecoder(r.Body).Decode(&body)
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"accessToken":"new","refreshToken":"next","expiresIn":7200}`)), Request: r}, nil
	})}}
	updated, err := provider.refreshWithRefreshToken(context.Background(), &TokenData{
		ClientID: "private-app", RefreshToken: "old", Source: "direct", APIBaseURL: "https://api.private.example",
	})
	if err != nil || gotURL != "https://api.private.example/v1.0/oauth2/userAccessToken" || body["clientSecret"] != "private-secret" || updated.APIBaseURL != "https://api.private.example" {
		t.Fatalf("same-origin refresh url=%q body=%#v updated=%#v err=%v", gotURL, body, updated, err)
	}
}
