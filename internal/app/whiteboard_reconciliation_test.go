// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut/whiteboard"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/spf13/cobra"
)

type whiteboardReconciliationCall struct {
	tool string
	args map[string]any
}

func TestCrossPlatformCoverageWhiteboardAtomicUnconfirmedFailureSurvivesRoot(t *testing.T) {
	for _, embedded := range []bool{false, true} {
		for _, body := range []string{"", `{"resultJson":"{"}`} {
			t.Run(fmt.Sprintf("embedded=%t/body=%q", embedded, body), func(t *testing.T) {
				t.Chdir(t.TempDir())
				path := filepath.Join(".", "source.json")
				if err := os.WriteFile(path, []byte(`{"source":{"schemaVersion":"1.0","catalogVersion":"dml-v1","nodes":[{"id":"n1","type":"group","x":10}]}}`), 0600); err != nil {
					t.Fatal(err)
				}
				args := []string{"whiteboard", "update", "--node", "node", "--source", path, "--yes", "--format", "json"}
				tool := "whiteboard/update_whiteboard_content"
				if embedded {
					tool = "whiteboard/update_whiteboard"
					args = append(args, "--part-id", "part")
				} else {
					args = append(args, "--expected-revision", "12", "--request-id", "stable-request")
				}
				testseam.Swap(t, &os.Args, append([]string{"dws"}, args...))
				root := NewRootCommand()
				caller := &whiteboardReconciliationCaller{responses: map[string][]whiteboardReconciliationResponse{tool: {{body: body}}}}
				helpers.InitDepsForTest(t, caller)
				var stdout, stderr bytes.Buffer
				root.SetOut(&stdout)
				root.SetErr(&stderr)
				root.SetArgs(args)
				err := root.Execute()
				if err == nil || stdout.Len() != 0 || len(caller.calls) != 1 || caller.calls[0].tool != tool {
					t.Fatalf("unconfirmed atomic write escaped root or replayed: err=%v out=%s calls=%#v", err, stdout.String(), caller.calls)
				}
				leaf, _, findErr := root.Find([]string{"whiteboard", "update"})
				if findErr != nil {
					t.Fatal(findErr)
				}
				code, emitErr := output.EmitResult(leaf, output.Failure(errorInfoFromExecutionError(err)))
				var envelope output.Envelope
				if emitErr != nil || code != 1 || json.Unmarshal(stdout.Bytes(), &envelope) != nil || envelope.OK || envelope.Outcome != output.OutcomeFailure || envelope.Data != nil || envelope.Error == nil {
					t.Fatalf("incorrect failure envelope: exit=%d err=%v out=%s", code, emitErr, stdout.String())
				}
				failure := envelope.Error
				if failure.Retryable || failure.ExecutionStarted == nil || !*failure.ExecutionStarted || failure.Stage != "response_validation" || failure.Details["nodeId"] != "node" || !strings.Contains(failure.Hint, "不要重发") {
					t.Fatalf("root lost no-replay recovery facts: %+v", failure)
				}
				if !embedded && failure.Details["requestId"] != "stable-request" || embedded && failure.Details["partId"] != "part" {
					t.Fatalf("root lost original request identity: %+v", failure)
				}
			})
		}
	}
}

type whiteboardReconciliationResponse struct {
	body string
	err  error
}

type whiteboardReconciliationCaller struct {
	responses map[string][]whiteboardReconciliationResponse
	calls     []whiteboardReconciliationCall
}

func (c *whiteboardReconciliationCaller) CallTool(_ context.Context, server, tool string, args map[string]any) (*edition.ToolResult, error) {
	key := server + "/" + tool
	c.calls = append(c.calls, whiteboardReconciliationCall{key, maps.Clone(args)})
	queue := c.responses[key]
	if len(queue) == 0 {
		return nil, fmt.Errorf("unexpected tool %s", key)
	}
	response := queue[0]
	c.responses[key] = queue[1:]
	if response.err != nil {
		return nil, response.err
	}
	return &edition.ToolResult{Content: []edition.ContentBlock{{Type: "text", Text: response.body}}}, nil
}

func (*whiteboardReconciliationCaller) Format() string { return "json" }
func (*whiteboardReconciliationCaller) DryRun() bool   { return false }
func (*whiteboardReconciliationCaller) Fields() string { return "" }
func (*whiteboardReconciliationCaller) JQ() string     { return "" }

