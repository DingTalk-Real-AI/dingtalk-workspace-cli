package app

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/audit"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/consume"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/personal"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
)

// Runner.Run starts a token prefetch per invocation, even with an explicit
// fixture token. Join all prefetches before restoring the seam and config dir.
func stubContextRunnerPrefetch(t *testing.T, calls int) {
	t.Helper()
	done := make(chan struct{}, calls)
	testseam.Swap(t, &runnerGetCachedRuntimeToken, func(context.Context) (string, error) {
		done <- struct{}{}
		return "test-token", nil
	})
	t.Cleanup(func() {
		timeout := time.After(5 * time.Second)
		for range calls {
			select {
			case <-done:
			case <-timeout:
				t.Fatal("token prefetch did not finish before fixture cleanup")
			}
		}
	})
}

func TestCrossPlatformCoverageAITablePreflightStopsBeforeAnyCreate(t *testing.T) {
	for _, keys := range [][]string{{personal.EventAITableRecordCreated}, {personal.EventAITableRecordCreated, personal.EventAITableRecordUpdated}} {
		t.Run(keys[len(keys)-1], func(t *testing.T) {
			t.Cleanup(installPersonalManySeams(t))
			t.Setenv("DWS_CONFIG_DIR", t.TempDir())
			identity := personal.Identity{AccessToken: "listener-token", CorpID: "corp", UserID: "user", ClientID: "client", SourceID: "open"}
			testseam.Swap(t, &personalResolveEventIdentity, func(context.Context, string, string, ...personalIdentityOptions) (personal.Identity, error) {
				return identity, nil
			})
			testseam.Swap(t, &personalValidateConsumeConfig, func(consume.Config) error { return nil })
			testseam.Swap(t, &personalNewSubscriptionAttemptStore, func(string) personalSubscriptionAttemptStore {
				t.Fatal("preflight rejection consumed a subscription-create reservation")
				return nil
			})
			failure := parseAITableCapability(`{"status":"error","error":{"type":"AUTH_ERROR","code":"AITABLE_EVENT_MANAGER_REQUIRED","message":"需要文档管理员权限","retryable":false}}`, "baseExample")
			testseam.Swap(t, &personalAITableCapabilityCheck, func(_ context.Context, got personal.Identity, baseID string) error {
				if got != identity || baseID != "baseExample" {
					t.Fatal("preflight target/identity changed")
				}
				return failure
			})
			testseam.Swap(t, &personalEnsureSubscription, func(context.Context, *personal.Client, personal.Identity, personalConsumeOptions) (*personal.Subscription, string, string, error) {
				t.Fatal("created/reused subscription after rejected preflight")
				return nil, "", "", nil
			})
			command := newEventConsumeCommand()
			var output bytes.Buffer
			command.SetOut(&output)
			command.SetErr(&output)
			command.SetArgs(append(append([]string{}, keys...), "--preflight-base-id", "baseExample", "--duration", "1s"))
			err := corecmd.ExecuteForTest(command)
			if !errors.Is(err, failure) {
				t.Fatalf("lost server error: %v", err)
			}
		})
	}
}

