package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/audit"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/executor"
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

const staleAuditProfile = `{"version":3,"currentProfile":"org-b:user-b","profiles":[{"name":"old","userId":"user-b","userName":"Bob","corpId":"org-b","corpName":"Old Org"}]}`

func TestCrossPlatformCoverageAuditInvocationWithoutTrustedActor(t *testing.T) {
	installAuthRefreshRunnerSeams(t)
	dir := t.TempDir()
	t.Setenv("DWS_CONFIG_DIR", dir)
	t.Setenv(keychain.DisableKeychainEnv, "1")
	t.Setenv(keychain.StorageDirEnv, filepath.Join(dir, "empty-credentials"))
	if err := os.WriteFile(filepath.Join(dir, "profiles.json"), []byte(staleAuditProfile), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := auth.WriteTokenMarker(dir); err != nil {
		t.Fatal(err)
	}
	cached := audit.Actor{UserID: "cached-user", CorpID: "cached-org"}
	loads := 0
	installTokenManagerFakes(t, func() (*auth.TokenData, error) {
		loads++
		return &auth.TokenData{
			AccessToken: "primed-token", ExpiresAt: time.Now().Add(time.Hour),
			UserID: cached.UserID, CorpID: cached.CorpID,
		}, nil
	})

	for _, tc := range []struct {
		name            string
		flags           *GlobalFlags
		dryRun          bool
		scopedToken     string
		plugin          bool
		bearerOnly      bool
		wantErr         error
		wantBearer      string
		warmCache       bool
		wantResolutions int
	}{
		{name: "explicit token", flags: &GlobalFlags{Token: "explicit-token"}, wantBearer: "explicit-token", warmCache: true, wantResolutions: 1},
		{name: "scoped token", scopedToken: "scoped-token", wantBearer: "scoped-token", warmCache: true},
		{name: "plugin token", plugin: true, wantBearer: "plugin-token", warmCache: true},
		{name: "missing OAuth credential", wantErr: auth.ErrTokenDataNotFound, warmCache: true, wantResolutions: 1},
		{name: "bearer-only credential", bearerOnly: true, wantBearer: "legacy-token", warmCache: true, wantResolutions: 1},
		{name: "cold dry-run", dryRun: true},
		{name: "cold mock", flags: &GlobalFlags{Mock: true}},
		{name: "explicit token dry-run", flags: &GlobalFlags{Token: "explicit-token"}, dryRun: true, warmCache: true},
		{name: "explicit token mock", flags: &GlobalFlags{Token: "explicit-token", Mock: true}, warmCache: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manager := NewTokenManager()
			testseam.Swap(t, &runtimeTokenManager, manager)
			if tc.warmCache {
				if _, err := manager.Get(t.Context(), dir, ""); err != nil {
					t.Fatal(err)
				}
				if actor, ok := manager.CachedActorForProfile(dir, ""); !ok || actor != cached {
					t.Fatalf("primed cache = %+v, present = %v", actor, ok)
				}
			}
			initialLoads := loads
			resolutions := 0
			testseam.Swap(t, &runnerResolveAuthSnapshot, func(r *runtimeRunner, ctx context.Context) (AccessTokenSnapshot, error) {
				resolutions++
				if tc.bearerOnly {
					return AccessTokenSnapshot{AccessToken: "legacy-token"}, nil
				}
				if tc.wantErr != nil {
					return AccessTokenSnapshot{}, tc.wantErr
				}
				return r.resolveAuthSnapshot(ctx)
			})
			calls := 0
			testseam.Swap(t, &runnerCallTool, func(client *transport.Client, _ context.Context, _, _ string, _ map[string]any) (transport.ToolCallResult, error) {
				calls++
				if client.AuthToken != tc.wantBearer {
					t.Error("request used an unexpected bearer")
				}
				return transport.ToolCallResult{Content: map[string]any{"value": "ok"}}, nil
			})
			runner := authRefreshTestRunner(tc.flags)
			sink := &auditCoverageSink{}
			runner.auditSink = sink
			invocation := authRefreshTestInvocation()
			invocation.Tool = "update_record"
			invocation.DryRun = tc.dryRun
			if tc.plugin {
				RegisterPluginAuth(invocation.CanonicalProduct, &PluginAuth{Token: "plugin-token"})
				t.Cleanup(func() { ClearPluginAuth(invocation.CanonicalProduct) })
			}
			ctx := t.Context()
			if tc.scopedToken != "" {
				ctx = context.WithValue(ctx, scopedAuthTokenKey, tc.scopedToken)
			}
			_, err := runner.executeInvocation(ctx, "https://example.test", invocation)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("request error = %v, want %v", err, tc.wantErr)
			}
			if len(sink.events) != 1 {
				t.Fatalf("audit events = %d, want 1", len(sink.events))
			}
			if actor := sink.events[0].Actor; actor != (audit.Actor{}) {
				t.Errorf("audit actor = %+v, want empty", actor)
			}
			wantCalls := 0
			if tc.wantBearer != "" {
				wantCalls = 1
			}
			if calls != wantCalls || resolutions != tc.wantResolutions || loads != initialLoads {
				t.Errorf("transport calls = %d, auth resolutions = %d, extra credential loads = %d, want %d, %d, 0", calls, resolutions, loads-initialLoads, wantCalls, tc.wantResolutions)
			}
		})
	}
}

