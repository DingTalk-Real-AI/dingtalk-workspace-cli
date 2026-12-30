// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/spf13/cobra"
)

func executeContextScenario(t *testing.T, args ...string) (map[string]any, error) {
	t.Helper()
	root := newECTrialTestRoot()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(io.Discard)
	root.SetArgs(append([]string{"ec", "spec"}, append(args, "--format", "json")...))
	err := root.Execute()
	if err != nil {
		return nil, err
	}
	var result map[string]any
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("invalid envelope: %v: %s", err, out.String())
	}
	if result["ok"] != true || result["outcome"] != "success" {
		t.Fatalf("unexpected outcome: %v", result)
	}
	return result, nil
}

func assertContextScenarioRouting(t *testing.T, data map[string]any) {
	t.Helper()
	fallback := data["fallback"].(map[string]any)
	if fallback["onNoMatch"] != "continue_with_command_help" || fallback["stopOnNoMatch"] != false || !reflect.DeepEqual(fallback["helpCommands"], []any{"dws ec -h"}) {
		t.Fatalf("invalid fallback: %v", fallback)
	}
	text := data["routingGuidance"].(string)
	for _, want := range []string{"query", "spec ls", "spec read", "SPEC", "dws ec -h", "不得因此中止"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing routing instruction %q: %s", want, text)
		}
	}
}

