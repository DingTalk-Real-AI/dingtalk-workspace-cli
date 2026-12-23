// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"reflect"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func TestCrossPlatformCoverageContextCustomerGraphCommands(t *testing.T) {
	const customerID = "cg2.fixture"
	row := map[string]any{"id": customerID, "type": "customer", "contact_count": 2}
	for _, tc := range []struct {
		name    string
		argv    []string
		tool    string
		request map[string]any
		reply   map[string]any
		outcome string
	}{
		{
			name:    "first customer page",
			argv:    []string{"customer-graph-search", "--type", "customer", "--top-k", "2"},
			tool:    contextCustomerGraphSearchTool,
			request: map[string]any{"types": []string{"customer"}, "top_k": 2},
			reply: map[string]any{"status": "completed", "items": []any{row}, "has_more": true, "next_cursor": "cgs2.next",
				"source_result": map[string]any{"total_count": 9}},
			outcome: "success",
		},
		{
			name:    "last customer page keeps original filter and omits default top k",
			argv:    []string{"customer-graph-search", "--type", "customer", "--cursor", "cgs2.next", "--filters", `{"tags":["active"]}` + " \t\n"},
			tool:    contextCustomerGraphSearchTool,
			request: map[string]any{"types": []string{"customer"}, "cursor": "cgs2.next", "filters": map[string]any{"tags": []any{"active"}}},
			reply:   map[string]any{"status": "completed", "items": []any{}, "has_more": false, "next_cursor": nil},
			outcome: "success",
		},
		{
			name: "details by existing ID",
			argv: []string{"customer-graph-get", "--id", customerID},
			tool: contextCustomerGraphGetTool, request: map[string]any{"id": customerID},
			reply: map[string]any{"status": "completed", "item": row}, outcome: "success",
		},
		{
			name: "partial relation page can report more without a cursor",
			argv: []string{"customer-graph-get", "--id", "cg1.fixture", "--relation", "contacts", "--limit", "5"},
			tool: contextCustomerGraphGetTool, request: map[string]any{"id": "cg1.fixture", "relation": "contacts", "limit": 5},
			reply: map[string]any{"status": "partial", "items": []any{}, "has_more": true, "next_cursor": nil}, outcome: "partial_failure",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			runtime := contextStubSession(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
				calls++
				if tool != tc.tool || !reflect.DeepEqual(args, map[string]any{"payload": tc.request}) {
					t.Fatalf("got %s %#v, want %s with payload %#v", tool, args, tc.tool, tc.request)
				}
				return contextTestResult(t, map[string]any{"success": true, "result": tc.reply}), nil
			})
			got, exit := contextGuidanceRunRoot(t, runtime, tc.argv...)
			if calls != 1 || exit != 0 || got["outcome"] != tc.outcome {
				t.Fatalf("calls=%d exit=%d got=%#v", calls, exit, got)
			}
			data := got["data"].(map[string]any)
			if tc.outcome == "partial_failure" {
				result := data["succeeded"].([]any)[0].(map[string]any)
				data = result["result"].(map[string]any)
			}
			for _, field := range []string{"status", "has_more", "next_cursor"} {
				if data[field] != tc.reply[field] {
					t.Errorf("%s = %v, want %v", field, data[field], tc.reply[field])
				}
			}
			if source, ok := data["source_result"].(map[string]any); ok && source["total_count"] != float64(9) {
				t.Errorf("total_count lost: %v", source)
			}
			if more, ok := tc.reply["has_more"].(bool); ok {
				if more && tc.reply["next_cursor"] == nil {
					if meta, ok := got["meta"].(map[string]any); ok && meta["pagination"] != nil {
						t.Errorf("reported pagination with an unusable cursor: %v", meta)
					}
					return
				}
				pagination := got["meta"].(map[string]any)["pagination"].(map[string]any)
				if pagination["endpoint_exhausted"] != !more || pagination["next_token"] != tc.reply["next_cursor"] {
					t.Errorf("pagination does not match server response: %v", pagination)
				}
			}
		})
	}
}

func TestCrossPlatformCoverageContextCustomerGraphFailuresAndPreview(t *testing.T) {
	for _, tc := range []struct {
		code string
		hint string
	}{
		{"VIEW_NOT_FOUND", "客户图谱角色"},
		{"NOT_FOUND_OR_FORBIDDEN", "客户图谱角色"},
		{"PROJECTION_MISMATCH", "当前快照"},
		{"INVALID_CURSOR", "从首页开始"},
		{"INVALID_ARGUMENT", "参数"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			runtime := contextStubSession(t, func(_ string, _ map[string]any) (transport.ToolCallResult, error) {
				return contextTestResult(t, map[string]any{"success": false, "errorCode": tc.code, "errorMsg": "fixture", "traceId": "test-trace"}), nil
			})
			got, exit := contextGuidanceRunRoot(t, runtime, "customer-graph-search", "--query", "fixture")
			gotErr := got["error"].(map[string]any)
			if exit == 0 || gotErr["upstream_code"] != tc.code || gotErr["trace_id"] != "test-trace" ||
				!strings.Contains(stringMapValue(gotErr, "hint"), tc.hint) {
				t.Fatalf("business failure lost diagnostics (exit=%d): %v", exit, gotErr)
			}
		})
	}
	rejectCall := contextStubSession(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
		t.Fatalf("unexpected call to %s with %#v", tool, args)
		return transport.ToolCallResult{}, nil
	})
	for _, argv := range [][]string{
		{"customer-graph-search"}, {"customer-graph-search", "--type", "spaces"},
		{"customer-graph-search", "--query", "fixture", "--top-k", "0"},
		{"customer-graph-search", "--filters", `{"tags":["a"],"tags":["b"]}`},
		{"customer-graph-search", "--filters", `{"tags":["a"]}garbage`},
		{"customer-graph-search", "--filters", `{"tags":["a"]}{}`},
		{"customer-graph-get"}, {"customer-graph-get", "--id", "cg2.fixture", "--limit", "51"},
	} {
		if got, exit := contextGuidanceRunRoot(t, rejectCall, argv...); exit != 3 {
			t.Errorf("argv=%v exit=%d: %v", argv, exit, got)
		}
	}
	got, exit := contextGuidanceRunRoot(t, rejectCall, "customer-graph-search", "--query", "fixture", "--dry-run")
	data, _ := got["data"].(map[string]any)
	if exit != 0 || data["tool"] != contextCustomerGraphSearchTool || data["executed"] != false {
		t.Fatalf("invalid preview (exit=%d): %v", exit, got)
	}
}

