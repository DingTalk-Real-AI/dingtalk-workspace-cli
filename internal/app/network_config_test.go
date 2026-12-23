// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	authpkg "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/executor"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/netpolicy"
	"github.com/spf13/cobra"
)

func networkCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()
	flags := &GlobalFlags{}
	root := &cobra.Command{Use: "dws", SilenceErrors: true, SilenceUsage: true}
	corecmd.ApplyGroupPolicy(root, corecmd.GroupPolicy{Mode: corecmd.GroupNavigationOnly, Positionals: corecmd.PositionalsReject, Recovery: corecmd.RecoverySibling})
	bindPersistentFlags(root, flags)
	root.PersistentPreRunE = func(cmd *cobra.Command, _ []string) error {
		return configureNetworkInvocation(cmd, flags, consumeNetworkOverrides(cmd.Root()))
	}
	config := newConfigCommand(flags)
	corecmd.ApplyGroupPolicy(config, corecmd.GroupPolicy{Mode: corecmd.GroupNavigationOnly, Positionals: corecmd.PositionalsReject, Recovery: corecmd.RecoverySibling})
	root.AddCommand(config)
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	err := corecmd.ExecuteForTest(root)
	return out.String(), err
}

func clearNetworkEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{"DWS_PROXY", "DWS_NO_PROXY", "DWS_CA_BUNDLE", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy", "ALL_PROXY", "all_proxy", "REQUEST_METHOD", "DWS_DOMAIN_MAP_ENABLED", "DWS_DOMAIN_MAP_FILE", "DWS_DOMAIN_MAP_STRICT", "DWS_DOMAIN_MAP_BYPASS"} {
		old, exists := os.LookupEnv(k)
		os.Unsetenv(k)
		t.Cleanup(func() {
			if exists {
				os.Setenv(k, old)
			} else {
				os.Unsetenv(k)
			}
		})
	}
}

func TestCrossPlatformCoverageNetworkConfigurationCLI(t *testing.T) {
	clearNetworkEnv(t)
	dir := t.TempDir()
	t.Setenv("DWS_CONFIG_DIR", dir)
	call := func(args ...string) string {
		t.Helper()
		out, err := networkCLI(t, args...)
		if err != nil {
			t.Fatal(err, out)
		}
		return out
	}
	call("config", "network", "set", "--proxy", "http://proxy.example:7890", "--no-proxy", "corp.example")
	out := call("config", "network", "show", "--effective")
	if !strings.Contains(out, "proxy.example:7890") || !strings.Contains(out, `"source": "profile"`) {
		t.Fatal(out)
	}
	out = call("config", "network", "explain", "--url", "https://corp.example/private?token=secret")
	if !strings.Contains(out, `"route": "direct"`) || strings.Contains(out, "secret") || strings.Contains(out, "private") {
		t.Fatal(out)
	}
	t.Setenv("DWS_PROXY", "direct")
	out = call("--proxy", "http://override:7890", "--no-proxy", "", "config", "network", "explain", "--url", "https://corp.example")
	if !strings.Contains(out, `"route": "proxy"`) || !strings.Contains(out, "override:7890") {
		t.Fatal(out)
	}
	if out, err := networkCLI(t, "config", "network", "set", "--proxy", "http://user:secret@proxy:80"); err == nil || strings.Contains(out+err.Error(), "secret") {
		t.Fatal("credential persistence/redaction", out, err)
	}
	call("config", "network", "reset")
	f, err := netpolicy.Load(dir)
	if err != nil || f.Default.Proxy != nil {
		t.Fatal(f, err)
	}
}

