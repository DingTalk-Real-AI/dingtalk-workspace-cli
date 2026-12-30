// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/audit"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contractfinal"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/executor"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
)

func TestCrossPlatformCoverageDocEmbeddedSheetReadResultDeliveredInFullAndCompactSchema(t *testing.T) {
	root := NewRootCommand()
	leaf, _, err := root.Find([]string{"doc", "sheet", "read"})
	if err != nil {
		t.Fatal(err)
	}
	final, ok := contractfinal.RuntimeContractFinal(leaf)
	if !ok || final.Result == nil {
		t.Fatal("doc sheet read must declare a reviewed Contract.Result")
	}
	want, err := contract.NormalizeResultSpec(final.Result, "doc.embedded_sheet_read")
	if err != nil {
		t.Fatal(err)
	}
	for _, compact := range []bool{false, true} {
		args := []string{"--cli-path", "doc sheet read"}
		if compact {
			args = append(args, "--compact")
		}
		payload := executeShortcutSchemaQuery(t, args...)
		if got := schemaContractString(payload["canonical_path"]); got != "doc.embedded_sheet_read" {
			t.Fatalf("compact=%v canonical_path=%q", compact, got)
		}
		if payload["result"] == nil {
			t.Fatalf("compact=%v omitted reviewed Result", compact)
		}
		encoded, err := json.Marshal(payload["result"])
		if err != nil {
			t.Fatal(err)
		}
		var gotSpec contract.ResultSpec
		if err := json.Unmarshal(encoded, &gotSpec); err != nil {
			t.Fatal(err)
		}
		got, err := contract.NormalizeResultSpec(&gotSpec, "doc.embedded_sheet_read")
		if err != nil {
			t.Fatalf("compact=%v invalid result: %v", compact, err)
		}
		var gotSchema, wantSchema any
		if err := json.Unmarshal(got.DataSchema, &gotSchema); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(want.DataSchema, &wantSchema); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(gotSchema, wantSchema) || !reflect.DeepEqual(got.Outcomes, want.Outcomes) || !reflect.DeepEqual(got.SensitivePaths, want.SensitivePaths) {
			t.Fatalf("compact=%v lost or changed Result contract", compact)
		}
		if len(got.SensitivePaths) != 1 || got.SensitivePaths[0] != "cells" {
			t.Fatalf("compact=%v cells sensitive_paths missing: %#v", compact, got.SensitivePaths)
		}
	}
}

func TestCrossPlatformCoverageDocEmbeddedSheetReadErrorProjection(t *testing.T) {
	missing := &helpers.CLIError{
		Code:    helpers.CodeMissingParam,
		Message: "文档存在 2 个内嵌电子表格块，需用 --block-id 指定",
		Details: map[string]any{"candidates": []map[string]any{{"blockId": "B1", "workbookId": "W1"}}},
	}
	info := errorInfoFromExecutionError(missing)
	if info.Type != "validation" || info.ExitCode != 3 {
		t.Fatalf("INPUT_MISSING_PARAM projection = type %q exit %d, want validation/3", info.Type, info.ExitCode)
	}
	if info.UpstreamCode != helpers.CodeMissingParam || info.Details == nil {
		t.Fatalf("candidates/upstream code lost: %#v", info)
	}
	notFound := &helpers.CLIError{Code: helpers.CodeSheetNotFound, Message: "文档中没有内嵌电子表格块"}
	info = errorInfoFromExecutionError(notFound)
	if info.Type != "api" || info.ExitCode != 1 || info.UpstreamCode != helpers.CodeSheetNotFound {
		t.Fatalf("SHEET_NOT_FOUND projection = %#v, want api/1", info)
	}
}

type docSheetWireCaller struct {
	steps []string
	calls int
}

func (c *docSheetWireCaller) CallTool(_ context.Context, _, _ string, _ map[string]any) (*edition.ToolResult, error) {
	if c.calls >= len(c.steps) {
		return nil, fmt.Errorf("unexpected extra MCP call #%d", c.calls+1)
	}
	text := c.steps[c.calls]
	c.calls++
	return &edition.ToolResult{Content: []edition.ContentBlock{{Type: "text", Text: text}}}, nil
}

func (*docSheetWireCaller) Format() string { return "json" }
func (*docSheetWireCaller) DryRun() bool   { return false }
func (*docSheetWireCaller) Fields() string { return "" }
func (*docSheetWireCaller) JQ() string     { return "" }

