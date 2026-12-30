package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/publishedmcp"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

const learningSetID = "cs_01M4YPWVQ5W42KHMCS9DT1H3CA"
const learningDatasetID = "24abed33-bfe8-4e0a-b3ea-4ff63767d493"

type learningCall struct {
	tool string
	args map[string]any
}

// Execute the production Context tree, substituting only the remote boundary.
func executeLearning(t *testing.T, argv []string, response map[string]any, remoteErr error, dryRun bool) (map[string]any, []learningCall, error) {
	t.Helper()
	return executeLearningForSpace(t, learningSetID, argv, response, remoteErr, dryRun)
}

func executeLearningForSpace(t *testing.T, spaceID string, argv []string, response map[string]any, remoteErr error, dryRun bool) (map[string]any, []learningCall, error) {
	t.Helper()
	calls := []learningCall{}
	runtime := &contextRuntime{flags: &GlobalFlags{DryRun: dryRun}}
	runtime.sessionFn = func(_ context.Context, mcpID string, scope []string) (contextSession, error) {
		if dryRun {
			t.Fatal("dry-run resolved a remote session")
		}
		if mcpID != "10780" || !reflect.DeepEqual(scope, []string{spaceID}) {
			t.Fatalf("unexpected MCP/authorization scope: %s %v", mcpID, scope)
		}
		return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
			calls = append(calls, learningCall{tool, args})
			if remoteErr != nil {
				return transport.ToolCallResult{}, remoteErr
			}
			return contextTestResult(t, response), nil
		}}, nil
	}
	env, err := runLearningTree(t, runtime, argv)
	return env, calls, err
}

func TestCrossPlatformCoverageContextDatasetReads(t *testing.T) {
	item := map[string]any{"itemId": "item-a", "processingStatus": "COMPLETED"}
	source := map[string]any{"sourceScopeId": "source-a", "sourceName": "test.md"}
	for _, tc := range []struct {
		name     string
		argv     []string
		tool     string
		request  map[string]any
		response map[string]any
		field    string
		want     any
	}{
		{"metadata without generation", []string{"stat"}, contextSetMetadataTool, map[string]any{},
			map[string]any{"contextSetId": learningDatasetID, "spaceType": "PERSONAL"}, "spaceType", "PERSONAL"},
		{"team metadata with remark", []string{"stat", "--view", "metadata"}, contextSetMetadataTool, map[string]any{},
			map[string]any{"contextSetId": learningDatasetID, "spaceType": "TEAM", "ext": map[string]any{"remark": "空间说明"}}, "description", "空间说明"},
		{"metadata with empty remark", []string{"stat"}, contextSetMetadataTool, map[string]any{},
			map[string]any{"contextSetId": learningDatasetID, "ext": map[string]any{"remark": ""}}, "description", ""},
		{"metadata with explicit description", []string{"stat"}, contextSetMetadataTool, map[string]any{},
			map[string]any{"contextSetId": learningDatasetID, "description": "", "ext": map[string]any{"remark": "old"}}, "description", ""},
		{"metadata with non-string remark", []string{"stat"}, contextSetMetadataTool, map[string]any{},
			map[string]any{"contextSetId": learningDatasetID, "ext": map[string]any{"remark": false}}, "description", nil},
		{"runtime without pagination", []string{"stat", "--view", "runtime"}, "context_set_runtime_get", map[string]any{"pageSize": 20},
			map[string]any{"contextSetId": learningDatasetID, "algorithms": []any{}, "wikis": []any{}}, "wikis", []any{}},
		{"items without source", []string{"item", "ls"}, "context_item_list", map[string]any{"pageSize": 20},
			map[string]any{"items": []any{item}}, "items", []any{item}},
		{"item detail without source", []string{"item", "stat", "--item-id", "item-a"}, "context_item_get", map[string]any{"itemId": "item-a"},
			item, "itemId", "item-a"},
		{"source list with Dataset tool", []string{"source", "ls"}, contextPersonalSourceGetTool, map[string]any{"pageSize": contextPageSize},
			map[string]any{"contextSetId": learningDatasetID, "sources": []any{source}, "sourceHasMore": false}, "complete", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.request["contextSetId"] = learningDatasetID
			argv := append(tc.argv, "--context-set", learningDatasetID)
			env, calls, err := executeLearningForSpace(t, learningDatasetID, argv, tc.response, nil, false)
			if err != nil || len(calls) != 1 || calls[0].tool != tc.tool || !reflect.DeepEqual(calls[0].args, tc.request) {
				t.Fatalf("unexpected MCP call: %v, %v", calls, err)
			}
			data := env["data"].(map[string]any)
			if !reflect.DeepEqual(data[tc.field], tc.want) {
				t.Fatalf("got %v, want %s=%v", data, tc.field, tc.want)
			}
		})
	}
}

func TestCrossPlatformCoverageContextDatasetStatRejectsInvalidReceipts(t *testing.T) {
	for _, tc := range []struct {
		name     string
		argv     []string
		response map[string]any
	}{
		{"metadata for another space", []string{"stat"}, map[string]any{"contextSetId": learningSetID}},
		{"metadata with invalid generation", []string{"stat"}, map[string]any{"contextSetId": learningDatasetID, "generation": -1}},
		{"runtime missing requested continuation", []string{"stat", "--view", "runtime", "--cursor", "next"},
			map[string]any{"contextSetId": learningDatasetID, "algorithms": []any{}, "wikis": []any{}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			argv := append(tc.argv, "--context-set", learningDatasetID)
			_, calls, err := executeLearningForSpace(t, learningDatasetID, argv, tc.response, nil, false)
			if err == nil || len(calls) != 1 {
				t.Fatalf("accepted invalid receipt: %v, %v", calls, err)
			}
		})
	}
}

func TestCrossPlatformCoverageContextLearningCursorIsOpaque(t *testing.T) {
	_, calls, err := executeLearning(t, []string{"stat", "--view", "runtime", "--context-set", learningSetID, "--cursor", " opaque-token "}, map[string]any{"runtimeHasMore": false}, nil, false)
	if err != nil || len(calls) != 1 || calls[0].args["cursor"] != " opaque-token " {
		t.Fatalf("opaque cursor was rewritten: calls=%v error=%v", calls, err)
	}
}