func runWhiteboardReconciliationCommand(t *testing.T, caller *whiteboardReconciliationCaller, args ...string) (output.Envelope, int) {
	t.Helper()
	helpers.InitDepsForTest(t, caller)
	root := &cobra.Command{Use: "dws", SilenceErrors: true, SilenceUsage: true}
	root.PersistentFlags().Bool("yes", false, "")
	root.PersistentFlags().String("format", "json", "")
	ctx, _ := output.WithResultStore(context.Background())
	root.SetContext(ctx)
	var stdout bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(io.Discard)
	group := &cobra.Command{Use: "whiteboard"}
	leaf := corecmd.New(shortcut.FromShortcut(whiteboard.Update))
	group.AddCommand(leaf)
	root.AddCommand(group)
	root.SetArgs(append([]string{"whiteboard", "+update"}, args...))
	var code int
	if err := corecmd.ExecuteForTest(root); err != nil {
		var emitErr error
		code, emitErr = output.EmitResult(leaf, output.Failure(errorInfoFromExecutionError(err)))
		if emitErr != nil {
			t.Fatalf("emit failure: %v", emitErr)
		}
	} else {
		var emitted bool
		var emitErr error
		code, emitted, emitErr = output.EmitStoredResult(leaf)
		if emitErr != nil || !emitted {
			t.Fatalf("emit stored result: emitted=%t err=%v", emitted, emitErr)
		}
	}
	var envelope output.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
		t.Fatalf("decode command output %q: %v", stdout.String(), err)
	}
	return envelope, code
}

func TestCrossPlatformCoverageWhiteboardSchemaCacheEdition(t *testing.T) {
	t.Setenv("DWS_AGENT_PRODUCT", "")
	standard := schemaCacheEdition()
	for _, product := range []string{"other", "QwenWork", "bad product", "qwenwork", " qwenwork\t"} {
		t.Setenv("DWS_AGENT_PRODUCT", product)
		direct := strings.TrimSpace(product) == "qwenwork"
		if (schemaCacheEdition() != standard) != direct {
			t.Errorf("wrong schema cache namespace for product %q", product)
		}
	}
}

func TestCrossPlatformCoverageWhiteboardQwenworkContractAndExecution(t *testing.T) {
	if os.Getenv("DWS_AGENT_PRODUCT") != "qwenwork" {
		child := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.count=1")
		child.Env = append(os.Environ(), "DWS_AGENT_PRODUCT=qwenwork")
		if result, err := child.CombinedOutput(); err != nil {
			t.Fatalf("qwenwork CLI: %v\n%s", err, result)
		}
		return
	}
	for _, path := range []string{"whiteboard create-with-content", "whiteboard update", "whiteboard +update", "whiteboard +insert-image", "whiteboard render", "whiteboard template personal save"} {
		want := "not_required"
		if path == "whiteboard render" || path == "whiteboard template personal save" {
			want = "user_required"
		}
		for _, flags := range [][]string{nil, {"--compact"}} {
			payload := executeShortcutSchemaQuery(t, append([]string{"--cli-path", path}, flags...)...)
			if payload["confirmation"] != want || payload["effect"] != "write" {
				t.Fatalf("%s %v: effect=%v confirmation=%v", path, flags, payload["effect"], payload["confirmation"])
			}
			if want == "not_required" && !strings.Contains(schemaContractString(payload["description"]), "千问办公") {
				t.Errorf("%s missing direct workflow: %v", path, payload["description"])
			}
		}
	}
	checkStandaloneWhiteboardReconciliation(t, false)
}