func TestCrossPlatformCoverageContextScenarioDirectoryAndSpecs(t *testing.T) {
	result, err := executeContextScenario(t, "ls")
	if err != nil {
		t.Fatal(err)
	}
	data := result["data"].(map[string]any)
	assertContextScenarioRouting(t, data)
	items := data["items"].([]any)
	want := []struct {
		id, version, digest string
		inputs              []any
		recallPath          string
		spaceType           string
		bodyText            []string
	}{
		{
			id: "create-enterprise-space", version: "V6",
			digest:     "45272d98273e005e4e1a8a0d2fd5128e5b403bba1d55209e201d60a08d2dbb80",
			inputs:     []any{"purpose"},
			recallPath: "dws ec material admin-recall",
			spaceType:  "ENTERPRISE",
			bodyText: []string{
				"dingtalk_docs.s_org_and_public_open_docs", "dws ec material admin-recall", "org_id + doc_id", "org_id + node_id",
				"gmt_create", "最近 12 个月", "content_updated_time", "最近 6 个月", "read_user_cnt", "至少为 5",
				"上传文件没有阅读人数", "默认开放范围", "含敏感内容的资料整份排除", "等用户点击确认",
			},
		},
		{
			id: "create-team-space", version: "V8",
			digest:     "1afafa7202f8896d061f364f3c4c7ccd32f06a9d7f9ac40e9840aa5b1d6ae43d",
			inputs:     []any{"purpose", "contributors"},
			recallPath: "dws ec material recall",
			spaceType:  "TEAM",
			bodyText: []string{
				"知识贡献者缺失时先请用户补齐", "实际成员", "钉钉文档、钉钉知识库和 AI 听记",
				"dws ec material recall", "--source-type DOC,WIKI,MINUTES", "org_id + doc_id",
				"gmt_create", "最近 12 个月", "content_updated_time", "最近 6 个月", "入选依据和确认状态",
				"知识贡献者、管理员及候选知识列表", "可阅读者的人数", "含敏感内容的资料整份排除", "等用户点击确认",
				"sourceUid", "dws ec add-resource",
			},
		},
		{
			id: "create-personal-space", version: "V3",
			digest:   "04b48b45820a938de6b87116b26bae99d9fd65bb3eb65b48a9ef4023c2aca3e8",
			inputs:   []any{"purpose"},
			bodyText: []string{"默认仅本人可用", "未确认来源", "默认整份不选", "确认后开始构建", "引用来源的共享权限", "引用完整性"},
		},
	}
	if len(items) != len(want)+3 || items[len(want)].(map[string]any)["id"] != contextFindSpecID ||
		items[len(want)+1].(map[string]any)["id"] != contextPublicURLSummarySpecID ||
		items[len(want)+2].(map[string]any)["id"] != contextSpaceUpgradeSpecID {
		t.Fatalf("catalog = %v", items)
	}
	for i, scenario := range want {
		id := scenario.id
		summary := items[i].(map[string]any)
		if summary["id"] != id || summary["specMarkdown"] != nil || len(summary["useWhen"].([]any)) == 0 || len(summary["avoidWhen"].([]any)) == 0 {
			t.Fatalf("invalid summary: %v", summary)
		}
		got, err := executeContextScenario(t, "read", "--id", id)
		if err != nil {
			t.Fatal(err)
		}
		detail := got["data"].(map[string]any)
		assertContextScenarioRouting(t, detail)
		body := detail["specMarkdown"].(string)
		digest := sha256.Sum256([]byte(body))
		workflowVersion := float64(1)
		if scenario.recallPath != "" {
			workflowVersion = 2
		}
		if detail["specSha256"] != scenario.digest || detail["specSha256"] != hex.EncodeToString(digest[:]) ||
			detail["specVersion"] != scenario.version || detail["workflowVersion"] != workflowVersion {
			t.Fatalf("version/digest mismatch: %v", detail)
		}
		if summary["specSha256"] != detail["specSha256"] || summary["specVersion"] != detail["specVersion"] ||
			summary["readCommand"] != "dws ec spec read --id "+id+" --format json" || summary["readCommand"] != detail["readCommand"] {
			t.Fatalf("catalog and detail disagree for %s: %v", id, summary)
		}
		for _, text := range []string{"先排除", "编造", "AI", "默认仅构建 RAG", "--learning-method wiki", "--learning-method graph", "--learning-method emb --learning-method wiki"} {
			if !strings.Contains(body, text) {
				t.Errorf("incomplete SPEC: %s missing %s", id, text)
			}
		}
		for _, text := range scenario.bodyText {
			if !strings.Contains(body, text) {
				t.Errorf("incomplete SPEC: %s missing %s", id, text)
			}
		}
		inputs := detail["requiredInputs"].([]any)
		if !reflect.DeepEqual(inputs, scenario.inputs) || !reflect.DeepEqual(summary["requiredInputs"], inputs) {
			t.Fatalf("required inputs: %v", inputs)
		}
		steps := detail["workflow"].([]any)
		if len(steps) != 4 || steps[2].(map[string]any)["confirmationRequired"] != true || len(steps[3].(map[string]any)["completionEvidence"].([]any)) == 0 || len(detail["limitations"].([]any)) == 0 {
			t.Fatalf("missing execution protocol: %v", detail)
		}
		build := steps[3].(map[string]any)
		preconditions := build["preconditions"].([]any)
		if !slices.Contains(preconditions, any(contextCreateReplayGuidance)) {
			t.Fatalf("build does not guide safe create replay: %v", build)
		}
		if scenario.recallPath != "" {
			discover := steps[1].(map[string]any)
			wantCommand := scenario.recallPath + " --help"
			commands := discover["commands"].([]any)
			if len(commands) == 0 || commands[0] != wantCommand {
				t.Fatalf("discovery command = %v, want %q", commands, wantCommand)
			}
			if len(preconditions) < 2 || !strings.Contains(preconditions[1].(string), "dws ec mkdir --space-type "+scenario.spaceType) {
				t.Fatalf("build does not select %s: %v", scenario.spaceType, build)
			}
		}
		if id == "create-personal-space" {
			if !strings.Contains(preconditions[0].(string), "dws ec mkdir --space-type PERSONAL") {
				t.Fatalf("personal build does not select PERSONAL: %v", build)
			}
		}
	}
	page := result["meta"].(map[string]any)["pagination"].(map[string]any)
	if page["endpoint_exhausted"] != true {
		t.Fatalf("default page incomplete: %v", page)
	}
}

