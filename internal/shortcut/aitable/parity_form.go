// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0
package aitable

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/aitablenavigation"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/renderer/html"
)

func parityFormShortcuts() []shortcut.Shortcut {
	var out []shortcut.Shortcut
	for _, op := range []string{"create", "get", "submit", "questions-remove"} {
		command := "+form-" + op
		desc := map[string]string{"create": "创建表单并按新 viewId 核对名称；result.url/links 是管理访问链接，定位由 Web 处理", "get": "按准确 viewId 获取表单及可见题目", "submit": "提交已分享表单，按原键查询日志受理或沿用历史行核对", "questions-remove": "只隐藏表单题目并核对表字段仍存在，不删除整列"}[op]
		flags := []shortcut.Flag{{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true}, {Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true}}
		ex := "dws aitable " + command + " --base-id B --table-id T"
		if op == "create" {
			flags = append(flags, shortcut.Flag{Name: "name", Type: shortcut.FlagString, Desc: "表单名称", Required: true})
			ex += " --name 调研"
		} else {
			flags = append(flags, shortcut.Flag{Name: "view-id", Type: shortcut.FlagString, Desc: "准确表单 View ID", Required: true})
			ex += " --view-id V"
		}
		projectionHelp := ""
		if op == "submit" {
			projectionHelp = recordProjectionHelp + "表单 Markdown 兼容一处末尾换行，以及等价的列表、强调和标题标记。实际内容或结构有差异时返回未确认。仅填写用户已受理但无权读回时，verification.status 为 unverified，勿重复提交。"
			flags = append(flags, shortcut.Flag{Name: "value", Type: shortcut.FlagString, Desc: helpers.AitableFormSubmitValueDescription, Required: true})
			flags = append(flags, shortcut.Flag{Name: "client-token", Type: shortcut.FlagString, Desc: "原请求键，发送前保存；丢回包后使用 form submission-result"})
			ex += ` --value '{"fldTitle":"已填写"}'`
		}
		if op == "questions-remove" {
			flags = append(flags, shortcut.Flag{Name: "field-id", Type: shortcut.FlagString, Desc: "仅从当前表单隐藏的字段 ID", Required: true})
			ex += " --field-id F"
		}
		risk := shortcut.RiskWrite
		safety := contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "non_idempotent"}
		if op == "get" {
			risk = shortcut.RiskRead
			safety = contract.SafetySpec{Effect: "read", Risk: "low", Confirmation: "not_required", Idempotency: "idempotent"}
		}
		if op == "questions-remove" {
			safety.Idempotency = "idempotent"
		}
		s := shortcut.Shortcut{Service: "aitable", Command: command, Product: serverMain, Description: desc, Intent: desc + "；保留旧 form 原子命令。" + projectionHelp, Risk: risk, Safety: safety, Flags: flags, Contract: aitableCompositeContractWithResult(command, desc, desc+"时。"+projectionHelp, "删除整个表字段用 +field-delete；分享 token 或条件题目不由此入口代替", ex, parityCompositeResultSpec())}
		if op == "submit" {
			s.OutputRollout = output.RolloutUnifiedActive
			s.Contract.Result = helpers.AitableFormShortcutResult(s.Contract.Result)
		}
		s.Execute = func(rt *shortcut.RuntimeContext) error { return executeParityForm(rt, op) }
		out = append(out, withAITableParityAliases(s))
	}
	return out
}

var errFormViewAbsent = errors.New("requested form viewId is absent from its table")

func exactForm(rt *shortcut.RuntimeContext, args map[string]any, id string) (map[string]any, error) {
	raw, err := rt.CallMCPData(serverHelper, "list_form_views", map[string]any{"baseId": args["baseId"], "tableId": args["tableId"]})
	if err != nil {
		return nil, err
	}
	list, err := formListResolveList(raw)
	if err != nil {
		return nil, err
	}
	var selected map[string]any
	seen := map[string]bool{}
	for _, v := range list {
		m, ok := v.(map[string]any)
		key := stringValue(m, "viewId", "view_id", "id")
		if !ok || key == "" || seen[key] {
			return nil, fmt.Errorf("form directory lacks unique identities")
		}
		seen[key] = true
		if key == id {
			selected = m
		}
	}
	if selected == nil {
		return nil, errFormViewAbsent
	}
	return selected, nil
}

