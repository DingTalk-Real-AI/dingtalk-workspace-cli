package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	authpkg "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/keychain"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/spf13/cobra"
)

func TestCrossPlatformCoverageGrayExplicitDispatch(t *testing.T) {
	config := t.TempDir()
	t.Setenv("DWS_CONFIG_DIR", config)
	t.Cleanup(CloseFileLogger)
	t.Setenv("DWS_ALLOW_HTTP_ENDPOINTS", "1")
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
		if !revoked.Load() && r.Header.Get("x-user-access-token") == "managed-a" {
			products = `["trial"]`
		}
		fmt.Fprintf(w, `{"grayProducts":%s,"grayCommands":[],"ttlSeconds":900}`, products)
	}))
	t.Cleanup(server.Close)
	t.Setenv("DWS_TRUSTED_DOMAINS", "127.0.0.1")
	t.Cleanup(authpkg.PushMCPBaseURLOverride(server.URL))

	visible := func(args ...string) bool {
		t.Helper()
		ctx, _ := output.WithResultStore(context.WithValue(context.Background(), grayProcessArgsKey{}, args))
		var out strings.Builder
		ran := false
		root := newRootWithGrayAccess(ctx, nil, false, false, false, newGrayAccess, func(root *cobra.Command) {
			trial := &cobra.Command{
				Use: "trial", Aliases: []string{"trial-alias"},
				Annotations: map[string]string{cli.GrayProduct: "trial", cli.GrayCachedProduct: "trial"},
			}
			trial.AddCommand(&cobra.Command{Use: "read", Run: func(*cobra.Command, []string) { ran = true }})
			root.AddCommand(trial)
		})
		root.SetOut(&out)
		root.SetErr(&out)
		root.SetArgs(args)
		err := root.Execute()
		return err == nil && (ran || strings.Contains(out.String(), "Usage:"))
	}
	if visible("--token", "managed-a", "trial", "read", "-h") || calls.Load() != 0 {
		t.Fatal("cold help must not call the Portal or expose the controlled leaf")
	}
	for _, flag := range []string{"--mock", "--dry-run"} {
		if visible("--token=managed-a", "trial", "read", flag) || calls.Load() != 0 {
			t.Fatalf("%s must not warm a cold grant over the network", flag)
		}
	}
	if !visible("--token=managed-a", "trial-alias", "read") || calls.Load() != 1 {
		t.Fatal("cold aliased execution must refresh at the execution boundary")
	}
	if !visible("--token", "managed-a", "trial", "read", "--help") || calls.Load() != 1 {
		t.Fatal("hot help must use the existing grant without a Portal request")
	}
	if !visible("--token=managed-a", "help", "trial") || calls.Load() != 1 {
		t.Fatal("the default help command must use the same hot grant")
	}
	if visible("--token=managed-a", "--token=managed-b", "trial", "read") || calls.Load() != 2 {
		t.Fatal("the effective token must not reuse another token's grant")
	}
	if visible("--token=managed-b", "trial", "read") || calls.Load() != 2 {
		t.Fatal("a confirmed denial should be cached for its own token")
	}
	path := explicitGrayCache(config, grayEndpoint(""), "managed-a")
	if remaining := time.Until(readGraySnapshot(path).Expires); remaining <= 0 || remaining > 5*time.Minute {
		t.Fatalf("unexpected managed grant lifetime: %v", remaining)
	}
	revoked.Store(true)
	writeTestGraySnapshot(t, path, cli.GrayGrants{Products: []string{"trial"}}, time.Now().Add(-time.Second))
	if visible("--token=managed-a", "trial", "read") || calls.Load() != 3 {
		t.Fatal("an expired grant must not allow execution after withdrawal")
	}
	writeTestGraySnapshot(t, path, cli.GrayGrants{Products: []string{"trial"}}, time.Now().Add(time.Minute))
	cmd := &cobra.Command{Use: "dws"}
	cmd.SetContext(context.Background())
	grants, err := newGrayAccess(&GlobalFlags{Token: "managed-a"})(cmd, cli.GrayExecute)
	if err != nil || len(grants.Products) != 0 || calls.Load() != 4 {
		t.Fatalf("execution must recheck even a fresh discovery grant: %v, %v, requests=%d", grants, err, calls.Load())
	}
	unavailable.Store(true)
	if visible("--token=managed-unavailable", "trial", "read") || calls.Load() != 5 {
		t.Fatal("a cold Portal failure must deny execution")
	}
}

