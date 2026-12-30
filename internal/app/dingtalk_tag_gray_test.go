// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	authpkg "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/executor"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/keychain"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/pipeline"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/skillprovenance"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/skillstate"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/upgrade"
	"github.com/spf13/cobra"
)

func TestCrossPlatformCoverageDingTalkTagGrayManifestAndSkillBundle(t *testing.T) {
	products, err := packagedGrayProducts()
	if err != nil {
		t.Fatalf("load packaged gray products: %v", err)
	}
	var found *grayProduct
	for i := range products {
		if products[i].id == "dingtalk-tag" {
			found = &products[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("packaged gray products missing dingtalk-tag: %+v", products)
	}
	if found.skill == nil || found.skill.Name != "dingtalk-tag" || found.skill.Product != "dingtalk-tag" {
		t.Fatalf("unexpected dingtalk-tag gray skill declaration: %+v", found.skill)
	}
	for _, rel := range []string{
		"SKILL.md",
		"references/dingtalk-tag-index.md",
		"references/manage.md",
		"references/manage-and-connect.md",
		"references/capability.md",
		"references/run.md",
	} {
		body, err := fs.ReadFile(found.skill.Files, rel)
		if err != nil || strings.TrimSpace(string(body)) == "" {
			t.Fatalf("dingtalk-tag gray skill missing %s: %v", rel, err)
		}
	}
}

func TestCrossPlatformCoverageDingTalkTagGrayCommandVisibilityAndExecution(t *testing.T) {
	t.Cleanup(CloseFileLogger)
	for _, hit := range []bool{false, true} {
		name := "denied"
		if hit {
			name = "granted"
		}
		t.Run(name, func(t *testing.T) {
			access := func(*GlobalFlags) cli.GrayAccess {
				return func(_ *cobra.Command, _ cli.GrayMode) (cli.GrayGrants, error) {
					if hit {
						return cli.GrayGrants{Products: []string{"dingtalk-tag"}}, nil
					}
					return cli.GrayGrants{}, nil
				}
			}
			ctx := context.WithValue(context.Background(), grayProcessArgsKey{}, []string{"dingtalk-tag", "manage", "list"})
			root := newRootWithGrayAccess(ctx, nil, false, false, false, access)
			node, _, err := root.Find([]string{"dingtalk-tag"})
			if err != nil || node == nil || node.Name() != "dingtalk-tag" {
				t.Fatalf("dingtalk-tag missing from public complete tree: node=%v err=%v", node, err)
			}
			var nodeHelp bytes.Buffer
			node.SetOut(&nodeHelp)
			node.SetErr(&nodeHelp)
			if err := node.Help(); err != nil {
				t.Fatalf("dingtalk-tag Help() error: %v", err)
			}
			if strings.Contains(nodeHelp.String(), "Usage:") != hit {
				t.Fatalf("dingtalk-tag help visibility=%v, want %v (out=%q)", strings.Contains(nodeHelp.String(), "Usage:"), hit, nodeHelp.String())
			}

			// Verify execution gate independently on a full declaration tree.
			declRoot := newRootWithGrayAccess(context.Background(), nil, false, true, false, access)
			leaf, rest, err := declRoot.Find([]string{"dingtalk-tag", "manage", "list"})
			if err != nil || len(rest) != 0 || leaf == nil || leaf.Name() != "list" {
				t.Fatalf("declaration tree missing dingtalk-tag manage list: cmd=%v rest=%v err=%v", leaf, rest, err)
			}
			execErr := cli.CheckGrayExecution(leaf, access(&GlobalFlags{}))
			if hit && execErr != nil {
				t.Fatalf("granted dingtalk-tag execution rejected: %v", execErr)
			}
			if !hit {
				var typed *apperrors.Error
				if !errors.As(execErr, &typed) || typed.Reason != "gray_not_enabled" {
					t.Fatalf("denied dingtalk-tag execution error = %v, want gray_not_enabled", execErr)
				}
			}

			// Verify schema list filtering matches gray grants.
			payload := executeSchemaQueryWithRoot(t, root, "list")
			rawProducts, _ := payload["products"].([]any)
			var ids []string
			for _, row := range rawProducts {
				if m, ok := row.(map[string]any); ok {
					if id, _ := m["id"].(string); id != "" {
						ids = append(ids, id)
					}
				}
			}
			if slices.Contains(ids, "dingtalk-tag") != hit {
				t.Fatalf("schema list contains dingtalk-tag=%v, want %v (ids=%v)", slices.Contains(ids, "dingtalk-tag"), hit, ids)
			}
		})
	}
}

func TestCrossPlatformCoverageDingTalkTagGraySkillViewLifecycle(t *testing.T) {
	t.Cleanup(CloseFileLogger)
	root := newRootWithGrayAccess(context.Background(), nil, false, true, false, func(*GlobalFlags) cli.GrayAccess {
		return func(*cobra.Command, cli.GrayMode) (cli.GrayGrants, error) {
			return cli.GrayGrants{}, nil
		}
	})
	skills := describeGrayRoot(root).skills
	dir := t.TempDir()

	for _, step := range []struct {
		name   string
		grants cli.GrayGrants
		want   bool
	}{
		{"ungranted", cli.GrayGrants{}, false},
		{"granted", cli.GrayGrants{Products: []string{"dingtalk-tag"}}, true},
		{"revoked", cli.GrayGrants{}, false},
	} {
		t.Run(step.name, func(t *testing.T) {
			view, err := publishGraySkillView(dir, step.grants, skills)
			if err != nil {
				t.Fatalf("publishGraySkillView(%s): %v", step.name, err)
			}
			skillFile := filepath.Join(view, "multi", "dingtalk-tag", "SKILL.md")
			_, err = os.Stat(skillFile)
			if (err == nil) != step.want {
				t.Fatalf("%s: multi/dingtalk-tag/SKILL.md exists=%v, want %v (err=%v)", step.name, err == nil, step.want, err)
			}
			if step.want {
				refFile := filepath.Join(view, "multi", "dingtalk-tag", "references", "manage-and-connect.md")
				if _, err := os.Stat(refFile); err != nil {
					t.Fatalf("%s: missing bundled reference: %v", step.name, err)
				}
			}
			if _, err := os.Stat(filepath.Join(view, "mono")); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("%s: gray skill view unexpectedly created mono tree: %v", step.name, err)
			}
		})
	}
}

func setupDingTalkTagGrayProfiles(t *testing.T) (configDir, supervisorProfile, employeeProfile, deniedProfile string) {
	t.Helper()
	homeDir := t.TempDir()
	setTestHome(t, homeDir)
	configDir = filepath.Join(homeDir, ".dws")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	keychainDir := filepath.Join(configDir, "keychain")
	t.Setenv("DWS_CONFIG_DIR", configDir)
	t.Setenv("DWS_KEYCHAIN_DIR", keychainDir)
	t.Setenv("DWS_DISABLE_KEYCHAIN", "1")
	t.Setenv(keychain.TestNamespaceEnv, keychainDir)
	if runtime.GOOS == "windows" {
		t.Cleanup(func() { _ = keychain.RemoveAuthTokenEntries(keychain.Service) })
	}
	t.Setenv("DWS_NO_UPDATE_CHECK", "1")
	t.Setenv("DWS_ALLOW_HTTP_ENDPOINTS", "1")
	t.Setenv("DWS_TRUSTED_DOMAINS", "127.0.0.1")

	save := func(corp, user, token string) string {
		data := &authpkg.TokenData{
			CorpID:      corp,
			UserID:      user,
			AccessToken: token,
			ExpiresAt:   time.Now().Add(time.Hour),
		}
		if err := authpkg.SaveLoginTokenData(configDir, data); err != nil {
			t.Fatal(err)
		}
		return authpkg.TokenProfileSelector(data)
	}
	supervisorProfile = save("gray-org", "supervisor", "supervisor-token")
	employeeProfile = save("gray-org", "employee", "employee-token")
	deniedProfile = save("other-org", "employee", "denied-token")
	if _, err := authpkg.SetCurrentProfile(configDir, supervisorProfile); err != nil {
		t.Fatal(err)
	}
	return configDir, supervisorProfile, employeeProfile, deniedProfile
}

func TestCrossPlatformCoverageDingTalkTagExplicitProfileGrayDispatch(t *testing.T) {
	t.Cleanup(CloseFileLogger)
	configDir, supervisorProfile, employeeProfile, deniedProfile := setupDingTalkTagGrayProfiles(t)
	var calls atomic.Int32
	var revoked atomic.Bool
	var unavailable atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if unavailable.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		products := "[]"
		if !revoked.Load() && r.Header.Get("x-user-access-token") == "employee-token" {
			products = `["dingtalk-tag"]`
		}
		fmt.Fprintf(w, `{"grayProducts":%s,"grayCommands":[],"ttlSeconds":900}`, products)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(authpkg.PushMCPBaseURLOverride(server.URL))

	visible := func(args ...string) bool {
		t.Helper()
		return probeGraySurfaceArgs(t, "dingtalk-tag", args...)
	}

	// Cold help/mock/dry-run and blank/unlogged profiles must stay offline and hidden.
	for _, args := range [][]string{
		{"--profile", employeeProfile, "dingtalk-tag", "connect", "-h"},
		{"--profile=" + employeeProfile, "dingtalk-tag", "connect", "--mock"},
		{"--profile=" + employeeProfile, "dingtalk-tag", "connect", "--dry-run"},
		{"--profile=", "dingtalk-tag", "connect", "--agent-uuid", "u1", "--channel", "dsh", "--local-lease", "--yes"},
		{"--token=", "--profile=" + employeeProfile, "dingtalk-tag", "connect", "--agent-uuid", "u1", "--channel", "dsh", "--local-lease", "--yes"},
		{"--profile", "missing-org:missing-user", "dingtalk-tag", "connect", "--agent-uuid", "u1", "--channel", "dsh", "--local-lease", "--yes"},
	} {
		if visible(args...) || calls.Load() != 0 {
			t.Fatalf("args=%v unexpectedly queried Portal or exposed dingtalk-tag (calls=%d)", args, calls.Load())
		}
	}

	// Cold runnable employee daemon/DSH/channel commands warm only the employee profile's cache.
	if !visible("--profile", employeeProfile, "dingtalk-tag", "connect", "--agent-uuid", "u1", "--channel", "codex", "--local-supervise", "--yes", "--format", "json") || calls.Load() != 1 {
		t.Fatalf("cold --local-supervise did not warm employee profile grant (calls=%d)", calls.Load())
	}
	if _, ok := readGrayCache(localGrayCache(configDir, supervisorProfile, "")); ok {
		t.Fatal("employee profile discovery polluted supervisor gray cache")
	}
	empCache := localGrayCache(configDir, employeeProfile, "")
	if remaining := time.Until(readGraySnapshot(empCache).Expires); remaining <= 0 || remaining > 5*time.Minute {
		t.Fatalf("unexpected employee grant lifetime: %v", remaining)
	}

	// Hot follow-up worker, lease, channel, and help calls reuse cache with 0 Portal requests.
	for _, args := range [][]string{
		{"--profile", employeeProfile, "dingtalk-tag", "connect", "--agent-uuid", "u1", "--channel", "codex", "--local-worker", "--yes", "--format", "json"},
		{"--profile", employeeProfile, "dingtalk-tag", "connect", "--agent-uuid", "u1", "--channel", "dsh", "--local-lease", "--yes", "--format", "json"},
		{"--profile", employeeProfile, "dingtalk-tag", "channel", "binding", "--channel", "dsh", "--stdin", "--format", "json"},
		{"--profile", employeeProfile, "dingtalk-tag", "connect", "--help"},
	} {
		if !visible(args...) || calls.Load() != 1 {
			t.Fatalf("hot args=%v failed or made extra Portal call (calls=%d)", args, calls.Load())
		}
	}

	// Denied non-default profile stays fail-closed and caches confirmed denial.
	if visible("--profile", deniedProfile, "dingtalk-tag", "manage", "list", "--format", "json") || calls.Load() != 2 {
		t.Fatalf("denied profile unexpectedly exposed dingtalk-tag (calls=%d)", calls.Load())
	}
	if visible("--profile", deniedProfile, "dingtalk-tag", "manage", "list", "--format", "json") || calls.Load() != 2 {
		t.Fatalf("cached denial made extra Portal request (calls=%d)", calls.Load())
	}

	// Expired employee grant re-queries Portal and fails closed after revocation.
	revoked.Store(true)
	writeTestGraySnapshot(t, empCache, cli.GrayGrants{Products: []string{"dingtalk-tag"}}, time.Now().Add(-time.Second))
	if visible("--profile", employeeProfile, "dingtalk-tag", "connect", "--agent-uuid", "u1", "--channel", "codex", "--local-worker", "--yes", "--format", "json") || calls.Load() != 3 {
		t.Fatalf("expired grant was not revoked on re-query (calls=%d)", calls.Load())
	}

	// Unavailable Portal on expired cache stays fail-closed.
	unavailable.Store(true)
	writeTestGraySnapshot(t, empCache, cli.GrayGrants{Products: []string{"dingtalk-tag"}}, time.Now().Add(-time.Second))
	if visible("--profile", employeeProfile, "dingtalk-tag", "connect", "--agent-uuid", "u1", "--channel", "codex", "--local-worker", "--yes", "--format", "json") || calls.Load() != 4 {
		t.Fatalf("unavailable Portal exposed dingtalk-tag (calls=%d)", calls.Load())
	}
}

func TestCrossPlatformCoverageGrayProfileRefreshConcurrent(t *testing.T) {
	t.Cleanup(CloseFileLogger)
	configDir, _, employeeProfile, _ := setupDingTalkTagGrayProfiles(t)
	var calls atomic.Int32
	var unavailable atomic.Bool
	failedRefreshWaiter := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if unavailable.Load() {
			select {
			case <-failedRefreshWaiter:
			case <-r.Context().Done():
				return
			}
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, `{"grayProducts":["dingtalk-tag"],"grayCommands":[],"ttlSeconds":300}`)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(authpkg.PushMCPBaseURLOverride(server.URL))

	discover := func() (cli.GrayGrants, error) {
		cmd := &cobra.Command{Use: "dws"}
		cmd.SetContext(context.Background())
		return newGrayAccess(&GlobalFlags{Profile: employeeProfile})(cmd, cli.GrayDiscover)
	}

	var workers sync.WaitGroup
	for range 4 {
		workers.Go(func() {
			grants, err := discover()
			if err != nil || !slices.Contains(grants.Products, "dingtalk-tag") {
				t.Errorf("concurrent profile discover grants=%v error=%v", grants, err)
			}
		})
	}
	workers.Wait()
	if got := calls.Load(); got != 1 {
		t.Fatalf("cold concurrent profile discoveries made %d Portal requests, want 1", got)
	}

	cache := localGrayCache(configDir, employeeProfile, "")
	writeTestGraySnapshot(t, cache, cli.GrayGrants{Products: []string{"dingtalk-tag"}}, time.Now().Add(-time.Second))
	unavailable.Store(true)
	var lockAttempts atomic.Int32
	testseam.Swap(t, &grayDiscoveryLock, func(ctx context.Context, lockDir string) (*authpkg.DualLock, error) {
		if lockAttempts.Add(1) == 2 {
			close(failedRefreshWaiter)
		}
		return authpkg.AcquireDualLock(ctx, lockDir)
	})
	for range 2 {
		workers.Go(func() {
			grants, err := discover()
			if err == nil || len(grants.Products) != 0 {
				t.Errorf("concurrent failed profile refresh granted access: %v, %v", grants, err)
			}
		})
	}
	workers.Wait()
	if got := calls.Load(); got != 2 {
		t.Fatalf("concurrent failed profile discoveries made %d Portal requests, want 2 total", got)
	}
	unavailable.Store(false)
	if grants, err := discover(); err != nil || !slices.Contains(grants.Products, "dingtalk-tag") || calls.Load() != 3 {
		t.Fatalf("next profile discovery could not retry immediately: %v, %v, calls=%d", grants, err, calls.Load())
	}
}

func TestCrossPlatformCoverageEmployeeLeaseColdProfileGrayExecute(t *testing.T) {
	t.Cleanup(CloseFileLogger)
	for _, granted := range []bool{true, false} {
		name := "denied"
		if granted {
			name = "granted"
		}
		t.Run(name, func(t *testing.T) {
			configDir, _, employeeProfile, _ := setupDingTalkTagGrayProfiles(t)
			previousProfile := authpkg.RuntimeProfile()
			t.Cleanup(func() { authpkg.SetRuntimeProfile(previousProfile) })
			const agentUUID = "cold-lease-employee"

			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				products := "[]"
				if granted && r.Header.Get("x-user-access-token") == "employee-token" {
					products = `["dingtalk-tag"]`
				}
				fmt.Fprintf(w, `{"grayProducts":%s,"grayCommands":[],"ttlSeconds":300}`, products)
			}))
			t.Cleanup(server.Close)
			t.Cleanup(authpkg.PushMCPBaseURLOverride(server.URL))

			digest := fmt.Sprintf("%x", sha256.Sum256([]byte(employeeProfile)))
			bindingDir := filepath.Join(configDir, "digital-employees")
			if err := os.MkdirAll(bindingDir, 0700); err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(map[string]any{
				"schemaVersion": 1, "agentUuid": agentUUID, "dwsProfile": employeeProfile,
				"operatorOpenDingTalkId": "lease-operator", "channel": "dsh",
				"bindingRevision": 3, "bindingState": "bound", "desiredState": "running",
				"runtimeBindingId": "lease-binding",
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(bindingDir, digest+".json"), raw, 0600); err != nil {
				t.Fatal(err)
			}

			args := []string{"dws", "--profile", employeeProfile, "dingtalk-tag", "connect", "--agent-uuid", agentUUID,
				"--channel", "dsh", "--local-lease", "--binding-revision", "3", "--runtime-instance-id",
				"11111111-1111-4111-8111-111111111111", "--yes", "--format", "json"}
			testseam.Swap(t, &os.Args, args)
			var stdout, stderr bytes.Buffer
			newRoot := rootNewRootCommandWithEngine
			testseam.Swap(t, &rootNewRootCommandWithEngine, func(ctx context.Context, engine *pipeline.Engine) *cobra.Command {
				root := newRoot(ctx, engine)
				root.SetIn(strings.NewReader("released\n"))
				root.SetOut(&stdout)
				root.SetErr(&stderr)
				return root
			})

			code := Execute()
			if calls.Load() != 1 {
				t.Fatalf("cold --profile Execute() made %d Portal requests, want 1", calls.Load())
			}
			guard := filepath.Join(bindingDir, "employee-"+digest, "lease-guard.json")
			if granted {
				var envelope struct {
					Outcome string         `json:"outcome"`
					Data    map[string]any `json:"data"`
				}
				if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
					t.Fatalf("granted cold lease invalid JSON: code=%d err=%v stdout=%s stderr=%s", code, err, stdout.String(), stderr.String())
				}
				if code != 0 || envelope.Outcome != "success" || envelope.Data["status"] != "released" || envelope.Data["dwsProfile"] != employeeProfile {
					t.Fatalf("granted cold lease failed: code=%d envelope=%#v stderr=%s", code, envelope, stderr.String())
				}
				if strings.Count(stderr.String(), "[employee] leased") != 1 {
					t.Fatalf("granted cold lease missing lease announcement: %s", stderr.String())
				}
				if _, err := os.Stat(guard); !os.IsNotExist(err) {
					t.Fatalf("granted cold lease retained guard: %v", err)
				}
			} else {
				if code != 3 {
					t.Fatalf("denied cold lease exit=%d, want 3 (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
				}
				if strings.Contains(stderr.String(), "[employee] leased") {
					t.Fatalf("denied cold lease unexpectedly entered lease execution: %s", stderr.String())
				}
				if _, err := os.Stat(guard); !os.IsNotExist(err) {
					t.Fatalf("denied cold lease created guard: %v", err)
				}
				if cached, ok := readGrayCache(localGrayCache(configDir, employeeProfile, "")); !ok || len(cached.Products) != 0 {
					t.Fatalf("denied cold lease did not cache confirmed denial: grants=%#v ok=%v", cached, ok)
				}
			}
		})
	}
}

