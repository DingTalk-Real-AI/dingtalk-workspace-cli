package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/audit"
	authpkg "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/executor"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/i18n"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/keychain"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

const intlPATDomesticURI = "https://open-dev.dingtalk.com/fe/old?hash=%23%2FpersonalAuthorization%3FflowId%3Df1%26userCode%3DU1#/personalAuthorization?flowId=f1&userCode=U1"

func pinPATTestLang(t *testing.T, lang string) {
	t.Helper()
	previous := i18n.Lang()
	t.Setenv("DWS_LANG", "")
	i18n.SetLang(lang)
	t.Cleanup(func() { i18n.SetLang(previous) })
}

func TestCrossPlatformCoveragePATAuthorizationURLForLoginRegion(t *testing.T) {
	intl := patAuthorizationURLForLoginRegion(intlPATDomesticURI, authpkg.LoginRegionInternational)
	if want := strings.Replace(intlPATDomesticURI, "open-dev.dingtalk.com", "open-dev.dingtalk.io", 1); intl != want {
		t.Fatalf("international URL = %q, want %q", intl, want)
	}
	if got := patAuthorizationURLForLoginRegion(intlPATDomesticURI, authpkg.LoginRegionDefault); got != intlPATDomesticURI {
		t.Fatalf("default URL = %q, want unchanged", got)
	}
	for _, raw := range []string{"https://auth.test/x", "https://open-dev.dingtalk.io/fe/old", "not a url", ""} {
		if got := patAuthorizationURLForLoginRegion(raw, authpkg.LoginRegionInternational); got != raw {
			t.Fatalf("URL %q rewritten to %q", raw, got)
		}
	}
}

func TestCrossPlatformCoverageLocalizePATErrorForLoginRegion(t *testing.T) {
	raw := `{"code":"PAT_NO_PERMISSION","data":{"flowId":"f1","authUrl":"https://open-dev.dingtalk.com/fe/old#/x?a=1&b=2"}}`
	if got := localizePATErrorForLoginRegion(raw, authpkg.LoginRegionDefault); got != raw {
		t.Fatalf("default payload changed: %s", got)
	}
	got := localizePATErrorForLoginRegion(raw, authpkg.LoginRegionInternational)
	var payload struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(got), &payload); err != nil {
		t.Fatalf("localized payload invalid: %v (%s)", err, got)
	}
	if payload.Data["authUrl"] != "https://open-dev.dingtalk.io/fe/old#/x?a=1&b=2" || payload.Data["flowId"] != "f1" {
		t.Fatalf("localized data = %#v", payload.Data)
	}
	for _, unchanged := range []string{`{`, `{"code":"x"}`, `{"code":"x","data":{"uri":"https://auth.test"}}`} {
		if got := localizePATErrorForLoginRegion(unchanged, authpkg.LoginRegionInternational); got != unchanged {
			t.Fatalf("payload %s rewritten to %s", unchanged, got)
		}
	}
}