func runLearningTree(t *testing.T, runtime *contextRuntime, argv []string) (map[string]any, error) {
	t.Helper()
	cmd := newContextCommandWithRuntime(runtime)
	var stdout bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs(argv)
	leaf, err := corecmd.ExecuteCForTest(cmd)
	if err != nil {
		return nil, err
	}
	if _, _, err := output.EmitStoredResult(leaf); err != nil {
		t.Fatal(err)
	}
	var envelope map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
		t.Fatalf("invalid unified output: %v %s", err, stdout.String())
	}
	return envelope, nil
}

func TestCrossPlatformCoverageContextBatchLearningFromUploadReceipt(t *testing.T) {
	first := "f19e1c05-f454-480b-bf31-e50c344744d3"
	second := "2e93030d-de19-420b-8c41-753657a002b4"
	third := "816f885c-ee1b-4df9-9e8e-92078487021d"
	unrelated := "82812b11-c198-4319-8e00-87bd502e1b05"
	accepted := func(id string) contextFileBatchResult {
		return contextFileBatchResult{value: map[string]any{"operationId": "upload-" + id, "fileId": id, "phase": "SUCCEEDED"}}
	}
	rows := []contextFileBatchResult{accepted(first), accepted(second), accepted(third)}
	next, hint := contextFileBatchLearningCommand(learningDatasetID, rows)
	receipt, err := contextFileBatchOutput([]string{"a.md", "b.md", "c.md"}, rows, true, "", next, hint)
	if err != nil {
		t.Fatal(err)
	}
	data := receipt.Data().(map[string]any)
	if data["next_command"] != next || !strings.Contains(hint, "3/3") || len(data["items"].([]any)) != 3 {
		t.Fatalf("unexpected upload receipt: %v", data)
	}
	argv := strings.Fields(next)[2:]
	argv = argv[:len(argv)-2]
	for _, mode := range []string{"processing", "learned", "partial", "all queries fail"} {
		t.Run(mode, func(t *testing.T) {
			lookup := func(id string) (transport.ToolCallResult, error) {
				if id == unrelated || (id != first && id != second && id != third) {
					return transport.ToolCallResult{}, errors.New("unexpected ID: " + id)
				}
				if mode == "all queries fail" || (mode == "partial" && id == second) {
					return transport.ToolCallResult{}, apperrors.NewAPI("read denied", apperrors.WithReason("fixture_denied"))
				}
				if mode == "partial" && id == third {
					return contextTestResult(t, map[string]any{"itemId": unrelated, "processingStatus": "COMPLETED"}), nil
				}
				state := "COMPLETED"
				if mode == "processing" {
					state = "PROCESSING"
				} else if mode == "learned" && id == third {
					state = "FAILED"
				}
				return contextTestResult(t, map[string]any{"itemId": id, "processingStatus": state}), nil
			}
			runtime := &contextRuntime{flags: &GlobalFlags{}, sessionFn: func(_ context.Context, mcp string, scope []string) (contextSession, error) {
				if mcp != "10780" || !reflect.DeepEqual(scope, []string{learningDatasetID}) {
					t.Fatalf("unexpected session: %s %v", mcp, scope)
				}
				return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
					if tool != "context_item_get" || args["contextSetId"] != learningDatasetID || len(args) != 2 {
						t.Errorf("unexpected query: %s %v", tool, args)
					}
					return lookup(stringMapValue(args, "itemId"))
				}}, nil
			}}
			env, err := runLearningTree(t, runtime, argv)
			if mode == "all queries fail" {
				var typed *apperrors.Error
				if !errors.As(err, &typed) || len(typed.Details["failed"].([]output.PartialFailedEntry)) != 3 {
					t.Fatalf("all-failed query lost item errors: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			payload := env["data"].(map[string]any)
			if mode == "partial" {
				failed := payload["failed"].([]any)
				if env["outcome"] != "partial_failure" || len(failed) != 2 || failed[0].(map[string]any)["id"] != second || failed[1].(map[string]any)["id"] != third {
					t.Fatalf("batch query lost failed entries: %v", env)
				}
				return
			}
			items := payload["items"].([]any)
			if len(items) != 3 || env["outcome"] != "success" {
				t.Fatalf("unexpected batch result: %v", env)
			}
			for i, id := range []string{first, second, third} {
				item := items[i].(map[string]any)
				if item["itemId"] != id {
					t.Fatalf("item %d did not match receipt order: %v", i, items)
				}
				if mode == "processing" && item["processingStatus"] != "PROCESSING" ||
					mode == "learned" && i == 2 && item["processingStatus"] != "FAILED" {
					t.Fatalf("learning status was changed: %v", item)
				}
			}
		})
	}
}

func TestCrossPlatformCoverageContextBatchLearningValidation(t *testing.T) {
	for _, tc := range []struct {
		space, ids string
		isValid    bool
	}{
		{learningDatasetID, learningDatasetID, true},
		{learningSetID, learningDatasetID, false},
		{learningDatasetID, "upload-operation", false},
		{learningDatasetID, learningDatasetID + "," + learningDatasetID, false},
	} {
		argv := []string{"item", "status-batch", "--context-set", tc.space, "--item-ids", tc.ids}
		env, _, err := executeLearningForSpace(t, tc.space, argv, nil, nil, true)
		if tc.isValid && (err != nil || env["dry_run"] != true) || !tc.isValid && err == nil {
			t.Fatalf("unexpected dry-run result for %v: %v %v", argv, env, err)
		}
	}
}

func TestCrossPlatformCoverageContextBatchLearningPropagatesSessionAndResultErrors(t *testing.T) {
	denied := apperrors.NewAPI("fixture unavailable")
	runtime := &contextRuntime{flags: &GlobalFlags{}, sessionFn: func(context.Context, string, []string) (contextSession, error) {
		return contextSession{}, denied
	}}
	argv := []string{"item", "status-batch", "--context-set", learningDatasetID, "--item-ids", learningDatasetID}
	if _, err := runLearningTree(t, runtime, argv); !errors.Is(err, denied) {
		t.Fatalf("session error lost: %v", err)
	}

	// The result formatter must surface an invalid partial envelope.
	rows := []contextFileBatchResult{{value: map[string]any{"itemId": "first"}}, {err: denied}, {err: denied}}
	if _, err := contextItemStatusBatchOutput([]string{"first", "second", "second"}, rows); err == nil {
		t.Fatal("duplicate failed rows passed output validation")
	}
}

func TestCrossPlatformCoverageContextLearningCommandsAndSchema(t *testing.T) {
	for _, tc := range []struct{ path, canonical string }{
		{"ec stat", "ec.set_get"},
		{"ec item status", "ec.item_progress"},
		{"ec item ls", "ec.item_list"},
		{"ec item stat", "ec.item_get"},
		{"ec item status-batch", "ec.item_status_batch"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			root := newECTrialTestRoot()
			cmd, rest, err := root.Find(strings.Fields(tc.path))
			if err != nil || len(rest) != 0 || cmd == nil {
				t.Fatalf("command not registered: %s, remaining=%v err=%v", tc.path, rest, err)
			}
			if cmd.Flags().Lookup("space-type") != nil {
				t.Fatal("learning reads must use the space ID")
			}
			tool := schemaContractPayloadForBoundCanonicals(t, root, tc.canonical).Tools[tc.canonical]
			if tool["effect"] != "read" || tool["confirmation"] != "not_required" || tool["result"] == nil {
				t.Fatalf("read/result contract missing: %v", tool)
			}
			if tc.canonical == "ec.item_list" || tc.canonical == "ec.item_get" {
				flag := cmd.Flags().Lookup("source-id")
				parameters := schemaContractMap(tool["parameters"])
				if !strings.Contains(flag.Usage, "下级条目") ||
					!strings.Contains(flag.Usage, "单篇文档") ||
					parameters["source-id"]["description"] != flag.Usage {
					t.Fatalf("Help and Schema must agree on Dataset source filters: %q, %#v", flag.Usage, parameters["source-id"])
				}
			}
		})
	}
}

