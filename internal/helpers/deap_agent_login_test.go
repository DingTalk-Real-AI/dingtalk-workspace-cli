package helpers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/spf13/cobra"
)

func TestCrossPlatformCoverageDingTalkTagManageLoginPersistsExactProfileWithoutDSHEffects(t *testing.T) {
	caller := newSuccessfulLoginCaller(1)
	InitDepsForTest(t, caller)
	setupConnectSupervisorSeams(t)

	var exchange auth.ManagedExchangeRequest
	testseam.Swap(t, &deapConnectManagedExchange, func(ctx context.Context, _ string, request auth.ManagedExchangeRequest) (*auth.TokenData, error) {
		exchange = request
		identity, err := request.ResolveIdentity(ctx, "managed-access-secret", request.ExpectedCorpID)
		if err != nil {
			return nil, err
		}
		return &auth.TokenData{
			AccessToken: "managed-access-secret", CorpID: identity.CorpID, CorpName: identity.CorpName,
			UserID: identity.UserID, UserName: identity.UserName, ClientID: request.ClientID, Source: "mcp",
		}, nil
	})
	testseam.Swap(t, &deapConnectSaveBinding, func(string, digitalEmployeeBinding) error {
		t.Fatal("manage login persisted a DSH binding")
		return nil
	})
	testseam.Swap(t, &deapConnectRegisterDSH, func(context.Context, map[string]any) (string, error) {
		t.Fatal("manage login registered DSH")
		return "", nil
	})

	leaf := newManageLoginTestCommand(t, false)
	var output bytes.Buffer
	leaf.SetOut(&output)
	if err := leaf.RunE(leaf, nil); err != nil {
		t.Fatalf("manage login RunE() error = %v", err)
	}
	if exchange.ClientID != "returned-client" || exchange.AuthCode != "one-time-secret" ||
		exchange.ExpectedCorpID != "employee-corp" || exchange.ExpectedUserID != "employee-user" ||
		exchange.PreserveProfile != "supervisor-corp:supervisor-user" {
		t.Fatalf("managed exchange = %#v", exchange)
	}
	if auth.RuntimeProfile() != "" {
		t.Fatalf("manage login changed current runtime profile to %q", auth.RuntimeProfile())
	}
	combined := output.String()
	for _, secret := range []string{"one-time-secret", "returned-client", "managed-access-secret", "robot-uid", "439446171"} {
		if strings.Contains(combined, secret) {
			t.Fatalf("manage login leaked %q: %s", secret, combined)
		}
	}
	var envelope struct {
		OK   bool                       `json:"ok"`
		Data digitalEmployeeLoginResult `json:"data"`
	}
	if err := json.Unmarshal(output.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if !envelope.OK || envelope.Data.Status != "profile_saved" || envelope.Data.AgentUUID != "agent-1" ||
		envelope.Data.DWSProfile != "employee-corp:employee-user" || !envelope.Data.CurrentProfilePreserved ||
		envelope.Data.UseOnce != "dws --profile employee-corp:employee-user <command>" ||
		envelope.Data.SelectProfile != "dws profile use employee-corp:employee-user" {
		t.Fatalf("manage login envelope = %#v", envelope)
	}
	if len(caller.calls) != 2 || caller.calls[0].toolName != deapAgentDetailTool || caller.calls[1].toolName != deapAgentAuthCodeTool {
		t.Fatalf("ordinary calls = %#v", caller.calls)
	}
	if args := caller.calls[0].args; args["snapshot"] != "published" || args["type"] != nil {
		t.Fatalf("published detail args = %#v", args)
	}
	if len(caller.tokenCalls) != 1 || caller.tokenCalls[0].toolName != "get_current_user_profile" {
		t.Fatalf("token-scoped calls = %#v", caller.tokenCalls)
	}
}

func TestCrossPlatformCoverageDingTalkTagManageLoginRejectsMissingOrWrongIdentityBeforePersistence(t *testing.T) {
	tests := []struct {
		name       string
		published  string
		authorized string
		want       string
	}{
		{
			name:       "published identity missing",
			published:  `{"success":true,"data":{"status":"online","profile":{"corpId":"employee-corp"}}}`,
			authorized: successfulAuthResponse(), want: "发布详情缺少",
		},
		{
			name:       "missing client id",
			published:  successfulPublishedDetail(),
			authorized: `{"success":true,"data":{"dwsAuthCode":"one-time-secret"}}`,
			want:       "授权响应缺少",
		},
		{
			name:       "missing auth code",
			published:  successfulPublishedDetail(),
			authorized: `{"success":true,"data":{"dwsClientId":"returned-client"}}`,
			want:       "授权响应缺少",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			caller := &digitalEmployeeProtocolCaller{responses: map[string][]string{
				"deap-dev/get_digital_employee_detail": {tc.published},
				"deap-dev/get_dws_auth_code":           {tc.authorized},
			}}
			InitDepsForTest(t, caller)
			setupConnectSupervisorSeams(t)
			persisted := false
			testseam.Swap(t, &deapConnectManagedExchange, func(context.Context, string, auth.ManagedExchangeRequest) (*auth.TokenData, error) {
				persisted = true
				return nil, errors.New("unexpected exchange")
			})
			leaf := newManageLoginTestCommand(t, false)
			if err := leaf.RunE(leaf, nil); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("manage login error = %v, want %q", err, tc.want)
			}
			if persisted {
				t.Fatal("invalid identity reached persistence")
			}
		})
	}
}