func executeParityForm(rt *shortcut.RuntimeContext, op string) error {
	args := map[string]any{"baseId": rt.Str("base-id"), "tableId": rt.Str("table-id")}
	id := rt.Str("view-id")
	if id != "" {
		args["viewId"] = id
	}
	var values map[string]any
	if op == "submit" {
		var err error
		values, err = parseJSONObject("value", rt.Str("value"))
		if err != nil {
			return err
		}
		if len(values) == 0 {
			return apperrors.NewValidation("--value 不能为空对象")
		}
		if rt.Changed("client-token") {
			token, _ := rt.Command().Flags().GetString("client-token")
			return helpers.RunAitableKeyedFormSubmit(rt.Command(), helpers.FormSubmissionScope{
				BaseID: rt.Str("base-id"), TableID: rt.Str("table-id"), ViewID: id, ClientToken: token,
			}, rt.Str("value"))
		}
		b, _ := json.Marshal(values)
		args["value"] = string(b)
	}
	if op == "create" {
		if rt.Str("name") == "" {
			return apperrors.NewValidation("--name 不能为空")
		}
		args["name"] = rt.Str("name")
	}
	if op == "questions-remove" {
		args["fieldId"] = rt.Str("field-id")
		args["hidden"] = true
	}
	result := newCompositeResult("form_" + op)
	result.Resolved = map[string]any{"baseId": args["baseId"], "tableId": args["tableId"]}
	if id != "" {
		result.Resolved["viewId"] = id
	}
	tool := map[string]string{"create": "create_form_view", "get": "list_form_views", "submit": "submit_form", "questions-remove": "update_form_field_hidden"}[op]
	result.Plan = []compositeStep{{Index: 1, Name: op, Tool: tool, Status: "planned", Arguments: args}}
	if rt.DryRun() {
		result.Status = "planned"
		result.Executed = false
		if op == "submit" {
			return storeOrdinaryFormReceipt(rt, result)
		}
		return rt.Output(result)
	}
	fillOnly := false
	if op != "create" {
		if _, err := exactForm(rt, args, id); err != nil {
			// Only the directory's explicit Base denial allows a read-only filling
			// check. Never substitute it for a missing view or a delegator denial.
			if op != "submit" || helpers.AitableToolErrorCode(err) != "BASE_ACCESS_DENIED" {
				return err
			}
			allowed, fillErr := helpers.CheckAitableFormFillOnly(rt.Command().Context(), helpers.FormSubmissionScope{
				BaseID: rt.Str("base-id"), TableID: rt.Str("table-id"), ViewID: id,
			})
			if fillErr != nil && helpers.AitableToolErrorCode(fillErr) != "BASE_ACCESS_DENIED" {
				return fillErr
			}
			if !allowed {
				return err
			}
			fillOnly = true
		}
	}
	if op == "questions-remove" {
		if err := verifyFormFieldExists(rt, args); err != nil {
			return err
		}
	}
	var mutationNavigation map[string]any
	if op != "get" {
		server := serverMain
		if op == "questions-remove" {
			server = serverHelper
		}
		raw, err := rt.CallMCPWriteDataStrict(server, tool, args)
		mutationNavigation = parityResponseObject(raw)
		newID := findStringByKeys(raw, "viewId")
		if op == "submit" {
			newID = findStringByKeys(raw, "rowId")
		}
		if newID != "" {
			key := "viewId"
			if op == "submit" {
				key = "recordId"
			}
			result.Resolved[key] = newID
			result.KnownEffects = []map[string]any{{key: newID, "tool": tool}}
		}
		if err != nil {
			if op == "submit" && newID == "" {
				if refusal, definite := helpers.ClassifyAitableFormSubmitError(err); definite {
					return refusal
				}
			}
			return compositeError(result, err, false)
		}
		if op == "submit" {
			if newID == "" {
				return compositeError(result, fmt.Errorf("submit response lacks rowId"), false)
			}
			rows, e := readSubmittedFormRecord(rt, newID, mutationNavigation, values)
			if e != nil {
				// Only a scoped acceptance plus an explicit read denial can finish
				// without a row. Empty reads, timeouts and mismatches stay unknown.
				if fillOnly && acceptedFormWithoutReadback(raw, args, newID, e) {
					result.Result = map[string]any{"recordId": newID}
					result.Verification = map[string]any{"status": "unverified", "reason": "read_permission_denied"}
					result.Warnings = []string{"表单已受理，当前身份无权独立读回记录，请勿重复提交。"}
					result.CompletedCount = 1
					return storeOrdinaryFormReceipt(rt, result)
				}
				return compositeError(result, e, false)
			}
			if len(rows) != 1 {
				return compositeError(result, fmt.Errorf("submitted row is not readable by its exact ID"), false)
			}
			if e = verifyFormOmittedAnswers(mutationNavigation, args, rows[0], values); e != nil {
				return compositeError(result, e, false)
			}
			resolver := newRecordFieldTypeResolver(rt, rt.Str("base-id"), rt.Str("table-id"))
			comparison := recordCellComparison{
				equal:   formCellValueEqual,
				project: formProjectedCellValue,
				missing: func(want any, fieldType string) bool {
					// Ordinary submit_form drops top-level null values before writing.
					return want == nil && strings.EqualFold(fieldType, "richText")
				},
			}
			if e = resolver.compareWith(rows[0], values, &resolver.projected, comparison); e != nil {
				return compositeError(result, e, false)
			}
			result.Result = map[string]any{"recordId": newID, "record": rows[0]}
			result.Verification = map[string]any{"status": "verified"}
			reportProjected(&result, resolver.projected)
			result.CompletedCount = 1
			return storeOrdinaryFormReceipt(rt, result)
		}
		if op == "create" {
			if newID == "" {
				return compositeError(result, fmt.Errorf("create_form_view lacks viewId"), false)
			}
			id = newID
			args["viewId"] = id
		}
	}
	form, err := exactForm(rt, args, id)
	if op == "create" {
		// The new view can lag behind the create receipt. Retry only a valid
		// directory missing that ID, never the non-idempotent create request.
		for _, delay := range recordUpsertReadbackDelays {
			if !errors.Is(err, errFormViewAbsent) {
				break
			}
			if waitErr := recordReadbackWait(rt.Command().Context(), delay); waitErr != nil {
				return compositeError(result, waitErr, false)
			}
			form, err = exactForm(rt, args, id)
		}
	}
	if err != nil {
		return compositeError(result, err, false)
	}
	if op == "create" && stringValue(form, "name", "viewName", "title") != rt.Str("name") {
		return compositeError(result, fmt.Errorf("created form name mismatch"), false)
	}
	fields, err := rt.CallMCPData(serverHelper, "list_form_fields", map[string]any{"baseId": args["baseId"], "tableId": args["tableId"], "viewId": id})
	if err != nil {
		return compositeError(result, err, false)
	}
	list, ok := findNamedObjectList(fields, "fields", "items")
	if !ok {
		return compositeError(result, fmt.Errorf("form visible-field list missing"), false)
	}
	if op == "questions-remove" {
		for _, f := range list {
			fid := stringValue(f, "fieldId")
			if fid == "" {
				return compositeError(result, fmt.Errorf("visible field lacks ID"), false)
			}
			if fid == rt.Str("field-id") {
				return compositeError(result, fmt.Errorf("question remains visible"), false)
			}
		}
		if err = verifyFormFieldExists(rt, args); err != nil {
			return compositeError(result, err, false)
		}
	}
	result.Result = map[string]any{"form": form, "visibleFields": fields}
	aitablenavigation.Preserve(result.Result, mutationNavigation)
	result.Verification = map[string]any{"status": "verified"}
	result.CompletedCount = 1
	return rt.Output(result)
}

