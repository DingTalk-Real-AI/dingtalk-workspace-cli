// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package report

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"github.com/spf13/cobra"
)

// scheduledCancelResponses 是实测的 cancel_scheduled_report 响应形态。
func scheduledCancelResponses(reportID, cancelResult string) map[string][]string {
	return map[string][]string{
		"cancel_scheduled_report": {`{"errcode":0,"reportId":"` + reportID + `","success":true,"cancelResult":"` + cancelResult + `","errorMsg":"ok"}`},
	}
}

// runReportScheduledCancelCoverage 把 +scheduled-cancel 挂到带全局
// --yes/--dry-run flag 的根命令下执行：写 shortcut 必须能通过根命令的
// 确认门与 dry-run 语义，而不是只作为孤立叶子命令可运行。
func runReportScheduledCancelCoverage(t *testing.T, caller *reportCoverageCaller, args ...string) (*cobra.Command, error) {
	t.Helper()
	helpers.InitDepsForTest(t, caller)
	root := &cobra.Command{Use: "dws", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().Bool("yes", false, "")
	root.PersistentFlags().Bool("dry-run", false, "")
	root.PersistentFlags().String("format", "json", "")
	ctx, _ := output.WithResultStore(context.Background())
	root.SetContext(ctx)
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.SetIn(strings.NewReader(""))
	service := &cobra.Command{Use: "report"}
	cancel := corecmd.New(shortcut.FromShortcut(ScheduledCancel))
	service.AddCommand(cancel)
	root.AddCommand(service)
	root.SetArgs(append([]string{"report", "+scheduled-cancel"}, args...))
	return cancel, corecmd.ExecuteForTest(root)
}

func emitReportCoverageJSON(t *testing.T, cmd *cobra.Command) map[string]any {
	t.Helper()
	var stdout bytes.Buffer
	cmd.SetOut(&stdout)
	if _, emitted, emitErr := output.EmitStoredResult(cmd); emitErr != nil || !emitted {
		t.Fatalf("emit=(%t,%v)", emitted, emitErr)
	}
	var envelope map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
		t.Fatalf("envelope parse: %v; stdout=%s", err, stdout.String())
	}
	return envelope
}

func TestCrossPlatformCoverageReportScheduledDeclarations(t *testing.T) {
	list := ScheduledList
	if list.Contract.Empty() || list.Contract.Result == nil {
		t.Fatal("ScheduledList lacks Contract/Result")
	}
	if list.Safety != (reportReadSafety()) {
		t.Fatalf("ScheduledList safety=%+v", list.Safety)
	}
	if list.OutputRollout != output.RolloutUnifiedActive {
		t.Fatalf("ScheduledList rollout=%q", list.OutputRollout)
	}
	if list.Contract.Interface == nil || list.Contract.Interface.Availability != "available" {
		t.Fatalf("ScheduledList interface=%+v", list.Contract.Interface)
	}
	if list.Contract.Pagination == nil || list.Contract.Pagination.CursorParameter != "cursor" {
		t.Fatalf("ScheduledList pagination=%+v", list.Contract.Pagination)
	}

	cancel := ScheduledCancel
	if cancel.Contract.Empty() || cancel.Contract.Result == nil {
		t.Fatal("ScheduledCancel lacks Contract/Result")
	}
	if cancel.Safety.Effect != "write" || cancel.Safety.Risk != "medium" ||
		cancel.Safety.Confirmation != "user_required" || cancel.Safety.Idempotency != "unknown" {
		t.Fatalf("ScheduledCancel safety=%+v", cancel.Safety)
	}
	if cancel.OutputRollout != output.RolloutUnifiedActive {
		t.Fatalf("ScheduledCancel rollout=%q", cancel.OutputRollout)
	}
	if cancel.Contract.Interface == nil || cancel.Contract.Interface.Availability != "available" {
		t.Fatalf("ScheduledCancel interface=%+v", cancel.Contract.Interface)
	}
	if cancel.Contract.Pagination != nil {
		t.Fatal("ScheduledCancel must not publish pagination")
	}
	if len(cancel.Contract.Selection.AvoidWhen) == 0 {
		t.Fatal("ScheduledCancel lacks write AvoidWhen")
	}
	foundRequired := false
	for _, param := range cancel.Contract.Parameters {
		if param.Name != "report-id" {
			continue
		}
		if param.Required == nil || !*param.Required {
			t.Fatalf("report-id parameter not required: %+v", param)
		}
		foundRequired = true
	}
	if !foundRequired {
		t.Fatal("ScheduledCancel lacks report-id parameter")
	}
	if len(cancel.Flags) == 0 || !cancel.Flags[0].Required {
		t.Fatalf("ScheduledCancel flags=%#v", cancel.Flags)
	}
}