func TestCrossPlatformCoverageDingTalkTagManageLoginRefreshesSameProfileAndPreservesSupervisor(t *testing.T) {
	caller := newSuccessfulLoginCaller(2)
	InitDepsForTest(t, caller)
	setupConnectSupervisorSeams(t)
	exchanges := 0
	testseam.Swap(t, &deapConnectManagedExchange, func(_ context.Context, _ string, request auth.ManagedExchangeRequest) (*auth.TokenData, error) {
		exchanges++
		if request.PreserveProfile != "supervisor-corp:supervisor-user" {
			t.Fatalf("refresh preserve profile = %q", request.PreserveProfile)
		}
		return &auth.TokenData{CorpID: request.ExpectedCorpID, UserID: request.ExpectedUserID}, nil
	})
	for i := 0; i < 2; i++ {
		leaf := newManageLoginTestCommand(t, false)
		leaf.SetOut(&bytes.Buffer{})
		if err := leaf.RunE(leaf, nil); err != nil {
			t.Fatalf("manage login attempt %d error = %v", i+1, err)
		}
	}
	if exchanges != 2 {
		t.Fatalf("managed exchanges = %d, want 2", exchanges)
	}
	if auth.RuntimeProfile() != "" {
		t.Fatalf("refresh changed current runtime profile to %q", auth.RuntimeProfile())
	}
}

func TestCrossPlatformCoverageDingTalkTagManageLoginDryRunHasNoExternalEffects(t *testing.T) {
	caller := &digitalEmployeeProtocolCaller{responses: map[string][]string{}}
	InitDepsForTest(t, caller)
	testseam.Swap(t, &deapConnectManagedExchange, func(context.Context, string, auth.ManagedExchangeRequest) (*auth.TokenData, error) {
		t.Fatal("dry-run exchanged authorization code")
		return nil, nil
	})
	leaf := newManageLoginTestCommand(t, true)
	var output bytes.Buffer
	leaf.SetOut(&output)
	if err := leaf.RunE(leaf, nil); err != nil {
		t.Fatalf("dry-run error = %v", err)
	}
	if len(caller.calls) != 0 || strings.Contains(output.String(), "dwsAuthCode") {
		t.Fatalf("dry-run calls=%#v output=%s", caller.calls, output.String())
	}
}

func newSuccessfulLoginCaller(count int) *digitalEmployeeProtocolCaller {
	details := make([]string, count)
	authorizations := make([]string, count)
	identities := make([]string, count)
	for i := 0; i < count; i++ {
		details[i] = successfulPublishedDetail()
		authorizations[i] = successfulAuthResponse()
		identities[i] = `{"result":[{"orgEmployeeModel":{"corpId":"employee-corp","orgName":"员工企业","userId":"employee-user","orgUserName":"数字员工"}}]}`
	}
	return &digitalEmployeeProtocolCaller{responses: map[string][]string{
		"deap-dev/get_digital_employee_detail": details,
		"deap-dev/get_dws_auth_code":           authorizations,
		"contact/get_current_user_profile":     identities,
	}}
}

func successfulPublishedDetail() string {
	return `{"success":true,"data":{"status":"online","profile":{"corpId":"employee-corp","userId":"employee-user"}}}`
}

func newManageLoginTestCommand(t *testing.T, dryRun bool) *cobra.Command {
	t.Helper()
	root := deapHandler{}.Command(&captureRunner{})
	root.PersistentFlags().Bool("dry-run", false, "test dry-run")
	leaf, _, err := root.Find([]string{"manage", "login"})
	if err != nil {
		t.Fatal(err)
	}
	if err := leaf.Flags().Set("agent-uuid", "agent-1"); err != nil {
		t.Fatal(err)
	}
	if dryRun {
		if err := leaf.InheritedFlags().Set("dry-run", "true"); err != nil {
			t.Fatal(err)
		}
	}
	return leaf
}

type authCodeFailureCaller struct {
	*digitalEmployeeProtocolCaller
	err error
}

