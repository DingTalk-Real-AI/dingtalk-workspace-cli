// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/netpolicy"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	dwserrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/i18n"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/config"
	"github.com/google/uuid"
)

var (
	oauthSaveClientSecret = saveClientSecretTransactional
	oauthSaveTokenLocked  = saveTokenDataLocked
	oauthRetryAfter       = time.After
	oauthNewRequest       = http.NewRequestWithContext
)

func (p *OAuthProvider) exchangeCode(ctx context.Context, code string) (*TokenData, error) {
	// Use MCP mode if clientID is from MCP server
	if IsClientIDFromMCP() {
		return p.exchangeCodeViaMCP(ctx, code)
	}
	// Direct mode with client secret
	pair, err := p.directCredentialPair()
	if err != nil {
		return nil, err
	}
	data, err := p.exchangeCodeWithClient(ctx, code, pair.ClientID, pair.ClientSecret)
	if err != nil {
		return nil, err
	}
	data.Source = pair.Source
	return data, nil
}

// exchangeCodeWithClient does not persist credentials before identity validation.
func (p *OAuthProvider) exchangeCodeWithClient(ctx context.Context, code, clientID, clientSecret string) (*TokenData, error) {
	body := map[string]string{
		"clientId":     clientID,
		"clientSecret": clientSecret,
		"code":         code,
		"grantType":    "authorization_code",
	}
	tokenURL := UserAccessTokenURLForLoginRegion(p.loginRegion())
	if err := p.ensureDeploymentExchangeTarget(); err != nil {
		return nil, err
	}
	resp, err := p.postJSON(ctx, tokenURL, body)
	if err != nil {
		return nil, err
	}
	data, err := p.parseTokenResponse(resp)
	if err != nil {
		return nil, err
	}
	// Snapshot credentials used for this token (for refresh)
	data.ClientID = clientID
	data.APIBaseURL = directAPIOrigin(tokenURL)
	p.applyLoginRegionToToken(data)
	// The caller supplies the resolved provenance; explicit arguments alone do not
	// imply credentials originated from command-line flags.
	return data, nil
}

func (p *OAuthProvider) directCredentialPair() (AppCredentialPair, error) {
	if p != nil && p.credentials != nil {
		return *p.credentials, nil
	}
	configDir := getDefaultConfigDir()
	if p != nil && strings.TrimSpace(p.configDir) != "" {
		configDir = p.configDir
	}
	pair, err := resolveOAuthCredentialPair(configDir)
	if err != nil {
		return AppCredentialPair{}, fmt.Errorf("invalid application credentials: %w", err)
	}
	if pair == nil {
		return AppCredentialPair{}, errors.New("missing complete Client ID/Client Secret pair")
	}
	if p != nil {
		copy := *pair
		p.credentials = &copy
		p.clientID = copy.ClientID
	}
	return *pair, nil
}

// ExchangeCodeForToken exchanges an authorization code for token data using
// the currently configured client credentials.  This is a convenience wrapper
// around OAuthProvider.exchangeCode for callers outside the auth package.
func ExchangeCodeForToken(ctx context.Context, configDir, code string) (*TokenData, error) {
	if err := prepareLoginPersistence(configDir); err != nil {
		return nil, fmt.Errorf("local login state cannot be safely updated before token exchange: %w", err)
	}
	p := NewOAuthProvider(configDir, nil)
	p.Output = io.Discard
	data, err := p.exchangeCode(ctx, code)
	if err != nil {
		return nil, err
	}
	p.persistAppConfigIfNeeded()
	data.FreshAuthorization = true
	return data, nil
}

// directSessionRefreshURL returns the OpenAPI token endpoint bound to the
// session. A historical record has no origin and stays on the public host for
// its login region, including when a deployment file is active now.
func directSessionRefreshURL(data *TokenData, region LoginRegion) (string, error) {
	if data != nil && strings.TrimSpace(data.APIBaseURL) != "" {
		origin := directAPIOrigin(data.APIBaseURL)
		if origin == "" {
			return "", fmt.Errorf("无法刷新 token: 会话的 API 来源无效，请重新登录")
		}
		return origin + "/v1.0/oauth2/userAccessToken", nil
	}
	return historicalDirectUserAccessTokenURL(region), nil
}

func mcpSessionBaseURL(data *TokenData, region LoginRegion, oidcSession bool) string {
	if oidcSession {
		return strings.TrimRight(strings.TrimSpace(data.MCPBaseURL), "/")
	}
	if data != nil {
		if base := strings.TrimRight(strings.TrimSpace(data.MCPBaseURL), "/"); base != "" {
			return base
		}
	}
	if config.DeploymentFileSelected() {
		if region.IsInternational() {
			return InternationalMCPBaseURL
		}
		return DefaultMCPBaseURL
	}
	return strings.TrimRight(MCPBaseURLForLoginRegion(region), "/")
}

func historicalDirectUserAccessTokenURL(region LoginRegion) string {
	if override := strings.TrimRight(strings.TrimSpace(LoginBaseURLOverride()), "/"); override != "" {
		return override + "/v1.0/oauth2/userAccessToken"
	}
	if region.IsInternational() {
		return InternationalUserAccessTokenURL
	}
	return UserAccessTokenURL
}

func directAPIOrigin(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !strings.EqualFold(parsed.Scheme, "https") || parsed.Hostname() == "" || parsed.User != nil {
		return ""
	}
	return parsed.Scheme + "://" + parsed.Host
}

func ensureDeploymentLoginTarget(region LoginRegion) error {
	return rejectDeploymentCredentialTarget(UserAccessTokenURLForLoginRegion(region), config.Active().APIBaseURL)
}

func (p *OAuthProvider) ensureDeploymentExchangeTarget() error {
	if p == nil || p.credentials == nil || p.credentials.Source != "deployment" {
		return nil
	}
	return ensureDeploymentLoginTarget(p.loginRegion())
}

func (p *OAuthProvider) loginRegion() LoginRegion {
	if p == nil {
		return LoginRegionDefault
	}
	return p.LoginRegion
}

func (p *OAuthProvider) useTokenLoginRegion(data *TokenData) {
	if p == nil || p.LoginRegion != LoginRegionDefault || data == nil {
		return
	}
	if region := LoginRegion(strings.TrimSpace(data.LoginRegion)); region != LoginRegionDefault {
		p.LoginRegion = region
	}
}

func (p *OAuthProvider) applyLoginRegionToToken(data *TokenData) {
	if data == nil {
		return
	}
	if region := p.loginRegion(); region != LoginRegionDefault {
		data.LoginRegion = string(region)
	}
}

// exchangeCodeViaMCP exchanges auth code for token via MCP proxy.
// This is used when client secret is not available (server-side secret management).
func (p *OAuthProvider) exchangeCodeViaMCP(ctx context.Context, code string) (*TokenData, error) {
	return p.exchangeCodeViaMCPClientID(ctx, code, strings.TrimSpace(p.clientID))
}

// exchangeCodeViaMCPClientID exchanges a managed identity authorization code
// with the caller-provided application ID. It deliberately avoids process-wide
// ClientID state so employee login cannot mutate the supervisor login context.
func (p *OAuthProvider) exchangeCodeViaMCPClientID(ctx context.Context, code, clientID string) (*TokenData, error) {
	clientID = strings.TrimSpace(clientID)
	baseURL := MCPBaseURLForLoginRegion(p.loginRegion())
	url := baseURL + MCPOAuthTokenPath
	body := map[string]string{
		"clientId":  clientID,
		"authCode":  code,
		"grantType": "authorization_code",
	}
	if sameHTTPSOrigin(baseURL, config.Active().MCPBaseURL) {
		if secret := explicitClientSecret(clientID); secret != "" {
			body["clientSecret"] = secret
		}
	}
	resp, err := p.postJSON(ctx, url, body)
	if err != nil {
		return nil, err
	}
	data, err := p.parseMCPTokenResponse(resp)
	if err != nil {
		return nil, err
	}
	// Snapshot credentials used for this token (for refresh)
	data.ClientID = clientID
	data.Source = "mcp"
	if origin := directAPIOrigin(baseURL); origin != "" {
		data.MCPBaseURL = origin
	}
	p.applyLoginRegionToToken(data)
	// MCP mode doesn't need to save clientSecret (server-side managed)
	return data, nil
}