func TestCrossPlatformCoverageReportScheduledListResponseMatrix(t *testing.T) {
	const operation = "report/get_scheduled_reports"
	// 实测形态：success 为字符串 "true"，scheduledSendTime 为毫秒时间戳字符串。
	measured := map[string]any{
		"success": "true",
		"result": map[string]any{"report_list": []any{map[string]any{
			"report_id": "report-1", "report_name": "李媛的日报",
			"report_template_id": "template-1", "report_template_name": "日报",
			"scheduledSendTime": "1792576800000",
		}}},
		"hasMore": false,
	}
	reports, page, err := projectScheduledList(measured, operation)
	if err != nil || len(reports) != 1 || page.HasMore || page.Next != "" {
		t.Fatalf("measured projection reports=%#v page=%+v err=%v", reports, page, err)
	}
	first := reports[0]
	if first["reportId"] != "report-1" || first["scheduledSendTime"] != int64(1792576800000) ||
		first["title"] != "李媛的日报" || first["templateId"] != "template-1" || first["templateName"] != "日报" {
		t.Fatalf("measured entry=%#v", first)
	}

	boolSuccess := map[string]any{
		"success": true,
		"result":  map[string]any{"report_list": []any{map[string]any{"report_id": "report-1", "scheduledSendTime": "1792576800000"}}},
		"hasMore": false,
	}
	if _, _, err := projectScheduledList(boolSuccess, operation); err != nil {
		t.Fatalf("bool success rejected: %v", err)
	}

	// 数字与字符串 cursor 都可作续页证据；cursor 也可出现在 result 容器内。
	for name, continuation := range map[string]map[string]any{
		"numeric next cursor": {
			"success": true,
			"result":  map[string]any{"report_list": []any{map[string]any{"report_id": "report-1", "scheduledSendTime": "1792576800000"}}},
			"hasMore": true, "nextCursor": float64(20),
		},
		"string next cursor": {
			"success": true,
			"result":  map[string]any{"report_list": []any{map[string]any{"report_id": "report-1", "scheduledSendTime": "1792576800000"}}},
			"hasMore": true, "nextCursor": "21",
		},
		"nested result cursor": {
			"success": true,
			"result": map[string]any{
				"report_list": []any{map[string]any{"report_id": "report-1", "scheduledSendTime": "1792576800000"}},
				"cursor":      float64(22),
			},
			"hasMore": true,
		},
	} {
		_, page, err := projectScheduledList(continuation, operation)
		if err != nil || !page.HasMore {
			t.Fatalf("%s page=%+v err=%v", name, page, err)
		}
	}

	// hasMore=false 终止页：回显 cursor 只是收据，不得发布 next_token。
	terminalReceipt := map[string]any{
		"success": true,
		"result":  map[string]any{"report_list": []any{map[string]any{"report_id": "report-1", "scheduledSendTime": "1792576800000"}}},
		"hasMore": false, "cursor": float64(40),
	}
	if _, page, err := projectScheduledList(terminalReceipt, operation); err != nil || page.HasMore || page.Next != "" {
		t.Fatalf("terminal receipt page=%+v err=%v", page, err)
	}

	// scheduled 构造单条定时日志：overrides 中 nil 值表示删除该默认字段。
	scheduled := func(overrides map[string]any) map[string]any {
		entry := map[string]any{"report_id": "report-1", "scheduledSendTime": "1792576800000"}
		for key, value := range overrides {
			if value == nil {
				delete(entry, key)
				continue
			}
			entry[key] = value
		}
		return entry
	}
	itemList := func(overrides ...map[string]any) map[string]any {
		list := make([]any, 0, len(overrides))
		for _, entry := range overrides {
			list = append(list, scheduled(entry))
		}
		return map[string]any{
			"success": true,
			"result":  map[string]any{"report_list": list},
			"hasMore": false,
		}
	}
	fixtures := map[string]map[string]any{
		"empty response":       {},
		"missing success":      {"result": map[string]any{"report_list": []any{}}, "hasMore": false},
		"wrong success type":   {"success": float64(1), "result": map[string]any{"report_list": []any{}}, "hasMore": false},
		"string false":         {"success": "false", "result": map[string]any{"report_list": []any{}}, "hasMore": false},
		"remote failure":       {"success": false, "errorMsg": "日志不存在"},
		"missing result":       {"success": true, "hasMore": false},
		"malformed result":     {"success": true, "result": "bad", "hasMore": false},
		"missing collection":   {"success": true, "result": map[string]any{}, "hasMore": false},
		"wrong collection":     {"success": true, "result": map[string]any{"report_list": map[string]any{}}, "hasMore": false},
		"bad item":             {"success": true, "result": map[string]any{"report_list": []any{"bad"}}, "hasMore": false},
		"empty item":           {"success": true, "result": map[string]any{"report_list": []any{map[string]any{}}}, "hasMore": false},
		"missing identity":     itemList(map[string]any{"report_id": nil}),
		"wrong identity":       itemList(map[string]any{"report_id": float64(1)}),
		"conflicting identity": itemList(map[string]any{"reportId": "two"}),
		"duplicate identity":   itemList(nil, nil),
		"missing send time":    itemList(map[string]any{"scheduledSendTime": nil}),
		"numeric send time":    itemList(map[string]any{"scheduledSendTime": float64(1)}),
		"malformed send time":  itemList(map[string]any{"scheduledSendTime": "tomorrow"}),
		"zero send time":       itemList(map[string]any{"scheduledSendTime": "0"}),
		"wrong optional":       itemList(map[string]any{"report_name": float64(1)}),
		"missing pagination":   {"success": true, "result": map[string]any{"report_list": []any{map[string]any{"report_id": "report-1", "scheduledSendTime": "1792576800000"}}}},
		"wrong pagination":     {"success": true, "result": map[string]any{"report_list": []any{}}, "hasMore": "false"},
		"conflicting has more": {
			"success": true,
			"result":  map[string]any{"report_list": []any{}, "hasMore": true},
			"hasMore": false,
		},
	}
	for name, fixture := range fixtures {
		if projected, _, projectErr := projectScheduledList(fixture, operation); projectErr == nil {
			t.Errorf("%s returned success: %#v", name, projected)
		}
	}

	continuationFailures := map[string]map[string]any{
		"empty continuation": {
			"success": true, "result": map[string]any{"report_list": []any{}}, "hasMore": true, "nextCursor": float64(20),
		},
		"missing continuation": {
			"success": true,
			"result":  map[string]any{"report_list": []any{map[string]any{"report_id": "report-1", "scheduledSendTime": "1792576800000"}}},
			"hasMore": true,
		},
		"zero continuation": {
			"success": true,
			"result":  map[string]any{"report_list": []any{map[string]any{"report_id": "report-1", "scheduledSendTime": "1792576800000"}}},
			"hasMore": true, "nextCursor": float64(0),
		},
		"malformed continuation": {
			"success": true,
			"result":  map[string]any{"report_list": []any{map[string]any{"report_id": "report-1", "scheduledSendTime": "1792576800000"}}},
			"hasMore": true, "nextCursor": "abc",
		},
		"conflicting continuation": {
			"success": true,
			"result":  map[string]any{"report_list": []any{map[string]any{"report_id": "report-1", "scheduledSendTime": "1792576800000"}}},
			"hasMore": true, "nextCursor": float64(20), "cursor": float64(21),
		},
		"wrong terminal cursor": {
			"success": true,
			"result":  map[string]any{"report_list": []any{map[string]any{"report_id": "report-1", "scheduledSendTime": "1792576800000"}}},
			"hasMore": false, "nextCursor": "abc",
		},
		"conflicting terminal cursor": {
			"success": true,
			"result": map[string]any{
				"report_list": []any{map[string]any{"report_id": "report-1", "scheduledSendTime": "1792576800000"}},
				"cursor":      float64(20),
			},
			"hasMore": false, "nextCursor": float64(21),
		},
	}
	for name, fixture := range continuationFailures {
		if projected, _, projectErr := projectScheduledList(fixture, operation); projectErr == nil {
			t.Errorf("%s returned success: %#v", name, projected)
		}
	}
	if err := reportValidateContinuation(reportPageEvidence{HasMore: true, Next: "20"}, 20, operation); err == nil {
		t.Fatal("stalled scheduled continuation returned success")
	}
}

