// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/audit"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

// Runner.Run starts a token prefetch per invocation, even with an explicit
// fixture token. Join all prefetches before restoring the seam and config dir.
func stubContextRunnerPrefetch(t *testing.T, calls int) {
	t.Helper()
	done := make(chan struct{}, calls)
	testseam.Swap(t, &runnerGetCachedRuntimeToken, func(context.Context) (string, error) {
		done <- struct{}{}
		return "test-token", nil
	})
	t.Cleanup(func() {
		timeout := time.After(5 * time.Second)
		for range calls {
			select {
			case <-done:
			case <-timeout:
				t.Fatal("token prefetch did not finish before EC fixture cleanup")
			}
		}
	})
}

func TestCrossPlatformCoverageContextRunnerScopeAndReceipt(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	stubContextRunnerPrefetch(t, 2)
	client := transport.NewClient(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var req struct {
			ID     int
			Method string
			Params struct {
				Name      string
				Arguments struct{ ContextSetID string }
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			return nil, err
		}
		result := `{"tools":[{"name":"context_set_sources_add","inputSchema":{"type":"object","properties":{"contextSetId":{"type":"string"}}}}]}`
		if req.Method == "tools/call" {
			id := req.Params.Arguments.ContextSetID
			if req.Params.Name != contextCompleteAddTool || r.Header.Get(contextScopeHeader) != id {
				t.Errorf("wrong scope for %s", id)
			}
			result = fmt.Sprintf(`{"_meta":{"traceId":"trace-%s"},"structuredContent":{"contextSetId":"%s","generation":9007199254740993}}`, id, id)
		}
		body := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":%s}`, req.ID, result)
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})})
	original := client.HTTPClient
	runtime := &contextRuntime{runner: &runtimeRunner{transport: client, auditSink: audit.NopSink{}}, flags: &GlobalFlags{Token: "test-token", Timeout: 10}}
	var wg sync.WaitGroup
	for _, id := range []string{"set-a", "set-b"} {
		session, err := runtime.session(t.Context(), contextSourceMCPID, []string{id})
		if err != nil {
			t.Fatal(err)
		}
		wg.Go(func() {
			got, err := session.call(t.Context(), contextCompleteAddTool, map[string]any{"contextSetId": id})
			if err != nil || got["contextSetId"] != id || got["traceId"] != "trace-"+id || got["generation"] != json.Number("9007199254740993") {
				t.Errorf("wrong source receipt for %s: %v, %v", id, got, err)
			}
		})
	}
	wg.Wait()
	if client.HTTPClient != original || client.ExtraHeaders[contextScopeHeader] != "" || client.SnapshotRecorder != nil {
		t.Error("session modified shared transport")
	}
}

func TestCrossPlatformCoverageContextRunnerFailures(t *testing.T) {
	schema := transport.ToolDescriptor{Name: "read", InputSchema: map[string]any{"type": "object"}}
	for _, tc := range []struct {
		tools  []transport.ToolDescriptor
		reason string
	}{
		{nil, "published_mcp_tool_not_found"},
		{[]transport.ToolDescriptor{schema, schema}, "published_mcp_tool_ambiguous"},
		{[]transport.ToolDescriptor{{Name: "read"}}, "published_mcp_input_schema_unavailable"},
	} {
		_, err := contextValidatedArgs(tc.tools, "read", nil)
		requireContextReason(t, err, tc.reason)
	}
	_, err := contextValidatedArgs([]transport.ToolDescriptor{schema}, "read", map[string]any{"bad": make(chan bool)})
	requireContextReason(t, err, "published_mcp_tool_args_unserializable")
	denied := apperrors.NewAPI("拒绝", apperrors.WithReason("business_error"), apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: contextProductGrayDeniedCode, TraceID: "fixture"}))
	got := requireContextReason(t, contextRunnerError(denied), "context_business_error")
	if got.Message != contextProductGrayDeniedMessage || got.ServerDiag.TraceID != "fixture" {
		t.Error("lost gray error diagnostics")
	}
	generic := apperrors.NewAPI("Dataset replacement rejected",
		apperrors.WithReason("business_error"),
		apperrors.WithHint(contextGenericBusinessHint),
		apperrors.WithActions(contextGenericBusinessAction),
		apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: "SOURCE_MANAGED_EXTERNALLY", TraceID: "tr-ext"}))
	gotGeneric := requireContextReason(t, contextRunnerError(generic), "context_business_error")
	if gotGeneric.Hint != "" || len(gotGeneric.Actions) != 0 || gotGeneric.ServerDiag.ServerErrorCode != "SOURCE_MANAGED_EXTERNALLY" || gotGeneric.ServerDiag.TraceID != "tr-ext" {
		t.Fatalf("generic runner fallback hint/action was not cleared: %+v", gotGeneric)
	}
	specific := apperrors.NewAPI("custom failure",
		apperrors.WithReason("mcp_tool_error"),
		apperrors.WithHint("specific classified hint"),
		apperrors.WithActions("dws auth status"))
	gotSpecific := requireContextReason(t, contextRunnerError(specific), "context_business_error")
	if gotSpecific.Hint != "specific classified hint" || len(gotSpecific.Actions) != 1 || gotSpecific.Actions[0] != "dws auth status" {
		t.Fatalf("specific classified hint/action was dropped: %+v", gotSpecific)
	}
	lost := apperrors.NewAPI("timeout", apperrors.WithOperation("tools/call"), apperrors.WithCause(&transport.CallError{Stage: transport.CallStageRequest}))
	requireContextReason(t, contextRunnerError(lost), "published_mcp_execution_unknown")
	for _, direct := range []error{errors.New("unavailable"), apperrors.NewAuth("login required"), apperrors.NewAPI("unsent", apperrors.WithOperation("tools/call"), apperrors.WithExecutionStarted(false), apperrors.WithCause(&transport.CallError{Stage: transport.CallStageRequest}))} {
		if contextRunnerError(direct) != direct {
			t.Error("non-execution error became retryable")
		}
	}
}