func TestCrossPlatformCoverageContextLearningRuntimeRetainsWindowAndContinuation(t *testing.T) {
	response := map[string]any{"contextSetId": learningSetID, "runtimeScope": "SOURCE_PAGE", "runtimeHasMore": true, "runtimeNextCursor": "next", "sources": []any{}, "algorithms": []any{map[string]any{"status": "RUNNING"}}}
	env, calls, err := executeLearning(t, []string{"stat", "--view", "runtime", "--context-set", learningSetID, "--cursor", "previous", "--page-size", "7"}, response, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"contextSetId": learningSetID, "cursor": "previous", "pageSize": 7}
	if len(calls) != 1 || calls[0].tool != "context_set_runtime_get" || !reflect.DeepEqual(calls[0].args, want) {
		t.Fatalf("calls=%v", calls)
	}
	data := env["data"].(map[string]any)
	pg := env["meta"].(map[string]any)["pagination"].(map[string]any)
	if data["runtimeScope"] != "SOURCE_PAGE" || len(data["algorithms"].([]any)) != 1 || pg["endpoint_exhausted"] != false || pg["next_token"] != "next" {
		t.Fatalf("lost runtime/continuation: %v", env)
	}
}

func TestCrossPlatformCoverageContextLearningProgressPreservesUnknownCounts(t *testing.T) {
	response := map[string]any{"contextSetId": learningSetID, "sourceScopeId": "source-a", "expectedItemCount": nil, "processingStatus": "RUNNING", "receivedItemCount": 2}
	env, calls, err := executeLearning(t, []string{"item", "status", "--context-set", learningSetID, "--source-id", "source-a", "--expected-learning-generation", "0", "--algorithm-id", "wiki"}, response, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"contextSetId": learningSetID, "sourceScopeId": "source-a", "expectedLearningGeneration": 0, "algorithmId": "wiki"}
	if len(calls) != 1 || calls[0].tool != "context_item_progress" || !reflect.DeepEqual(calls[0].args, want) {
		t.Fatalf("calls=%v", calls)
	}
	data := env["data"].(map[string]any)
	if value, exists := data["expectedItemCount"]; !exists || value != nil || data["processingStatus"] != "RUNNING" {
		t.Fatalf("unknown progress was fabricated: %v", data)
	}
}