func TestCrossPlatformCoverageReportScheduledCancelResponseMatrix(t *testing.T) {
	const operation = "report/cancel_scheduled_report"
	cancelled := map[string]any{"success": true, "reportId": "report-1", "cancelResult": "CANCELLED"}
	echoedID, cancelResult, err := projectScheduledCancel(cancelled, operation, "report-1")
	if err != nil || echoedID != "report-1" || cancelResult != "CANCELLED" {
		t.Fatalf("cancelled projection=(%q,%q,%v)", echoedID, cancelResult, err)
	}
	alreadySent := map[string]any{"success": true, "reportId": "report-1", "cancelResult": "ALREADY_SENT"}
	if _, result, err := projectScheduledCancel(alreadySent, operation, "report-1"); err != nil || result != "ALREADY_SENT" {
		t.Fatalf("already-sent projection=(%q,%v)", result, err)
	}
	stringSuccess := map[string]any{"success": "true", "reportId": "report-1", "cancelResult": "CANCELLED"}
	if _, _, err := projectScheduledCancel(stringSuccess, operation, "report-1"); err != nil {
		t.Fatalf("string success rejected: %v", err)
	}

	for name, fixture := range map[string]map[string]any{
		"empty response":        {},
		"missing success":       {"reportId": "report-1", "cancelResult": "CANCELLED"},
		"wrong success type":    {"success": float64(1), "reportId": "report-1", "cancelResult": "CANCELLED"},
		"string false":          {"success": "false", "reportId": "report-1", "cancelResult": "CANCELLED"},
		"remote failure":        {"success": false, "errorMsg": "日志不存在"},
		"missing cancel result": {"success": true, "reportId": "report-1"},
		"unknown cancel result": {"success": true, "reportId": "report-1", "cancelResult": "UNKNOWN"},
		"wrong result type":     {"success": true, "reportId": "report-1", "cancelResult": float64(1)},
		"missing identity":      {"success": true, "cancelResult": "CANCELLED"},
		"blank identity":        {"success": true, "reportId": "  ", "cancelResult": "CANCELLED"},
		"wrong identity type":   {"success": true, "reportId": float64(1), "cancelResult": "CANCELLED"},
		"identity mismatch":     {"success": true, "reportId": "other", "cancelResult": "CANCELLED"},
	} {
		if echoed, result, projectErr := projectScheduledCancel(fixture, operation, "report-1"); projectErr == nil {
			t.Errorf("%s returned success: (%q,%q)", name, echoed, result)
		}
	}
}