func TestCrossPlatformCoverageHandlePATAuthCheckInternationalProfile(t *testing.T) {
	pinPATTestLang(t, "zh")
	t.Setenv(authpkg.AgentCodeEnv, "")
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())

	var opened []string
	var pollRegion, exchangeRegion authpkg.LoginRegion
	testseam.Swap(t, &patResolveLoginRegion, func(context.Context, *runtimeRunner) authpkg.LoginRegion {
		return authpkg.LoginRegionInternational
	})
	testseam.Swap(t, &openBrowserFunc, func(raw string) error {
		opened = append(opened, raw)
		return nil
	})
	testseam.Swap(t, &patPollDeviceFlowWithInterval, func(ctx context.Context, _ string, _ string, _ io.Writer, _ time.Duration) (string, string, error) {
		pollRegion = patLoginRegionFromContext(ctx)
		return authpkg.StatusApproved, "code", nil
	})
	testseam.Swap(t, &patExchangeCodeForToken, func(ctx context.Context, _ string, _ string) (*authpkg.TokenData, error) {
		exchangeRegion = patLoginRegionFromContext(ctx)
		return &authpkg.TokenData{AccessToken: "token"}, nil
	})
	testseam.Swap(t, &patSaveTokenData, func(string, *authpkg.TokenData) error { return nil })
	testseam.Swap(t, &patSleep, func(time.Duration) {})

	raw := `{"code":"PAT_NO_PERMISSION","data":{"desc":"todo","flowId":"f1","uri":"` + intlPATDomesticURI + `"}}`
	var out bytes.Buffer
	skip := executor.Invocation{Params: map[string]any{"retryAfterApproval": false}}
	if _, err := handlePatAuthCheck(context.Background(), &runtimeRunner{}, skip, &apperrors.PATError{RawJSON: raw}, t.TempDir(), &out); err != nil {
		t.Fatalf("handlePatAuthCheck() error = %v", err)
	}

	text := out.String()
	for _, want := range []string{"PAT authorization required", "Authorization URL: https://open-dev.dingtalk.io/fe/old", "Waiting for user authorization...", "Authorization successful!"} {
		if !strings.Contains(text, want) {
			t.Fatalf("output missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "dingtalk.com") || strings.Contains(text, "需要 PAT 授权") {
		t.Fatalf("international output leaked domestic site or Chinese prompt:\n%s", text)
	}
	if len(opened) != 1 || !strings.HasPrefix(opened[0], "https://open-dev.dingtalk.io/") {
		t.Fatalf("opened = %v, want international authorization page", opened)
	}
	if pollRegion != authpkg.LoginRegionInternational || exchangeRegion != authpkg.LoginRegionInternational {
		t.Fatalf("poll region = %q, exchange region = %q", pollRegion, exchangeRegion)
	}
	if i18n.Lang() != "zh" {
		t.Fatalf("display language not restored: %q", i18n.Lang())
	}

	// An explicit DWS_LANG keeps the user's language; the site still follows the profile.
	t.Setenv("DWS_LANG", "zh")
	out.Reset()
	opened = nil
	if _, err := handlePatAuthCheck(context.Background(), &runtimeRunner{}, skip, &apperrors.PATError{RawJSON: raw}, t.TempDir(), &out); err != nil {
		t.Fatalf("handlePatAuthCheck(DWS_LANG=zh) error = %v", err)
	}
	if !strings.Contains(out.String(), "需要 PAT 授权") || len(opened) != 1 || !strings.HasPrefix(opened[0], "https://open-dev.dingtalk.io/") {
		t.Fatalf("pinned zh output = %s, opened = %v", out.String(), opened)
	}
}

// Only the network is faked here: polling, code exchange, token persistence and
// the retry's credential lookup all run for real against an international
// profile that lives next to a domestic one.
func TestCrossPlatformCoverageHandlePATAuthCheckInternationalSavesAndRetries(t *testing.T) {
	pinPATTestLang(t, "zh")
	root := t.TempDir()
	configDir := filepath.Join(root, "config")
	t.Setenv(authpkg.AgentCodeEnv, "")
	t.Setenv("DWS_CONFIG_DIR", configDir)
	t.Setenv(keychain.DisableKeychainEnv, "1")
	t.Setenv(keychain.StorageDirEnv, filepath.Join(root, "keychain"))
	t.Setenv(keychain.TestNamespaceEnv, filepath.Join(root, "keychain"))
	previousProfile := authpkg.RuntimeProfile()
	authpkg.SetRuntimeProfile("")
	ResetRuntimeTokenCache()
	t.Cleanup(func() {
		authpkg.SetRuntimeProfile(previousProfile)
		authpkg.SetClientCredentials("", "")
		ResetRuntimeTokenCache()
		_ = keychain.RemoveAuthTokenEntries(keychain.Service)
	})
	for _, data := range []*authpkg.TokenData{
		{AccessToken: "cn-token", CorpID: "corp_cn", UserID: "user_cn"},
		{AccessToken: "intl-old", CorpID: "corp_intl", UserID: "user_intl", LoginRegion: string(authpkg.LoginRegionInternational)},
	} {
		data.ExpiresAt = time.Now().Add(time.Hour)
		if err := authpkg.SaveLoginTokenData(configDir, data); err != nil {
			t.Fatalf("SaveLoginTokenData(%s) error = %v", data.CorpID, err)
		}
	}

	// Polling and exchange must stay in the configured environment.
	if err := os.WriteFile(filepath.Join(configDir, "mcp_url"), []byte("https://pre-mcp.dingtalk.com"), 0o600); err != nil {
		t.Fatal(err)
	}

	var requests []string
	testseam.Swap[http.RoundTripper](t, &http.DefaultTransport, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests = append(requests, req.Method+" "+req.URL.Host+req.URL.Path)
		body := `{"accessToken":"intl-new","refreshToken":"intl-refresh","expiresIn":7200,"corpId":"corp_intl","userId":"user_intl"}`
		if req.URL.Path == authpkg.DevicePollPath {
			if got := req.Header.Get("x-user-access-token"); got != "intl-old" {
				t.Errorf("poll token = %q, want the international profile's token", got)
			}
			body = `{"success":true,"data":{"status":"APPROVED","authCode":"code"}}`
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	}))
	testseam.Swap(t, &patPollDeviceFlowWithInterval, func(ctx context.Context, flowID, dir string, output io.Writer, _ time.Duration) (string, string, error) {
		return pollPatDeviceFlowWithInterval(ctx, flowID, dir, output, time.Millisecond)
	})
	testseam.Swap(t, &openBrowserFunc, func(string) error { return nil })
	testseam.Swap(t, &patSleep, func(time.Duration) {})

	retries := 0
	r := &runtimeRunner{globalFlags: &GlobalFlags{}}
	r.fallback = &mockRunner{runFunc: func(ctx context.Context, _ executor.Invocation) (executor.Result, error) {
		retries++
		snapshot, err := r.resolveAuthSnapshot(ctx)
		if err != nil {
			t.Fatalf("retry credentials error = %v", err)
		}
		if snapshot.AccessToken != "intl-new" || snapshot.LoginRegion != authpkg.LoginRegionInternational ||
			snapshot.Actor.CorpID != "corp_intl" || snapshot.Actor.UserID != "user_intl" {
			t.Errorf("retry snapshot = %#v, want the refreshed international identity", snapshot)
		}
		if !IsPatRetrying(ctx) {
			t.Error("retry context lost the PAT retry marker")
		}
		return executor.Result{Response: map[string]any{"ok": true}}, nil
	}}

	raw := `{"code":"PAT_NO_PERMISSION","data":{"flowId":"f1","clientId":"intl-client","uri":"` + intlPATDomesticURI + `"}}`
	var out bytes.Buffer
	result, err := handlePatAuthCheck(context.Background(), r, executor.Invocation{CanonicalProduct: "todo", Tool: "list"}, &apperrors.PATError{RawJSON: raw}, configDir, &out)
	if err != nil || result.Response["ok"] != true || retries != 1 {
		t.Fatalf("result = %#v, retries = %d, error = %v\n%s", result, retries, err, out.String())
	}
	want := []string{"GET pre-mcp.dingtalk.io" + authpkg.DevicePollPath, "POST pre-mcp.dingtalk.io" + authpkg.MCPOAuthTokenPath}
	if !slices.Equal(requests, want) {
		t.Fatalf("requests = %v, want %v", requests, want)
	}
	if containsHan(out.String()) {
		t.Fatalf("international flow printed Chinese:\n%s", out.String())
	}

	intl, err := authpkg.LoadTokenDataForProfile(configDir, "corp_intl:user_intl")
	if err != nil || intl.AccessToken != "intl-new" || intl.LoginRegion != string(authpkg.LoginRegionInternational) {
		t.Fatalf("saved international token = %#v, %v", intl, err)
	}
	domestic, err := authpkg.LoadTokenDataForProfile(configDir, "corp_cn:user_cn")
	if err != nil || domestic.AccessToken != "cn-token" || domestic.LoginRegion != "" {
		t.Fatalf("domestic token changed = %#v, %v", domestic, err)
	}
}