func TestCrossPlatformCoverageGrayExplicitStartupFlags(t *testing.T) {
	for _, tc := range []struct {
		name      string
		args      []string
		wantToken string
	}{
		{"completion with a raw argument parser", []string{"--token=managed", "__complete", "trial"}, "managed"},
		{"invalid flag", []string{"--token=managed", "--unknown"}, ""},
		{"blank token", []string{"--token= "}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := &cobra.Command{Use: "dws"}
			root.SetContext(context.Background())
			root.PersistentFlags().String("token", "", "")
			root.AddCommand(&cobra.Command{Use: "__complete", DisableFlagParsing: true, Run: func(*cobra.Command, []string) {}})
			prepareExplicitGray(root, tc.args)
			token, _ := root.Context().Value(grayStartupTokenKey{}).(string)
			if token != tc.wantToken || root.PersistentFlags().Changed("token") {
				t.Fatalf("startup token=%q, executable flag changed=%v", token, root.PersistentFlags().Changed("token"))
			}
		})
	}
}

func TestCrossPlatformCoverageGrayExplicitRefreshConcurrent(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DWS_ALLOW_HTTP_ENDPOINTS", "1")
	t.Setenv("DWS_TRUSTED_DOMAINS", "127.0.0.1")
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
		fmt.Fprint(w, `{"grayProducts":["trial"],"grayCommands":[],"ttlSeconds":300}`)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(authpkg.PushMCPBaseURLOverride(server.URL))

	var workers sync.WaitGroup
	for range 4 {
		workers.Go(func() {
			grants, err := explicitGrayAccess(context.Background(), dir, "managed", cli.GrayDiscover)
			if err != nil || len(grants.Products) != 1 {
				t.Errorf("refresh grants=%v error=%v", grants, err)
			}
		})
	}
	workers.Wait()
	if got := calls.Load(); got != 1 {
		t.Fatalf("cold concurrent discoveries made %d Portal requests", got)
	}

	cache := explicitGrayCache(dir, grayEndpoint(""), "managed")
	writeTestGraySnapshot(t, cache, cli.GrayGrants{Products: []string{"trial"}}, time.Now().Add(-time.Second))
	unavailable.Store(true)
	var lockAttempts atomic.Int32
	testseam.Swap(t, &grayDiscoveryLock, func(ctx context.Context, configDir string) (*authpkg.DualLock, error) {
		if lockAttempts.Add(1) == 2 {
			close(failedRefreshWaiter)
		}
		return authpkg.AcquireDualLock(ctx, configDir)
	})
	for range 2 {
		workers.Go(func() {
			grants, err := explicitGrayAccess(context.Background(), dir, "managed", cli.GrayDiscover)
			if err == nil || len(grants.Products) != 0 {
				t.Errorf("failed refresh granted access: %v, %v", grants, err)
			}
		})
	}
	workers.Wait()
	if got := calls.Load(); got != 2 {
		t.Fatalf("concurrent failed discoveries made %d Portal requests, want 2 total", got)
	}
	if grants, err := explicitGrayAccess(context.Background(), dir, "managed", cli.GrayCached); err != nil || len(grants.Products) != 0 {
		t.Fatalf("failed refresh must not authorize expired data: %v, %v", grants, err)
	}
	unavailable.Store(false)
	// Windows wall-clock ticks can remain unchanged across back-to-back calls
	// in the same millisecond; wait for the clock to advance past FailedAt so
	// the next invocation is strictly later than the failed refresh.
	for failedAt := readGraySnapshot(cache).FailedAt; time.Now().UnixNano() <= failedAt; {
		time.Sleep(time.Millisecond)
	}
	if grants, err := explicitGrayAccess(context.Background(), dir, "managed", cli.GrayDiscover); err != nil || len(grants.Products) != 1 || calls.Load() != 3 {
		t.Fatalf("the next invocation can retry immediately: %v, %v, requests=%d", grants, err, calls.Load())
	}
}