func TestCrossPlatformCoverageDingTalkTagGrayRootHelpAndSchemaSummary(t *testing.T) {
	t.Cleanup(CloseFileLogger)
	for _, granted := range []bool{false, true} {
		name := "denied"
		if granted {
			name = "granted"
		}
		t.Run(name, func(t *testing.T) {
			access := func(*GlobalFlags) cli.GrayAccess {
				return func(_ *cobra.Command, _ cli.GrayMode) (cli.GrayGrants, error) {
					if granted {
						return cli.GrayGrants{Products: []string{"dingtalk-tag"}}, nil
					}
					return cli.GrayGrants{}, nil
				}
			}

			// Verify root --help visibility (post hideNonDirectRuntimeCommands + gray pruning).
			helpCtx := context.WithValue(context.Background(), grayProcessArgsKey{}, []string{"--help"})
			helpRoot := newRootWithGrayAccess(helpCtx, nil, false, false, false, access)
			var helpOut bytes.Buffer
			helpRoot.SetOut(&helpOut)
			helpRoot.SetErr(&helpOut)
			renderRootHelp(helpRoot)
			hasHelpEntry := strings.Contains(helpOut.String(), "dingtalk-tag")
			if hasHelpEntry != granted {
				t.Fatalf("root --help contains dingtalk-tag=%v, want %v", hasHelpEntry, granted)
			}

			// Verify `dws schema dingtalk-tag --summary --format json` matches grant state.
			summaryArgs := []string{"schema", "dingtalk-tag", "--summary", "--format", "json"}
			summaryCtx := context.WithValue(context.Background(), grayProcessArgsKey{}, summaryArgs)
			summaryRoot := newRootWithGrayAccess(summaryCtx, nil, false, false, false, access)
			var summaryOut, summaryErr bytes.Buffer
			summaryRoot.SetOut(&summaryOut)
			summaryRoot.SetErr(&summaryErr)
			summaryRoot.SetArgs(summaryArgs)
			err := summaryRoot.Execute()
			if !granted {
				if err != nil || strings.TrimSpace(summaryOut.String()) != "[]" {
					t.Fatalf("denied schema dingtalk-tag --summary err=%v out=%q, want empty JSON array []", err, summaryOut.String())
				}
				return
			}
			if err != nil {
				t.Fatalf("granted schema dingtalk-tag --summary failed: %v (stderr=%s)", err, summaryErr.String())
			}
			var items []struct {
				Path string `json:"cliPath"`
			}
			if err := json.Unmarshal(summaryOut.Bytes(), &items); err != nil {
				t.Fatalf("unmarshal schema summary: %v (out=%s)", err, summaryOut.String())
			}
			if len(items) == 0 {
				t.Fatalf("granted schema dingtalk-tag --summary returned empty list (out=%s)", summaryOut.String())
			}
			var paths []string
			for _, item := range items {
				paths = append(paths, item.Path)
			}
			for _, want := range []string{"dws dingtalk-tag manage list", "dws dingtalk-tag connect"} {
				if !slices.Contains(paths, want) {
					t.Fatalf("granted schema summary missing %q (got %d items)", want, len(items))
				}
			}
		})
	}
}

func TestCrossPlatformCoverageGraySplitsTokenResolveAndFetchTimeout(t *testing.T) {
	t.Cleanup(CloseFileLogger)
	configDir, _, employeeProfile, _ := setupDingTalkTagGrayProfiles(t)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("x-user-access-token") != "refreshed-employee-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, `{"grayProducts":["dingtalk-tag"],"grayCommands":[],"ttlSeconds":300}`)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(authpkg.PushMCPBaseURLOverride(server.URL))

	t.Run("slow token refresh does not exhaust gray fetch timeout", func(t *testing.T) {
		testseam.Swap(t, &grayTokenResolveTimeout, 2*time.Second)
		testseam.Swap(t, &grayFetchTimeout, 120*time.Millisecond)
		testseam.Swap(t, &grayTokenResolver, func(ctx context.Context, dir, _, _ string) (AccessTokenSnapshot, error) {
			// Exceed grayFetchTimeout while staying well within grayTokenResolveTimeout.
			select {
			case <-time.After(180 * time.Millisecond):
			case <-ctx.Done():
				return AccessTokenSnapshot{}, ctx.Err()
			}
			refreshed := &authpkg.TokenData{
				CorpID:      "gray-org",
				UserID:      "employee",
				AccessToken: "refreshed-employee-token",
				ExpiresAt:   time.Now().Add(time.Hour),
			}
			if err := authpkg.SaveLoginTokenData(dir, refreshed); err != nil {
				return AccessTokenSnapshot{}, err
			}
			return AccessTokenSnapshot{AccessToken: refreshed.AccessToken}, nil
		})

		cmd := &cobra.Command{Use: "dws"}
		cmd.SetContext(context.Background())
		grants, err := newGrayAccess(&GlobalFlags{Profile: employeeProfile})(cmd, cli.GrayDiscover)
		if err != nil {
			t.Fatalf("newGrayAccess() after slow refresh failed: %v", err)
		}
		if !slices.Contains(grants.Products, "dingtalk-tag") || calls.Load() != 1 {
			t.Fatalf("grants=%+v calls=%d, want dingtalk-tag with 1 Portal call", grants, calls.Load())
		}
		if cached, ok := readGrayCache(localGrayCache(configDir, employeeProfile, "")); !ok || !slices.Contains(cached.Products, "dingtalk-tag") {
			t.Fatalf("expected refreshed grant to persist in cache, got %+v ok=%v", cached, ok)
		}
	})

	t.Run("stalled token refresh stays bounded by token resolve timeout", func(t *testing.T) {
		callsBefore := calls.Load()
		testseam.Swap(t, &grayTokenResolveTimeout, 50*time.Millisecond)
		testseam.Swap(t, &grayFetchTimeout, time.Second)
		testseam.Swap(t, &grayTokenResolver, func(ctx context.Context, _, _, _ string) (AccessTokenSnapshot, error) {
			<-ctx.Done()
			return AccessTokenSnapshot{}, ctx.Err()
		})

		cmd := &cobra.Command{Use: "dws"}
		cmd.SetContext(context.Background())
		_, err := newGrayAccess(&GlobalFlags{Profile: employeeProfile})(cmd, cli.GrayExecute)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("stalled refresh error = %v, want context.DeadlineExceeded", err)
		}
		if calls.Load() != callsBefore {
			t.Fatalf("stalled refresh unexpectedly called Portal (calls=%d -> %d)", callsBefore, calls.Load())
		}
	})
}

func TestCrossPlatformCoverageDingTalkTagDefaultProfileColdAndExpiredRefresh(t *testing.T) {
	t.Cleanup(CloseFileLogger)
	configDir, supervisorProfile, employeeProfile, _ := setupDingTalkTagGrayProfiles(t)
	var calls atomic.Int32
	var revoked atomic.Bool
	var unavailable atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if unavailable.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		products := "[]"
		if !revoked.Load() && r.Header.Get("x-user-access-token") == "supervisor-token" {
			products = `["dingtalk-tag"]`
		}
		fmt.Fprintf(w, `{"grayProducts":%s,"grayCommands":[],"ttlSeconds":900}`, products)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(authpkg.PushMCPBaseURLOverride(server.URL))

	visible := func(args ...string) bool {
		t.Helper()
		return probeGraySurfaceArgs(t, "dingtalk-tag", args...)
	}

	// Cold offline invocations on default profile must not hit Portal or expose dingtalk-tag.
	for _, args := range [][]string{
		{"--help"},
		{"--unknown-root-flag", "dingtalk-tag"},
		{"dingtalk-tag"},
		{"dingtalk-tag", "manage"},
		{"dingtalk-tag", "--help"},
		{"dingtalk-tag", "manage", "list", "-h"},
		{"dingtalk-tag", "manage", "list", "--mock"},
		{"dingtalk-tag", "manage", "list", "--dry-run"},
		{"dingtalk-tag", "manage", "list", "--unknown-flag"},
		{"contact", "user", "get-self"},
		{"__complete", "dingtalk-tag"},
		{"schema"},
		{"schema", "list"},
		{"schema", "--all", "dingtalk-tag"},
		{"schema", "--cli-path", "dingtalk-tag manage list", "extra"},
		{"schema", "dingtalk-tag", "--help"},
		{"schema", "dingtalk-tag", "--mock"},
		{"schema", "dingtalk-tag", "--dry-run"},
	} {
		if visible(args...) || calls.Load() != 0 {
			t.Fatalf("offline args=%v unexpectedly queried Portal or exposed dingtalk-tag (calls=%d)", args, calls.Load())
		}
	}

	// Cold runnable default-profile execution (including runnable parent `connect`) warms the default profile cache without polluting other profiles.
	if !visible("dingtalk-tag", "connect", "--agent-uuid", "u1", "--channel", "dsh", "--yes") || calls.Load() != 1 {
		t.Fatalf("cold default-profile runnable connect did not warm grant (calls=%d)", calls.Load())
	}
	supCache := localGrayCache(configDir, supervisorProfile, "")
	if remaining := time.Until(readGraySnapshot(supCache).Expires); remaining <= 0 || remaining > 5*time.Minute {
		t.Fatalf("unexpected default-profile grant lifetime: %v", remaining)
	}
	if _, ok := readGrayCache(localGrayCache(configDir, employeeProfile, "")); ok {
		t.Fatal("default-profile discovery polluted employee gray cache")
	}

	// Hot follow-up commands reuse cache with 0 Portal requests.
	for _, args := range [][]string{
		{"dingtalk-tag", "manage", "list", "--format", "json"},
		{"dingtalk-tag", "connect", "list", "--format", "json"},
		{"schema", "dingtalk-tag", "--summary", "--format", "json"},
		{"dingtalk-tag", "--help"},
	} {
		if !visible(args...) || calls.Load() != 1 {
			t.Fatalf("hot default-profile args=%v failed or made extra Portal call (calls=%d)", args, calls.Load())
		}
	}

	// Public GraySurface keeps schema discovery strictly offline (GrayCached):
	// expired cache fails closed on schema queries without calling Portal, while
	// executing a runnable command refreshes the grant and restores schema summary.
	writeTestGraySnapshot(t, supCache, cli.GrayGrants{Products: []string{"dingtalk-tag"}}, time.Now().Add(-time.Second))
	if visible("schema", "dingtalk-tag", "--summary", "--format", "json") || calls.Load() != 1 {
		t.Fatalf("expired schema summary unexpectedly exposed dingtalk-tag or queried Portal (calls=%d)", calls.Load())
	}
	if !visible("dingtalk-tag", "manage", "list", "--format", "json") || calls.Load() != 2 {
		t.Fatalf("expired runnable dingtalk-tag command did not refresh grant (calls=%d)", calls.Load())
	}
	summaryArgs := []string{"schema", "dingtalk-tag", "--summary", "--format", "json"}
	summaryRoot := newRootWithGrayAccess(context.WithValue(context.Background(), grayProcessArgsKey{}, summaryArgs), nil, false, false, false, newGrayAccess)
	var out, errBuf bytes.Buffer
	summaryRoot.SetOut(&out)
	summaryRoot.SetErr(&errBuf)
	summaryRoot.SetArgs(summaryArgs)
	if err := summaryRoot.Execute(); err != nil {
		t.Fatalf("warm schema dingtalk-tag --summary failed: %v (stderr=%s)", err, errBuf.String())
	}
	if calls.Load() != 2 || !strings.Contains(out.String(), "dws dingtalk-tag manage list") {
		t.Fatalf("warm schema summary output missing commands (calls=%d out=%s)", calls.Load(), out.String())
	}

	// Revoked default profile after TTL expiry caches denial and fails closed without repeated Portal hits.
	revoked.Store(true)
	writeTestGraySnapshot(t, supCache, cli.GrayGrants{Products: []string{"dingtalk-tag"}}, time.Now().Add(-time.Second))
	if visible("dingtalk-tag", "manage", "list", "--format", "json") || calls.Load() != 3 {
		t.Fatalf("revoked expired default profile stayed visible (calls=%d)", calls.Load())
	}
	if visible("dingtalk-tag", "manage", "list", "--format", "json") || calls.Load() != 3 {
		t.Fatalf("cached default-profile denial made extra Portal request (calls=%d)", calls.Load())
	}

	// Unavailable Portal after TTL expiry stays fail-closed.
	unavailable.Store(true)
	writeTestGraySnapshot(t, supCache, cli.GrayGrants{Products: []string{"dingtalk-tag"}}, time.Now().Add(-time.Second))
	if visible("dingtalk-tag", "manage", "list", "--format", "json") || calls.Load() != 4 {
		t.Fatalf("unavailable Portal exposed dingtalk-tag (calls=%d)", calls.Load())
	}

	// Unlogged workspace stays fail-closed with 0 Portal requests.
	emptyConfig := t.TempDir()
	emptyKeychain := filepath.Join(emptyConfig, "keychain")
	t.Setenv("DWS_CONFIG_DIR", emptyConfig)
	t.Setenv("DWS_KEYCHAIN_DIR", emptyKeychain)
	t.Setenv(keychain.TestNamespaceEnv, emptyKeychain)
	if visible("dingtalk-tag", "manage", "list", "--format", "json") || visible("schema", "dingtalk-tag", "--summary") || calls.Load() != 4 {
		t.Fatalf("unlogged default profile unexpectedly called Portal or exposed dingtalk-tag (calls=%d)", calls.Load())
	}
}

