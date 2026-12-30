// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package helpers

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/atomicfile"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/i18n"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/config"
	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

const FormSubmissionPurpose = "form_submission"
const formSubmissionKeyConflict = "FORM_SUBMISSION_KEY_CONFLICT"
const formKeyedValuePrefix = "@form-keyed/v1:"

// AitableFormSubmitValueDescription is shared by both form submission commands.
const AitableFormSubmitValueDescription = `以 fieldId 为键的 JSON 对象字符串。富文本题目支持 {"markdown":"…"} 形式的无图 Markdown，代码块和嵌套列表在写入前拒绝。`

var formSubmissionKey = regexp.MustCompile(`^[A-Za-z0-9_-]{16,128}$`)

type FormSubmissionScope struct {
	BaseID      string `json:"baseId"`
	TableID     string `json:"tableId"`
	ViewID      string `json:"viewId"`
	ClientToken string `json:"clientToken"`
}

type formSubmissionIntent struct {
	FormSubmissionScope
	Version       int    `json:"version"`
	Operation     string `json:"operation"`
	Identity      string `json:"identity"`
	PayloadDigest string `json:"payloadDigest"`
}

func (scope FormSubmissionScope) validate() error {
	if strings.TrimSpace(scope.BaseID) == "" || strings.TrimSpace(scope.TableID) == "" || strings.TrimSpace(scope.ViewID) == "" {
		return apperrors.NewValidation(i18n.T("原键提交或查询必须指定 Base、Table 和 View ID"))
	}
	if !formSubmissionKey.MatchString(scope.ClientToken) {
		return apperrors.NewValidation(i18n.T("--client-token 必须是 16–128 位字母、数字、下划线或连字符"))
	}
	return nil
}

func (scope FormSubmissionScope) formArgs() map[string]any {
	return map[string]any{"baseId": scope.BaseID, "tableId": scope.TableID, "viewId": scope.ViewID}
}

// RunAitableKeyedFormSubmit is shared by the atomic and shortcut command.
// Capability preflight prevents an older gateway from ignoring the key.
func RunAitableKeyedFormSubmit(cmd *cobra.Command, scope FormSubmissionScope, value string) error {
	if err := scope.validate(); err != nil {
		return err
	}
	args := scope.formArgs()
	// A gateway that drops clientToken still cannot treat the tagged payload as legacy JSON.
	args["clientToken"], args["value"] = scope.ClientToken, formKeyedValuePrefix+value
	if preview, dryRun := aitableUnifiedDryRunResult("submit_form", args); dryRun {
		return output.StoreResult(cmd.Context(), preview)
	}
	keyedWrite, err := scope.hasFillCapability(cmd.Context(), "keyedWrite")
	if err != nil {
		return err
	}
	if !keyedWrite {
		return apperrors.NewAPI(i18n.T("当前填写模型未开放原键提交"), apperrors.WithReason("form_keyed_write_unavailable"),
			apperrors.WithRetryable(false))
	}
	if err := requireAitableFormWriteParameter(cmd, "aitable", "submit_form", "clientToken", "string"); err != nil {
		return err
	}
	journalPath, err := persistFormSubmissionIntent(cmd, scope, value)
	if err != nil {
		return err
	}

	body, callErr := callAitableUnifiedDataContext(cmd.Context(), "submit_form", args)
	// Gateway login and PAT refusals already have a stable classification.
	// Keep the intent for read-only recovery, without echoing the auth response.
	if code := apperrors.ExitCode(callErr); code == ExitAuth || code == ExitPermission {
		kind := "auth"
		if code == ExitPermission {
			kind = "permission"
		}
		return output.StoreResult(cmd.Context(), output.Failure(&output.ErrorInfo{
			Type: kind, Subtype: "form_submission_authorization_denied",
			Message: i18n.T("原键提交未通过身份或权限校验"), Hint: i18n.T("恢复授权后按原键只读核对，勿重复提交"),
			UpstreamCode: aitableServerDiag(callErr).ServerErrorCode,
			Details:      map[string]any{"writeIntent": journalPath},
		}))
	}
	if refusal := formSubmissionRefusal(callErr); refusal != nil {
		return refusal
	}
	return storeFormSubmissionObservation(cmd, scope, journalPath, body)
}