func TestCrossPlatformCoverageContextScenarioCursorSnapshotAndBounds(t *testing.T) {
	_, revision := contextScenarioRegistry()
	for _, raw := range []string{"stale:1:1", revision + ":1:0", revision + ":1:2", revision + ":1:-1", revision + ":1:NaN", revision + ":2:1", revision + ":1:1:extra"} {
		t.Run(raw, func(t *testing.T) {
			cursor := base64.RawURLEncoding.EncodeToString([]byte(raw))
			if _, err := contextScenarioOffset(cursor, revision, 1, 2); err == nil {
				t.Fatal("accepted stale or invalid cursor")
			}
		})
	}
	if _, err := contextScenarioOffset(base64.RawURLEncoding.EncodeToString([]byte(revision+":2:1")), revision, 2, 4); err == nil {
		t.Fatal("accepted unaligned offset")
	}
	if isContextScenarioCommand(nil) {
		t.Fatal("nil is not a local scenario leaf")
	}
}

func TestCrossPlatformCoverageContextScenarioRegistryChangeInvalidatesCursor(t *testing.T) {
	_, previous := contextScenarioRegistry()
	cursor := base64.RawURLEncoding.EncodeToString([]byte(previous + ":1:1"))
	testseam.Swap(t, &contextPersonalSpec, contextPersonalSpec+"\nRevision fixture\n")
	_, current := contextScenarioRegistry()
	if current == previous {
		t.Fatal("SPEC content change must change the snapshot")
	}
	if _, err := contextScenarioOffset(cursor, current, 1, 2); err == nil {
		t.Fatal("old snapshot cursor accepted")
	}
}

func TestCrossPlatformCoverageContextScenarioPublishedResultsMatchRuntime(t *testing.T) {
	for _, args := range [][]string{{"ls"}, {"read", "--id", "create-enterprise-space"}, {"read", "--id", "create-team-space"}, {"read", "--id", "create-personal-space"}, {"read", "--id", contextFindSpecID}, {"read", "--id", contextPublicURLSummarySpecID}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			envelope, err := executeContextScenario(t, args...)
			if err != nil {
				t.Fatal(err)
			}
			data := envelope["data"].(map[string]any)
			full := executeSchemaQueryWithRoot(t, newECTrialTestRoot(), "--cli-path", "ec spec "+args[0])
			compact := executeSchemaQueryWithRoot(t, newECTrialTestRoot(), "--cli-path", "ec spec "+args[0], "--compact")
			if !reflect.DeepEqual(full["result"], compact["result"]) {
				t.Fatal("full and compact Result differ")
			}
			result := schemaContractMap(compact["result"])
			compiler := jsonschema.NewCompiler()
			const resource = "https://dws.test/context-scenario-result.json"
			if err := compiler.AddResource(resource, result["data_schema"]); err != nil {
				t.Fatal(err)
			}
			schema, err := compiler.Compile(resource)
			if err != nil {
				t.Fatal(err)
			}
			if err := schema.Validate(data); err != nil {
				t.Fatalf("runtime violates published Result: %v", err)
			}
			for field := range data {
				invalid := maps.Clone(data)
				delete(invalid, field)
				if err := schema.Validate(invalid); err == nil {
					t.Errorf("schema accepted missing required %s", field)
				}
			}
		})
	}
}

func TestCrossPlatformCoverageContextPublicURLSummarySpec(t *testing.T) {
	got, err := executeContextScenario(t, "read", "--id", contextPublicURLSummarySpecID)
	if err != nil {
		t.Fatal(err)
	}
	detail := got["data"].(map[string]any)
	body := detail["specMarkdown"].(string)
	digest := sha256.Sum256([]byte(body))
	if body != contextPublicURLSummarySpec || detail["specSha256"] != hex.EncodeToString(digest[:]) ||
		detail["specVersion"] != "V2" || detail["workflowVersion"] != float64(2) ||
		!reflect.DeepEqual(detail["requiredInputs"], []any{"url", "summaryRequest"}) {
		t.Fatalf("unexpected public link scenario metadata: %v", detail)
	}
	steps := detail["workflow"].([]any)
	if len(steps) != 4 {
		t.Fatalf("unexpected workflow: %v", steps)
	}
	match, create, save := steps[1].(map[string]any), steps[2].(map[string]any), steps[3].(map[string]any)
	if match["id"] != "match" || match["confirmationRequired"] != false ||
		!slices.Contains(match["commands"].([]any), any("dws ec ls --space-type PERSONAL --format json")) ||
		create["id"] != "create" || create["confirmationRequired"] != true ||
		!slices.Contains(create["commands"].([]any), any("dws ec mkdir --space-type PERSONAL --help")) ||
		save["id"] != "save" || save["confirmationRequired"] != true {
		t.Fatalf("unexpected match, create or write contract: %v", steps)
	}
}

