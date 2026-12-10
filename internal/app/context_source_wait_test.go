// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func TestCrossPlatformCoverageContextFilteredWaitUsesCompleteSelectedSourceEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, root, outcome string
		filter              []string
		modify              func([]any) []any
		wantError           bool
	}{
		{name: "ready source in partial space", root: "PARTIAL", filter: []string{"selected"}, outcome: "success"},
		{name: "root failure remains a failure", root: "FAILED", filter: []string{"selected"}, wantError: true},
		{name: "whole space remains partial", root: "PARTIAL", outcome: "pending"},
		{name: "whole space remains failed", root: "FAILED", wantError: true},
		{name: "missing selected source", root: "PARTIAL", filter: []string{"selected", "missing"}, outcome: "pending"},
		{name: "empty source page", root: "PARTIAL", filter: []string{"selected"}, outcome: "pending", modify: func([]any) []any { return []any{} }},
		{name: "unrequested source", root: "READY", filter: []string{"other"}, wantError: true},
		{name: "duplicate source", root: "READY", filter: []string{"selected"}, wantError: true, modify: func(rows []any) []any { return append(rows, rows[0]) }},
		{name: "source identity missing", root: "READY", filter: []string{"selected"}, wantError: true, modify: func(rows []any) []any { delete(rows[0].(map[string]any), "sourceScopeId"); return rows }},
		{name: "publication still running", root: "PARTIAL", filter: []string{"selected"}, outcome: "pending", modify: func(rows []any) []any {
			rows[0].(map[string]any)["progressSteps"].([]any)[4].(map[string]any)["status"] = "RUNNING"
			return rows
		}},
		{name: "incomplete source in failed space", root: "FAILED", filter: []string{"selected"}, wantError: true, modify: func(rows []any) []any {
			rows[0].(map[string]any)["algorithmStatus"] = "COMPILING"
			return rows
		}},
		{name: "selected source failed", root: "PARTIAL", filter: []string{"selected"}, wantError: true, modify: func(rows []any) []any { rows[0].(map[string]any)["algorithmStatus"] = "FAILED"; return rows }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := contextReadySourceForTest()
			row["sourceScopeId"] = "selected"
			rows := []any{row}
			if tc.modify != nil {
				rows = tc.modify(rows)
			}
			runtime := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, tool string, _ map[string]any) (transport.ToolCallResult, error) {
					if tool != contextSourceStatusTool {
						t.Fatal(tool)
					}
					return contextTestResult(t, map[string]any{"status": tc.root, "hasMore": false, "sources": rows}), nil
				}}, nil
			}}
			result, err := runtime.waitSourceStatus(context.Background(), "set-a", tc.filter, time.Millisecond)
			if tc.wantError {
				if err == nil {
					t.Fatalf("unconfirmed source selection became %v", result)
				}
				return
			}
			if err != nil || string(result.Outcome()) != tc.outcome {
				t.Fatalf("want %s, got %v %v", tc.outcome, result, err)
			}
			if tc.outcome == "success" {
				encoded, _ := json.Marshal(result.Data())
				var data map[string]any
				_ = json.Unmarshal(encoded, &data)
				if data["status"] != "READY" || data["pages"].([]any)[0].(map[string]any)["status"] != tc.root {
					t.Fatalf("selected readiness rewrote the raw space status: %v", data)
				}
				if ids := data["sourceScopeIds"].([]any); len(ids) != 1 || ids[0] != "selected" {
					t.Fatalf("selected result lost its scope: %v", data)
				}
			}
		})
	}
}

func TestCrossPlatformCoverageContextFilteredWaitPreservesRefreshGenerationFence(t *testing.T) {
	for _, tc := range []struct {
		name, root, outcome string
		generation          int
	}{
		{"old ready snapshot", "PARTIAL", "pending", 7},
		{"new published snapshot", "PARTIAL", "success", 8},
		{"old failed snapshot", "FAILED", "pending", 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := contextReadySourceForTest()
			row["sourceScopeId"], row["learningGeneration"] = "selected", tc.generation
			runtime := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) {
				return contextSession{invoke: func(context.Context, string, map[string]any) (transport.ToolCallResult, error) {
					return contextTestResult(t, map[string]any{"status": tc.root, "hasMore": false, "sources": []any{row}}), nil
				}}, nil
			}}
			after := 7
			result, err := runtime.waitSourceStatusAfter(context.Background(), "set-a", []string{"selected"}, time.Millisecond, &after)
			if err != nil || string(result.Outcome()) != tc.outcome {
				t.Fatalf("source readiness bypassed generation fence: %v %v", result, err)
			}
		})
	}
}