func formSubmissionRefusal(err error) error {
	var diag apperrors.ServerDiagnostics
	var classified *apperrors.Error
	var legacy *CLIError
	if errors.As(err, &classified) {
		diag = classified.ServerDiag
	} else if errors.As(err, &legacy) {
		diag.ServerErrorCode = legacy.ServerCode
	}
	code := diag.ServerErrorCode
	message := "表单服务已拒绝原键提交"
	switch code {
	case formSubmissionKeyConflict:
		message = "原键已绑定其他目标或答案"
	case "600":
		message = "表单答案或提交参数不符合服务端要求"
	// These are explicit rejections in MCP ShareFormKeyedSubmissionSupport.
	// After the backend claims a key, it returns unknown if it cannot prove acceptance.
	case "402", "403", "601", "1006", "INVALID_PARAMS",
		"FORM_KEYED_VALUE_REQUIRED", "FORM_KEYED_TOKEN_MISSING",
		"FORM_KEYED_SUBMISSION_UNAVAILABLE", "FORM_SUBMISSION_PREFLIGHT_FAILED":
	default:
		return nil
	}
	return apperrors.NewAPI(message, apperrors.WithReason(code), apperrors.WithServerDiag(diag),
		apperrors.WithRetryable(false))
}

// QueryAitableFormSubmission reads the remote receipt using the original scope.
// A supplied local intent must match both the selected credential and the gateway.
func QueryAitableFormSubmission(cmd *cobra.Command, scope FormSubmissionScope, journalPath string) error {
	if err := scope.validate(); err != nil {
		return err
	}
	args := scope.formArgs()
	args["clientToken"], args["purpose"] = scope.ClientToken, FormSubmissionPurpose
	if preview, dryRun := aitableUnifiedDryRunResult("get_record_write_result", args); dryRun {
		return output.StoreResult(cmd.Context(), preview)
	}
	if journalPath != "" {
		if err := validateFormSubmissionIntent(cmd, scope, journalPath); err != nil {
			return err
		}
	}
	body, err := callAitableUnifiedDataContext(cmd.Context(), "get_record_write_result", args)
	if err != nil {
		return err
	}
	return storeFormSubmissionObservation(cmd, scope, journalPath, body)
}

func storeFormSubmissionObservation(cmd *cobra.Command, scope FormSubmissionScope, journalPath string, body any) error {
	data := scope.formArgs()
	data["clientToken"], data["state"] = scope.ClientToken, "unknown"
	if journalPath != "" {
		data["writeIntent"] = journalPath
	}
	if receipt, ok := body.(map[string]any); ok && receipt["state"] == "accepted" &&
		receipt["baseId"] == scope.BaseID && receipt["tableId"] == scope.TableID &&
		receipt["viewId"] == scope.ViewID && receipt["clientToken"] == scope.ClientToken {
		accepted, validAccepted := formShareInteger(receipt["acceptedVersion"])
		validation, validValidation := formShareInteger(receipt["validationVersion"])
		if rowID, ok := receipt["rowId"].(string); ok && strings.TrimSpace(rowID) != "" &&
			validAccepted && accepted > 0 && validValidation && validation >= 0 {
			data["state"], data["rowId"] = "accepted", rowID
			data["acceptedVersion"], data["validationVersion"] = accepted, validation
		}
	}

	return output.StoreResult(cmd.Context(), output.Pending(data, &output.OperationInfo{
		ID: scope.ClientToken, State: data["state"].(string), NextCommand: formSubmissionQueryCommand(cmd, scope, journalPath),
	}))
}

func formSubmissionQueryCommand(cmd *cobra.Command, scope FormSubmissionScope, journalPath string) string {
	args := []string{"dws", "aitable", "form", "submission-result", "--base-id", scope.BaseID,
		"--table-id", scope.TableID, "--view-id", scope.ViewID, "--client-token", scope.ClientToken}
	if journalPath != "" {
		args = append(args, "--write-intent", journalPath)
	}
	// Preserve the profile used to bind the intent. Never copy an explicit token.
	token, _ := cmd.Flags().GetString("token")
	if profile := invocationProfileSelector(cmd); profile != "" && strings.TrimSpace(token) == "" {
		args = append(args, "--profile", profile)
	}
	args = append(args, "--format", "json")
	return formatFormSubmissionQueryCommand(args, runtime.GOOS)
}