func TestCrossPlatformCoverageContextCustomerGraphMalformedResults(t *testing.T) {
	for _, payload := range []map[string]any{
		{"status": "error", "items": []any{}},
		{"status": "completed"},
		{"status": "completed", "items": "invalid"},
	} {
		runtime := contextStubSession(t, func(_ string, _ map[string]any) (transport.ToolCallResult, error) {
			return contextTestResult(t, payload), nil
		})
		got, exit := contextGuidanceRunRoot(t, runtime, "customer-graph-search", "--query", "fixture")
		if exit == 0 || got["error"].(map[string]any)["subtype"] != "context_output_contract_missing" {
			t.Errorf("malformed result misclassified (exit=%d): %v", exit, got)
		}
	}
}

func TestCrossPlatformCoverageContextCustomerGraphTransportErrors(t *testing.T) {
	upstream := apperrors.NewDiscovery("fixture endpoint unavailable", apperrors.WithHint("fixture recovery"))
	for _, failConnect := range []bool{false, true} {
		runtime := contextStubSession(t, func(_ string, _ map[string]any) (transport.ToolCallResult, error) {
			return transport.ToolCallResult{}, upstream
		})
		if failConnect {
			runtime.sessionFn = func(context.Context, string, []string) (contextSession, error) {
				return contextSession{}, upstream
			}
		}
		got, exit := contextGuidanceRunRoot(t, runtime, "customer-graph-search", "--query", "fixture")
		gotErr := got["error"].(map[string]any)
		if exit == 0 || gotErr["hint"] != "fixture recovery" {
			t.Errorf("connect failure=%t exit=%d error=%v", failConnect, exit, gotErr)
		}
	}
}

func TestCrossPlatformCoverageContextCustomerGraphPageContract(t *testing.T) {
	list := []string{"customer-graph-search", "--type", "customer"}
	for _, tc := range []struct {
		name    string
		args    []string
		fields  map[string]any
		outcome string
	}{
		{"missing flag", list, nil, "partial_failure"},
		{"invalid flag", list, map[string]any{"has_more": "false"}, "partial_failure"},
		{"unexpected cursor", list, map[string]any{"has_more": false, "next_cursor": "cgs2.next"}, "partial_failure"},
		{"invalid cursor", list, map[string]any{"has_more": false, "next_cursor": 1}, "partial_failure"},
		{"missing cursor", list, map[string]any{"has_more": true}, "partial_failure"},
		{"blank cursor", list, map[string]any{"has_more": false, "next_cursor": " "}, "partial_failure"},
		{"missing relation flag", []string{"customer-graph-get", "--id", "cg2.fixture", "--relation", "contacts"}, nil, "partial_failure"},
		{"customer tags", []string{"customer-graph-search", "--type", "customer", "--query", "abc", "--filters", `{"tags":["demo"]}`}, nil, "partial_failure"},
		{"event filter", []string{"customer-graph-search", "--type", "customer", "--filters", `{"states":["active"]}`}, nil, "success"},
		{"general search", []string{"customer-graph-search", "--query", "abc"}, nil, "success"},
		{"mixed types", []string{"customer-graph-search", "--type", "customer,contact"}, nil, "success"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime := contextStubSession(t, func(_ string, _ map[string]any) (transport.ToolCallResult, error) {
				result := map[string]any{"status": "completed", "items": []any{map[string]any{"id": "cg2.fixture"}}}
				for k, v := range tc.fields {
					result[k] = v
				}
				return contextTestResult(t, map[string]any{"success": true, "result": result}), nil
			})
			got, _ := contextGuidanceRunRoot(t, runtime, tc.args...)
			meta, _ := got["meta"].(map[string]any)
			if got["outcome"] != tc.outcome || meta["pagination"] != nil {
				t.Fatalf("unexpected page: %v", got)
			}
			data := got["data"].(map[string]any)
			if tc.outcome == "partial_failure" {
				data = data["succeeded"].([]any)[0].(map[string]any)["result"].(map[string]any)
			}
			if data["items"].([]any)[0].(map[string]any)["id"] != "cg2.fixture" {
				t.Fatalf("lost row: %v", data)
			}
		})
	}
}