func (p *OAuthProvider) refreshWithRefreshToken(ctx context.Context, data *TokenData) (*TokenData, error) {
	if data.isOIDCSession() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := validateOIDCRefreshBinding(data); err != nil {
			return nil, err
		}
	}
	// Use stored Source to determine refresh path (not current runtime state)
	// This ensures refresh works even if environment variables changed since login
	if data.Source == "mcp" {
		p.useTokenLoginRegion(data)
		return p.refreshViaMCP(ctx, data)
	}
	p.useTokenLoginRegion(data)

	// Direct mode: use stored clientId and load saved clientSecret
	clientID := data.ClientID
	if clientID == "" {
		// Fallback for legacy tokens without stored clientId
		clientID = ClientID()
	}
	clientSecret, secretErr := LoadClientSecretStrict(clientID)
	if secretErr != nil {
		return nil, fmt.Errorf("无法刷新 token: Client Secret 存储冲突或不可读，请重新登录: %w", secretErr)
	}
	refreshURL, refreshErr := directSessionRefreshURL(data, p.loginRegion())
	if refreshErr != nil {
		return nil, refreshErr
	}
	if clientSecret == "" {
		pair, pairErr := resolveAppCredentialPairWithoutMigration(p.configDir, "", "")
		if pairErr == nil && (clientID == "" || pair.ClientID == clientID) {
			clientID = pair.ClientID
			clientSecret = pair.ClientSecret
		}
	}
	if clientSecret == "" && config.DeploymentFileSelected() && sameHTTPSOrigin(refreshURL, config.Active().APIBaseURL) {
		if pair, pairErr := deploymentCredentialPair(); pairErr == nil && pair != nil && (clientID == "" || pair.ClientID == clientID) {
			clientID = pair.ClientID
			clientSecret = pair.ClientSecret
		}
	}
	if clientSecret != "" {
		// Complete an app.json-aware historical-slot migration when this token's
		// client ID is also the active custom application. Never replace the
		// credential already selected for this token with stale app.json data.
		if pair, pairErr := resolveAppConfigCredentialPair(p.configDir, false); pairErr == nil &&
			pair.ClientID == clientID && pair.ClientSecret == clientSecret {
			_, _ = ResolveAppConfigCredentialPair(p.configDir)
		}
	}

	if clientID == "" || clientSecret == "" || strings.HasPrefix(clientSecret, "<") {
		return nil, fmt.Errorf("无法刷新 token: 缺少 clientId 或 clientSecret，请重新登录")
	}

	body := map[string]string{
		"clientId":     clientID,
		"clientSecret": clientSecret,
		"refreshToken": data.RefreshToken,
		"grantType":    "refresh_token",
	}
	resp, err := p.postJSON(ctx, refreshURL, body)
	if err != nil {
		return nil, err
	}
	updated, err := p.parseTokenResponse(resp)
	if err != nil {
		return nil, err
	}
	// Preserve original credentials info
	updated.ClientID = data.ClientID
	updated.Source = data.Source
	updated.APIBaseURL = directAPIOrigin(refreshURL)
	updated.LoginRegion = data.LoginRegion
	updated.PersistentCode = data.PersistentCode
	updated.CorpID = data.CorpID
	updated.UserID = data.UserID
	updated.UserName = data.UserName
	updated.RepairOrganizationMirror = data.RepairOrganizationMirror
	if updated.CorpName == "" {
		updated.CorpName = data.CorpName
	}

	// Refresh runs under lockedRefresh's dual-layer lock; use the lock-free
	// saver to avoid re-acquiring the non-reentrant lock (deadlock).
	if err := oauthSaveTokenLocked(p.configDir, updated); err != nil {
		return nil, fmt.Errorf("保存刷新后的 token 失败（旧 refresh_token 已失效，请重新登录）: %w", err)
	}
	return updated, nil
}

// refreshViaMCP refreshes token via MCP proxy.
func (p *OAuthProvider) refreshViaMCP(ctx context.Context, data *TokenData) (*TokenData, error) {
	oidcSession := data.isOIDCSession()
	// Use stored clientId from token data
	clientID := data.ClientID
	if clientID == "" && !oidcSession {
		// Fallback for legacy tokens
		clientID = ClientID()
	}

	if clientID == "" {
		return nil, fmt.Errorf("无法刷新 token: 缺少 clientId，请重新登录")
	}

	baseURL := mcpSessionBaseURL(data, p.loginRegion(), oidcSession)
	url := baseURL + MCPRefreshTokenPath
	body := map[string]string{
		"clientId":     clientID,
		"refreshToken": data.RefreshToken,
		"grantType":    "refresh_token",
	}
	if oidcSession {
		// Only the session binding may add a secret. A deployment that happens
		// to reuse this client ID must not attach its secret to another Portal.
		if data.MCPClientSecretRequired {
			secret, err := LoadClientSecretStrict(clientID)
			if err != nil || strings.TrimSpace(secret) == "" {
				return nil, fmt.Errorf("cannot load the saved OIDC application secret; log in again")
			}
			body["clientSecret"] = secret
		}
	} else if sameHTTPSOrigin(baseURL, config.Active().MCPBaseURL) {
		if secret := explicitClientSecret(clientID); secret != "" {
			body["clientSecret"] = secret
		}
	}
	var resp []byte
	var err error
	if oidcSession {
		// A redirect must never forward the saved application secret. Preserve
		// HTTP status for refresh retry classification without exposing bodies.
		var status int
		status, resp, err = oidcJSONRequest(ctx, p.httpClient, url, body, "")
		if status != 0 && status != http.StatusOK {
			err = &HTTPStatusError{StatusCode: status}
		}
	} else {
		resp, err = p.postJSON(ctx, url, body)
	}
	if err != nil {
		return nil, err
	}
	updated, err := p.parseMCPTokenResponse(resp)
	if err != nil {
		if oidcSession {
			var exchangeErr *MCPTokenExchangeError
			if ctx.Err() == nil && errors.As(err, &exchangeErr) && exchangeErr.requiresReauthorization() {
				// Retain only the reviewed rejection code for error classification.
				// Never keep the server's message or original error in the chain.
				return nil, dwserrors.NewAuth("DWS refresh token was rejected", dwserrors.WithCause(&MCPTokenExchangeError{
					Code: legacyMCPRefreshRejectedCode, Message: "refresh credential rejected",
				}))
			}
			return nil, oidcSafeError(ctx, err, "DWS refresh returned an invalid token response")
		}
		return nil, err
	}
	// Preserve original credentials info
	updated.ClientID = data.ClientID
	updated.Source = data.Source
	updated.MCPBaseURL = data.MCPBaseURL
	updated.MCPClientSecretRequired = data.MCPClientSecretRequired
	updated.OIDCProvider = data.OIDCProvider
	updated.LoginRegion = data.LoginRegion
	updated.PersistentCode = data.PersistentCode
	updated.CorpID = data.CorpID
	updated.UserID = data.UserID
	updated.UserName = data.UserName
	updated.RepairOrganizationMirror = data.RepairOrganizationMirror
	if updated.CorpName == "" {
		updated.CorpName = data.CorpName
	}

	// Refresh runs under lockedRefresh's dual-layer lock; use the lock-free
	// saver to avoid re-acquiring the non-reentrant lock (deadlock).
	if err := oauthSaveTokenLocked(p.configDir, updated); err != nil {
		return nil, fmt.Errorf("保存刷新后的 token 失败（旧 refresh_token 已失效，请重新登录）: %w", err)
	}
	return updated, nil
}