func TestCrossPlatformCoverageHandlePATAuthCheckInternationalStructuredOutput(t *testing.T) {
	t.Setenv(authpkg.AgentCodeEnv, "")
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	testseam.Swap(t, &patResolveLoginRegion, func(context.Context, *runtimeRunner) authpkg.LoginRegion {
		return authpkg.LoginRegionInternational
	})
	testseam.Swap(t, &openBrowserFunc, func(string) error { return nil })

	raw := `{"code":"PAT_NO_PERMISSION","data":{"flowId":"f1","uri":"` + intlPATDomesticURI + `"}}`
	r := &runtimeRunner{globalFlags: &GlobalFlags{Format: "json"}}
	_, err := handlePatAuthCheck(context.Background(), r, executor.Invocation{}, &apperrors.PATError{RawJSON: raw}, t.TempDir(), io.Discard)
	patErr := apperrors.AsPatAuthCheckError(err)
	if patErr == nil {
		t.Fatalf("structured PAT error = %v", err)
	}
	if !strings.Contains(patErr.RawJSON, "https://open-dev.dingtalk.io/") || strings.Contains(patErr.RawJSON, "open-dev.dingtalk.com") {
		t.Fatalf("structured PAT JSON kept domestic site: %s", patErr.RawJSON)
	}
}