func TestCrossPlatformCoverageGrayExplicitDiscoveryErrors(t *testing.T) {
	t.Setenv("DWS_ALLOW_HTTP_ENDPOINTS", "1")
	t.Setenv("DWS_TRUSTED_DOMAINS", "127.0.0.1")
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, `{"grayProducts":["trial"],"grayCommands":[],"ttlSeconds":300}`)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(authpkg.PushMCPBaseURLOverride(server.URL))
	ctx := context.Background()
	const token = "managed"

	t.Run("untrusted endpoint", func(t *testing.T) {
		t.Cleanup(authpkg.PushMCPBaseURLOverride("http://untrusted.invalid"))
		dir := t.TempDir()
		grants, err := explicitGrayAccess(ctx, dir, token, cli.GrayDiscover)
		if err == nil || len(grants.Products) != 0 {
			t.Fatalf("untrusted endpoint supplied grants: %v, %v", grants, err)
		}
		if _, err := os.Stat(filepath.Join(dir, "gray")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("untrusted endpoint created a cache directory: %v", err)
		}
	})
	t.Run("cache directory blocked", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "gray"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		grants, err := explicitGrayAccess(ctx, dir, token, cli.GrayDiscover)
		if err == nil || len(grants.Products) != 0 || calls.Load() != 0 {
			t.Fatalf("blocked cache directory: %v, %v, requests=%d", grants, err, calls.Load())
		}
	})
	t.Run("lock unavailable", func(t *testing.T) {
		lockError := errors.New("gray lock unavailable")
		testseam.Swap(t, &grayDiscoveryLock, func(context.Context, string) (*authpkg.DualLock, error) {
			return nil, lockError
		})
		grants, err := explicitGrayAccess(ctx, t.TempDir(), token, cli.GrayDiscover)
		if !errors.Is(err, lockError) || len(grants.Products) != 0 || calls.Load() != 0 {
			t.Fatalf("unavailable lock: %v, %v, requests=%d", grants, err, calls.Load())
		}
	})
	t.Run("snapshot publication blocked", func(t *testing.T) {
		dir := t.TempDir()
		cache := explicitGrayCache(dir, grayEndpoint(""), token)
		if err := os.MkdirAll(filepath.Join(cache, grayCacheFilename), 0700); err != nil {
			t.Fatal(err)
		}
		grants, err := explicitGrayAccess(ctx, dir, token, cli.GrayDiscover)
		if err == nil || len(grants.Products) != 0 || calls.Load() != 1 {
			t.Fatalf("blocked publication: %v, %v, requests=%d", grants, err, calls.Load())
		}
		if grants, ok := readGrayCache(cache); ok {
			t.Fatalf("blocked publication produced cached grants: %v", grants)
		}
	})
}

func TestCrossPlatformCoverageGraySnapshotRejectsInvalidExpiry(t *testing.T) {
	cache := t.TempDir()
	grants := cli.GrayGrants{Products: []string{"trial"}}
	writeTestGraySnapshot(t, cache, grants, time.Now().Add(time.Minute))
	invalid := graySnapshot{Expires: time.Date(10000, time.January, 1, 0, 0, 0, 0, time.UTC)}
	if err := saveGraySnapshot(cache, invalid); err == nil {
		t.Fatal("an invalid expiry was saved")
	}
	if got, ok := readGrayCache(cache); !ok || len(got.Products) != 1 || got.Products[0] != "trial" {
		t.Fatalf("serialization failure replaced the existing snapshot: %v, %v", got, ok)
	}
}