// Exercise the user command through the real MCP runner before subscription
// orchestration; the injected transport keeps this test local and read-only.
func TestCrossPlatformCoverageAITablePreflightUserCommandFlow(t *testing.T) {
	for _, scope := range []struct {
		name string
		keys []string
	}{
		{"single", []string{personal.EventAITableRecordUpdated}},
		{"multi", []string{personal.EventAITableRecordCreated, personal.EventAITableRecordUpdated}},
	} {
		for _, denied := range []bool{false, true} {
			t.Run(scope.name+"/"+map[bool]string{false: "allowed", true: "denied"}[denied], func(t *testing.T) {
				t.Cleanup(installPersonalManySeams(t))
				t.Setenv("DWS_CONFIG_DIR", t.TempDir())
				t.Setenv("DINGTALK_AITABLE_MCP_URL", "https://aitable.example.test")
				identity := personal.Identity{AccessToken: "listener-token", CorpID: "corp", UserID: "user", ClientID: "client", SourceID: "open"}
				testseam.Swap(t, &personalResolveEventIdentity, func(context.Context, string, string, ...personalIdentityOptions) (personal.Identity, error) {
					return identity, nil
				})
				testseam.Swap(t, &personalValidateConsumeConfig, func(consume.Config) error { return nil })
				testseam.Swap(t, &personalAITableCapabilityCheck, checkPersonalAITableCapability)
				stubContextRunnerPrefetch(t, 1)
				testseam.Swap(t, &runnerResolveAuthSnapshot, func(*runtimeRunner, context.Context) (AccessTokenSnapshot, error) {
					return AccessTokenSnapshot{AccessToken: identity.AccessToken}, nil
				})
				runner := &runtimeRunner{transport: transport.NewClient(nil), auditSink: audit.NopSink{}, globalFlags: &GlobalFlags{Timeout: 1}}
				helpers.InitDepsForTest(t, newToolCallerAdapter(runner, runner.globalFlags))
				var order []string
				testseam.Swap(t, &runnerCallTool, func(client *transport.Client, _ context.Context, endpoint, tool string, params map[string]any) (transport.ToolCallResult, error) {
					if client.AuthToken != identity.AccessToken || endpoint != "https://aitable.example.test" || tool != "get_event_capability" || params["baseId"] != "baseExample" {
						t.Fatal("preflight changed the listener identity or Base")
					}
					order = append(order, "preflight")
					if denied {
						return transport.ToolCallResult{Content: map[string]any{"status": "error", "error": map[string]any{"type": "AUTH_ERROR", "code": "AITABLE_EVENT_MANAGER_REQUIRED", "message": "需要文档管理员权限", "retryable": false}}}, nil
					}
					return transport.ToolCallResult{Content: map[string]any{
						"status": "success",
						"data":   map[string]any{"baseId": "baseExample", "supported": true},
						"error":  map[string]any{},
					}}, nil
				})
				testseam.Swap(t, &personalEnsureSubscription, func(_ context.Context, _ *personal.Client, got personal.Identity, opts personalConsumeOptions) (*personal.Subscription, string, string, error) {
					if got != identity {
						t.Fatal("subscription changed the listener identity")
					}
					order = append(order, "subscribe:"+opts.EventKey)
					return &personal.Subscription{SubscribeID: "sub-" + opts.EventKey}, opts.EventKey, "all", nil
				})
				testseam.Swap(t, &personalUpsertRunState, func(string, personal.RunState) error { return nil })
				testseam.Swap(t, &personalRemoveRunStates, func(string, []string) error { return nil })
				deleted := 0
				testseam.Swap(t, &personalDeleteSubscription, func(*personal.Client, context.Context, string) error { deleted++; return nil })
				testseam.Swap(t, &personalConsumeRun, func(context.Context, consume.Config) error {
					order = append(order, "consume")
					return nil
				})
				testseam.Swap(t, &personalConsumeRunMany, func(_ context.Context, _ consume.Config, specs []consume.ConsumerSpec) error {
					if len(specs) != len(scope.keys) {
						t.Fatal("consumed before all subscriptions were ready")
					}
					order = append(order, "consume")
					return nil
				})
				command := newEventConsumeCommand()
				var output bytes.Buffer
				command.SetOut(&output)
				command.SetErr(&output)
				command.SetArgs(append(append([]string{}, scope.keys...), "--preflight-base-id", "baseExample", "--flatten", "--max-events", "1"))
				err := corecmd.ExecuteForTest(command)
				want := []string{"preflight"}
				if denied {
					if err == nil || deleted != 0 {
						t.Fatalf("rejected preflight changed subscriptions: err=%v deleted=%d", err, deleted)
					}
				} else {
					if err != nil || deleted != len(scope.keys) {
						t.Fatalf("listener did not complete and clean up: err=%v deleted=%d", err, deleted)
					}
					for _, key := range scope.keys {
						want = append(want, "subscribe:"+key)
					}
					want = append(want, "consume")
				}
				if !reflect.DeepEqual(order, want) {
					t.Fatalf("listener order=%v, want=%v", order, want)
				}
			})
		}
	}
}