func (p *OAuthProvider) postJSON(ctx context.Context, endpoint string, body any) ([]byte, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("marshaling request: %w", err)
	}
	req, err := oauthNewRequest(ctx, http.MethodPost, endpoint, bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	applyEditionEnterpriseCredentialHeaders(req)

	client := p.httpClient
	if client == nil {
		client = oauthHTTPClient
	}
	resp, err := netpolicy.Do(client, req)
	if err != nil {
		return nil, fmt.Errorf("sending request: %w", err)
	}
	defer resp.Body.Close()

	data, readErr := io.ReadAll(io.LimitReader(resp.Body, config.MaxResponseBodySize))
	if resp.StatusCode != http.StatusOK {
		// Preserve structured HTTP status semantics even when the response
		// body is truncated. The body is diagnostic-only here, so read it
		// best-effort and classify retryability from the status code.
		if readErr != nil {
			data = nil
		}
		return nil, &HTTPStatusError{
			StatusCode:   resp.StatusCode,
			responseBody: truncateBody(data, 200),
		}
	}
	if readErr != nil {
		return nil, fmt.Errorf("reading response: %w", readErr)
	}
	return data, nil
}

func (p *OAuthProvider) parseTokenResponse(body []byte) (*TokenData, error) {
	var resp struct {
		AccessToken    string `json:"accessToken"`
		RefreshToken   string `json:"refreshToken"`
		PersistentCode string `json:"persistentCode"`
		ExpiresIn      int64  `json:"expiresIn"`
		CorpID         string `json:"corpId"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("parsing token response: %w", err)
	}
	if resp.AccessToken == "" {
		return nil, fmt.Errorf("token response missing accessToken")
	}

	now := time.Now()
	expiresIn := resp.ExpiresIn
	if expiresIn <= 0 {
		// 默认 2 小时有效期（钉钉 access_token 标准有效期）
		expiresIn = config.DefaultAccessTokenExpiry
	}
	data := &TokenData{
		AccessToken:  resp.AccessToken,
		RefreshToken: resp.RefreshToken,
		ExpiresAt:    now.Add(time.Duration(expiresIn) * time.Second),
		RefreshExpAt: now.Add(config.DefaultRefreshTokenLifetime),
		CorpID:       resp.CorpID,
	}
	if resp.PersistentCode != "" {
		data.PersistentCode = resp.PersistentCode
	}
	return data, nil
}

const legacyMCPRefreshRejectedCode = "invalidParameter.authCode.notFound"

// MCPTokenExchangeError preserves the backend business code so refresh callers
// can distinguish a legacy credential that requires a new authorization from
// transient transport failures.
type MCPTokenExchangeError struct {
	Code    string
	Message string
}

func (e *MCPTokenExchangeError) Error() string {
	return fmt.Sprintf("MCP token exchange failed: %s - %s", e.Code, e.Message)
}

func (e *MCPTokenExchangeError) requiresReauthorization() bool {
	return strings.TrimSpace(e.Code) == legacyMCPRefreshRejectedCode
}

// parseMCPTokenResponse parses token response from MCP proxy.
// MCP OAuth response format: {"accessToken": "...", "refreshToken": "...", "expiresIn": 7200, "corpId": "...", "corpName": "..."}
func (p *OAuthProvider) parseMCPTokenResponse(body []byte) (*TokenData, error) {
	var resp struct {
		AccessToken    string `json:"accessToken"`
		RefreshToken   string `json:"refreshToken"`
		PersistentCode string `json:"persistentCode"`
		ExpiresIn      int64  `json:"expiresIn"`
		CorpID         string `json:"corpId"`
		CorpName       string `json:"corpName"`
		CorpNameSnake  string `json:"corp_name"`
		OrgName        string `json:"orgName"`
		UserID         string `json:"userId"`
		UserName       string `json:"userName"`
		// Error fields (when request fails)
		ErrorCode string `json:"errorCode,omitempty"`
		ErrorMsg  string `json:"errorMsg,omitempty"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("parsing MCP token response: %w (body: %s)", err, string(body))
	}
	// Check for error response
	if resp.ErrorCode != "" || resp.ErrorMsg != "" {
		return nil, &MCPTokenExchangeError{Code: resp.ErrorCode, Message: resp.ErrorMsg}
	}
	if resp.AccessToken == "" {
		return nil, fmt.Errorf("MCP token response missing accessToken (body: %s)", string(body))
	}

	now := time.Now()
	expiresIn := resp.ExpiresIn
	if expiresIn <= 0 {
		expiresIn = config.DefaultAccessTokenExpiry
	}
	data := &TokenData{
		AccessToken:  resp.AccessToken,
		RefreshToken: resp.RefreshToken,
		ExpiresAt:    now.Add(time.Duration(expiresIn) * time.Second),
		RefreshExpAt: now.Add(config.DefaultRefreshTokenLifetime),
		CorpID:       resp.CorpID,
		CorpName:     firstNonEmpty(resp.CorpName, resp.CorpNameSnake, resp.OrgName),
		UserID:       resp.UserID,
		UserName:     resp.UserName,
	}
	if resp.PersistentCode != "" {
		data.PersistentCode = resp.PersistentCode
	}
	return data, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func buildAuthURL(clientID, redirectURI, targetCorpID string) string {
	return buildAuthURLForRegion(clientID, redirectURI, targetCorpID, LoginRegionDefault)
}

func buildAuthURLForRegion(clientID, redirectURI, targetCorpID string, region LoginRegion) string {
	params := url.Values{
		"client_id":     {clientID},
		"redirect_uri":  {redirectURI},
		"response_type": {"code"},
		"scope":         {DefaultScopes},
		"prompt":        {"consent"},
	}
	if targetCorpID = strings.TrimSpace(targetCorpID); targetCorpID != "" {
		params.Set("corpId", targetCorpID)
	}
	return AuthorizeURLForLoginRegion(region) + "?" + params.Encode()
}

const successHTMLTemplate = `<!doctype html>
<html lang="__LANG__">
  <head>
    <meta charset="utf-8" />
    <title>__TITLE__</title>
    <style>
      body {
        font-family:
          -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto,
          "Helvetica Neue", Arial, sans-serif;
        display: flex;
        justify-content: center;
        align-items: center;
        min-height: 100vh;
        margin: 0;
        background: #f5f5f5;
        padding: 20px;
      }
      .card {
        height: 600px;
        width: 480px;
        border-radius: 16px;
        background: #ffffff;
        box-sizing: border-box;
        border: 1px solid #f2f2f6;
        box-shadow: 0px 2px 4px 0px rgba(0, 0, 0, 0.12);
        padding: 32px 24px 24px;
        text-align: center;
        display: flex;
        justify-content: center;
        align-items: center;
        flex-direction: column;
      }
      .lock-icon {
        width: 120px;
        height: 120px;
        margin: 0 auto;
        object-fit: contain;
        display: block;
      }
      h1 {
        margin: 8px 0 0;
        font-family:
          "PingFang SC",
          -apple-system,
          BlinkMacSystemFont,
          "Segoe UI",
          Roboto,
          "Helvetica Neue",
          Arial,
          sans-serif;
        font-size: 18px;
        font-weight: 600;
        line-height: 44px;
        text-align: center;
        letter-spacing: normal;
        color: #181c1f;
      }
      p {
        margin: 0;
        font-family:
          "PingFang SC",
          -apple-system,
          BlinkMacSystemFont,
          "Segoe UI",
          Roboto,
          "Helvetica Neue",
          Arial,
          sans-serif;
        font-size: 14px;
        font-weight: normal;
        line-height: 21px;
        text-align: center;
        letter-spacing: normal;
        color: rgba(24, 28, 31, 0.6);
      }
    </style>
  </head>
  <body>
    <div class="card">
      <img
        class="lock-icon"
        src="https://img.alicdn.com/imgextra/i4/O1CN01fS3xxz1vbzZSGjbe0_!!6000000006192-2-tps-480-480.png"
        alt="lock icon"
      />
      <h1>__HEADING__</h1>
      <p>__MESSAGE__</p>
    </div>
  </body>
</html>`

const applyPendingHTML = `<!doctype html>
<html lang="zh-CN">
  <head>
    <meta charset="utf-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1" />
    <title>钉钉 CLI</title>
    <style>
      body {
        font-family:
          -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto,
          "Helvetica Neue", Arial, sans-serif;
        display: flex;
        justify-content: center;
        align-items: center;
        min-height: 100vh;
        margin: 0;
        background: #f5f5f5;
        padding: 20px;
      }
      .card {
        height: 600px;
        width: 480px;
        border-radius: 16px;
        background: #ffffff;
        box-sizing: border-box;
        border: 1px solid #f2f2f6;
        box-shadow: 0px 2px 4px 0px rgba(0, 0, 0, 0.12);
        padding: 32px 24px 24px;
        text-align: center;
        display: flex;
        justify-content: center;
        align-items: center;
        flex-direction: column;
      }
      .lock-icon {
        width: 120px;
        height: 120px;
        margin: 0 auto;
        object-fit: contain;
        display: block;
      }
      h1 {
        margin: 8px 0 0;
        font-family:
          "PingFang SC",
          -apple-system,
          BlinkMacSystemFont,
          "Segoe UI",
          Roboto,
          "Helvetica Neue",
          Arial,
          sans-serif;
        font-size: 18px;
        font-weight: 600;
        line-height: 44px;
        text-align: center;
        letter-spacing: normal;
        color: #181c1f;
      }
      p {
        margin: 0;
        font-family:
          "PingFang SC",
          -apple-system,
          BlinkMacSystemFont,
          "Segoe UI",
          Roboto,
          "Helvetica Neue",
          Arial,
          sans-serif;
        font-size: 14px;
        font-weight: normal;
        line-height: 21px;
        text-align: center;
        letter-spacing: normal;
        color: rgba(24, 28, 31, 0.6);
      }
    </style>
  </head>
  <body>
    <div class="card">
      <img
        class="lock-icon"
        src="https://img.alicdn.com/imgextra/i4/O1CN01fS3xxz1vbzZSGjbe0_!!6000000006192-2-tps-480-480.png"
        alt="lock icon"
      />
      <h1>访问权限申请中</h1>
      <p>
        已向管理员发送权限申请，正在等待审核<br />
        审核通过后，将在工作通知中提示
      </p>
    </div>
    <script>
      const POLL_MAX_MS = 10 * 60 * 1000; // 10 minutes, aligned with server-side oauthApprovalTimeout
      const pollStart = Date.now();
      let pollTimer = null;

      async function checkAuthStatus() {
        try {
          const res = await fetch("/api/cliAuthEnabled");
          const data = await res.json();
          if (data.success && data.result && data.result.cliAuthEnabled) {
            if (pollTimer) clearInterval(pollTimer);
            location.href = "/success";
            return;
          }
        } catch (e) {
          console.error("Poll error", e);
        }
        if (Date.now() - pollStart >= POLL_MAX_MS) {
          if (pollTimer) clearInterval(pollTimer);
          document.querySelector(".card p").innerHTML =
            "审核超时，请关闭页面后重新登录";
        }
      }

      pollTimer = setInterval(checkAuthStatus, 5000);
      checkAuthStatus();
    </script>
  </body>
</html>`

func renderSuccessHTML() string {
	return strings.NewReplacer(
		"__LANG__", html.EscapeString(i18n.Lang()),
		"__TITLE__", html.EscapeString(i18n.T("钉钉 CLI")),
		"__HEADING__", html.EscapeString(i18n.T("授权成功")),
		"__MESSAGE__", html.EscapeString(i18n.T("请返回终端继续操作。此页面可以关闭。")),
	).Replace(successHTMLTemplate)
}

const notEnabledHTML = `<!doctype html>
<html lang="zh-CN">
  <head>
    <meta charset="utf-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1" />
    <title>钉钉 CLI</title>
    <style>
      * {
        margin: 0;
        padding: 0;
        box-sizing: border-box;
      }
      body {
        font-family:
          -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto,
          "Helvetica Neue", Arial, sans-serif;
        display: flex;
        justify-content: center;
        align-items: center;
        min-height: 100vh;
        background: #fff;
        padding: 20px;
      }
      .container {
        text-align: center;
        width: 100%;
        max-width: 400px;
        border-radius: 16px;
        background: #ffffff;
        border: 1px solid #f2f2f6;
        box-shadow: 0 2px 4px 0 rgba(0, 0, 0, 0.12);
        padding: 32px 24px 24px;
      }
      .lock-icon {
        width: 120px;
        height: 120px;
        margin: 0 auto;
        object-fit: contain;
        display: block;
      }
      h1 {
        font-family:
          "PingFang SC",
          -apple-system,
          BlinkMacSystemFont,
          "Segoe UI",
          Roboto,
          "Helvetica Neue",
          Arial,
          sans-serif;
        font-size: 18px;
        font-weight: 600;
        line-height: 44px;
        text-align: center;
        color: #181c1f;
      }
      p {
        font-family:
          "PingFang SC",
          -apple-system,
          BlinkMacSystemFont,
          "Segoe UI",
          Roboto,
          "Helvetica Neue",
          Arial,
          sans-serif;
        font-size: 14px;
        font-weight: 400;
        line-height: 21px;
        text-align: center;
        color: rgba(24, 28, 31, 0.6);
        margin-bottom: 24px;
      }
      .form-group {
        text-align: left;
        margin-bottom: 24px;
      }
      .form-label {
        font-family:
          "PingFang SC",
          -apple-system,
          BlinkMacSystemFont,
          "Segoe UI",
          Roboto,
          "Helvetica Neue",
          Arial,
          sans-serif;
        font-size: 14px;
        font-weight: 400;
        line-height: 14px;
        color: rgba(24, 28, 31, 0.6);
        margin-top: 38px;
        margin-bottom: 8px;
        display: block;
      }
      .select-wrapper {
        position: relative;
      }
      .custom-select-trigger {
        width: 100%;
        height: 40px;
        display: flex;
        align-items: center;
        justify-content: space-between;
        padding: 0 16px;
        gap: 12px;
        border-radius: 8px;
        background: #ffffff;
        border: 1px solid rgba(126, 134, 142, 0.24);
        cursor: pointer;
        color: #181c1f;
        text-align: left;
      }
      .custom-select-text {
        flex: 1;
        font-size: 14px;
        line-height: 24px;
        color: rgba(24, 28, 31, 0.48);
      }
      .custom-select.has-value .custom-select-text {
        color: #181c1f;
      }
      .custom-select-arrow {
        width: 16px;
        height: 16px;
        flex-shrink: 0;
        background-image: url("https://img.alicdn.com/imgextra/i1/O1CN01MzGSB21oZ3iyQ8H5e_!!6000000005238-55-tps-16-16.svg");
        background-repeat: no-repeat;
        background-size: 16px 16px;
        background-position: center;
        opacity: 0.5;
      }
      .custom-select-menu {
        position: absolute;
        left: 0;
        right: 0;
        top: calc(100% + 8px);
        background: #ffffff;
        border-radius: 10px;
        padding: 8px 12px;
        list-style: none;
        margin: 0;
        box-shadow: 0 6px 18px rgba(0, 0, 0, 0.12);
        display: none;
        z-index: 20;
      }
      .custom-select.open .custom-select-menu {
        display: block;
      }
      .custom-select-option {
        width: 100%;
        height: 40px;
        border: none;
        background: transparent;
        text-align: left;
        padding: 8px 12px;
        border-radius: 8px;
        font-size: 14px;
        line-height: 24px;
        color: #181c1f;
        cursor: pointer;
      }
      .custom-select-option:hover {
        background: rgba(126, 134, 142, 0.16);
      }
      .custom-select-option.is-active {
        background: #e8eaee;
      }
      .btn {
        width: 100%;
        height: 40px;
        border-radius: 1000px;
        background: #0066ff;
        border: none;
        cursor: pointer;
        font-family:
          "PingFang SC",
          -apple-system,
          BlinkMacSystemFont,
          "Segoe UI",
          Roboto,
          "Helvetica Neue",
          Arial,
          sans-serif;
        font-size: 16px;
        font-weight: 500;
        line-height: 24px;
        color: #ffffff;
      }
      .btn:hover {
        background: #0b6cff;
      }
      .btn:disabled {
        background: #d9d9d9;
        cursor: not-allowed;
      }
      .link {
        color: #1890ff;
        font-size: 14px;
        text-decoration: none;
        margin-top: 16px;
        display: inline-block;
      }
      .error-msg {
        color: #ff4d4f;
        font-size: 14px;
        margin-top: 8px;
        display: none;
      }
      .loading {
        display: inline-block;
        width: 16px;
        height: 16px;
        border: 2px solid #fff;
        border-top-color: transparent;
        border-radius: 50%;
        animation: spin 0.8s linear infinite;
        margin-right: 8px;
        vertical-align: middle;
      }
      @keyframes spin {
        to {
          transform: rotate(360deg);
        }
      }
    </style>
  </head>
  <body>
    <div class="container">
      <img
        class="lock-icon"
        src="https://img.alicdn.com/imgextra/i4/O1CN01fS3xxz1vbzZSGjbe0_!!6000000006192-2-tps-480-480.png"
        alt="lock icon"
      />
      <h1>您暂无 CLI 数据访问权限</h1>
      <p>
        当前组织未授权您通过 CLI 访问个人数据。<br />如需使用，请提交开通申请。
      </p>

      <div class="form-group">
        <label class="form-label">选择审批人</label>
        <div class="select-wrapper">
          <div class="custom-select" id="adminSelect">
            <button
              type="button"
              class="custom-select-trigger"
              aria-haspopup="listbox"
              aria-expanded="false"
            >
              <span class="custom-select-text">加载中...</span>
              <span class="custom-select-arrow"></span>
            </button>
            <ul class="custom-select-menu" role="listbox" id="adminMenu"></ul>
            <input type="hidden" name="adminStaffId" value="" />
          </div>
        </div>
        <div id="errorMsg" class="error-msg"></div>
      </div>

      <button id="applyBtn" class="btn" disabled>立即申请</button>
      <a id="backLink" class="link" href="#">返回选择其他组织</a>
    </div>

    <script>
      const adminSelect = document.getElementById("adminSelect");
      const trigger = adminSelect.querySelector(".custom-select-trigger");
      const text = adminSelect.querySelector(".custom-select-text");
      const menu = document.getElementById("adminMenu");
      const hiddenInput = adminSelect.querySelector('input[name="adminStaffId"]');
      const btn = document.getElementById("applyBtn");
      const errorMsg = document.getElementById("errorMsg");
      const backLink = document.getElementById("backLink");

      let admins = [];
      let clientId = "";
      let applySent = false;
      let selectedAdminId = "";
      let applying = false;

      function closeMenu() {
        adminSelect.classList.remove("open");
        trigger.setAttribute("aria-expanded", "false");
      }

      function openMenu() {
        adminSelect.classList.add("open");
        trigger.setAttribute("aria-expanded", "true");
      }

      function showError(msg) {
        errorMsg.textContent = msg;
        errorMsg.style.display = "block";
      }

      function hideError() {
        errorMsg.style.display = "none";
      }

      function setSelected(staffId, name) {
        hiddenInput.value = staffId || "";
        text.textContent = name || "请选择";
        if (staffId) {
          adminSelect.classList.add("has-value");
        } else {
          adminSelect.classList.remove("has-value");
        }
        btn.disabled = !staffId;
      }

      function renderAdminOptions(list) {
        menu.innerHTML = "";
        list.forEach(function (admin) {
          const li = document.createElement("li");
          const option = document.createElement("button");
          option.type = "button";
          option.className = "custom-select-option";
          option.setAttribute("data-value", admin.staffId);
          option.textContent = admin.name;

          if (selectedAdminId && admin.staffId === selectedAdminId) {
            option.classList.add("is-active");
          }

          option.addEventListener("click", function () {
            selectedAdminId = admin.staffId;
            const all = menu.querySelectorAll(".custom-select-option");
            all.forEach(function (item) {
              item.classList.remove("is-active");
            });
            option.classList.add("is-active");
            setSelected(admin.staffId, admin.name);
            closeMenu();
            hideError();
          });

          li.appendChild(option);
          menu.appendChild(li);
        });
      }

      async function loadAdmins() {
        try {
          const res = await fetch("/api/superAdmin");
          const data = await res.json();
          if (data.success && data.result && data.result.length > 0) {
            admins = data.result;
            renderAdminOptions(admins);

            if (selectedAdminId) {
              const selected = admins.find(function (a) {
                return a.staffId === selectedAdminId;
              });
              if (selected) {
                setSelected(selected.staffId, selected.name);
              } else {
                setSelected("", "请选择");
              }
            } else {
              setSelected("", "请选择");
            }
          } else {
            setSelected("", "暂无可选管理员");
            trigger.disabled = true;
            showError((data && data.errorMsg) || "获取管理员列表失败");
          }
        } catch (e) {
          setSelected("", "加载失败");
          trigger.disabled = true;
          showError("网络错误，请重试");
        }
      }

      async function init() {
        try {
          const statusRes = await fetch("/api/status");
          const status = await statusRes.json();
          clientId = status.clientId || "";
          applySent = status.applySent || false;
          selectedAdminId = status.selectedAdminId || "";
          const authorizeUrl = status.authorizeUrl || "";

          if (authorizeUrl) {
            backLink.href = authorizeUrl;
          }

          // The apply request is either already sent or the server knows
          // about one (hasDwsApply); both cases land on the dedicated
          // approval-pending page.
          if (applySent || status.hasDwsApply) {
            location.href = "/applyPending";
            return;
          }
        } catch (e) {
          console.error("Failed to load status", e);
        }

        await loadAdmins();
      }

      trigger.addEventListener("click", function () {
        if (trigger.disabled) return;
        if (adminSelect.classList.contains("open")) {
          closeMenu();
        } else {
          openMenu();
        }
      });

      document.addEventListener("click", function (event) {
        if (!adminSelect.contains(event.target)) {
          closeMenu();
        }
      });

      btn.onclick = async function () {
        const value = hiddenInput.value;
        if (!value || applying) return;

        applying = true;
        btn.disabled = true;
        btn.innerHTML = '<span class="loading"></span>申请中...';
        hideError();
        try {
          const res = await fetch(
            "/api/sendApply?adminStaffId=" + encodeURIComponent(value)
          );
          const data = await res.json();
          if (data.success && data.result) {
            applying = false;
            location.href = "/applyPending";
          } else if (
            data.errorCode && data.errorCode === "DWS_USE_APPLY_DUPLICATE"
          ) {
            // The server reports an existing application (e.g. a retried
            // request landed after the client already gave up). That is
            // the goal state: land on the pending page instead of
            // treating it as a retryable failure.
            applying = false;
            location.href = "/applyPending";
          } else {
            showError(data.errorMsg || "申请失败，请重试");
            applying = false;
            btn.disabled = false;
            btn.textContent = "立即申请";
          }
        } catch (e) {
          showError("网络错误，请重试");
          applying = false;
          btn.disabled = false;
          btn.textContent = "立即申请";
        }
      };

      init();
    </script>
  </body>
</html>`

const accessDeniedHTML = `<!doctype html>
<html lang="zh-CN">
  <head>
    <meta charset="utf-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1" />
    <title>钉钉 CLI</title>
    <style>
      body {
        font-family:
          -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto,
          "Helvetica Neue", Arial, sans-serif;
        display: flex;
        justify-content: center;
        align-items: center;
        min-height: 100vh;
        margin: 0;
        background: #f5f5f5;
        padding: 20px;
      }
      .card {
        height: 600px;
        width: 480px;
        border-radius: 16px;
        background: #ffffff;
        box-sizing: border-box;
        border: 1px solid #f2f2f6;
        box-shadow: 0px 2px 4px 0px rgba(0, 0, 0, 0.12);
        padding: 32px 24px 24px;
        text-align: center;
        display: flex;
        justify-content: center;
        align-items: center;
        flex-direction: column;
      }
      .lock-icon {
        width: 120px;
        height: 120px;
        margin: 0 auto;
        object-fit: contain;
        display: block;
      }
      h1 {
        margin: 8px 0 0;
        font-family:
          "PingFang SC",
          -apple-system,
          BlinkMacSystemFont,
          "Segoe UI",
          Roboto,
          "Helvetica Neue",
          Arial,
          sans-serif;
        font-size: 18px;
        font-weight: 600;
        line-height: 44px;
        text-align: center;
        letter-spacing: normal;
        color: #181c1f;
      }
      p {
        margin: 0;
        font-family:
          "PingFang SC",
          -apple-system,
          BlinkMacSystemFont,
          "Segoe UI",
          Roboto,
          "Helvetica Neue",
          Arial,
          sans-serif;
        font-size: 14px;
        font-weight: normal;
        line-height: 21px;
        text-align: center;
        letter-spacing: normal;
        color: rgba(24, 28, 31, 0.6);
      }
    </style>
  </head>
  <body>
    <div class="card">
      <img
        class="lock-icon"
        src="https://img.alicdn.com/imgextra/i4/O1CN01fS3xxz1vbzZSGjbe0_!!6000000006192-2-tps-480-480.png"
        alt="lock icon"
      />
      <h1>该组织尚未开启CLI数据访问权限</h1>
      <p>你所在组织的管理员尚未开启<br />「允许成员通过CLI访问其个人数据」的权限。此页面可以关闭。</p>
    </div>
  </body>
</html>`

const channelDeniedHTML = `<!doctype html>
<html lang="zh-CN">
  <head>
    <meta charset="utf-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1" />
    <title>钉钉 CLI</title>
    <style>
      body {
        font-family:
          -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto,
          "Helvetica Neue", Arial, sans-serif;
        display: flex;
        justify-content: center;
        align-items: center;
        min-height: 100vh;
        margin: 0;
        background: #f5f5f5;
        padding: 20px;
      }
      .card {
        height: 600px;
        width: 480px;
        border-radius: 16px;
        background: #ffffff;
        box-sizing: border-box;
        border: 1px solid #f2f2f6;
        box-shadow: 0px 2px 4px 0px rgba(0, 0, 0, 0.12);
        padding: 32px 24px 24px;
        text-align: center;
        display: flex;
        justify-content: center;
        align-items: center;
        flex-direction: column;
      }
      .lock-icon {
        width: 120px;
        height: 120px;
        margin: 0 auto;
        object-fit: contain;
        display: block;
      }
      h1 {
        margin: 8px 0 0;
        font-family:
          "PingFang SC",
          -apple-system,
          BlinkMacSystemFont,
          "Segoe UI",
          Roboto,
          "Helvetica Neue",
          Arial,
          sans-serif;
        font-size: 18px;
        font-weight: 600;
        line-height: 44px;
        text-align: center;
        letter-spacing: normal;
        color: #181c1f;
      }
      p {
        margin: 0;
        font-family:
          "PingFang SC",
          -apple-system,
          BlinkMacSystemFont,
          "Segoe UI",
          Roboto,
          "Helvetica Neue",
          Arial,
          sans-serif;
        font-size: 14px;
        font-weight: normal;
        line-height: 21px;
        text-align: center;
        letter-spacing: normal;
        color: rgba(24, 28, 31, 0.6);
      }
    </style>
  </head>
  <body>
    <div class="card">
      <img
        class="lock-icon"
        src="https://img.alicdn.com/imgextra/i4/O1CN01fS3xxz1vbzZSGjbe0_!!6000000006192-2-tps-480-480.png"
        alt="lock icon"
      />
      <h1>渠道未授权</h1>
      <p>当前渠道未获得该组织授权，或组织已开启渠道管控。请联系组织管理员开通渠道访问权限，或升级到最新版本的 CLI。此页面可以关闭。</p>
    </div>
  </body>
</html>`

const enterpriseDeniedHTML = `<!doctype html>
<html lang="zh-CN">
  <head>
    <meta charset="utf-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1" />
    <title>钉钉 CLI</title>
    <style>
      body {
        font-family:
          -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto,
          "Helvetica Neue", Arial, sans-serif;
        display: flex;
        justify-content: center;
        align-items: center;
        min-height: 100vh;
        margin: 0;
        background: #f5f5f5;
        padding: 20px;
      }
      .card {
        height: 600px;
        width: 480px;
        border-radius: 16px;
        background: #ffffff;
        box-sizing: border-box;
        border: 1px solid #f2f2f6;
        box-shadow: 0px 2px 4px 0px rgba(0, 0, 0, 0.12);
        padding: 32px 24px 24px;
        text-align: center;
        display: flex;
        justify-content: center;
        align-items: center;
        flex-direction: column;
      }
      .lock-icon {
        width: 120px;
        height: 120px;
        margin: 0 auto;
        object-fit: contain;
        display: block;
      }
      h1 {
        margin: 8px 0 0;
        font-family:
          "PingFang SC",
          -apple-system,
          BlinkMacSystemFont,
          "Segoe UI",
          Roboto,
          "Helvetica Neue",
          Arial,
          sans-serif;
        font-size: 18px;
        font-weight: 600;
        line-height: 44px;
        text-align: center;
        letter-spacing: normal;
        color: #181c1f;
      }
      p {
        margin: 0;
        font-family:
          "PingFang SC",
          -apple-system,
          BlinkMacSystemFont,
          "Segoe UI",
          Roboto,
          "Helvetica Neue",
          Arial,
          sans-serif;
        font-size: 14px;
        font-weight: normal;
        line-height: 21px;
        text-align: center;
        letter-spacing: normal;
        color: rgba(24, 28, 31, 0.6);
      }
    </style>
  </head>
  <body>
    <div class="card">
      <img
        class="lock-icon"
        src="https://img.alicdn.com/imgextra/i4/O1CN01fS3xxz1vbzZSGjbe0_!!6000000006192-2-tps-480-480.png"
        alt="lock icon"
      />
      <h1>企业安全认证未通过</h1>
      <p>__ENTERPRISE_DENIED_MSG__</p>
    </div>
  </body>
</html>`

// defaultEnterpriseDeniedMsg is shown when the server returns no errorMsg.
const defaultEnterpriseDeniedMsg = "本次请求未通过企业安全认证"

// renderEnterpriseDeniedHTML injects the server-provided denial message (falling
// back to the default text) into the enterprise-denied page. The message is
// HTML-escaped before insertion.
func renderEnterpriseDeniedHTML(serverMsg string) string {
	msg := strings.TrimSpace(serverMsg)
	if msg == "" {
		msg = defaultEnterpriseDeniedMsg
	}
	return strings.ReplaceAll(enterpriseDeniedHTML, "__ENTERPRISE_DENIED_MSG__", html.EscapeString(msg)+" 此页面可以关闭。")
}

// CLIAuthStatus represents the response from /cli/cliAuthEnabled API.
type CLIAuthStatus struct {
	Success   bool           `json:"success"`
	ErrorCode string         `json:"errorCode,omitempty"`
	ErrorMsg  string         `json:"errorMsg,omitempty"`
	Result    *CLIAuthResult `json:"result"`
}

// CLIAuthResult holds the business data returned by /cli/cliAuthEnabled.
// The server computes cliAuthEnabled by considering the org switch, userScope,
// and channelScope together; the CLI uses it as-is.
type CLIAuthResult struct {
	CLIAuthEnabled       bool     `json:"cliAuthEnabled"`
	UserScope            string   `json:"userScope,omitempty"`            // "all" | "specified" | "forbidden"
	AllowedUsers         []string `json:"allowedUsers,omitempty"`         // staffId list when userScope="specified"
	ChannelScope         string   `json:"channelScope,omitempty"`         // "all" | "specified"
	AllowedChannels      []string `json:"allowedChannels,omitempty"`      // channelCode list when channelScope="specified"
	ChannelConfigEnabled bool     `json:"channelConfigEnabled,omitempty"` // whether org has any channel restriction configured
	HasDwsApply          bool     `json:"hasDwsApply,omitempty"`          // whether the user has already submitted an apply request on DWS
}

// classifyDenialReason inspects a CLIAuthStatus response and returns a machine-readable
// denial reason string. Returns "" when access is granted.
//
// Priority rationale:
//  1. Explicit org-wide ban (userScope=forbidden) always wins.
//  2. Channel scope is evaluated BEFORE user scope because the CLI has
//     authoritative knowledge of DWS_CHANNEL and can verify membership against
//     allowedChannels. This avoids falsely blaming the user when the real
//     denial cause is a channel mismatch (e.g. user is in allowedUsers but the
//     current channel is not in allowedChannels).
//  3. Only when the channel is unrestricted or matches do we attribute the
//     denial to the user scope.
func classifyDenialReason(status *CLIAuthStatus, currentChannel string) string {
	if status.ErrorCode == "CHANNEL_REQUIRED" {
		return "channel_required"
	}
	if status.ErrorCode == "ENTERPRISE_NOT_AUTHORIZED" {
		return "enterprise_not_authorized"
	}
	if status.ErrorCode == "NO_AUTH" {
		return "no_auth"
	}
	if status.Result == nil || !status.Success {
		return "unknown"
	}
	r := status.Result
	if r.CLIAuthEnabled {
		return ""
	}

	if r.UserScope == "forbidden" {
		return "user_forbidden"
	}

	if r.ChannelScope == "specified" {
		if currentChannel == "" {
			return "channel_required"
		}
		if !slices.Contains(r.AllowedChannels, currentChannel) {
			return "channel_not_allowed"
		}
	}

	if r.UserScope == "specified" {
		return "user_not_allowed"
	}
	return "cli_not_enabled"
}

// SuperAdmin represents a corp super admin.
type SuperAdmin struct {
	StaffID string `json:"staffId"`
	Name    string `json:"name"`
}

// SuperAdminResponse represents the response from /cli/superAdmin API.
type SuperAdminResponse struct {
	Success   bool         `json:"success"`
	ErrorCode string       `json:"errorCode,omitempty"`
	ErrorMsg  string       `json:"errorMsg,omitempty"`
	Result    []SuperAdmin `json:"result"`
}

// SendApplyResponse represents the response from /cli/sendCliAuthApply API.
type SendApplyResponse struct {
	Success   bool   `json:"success"`
	ErrorCode string `json:"errorCode,omitempty"`
	ErrorMsg  string `json:"errorMsg,omitempty"`
	Result    bool   `json:"result"`
}

// isAlreadyAppliedError reports whether a failed send-apply response is
// actually the idempotent "already applied" business result. The retry
// layer resends a request whose first attempt already landed on the
// backend; the follow-up response reports the existing application, which
// is the goal state rather than a retryable failure.
func isAlreadyAppliedError(result *SendApplyResponse) bool {
	if result == nil || result.Success {
		return false
	}
	return strings.ToUpper(strings.TrimSpace(result.ErrorCode)) == "DWS_USE_APPLY_DUPLICATE"
}

// mcpRequestMaxRetries is the maximum number of attempts for MCP API calls
// (e.g. /cli/cliAuthEnabled, /cli/clientId, /cli/superAdmin, /cli/sendCliAuthApply)
// to tolerate transient network errors before propagating the failure.
const mcpRequestMaxRetries = 3

// CheckCLIAuthEnabled checks if CLI authorization is enabled for the current corp.
// It retries up to mcpRequestMaxRetries times on transient errors to avoid
// false negatives caused by momentary network issues.
func (p *OAuthProvider) CheckCLIAuthEnabled(ctx context.Context, accessToken string) (*CLIAuthStatus, error) {
	var lastErr error
	traceID := cliAuthTraceID()
	for attempt := 0; attempt < mcpRequestMaxRetries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-oauthRetryAfter(time.Duration(attempt) * time.Second):
			}
		}
		status, err := p.doCheckCLIAuthEnabledAttempt(ctx, accessToken, attempt+1, traceID)
		if err == nil {
			return status, nil
		}
		lastErr = err
	}
	return nil, fmt.Errorf("check CLI auth status failed after %d attempts: %w", mcpRequestMaxRetries, lastErr)
}