func TestCrossPlatformCoverageContextLearningSpaceSummaryOmitsSourceAndGeneration(t *testing.T) {
	response := map[string]any{"contextSetId": learningSetID, "receivedItemCount": 4, "sources": []any{map[string]any{"sourceScopeId": "source-a"}}}
	env, calls, err := executeLearning(t, []string{"item", "status", "--context-set", learningSetID, "--scope", "space"}, response, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || !reflect.DeepEqual(calls[0].args, map[string]any{"contextSetId": learningSetID}) || len(env["data"].(map[string]any)["sources"].([]any)) != 1 {
		t.Fatalf("summary lost scope or sources: %v %v", calls, env)
	}
}

func TestCrossPlatformCoverageContextLearningListUsesFiltersAndEmptyPageContinuation(t *testing.T) {
	response := map[string]any{"items": []any{}, "nextCursor": "filtered-next", "learningGeneration": 3}
	env, calls, err := executeLearning(t, []string{"item", "ls", "--context-set", learningSetID, "--source-id", "source-a", "--expected-learning-generation", "3", "--item-pipeline", "FAILED", "--name", "report", "--cursor", "previous", "--page-size", "5"}, response, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"contextSetId": learningSetID, "sourceScopeId": "source-a", "expectedLearningGeneration": 3, "itemPipeline": "FAILED", "name": "report", "cursor": "previous", "pageSize": 5}
	if len(calls) != 1 || calls[0].tool != "context_item_list" || !reflect.DeepEqual(calls[0].args, want) {
		t.Fatalf("calls=%v", calls)
	}
	pg := env["meta"].(map[string]any)["pagination"].(map[string]any)
	if pg["endpoint_exhausted"] != false || pg["next_token"] != "filtered-next" || len(env["data"].(map[string]any)["items"].([]any)) != 0 {
		t.Fatalf("empty filtered page truncated: %v", env)
	}
}

func TestCrossPlatformCoverageContextLearningDetailKeepsFailureAndActions(t *testing.T) {
	response := map[string]any{"itemId": "item-a", "processingStatus": "FAILED", "availableActions": []any{"RETRY"}, "failures": []any{map[string]any{"reasonCode": "PARSE_FAILED"}}}
	env, calls, err := executeLearning(t, []string{"item", "stat", "--context-set", learningSetID, "--source-id", "source-a", "--item-id", "item-a"}, response, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"contextSetId": learningSetID, "sourceScopeId": "source-a", "itemId": "item-a"}
	if len(calls) != 1 || calls[0].tool != "context_item_get" || !reflect.DeepEqual(calls[0].args, want) || env["data"].(map[string]any)["processingStatus"] != "FAILED" {
		t.Fatalf("detail=%v calls=%v", env, calls)
	}
	failure := env["data"].(map[string]any)["failures"].([]any)[0].(map[string]any)
	if hint, ok := failure["hint"].(string); !ok || hint == "" {
		t.Fatalf("failure hint missing: %v", failure)
	}
	delete(failure, "hint")
	if !reflect.DeepEqual(env["data"].(map[string]any)["availableActions"], response["availableActions"]) || !reflect.DeepEqual(env["data"].(map[string]any)["failures"], response["failures"]) {
		t.Fatalf("detail stripped: %v", env)
	}
}

func TestCrossPlatformCoverageContextLearningRejectsInvalidInputBeforeRemote(t *testing.T) {
	for _, argv := range [][]string{
		{"stat", "--view", "runtime", "--context-set", "space-a,space-b"},
		{"stat", "--view", "runtime", "--context-set", learningSetID, "--view", "BOGUS"},
		{"stat", "--view", "runtime", "--context-set", learningSetID, "--page-size", "0"},
		{"stat", "--view", "runtime", "--context-set", learningSetID, "--page-size", "101"},
		{"item", "status", "--context-set", learningSetID},
		{"item", "status", "--context-set", learningSetID, "--scope", "space", "--source-id", "source-a"},
		{"item", "status", "--context-set", learningSetID, "--scope", "space", "--expected-learning-generation", "1"},
		{"item", "status", "--context-set", learningSetID, "--source-id", "source-a", "--expected-learning-generation", "-1"},
		{"item", "ls", "--context-set", learningSetID, "--source-id", "source-a", "--expected-learning-generation", "2", "--item-pipeline", "BOGUS"},
		{"item", "stat", "--context-set", learningSetID, "--source-id", "source-a"},
	} {
		t.Run(strings.Join(argv, " "), func(t *testing.T) {
			_, calls, err := executeLearning(t, argv, nil, nil, false)
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.Category != apperrors.CategoryValidation || len(calls) != 0 {
				t.Fatalf("expected local validation, err=%v calls=%v", err, calls)
			}
		})
	}
}

func TestCrossPlatformCoverageContextLearningDryRunDoesNotResolveSession(t *testing.T) {
	env, calls, err := executeLearning(t, []string{"item", "status", "--context-set", learningSetID, "--scope", "space"}, nil, nil, true)
	if err != nil || len(calls) != 0 || env["data"].(map[string]any)["executed"] != false {
		t.Fatalf("dry-run=%v %v %v", env, calls, err)
	}
}

func TestCrossPlatformCoverageContextLearningRemoteFailureIsNotRetried(t *testing.T) {
	want := errors.New("connection lost")
	_, calls, err := executeLearning(t, []string{"item", "stat", "--context-set", learningSetID, "--source-id", "source-a", "--item-id", "item-a"}, nil, want, false)
	if !errors.Is(err, want) || len(calls) != 1 {
		t.Fatalf("remote error/retry=%v calls=%v", err, calls)
	}
}

func TestCrossPlatformCoverageContextLearningRejectsMalformedPagination(t *testing.T) {
	for _, tc := range []struct {
		name     string
		path     []string
		response map[string]any
	}{
		{"runtime missing completeness", []string{"stat", "--view", "runtime"}, map[string]any{"status": "READY"}},
		{"runtime missing continuation", []string{"stat", "--view", "runtime"}, map[string]any{"runtimeHasMore": true}},
		{"runtime contradictory continuation", []string{"stat", "--view", "runtime"}, map[string]any{"runtimeHasMore": false, "runtimeNextCursor": "next"}},
		{"runtime cursor wrong type", []string{"stat", "--view", "runtime"}, map[string]any{"runtimeHasMore": true, "runtimeNextCursor": 42}},
		{"runtime cursor whitespace", []string{"stat", "--view", "runtime"}, map[string]any{"runtimeHasMore": true, "runtimeNextCursor": " "}},
		{"runtime repeated cursor", []string{"stat", "--view", "runtime"}, map[string]any{"runtimeHasMore": true, "runtimeNextCursor": "previous"}},
		{"list missing items", []string{"item", "ls", "--source-id", "source-a", "--expected-learning-generation", "2"}, map[string]any{"nextCursor": "next"}},
		{"list cursor wrong type", []string{"item", "ls", "--source-id", "source-a", "--expected-learning-generation", "2"}, map[string]any{"items": []any{}, "nextCursor": false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			argv := append(append([]string{}, tc.path...), "--context-set", learningSetID, "--cursor", "previous")
			_, calls, err := executeLearning(t, argv, tc.response, nil, false)
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.Category != apperrors.CategoryAPI || len(calls) != 1 {
				t.Fatalf("malformed response accepted: err=%v calls=%v", err, calls)
			}
		})
	}
}

func TestCrossPlatformCoverageContextLearningListPreservesGenerationZeroAndFinalPage(t *testing.T) {
	response := map[string]any{"items": []any{map[string]any{"itemId": "item-a", "processingStatus": "COMPLETED"}}, "nextCursor": nil}
	env, calls, err := executeLearning(t, []string{"item", "ls", "--context-set", learningSetID, "--source-id", "source-a", "--expected-learning-generation", "0"}, response, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"contextSetId": learningSetID, "sourceScopeId": "source-a", "expectedLearningGeneration": 0, "pageSize": 20}
	pg := env["meta"].(map[string]any)["pagination"].(map[string]any)
	if !reflect.DeepEqual(calls[0].args, want) || pg["endpoint_exhausted"] != true || pg["next_token"] != nil || len(env["data"].(map[string]any)["items"].([]any)) != 1 {
		t.Fatalf("last page=%v calls=%v", env, calls)
	}
	if _, present := env["data"].(map[string]any)["nextCursor"]; present {
		t.Fatal("pagination was duplicated in business data")
	}
}

func TestCrossPlatformCoverageContextLearningRuntimeFinalPage(t *testing.T) {
	env, calls, err := executeLearning(t, []string{"stat", "--view", "runtime", "--context-set", learningSetID}, map[string]any{"runtimeHasMore": false, "runtimeNextCursor": "", "runtimeScope": "SPACE"}, nil, false)
	if err != nil || len(calls) != 1 {
		t.Fatalf("runtime=%v %v", calls, err)
	}
	if env["meta"].(map[string]any)["pagination"].(map[string]any)["endpoint_exhausted"] != true || env["data"].(map[string]any)["runtimeScope"] != "SPACE" {
		t.Fatalf("runtime=%v", env)
	}
}

func TestCrossPlatformCoverageContextLearningSessionFailurePropagates(t *testing.T) {
	want := errors.New("identity unavailable")
	runtime := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) { return contextSession{}, want }}
	cmd := newContextCommandWithRuntime(runtime)
	cmd.SetArgs([]string{"item", "status", "--context-set", learningSetID, "--source-id", "source-a"})
	if err := corecmd.ExecuteForTest(cmd); !errors.Is(err, want) {
		t.Fatalf("session error=%v", err)
	}
}

