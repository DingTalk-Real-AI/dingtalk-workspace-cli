// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package helpers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/spf13/cobra"
)

type reportScheduledCapturedCall struct {
	tool string
	args map[string]any
}

// reportScheduledCaptureCaller 按调用顺序出队响应并记录 toolArgs，
// 供 scheduled list/cancel 断言参数透传与 dry-run 早退。
type reportScheduledCaptureCaller struct {
	dry       bool
	err       error
	responses []string
	calls     []reportScheduledCapturedCall
}

func (c *reportScheduledCaptureCaller) CallTool(_ context.Context, _, tool string, args map[string]any) (*edition.ToolResult, error) {
	c.calls = append(c.calls, reportScheduledCapturedCall{tool: tool, args: args})
	if c.err != nil {
		return nil, c.err
	}
	index := len(c.calls) - 1
	text := `{}`
	if index < len(c.responses) {
		text = c.responses[index]
	}
	return &edition.ToolResult{Content: []edition.ContentBlock{{Type: "text", Text: text}}}, nil
}

func (c *reportScheduledCaptureCaller) Format() string { return "json" }
func (c *reportScheduledCaptureCaller) DryRun() bool   { return c.dry }
func (*reportScheduledCaptureCaller) Fields() string   { return "" }
func (*reportScheduledCaptureCaller) JQ() string       { return "" }