func TestCrossPlatformCoverageWhiteboardCommittedFailureSurvivesUnifiedOutput(t *testing.T) {
	const source = `{"source":{"schemaVersion":"1.0","catalogVersion":"dml-v1","nodes":[{"id":"n1","type":"group","x":40}]}}`
	caller := &whiteboardReconciliationCaller{responses: map[string][]whiteboardReconciliationResponse{
		"whiteboard/update_whiteboard": {{
			body: `{"success":true,"nodeId":"doc","partId":"part","message":"completed","resultJson":{"mode":"append","createdNodeIds":["real-1"],"idMap":{"n1":"real-1"},"deletedNodeCount":0}}`,
		}},
		"whiteboard/read_whiteboard_content": {{
			body: `{"success":true,"resultJson":{"schemaVersion":"1.0","catalogVersion":"dml-v1","pages":[{"id":"page-1","nodes":[{"id":"real-1","type":"group","x":41}]}]},"resultSummary":{"nodeCount":1,"pageCount":1,"readOnlyNodeCount":0,"unknownNodeCount":0,"resultBytes":1,"resultSha256":"digest"}}`,
		}},
	}}
	envelope, code := runWhiteboardReconciliationCommand(t, caller, "--yes", "--node", "doc", "--part-id", "part", "--source", source)
	if code != 1 || envelope.OK || envelope.Outcome != output.OutcomeFailure || envelope.Data != nil || envelope.Error == nil {
		t.Fatalf("incorrect failure envelope (exit %d): %+v", code, envelope)
	}
	failure := envelope.Error
	if failure.Subtype != "readback_field_mismatch" || failure.Retryable || failure.ExecutionStarted == nil || !*failure.ExecutionStarted || !strings.Contains(failure.Hint, "停止重提并只读对账") {
		t.Fatalf("lost no-replay contract: %+v", failure)
	}
	wantDetails := map[string]any{
		"nodeId": "doc", "partId": "part", "mode": "append", "commitState": "committed", "verified": false,
		"receipt": map[string]any{"message": "completed", "createdNodeIds": []any{"real-1"},
			"idMap": map[string]any{"n1": "real-1"}, "deletedNodeCount": float64(0)},
	}
	if !reflect.DeepEqual(failure.Details, wantDetails) {
		t.Fatalf("wire lost receipt or emitted a snapshot: %+v", failure.Details)
	}
	wantCalls := []whiteboardReconciliationCall{
		{"whiteboard/update_whiteboard", map[string]any{
			"nodeId": "doc", "partId": "part", "mode": "append", "nodes": `[{"id":"n1","type":"group","x":40}]`,
		}},
		{"whiteboard/read_whiteboard_content", map[string]any{"nodeId": "doc", "partId": "part"}},
	}
	if !reflect.DeepEqual(caller.calls, wantCalls) {
		t.Fatalf("MCP calls = %#v, want %#v", caller.calls, wantCalls)
	}
}

func TestCrossPlatformCoverageWhiteboardNoReceiptRemainsUnconfirmedInUnifiedOutput(t *testing.T) {
	const source = `{"source":{"schemaVersion":"1.0","catalogVersion":"dml-v1","nodes":[{"id":"n1","type":"text"}]}}`
	const writeTool = "whiteboard/update_whiteboard"
	caller := &whiteboardReconciliationCaller{responses: map[string][]whiteboardReconciliationResponse{
		writeTool: {{body: `{"success":true,"nodeId":"doc","partId":"part"}`}},
	}}
	envelope, code := runWhiteboardReconciliationCommand(t, caller, "--yes", "--node", "doc", "--part-id", "part", "--source", source)
	failure := envelope.Error
	if code != 1 || envelope.OK || envelope.Outcome != output.OutcomeFailure || envelope.Data != nil || failure == nil ||
		failure.Subtype != "missing_terminal_receipt" || failure.Details["commitState"] != nil ||
		failure.Details["receipt"] != nil || failure.Retryable || !strings.Contains(failure.Message, "远端效果未知") {
		t.Fatalf("incorrect unconfirmed result: exit = %d, envelope = %+v, error = %+v", code, envelope, failure)
	}
	wantCalls := []whiteboardReconciliationCall{
		{writeTool, map[string]any{"nodeId": "doc", "partId": "part", "mode": "append", "nodes": `[{"id":"n1","type":"text"}]`}},
	}
	if !reflect.DeepEqual(caller.calls, wantCalls) {
		t.Fatalf("MCP calls = %#v, want %#v", caller.calls, wantCalls)
	}
}

func TestCrossPlatformCoverageWhiteboardStandaloneCommittedCommandCompatibility(t *testing.T) {
	checkStandaloneWhiteboardReconciliation(t, true)
}