func (p *OAuthProvider) doCheckCLIAuthEnabled(ctx context.Context, accessToken string) (*CLIAuthStatus, error) {
	return p.doCheckCLIAuthEnabledAttempt(ctx, accessToken, 1, cliAuthTraceID())
}

func (p *OAuthProvider) doCheckCLIAuthEnabledAttempt(ctx context.Context, accessToken string, attempt int, traceID string) (*CLIAuthStatus, error) {
	url := MCPBaseURLForLoginRegion(p.loginRegion()) + CLIAuthEnabledPath
	req, err := oauthNewRequest(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("x-user-access-token", accessToken)
	applyCLIAuthTraceHeaders(req, traceID)
	if ch := os.Getenv("DWS_CHANNEL"); ch != "" {
		req.Header.Set("x-dws-channel", ch)
	}
	applyCLIAuthAgentCodeHeader(req)
	applyEditionEnterpriseCredentialHeaders(req)
	slog.Debug("auth.cli_auth_enabled.request",
		"attempt", attempt,
		"url", url,
		"trace_id", traceID,
		"channel", os.Getenv("DWS_CHANNEL"),
	)

	client := p.httpClient
	if client == nil {
		client = oauthHTTPClient
	}
	resp, err := netpolicy.Do(client, req)
	if err != nil {
		slog.Debug("auth.cli_auth_enabled.error",
			"attempt", attempt,
			"url", url,
			"trace_id", traceID,
			"error", err,
		)
		return nil, fmt.Errorf("sending request: %w", err)
	}
	defer resp.Body.Close()
	slog.Debug("auth.cli_auth_enabled.response",
		"attempt", attempt,
		"url", url,
		"status", resp.StatusCode,
		"trace_id", traceID,
		"response_trace_id", cliAuthResponseTraceID(resp.Header),
		"eagleeye_rpc_id", resp.Header.Get("EagleEye-RpcId"),
	)

	data, err := io.ReadAll(io.LimitReader(resp.Body, config.MaxResponseBodySize))
	if err != nil {
		return nil, fmt.Errorf("reading response: %w", err)
	}

	var status CLIAuthStatus
	if err := json.Unmarshal(data, &status); err != nil {
		return nil, fmt.Errorf("parsing response: %w", err)
	}
	return &status, nil
}

func cliAuthTraceID() string {
	if traceID := strings.TrimSpace(os.Getenv("DINGTALK_TRACE_ID")); traceID != "" {
		return traceID
	}
	return strings.ReplaceAll(uuid.NewString(), "-", "")
}

func applyCLIAuthTraceHeaders(req *http.Request, traceID string) {
	if req == nil || traceID == "" {
		return
	}
	req.Header.Set("EagleEye-TraceId", traceID)
	req.Header.Set("X-Dingtalk-Trace-Id", traceID)
}

// applyCLIAuthAgentCodeHeader sets x-dingtalk-dws-agent-code when a driving
// agent host is detected, so CLI auth management endpoints can attribute the
// request to the agent. Only detected values are sent — never synthesized
// (same contract as resolveIdentityHeaders).
//
// Intentionally omits x-dws-agent-instance-id: these endpoints authenticate
// via x-user-access-token and do not participate in PAT grant checks, so the
// per-(machine × agent_code) instance id is not required here.
func applyCLIAuthAgentCodeHeader(req *http.Request) {
	agentCode, _ := DetectAgentCode()
	if agentCode != "" {
		req.Header.Set("x-dingtalk-dws-agent-code", agentCode)
	}
}

func cliAuthResponseTraceID(headers http.Header) string {
	for _, key := range []string{
		"EagleEye-TraceId",
		"X-Trace-Id",
		"X-Request-Id",
		"X-Dingtalk-Trace-Id",
	} {
		if value := strings.TrimSpace(headers.Get(key)); value != "" {
			return value
		}
	}
	return ""
}

// GetSuperAdmins fetches the list of corp super admins.
// It retries up to mcpRequestMaxRetries times on transient errors.
func GetSuperAdmins(ctx context.Context, accessToken string) (*SuperAdminResponse, error) {
	return GetSuperAdminsForLoginRegion(ctx, accessToken, LoginRegionDefault)
}

func GetSuperAdminsForLoginRegion(ctx context.Context, accessToken string, region LoginRegion) (*SuperAdminResponse, error) {
	var lastErr error
	for attempt := 0; attempt < mcpRequestMaxRetries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-oauthRetryAfter(time.Duration(attempt) * time.Second):
			}
		}
		result, err := doGetSuperAdminsForLoginRegion(ctx, accessToken, region)
		if err == nil {
			return result, nil
		}
		lastErr = err
	}
	return nil, fmt.Errorf("get super admins failed after %d attempts: %w", mcpRequestMaxRetries, lastErr)
}