func TestCrossPlatformCoverageNetworkProfileIsolationAndDryRun(t *testing.T) {
	clearNetworkEnv(t)
	dir := t.TempDir()
	t.Setenv("DWS_CONFIG_DIR", dir)
	metadata := `{"version":3,"currentProfile":"corp:user1","profiles":[{"name":"one","corpId":"corp","userId":"user1"},{"name":"two","corpId":"corp","userId":"user2"}]}`
	if err := os.WriteFile(filepath.Join(dir, "profiles.json"), []byte(metadata), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := networkCLI(t, "--profile", "corp:user1", "config", "network", "set", "--proxy", "http://one:80"); err != nil {
		t.Fatal(out, err)
	}
	if out, err := networkCLI(t, "--profile", "corp:user2", "config", "network", "set", "--proxy", "direct"); err != nil {
		t.Fatal(out, err)
	}
	for _, tc := range []struct{ selector, want string }{{"one", "http://one:80"}, {"corp:user2", "direct"}} {
		out, err := networkCLI(t, "--profile", tc.selector, "config", "network", "show", "--effective")
		if err != nil || !strings.Contains(out, tc.want) {
			t.Fatal(out, err)
		}
	}
	before, _ := os.ReadFile(filepath.Join(dir, "network.json"))
	out, err := networkCLI(t, "config", "network", "reset", "--dry-run")
	if err != nil {
		t.Fatal(out, err)
	}
	after, _ := os.ReadFile(filepath.Join(dir, "network.json"))
	if !bytes.Equal(before, after) {
		t.Fatal("dry run wrote configuration")
	}
	if out, err := networkCLI(t, "--profile", "missing", "config", "network", "set", "--proxy", "direct"); err == nil {
		t.Fatal(out, "missing profile accepted")
	}
}

func TestCrossPlatformCoverageNetworkRootAndRunnerSnapshot(t *testing.T) {
	clearNetworkEnv(t)
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	t.Cleanup(CloseFileLogger)
	root := NewRootCommand()
	root.SetArgs([]string{"--proxy", "http://user:secret@proxy.example:80", "config", "network", "explain", "--url", "https://files.example/private?key=secret"})
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	if err := root.Execute(); err != nil {
		t.Fatal(err, out.String())
	}
	var result map[string]any
	if json.Unmarshal(out.Bytes(), &result) != nil || result["route"] != "proxy" || strings.Contains(out.String(), "secret") {
		t.Fatal(out.String())
	}
	// Legacy MCP helpers can pass Background. The runner must restore the
	// owning command's captured policy instead of consulting changed env.
	flags := &GlobalFlags{Proxy: "http://captured:80"}
	cmd := &cobra.Command{Use: "leaf"}
	bindPersistentFlags(cmd, flags)
	cmd.Flags().AddFlagSet(cmd.PersistentFlags())
	cmd.Flags().Set("proxy", "http://captured:80")
	cmd.SetContext(context.Background())
	if err := configureNetworkInvocation(cmd, flags, consumeNetworkOverrides(cmd.Root())); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DWS_PROXY", "direct")
	r := &runtimeRunner{globalFlags: flags}
	ctx, err := r.withNetworkContext(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse("https://any.example")
	e, err := netpolicy.FromContext(ctx).Explain(u)
	if err != nil || e.Proxy != "http://captured:80" {
		t.Fatal(e, err)
	}
}

func TestCrossPlatformCoverageNetworkConfigFailureBoundaries(t *testing.T) {
	clearNetworkEnv(t)
	dir := t.TempDir()
	t.Setenv("DWS_CONFIG_DIR", dir)
	configPath := filepath.Join(dir, "network.json")
	profilesPath := filepath.Join(dir, "profiles.json")
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	fail := func(want string, args ...string) {
		t.Helper()
		out, err := networkCLI(t, args...)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%v => %q, %v; want %q", args, out, err, want)
		}
	}
	fail("请指定", "config", "network", "set")
	fail("只支持单个 profile", "--profile", "a,b", "config", "network", "reset")
	fail("没有可用的本地身份元数据", "--profile", "missing", "config", "network", "show")
	fail("没有可用的本地身份元数据", "--profile", "missing", "config", "network", "show", "--effective")
	fail("没有可用的本地身份元数据", "--profile", "missing", "config", "network", "explain", "--url", "https://example.com")
	fail("合法的 HTTP(S)", "config", "network", "explain", "--url", "ftp://example.com")
	fail("CA bundle path must be absolute", "config", "network", "set", "--ca-bundle", "relative.pem")
	t.Setenv("REQUEST_METHOD", "GET")
	t.Setenv("HTTP_PROXY", "http://proxy.example:3128")
	fail("refusing HTTP_PROXY", "config", "network", "explain", "--url", "http://example.com")
	t.Setenv("DWS_PROXY", "http://proxy.example/invalid")
	fail("invalid proxy URL", "config", "network", "show", "--effective")
	if out, err := networkCLI(t, "config", "network", "show"); err != nil || !strings.Contains(out, `"mode": "auto"`) {
		t.Fatalf("saved configuration unavailable with bad environment: %s %v", out, err)
	}
	t.Setenv("DWS_PROXY", "direct")
	write(configPath, `{"version":2}`)
	fail("unsupported configuration version", "config", "network", "show")
	fail("unsupported configuration version", "config", "network", "reset")
	write(configPath, `{"version":1,"network":{"proxy":"http://bad/path"}}`)
	fail("invalid proxy URL", "config", "network", "show")
	if _, err := networkCLI(t, "config", "network", "reset"); err != nil {
		t.Fatalf("could not repair invalid saved setting: %v", err)
	}
	write(profilesPath, `{"version":3,"currentProfile":"corp:user","profiles":[{"name":"one","corpId":"corp","userId":"user"}]}`)
	if _, err := networkCLI(t, "config", "network", "set", "--ca-bundle", ""); err != nil {
		t.Fatal(err)
	}
	fail("只支持单个 profile", "--profile", "one,other", "config", "network", "show", "--effective")
	if _, err := networkCLI(t, "--profile", "one", "config", "network", "reset"); err != nil {
		t.Fatal(err)
	}
	if stored, err := netpolicy.Load(dir); err != nil || len(stored.Profiles) != 0 {
		t.Fatalf("profile override not removed: %#v, %v", stored, err)
	}
	if out, err := networkCLI(t, "--profile", "one", "config", "network", "show", "--effective"); err != nil || !strings.Contains(out, "direct") {
		t.Fatalf("expected valid selector with no overrides: %s %v", out, err)
	}
	write(profilesPath, "{")
	fail("parse profile metadata", "config", "network", "show")
}

func TestCrossPlatformCoverageNetworkFlagsAreConsumedOnRootReuse(t *testing.T) {
	clearNetworkEnv(t)
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	t.Cleanup(CloseFileLogger)
	t.Setenv("DWS_PROXY", "http://default-proxy.invalid:80")
	t.Setenv("DWS_NO_PROXY", "bypass.example")
	root := NewRootCommand()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	explain := []string{"config", "network", "explain", "--url", "https://bypass.example/resource"}
	run := func(args ...string) error {
		t.Helper()
		out.Reset()
		root.SetArgs(args)
		return root.Execute()
	}
	assertEnv := func() {
		t.Helper()
		if err := run(explain...); err != nil || !strings.Contains(out.String(), `"source": "DWS_PROXY"`) ||
			!strings.Contains(out.String(), `"no_proxy_source": "DWS_NO_PROXY"`) || !strings.Contains(out.String(), `"route": "direct"`) {
			t.Fatalf("later call did not use env proxy and bypass: %s, %v", out.String(), err)
		}
	}
	overrides := []string{"--proxy=http://user:fixture@invocation.invalid:80", "--no-proxy="}
	if err := run(append(append([]string{}, overrides...), explain...)...); err != nil ||
		!strings.Contains(out.String(), `"route": "proxy"`) || strings.Contains(out.String(), "fixture") {
		t.Fatalf("explicit override failed: %s, %v", out.String(), err)
	}
	assertEnv()
	for _, args := range [][]string{
		{"config", "network", "explain", "--url", "invalid-url"},
		{"config", "network", "explain", "--url", "https://bypass.example", "--nonexistent-flag"},
		{"config", "network", "unexpected"},
	} {
		if err := run(append(append([]string{}, overrides...), args...)...); err == nil {
			t.Fatalf("expected failure for %v", args)
		}
		assertEnv()
	}
	if err := run("--proxy", "http://invocation.invalid:80", "--no-proxy", "", "config", "network", "set"); err != nil {
		t.Fatalf("config set lost its invocation flags: %v", err)
	}
	assertEnv()
}

func TestCrossPlatformCoverageNetworkRootAndRunnerRejectInvalidPolicy(t *testing.T) {
	clearNetworkEnv(t)
	dir := t.TempDir()
	t.Setenv("DWS_CONFIG_DIR", dir)
	t.Cleanup(CloseFileLogger)
	t.Setenv("DWS_PROXY", "http://proxy.example/bad")
	root := NewRootCommand()
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"config", "network", "show", "--effective"})
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "invalid proxy URL") {
		t.Fatalf("root did not reject invalid policy: %v", err)
	}
	ctx := context.Background()
	withoutPolicy := &runtimeRunner{globalFlags: &GlobalFlags{}}
	if got, err := withoutPolicy.withNetworkContext(ctx, ""); err != nil || got != ctx {
		t.Fatalf("standalone runner context changed: %v, %v", got, err)
	}
	r := &runtimeRunner{globalFlags: &GlobalFlags{network: &networkInvocation{
		dir: dir, file: netpolicy.File{Profiles: map[string]netpolicy.Settings{"corp:user": {}}},
		policies: make(map[string]*netpolicy.Policy),
	}}}
	if p, err := r.globalFlags.network.policy("corp:user,corp:other"); err != nil || p.Summary().Source != "default" {
		t.Fatalf("multi-profile business dispatch needs a default startup policy: %v", err)
	}
	if _, err := r.withNetworkContext(ctx, "missing"); err == nil {
		t.Fatal("runner accepted missing profile")
	}
	r.globalFlags.network = &networkInvocation{
		dir: dir, env: netpolicy.Environment{"DWS_PROXY": "http://proxy.example/bad"},
		policies: make(map[string]*netpolicy.Policy),
	}
	for name, call := range map[string]func() error{
		"list tools": func() error { _, err := r.listProductTools(ctx, "chat", "test", ""); return err },
		"run":        func() error { _, err := r.runSingle(ctx, executor.Invocation{}, false); return err },
		"execute": func() error {
			_, err := r.executeInvocation(ctx, "https://service.example", executor.Invocation{})
			return err
		},
		"resolve auth": func() error { _, err := r.resolveAuthSnapshotForProfile(ctx, ""); return err },
	} {
		t.Run(name, func(t *testing.T) {
			if err := call(); err == nil || !strings.Contains(err.Error(), "invalid proxy URL") {
				t.Fatalf("runtime policy did not fail before network: %v", err)
			}
		})
	}
	t.Run("configuration is locked", func(t *testing.T) {
		lock, err := authpkg.AcquireDualLock(ctx, dir)
		if err != nil {
			t.Fatal(err)
		}
		defer lock.Release()
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		cmd := &cobra.Command{}
		cmd.SetContext(cancelled)
		if err := editNetworkConfig(cmd, true, netpolicy.Overrides{}); !errors.Is(err, context.Canceled) {
			t.Fatalf("locked configuration ignored cancellation: %v", err)
		}
	})
}