func TestCrossPlatformCoverageWhiteboardUnavailableUnifiedOutput(t *testing.T) {
	const source = `{"source":{"schemaVersion":"1.0","catalogVersion":"dml-v1","nodes":[{"id":"n1","type":"text"}]}}`
	const writeTool = "whiteboard/update_whiteboard"
	const readTool = "whiteboard/read_whiteboard_content"
	for _, serverCode := range []string{"STATE_PROVIDER_UNAVAILABLE", "WHITEBOARD_RECOVERY_UNAVAILABLE"} {
		t.Run(serverCode, func(t *testing.T) {
			upstream := newServerFailureAPIError("Try again later", "business_error", "Check parameters", "whiteboard", "update_whiteboard",
				apperrors.ServerDiagnostics{ServerErrorCode: serverCode, TraceID: "trace-1"})
			caller := &whiteboardReconciliationCaller{responses: map[string][]whiteboardReconciliationResponse{
				writeTool: {{err: upstream}},
				readTool:  {{body: `{"success":true,"resultJson":"{\"pages\":[{\"nodes\":[]}]}"}`}},
			}}
			envelope, code := runWhiteboardReconciliationCommand(t, caller, "--yes", "--node", "doc", "--part-id", "part", "--source", source)
			failure := envelope.Error
			if code != 1 || envelope.OK || envelope.Data != nil || failure == nil || failure.Retryable || failure.UpstreamCode != serverCode || failure.TraceID != "trace-1" || !strings.Contains(failure.Hint, "不要自动重发") {
				t.Fatalf("incorrect failure envelope: exit=%d, %+v", code, failure)
			}
			want := map[string]any{"status": "observed", "page_count": float64(1), "node_count": float64(0)}
			if !reflect.DeepEqual(failure.Details["whiteboard_readback"], want) || failure.Details["commitState"] != nil || len(caller.calls) != 2 || caller.calls[0].tool != writeTool || caller.calls[1].tool != readTool {
				t.Fatalf("readback or call sequence: %+v, %#v", failure, caller.calls)
			}
		})
	}
}

