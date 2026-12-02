// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
package chat

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
)

// runResourceFolderTest 执行 chat +messages-resource-folder 并捕获统一信封输出。
func runResourceFolderTest(t *testing.T, f *mgetTestCaller, args ...string) (map[string]any, error) {
	t.Helper()
	helpers.InitDeps(f)
	root := newPlatformCoverageRoot()
	var buf bytes.Buffer
	root.SetOut(&buf)
	root.SetArgs(append([]string{"chat", "+messages-resource-folder"}, args...))
	err := root.Execute()
	out := map[string]any{}
	if buf.Len() > 0 {
		if e := json.Unmarshal(buf.Bytes(), &out); e != nil {
			t.Fatal(e)
		}
	}
	return out, err
}

// resourceFolderSuccessFixture 是 complete=true 的一次完整浏览。
var resourceFolderSuccessFixture = map[string]any{
	"complete":   true,
	"truncated":  false,
	"stopReason": "none",
	"root":       map[string]any{"fileId": "dentry-9", "name": "项目资料", "type": "folder"},
	"children": []any{
		map[string]any{"fileId": "child-1", "name": "设计稿", "type": "folder"},
	},
}

func TestCrossPlatformCoverageMessagesResourceFolderRequiresFolder(t *testing.T) {
	f := &mgetTestCaller{call: func(string, map[string]any) (map[string]any, error) {
		t.Fatal("must not call MCP without --folder")
		return nil, nil
	}}
	out, err := runResourceFolderTest(t, f)
	if err == nil {
		t.Fatalf("expected required folder validation error, got %#v", out)
	}
	if !strings.Contains(err.Error(), "--folder") {
		t.Fatalf("validation message = %v", err)
	}
	if len(f.calls) != 0 {
		t.Fatalf("unexpected MCP calls: %#v", f.calls)
	}
}

