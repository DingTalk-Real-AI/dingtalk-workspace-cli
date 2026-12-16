package helpers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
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

func TestCrossPlatformCoverageDigitalEmployeeAuthCodeFailure(t *testing.T) {
	setupConnectSupervisorSeams(t)
	published, err := decodeMCPJSON(successfulPublishedDetail())
	if err != nil {
		t.Fatal(err)
	}
	const raw = `{"dwsAuthCode":"one-time-secret"}`
	source := &apperrors.Error{
		Category: apperrors.CategoryAPI, Reason: "business_error", Message: "当前组织未开通该能力",
		Hint: "Check employee permissions", Actions: []string{"Contact admin", "Bearer one-time-secret", raw},
		Details: map[string]any{"body": raw}, RPCData: json.RawMessage(raw), Cause: errors.New(raw),
		ServerDiag: apperrors.ServerDiagnostics{ServerErrorCode: "ACCESS_DENIED", TraceID: "trace-1741", TechnicalDetail: raw, FriendlyHint: raw},
	}
	caller := &receiptErrorOnlyCaller{err: errors.Join(errors.New(raw), source)}
	InitDepsForTest(t, caller)
	_, err = loginDigitalEmployee(context.Background(), deapConnectConfigDir(), "agent-1", "", published)
	var got *apperrors.Error
	if !errors.As(err, &got) || got.Category != apperrors.CategoryAPI || got.Reason != "business_error" ||
		got.ServerDiag.ServerErrorCode != "ACCESS_DENIED" || got.ServerDiag.TraceID != "trace-1741" || apperrors.ExitCode(err) != 1 {
		t.Fatalf("lost classification: %#v (%v)", got, err)
	}
	if got.Hint != source.Hint || len(got.Actions) != 1 || got.Actions[0] != "Contact admin" {
		t.Fatalf("unexpected guidance: %q %q", got.Hint, got.Actions)
	}
	if errors.Is(err, source) || got.Cause != nil || got.Details != nil || got.RPCData != nil ||
		got.ServerDiag.TechnicalDetail != "" || got.ServerDiag.FriendlyHint != "" || strings.Contains(err.Error(), "one-time-secret") {
		t.Fatal("private diagnostics retained")
	}

	render := func(message string) string {
		t.Helper()
		var buf bytes.Buffer
		env := output.NewFailureEnvelope(&output.ErrorInfo{Type: "api", ExitCode: 1, Message: message})
		if err := output.WriteEnvelopeTo(&buf, env, output.FormatJSON, "", ""); err != nil {
			t.Fatal(err)
		}
		var rendered output.Envelope
		if err := json.Unmarshal(buf.Bytes(), &rendered); err != nil {
			t.Fatal(err)
		}
		return rendered.Error.Message
	}
	const prefix = "request digital employee auth code: "
	if message := render(err.Error()); message != prefix+"当前组织未开通该能力 (ACCESS_DENIED)" {
		t.Fatalf("rendered login failure = %q", message)
	}
	for _, tc := range []struct{ message, code, want string }{
		{"当前组织未开通该能力", "", "当前组织未开通该能力"},
		{"business error: code 403", "403", "business error: code 403"},
		{raw, "ACCESS_DENIED", "business_error (ACCESS_DENIED)"},
		{"[" + raw + "]", "", "business_error"},
		{`response: "dwsAuthCode":"one-time-secret"`, "", "business_error"},
		{"denied dwsAuthCode=one-time-secret", "", "denied [REDACTED]"},
		{"denied dwsAuthCode: one-time-secret", "", "denied [REDACTED]"},
		{"denied auth code='one-time-secret value'", "", "denied [REDACTED]"},
		{"denied credential=one-time-secret", "", "denied [REDACTED]"},
		{"denied Authorization: Bearer one-time-secret", "", "denied [REDACTED]"},
		{"denied access_token=one-time-secret", "", "denied [REDACTED]"},
	} {
		source.Message = tc.message
		source.ServerDiag.ServerErrorCode = tc.code
		source.ServerDiag.TraceID = raw
		_, err := loginDigitalEmployee(context.Background(), deapConnectConfigDir(), "agent-1", "", published)
		var typed *apperrors.Error
		if !errors.As(err, &typed) || typed.ServerDiag.TraceID != "" || err.Error() != prefix+tc.want || render(err.Error()) != prefix+tc.want {
			t.Errorf("unexpected auth code failure for %q: %v", tc.message, err)
		}
	}
	for _, message := range []string{"request digital employee authorization: one-time-secret", "Authorization: Bearer one-time-secret", "client_secret=one-time-secret"} {
		if rendered := render(message); !strings.Contains(rendered, "[REDACTED]") || strings.Contains(rendered, "one-time-secret") {
			t.Fatalf("expected redaction, got %q", rendered)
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