func checkStandaloneWhiteboardReconciliation(t *testing.T, confirmed bool) {
	t.Helper()
	const (
		writeTool = "whiteboard/update_whiteboard_content"
		readTool  = "whiteboard/get_whiteboard_detail"
	)
	for _, test := range []struct {
		name              string
		overwrite         bool
		legacyReceipt     bool
		committedRevision int64
		readRevision      any
		readNode          string
		readSummary       map[string]any
		readErr           error
		exactRead         *standaloneWhiteboardReconciliationRead
		wantReason        string
		wantUpstreamCode  string
		wantCode          int
	}{
		{name: "append/same revision", readRevision: 13},
		{name: "append/same revision with wrong node ID", readRevision: 13, readNode: "other", wantReason: "readback_identity_mismatch", wantCode: 1},
		{name: "append/latest advanced reads committed version", readRevision: 14, exactRead: &standaloneWhiteboardReconciliationRead{revision: 13}},
		{name: "append/latest advanced with whole board summaries", readRevision: 14,
			readSummary: map[string]any{"pageCount": 2, "nodeCount": 4},
			exactRead: &standaloneWhiteboardReconciliationRead{revision: 13, summary: map[string]any{
				"pageCount": 2, "nodeCount": 3, "readOnlyNodeCount": 2, "unknownNodeCount": 2,
			}}},
		{name: "append/latest summary declares no pages", readRevision: 14, readSummary: map[string]any{"pageCount": 0}, wantReason: "summary_count_mismatch", wantCode: 1},
		{name: "append/latest summary undercounts visible nodes", readRevision: 14, readSummary: map[string]any{"pageCount": 2, "nodeCount": 0}, wantReason: "summary_count_mismatch", wantCode: 1},
		{name: "append/single page summary has extra nodes", readRevision: 13, readSummary: map[string]any{"nodeCount": 2}, wantReason: "summary_count_mismatch", wantCode: 1},
		{name: "append/exact read summary has a malformed node count", readRevision: 14,
			exactRead:  &standaloneWhiteboardReconciliationRead{revision: 13, summary: map[string]any{"pageCount": 2, "nodeCount": "invalid"}},
			wantReason: "summary_count_mismatch", wantCode: 1},
		{name: "append/exact read summary has too many read only nodes", readRevision: 14,
			exactRead:  &standaloneWhiteboardReconciliationRead{revision: 13, summary: map[string]any{"pageCount": 2, "nodeCount": 3, "readOnlyNodeCount": 4}},
			wantReason: "malformed_read_only_count", wantCode: 1},
		{name: "append/latest behind receipt", readRevision: 12, wantReason: "readback_revision_mismatch", wantCode: 1},
		{name: "append/largest supported revision", committedRevision: math.MaxInt32, readRevision: int64(math.MaxInt32) + 1, exactRead: &standaloneWhiteboardReconciliationRead{revision: math.MaxInt32}},
		{name: "append/out-of-range receipt", committedRevision: int64(math.MaxInt32) + 1, readRevision: int64(math.MaxInt32) + 2, wantReason: "readback_revision_mismatch", wantCode: 1},
		{name: "append/read unavailable", readErr: apperrors.NewAPI("read unavailable", apperrors.WithReason("read_unavailable"), apperrors.WithRetryable(true), apperrors.WithRetryAfterSeconds(5)), wantReason: "read_unavailable", wantCode: 1},
		{name: "append/read permission denied", readErr: apperrors.NewAuth("read forbidden", apperrors.WithReason("http_403")), wantReason: "http_403", wantCode: apperrors.ExitCodeAuth},
		{name: "append/legacy receipt at committed revision", legacyReceipt: true, readRevision: 13},
		{name: "append/legacy receipt with exact read", legacyReceipt: true, readRevision: 14, exactRead: &standaloneWhiteboardReconciliationRead{revision: 13}},
		{name: "append/legacy receipt and latest-only service", legacyReceipt: true, readRevision: 14, exactRead: &standaloneWhiteboardReconciliationRead{revision: 14}, wantReason: "readback_revision_mismatch", wantCode: 1},
		{name: "append/legacy read without revision", legacyReceipt: true, wantReason: "invalid_revision", wantCode: 1},
		{name: "append/legacy service rejects revision", readRevision: 14, exactRead: &standaloneWhiteboardReconciliationRead{
			body: `{"success":false,"errorCode":"invalidRequest.inputArgs.invalid","errorMsg":"unsupported revision"}`,
		}, wantReason: "readback_failed", wantUpstreamCode: "invalidRequest.inputArgs.invalid", wantCode: 1},
		{name: "append/exact read returned older revision", readRevision: 14, exactRead: &standaloneWhiteboardReconciliationRead{revision: 12}, wantReason: "readback_revision_mismatch", wantCode: 1},
		{name: "append/exact read returned wrong board", readRevision: 14, exactRead: &standaloneWhiteboardReconciliationRead{revision: 13, boardID: "other"}, wantReason: "query_target_mismatch", wantCode: 1},
		{name: "append/exact read returned wrong page", readRevision: 14, exactRead: &standaloneWhiteboardReconciliationRead{revision: 13, pageID: "other"}, wantReason: "query_page_mismatch", wantCode: 1},
		{name: "append/exact read returned wrong page with whole board summary", readRevision: 14,
			exactRead:  &standaloneWhiteboardReconciliationRead{revision: 13, pageID: "other", summary: map[string]any{"pageCount": 2, "nodeCount": 3}},
			wantReason: "query_page_mismatch", wantCode: 1},
		{name: "append/exact read reported missing page", readRevision: 14, exactRead: &standaloneWhiteboardReconciliationRead{
			body: `{"success":false,"errorCode":"SCHEMA_INVALID","errorMsg":"target page missing"}`,
		}, wantReason: "readback_failed", wantUpstreamCode: "SCHEMA_INVALID", wantCode: 1},
		{name: "append/exact read returned wrong node ID", readRevision: 14, exactRead: &standaloneWhiteboardReconciliationRead{revision: 13, nodeID: "other"}, wantReason: "readback_identity_mismatch", wantCode: 1},
		{name: "append/exact read unavailable", readRevision: 14, exactRead: &standaloneWhiteboardReconciliationRead{
			err: apperrors.NewAPI("history unavailable", apperrors.WithReason("read_unavailable"), apperrors.WithRetryable(true), apperrors.WithRetryAfterSeconds(5)),
		}, wantReason: "read_unavailable", wantCode: 1},
		{name: "overwrite/same revision", overwrite: true, readRevision: 13},
		{name: "overwrite/retains strict summary validation", overwrite: true, readRevision: 13,
			readSummary: map[string]any{"pageCount": 2, "nodeCount": 3}, wantReason: "summary_count_mismatch", wantCode: 1},
		{name: "overwrite/latest advanced reads committed version", overwrite: true, readRevision: 14, exactRead: &standaloneWhiteboardReconciliationRead{revision: 13}},
		{name: "overwrite/legacy receipt exact read", overwrite: true, legacyReceipt: true, readRevision: 14, exactRead: &standaloneWhiteboardReconciliationRead{revision: 13}},
		{name: "overwrite/ignores requested revision", overwrite: true, readRevision: 14, exactRead: &standaloneWhiteboardReconciliationRead{revision: 14}, wantReason: "readback_revision_mismatch", wantCode: 1},
		{name: "overwrite/exact read wrong page", overwrite: true, readRevision: 14, exactRead: &standaloneWhiteboardReconciliationRead{revision: 13, pageID: "other"}, wantReason: "query_page_mismatch", wantCode: 1},
		{name: "overwrite/exact read retains strict summary", overwrite: true, readRevision: 14, exactRead: &standaloneWhiteboardReconciliationRead{revision: 13, summary: map[string]any{"pageCount": 2, "nodeCount": 3}}, wantReason: "summary_count_mismatch", wantCode: 1},
		{name: "overwrite/exact read unavailable", overwrite: true, readRevision: 14, exactRead: &standaloneWhiteboardReconciliationRead{err: apperrors.NewAPI("history unavailable", apperrors.WithReason("read_unavailable"), apperrors.WithRetryable(true))}, wantReason: "read_unavailable", wantCode: 1},
		{name: "overwrite/out-of-range receipt", overwrite: true, committedRevision: int64(math.MaxInt32) + 1, readRevision: int64(math.MaxInt32) + 2, wantReason: "readback_revision_mismatch", wantCode: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			mode, deleted := "append", 0
			if test.overwrite {
				mode, deleted = "overwrite", 2
			}
			source := fmt.Sprintf(`{"overwrite":%t,"source":{"schemaVersion":"1.0","catalogVersion":"dml-v1","nodes":[{"id":"n1","type":"text"}]}}`, test.overwrite)
			args := []string{"--node", "board", "--expected-revision", "12", "--request-id", "req-1", "--source", source}
			if confirmed {
				args = append(args, "--yes")
			}
			writeArgs := map[string]any{
				"nodeId": "board", "mode": mode, "expectedRevision": 12, "requestId": "req-1", "nodes": `[{"id":"n1","type":"text"}]`,
			}
			if test.overwrite {
				args = append(args, "--page-id", "page-1")
				writeArgs["pageId"] = "page-1"
			}

			committedRevision := test.committedRevision
			if committedRevision == 0 {
				committedRevision = 13
			}
			wantReceipt := map[string]any{
				"requestId": "req-1", "pageId": "page-1", "previousRevision": float64(12), "committedRevision": float64(committedRevision),
				"message": "completed", "idMap": map[string]any{"n1": "real-1"}, "createdNodeIds": []any{"real-1"},
				"deletedNodeCount": float64(deleted), "idempotentReplay": false,
			}
			writeResponse := maps.Clone(wantReceipt)
			writeResponse["success"], writeResponse["nodeId"], writeResponse["mode"] = true, "board", mode
			if test.legacyReceipt {
				delete(writeResponse, "requestId")
				delete(writeResponse, "idMap")
			}
			latest := standaloneWhiteboardReconciliationRead{
				revision: test.readRevision, nodeID: test.readNode, summary: test.readSummary, err: test.readErr,
			}
			readResponses := []whiteboardReconciliationResponse{latest.response(t, "latest-digest")}
			wantCalls := []whiteboardReconciliationCall{
				{writeTool, writeArgs},
				{readTool, map[string]any{"nodeId": "board", "view": "page", "pageId": "page-1"}},
			}
			wantDigest := "latest-digest"
			if test.exactRead != nil {
				wantDigest = "exact-digest"
				readResponses = append(readResponses, test.exactRead.response(t, wantDigest))
				wantCalls = append(wantCalls, whiteboardReconciliationCall{readTool, map[string]any{
					"nodeId": "board", "view": "page", "pageId": "page-1", "revision": int(committedRevision),
				}})
			}
			caller := &whiteboardReconciliationCaller{responses: map[string][]whiteboardReconciliationResponse{
				writeTool: {{body: whiteboardReconciliationJSON(t, writeResponse)}},
				readTool:  readResponses,
			}}
			envelope, code := runWhiteboardReconciliationCommand(t, caller, args...)
			if !reflect.DeepEqual(caller.calls, wantCalls) {
				t.Fatalf("MCP calls = %#v, want %#v", caller.calls, wantCalls)
			}
			if code != test.wantCode {
				t.Fatalf("exit = %d, want %d, envelope = %+v, error = %+v", code, test.wantCode, envelope, envelope.Error)
			}
			if test.wantReason == "" {
				data, ok := envelope.Data.(map[string]any)
				if !envelope.OK || envelope.Outcome != output.OutcomeSuccess || envelope.Error != nil || !ok ||
					data["verified"] != true || data["verifiedNodeCount"] != float64(1) ||
					data["mode"] != mode || data["committedRevision"] != float64(committedRevision) || !reflect.DeepEqual(data["receipt"], wantReceipt) {
					t.Fatalf("incorrect success envelope: %+v", envelope)
				}
				if summary, ok := data["summary"].(map[string]any); !ok || summary["resultSha256"] != wantDigest {
					t.Fatalf("success summary = %#v, want verification digest %q", data["summary"], wantDigest)
				}
				return
			}
			failure := envelope.Error
			if envelope.OK || envelope.Outcome != output.OutcomeFailure || envelope.Data != nil || failure == nil ||
				failure.Subtype != test.wantReason || failure.ExecutionStarted == nil || !*failure.ExecutionStarted ||
				failure.Retryable || failure.RetryAfterSeconds != nil || !strings.Contains(failure.Hint, "只读对账") {
				t.Fatalf("incorrect reconciliation failure: envelope = %+v, error = %+v", envelope, failure)
			}
			if test.wantUpstreamCode != "" && failure.UpstreamCode != test.wantUpstreamCode {
				t.Fatalf("upstream error code = %v, want %q", failure.UpstreamCode, test.wantUpstreamCode)
			}
			wantDetails := map[string]any{
				"nodeId": "board", "pageId": "page-1", "mode": mode, "requestId": "req-1",
				"previousRevision": float64(12), "committedRevision": float64(committedRevision), "commitState": "committed",
				"verified": false, "receipt": wantReceipt,
			}
			if !reflect.DeepEqual(failure.Details, wantDetails) {
				t.Fatalf("failure details = %#v, want %#v", failure.Details, wantDetails)
			}
		})
	}
}