func runDocSheetReadWireCLI(t *testing.T, steps []string, args ...string) (int, map[string]any) {
	t.Helper()
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	t.Setenv("DWS_DISABLE_KEYCHAIN", "1")
	t.Setenv("DO_NOT_TRACK", "1")
	t.Cleanup(CloseFileLogger)
	root := NewRootCommand()
	// root 构造会安装真实 deps，注入必须在其后（同 aitable wire 测试先例）。
	helpers.InitDepsForTest(t, &docSheetWireCaller{steps: steps})
	var buf bytes.Buffer
	root.SetOut(&buf)
	root.SetErr(&buf)
	root.SetArgs(append(append([]string{"doc", "sheet", "read"}, args...), "--format", "json"))
	cmd, err := root.ExecuteC()
	var code int
	if err != nil {
		// 与生产 root 出口同一路径：分类投影 + 失败信封发射。
		info := errorInfoFromExecutionError(err)
		code, err = output.EmitResult(cmd, output.FailureWithExitCode(info, apperrors.ExitCode(err)))
		if err != nil {
			t.Fatalf("emit failure: %v", err)
		}
	} else {
		var emitErr error
		code, _, emitErr = output.EmitStoredResult(cmd)
		if emitErr != nil {
			t.Fatalf("emit success: %v", emitErr)
		}
	}
	var envelope map[string]any
	if buf.Len() > 0 {
		if err := json.Unmarshal(buf.Bytes(), &envelope); err != nil {
			t.Fatalf("decode envelope %q: %v", buf.String(), err)
		}
	}
	return code, envelope
}

func TestCrossPlatformCoverageDocSheetReadEnvelopeAtCommandEntry(t *testing.T) {
	const sheetCard = `["card",{"cardType":"hetu","workbookId":"WB_NODE_1","metadata":{"type":"application/x-alidocs-plugin-zongheng"},"uuid":"BLOCK_SHEET_1"}]`
	const sheetCard2 = `["card",{"cardType":"hetu","workbookId":"WB_NODE_2","metadata":{"type":"application/x-alidocs-plugin-zongheng"},"uuid":"BLOCK_SHEET_2"}]`
	single := `{"hasMore":false,"blocks":[{"blockId":"BLOCK_SHEET_1","blockType":"card","index":0,"jsonml":` + jsonString(sheetCard) + `}]}`
	double := `{"hasMore":false,"blocks":[{"blockId":"BLOCK_SHEET_1","blockType":"card","index":0,"jsonml":` + jsonString(sheetCard) + `},{"blockId":"BLOCK_SHEET_2","blockType":"card","index":1,"jsonml":` + jsonString(sheetCard2) + `}]}`
	const sheets = `{"success":true,"sheets":[{"sheetId":"SHEET_1","name":"销量表"}]}`
	const cells = `{"cells":[[{"value":"月份"}]],"hasMore":false}`

	code, envelope := runDocSheetReadWireCLI(t, []string{double}, "--node", "DOC_1")
	if code != 3 {
		t.Fatalf("missing block-id exit = %d, want 3; envelope=%#v", code, envelope)
	}
	if envelope["ok"] != false || envelope["outcome"] != "failure" {
		t.Fatalf("failure envelope = %#v", envelope)
	}
	errInfo, _ := envelope["error"].(map[string]any)
	if errInfo["type"] != "validation" || errInfo["upstream_code"] != "INPUT_MISSING_PARAM" {
		t.Fatalf("error projection = %#v", errInfo)
	}
	details, _ := errInfo["details"].(map[string]any)
	candidates, _ := details["candidates"].([]any)
	if len(candidates) != 2 {
		t.Fatalf("candidates lost: %#v", errInfo)
	}

	code, envelope = runDocSheetReadWireCLI(t, []string{single, sheets, `{"cells":[[42]]}`}, "--node", "DOC_1")
	if code != 1 {
		t.Fatalf("malformed cells exit = %d, want 1", code)
	}
	errInfo, _ = envelope["error"].(map[string]any)
	if envelope["ok"] != false || errInfo["type"] != "api" || errInfo["upstream_code"] != "MCP_TOOL_ERROR" {
		t.Fatalf("malformed cells envelope = %#v", envelope)
	}

	code, envelope = runDocSheetReadWireCLI(t, []string{single, sheets, cells}, "--node", "DOC_1")
	if code != 0 || envelope["ok"] != true || envelope["outcome"] != "success" {
		t.Fatalf("success envelope = %#v code=%d", envelope, code)
	}
	data, _ := envelope["data"].(map[string]any)
	if data["workbookId"] != "WB_NODE_1" || data["cells"] == nil {
		t.Fatalf("success data = %#v", data)
	}

	// 顶层业务失败原始回包带单元格数据：共享解析层保留原文供编排消费，
	// 本命令边界必须收敛为受控文案，error.message 不得泄漏 cells。
	code, envelope = runDocSheetReadWireCLI(t, []string{single, sheets, `{"success":false,"cells":[[{"value":"secret-cell"}]]}`}, "--node", "DOC_1")
	if code != 1 || envelope["ok"] != false {
		t.Fatalf("top-level business failure envelope = %#v code=%d", envelope, code)
	}
	errInfo, _ = envelope["error"].(map[string]any)
	msg, _ := errInfo["message"].(string)
	if strings.Contains(msg, "secret-cell") {
		t.Fatalf("raw cell data leaked into error.message: %s", msg)
	}

	// 嵌套 FORBIDDEN：权限业务码收敛为 permission/退出码4。
	code, envelope = runDocSheetReadWireCLI(t, []string{single, sheets, `{"result":{"success":false,"errorCode":"FORBIDDEN","cells":[]}}`}, "--node", "DOC_1")
	if code != 4 {
		t.Fatalf("nested FORBIDDEN exit = %d, want 4", code)
	}
	errInfo, _ = envelope["error"].(map[string]any)
	if errInfo["type"] != "permission" {
		t.Fatalf("nested FORBIDDEN error type = %#v, want permission", errInfo)
	}
}