func TestCrossPlatformCoverageContextLearningPublishedProtocol(t *testing.T) {
	for _, tc := range []struct {
		name, tool     string
		argv           []string
		want, response map[string]any
	}{
		{"runtime", "context_set_runtime_get", []string{"stat", "--view", "runtime"}, map[string]any{"contextSetId": learningSetID, "pageSize": float64(20)}, map[string]any{"runtimeHasMore": false, "runtimeScope": "SOURCE_PAGE"}},
		{"progress", "context_item_progress", []string{"item", "status", "--source-id", "source-a"}, map[string]any{"contextSetId": learningSetID, "sourceScopeId": "source-a"}, map[string]any{"receivedItemCount": nil, "sourceScopeId": "source-a"}},
		{"list", "context_item_list", []string{"item", "ls", "--source-id", "source-a", "--expected-learning-generation", "4", "--item-pipeline", "FAILED", "--name", "report"}, map[string]any{"contextSetId": learningSetID, "sourceScopeId": "source-a", "expectedLearningGeneration": float64(4), "itemPipeline": "FAILED", "name": "report", "pageSize": float64(20)}, map[string]any{"items": []any{map[string]any{"itemId": "item-a"}}}},
		{"get", "context_item_get", []string{"item", "stat", "--source-id", "source-a", "--item-id", "item-a"}, map[string]any{"contextSetId": learningSetID, "sourceScopeId": "source-a", "itemId": "item-a"}, map[string]any{"itemId": "item-a", "processingStatus": "FAILED"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			methods := []string{}
			base := transport.NewClient(&http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.Header.Get(contextScopeHeader) != learningSetID || req.Header.Get("Authorization") != "Bearer test-token" {
					t.Fatalf("request lost authorized scope/identity")
				}
				var rpc struct {
					ID     any            `json:"id"`
					Method string         `json:"method"`
					Params map[string]any `json:"params"`
				}
				if err := json.NewDecoder(req.Body).Decode(&rpc); err != nil {
					t.Fatal(err)
				}
				methods = append(methods, rpc.Method)
				var result map[string]any
				switch rpc.Method {
				case "tools/list":
					properties := map[string]any{}
					for key, value := range tc.want {
						kind := "string"
						if _, ok := value.(float64); ok {
							kind = "integer"
						}
						properties[key] = map[string]any{"type": kind}
					}
					result = map[string]any{"tools": []any{map[string]any{"name": tc.tool, "inputSchema": map[string]any{"type": "object", "properties": properties, "additionalProperties": false, "required": []any{"contextSetId"}}}}}
				case "tools/call":
					if rpc.Params["name"] != tc.tool || !reflect.DeepEqual(rpc.Params["arguments"], tc.want) {
						t.Fatalf("wire params=%v want %s %v", rpc.Params, tc.tool, tc.want)
					}
					payload, _ := json.Marshal(map[string]any{"success": true, "result": tc.response})
					result = map[string]any{"content": []any{map[string]any{"type": "text", "text": string(payload)}}}
				default:
					t.Fatalf("unexpected RPC method %s", rpc.Method)
				}
				body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(bytes.NewReader(body)), Request: req}, nil
			})})
			runtime := &contextRuntime{sessionFn: func(_ context.Context, mcpID string, scope []string) (contextSession, error) {
				if mcpID != "10780" || !reflect.DeepEqual(scope, []string{learningSetID}) {
					t.Fatalf("session=%s %v", mcpID, scope)
				}
				client := publishedmcp.New(base, "test-token", map[string]string{contextScopeHeader: strings.Join(scope, ",")})
				return contextSession{invoke: func(ctx context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
					result, err := client.InvokeValidated(ctx, "https://mcp-gw.dingtalk.com/server/learning-test", tool, args)
					return result.Result, err
				}}, nil
			}}
			env, err := runLearningTree(t, runtime, append(tc.argv, "--context-set", learningSetID))
			if err != nil || env["outcome"] != "success" || !reflect.DeepEqual(methods, []string{"tools/list", "tools/call"}) {
				t.Fatalf("protocol result=%v err=%v methods=%v", env, err, methods)
			}
		})
	}
}