func TestCrossPlatformCoverageReportScheduledListExecutor(t *testing.T) {
	measured := `{"errcode":0,"result":{"report_list":[{"report_template_name":"日报","report_id":"report-1","report_name":"李媛的日报","report_template_id":"template-1","scheduledSendTime":"1792576800000"}]},"success":"true","hasMore":false,"errorMsg":"ok"}`
	caller := &reportCoverageCaller{responses: map[string][]string{"get_scheduled_reports": {measured}}}
	cmd, err := runReportCoverage(t, ScheduledList, caller)
	if err != nil {
		t.Fatal(err)
	}
	if len(caller.history) != 1 || caller.history[0].tool != "get_scheduled_reports" ||
		caller.history[0].args["cursor"] != 0 || caller.history[0].args["size"] != 20 {
		t.Fatalf("scheduled list history=%#v", caller.history)
	}
	envelope := emitReportCoverageJSON(t, cmd)
	data := envelope["data"].(map[string]any)
	if data["count"] != float64(1) || data["complete"] != true {
		t.Fatalf("scheduled list data=%#v", data)
	}
	entries := data["reports"].([]any)
	entry := entries[0].(map[string]any)
	if entry["reportId"] != "report-1" || entry["scheduledSendTime"] != float64(1792576800000) ||
		entry["title"] != "李媛的日报" || entry["templateName"] != "日报" {
		t.Fatalf("scheduled entry=%#v", entry)
	}
	for _, leaked := range []string{"report_id", "report_template_id", "report_template_name"} {
		if _, exists := entry[leaked]; exists {
			t.Fatalf("raw field %q leaked: %#v", leaked, entry)
		}
	}

	paged := &reportCoverageCaller{responses: map[string][]string{
		"get_scheduled_reports": {
			`{"success":true,"result":{"report_list":[{"report_id":"report-1","scheduledSendTime":"1792576800000"}]},"hasMore":true,"nextCursor":20}`,
			`{"success":true,"result":{"report_list":[{"report_id":"report-2","scheduledSendTime":"1792576801000"}]},"hasMore":false}`,
		},
	}}
	cmd, err = runReportCoverage(t, ScheduledList, paged)
	if err != nil {
		t.Fatal(err)
	}
	envelope = emitReportCoverageJSON(t, cmd)
	data = envelope["data"].(map[string]any)
	if data["complete"] != false {
		t.Fatalf("continuation page data=%#v", data)
	}
	pagination := envelope["meta"].(map[string]any)["pagination"].(map[string]any)
	if pagination["next_token"] != "20" || pagination["endpoint_exhausted"] != false {
		t.Fatalf("continuation pagination=%#v", pagination)
	}
	cmd, err = runReportCoverage(t, ScheduledList, paged, "--cursor", "20")
	if err != nil {
		t.Fatal(err)
	}
	if len(paged.history) != 2 || paged.history[1].args["cursor"] != 20 {
		t.Fatalf("second page history=%#v", paged.history)
	}
	envelope = emitReportCoverageJSON(t, cmd)
	if data := envelope["data"].(map[string]any); data["complete"] != true {
		t.Fatalf("final page data=%#v", data)
	}

	for name, caller := range map[string]*reportCoverageCaller{
		"call error":       {responses: map[string][]string{}},
		"projection error": {responses: map[string][]string{"get_scheduled_reports": {`{"success":true}`}}},
		"stalled cursor": {responses: map[string][]string{"get_scheduled_reports": {
			`{"success":true,"result":{"report_list":[{"report_id":"report-1","scheduledSendTime":"1792576800000"}]},"hasMore":true,"nextCursor":20}`,
		}}},
	} {
		args := []string{"--cursor", "20"}
		if _, err := runReportCoverage(t, ScheduledList, caller, args...); err == nil {
			t.Errorf("scheduled list %s returned success", name)
		}
	}

	for _, invalid := range [][]string{
		{"--cursor", "-1"},
		{"--size", "0"},
		{"--size", "21"},
	} {
		caller := &reportCoverageCaller{responses: map[string][]string{}}
		if _, err := runReportCoverage(t, ScheduledList, caller, invalid...); err == nil || len(caller.history) != 0 {
			t.Errorf("invalid args %v err=%v calls=%v", invalid, err, caller.history)
		}
	}
}

