// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
package helpers

import (
	"errors"
	"reflect"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestCrossPlatformCoverageChatMessageResourceFolderRemoved(t *testing.T) {
	root := newChatCommand()
	cmd, _, err := root.Find([]string{"message", "resource-folder"})
	if err == nil && cmd != nil && cmd.Name() == "resource-folder" {
		t.Fatal("removed resource-folder leaf remains registered")
	}
}

func TestCrossPlatformCoverageNormalizeMessageResourceFolderTargetForms(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"empty", "", ""},
		{"blank", "  ", ""},
		{"plain passthrough", "dentry-plain", "dentry-plain"},
		{"query dentryUuid", "https://space.dingtalk.com/space?dentryUuid=dentry-9&spaceId=sp1", "dentry-9"},
		{"query folderId wins over path", "https://x.com/drive/folder/path-id?folderId=query-id", "query-id"},
		{"path folder segment", "https://alidoc.dingtalk.com/drive/folder/fabc123", "fabc123"},
		{"path folders segment", "https://alidoc.dingtalk.com/drive/folders/fabc456", "fabc456"},
		{"alidocs node path", "https://alidocs.dingtalk.com/i/nodes/node-9", "node-9"},
		{"alidocs node path", "https://alidocs.dingtalk.com/i/nodes/node-9", "node-9"},
		{"alidocs share query", "https://alidocs.dingtalk.com/i/nodes/node-9?from=share&spaceId=space-1", "node-9"},
		{"alidocs trailing slash and fragment", "https://alidocs.dingtalk.com/i/nodes/node-9/#folder", "node-9"},
		{"alidocs escaped node ID", "https://alidocs.dingtalk.com/i/nodes/node%2D9", "node-9"},
		{"query folderId wins over alidocs path", "https://alidocs.dingtalk.com/i/nodes/path-id?folderId=query-id", "query-id"},
		{"alidocs missing node ID", "https://alidocs.dingtalk.com/i/nodes/", "https://alidocs.dingtalk.com/i/nodes/"},
		{"alidocs empty node ID", "https://alidocs.dingtalk.com/i/nodes//?spaceId=space-1", "https://alidocs.dingtalk.com/i/nodes//?spaceId=space-1"},
		{"unrelated nodes path", "https://alidocs.dingtalk.com/other/nodes/node-9", "https://alidocs.dingtalk.com/other/nodes/node-9"},
		{"path without folder segment", "https://x.com/a/b", "https://x.com/a/b"},
		{"trailing slash only", "https://x.com/folder/", "https://x.com/folder/"},
		{"non-http scheme passthrough", "mailto:dentry-1", "mailto:dentry-1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := NormalizeMessageResourceFolderTarget(tc.raw); got != tc.want {
				t.Fatalf("NormalizeMessageResourceFolderTarget(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestCrossPlatformCoverageUnwrapMessageResourceFolderPayloadForms(t *testing.T) {
	t.Run("nil payload becomes empty map", func(t *testing.T) {
		plain := UnwrapMessageResourceFolderPayload(nil)
		if plain == nil || len(plain) != 0 {
			t.Fatalf("unwrap(nil) = %#v, want empty non-nil map", plain)
		}
	})
	t.Run("top-level complete returns as-is", func(t *testing.T) {
		data := map[string]any{"complete": false, "x": 1}
		if got := UnwrapMessageResourceFolderPayload(data); !reflect.DeepEqual(got, data) {
			t.Fatalf("unwrap = %#v, want original %#v", got, data)
		}
	})
	t.Run("nested result with complete", func(t *testing.T) {
		nested := map[string]any{"complete": true, "root": map[string]any{"fileId": "d1"}}
		data := map[string]any{"result": nested}
		if got := UnwrapMessageResourceFolderPayload(data); !reflect.DeepEqual(got, nested) {
			t.Fatalf("unwrap = %#v, want nested %#v", got, nested)
		}
	})
	t.Run("nested data with complete after result without", func(t *testing.T) {
		nested := map[string]any{"complete": true}
		data := map[string]any{"result": map[string]any{"foo": 1}, "data": nested}
		if got := UnwrapMessageResourceFolderPayload(data); !reflect.DeepEqual(got, nested) {
			t.Fatalf("unwrap = %#v, want nested %#v", got, nested)
		}
	})
	t.Run("unrecognized shape returns original", func(t *testing.T) {
		data := map[string]any{"foo": 1}
		if got := UnwrapMessageResourceFolderPayload(data); !reflect.DeepEqual(got, data) {
			t.Fatalf("unwrap = %#v, want original %#v", got, data)
		}
	})
}

func TestCrossPlatformCoverageMessageResourceFolderCommandResultOutcomes(t *testing.T) {
	t.Run("nil payload is a contract violation and fails closed", func(t *testing.T) {
		result := MessageResourceFolderCommandResult(nil)
		if result.Outcome() != output.OutcomeFailure {
			t.Fatalf("outcome = %#v, want failure", result.Outcome())
		}
		if result.Data() != nil {
			t.Fatalf("failure data = %#v, want nil", result.Data())
		}
	})
	t.Run("truncated snapshot without node errors succeeds and keeps disclosure", func(t *testing.T) {
		payload := map[string]any{
			"complete": false, "truncated": true, "stopReason": "budget",
			"root": map[string]any{"fileId": "d1"}, "children": []any{}, "errors": []any{},
		}
		result := MessageResourceFolderCommandResult(payload)
		if result.Outcome() != output.OutcomeSuccess {
			t.Fatalf("outcome = %#v, want success", result.Outcome())
		}
		data, ok := result.Data().(map[string]any)
		if !ok {
			t.Fatalf("data = %#v, want payload map", result.Data())
		}
		if data["truncated"] != true || data["stopReason"] != "budget" {
			t.Fatalf("truncation disclosure lost: %#v", data)
		}
	})
	t.Run("node errors keep the unified partial envelope", func(t *testing.T) {
		payload := map[string]any{
			"complete": false, "truncated": true, "stopReason": "error",
			"errors": []any{map[string]any{"fileId": "n1", "stage": "list", "errorMsg": "无权限"}},
		}
		result := MessageResourceFolderCommandResult(payload)
		if result.Outcome() != output.OutcomePartialFailure {
			t.Fatalf("outcome = %#v, want partial_failure", result.Outcome())
		}
		partial, ok := result.Data().(*output.PartialData)
		if !ok {
			t.Fatalf("data = %#v, want *output.PartialData", result.Data())
		}
		if partial.Total != 2 || len(partial.Succeeded) != 1 || len(partial.Failed) != 1 || len(partial.Unknown) != 0 {
			t.Fatalf("partial = %#v", partial)
		}
	})
}

func TestCrossPlatformCoverageMessageResourceFolderPartialFailuresEdgeShapes(t *testing.T) {
	payload := map[string]any{"errors": []any{
		"junk",
		map[string]any{"fileId": "n1", "stage": "list"},
		map[string]any{"fileId": "n1", "stage": "list"},
		map[string]any{"stage": "resolve", "fileId": 123, "errorCode": 456},
	}}
	entries := messageResourceFolderPartialFailures(payload)
	if len(entries) != 3 {
		t.Fatalf("entries = %#v, want 3 (non-map item skipped)", entries)
	}
	if entries[0].ID != "node:list:n1" {
		t.Fatalf("entries[0].ID = %q", entries[0].ID)
	}
	if entries[1].ID != "node:list:n1:1" {
		t.Fatalf("duplicate id = %q, want suffixed", entries[1].ID)
	}
	third := entries[2]
	if third.ID != "node:resolve" {
		t.Fatalf("non-string fileId id = %q, want node:resolve", third.ID)
	}
	if third.Error.UpstreamCode != "" {
		t.Fatalf("non-string errorCode = %q, want empty", third.Error.UpstreamCode)
	}
	if third.Error.Message != "下层节点读取失败且未返回错误说明" {
		t.Fatalf("default message = %q", third.Error.Message)
	}
	if entries[0].Error.Message != "下层节点读取失败且未返回错误说明" {
		t.Fatalf("missing errorMsg message = %q", entries[0].Error.Message)
	}
}

func TestCrossPlatformCoverageMessageResourceFolderCommandResultPartialInvariantFailure(t *testing.T) {
	testseam.Swap(t, &newMessageResourceFolderPartialData, func(int, []any, []output.PartialFailedEntry, []output.PartialUnknownEntry) (*output.PartialData, error) {
		return nil, errors.New("injected partial invariant failure")
	})
	result := MessageResourceFolderCommandResult(map[string]any{
		"complete": false,
		"errors":   []any{map[string]any{"fileId": "n1", "stage": "list"}},
	})
	if result.Outcome() != output.OutcomeFailure {
		t.Fatalf("outcome = %#v, want failure", result.Outcome())
	}
	if result.Data() != nil {
		t.Fatalf("failure data = %#v, want nil", result.Data())
	}
}
