// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func TestCrossPlatformCoverageContextTermLifecycle(t *testing.T) {
	const spaceID = "61a44510-4147-49eb-a4ba-dc8f69d9ca9b"
	const spaceID2 = "7d963bef-e3a0-4255-b3c2-958de17cfaff"
	const termID = "f1aefce0-efe7-44a5-a0b6-53055983c5dd"
	const token = "term-preview-token-fixture"
	const trace = "***term010203"

	dir := t.TempDir()
	t.Chdir(dir)
	csvBody := "术语名称,全称,术语含义,近似关键词,知识空间,术语ID\nEC,Enterprise Context,企业知识底座,知识底座," + spaceID + ",\n"
	csvPath := filepath.Join(dir, "terms.csv")
	xlsxBytes := []byte("PK\x03\x04fixture-xlsx-bytes")
	xlsxPath := filepath.Join(dir, "terms.xlsx")
	if err := os.WriteFile(csvPath, []byte(csvBody), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(xlsxPath, xlsxBytes, 0600); err != nil {
		t.Fatal(err)
	}

	stubRuntime := func(wantTool string, wantArgs map[string]any, resultVal any) func(*contextRuntime) {
		return func(runtime *contextRuntime) {
			runtime.keyFn = func() (string, error) { return "auto-req-key-1", nil }
			runtime.sessionFn = func(_ context.Context, mcpID string, scope []string) (contextSession, error) {
				if mcpID != contextSourceMCPID || len(scope) != 0 {
					t.Fatalf("unexpected session args: mcp=%s scope=%v", mcpID, scope)
				}
				return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
					if tool != wantTool || !reflect.DeepEqual(args, wantArgs) {
						t.Fatalf("unexpected call: got (%s, %#v), want (%s, %#v)", tool, args, wantTool, wantArgs)
					}
					return contextTestResult(t, map[string]any{
						"success": true,
						"traceId": trace,
						"result":  resultVal,
					}), nil
				}}, nil
			}
		}
	}

	t.Run("spaces pagination preserves opaque cursor verbatim", func(t *testing.T) {
		got, err := runContextRefreshTest(t, []string{"term", "spaces", "--cursor", " cur-1 "}, nil,
			stubRuntime(contextTermListSpacesTool, map[string]any{"cursor": " cur-1 "}, map[string]any{
				"items":      []any{map[string]any{"contextSetId": spaceID, "name": "团队测试空间"}},
				"nextCursor": " cur-2 ",
			}))
		if err != nil || got["outcome"] != "success" {
			t.Fatalf("unexpected spaces result: %v %#v", err, got)
		}
		meta, _ := got["meta"].(map[string]any)
		pag, _ := meta["pagination"].(map[string]any)
		if pag["endpoint_exhausted"] != false || pag["next_token"] != " cur-2 " {
			t.Fatalf("unexpected pagination: %#v", meta)
		}
	})

	t.Run("list scoped pagination omits includeGlobal and preserves nullable creatorName", func(t *testing.T) {
		got, err := runContextRefreshTest(t, []string{"term", "ls", "--scope", "space", "--context-set", spaceID, "--keyword", "EC", "--page", "1", "--page-size", "2"}, nil,
			stubRuntime(contextTermListTool, map[string]any{"scope": "SPACE", "contextSetId": spaceID, "keyword": "EC", "page": 1, "pageSize": 2}, map[string]any{
				"total": 3, "page": 1, "pageSize": 2, "hasMore": true, "globalEnabled": true, "canSetSpaceStatus": false, "canEdit": true, "canExport": true,
				"items": []any{map[string]any{
					"termId": termID, "name": "EC", "version": 1,
					"spaces": []any{map[string]any{"contextSetId": spaceID, "name": "空间A", "creatorName": nil, "documentCount": 2}},
				}},
			}))
		if err != nil || got["outcome"] != "success" {
			t.Fatalf("unexpected list result: %v %#v", err, got)
		}
		data, _ := got["data"].(map[string]any)
		if data["globalEnabled"] != true {
			t.Fatalf("expected globalEnabled=true: %#v", data)
		}
		items, _ := data["items"].([]any)
		spaces, _ := items[0].(map[string]any)["spaces"].([]any)
		if _, hasCreator := spaces[0].(map[string]any)["creatorName"]; !hasCreator {
			t.Fatalf("expected nullable creatorName key preserved: %#v", spaces[0])
		}
		meta, _ := got["meta"].(map[string]any)
		pag, _ := meta["pagination"].(map[string]any)
		if pag["endpoint_exhausted"] != false || pag["next_token"] != "2" {
			t.Fatalf("unexpected list pagination: %#v", meta)
		}
	})

	t.Run("list MULTI scope with and without includeGlobal omits contextSetId", func(t *testing.T) {
		gotNoGlobal, err := runContextRefreshTest(t, []string{
			"term", "ls", "--scope", "multi", "--context-sets", spaceID + "," + spaceID2, "--page", "1", "--page-size", "10",
		}, nil, stubRuntime(contextTermListTool, map[string]any{
			"scope": "MULTI", "contextSetIds": []string{spaceID, spaceID2}, "page": 1, "pageSize": 10,
		}, map[string]any{
			"total": 1, "page": 1, "pageSize": 10, "hasMore": false, "globalEnabled": true,
			"items": []any{map[string]any{"termId": termID, "name": "EC"}},
		}))
		if err != nil || gotNoGlobal["outcome"] != "success" {
			t.Fatalf("unexpected MULTI without includeGlobal: %v %#v", err, gotNoGlobal)
		}

		gotWithGlobalTrue, err := runContextRefreshTest(t, []string{
			"term", "ls", "--scope", "MULTI", "--context-sets", spaceID, "--context-sets", spaceID2, "--include-global",
		}, nil, stubRuntime(contextTermListTool, map[string]any{
			"scope": "MULTI", "contextSetIds": []string{spaceID, spaceID2}, "includeGlobal": true,
		}, map[string]any{
			"total": 2, "hasMore": false, "globalEnabled": true,
			"items": []any{map[string]any{"termId": termID, "name": "EC"}},
		}))
		if err != nil || gotWithGlobalTrue["outcome"] != "success" {
			t.Fatalf("unexpected MULTI with includeGlobal=true: %v %#v", err, gotWithGlobalTrue)
		}

		gotWithGlobalFalse, err := runContextRefreshTest(t, []string{
			"term", "ls", "--scope", "MULTI", "--context-sets", spaceID, "--include-global=false",
		}, nil, stubRuntime(contextTermListTool, map[string]any{
			"scope": "MULTI", "contextSetIds": []string{spaceID}, "includeGlobal": false,
		}, map[string]any{
			"total": 1, "hasMore": false, "globalEnabled": true,
			"items": []any{},
		}))
		if err != nil || gotWithGlobalFalse["outcome"] != "success" {
			t.Fatalf("unexpected MULTI with includeGlobal=false: %v %#v", err, gotWithGlobalFalse)
		}
	})

	t.Run("list default exhausted omits includeGlobal and contextSetIds", func(t *testing.T) {
		got, err := runContextRefreshTest(t, []string{"term", "ls"}, nil,
			stubRuntime(contextTermListTool, map[string]any{}, map[string]any{
				"total": 1, "hasMore": false, "globalEnabled": false,
				"items": []any{map[string]any{"termId": termID, "name": "EC"}},
			}))
		if err != nil || got["outcome"] != "success" {
			t.Fatalf("unexpected list result: %v %#v", err, got)
		}
		meta, _ := got["meta"].(map[string]any)
		pag, _ := meta["pagination"].(map[string]any)
		if pag["endpoint_exhausted"] != true {
			t.Fatalf("expected exhausted pagination: %#v", meta)
		}
	})

	t.Run("global-status ENABLED and DISABLED omit space and term identifiers", func(t *testing.T) {
		for _, tc := range []struct {
			input, wantStatus string
			boolResult        bool
			reqFlag           []string
			wantReqID         string
		}{
			{"enabled", "ENABLED", true, nil, "auto-req-key-1"},
			{"DISABLED", "DISABLED", false, []string{"--request-id", "req-global-2"}, "req-global-2"},
		} {
			argv := append([]string{"term", "global-status", "--status", tc.input}, tc.reqFlag...)
			got, err := runContextRefreshTest(t, argv, nil,
				stubRuntime(contextTermSetGlobalStatusTool, map[string]any{
					"status": tc.wantStatus, "requestId": tc.wantReqID,
				}, tc.boolResult))
			if err != nil || got["outcome"] != "success" {
				t.Fatalf("global-status %s failed: %v %#v", tc.wantStatus, err, got)
			}
			data, _ := got["data"].(map[string]any)
			if data["updated"] != tc.boolResult || data["status"] != tc.wantStatus || data["requestId"] != tc.wantReqID || data["traceId"] != trace {
				t.Fatalf("unexpected global-status data: %#v", data)
			}
			if data["readbackCommand"] != "dws ec term ls --page 1 --page-size 1 --format json" {
				t.Fatalf("unexpected global-status readback: %#v", data)
			}
		}
	})

	t.Run("space ls returns SHARED scope, canSetSpaceStatus, spaceEnabled and effectiveEnabled", func(t *testing.T) {
		got, err := runContextRefreshTest(t, []string{
			"term", "space", "ls", "--context-set", spaceID, "--scope", "space", "--keyword", "EC", "--page", "1", "--page-size", "5",
		}, nil, stubRuntime(contextTermListSpaceTermsTool, map[string]any{
			"contextSetId": spaceID, "scope": "SPACE", "keyword": "EC", "page": 1, "pageSize": 5,
		}, map[string]any{
			"total": 2, "page": 1, "pageSize": 5, "hasMore": true, "globalEnabled": true, "canSetSpaceStatus": true,
			"items": []any{map[string]any{
				"termId": termID, "name": "EC", "version": 4, "status": "ENABLED",
				"scope": "SHARED", "spaceEnabled": false, "effectiveEnabled": false,
			}},
		}))
		if err != nil || got["outcome"] != "success" {
			t.Fatalf("unexpected space ls result: %v %#v", err, got)
		}
		data, _ := got["data"].(map[string]any)
		if data["canSetSpaceStatus"] != true || data["globalEnabled"] != true {
			t.Fatalf("unexpected space ls permission/global flags: %#v", data)
		}
		items, _ := data["items"].([]any)
		item, _ := items[0].(map[string]any)
		if item["scope"] != "SHARED" || item["spaceEnabled"] != false || item["effectiveEnabled"] != false {
			t.Fatalf("unexpected space term item: %#v", item)
		}
		meta, _ := got["meta"].(map[string]any)
		pag, _ := meta["pagination"].(map[string]any)
		if pag["endpoint_exhausted"] != false || pag["next_token"] != "2" {
			t.Fatalf("unexpected space ls pagination: %#v", meta)
		}
	})

	t.Run("space ls default omits optional page params", func(t *testing.T) {
		got, err := runContextRefreshTest(t, []string{"term", "space", "ls", "--context-set", spaceID}, nil,
			stubRuntime(contextTermListSpaceTermsTool, map[string]any{"contextSetId": spaceID}, map[string]any{
				"total": 0, "hasMore": false, "globalEnabled": true, "canSetSpaceStatus": false, "items": []any{},
			}))
		if err != nil || got["outcome"] != "success" {
			t.Fatalf("unexpected space ls default: %v %#v", err, got)
		}
		meta, _ := got["meta"].(map[string]any)
		pag, _ := meta["pagination"].(map[string]any)
		if pag["endpoint_exhausted"] != true {
			t.Fatalf("expected exhausted space ls pagination: %#v", meta)
		}
	})

	t.Run("space enable and disable with expectedVersion and readback", func(t *testing.T) {
		for _, tc := range []struct {
			sub, status string
			boolResult  bool
		}{
			{"disable", "DISABLED", true},
			{"enable", "ENABLED", true},
		} {
			got, err := runContextRefreshTest(t, []string{
				"term", "space", tc.sub, "--context-set", spaceID, "--term-id", termID, "--expected-version", "4", "--request-id", "req-space-" + tc.sub,
			}, nil, stubRuntime(contextTermUpdateSpaceStatusTool, map[string]any{
				"contextSetId": spaceID, "termId": termID, "expectedVersion": 4, "status": tc.status, "requestId": "req-space-" + tc.sub,
			}, tc.boolResult))
			if err != nil || got["outcome"] != "success" {
				t.Fatalf("space %s failed: %v %#v", tc.sub, err, got)
			}
			data, _ := got["data"].(map[string]any)
			wantReadback := "dws ec term space ls --context-set " + spaceID + " --format json"
			if data["updated"] != tc.boolResult || data["contextSetId"] != spaceID || data["termId"] != termID || data["status"] != tc.status || data["readbackCommand"] != wantReadback {
				t.Fatalf("unexpected space %s data: %#v", tc.sub, data)
			}
		}
	})

	t.Run("get preserves nullable creatorName in spaces", func(t *testing.T) {
		got, err := runContextRefreshTest(t, []string{"term", "get", "--term-id", termID}, nil,
			stubRuntime(contextTermGetTool, map[string]any{"termId": termID}, map[string]any{
				"termId": termID, "name": "EC", "version": 2, "status": "ENABLED",
				"spaces": []any{map[string]any{"contextSetId": spaceID, "name": "空间A", "creatorName": nil}},
			}))
		if err != nil || got["outcome"] != "success" {
			t.Fatalf("unexpected get result: %v %#v", err, got)
		}
		data, _ := got["data"].(map[string]any)
		if data["termId"] != termID || data["traceId"] != trace {
			t.Fatalf("unexpected get data: %#v", data)
		}
	})

	t.Run("create with auto requestId and readback", func(t *testing.T) {
		got, err := runContextRefreshTest(t, []string{
			"term", "create",
			"--name", "EC", "--full-name", "Enterprise Context", "--meaning", "企业知识底座",
			"--aliases", "知识底座,企业底座", "--context-sets", spaceID, "--status", "enabled",
		}, nil, stubRuntime(contextTermSaveTool, map[string]any{
			"requestId":     "auto-req-key-1",
			"name":          "EC",
			"fullName":      "Enterprise Context",
			"meaning":       "企业知识底座",
			"aliases":       []string{"知识底座", "企业底座"},
			"contextSetIds": []string{spaceID},
			"status":        "ENABLED",
		}, map[string]any{"termId": termID, "version": 1, "changed": true}))
		if err != nil || got["outcome"] != "success" {
			t.Fatalf("unexpected create result: %v %#v", err, got)
		}
		data, _ := got["data"].(map[string]any)
		wantCmd := "dws ec term get --term-id " + termID + " --format json"
		if data["readbackCommand"] != wantCmd {
			t.Fatalf("unexpected readbackCommand: %#v", data)
		}
	})

	t.Run("update with explicit requestId", func(t *testing.T) {
		got, err := runContextRefreshTest(t, []string{
			"term", "update",
			"--term-id", termID, "--expected-version", "1", "--name", "EC", "--meaning", "更新释义", "--request-id", "req-upd-1",
		}, nil, stubRuntime(contextTermSaveTool, map[string]any{
			"termId":          termID,
			"expectedVersion": 1,
			"name":            "EC",
			"meaning":         "更新释义",
			"requestId":       "req-upd-1",
		}, map[string]any{"termId": termID, "version": 2, "changed": true}))
		if err != nil || got["outcome"] != "success" {
			t.Fatalf("unexpected update result: %v %#v", err, got)
		}
		data, _ := got["data"].(map[string]any)
		if data["readbackCommand"] != "dws ec term get --term-id "+termID+" --format json" {
			t.Fatalf("unexpected update readback: %#v", data)
		}
	})

	t.Run("enable and disable", func(t *testing.T) {
		for _, tc := range []struct {
			sub, status string
		}{
			{"disable", "DISABLED"},
			{"enable", "ENABLED"},
		} {
			got, err := runContextRefreshTest(t, []string{
				"term", tc.sub, "--term-id", termID, "--expected-version", "2",
			}, nil, stubRuntime(contextTermUpdateStatusTool, map[string]any{
				"termId": termID, "expectedVersion": 2, "status": tc.status, "requestId": "auto-req-key-1",
			}, map[string]any{"termId": termID, "version": 3, "changed": true}))
			if err != nil || got["outcome"] != "success" {
				t.Fatalf("%s failed: %v %#v", tc.sub, err, got)
			}
			data, _ := got["data"].(map[string]any)
			if data["readbackCommand"] != "dws ec term get --term-id "+termID+" --format json" {
				t.Fatalf("unexpected toggle readback: %#v", data)
			}
		}
	})

	t.Run("rm", func(t *testing.T) {
		got, err := runContextRefreshTest(t, []string{
			"term", "rm", "--term-id", termID, "--expected-version", "4", "--request-id", "req-del-1",
		}, nil, stubRuntime(contextTermDeleteTool, map[string]any{
			"termId": termID, "expectedVersion": 4, "requestId": "req-del-1",
		}, map[string]any{"termId": termID, "version": 5, "changed": true}))
		if err != nil || got["outcome"] != "success" {
			t.Fatalf("unexpected rm result: %v %#v", err, got)
		}
		data, _ := got["data"].(map[string]any)
		if data["changed"] != true {
			t.Fatalf("unexpected rm data: %#v", data)
		}
	})

	t.Run("history pagination", func(t *testing.T) {
		got, err := runContextRefreshTest(t, []string{"term", "history", "--term-id", termID, "--page", "2", "--page-size", "10"}, nil,
			stubRuntime(contextTermHistoryTool, map[string]any{"termId": termID, "page": 2, "pageSize": 10}, map[string]any{
				"total": 25, "hasMore": true,
				"items": []any{map[string]any{"version": 2, "method": "manual"}},
			}))
		if err != nil || got["outcome"] != "success" {
			t.Fatalf("unexpected history result: %v %#v", err, got)
		}
		meta, _ := got["meta"].(map[string]any)
		pag, _ := meta["pagination"].(map[string]any)
		if pag["endpoint_exhausted"] != false || pag["next_token"] != "3" {
			t.Fatalf("unexpected history pagination: %#v", meta)
		}
	})

	t.Run("import-preview CSV file and XLSX file and inline CSV", func(t *testing.T) {
		gotCSV, err := runContextRefreshTest(t, []string{"term", "import-preview", "--file", csvPath}, nil,
			stubRuntime(contextTermImportPreviewTool, map[string]any{"csvText": csvBody}, map[string]any{
				"valid": true, "previewToken": token, "rows": []any{map[string]any{"line": 2, "action": "CREATE"}},
			}))
		if err != nil || gotCSV["outcome"] != "success" {
			t.Fatalf("unexpected csv preview: %v %#v", err, gotCSV)
		}
		dataCSV, _ := gotCSV["data"].(map[string]any)
		if !strings.Contains(stringMapValue(dataCSV, "nextCommand"), "import-confirm --file") {
			t.Fatalf("unexpected nextCommand: %#v", dataCSV)
		}

		gotXLSX, err := runContextRefreshTest(t, []string{"term", "import-preview", "--file", xlsxPath}, nil,
			stubRuntime(contextTermImportPreviewTool, map[string]any{"xlsxBase64": base64.StdEncoding.EncodeToString(xlsxBytes)}, map[string]any{
				"valid": true, "previewToken": token, "rows": []any{},
			}))
		if err != nil || gotXLSX["outcome"] != "success" {
			t.Fatalf("unexpected xlsx preview: %v %#v", err, gotXLSX)
		}
		if gotXLSX["data"].(map[string]any)["valid"] != true {
			t.Fatalf("unexpected xlsx preview data: %#v", gotXLSX["data"])
		}

		gotInline, err := runContextRefreshTest(t, []string{"term", "import-preview", "--csv", csvBody}, nil,
			stubRuntime(contextTermImportPreviewTool, map[string]any{"csvText": csvBody}, map[string]any{
				"valid": true, "previewToken": token, "rows": []any{},
			}))
		if err != nil || gotInline["outcome"] != "success" {
			t.Fatalf("unexpected inline preview: %v %#v", err, gotInline)
		}
		dataInline, _ := gotInline["data"].(map[string]any)
		if !strings.Contains(stringMapValue(dataInline, "nextCommand"), "import-confirm --csv") {
			t.Fatalf("unexpected inline nextCommand: %#v", dataInline)
		}
	})

	t.Run("import-confirm CSV file and XLSX file", func(t *testing.T) {
		got, err := runContextRefreshTest(t, []string{"term", "import-confirm", "--file", csvPath, "--preview-token", token}, nil,
			stubRuntime(contextTermImportConfirmTool, map[string]any{
				"previewToken": token, "csvText": csvBody, "requestId": "auto-req-key-1",
			}, map[string]any{"created": 1, "updated": 0, "unchanged": 0}))
		if err != nil || got["outcome"] != "success" {
			t.Fatalf("unexpected confirm csv: %v %#v", err, got)
		}
		if got["data"].(map[string]any)["readbackCommand"] != "dws ec term ls --format json" {
			t.Fatalf("unexpected confirm readback: %#v", got["data"])
		}

		_, err = runContextRefreshTest(t, []string{"term", "import-confirm", "--file", xlsxPath, "--preview-token", token, "--request-id", "req-imp-2"}, nil,
			stubRuntime(contextTermImportConfirmTool, map[string]any{
				"previewToken": token, "xlsxBase64": base64.StdEncoding.EncodeToString(xlsxBytes), "requestId": "req-imp-2",
			}, map[string]any{"created": 1, "updated": 0, "unchanged": 0}))
		if err != nil {
			t.Fatal(err)
		}
	})

	t.Run("export TEMPLATE and ALL pagination", func(t *testing.T) {
		gotTpl, err := runContextRefreshTest(t, []string{"term", "export", "--mode", "template"}, nil,
			stubRuntime(contextTermExportTool, map[string]any{"mode": "TEMPLATE"}, map[string]any{
				"fileName": "企业术语-批量导入模板.csv", "csvText": "术语名称,全称,术语含义,近似关键词,知识空间,术语ID", "xlsxBase64": "UEs=",
			}))
		if err != nil || gotTpl["outcome"] != "success" {
			t.Fatalf("unexpected export template: %v %#v", err, gotTpl)
		}
		if meta, _ := gotTpl["meta"].(map[string]any); meta != nil && meta["pagination"] != nil {
			t.Fatalf("unexpected pagination on TEMPLATE: %#v", meta)
		}

		gotAll, err := runContextRefreshTest(t, []string{"term", "export", "--mode", "ALL", "--cursor", "c1"}, nil,
			stubRuntime(contextTermExportTool, map[string]any{"mode": "ALL", "cursor": "c1"}, map[string]any{
				"fileName": "enterprise-terms.csv", "csvText": "row1", "nextCursor": "c2",
			}))
		if err != nil || gotAll["outcome"] != "success" {
			t.Fatalf("unexpected export all: %v %#v", err, gotAll)
		}
		meta, _ := gotAll["meta"].(map[string]any)
		pag, _ := meta["pagination"].(map[string]any)
		if pag["endpoint_exhausted"] != false || pag["next_token"] != "c2" {
			t.Fatalf("unexpected export pagination: %#v", meta)
		}

		// Regression for D2 & opaque cursor preservation: terminal page of multi-page ALL export must preserve cursor verbatim and emit endpoint_exhausted=true with no next_token.
		gotAllLast, err := runContextRefreshTest(t, []string{"term", "export", "--mode", "ALL", "--cursor", " c2 "}, nil,
			stubRuntime(contextTermExportTool, map[string]any{"mode": "ALL", "cursor": " c2 "}, map[string]any{
				"fileName": "enterprise-terms.csv", "csvText": "row2", "nextCursor": "",
			}))
		if err != nil || gotAllLast["outcome"] != "success" {
			t.Fatalf("unexpected export all terminal page: %v %#v", err, gotAllLast)
		}
		lastMeta, _ := gotAllLast["meta"].(map[string]any)
		lastPag, _ := lastMeta["pagination"].(map[string]any)
		if lastPag["endpoint_exhausted"] != true {
			t.Fatalf("expected endpoint_exhausted=true on terminal ALL export page, got %#v", lastMeta)
		}
		if tok, hasTok := lastPag["next_token"]; hasTok && tok != "" {
			t.Fatalf("expected no next_token on terminal ALL export page, got %#v", lastPag)
		}

		// Regression for D2: single-page ALL export (no cursor, empty nextCursor) must also emit endpoint_exhausted=true with no next_token.
		gotAllSingle, err := runContextRefreshTest(t, []string{"term", "export", "--mode", "ALL"}, nil,
			stubRuntime(contextTermExportTool, map[string]any{"mode": "ALL"}, map[string]any{
				"fileName": "enterprise-terms.csv", "csvText": "术语名称,近似关键词,术语含义,知识空间,全称,术语ID\nEC,,desc,,,id-1",
			}))
		if err != nil || gotAllSingle["outcome"] != "success" {
			t.Fatalf("unexpected export all single page: %v %#v", err, gotAllSingle)
		}
		singleMeta, _ := gotAllSingle["meta"].(map[string]any)
		singlePag, _ := singleMeta["pagination"].(map[string]any)
		if singlePag["endpoint_exhausted"] != true {
			t.Fatalf("expected endpoint_exhausted=true on single-page ALL export, got %#v", singleMeta)
		}
		if tok, hasTok := singlePag["next_token"]; hasTok && tok != "" {
			t.Fatalf("expected no next_token on single-page ALL export, got %#v", singlePag)
		}
	})

	t.Run("group help accurately distinguishes version-locked writes from non-versioned writes", func(t *testing.T) {
		root := newECTrialTestRoot()
		termGroup := exactCommandForTest(root, "ec term")
		if termGroup == nil {
			t.Fatal("missing ec term group")
		}
		if strings.Contains(termGroup.Long, "写入与删除须通过乐观锁 --expected-version") {
			t.Fatalf("group help must not claim all writes require --expected-version: %q", termGroup.Long)
		}
		for _, want := range []string{"update/enable/disable/rm/space enable/space disable", "create/global-status/import-confirm", "--expected-version", "--request-id"} {
			if !strings.Contains(termGroup.Long, want) {
				t.Fatalf("group help missing %q: %q", want, termGroup.Long)
			}
		}

		versionedWrites := []string{
			"ec term update",
			"ec term enable",
			"ec term disable",
			"ec term rm",
			"ec term space enable",
			"ec term space disable",
		}
		for _, path := range versionedWrites {
			cmd := exactCommandForTest(root, path)
			if cmd == nil || cmd.Flags().Lookup("expected-version") == nil || cmd.Flags().Lookup("request-id") == nil {
				t.Fatalf("versioned write %s must expose --expected-version and --request-id", path)
			}
		}

		unversionedWrites := []string{
			"ec term create",
			"ec term global-status",
			"ec term import-confirm",
		}
		for _, path := range unversionedWrites {
			cmd := exactCommandForTest(root, path)
			if cmd == nil || cmd.Flags().Lookup("request-id") == nil {
				t.Fatalf("unversioned write %s must expose --request-id", path)
			}
			if cmd.Flags().Lookup("expected-version") != nil {
				t.Fatalf("unversioned write %s must not expose --expected-version", path)
			}
		}

		exportCmd := exactCommandForTest(root, "ec term export")
		if exportCmd == nil || !strings.Contains(exportCmd.Long, "无分页") || !strings.Contains(exportCmd.Long, "首屏表头") {
			t.Fatalf("export help must document TEMPLATE no pagination and cross-page CSV header rule: %q", exportCmd.Long)
		}
	})

	t.Run("dry-run never opens session", func(t *testing.T) {
		for _, argv := range [][]string{
			{"term", "spaces"},
			{"term", "ls"},
			{"term", "ls", "--scope", "MULTI", "--context-sets", spaceID + "," + spaceID2, "--include-global"},
			{"term", "get", "--term-id", termID},
			{"term", "create", "--name", "EC"},
			{"term", "update", "--term-id", termID, "--expected-version", "1", "--name", "EC"},
			{"term", "enable", "--term-id", termID, "--expected-version", "1"},
			{"term", "disable", "--term-id", termID, "--expected-version", "1"},
			{"term", "global-status", "--status", "ENABLED"},
			{"term", "space", "ls", "--context-set", spaceID},
			{"term", "space", "enable", "--context-set", spaceID, "--term-id", termID, "--expected-version", "1"},
			{"term", "space", "disable", "--context-set", spaceID, "--term-id", termID, "--expected-version", "1"},
			{"term", "rm", "--term-id", termID, "--expected-version", "1"},
			{"term", "history", "--term-id", termID},
			{"term", "import-preview", "--csv", csvBody},
			{"term", "import-confirm", "--preview-token", token, "--csv", csvBody},
			{"term", "export", "--mode", "TEMPLATE"},
		} {
			got, err := runContextRefreshTest(t, argv, nil, func(runtime *contextRuntime) {
				runtime.flags = &GlobalFlags{DryRun: true}
				runtime.keyFn = func() (string, error) { return "dry-key", nil }
				runtime.sessionFn = func(context.Context, string, []string) (contextSession, error) {
					t.Fatalf("dry-run must not open session for %v", argv)
					return contextSession{}, nil
				}
			})
			if err != nil || got["outcome"] != "success" {
				t.Fatalf("dry-run failed for %v: got=%#v err=%v", argv, got, err)
			}
			data, _ := got["data"].(map[string]any)
			if data["executed"] != false {
				t.Fatalf("expected executed=false for %v: %#v", argv, got)
			}
		}
	})
}

