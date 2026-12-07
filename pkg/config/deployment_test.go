package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const exampleDeploymentJSON = `{
	"name": "example",
	"login_base_url": "https://login.example.com/",
	"api_base_url": "https://api.example.com",
	"mcp_base_url": "https://mcp.example.com",
	"mcp_gateway_base_url": "https://gateway.example.com",
	"trusted_domains": ["*.example.com"],
	"client_id": "example-app",
	"require_client_secret": true
}`

func TestActiveIgnoresImplicitDeploymentFiles(t *testing.T) {
	previous := selectedDeployment.Load()
	t.Cleanup(func() { selectedDeployment.Store(previous) })
	configDir := t.TempDir()
	t.Setenv("DWS_CONFIG_DIR", configDir)
	t.Setenv(DeploymentFileEnv, "")
	if err := os.Unsetenv(DeploymentFileEnv); err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	for _, dir := range []string{configDir, filepath.Dir(executable)} {
		path := filepath.Join(dir, "deployment.json")
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Remove(path) })
		_, writeErr := file.WriteString(exampleDeploymentJSON)
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
		if writeErr != nil {
			t.Fatal(writeErr)
		}
	}

	if err := InitializeDeployment(); err != nil {
		t.Fatal(err)
	}
	got := Active()
	if got.LoginBaseURL != "https://login.dingtalk.com" || got.APIBaseURL != "https://api.dingtalk.com" || got.MCPBaseURL != "https://mcp.dingtalk.com" {
		t.Fatal("Active() did not keep the public URLs")
	}
	if got.ClientID != "" || got.ClientSecret != "" || got.RequireClientSecret || got.SkillAPIUsesMCP {
		t.Fatal("Active() did not keep the public credential and skill settings")
	}
	if got.GatewayBaseURL(got.MCPBaseURL) != "https://mcp-gw.dingtalk.com" || IsMCPGatewayHost("gateway.example.com") {
		t.Fatal("Active() did not keep public gateway routing")
	}
	if _, ok := EventPushURL("https://mcp.dingtalk.com/unsupported"); ok {
		t.Fatal("EventPushURL() accepted a nonstandard public portal URL")
	}
}

func TestActiveReadsDeploymentFile(t *testing.T) {
	previous := selectedDeployment.Load()
	t.Cleanup(func() { selectedDeployment.Store(previous) })
	path := writeDeploymentFixture(t, exampleDeploymentJSON)
	t.Setenv(DeploymentFileEnv, path)
	if err := InitializeDeployment(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	got := Active()
	if got.Name != "example" || got.LoginBaseURL != "https://login.example.com" || got.APIBaseURL != "https://api.example.com" || got.MCPBaseURL != "https://mcp.example.com" {
		t.Fatal("Active() did not keep the validated deployment after the file was removed")
	}
	if !got.RequireClientSecret || got.ClientID != "example-app" || got.ClientSecret != "" {
		t.Fatal("Active() did not keep the configured credential settings")
	}
	if gateway := got.GatewayBaseURL(got.MCPBaseURL + "/server/contact?route=profile"); gateway != "https://gateway.example.com/server/contact" {
		t.Fatalf("GatewayBaseURL() = %q", gateway)
	}
	if !IsMCPGatewayHost("gateway.example.com") {
		t.Fatal("IsMCPGatewayHost() did not recognize the configured host")
	}
	if endpoint, ok := EventPushURL(got.MCPBaseURL); !ok || endpoint != "https://api.example.com/v1.0/event/user/push" {
		t.Fatalf("EventPushURL() = %q, %v", endpoint, ok)
	}
	got.TrustedDomains[0] = "invalid.example"
	if domains := TrustedDomains(); domains != "*.example.com" {
		t.Fatalf("TrustedDomains() = %q", domains)
	}
}

func TestActiveReportsInvalidExplicitDeploymentFiles(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		name   string
		path   string
		reason string
	}{
		{"missing", filepath.Join(dir, "missing.json"), "read"},
		{"directory", dir, "is a directory"},
		{"malformed JSON", writeDeploymentFixture(t, "{"), "unexpected end of JSON input"},
		{"invalid fields", writeDeploymentFixture(t, `{"name":"bad"}`), "login_base_url"},
		{"empty path", "", "path is empty"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(DeploymentFileEnv, tc.path)
			before := selectedDeployment.Load()
			err := InitializeDeployment()
			if err == nil || !strings.Contains(err.Error(), DeploymentFileEnv) ||
				!strings.Contains(err.Error(), tc.path) || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("InitializeDeployment() error = %v, want the variable, path and reason %q", err, tc.reason)
			}
			if selectedDeployment.Load() != before {
				t.Fatal("InitializeDeployment() published an invalid deployment")
			}
		})
	}
}