func TestCrossPlatformCoverageGrayPortalResponse(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    int
		body      string
		wantError bool
	}{
		{"enrolled", 200, `{"grayProducts":["ec"],"grayCommands":[],"ttlSeconds":300}`, false},
		{"empty", 200, `{"grayProducts":[],"grayCommands":[],"ttlSeconds":300}`, false},
		{"missing commands", 200, `{"grayProducts":[],"ttlSeconds":300}`, true},
		{"authentication", 401, "{}", true},
		{"unavailable", 503, "{}", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/cli/dws/gray" || r.Header.Get("x-user-access-token") != "fixture" {
					t.Error("unexpected request")
				}
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			defer server.Close()
			grants, err := fetchGray(context.Background(), server.URL+"/cli/dws/gray", "fixture")
			if (err != nil) != tc.wantError || tc.name == "enrolled" && (len(grants.Products) != 1 || grants.Products[0] != "ec") {
				t.Fatalf("grants=%v error=%v", grants, err)
			}
		})
	}
}

func TestCrossPlatformCoverageGrayCachesDiscoveryPerAccountAndRechecksExecution(t *testing.T) {
	dir := t.TempDir()
	keychainDir := filepath.Join(dir, "keychain")
	t.Setenv("DWS_CONFIG_DIR", dir)
	t.Setenv("DWS_KEYCHAIN_DIR", keychainDir)
	t.Setenv("DWS_DISABLE_KEYCHAIN", "1")
	t.Setenv(keychain.TestNamespaceEnv, keychainDir)
	if runtime.GOOS == "windows" {
		t.Cleanup(func() { _ = keychain.RemoveAuthTokenEntries(keychain.Service) })
	}
	t.Setenv("DWS_ALLOW_HTTP_ENDPOINTS", "1")
	t.Setenv("DWS_TRUSTED_DOMAINS", "127.0.0.1")
	var calls atomic.Int32
	var revoked atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		products := "[]"
		if !revoked.Load() && r.Header.Get("x-user-access-token") == "fixture-a" {
			products = `["ec"]`
		}
		fmt.Fprintf(w, `{"grayProducts":%s,"grayCommands":[],"ttlSeconds":300}`, products)
	}))
	defer server.Close()
	t.Cleanup(authpkg.PushMCPBaseURLOverride(server.URL))
	for _, user := range []string{"a", "b"} {
		data := &authpkg.TokenData{AccessToken: "fixture-" + user, CorpID: "fixture-org", UserID: user, ExpiresAt: time.Now().Add(time.Hour)}
		if err := authpkg.SaveLoginTokenData(dir, data); err != nil {
			t.Fatal(err)
		}
	}
	run := func(user string, mode cli.GrayMode, hit bool, wantCalls int32) {
		t.Helper()
		cmd := &cobra.Command{Use: "dws"}
		cmd.SetContext(context.Background())
		g, err := newGrayAccess(&GlobalFlags{Profile: "fixture-org:" + user})(cmd, mode)
		if err != nil || (len(g.Products) > 0) != hit || calls.Load() != wantCalls {
			t.Fatalf("profile=%s mode=%d products=%v error=%v requests=%d want=%d", user, mode, g.Products, err, calls.Load(), wantCalls)
		}
	}
	run("a", cli.GrayCached, false, 0)
	run("a", cli.GrayDiscover, true, 1)
	run("a", cli.GrayDiscover, true, 1)
	run("b", cli.GrayCached, false, 1)
	run("b", cli.GrayDiscover, false, 2)
	run("b", cli.GrayDiscover, false, 2)
	revoked.Store(true)
	run("a", cli.GrayCached, true, 2)
	run("a", cli.GrayExecute, false, 3)
}