func TestCrossPlatformCoverageReportScheduledCancelExecutor(t *testing.T) {
	unconfirmed := &reportCoverageCaller{responses: scheduledCancelResponses("report-1", "CANCELLED")}
	if _, err := runReportScheduledCancelCoverage(t, unconfirmed, "--report-id", "report-1"); err == nil {
		t.Fatal("unconfirmed scheduled cancel returned success")
	}
	if len(unconfirmed.history) != 0 {
		t.Fatalf("unconfirmed cancel reached MCP: %#v", unconfirmed.history)
	}

	cancelled := &reportCoverageCaller{responses: scheduledCancelResponses("report-1", "CANCELLED")}
	cmd, err := runReportScheduledCancelCoverage(t, cancelled, "--report-id", " report-1 ", "--yes")
	if err != nil {
		t.Fatal(err)
	}
	if len(cancelled.history) != 1 || cancelled.history[0].tool != "cancel_scheduled_report" ||
		cancelled.history[0].args["reportId"] != "report-1" {
		t.Fatalf("cancel history=%#v", cancelled.history)
	}
	envelope := emitReportCoverageJSON(t, cmd)
	data := envelope["data"].(map[string]any)
	if data["success"] != true || data["reportId"] != "report-1" || data["cancelResult"] != "CANCELLED" {
		t.Fatalf("cancel data=%#v", data)
	}

	alreadySent := &reportCoverageCaller{responses: scheduledCancelResponses("report-1", "ALREADY_SENT")}
	cmd, err = runReportScheduledCancelCoverage(t, alreadySent, "--report-id", "report-1", "--yes")
	if err != nil {
		t.Fatal(err)
	}
	envelope = emitReportCoverageJSON(t, cmd)
	if data := envelope["data"].(map[string]any); data["cancelResult"] != "ALREADY_SENT" {
		t.Fatalf("already-sent data=%#v", data)
	}

	for name, caller := range map[string]*reportCoverageCaller{
		"call error":        {responses: map[string][]string{}},
		"remote failure":    {responses: map[string][]string{"cancel_scheduled_report": {`{"errcode":400002,"success":false,"errorMsg":"日志不存在"}`}}},
		"projection error":  {responses: map[string][]string{"cancel_scheduled_report": {`{"success":true}`}}},
		"identity mismatch": {responses: scheduledCancelResponses("other", "CANCELLED")},
		"bad cancel result": {responses: map[string][]string{"cancel_scheduled_report": {`{"success":true,"reportId":"report-1","cancelResult":"UNKNOWN"}`}}},
	} {
		if _, err := runReportScheduledCancelCoverage(t, caller, "--report-id", "report-1", "--yes"); err == nil {
			t.Errorf("cancel %s returned success", name)
		}
	}

	emptyID := &reportCoverageCaller{responses: map[string][]string{}}
	if _, err := runReportScheduledCancelCoverage(t, emptyID, "--report-id", "  ", "--yes"); err == nil || len(emptyID.history) != 0 {
		t.Fatalf("empty report-id err=%v calls=%v", err, emptyID.history)
	}
	missingFlag := &reportCoverageCaller{responses: map[string][]string{}}
	if _, err := runReportScheduledCancelCoverage(t, missingFlag, "--yes"); err == nil {
		t.Fatal("missing --report-id returned success")
	}
}