// Ordinary +form-submit keeps its composite payload at the CLI root. Keyed
// submissions publish their own pending result and never use this projection.
func storeOrdinaryFormReceipt(rt *shortcut.RuntimeContext, result compositeResult) error {
	opts := []output.ResultOption{output.WithLegacyPayloadPresentation()}
	if rt.DryRun() {
		opts = append(opts, output.WithDryRun())
	}
	return output.StoreResult(rt.Command().Context(), output.Success(result, opts...))
}

// Notable allocates a row ID before committing. The ID alone cannot prove acceptance.
func acceptedFormWithoutReadback(raw, scope map[string]any, rowID string, readErr error) bool {
	code := helpers.AitableToolErrorCode(readErr)
	receipt := parityResponseObject(raw)
	version, valid := numericInt64(receipt["acceptedVersion"])
	return (code == "403" || code == "BASE_ACCESS_DENIED") &&
		raw["status"] == "success" && valid && version > 0 &&
		receipt["baseId"] == scope["baseId"] && receipt["tableId"] == scope["tableId"] &&
		receipt["viewId"] == scope["viewId"] && receipt["rowId"] == rowID
}

// An accepted form row may arrive in query_records after its submit receipt.
// Keep bounded exact-ID retries for legacy Markdown, null, and omission receipts.
func readSubmittedFormRecord(rt *shortcut.RuntimeContext, rowID string, receipt, submitted map[string]any) ([]map[string]any, error) {
	baseID, tableID := rt.Str("base-id"), rt.Str("table-id")
	ids := []string{rowID}
	rows, err := queryRecordsByIDs(rt, baseID, tableID, ids)
	omitted, _ := receipt["omittedFieldIds"].([]any)
	acceptedVersion, versionKnown := numericInt64(receipt["acceptedVersion"])
	accepted := versionKnown && acceptedVersion > 0
	if err != nil || len(rows) != 0 || (!accepted && len(omitted) == 0 && !hasFormReadbackRetryValue(submitted)) {
		return rows, err
	}
	for _, delay := range recordUpsertReadbackDelays {
		if err = recordReadbackWait(rt.Command().Context(), delay); err != nil {
			break
		}
		rows, err = queryRecordsByIDs(rt, baseID, tableID, ids)
		if err != nil || len(rows) != 0 {
			break
		}
	}
	return rows, err
}

