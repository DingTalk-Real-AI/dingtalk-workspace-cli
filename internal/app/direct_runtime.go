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

package app

import (
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync"

	authpkg "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/executor"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/mcptypes"
)

var (
	dynamicMu                       sync.RWMutex
	dynamicEndpoints                map[string]string
	dynamicProducts                 map[string]bool
	dynamicAliases                  map[string]string
	dynamicToolEndpoints            map[string]string // tool name → endpoint
	registeredDirectRuntimeProducts map[string]bool
)

var legacyDirectRuntimeAliases = map[string]string{
	"tb":                       "teambition",
	"dingtalk-discovery":       "discovery",
	"dingtalk-oa-plus":         "oa",
	"dingtalk-ai-sincere-hire": "ai-sincere-hire",
}

const (
	xiaodingRunnerProductID = "xiaoding-runner"
	xiaodingRunnerMCPID     = "11231"
	defaultPATProductID     = "pat"
	defaultPATDisplayName   = "行为授权"
	defaultPATServerID      = "abc3c880fb90f04b52d1426aaf093766e5fc9ec38411688cbb74df42a584d374"
	devappProductID         = "devapp"
	devappServerPath        = "/server/op-app"
	deapDevProductID        = "deap-dev"
	deapDevServerPath       = "/server/68e7e41374caa1336dc642bc3dd220de6f1e7077356dc0d4fc128f62d52d7d9b"
	mcpdevProductID         = "mcpdev"
	mcpdevServerPath        = "/server/62445d67b5b7971653fbd0f7c8092ee3b9ca59ce51a15ad0a1e0c0d7aac4ede5"
)

// devappMCPEndpoint resolves the open-platform app-management MCP endpoint
// from the configured gateway base URL, so it follows the active environment
// (production by default, pre when ~/.dws/mcp_url points at the pre gateway).
func devappMCPEndpoint() string {
	return defaultPATGatewayBaseURL() + devappServerPath
}

// deapDevMCPEndpoint resolves the DEAP developer MCP endpoint from the same
// configured gateway base URL used by other built-in direct-runtime products.
func deapDevMCPEndpoint() string {
	return defaultPATGatewayBaseURL() + deapDevServerPath
}

// mcpdevMCPEndpoint resolves the MCP development scaffold endpoint. It follows
// the configured gateway base URL rather than pinning one environment, matching
// devapp; the server path is the same registration on both gateways.
func mcpdevMCPEndpoint() string {
	return defaultPATGatewayBaseURL() + mcpdevServerPath
}

func defaultPATServerDescriptor() mcptypes.ServerDescriptor {
	return mcptypes.ServerDescriptor{
		Key:         defaultPATProductID,
		DisplayName: defaultPATDisplayName,
		Endpoint:    defaultPATMCPEndpoint(),
		CLI: mcptypes.CLIOverlay{
			ID:       defaultPATProductID,
			Command:  defaultPATProductID,
			Prefixes: []string{defaultPATProductID},
		},
	}
}

func defaultPATMCPEndpoint() string {
	return defaultPATGatewayBaseURL() + "/server/" + defaultPATServerID
}

func defaultPATGatewayBaseURL() string {
	raw := strings.TrimSpace(authpkg.GetMCPBaseURL())
	return mcpGatewayBaseURL(raw)
}

func defaultPATGatewayBaseURLForLoginRegion(region authpkg.LoginRegion) string {
	raw := strings.TrimSpace(authpkg.GetMCPBaseURL())
	if override := authpkg.MCPBaseURLOverride(); override != "" {
		raw = override
	} else {
		raw = mcpBaseURLForLoginRegion(raw, region)
	}
	return mcpGatewayBaseURL(raw)
}

func mcpGatewayBaseURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return strings.TrimRight(raw, "/")
	}

	host := parsed.Hostname()
	switch {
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

func mcpBaseURLForLoginRegion(raw string, region authpkg.LoginRegion) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return raw
	}
	host := strings.ToLower(parsed.Hostname())
	fromSuffix, toSuffix := ".dingtalk.io", ".dingtalk.com"
	if region.IsInternational() {
		fromSuffix, toSuffix = toSuffix, fromSuffix
	}
	bareFrom := strings.TrimPrefix(fromSuffix, ".")
	if host != bareFrom && !strings.HasSuffix(host, fromSuffix) {
		return raw
	}
	if host == bareFrom {
		host = strings.TrimPrefix(toSuffix, ".")
	} else {
		host = strings.TrimSuffix(host, fromSuffix) + toSuffix
	}
	if port := parsed.Port(); port != "" {
		parsed.Host = net.JoinHostPort(host, port)
	} else {
		parsed.Host = host
	}
	return parsed.String()
}