func TestCrossPlatformCoverageMessagesResourceFolderRejectsBlankAndMessageTargets(t *testing.T) {
	for _, args := range [][]string{
		{"--folder", "  "},
		{"--message-id", "msg-1"},
		{"--folder", "dentry-1", "--open-conversation-id", "cid-1"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			f := &mgetTestCaller{call: func(string, map[string]any) (map[string]any, error) {
				t.Fatal("invalid target must not call MCP")
				return nil, nil
			}}
			if _, err := runResourceFolderTest(t, f, args...); err == nil {
				t.Fatal("expected validation error")
			}
			if len(f.calls) != 0 {
				t.Fatalf("unexpected MCP calls: %#v", f.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageMessagesResourceFolderNormalizesFolderURL(t *testing.T) {
	f := &mgetTestCaller{call: func(tool string, args map[string]any) (map[string]any, error) {
		if tool != "im/list_message_resource_folder" {
			t.Fatalf("unexpected tool %q", tool)
		}
		want := map[string]any{"folder": "dentry-9", "recursive": false}
		if !reflect.DeepEqual(args, want) {
			t.Fatalf("args = %#v, want %#v", args, want)
		}
		return resourceFolderSuccessFixture, nil
	}}
	out, err := runResourceFolderTest(t, f,
		"--folder", "https://space.dingtalk.com/space?dentryUuid=dentry-9&spaceId=sp1")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 1 {
		t.Fatalf("calls = %d", len(f.calls))
	}
	assertResourceFolderSuccessEnvelope(t, out)
}

func TestCrossPlatformCoverageMessagesResourceFolderNormalizesAlidocsURL(t *testing.T) {
	f := &mgetTestCaller{call: func(tool string, args map[string]any) (map[string]any, error) {
		if tool != "im/list_message_resource_folder" {
			t.Fatalf("unexpected tool %q", tool)
		}
		want := map[string]any{"folder": "dentry-9", "recursive": false}
		if !reflect.DeepEqual(args, want) {
			t.Fatalf("args = %#v, want %#v", args, want)
		}
		return resourceFolderSuccessFixture, nil
	}}
	out, err := runResourceFolderTest(t, f,
		"--folder", "https://alidocs.dingtalk.com/i/nodes/dentry-9/?from=share#folder")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 1 {
		t.Fatalf("calls = %d, want exactly one MCP call", len(f.calls))
	}
	assertResourceFolderSuccessEnvelope(t, out)
}

func TestCrossPlatformCoverageMessagesResourceFolderOmitsEmptyParamsAndDefaultsRecursive(t *testing.T) {
	t.Run("recursive defaults to false and empty params are omitted", func(t *testing.T) {
		f := &mgetTestCaller{call: func(tool string, args map[string]any) (map[string]any, error) {
			if tool != "im/list_message_resource_folder" {
				t.Fatalf("unexpected tool %q", tool)
			}
			want := map[string]any{"folder": "dentry-1", "recursive": false}
			if !reflect.DeepEqual(args, want) {
				t.Fatalf("args = %#v, want %#v", args, want)
			}
			return resourceFolderSuccessFixture, nil
		}}
		out, err := runResourceFolderTest(t, f, "--folder", "dentry-1")
		if err != nil {
			t.Fatal(err)
		}
		assertResourceFolderSuccessEnvelope(t, out)
	})
	t.Run("--recursive is forwarded verbatim", func(t *testing.T) {
		f := &mgetTestCaller{call: func(tool string, args map[string]any) (map[string]any, error) {
			want := map[string]any{"folder": "dentry-1", "recursive": true}
			if !reflect.DeepEqual(args, want) {
				t.Fatalf("args = %#v, want %#v", args, want)
			}
			return resourceFolderSuccessFixture, nil
		}}
		out, err := runResourceFolderTest(t, f, "--folder", "dentry-1", "--recursive")
		if err != nil {
			t.Fatal(err)
		}
		assertResourceFolderSuccessEnvelope(t, out)
	})
}

func TestCrossPlatformCoverageMessagesResourceFolderDryRunAllowsListPrefixReadTool(t *testing.T) {
	f := &mgetTestCaller{call: func(tool string, args map[string]any) (map[string]any, error) {
		if tool != "im/list_message_resource_folder" {
			t.Fatalf("unexpected tool %q", tool)
		}
		if args["folder"] != "dentry-1" {
			t.Fatalf("args = %#v", args)
		}
		return resourceFolderSuccessFixture, nil
	}}
	f.dryRun = true
	out, err := runResourceFolderTest(t, f, "--dry-run", "--folder", "dentry-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 1 {
		t.Fatalf("dry-run read resolution must still call the list_ tool, calls = %d", len(f.calls))
	}
	assertResourceFolderSuccessEnvelope(t, out)
}

// assertResourceFolderSuccessEnvelope 断言统一信封 success 渲染。
func assertResourceFolderSuccessEnvelope(t *testing.T, envelope map[string]any) {
	t.Helper()
	if envelope["ok"] != true || envelope["outcome"] != "success" {
		t.Fatalf("envelope = %#v", envelope)
	}
	data, ok := envelope["data"].(map[string]any)
	if !ok {
		t.Fatalf("data = %#v", envelope["data"])
	}
	if data["complete"] != true || data["truncated"] != false || data["stopReason"] != "none" {
		t.Fatalf("data = %#v", data)
	}
	root := data["root"].(map[string]any)
	if root["fileId"] != "dentry-9" || root["name"] != "项目资料" {
		t.Fatalf("root = %#v", root)
	}
	children := data["children"].([]any)
	if len(children) != 1 || children[0].(map[string]any)["fileId"] != "child-1" {
		t.Fatalf("children = %#v", children)
	}
}

func TestCrossPlatformCoverageMessagesResourceFolderPartialMapsNodeErrors(t *testing.T) {
	f := &mgetTestCaller{call: func(tool string, args map[string]any) (map[string]any, error) {
		if tool != "im/list_message_resource_folder" {
			t.Fatalf("unexpected tool %q", tool)
		}
		return map[string]any{
			"complete":   false,
			"truncated":  true,
			"stopReason": "error",
			"root":       map[string]any{"fileId": "dentry-1", "name": "项目资料", "type": "folder"},
			"children":   []any{map[string]any{"fileId": "child-1", "type": "folder"}},
			"errors": []any{
				map[string]any{"fileId": "node-2", "stage": "list", "errorCode": "FORBIDDEN", "errorMsg": "无权限访问子节点"},
			},
		}, nil
	}}
	out, err := runResourceFolderTest(t, f, "--folder", "dentry-1")
	if err != nil {
		t.Fatal(err)
	}
	if out["ok"] != false || out["outcome"] != "partial_failure" {
		t.Fatalf("envelope = %#v", out)
	}
	if out["error"] != nil {
		t.Fatalf("partial must not carry a top-level error: %#v", out)
	}
	data := out["data"].(map[string]any)
	if data["total"] != float64(2) {
		t.Fatalf("total = %#v", data["total"])
	}
	succeeded := data["succeeded"].([]any)
	if len(succeeded) != 1 {
		t.Fatalf("succeeded = %#v", succeeded)
	}
	snapshot := succeeded[0].(map[string]any)
	if snapshot["complete"] != false || snapshot["stopReason"] != "error" || snapshot["truncated"] != true {
		t.Fatalf("snapshot = %#v", snapshot)
	}
	failed := data["failed"].([]any)
	if len(failed) != 1 {
		t.Fatalf("failed = %#v", failed)
	}
	entry := failed[0].(map[string]any)
	if entry["id"] != "node:list:node-2" {
		t.Fatalf("failed entry = %#v", entry)
	}
	errInfo := entry["error"].(map[string]any)
	if errInfo["message"] != "无权限访问子节点" || errInfo["upstream_code"] != "FORBIDDEN" {
		t.Fatalf("error info = %#v", errInfo)
	}
	if len(data["unknown"].([]any)) != 0 {
		t.Fatalf("unknown channel must stay empty: %#v", data)
	}
}

// TestCrossPlatformCoverageMessagesResourceFolderTruncatedWithoutErrorsSucceeds
// 覆盖纯预算/深度截断（complete=false、errors 为空）：按 unified-command-framework
// 定义 partial 需存在失败或未知项，纯截断不属于失败，应走 success 并原样保留
// truncated/stopReason 完整性披露。
func TestCrossPlatformCoverageMessagesResourceFolderTruncatedWithoutErrorsSucceeds(t *testing.T) {
	f := &mgetTestCaller{call: func(tool string, args map[string]any) (map[string]any, error) {
		if tool != "im/list_message_resource_folder" {
			t.Fatalf("unexpected tool %q", tool)
		}
		return map[string]any{
			"complete":   false,
			"truncated":  true,
			"stopReason": "budget",
			"root":       map[string]any{"fileId": "dentry-1", "name": "项目资料", "type": "folder"},
			"children":   []any{},
			"errors":     []any{},
		}, nil
	}}
	out, err := runResourceFolderTest(t, f, "--folder", "dentry-1")
	if err != nil {
		t.Fatal(err)
	}
	if out["ok"] != true || out["outcome"] != "success" {
		t.Fatalf("envelope = %#v", out)
	}
	data, ok := out["data"].(map[string]any)
	if !ok {
		t.Fatalf("data = %#v", out["data"])
	}
	if data["complete"] != false || data["truncated"] != true || data["stopReason"] != "budget" {
		t.Fatalf("truncation disclosure lost: %#v", data)
	}
	if _, hasFailed := data["failed"]; hasFailed {
		t.Fatalf("success envelope must not carry partial channels: %#v", data)
	}
}

func TestCrossPlatformCoverageMessagesResourceFolderCallerErrorFails(t *testing.T) {
	f := &mgetTestCaller{call: func(string, map[string]any) (map[string]any, error) {
		return nil, apperrors.NewAuth("expired")
	}}
	out, err := runResourceFolderTest(t, f, "--folder", "dentry-1")
	if err == nil {
		t.Fatalf("expected caller error, got %#v", out)
	}
	if len(out) != 0 {
		t.Fatalf("failure must not emit an envelope: %#v", out)
	}
}