type standaloneWhiteboardReconciliationRead struct {
	revision any
	boardID  string
	pageID   string
	nodeID   string
	summary  map[string]any
	body     string
	err      error
}

func (read standaloneWhiteboardReconciliationRead) response(t *testing.T, digest string) whiteboardReconciliationResponse {
	t.Helper()
	if read.body != "" || read.err != nil {
		return whiteboardReconciliationResponse{body: read.body, err: read.err}
	}
	if read.boardID == "" {
		read.boardID = "board"
	}
	if read.pageID == "" {
		read.pageID = "page-1"
	}
	if read.nodeID == "" {
		read.nodeID = "real-1"
	}
	page := map[string]any{"id": read.pageID, "nodes": []any{map[string]any{"id": read.nodeID, "type": "text"}}}
	summary := map[string]any{
		"nodeCount": 1, "pageCount": 1, "readOnlyNodeCount": 0, "unknownNodeCount": 0, "resultBytes": 1, "resultSha256": digest,
	}
	maps.Copy(summary, read.summary)
	response := map[string]any{
		"success": true, "nodeId": read.boardID, "view": "page",
		"resultJson": whiteboardReconciliationJSON(t, map[string]any{
			"schemaVersion": "1.0", "catalogVersion": "dml-v1", "pages": []any{page},
		}),
		"resultSummary": summary,
	}
	if read.revision != nil {
		response["revision"] = read.revision
	}
	return whiteboardReconciliationResponse{body: whiteboardReconciliationJSON(t, response)}
}

func whiteboardReconciliationJSON(t *testing.T, value map[string]any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}
