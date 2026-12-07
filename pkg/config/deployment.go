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

package config

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync/atomic"
)

const (
	// DeploymentFileEnv explicitly selects a deployment file. When unset,
	// the CLI uses the public DingTalk endpoints.
	DeploymentFileEnv = "DWS_DEPLOYMENT_FILE"

	openSourceTrustedDomains = "*.dingtalk.com,*.dingtalk.io"
)

// Deployment is one DingTalk environment. Business code reads Active and does
// not carry environment-specific hosts of its own.
type Deployment struct {
	Comment string `json:"comment,omitempty"`
	Name    string `json:"name"`

	LoginBaseURL      string `json:"login_base_url"`
	APIBaseURL        string `json:"api_base_url"`
	MCPBaseURL        string `json:"mcp_base_url"`
	MCPGatewayBaseURL string `json:"mcp_gateway_base_url,omitempty"`

	TrustedDomains []string `json:"trusted_domains"`

	// ClientID is the OAuth application for this environment. The open-source
	// PAT application injects its secret server-side, so the default
	// deployment leaves both fields empty. A private deployment sets
	// RequireClientSecret and supplies ClientID here; ClientSecret stays out
	// of the committed file and is provided with the client ID at runtime.
	ClientID            string `json:"client_id,omitempty"`
	ClientSecret        string `json:"client_secret,omitempty"`
	RequireClientSecret bool   `json:"require_client_secret,omitempty"`

	// SkillAPIUsesMCP sends skill requests to the deployment MCP portal
	// instead of the public skill host.
	SkillAPIUsesMCP bool `json:"skill_api_uses_mcp,omitempty"`
}

var publicDeployment = Deployment{
	Name:              "dingtalk",
	LoginBaseURL:      "https://login.dingtalk.com",
	APIBaseURL:        "https://api.dingtalk.com",
	MCPBaseURL:        DefaultMCPBaseURL,
	MCPGatewayBaseURL: "https://mcp-gw.dingtalk.com",
	TrustedDomains:    strings.Split(openSourceTrustedDomains, ","),
}

var selectedDeployment atomic.Pointer[Deployment]

// DeploymentFileSelected reports whether InitializeDeployment loaded an explicit file.
func DeploymentFileSelected() bool {
	return selectedDeployment.Load() != nil
}

// SameHTTPSOrigin reports whether both values are the same https host and port.
func SameHTTPSOrigin(left, right string) bool {
	return httpsOriginKey(left) != "" && httpsOriginKey(left) == httpsOriginKey(right)
}

func httpsOriginKey(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !strings.EqualFold(parsed.Scheme, "https") || parsed.Hostname() == "" || parsed.User != nil {
		return ""
	}
	port := parsed.Port()
	if port == "" {
		port = "443"
	}
	return strings.ToLower(parsed.Hostname()) + ":" + port
}

// InitializeDeployment validates and caches the deployment at CLI startup.
func InitializeDeployment() error {
	path, ok := os.LookupEnv(DeploymentFileEnv)
	if !ok {
		selectedDeployment.Store(nil)
		return nil
	}
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("%s %q: deployment file path is empty", DeploymentFileEnv, path)
	}
	deployment, err := LoadDeploymentFile(path)
	if err != nil {
		return fmt.Errorf("%s: %w", DeploymentFileEnv, err)
	}
	selectedDeployment.Store(&deployment)
	return nil
}

// Active returns the cached deployment, with public defaults before initialization.
func Active() Deployment {
	deployment := publicDeployment
	if selected := selectedDeployment.Load(); selected != nil {
		deployment = *selected
	}
	deployment.TrustedDomains = slices.Clone(deployment.TrustedDomains)
	return deployment
}

