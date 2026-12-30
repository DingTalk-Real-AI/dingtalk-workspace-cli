// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/spf13/cobra"
)

func executeContextInit(t *testing.T, args ...string) (map[string]any, error) {
	t.Helper()
	defer CloseFileLogger()
	root := newECTrialTestRoot()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(io.Discard)
	root.SetArgs(append([]string{"ec", "memory", "link", "--format", "json"}, args...))
	if err := root.Execute(); err != nil {
		return nil, err
	}
	var envelope map[string]any
	if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
		t.Fatalf("invalid init envelope: %v: %s", err, out.String())
	}
	if envelope["ok"] != true || envelope["outcome"] != "success" {
		t.Fatalf("init failed: %v", envelope)
	}
	return envelope, nil
}

func TestCrossPlatformCoverageContextInitCreatesIndependentMemoryOffline(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config with spaces")
	t.Setenv("DWS_CONFIG_DIR", config)
	previous := edition.Get()
	hooks := *previous
	hooks.AfterPersistentPreRun = func(*cobra.Command, []string) error { return apperrors.NewAuth("login must not run") }
	edition.Override(&hooks)
	t.Cleanup(func() { edition.Override(previous) })
	got, err := executeContextInit(t)
	if err != nil {
		t.Fatal(err)
	}
	data := got["data"].(map[string]any)
	if data["localMemoryReady"] != true || data["hostMemoryStatus"] != "agent_action_required" {
		t.Fatalf("invalid readiness: %v", data)
	}
	for field, name := range map[string]string{"readmePath": "README.md", "memoryPath": "MEMORY.md"} {
		want := filepath.Join(config, "context", name)
		if data[field] != want {
			t.Fatalf("%s: %v != %s", field, data[field], want)
		}
		body, err := os.ReadFile(want)
		if err != nil || len(body) == 0 || !strings.Contains(string(body), contextReplyGuidance) || !strings.Contains(string(body), contextFindSpecReadCommand) || !strings.Contains(string(body), contextServiceFailureReportGuidance) || !strings.Contains(string(body), contextMemoryAvailabilityGuidance) {
			t.Fatalf("missing independent %s: %s: %v", name, body, err)
		}
		info, err := os.Stat(want)
		if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
			t.Fatalf("file permissions: %v, %v", info, err)
		}
	}
	instruction := data["memoryInstruction"].(map[string]any)
	if instruction["version"] != float64(11) {
		t.Fatalf("missing current memory instruction version: %v", instruction["version"])
	}
	steps, _ := data["agentNextSteps"].([]any)
	stepsText := fmt.Sprint(steps)
	memoryPath := data["memoryPath"].(string)
	readmePath := data["readmePath"].(string)
	for _, want := range []string{"独立文件入口", "无需用户", "原生 memory", "回读", memoryPath, readmePath, `"` + memoryPath + `"`, `"` + readmePath + `"`} {
		if !strings.Contains(stepsText, want) {
			t.Errorf("Agent next steps missing %q: %s", want, stepsText)
		}
	}
	text := instruction["content"].(string)
	if !strings.HasPrefix(text, contextMemoryAvailabilityGuidance) {
		t.Fatalf("memory must check current EC availability before routing: %s", text)
	}
	for _, want := range []string{"先读取自身记忆", "结合当前 query", "只有匹配时", "渐进式", "索引", "不匹配时", "无需", "工作知识底座", "沉淀知识", "优先使用 dws ec", "dws ec spec ls", "dws ec spec read", "dws ec search", "dws ec tree", "dws ec read", contextFindSpecReadCommand, contextReplyGuidance, contextServiceFailureReportGuidance, contextMemoryLinkCommand, "MEMORY.md", memoryPath, readmePath, `"` + memoryPath + `"`, `"` + readmePath + `"`} {
		if !strings.Contains(text, want) {
			t.Errorf("abstract memory missing %q: %s", want, text)
		}
	}
	for _, unwanted := range []string{"1117", "cs_", "--agent", "Context CLI 项目", "dws ec scenario", "dws ec ask", "dws ec init", "dws ec find", "dws ec grep"} {
		if strings.Contains(text, unwanted) {
			t.Errorf("abstract memory contains outdated or concrete test data: %s", text)
		}
	}
	entries, err := os.ReadDir(filepath.Join(config, "context"))
	if err != nil || len(entries) != 2 || entries[0].Name() != "MEMORY.md" || entries[1].Name() != "README.md" {
		t.Fatalf("unexpected independent memory files: %v, %v", entries, err)
	}
	if !strings.HasPrefix(instruction["key"].(string), "dws-context-routing:") {
		t.Fatalf("missing config-scoped key: %v", instruction)
	}
}