func (c *authCodeFailureCaller) CallTool(ctx context.Context, server, tool string, args map[string]any) (*edition.ToolResult, error) {
	if server == deapAgentServerID && tool == deapAgentAuthCodeTool {
		return nil, c.err
	}
	return c.digitalEmployeeProtocolCaller.CallTool(ctx, server, tool, args)
}

func TestCrossPlatformCoverageDigitalEmployeeAuthCodeFailure(t *testing.T) {
	setupConnectSupervisorSeams(t)
	const raw = `{"dwsAuthCode":"one-time-secret"}`
	const bare = "a1b2c3d4e5f6a7b8c9d0"
	const jwt = "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NSJ9.oP8wJOTu"
	const token = "k7RqMvX1Ga4bY9cWtF6Nh2Uo5LsDz8Ej"
	render := func(t *testing.T, info *output.ErrorInfo) string {
		t.Helper()
		var buf bytes.Buffer
		if err := output.WriteEnvelopeTo(&buf, output.NewFailureEnvelope(info), output.FormatJSON, "", ""); err != nil {
			t.Fatal(err)
		}
		return buf.String()
	}

	const trace = "trace-k7RqMvX1Ga4b"
	const unknownReason = "opaque_credential"
	// The numeric code, segmented symbol, reason and trace all pass the old
	// format checks. Exercise the full command even for plausible identifiers.
	for _, tc := range []struct {
		name, reason, code                          string
		wantReason, wantCode, wantMessage, wantHint string
	}{
		{"permission", "business_error", "NO_PERMISSION", "business_error", "NO_PERMISSION", "business_error (NO_PERMISSION)", "管理权限"},
		{"numeric", "business_error", "483920", "business_error", "", "business_error", "开通数字员工功能"},
		{"symbolic", unknownReason, "K7RQMVXGBYCWTFNH", "", "", "request failed", ""},
		{"segmented", "mcp_tool_error", "K7RQMVXG_BYCWTFNH", "mcp_tool_error", "", "mcp_tool_error", ""},
		{"classifier", "rate_limited", "ACCESS_DENIED", "rate_limited", "", "rate_limited", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := &apperrors.Error{
				Category: apperrors.CategoryAPI, Reason: tc.reason, Message: "The request was rejected for " + bare,
				Hint: "Try again with " + jwt, Actions: []string{"Contact admin", "Retry with " + token, "Bearer one-time-secret", raw},
				Details: map[string]any{"body": raw}, RPCData: json.RawMessage(raw), Cause: errors.New(raw),
				ServerDiag: apperrors.ServerDiagnostics{ServerErrorCode: tc.code, TraceID: trace, TechnicalDetail: raw, FriendlyHint: raw},
			}
			caller := &authCodeFailureCaller{newSuccessfulLoginCaller(1), errors.Join(errors.New(raw), source)}
			InitDepsForTest(t, caller)
			root := newManageLoginTestCommand(t, false).Root()
			root.SetArgs([]string{"manage", "login", "--agent-uuid", "agent-1"})
			var commandOutput bytes.Buffer
			root.SetOut(&commandOutput)
			root.SetErr(&commandOutput)
			err := corecmd.ExecuteForTest(root)
			var got *apperrors.Error
			if !errors.As(err, &got) || got.Category != apperrors.CategoryAPI || got.Reason != tc.wantReason ||
				got.ServerDiag.ServerErrorCode != tc.wantCode || got.ServerDiag.TraceID != "" || apperrors.ExitCode(err) != 1 {
				t.Fatalf("lost classification: %#v (%v)", got, err)
			}
			const prefix = "request digital employee auth code: "
			want := prefix + tc.wantMessage
			if err.Error() != want || len(got.Actions) != 0 || strings.Contains(got.Hint, "Trace ID") ||
				(tc.wantHint == "" && got.Hint != "") || !strings.Contains(got.Hint, tc.wantHint) {
				t.Fatalf("unexpected failure: %v %q %q", err, got.Hint, got.Actions)
			}
			if errors.Is(err, source) || got.Cause != nil || got.Details != nil || got.RPCData != nil ||
				got.ServerDiag.TechnicalDetail != "" || got.ServerDiag.FriendlyHint != "" {
				t.Fatal("private diagnostics retained")
			}

			wire := render(t, &output.ErrorInfo{
				Type: string(got.Category), Subtype: got.Reason, ExitCode: apperrors.ExitCode(err),
				Message: err.Error(), Hint: got.Hint, Actions: apperrors.RecoveryActions(err),
				UpstreamCode: got.ServerDiag.ServerErrorCode, TraceID: got.ServerDiag.TraceID,
			})
			combined := commandOutput.String() + err.Error() + got.Hint + strings.Join(got.Actions, "") + wire
			secrets := []string{bare, jwt, token, "one-time-secret", "Contact admin", trace, unknownReason}
			if tc.wantCode == "" {
				secrets = append(secrets, tc.code)
			}
			for _, secret := range secrets {
				if strings.Contains(combined, secret) {
					t.Fatal("private text leaked into login failure")
				}
			}
			var rendered output.Envelope
			if err := json.Unmarshal([]byte(wire), &rendered); err != nil {
				t.Fatal(err)
			}
			if info := rendered.Error; info == nil || info.Type != "api" || info.ExitCode != 1 || info.Subtype != tc.wantReason ||
				info.UpstreamCode != tc.wantCode || info.TraceID != "" || info.Message != want || info.Hint != got.Hint || len(info.Actions) != 0 {
				t.Fatalf("unexpected rendered login failure: %s", wire)
			}
		})
	}
	for _, message := range []string{"request digital employee authorization: one-time-secret", "Authorization: Bearer one-time-secret", "client_secret=one-time-secret"} {
		if rendered := render(t, &output.ErrorInfo{Type: "api", ExitCode: 1, Message: message}); !strings.Contains(rendered, "[REDACTED]") || strings.Contains(rendered, "one-time-secret") {
			t.Fatalf("expected redaction, got %q", rendered)
		}
	}

	source := &apperrors.Error{Category: apperrors.CategoryAPI, Reason: "business_error"}
	for _, tc := range []struct{ message, code, wantCode, hint string }{
		{"当前组织未开通该能力", "", "", "开通数字员工功能"},
		{"business error: code 403", "403", "", "开通数字员工功能"},
		{raw, "NO_PERMISSION", "NO_PERMISSION", "管理权限"},
		{"denied Authorization: Bearer one-time-secret", bare, "", "开通数字员工功能"},
		{"denied auth code='one-time-secret value'", jwt, "", "开通数字员工功能"},
		{"denied access_token=one-time-secret", token, "", "开通数字员工功能"},
		{"denied credential=one-time-secret", strings.Repeat("ABCD_", 7) + "ABC", "", "开通数字员工功能"},
	} {
		source.Message = tc.message
		source.ServerDiag.ServerErrorCode = tc.code
		source.ServerDiag.TraceID = tc.code
		failure := digitalEmployeeAuthCodeError(source)
		wantMessage := "business_error"
		if tc.wantCode != "" {
			wantMessage += " (" + tc.wantCode + ")"
		}
		var typed *apperrors.Error
		if !errors.As(failure, &typed) || typed.ServerDiag.TraceID != "" || typed.ServerDiag.ServerErrorCode != tc.wantCode ||
			failure.Error() != wantMessage || !strings.Contains(typed.Hint, tc.hint) || len(typed.Actions) != 0 {
			t.Errorf("unexpected auth code failure for %q: %#v", tc.message, typed)
		}
	}
	for _, value := range []string{bare, jwt, token, "trace-" + token, raw} {
		source.Reason = value
		source.ServerDiag.ServerErrorCode = value
		source.ServerDiag.TraceID = value
		failure := digitalEmployeeAuthCodeError(source)
		var typed *apperrors.Error
		if !errors.As(failure, &typed) || typed.Reason != "" || typed.ServerDiag.ServerErrorCode != "" ||
			typed.ServerDiag.TraceID != "" || failure.Error() != "request failed" || apperrors.ExitCode(failure) != 1 {
			t.Fatalf("unsafe diagnostic identifier retained: %#v", typed)
		}
	}
}

func TestCrossPlatformCoverageDigitalEmployeePrivateErrors(t *testing.T) {
	caller := &receiptErrorOnlyCaller{}
	InitDepsForTest(t, caller)
	for _, cause := range []error{nil, context.Canceled, context.DeadlineExceeded} {
		caller.err = errors.Join(errors.New("private-body"), cause)
		_, err := callDeapJSON(context.Background(), deapAgentAuthCodeTool, nil, true)
		if err == nil || strings.Contains(err.Error(), "private-body") || (cause != nil && !errors.Is(err, cause)) {
			t.Fatalf("private error = %v for cause %v", err, cause)
		}
	}
	caller.err = apperrors.NewAPI("private-body", apperrors.WithReason("business_error"), apperrors.WithHint("dwsAuthCode=private-body"))
	for _, tool := range []string{"send_personal_message", "list_messages_by_ids", "query_message_send_status"} {
		_, err := callMachineMCPJSON(context.Background(), "im", tool, nil)
		var typed *apperrors.Error
		if err == nil || errors.As(err, &typed) || strings.Contains(err.Error(), "private-body") {
			t.Fatalf("machine error = %v", err)
		}
	}
}