func TestCrossPlatformCoverageContextFindBestPractice(t *testing.T) {
	got, err := executeContextScenario(t, "read", "--id", contextFindSpecID)
	if err != nil {
		t.Fatal(err)
	}
	detail := got["data"].(map[string]any)
	if detail["readCommand"] != contextFindSpecReadCommand || detail["specVersion"] != "V4" ||
		!reflect.DeepEqual(detail["requiredInputs"], []any{}) {
		t.Fatalf("unexpected retrieval metadata: %v", detail)
	}
	first := detail["workflow"].([]any)[0].(map[string]any)
	conditions := fmt.Sprint(first["preconditions"])
	if !strings.Contains(conditions, "--query、--type 或 --filters") || !strings.Contains(conditions, "ec search") {
		t.Fatalf("missing route-specific inputs: %v", first)
	}
	body := detail["specMarkdown"].(string)
	for _, want := range []string{"--query", "--context-set", "--source", "raw", "wiki", "适用场景", "\n> 检索结果来自【企业上下文】\n", "未采纳证据", "渐进式查询", "一次追问一个未确认的问题", "syncStatus=RUNNING", "dws ec wiki stat", "不能证明知识不存在", "节选", "原文上下文", "learningMethods", "--read-ref", "--learning-method emb", "--learning-method wiki", "--learning-method graph", "CAPABILITY_DISABLED", "graph-expand"} {
		if !strings.Contains(body, want) {
			t.Errorf("retrieval SPEC missing %q", want)
		}
	}
	wire, err := json.Marshal(detail)
	if err != nil {
		t.Fatal(err)
	}
	for _, unwanted := range []string{"MCP", "HSF", "10780", "context_graph_ask", "payload.", "routeResults", "ragResult", "DEPENDENCY_UNAVAILABLE"} {
		if bytes.Contains(wire, []byte(unwanted)) {
			t.Errorf("retrieval SPEC exposes implementation detail %q", unwanted)
		}
	}
	for _, step := range detail["workflow"].([]any) {
		if step.(map[string]any)["confirmationRequired"] != false {
			t.Fatal("read-only retrieval should proceed without a write confirmation")
		}
	}
	help := executeHelpOutputWithRoot(t, newECTrialTestRoot(), "ec", "search", "--help")
	if !strings.Contains(help, contextFindSpecReadCommand) || !strings.Contains(help, "Wiki 未命中") {
		t.Fatalf("search help omits Wiki guidance or SPEC: %s", help)
	}
}

func TestCrossPlatformCoverageContextScenarioPagination(t *testing.T) {
	first, err := executeContextScenario(t, "ls", "--page-size", "2")
	if err != nil {
		t.Fatal(err)
	}
	page := first["meta"].(map[string]any)["pagination"].(map[string]any)
	if page["endpoint_exhausted"] != false {
		t.Fatalf("first page: %v", page)
	}
	cursor := page["next_token"].(string)
	second, err := executeContextScenario(t, "ls", "--page-size", "2", "--cursor", cursor)
	if err != nil {
		t.Fatal(err)
	}
	firstItems := first["data"].(map[string]any)["items"].([]any)
	secondItems := second["data"].(map[string]any)["items"].([]any)
	secondPage := second["meta"].(map[string]any)["pagination"].(map[string]any)
	if len(firstItems) != 2 || len(secondItems) != 2 || secondItems[0].(map[string]any)["id"] != "create-personal-space" ||
		secondItems[1].(map[string]any)["id"] != contextFindSpecID ||
		secondPage["endpoint_exhausted"] != false {
		t.Fatal("unexpected second page of scenario summaries")
	}
	third, err := executeContextScenario(t, "ls", "--page-size", "2", "--cursor", secondPage["next_token"].(string))
	if err != nil {
		t.Fatal(err)
	}
	thirdItems := third["data"].(map[string]any)["items"].([]any)
	if len(thirdItems) != 2 || thirdItems[0].(map[string]any)["id"] != contextPublicURLSummarySpecID ||
		thirdItems[1].(map[string]any)["id"] != contextSpaceUpgradeSpecID ||
		third["meta"].(map[string]any)["pagination"].(map[string]any)["endpoint_exhausted"] != true {
		t.Fatal("unexpected last page of scenario summaries")
	}
	_, err = executeContextScenario(t, "ls", "--page-size", "1", "--cursor", cursor)
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Category != apperrors.CategoryValidation {
		t.Fatalf("cross-size cursor accepted: %v", err)
	}
}