func TestCrossPlatformCoverageEventPushURLPrefersExplicitDeployment(t *testing.T) {
	previous := selectedDeployment.Load()
	t.Cleanup(func() { selectedDeployment.Store(previous) })
	path := writeDeploymentFixture(t, `{
		"name": "private",
		"login_base_url": "https://login.private.example",
		"api_base_url": "https://api.private.example",
		"mcp_base_url": "https://mcp.dingtalk.com",
		"trusted_domains": ["*.private.example"]
	}`)
	t.Setenv(DeploymentFileEnv, path)
	if err := InitializeDeployment(); err != nil {
		t.Fatal(err)
	}
	if endpoint, ok := EventPushURL("https://mcp.dingtalk.com"); !ok || endpoint != "https://api.private.example/v1.0/event/user/push" {
		t.Fatalf("public portal with a private API routed to %q, %v", endpoint, ok)
	}
	if endpoint, ok := EventPushURL("https://pre-mcp.dingtalk.com"); !ok || endpoint != "https://pre-api.dingtalk.com/v1.0/event/user/push" {
		t.Fatalf("unselected pre-release portal routed to %q, %v", endpoint, ok)
	}

	pre := writeDeploymentFixture(t, `{
		"name": "pre-private",
		"login_base_url": "https://login.private.example",
		"api_base_url": "https://api.private.example",
		"mcp_base_url": "https://pre-mcp.dingtalk.com",
		"trusted_domains": ["*.private.example"]
	}`)
	t.Setenv(DeploymentFileEnv, pre)
	if err := InitializeDeployment(); err != nil {
		t.Fatal(err)
	}
	if endpoint, ok := EventPushURL("https://pre-mcp.dingtalk.com"); !ok || endpoint != "https://api.private.example/v1.0/event/user/push" {
		t.Fatalf("public pre-release portal with a private API routed to %q, %v", endpoint, ok)
	}
}

func TestCrossPlatformCoverageGatewayBaseURLKeepsPort(t *testing.T) {
	deployment := Deployment{
		MCPBaseURL:        "https://mcp.example.com:8443",
		MCPGatewayBaseURL: "https://gw.example.com:9443",
	}
	if got := deployment.GatewayBaseURL("https://mcp.example.com:8443/server/contact"); got != "https://gw.example.com:9443/server/contact" {
		t.Fatalf("GatewayBaseURL() = %q", got)
	}
	if got := deployment.GatewayBaseURL("https://mcp.example.com/server/contact"); strings.Contains(got, "gw.example.com:9443") {
		t.Fatalf("different portal port used the deployment gateway: %q", got)
	}
	sameHost := Deployment{MCPBaseURL: "https://mcp.example.com:8443", MCPGatewayBaseURL: "https://mcp.example.com:9443"}
	if got := sameHost.GatewayBaseURL("https://mcp.example.com:8443/server/contact"); got != "https://mcp.example.com:9443/server/contact" {
		t.Fatalf("same-host gateway port = %q", got)
	}
}

func TestLoadDeploymentFileRejectsHTTP(t *testing.T) {
	path := writeDeploymentFixture(t, strings.Replace(exampleDeploymentJSON, "https://login.", "http://login.", 1))
	if _, err := LoadDeploymentFile(path); err == nil || !strings.Contains(err.Error(), "login_base_url must use https") {
		t.Fatalf("LoadDeploymentFile() error = %v", err)
	}
}

func writeDeploymentFixture(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "deployment.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