// LoadDeploymentFile reads and validates a deployment file.
func LoadDeploymentFile(path string) (Deployment, error) {
	info, err := os.Stat(path)
	if err != nil {
		return Deployment{}, fmt.Errorf("read %q: %w", path, err)
	}
	if info.IsDir() {
		return Deployment{}, fmt.Errorf("read %q: is a directory", path)
	}
	if !info.Mode().IsRegular() {
		return Deployment{}, fmt.Errorf("read %q: is not a regular file", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Deployment{}, fmt.Errorf("read %q: %w", path, err)
	}
	var deployment Deployment
	if err := json.Unmarshal(data, &deployment); err != nil {
		return Deployment{}, fmt.Errorf("parse %q: %w", path, err)
	}
	deployment = deployment.normalized()
	if err := deployment.validate(); err != nil {
		return Deployment{}, fmt.Errorf("%q: %w", path, err)
	}
	return deployment, nil
}

func (d Deployment) normalized() Deployment {
	d.Name = strings.TrimSpace(d.Name)
	d.LoginBaseURL = trimBaseURL(d.LoginBaseURL)
	d.APIBaseURL = trimBaseURL(d.APIBaseURL)
	d.MCPBaseURL = trimBaseURL(d.MCPBaseURL)
	d.MCPGatewayBaseURL = trimBaseURL(d.MCPGatewayBaseURL)
	d.ClientID = strings.TrimSpace(d.ClientID)
	d.ClientSecret = strings.TrimSpace(d.ClientSecret)
	domains := make([]string, 0, len(d.TrustedDomains))
	for _, domain := range d.TrustedDomains {
		if domain = strings.TrimSpace(domain); domain != "" {
			domains = append(domains, domain)
		}
	}
	d.TrustedDomains = domains
	return d
}

func (d Deployment) validate() error {
	if d.Name == "" {
		return fmt.Errorf("name is required")
	}
	for _, item := range []struct{ name, raw string }{
		{"login_base_url", d.LoginBaseURL},
		{"api_base_url", d.APIBaseURL},
		{"mcp_base_url", d.MCPBaseURL},
	} {
		if err := validateBaseURL(item.name, item.raw); err != nil {
			return err
		}
	}
	if d.MCPGatewayBaseURL != "" {
		if err := validateBaseURL("mcp_gateway_base_url", d.MCPGatewayBaseURL); err != nil {
			return err
		}
	}
	if len(d.TrustedDomains) == 0 {
		return fmt.Errorf("trusted_domains is required")
	}
	if d.RequireClientSecret && d.ClientID == "" {
		return fmt.Errorf("client_id is required when require_client_secret is true")
	}
	if strings.HasPrefix(d.ClientID, "<") || strings.HasPrefix(d.ClientSecret, "<") {
		return fmt.Errorf("client credentials must not be placeholders")
	}
	return nil
}

func validateBaseURL(name, raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Hostname() == "" {
		return fmt.Errorf("%s must be an absolute https URL", name)
	}
	if !strings.EqualFold(parsed.Scheme, "https") {
		return fmt.Errorf("%s must use https", name)
	}
	if parsed.User != nil {
		return fmt.Errorf("%s must not contain userinfo", name)
	}
	if parsed.ForceQuery || parsed.RawQuery != "" || strings.Contains(raw, "#") {
		return fmt.Errorf("%s must not contain a query or fragment", name)
	}
	if parsed.Path != "" && parsed.Path != "/" {
		return fmt.Errorf("%s must not contain a path", name)
	}
	return nil
}

func trimBaseURL(raw string) string {
	return strings.TrimRight(strings.TrimSpace(raw), "/")
}

// LoginBaseURL is the active login origin, without a trailing slash.
func LoginBaseURL() string {
	return trimBaseURL(Active().LoginBaseURL)
}

// APIBaseURL is the active OpenAPI origin, without a trailing slash.
func APIBaseURL() string {
	return trimBaseURL(Active().APIBaseURL)
}

// APIHost is the hostname of the active OpenAPI origin.
func APIHost() string {
	return deploymentHostname(Active().APIBaseURL)
}

// TrustedDomains is the active HTTPS domain allowlist, comma-separated.
func TrustedDomains() string {
	domains := Active().TrustedDomains
	if len(domains) == 0 {
		return openSourceTrustedDomains
	}
	return strings.Join(domains, ",")
}

// AllowsAPIHost reports whether host is the active deployment's API host.
func AllowsAPIHost(host string) bool {
	apiHost := deploymentHostname(Active().APIBaseURL)
	return apiHost != "" && strings.EqualFold(strings.TrimSpace(host), apiHost)
}

// IsMCPGatewayHost reports whether host is a DingTalk MCP gateway.
// Public gateway hosts stay recognized; a deployment may add its own.
func IsMCPGatewayHost(host string) bool {
	switch strings.ToLower(strings.TrimSpace(host)) {
	case "mcp-gw.dingtalk.com", "pre-mcp-gw.dingtalk.com", "mcp-gw.dingtalk.io", "pre-mcp-gw.dingtalk.io":
		return true
	}
	gatewayHost := deploymentHostname(Active().MCPGatewayBaseURL)
	return gatewayHost != "" && strings.EqualFold(strings.TrimSpace(host), gatewayHost)
}

// GatewayBaseURL maps a portal URL onto its MCP gateway origin.
// The path is preserved. The query and fragment are removed.
func (d Deployment) GatewayBaseURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return strings.TrimRight(raw, "/")
	}
	if SameHTTPSOrigin(raw, d.MCPBaseURL) && d.MCPGatewayBaseURL != "" && !SameHTTPSOrigin(d.MCPBaseURL, d.MCPGatewayBaseURL) {
		gateway, err := url.Parse(d.MCPGatewayBaseURL)
		if err == nil && strings.EqualFold(gateway.Scheme, "https") && gateway.Host != "" {
			parsed.Scheme = gateway.Scheme
			parsed.Host = gateway.Host
			parsed.Path = strings.TrimRight(parsed.Path, "/")
			parsed.RawQuery = ""
			parsed.Fragment = ""
			return strings.TrimRight(parsed.String(), "/")
		}
	}
	host := parsed.Hostname()
	switch {
	case d.rewritesPortal(host):
		host = deploymentHostname(d.MCPGatewayBaseURL)
	case host == "mcp.dingtalk.com":
		host = "mcp-gw.dingtalk.com"
	case strings.HasPrefix(host, "pre-mcp."):
		host = strings.Replace(host, "pre-mcp.", "pre-mcp-gw.", 1)
	case strings.HasPrefix(host, "mcp."):
		host = strings.Replace(host, "mcp.", "mcp-gw.", 1)
	}
	if port := parsed.Port(); port != "" {
		parsed.Host = net.JoinHostPort(host, port)
	} else {
		parsed.Host = host
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return strings.TrimRight(parsed.String(), "/")
}

func (d Deployment) rewritesPortal(host string) bool {
	gatewayHost := deploymentHostname(d.MCPGatewayBaseURL)
	portalHost := deploymentHostname(d.MCPBaseURL)
	if gatewayHost == "" || portalHost == "" || strings.EqualFold(host, gatewayHost) {
		return false
	}
	return host == portalHost
}

// EventPushURL maps an MCP portal onto the app event push endpoint.
// An explicit deployment that uses this portal wins, even when the portal is
// a public production or pre-release host with a private API. Otherwise the
// public production and pre-release portals keep their fixed API hosts.
func EventPushURL(mcpBase string) (string, bool) {
	mcpBase = strings.TrimRight(strings.TrimSpace(mcpBase), "/")
	if deployment := selectedDeployment.Load(); deployment != nil && mcpBase == deployment.MCPBaseURL {
		return deployment.APIBaseURL + "/v1.0/event/user/push", true
	}
	switch mcpBase {
	case DefaultMCPBaseURL:
		return "https://api.dingtalk.com/v1.0/event/user/push", true
	case "https://pre-mcp.dingtalk.com":
		return "https://pre-api.dingtalk.com/v1.0/event/user/push", true
	}
	return "", false
}

func deploymentHostname(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return parsed.Hostname()
}