func doGetSuperAdmins(ctx context.Context, accessToken string) (*SuperAdminResponse, error) {
	return doGetSuperAdminsForLoginRegion(ctx, accessToken, LoginRegionDefault)
}

func doGetSuperAdminsForLoginRegion(ctx context.Context, accessToken string, region LoginRegion) (*SuperAdminResponse, error) {
	url := MCPBaseURLForLoginRegion(region) + SuperAdminPath
	req, err := oauthNewRequest(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("x-user-access-token", accessToken)
	applyCLIAuthAgentCodeHeader(req)
	applyEditionEnterpriseCredentialHeaders(req)

	resp, err := netpolicy.Do(oauthHTTPClient, req)
	if err != nil {
		return nil, fmt.Errorf("sending request: %w", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, config.MaxResponseBodySize))
	if err != nil {
		return nil, fmt.Errorf("reading response: %w", err)
	}

	var result SuperAdminResponse
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("parsing response: %w", err)
	}
	return &result, nil
}

// SendCliAuthApply sends a CLI auth apply request to the specified admin.
// It retries up to mcpRequestMaxRetries times on transient errors.
func SendCliAuthApply(ctx context.Context, accessToken, adminStaffID string) (*SendApplyResponse, error) {
	return SendCliAuthApplyForLoginRegion(ctx, accessToken, adminStaffID, LoginRegionDefault)
}