// SetDynamicServers injects server data discovered from servers.json.
// All product endpoints are resolved dynamically from this data.
func SetDynamicServers(servers []mcptypes.ServerDescriptor) {
	dynamicMu.Lock()
	defer dynamicMu.Unlock()

	endpoints := make(map[string]string)
	products := make(map[string]bool)
	aliases := make(map[string]string)
	toolEndpoints := make(map[string]string)
	registerDynamicServer(defaultPATServerDescriptor(), endpoints, products, aliases, toolEndpoints, false)
	for _, server := range servers {
		registerDynamicServer(server, endpoints, products, aliases, toolEndpoints, false)
	}
	dynamicEndpoints = endpoints
	dynamicProducts = products
	dynamicAliases = aliases
	dynamicToolEndpoints = toolEndpoints
}

// registerDynamicServer is the shared dynamic-server registration core used by
// SetDynamicServers and AppendDynamicServer. It records the descriptor's
// endpoint under its ID, command name, and aliases, and builds the tool →
// endpoint map from its CLI tools and overrides. With protectCommandKey=true
// (AppendDynamicServer) an already-registered command-key endpoint is never
// overwritten; with false the entry is replaced.
func registerDynamicServer(server mcptypes.ServerDescriptor, endpoints map[string]string, products map[string]bool, aliases map[string]string, toolEndpoints map[string]string, protectCommandKey bool) {
	if server.CLI.Skip {
		return
	}
	id := strings.TrimSpace(server.CLI.ID)
	endpoint := activeDingTalkGatewayEndpoint(server.Endpoint)
	if id != "" && endpoint != "" {
		endpoints[id] = endpoint
		products[id] = true
	}
	cmd := strings.TrimSpace(server.CLI.Command)
	if cmd != "" && cmd != id && endpoint != "" {
		if protectCommandKey {
			if _, exists := endpoints[cmd]; !exists {
				endpoints[cmd] = endpoint
			}
		} else {
			endpoints[cmd] = endpoint
		}
		products[cmd] = true
	}
	for _, alias := range server.CLI.Aliases {
		alias = strings.TrimSpace(alias)
		if alias != "" && endpoint != "" {
			endpoints[alias] = endpoint
			products[alias] = true
			// Build alias → CLI.ID mapping.
			aliases[alias] = id
		}
	}
	// Build tool → endpoint mapping from CLI tools and overrides.
	if endpoint != "" {
		for _, tool := range server.CLI.Tools {
			toolName := strings.TrimSpace(tool.Name)
			if toolName != "" {
				toolEndpoints[toolName] = endpoint
			}
		}
		for toolName, override := range server.CLI.ToolOverrides {
			toolName = strings.TrimSpace(toolName)
			if toolName == "" {
				continue
			}
			// Leaves with serverOverride are routed to a different server's
			// endpoint (e.g. chat's "search_my_robots" → bot). Registering
			// them here would overwrite the real owner's tool → endpoint
			// mapping and send the invocation to the wrong MCP URL.
			if strings.TrimSpace(override.ServerOverride) != "" {
				continue
			}
			toolEndpoints[toolName] = endpoint
		}
	}
}

// shouldUseDirectRuntime gates endpoint resolution to the only invocation
// kinds the executor constructs: compat_invocation via
// NewCompatibilityInvocation and helper_invocation via NewHelperInvocation.
// Every other kind skips direct-runtime resolution and terminates at
// handleCatalogMiss in the runner.
func shouldUseDirectRuntime(invocation executor.Invocation) bool {
	switch invocation.Kind {
	case "compat_invocation", "helper_invocation":
		return true
	default:
		return false
	}
}

