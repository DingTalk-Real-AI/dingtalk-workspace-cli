package auth

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/config"
)

func TestDeploymentCredentialPairFailClosedWithoutSecret(t *testing.T) {
	clearRuntimeCredentials()
	t.Cleanup(clearRuntimeCredentials)
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	t.Setenv("DWS_CLIENT_ID", "")
	t.Setenv("DWS_CLIENT_SECRET", "")
	initializeTestDeployment(t, `{
		"name": "private",
		"login_base_url": "https://login.example.com",
		"api_base_url": "https://api.example.com",
		"mcp_base_url": "https://mcp.example.com",
		"mcp_gateway_base_url": "https://mcp-gw.example.com",
		"trusted_domains": ["*.example.com"],
		"client_id": "ding-private",
		"require_client_secret": true
	}`)

	if _, err := deploymentCredentialPair(); err == nil || !strings.Contains(err.Error(), "clientSecret") {
		t.Fatalf("deploymentCredentialPair() error = %v", err)
	}
	if got := explicitClientSecret("ding-private"); got != "" {
		t.Fatal("explicitClientSecret() returned a secret")
	}
	if got := ClientID(); got != "ding-private" {
		t.Fatalf("ClientID() = %q", got)
	}
}

func TestDeploymentCredentialPairUsesDeclaredSecret(t *testing.T) {
	clearRuntimeCredentials()
	t.Cleanup(clearRuntimeCredentials)
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	t.Setenv("DWS_CLIENT_ID", "")
	t.Setenv("DWS_CLIENT_SECRET", "")
	initializeTestDeployment(t, `{
		"name": "private",
		"login_base_url": "https://login.example.com",
		"api_base_url": "https://api.example.com",
		"mcp_base_url": "https://mcp.example.com",
		"trusted_domains": ["*.example.com"],
		"client_id": "ding-private",
		"client_secret": "secret-value",
		"require_client_secret": true
	}`)

	pair, err := deploymentCredentialPair()
	if err != nil || pair == nil || pair.ClientID != "ding-private" || pair.ClientSecret != "secret-value" {
		t.Fatalf("deployment credential pair did not match, error = %v", err)
	}
	if got := explicitClientSecret("ding-private"); got != "secret-value" {
		t.Fatal("explicitClientSecret() did not return the declared test value")
	}
	if got := explicitClientSecret("other-app"); got != "" {
		t.Fatal("explicitClientSecret() returned a secret for another application")
	}
}

func TestOpenSourceDeploymentAddsNoCredentialPair(t *testing.T) {
	clearRuntimeCredentials()
	t.Cleanup(clearRuntimeCredentials)
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	t.Setenv("DWS_CLIENT_ID", "")
	t.Setenv("DWS_CLIENT_SECRET", "")
	pair, err := deploymentCredentialPair()
	if err != nil || pair != nil {
		t.Fatalf("public deployment returned a credential pair or an error: %v", err)
	}
}

func initializeTestDeployment(t *testing.T, body string) {
	t.Helper()
	// ClientID reads a process-wide app-config cache before the deployment
	// client id. Other tests, including ones that only set a runtime client id
	// and then persist it, leave that cache populated. Drop it for this
	// deployment and again on the way out so a later test cannot observe it.
	resetAppConfigCache()
	t.Cleanup(resetAppConfigCache)
	path := filepath.Join(t.TempDir(), "deployment.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.DeploymentFileEnv, path)
	t.Cleanup(func() {
		if err := os.Unsetenv(config.DeploymentFileEnv); err != nil {
			t.Fatal(err)
		}
		if err := config.InitializeDeployment(); err != nil {
			t.Fatal(err)
		}
	})
	if err := config.InitializeDeployment(); err != nil {
		t.Fatal(err)
	}
}