func TestCrossPlatformCoveragePATPollUsesInternationalMCPSite(t *testing.T) {
	var polled []string
	testseam.Swap(t, &patResolveAccessToken, func(context.Context, string, string) (string, error) { return "", nil })
	testseam.Swap(t, &patPollNewRequest, func(ctx context.Context, method, rawURL string, body io.Reader) (*http.Request, error) {
		polled = append(polled, rawURL)
		return http.NewRequestWithContext(ctx, method, rawURL, body)
	})
	testseam.Swap(t, &patPollHTTPDo, func(*http.Client, *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{"success":true,"data":{"status":"APPROVED","authCode":"c"}}`)),
		}, nil
	})

	cases := []struct {
		configured string
		region     authpkg.LoginRegion
		override   string
		wantBase   string
	}{
		{"", authpkg.LoginRegionInternational, "", "https://mcp.dingtalk.io"},
		{"", authpkg.LoginRegionDefault, "", "https://mcp.dingtalk.com"},
		{"https://mcp.dingtalk.com", authpkg.LoginRegionInternational, "", "https://mcp.dingtalk.io"},
		{"https://pre-mcp.dingtalk.com", authpkg.LoginRegionInternational, "", "https://pre-mcp.dingtalk.io"},
		{"https://pre-mcp.dingtalk.com", authpkg.LoginRegionDefault, "", "https://pre-mcp.dingtalk.com"},
		{"https://pre-mcp.dingtalk.com", authpkg.LoginRegionInternational, "https://mcp.dingtalk.io", "https://mcp.dingtalk.io"},
	}
	for _, tc := range cases {
		dir := t.TempDir()
		t.Setenv("DWS_CONFIG_DIR", dir)
		if tc.configured != "" {
			if err := os.WriteFile(filepath.Join(dir, "mcp_url"), []byte(tc.configured), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		want := tc.wantBase + authpkg.DevicePollPath + "?flowId=f1"
		polled = nil
		ctx := withPATLoginRegion(context.Background(), tc.region)
		restoreOverride := authpkg.PushMCPBaseURLOverride(tc.override)
		status, _, err := pollPatDeviceFlowWithInterval(ctx, "f1", t.TempDir(), io.Discard, time.Millisecond)
		restoreOverride()
		if err != nil || status != authpkg.StatusApproved {
			t.Fatalf("poll(%q) = %q, %v", tc.region, status, err)
		}
		if len(polled) != 1 || polled[0] != want {
			t.Fatalf("poll(%q) URLs = %v, want %s", tc.region, polled, want)
		}
	}
}

func TestCrossPlatformCoverageResolvePATLoginRegionFallsBackToMCPSite(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DWS_CONFIG_DIR", dir)
	restore := authpkg.PushMCPBaseURLOverride("https://pre-mcp.dingtalk.io")
	if got := resolvePATLoginRegion(context.Background(), &runtimeRunner{}); got != authpkg.LoginRegionInternational {
		t.Fatalf("override .io region = %q", got)
	}
	restore()
	if got := resolvePATLoginRegion(context.Background(), &runtimeRunner{}); got != authpkg.LoginRegionDefault {
		t.Fatalf("default region = %q", got)
	}

	// A persisted profile region wins over the configured site.
	defer authpkg.PushMCPBaseURLOverride("https://mcp.dingtalk.com")()
	testseam.Swap(t, &runnerResolveAuthSnapshot, func(*runtimeRunner, context.Context) (AccessTokenSnapshot, error) {
		return AccessTokenSnapshot{LoginRegion: authpkg.LoginRegionInternational, LoginRegionKnown: true}, nil
	})
	if got := resolvePATLoginRegion(context.Background(), &runtimeRunner{}); got != authpkg.LoginRegionInternational {
		t.Fatalf("profile region = %q", got)
	}
}

func TestCrossPlatformCoverageLoginRecommendSelectionTranslations(t *testing.T) {
	pinPATTestLang(t, "en")
	for _, key := range []string{
		"选择授权范围", "空格选择 回车确认", "推荐授权", "全部授权", "授权范围选择中止",
		"选择要授权的业务域", "授权业务域选择中止", "至少选择一个授权业务域",
		"全部授权需要服务端返回可选授权业务域", "全部授权需要至少一个授权业务域",
		"推荐权限已全部授权或没有可授权项",
	} {
		got := i18n.T(key)
		if containsHan(got) {
			t.Fatalf("en translation for %q is still Chinese: %q", key, got)
		}
	}
	if err := authLoginProductsNonEmpty(nil); err == nil || err.Error() != "Select at least one service" {
		t.Fatalf("empty product selection error = %v", err)
	}
}

// The scope list shown after login comes from pat.batch_plan, so it must be
// requested from the site the account signed in to.
func TestCrossPlatformCoveragePATScopeListUsesLoginSite(t *testing.T) {
	for _, tc := range []struct {
		name        string
		mcpOverride string
		region      authpkg.LoginRegion
		wantHost    string
	}{
		{name: "during_intl_login", mcpOverride: authpkg.InternationalMCPBaseURL, region: authpkg.LoginRegionInternational, wantHost: "mcp-gw.dingtalk.io"},
		{name: "intl_profile_after_login", region: authpkg.LoginRegionInternational, wantHost: "mcp-gw.dingtalk.io"},
		{name: "domestic_profile", region: authpkg.LoginRegionDefault, wantHost: "mcp-gw.dingtalk.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DWS_CONFIG_DIR", t.TempDir())
			t.Cleanup(authpkg.PushMCPBaseURLOverride(tc.mcpOverride))
			testseam.Swap(t, &runnerResolveAuthSnapshot, func(*runtimeRunner, context.Context) (AccessTokenSnapshot, error) {
				return AccessTokenSnapshot{AccessToken: "token", LoginRegion: tc.region, LoginRegionKnown: true}, nil
			})
			var requested string
			testseam.Swap(t, &runnerCallTool, func(_ *transport.Client, _ context.Context, endpoint, _ string, _ map[string]any) (transport.ToolCallResult, error) {
				requested = endpoint
				return transport.ToolCallResult{Content: map[string]any{"success": true}}, nil
			})
			r := &runtimeRunner{transport: transport.NewClient(nil), globalFlags: &GlobalFlags{}, auditSink: audit.NopSink{}}
			inv := executor.NewHelperInvocation("pat.batch_plan", "pat", "pat.batch_plan", nil)
			if _, err := r.executeInvocation(context.Background(), defaultPATMCPEndpoint(), inv); err != nil {
				t.Fatalf("executeInvocation() error = %v", err)
			}
			parsed, err := url.Parse(requested)
			if err != nil || parsed.Hostname() != tc.wantHost {
				t.Fatalf("scope list endpoint = %q, want host %s", requested, tc.wantHost)
			}
		})
	}
}

func TestCrossPlatformCoveragePATScopeRetryInternationalPrompts(t *testing.T) {
	pinPATTestLang(t, "zh")
	t.Setenv(authpkg.AgentCodeEnv, "")
	testseam.Swap(t, &patResolveLoginRegion, func(context.Context, *runtimeRunner) authpkg.LoginRegion {
		return authpkg.LoginRegionInternational
	})
	testseam.Swap(t, &patWaitForAuthorization, func(ctx context.Context, _ string, _ io.Writer) (bool, error) {
		if patLoginRegionFromContext(ctx) != authpkg.LoginRegionInternational {
			t.Error("wait lost the login region")
		}
		return false, nil
	})
	var out bytes.Buffer
	_, err := retryWithPatAuthRetry(context.Background(), &runtimeRunner{}, executor.Invocation{}, &PatScopeError{MissingScope: "todo:read"}, t.TempDir(), &out)
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != "pat_auth_timeout" || len(typed.Actions) != 1 || typed.Actions[0] != "dws auth login --intl" {
		t.Fatalf("timeout error = %#v", err)
	}
	if text := out.String() + typed.Message + typed.Hint; !strings.Contains(text, "dws auth login --intl") || containsHan(text) {
		t.Fatalf("international prompts = %s", text)
	}
}

func TestCrossPlatformCoverageHandlePATAuthCheckInternationalSaveWarnings(t *testing.T) {
	pinPATTestLang(t, "zh")
	t.Setenv(authpkg.AgentCodeEnv, "")
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	t.Cleanup(func() { authpkg.SetClientCredentials("", "") })
	testseam.Swap(t, &patResolveLoginRegion, func(context.Context, *runtimeRunner) authpkg.LoginRegion {
		return authpkg.LoginRegionInternational
	})
	testseam.Swap(t, &openBrowserFunc, func(string) error { return nil })
	testseam.Swap(t, &patPollDeviceFlowWithInterval, func(context.Context, string, string, io.Writer, time.Duration) (string, string, error) {
		return authpkg.StatusApproved, "code", nil
	})
	testseam.Swap(t, &patSleep, func(time.Duration) {})
	wantErr := errors.New("disk full")
	testseam.Swap(t, &patSaveAppConfig, func(string, *authpkg.AppConfig) error { return wantErr })
	testseam.Swap(t, &patSaveTokenData, func(string, *authpkg.TokenData) error { return wantErr })
	skip := executor.Invocation{Params: map[string]any{"retryAfterApproval": false}}
	for _, exchangeErr := range []error{nil, wantErr} {
		testseam.Swap(t, &patExchangeCodeForToken, func(context.Context, string, string) (*authpkg.TokenData, error) {
			return &authpkg.TokenData{AccessToken: "token"}, exchangeErr
		})
		var out bytes.Buffer
		if _, err := handlePatAuthCheck(context.Background(), &runtimeRunner{}, skip, &apperrors.PATError{RawJSON: patRaw("f", "client", "secret")}, t.TempDir(), &out); err != nil {
			t.Fatalf("handlePatAuthCheck() error = %v", err)
		}
		if text := out.String(); strings.Count(text, "disk full") != 2 || containsHan(text) {
			t.Fatalf("international warnings = %s", text)
		}
	}
}

func containsHan(text string) bool {
	return strings.ContainsFunc(text, func(r rune) bool { return unicode.Is(unicode.Han, r) })
}

func TestCrossPlatformCoveragePATScopeHintKeepsScopedLogin(t *testing.T) {
	pinPATTestLang(t, "zh")
	for _, tc := range []struct {
		region        authpkg.LoginRegion
		command, hint string
	}{
		{authpkg.LoginRegionDefault, `dws auth login --scope "mail:send"`, "运行 `dws auth login --scope \"mail:send\"` 授权缺失的权限"},
		{authpkg.LoginRegionInternational, `dws auth login --intl --scope "mail:send"`, "run `dws auth login --intl --scope \"mail:send\"` to authorize the missing scope"},
	} {
		if got := patScopeHint(tc.region, "mail:send"); got != tc.hint {
			t.Errorf("hint(%q) = %q, want %q", tc.region, got, tc.hint)
		}
		var out bytes.Buffer
		printPatAuthError(&out, &PatScopeError{MissingScope: "mail:send"}, tc.region)
		if !strings.Contains(out.String(), tc.command) {
			t.Errorf("printed command for %q missing %q:\n%s", tc.region, tc.command, out.String())
		}
	}
}

