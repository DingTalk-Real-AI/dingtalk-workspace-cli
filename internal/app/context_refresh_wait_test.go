// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func TestCrossPlatformCoverageContextRefreshWaitPublishedAlgorithmStatus(t *testing.T) {
	for _, tc := range []struct{ root, algorithm, want string }{
		{"READY", "SUCCEEDED", "READY"},
		{"LEARNING", "SUCCEEDED", "LEARNING"},
		{"READY", "RUNNING", "PENDING"},
		{"READY", "UNKNOWN", "PENDING"},
		{"READY", "FAILED", "FAILED"},
	} {
		t.Run(tc.root+"/"+tc.algorithm, func(t *testing.T) {
			source := contextReadySourceForTest()
			source["algorithmStatus"] = tc.algorithm
			state, err := contextSourceBuildState([]map[string]any{{"status": tc.root, "sources": []any{source}}}, nil)
			if err != nil || state != tc.want {
				t.Fatalf("published status: %s %v; want %s", state, err, tc.want)
			}
		})
	}
}

func TestCrossPlatformCoverageContextRefreshWaitGeneration(t *testing.T) {
	for _, tc := range []struct {
		name       string
		generation any
		sourceID   string
		status     string
		want       string
	}{
		{"new-generation", 8, "src-a", "READY", "success"},
		{"new-source-ready-with-space-lag", 8, "src-a", "LEARNING", "success"},
		{"old-generation", 7, "src-a", "READY", "pending"},
		{"regressed-generation", 6, "src-a", "READY", "pending"},
		{"missing-generation", nil, "src-a", "READY", "pending"},
		{"different-source", 8, "src-other", "READY", "pending"},
		{"old-failure", 7, "src-a", "FAILED", "pending"},
		{"new-failure", 8, "src-a", "FAILED", "failure"},
		{"new-unpublished", 8, "src-a", "COMPILING", "pending"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			got, err := runContextRefreshTest(t, []string{"source", "status", "--context-set", "set-a", "--source-id", "src-a", "--wait", "--wait-timeout", "1", "--after-learning-generation", "7"}, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
				calls++
				if tool != contextSourceStatusTool || !reflect.DeepEqual(args, map[string]any{"contextSetId": "set-a", "sourceScopeIds": []any{"src-a"}, "pageSize": contextPageSize}) {
					t.Fatalf("local wait options leaked to MCP: %s %v", tool, args)
				}
				source := contextReadySourceForTest()
				source["sourceScopeId"] = tc.sourceID
				source["learningGeneration"] = tc.generation
				source["algorithmStatus"] = "SUCCEEDED"
				if tc.name == "new-unpublished" {
					// A filtered wait uses the selected source's publication evidence,
					// independently of the space summary. Model an actual unfinished source.
					source["status"] = "COMPILING"
					source["progressSteps"].([]any)[4].(map[string]any)["status"] = "RUNNING"
				}
				return contextTestResult(t, map[string]any{"status": tc.status, "sources": []any{source}, "hasMore": false}), nil
			})
			if tc.want == "failure" {
				var classified *apperrors.Error
				if !errors.As(err, &classified) || classified.Reason != "context_source_build_failed" || calls != 1 {
					t.Fatalf("new run failure: %v calls=%d", err, calls)
				}
				return
			}
			if err != nil || got["outcome"] != tc.want || calls != 1 {
				t.Fatalf("generation wait: %v %v calls=%d", got, err, calls)
			}
			if tc.want == "pending" && !strings.Contains(got["meta"].(map[string]any)["operation"].(map[string]any)["next_command"].(string), "--after-learning-generation 7") {
				t.Fatalf("continuation lost generation fence: %v", got)
			}
		})
	}
}

func TestCrossPlatformCoverageContextRefreshWaitZeroGenerationAndCancellation(t *testing.T) {
	got, err := runContextRefreshTest(t, []string{"source", "status", "--context-set", "set-a", "--source-id", "src-a", "--wait", "--after-learning-generation", "0"}, func(string, map[string]any) (transport.ToolCallResult, error) {
		source := contextReadySourceForTest()
		source["sourceScopeId"], source["learningGeneration"] = "src-a", 1
		return contextTestResult(t, map[string]any{"status": "READY", "sources": []any{source}, "hasMore": false}), nil
	})
	if err != nil || got["outcome"] != "success" {
		t.Fatalf("explicit zero generation: %v %v", got, err)
	}
	runtime := &contextRuntime{sessionFn: func(ctx context.Context, _ string, _ []string) (contextSession, error) {
		return contextSession{}, ctx.Err()
	}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = runtime.waitSourceStatus(ctx, "set-a", []string{"src-a"}, time.Second)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("caller cancellation must not become a pending timeout: %v", err)
	}
}

func TestCrossPlatformCoverageContextRefreshWaitRejectsUnscopedGeneration(t *testing.T) {
	for _, flags := range []string{
		"--after-learning-generation 7 --source-id src-a",
		"--wait --after-learning-generation -1 --source-id src-a",
		"--wait --after-learning-generation 7",
		"--wait --after-learning-generation 7 --source-id src-a,src-b",
	} {
		_, err := runContextRefreshTest(t, append([]string{"source", "status", "--context-set", "set-a"}, strings.Fields(flags)...), func(string, map[string]any) (transport.ToolCallResult, error) {
			t.Fatal("invalid generation wait reached network")
			return transport.ToolCallResult{}, nil
		})
		var classified *apperrors.Error
		if !errors.As(err, &classified) || classified.ExitCode() != 3 {
			t.Fatalf("validation: %v", err)
		}
	}
}

func TestCrossPlatformCoverageContextRefreshWaitBoundsInFlightRequest(t *testing.T) {
	runtime := &contextRuntime{sessionFn: func(ctx context.Context, _ string, _ []string) (contextSession, error) {
		<-ctx.Done()
		return contextSession{}, ctx.Err()
	}}
	started := time.Now()
	result, err := runtime.waitSourceStatus(context.Background(), "set-a", []string{"src-a"}, 10*time.Millisecond)
	if err != nil || result.Outcome() != output.OutcomePending || time.Since(started) > time.Second {
		t.Fatalf("bounded wait: %v %v elapsed=%s", result, err, time.Since(started))
	}
}
