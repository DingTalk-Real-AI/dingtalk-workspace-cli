// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func TestCrossPlatformCoverageContextMaterialRecall(t *testing.T) {
	for _, tc := range []struct {
		name, tool   string
		argv         []string
		want         map[string]any
		payload      map[string]any
		exit         int
		upstreamCode string
	}{
		{
			name: "team contributor and partial sources", tool: contextRecallMaterialsTool,
			argv: []string{"material", "recall", "--question", " Onboarding ", "--questioner", "123456",
				"--source-type", "DOC,MINUTES", "--source-type", "WIKI", "--keyword", " access ", "--keyword", " accounts ", "--limit", "7"},
			want: map[string]any{"question": "Onboarding", "questioner": "123456", "sourceTypes": []string{"DOC", "MINUTES", "WIKI"},
				"keywordList": []string{"access", "accounts"}, "limit": 7},
			payload: map[string]any{"success": true, "result": map[string]any{
				"status": "PARTIAL", "questioner": "123456", "items": []any{map[string]any{"resourceId": "fixture-document"}},
				"sources": []any{map[string]any{"sourceType": "DOC", "status": "SUCCESS"}, map[string]any{"sourceType": "MINUTES", "status": "FAILED"}},
				"traceId": "fixture-trace",
			}},
		},
		{
			name: "team empty recall preserves the questioner string", tool: contextRecallMaterialsTool,
			argv: []string{"material", "recall", "--question", "Onboarding", "--questioner", "00123456", "--source-type", "DOC"},
			want: map[string]any{"question": "Onboarding", "questioner": "00123456", "sourceTypes": []string{"DOC"}},
			payload: map[string]any{"success": true, "result": map[string]any{
				"status": "COMPLETE", "questioner": "00123456", "items": []any{}, "sources": []any{},
			}},
		},
		{
			name: "team business failure can omit result", tool: contextRecallMaterialsTool,
			argv:    []string{"material", "recall", "--question", "Onboarding", "--questioner", "123456", "--source-type", "DOC"},
			want:    map[string]any{"question": "Onboarding", "questioner": "123456", "sourceTypes": []string{"DOC"}},
			payload: map[string]any{"success": false, "errorCode": "PERMISSION_DENIED", "errorMsg": "Recall is not allowed"},
			exit:    1, upstreamCode: "PERMISSION_DENIED",
		},
		{
			name: "admin uses active login", tool: contextAdminRecallMaterialsTool,
			argv: []string{"material", "admin-recall", "--question", "Onboarding"},
			want: map[string]any{"question": "Onboarding"},
			payload: map[string]any{"success": true, "result": map[string]any{
				"status": "COMPLETE", "items": []any{}, "sources": []any{},
			}},
		},
		{
			name: "admin role denied", tool: contextAdminRecallMaterialsTool,
			argv:    []string{"material", "admin-recall", "--question", "Onboarding"},
			want:    map[string]any{"question": "Onboarding"},
			payload: map[string]any{"success": false, "errorCode": "PERMISSION_DENIED", "errorMsg": "Organization admin required"},
			exit:    1, upstreamCode: "PERMISSION_DENIED",
		},
		{
			name: "incomplete upstream receipt", tool: contextAdminRecallMaterialsTool,
			argv:    []string{"material", "admin-recall", "--question", "Onboarding"},
			want:    map[string]any{"question": "Onboarding"},
			payload: map[string]any{"success": true, "result": map[string]any{"status": "COMPLETE"}},
			exit:    1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime := &contextRuntime{sessionFn: func(_ context.Context, mcpID string, scope []string) (contextSession, error) {
				if mcpID != contextSourceMCPID || len(scope) != 0 {
					t.Fatalf("unexpected MCP target %s, %v", mcpID, scope)
				}
				return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
					if tool != tc.tool || !reflect.DeepEqual(args, tc.want) {
						t.Fatalf("got %s %+v, want %s %+v", tool, args, tc.tool, tc.want)
					}
					return transport.ToolCallResult{StructuredContent: tc.payload}, nil
				}}, nil
			}}
			result, exit := contextGuidanceRunRoot(t, runtime, tc.argv...)
			if exit != tc.exit {
				t.Fatalf("exit=%d, result=%+v", exit, result)
			}
			if exit == 0 && !reflect.DeepEqual(result["data"], tc.payload["result"]) {
				t.Fatalf("lost recall diagnostics: %+v", result)
			}
			if tc.upstreamCode != "" && result["error"].(map[string]any)["upstream_code"] != tc.upstreamCode {
				t.Fatalf("lost upstream business error: %+v", result)
			}
		})
	}
}

func TestCrossPlatformCoverageContextMaterialRecallResultSchema(t *testing.T) {
	for path, wantQuestionerType := range map[string]string{
		"ec material recall":       "string",
		"ec material admin-recall": "",
	} {
		t.Run(path, func(t *testing.T) {
			leaf := executeSchemaQueryWithRoot(t, newECTrialTestRoot(), "--cli-path", path, "--compact")
			result := leaf["result"].(map[string]any)
			schema := result["data_schema"].(map[string]any)
			properties := schema["properties"].(map[string]any)
			questioner, _ := properties["questioner"].(map[string]any)
			if gotType := stringMapValue(questioner, "type"); gotType != wantQuestionerType {
				t.Fatalf("questioner schema type = %q, want %q", gotType, wantQuestionerType)
			}
		})
	}
}