func TestCrossPlatformCoverageContextLearningMetadataAndRuntimeCoexist(t *testing.T) {
	metadata := map[string]any{
		"contextSetId": learningSetID, "generation": 0, "refreshPolicies": []any{},
		"name": "验收空间", "learningMethods": []any{"wiki", "emb"}, "allowedActions": []any{"SPACE_VIEW"},
		"isOwner": true, "capabilities": map[string]any{"graph": map[string]any{"status": "NOT_READY"}},
	}
	leaf := executeSchemaQueryWithRoot(t, newECTrialTestRoot(), "--cli-path", "ec stat", "--compact")
	schema := leaf["result"].(map[string]any)["data_schema"].(map[string]any)
	properties := schema["properties"].(map[string]any)
	for key, wantType := range map[string]string{
		"name": "string", "learningMethods": "array", "allowedActions": "array", "isOwner": "boolean", "capabilities": "object",
	} {
		property, _ := properties[key].(map[string]any)
		if gotType := stringMapValue(property, "type"); gotType != wantType {
			t.Errorf("%s schema type = %q, want %q", key, gotType, wantType)
		}
	}
	for _, view := range [][]string{nil, {"--view", "metadata"}} {
		argv := append([]string{"stat", "--context-set", learningSetID}, view...)
		env, calls, err := executeLearning(t, argv, metadata, nil, false)
		if err != nil || len(calls) != 1 || calls[0].tool != "context_set_metadata_get" || !reflect.DeepEqual(calls[0].args, map[string]any{"contextSetId": learningSetID}) {
			t.Fatalf("metadata routing: env=%v calls=%v err=%v", env, calls, err)
		}
		if env["meta"] != nil && env["meta"].(map[string]any)["pagination"] != nil {
			t.Fatalf("metadata gained runtime pagination: %v", env)
		}
		data := env["data"].(map[string]any)
		for _, key := range []string{"name", "learningMethods", "allowedActions", "isOwner", "capabilities"} {
			if !reflect.DeepEqual(data[key], metadata[key]) {
				t.Errorf("metadata %s = %v, want %v", key, data[key], metadata[key])
			}
		}
	}
	preview, calls, err := executeLearning(t, []string{"stat", "--context-set", learningSetID}, nil, nil, true)
	if err != nil || len(calls) != 0 {
		t.Fatalf("metadata preview called server: calls=%v err=%v", calls, err)
	}
	data := preview["data"].(map[string]any)
	request := map[string]any{"contextSetId": learningSetID}
	if data["tool"] != contextSetMetadataTool || data["executed"] != false || !reflect.DeepEqual(data["params"], request) {
		t.Fatalf("metadata preview: %v", data)
	}
	for _, extra := range [][]string{
		{"--cursor", "next"},
		{"--page-size", "20"},
		{"--space-type", "unknown"},
	} {
		_, calls, err := executeLearning(t, append([]string{"stat", "--context-set", learningSetID}, extra...), nil, nil, false)
		if err == nil || len(calls) != 0 {
			t.Fatalf("stat accepted invalid flags %v: calls=%v err=%v", extra, calls, err)
		}
	}
	_, calls, err = executeLearning(t, []string{"stat", "--context-set", learningSetID}, map[string]any{"contextSetId": learningDatasetID}, nil, false)
	if err == nil || len(calls) != 1 {
		t.Fatalf("metadata receipt validation lost: calls=%v err=%v", calls, err)
	}
}

func TestCrossPlatformCoverageContextStatDoesNotRetryAcrossTenants(t *testing.T) {
	for _, view := range []string{"metadata", "runtime"} {
		t.Run(view, func(t *testing.T) {
			argv := []string{"stat", "--context-set", learningSetID, "--view", view}
			response := map[string]any{"success": false, "errorCode": "NOT_FOUND_OR_FORBIDDEN"}
			_, calls, err := executeLearning(t, argv, response, nil, false)
			if err == nil || len(calls) != 1 || calls[0].args["tenantId"] != nil {
				t.Fatalf("stat retried outside the requested scope: calls=%v err=%v", calls, err)
			}
		})
	}
}

func TestCrossPlatformCoverageContextDatasetSourcesUsePublishedCursor(t *testing.T) {
	calls := []learningCall{}
	runtime := &contextRuntime{sessionFn: func(_ context.Context, mcpID string, scope []string) (contextSession, error) {
		if mcpID != "10780" || !reflect.DeepEqual(scope, []string{learningDatasetID}) {
			t.Fatalf("MCP or space scope changed: %s %v", mcpID, scope)
		}
		return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
			calls = append(calls, learningCall{tool, args})
			result := map[string]any{
				"contextSetId": learningDatasetID, "generation": 0, "sources": []any{},
				"sourceHasMore": len(calls) == 1,
			}
			if len(calls) == 1 {
				result["sourceNextCursor"] = "opaque-personal-cursor"
			}
			return contextTestResult(t, result), nil
		}}, nil
	}}
	env, err := runLearningTree(t, runtime, []string{"source", "ls", "--context-set", learningDatasetID})
	if err != nil || len(calls) != 2 || calls[0].tool != contextPersonalSourceGetTool ||
		calls[1].tool != contextPersonalSourceGetTool || calls[1].args["cursor"] != "opaque-personal-cursor" {
		t.Fatalf("source pagination changed route: calls=%v err=%v", calls, err)
	}
	data := env["data"].(map[string]any)
	pages := data["pages"].([]any)
	if data["complete"] != true || len(pages) != 2 || pages[0].(map[string]any)["hasMore"] != true ||
		pages[1].(map[string]any)["hasMore"] != false {
		t.Fatalf("invalid normalized personal source pages: %v", data)
	}
}