func TestCrossPlatformCoverageAITablePreflightLocalValidationAndDryRun(t *testing.T) {
	command := newEventConsumeCommand()
	command.SetArgs([]string{"--as", "app", "--preflight-base-id", "baseExample", "--dry-run"})
	if err := corecmd.ExecuteForTest(command); apperrors.ExitCode(err) != 3 {
		t.Fatal("app identity accepted user-only preflight flag")
	}
	t.Run("app-mode-user-flag-boundary", func(t *testing.T) {
		testseam.Swap(t, &eventNormalizeAs, func(string) (string, error) { return "app", nil })
		for _, flag := range []string{"--preflight-base-id", "--query"} {
			cmd := newEventConsumeCommand()
			var output bytes.Buffer
			cmd.SetOut(&output)
			cmd.SetErr(&output)
			cmd.SetArgs([]string{"--as", "app", flag, "baseExample"})
			if err := corecmd.ExecuteForTest(cmd); apperrors.ExitCode(err) != 3 {
				t.Fatal("app stream accepted user-only flag")
			}
		}
	})
	for _, keys := range [][]string{{personal.EventAITableRecordCreated}, {personal.EventAITableRecordCreated, personal.EventAITableRecordUpdated}} {
		if err := runPersonalEventConsume(newPersonalCoverageCommand(), personalConsumeOptions{EventKeys: keys}); apperrors.ExitCode(err) != 3 {
			t.Fatal("missing preflight target reached identity resolution")
		}
	}
	if err := validatePersonalAITablePreflightTarget(personalConsumeOptions{EventKey: personal.EventAITableTableUpdated}); err == nil {
		t.Fatal("missing target accepted")
	}
	if err := validatePersonalAITablePreflightTarget(personalConsumeOptions{EventKey: personal.EventMinutesTaskCreated, PreflightBaseID: "baseExample"}); err == nil {
		t.Fatal("non-aitable target accepted")
	}
	if err := preflightPersonalAITable(context.Background(), personal.Identity{}, personalConsumeOptions{EventKey: personal.EventMinutesTaskCreated}); err != nil {
		t.Fatal(err)
	}
	if err := preflightPersonalAITable(context.Background(), personal.Identity{}, personalConsumeOptions{EventKey: personal.EventMinutesTaskCreated, PreflightBaseID: "baseExample"}); err == nil {
		t.Fatal("unused target accepted")
	}
	if err := preflightPersonalAITable(context.Background(), personal.Identity{}, personalConsumeOptions{EventKey: personal.EventAITableRecordCreated}); err == nil {
		t.Fatal("missing target bypass")
	}
	t.Cleanup(installPersonalManySeams(t))
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	testseam.Swap(t, &personalResolveEventIdentity, func(context.Context, string, string, ...personalIdentityOptions) (personal.Identity, error) {
		return personal.Identity{ClientID: "client", SourceID: "open", CorpID: "corp", UserID: "user"}, nil
	})
	testseam.Swap(t, &personalAITableCapabilityCheck, func(context.Context, personal.Identity, string) error {
		t.Fatal("dry-run executed preflight")
		return nil
	})
	testseam.Swap(t, &personalConsumeRun, func(_ context.Context, cfg consume.Config) error {
		if !cfg.DryRun {
			t.Fatal("not dry-run")
		}
		return nil
	})
	for _, keys := range [][]string{{personal.EventAITableRecordCreated}, {personal.EventAITableRecordCreated, personal.EventAITableRecordUpdated}} {
		if err := runPersonalEventConsume(newPersonalCoverageCommand(), personalConsumeOptions{EventKeys: keys, PreflightBaseID: "baseExample", Common: commonConsumeOptions{DryRun: true}}); err != nil {
			t.Fatal(err)
		}
	}
	testseam.Swap(t, &personalValidateConsumeConfig, func(consume.Config) error { return nil })
	if err := runPersonalEventConsume(newPersonalCoverageCommand(), personalConsumeOptions{EventKey: personal.EventAITableRecordCreated, PreflightBaseID: "baseExample", Rule: "invalid-rule"}); apperrors.ExitCode(err) != 3 {
		t.Fatal("invalid rule reached remote capability check")
	}
}