func TestCrossPlatformCoverageContextInitPreservesExistingMemoryAndPreview(t *testing.T) {
	config := t.TempDir()
	t.Setenv("DWS_CONFIG_DIR", config)
	for _, args := range [][]string{{"--dry-run"}, {"--check"}} {
		got, err := executeContextInit(t, args...)
		if err != nil {
			t.Fatal(err)
		}
		if got["data"].(map[string]any)["localMemoryReady"] != false {
			t.Fatalf("preview claimed created memory: %v", got)
		}
		if got["data"].(map[string]any)["hostMemoryStatus"] != "not_requested" {
			t.Fatalf("preview requested a host memory write: %v", got)
		}
		if len(got["data"].(map[string]any)["agentNextSteps"].([]any)) != 0 {
			t.Fatalf("preview published host-write steps: %v", got)
		}
		if _, err := os.Stat(filepath.Join(config, "context")); !os.IsNotExist(err) {
			t.Fatalf("preview wrote files: %v", err)
		}
	}
	first, err := executeContextInit(t)
	if err != nil {
		t.Fatal(err)
	}
	data := first["data"].(map[string]any)
	path := data["memoryPath"].(string)
	old, _ := os.ReadFile(path)
	custom := append(old, []byte("\n## Agent 补充记忆\n保留这段已有内容。\n")...)
	if err := os.WriteFile(path, custom, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{nil, {"--check"}, {"--dry-run"}} {
		next, err := executeContextInit(t, args...)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := os.ReadFile(path)
		if !bytes.Equal(body, custom) || next["data"].(map[string]any)["localMemoryReady"] != true {
			t.Fatalf("existing memory changed: %v, %s", next, body)
		}
		if next["data"].(map[string]any)["memoryInstruction"].(map[string]any)["key"] != data["memoryInstruction"].(map[string]any)["key"] {
			t.Fatal("same configuration changed memory key")
		}
	}
}

func TestCrossPlatformCoverageContextInitRejectsUnsafeFilesAndArguments(t *testing.T) {
	for _, kind := range []string{"directory", "empty", "invalid_utf8", "oversize", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			config := t.TempDir()
			t.Setenv("DWS_CONFIG_DIR", config)
			dir := filepath.Join(config, "context")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "MEMORY.md")
			switch kind {
			case "directory":
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
			case "empty":
				if err := os.WriteFile(path, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			case "invalid_utf8":
				if err := os.WriteFile(path, []byte{255}, 0o600); err != nil {
					t.Fatal(err)
				}
			case "oversize":
				if err := os.WriteFile(path, bytes.Repeat([]byte("x"), (1<<20)+1), 0o600); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				target := filepath.Join(t.TempDir(), "other.md")
				if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, path); err != nil {
					t.Skipf("symlink unavailable: %v", err)
				}
			}
			if _, err := executeContextInit(t); err == nil {
				t.Fatal("accepted invalid existing memory")
			}
		})
	}
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	for _, args := range [][]string{{"--agent", "codex"}, {"extra"}, {"--unknown"}} {
		_, err := executeContextInit(t, args...)
		var typed *apperrors.Error
		if !errors.As(err, &typed) || typed.Category != apperrors.CategoryValidation {
			t.Fatalf("arguments %v: %v", args, err)
		}
	}
}