func emitReportScheduledJSON(t *testing.T, cmd *cobra.Command) map[string]any {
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

func runReportScheduledListForTest(t *testing.T, caller *reportScheduledCaptureCaller, values map[string]string) (*cobra.Command, error) {
	t.Helper()
	installReportTestDeps(t, caller)
	cmd := newReportScheduledListCommand()
	for name, value := range values {
		if err := cmd.Flags().Set(name, value); err != nil {
			t.Fatalf("set %s: %v", name, err)
		}
	}
	ctx, _ := output.WithResultStore(context.Background())
	cmd.SetContext(ctx)
	return cmd, runReportScheduledList(cmd, nil)
}

func runReportScheduledCancelForTest(t *testing.T, caller *reportScheduledCaptureCaller, values map[string]string) (*cobra.Command, error) {
	t.Helper()
	installReportTestDeps(t, caller)
	cmd := newReportScheduledCancelCommand()
	for name, value := range values {
		if err := cmd.Flags().Set(name, value); err != nil {
			t.Fatalf("set %s: %v", name, err)
		}
	}
	ctx, _ := output.WithResultStore(context.Background())
	cmd.SetContext(ctx)
	return cmd, runReportScheduledCancel(cmd, nil)
}

const reportScheduledMeasuredListResponse = `{"errcode":0,"result":{"report_list":[{"report_template_name":"日报","report_id":"report-1","report_name":"李媛的日报","report_template_id":"template-1","scheduledSendTime":"1792576800000"}]},"success":"true","hasMore":false,"errorMsg":"ok"}`

func TestCrossPlatformCoverageReportScheduledListCommandFlows(t *testing.T) {
	dry := &reportScheduledCaptureCaller{dry: true}
	cmd, err := runReportScheduledListForTest(t, dry, map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	if len(dry.calls) != 0 {
		t.Fatalf("dry-run scheduled list reached MCP: %#v", dry.calls)
	}
	envelope := emitReportScheduledJSON(t, cmd)
	if envelope["dry_run"] != true {
		t.Fatalf("dry-run envelope=%#v", envelope)
	}
	data := envelope["data"].(map[string]any)
	if data["tool"] != "get_scheduled_reports" || data["executed"] != false {
		t.Fatalf("dry-run data=%#v", data)
	}
	arguments := data["arguments"].(map[string]any)
	if arguments["cursor"] != float64(0) || arguments["size"] != float64(20) {
		t.Fatalf("dry-run arguments=%#v", arguments)
	}

	dryInvalid := &reportScheduledCaptureCaller{dry: true}
	if _, err := runReportScheduledListForTest(t, dryInvalid, map[string]string{"size": "21"}); err == nil || len(dryInvalid.calls) != 0 {
		t.Fatalf("invalid size in dry-run err=%v calls=%v", err, dryInvalid.calls)
	}

	caller := &reportScheduledCaptureCaller{responses: []string{reportScheduledMeasuredListResponse}}
	cmd, err = runReportScheduledListForTest(t, caller, map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	if len(caller.calls) != 1 || caller.calls[0].tool != "get_scheduled_reports" ||
		caller.calls[0].args["cursor"] != float64(0) || caller.calls[0].args["size"] != float64(20) {
		t.Fatalf("scheduled list calls=%#v", caller.calls)
	}
	envelope = emitReportScheduledJSON(t, cmd)
	data = envelope["data"].(map[string]any)
	if data["count"] != float64(1) || data["complete"] != true {
		t.Fatalf("scheduled list data=%#v", data)
	}
	entries := data["reports"].([]any)
	entry := entries[0].(map[string]any)
	if entry["reportId"] != "report-1" || entry["scheduledSendTime"] != float64(1792576800000) ||
		entry["title"] != "李媛的日报" || entry["templateName"] != "日报" {
		t.Fatalf("scheduled entry=%#v", entry)
	}
	pagination := envelope["meta"].(map[string]any)["pagination"].(map[string]any)
	if pagination["endpoint_exhausted"] != true {
		t.Fatalf("terminal pagination=%#v", pagination)
	}
	if _, exists := pagination["next_token"]; exists {
		t.Fatalf("terminal pagination leaked next_token: %#v", pagination)
	}

	continuation := &reportScheduledCaptureCaller{responses: []string{
		`{"success":true,"result":{"report_list":[{"report_id":"report-1","scheduledSendTime":"1792576800000"}]},"hasMore":true,"nextCursor":40}`,
	}}
	cmd, err = runReportScheduledListForTest(t, continuation, map[string]string{"cursor": "20"})
	if err != nil {
		t.Fatal(err)
	}
	envelope = emitReportScheduledJSON(t, cmd)
	if data := envelope["data"].(map[string]any); data["complete"] != false {
		t.Fatalf("continuation data=%#v", data)
	}
	pagination = envelope["meta"].(map[string]any)["pagination"].(map[string]any)
	if pagination["next_token"] != "40" || pagination["endpoint_exhausted"] != false {
		t.Fatalf("continuation pagination=%#v", pagination)
	}

	for name, response := range map[string]string{
		"empty response":     `{}`,
		"non object":         `[]`,
		"missing result":     `{"success":true,"hasMore":false}`,
		"remote failure":     `{"errcode":400002,"success":false,"errorMsg":"日志不存在"}`,
		"missing pagination": `{"success":true,"result":{"report_list":[]}}`,
		"stalled cursor":     `{"success":true,"result":{"report_list":[{"report_id":"report-1","scheduledSendTime":"1792576800000"}]},"hasMore":true,"nextCursor":20}`,
	} {
		failed := &reportScheduledCaptureCaller{responses: []string{response}}
		if _, err := runReportScheduledListForTest(t, failed, map[string]string{"cursor": "20"}); err == nil {
			t.Errorf("scheduled list %s returned success", name)
		}
	}
}

func TestCrossPlatformCoverageReportScheduledCancelCommandFlows(t *testing.T) {
	blank := &reportScheduledCaptureCaller{responses: []string{`{"success":true,"reportId":"report-1","cancelResult":"CANCELLED"}`}}
	if _, err := runReportScheduledCancelForTest(t, blank, map[string]string{"report-id": "  "}); err == nil || len(blank.calls) != 0 {
		t.Fatalf("blank report-id err=%v calls=%v", err, blank.calls)
	}

	dry := &reportScheduledCaptureCaller{dry: true}
	cmd, err := runReportScheduledCancelForTest(t, dry, map[string]string{"report-id": "report-1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(dry.calls) != 0 {
		t.Fatalf("dry-run scheduled cancel reached MCP: %#v", dry.calls)
	}
	envelope := emitReportScheduledJSON(t, cmd)
	data := envelope["data"].(map[string]any)
	if data["tool"] != "cancel_scheduled_report" || data["executed"] != false {
		t.Fatalf("dry-run data=%#v", data)
	}
	arguments := data["arguments"].(map[string]any)
	if arguments["reportId"] != "report-1" {
		t.Fatalf("dry-run arguments=%#v", arguments)
	}

	cancelled := &reportScheduledCaptureCaller{responses: []string{
		`{"errcode":0,"reportId":"report-1","success":true,"cancelResult":"CANCELLED","errorMsg":"ok"}`,
	}}
	cmd, err = runReportScheduledCancelForTest(t, cancelled, map[string]string{"report-id": " report-1 "})
	if err != nil {
		t.Fatal(err)
	}
	if len(cancelled.calls) != 1 || cancelled.calls[0].tool != "cancel_scheduled_report" ||
		cancelled.calls[0].args["reportId"] != "report-1" {
		t.Fatalf("scheduled cancel calls=%#v", cancelled.calls)
	}
	envelope = emitReportScheduledJSON(t, cmd)
	data = envelope["data"].(map[string]any)
	if data["reportId"] != "report-1" || data["cancelResult"] != "CANCELLED" {
		t.Fatalf("cancel data=%#v", data)
	}

	alreadySent := &reportScheduledCaptureCaller{responses: []string{
		`{"errcode":0,"reportId":"report-1","success":true,"cancelResult":"ALREADY_SENT","errorMsg":"ok"}`,
	}}
	if _, err := runReportScheduledCancelForTest(t, alreadySent, map[string]string{"report-id": "report-1"}); err != nil {
		t.Fatalf("ALREADY_SENT is a legitimate terminal outcome: %v", err)
	}

	for name, response := range map[string]string{
		"empty response":    `{}`,
		"non object":        `[]`,
		"remote failure":    `{"errcode":400002,"success":false,"errorMsg":"日志不存在"}`,
		"identity mismatch": `{"errcode":0,"reportId":"other","success":true,"cancelResult":"CANCELLED","errorMsg":"ok"}`,
		"bad cancel result": `{"errcode":0,"reportId":"report-1","success":true,"cancelResult":"UNKNOWN","errorMsg":"ok"}`,
	} {
		failed := &reportScheduledCaptureCaller{responses: []string{response}}
		if _, err := runReportScheduledCancelForTest(t, failed, map[string]string{"report-id": "report-1"}); err == nil {
			t.Errorf("scheduled cancel %s returned success", name)
		}
	}
}

func TestCrossPlatformCoverageReportCreateScheduledSendTimePassthrough(t *testing.T) {
	validContents := `[{"key":"Done","sort":"0","content":"work","contentType":"markdown","type":"1"}]`

	invalid := &reportScheduledCaptureCaller{}
	installReportTestDeps(t, invalid)
	if err := runReportCreate(reportCreateCoverageCommand(t, map[string]string{
		"template-id": "template", "contents": validContents,
		"to-user-ids": "u1", "scheduled-send-time": "tomorrow",
	}), nil); err == nil || len(invalid.calls) != 0 {
		t.Fatalf("invalid scheduled-send-time err=%v calls=%v", err, invalid.calls)
	}

	scheduled := &reportScheduledCaptureCaller{responses: []string{
		`{"reportId":"report-1","scheduled":true,"success":true,"scheduledSendTime":"1792584000000","url":"dingtalk://detail"}`,
	}}
	installReportTestDeps(t, scheduled)
	if err := runReportCreate(reportCreateCoverageCommand(t, map[string]string{
		"template-id": "template", "contents": validContents,
		"to-user-ids": "u1", "scheduled-send-time": "2026-10-21T09:00:00+08:00",
	}), nil); err != nil {
		t.Fatal(err)
	}
	if len(scheduled.calls) != 1 || scheduled.calls[0].tool != "create_report" {
		t.Fatalf("scheduled create calls=%#v", scheduled.calls)
	}
	if scheduled.calls[0].args["scheduledSendTime"] != "2026-10-21T09:00:00+08:00" {
		t.Fatalf("scheduledSendTime passthrough args=%#v", scheduled.calls[0].args)
	}

	// 定时创建的失败矩阵：空响应（服务端对过远计划时间静默拒绝）、非对象
	// 响应、success 非真、缺稳定 reportId 均必须以结构化错误失败并携带
	// execution_started=true（写请求已发出、效果未知），不得以退出码 0
	// 冒充创建成功。
	for name, response := range map[string]string{
		"empty text":           ``,
		"empty object":         `{}`,
		"non object":           `[]`,
		"invalid json":         `not-json`,
		"remote failure":       `{"errcode":400002,"success":false,"errorMsg":"日志不存在"}`,
		"missing receipt":      `{"success":true,"scheduled":true}`,
		"invalid success type": `{"success":123,"scheduled":true}`,
	} {
		failed := &reportScheduledCaptureCaller{responses: []string{response}}
		installReportTestDeps(t, failed)
		err := runReportCreate(reportCreateCoverageCommand(t, map[string]string{
			"template-id": "template", "contents": validContents,
			"to-user-ids": "u1", "scheduled-send-time": "2026-10-21T09:00:00+08:00",
		}), nil)
		if err == nil {
			t.Errorf("scheduled create %s returned success", name)
			continue
		}
		var typed *apperrors.Error
		if !errors.As(err, &typed) {
			t.Errorf("scheduled create %s error is not structured: %v", name, err)
			continue
		}
		if typed.ExecutionStarted == nil || !*typed.ExecutionStarted {
			t.Errorf("scheduled create %s missing execution_started=true: %+v", name, typed)
		}
		if typed.Operation != "report/create_report" || typed.FailureStage != "response_validation" {
			t.Errorf("scheduled create %s operation/stage=%q/%q", name, typed.Operation, typed.FailureStage)
		}
	}

	// 空响应回归（CR P1）：服务端静默拒绝时 reason 固定为 empty_tool_response，
	// 提示走 scheduled list 核对，不能静默成功。
	empty := &reportScheduledCaptureCaller{responses: []string{""}}
	installReportTestDeps(t, empty)
	err := runReportCreate(reportCreateCoverageCommand(t, map[string]string{
		"template-id": "template", "contents": validContents,
		"to-user-ids": "u1", "scheduled-send-time": "2026-10-21T09:00:00+08:00",
	}), nil)
	if err == nil {
		t.Fatal("empty response must fail scheduled create")
	}
	var emptyTyped *apperrors.Error
	if !errors.As(err, &emptyTyped) || emptyTyped.Reason != "empty_tool_response" {
		t.Fatalf("empty response reason=%v err=%v", emptyTyped, err)
	}
	if emptyTyped.Hint == "" {
		t.Fatalf("empty response error must carry verification hint: %+v", emptyTyped)
	}

	immediate := &reportScheduledCaptureCaller{responses: []string{
		`{"reportId":"report-2","success":true,"url":"dingtalk://detail"}`,
	}}
	installReportTestDeps(t, immediate)
	if err := runReportCreate(reportCreateCoverageCommand(t, map[string]string{
		"template-id": "template", "contents": validContents, "to-user-ids": "u1",
	}), nil); err != nil {
		t.Fatal(err)
	}
	if _, exists := immediate.calls[0].args["scheduledSendTime"]; exists {
		t.Fatalf("immediate create leaked scheduledSendTime: %#v", immediate.calls[0].args)
	}
}

func TestCrossPlatformCoverageReportScheduledCreateTransportAndDryRun(t *testing.T) {
	validContents := `[{"key":"Done","sort":"0","content":"work","contentType":"markdown","type":"1"}]`
	createCmd := func() *cobra.Command {
		return reportCreateCoverageCommand(t, map[string]string{
			"template-id": "template", "contents": validContents,
			"to-user-ids": "u1", "scheduled-send-time": "2026-10-21T09:00:00+08:00",
		})
	}

	dry := &reportScheduledCaptureCaller{dry: true}
	installReportTestDeps(t, dry)
	if err := runReportCreate(createCmd(), nil); err != nil {
		t.Fatalf("dry-run scheduled create: %v", err)
	}
	if len(dry.calls) != 0 {
		t.Fatalf("dry-run scheduled create reached MCP: %#v", dry.calls)
	}

	// 非 MCP_TOOL_ERROR 的传输错误（网络/鉴权等）必须原样走 dispatch hint
	// 透传，不得被还原成响应校验错误。
	transport := &reportScheduledCaptureCaller{err: errors.New("connection reset by peer")}
	installReportTestDeps(t, transport)
	err := runReportCreate(createCmd(), nil)
	if err == nil {
		t.Fatal("transport failure returned success")
	}
	var typed *apperrors.Error
	if errors.As(err, &typed) && typed.FailureStage == "response_validation" {
		t.Fatalf("plain transport error reclassified as response validation: %+v", typed)
	}

	// MCP_TOOL_ERROR 且 Message 不是合法业务 JSON：无法还原 success 语义，
	// 必须 fail-closed 为 remote_failure 且携带 execution_started=true。
	for name, message := range map[string]string{
		"non json":     "服务端内部错误（非 JSON）",
		"empty object": `{}`,
	} {
		intercepted := &reportScheduledCaptureCaller{err: &CLIError{Code: CodeMCPToolError, Message: message}}
		installReportTestDeps(t, intercepted)
		err := runReportCreate(createCmd(), nil)
		if err == nil {
			t.Errorf("intercepted %s returned success", name)
			continue
		}
		var structured *apperrors.Error
		if !errors.As(err, &structured) {
			t.Errorf("intercepted %s not structured: %v", name, err)
			continue
		}
		if structured.Reason != "remote_failure" || structured.ExecutionStarted == nil || !*structured.ExecutionStarted {
			t.Errorf("intercepted %s reason/execution_started=%q/%v", name, structured.Reason, structured.ExecutionStarted)
		}
		if structured.Hint == "" {
			t.Errorf("intercepted %s missing verification hint", name)
		}
	}
}

// TestCrossPlatformCoverageReportScheduledCreateRunnerErrorRestoration 覆盖
// 真实 runner 形态的传输失败（CR C1）：runtimeRunner 对无细分诊断的
// isError/success:false 返回 *apperrors.Error（reason=mcp_tool_error/
// business_error），定时创建必须就地补齐 execution_started/operation/回读
// 语义；鉴权、确认门禁、服务端细分诊断与显式 execution_started 原样保留。
func TestCrossPlatformCoverageReportScheduledCreateRunnerErrorRestoration(t *testing.T) {
	const operation = "report/create_report"
	const readback = "用 dws report scheduled list 核对是否实际创建"

	for _, reason := range []string{"mcp_tool_error", "business_error"} {
		raw := apperrors.NewAPI("服务端业务失败",
			apperrors.WithOperation("tools/call"),
			apperrors.WithReason(reason),
			apperrors.WithHint("服务端返回业务失败"),
			apperrors.WithActions("持续失败时保留 Trace ID 和 Server Code 联系服务端排查"),
		)
		restored := reportScheduledCreateTransportError(operation, raw)
		var typed *apperrors.Error
		if !errors.As(restored, &typed) {
			t.Fatalf("runner %s not restored: %v", reason, restored)
		}
		if typed.ExecutionStarted == nil || !*typed.ExecutionStarted {
			t.Errorf("runner %s missing execution_started=true: %+v", reason, typed)
		}
		if typed.Operation != operation || typed.Reason != reason || typed.Message != "服务端业务失败" {
			t.Errorf("runner %s operation/reason/message=%q/%q/%q", reason, typed.Operation, typed.Reason, typed.Message)
		}
		if !typed.RetryableSet || typed.Retryable {
			t.Errorf("runner %s retryable=%t set=%t", reason, typed.Retryable, typed.RetryableSet)
		}
		if typed.Hint != "服务端返回业务失败" {
			t.Errorf("runner %s overwrote server hint: %q", reason, typed.Hint)
		}
		found := false
		for _, action := range typed.Actions {
			if action == readback {
				found = true
			}
		}
		if !found {
			t.Errorf("runner %s missing readback action: %#v", reason, typed.Actions)
		}
		if rawTyped := raw.(*apperrors.Error); rawTyped.ExecutionStarted != nil || rawTyped.Operation != "tools/call" {
			t.Errorf("runner %s mutated source error: %+v", reason, rawTyped)
		}
	}

	// 服务端显式 execution_started=false 必须保留，不得被就地增强覆盖。
	explicit := apperrors.NewAPI("服务端明确未执行",
		apperrors.WithReason("business_error"),
		apperrors.WithExecutionStarted(false),
		apperrors.WithOperation("report/create_report"),
		apperrors.WithRetryable(true),
	)
	restored := reportScheduledCreateTransportError(operation, explicit)
	var typed *apperrors.Error
	if !errors.As(restored, &typed) || typed.ExecutionStarted == nil || *typed.ExecutionStarted {
		t.Fatalf("explicit execution_started=false lost: %#v %v", typed, restored)
	}
	if !typed.RetryableSet || !typed.Retryable {
		t.Errorf("explicit server retryable lost: %+v", typed)
	}

	// 回读 action 已存在时不重复追加；operation 为空时同样补齐。
	dedup := apperrors.NewAPI("服务端业务失败",
		apperrors.WithReason("business_error"),
		apperrors.WithActions(readback),
	)
	restoredDedup := reportScheduledCreateTransportError(operation, dedup)
	var dedupTyped *apperrors.Error
	if !errors.As(restoredDedup, &dedupTyped) || dedupTyped.Operation != operation {
		t.Fatalf("empty operation not restored: %#v %v", dedupTyped, restoredDedup)
	}
	count := 0
	for _, action := range dedupTyped.Actions {
		if action == readback {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("readback action duplicated %d times: %#v", count, dedupTyped.Actions)
	}

	// 已分类错误一律透传（返回 nil 交调用方处理），不得改写为响应校验错误。
	for name, raw := range map[string]error{
		"auth category": apperrors.NewAuth("token 过期",
			apperrors.WithReason("mcp_tool_error")),
		"classified reason": apperrors.NewAPI("参数错误",
			apperrors.WithReason("invalid_request")),
		"confirmation gate": apperrors.NewValidation("需要确认",
			apperrors.WithReason("confirmation_required")),
		"plain transport": errors.New("connection reset by peer"),
	} {
		if got := reportScheduledCreateTransportError(operation, raw); got != nil {
			t.Errorf("classified %s rewritten: %v", name, got)
		}
	}

	// 全链路：mock caller 直接返回 runner 形态错误时，创建命令同样 fail-closed。
	validContents := `[{"key":"Done","sort":"0","content":"work","contentType":"markdown","type":"1"}]`
	runnerFailure := &reportScheduledCaptureCaller{err: apperrors.NewAPI("服务端业务失败",
		apperrors.WithOperation("tools/call"), apperrors.WithReason("business_error"))}
	installReportTestDeps(t, runnerFailure)
	err := runReportCreate(reportCreateCoverageCommand(t, map[string]string{
		"template-id": "template", "contents": validContents,
		"to-user-ids": "u1", "scheduled-send-time": "2026-10-21T09:00:00+08:00",
	}), nil)
	var flowed *apperrors.Error
	if !errors.As(err, &flowed) || flowed.ExecutionStarted == nil || !*flowed.ExecutionStarted || flowed.Operation != operation {
		t.Fatalf("runner-shaped caller error not restored end to end: %#v %v", flowed, err)
	}
}

func TestCrossPlatformCoverageReportScheduledProjectionErrors(t *testing.T) {
	const operation = "report/get_scheduled_reports"
	if err := reportScheduledRequireSuccess(map[string]any{"success": float64(1)}, operation); err == nil {
		t.Error("numeric success accepted")
	}

	listBody := func(items ...any) map[string]any {
		return map[string]any{
			"success": true, "hasMore": false,
			"result": map[string]any{"report_list": items},
		}
	}
	validItem := func() map[string]any {
		return map[string]any{"report_id": "report-1", "scheduledSendTime": "1792576800000"}
	}
	for name, body := range map[string]map[string]any{
		"non array collection": {
			"success": true, "hasMore": false,
			"result": map[string]any{"report_list": "not-array"},
		},
		"non object item":    listBody("text"),
		"empty item":         listBody(map[string]any{}),
		"missing identity":   listBody(map[string]any{"scheduledSendTime": "1792576800000"}),
		"blank identity":     listBody(map[string]any{"report_id": "  ", "scheduledSendTime": "1792576800000"}),
		"duplicate identity": listBody(validItem(), validItem()),
		"missing send time":  listBody(map[string]any{"report_id": "report-1"}),
		"non string title": listBody(map[string]any{
			"report_id": "report-1", "scheduledSendTime": "1792576800000", "report_name": float64(7),
		}),
	} {
		if _, _, err := projectReportScheduledList(body); err == nil {
			t.Errorf("projection %s returned success", name)
		}
	}

	for name, item := range map[string]map[string]any{
		"missing":      {},
		"non text":     {"scheduledSendTime": float64(1792576800000)},
		"not int":      {"scheduledSendTime": "abc"},
		"non positive": {"scheduledSendTime": "0"},
	} {
		if _, err := reportScheduledSendTimeMillis(item, operation, 0); err == nil {
			t.Errorf("send time %s accepted", name)
		}
	}

	for name, body := range map[string]map[string]any{
		"missing echo": {"success": true, "cancelResult": "CANCELLED"},
		"blank echo":   {"success": true, "cancelResult": "CANCELLED", "reportId": "  "},
	} {
		if _, err := projectReportScheduledCancel(body, "report-1"); err == nil {
			t.Errorf("cancel %s returned success", name)
		}
	}

	for name, data := range map[string]map[string]any{
		"non bool hasMore":    {"hasMore": "yes"},
		"empty continuation":  {"hasMore": true},
		"missing cursor":      {"hasMore": true, "nextCursor": nil},
		"non int cursor":      {"hasMore": true, "nextCursor": "abc"},
		"fractional cursor":   {"hasMore": true, "nextCursor": 1.5},
		"non scalar cursor":   {"hasMore": true, "nextCursor": true},
		"conflicting cursors": {"hasMore": true, "nextCursor": float64(40), "cursor": float64(20)},
	} {
		count := 1
		if name == "empty continuation" {
			count = 0
		}
		if _, err := reportScheduledPageEvidence(data, nil, operation, count); err == nil {
			t.Errorf("page evidence %s returned success", name)
		}
	}
	page, err := reportScheduledPageEvidence(map[string]any{"hasMore": true, "nextCursor": " 40 "}, nil, operation, 1)
	if err != nil || page.next != "40" {
		t.Fatalf("string cursor page=(%#v,%v)", page, err)
	}
}

// TestCrossPlatformCoverageReportScheduledPaginationSymmetry 用与 shortcut 层
// scheduledPage/scheduledNextCursor 相同的 fixture 断言原子层分页契约对称：
// 嵌套 hasMore/cursor 优先、双处冲突拒绝、终止页不发布 next 但仍拒绝畸形
// cursor（CR N1）。
func TestCrossPlatformCoverageReportScheduledPaginationSymmetry(t *testing.T) {
	const operation = "report/get_scheduled_reports"
	for _, tc := range []struct {
		name      string
		data      map[string]any
		container map[string]any
		count     int
		wantErr   bool
		wantMore  bool
		wantNext  string
	}{
		{name: "nested terminal", data: map[string]any{}, container: map[string]any{"hasMore": false}, count: 0},
		{name: "nested continuation", data: map[string]any{}, container: map[string]any{"hasMore": true, "nextCursor": float64(40)}, count: 1, wantMore: true, wantNext: "40"},
		{name: "nested string cursor", data: map[string]any{}, container: map[string]any{"hasMore": true, "cursor": " 40 "}, count: 1, wantMore: true, wantNext: "40"},
		{name: "agreeing duplicate", data: map[string]any{"hasMore": true, "nextCursor": float64(40)}, container: map[string]any{"hasMore": true, "nextCursor": float64(40)}, count: 1, wantMore: true, wantNext: "40"},
		{name: "top cursor nested terminal", data: map[string]any{"nextCursor": float64(40)}, container: map[string]any{"hasMore": false}, count: 1},
		{name: "conflicting hasMore", data: map[string]any{"hasMore": true}, container: map[string]any{"hasMore": false}, count: 1, wantErr: true},
		{name: "unmarshalable top hasMore", data: map[string]any{"hasMore": make(chan int)}, container: map[string]any{"hasMore": false}, count: 1, wantErr: true},
		{name: "unmarshalable nested hasMore", data: map[string]any{"hasMore": true}, container: map[string]any{"hasMore": make(chan int)}, count: 1, wantErr: true},
		{name: "conflicting cross cursor", data: map[string]any{"hasMore": true, "nextCursor": float64(40)}, container: map[string]any{"cursor": float64(20)}, count: 1, wantErr: true},
		{name: "terminal malformed cursor", data: map[string]any{}, container: map[string]any{"hasMore": false, "nextCursor": "abc"}, count: 0, wantErr: true},
		{name: "terminal conflicting cursor", data: map[string]any{}, container: map[string]any{"hasMore": false, "nextCursor": float64(40), "cursor": float64(20)}, count: 0, wantErr: true},
		{name: "missing everywhere", data: map[string]any{}, container: map[string]any{}, count: 0, wantErr: true},
		{name: "empty continuation", data: map[string]any{}, container: map[string]any{"hasMore": true, "nextCursor": float64(40)}, count: 0, wantErr: true},
		{name: "non positive cursor", data: map[string]any{}, container: map[string]any{"hasMore": true, "nextCursor": float64(0)}, count: 1, wantErr: true},
	} {
		page, err := reportScheduledPageEvidence(tc.data, tc.container, operation, tc.count)
		if tc.wantErr {
			if err == nil {
				t.Errorf("symmetry %s returned success", tc.name)
			}
			continue
		}
		if err != nil || page.hasMore != tc.wantMore || page.next != tc.wantNext {
			t.Errorf("symmetry %s page=(%#v,%v) want more=%t next=%q", tc.name, page, err, tc.wantMore, tc.wantNext)
		}
	}

	if value, ok := reportScheduledCursorInteger(true); ok || value != 0 {
		t.Errorf("bool cursor accepted: (%d,%t)", value, ok)
	}
	if value, ok := reportScheduledCursorInteger(" 40 "); !ok || value != 40 {
		t.Errorf("string cursor rejected: (%d,%t)", value, ok)
	}
	if _, ok := reportScheduledCursorInteger("abc"); ok {
		t.Error("non-numeric string cursor accepted")
	}
	if _, ok := reportScheduledCursorInteger(1.5); ok {
		t.Error("fractional cursor accepted")
	}
	for _, tc := range []struct {
		raw  any
		want int64
		ok   bool
	}{
		{raw: 40, want: 40, ok: true},
		{raw: int64(40), want: 40, ok: true},
		{raw: json.Number("40"), want: 40, ok: true},
		{raw: json.Number("abc")},
		{raw: math.NaN()},
		{raw: math.Inf(1)},
		{raw: float64(1e19)},
		{raw: float64(-1e19)},
	} {
		value, ok := reportScheduledCursorInteger(tc.raw)
		if ok != tc.ok || (tc.ok && value != tc.want) {
			t.Errorf("cursor %#v => (%d,%t) want (%d,%t)", tc.raw, value, ok, tc.want, tc.ok)
		}
	}
}