func TestCrossPlatformCoverageAITablePreflightResponse(t *testing.T) {
	var pat *apperrors.PATError
	if err := parseAITableCapability(`{"error_code":"PAT_MEDIUM_RISK_NO_PERMISSION","data":{"desc":"denied"}}`, "baseExample"); !errors.As(err, &pat) {
		t.Fatalf("gateway classification lost: %v", err)
	}
	// A future server may support legacy storage; DWS deliberately has no
	// OTable branch and accepts the same explicit positive capability.
	for _, text := range []string{
		`{"status":"success","data":{"baseId":"baseExample","supported":true}}`,
		`{"status":"success","data":{"baseId":"baseExample","supported":true,"architecture":"legacy"}}`,
		`{"status":"success","data":{"baseId":"baseExample","supported":true},"error":null}`,
		`{"status":"success","data":{"baseId":"baseExample","supported":true},"error":{}}`,
	} {
		if err := parseAITableCapability(text, "baseExample"); err != nil {
			t.Fatal(err)
		}
	}
	for _, text := range []string{
		"", "null", `{}`,
		`{"status":"success","data":{"baseId":"other","supported":true},"error":{}}`,
		`{"status":"success","data":{"baseId":"baseExample","supported":false}}`,
		`{"status":"success","data":{"baseId":"baseExample","supported":"true"}}`,
		`{"status":"success","data":{"baseId":"baseExample"}}`,
		`{"status":"success","data":{"baseId":"baseExample","supported":true},"error":{"code":"SERVER_POLICY_DENIED"}}`,
		`{"status":"success","data":{"baseId":"baseExample","supported":true},"error":{"unknown":null}}`,
		`{"status":"success","data":{"baseId":"baseExample","supported":true},"error":[]}`,
	} {
		if err := parseAITableCapability(text, "baseExample"); err == nil {
			t.Fatalf("accepted %q", text)
		}
	}
	for _, typ := range []string{"USER_ERROR", "SYSTEM_ERROR", "AUTH_ERROR", "ORG_DOC_TOKEN_MISMATCH"} {
		err := parseAITableCapability(`{"status":"error","error":{"type":"`+typ+`","code":"SERVER_POLICY_DENIED","message":"服务端拒绝","retryable":false,"traceId":"trace-example"}}`, "baseExample")
		var classified *apperrors.Error
		if !errors.As(err, &classified) || classified.Retryable {
			t.Fatalf("server contract lost: %v", err)
		}
		if classified.ServerDiag.ServerErrorCode != "SERVER_POLICY_DENIED" || classified.ServerDiag.TraceID != "trace-example" {
			t.Fatal("preflight diagnostics lost")
		}
	}
	if err := parseAITableCapability(`{"status":"error","error":{"type":"INPUT_ERROR","code":"INVALID_BASE_ID","message":"invalid Base","retryable":false}}`, "baseExample"); err == nil {
		t.Fatal("server input rejection lost")
	}
}

func TestCrossPlatformCoverageAITablePreflightRealRunner(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	const gateway = "https://pre-mcp-gw.dingtalk.com/server/aitable"
	t.Setenv("DINGTALK_AITABLE_MCP_URL", gateway)
	ctx := context.WithValue(context.Background(), delegatorContextKey{}, delegatorSnapshot{userID: "u", corpID: "c"})
	// Host credentials live on the command flags. The listener has no OAuth token.
	flags := &GlobalFlags{Token: "listener-token", Timeout: 1}
	runner := &runtimeRunner{transport: transport.NewClient(nil), auditSink: audit.NopSink{}, globalFlags: flags}
	helpers.InitDepsForTest(t, newToolCallerAdapter(runner, flags))
	for _, test := range []struct {
		name, errorType, errorCode string
		retryable                  bool
	}{
		{name: "manager_allowed"},
		{name: "architecture_rejected", errorType: "USER_ERROR", errorCode: "AITABLE_EVENT_REQUIRES_OTABLE"},
		{name: "non_manager_rejected", errorType: "AUTH_ERROR", errorCode: "AITABLE_EVENT_MANAGER_REQUIRED"},
		{name: "manager_permission_unavailable", errorType: "SYSTEM_ERROR", errorCode: "AITABLE_EVENT_PERMISSION_UNAVAILABLE", retryable: true},
		{name: "unsupported_role", errorType: "SYSTEM_ERROR", errorCode: "AITABLE_EVENT_PERMISSION_ROLE_UNSUPPORTED"},
		{name: "invalid_permission_context", errorType: "SYSTEM_ERROR", errorCode: "AITABLE_EVENT_PERMISSION_CONTEXT_INVALID"},
	} {
		t.Run(test.name, func(t *testing.T) {
			testseam.Swap(t, &runnerGetCachedRuntimeToken, func(context.Context) (string, error) {
				t.Error("explicit host token must not prefetch stored token")
				return "", nil
			})
			testseam.Swap(t, &runnerCallTool, func(client *transport.Client, _ context.Context, endpoint, tool string, params map[string]any) (transport.ToolCallResult, error) {
				if client.AuthToken != "listener-token" || endpoint != gateway || tool != "get_event_capability" || len(params) != 1 || params["baseId"] != "baseExample" {
					t.Fatal("preflight real runner changed identity or target")
				}
				if client.ExtraHeaders["delegator-user-id"] != "u" || client.ExtraHeaders["delegator-corp-id"] != "c" {
					t.Fatal("preflight lost the command's delegation")
				}
				content := map[string]any{"status": "success", "data": map[string]any{"baseId": "baseExample", "supported": true}}
				if test.errorCode != "" {
					content = map[string]any{"status": "error", "error": map[string]any{"type": test.errorType, "code": test.errorCode, "message": "服务端预检未通过", "retryable": test.retryable, "traceId": "trace-example"}}
				}
				return transport.ToolCallResult{Content: content}, nil
			})
			err := checkPersonalAITableCapability(ctx, personal.Identity{}, "baseExample")
			// The server owns administrator eligibility; DWS only accepts its
			// explicit positive capability and never infers roles locally.
			if test.errorCode == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			var classified *apperrors.Error
			if !errors.As(err, &classified) || classified.ServerDiag.ServerErrorCode != test.errorCode || classified.ServerDiag.TraceID != "trace-example" || classified.Retryable != test.retryable {
				t.Fatalf("real runner lost server denial: %v", err)
			}
		})
	}
}