func TestCrossPlatformCoverageContextScenarioValidation(t *testing.T) {
	for _, args := range [][]string{
		{"read"}, {"read", "--id", ""}, {"read", "--id", "../../secret"}, {"read", "--id", "unknown"},
		{"read", "--unknown"}, {"read", "extra"}, {"ls", "--page-size", "0"}, {"ls", "--page-size", "101"},
		{"ls", "--page-size", "NaN"}, {"ls", "--cursor", "bad"}, {"ls", "--cursor", " "},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			_, err := executeContextScenario(t, args...)
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.Category != apperrors.CategoryValidation {
				t.Fatalf("expected validation error: %v", err)
			}
			if len(args) > 2 && args[1] == "--id" && args[2] != "" && (!strings.Contains(typed.Hint, "spec ls") || !strings.Contains(typed.Hint, "dws ec -h")) {
				t.Fatalf("missing recovery: %+v", typed)
			}
		})
	}
}

func TestCrossPlatformCoverageContextScenarioOfflineThroughEditionRoot(t *testing.T) {
	previous := edition.Get()
	hooks := *previous
	hooks.AfterPersistentPreRun = func(*cobra.Command, []string) error { return apperrors.NewAuth("business login required") }
	edition.Override(&hooks)
	t.Cleanup(func() { edition.Override(previous) })
	for _, args := range [][]string{{"ls"}, {"read", "--id", "create-enterprise-space"}, {"read", "--id", "create-team-space"}, {"read", "--id", "create-personal-space"}, {"read", "--id", contextFindSpecID}, {"read", "--id", contextPublicURLSummarySpecID}} {
		if _, err := executeContextScenario(t, args...); err != nil {
			t.Fatal(err)
		}
	}
	root := newECTrialTestRoot()
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.SetArgs([]string{"ec", "ls", "--format", "json"})
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "business login required") {
		t.Fatalf("business hook bypassed: %v", err)
	}
}

func TestCrossPlatformCoverageContextScenarioHelpAndSchema(t *testing.T) {
	for _, path := range []string{"ec", "ec spec", "ec spec ls", "ec spec read"} {
		root := newECTrialTestRoot()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetErr(io.Discard)
		root.SetArgs(append(strings.Fields(path), "-h"))
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"query", "spec ls", "spec read", "SPEC", "dws ec -h", "不得因此中止"} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("%s Help missing %s", path, want)
			}
		}
	}
	root := newECTrialTestRoot()
	snapshot := schemaContractPayloadForBoundCanonicals(t, root, "ec.scenario_list", "ec.scenario_get")
	for canonical, tool := range snapshot.Tools {
		if tool["effect"] != "read" || tool["risk"] != "low" || tool["confirmation"] != "not_required" || tool["idempotency"] != "idempotent" || tool["interface_mode"] != "local" || tool["result"] == nil {
			t.Fatalf("invalid local contract %s: %v", canonical, tool)
		}
		result := schemaContractMap(tool["result"])
		schema := schemaContractMap(result["data_schema"])
		if len(schemaContractMap(schema["properties"])) == 0 {
			t.Fatalf("missing result properties: %v", result)
		}
	}
}