func TestCrossPlatformCoverageContextRecommendationSave(t *testing.T) {
	file := filepath.Join(t.TempDir(), "recommendations.json")
	input := `[{"name":"Onboarding","description":"Account access","materials":[{"sourceType":"DOC","sourceId":"doc-1","sourceName":"A title","sourceUrl":"https://alidocs.dingtalk.com/i/nodes/doc-1"}]},{"name":"Handbook","description":"Quick reference","materials":[{"sourceType":"WIKI","sourceId":"item-2"}]}]`
	if err := os.WriteFile(file, []byte(input), 0600); err != nil {
		t.Fatal(err)
	}
	argv := []string{"recommendation", "save", "--request-id", "fixture-save-1", "--recommendation-scope", "ORGANIZATION",
		"--recommendations-file", file, "--yes"}
	for _, tc := range []struct {
		name    string
		payload map[string]any
		exit    int
	}{
		{"boolean acknowledgement", map[string]any{"success": true, "result": true}, 0},
		{"negative acknowledgement", map[string]any{"success": true, "result": false}, 1},
		{"business rejection", map[string]any{"success": false, "errorCode": "MATERIAL_UNAVAILABLE"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime := &contextRuntime{sessionFn: func(_ context.Context, mcpID string, scope []string) (contextSession, error) {
				if mcpID != contextSourceMCPID || len(scope) != 0 {
					t.Fatalf("unexpected MCP target %s, %v", mcpID, scope)
				}
				return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
					if tool != contextSaveRecommendationsTool || len(args) != 3 ||
						args["requestId"] != "fixture-save-1" || args["recommendationScope"] != "ORGANIZATION" {
						t.Fatalf("wrong request %s %+v", tool, args)
					}
					raw, err := json.Marshal(args["recommendations"])
					if err != nil || string(raw) != input {
						t.Fatalf("changed recommendation contents or order: %s, %v", raw, err)
					}
					return transport.ToolCallResult{StructuredContent: tc.payload}, nil
				}}, nil
			}}
			result, exit := contextGuidanceRunRoot(t, runtime, argv...)
			if exit != tc.exit {
				t.Fatalf("exit=%d, result=%+v", exit, result)
			}
			if exit == 0 {
				data := result["data"].(map[string]any)
				if data["accepted"] != true || data["submittedCount"] != float64(2) || data["warning"] == nil {
					t.Fatalf("misleading acknowledgement: %+v", data)
				}
			}
		})
	}
}

func TestCrossPlatformCoverageContextMaterialValidation(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"identity":  `[{"name":"n","description":"d","materials":[{"sourceType":"DOC","sourceId":"doc","uid":"1"}]}]`,
		"link":      `[{"name":"n","description":"d","materials":[{"sourceType":"DOC","sourceId":"doc","sourceUrl":"https://login:secret@example.com/doc"}]}]`,
		"duplicate": `[{"name":"n","name":"duplicate","description":"d","materials":[{"sourceType":"DOC","sourceId":"doc"}]}]`,
		"null":      `null`,
		"large":     strings.Repeat(" ", contextRecommendationsMaxBytes+1),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	save := []string{"recommendation", "save", "--request-id", "fixture-id", "--recommendation-scope", "PERSONAL",
		"--recommendations-file"}
	cases := [][]string{
		{"material", "recall", "--question", "test", "--questioner", "+123", "--source-type", "DOC"},
		{"material", "recall", "--question", "test", "--questioner", "123", "--source-type", "DOCUMENT"},
		{"material", "recall", "--question", "test", "--questioner", "123", "--source-type", "DOC", "--limit", "51"},
		{"material", "recall", "--question", "test", "--questioner", "123", "--source-type", "DOC", "--keyword", strings.Repeat("文", 2001)},
		{"material", "admin-recall", "--question", "test", "--limit", "0"},
		{"recommendation", "save", "--request-id", "invalid id", "--recommendation-scope", "PERSONAL", "--recommendations-file", "invalid"},
	}
	for _, name := range []string{"identity", "link", "duplicate", "null", "large", "missing", "."} {
		cases = append(cases, append(slices.Clone(save), filepath.Join(dir, name)))
	}
	for _, argv := range cases {
		runtime := &contextRuntime{flags: &GlobalFlags{DryRun: true}, sessionFn: func(context.Context, string, []string) (contextSession, error) {
			t.Fatal("invalid arguments opened an MCP session")
			return contextSession{}, nil
		}}
		result, exit := contextGuidanceRunRoot(t, runtime, append(argv, "--dry-run")...)
		if exit != 3 || result["error"].(map[string]any)["type"] != "validation" {
			t.Fatalf("validation failed to stop command: exit=%d, result=%+v", exit, result)
		}
	}
}