func TestCrossPlatformCoverageAuditInvocationDoesNotReuseForeignProfile(t *testing.T) {
	installAuthRefreshRunnerSeams(t)
	dir := t.TempDir()
	t.Setenv("DWS_CONFIG_DIR", dir)
	t.Setenv(keychain.DisableKeychainEnv, "1")
	if err := os.WriteFile(filepath.Join(dir, "profiles.json"), []byte(staleAuditProfile), 0o600); err != nil {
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
			if loads != tc.wantLoads {
				t.Errorf("custom loads = %d, want %d", loads, tc.wantLoads)
			}
			if wantCall := tc.wantBearer != ""; (calls == 1) != wantCall || calls > 1 {
				t.Errorf("transport calls = %d, want one call = %v", calls, wantCall)
			}
		})
	}
}

func TestCrossPlatformCoverageAuditCachedActorValidity(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DWS_CONFIG_DIR", dir)
	if err := os.WriteFile(filepath.Join(dir, "profiles.json"), []byte(staleAuditProfile), 0o600); err != nil {
		t.Fatal(err)
	}
	var nilManager *TokenManager
	if actor, ok := nilManager.CachedActorForProfile(dir, ""); ok || actor != (audit.Actor{}) {
		t.Fatalf("nil manager returned actor %+v, known=%v", actor, ok)
	}
	manager := &TokenManager{} // A zero-value manager uses the wall clock.
	testseam.Swap(t, &runtimeTokenManager, manager)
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
	assertAuditActor := func(want audit.Actor) {
		t.Helper()
		if actor, _ := auditIdentity(dir, "", audit.Actor{}, false); actor != want {
			t.Fatalf("audit actor = %+v, want %+v", actor, want)
		}
	}
	assertAuditActor(audit.Actor{UserID: "user"})
	sink := &auditCoverageSink{}
	emitAuditWithActor(t.Context(), sink, "failed-local", time.Now(), executor.Invocation{}, "", errors.New("local failure"), "test", "", audit.Actor{}, false)
	if len(sink.events) != 1 || sink.events[0].Actor != (audit.Actor{}) {
		t.Fatalf("failed local audit did not leave the actor empty")
	}
	t.Run("opaque storage cannot inherit the cache", func(t *testing.T) {
		previousHooks := edition.Get()
		t.Cleanup(func() { edition.Override(previousHooks) })
		edition.Override(&edition.Hooks{DeleteToken: func(string) error { return nil }})
		if actor, _ := auditIdentity(dir, "", audit.Actor{}, false); actor != (audit.Actor{}) {
			t.Fatalf("opaque storage returned cached actor %+v", actor)
		}
	})
	if err := auth.WriteTokenMarker(dir); err != nil {
		t.Fatal(err)
	}
	if actor, ok := manager.CachedActorForProfile(dir, ""); ok || actor != (audit.Actor{}) {
		t.Fatalf("superseded marker returned actor %+v, known=%v", actor, ok)
	}
	assertAuditActor(audit.Actor{})
	if _, err := manager.Get(t.Context(), dir, ""); err != nil {
		t.Fatal(err)
	}
	assertAuditActor(audit.Actor{UserID: "user"})
	if err := auth.WriteManualTokenMarker(dir); err != nil {
		t.Fatal(err)
	}
	assertAuditActor(audit.Actor{})
	// Advance the manager clock while the snapshot is still valid by wall time.
	now := expiresAt.Add(-time.Hour)
	manager.now = func() time.Time { return now }
	if _, err := manager.Get(t.Context(), dir, ""); err != nil {
		t.Fatal(err)
	}
	assertAuditActor(audit.Actor{UserID: "user"})
	now = expiresAt
	if actor, ok := manager.CachedActorForProfile(dir, ""); ok || actor != (audit.Actor{}) {
		t.Fatalf("expired snapshot returned actor %+v, known=%v", actor, ok)
	}
	assertAuditActor(audit.Actor{})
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

func TestCrossPlatformCoverageAuditInvocationUsesPATRetryActor(t *testing.T) {
	const endpoint = "https://example.test"
	actorA := audit.Actor{UserID: "ua", Name: "Alice", CorpID: "ca", CorpName: "Org A"}
	actorB := audit.Actor{UserID: "ub", Name: "Bob", CorpID: "cb", CorpName: "Org B"}
	actorC := audit.Actor{UserID: "uc", Name: "Carol", CorpID: "cc", CorpName: "Org C"}
	missingCredentials := errors.New("retry credentials unavailable")
	for _, tc := range []struct {
		name       string
		trigger    string
		refresh    bool
		wantErr    error
		wantActor  audit.Actor
		wantEvents int
		wantTokens []string
	}{
		{name: "preflight PAT check", trigger: "preflight", wantActor: actorB, wantEvents: 2, wantTokens: []string{"new"}},
		{name: "edition PAT check", trigger: "edition", wantActor: actorB, wantEvents: 2, wantTokens: []string{"old", "new"}},
		{name: "open source PAT check", trigger: "structured", wantActor: actorB, wantEvents: 2, wantTokens: []string{"old", "new"}},
		{name: "transport PAT scope", trigger: "transport", wantActor: actorB, wantEvents: 2, wantTokens: []string{"old", "new"}},
		{name: "field read PAT scope", trigger: "field", wantActor: actorB, wantEvents: 2, wantTokens: []string{"old", "new"}},
		{name: "business PAT scope", trigger: "business", wantActor: actorB, wantEvents: 2, wantTokens: []string{"old", "new"}},
		{name: "PAT followed by OAuth refresh", trigger: "structured", refresh: true, wantActor: actorC, wantEvents: 3, wantTokens: []string{"old", "new", "refreshed"}},
		{name: "retry loses credentials", trigger: "transport", wantErr: missingCredentials, wantEvents: 2, wantTokens: []string{"old"}},
		{name: "authorization cancelled before retry", trigger: "transport", wantErr: context.Canceled, wantActor: actorA, wantEvents: 1, wantTokens: []string{"old"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			installAuthRefreshRunnerSeams(t)
			dir := t.TempDir()
			t.Setenv("DWS_CONFIG_DIR", dir)
			t.Setenv(auth.AgentCodeEnv, "")
			if err := auth.WriteTokenMarker(dir); err != nil {
				t.Fatal(err)
			}
			tokenFor := func(bearer string, actor audit.Actor) *auth.TokenData {
				return &auth.TokenData{
					AccessToken: bearer, ExpiresAt: time.Now().Add(time.Hour),
					UserID: actor.UserID, UserName: actor.Name, CorpID: actor.CorpID, CorpName: actor.CorpName,
				}
			}
			currentToken := tokenFor("old", actorA)
			approvalGranted := false
			prefetchStarted := make(chan struct{})
			testseam.Swap(t, &runnerGetCachedRuntimeToken, func(context.Context) (string, error) {
				close(prefetchStarted)
				return "", nil
			})
			installTokenManagerFakes(t, func() (*auth.TokenData, error) {
				if approvalGranted {
					<-prefetchStarted // Run starts prefetch before resolving the retry token.
					if tc.wantErr != nil {
						return nil, tc.wantErr
					}
				}
				return currentToken, nil
			})
			testseam.Swap(t, &patPollDeviceFlowWithInterval, func(context.Context, string, string, io.Writer, time.Duration) (string, string, error) {
				return auth.StatusApproved, "test-auth-code", nil
			})
			testseam.Swap(t, &patExchangeCodeForToken, func(context.Context, string, string) (*auth.TokenData, error) {
				return tokenFor("new", actorB), nil
			})
			testseam.Swap(t, &patSaveTokenData, func(_ string, token *auth.TokenData) error {
				currentToken = token
				approvalGranted = true
				return nil
			})
			testseam.Swap(t, &patSleep, func(time.Duration) {})
			testseam.Swap(t, &patWaitForAuthorization, func(context.Context, string, io.Writer) (bool, error) {
				if tc.wantErr == context.Canceled {
					return false, context.Canceled
				}
				currentToken = tokenFor("new", actorB)
				approvalGranted = true
				return true, nil
			})

			patCheck := &apperrors.PATError{RawJSON: makePATErrorJSON("test-flow", "")}
			testseam.Swap(t, &runnerPreflightDocDownload, func(_ *runtimeRunner, _ context.Context, client *transport.Client, _ string, _ executor.Invocation) error {
				if tc.trigger == "preflight" && client.AuthToken == "old" {
					return patCheck
				}
				return nil
			})
			edition.Override(&edition.Hooks{
				ClassifyToolResult: func(content map[string]any) error {
					if content["pat_check"] == true {
						return patCheck
					}
					return nil
				},
				OnAuthError: func(_ string, err error) error { return &authretry.AuthRefreshRequired{Cause: err} },
			})
			testseam.Swap(t, &runnerForceRefreshRejectedAccessToken, func(_ context.Context, _, rejected string) (string, error) {
				if rejected != "new" {
					t.Fatalf("refresh rejected bearer = %q, want new", rejected)
				}
				currentToken = tokenFor("refreshed", actorC)
				ResetRuntimeTokenCache()
				return currentToken.AccessToken, nil
			})

			const scopeMessage = "missing_scope: calendar:write"
			var callTokens []string
			testseam.Swap(t, &runnerCallTool, func(client *transport.Client, _ context.Context, _, _ string, _ map[string]any) (transport.ToolCallResult, error) {
				callTokens = append(callTokens, client.AuthToken)
				if client.AuthToken == "old" {
					switch tc.trigger {
					case "edition":
						return transport.ToolCallResult{Content: map[string]any{"pat_check": true}}, nil
					case "structured":
						return transport.ToolCallResult{Content: map[string]any{
							"code": "AGENT_CODE_NOT_EXISTS", "data": map[string]any{"flowId": "test-flow"},
						}}, nil
					case "transport":
						return transport.ToolCallResult{}, apperrors.NewAuth(scopeMessage)
					case "field":
						return transport.ToolCallResult{Content: map[string]any{
							"status": "error", "error": map[string]any{"code": "missing_scope", "message": scopeMessage},
						}}, nil
					case "business":
						return transport.ToolCallResult{IsError: true, Content: map[string]any{"message": scopeMessage}}, nil
					}
				}
				if tc.refresh && client.AuthToken == "new" {
					return transport.ToolCallResult{}, apperrors.NewAuth("unauthorized", apperrors.WithReason("http_401"))
				}
				return transport.ToolCallResult{Content: map[string]any{"value": "ok"}}, nil
			})

			invocation := authRefreshTestInvocation()
			invocation.Kind = "helper_invocation"
			t.Setenv("DINGTALK_AUTH_RETRY_TEST_PRODUCT_MCP_URL", endpoint)
			if tc.trigger == "field" {
				invocation.CanonicalProduct, invocation.Tool = "aitable", "list_field_groups"
				t.Setenv("DINGTALK_AITABLE_MCP_URL", endpoint)
			}
			runner := authRefreshTestRunner(nil)
			sink := &auditCoverageSink{}
			runner.auditSink = sink
			_, err := runner.executeInvocation(t.Context(), endpoint, invocation)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("invocation error = %v, want %v", err, tc.wantErr)
			}
			if !slices.Equal(callTokens, tc.wantTokens) || len(sink.events) != tc.wantEvents {
				t.Fatalf("transport bearers = %v, audit events = %d, want %v and %d", callTokens, len(sink.events), tc.wantTokens, tc.wantEvents)
			}
			wantResult := "success"
			if tc.wantErr != nil {
				wantResult = "error"
			}
			for i, event := range sink.events {
				if event.Actor != tc.wantActor || event.Result != wantResult {
					t.Errorf("event %d: actor = %+v, result = %s, want %+v and %s", i, event.Actor, event.Result, tc.wantActor, wantResult)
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