type docSheetPermissionRunner struct{ runtime *runtimeRunner }

func (r docSheetPermissionRunner) Run(ctx context.Context, inv executor.Invocation) (executor.Result, error) {
	return r.runtime.executeInvocation(ctx, "https://fixture.test", inv)
}

// This caller exercises the legacy CLIError projection, not the runtimeRunner.
type docSheetPermissionLegacyCaller struct {
	docSheetWireCaller
	call func(string, string, map[string]any) (*edition.ToolResult, error)
}

func (c *docSheetPermissionLegacyCaller) CallTool(_ context.Context, product, tool string, args map[string]any) (*edition.ToolResult, error) {
	return c.call(product, tool, args)
}

func TestCrossPlatformCoverageDocSheetRPCPermissionDelivery(t *testing.T) {
	const sheetCard = `["card",{"cardType":"hetu","workbookId":"WB_NODE_1","metadata":{"type":"application/x-alidocs-plugin-zongheng"},"uuid":"BLOCK_SHEET_1"}]`
	blocks := `{"hasMore":false,"blocks":[{"blockId":"BLOCK_SHEET_1","blockType":"card","index":0,"jsonml":` + jsonString(sheetCard) + `}]}`
	const sheets = `{"success":true,"sheets":[{"sheetId":"SHEET_1","name":"销量表"}]}`
	const forbidden = `{"success":false,"errorCode":"FORBIDDEN","errorMsg":"Sheet access denied"}`

	for _, rejectedTool := range []string{"get_all_sheets", "get_cell_infos"} {
		for _, delivery := range []string{"runner_is_error_false", "runner_is_error_true", "legacy_cli_error"} {
			t.Run(rejectedTool+"/"+delivery, func(t *testing.T) {
				t.Setenv("DWS_CONFIG_DIR", t.TempDir())
				t.Setenv("DWS_DISABLE_KEYCHAIN", "1")
				t.Setenv("DO_NOT_TRACK", "1")
				t.Cleanup(CloseFileLogger)
				args := []string{"doc", "sheet", "read", "--node", "DOC_1", "--format", "json"}
				testseam.Swap(t, &os.Args, append([]string{"dws"}, args...))
				wantCalls := []string{"list_document_blocks", "get_all_sheets"}
				if rejectedTool == "get_cell_infos" {
					wantCalls = append(wantCalls, "get_cell_infos")
				}
				var calls []string
				next := func(product, tool string, params map[string]any) string {
					t.Helper()
					if len(calls) >= len(wantCalls) || tool != wantCalls[len(calls)] {
						t.Fatalf("unexpected call %s after %v; want %v", tool, calls, wantCalls)
					}
					calls = append(calls, tool)
					wantProduct, wantNode := "sheet", "WB_NODE_1"
					if tool == "list_document_blocks" {
						wantProduct, wantNode = "doc", "DOC_1"
						if params["format"] != "jsonml" {
							t.Fatalf("document block request changed: %#v", params)
						}
					}
					if (product != "" && product != wantProduct) || params["nodeId"] != wantNode {
						t.Fatalf("changed read target: %s/%s %#v", product, tool, params)
					}
					if tool == "get_cell_infos" && params["sheetId"] != "SHEET_1" {
						t.Fatalf("changed sheet target: %#v", params)
					}
					if tool == rejectedTool {
						return forbidden
					}
					if tool == "list_document_blocks" {
						return blocks
					}
					return sheets
				}
				legacy := delivery == "legacy_cli_error"
				testseam.Swap(t, &runnerCallTool, func(_ *transport.Client, _ context.Context, endpoint, tool string, params map[string]any) (transport.ToolCallResult, error) {
					if legacy || endpoint != "https://fixture.test" {
						t.Fatalf("unexpected transport dispatch: legacy=%v endpoint=%q", legacy, endpoint)
					}
					body := next("", tool, params)
					wire, err := json.Marshal(map[string]any{
						"content": []any{map[string]any{"type": "text", "text": body}},
						"isError": tool == rejectedTool && delivery == "runner_is_error_true",
					})
					if err != nil {
						t.Fatal(err)
					}
					var result transport.ToolCallResult
					if err := json.Unmarshal(wire, &result); err != nil {
						t.Fatal(err)
					}
					return result, nil
				})
				root := NewRootCommand()
				var legacyErr *helpers.CLIError
				// Inject after root construction, which installs the production deps.
				if legacy {
					legacyErr = &helpers.CLIError{Code: helpers.CodeMCPToolError, ServerCode: "FORBIDDEN", Message: "Sheet access denied", Operation: "sheet/" + rejectedTool}
					caller := &docSheetPermissionLegacyCaller{call: func(product, tool string, params map[string]any) (*edition.ToolResult, error) {
						body := next(product, tool, params)
						if tool == rejectedTool {
							return nil, legacyErr
						}
						return &edition.ToolResult{Content: []edition.ContentBlock{{Type: "text", Text: body}}}, nil
					}}
					helpers.InitDepsForTest(t, caller)
				} else {
					flags := &GlobalFlags{Token: "fixture-only", Format: "json"}
					runner := docSheetPermissionRunner{&runtimeRunner{transport: transport.NewClient(nil), globalFlags: flags, auditSink: audit.NopSink{}}}
					helpers.InitDepsForTest(t, newToolCallerAdapter(runner, flags))
				}
				var buf bytes.Buffer
				root.SetOut(&buf)
				root.SetErr(&buf)
				root.SetArgs(args)
				cmd, execErr := root.ExecuteC()
				if execErr == nil || !reflect.DeepEqual(calls, wantCalls) {
					t.Fatalf("expected failed read with calls %v: err=%v calls=%v", wantCalls, execErr, calls)
				}
				if legacy && legacyErr.Code != helpers.CodeAuthPermission {
					t.Errorf("projectSheetRPCError did not reclassify legacy CLIError: %#v", legacyErr)
				}
				info := errorInfoFromExecutionError(execErr)
				status, emitErr := output.EmitResult(cmd, output.FailureWithExitCode(info, apperrors.ExitCode(execErr)))
				if emitErr != nil {
					t.Fatalf("emit failure: %v", emitErr)
				}
				var envelope map[string]any
				if err := json.Unmarshal(buf.Bytes(), &envelope); err != nil {
					t.Fatalf("decode envelope %q: %v", buf.String(), err)
				}
				t.Logf("execution error=%T; calls=%v; status=%d; envelope=%s", execErr, calls, status, buf.String())
				if info.Type != "permission" || info.ExitCode != 4 || apperrors.ExitCode(execErr) != 4 || status != 4 {
					t.Errorf("permission contract: type=%q projected exit=%d execution exit=%d emitted exit=%d, want permission/4", info.Type, info.ExitCode, apperrors.ExitCode(execErr), status)
				}
				failure, _ := envelope["error"].(map[string]any)
				if envelope["ok"] != false || envelope["outcome"] != "failure" || failure["type"] != "permission" || failure["exit_code"] != float64(4) {
					t.Errorf("expected unified permission/4 failure: %#v", envelope)
				}
				if info.UpstreamCode != "FORBIDDEN" || failure["upstream_code"] != "FORBIDDEN" {
					t.Errorf("FORBIDDEN upstream_code lost: info=%#v error=%#v", info, failure)
				}
				hint, _ := failure["hint"].(string)
				for _, guidance := range []string{"dws drive permission apply-info --node", "dws drive permission apply --node"} {
					if !strings.Contains(info.Hint, guidance) || !strings.Contains(hint, guidance) {
						t.Errorf("permission application guidance %q missing: info hint=%q wire hint=%q", guidance, info.Hint, hint)
					}
				}
			})
		}
	}
}