func formatFormSubmissionQueryCommand(args []string, platform string) string {
	for index, value := range args {
		quoted := ShellQuoteArg(value)
		if platform == "windows" && quoted != value {
			quoted = "REPLACE_VALUE"
		}
		args[index] = quoted
	}
	return strings.Join(args, " ")
}

func persistFormSubmissionIntent(cmd *cobra.Command, scope FormSubmissionScope, value string) (string, error) {
	identity, err := formSubmissionIdentity(cmd)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256([]byte(value))
	intent := formSubmissionIntent{
		FormSubmissionScope: scope, Version: 1, Operation: FormSubmissionPurpose, Identity: identity,
		PayloadDigest: hex.EncodeToString(digest[:]),
	}
	// The intent contains only strings and integers, which always marshal.
	raw, _ := json.Marshal(intent)
	path := filepath.Join(config.DefaultConfigDir(), "aitable", "write-intents", uuid.NewString()+".json")
	if err := atomicfile.WriteJSON(path, append(raw, '\n')); err != nil {
		return "", apperrors.NewInternal(i18n.T("无法在发送前保存表单原键"), apperrors.WithCause(err))
	}
	return path, nil
}

func validateFormSubmissionIntent(cmd *cobra.Command, scope FormSubmissionScope, path string) error {
	file, err := os.Open(path)
	if err != nil {
		return apperrors.NewValidation(i18n.Tf("无法读取 --write-intent: %v", err))
	}
	defer file.Close()
	const maxIntentBytes = 16 * 1024
	raw, err := io.ReadAll(io.LimitReader(file, maxIntentBytes+1))
	var intent formSubmissionIntent
	if err != nil || len(raw) > maxIntentBytes || json.Unmarshal(raw, &intent) != nil ||
		intent.Version != 1 || intent.Operation != FormSubmissionPurpose || intent.FormSubmissionScope != scope {
		return apperrors.NewValidation(i18n.T("--write-intent 与原表单或原请求键不匹配"))
	}
	identity, err := formSubmissionIdentity(cmd)
	if err != nil {
		return err
	}
	if intent.Identity != identity {
		return apperrors.NewValidation(i18n.T("--write-intent 与当前账号或网关不匹配"))
	}
	return nil
}

func formSubmissionIdentity(cmd *cobra.Command) (string, error) {
	token, _ := cmd.Flags().GetString("token")
	credential := "explicit:" + strings.TrimSpace(token)
	if strings.TrimSpace(token) == "" {
		selector := invocationProfileSelector(cmd)
		identity, err := auth.ResolveProfileMetadataReadOnly(config.DefaultConfigDir(), selector)
		if err != nil || identity == nil || identity.UserID == "" || identity.CorpID == "" {
			return "", apperrors.NewValidation(i18n.T("无法绑定原提交账号与组织，请选择有明确身份的 profile"))
		}
		principal, _ := json.Marshal([]string{identity.CorpID, identity.UserID})
		credential = "profile:" + string(principal)
	}
	binding, _ := json.Marshal([]string{FormSubmissionPurpose, credential, config.GetMCPBaseURL(), auth.MCPBaseURLOverride(),
		os.Getenv("DINGTALK_AITABLE_MCP_URL"), os.Getenv("DINGTALK_AITABLE_HELPER_MCP_URL")})
	digest := sha256.Sum256(binding)
	return hex.EncodeToString(digest[:]), nil
}

var formSubmissionPendingSchema = json.RawMessage(`{"type":"object","description":"原键表单的协同日志查询结果","properties":{
	"baseId":{"type":"string","description":"原 Base ID"},"tableId":{"type":"string","description":"原数据表 ID"},
	"viewId":{"type":"string","description":"原表单视图 ID"},"clientToken":{"type":"string","description":"原请求键"},
	"state":{"type":"string","enum":["accepted","unknown"],"description":"协同日志已受理或效果未知"},
	"writeIntent":{"type":"string","description":"发送前持久化的原键文件路径"},
	"rowId":{"type":"string","description":"日志受理时的候选记录 ID"},
	"validationVersion":{"type":"integer","description":"写前使用的校验版本"},
	"acceptedVersion":{"type":"integer","description":"日志受理版本"}
},"required":["baseId","tableId","viewId","clientToken","state"],"additionalProperties":false}`)