func directRuntimeEndpoint(productID, toolName string) (string, bool) {
	// Priority 0: env-var override always wins (DINGTALK_<PRODUCT>_MCP_URL).
	normalized := normalizeDirectRuntimeProductID(productID)
	for _, candidate := range []string{strings.TrimSpace(productID), normalized} {
		if candidate == "" {
			continue
		}
		if override, ok := productEndpointOverride(candidate); ok {
			return override, true
		}
	}

	// Hardcoded built-ins are helper-only products pinned to
	// their MCP servers in source (NOT service discovery), per product decision.
	for _, candidate := range []string{strings.TrimSpace(productID), normalized} {
		switch candidate {
		case devappProductID:
			return devappMCPEndpoint(), true
		case deapDevProductID:
			return deapDevMCPEndpoint(), true
		case mcpdevProductID:
			return mcpdevMCPEndpoint(), true
		case xiaodingRunnerProductID:
			// The published route must be discovered with the caller's identity.
			return "", false
		}
	}

	// Priority 1: product-level endpoint.
	// When the caller already knows the productID (e.g. "drive"), the product
	// endpoint is authoritative. This prevents cross-product tool name
	// collisions (e.g. both "drive" and "doc" register "create_folder") from
	// routing the request to the wrong MCP server. See issue #219.
	dynamicMu.RLock()
	for _, candidate := range []string{strings.TrimSpace(productID), normalized} {
		if candidate == "" {
			continue
		}
		if endpoint, ok := dynamicEndpoints[candidate]; ok {
			dynamicMu.RUnlock()
			return endpoint, true
		}
	}

	// Priority 2: tool-level endpoint (fallback for unknown productID).
	// This path is used when the caller does not know the productID but has a
	// tool name, e.g. in helper invocations or plugin routes where only the
	// tool name is available.
	if tool := strings.TrimSpace(toolName); tool != "" {
		if endpoint, ok := dynamicToolEndpoints[tool]; ok {
			dynamicMu.RUnlock()
			return endpoint, true
		}
	}
	dynamicMu.RUnlock()

	// Priority 3: built-in PAT fallback for cold-start paths that run before
	// discovery/plugin registration has populated the dynamic registry.
	for _, candidate := range []string{strings.TrimSpace(productID), normalized} {
		if candidate == defaultPATProductID {
			return defaultPATMCPEndpoint(), true
		}
	}

	// Priority 4: edition-owned static/supplement endpoints. Helper-only
	// products such as devapp intentionally do not depend on Market discovery,
	// so the internal edition may provide only an endpoint and no tool list.
	for _, candidate := range []string{strings.TrimSpace(productID), normalized} {
		if endpoint, ok := editionServerEndpoint(candidate); ok {
			return endpoint, true
		}
	}
	return "", false
}

func hasDirectRuntimeEndpointOverride(productID string) bool {
	normalized := normalizeDirectRuntimeProductID(productID)
	for _, candidate := range []string{strings.TrimSpace(productID), normalized} {
		if candidate == "" {
			continue
		}
		if _, ok := productEndpointOverride(candidate); ok {
			return true
		}
	}
	return false
}

func editionServerEndpoint(productID string) (string, bool) {
	productID = strings.TrimSpace(productID)
	if productID == "" {
		return "", false
	}
	hooks := edition.Get()
	if endpoint, ok := endpointFromEditionServers(productID, hooks.StaticServers); ok {
		return endpoint, true
	}
	if endpoint, ok := endpointFromEditionServers(productID, hooks.SupplementServers); ok {
		return endpoint, true
	}
	return "", false
}

func endpointFromEditionServers(productID string, fn func() []edition.ServerInfo) (string, bool) {
	if fn == nil {
		return "", false
	}
	for _, server := range fn() {
		endpoint := activeDingTalkGatewayEndpoint(server.Endpoint)
		if endpoint == "" {
			continue
		}
		if strings.TrimSpace(server.ID) == productID {
			return endpoint, true
		}
		for _, prefix := range server.Prefixes {
			if strings.TrimSpace(prefix) == productID {
				return endpoint, true
			}
		}
	}
	return "", false
}

func activeDingTalkGatewayEndpoint(endpoint string) string {
	return activeDingTalkGatewayEndpointWithBase(endpoint, defaultPATGatewayBaseURL())
}

func activeDingTalkGatewayEndpointForLoginRegion(endpoint string, region authpkg.LoginRegion) string {
	return activeDingTalkGatewayEndpointWithBase(endpoint, defaultPATGatewayBaseURLForLoginRegion(region))
}

func activeDingTalkGatewayEndpointWithBase(endpoint, gatewayBaseURL string) string {
	endpoint = strings.TrimSpace(endpoint)
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return endpoint
	}
	if !isDingTalkMCPGatewayHost(parsed.Hostname()) {
		return endpoint
	}
	base, err := url.Parse(gatewayBaseURL)
	if err != nil || base.Scheme == "" || base.Host == "" {
		return endpoint
	}
	parsed.Scheme = base.Scheme
	parsed.Host = base.Host
	return strings.TrimRight(parsed.String(), "/")
}