func TestCrossPlatformCoverageReportScheduledCancelDryRunPreview(t *testing.T) {
	caller := &reportCoverageCaller{responses: map[string][]string{}}
	cmd, err := runReportScheduledCancelCoverage(t, caller, "--report-id", "report-1", "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	if len(caller.history) != 0 {
		t.Fatalf("dry-run reached MCP: %#v", caller.history)
	}
	envelope := emitReportCoverageJSON(t, cmd)
	if envelope["dry_run"] != true {
		t.Fatalf("dry-run envelope=%#v", envelope)
	}
	data := envelope["data"].(map[string]any)
	if data["dry_run"] != true || data["executed"] != false ||
		data["operation"] != "report/cancel_scheduled_report" || data["reportId"] != "report-1" {
		t.Fatalf("dry-run data=%#v", data)
	}
}

func TestCrossPlatformCoverageReportScheduledValidateAndPaginationEdges(t *testing.T) {
	blank := directReportRuntime(t, ScheduledCancel, &reportCoverageCaller{}, "--report-id", "   ")
	if err := ScheduledCancel.Validate(blank); err == nil {
		t.Error("blank report-id passed Validate")
	}
	valid := directReportRuntime(t, ScheduledCancel, &reportCoverageCaller{}, "--report-id", "report-1")
	if err := ScheduledCancel.Validate(valid); err != nil {
		t.Errorf("valid report-id rejected: %v", err)
	}

	const operation = "report/get_scheduled_reports"
	// hasMore 只在 result 内回显（无顶层字段）时以嵌套值为准。
	page, err := scheduledPage(map[string]any{}, map[string]any{"hasMore": false}, operation, 0)
	if err != nil || page.HasMore {
		t.Fatalf("nested terminal page=(%#v,%v)", page, err)
	}
	page, err = scheduledPage(map[string]any{}, map[string]any{"hasMore": true, "nextCursor": float64(40)}, operation, 1)
	if err != nil || !page.HasMore || page.Next != "40" {
		t.Fatalf("nested continuation page=(%#v,%v)", page, err)
	}

	if value, ok := scheduledCursorInteger(true); ok || value != 0 {
		t.Errorf("bool cursor accepted: (%d,%t)", value, ok)
	}
	if value, ok := scheduledCursorInteger(" 40 "); !ok || value != 40 {
		t.Errorf("string cursor rejected: (%d,%t)", value, ok)
	}
	if _, ok := scheduledCursorInteger("abc"); ok {
		t.Error("non-numeric string cursor accepted")
	}
}