func TestCrossPlatformCoverageECDefaultProfileColdStartAndOfflinePaths(t *testing.T) {
	t.Cleanup(CloseFileLogger)
	configDir, supervisorProfile, employeeProfile, _ := setupDingTalkTagGrayProfiles(t)
	var calls atomic.Int32
	var revoked atomic.Bool
	var unavailable atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if unavailable.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		products := "[]"
		if !revoked.Load() && r.Header.Get("x-user-access-token") == "supervisor-token" {
			products = `["ec"]`
		}
		fmt.Fprintf(w, `{"grayProducts":%s,"grayCommands":[],"ttlSeconds":900}`, products)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(authpkg.PushMCPBaseURLOverride(server.URL))

	ecVisible := func(args ...string) bool {
		t.Helper()
		return probeGraySurfaceArgs(t, "ec", args...)
	}

	// Cold offline invocations on default profile must not hit Portal or expose ec.
	for _, args := range [][]string{
		{"--help"},
		{"ec"},
		{"ec", "acl"},
		{"ec", "--help"},
		{"ec", "acl", "ls", "-h"},
		{"ec", "acl", "ls", "--mock"},
		{"ec", "acl", "ls", "--dry-run"},
		{"ec", "acl", "ls", "--unknown-flag"},
		{"__complete", "ec"},
		{"schema"},
		{"schema", "list"},
		{"schema", "ec", "--help"},
		{"schema", "ec", "--mock"},
		{"schema", "ec", "--dry-run"},
	} {
		if ecVisible(args...) || calls.Load() != 0 {
			t.Fatalf("offline ec args=%v unexpectedly queried Portal or exposed ec (calls=%d)", args, calls.Load())
		}
	}

	// Cold runnable default-profile execution warms the default profile cache without leaking to employee or dingtalk-tag.
	if !ecVisible("ec", "acl", "ls", "--context-set", "cs1", "--format", "json") || calls.Load() != 1 {
		t.Fatalf("cold default-profile ec command did not warm grant (calls=%d)", calls.Load())
	}
	supCache := localGrayCache(configDir, supervisorProfile, "")
	if grants, ok := readGrayCache(supCache); !ok || len(grants.Products) != 1 || grants.Products[0] != "ec" {
		t.Fatalf("default-profile ec cache = %#v (ok=%v), want [ec]", grants, ok)
	}
	if _, ok := readGrayCache(localGrayCache(configDir, employeeProfile, "")); ok {
		t.Fatal("default-profile ec discovery polluted employee gray cache")
	}

	// Hot follow-up ec commands reuse cache with 0 extra Portal calls.
	for _, args := range [][]string{
		{"ec", "ls", "--format", "json"},
		{"schema", "ec", "--summary", "--format", "json"},
		{"ec", "--help"},
	} {
		if !ecVisible(args...) || calls.Load() != 1 {
			t.Fatalf("hot default-profile ec args=%v failed or hit Portal (calls=%d)", args, calls.Load())
		}
	}

	// Expired default-profile cache keeps schema offline and refreshes on runnable command; fails closed on revocation / 503.
	writeTestGraySnapshot(t, supCache, cli.GrayGrants{Products: []string{"ec"}}, time.Now().Add(-time.Second))
	if ecVisible("schema", "ec", "--summary", "--format", "json") || calls.Load() != 1 {
		t.Fatalf("expired schema ec --summary unexpectedly queried Portal or exposed ec (calls=%d)", calls.Load())
	}
	revoked.Store(true)
	writeTestGraySnapshot(t, supCache, cli.GrayGrants{Products: []string{"ec"}}, time.Now().Add(-time.Second))
	if ecVisible("ec", "acl", "ls", "--context-set", "cs1", "--format", "json") || calls.Load() != 2 {
		t.Fatalf("revoked expired default profile kept ec visible (calls=%d)", calls.Load())
	}
	unavailable.Store(true)
	writeTestGraySnapshot(t, supCache, cli.GrayGrants{Products: []string{"ec"}}, time.Now().Add(-time.Second))
	if ecVisible("ec", "acl", "ls", "--context-set", "cs1", "--format", "json") || calls.Load() != 3 {
		t.Fatalf("unavailable Portal exposed ec (calls=%d)", calls.Load())
	}
}

type recordingMultiProfileFallback struct {
	mu    sync.Mutex
	calls []string
}

func (f *recordingMultiProfileFallback) Run(_ context.Context, invocation executor.Invocation) (executor.Result, error) {
	profile := authpkg.RuntimeProfile()
	f.mu.Lock()
	f.calls = append(f.calls, profile+"|"+invocation.CanonicalProduct+"|"+invocation.Tool)
	f.mu.Unlock()
	invocation.Implemented = true
	return executor.Result{
		Invocation: invocation,
		Response: map[string]any{
			"content": map[string]any{
				"runtimeProfile": profile,
				"tool":           invocation.Tool,
			},
		},
	}, nil
}

func (f *recordingMultiProfileFallback) reset() {
	f.mu.Lock()
	f.calls = nil
	f.mu.Unlock()
}

func (f *recordingMultiProfileFallback) snapshot() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func TestCrossPlatformCoverageDingTalkTagMultiProfileCLIDispatch(t *testing.T) {
	t.Cleanup(CloseFileLogger)
	configDir, supervisorProfile, employeeProfile, deniedProfile := setupDingTalkTagGrayProfiles(t)
	var calls atomic.Int32
	var unavailable atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if unavailable.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		switch r.Header.Get("x-user-access-token") {
		case "supervisor-token":
			fmt.Fprint(w, `{"grayProducts":["dingtalk-tag","ec"],"grayCommands":["cmd.a","cmd.b"],"ttlSeconds":300}`)
		case "employee-token":
			fmt.Fprint(w, `{"grayProducts":["dingtalk-tag"],"grayCommands":["cmd.b","cmd.c"],"ttlSeconds":180}`)
		case "comma-token":
			fmt.Fprint(w, `{"grayProducts":["dingtalk-tag"],"grayCommands":[],"ttlSeconds":300}`)
		default:
			fmt.Fprint(w, `{"grayProducts":[],"grayCommands":[],"ttlSeconds":300}`)
		}
	}))
	t.Cleanup(server.Close)
	t.Cleanup(authpkg.PushMCPBaseURLOverride(server.URL))

	fallback := &recordingMultiProfileFallback{}
	testseam.Swap(t, &rootNewCommandRunnerWithFlags, func(flags *GlobalFlags) executor.Runner {
		return &runtimeRunner{globalFlags: flags, fallback: fallback}
	})

	runCLI := func(args ...string) (string, string, error) {
		t.Helper()
		fallback.reset()
		normalized, _ := normalizeProfileFlagArgs(args)
		captureFile, err := os.CreateTemp(t.TempDir(), "multi-profile-out-*.txt")
		if err != nil {
			t.Fatal(err)
		}
		origStdout := os.Stdout
		origCaller := helpers.GetCaller()
		os.Stdout = captureFile
		defer func() {
			os.Stdout = origStdout
			helpers.InitDeps(origCaller)
			_ = captureFile.Close()
		}()
		ctx := context.WithValue(context.Background(), grayProcessArgsKey{}, normalized)
		root := newRootWithGrayAccess(ctx, nil, false, false, false, newGrayAccess)
		var stderr bytes.Buffer
		root.SetOut(captureFile)
		root.SetErr(&stderr)
		root.SetArgs(normalized)
		execErr := root.Execute()
		_, _ = captureFile.Seek(0, io.SeekStart)
		captured, _ := io.ReadAll(captureFile)
		return string(captured), stderr.String(), execErr
	}

	dualSelector := supervisorProfile + "," + employeeProfile

	// 1. Cold offline invocations for multi-profile must not query Portal or expose dingtalk-tag.
	if out, _, err := runCLI("--profile", dualSelector, "dingtalk-tag", "manage", "list", "-h"); (err != nil && !strings.Contains(err.Error(), `"dingtalk-tag"`)) || strings.Contains(out, "dingtalk-tag") || calls.Load() != 0 || len(fallback.snapshot()) != 0 {
		t.Fatalf("cold multi-profile -h unexpectedly exposed dingtalk-tag or hit Portal/runner: err=%v calls=%d dispatches=%v out=%s", err, calls.Load(), fallback.snapshot(), out)
	}
	for _, args := range [][]string{
		{"--profile", dualSelector, "dingtalk-tag", "manage", "list", "--mock"},
		{"--profile", dualSelector, "dingtalk-tag", "manage", "list", "--dry-run"},
	} {
		_, _, err := runCLI(args...)
		if err == nil || calls.Load() != 0 || len(fallback.snapshot()) != 0 {
			t.Fatalf("cold offline multi-profile args=%v unexpectedly succeeded or hit Portal/runner: err=%v calls=%d dispatches=%v", args, err, calls.Load(), fallback.snapshot())
		}
	}

	// 2. Cold dual-granted multi-profile invocation warms both per-identity caches and reaches runtimeRunner multi-profile dispatch.
	out, stderr, err := runCLI("--profile", dualSelector, "dingtalk-tag", "manage", "list", "--format", "json")
	if err != nil {
		t.Fatalf("dual-granted cold CLI invocation failed: %v (stderr=%s)", err, stderr)
	}
	if calls.Load() != 2 {
		t.Fatalf("dual-granted cold start Portal calls = %d, want 2", calls.Load())
	}
	dispatches := fallback.snapshot()
	if len(dispatches) != 2 ||
		dispatches[0] != supervisorProfile+"|deap-dev|list_digital_employees" ||
		dispatches[1] != employeeProfile+"|deap-dev|list_digital_employees" {
		t.Fatalf("unexpected multi-profile dispatches: %v", dispatches)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("unmarshal dual-granted JSON output failed: %v (raw=%s)", err, out)
	}
	if payload["multiProfile"] != true || payload["success"] != true {
		t.Fatalf("dual-granted output = %#v, want multiProfile=true success=true", payload)
	}
	profilesPayload, _ := payload["profiles"].([]any)
	if len(profilesPayload) != 2 {
		t.Fatalf("profiles payload len = %d, want 2 (%#v)", len(profilesPayload), payload)
	}

	// 3. Hot dual-granted follow-ups (including space-after-comma, schema --summary, and --help) reuse caches with 0 Portal calls.
	for _, args := range [][]string{
		{"--profile=" + dualSelector, "dingtalk-tag", "manage", "list", "--format", "json"},
		{"--profile", supervisorProfile + ",", employeeProfile, "dingtalk-tag", "manage", "list", "--format", "json"},
		{"--profile", dualSelector, "schema", "dingtalk-tag", "--summary", "--format", "json"},
		{"--profile", dualSelector, "dingtalk-tag", "--help"},
	} {
		gotOut, gotErr, execErr := runCLI(args...)
		if execErr != nil || calls.Load() != 2 {
			t.Fatalf("hot dual-granted args=%v failed: err=%v calls=%d stderr=%s", args, execErr, calls.Load(), gotErr)
		}
		if args[2] == "schema" && !strings.Contains(gotOut, "dws dingtalk-tag manage list") {
			t.Fatalf("hot dual-granted schema output missing dingtalk-tag manage list: %s", gotOut)
		}
	}
	// Intersection excludes ec because employeeProfile does not hold ec.
	if _, _, execErr := runCLI("--profile", dualSelector, "ec", "acl", "ls", "--format", "json"); execErr == nil {
		t.Fatal("dual-granted multi-profile unexpectedly exposed ec not granted to second profile")
	}

	// 4. Mixed grants (one side granted, one side ungranted) fail closed BEFORE dispatch in both orders, without polluting caches.
	for _, p := range []string{supervisorProfile, employeeProfile, deniedProfile} {
		_ = os.RemoveAll(localGrayCache(configDir, p, ""))
	}
	calls.Store(0)
	for i, selector := range []string{supervisorProfile + "," + deniedProfile, deniedProfile + "," + supervisorProfile} {
		_, _, execErr := runCLI("--profile", selector, "dingtalk-tag", "manage", "list", "--format", "json")
		var typed *apperrors.Error
		if !errors.As(execErr, &typed) || typed.Reason != "gray_not_enabled" {
			t.Fatalf("mixed-grant[%d] selector=%q error = %v, want gray_not_enabled", i, selector, execErr)
		}
		if len(fallback.snapshot()) != 0 {
			t.Fatalf("mixed-grant[%d] selector=%q leaked dispatch: %v", i, selector, fallback.snapshot())
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("mixed-grant Portal calls = %d, want 2 (cached on second order)", calls.Load())
	}
	if g, ok := readGrayCache(localGrayCache(configDir, supervisorProfile, "")); !ok || !slices.Contains(g.Products, "dingtalk-tag") {
		t.Fatalf("mixed-grant corrupted supervisor cache: %+v ok=%v", g, ok)
	}
	if g, ok := readGrayCache(localGrayCache(configDir, deniedProfile, "")); !ok || len(g.Products) != 0 {
		t.Fatalf("mixed-grant corrupted denied cache: %+v ok=%v", g, ok)
	}
	// Granted profile still executes cleanly in single-profile mode from its own warm cache.
	if _, stderr, execErr := runCLI("--profile", supervisorProfile, "dingtalk-tag", "manage", "list", "--format", "json"); execErr != nil || calls.Load() != 2 || len(fallback.snapshot()) != 1 {
		t.Fatalf("single supervisor after mixed-grant failed: err=%v calls=%d dispatches=%v stderr=%s", execErr, calls.Load(), fallback.snapshot(), stderr)
	}

	// 5. Direct CheckGrayExecution & GrayExecute enforce multi-profile grant intersection (including TTL & Commands).
	declRoot := newRootWithGrayAccess(context.Background(), nil, false, true, false, newGrayAccess)
	leaf, _, err := declRoot.Find([]string{"dingtalk-tag", "manage", "list"})
	if err != nil || leaf == nil {
		t.Fatalf("declaration tree missing dingtalk-tag manage list: %v", err)
	}
	execErr := cli.CheckGrayExecution(leaf, newGrayAccess(&GlobalFlags{Profile: supervisorProfile + "," + deniedProfile}))
	var typed *apperrors.Error
	if !errors.As(execErr, &typed) || typed.Reason != "gray_not_enabled" {
		t.Fatalf("CheckGrayExecution mixed grant error = %v, want gray_not_enabled", execErr)
	}
	liveGrants, err := newGrayAccess(&GlobalFlags{Profile: dualSelector})(leaf, cli.GrayExecute)
	if err != nil || !slices.Equal(liveGrants.Products, []string{"dingtalk-tag"}) || !slices.Equal(liveGrants.Commands, []string{"cmd.b"}) || liveGrants.TTL != 180 {
		t.Fatalf("GrayExecute dual intersection = %+v, err=%v", liveGrants, err)
	}
	mixedLiveGrants, err := newGrayAccess(&GlobalFlags{Profile: supervisorProfile + "," + deniedProfile})(leaf, cli.GrayExecute)
	if err != nil || len(mixedLiveGrants.Products) != 0 || len(mixedLiveGrants.Commands) != 0 {
		t.Fatalf("GrayExecute mixed intersection = %+v, err=%v", mixedLiveGrants, err)
	}

	// 6. Invalid multi-profile selectors fail closed in GrayCached and return errors in GrayDiscover/GrayExecute.
	for _, invalid := range []string{supervisorProfile + ",," + employeeProfile, supervisorProfile + ",missing-profile"} {
		if _, _, execErr := runCLI("--profile", invalid, "dingtalk-tag", "manage", "list", "--format", "json"); execErr == nil || len(fallback.snapshot()) != 0 {
			t.Fatalf("invalid multi-profile %q unexpectedly succeeded or dispatched: err=%v dispatches=%v", invalid, execErr, fallback.snapshot())
		}
		if g, err := newGrayAccess(&GlobalFlags{Profile: invalid})(leaf, cli.GrayCached); err != nil || len(g.Products) != 0 {
			t.Fatalf("GrayCached invalid %q = %+v, %v", invalid, g, err)
		}
		if _, err := newGrayAccess(&GlobalFlags{Profile: invalid})(leaf, cli.GrayDiscover); err == nil {
			t.Fatalf("GrayDiscover invalid %q accepted", invalid)
		}
	}

	// 7. Deduplicated alias targeting one identity queries Portal only once.
	_ = os.RemoveAll(localGrayCache(configDir, supervisorProfile, ""))
	calls.Store(0)
	if _, stderr, execErr := runCLI("--profile", supervisorProfile+","+supervisorProfile, "dingtalk-tag", "manage", "list", "--format", "json"); execErr != nil || calls.Load() != 1 {
		t.Fatalf("deduplicated multi-profile failed: err=%v calls=%d stderr=%s", execErr, calls.Load(), stderr)
	}

	// 8. A single profile whose local name contains a comma still resolves as a single profile.
	commaData := &authpkg.TokenData{
		CorpID:      "comma-org",
		UserID:      "comma-user",
		AccessToken: "comma-token",
		ExpiresAt:   time.Now().Add(time.Hour),
	}
	if err := authpkg.SaveLoginTokenData(configDir, commaData); err != nil {
		t.Fatal(err)
	}
	cfg, err := authpkg.LoadProfiles(configDir)
	if err != nil {
		t.Fatal(err)
	}
	for i := range cfg.Profiles {
		if cfg.Profiles[i].CorpID == "comma-org" {
			cfg.Profiles[i].Name = "alpha,beta"
		}
	}
	if err := authpkg.SaveProfiles(configDir, cfg); err != nil {
		t.Fatal(err)
	}
	if _, stderr, execErr := runCLI("--profile", "alpha,beta", "dingtalk-tag", "manage", "list", "--format", "json"); execErr != nil || len(fallback.snapshot()) != 1 {
		t.Fatalf("comma-named single profile failed: err=%v dispatches=%v stderr=%s", execErr, fallback.snapshot(), stderr)
	}

	// 9. Portal 503 during second profile refresh fails closed before dispatch.
	_ = os.RemoveAll(localGrayCache(configDir, employeeProfile, ""))
	unavailable.Store(true)
	if _, _, execErr := runCLI("--profile", dualSelector, "dingtalk-tag", "manage", "list", "--format", "json"); execErr == nil || len(fallback.snapshot()) != 0 {
		t.Fatalf("Portal 503 on second profile unexpectedly allowed dispatch: err=%v dispatches=%v", execErr, fallback.snapshot())
	}

	// 10. Direct helper edge coverage (nil root context, empty selections & duplicate grant items).
	if g, err := newGrayAccess(&GlobalFlags{Profile: supervisorProfile})(&cobra.Command{Use: "dws"}, cli.GrayCached); err != nil || !slices.Contains(g.Products, "dingtalk-tag") {
		t.Fatalf("nil-context GrayCached = %+v, %v", g, err)
	}
	if g, err := multiProfileGrayAccess(context.Background(), configDir, nil, cli.GrayCached); err != nil || len(g.Products) != 0 {
		t.Fatalf("empty selections = %+v, %v", g, err)
	}
	if g := intersectGrayGrants(nil); len(g.Products) != 0 || g.TTL != 0 {
		t.Fatalf("empty intersectGrayGrants = %+v", g)
	}
	dedup := intersectGrayGrants([]cli.GrayGrants{
		{Products: []string{"dingtalk-tag", "dingtalk-tag", "ec"}, Commands: []string{"c1", "c1"}, TTL: 100},
		{Products: []string{"dingtalk-tag"}, Commands: []string{"c1"}, TTL: 200},
	})
	if !slices.Equal(dedup.Products, []string{"dingtalk-tag"}) || !slices.Equal(dedup.Commands, []string{"c1"}) || dedup.TTL != 100 {
		t.Fatalf("dedup intersectGrayGrants = %+v", dedup)
	}
}