func hasFormReadbackRetryValue(submitted map[string]any) bool {
	for _, answer := range submitted {
		if answer == nil {
			return true
		}
		cell, _ := answer.(map[string]any)
		if _, ok := cell["markdown"].(string); ok && len(cell) == 1 {
			return true
		}
	}
	return false
}

// The omission proof belongs to this accepted write. Every omitted answer must
// still be absent or null in the independent record read-back.
func verifyFormOmittedAnswers(receipt, scope, record, submitted map[string]any) error {
	if receipt["omittedFieldIds"] == nil {
		return nil
	}
	omitted, ok := receipt["omittedFieldIds"].([]any)
	if !ok {
		return fmt.Errorf("form submission returned invalid omittedFieldIds")
	}
	if len(omitted) == 0 {
		return nil
	}
	if stringValue(receipt, "rowId") != recordID(record) ||
		stringValue(receipt, "baseId") != stringValue(scope, "baseId") ||
		stringValue(receipt, "tableId") != stringValue(scope, "tableId") ||
		stringValue(receipt, "viewId") != stringValue(scope, "viewId") {
		return fmt.Errorf("form omission proof does not match the submitted record and view")
	}
	cells, ok := record["cells"].(map[string]any)
	if !ok {
		return fmt.Errorf("read-back record %q is missing cells", recordID(record))
	}
	for _, item := range omitted {
		fieldID, ok := item.(string)
		if !ok || fieldID == "" {
			return fmt.Errorf("form submission returned invalid omittedFieldIds")
		}
		if _, sent := submitted[fieldID]; !sent || cells[fieldID] != nil {
			return &recordReadbackMismatchError{fieldID: fieldID}
		}
		delete(submitted, fieldID)
	}
	return nil
}