func SendCliAuthApplyForLoginRegion(ctx context.Context, accessToken, adminStaffID string, region LoginRegion) (*SendApplyResponse, error) {
	var lastErr error
	for attempt := 0; attempt < mcpRequestMaxRetries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-oauthRetryAfter(time.Duration(attempt) * time.Second):
			}
		}
		result, err := doSendCliAuthApplyForLoginRegion(ctx, accessToken, adminStaffID, region)
		if err == nil {
			return result, nil
		}
		lastErr = err
	}
	return nil, fmt.Errorf("send CLI auth apply failed after %d attempts: %w", mcpRequestMaxRetries, lastErr)
}

func doSendCliAuthApply(ctx context.Context, accessToken, adminStaffID string) (*SendApplyResponse, error) {
	return doSendCliAuthApplyForLoginRegion(ctx, accessToken, adminStaffID, LoginRegionDefault)
}

func doSendCliAuthApplyForLoginRegion(ctx context.Context, accessToken, adminStaffID string, region LoginRegion) (*SendApplyResponse, error) {
	url := MCPBaseURLForLoginRegion(region) + SendCliAuthApplyPath + "?adminStaffId=" + adminStaffID
	req, err := oauthNewRequest(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("x-user-access-token", accessToken)
	applyCLIAuthAgentCodeHeader(req)
	applyEditionEnterpriseCredentialHeaders(req)

	resp, err := netpolicy.Do(oauthHTTPClient, req)
	if err != nil {
		return nil, fmt.Errorf("sending request: %w", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, config.MaxResponseBodySize))
	if err != nil {
		return nil, fmt.Errorf("reading response: %w", err)
	}

	var result SendApplyResponse
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("parsing response: %w", err)
	}
	return &result, nil
}