func TestCrossPlatformCoverageContextDatasetSpaceGraphFilterReusesSingleReceipt(t *testing.T) {
	fullSpace := map[string]any{
		"contextSetId":    learningDatasetID,
		"learningMethods": []any{"wiki", "emb", "graph"},
		"methodProgress": map[string]any{
			"wiki": map[string]any{
				"contextSetId":           learningDatasetID,
				"algorithmId":            "wiki-v2",
				"processingStatus":       "LEARNING",
				"overallLearningPercent": 42.0,
			},
			"emb": map[string]any{
				"contextSetId":     learningDatasetID,
				"algorithmId":      "emb",
				"processingStatus": "IDLE",
			},
			"graph": map[string]any{
				"contextSetId":           learningDatasetID,
				"algorithmId":            "graph",
				"processingStatus":       "LEARNING",
				"overallLearningPercent": 60.0,
				"catalogReasonCode":      "GRAPH_BUILDING",
				"expectedItemCount":      nil,
				"failures":               []any{map[string]any{"reasonCode": "PARSE_FAILED"}},
			},
		},
		"processingStatus": "LEARNING",
		"progressHint":     "暂不支持整库向量学习进度。",
	}

	env, calls, err := executeLearningForSpace(
		t,
		learningDatasetID,
		[]string{"item", "status", "--context-set", learningDatasetID, "--scope", "space", "--algorithm-id", "graph"},
		fullSpace,
		nil,
		false,
	)
	if err != nil {
		t.Fatalf("graph space filter failed: %v", err)
	}
	wantArgs := map[string]any{"contextSetId": learningDatasetID}
	if len(calls) != 1 || calls[0].tool != contextItemProgressTool || !reflect.DeepEqual(calls[0].args, wantArgs) {
		t.Fatalf("expected single unfiltered MCP call, got %v", calls)
	}
	data := env["data"].(map[string]any)
	if data["contextSetId"] != learningDatasetID ||
		data["algorithmId"] != "graph" ||
		data["processingStatus"] != "LEARNING" ||
		data["overallLearningPercent"] != 60.0 ||
		data["catalogReasonCode"] != "GRAPH_BUILDING" ||
		!reflect.DeepEqual(data["learningMethods"], []any{"graph"}) {
		t.Fatalf("unexpected projected graph progress: %v", data)
	}
	if value, exists := data["expectedItemCount"]; !exists || value != nil {
		t.Fatalf("expected nullable expectedItemCount to be preserved: %v", data)
	}
	if _, leaked := data["progressHint"]; leaked {
		t.Fatalf("emb progressHint leaked into graph-filtered result: %v", data)
	}
	mp := data["methodProgress"].(map[string]any)
	if len(mp) != 1 || mp["graph"] == nil {
		t.Fatalf("expected only graph in methodProgress: %v", mp)
	}
	failure := data["failures"].([]any)[0].(map[string]any)
	if hint, ok := failure["hint"].(string); !ok || hint == "" {
		t.Fatalf("expected failure hint on projected graph failures: %v", failure)
	}

	// Graph IDLE must not be overwritten by wiki LEARNING, and omitted entry metadata is filled from verified request scope.
	idleGraph := map[string]any{
		"learningMethods": []any{"wiki", "emb", "graph"},
		"methodProgress": map[string]any{
			"wiki":  map[string]any{"algorithmId": "wiki-v2", "processingStatus": "LEARNING"},
			"graph": map[string]any{"processingStatus": "IDLE"},
		},
		"processingStatus": "LEARNING",
	}
	env, calls, err = executeLearningForSpace(
		t,
		learningDatasetID,
		[]string{"item", "status", "--context-set", learningDatasetID, "--scope", "space", "--algorithm-id", "graph"},
		idleGraph,
		nil,
		false,
	)
	if err != nil || len(calls) != 1 {
		t.Fatalf("idle graph filter failed: calls=%v err=%v", calls, err)
	}
	data = env["data"].(map[string]any)
	graphEntry := data["methodProgress"].(map[string]any)["graph"].(map[string]any)
	if data["processingStatus"] != "IDLE" || graphEntry["contextSetId"] != learningDatasetID || graphEntry["algorithmId"] != "graph" {
		t.Fatalf("idle graph projection mismatch: %v", data)
	}
	if _, hasPercent := data["overallLearningPercent"]; hasPercent {
		t.Fatalf("idle graph fabricated overallLearningPercent: %v", data)
	}

	// Dry-run reflects the exact single remote call without algorithmId.
	preview, calls, err := executeLearningForSpace(
		t,
		learningDatasetID,
		[]string{"item", "status", "--context-set", learningDatasetID, "--scope", "space", "--algorithm-id", "graph"},
		nil,
		nil,
		true,
	)
	if err != nil || len(calls) != 0 {
		t.Fatalf("dry-run invoked remote: calls=%v err=%v", calls, err)
	}
	previewData := preview["data"].(map[string]any)
	if previewData["tool"] != contextItemProgressTool || previewData["executed"] != false || !reflect.DeepEqual(previewData["params"], wantArgs) {
		t.Fatalf("unexpected graph filter dry-run: %v", previewData)
	}
}

func TestCrossPlatformCoverageContextDatasetSpaceGraphFilterErrorsAndValidation(t *testing.T) {
	for _, tc := range []struct {
		name       string
		response   map[string]any
		wantReason string
	}{
		{
			name:       "graph not enabled on wiki+emb space",
			response:   map[string]any{"contextSetId": learningDatasetID, "learningMethods": []any{"wiki", "emb"}, "methodProgress": map[string]any{"wiki": map[string]any{"processingStatus": "IDLE"}, "emb": map[string]any{"processingStatus": "IDLE"}}, "processingStatus": "IDLE"},
			wantReason: "context_learning_method_not_enabled",
		},
		{
			name:       "graph not enabled on empty learningMethods",
			response:   map[string]any{"contextSetId": learningDatasetID, "learningMethods": []any{}, "methodProgress": map[string]any{}},
			wantReason: "context_learning_method_not_enabled",
		},
		{
			name:       "empty response",
			response:   map[string]any{},
			wantReason: "context_empty_response",
		},
		{
			name:       "missing graph entry when graph enabled",
			response:   map[string]any{"contextSetId": learningDatasetID, "learningMethods": []any{"wiki", "emb", "graph"}, "methodProgress": map[string]any{"wiki": map[string]any{"processingStatus": "IDLE"}}},
			wantReason: "context_output_contract_missing",
		},
		{
			name:       "missing methodProgress and learningMethods",
			response:   map[string]any{"contextSetId": learningDatasetID, "processingStatus": "IDLE"},
			wantReason: "context_output_contract_missing",
		},
		{
			name:       "null graph entry",
			response:   map[string]any{"contextSetId": learningDatasetID, "learningMethods": []any{"graph"}, "methodProgress": map[string]any{"graph": nil}},
			wantReason: "context_output_contract_missing",
		},
		{
			name:       "graph entry missing processingStatus",
			response:   map[string]any{"contextSetId": learningDatasetID, "learningMethods": []any{"graph"}, "methodProgress": map[string]any{"graph": map[string]any{"algorithmId": "graph"}}},
			wantReason: "context_output_contract_missing",
		},
		{
			name:       "mismatched top-level contextSetId",
			response:   map[string]any{"contextSetId": learningSetID, "learningMethods": []any{"graph"}, "methodProgress": map[string]any{"graph": map[string]any{"processingStatus": "IDLE"}}},
			wantReason: "context_invalid_response",
		},
		{
			name:       "invalid learningMethods type",
			response:   map[string]any{"contextSetId": learningDatasetID, "learningMethods": "graph"},
			wantReason: "context_invalid_response",
		},
		{
			name:       "invalid learningMethods item",
			response:   map[string]any{"contextSetId": learningDatasetID, "learningMethods": []any{"graph", ""}},
			wantReason: "context_invalid_response",
		},
		{
			name:       "invalid methodProgress type",
			response:   map[string]any{"contextSetId": learningDatasetID, "learningMethods": []any{"graph"}, "methodProgress": []any{}},
			wantReason: "context_invalid_response",
		},
		{
			name:       "contradictory learningMethods and methodProgress.graph",
			response:   map[string]any{"contextSetId": learningDatasetID, "learningMethods": []any{"wiki", "emb"}, "methodProgress": map[string]any{"graph": map[string]any{"processingStatus": "IDLE"}}},
			wantReason: "context_invalid_response",
		},
		{
			name:       "mismatched graph entry contextSetId",
			response:   map[string]any{"contextSetId": learningDatasetID, "learningMethods": []any{"graph"}, "methodProgress": map[string]any{"graph": map[string]any{"contextSetId": learningSetID, "processingStatus": "IDLE"}}},
			wantReason: "context_invalid_response",
		},
		{
			name:       "mismatched graph entry algorithmId",
			response:   map[string]any{"contextSetId": learningDatasetID, "learningMethods": []any{"graph"}, "methodProgress": map[string]any{"graph": map[string]any{"algorithmId": "wiki-v2", "processingStatus": "IDLE"}}},
			wantReason: "context_invalid_response",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, calls, err := executeLearningForSpace(
				t,
				learningDatasetID,
				[]string{"item", "status", "--context-set", learningDatasetID, "--scope", "space", "--algorithm-id", "graph"},
				tc.response,
				nil,
				false,
			)
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.Category != apperrors.CategoryAPI || typed.Reason != tc.wantReason || len(calls) != 1 {
				t.Fatalf("unexpected error/calls: err=%v calls=%v wantReason=%s", err, calls, tc.wantReason)
			}
			if tc.wantReason == "context_learning_method_not_enabled" {
				if typed.Hint == "" || !reflect.DeepEqual(typed.Actions, []string{"dws ec stat --context-set " + learningDatasetID + " --view metadata --format json"}) {
					t.Fatalf("missing safe guidance on disabled graph: %+v", typed)
				}
			}
		})
	}

	// Remote/permission failures propagate untouched on a single call.
	_, calls, err := executeLearningForSpace(
		t,
		learningDatasetID,
		[]string{"item", "status", "--context-set", learningDatasetID, "--scope", "space", "--algorithm-id", "graph"},
		map[string]any{"success": false, "errorCode": "NOT_FOUND_OR_FORBIDDEN", "errorMsg": "space hidden"},
		nil,
		false,
	)
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.ServerDiag.ServerErrorCode != "NOT_FOUND_OR_FORBIDDEN" || len(calls) != 1 {
		t.Fatalf("remote error altered or retried: err=%v calls=%v", err, calls)
	}
}