type aitablePreflightCaller struct {
	body    string
	blocks  []edition.ContentBlock
	failure error
	calls   int
}

// Intentionally implement only the standard ToolCaller interface.
func (c *aitablePreflightCaller) CallTool(_ context.Context, product, tool string, args map[string]any) (*edition.ToolResult, error) {
	if product != "aitable" || tool != "get_event_capability" || len(args) != 1 || args["baseId"] != "baseExample" {
		panic("changed preflight target or arguments")
	}
	c.calls++
	if c.failure != nil {
		return nil, c.failure
	}
	if c.blocks != nil {
		return &edition.ToolResult{Content: c.blocks}, nil
	}
	if c.body == "" {
		return nil, nil
	}
	return &edition.ToolResult{Content: []edition.ContentBlock{{Type: "text", Text: c.body}}}, nil
}
func (*aitablePreflightCaller) Format() string { return "json" }
func (*aitablePreflightCaller) DryRun() bool   { return false }
func (*aitablePreflightCaller) Fields() string { return "" }
func (*aitablePreflightCaller) JQ() string     { return "" }

func TestCrossPlatformCoverageAITablePreflightUsesStandardCaller(t *testing.T) {
	helpers.InitDepsForTest(t, nil)
	if err := checkPersonalAITableCapability(context.Background(), personal.Identity{}, "baseExample"); err == nil {
		t.Fatal("missing runtime accepted")
	}
	caller := &aitablePreflightCaller{body: `{"status":"success","data":{"baseId":"baseExample","supported":true}}`}
	helpers.InitDepsForTest(t, caller)
	identity := personal.Identity{AccessToken: "listener-token"}
	if err := checkPersonalAITableCapability(context.Background(), identity, "baseExample"); err != nil || caller.calls != 1 {
		t.Fatal(err)
	}
	caller.failure = context.Canceled
	if err := checkPersonalAITableCapability(context.Background(), identity, "baseExample"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	caller.failure = context.DeadlineExceeded
	var network *helpers.CLIError
	if err := checkPersonalAITableCapability(context.Background(), identity, "baseExample"); !errors.As(err, &network) || network.Code != helpers.CodeNetworkTimeout || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("preflight timeout lost shared MCP classification: %v", err)
	}
	caller.failure, caller.body = nil, ""
	if err := checkPersonalAITableCapability(context.Background(), identity, "baseExample"); err == nil {
		t.Fatal("empty result accepted")
	}
}

