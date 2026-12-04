package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/audit"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/keychain"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/authretry"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
)

func TestCrossPlatformCoverageAuditInvocationUsesOAuthActor(t *testing.T) {
	installAuthRefreshRunnerSeams(t)
	dir := t.TempDir()
	t.Setenv("DWS_CONFIG_DIR", dir)
	if err := os.WriteFile(filepath.Join(dir, "identity.json"), []byte(`{"agentId":"test-agent"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	edition.Override(&edition.Hooks{})
	t.Setenv(keychain.DisableKeychainEnv, "1")
	testseam.Swap(t, &auditResolveProfileMetadata, func(string, string) (*auth.ProfileMetadata, error) {
		t.Fatal("a known OAuth actor must skip profile metadata")
		return nil, nil
	})

	token := &auth.TokenData{
		AccessToken: "oauth-access", RefreshToken: "oauth-refresh",
		UserID: "ua", UserName: "Alice", CorpID: "ca", CorpName: "CorpA",
	}
	authReads := 0
	testseam.Swap(t, &newAccessTokenProvider, func(string) accessTokenGetter {
		return tokenManagerSnapshotProvider{load: func() (*auth.TokenData, error) {
			authReads++
			return token, nil
		}}
	})
	testseam.Swap(t, &runnerCallTool, func(client *transport.Client, _ context.Context, _, _ string, _ map[string]any) (transport.ToolCallResult, error) {
		if client.AuthToken != token.AccessToken {
			t.Fatal("request did not use the resolved OAuth token")
		}
		return transport.ToolCallResult{Content: map[string]any{"value": "ok"}}, nil
	})
	runner := authRefreshTestRunner(nil)
	sink := &auditCoverageSink{}
	runner.auditSink = sink
	if _, err := runner.executeInvocation(context.Background(), "https://example.test", authRefreshTestInvocation()); err != nil {
		t.Fatal(err)
	}
	want := audit.Actor{UserID: "ua", Name: "Alice", CorpID: "ca", CorpName: "CorpA"}
	if len(sink.events) != 1 || sink.events[0].Actor != want || sink.events[0].AgentID != "test-agent" {
		t.Fatalf("events = %+v, want one event for %+v and test-agent", sink.events, want)
	}
	if authReads != 1 {
		t.Fatalf("token resolver calls = %d, want one for request auth", authReads)
	}
}

func TestCrossPlatformCoverageAuditInvocationSwitchesProfiles(t *testing.T) {
	installAuthRefreshRunnerSeams(t)
	edition.Override(&edition.Hooks{})
	dir := t.TempDir()
	t.Setenv("DWS_CONFIG_DIR", dir)
	if err := auth.WriteTokenMarker(dir); err != nil {
		t.Fatal(err)
	}
	profiles := map[string]audit.Actor{
		"orgA": {UserID: "ua", Name: "Alice", CorpID: "ca", CorpName: "CorpA"},
		"orgB": {UserID: "ub", Name: "Bob", CorpID: "cb", CorpName: "CorpB"},
	}
	authReads := 0
	testseam.Swap(t, &newAccessTokenProvider, func(string) accessTokenGetter {
		return tokenManagerProfileSnapshotProvider{load: func(profile string) (*auth.TokenData, error) {
			authReads++
			actor := profiles[profile]
			return &auth.TokenData{
				AccessToken: profile, ExpiresAt: time.Now().Add(time.Hour),
				UserID: actor.UserID, UserName: actor.Name, CorpID: actor.CorpID, CorpName: actor.CorpName,
			}, nil
		}}
	})
	testseam.Swap(t, &runnerCallTool, func(client *transport.Client, _ context.Context, _, _ string, _ map[string]any) (transport.ToolCallResult, error) {
		// Change the process selector after request auth but before the audit defer.
		if client.AuthToken == "orgA" {
			auth.SetRuntimeProfile("orgB")
		}
		return transport.ToolCallResult{Content: map[string]any{"value": "ok"}}, nil
	})

	runner := authRefreshTestRunner(nil)
	sink := &auditCoverageSink{}
	runner.auditSink = sink
	for _, profile := range []string{"orgA", "orgB"} {
		auth.SetRuntimeProfile(profile)
		if _, err := runner.executeInvocation(context.Background(), "https://example.test", authRefreshTestInvocation()); err != nil {
			t.Fatal(err)
		}
	}
	for _, profile := range []string{"orgA", "orgB"} {
		auth.SetRuntimeProfile(profile)
		invocation := authRefreshTestInvocation()
		invocation.DryRun = true
		if _, err := runner.executeInvocation(context.Background(), "https://example.test", invocation); err != nil {
			t.Fatal(err)
		}
	}
	if len(sink.events) != 4 || authReads != 2 {
		t.Fatalf("events = %d, request token reads = %d, want 4 and 2", len(sink.events), authReads)
	}
	for i, profile := range []string{"orgA", "orgB", "orgA", "orgB"} {
		if got := sink.events[i].Actor; got != profiles[profile] {
			t.Errorf("event %d actor = %+v, want %+v", i, got, profiles[profile])
		}
	}
}

func TestCrossPlatformCoverageAuditInvocationUsesReadOnlyProfileFallback(t *testing.T) {
	installAuthRefreshRunnerSeams(t)
	dir := t.TempDir()
	t.Setenv("DWS_CONFIG_DIR", dir)
	const metadata = `{"version":3,"currentProfile":"ca:ua","profiles":[{"name":"alpha","userId":"ua","userName":"Alice","corpId":"ca","corpName":"CorpA"}]}`
	if err := os.WriteFile(filepath.Join(dir, "profiles.json"), []byte(metadata), 0o600); err != nil {
		t.Fatal(err)
	}
	edition.Override(&edition.Hooks{})
	t.Setenv(keychain.DisableKeychainEnv, "1")
	testseam.Swap(t, &runnerCallTool, func(*transport.Client, context.Context, string, string, map[string]any) (transport.ToolCallResult, error) {
		return transport.ToolCallResult{Content: map[string]any{"value": "ok"}}, nil
	})
	authFailure := errors.New("request auth failed")
	for _, tc := range []struct {
		name      string
		flags     *GlobalFlags
		dryRun    bool
		plugin    bool
		authError bool
	}{
		{name: "explicit token", flags: &GlobalFlags{Token: "explicit-token"}},
		{name: "dry run", dryRun: true},
		{name: "mock", flags: &GlobalFlags{Mock: true}},
		{name: "plugin", plugin: true},
		{name: "auth failure", authError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			authReads := 0
			testseam.Swap(t, &newAccessTokenProvider, func(string) accessTokenGetter {
				authReads++
				return tokenManagerSnapshotProvider{load: func() (*auth.TokenData, error) {
					return nil, authFailure
				}}
			})
			runner := authRefreshTestRunner(tc.flags)
			sink := &auditCoverageSink{}
			runner.auditSink = sink
			invocation := authRefreshTestInvocation()
			invocation.DryRun = tc.dryRun
			if tc.plugin {
				RegisterPluginAuth(invocation.CanonicalProduct, &PluginAuth{Token: "plugin-token"})
				t.Cleanup(func() { ClearPluginAuth(invocation.CanonicalProduct) })
			}
			_, err := runner.executeInvocation(context.Background(), "https://example.test", invocation)
			wantResult := "success"
			wantReads := 0
			if tc.authError {
				wantResult, wantReads = "error", 1
				if !errors.Is(err, authFailure) {
					t.Fatalf("error = %v, want %v", err, authFailure)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			want := audit.Actor{UserID: "ua", Name: "Alice", CorpID: "ca", CorpName: "CorpA"}
			if len(sink.events) != 1 || sink.events[0].Actor != want || sink.events[0].Result != wantResult {
				t.Fatalf("events = %+v, want one %s event for %+v", sink.events, wantResult, want)
			}
			if authReads != wantReads {
				t.Fatalf("token resolver calls = %d, want %d for request auth", authReads, wantReads)
			}
		})
	}
}

func TestCrossPlatformCoverageAuditInvocationDoesNotReuseForeignProfile(t *testing.T) {
	installAuthRefreshRunnerSeams(t)
	dir := t.TempDir()
	t.Setenv("DWS_CONFIG_DIR", dir)
	t.Setenv(keychain.DisableKeychainEnv, "1")
	const oldProfile = `{"version":3,"currentProfile":"org-b:user-b","profiles":[{"name":"old","userId":"user-b","userName":"Bob","corpId":"org-b","corpName":"Old Org"}]}`
	if err := os.WriteFile(filepath.Join(dir, "profiles.json"), []byte(oldProfile), 0o600); err != nil {
		t.Fatal(err)
	}
	actorA := audit.Actor{UserID: "user-a", Name: "Alice", CorpID: "org-a", CorpName: "Current Org"}
	token, err := json.Marshal(auth.TokenData{
		AccessToken: "custom-token", ExpiresAt: time.Now().Add(time.Hour),
		UserID: actorA.UserID, UserName: actorA.Name, CorpID: actorA.CorpID, CorpName: actorA.CorpName,
	})
	if err != nil {
		t.Fatal(err)
	}
	loadErr := errors.New("custom backend unavailable")
	for _, tc := range []struct {
		name       string
		dryRun     bool
		mock       bool
		loadError  error
		wantActor  audit.Actor
		wantLoads  int
		wantBearer string
		hooks      *edition.Hooks
	}{
		{name: "custom request", wantActor: actorA, wantLoads: 1, wantBearer: "custom-token"},
		{name: "custom dry-run", dryRun: true},
		{name: "custom mock", mock: true},
		{name: "custom load failure", loadError: loadErr, wantLoads: 1},
		{name: "save-only backend", dryRun: true, hooks: &edition.Hooks{SaveToken: func(string, []byte) error { return nil }}},
		{name: "delete-only backend", dryRun: true, hooks: &edition.Hooks{DeleteToken: func(string) error { return nil }}},
		{name: "direct edition provider", wantBearer: "edition-token", hooks: &edition.Hooks{
			TokenProvider: func(context.Context, func() (string, error)) (string, error) { return "edition-token", nil },
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			loads := 0
			hooks := tc.hooks
			if hooks == nil {
				hooks = &edition.Hooks{LoadToken: func(string) ([]byte, error) {
					loads++
					return token, tc.loadError
				}}
			}
			edition.Override(hooks)
			metadataReads, markerReads := 0, 0
			testseam.Swap(t, &auditResolveProfileMetadata, func(configDir, profile string) (*auth.ProfileMetadata, error) {
				metadataReads++
				return auth.ResolveProfileMetadataReadOnly(configDir, profile)
			})
			testseam.Swap(t, &auditManualTokenMarkerActive, func(configDir string) (bool, error) {
				markerReads++
				return auth.ManualTokenMarkerActive(configDir)
			})
			calls := 0
			testseam.Swap(t, &runnerCallTool, func(client *transport.Client, _ context.Context, _, _ string, _ map[string]any) (transport.ToolCallResult, error) {
				calls++
				if client.AuthToken != tc.wantBearer {
					t.Error("request used an unexpected bearer")
				}
				return transport.ToolCallResult{Content: map[string]any{"value": "ok"}}, nil
			})
			runner := authRefreshTestRunner(&GlobalFlags{Mock: tc.mock})
			sink := &auditCoverageSink{}
			runner.auditSink = sink
			invocation := authRefreshTestInvocation()
			invocation.DryRun = tc.dryRun
			_, err := runner.executeInvocation(t.Context(), "https://example.test", invocation)
			if !errors.Is(err, tc.loadError) {
				t.Fatalf("request error = %v, want %v", err, tc.loadError)
			}
			if len(sink.events) != 1 {
				t.Fatalf("audit events = %d, want 1", len(sink.events))
			}
			if got := sink.events[0].Actor; got != tc.wantActor {
				t.Errorf("audit actor = %+v, want %+v", got, tc.wantActor)
			}
			if loads != tc.wantLoads || metadataReads != 0 || markerReads != 0 {
				t.Errorf("custom loads = %d, profile reads = %d, marker reads = %d, want %d, 0, 0", loads, metadataReads, markerReads, tc.wantLoads)
			}
			if wantCall := tc.wantBearer != ""; (calls == 1) != wantCall || calls > 1 {
				t.Errorf("transport calls = %d, want one call = %v", calls, wantCall)
			}
		})
	}
}

func TestCrossPlatformCoverageAuditFallbackReadsLatestProfile(t *testing.T) {
	dir := t.TempDir()
	cached := audit.Actor{UserID: "ua", Name: "Alice", CorpID: "ca", CorpName: "CorpA"}
	current := audit.Actor{UserID: "ub", Name: "Bob", CorpID: "cb", CorpName: "CorpB"}
	manager := NewTokenManager()
	testseam.Swap(t, &runtimeTokenManager, manager)
	installTokenManagerFakes(t, func() (*auth.TokenData, error) {
		return &auth.TokenData{
			AccessToken: "access", ExpiresAt: time.Now().Add(time.Hour),
			UserID: cached.UserID, UserName: cached.Name, CorpID: cached.CorpID, CorpName: cached.CorpName,
		}, nil
	})
	if err := auth.WriteTokenMarker(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Get(t.Context(), dir, ""); err != nil {
		t.Fatal(err)
	}
	assertActor := func(want audit.Actor) {
		t.Helper()
		if got, _ := auditIdentity(dir, "", audit.Actor{}, false); got != want {
			t.Fatalf("audit actor = %+v, want %+v", got, want)
		}
	}

	assertActor(cached)
	profilesPath := filepath.Join(dir, "profiles.json")
	profiles := `{"version":3,"currentProfile":"cb:ub","profiles":[{"name":"beta","userId":"ub","userName":"Bob","corpId":"cb","corpName":"CorpB"}]}`
	if err := os.WriteFile(profilesPath, []byte(profiles), 0o600); err != nil {
		t.Fatal(err)
	}
	// The profile file can become visible before the updated token marker.
	assertActor(current)
	if err := os.Remove(profilesPath); err != nil {
		t.Fatal(err)
	}
	if err := auth.DeleteTokenMarker(dir); err != nil {
		t.Fatal(err)
	}
	assertActor(audit.Actor{})
}

func TestCrossPlatformCoverageAuditManualTokenFallback(t *testing.T) {
	installAuthRefreshRunnerSeams(t)
	dir := t.TempDir()
	t.Setenv("DWS_CONFIG_DIR", dir)
	manager := NewTokenManager()
	testseam.Swap(t, &runtimeTokenManager, manager)
	oldOrg := audit.Actor{UserID: "ua", Name: "Alice", CorpID: "ca", CorpName: "CorpA"}
	manualActor := audit.Actor{UserID: "manual-user", Name: "Manual user"}
	const metadata = `{"version":3,"currentProfile":"ca:ua","profiles":[{"name":"alpha","userId":"ua","userName":"Alice","corpId":"ca","corpName":"CorpA"}]}`
	if err := os.WriteFile(filepath.Join(dir, "profiles.json"), []byte(metadata), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := auth.WriteManualTokenMarker(dir); err != nil {
		t.Fatal(err)
	}

	loads := 0
	installTokenManagerFakes(t, func() (*auth.TokenData, error) {
		loads++
		return &auth.TokenData{
			AccessToken: "manual", ExpiresAt: time.Now().Add(time.Hour),
			UserID: manualActor.UserID, UserName: manualActor.Name,
		}, nil
	})
	metadataReads := 0
	testseam.Swap(t, &auditResolveProfileMetadata, func(configDir, profile string) (*auth.ProfileMetadata, error) {
		metadataReads++
		return auth.ResolveProfileMetadataReadOnly(configDir, profile)
	})
	runner := authRefreshTestRunner(nil)
	sink := &auditCoverageSink{}
	runner.auditSink = sink
	invocation := authRefreshTestInvocation()
	invocation.DryRun = true
	if _, err := runner.executeInvocation(t.Context(), "https://example.test", invocation); err != nil {
		t.Fatal(err)
	}
	if len(sink.events) != 1 || loads != 0 {
		t.Fatalf("dry-run events = %d, credential loads = %d", len(sink.events), loads)
	}
	if got := sink.events[0].Actor; got != (audit.Actor{}) {
		t.Fatalf("dry-run actor = %+v, want empty", got)
	}

	assertActor := func(profile string, want audit.Actor) {
		t.Helper()
		if got, _ := auditIdentity(dir, profile, audit.Actor{}, false); got != want {
			t.Fatalf("audit actor for %q = %+v, want %+v", profile, got, want)
		}
	}
	if _, err := manager.Get(t.Context(), dir, ""); err != nil {
		t.Fatal(err)
	}
	assertActor("  ", manualActor)
	assertActor("alpha", oldOrg)
	if err := auth.WriteManualTokenMarker(dir); err != nil {
		t.Fatal(err)
	}
	assertActor("", audit.Actor{})
	if loads != 1 || metadataReads != 1 {
		t.Fatalf("credential loads = %d, metadata reads = %d, want 1 each", loads, metadataReads)
	}
}

func TestCrossPlatformCoverageAuditManualTokenMarkerReadError(t *testing.T) {
	dir := t.TempDir()
	testseam.Swap(t, &auditManualTokenMarkerActive, func(configDir string) (bool, error) {
		if configDir != dir {
			t.Fatalf("marker config directory = %q, want %q", configDir, dir)
		}
		return false, errors.New("unreadable marker")
	})
	testseam.Swap(t, &auditResolveProfileMetadata, func(string, string) (*auth.ProfileMetadata, error) {
		t.Fatal("unreadable default marker must skip organization metadata")
		return nil, nil
	})
	got, _ := auditIdentity(dir, "", audit.Actor{UserID: "unknown"}, false)
	if got != (audit.Actor{}) {
		t.Fatalf("audit actor = %+v, want empty", got)
	}
}

func TestCrossPlatformCoverageAuditCachedActorValidity(t *testing.T) {
	dir := t.TempDir()
	var nilManager *TokenManager
	if actor, ok := nilManager.CachedActorForProfile(dir, ""); ok || actor != (audit.Actor{}) {
		t.Fatalf("nil manager returned actor %+v, known=%v", actor, ok)
	}
	manager := NewTokenManager()
	if actor, ok := manager.CachedActorForProfile("relative", ""); ok || actor != (audit.Actor{}) {
		t.Fatalf("relative path returned actor %+v, known=%v", actor, ok)
	}
	if err := auth.WriteTokenMarker(dir); err != nil {
		t.Fatal(err)
	}
	expiresAt := time.Now().Add(time.Hour)
	installTokenManagerFakes(t, func() (*auth.TokenData, error) {
		return &auth.TokenData{AccessToken: "access", ExpiresAt: expiresAt, UserID: "user"}, nil
	})
	if _, err := manager.Get(t.Context(), dir, ""); err != nil {
		t.Fatal(err)
	}
	if actor, ok := manager.CachedActorForProfile(dir, ""); !ok || actor.UserID != "user" {
		t.Fatalf("current marker returned actor %+v, known=%v", actor, ok)
	}
	if err := auth.WriteTokenMarker(dir); err != nil {
		t.Fatal(err)
	}
	if actor, ok := manager.CachedActorForProfile(dir, ""); ok || actor != (audit.Actor{}) {
		t.Fatalf("superseded marker returned actor %+v, known=%v", actor, ok)
	}
	// Publish a snapshot that was fresh at load time, but is expired now.
	manager.now = func() time.Time { return expiresAt.Add(-2 * time.Hour) }
	expiresAt = time.Now().Add(-time.Minute)
	if _, err := manager.Get(t.Context(), dir, ""); err != nil {
		t.Fatal(err)
	}
	if actor, ok := manager.CachedActorForProfile(dir, ""); ok || actor != (audit.Actor{}) {
		t.Fatalf("expired snapshot returned actor %+v, known=%v", actor, ok)
	}
}

func TestCrossPlatformCoverageAuditInvocationUsesRefreshedActor(t *testing.T) {
	for _, mode := range []string{"transport 401", "business classification"} {
		t.Run(mode, func(t *testing.T) {
			installAuthRefreshRunnerSeams(t)
			t.Setenv("DWS_CONFIG_DIR", t.TempDir())
			unauthorized := apperrors.NewAuth("unauthorized", apperrors.WithReason("http_401"))
			classifications := 0
			edition.Override(&edition.Hooks{
				OnAuthError: func(_ string, err error) error {
					return &authretry.AuthRefreshRequired{Cause: err}
				},
				ClassifyToolResult: func(content map[string]any) error {
					if content["expired"] == true {
						classifications++
						// The business-error classifier runs after the first edition hook.
						if classifications == 2 {
							return &authretry.AuthRefreshRequired{Cause: unauthorized}
						}
					}
					return nil
				},
			})
			data := auth.TokenData{AccessToken: "old", UserID: "ua", UserName: "Alice", CorpID: "ca", CorpName: "Old Org"}
			testseam.Swap(t, &newAccessTokenProvider, func(string) accessTokenGetter {
				return tokenManagerSnapshotProvider{load: func() (*auth.TokenData, error) {
					return &data, nil
				}}
			})
			testseam.Swap(t, &runnerForceRefreshRejectedAccessToken, func(_ context.Context, _, rejected string) (string, error) {
				if rejected != "old" {
					t.Fatalf("rejected token = %q, want old", rejected)
				}
				data.AccessToken, data.CorpName = "new", "New Org"
				return data.AccessToken, nil
			})
			testseam.Swap(t, &runnerCallTool, func(client *transport.Client, _ context.Context, _, _ string, _ map[string]any) (transport.ToolCallResult, error) {
				if client.AuthToken == "old" {
					if mode == "business classification" {
						return transport.ToolCallResult{IsError: true, Content: map[string]any{"expired": true}}, nil
					}
					return transport.ToolCallResult{}, unauthorized
				}
				if client.AuthToken != "new" {
					t.Fatalf("unexpected retry bearer %q", client.AuthToken)
				}
				return transport.ToolCallResult{Content: map[string]any{"value": "ok"}}, nil
			})

			runner := authRefreshTestRunner(nil)
			sink := &auditCoverageSink{}
			runner.auditSink = sink
			if _, err := runner.executeInvocation(context.Background(), "https://example.test", authRefreshTestInvocation()); err != nil {
				t.Fatal(err)
			}
			if len(sink.events) != 2 {
				t.Fatalf("got %d events, want one retry and one outer event", len(sink.events))
			}
			want := audit.Actor{UserID: "ua", Name: "Alice", CorpID: "ca", CorpName: "New Org"}
			for _, event := range sink.events {
				if event.Actor != want || event.Result != "success" {
					t.Fatalf("event = %+v, want success for %+v", event, want)
				}
			}
		})
	}
}

// TestCloseAuditSinkDrainsOnErrorPath guards the reviewer's V5 finding: when a
// command's RunE returns an error, Cobra skips PersistentPostRunE, so the audit
// drain must instead happen through the unconditional defer in Execute that calls
// CloseAuditSink. This test wires a real forwarder-backed sink into the shared
// slot and asserts CloseAuditSink flushes the queued forward exactly as the
// error-path defer would, and that a second call is a harmless no-op.
func TestCloseAuditSinkDrainsOnErrorPath(t *testing.T) {
	var delivered int64
	var releaseOnce sync.Once
	release := make(chan struct{})
	releaseFn := func() { releaseOnce.Do(func() { close(release) }) }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		<-release // hold the request until the drain awaits it
		atomic.AddInt64(&delivered, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	defer releaseFn() // LIFO: unblock any in-flight handler before srv.Close()

	writer, err := audit.NewDateRotatingWriter(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	fwd := audit.NewHTTPForwarder(srv.URL, "", audit.RedactNone, nil)
	sink := audit.NewFileSink(writer, audit.NewChain(""), fwd)

	prevSink := sharedAuditSink
	t.Cleanup(func() {
		sharedAuditSink = prevSink
		auditCloseOnce = sync.Once{}
	})
	sharedAuditSink = sink
	auditCloseOnce = sync.Once{}

	if err := sink.Emit(&audit.Event{Timestamp: time.Unix(0, 0), Product: "calendar", Command: "event_list", Result: "error"}); err != nil {
		t.Fatalf("emit: %v", err)
	}
	if got := atomic.LoadInt64(&delivered); got != 0 {
		t.Fatalf("forward delivered before drain: %d", got)
	}

	// Let the held request complete, then drain via the same entry point the
	// error-path defer uses. CloseAuditSink blocks until the forward goroutine
	// observes the HTTP response, so the counter is settled when it returns.
	releaseFn()
	CloseAuditSink()

	if got := atomic.LoadInt64(&delivered); got != 1 {
		t.Fatalf("forward not drained on error path: delivered=%d, want 1", got)
	}

	// Idempotent: the success-path PersistentPostRunE and the defer both call it.
	CloseAuditSink()
}