func TestCrossPlatformCoverageContextItemStatusNonGraphAndSourceScopesUnchanged(t *testing.T) {
	for _, tc := range []struct {
		name     string
		spaceID  string
		argv     []string
		wantArgs map[string]any
		response map[string]any
	}{
		{
			name:     "dataset space without algorithm returns all three paths",
			spaceID:  learningDatasetID,
			argv:     []string{"item", "status", "--context-set", learningDatasetID, "--scope", "space"},
			wantArgs: map[string]any{"contextSetId": learningDatasetID},
			response: map[string]any{
				"contextSetId":    learningDatasetID,
				"learningMethods": []any{"wiki", "emb", "graph"},
				"methodProgress": map[string]any{
					"wiki":  map[string]any{"algorithmId": "wiki-v2", "processingStatus": "IDLE"},
					"emb":   map[string]any{"algorithmId": "emb", "processingStatus": "IDLE"},
					"graph": map[string]any{"algorithmId": "graph", "processingStatus": "IDLE"},
				},
				"processingStatus": "IDLE",
			},
		},
		{
			name:     "dataset space with wiki passes algorithmId through",
			spaceID:  learningDatasetID,
			argv:     []string{"item", "status", "--context-set", learningDatasetID, "--scope", "space", "--algorithm-id", "wiki"},
			wantArgs: map[string]any{"contextSetId": learningDatasetID, "algorithmId": "wiki"},
			response: map[string]any{"contextSetId": learningDatasetID, "algorithmId": "wiki-v2", "processingStatus": "IDLE"},
		},
		{
			name:     "dataset space with wiki-v2 passes algorithmId through",
			spaceID:  learningDatasetID,
			argv:     []string{"item", "status", "--context-set", learningDatasetID, "--scope", "space", "--algorithm-id", "wiki-v2"},
			wantArgs: map[string]any{"contextSetId": learningDatasetID, "algorithmId": "wiki-v2"},
			response: map[string]any{"contextSetId": learningDatasetID, "algorithmId": "wiki-v2", "processingStatus": "IDLE"},
		},
		{
			name:     "dataset space with emb passes algorithmId through",
			spaceID:  learningDatasetID,
			argv:     []string{"item", "status", "--context-set", learningDatasetID, "--scope", "space", "--algorithm-id", "emb"},
			wantArgs: map[string]any{"contextSetId": learningDatasetID, "algorithmId": "emb"},
			response: map[string]any{"contextSetId": learningDatasetID, "algorithmId": "emb", "processingStatus": "IDLE"},
		},
		{
			name:     "dataset source scope with graph does not fall back to space progress",
			spaceID:  learningDatasetID,
			argv:     []string{"item", "status", "--context-set", learningDatasetID, "--source-id", "source-a", "--algorithm-id", "graph"},
			wantArgs: map[string]any{"contextSetId": learningDatasetID, "sourceScopeId": "source-a", "algorithmId": "graph"},
			response: map[string]any{"contextSetId": learningDatasetID, "sourceScopeId": "source-a", "processingStatus": "COMPLETED"},
		},
		{
			name:     "sc space with graph passes algorithmId through",
			spaceID:  learningSetID,
			argv:     []string{"item", "status", "--context-set", learningSetID, "--scope", "space", "--algorithm-id", "graph"},
			wantArgs: map[string]any{"contextSetId": learningSetID, "algorithmId": "graph"},
			response: map[string]any{"contextSetId": learningSetID, "algorithmId": "graph", "processingStatus": "IDLE"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, calls, err := executeLearningForSpace(t, tc.spaceID, tc.argv, tc.response, nil, false)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(calls) != 1 || calls[0].tool != contextItemProgressTool || !reflect.DeepEqual(calls[0].args, tc.wantArgs) {
				t.Fatalf("unexpected calls: %v, want %v", calls, tc.wantArgs)
			}
			if !reflect.DeepEqual(env["data"], tc.response) {
				t.Fatalf("response mutated: got %v, want %v", env["data"], tc.response)
			}
		})
	}
}