func formCellValueEqual(got, want any, fieldType string) bool {
	if recordCellValueEqual(got, want, fieldType) {
		return true
	}
	if fieldType != "" && !strings.EqualFold(fieldType, "richText") {
		return false
	}
	// The MCP richText serializer can add one final LF and normalize Markdown markers.
	gotCell, gotOK := got.(map[string]any)
	wantCell, wantOK := want.(map[string]any)
	if !gotOK || !wantOK || len(gotCell) != 1 || len(wantCell) != 1 {
		return false
	}
	gotMarkdown, gotOK := gotCell["markdown"].(string)
	wantMarkdown, wantOK := wantCell["markdown"].(string)
	if !gotOK || !wantOK || strings.TrimSpace(wantMarkdown) == "" {
		return false
	}
	if strings.HasSuffix(gotMarkdown, "\n") && !strings.HasSuffix(wantMarkdown, "\n") &&
		!strings.HasSuffix(wantMarkdown, "\r") {
		gotMarkdown = strings.TrimSuffix(gotMarkdown, "\n")
	}
	return gotMarkdown == wantMarkdown || formMarkdownMarkersEqual(gotMarkdown, wantMarkdown)
}

// Render only into private buffers for comparison. Keeping raw HTML in the buffers
// prevents the renderer from hiding changes to literal content in HTML blocks.
var formMarkdownRenderer = goldmark.New(goldmark.WithRendererOptions(html.WithUnsafe()))

var (
	formBulletMarker  = regexp.MustCompile(`(?m)^([ \t>]*)(?:[-+])([ \t])`)
	formOrderedMarker = regexp.MustCompile(`(?m)^([ \t>]*[0-9]{1,9})\)([ \t])`)
	formSetextTitle   = regexp.MustCompile(`(?m)^([^\r\n]+)\n=+$`)
	formSetextHeading = regexp.MustCompile(`(?m)^([^\r\n]+)\n-+$`)
)

func normalizeFormMarkdownMarkers(value string) string {
	value = formSetextTitle.ReplaceAllString(value, "# ${1}")
	value = formSetextHeading.ReplaceAllString(value, "## ${1}")
	value = formBulletMarker.ReplaceAllString(value, "${1}*${2}")
	value = formOrderedMarker.ReplaceAllString(value, "${1}.${2}")
	return strings.ReplaceAll(value, "_", "*")
}

func formMarkdownMarkersEqual(got, want string) bool {
	if normalizeFormMarkdownMarkers(got) != normalizeFormMarkdownMarkers(want) {
		return false
	}
	// The marker substitutions can also match literal content. Only accept
	// them when the parsed structure and content agree.
	var gotHTML, wantHTML bytes.Buffer
	return formMarkdownRenderer.Convert([]byte(got), &gotHTML) == nil &&
		formMarkdownRenderer.Convert([]byte(want), &wantHTML) == nil && bytes.Equal(gotHTML.Bytes(), wantHTML.Bytes())
}

func formProjectedCellValue(got, want any, fieldType string) bool {
	// Markdown projection can omit formatting and whitespace changes.
	return !strings.EqualFold(fieldType, "richText") && projectedRecordValue(got, want, fieldType)
}

func verifyFormFieldExists(rt *shortcut.RuntimeContext, args map[string]any) error {
	raw, err := rt.CallMCPData(serverMain, "get_fields", map[string]any{"baseId": args["baseId"], "tableId": args["tableId"]})
	if err != nil {
		return err
	}
	list, ok := findNamedObjectList(raw, "fields")
	if !ok {
		return fmt.Errorf("field directory missing")
	}
	matches := 0
	for _, f := range list {
		if stringValue(f, "fieldId") == args["fieldId"] {
			matches++
		}
	}
	if matches != 1 {
		return fmt.Errorf("question's table field is absent or ambiguous")
	}
	return nil
}
func init() { shortcut.Register(parityFormShortcuts()...) }