// ClientIDResponse represents the response from /cli/clientId API.
type ClientIDResponse struct {
	Success   bool   `json:"success"`
	ErrorCode string `json:"errorCode,omitempty"`
	ErrorMsg  string `json:"errorMsg,omitempty"`
	Result    string `json:"result"`
}

// FetchClientIDFromMCP fetches the CLI client ID from MCP server.
// This is used when no client ID is provided via flags, config, or env vars.
// It retries up to mcpRequestMaxRetries times on transient errors.
func FetchClientIDFromMCP(ctx context.Context) (string, error) {
	return FetchClientIDFromMCPForLoginRegion(ctx, LoginRegionDefault)
}

func FetchClientIDFromMCPForLoginRegion(ctx context.Context, region LoginRegion) (string, error) {
	var lastErr error
	for attempt := 0; attempt < mcpRequestMaxRetries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-oauthRetryAfter(time.Duration(attempt) * time.Second):
			}
		}
		id, err := doFetchClientIDFromMCPForLoginRegion(ctx, region)
		if err == nil {
			return id, nil
		}
		lastErr = err
	}
	return "", fmt.Errorf("fetch client ID failed after %d attempts: %w", mcpRequestMaxRetries, lastErr)
}

func doFetchClientIDFromMCP(ctx context.Context) (string, error) {
	return doFetchClientIDFromMCPForLoginRegion(ctx, LoginRegionDefault)
}

func doFetchClientIDFromMCPForLoginRegion(ctx context.Context, region LoginRegion) (string, error) {
	url := MCPBaseURLForLoginRegion(region) + ClientIDPath
	req, err := oauthNewRequest(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", fmt.Errorf("creating request: %w", err)
	}

	resp, err := netpolicy.Do(oauthHTTPClient, req)
	if err != nil {
		return "", fmt.Errorf("sending request: %w", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, config.MaxResponseBodySize))
	if err != nil {
		return "", fmt.Errorf("reading response: %w", err)
	}

	var result ClientIDResponse
	if err := json.Unmarshal(data, &result); err != nil {
		return "", fmt.Errorf("parsing response: %w", err)
	}
	if !result.Success {
		return "", fmt.Errorf("%s: %s", result.ErrorCode, result.ErrorMsg)
	}
	return result.Result, nil
}