// The shortcut preserves its legacy root-level receipt when no key is given.
// With a key, both preview and pending use the unified data envelope.
func AitableFormShortcutResult(spec *contract.ResultSpec) *contract.ResultSpec {
	spec.Outcomes = append(spec.Outcomes, contract.ResultOutcomePending)
	spec.DataSchema = json.RawMessage(`{"description":"普通提交和预览读取根级 status、result 或 plan。指定 --client-token 时读取 data。","anyOf":[` +
		string(spec.DataSchema) + `,{"type":"object","required":["data"],"properties":{"data":{"description":"原键受理回执或原键预览","anyOf":[` +
		string(formSubmissionPendingSchema) + `,` + string(aitableUnifiedDryRunDataSchema) + `]}}}]}`)
	return spec
}

func withAitableFormSubmissionPending(spec *contract.ResultSpec) *contract.ResultSpec {
	spec.Outcomes = append(spec.Outcomes, contract.ResultOutcomePending)
	spec.DataSchema = json.RawMessage(`{"description":"表单原键回执、历史输出或请求预览","anyOf":[` +
		string(spec.DataSchema) + `,` + string(formSubmissionPendingSchema) + `,` + string(aitableUnifiedDryRunDataSchema) + `]}`)
	return spec
}

func newAitableFormSubmissionResultCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "submission-result",
		Short: i18n.T("按原键只读核对表单提交"),
		Long:  i18n.T("按原 Base、Table、View 和请求键核对表单日志受理。accepted 是受理证据，unknown 表示尚无证据。原键都用于只读恢复。已有写前恢复文件时携带 --write-intent。"),
		RunE: func(cmd *cobra.Command, _ []string) error {
			scope := FormSubmissionScope{BaseID: mustGetFlag(cmd, "base-id"), TableID: mustGetFlag(cmd, "table-id"),
				ViewID: mustGetFlag(cmd, "view-id"), ClientToken: mustGetFlag(cmd, "client-token")}
			return QueryAitableFormSubmission(cmd, scope, mustGetFlag(cmd, "write-intent"))
		},
	}
	cmd.Flags().String("base-id", "", i18n.T("原 Base ID"))
	cmd.Flags().String("table-id", "", i18n.T("原数据表 ID"))
	cmd.Flags().String("view-id", "", i18n.T("原表单视图 ID"))
	cmd.Flags().String("client-token", "", i18n.T("原请求键"))
	cmd.Flags().String("write-intent", "", i18n.T("CLI 写前保存的恢复文件，校验原表单、当前身份与网关"))
	DeclareLeafMetadata(cmd, LeafSpec{
		Safety: aitableSafetyRead(), OutputRollout: output.RolloutUnifiedActive,
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID: "aitable", Name: "form_submission_result", CanonicalPath: "aitable.form_submission_result",
				CLIPath: "aitable form submission-result", PrimaryCLIPath: "aitable form submission-result",
			},
			Description: "按原键只读核对表单日志受理。",
			Interface:   aitableCompositeInterface("使用 get_record_write_result 的表单用途，并校验可选的本地恢复文件。"),
			Result: &contract.ResultSpec{Outcomes: []contract.ResultOutcome{
				contract.ResultOutcomeSuccess, contract.ResultOutcomePending, contract.ResultOutcomeFailure,
			}, DataSchema: aitableResultSchemaWithDryRun("表单受理回执或请求预览", formSubmissionPendingSchema)},
			Selection: contract.SelectionSpec{
				AgentSummary: "只读核对原表单提交，区分 WAL 受理和执行效果未知。",
				UseWhen:      []string{"表单返回原键、受理回执或结果未知时，用原表单和原键查询"},
				AvoidWhen:    []string{"普通记录创建结果用 +record-write-result"},
				Examples:     []string{"dws aitable form submission-result --base-id B --table-id T --view-id V --client-token form-key-00000001"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "base-id", Property: "baseId", Required: boolPtr(true)},
				{Name: "table-id", Property: "tableId", Required: boolPtr(true)},
				{Name: "view-id", Property: "viewId", Required: boolPtr(true)},
				{Name: "client-token", Property: "clientToken", Required: boolPtr(true)},
			},
		},
	})
	for _, name := range []string{"base-id", "table-id", "view-id", "client-token"} {
		_ = cmd.MarkFlagRequired(name)
	}
	return cmd
}