func writeLegacySkillDir(t *testing.T, dir, skillMD, refMD string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "references"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(skillMD), 0o600); err != nil {
		t.Fatal(err)
	}
	if refMD != "" {
		if err := os.WriteFile(filepath.Join(dir, "references", "manage.md"), []byte(refMD), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCrossPlatformCoverageDingTalkTagLegacyPublicSkillMigration(t *testing.T) {
	t.Cleanup(CloseFileLogger)
	const (
		legacySharedMD = "---\nname: dingtalk-shared\ndescription: shared\n---\nshared body\n"
		legacyTagMD    = "---\nname: dingtalk-tag\ndescription: legacy public tag\n---\nlegacy public dingtalk-tag v1\n"
		legacyTagRef   = "# legacy manage reference\n"
		customTagMD    = "---\nname: dingtalk-tag\ndescription: user custom tag\n---\nmy own custom dingtalk-tag skill\n"
	)

	type legacyFixture struct {
		home         string
		configDir    string
		canonical    string
		claudeSkills string
		cursorSkills string
		root         *cobra.Command
		ordinary     *cobra.Command
		supProfile   string
		deniedProf   string
	}

	setupLegacy := func(t *testing.T, withTagProvenance, withMultiTargets, filteredOnly bool) legacyFixture {
		t.Helper()
		home := t.TempDir()
		setTestHome(t, home)
		configDir := filepath.Join(home, ".dws")
		if err := os.MkdirAll(configDir, 0o700); err != nil {
			t.Fatal(err)
		}
		keychainDir := filepath.Join(configDir, "keychain")
		t.Setenv("DWS_CONFIG_DIR", configDir)
		t.Setenv("DWS_KEYCHAIN_DIR", keychainDir)
		t.Setenv("DWS_DISABLE_KEYCHAIN", "1")
		t.Setenv(keychain.TestNamespaceEnv, keychainDir)
		if runtime.GOOS == "windows" {
			t.Cleanup(func() { _ = keychain.RemoveAuthTokenEntries(keychain.Service) })
		}
		t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
		t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
		t.Setenv("DWS_ALLOW_HTTP_ENDPOINTS", "1")
		t.Setenv("DWS_TRUSTED_DOMAINS", "127.0.0.1")

		canonical := filepath.Join(home, ".agents", "skills")
		claudeSkills := filepath.Join(home, ".claude", "skills")
		cursorSkills := filepath.Join(home, ".cursor", "skills")
		for _, dir := range []string{canonical, claudeSkills, cursorSkills} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}

		// Seed public dingtalk-shared + legacy public dingtalk-tag across canonical (copy), claude (link), cursor (copy fallback).
		writeLegacySkillDir(t, filepath.Join(canonical, multiSharedSkill), legacySharedMD, "")
		writeLegacySkillDir(t, filepath.Join(canonical, "dingtalk-tag"), legacyTagMD, legacyTagRef)
		writeLegacySkillDir(t, filepath.Join(cursorSkills, multiSharedSkill), legacySharedMD, "")
		writeLegacySkillDir(t, filepath.Join(cursorSkills, "dingtalk-tag"), legacyTagMD, legacyTagRef)
		for _, name := range []string{multiSharedSkill, "dingtalk-tag"} {
			if err := skillSetupSymlink(filepath.Join(canonical, name), filepath.Join(claudeSkills, name)); err != nil {
				t.Fatal(err)
			}
		}

		sharedRec, err := skillprovenance.Build(multiSharedSkill, filepath.Join(canonical, multiSharedSkill), "v1.0.0", skillprovenance.SourceSkillSetup)
		if err != nil {
			t.Fatal(err)
		}
		managed := []skillprovenance.Record{sharedRec}
		official := []string{multiSharedSkill, "dingtalk-chat"}
		updated := []string{multiSharedSkill, "dingtalk-chat"}
		if withTagProvenance {
			tagRec, err := skillprovenance.Build("dingtalk-tag", filepath.Join(canonical, "dingtalk-tag"), "v1.0.0", skillprovenance.SourceSkillSetup)
			if err != nil {
				t.Fatal(err)
			}
			managed = append(managed, tagRec)
			official = append(official, "dingtalk-tag")
			updated = append(updated, "dingtalk-tag")
		}
		if filteredOnly {
			updated = []string{multiSharedSkill, "dingtalk-tag"}
		}
		st := skillstate.State{
			Version:        "v1.0.0",
			OfficialSkills: official,
			UpdatedSkills:  updated,
			ManagedSkills:  managed,
		}
		if withMultiTargets {
			for _, dir := range []string{canonical, claudeSkills, cursorSkills} {
				if target, ok := skillstate.ObserveMultiTarget(dir, canonical, multiSharedSkill); ok {
					st.MultiTargets = skillstate.MergeMultiTargets(st.MultiTargets, []skillstate.MultiTarget{target})
				}
			}
		}
		if err := skillstate.Write(home, st); err != nil {
			t.Fatal(err)
		}

		save := func(corp, user, token string) string {
			data := &authpkg.TokenData{CorpID: corp, UserID: user, AccessToken: token, ExpiresAt: time.Now().Add(time.Hour)}
			if err := authpkg.SaveLoginTokenData(configDir, data); err != nil {
				t.Fatal(err)
			}
			return authpkg.TokenProfileSelector(data)
		}
		supProfile := save("gray-org", "sup", "sup-token")
		deniedProf := save("other-org", "denied", "denied-token")
		if _, err := authpkg.SetCurrentProfile(configDir, supProfile); err != nil {
			t.Fatal(err)
		}

		root := newRootWithGrayAccess(context.Background(), nil, false, true, false, newGrayAccess)
		ordinary, _, err := root.Find([]string{"contact"})
		if err != nil || ordinary == nil {
			t.Fatalf("missing contact command: %v", err)
		}
		ordinary.SetErr(io.Discard)
		return legacyFixture{
			home:         home,
			configDir:    configDir,
			canonical:    canonical,
			claudeSkills: claudeSkills,
			cursorSkills: cursorSkills,
			root:         root,
			ordinary:     ordinary,
			supProfile:   supProfile,
			deniedProf:   deniedProf,
		}
	}

	assertExists := func(t *testing.T, path string, want bool) {
		t.Helper()
		_, err := os.Lstat(path)
		exists := err == nil
		if exists != want {
			t.Fatalf("path %s exists=%v, want %v (err=%v)", path, exists, want, err)
		}
	}
	clearLogin := func(t *testing.T, configDir string) {
		t.Helper()
		if err := authpkg.DeleteAllTokenData(configDir); err != nil {
			t.Fatalf("DeleteAllTokenData failed: %v", err)
		}
		if localGrayCache(configDir, "", "") != "" {
			t.Fatal("expected logged-out config dir to have empty gray cache")
		}
	}

	t.Run("binary upgrade only ungranted retires legacy public dingtalk-tag", func(t *testing.T) {
		fx := setupLegacy(t, true, true, false)
		cache := localGrayCache(fx.configDir, "", "")
		writeTestGraySnapshot(t, cache, cli.GrayGrants{}, time.Now().Add(time.Minute))

		if err := syncInstalledGraySkills(fx.ordinary, newGrayAccess(&GlobalFlags{})); err != nil {
			t.Fatalf("syncInstalledGraySkills(ungranted) failed: %v", err)
		}
		for _, base := range []string{fx.canonical, fx.claudeSkills, fx.cursorSkills} {
			assertExists(t, filepath.Join(base, "dingtalk-tag"), false)
			assertExists(t, filepath.Join(base, multiSharedSkill), true)
		}
	})

	t.Run("binary upgrade only granted migrates into gray and later revocation reclaims it", func(t *testing.T) {
		fx := setupLegacy(t, true, true, false)
		cache := localGrayCache(fx.configDir, "", "")
		writeTestGraySnapshot(t, cache, cli.GrayGrants{Products: []string{"dingtalk-tag"}}, time.Now().Add(time.Minute))

		if err := syncInstalledGraySkills(fx.ordinary, newGrayAccess(&GlobalFlags{})); err != nil {
			t.Fatalf("syncInstalledGraySkills(granted) failed: %v", err)
		}
		for _, base := range []string{fx.canonical, fx.claudeSkills, fx.cursorSkills} {
			body, err := os.ReadFile(filepath.Join(base, "dingtalk-tag", "SKILL.md"))
			if err != nil {
				t.Fatalf("missing migrated gray skill at %s: %v", base, err)
			}
			if strings.Contains(string(body), "legacy public dingtalk-tag v1") || !strings.Contains(string(body), "dws schema dingtalk-tag --summary") {
				t.Fatalf("skill at %s was not replaced by gray package: %s", base, string(body))
			}
		}
		_, scope, _ := installedGraySkillScope()
		st, err := readInstalledGraySkills(scope)
		if err != nil || len(st.Skills) != 3 {
			t.Fatalf("gray skill receipts = %+v, err=%v; want 3 tracked entries", st, err)
		}
		// Second sync while still granted is idempotent.
		if err := syncInstalledGraySkills(fx.ordinary, newGrayAccess(&GlobalFlags{})); err != nil {
			t.Fatalf("idempotent granted sync failed: %v", err)
		}
		// Revoke gray grant and verify all migrated targets are cleanly removed.
		writeTestGraySnapshot(t, cache, cli.GrayGrants{}, time.Now().Add(time.Minute))
		if err := syncInstalledGraySkills(fx.ordinary, newGrayAccess(&GlobalFlags{})); err != nil {
			t.Fatalf("syncInstalledGraySkills(revoked) failed: %v", err)
		}
		for _, base := range []string{fx.canonical, fx.claudeSkills, fx.cursorSkills} {
			assertExists(t, filepath.Join(base, "dingtalk-tag"), false)
			assertExists(t, filepath.Join(base, multiSharedSkill), true)
		}
		st, err = readInstalledGraySkills(scope)
		if err != nil || len(st.Skills) != 0 {
			t.Fatalf("revoked gray receipts not cleared: %+v, err=%v", st, err)
		}
	})

	t.Run("binary upgrade only without MultiTargets recovers targets and handles filtered ungranted and logout", func(t *testing.T) {
		// 1. Pre-MultiTargets full install recovers targets on granted -> revoked.
		fx := setupLegacy(t, true, false, false)
		cache := localGrayCache(fx.configDir, "", "")
		writeTestGraySnapshot(t, cache, cli.GrayGrants{Products: []string{"dingtalk-tag"}}, time.Now().Add(time.Minute))
		if err := syncInstalledGraySkills(fx.ordinary, newGrayAccess(&GlobalFlags{})); err != nil {
			t.Fatalf("sync without MultiTargets (granted) failed: %v", err)
		}
		assertExists(t, filepath.Join(fx.canonical, "dingtalk-tag"), true)
		assertExists(t, filepath.Join(fx.claudeSkills, "dingtalk-tag"), true)
		writeTestGraySnapshot(t, cache, cli.GrayGrants{}, time.Now().Add(time.Minute))
		if err := syncInstalledGraySkills(fx.ordinary, newGrayAccess(&GlobalFlags{})); err != nil {
			t.Fatalf("sync without MultiTargets (revoked) failed: %v", err)
		}
		assertExists(t, filepath.Join(fx.canonical, "dingtalk-tag"), false)
		assertExists(t, filepath.Join(fx.claudeSkills, "dingtalk-tag"), false)

		// 2. Filtered legacy install (MultiTargets empty, OfficialSkills != UpdatedSkills) retires when ungranted.
		fxFiltered := setupLegacy(t, true, false, true)
		filteredCache := localGrayCache(fxFiltered.configDir, "", "")
		writeTestGraySnapshot(t, filteredCache, cli.GrayGrants{}, time.Now().Add(time.Minute))
		if err := syncInstalledGraySkills(fxFiltered.ordinary, newGrayAccess(&GlobalFlags{})); err != nil {
			t.Fatalf("filtered ungranted sync failed: %v", err)
		}
		assertExists(t, filepath.Join(fxFiltered.canonical, "dingtalk-tag"), false)
		assertExists(t, filepath.Join(fxFiltered.claudeSkills, "dingtalk-tag"), false)
		assertExists(t, filepath.Join(fxFiltered.cursorSkills, "dingtalk-tag"), false)

		// 3. Binary upgrade only followed immediately by auth logout (identity change) retires legacy public dingtalk-tag.
		fxLogout := setupLegacy(t, true, false, true)
		unlock, err := beginInstalledGraySkillIdentityChange(context.Background())
		if err != nil {
			t.Fatalf("beginInstalledGraySkillIdentityChange failed: %v", err)
		}
		unlock()
		assertExists(t, filepath.Join(fxLogout.canonical, "dingtalk-tag"), false)
		assertExists(t, filepath.Join(fxLogout.claudeSkills, "dingtalk-tag"), false)

		// 4. Logged-out binary upgrade sync (cache == "") retires legacy public dingtalk-tag.
		fxLoggedOut := setupLegacy(t, true, false, true)
		if err := authpkg.DeleteAllTokenData(fxLoggedOut.configDir); err != nil {
			t.Fatal(err)
		}
		if err := syncInstalledGraySkills(fxLoggedOut.ordinary, newGrayAccess(&GlobalFlags{})); err != nil {
			t.Fatalf("logged-out sync failed: %v", err)
		}
		assertExists(t, filepath.Join(fxLoggedOut.canonical, "dingtalk-tag"), false)
		assertExists(t, filepath.Join(fxLoggedOut.claudeSkills, "dingtalk-tag"), false)
	})

	t.Run("user-owned and user-modified same-name dingtalk-tag skills are strictly preserved", func(t *testing.T) {
		// Variant A: No dingtalk-tag provenance in skills-state.json (pure user-owned same-name skill).
		fxUnowned := setupLegacy(t, false, true, false)
		cacheA := localGrayCache(fxUnowned.configDir, "", "")
		for _, grants := range []cli.GrayGrants{{}, {Products: []string{"dingtalk-tag"}}, {}} {
			writeTestGraySnapshot(t, cacheA, grants, time.Now().Add(time.Minute))
			if err := syncInstalledGraySkills(fxUnowned.ordinary, newGrayAccess(&GlobalFlags{})); err != nil {
				t.Fatalf("sync unowned (grants=%v) failed: %v", grants, err)
			}
			for _, base := range []string{fxUnowned.canonical, fxUnowned.claudeSkills, fxUnowned.cursorSkills} {
				body, err := os.ReadFile(filepath.Join(base, "dingtalk-tag", "SKILL.md"))
				if err != nil || !strings.Contains(string(body), "legacy public dingtalk-tag v1") {
					t.Fatalf("unowned same-name skill at %s was modified or deleted: err=%v body=%q", base, err, string(body))
				}
			}
		}

		// Variant B: Provenance exists, but user edited canonical SKILL.md (digest mismatch) -> preserve canonical + its link.
		fxEdited := setupLegacy(t, true, true, false)
		if err := os.WriteFile(filepath.Join(fxEdited.canonical, "dingtalk-tag", "SKILL.md"), []byte(customTagMD), 0o600); err != nil {
			t.Fatal(err)
		}
		cacheB := localGrayCache(fxEdited.configDir, "", "")
		for _, grants := range []cli.GrayGrants{{}, {Products: []string{"dingtalk-tag"}}, {}} {
			writeTestGraySnapshot(t, cacheB, grants, time.Now().Add(time.Minute))
			if err := syncInstalledGraySkills(fxEdited.ordinary, newGrayAccess(&GlobalFlags{})); err != nil {
				t.Fatalf("sync edited canonical (grants=%v) failed: %v", grants, err)
			}
			for _, base := range []string{fxEdited.canonical, fxEdited.claudeSkills} {
				body, err := os.ReadFile(filepath.Join(base, "dingtalk-tag", "SKILL.md"))
				if err != nil || string(body) != customTagMD {
					t.Fatalf("user-modified skill at %s was not preserved: err=%v body=%q", base, err, string(body))
				}
			}
		}

		// Variant C: Canonical is unmodified DWS copy, but ~/.claude/skills/dingtalk-tag is user's own custom dir.
		fxCustomAdapter := setupLegacy(t, true, true, false)
		if err := os.Remove(filepath.Join(fxCustomAdapter.claudeSkills, "dingtalk-tag")); err != nil {
			t.Fatal(err)
		}
		writeLegacySkillDir(t, filepath.Join(fxCustomAdapter.claudeSkills, "dingtalk-tag"), customTagMD, "")
		cacheC := localGrayCache(fxCustomAdapter.configDir, "", "")
		writeTestGraySnapshot(t, cacheC, cli.GrayGrants{}, time.Now().Add(time.Minute))
		if err := syncInstalledGraySkills(fxCustomAdapter.ordinary, newGrayAccess(&GlobalFlags{})); err != nil {
			t.Fatalf("sync custom adapter (ungranted) failed: %v", err)
		}
		assertExists(t, filepath.Join(fxCustomAdapter.canonical, "dingtalk-tag"), false)
		body, err := os.ReadFile(filepath.Join(fxCustomAdapter.claudeSkills, "dingtalk-tag", "SKILL.md"))
		if err != nil || string(body) != customTagMD {
			t.Fatalf("user custom adapter skill was not preserved: err=%v body=%q", err, string(body))
		}
	})

	t.Run("dangling legacy link and error paths", func(t *testing.T) {
		fx := setupLegacy(t, true, true, false)
		if err := os.RemoveAll(filepath.Join(fx.canonical, "dingtalk-tag")); err != nil {
			t.Fatal(err)
		}
		cache := localGrayCache(fx.configDir, "", "")
		writeTestGraySnapshot(t, cache, cli.GrayGrants{}, time.Now().Add(time.Minute))
		if err := syncInstalledGraySkills(fx.ordinary, newGrayAccess(&GlobalFlags{})); err != nil {
			t.Fatalf("dangling link cleanup failed: %v", err)
		}
		assertExists(t, filepath.Join(fx.claudeSkills, "dingtalk-tag"), false)

		// Error path coverage for adoptLegacyPublicGraySkills and identity change.
		fxErr := setupLegacy(t, true, true, false)
		_, scope, _ := installedGraySkillScope()
		targets, err := loadGraySkillTargets(fxErr.home)
		if err != nil || len(targets) == 0 {
			t.Fatalf("loadGraySkillTargets failed: %v len=%d", err, len(targets))
		}
		catalog := append([]graySkill{{Product: "x", Command: "x.cmd", Name: "cmd-skill"}}, describeGrayRoot(fxErr.root).skills...)

		// 1. State write error rolls back in-memory state.Skills.
		t.Run("state write error", func(t *testing.T) {
			var st installedGraySkills
			testseam.Swap(t, &writeGraySkillState, func(string, []byte) error { return fs.ErrPermission })
			if err := adoptLegacyPublicGraySkills(fxErr.home, scope, &st, targets, catalog); !errors.Is(err, fs.ErrPermission) || len(st.Skills) != 0 {
				t.Fatalf("expected rollback on state write error, got err=%v skills=%+v", err, st.Skills)
			}
		})

		// 2. Receipt read error on copy and link targets.
		t.Run("receipt read error", func(t *testing.T) {
			var st installedGraySkills
			testseam.Swap(t, &readGraySkillReceipt, func(string) (upgrade.SkillPathReceipt, error) {
				return upgrade.SkillPathReceipt{}, fs.ErrPermission
			})
			if err := adoptLegacyPublicGraySkills(fxErr.home, scope, &st, targets, catalog); !errors.Is(err, fs.ErrPermission) {
				t.Fatalf("expected copy receipt error, got %v", err)
			}
			linkOnly := []skillstate.MultiTarget{targets[len(targets)-1]}
			if err := os.RemoveAll(filepath.Join(fxErr.canonical, "dingtalk-tag")); err != nil {
				t.Fatal(err)
			}
			if err := adoptLegacyPublicGraySkills(fxErr.home, scope, &st, linkOnly, catalog); !errors.Is(err, fs.ErrPermission) {
				t.Fatalf("expected link receipt error, got %v", err)
			}
		})

		// 3. Unreadable link fails closed; relative symlink verifies cleanly.
		t.Run("link verification edges", func(t *testing.T) {
			testseam.Swap(t, &skillSetupReadlink, func(string) (string, error) { return "", fs.ErrPermission })
			if isVerifiedLegacyPublicSkillLink(filepath.Join(fxErr.claudeSkills, "dingtalk-tag"), fxErr.claudeSkills, filepath.Join(fxErr.canonical, "dingtalk-tag")) {
				t.Fatal("unreadable symlink must not verify as legacy public skill")
			}
		})
		relLink := filepath.Join(fxErr.claudeSkills, "dingtalk-tag-rel")
		canonicalTag := filepath.Join(fxErr.canonical, "dingtalk-tag")
		relTarget, err := filepath.Rel(fxErr.claudeSkills, canonicalTag)
		if err != nil {
			t.Fatal(err)
		}
		if err := skillSetupSymlink(skillSetupLinkTarget(canonicalTag, relTarget), relLink); err != nil {
			t.Fatal(err)
		}
		if !isVerifiedLegacyPublicSkillLink(relLink, fxErr.claudeSkills, canonicalTag) {
			t.Fatal("relative symlink to canonical did not verify")
		}

		// 5. beginInstalledGraySkillIdentityChange with populated MultiTargets retires legacy public dingtalk-tag.
		fxLogoutFull := setupLegacy(t, true, true, false)
		unlockFull, err := beginInstalledGraySkillIdentityChange(context.Background())
		if err != nil {
			t.Fatalf("beginInstalledGraySkillIdentityChange(full) failed: %v", err)
		}
		unlockFull()
		assertExists(t, filepath.Join(fxLogoutFull.canonical, "dingtalk-tag"), false)
		assertExists(t, filepath.Join(fxLogoutFull.claudeSkills, "dingtalk-tag"), false)
		if hasLegacyPublicGraySkillCandidate(fxLogoutFull.home, legacyPublicGraySkillCatalog()) {
			t.Fatal("retired legacy public skill still reported as candidate")
		}

		// 6. syncInstalledGraySkills surfaces adoptLegacyPublicGraySkills write errors cleanly.
		t.Run("sync adoption write error", func(t *testing.T) {
			fxSyncAdoptErr := setupLegacy(t, true, true, false)
			testseam.Swap(t, &writeGraySkillState, func(string, []byte) error { return fs.ErrPermission })
			_, scopeAdoptErr, _ := installedGraySkillScope()
			if err := os.MkdirAll(scopeAdoptErr, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(scopeAdoptErr, "state.json"), []byte(`{"legacy_migrated":true}`), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := syncInstalledGraySkills(fxSyncAdoptErr.ordinary, newGrayAccess(&GlobalFlags{})); !errors.Is(err, fs.ErrPermission) {
				t.Fatalf("syncInstalledGraySkills did not surface legacy adoption write error: %v", err)
			}
		})

		// 7. Helper edge cases: duplicate/command-only catalog entries and missing-on-disk candidate.
		t.Run("catalog and candidate helpers", func(t *testing.T) {
			testseam.Swap(t, &graySkillCatalog, []graySkill{
				{Product: "x", Command: "x.cmd", Name: "cmd-only"},
				{Product: "dingtalk-tag", Name: "dingtalk-tag"},
			})
			_ = legacyPublicGraySkillCatalog()
			_ = observeLegacyPublicSkillTargets(fxLogoutFull.home, []graySkill{{Product: "x", Command: "x.cmd", Name: "cmd-only"}})
			if hasLegacyPublicGraySkillCandidate(fxLogoutFull.home, []graySkill{
				{Product: "x", Command: "x.cmd", Name: "cmd-only"},
				{Product: "other", Name: "not-in-state"},
			}) {
				t.Fatal("unexpected candidate match for command-only or unmanaged skill")
			}
		})

		// 8. beginInstalledGraySkillIdentityChange surfaces target read error when legacy candidate exists.
		t.Run("identity change read error", func(t *testing.T) {
			_ = setupLegacy(t, true, true, false)
			origRead := skillSetupReadState
			var readCount atomic.Int32
			testseam.Swap(t, &skillSetupReadState, func(h string) (*skillstate.State, bool, error) {
				if readCount.Add(1) == 1 {
					return origRead(h)
				}
				return nil, false, fs.ErrPermission
			})
			if _, err := beginInstalledGraySkillIdentityChange(context.Background()); !errors.Is(err, fs.ErrPermission) {
				t.Fatalf("identity change did not surface target read error: %v", err)
			}
		})
	})

	t.Run("partial target invalidation retires legacy dingtalk-tag on sync, grant, revoke, and logout", func(t *testing.T) {
		// Variant A: Canonical remains valid, while Cursor (copy), Claude (link), and a custom recorded MultiTarget
		// lost dingtalk-shared and retain only DWS-provenance legacy dingtalk-tag.
		setupPartial := func(t *testing.T, addCustomTarget bool) (legacyFixture, string) {
			t.Helper()
			fx := setupLegacy(t, true, true, false)
			if err := os.RemoveAll(filepath.Join(fx.cursorSkills, multiSharedSkill)); err != nil {
				t.Fatal(err)
			}
			if err := os.RemoveAll(filepath.Join(fx.claudeSkills, multiSharedSkill)); err != nil {
				t.Fatal(err)
			}
			var customDir string
			if addCustomTarget {
				customDir = filepath.Join(fx.home, "custom-agent", "skills")
				writeLegacySkillDir(t, filepath.Join(customDir, "dingtalk-tag"), legacyTagMD, legacyTagRef)
				st, ok, err := skillSetupReadState(fx.home)
				if err != nil || !ok {
					t.Fatalf("read skills-state failed: ok=%v err=%v", ok, err)
				}
				st.MultiTargets = append(st.MultiTargets,
					skillstate.MultiTarget{Path: customDir, Method: skillstate.SkillCopy, Canonical: fx.canonical},
					skillstate.MultiTarget{Path: "relative-ignored", Method: skillstate.SkillCopy, Canonical: fx.canonical},
					skillstate.MultiTarget{Path: filepath.Join(fx.home, "foreign-canonical"), Method: skillstate.SkillCopy, Canonical: filepath.Join(fx.home, "other-canonical")},
				)
				if err := skillSetupWriteState(fx.home, *st); err != nil {
					t.Fatal(err)
				}
			}
			return fx, customDir
		}

		// 1. Ungranted sync retires legacy dingtalk-tag from valid canonical AND all invalidated targets.
		fxUngranted, customDir := setupPartial(t, true)
		cacheU := localGrayCache(fxUngranted.configDir, "", "")
		writeTestGraySnapshot(t, cacheU, cli.GrayGrants{}, time.Now().Add(time.Minute))
		if err := syncInstalledGraySkills(fxUngranted.ordinary, newGrayAccess(&GlobalFlags{})); err != nil {
			t.Fatalf("partial ungranted sync failed: %v", err)
		}
		for _, base := range []string{fxUngranted.canonical, fxUngranted.cursorSkills, fxUngranted.claudeSkills, customDir} {
			assertExists(t, filepath.Join(base, "dingtalk-tag"), false)
		}
		assertExists(t, filepath.Join(fxUngranted.canonical, multiSharedSkill), true)

		// 2. Granted sync retires legacy dingtalk-tag from invalidated targets and publishes new gray package ONLY to valid canonical;
		//    subsequent revoke cleans canonical as well.
		fxGranted, _ := setupPartial(t, false)
		cacheG := localGrayCache(fxGranted.configDir, "", "")
		writeTestGraySnapshot(t, cacheG, cli.GrayGrants{Products: []string{"dingtalk-tag"}}, time.Now().Add(time.Minute))
		if err := syncInstalledGraySkills(fxGranted.ordinary, newGrayAccess(&GlobalFlags{})); err != nil {
			t.Fatalf("partial granted sync failed: %v", err)
		}
		body, err := os.ReadFile(filepath.Join(fxGranted.canonical, "dingtalk-tag", "SKILL.md"))
		if err != nil || !strings.Contains(string(body), "dws schema dingtalk-tag --summary") {
			t.Fatalf("valid canonical did not receive new gray package: err=%v body=%q", err, string(body))
		}
		assertExists(t, filepath.Join(fxGranted.cursorSkills, "dingtalk-tag"), false)
		assertExists(t, filepath.Join(fxGranted.claudeSkills, "dingtalk-tag"), false)
		_, scopeG, _ := installedGraySkillScope()
		stG, err := readInstalledGraySkills(scopeG)
		if err != nil || len(stG.Skills) != 1 {
			t.Fatalf("expected 1 tracked gray skill (valid canonical only), got %+v err=%v", stG, err)
		}
		writeTestGraySnapshot(t, cacheG, cli.GrayGrants{}, time.Now().Add(time.Minute))
		if err := syncInstalledGraySkills(fxGranted.ordinary, newGrayAccess(&GlobalFlags{})); err != nil {
			t.Fatalf("partial revoke sync failed: %v", err)
		}
		assertExists(t, filepath.Join(fxGranted.canonical, "dingtalk-tag"), false)

		// 3. Logout / identity change retires legacy dingtalk-tag from valid canonical AND invalidated Cursor/Claude/custom targets.
		fxLogout, customLogoutDir := setupPartial(t, true)
		unlock, err := beginInstalledGraySkillIdentityChange(context.Background())
		if err != nil {
			t.Fatalf("partial identity change failed: %v", err)
		}
		unlock()
		for _, base := range []string{fxLogout.canonical, fxLogout.cursorSkills, fxLogout.claudeSkills, customLogoutDir} {
			assertExists(t, filepath.Join(base, "dingtalk-tag"), false)
		}

		// 4. Dangling legacy link in an invalidated target (canonical/dingtalk-tag already gone, canonical/dingtalk-shared valid).
		fxDangling, _ := setupPartial(t, false)
		if err := os.RemoveAll(filepath.Join(fxDangling.canonical, "dingtalk-tag")); err != nil {
			t.Fatal(err)
		}
		cacheD := localGrayCache(fxDangling.configDir, "", "")
		writeTestGraySnapshot(t, cacheD, cli.GrayGrants{}, time.Now().Add(time.Minute))
		if err := syncInstalledGraySkills(fxDangling.ordinary, newGrayAccess(&GlobalFlags{})); err != nil {
			t.Fatalf("partial dangling link sync failed: %v", err)
		}
		assertExists(t, filepath.Join(fxDangling.claudeSkills, "dingtalk-tag"), false)
		assertExists(t, filepath.Join(fxDangling.cursorSkills, "dingtalk-tag"), false)

		// 5. User-modified same-name skill in an invalidated target is strictly preserved while valid canonical is retired.
		fxUserMod, _ := setupPartial(t, false)
		if err := os.WriteFile(filepath.Join(fxUserMod.cursorSkills, "dingtalk-tag", "SKILL.md"), []byte(customTagMD), 0o600); err != nil {
			t.Fatal(err)
		}
		cacheM := localGrayCache(fxUserMod.configDir, "", "")
		writeTestGraySnapshot(t, cacheM, cli.GrayGrants{}, time.Now().Add(time.Minute))
		if err := syncInstalledGraySkills(fxUserMod.ordinary, newGrayAccess(&GlobalFlags{})); err != nil {
			t.Fatalf("partial user-modified sync failed: %v", err)
		}
		assertExists(t, filepath.Join(fxUserMod.canonical, "dingtalk-tag"), false)
		gotMod, err := os.ReadFile(filepath.Join(fxUserMod.cursorSkills, "dingtalk-tag", "SKILL.md"))
		if err != nil || string(gotMod) != customTagMD {
			t.Fatalf("user-modified skill in invalidated target was not preserved: err=%v body=%q", err, string(gotMod))
		}

		// 6. observeDanglingLegacyPublicSkillLink returns false when base cannot be resolved.
		testseam.Swap(t, &skillSetupEvalSymlinks, func(string) (string, error) { return "", fs.ErrPermission })
		if _, ok := observeDanglingLegacyPublicSkillLink(fxUserMod.claudeSkills, fxUserMod.canonical, "dingtalk-tag"); ok {
			t.Fatal("expected observeDanglingLegacyPublicSkillLink false on eval error")
		}
	})

	t.Run("canonical root deleted retires legacy physical copies and preserves user modified", func(t *testing.T) {
		setupCanonicalDeleted := func(t *testing.T, withCustomTarget, deleteAgentsParent bool) (legacyFixture, string) {
			t.Helper()
			fx := setupLegacy(t, true, true, false)
			var customDir string
			if withCustomTarget {
				customDir = filepath.Join(fx.home, "custom-agent-skills")
				writeLegacySkillDir(t, filepath.Join(customDir, "dingtalk-tag"), legacyTagMD, legacyTagRef)
				st, ok, err := skillSetupReadState(fx.home)
				if err != nil || !ok {
					t.Fatalf("read skills state: ok=%v err=%v", ok, err)
				}
				st.MultiTargets = append(st.MultiTargets,
					skillstate.MultiTarget{Path: customDir, Method: skillstate.SkillCopy, Canonical: fx.canonical},
				)
				if err := skillSetupWriteState(fx.home, *st); err != nil {
					t.Fatal(err)
				}
			}
			// Remove canonical root completely while adapter/custom physical copies remain.
			removeRoot := fx.canonical
			if deleteAgentsParent {
				removeRoot = filepath.Dir(fx.canonical)
			}
			if err := os.RemoveAll(removeRoot); err != nil {
				t.Fatal(err)
			}
			return fx, customDir
		}

		// 1. Ungranted sync retires legacy physical copies (Cursor + custom MultiTarget) and dangling Claude link even when ~/.agents/skills is completely gone.
		fxUngranted, customDir := setupCanonicalDeleted(t, true, true)
		cacheU := localGrayCache(fxUngranted.configDir, "", "")
		writeTestGraySnapshot(t, cacheU, cli.GrayGrants{}, time.Now().Add(time.Minute))
		if err := syncInstalledGraySkills(fxUngranted.ordinary, newGrayAccess(&GlobalFlags{})); err != nil {
			t.Fatalf("canonical-deleted ungranted sync failed: %v", err)
		}
		for _, base := range []string{fxUngranted.cursorSkills, fxUngranted.claudeSkills, customDir} {
			assertExists(t, filepath.Join(base, "dingtalk-tag"), false)
		}

		// 2. Logged-out sync (no active profile cache) retires legacy physical copies when canonical root is deleted.
		fxLoggedOut, customLoggedOutDir := setupCanonicalDeleted(t, true, false)
		clearLogin(t, fxLoggedOut.configDir)
		if err := syncInstalledGraySkills(fxLoggedOut.ordinary, newGrayAccess(&GlobalFlags{})); err != nil {
			t.Fatalf("canonical-deleted logged-out sync failed: %v", err)
		}
		for _, base := range []string{fxLoggedOut.cursorSkills, fxLoggedOut.claudeSkills, customLoggedOutDir} {
			assertExists(t, filepath.Join(base, "dingtalk-tag"), false)
		}

		// 3. Logout / identity change retires legacy physical copies and dangling links when canonical root is deleted.
		fxLogout, customLogoutDir := setupCanonicalDeleted(t, true, false)
		unlock, err := beginInstalledGraySkillIdentityChange(context.Background())
		if err != nil {
			t.Fatalf("canonical-deleted identity change failed: %v", err)
		}
		unlock()
		for _, base := range []string{fxLogout.cursorSkills, fxLogout.claudeSkills, customLogoutDir} {
			assertExists(t, filepath.Join(base, "dingtalk-tag"), false)
		}

		// 4. User-modified same-name physical copy is strictly preserved when canonical root is deleted.
		fxUserMod, customModDir := setupCanonicalDeleted(t, true, false)
		if err := os.WriteFile(filepath.Join(fxUserMod.cursorSkills, "dingtalk-tag", "SKILL.md"), []byte(customTagMD), 0o600); err != nil {
			t.Fatal(err)
		}
		cacheM := localGrayCache(fxUserMod.configDir, "", "")
		writeTestGraySnapshot(t, cacheM, cli.GrayGrants{}, time.Now().Add(time.Minute))
		if err := syncInstalledGraySkills(fxUserMod.ordinary, newGrayAccess(&GlobalFlags{})); err != nil {
			t.Fatalf("canonical-deleted user-modified sync failed: %v", err)
		}
		gotMod, err := os.ReadFile(filepath.Join(fxUserMod.cursorSkills, "dingtalk-tag", "SKILL.md"))
		if err != nil || string(gotMod) != customTagMD {
			t.Fatalf("user-modified physical copy was not preserved: err=%v body=%q", err, string(gotMod))
		}
		// Unmodified custom target copy and dangling link are still retired.
		assertExists(t, filepath.Join(customModDir, "dingtalk-tag"), false)
		assertExists(t, filepath.Join(fxUserMod.claudeSkills, "dingtalk-tag"), false)

		// 5. Edge guards for observeLegacyPublicSkillCopy and resolveSkillSetupPath.
		emptySkillDir := filepath.Join(fxUserMod.cursorSkills, "missing-doc-skill")
		if err := os.MkdirAll(emptySkillDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if _, ok := observeLegacyPublicSkillCopy(fxUserMod.cursorSkills, fxUserMod.canonical, "missing-doc-skill"); ok {
			t.Fatal("expected observeLegacyPublicSkillCopy false when SKILL.md is missing")
		}
		testseam.Swap(t, &skillSetupEvalSymlinks, func(string) (string, error) { return "", fs.ErrPermission })
		if _, ok := observeLegacyPublicSkillCopy(fxUserMod.cursorSkills, fxUserMod.canonical, "dingtalk-tag"); ok {
			t.Fatal("expected observeLegacyPublicSkillCopy false on eval error")
		}
		if got := resolveSkillSetupPath(fxUserMod.canonical); got != filepath.Clean(fxUserMod.canonical) {
			t.Fatalf("resolveSkillSetupPath fallback = %q, want %q", got, filepath.Clean(fxUserMod.canonical))
		}
	})

	t.Run("single-target skill setup adopts legacy gray skills before state overwrite", func(t *testing.T) {
		runSetup := func(t *testing.T, root *cobra.Command, args ...string) error {
			t.Helper()
			root.SetOut(io.Discard)
			root.SetErr(io.Discard)
			root.SetArgs(args)
			return root.Execute()
		}

		// 1. Exact repro: legacy public dingtalk-tag across canonical (copy), claude (link), cursor (copy),
		//    ungranted default profile, user runs unfiltered single-target `skill setup --target agents --mode multi --yes`.
		fxUngranted := setupLegacy(t, true, true, false)
		cacheU := localGrayCache(fxUngranted.configDir, "", "")
		writeTestGraySnapshot(t, cacheU, cli.GrayGrants{}, time.Now().Add(time.Minute))
		if err := runSetup(t, fxUngranted.root, "skill", "setup", "--target", "agents", "--mode", "multi", "--yes"); err != nil {
			t.Fatalf("single-target skill setup (ungranted) failed: %v", err)
		}
		for _, base := range []string{fxUngranted.canonical, fxUngranted.claudeSkills, fxUngranted.cursorSkills} {
			assertExists(t, filepath.Join(base, "dingtalk-tag"), false)
			assertExists(t, filepath.Join(base, multiSharedSkill), true)
		}
		stU, ok, err := skillSetupReadState(fxUngranted.home)
		if err != nil || !ok {
			t.Fatalf("read skills-state after setup: ok=%v err=%v", ok, err)
		}
		if skillstate.ManagedSkillNames(stU)["dingtalk-tag"] {
			t.Fatalf("skills-state must not retain gray product dingtalk-tag in ManagedSkills: %+v", stU.ManagedSkills)
		}
		_, scopeU, _ := installedGraySkillScope()
		grayStU, err := readInstalledGraySkills(scopeU)
		if err != nil || len(grayStU.Skills) != 0 {
			t.Fatalf("expected 0 remaining gray skill receipts after ungranted setup, got %+v err=%v", grayStU, err)
		}

		// 2. Pre-MultiTargets older install (withMultiTargets=false) + granted:
		//    single-target setup recovers MultiTargets before overwriting dingtalk-shared,
		//    adopts legacy copies, upgrades all 3 targets to gray package, survives repeated setup, and cleans up on revoke.
		fxGranted := setupLegacy(t, true, false, false)
		cacheG := localGrayCache(fxGranted.configDir, "", "")
		writeTestGraySnapshot(t, cacheG, cli.GrayGrants{Products: []string{"dingtalk-tag"}}, time.Now().Add(time.Minute))
		if err := runSetup(t, fxGranted.root, "skill", "setup", "--target", "agents", "--mode", "multi", "--yes"); err != nil {
			t.Fatalf("single-target skill setup (granted, pre-MultiTargets) failed: %v", err)
		}
		for _, base := range []string{fxGranted.canonical, fxGranted.claudeSkills, fxGranted.cursorSkills} {
			body, err := os.ReadFile(filepath.Join(base, "dingtalk-tag", "SKILL.md"))
			if err != nil || strings.Contains(string(body), "legacy public dingtalk-tag v1") || !strings.Contains(string(body), "dws schema dingtalk-tag --summary") {
				t.Fatalf("target %s did not receive upgraded gray package: err=%v body=%q", base, err, string(body))
			}
		}
		// Repeated single-target setup while granted must keep the gray skill intact.
		if err := runSetup(t, newRootWithGrayAccess(context.Background(), nil, false, true, false, newGrayAccess), "skill", "setup", "--target", "agents", "--mode", "multi", "--yes"); err != nil {
			t.Fatalf("repeated single-target skill setup (granted) failed: %v", err)
		}
		for _, base := range []string{fxGranted.canonical, fxGranted.claudeSkills, fxGranted.cursorSkills} {
			assertExists(t, filepath.Join(base, "dingtalk-tag"), true)
		}
		writeTestGraySnapshot(t, cacheG, cli.GrayGrants{}, time.Now().Add(time.Minute))
		if err := syncInstalledGraySkills(fxGranted.ordinary, newGrayAccess(&GlobalFlags{})); err != nil {
			t.Fatalf("revoke after single-target setup failed: %v", err)
		}
		for _, base := range []string{fxGranted.canonical, fxGranted.claudeSkills, fxGranted.cursorSkills} {
			assertExists(t, filepath.Join(base, "dingtalk-tag"), false)
		}

		// 3. Logged-out single-target setup retires all 3 legacy targets immediately offline.
		fxLoggedOut := setupLegacy(t, true, true, false)
		clearLogin(t, fxLoggedOut.configDir)
		if err := runSetup(t, fxLoggedOut.root, "skill", "setup", "--target", "agents", "--mode", "multi", "--yes"); err != nil {
			t.Fatalf("single-target skill setup (logged out) failed: %v", err)
		}
		for _, base := range []string{fxLoggedOut.canonical, fxLoggedOut.claudeSkills, fxLoggedOut.cursorSkills} {
			assertExists(t, filepath.Join(base, "dingtalk-tag"), false)
		}

		// 4. User-modified Cursor copy and unowned (no provenance) skills are strictly preserved.
		fxMod := setupLegacy(t, true, true, false)
		if err := os.WriteFile(filepath.Join(fxMod.cursorSkills, "dingtalk-tag", "SKILL.md"), []byte(customTagMD), 0o600); err != nil {
			t.Fatal(err)
		}
		writeTestGraySnapshot(t, localGrayCache(fxMod.configDir, "", ""), cli.GrayGrants{}, time.Now().Add(time.Minute))
		if err := runSetup(t, fxMod.root, "skill", "setup", "--target", "agents", "--mode", "multi", "--yes"); err != nil {
			t.Fatalf("single-target skill setup (user modified cursor) failed: %v", err)
		}
		assertExists(t, filepath.Join(fxMod.canonical, "dingtalk-tag"), false)
		assertExists(t, filepath.Join(fxMod.claudeSkills, "dingtalk-tag"), false)
		gotMod, err := os.ReadFile(filepath.Join(fxMod.cursorSkills, "dingtalk-tag", "SKILL.md"))
		if err != nil || string(gotMod) != customTagMD {
			t.Fatalf("user-modified cursor skill was not preserved: err=%v body=%q", err, string(gotMod))
		}

		fxUnowned := setupLegacy(t, false, true, false)
		writeTestGraySnapshot(t, localGrayCache(fxUnowned.configDir, "", ""), cli.GrayGrants{}, time.Now().Add(time.Minute))
		if err := runSetup(t, fxUnowned.root, "skill", "setup", "--target", "agents", "--mode", "multi", "--yes"); err != nil {
			t.Fatalf("single-target skill setup (unowned) failed: %v", err)
		}
		for _, base := range []string{fxUnowned.canonical, fxUnowned.claudeSkills, fxUnowned.cursorSkills} {
			assertExists(t, filepath.Join(base, "dingtalk-tag"), true)
		}

		// 5. Error paths: adoption write/read/lock failure aborts before mutating skills-state.json.
		t.Run("adoption write error preserves legacy provenance", func(t *testing.T) {
			fxErr := setupLegacy(t, true, true, false)
			testseam.Swap(t, &writeGraySkillState, func(string, []byte) error { return fs.ErrPermission })
			if err := runSetup(t, fxErr.root, "skill", "setup", "--target", "agents", "--mode", "multi", "--yes"); !errors.Is(err, fs.ErrPermission) {
				t.Fatalf("expected permission error on adoption write failure, got %v", err)
			}
			stErr, ok, err := skillSetupReadState(fxErr.home)
			if err != nil || !ok || !skillstate.ManagedSkillNames(stErr)["dingtalk-tag"] {
				t.Fatalf("legacy provenance should remain intact after adoption error: ok=%v err=%v state=%+v", ok, err, stErr)
			}
		})
		t.Run("adoption read and lock errors", func(t *testing.T) {
			_ = setupLegacy(t, true, true, false)
			_, scopeReadErr, _ := installedGraySkillScope()
			if err := os.MkdirAll(scopeReadErr, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(scopeReadErr, "state.json"), []byte("{invalid-json"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := adoptLegacyPublicGraySkillsBeforeStateOverwrite(context.Background()); err == nil {
				t.Fatal("expected JSON decode error from corrupted gray skill state")
			}
			canceledCtx, cancel := context.WithCancel(context.Background())
			cancel()
			if err := adoptLegacyPublicGraySkillsBeforeStateOverwrite(canceledCtx); !errors.Is(err, context.Canceled) {
				t.Fatalf("expected context.Canceled from lock acquisition, got %v", err)
			}
		})
	})

	t.Run("logged-out first direct gray command or targeted schema retires legacy dingtalk-tag offline", func(t *testing.T) {
		var portalCalls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			portalCalls.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		}))
		t.Cleanup(server.Close)
		t.Cleanup(authpkg.PushMCPBaseURLOverride(server.URL))

		runStartup := func(t *testing.T, args ...string) error {
			t.Helper()
			normalized, _ := normalizeProfileFlagArgs(args)
			engine := newPipelineEngine()
			ctx := context.WithValue(context.Background(), grayProcessArgsKey{}, normalized)
			root := newRootWithGrayAccess(ctx, engine, false, false, false, newGrayAccess)
			root.SetOut(io.Discard)
			root.SetErr(io.Discard)
			root.SetArgs(normalized)
			if _, preErr := pipeline.RunPreParseArgs(root, engine, normalized); preErr != nil {
				return preErr
			}
			return root.Execute()
		}

		// 1. First direct `dws dingtalk-tag manage list` while logged out retires all 3 legacy targets offline.
		fxCmd := setupLegacy(t, true, true, false)
		clearLogin(t, fxCmd.configDir)
		if err := runStartup(t, "dingtalk-tag", "manage", "list", "--format", "json"); err == nil {
			t.Fatal("logged-out dingtalk-tag manage list must fail closed")
		}
		if portalCalls.Load() != 0 {
			t.Fatalf("logged-out direct command unexpectedly called Portal (%d times)", portalCalls.Load())
		}
		for _, base := range []string{fxCmd.canonical, fxCmd.claudeSkills, fxCmd.cursorSkills} {
			assertExists(t, filepath.Join(base, "dingtalk-tag"), false)
			assertExists(t, filepath.Join(base, multiSharedSkill), true)
		}

		// 2. Public GraySurface keeps `dws schema dingtalk-tag --summary` strictly offline and read-only.
		fxSchema := setupLegacy(t, true, true, false)
		clearLogin(t, fxSchema.configDir)
		if err := runStartup(t, "schema", "dingtalk-tag", "--summary", "--format", "json"); err != nil {
			t.Fatalf("logged-out schema dingtalk-tag --summary failed: %v", err)
		}
		if portalCalls.Load() != 0 {
			t.Fatalf("logged-out schema dingtalk-tag unexpectedly called Portal (%d times)", portalCalls.Load())
		}

		// 3. Logged-out direct call with canonical root deleted still retires Cursor copy & dangling Claude link.
		fxDeleted := setupLegacy(t, true, true, false)
		clearLogin(t, fxDeleted.configDir)
		if err := os.RemoveAll(fxDeleted.canonical); err != nil {
			t.Fatal(err)
		}
		if err := runStartup(t, "dingtalk-tag", "manage", "list", "--format", "json"); err == nil {
			t.Fatal("logged-out canonical-deleted command must fail closed")
		}
		assertExists(t, filepath.Join(fxDeleted.claudeSkills, "dingtalk-tag"), false)
		assertExists(t, filepath.Join(fxDeleted.cursorSkills, "dingtalk-tag"), false)

		// 4. Isolation guards while logged out: offline flags, explicit --profile/--token, and non-shared DWS_CONFIG_DIR never touch legacy skills.
		fxIsolated := setupLegacy(t, true, true, false)
		clearLogin(t, fxIsolated.configDir)
		for _, args := range [][]string{
			{"dingtalk-tag", "--help"},
			{"dingtalk-tag", "manage", "list", "--mock"},
			{"dingtalk-tag", "manage", "list", "--dry-run"},
			{"schema", "--all", "--format", "json"},
			{"--profile", "nonexistent", "dingtalk-tag", "manage", "list"},
			{"--token", "explicit-ungranted", "dingtalk-tag", "manage", "list"},
		} {
			_ = runStartup(t, args...)
			for _, base := range []string{fxIsolated.canonical, fxIsolated.claudeSkills, fxIsolated.cursorSkills} {
				assertExists(t, filepath.Join(base, "dingtalk-tag"), true)
			}
		}
		customCfg := t.TempDir()
		t.Setenv("DWS_CONFIG_DIR", customCfg)
		t.Setenv("DWS_KEYCHAIN_DIR", filepath.Join(customCfg, "keychain"))
		_ = runStartup(t, "dingtalk-tag", "manage", "list")
		for _, base := range []string{fxIsolated.canonical, fxIsolated.claudeSkills, fxIsolated.cursorSkills} {
			assertExists(t, filepath.Join(base, "dingtalk-tag"), true)
		}

		// 5. User-modified Cursor copy is preserved while logged-out direct call retires unmodified canonical & Claude link.
		fxUserMod := setupLegacy(t, true, true, false)
		clearLogin(t, fxUserMod.configDir)
		if err := os.WriteFile(filepath.Join(fxUserMod.cursorSkills, "dingtalk-tag", "SKILL.md"), []byte(customTagMD), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := runStartup(t, "dingtalk-tag", "manage", "list"); err == nil {
			t.Fatal("logged-out user-modified case must still fail closed")
		}
		assertExists(t, filepath.Join(fxUserMod.canonical, "dingtalk-tag"), false)
		assertExists(t, filepath.Join(fxUserMod.claudeSkills, "dingtalk-tag"), false)
		gotMod, err := os.ReadFile(filepath.Join(fxUserMod.cursorSkills, "dingtalk-tag", "SKILL.md"))
		if err != nil || string(gotMod) != customTagMD {
			t.Fatalf("user-modified cursor skill was not preserved on logged-out direct call: err=%v body=%q", err, string(gotMod))
		}

		// 6. Clean logged-out installation (no legacy candidate, no gray state.json) is a zero-write no-op.
		fxClean := setupLegacy(t, false, true, false)
		clearLogin(t, fxClean.configDir)
		_, scopeClean, _ := installedGraySkillScope()
		if err := runStartup(t, "dingtalk-tag", "manage", "list"); err == nil {
			t.Fatal("clean logged-out command must fail closed")
		}
		assertExists(t, filepath.Join(scopeClean, "state.json"), false)
	})
}

func TestCrossPlatformCoverageDingTalkTagStartupRefreshSyncsInstalledSkillsAndSchemaAllFalse(t *testing.T) {
	t.Cleanup(CloseFileLogger)
	configDir, supervisorProfile, employeeProfile, _ := setupDingTalkTagGrayProfiles(t)
	home := filepath.Dir(configDir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("HERMES_HOME", "")

	canonical := filepath.Join(home, ".agents", "skills")
	claudeSkills := filepath.Join(home, ".claude", "skills")
	writeLegacySkillDir(t, filepath.Join(canonical, multiSharedSkill), "---\nname: dingtalk-shared\ndescription: shared\n---\n", "")
	if err := os.MkdirAll(claudeSkills, 0o700); err != nil {
		t.Fatal(err)
	}
	sharedCanonical := filepath.Join(canonical, multiSharedSkill)
	sharedRel, err := filepath.Rel(claudeSkills, sharedCanonical)
	if err != nil {
		t.Fatal(err)
	}
	if err := skillSetupSymlink(skillSetupLinkTarget(sharedCanonical, sharedRel), filepath.Join(claudeSkills, multiSharedSkill)); err != nil {
		t.Fatal(err)
	}
	var targets []skillstate.MultiTarget
	for _, dir := range []string{canonical, claudeSkills} {
		if target, ok := skillstate.ObserveMultiTarget(dir, canonical, multiSharedSkill); ok {
			targets = skillstate.MergeMultiTargets(targets, []skillstate.MultiTarget{target})
		}
	}
	if err := skillSetupWriteState(home, skillstate.State{
		Version:        "v1.0.0",
		OfficialSkills: []string{multiSharedSkill},
		UpdatedSkills:  []string{multiSharedSkill},
		MultiTargets:   targets,
	}); err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	var supervisorGranted atomic.Bool
	var employeeGranted atomic.Bool
	var portalUnavailable atomic.Bool
	supervisorGranted.Store(true)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if portalUnavailable.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"message":"portal unavailable"}`))
			return
		}
		products := "[]"
		switch r.Header.Get("x-user-access-token") {
		case "supervisor-token":
			if supervisorGranted.Load() {
				products = `["dingtalk-tag"]`
			}
		case "employee-token":
			if employeeGranted.Load() {
				products = `["dingtalk-tag"]`
			}
		}
		fmt.Fprintf(w, `{"grayProducts":%s,"grayCommands":[],"ttlSeconds":900}`, products)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(authpkg.PushMCPBaseURLOverride(server.URL))

	fallback := &recordingMultiProfileFallback{}
	testseam.Swap(t, &rootNewCommandRunnerWithFlags, func(flags *GlobalFlags) executor.Runner {
		return &runtimeRunner{globalFlags: flags, fallback: fallback}
	})
	runCLI := func(args ...string) (string, error) {
		t.Helper()
		fallback.reset()
		normalized, _ := normalizeProfileFlagArgs(args)
		captureFile, err := os.CreateTemp(t.TempDir(), "startup-sync-out-*.txt")
		if err != nil {
			t.Fatal(err)
		}
		origStdout := os.Stdout
		origCaller := helpers.GetCaller()
		os.Stdout = captureFile
		defer func() {
			os.Stdout = origStdout
			helpers.InitDeps(origCaller)
			_ = captureFile.Close()
		}()
		engine := newPipelineEngine()
		ctx := context.WithValue(context.Background(), grayProcessArgsKey{}, normalized)
		root := newRootWithGrayAccess(ctx, engine, false, false, false, newGrayAccess)
		var errBuf bytes.Buffer
		root.SetOut(captureFile)
		root.SetErr(&errBuf)
		root.SetArgs(normalized)
		if _, preErr := pipeline.RunPreParseArgs(root, engine, normalized); preErr != nil {
			_, _ = captureFile.Seek(0, io.SeekStart)
			captured, _ := io.ReadAll(captureFile)
			return string(captured) + errBuf.String(), preErr
		}
		execErr := root.Execute()
		_, _ = captureFile.Seek(0, io.SeekStart)
		captured, _ := io.ReadAll(captureFile)
		return string(captured) + errBuf.String(), execErr
	}
	assertSkillExists := func(want bool) {
		t.Helper()
		for _, base := range []string{canonical, claudeSkills} {
			_, err := os.Lstat(filepath.Join(base, "dingtalk-tag"))
			if want && err != nil {
				t.Fatalf("expected dingtalk-tag skill at %s, got err=%v", base, err)
			}
			if !want && !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("expected dingtalk-tag skill absent at %s, got err=%v", base, err)
			}
		}
	}

	// 1. Offline invocations (--help, --mock, --dry-run, schema --all, plus separated/sticky true & conflict forms) stay offline and touch no skills.
	for _, args := range [][]string{
		{"dingtalk-tag", "--help"},
		{"--timeout30", "dingtalk-tag", "--help"},
		{"dingtalk-tag", "manage", "list", "--help", "false"},
		{"dingtalk-tag", "manage", "list", "--mock"},
		{"dingtalk-tag", "manage", "list", "--mock", "true"},
		{"dingtalk-tag", "manage", "list", "--dry-run"},
		{"dingtalk-tag", "manage", "list", "--dry-run", "true"},
		{"--timeout30", "dingtalk-tag", "manage", "list", "--dry-run", "true"},
		{"--timeout30", "dingtalk-tag", "manage", "list", "--dry-runtrue"},
		{"dingtalk-tag", "manage", "list", "--dry-run", "true", "--dry-run", "false"},
		{"schema", "--all", "--format", "json"},
		{"schema", "dingtalk-tag", "--all=true", "--format", "json"},
		{"schema", "dingtalk-tag", "--summary", "--all", "true", "--format", "json"},
		{"--timeout30", "schema", "dingtalk-tag", "--summary", "--alltrue", "--format", "json"},
		{"schema", "dingtalk-tag", "--summary", "--all", "true", "--all", "false", "--format", "json"},
	} {
		_, _ = runCLI(args...)
		if calls.Load() != 0 {
			t.Fatalf("offline args=%v unexpectedly called Portal (calls=%d)", args, calls.Load())
		}
		assertSkillExists(false)
	}

	// 2. Public GraySurface keeps schema discovery strictly offline (GrayCached): cold schema queries stay offline and return [].
	supCache := localGrayCache(configDir, supervisorProfile, "")
	for i, args := range [][]string{
		{"schema", "dingtalk-tag", "--summary", "--all=false", "--format", "json"},
		{"schema", "dingtalk-tag", "--summary", "--all", "false", "--format", "json"},
		{"--timeout30", "schema", "dingtalk-tag", "--summary", "--allfalse", "--format", "json"},
	} {
		if err := os.RemoveAll(supCache); err != nil {
			t.Fatal(err)
		}
		before := calls.Load()
		out, err := runCLI(args...)
		if err != nil || strings.TrimSpace(out) != "[]" || calls.Load() != before {
			t.Fatalf("cold offline schema case %d (%v) failed: err=%v calls=%d (before=%d) out=%s", i, args, err, calls.Load(), before, out)
		}
		assertSkillExists(false)
	}

	// 3. P1: Cold `dingtalk-tag manage list` with separated, `=`, and sticky (`--timeout30`, `--dry-runfalse`) forms refreshes grants and executes identically.
	for i, args := range [][]string{
		{"--timeout", "30", "dingtalk-tag", "manage", "list", "--dry-run=false", "--format", "json"},
		{"--timeout30", "dingtalk-tag", "manage", "list", "--dry-run", "false", "--format", "json"},
		{"dingtalk-tag", "manage", "list", "--dry-run=false", "--format", "json"},
		{"dingtalk-tag", "manage", "list", "--dry-run", "false", "--format", "json"},
		{"--dry-run", "false", "dingtalk-tag", "manage", "list", "--format", "json"},
		{"--dry-runfalse", "dingtalk-tag", "manage", "list", "--format", "json"},
		{"dingtalk-tag", "manage", "list", "--mock=false", "--format", "json"},
		{"dingtalk-tag", "manage", "list", "--mock", "false", "--format", "json"},
	} {
		if err := os.RemoveAll(supCache); err != nil {
			t.Fatal(err)
		}
		before := calls.Load()
		if out, err := runCLI(args...); err != nil || calls.Load() != before+1 {
			t.Fatalf("cold normalized-arg case %d (%v) failed: err=%v calls=%d (before=%d) out=%s", i, args, err, calls.Load(), before, out)
		}
		assertSkillExists(true)
	}

	// 4. Expired runnable command after revocation removes installed skill fail-closed.
	supervisorGranted.Store(false)
	writeTestGraySnapshot(t, supCache, cli.GrayGrants{Products: []string{"dingtalk-tag"}}, time.Now().Add(-time.Second))
	before := calls.Load()
	if _, err := runCLI("dingtalk-tag", "manage", "list", "--format", "json"); err == nil || calls.Load() != before+1 {
		t.Fatalf("revoked dingtalk-tag manage list should fail after refresh: err=%v calls=%d", err, calls.Load())
	}
	assertSkillExists(false)

	// 5. Cold `dingtalk-tag manage list` on first grant installs gray skill AND executes command in the same run.
	supervisorGranted.Store(true)
	if err := os.RemoveAll(supCache); err != nil {
		t.Fatal(err)
	}
	before = calls.Load()
	if _, err := runCLI("dingtalk-tag", "manage", "list", "--format", "json"); err != nil || calls.Load() != before+1 {
		t.Fatalf("cold first-grant dingtalk-tag manage list failed: err=%v calls=%d", err, calls.Load())
	}
	assertSkillExists(true)

	// 6. Explicit non-default identities (--profile other, multi-profile, --token) must NOT modify default profile's installed skills (both on denial and on Portal 503).
	if _, err := runCLI("--profile", employeeProfile, "dingtalk-tag", "manage", "list", "--format", "json"); err == nil {
		t.Fatal("ungranted explicit employee profile should fail closed")
	}
	assertSkillExists(true)
	if _, err := runCLI("--profile", supervisorProfile+","+employeeProfile, "dingtalk-tag", "manage", "list", "--format", "json"); err == nil {
		t.Fatal("mixed-grant multi-profile should fail closed")
	}
	assertSkillExists(true)
	if _, err := runCLI("--token", "explicit-ungranted-token", "dingtalk-tag", "manage", "list", "--format", "json"); err == nil {
		t.Fatal("ungranted explicit token should fail closed")
	}
	assertSkillExists(true)
	portalUnavailable.Store(true)
	empCache := localGrayCache(configDir, employeeProfile, "")
	if err := os.RemoveAll(empCache); err != nil {
		t.Fatal(err)
	}
	if _, err := runCLI("--profile", employeeProfile, "dingtalk-tag", "manage", "list", "--format", "json"); err == nil {
		t.Fatal("explicit employee profile on 503 should fail closed")
	}
	assertSkillExists(true)
	if _, err := runCLI("--token", "explicit-503-token", "dingtalk-tag", "manage", "list", "--format", "json"); err == nil {
		t.Fatal("explicit token on 503 should fail closed")
	}
	assertSkillExists(true)

	// 7. P2: Failed refresh (Portal 503 after default profile TTL expiry) fails closed AND retires expired installed skills; recovery re-installs them.
	writeTestGraySnapshot(t, supCache, cli.GrayGrants{Products: []string{"dingtalk-tag"}}, time.Now().Add(-time.Second))
	if _, err := runCLI("dingtalk-tag", "manage", "list", "--format", "json"); err == nil {
		t.Fatal("expired default dingtalk-tag manage list on Portal 503 should fail closed")
	}
	assertSkillExists(false)
	portalUnavailable.Store(false)
	if _, err := runCLI("dingtalk-tag", "manage", "list", "--format", "json"); err != nil {
		t.Fatalf("recovery dingtalk-tag manage list failed: %v", err)
	}
	assertSkillExists(true)
	// Same fail-closed retirement when default profile expires and Portal returns 503 again.
	portalUnavailable.Store(true)
	writeTestGraySnapshot(t, supCache, cli.GrayGrants{Products: []string{"dingtalk-tag"}}, time.Now().Add(-time.Second))
	if _, err := runCLI("dingtalk-tag", "manage", "list", "--format", "json"); err == nil {
		t.Fatal("expired default dingtalk-tag manage list on Portal 503 should fail closed")
	}
	assertSkillExists(false)
	portalUnavailable.Store(false)

	// 8. Granted explicit non-default profile (both canonical --profile and aliased --PROFILE, plus sticky --timeout30) executes cleanly WITHOUT installing shared skills for ungranted default profile.
	supervisorGranted.Store(false)
	writeTestGraySnapshot(t, supCache, cli.GrayGrants{}, time.Now().Add(time.Minute))
	employeeGranted.Store(true)
	for i, args := range [][]string{
		{"--profile", employeeProfile, "dingtalk-tag", "manage", "list", "--format", "json"},
		{"--PROFILE", employeeProfile, "dingtalk-tag", "manage", "list", "--format", "json"},
		{"--PROFILE=" + employeeProfile, "dingtalk-tag", "manage", "list", "--format", "json"},
		{"--timeout30", "--PROFILE", employeeProfile, "dingtalk-tag", "manage", "list", "--dry-run", "false", "--format", "json"},
	} {
		if err := os.RemoveAll(empCache); err != nil {
			t.Fatal(err)
		}
		if out, err := runCLI(args...); err != nil {
			t.Fatalf("granted explicit employee profile case %d (%v) failed: %v out=%s", i, args, err, out)
		}
		assertSkillExists(false)
	}
	// Cached offline help with aliased --PROFILE honors the granted explicit profile without calling Portal.
	beforeHelp := calls.Load()
	helpOut, helpErr := runCLI("--PROFILE", employeeProfile, "dingtalk-tag", "--help")
	if helpErr != nil || !strings.Contains(helpOut, "dingtalk-tag") || calls.Load() != beforeHelp {
		t.Fatalf("cached --PROFILE help failed: err=%v calls=%d (before=%d) out=%s", helpErr, calls.Load(), beforeHelp, helpOut)
	}
	assertSkillExists(false)

	// 9. Explicit --profile naming the default profile itself still keeps default shared skills in sync; invalid aliased --PROFILE "" / --TOKEN "" fail closed instead of falling back to granted default profile.
	supervisorGranted.Store(true)
	writeTestGraySnapshot(t, supCache, cli.GrayGrants{}, time.Now().Add(-time.Second))
	if _, err := runCLI("--profile", supervisorProfile, "dingtalk-tag", "manage", "list", "--format", "json"); err != nil {
		t.Fatalf("explicit default profile grant failed: %v", err)
	}
	assertSkillExists(true)
	if _, err := runCLI("--PROFILE", "", "dingtalk-tag", "manage", "list", "--format", "json"); err == nil {
		t.Fatal("blank --PROFILE must fail closed instead of inheriting granted default profile")
	}
	if _, err := runCLI("--TOKEN", "", "dingtalk-tag", "manage", "list", "--format", "json"); err == nil {
		t.Fatal("blank --TOKEN must fail closed instead of inheriting granted default profile")
	}
	assertSkillExists(true)

	// 10. syncStartupDefaultGraySkills edge guards (expired cache retires fail-closed; empty config dir is a no-op) and normalizeStartupArgs empty-specs fast path.
	writeTestGraySnapshot(t, supCache, cli.GrayGrants{}, time.Now().Add(-time.Second))
	plainRoot := &cobra.Command{Use: "dws"}
	plainRoot.SetContext(context.Background())
	if got, err := normalizeStartupArgs(plainRoot.CommandPath(), newPipelineEngine(), rootPersistentFlagSpecs(plainRoot), []string{"--dry-run", "false"}); err != nil || len(got) != 2 {
		t.Fatalf("normalizeStartupArgs empty-specs = (%v, %v)", got, err)
	}
	syncStartupDefaultGraySkills(plainRoot, false, false, "")
	assertSkillExists(false)
	emptyCfg := t.TempDir()
	t.Setenv("DWS_CONFIG_DIR", emptyCfg)
	t.Setenv("DWS_KEYCHAIN_DIR", filepath.Join(emptyCfg, "keychain"))
	syncStartupDefaultGraySkills(plainRoot, false, false, "")
}

func probeGraySurfaceArgs(t *testing.T, product string, args ...string) bool {
	t.Helper()
	ctx := context.WithValue(context.Background(), grayProcessArgsKey{}, args)
	root := newRootWithGrayAccess(ctx, nil, false, false, false, newGrayAccess)
	var out, errBuf bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errBuf)
	root.SetArgs(args)

	root.PersistentPostRun = nil
	root.PersistentPostRunE = nil
	var executed *cobra.Command
	var stubLeaves func(*cobra.Command)
	stubLeaves = func(c *cobra.Command) {
		if c.Parent() != nil && c.Name() != "schema" && c.Name() != "help" && !strings.HasPrefix(c.Name(), "__complete") && c.Runnable() && (!c.HasSubCommands() || cli.HasRuntimeContractFinal(c)) {
			target := c
			target.PreRun = nil
			target.PreRunE = nil
			target.PostRun = nil
			target.PostRunE = nil
			target.Run = nil
			target.RunE = func(*cobra.Command, []string) error {
				executed = target
				return nil
			}
		}
		for _, child := range c.Commands() {
			stubLeaves(child)
		}
	}
	stubLeaves(root)

	err := root.Execute()
	if executed != nil {
		if err != nil {
			return false
		}
		for cur := executed; cur != nil; cur = cur.Parent() {
			if cur.Name() == product {
				return true
			}
		}
		return false
	}
	if err != nil {
		return false
	}
	text := out.String()
	if strings.Contains(text, "当前账号无可见指令") {
		return false
	}
	for _, a := range args {
		if a == "schema" {
			trimmed := strings.TrimSpace(text)
			if trimmed == "" || trimmed == "[]" {
				return false
			}
			return strings.Contains(text, `"id": "`+product+`"`) || strings.Contains(text, `"dws `+product+` `)
		}
		if a == "__complete" || a == "__completeNoDesc" {
			for _, line := range strings.Split(text, "\n") {
				fields := strings.Fields(line)
				if len(fields) > 0 && fields[0] == product {
					return true
				}
			}
			return false
		}
	}
	if !strings.Contains(text, "Usage:") {
		return false
	}
	if strings.Contains(text, "dws "+product) {
		return true
	}
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 && fields[0] == product {
			return true
		}
	}
	return false
}