func TestCrossPlatformCoverageDocSheetRPCControlledFailureDelivery(t *testing.T) {
	const sheetCard = `["card",{"cardType":"hetu","workbookId":"WB_NODE_1","metadata":{"type":"application/x-alidocs-plugin-zongheng"},"uuid":"BLOCK_SHEET_1"}]`
	blocks := `{"hasMore":false,"blocks":[{"blockId":"BLOCK_SHEET_1","blockType":"card","jsonml":` + jsonString(sheetCard) + `}]}`
	for _, rejectedTool := range []string{"get_all_sheets", "get_cell_infos"} {
		for _, format := range []string{"json", "pretty"} {
			t.Run(rejectedTool+"/"+format, func(t *testing.T) {
				t.Setenv("DWS_CONFIG_DIR", t.TempDir())
				t.Setenv("DO_NOT_TRACK", "1")
				t.Cleanup(CloseFileLogger)
				calls := 0
				testseam.Swap(t, &runnerCallTool, func(_ *transport.Client, _ context.Context, _ string, tool string, _ map[string]any) (transport.ToolCallResult, error) {
					calls++
					body := `{"success":true,"sheets":[{"sheetId":"SHEET_1","name":"Sheet1"}]}`
					if tool == "list_document_blocks" {
						body = blocks
					} else if tool == rejectedTool {
						body = `{"success":false,"errorCode":"SERVICE_FAILURE","errorMsg":"secret-cell","logId":"safe-request-id","cells":[[{"value":"secret-cell"}]]}`
					}
					wire, err := json.Marshal(map[string]any{"content": []any{map[string]any{"type": "text", "text": body}}})
					if err != nil {
						t.Fatal(err)
					}
					var result transport.ToolCallResult
					if err := json.Unmarshal(wire, &result); err != nil {
						t.Fatal(err)
					}
					return result, nil
				})
				root := NewRootCommand()
				flags := &GlobalFlags{Token: "fixture-only", Format: format}
				runner := docSheetPermissionRunner{&runtimeRunner{transport: transport.NewClient(nil), globalFlags: flags, auditSink: audit.NopSink{}}}
				helpers.InitDepsForTest(t, newToolCallerAdapter(runner, flags))
				var buf bytes.Buffer
				root.SetOut(&buf)
				root.SetErr(&buf)
				root.SetArgs([]string{"doc", "sheet", "read", "--node", "DOC_1", "--format", format})
				cmd, err := root.ExecuteC()
				wantCalls := 2
				if rejectedTool == "get_cell_infos" {
					wantCalls = 3
				}
				if err == nil || calls != wantCalls {
					t.Fatalf("failed read: err=%v calls=%d want=%d", err, calls, wantCalls)
				}
				info := errorInfoFromExecutionError(err)
				if info.Type != "api" || info.UpstreamCode != "SERVICE_FAILURE" {
					t.Fatalf("safe diagnostics lost: %#v", info)
				}
				status, emitErr := output.EmitResult(cmd, output.FailureWithExitCode(info, apperrors.ExitCode(err)))
				if emitErr != nil || status != 1 || strings.Contains(buf.String(), "secret-cell") {
					t.Fatalf("failure output: status=%d err=%v output=%s", status, emitErr, buf.String())
				}
			})
		}
	}
}

func jsonString(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(b)
}