func TestCrossPlatformCoverageContextTermErrorsAndValidation(t *testing.T) {
	const spaceID = "61a44510-4147-49eb-a4ba-dc8f69d9ca9b"
	const termID = "f1aefce0-efe7-44a5-a0b6-53055983c5dd"

	dir := t.TempDir()
	t.Chdir(dir)
	emptyCSV := filepath.Join(dir, "empty.csv")
	badUTF8 := filepath.Join(dir, "bad.csv")
	bigCSV := filepath.Join(dir, "big.csv")
	emptyXLSX := filepath.Join(dir, "empty.xlsx")
	bigXLSX := filepath.Join(dir, "big.xlsx")
	subDir := filepath.Join(dir, "subdir")
	if err := os.WriteFile(emptyCSV, []byte("   \n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(badUTF8, []byte{0xff, 0xfe, 0x00}, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bigCSV, make([]byte, contextTermMaxCSVBytes+1), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(emptyXLSX, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bigXLSX, make([]byte, contextTermMaxXLSXBytes+1), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(subDir, 0700); err != nil {
		t.Fatal(err)
	}

	t.Run("unpublished tool maps to contract unavailable", func(t *testing.T) {
		for _, argv := range [][]string{
			{"term", "ls"},
			{"term", "global-status", "--status", "ENABLED", "--request-id", "r1"},
			{"term", "space", "ls", "--context-set", spaceID},
			{"term", "space", "enable", "--context-set", spaceID, "--term-id", termID, "--expected-version", "1", "--request-id", "r2"},
		} {
			_, err := runContextRefreshTest(t, argv, nil, func(runtime *contextRuntime) {
				runtime.sessionFn = func(context.Context, string, []string) (contextSession, error) {
					return contextSession{invoke: func(context.Context, string, map[string]any) (transport.ToolCallResult, error) {
						return transport.ToolCallResult{}, apperrors.NewDiscovery("tool not found", apperrors.WithReason("published_mcp_tool_not_found"))
					}}, nil
				}
			})
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.Reason != "context_term_contract_unavailable" {
				t.Fatalf("expected context_term_contract_unavailable for %v, got %v", argv, err)
			}
		}
	})

	t.Run("boolean payload rejects missing or non-boolean result", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			payload    map[string]any
			wantReason string
		}{
			{"missing result", map[string]any{"success": true}, "context_output_contract_missing"},
			{"string result", map[string]any{"success": true, "result": "yes"}, "context_invalid_response"},
			{"object result", map[string]any{"success": true, "result": map[string]any{"ok": true}}, "context_invalid_response"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, err := runContextRefreshTest(t, []string{"term", "global-status", "--status", "ENABLED", "--request-id", "req-b1"}, nil, func(runtime *contextRuntime) {
					runtime.sessionFn = func(context.Context, string, []string) (contextSession, error) {
						return contextSession{invoke: func(context.Context, string, map[string]any) (transport.ToolCallResult, error) {
							return contextTestResult(t, tc.payload), nil
						}}, nil
					}
				})
				var typed *apperrors.Error
				if !errors.As(err, &typed) || typed.Reason != tc.wantReason {
					t.Fatalf("expected %s, got %v", tc.wantReason, err)
				}
			})
		}
	})

	t.Run("space status VERSION_CONFLICT never blind-retries and guides space ls readback", func(t *testing.T) {
		calls := 0
		_, err := runContextRefreshTest(t, []string{
			"term", "space", "disable", "--context-set", spaceID, "--term-id", termID, "--expected-version", "2", "--request-id", "req-vc-1",
		}, nil, func(runtime *contextRuntime) {
			runtime.sessionFn = func(context.Context, string, []string) (contextSession, error) {
				return contextSession{invoke: func(context.Context, string, map[string]any) (transport.ToolCallResult, error) {
					calls++
					return contextTestResult(t, map[string]any{
						"success":   false,
						"errorCode": "VERSION_CONFLICT",
						"errorMsg":  "term version changed",
						"traceId":   "***vc1",
					}), nil
				}}, nil
			}
		})
		if calls != 1 {
			t.Fatalf("space status must not blind-retry on VERSION_CONFLICT, got %d calls", calls)
		}
		var typed *apperrors.Error
		if !errors.As(err, &typed) || typed.ServerDiag.ServerErrorCode != "VERSION_CONFLICT" || typed.ServerDiag.TraceID != "***vc1" {
			t.Fatalf("expected VERSION_CONFLICT with traceId, got %v", err)
		}
		wantAction := "dws ec term space ls --context-set " + spaceID + " --format json"
		if !strings.Contains(fmt.Sprint(typed.Actions), wantAction) {
			t.Fatalf("expected readback action %q in %v", wantAction, typed.Actions)
		}
		if !strings.Contains(typed.Hint, "停止自动重放") || !strings.Contains(typed.Hint, "原幂等键") {
			t.Fatalf("expected safe write recovery hint, got %q", typed.Hint)
		}
	})

	t.Run("global-status and update recovery actions on upstream errors", func(t *testing.T) {
		calls := 0
		_, err := runContextRefreshTest(t, []string{
			"term", "global-status", "--status", "DISABLED", "--request-id", "req-perm-1",
		}, nil, func(runtime *contextRuntime) {
			runtime.sessionFn = func(context.Context, string, []string) (contextSession, error) {
				return contextSession{invoke: func(context.Context, string, map[string]any) (transport.ToolCallResult, error) {
					calls++
					return contextTestResult(t, map[string]any{
						"success":   false,
						"errorCode": "PRODUCT_PERMISSION_DENIED",
						"errorMsg":  "denied",
					}), nil
				}}, nil
			}
		})
		if calls != 1 {
			t.Fatalf("global-status must not retry on permission denied, got %d calls", calls)
		}
		var typed *apperrors.Error
		if !errors.As(err, &typed) || typed.ServerDiag.ServerErrorCode != "PRODUCT_PERMISSION_DENIED" {
			t.Fatalf("expected PRODUCT_PERMISSION_DENIED, got %v", err)
		}
		if !strings.Contains(fmt.Sprint(typed.Actions), "dws ec term ls --page 1 --page-size 1 --format json") {
			t.Fatalf("expected global-status readback action, got %v", typed.Actions)
		}

		_, err = runContextRefreshTest(t, []string{
			"term", "enable", "--term-id", termID, "--expected-version", "1", "--request-id", "req-en-1",
		}, nil, func(runtime *contextRuntime) {
			runtime.sessionFn = func(context.Context, string, []string) (contextSession, error) {
				return contextSession{invoke: func(context.Context, string, map[string]any) (transport.ToolCallResult, error) {
					return contextTestResult(t, map[string]any{
						"success":   false,
						"errorCode": "VERSION_CONFLICT",
						"errorMsg":  "changed",
					}), nil
				}}, nil
			}
		})
		if !errors.As(err, &typed) || !strings.Contains(fmt.Sprint(typed.Actions), "dws ec term get --term-id "+termID+" --format json") {
			t.Fatalf("expected term get recovery action, got %v", err)
		}
	})

	t.Run("upstream business error preserves code and hint", func(t *testing.T) {
		_, err := runContextRefreshTest(t, []string{"term", "create", "--name", "EC"}, nil, func(runtime *contextRuntime) {
			runtime.keyFn = func() (string, error) { return "k1", nil }
			runtime.sessionFn = func(context.Context, string, []string) (contextSession, error) {
				return contextSession{invoke: func(context.Context, string, map[string]any) (transport.ToolCallResult, error) {
					return contextTestResult(t, map[string]any{
						"success":   false,
						"errorCode": "TERM_DUPLICATE",
						"errorMsg":  "术语名称重复",
						"traceId":   "***dup",
					}), nil
				}}, nil
			}
		})
		var typed *apperrors.Error
		if !errors.As(err, &typed) || typed.ServerDiag.ServerErrorCode != "TERM_DUPLICATE" {
			t.Fatalf("expected TERM_DUPLICATE, got %v", err)
		}
	})

	t.Run("requestKey failure surfaces error", func(t *testing.T) {
		for _, argv := range [][]string{
			{"term", "create", "--name", "EC"},
			{"term", "enable", "--term-id", termID, "--expected-version", "1"},
			{"term", "global-status", "--status", "ENABLED"},
			{"term", "space", "enable", "--context-set", spaceID, "--term-id", termID, "--expected-version", "1"},
			{"term", "rm", "--term-id", termID, "--expected-version", "1"},
			{"term", "import-confirm", "--preview-token", "tok", "--csv", "a,b\n1,2"},
		} {
			_, err := runContextRefreshTest(t, argv, nil, func(runtime *contextRuntime) {
				runtime.keyFn = func() (string, error) { return "", errors.New("rand failed") }
			})
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.Reason != "context_term_request_id_unavailable" {
				t.Fatalf("expected key failure for %v, got %v", argv, err)
			}
		}
	})

	t.Run("session error bubbles up", func(t *testing.T) {
		_, err := runContextRefreshTest(t, []string{"term", "get", "--term-id", termID}, nil, func(runtime *contextRuntime) {
			runtime.sessionFn = func(context.Context, string, []string) (contextSession, error) {
				return contextSession{}, apperrors.NewAPI("session failed")
			}
		})
		if err == nil {
			t.Fatal("expected session error")
		}
	})

	t.Run("validation rejects invalid inputs including MULTI/includeGlobal and SHARED redlines", func(t *testing.T) {
		tooManySpaces := make([]string, 101)
		for i := range tooManySpaces {
			tooManySpaces[i] = fmt.Sprintf("space-%d", i)
		}
		cases := [][]string{
			{"term", "ls", "--scope", "OTHER"},
			{"term", "ls", "--scope", "SHARED"},
			{"term", "ls", "--scope", "SPACE"},
			{"term", "ls", "--scope", "SPACE", "--context-set", strings.Repeat("s", 129)},
			{"term", "ls", "--scope", "ALL", "--context-set", "space-1"},
			{"term", "ls", "--scope", "GLOBAL", "--context-set", "space-1"},
			{"term", "ls", "--scope", "ALL", "--context-sets", "space-1"},
			{"term", "ls", "--scope", "GLOBAL", "--context-sets", "space-1"},
			{"term", "ls", "--scope", "SPACE", "--context-set", "space-1", "--context-sets", "space-2"},
			{"term", "ls", "--scope", "ALL", "--include-global"},
			{"term", "ls", "--scope", "ALL", "--include-global=false"},
			{"term", "ls", "--scope", "GLOBAL", "--include-global=false"},
			{"term", "ls", "--scope", "SPACE", "--context-set", "space-1", "--include-global=false"},
			{"term", "ls", "--scope", "MULTI"},
			{"term", "ls", "--scope", "MULTI", "--context-set", "space-1", "--context-sets", "space-2"},
			{"term", "ls", "--scope", "MULTI", "--context-sets", "   "},
			{"term", "ls", "--scope", "MULTI", "--context-sets", strings.Join(tooManySpaces, ",")},
			{"term", "ls", "--keyword", strings.Repeat("a", 257)},
			{"term", "ls", "--page", "0"},
			{"term", "ls", "--page-size", "101"},
			{"term", "global-status", "--status", "ACTIVE"},
			{"term", "global-status", "--status", "ENABLED", "--request-id", "   "},
			{"term", "global-status", "--status", "ENABLED", "--request-id", "bad\tkey"},
			{"term", "space", "ls", "--context-set", "   "},
			{"term", "space", "ls", "--context-set", strings.Repeat("s", 129)},
			{"term", "space", "ls", "--context-set", spaceID, "--scope", "SHARED"},
			{"term", "space", "ls", "--context-set", spaceID, "--scope", "MULTI"},
			{"term", "space", "ls", "--context-set", spaceID, "--scope", "OTHER"},
			{"term", "space", "ls", "--context-set", spaceID, "--keyword", strings.Repeat("k", 257)},
			{"term", "space", "ls", "--context-set", spaceID, "--page", "0"},
			{"term", "space", "ls", "--context-set", spaceID, "--page-size", "101"},
			{"term", "space", "enable", "--context-set", "   ", "--term-id", termID, "--expected-version", "1"},
			{"term", "space", "enable", "--context-set", spaceID, "--term-id", "   ", "--expected-version", "1"},
			{"term", "space", "enable", "--context-set", spaceID, "--term-id", termID, "--expected-version", "0"},
			{"term", "space", "disable", "--context-set", spaceID, "--term-id", termID, "--expected-version", "-2"},
			{"term", "space", "disable", "--context-set", spaceID, "--term-id", termID, "--expected-version", "1", "--request-id", "bad\nkey"},
			{"term", "get", "--term-id", "   "},
			{"term", "get", "--term-id", strings.Repeat("t", 129)},
			{"term", "create", "--name", "   "},
			{"term", "create", "--name", strings.Repeat("名", 257)},
			{"term", "create", "--name", "EC", "--full-name", strings.Repeat("全", 257)},
			{"term", "create", "--name", "EC", "--meaning", strings.Repeat("义", 4097)},
			{"term", "create", "--name", "EC", "--aliases", "a,b,c,d,e,f,g,h,i,j,k"},
			{"term", "create", "--name", "EC", "--aliases", "  "},
			{"term", "create", "--name", "EC", "--aliases", strings.Repeat("别", 257)},
			{"term", "create", "--name", "EC", "--context-sets", "  "},
			{"term", "create", "--name", "EC", "--status", "ACTIVE"},
			{"term", "create", "--name", "EC", "--request-id", "   "},
			{"term", "create", "--name", "EC", "--request-id", "bad\nkey"},
			{"term", "update", "--term-id", termID, "--expected-version", "0", "--name", "EC"},
			{"term", "enable", "--term-id", termID, "--expected-version", "0"},
			{"term", "disable", "--term-id", termID, "--expected-version", "-1"},
			{"term", "rm", "--term-id", termID, "--expected-version", "0"},
			{"term", "history", "--term-id", termID, "--page", "0"},
			{"term", "history", "--term-id", termID, "--page-size", "0"},
			{"term", "import-preview", "--csv", "   "},
			{"term", "import-preview", "--file", filepath.Join(dir, "missing.csv")},
			{"term", "import-preview", "--file", subDir},
			{"term", "import-preview", "--file", emptyCSV},
			{"term", "import-preview", "--file", badUTF8},
			{"term", "import-preview", "--file", bigCSV},
			{"term", "import-preview", "--file", emptyXLSX},
			{"term", "import-preview", "--file", bigXLSX},
			{"term", "import-confirm", "--preview-token", "tok", "--file", emptyCSV},
			{"term", "export", "--mode", "DATA"},
			{"term", "export", "--mode", "TEMPLATE", "--cursor", "c1"},
		}
		for _, argv := range cases {
			if _, err := runContextRefreshTest(t, argv, nil); err == nil {
				t.Fatalf("expected validation error for %v", argv)
			}
		}
	})

	t.Run("import dry-run redacts payloads and previewToken and schema marks previewToken sensitive", func(t *testing.T) {
		const secretToken = "term_pvtok_secret_112233"
		const secretCSV = "术语名称,全称,术语含义,近似关键词,知识空间,术语ID\n密语TERM,机密全称,机密含义,别名,,\n"
		xlsxPath := filepath.Join(dir, "secret.xlsx")
		if err := os.WriteFile(xlsxPath, []byte("PK\x03\x04secret-xlsx-payload"), 0600); err != nil {
			t.Fatal(err)
		}
		rt := &contextRuntime{
			flags: &GlobalFlags{DryRun: true},
			keyFn: func() (string, error) { return "dry-req-key", nil },
			sessionFn: func(context.Context, string, []string) (contextSession, error) {
				t.Fatal("dry-run must not open MCP session")
				return contextSession{}, nil
			},
		}
		for _, argv := range [][]string{
			{"term", "import-preview", "--csv", secretCSV, "--dry-run"},
			{"term", "import-preview", "--file", xlsxPath, "--dry-run"},
			{"term", "import-confirm", "--preview-token", secretToken, "--csv", secretCSV, "--dry-run"},
			{"term", "import-confirm", "--preview-token", secretToken, "--file", xlsxPath, "--dry-run"},
		} {
			text, exit := contextGuidanceRunRootText(t, t.Context(), rt, io.Discard, argv...)
			if exit != 0 {
				t.Fatalf("dry-run failed for %v: exit=%d text=%s", argv, exit, text)
			}
			for _, leaked := range []string{secretToken, "密语TERM", "机密含义", "UEsDB"} {
				if strings.Contains(text, leaked) {
					t.Fatalf("dry-run %v leaked %q:\n%s", argv, leaked, text)
				}
			}
		}
		for _, compact := range []bool{true, false} {
			args := []string{"--cli-path", "ec term import-preview"}
			if compact {
				args = append(args, "--compact")
			}
			leaf := executeSchemaQueryWithRoot(t, newECTrialTestRoot(), args...)
			result := leaf["result"].(map[string]any)
			paths, _ := result["sensitive_paths"].([]any)
			if len(paths) != 1 || paths[0] != "previewToken" {
				t.Fatalf("compact=%t sensitive_paths=%#v, want [previewToken]", compact, paths)
			}
		}
	})

	t.Run("term spaces and term export PaginationSpec matches compact/full Schema and runtime behavior", func(t *testing.T) {
		stubTool := func(wantTool string, wantArgs map[string]any, resultVal any) func(*contextRuntime) {
			return func(runtime *contextRuntime) {
				runtime.sessionFn = func(_ context.Context, mcpID string, _ []string) (contextSession, error) {
					return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
						if tool != wantTool || !reflect.DeepEqual(args, wantArgs) {
							t.Fatalf("unexpected call: got (%s, %#v), want (%s, %#v)", tool, args, wantTool, wantArgs)
						}
						return contextTestResult(t, map[string]any{
							"success": true,
							"traceId": "tr-term-pag",
							"result":  resultVal,
						}), nil
					}}, nil
				}
			}
		}
		for _, cliPath := range []string{"ec term spaces", "ec term export"} {
			for _, compact := range []bool{true, false} {
				args := []string{"--cli-path", cliPath}
				if compact {
					args = append(args, "--compact")
				}
				leaf := executeSchemaQueryWithRoot(t, newECTrialTestRoot(), args...)
				pag, ok := leaf["pagination"].(map[string]any)
				if !ok {
					t.Fatalf("%s compact=%t missing pagination spec: %#v", cliPath, compact, leaf)
				}
				if pag["kind"] != "cursor" || pag["cursor_parameter"] != "cursor" || pag["meta_path"] != "meta.pagination" ||
					pag["endpoint_exhausted_path"] != "meta.pagination.endpoint_exhausted" || pag["next_token_path"] != "meta.pagination.next_token" {
					t.Fatalf("%s compact=%t unexpected pagination spec: %#v", cliPath, compact, pag)
				}
				if cliPath == "ec term export" {
					desc := fmt.Sprint(leaf["description"])
					cursorDesc := fmt.Sprint(leaf["parameters"].(map[string]any)["cursor"].(map[string]any)["description"])
					if !strings.Contains(desc, "ALL") || !strings.Contains(desc, "TEMPLATE") || !strings.Contains(cursorDesc, "ALL") {
						t.Fatalf("ec term export compact=%t should clarify ALL-only pagination: desc=%q cursor=%q", compact, desc, cursorDesc)
					}
				}
			}
		}

		// Runtime term spaces matches PaginationSpec meta.pagination paths and rejects invalid nextCursor.
		spacesMore, err := runContextRefreshTest(t, []string{"term", "spaces"}, nil,
			stubTool(contextTermListSpacesTool, map[string]any{}, map[string]any{
				"items": []any{map[string]any{"contextSetId": spaceID, "name": "空间A"}}, "nextCursor": "cur-sp-2",
			}))
		if err != nil || spacesMore["outcome"] != "success" {
			t.Fatalf("term spaces failed: err=%v body=%#v", err, spacesMore)
		}
		spPag := spacesMore["meta"].(map[string]any)["pagination"].(map[string]any)
		if spPag["endpoint_exhausted"] != false || spPag["next_token"] != "cur-sp-2" {
			t.Fatalf("term spaces pagination mismatch: %#v", spPag)
		}
		_, badSpacesErr := runContextRefreshTest(t, []string{"term", "spaces"}, nil,
			stubTool(contextTermListSpacesTool, map[string]any{}, map[string]any{
				"items": []any{}, "nextCursor": 123,
			}))
		var badSpacesTyped *apperrors.Error
		if !errors.As(badSpacesErr, &badSpacesTyped) || badSpacesTyped.Reason != "pagination_inconsistent" {
			t.Fatalf("term spaces non-string nextCursor should fail pagination_inconsistent, got %v", badSpacesErr)
		}

		// Runtime term export --mode ALL emits meta.pagination matching PaginationSpec; invalid nextCursor rejected.
		expAll, err := runContextRefreshTest(t, []string{"term", "export", "--mode", "ALL"}, nil,
			stubTool(contextTermExportTool, map[string]any{"mode": "ALL"}, map[string]any{
				"fileName": "terms.csv", "csvText": "术语名称\nEC\n", "nextCursor": "cur-exp-2",
			}))
		if err != nil || expAll["outcome"] != "success" {
			t.Fatalf("term export ALL failed: err=%v body=%#v", err, expAll)
		}
		expPag := expAll["meta"].(map[string]any)["pagination"].(map[string]any)
		if expPag["endpoint_exhausted"] != false || expPag["next_token"] != "cur-exp-2" {
			t.Fatalf("term export ALL pagination mismatch: %#v", expPag)
		}
		_, badExpErr := runContextRefreshTest(t, []string{"term", "export", "--mode", "ALL"}, nil,
			stubTool(contextTermExportTool, map[string]any{"mode": "ALL"}, map[string]any{
				"fileName": "terms.csv", "csvText": "术语名称\n", "nextCursor": "   ",
			}))
		var badExpTyped *apperrors.Error
		if !errors.As(badExpErr, &badExpTyped) || badExpTyped.Reason != "pagination_inconsistent" {
			t.Fatalf("term export ALL blank nextCursor should fail pagination_inconsistent, got %v", badExpErr)
		}

		// Runtime term export --mode TEMPLATE never emits meta.pagination and strips stray nextCursor.
		expTpl, err := runContextRefreshTest(t, []string{"term", "export", "--mode", "TEMPLATE"}, nil,
			stubTool(contextTermExportTool, map[string]any{"mode": "TEMPLATE"}, map[string]any{
				"fileName": "template.csv", "csvText": "术语名称\n", "xlsxBase64": "UEsDB", "nextCursor": "stray-cursor",
			}))
		if err != nil || expTpl["outcome"] != "success" {
			t.Fatalf("term export TEMPLATE failed: err=%v body=%#v", err, expTpl)
		}
		if meta, _ := expTpl["meta"].(map[string]any); meta != nil && meta["pagination"] != nil {
			t.Fatalf("term export TEMPLATE must not emit meta.pagination: %#v", meta)
		}
		if _, hasCursor := expTpl["data"].(map[string]any)["nextCursor"]; hasCursor {
			t.Fatalf("term export TEMPLATE must not expose misleading nextCursor: %#v", expTpl["data"])
		}

		// Non-advancing cursor on term spaces and term export --mode ALL rejected as pagination_inconsistent.
		_, staleSpaceCurErr := runContextRefreshTest(t, []string{"term", "spaces", "--cursor", "cur-same"}, nil,
			stubTool(contextTermListSpacesTool, map[string]any{"cursor": "cur-same"}, map[string]any{
				"items": []any{}, "nextCursor": "cur-same",
			}))
		var staleSpaceTyped *apperrors.Error
		if !errors.As(staleSpaceCurErr, &staleSpaceTyped) || staleSpaceTyped.Reason != "pagination_inconsistent" {
			t.Fatalf("term spaces non-advancing cursor should fail pagination_inconsistent, got %v", staleSpaceCurErr)
		}
		_, staleExpCurErr := runContextRefreshTest(t, []string{"term", "export", "--mode", "ALL", "--cursor", "cur-same"}, nil,
			stubTool(contextTermExportTool, map[string]any{"mode": "ALL", "cursor": "cur-same"}, map[string]any{
				"fileName": "terms.csv", "csvText": "术语名称\n", "nextCursor": "cur-same",
			}))
		var staleExpTyped *apperrors.Error
		if !errors.As(staleExpCurErr, &staleExpTyped) || staleExpTyped.Reason != "pagination_inconsistent" {
			t.Fatalf("term export ALL non-advancing cursor should fail pagination_inconsistent, got %v", staleExpCurErr)
		}
	})

	t.Run("term ls, term space ls, and term history enforce page consistency and strict advancement", func(t *testing.T) {
		const termID = "f1aefce0-efe7-44a5-a0b6-53055983c5dd"
		type endpoint struct {
			name     string
			tool     string
			argv     []string
			wantArgs map[string]any
		}
		endpoints := []endpoint{
			{
				name:     "term ls",
				tool:     contextTermListTool,
				argv:     []string{"term", "ls", "--page", "2", "--page-size", "10"},
				wantArgs: map[string]any{"page": 2, "pageSize": 10},
			},
			{
				name:     "term space ls",
				tool:     contextTermListSpaceTermsTool,
				argv:     []string{"term", "space", "ls", "--context-set", spaceID, "--page", "2", "--page-size", "10"},
				wantArgs: map[string]any{"contextSetId": spaceID, "page": 2, "pageSize": 10},
			},
			{
				name:     "term history",
				tool:     contextTermHistoryTool,
				argv:     []string{"term", "history", "--term-id", termID, "--page", "2", "--page-size", "10"},
				wantArgs: map[string]any{"termId": termID, "page": 2, "pageSize": 10},
			},
		}
		stubResp := func(ep endpoint, resultVal map[string]any) func(*contextRuntime) {
			return func(runtime *contextRuntime) {
				runtime.sessionFn = func(_ context.Context, _ string, _ []string) (contextSession, error) {
					return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
						if tool != ep.tool || !reflect.DeepEqual(args, ep.wantArgs) {
							t.Fatalf("unexpected call: got (%s, %#v), want (%s, %#v)", tool, args, ep.tool, ep.wantArgs)
						}
						return contextTestResult(t, map[string]any{
							"success": true,
							"traceId": "tr-term-page-guard",
							"result":  resultVal,
						}), nil
					}}, nil
				}
			}
		}

		for _, ep := range endpoints {
			t.Run(ep.name+"/positive omitted page uses requested page 2 and advances to 3", func(t *testing.T) {
				got, err := runContextRefreshTest(t, ep.argv, nil, stubResp(ep, map[string]any{
					"hasMore": true, "items": []any{map[string]any{"termId": termID}},
				}))
				if err != nil || got["outcome"] != "success" {
					t.Fatalf("%s omitted page failed: err=%v body=%#v", ep.name, err, got)
				}
				pag := got["meta"].(map[string]any)["pagination"].(map[string]any)
				if pag["endpoint_exhausted"] != false || pag["next_token"] != "3" {
					t.Fatalf("%s omitted page expected next_token=3, got %#v", ep.name, pag)
				}
			})

			t.Run(ep.name+"/positive null page uses requested page 2 and terminal page hasMore=false", func(t *testing.T) {
				got, err := runContextRefreshTest(t, ep.argv, nil, stubResp(ep, map[string]any{
					"page": nil, "hasMore": false, "items": []any{},
				}))
				if err != nil || got["outcome"] != "success" {
					t.Fatalf("%s null page terminal failed: err=%v body=%#v", ep.name, err, got)
				}
				pag := got["meta"].(map[string]any)["pagination"].(map[string]any)
				if pag["endpoint_exhausted"] != true || pag["next_token"] != nil {
					t.Fatalf("%s terminal page mismatch: %#v", ep.name, pag)
				}
			})

			t.Run(ep.name+"/positive explicit matching page 2 advances to 3", func(t *testing.T) {
				got, err := runContextRefreshTest(t, ep.argv, nil, stubResp(ep, map[string]any{
					"page": 2, "hasMore": true, "items": []any{map[string]any{"termId": termID}},
				}))
				if err != nil || got["outcome"] != "success" {
					t.Fatalf("%s matching page failed: err=%v body=%#v", ep.name, err, got)
				}
				pag := got["meta"].(map[string]any)["pagination"].(map[string]any)
				if pag["endpoint_exhausted"] != false || pag["next_token"] != "3" {
					t.Fatalf("%s matching page expected next_token=3, got %#v", ep.name, pag)
				}
			})

			for _, neg := range []struct {
				name   string
				result map[string]any
			}{
				{"mismatched earlier page 1 with hasMore true", map[string]any{"page": 1, "hasMore": true, "items": []any{}}},
				{"mismatched earlier page 1 with hasMore false", map[string]any{"page": 1, "hasMore": false, "items": []any{}}},
				{"mismatched later page 3 with hasMore true", map[string]any{"page": 3, "hasMore": true, "items": []any{}}},
				{"invalid page 0", map[string]any{"page": 0, "hasMore": true, "items": []any{}}},
				{"invalid negative page", map[string]any{"page": -2, "hasMore": true, "items": []any{}}},
				{"invalid string page", map[string]any{"page": "2", "hasMore": true, "items": []any{}}},
				{"invalid fractional page", map[string]any{"page": 2.5, "hasMore": true, "items": []any{}}},
				{"missing hasMore", map[string]any{"page": 2, "items": []any{}}},
				{"null hasMore", map[string]any{"page": 2, "hasMore": nil, "items": []any{}}},
				{"non-bool string hasMore", map[string]any{"page": 2, "hasMore": "true", "items": []any{}}},
				{"non-bool int hasMore", map[string]any{"page": 2, "hasMore": 1, "items": []any{}}},
				{"non-array items", map[string]any{"page": 2, "hasMore": false, "items": "bad"}},
			} {
				t.Run(ep.name+"/negative/"+neg.name, func(t *testing.T) {
					_, err := runContextRefreshTest(t, ep.argv, nil, stubResp(ep, neg.result))
					var typed *apperrors.Error
					if !errors.As(err, &typed) || typed.Reason != "pagination_inconsistent" {
						t.Fatalf("%s %s expected pagination_inconsistent, got %#v", ep.name, neg.name, err)
					}
					if typed.ServerDiag.TraceID != "tr-term-page-guard" || typed.Details["requestPage"] != 2 || typed.Details["mcp_tool"] != ep.tool {
						t.Fatalf("%s %s missing diagnostics: %#v", ep.name, neg.name, typed)
					}
				})
			}
		}

		// Direct guard checks for invalid/non-advancing reqPage boundaries (<=0 and overflow).
		for _, badReqPage := range []int{0, -1, math.MaxInt} {
			_, err := contextTermPageMeta(map[string]any{"hasMore": true, "items": []any{}}, badReqPage, contextTermListTool)
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.Reason != "pagination_inconsistent" {
				t.Fatalf("reqPage=%d expected pagination_inconsistent, got %#v", badReqPage, err)
			}
		}
	})
}