func TestCrossPlatformCoverageAITablePreflightContentBlocks(t *testing.T) {
	positive := `{"status":"success","data":{"baseId":"baseExample","supported":true}}`
	denied := `{"status":"error","error":{"type":"AUTH_ERROR","code":"AITABLE_EVENT_MANAGER_REQUIRED","message":"需管理员","retryable":false}}`
	for _, test := range []struct {
		name     string
		texts    []string
		wantCode string
	}{
		{"prose_before_success", []string{"能力检查结果：", positive}, ""},
		{"prose_before_denial", []string{"能力检查结果：", denied}, "AITABLE_EVENT_MANAGER_REQUIRED"},
		{"success_cannot_hide_denial", []string{positive, denied}, "aitable_event_preflight_invalid_response"},
		{"denial_cannot_hide_success", []string{denied, positive}, "aitable_event_preflight_invalid_response"},
		{"prose_only", []string{"", "能力检查结果：", "null"}, "aitable_event_preflight_invalid_response"},
	} {
		t.Run(test.name, func(t *testing.T) {
			caller := &aitablePreflightCaller{blocks: []edition.ContentBlock{{Type: "image"}}}
			for _, body := range test.texts {
				caller.blocks = append(caller.blocks, edition.ContentBlock{Type: "text", Text: body})
			}
			helpers.InitDepsForTest(t, caller)
			err := checkPersonalAITableCapability(context.Background(), personal.Identity{AccessToken: "listener-token"}, "baseExample")
			if test.wantCode == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			var classified *apperrors.Error
			if !errors.As(err, &classified) || classified.Retryable || (classified.Reason != test.wantCode && classified.ServerDiag.ServerErrorCode != test.wantCode) {
				t.Fatalf("unexpected preflight result: %v", err)
			}
		})
	}
}

func TestCrossPlatformCoverageAITableImplicitReusePreflight(t *testing.T) {
	var lookups atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/event/sublist" {
			t.Error("preflight performed non-read control request")
		}
		lookups.Add(1)
		_, _ = w.Write([]byte(`{"success":true,"result":{"total":1,"items":[{"subId":"existing","eventKey":"user_aitable_record_updated"}]}}`))
	}))
	defer server.Close()
	t.Cleanup(installPersonalManySeams(t))
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	identity := personal.Identity{AccessToken: "token", ClientID: "client", SourceID: "open"}
	client := personal.NewClient(server.URL, identity)
	testseam.Swap(t, &personalResolveEventIdentity, func(context.Context, string, string, ...personalIdentityOptions) (personal.Identity, error) {
		return identity, nil
	})
	testseam.Swap(t, &personalValidateConsumeConfig, func(consume.Config) error { return nil })
	testseam.Swap(t, &personalEnsureSubscription, func(ctx context.Context, _ *personal.Client, got personal.Identity, opts personalConsumeOptions) (*personal.Subscription, string, string, error) {
		return ensurePersonalSubscription(ctx, client, got, opts)
	})
	consumed := 0
	testseam.Swap(t, &personalConsumeRun, func(_ context.Context, cfg consume.Config) error {
		if !cfg.DryRun {
			consumed++
		}
		return nil
	})
	testseam.Swap(t, &personalDeleteSubscription, func(*personal.Client, context.Context, string) error {
		t.Fatal("preflight deleted a reused subscription")
		return nil
	})
	checked := 0
	var refusal error
	testseam.Swap(t, &personalAITableCapabilityCheck, func(_ context.Context, got personal.Identity, baseID string) error {
		if got != identity || baseID != "baseExample" {
			t.Fatal("implicit reuse target changed")
		}
		checked++
		return refusal
	})
	if err := runPersonalEventConsume(newPersonalCoverageCommand(), personalConsumeOptions{SubscribeID: "existing"}); err == nil {
		t.Fatal("implicit reuse bypassed mandatory target")
	}
	if err := runPersonalEventConsume(newPersonalCoverageCommand(), personalConsumeOptions{SubscribeID: "existing", PreflightBaseID: "baseExample"}); err != nil || checked != 1 {
		t.Fatal(err)
	}
	refusal = apperrors.NewValidation("server rejected event capability")
	if err := runPersonalEventConsume(newPersonalCoverageCommand(), personalConsumeOptions{SubscribeID: "existing", PreflightBaseID: "baseExample"}); !errors.Is(err, refusal) || consumed != 1 || checked != 2 {
		t.Fatal("reused subscription bypassed rejected preflight")
	}
	if err := runPersonalEventConsume(newPersonalCoverageCommand(), personalConsumeOptions{SubscribeID: "existing", Common: commonConsumeOptions{DryRun: true}}); apperrors.ExitCode(err) != 3 {
		t.Fatal("implicit dry-run bypassed mandatory preflight target")
	}
	if err := runPersonalEventConsume(newPersonalCoverageCommand(), personalConsumeOptions{SubscribeID: "existing", PreflightBaseID: "baseExample", Common: commonConsumeOptions{DryRun: true}}); err != nil || checked != 2 {
		t.Fatal("dry-run executed capability check")
	}
	if lookups.Load() != 5 {
		t.Fatal("preflight duplicated the existing subscription lookup")
	}
}