// auth login --intl keeps a hand-written mcp_url but issues the PAT flow through
// its own override, so the code must be exchanged there and not at mcp_url.
func TestCrossPlatformCoveragePATExchangeStaysOnLoginOverride(t *testing.T) {
	root := t.TempDir()
	configDir := filepath.Join(root, "config")
	t.Setenv("DWS_CONFIG_DIR", configDir)
	t.Setenv(keychain.DisableKeychainEnv, "1")
	t.Setenv(keychain.StorageDirEnv, filepath.Join(root, "keychain"))
	t.Setenv(keychain.TestNamespaceEnv, filepath.Join(root, "keychain"))
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "mcp_url"), []byte("https://pre-mcp.dingtalk.com"), 0o600); err != nil {
		t.Fatal(err)
	}
	authpkg.SetClientIDFromMCP("intl-client")
	t.Cleanup(func() { authpkg.SetClientCredentials("", "") })
	const override = "https://mcp.dingtalk.io"
	t.Cleanup(authpkg.PushMCPBaseURLOverride(override))

	status := http.StatusOK
	var hosts []string
	testseam.Swap[http.RoundTripper](t, &http.DefaultTransport, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		hosts = append(hosts, req.URL.Host)
		body := `{"accessToken":"t","refreshToken":"r","expiresIn":7200,"corpId":"c","userId":"u"}`
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	}))
	ctx := withPATLoginRegion(context.Background(), authpkg.LoginRegionInternational)
	if _, err := exchangePATCodeForToken(ctx, configDir, "code"); err != nil {
		t.Fatalf("exchange error = %v", err)
	}
	status = http.StatusBadRequest
	if _, err := exchangePATCodeForToken(ctx, configDir, "code"); err == nil {
		t.Fatal("failed exchange returned no error")
	}
	if len(hosts) < 2 || slices.ContainsFunc(hosts, func(host string) bool { return host != "mcp.dingtalk.io" }) {
		t.Fatalf("exchange hosts = %v, want only mcp.dingtalk.io", hosts)
	}
	if got := authpkg.MCPBaseURLOverride(); got != override {
		t.Fatalf("override after exchange = %q, want %q", got, override)
	}
}

