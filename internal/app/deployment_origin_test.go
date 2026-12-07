// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"os"
	"path/filepath"
	"testing"

	authpkg "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/config"
)

func TestCrossPlatformCoverageDeploymentAppTokenStaysOnItsOrigin(t *testing.T) {
	t.Cleanup(func() {
		_ = os.Unsetenv(config.DeploymentFileEnv)
		_ = config.InitializeDeployment()
	})
	if err := os.Unsetenv(config.DeploymentFileEnv); err != nil {
		t.Fatal(err)
	}
	if err := config.InitializeDeployment(); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{
		"https://api.dingtalk.com/v1.0/contact/users/me",
		"https://oapi.dingtalk.com/topapi/v2/user/get",
		"https://pre-api.dingtalk.com/v1.0/event/user/push",
	} {
		if err := rejectCrossOriginDeploymentAppToken(target, ""); err != nil {
			t.Fatalf("public target %s rejected: %v", target, err)
		}
	}

	path := filepath.Join(t.TempDir(), "deployment.json")
	body := `{
		"name": "private",
		"login_base_url": "https://login.private.example",
		"api_base_url": "https://api.private.example",
		"mcp_base_url": "https://mcp.private.example",
		"trusted_domains": ["*.private.example"],
		"require_client_secret": true,
		"client_id": "private-app",
		"client_secret": "private-secret"
	}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.DeploymentFileEnv, path)
	if err := config.InitializeDeployment(); err != nil {
		t.Fatal(err)
	}
	if err := rejectCrossOriginDeploymentAppToken("https://api.dingtalk.com/v1.0/contact/users/me", ""); err == nil {
		t.Fatal("deployment app token was allowed onto the public API")
	}
	if err := rejectCrossOriginDeploymentAppToken("https://api.private.example/v1.0/contact/users/me", ""); err != nil {
		t.Fatal(err)
	}
	if err := rejectCrossOriginDeploymentAppToken("https://api.dingtalk.com/v1.0/contact/users/me", "manual-token"); err != nil {
		t.Fatal(err)
	}
	configDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(configDir, "mcp_url"), []byte("https://pre-mcp.dingtalk.com"), 0o600); err != nil {
		t.Fatal(err)
	}
	endpoint, err := appEventPushURL(configDir)
	if err != nil || endpoint != "https://pre-api.dingtalk.com/v1.0/event/user/push" {
		t.Fatalf("pre-release event URL = %q, %v", endpoint, err)
	}
	if err := rejectCrossOriginDeploymentAppToken(endpoint, ""); err == nil {
		t.Fatal("deployment app token was allowed onto the pre-release API")
	}
}

func TestCrossPlatformCoverageDefaultLoginDoesNotKeepPrivatePortal(t *testing.T) {
	t.Cleanup(func() {
		_ = os.Unsetenv(config.DeploymentFileEnv)
		_ = config.InitializeDeployment()
	})
	configDir := t.TempDir()
	t.Setenv("DWS_CONFIG_DIR", configDir)
	if err := persistAuthLoginMCPBaseURL(configDir, authpkg.InternationalMCPBaseURL, authLoginMCPUseManagedRegion); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "deployment.json")
	body := `{
		"name": "private",
		"login_base_url": "https://login.private.example",
		"api_base_url": "https://api.private.example",
		"mcp_base_url": "https://mcp.private.example",
		"trusted_domains": ["*.private.example"]
	}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.DeploymentFileEnv, path)
	if err := config.InitializeDeployment(); err != nil {
		t.Fatal(err)
	}
	if err := persistAuthLoginMCPBaseURL(configDir, config.RuntimeMCPBaseURL(), authLoginMCPUseDefault); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(configDir, "mcp_url")); !os.IsNotExist(err) {
		t.Fatalf("mcp_url still present: %v", err)
	}
	if _, err := os.Stat(filepath.Join(configDir, config.ManagedMCPURLRegionFileName)); !os.IsNotExist(err) {
		t.Fatalf("managed marker still present: %v", err)
	}
	if err := os.Unsetenv(config.DeploymentFileEnv); err != nil {
		t.Fatal(err)
	}
	if err := config.InitializeDeployment(); err != nil {
		t.Fatal(err)
	}
	if got := config.GetMCPBaseURL(); got != config.DefaultMCPBaseURL {
		t.Fatalf("MCP portal after clearing deployment = %q", got)
	}
}