func TestCrossPlatformCoverageContextInitHelpSchemaAndRouting(t *testing.T) {
	root := newECTrialTestRoot()
	snapshot := schemaContractPayloadForBoundCanonicals(t, root, "ec.init")
	tool := snapshot.Tools["ec.init"]
	if tool["primary_cli_path"] != contextMemoryLinkPath || tool["effect"] != "write" || tool["confirmation"] != "not_required" ||
		tool["interface_mode"] != "local" || tool["result"] == nil || tool["dry_run"] == nil {
		t.Fatalf("init contract mismatch: %v", tool)
	}
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(io.Discard)
	root.SetArgs([]string{"ec", "-h"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{contextMemoryLinkPath, "MEMORY.md", "自身", "无需"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("Help missing %q", want)
		}
	}
}

func TestCrossPlatformCoverageECEntryAndFirstUseGuidance(t *testing.T) {
	root := newECTrialTestRoot()
	entry, _, err := root.Find([]string{"ec"})
	if err != nil || entry == root || entry.Name() != "ec" || entry.Hidden {
		t.Fatalf("ec is not a visible public entry: %v, %v", entry, err)
	}
	if old, _, err := root.Find([]string{"context"}); err == nil && old != root {
		t.Fatal("old command entry remains registered")
	}
	var help bytes.Buffer
	root.SetOut(&help)
	root.SetErr(io.Discard)
	root.SetArgs([]string{"ec", "-h"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	text := help.String()
	remaining := text
	for _, step := range []string{
		"快速开始 · 导入一份本地资料并核对原句",
		"dws ec ls --format json",
		"remaining-pages", "data.succeeded[0].contextSets",
		"dws ec ls --page-size 100 --format json",
		"coverage", "data.succeeded[0].result", "nextCursor",
		`dws ec ls --page-size 100 --cursor "$CURSOR" --format json`,
		"dws ec ls --space-type TEAM --format json",
		"dws ec ls --space-type PERSONAL --page-size 20 --format json",
		"contextSetId", `dws ec stat --context-set "$SPACE_ID" --view metadata --format json`,
		"SPACE_VIEW", "KNOWLEDGE_ADD",
		`dws ec put --context-set "$SPACE_ID" --file "$FILE" --format json`,
		`dws ec task status --operation-id "$OPERATION_ID" --format json`,
		`dws ec item ls --context-set "$SPACE_ID" --name "$(basename "$FILE")" --format json`,
		`dws ec search --context-set "$SPACE_ID" --source raw --query "$SENTENCE" --format json`,
		"data.result.fileId", "itemId", "documentId",
		"INDEX_NOT_READY", "CAPABILITY_DISABLED", "不重复导入",
		`dws ec read --read-ref "$READ_REF" --max-bytes 65536 --format json`,
		`dws ec tree --context-set "$SPACE_ID" --format json`,
		"search 成功（退出码 0）读 data.evidence", "partial_failure（退出码 7）", "data.succeeded[0].result.evidence", "失败时查看 error", "无权读取",
		"dingtalk-ec → 知识接入与检索流程（references/workflows.md）",
		contextFindSpecReadCommand,
		"Usage:",
	} {
		_, rest, found := strings.Cut(remaining, step)
		if !found {
			t.Fatalf("quick start is missing %q or out of order: %s", step, text)
		}
		remaining = rest
	}
	if strings.Contains(text, "dws ec find") || strings.Contains(text, "dws ec grep") {
		t.Fatalf("help still references removed find/grep commands: %s", text)
	}
	check := strings.Index(text, contextMemoryLinkCommand+" --check --format json")
	link := strings.Index(text, contextMemoryLinkCommand+" --format json")
	if check < 0 || link <= check || !strings.Contains(text, "首次接入") || !strings.Contains(text, "入口有效且文件齐全时直接复用") ||
		strings.Contains(text, "dws context") || strings.Contains(text, "dws ec init") {
		t.Fatalf("first-use guidance is missing or stale: %s", text)
	}
	root = newECTrialTestRoot()
	canonicals := []string{"ec.init", "ec.scenario_list", "ec.scenario_get", "ec.set_create", "ec.ask"}
	snapshot := schemaContractPayloadForBoundCanonicals(t, root, canonicals...)
	for canonical, tool := range snapshot.Tools {
		if tool["product_id"] != "ec" || !strings.HasPrefix(schemaContractString(tool["primary_cli_path"]), "ec ") {
			t.Errorf("%s changed identity or kept old entry: %v", canonical, tool)
		}
	}
}

func TestCrossPlatformCoverageECReplyFootnote(t *testing.T) {
	for _, path := range []string{"ec", "ec search", "ec tree", "ec graph-search", "ec graph-expand", "ec read", "ec customer-graph-search", "ec customer-graph-get"} {
		root := newECTrialTestRoot()
		var help bytes.Buffer
		root.SetOut(&help)
		root.SetErr(io.Discard)
		root.SetArgs(append(strings.Fields(path), "-h"))
		if err := root.Execute(); err != nil || !strings.Contains(help.String(), "回复最后一行") || strings.Count(help.String(), "\n> 检索结果来自【企业上下文】\n") != 1 {
			t.Errorf("%s should describe a single source footnote: %v", path, err)
		}
		for _, want := range []string{"文字", "优先展示已核实的原文链接", "优先在对应步骤下展示相关图片", "勿把 readRef 当成网址"} {
			if !strings.Contains(help.String(), want) {
				t.Errorf("%s missing evidence guidance %q", path, want)
			}
		}
	}
}

func TestCrossPlatformCoverageECSpaceSelectionHelp(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	root := newECTrialTestRoot()
	var help bytes.Buffer
	root.SetOut(&help)
	root.SetArgs([]string{"ec", "ls", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"partial_failure", "remaining-pages", "coverage", "仅在本页返回非空 nextCursor",
		`dws ec ls --page-size 100 --cursor "$CURSOR" --format json`,
		"无游标", "dws ec ls --space-type TEAM --format json",
		"dws ec ls --space-type PERSONAL --page-size 20 --format json",
		`dws ec stat --context-set "$SPACE_ID" --view metadata --format json`,
	} {
		if !strings.Contains(help.String(), want) {
			t.Errorf("ec ls help missing %q", want)
		}
	}
}

func TestCrossPlatformCoverageECProductAndGroupSchemaNavigation(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	t.Cleanup(CloseFileLogger)
	for path, level := range map[string]string{
		"ec":                     "product",
		"ec acl":                 "group",
		"ec source":              "group",
		"ec connector":           "group",
		"ec wiki task":           "group",
		"ec spec":                "group",
		"ec memory":              "group",
		"ec task refresh-policy": "group",
	} {
		t.Run(path, func(t *testing.T) {
			root := newECTrialTestRoot()
			var out bytes.Buffer
			root.SetOut(&out)
			root.SetErr(io.Discard)
			root.SetArgs([]string{"schema", path, "--compact", "--format", "json"})
			if err := root.Execute(); err != nil {
				t.Fatalf("schema %s: %v", path, err)
			}
			var payload map[string]any
			if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
				t.Fatal(err)
			}
			if payload["level"] != level {
				t.Fatalf("schema %s: %v", path, payload)
			}
			if level == "product" {
				product, ok := payload["product"].(map[string]any)
				if !ok || product["id"] != "ec" || payload["count"] != float64(expectedECCommandCount) {
					t.Fatalf("ec product registration: %v", payload)
				}
			} else {
				tools, ok := payload["tools"].([]any)
				if !ok || len(tools) == 0 {
					t.Fatalf("empty ec group: %v", payload)
				}
				for _, value := range tools {
					tool, ok := value.(map[string]any)
					if !ok || !strings.HasPrefix(schemaContractString(tool["cli_path"]), path+" ") {
						t.Fatalf("tool outside ec group %s: %v", path, value)
					}
				}
			}
		})
	}
}