func TestCrossPlatformCoverageDirectPATErrorUsesRequestSite(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	const gateway = "https://mcp-gw.dingtalk.com/server/todo"
	intl := AccessTokenSnapshot{AccessToken: "token", LoginRegion: authpkg.LoginRegionInternational, LoginRegionKnown: true}
	retrying := context.WithValue(context.Background(), patRetryingKey, true)
	scoped := context.WithValue(context.Background(), scopedAuthTokenKey, "scoped")
	for _, tc := range []struct {
		name     string
		ctx      context.Context
		snapshot AccessTokenSnapshot
		override string
		wantHost string
	}{
		{"retried international", retrying, intl, "", "open-dev.dingtalk.io"},
		{"retried domestic", retrying, AccessTokenSnapshot{AccessToken: "token", LoginRegionKnown: true}, "", "open-dev.dingtalk.com"},
		{"scoped token on .io", scoped, intl, "https://mcp.dingtalk.io", "open-dev.dingtalk.io"},
		{"scoped token with unknown region", scoped, intl, "", "open-dev.dingtalk.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(authpkg.PushMCPBaseURLOverride(tc.override))
			testseam.Swap(t, &runnerResolveAuthSnapshot, func(*runtimeRunner, context.Context) (AccessTokenSnapshot, error) {
				return tc.snapshot, nil
			})
			calls := 0
			testseam.Swap(t, &runnerCallTool, func(*transport.Client, context.Context, string, string, map[string]any) (transport.ToolCallResult, error) {
				calls++
				return transport.ToolCallResult{Content: map[string]any{
					"success": false, "code": "PAT_NO_PERMISSION",
					"data": map[string]any{"flowId": "f1", "uri": intlPATDomesticURI},
				}}, nil
			})
			r := &runtimeRunner{transport: transport.NewClient(nil), globalFlags: &GlobalFlags{}, auditSink: audit.NopSink{}}
			_, err := r.executeInvocation(tc.ctx, gateway, executor.Invocation{CanonicalProduct: "todo", Tool: "list"})
			patErr := apperrors.AsPatAuthCheckError(err)
			if patErr == nil || calls != 1 {
				t.Fatalf("error = %v, calls = %d, want one PAT error", err, calls)
			}
			if !strings.Contains(patErr.RawJSON, "https://"+tc.wantHost+"/") {
				t.Fatalf("payload = %s, want host %s", patErr.RawJSON, tc.wantHost)
			}
		})
	}
}