func TestCrossPlatformCoverageAmbientNoProxyDoesNotBreakCLI(t *testing.T) {
	clearNetworkEnv(t)
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	t.Cleanup(CloseFileLogger)
	t.Setenv("HTTPS_PROXY", "http://proxy.example:80")
	t.Setenv("NO_PROXY", "localhost,.localhost,127.0.0.1,127.0.0.0/8,[::1],169.254/16,192.168.*,corp.example")

	run := func(args ...string) (string, error) {
		t.Helper()
		root := NewRootCommand()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&out)
		root.SetArgs(args)
		err := root.Execute()
		return out.String(), err
	}

	out, err := run("--format", "json", "auth", "status", "--readonly")
	if err != nil {
		t.Fatalf("auth status --readonly failed with ambient NO_PROXY: %s, %v", out, err)
	}
	out, err = run("config", "network", "show", "--effective")
	if err != nil || !strings.Contains(out, `"no_proxy_source": "NO_PROXY"`) {
		t.Fatalf("show --effective failed with ambient NO_PROXY: %s, %v", out, err)
	}
	out, err = run("config", "network", "explain", "--url", "https://corp.example/resource")
	if err != nil || !strings.Contains(out, `"route": "direct"`) {
		t.Fatalf("explain did not honor valid entry alongside ambient dialects: %s, %v", out, err)
	}
	out, err = run("config", "network", "explain", "--url", "https://169.254.1.2/resource")
	if err != nil || !strings.Contains(out, `"route": "proxy"`) {
		t.Fatalf("skipped ambient entry should fail closed to proxy: %s, %v", out, err)
	}
	if out, err := run("config", "network", "set", "--no-proxy", "[::1],[2001:db8::2],[2001:db8:1::]/48"); err != nil {
		t.Fatalf("config network set rejected bracketed IPv6 bypass: %s, %v", out, err)
	}
	t.Setenv("DWS_NO_PROXY", "169.254/16")
	if out, err := run("config", "network", "show", "--effective"); err == nil || !strings.Contains(err.Error(), "from DWS_NO_PROXY") {
		t.Fatalf("explicit DWS_NO_PROXY should fail closed with source: %s, %v", out, err)
	}
}

func TestCrossPlatformCoverageDomainMapExplainCLI(t *testing.T) {
	clearNetworkEnv(t)
	dir := t.TempDir()
	t.Setenv("DWS_CONFIG_DIR", dir)
	t.Setenv("DWS_DOMAIN_MAP_ENABLED", "1")
	if err := os.WriteFile(filepath.Join(dir, "domain-map.json"), []byte(`{"api.dingtalk.com":"https://gw.example/hidden"}`), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := networkCLI(t, "config", "network", "explain", "--url", "https://api.dingtalk.com/path?secret=1")
	if err != nil || !strings.Contains(out, `"gateway": "https://gw.example"`) || strings.Contains(out, "hidden") || strings.Contains(out, "secret") {
		t.Fatal(err, out)
	}

	t.Setenv("DWS_DOMAIN_MAP_STRICT", "1")
	for _, raw := range []string{"wss://api.dingtalk.com/path?secret=1", "ws://unknown.example/path"} {
		out, err := networkCLI(t, "config", "network", "explain", "--url", raw)
		if err != nil || !strings.Contains(out, `"domain_map_action": "bypass"`) || strings.Contains(out, "gw.example") || strings.Contains(out, "secret") {
			t.Fatal(err, out)
		}
	}
}