func isDingTalkMCPGatewayHost(host string) bool {
	switch strings.ToLower(strings.TrimSpace(host)) {
	case "mcp-gw.dingtalk.com", "pre-mcp-gw.dingtalk.com", "mcp-gw.dingtalk.io", "pre-mcp-gw.dingtalk.io":
		return true
	default:
		return false
	}
}

// isTrustedDingTalkMCPGatewayEndpoint reports whether endpoint targets one of
// the official HTTPS DingTalk MCP gateway hosts on the default HTTPS port
// without embedded user credentials.
func isTrustedDingTalkMCPGatewayEndpoint(endpoint string) bool {
	u, err := url.Parse(strings.TrimSpace(endpoint))
	return err == nil &&
		u.Scheme == "https" &&
		u.User == nil &&
		isDingTalkMCPGatewayHost(u.Hostname()) &&
		(u.Port() == "" || u.Port() == "443")
}

func validateRunnerEndpoint(endpoint string) error {
	if !isTrustedDingTalkMCPGatewayEndpoint(endpoint) {
		return fmt.Errorf("Runner requires a trusted HTTPS DingTalk MCP gateway")
	}
	return nil
}

func isDingTalkMCPGatewayEndpoint(endpoint string) bool {
	parsed, err := url.Parse(strings.TrimSpace(endpoint))
	return err == nil && isDingTalkMCPGatewayHost(parsed.Hostname())
}

// RegisterDirectRuntimeProduct registers a product ID so it remains included in
// DirectRuntimeProductIDs() regardless of dynamic discovery resets. Panics if
// productID is empty or has surrounding whitespace; duplicates are deduplicated.
func RegisterDirectRuntimeProduct(productID string) {
	if productID == "" || strings.TrimSpace(productID) != productID {
		panic(fmt.Sprintf("app: invalid direct runtime product ID %q", productID))
	}
	dynamicMu.Lock()
	defer dynamicMu.Unlock()
	if registeredDirectRuntimeProducts == nil {
		registeredDirectRuntimeProducts = make(map[string]bool)
	}
	registeredDirectRuntimeProducts[productID] = true
}

// DirectRuntimeProductIDs returns product IDs that should stay visible for
// direct runtime execution. Dynamic products come from MCP discovery/plugin
// registration; built-in helper products such as devapp resolve their endpoint
// through DINGTALK_<PRODUCT>_MCP_URL instead of requiring discovery.
func DirectRuntimeProductIDs() map[string]bool {
	dynamicMu.RLock()
	defer dynamicMu.RUnlock()

	ids := make(map[string]bool, len(dynamicProducts)+len(registeredDirectRuntimeProducts)+6)
	ids[defaultPATProductID] = true
	ids[devappProductID] = true
	ids[deapDevProductID] = true
	ids[mcpdevProductID] = true
	ids[xiaodingRunnerProductID] = true
	for key := range registeredDirectRuntimeProducts {
		ids[key] = true
	}
	for key := range dynamicProducts {
		ids[key] = true
	}
	return ids
}

// AppendDynamicServer adds a single server descriptor to the existing
// dynamic server registry without replacing the current entries. This
// is used by the plugin loader to inject plugin servers alongside
// Market-discovered servers.
func AppendDynamicServer(server mcptypes.ServerDescriptor) {
	dynamicMu.Lock()
	defer dynamicMu.Unlock()

	if dynamicEndpoints == nil {
		dynamicEndpoints = make(map[string]string)
	}
	if dynamicProducts == nil {
		dynamicProducts = make(map[string]bool)
	}
	if dynamicAliases == nil {
		dynamicAliases = make(map[string]string)
	}
	if dynamicToolEndpoints == nil {
		dynamicToolEndpoints = make(map[string]string)
	}

	registerDynamicServer(server, dynamicEndpoints, dynamicProducts, dynamicAliases, dynamicToolEndpoints, true)
}

func normalizeDirectRuntimeProductID(productID string) string {
	trimmed := strings.TrimSpace(productID)
	dynamicMu.RLock()
	if normalizedID, ok := dynamicAliases[trimmed]; ok && normalizedID != "" {
		dynamicMu.RUnlock()
		return normalizedID
	}
	dynamicMu.RUnlock()

	if normalizedID, ok := legacyDirectRuntimeAliases[trimmed]; ok {
		return normalizedID
	}
	return trimmed
}
