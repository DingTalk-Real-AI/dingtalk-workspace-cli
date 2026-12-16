// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/publishedmcp"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func TestCrossPlatformCoverageContextItemRetrySurface(t *testing.T) {
	root := newECTrialTestRoot()
	cmd, remainder, err := root.Find([]string{"ec", "retry"})
	if err != nil || len(remainder) != 0 || cmd.Name() != "retry" {
		t.Fatalf("missing ec retry command: command=%v remaining=%v error=%v", cmd, remainder, err)
	}
	for _, flag := range []string{"target", "context-set", "idempotency-key"} {
		if cmd.Flags().Lookup(flag) == nil {
			t.Fatalf("retry is missing --%s", flag)
		}
	}
	for _, flag := range []string{"source", "source-id", "item", "item-id", "item-key"} {
		if cmd.Flags().Lookup(flag) != nil {
			t.Fatalf("space failure retry must not accept --%s", flag)
		}
	}
	tool := schemaContractPayloadForBoundCanonicals(t, root, "ec.item_retry").Tools["ec.item_retry"]
	if tool["effect"] != "write" || tool["confirmation"] != "user_required" || tool["result"] == nil || tool["dry_run"] == nil {
		t.Fatalf("retry has incomplete final Schema: %v", tool)
	}
}

const contextRetryTestSet = "cs_retry_test"

type contextRetryFixture struct {
	runtime      *contextRuntime
	response     any
	sessionError error
	callError    error
	unknownOnce  bool
	answer       string
	sessions     int
	requests     []map[string]any
}

func newContextRetryFixture(t *testing.T, state string) *contextRetryFixture {
	t.Helper()
	f := &contextRetryFixture{answer: "yes\n", response: map[string]any{"success": true, "result": map[string]any{
		"contextSetId": contextRetryTestSet, "outcome": state, "estimatedItemCount": nil,
		"requestedSourceCount": 2, "unsupportedSourceCount": 1,
	}}}
	f.runtime = &contextRuntime{flags: &GlobalFlags{}}
	f.runtime.sessionFn = func(_ context.Context, mcpID string, scope []string) (contextSession, error) {
		f.sessions++
		if mcpID != "10780" || !reflect.DeepEqual(scope, []string{contextRetryTestSet}) {
			t.Fatalf("wrong retry service or Header scope: %s %v", mcpID, scope)
		}
		return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
			if tool != "context_item_failures_retry" {
				t.Fatalf("wrong retry tool: %s", tool)
			}
			request := make(map[string]any, len(args))
			for key, value := range args {
				request[key] = value
			}
			f.requests = append(f.requests, request)
			if f.unknownOnce && len(f.requests) == 1 {
				return transport.ToolCallResult{}, apperrors.NewAPI("unknown execution", apperrors.WithReason("published_mcp_execution_unknown"))
			}
			if f.callError != nil {
				return transport.ToolCallResult{}, f.callError
			}
			return contextTestResult(t, f.response), nil
		}}, f.sessionError
	}
	return f
}

func (f *contextRetryFixture) execute(t *testing.T, argv ...string) (map[string]any, error) {
	t.Helper()
	cmd := newContextItemRetryCommand(f.runtime)
	cmd.PersistentFlags().BoolVar(&f.runtime.flags.DryRun, "dry-run", false, "")
	cmd.PersistentFlags().Bool("yes", false, "")
	cmd.PersistentFlags().String("format", "json", "")
	cmd.SetIn(strings.NewReader(f.answer))
	cmd.SetErr(io.Discard)
	var stdout bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	cmd.SetArgs(argv)
	if err := corecmd.ExecuteForTest(cmd); err != nil {
		return nil, err
	}
	if _, _, err := output.EmitStoredResult(cmd); err != nil {
		t.Fatal(err)
	}
	var envelope map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
		t.Fatalf("invalid unified result: %s: %v", stdout.String(), err)
	}
	return envelope, nil
}

func contextRetryArgs() []string {
	return []string{"--target", "space-failures", "--context-set", contextRetryTestSet, "--idempotency-key", "retry-operation"}
}

func TestCrossPlatformCoverageContextItemRetryOutcomes(t *testing.T) {
	for _, test := range []struct{ state, outcome string }{
		{"ACCEPTED", "pending"}, {"IN_PROGRESS", "pending"}, {"NOTHING_TO_RETRY", "success"},
	} {
		t.Run(test.state, func(t *testing.T) {
			f := newContextRetryFixture(t, test.state)
			envelope, err := f.execute(t, contextRetryArgs()...)
			if err != nil || envelope["outcome"] != test.outcome || envelope["ok"] != true {
				t.Fatalf("retry outcome=%v error=%v", envelope, err)
			}
			want := map[string]any{"contextSetId": contextRetryTestSet, "idempotencyKey": "retry-operation"}
			if len(f.requests) != 1 || !reflect.DeepEqual(f.requests[0], want) {
				t.Fatalf("space retry must send exactly the published fields: %v", f.requests)
			}
			data := envelope["data"].(map[string]any)
			if data["status"] != test.state || data["idempotencyKey"] != "retry-operation" || data["target"] != "space-failures" || data["executed"] != true {
				t.Fatalf("missing operation receipt: %v", data)
			}
			receipt := data["result"].(map[string]any)
			if estimate, exists := receipt["estimatedItemCount"]; !exists || estimate != nil || receipt["unsupportedSourceCount"] != float64(1) {
				t.Fatalf("unknown estimate or unsupported sources lost: %v", receipt)
			}
			if test.outcome == "pending" {
				operation := envelope["meta"].(map[string]any)["operation"].(map[string]any)
				if operation["state"] != test.state || operation["next_command"] != contextStatusNextCommand(contextRetryTestSet, nil) {
					t.Fatalf("asynchronous admission lacks progress guidance: %v", operation)
				}
			}
		})
	}
}

func TestCrossPlatformCoverageContextItemRetryDryRunDoesNotConnect(t *testing.T) {
	f := newContextRetryFixture(t, "ACCEPTED")
	f.answer = ""
	envelope, err := f.execute(t, append(contextRetryArgs(), "--dry-run")...)
	if err != nil || f.sessions != 0 || len(f.requests) != 0 || envelope["dry_run"] != true {
		t.Fatalf("dry-run performed work: result=%v error=%v sessions=%d", envelope, err, f.sessions)
	}
	data := envelope["data"].(map[string]any)
	if data["executed"] != false || data["tool"] != "context_item_failures_retry" || data["contextSetId"] != contextRetryTestSet || data["idempotencyKey"] != "retry-operation" {
		t.Fatalf("incomplete invocation preview: %v", data)
	}
}

func TestCrossPlatformCoverageContextItemRetryGeneratesRecoverableKey(t *testing.T) {
	f := newContextRetryFixture(t, "ACCEPTED")
	f.unknownOnce = true
	f.runtime.keyFn = func() (string, error) { return "deterministic", nil }
	envelope, err := f.execute(t, "--target", "space-failures", "--context-set", contextRetryTestSet)
	if err != nil || len(f.requests) != 2 || !reflect.DeepEqual(f.requests[0], f.requests[1]) {
		t.Fatalf("unknown result retry changed request: %v %v", f.requests, err)
	}
	key := envelope["data"].(map[string]any)["idempotencyKey"].(string)
	if key != "dws-context-retry-deterministic" || key != f.requests[0]["idempotencyKey"] {
		t.Fatalf("generated key not available for recovery: %q %v", key, f.requests)
	}
}

func TestCrossPlatformCoverageContextItemRetryRejectsInvalidInputBeforeConnecting(t *testing.T) {
	for _, test := range []struct {
		name string
		args []string
	}{
		{"missing-target", []string{"--context-set", contextRetryTestSet}},
		{"missing-space", []string{"--target", "space-failures"}},
		{"unknown-target", []string{"--target", "item", "--context-set", contextRetryTestSet}},
		{"multiple-spaces", []string{"--target", "space-failures", "--context-set", "one,two"}},
		{"blank-space", []string{"--target", "space-failures", "--context-set", " "}},
		{"blank-key", append(contextRetryArgs(), "--idempotency-key", " ")},
		{"long-key", append(contextRetryArgs(), "--idempotency-key", strings.Repeat("a", 257))},
		{"control-key", append(contextRetryArgs(), "--idempotency-key", "a\nb")},
		{"source-forbidden", append(contextRetryArgs(), "--source-id", "source")},
		{"item-forbidden", append(contextRetryArgs(), "--item-id", "item")},
		{"positionals-forbidden", append(contextRetryArgs(), "item")},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newContextRetryFixture(t, "ACCEPTED")
			_, err := f.execute(t, test.args...)
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.Category != apperrors.CategoryValidation || f.sessions != 0 {
				t.Fatalf("invalid input reached MCP or lost validation classification: %v sessions=%d", err, f.sessions)
			}
		})
	}
}

func TestCrossPlatformCoverageContextItemRetryRequiresConfirmation(t *testing.T) {
	for _, answer := range []string{"", "no\n"} {
		t.Run(answer, func(t *testing.T) {
			f := newContextRetryFixture(t, "ACCEPTED")
			f.answer = answer
			if _, err := f.execute(t, contextRetryArgs()...); err == nil || f.sessions != 0 {
				t.Fatalf("unconfirmed retry reached MCP: %v sessions=%d", err, f.sessions)
			}
		})
	}
}

func TestCrossPlatformCoverageContextItemRetryRejectsUnverifiableReceipt(t *testing.T) {
	for _, test := range []struct {
		name     string
		response any
	}{
		{"wrong-space", map[string]any{"contextSetId": "other", "outcome": "ACCEPTED"}},
		{"missing-space", map[string]any{"outcome": "ACCEPTED"}},
		{"missing-status", map[string]any{"contextSetId": contextRetryTestSet}},
		{"unknown-status", map[string]any{"contextSetId": contextRetryTestSet, "outcome": "SUCCEEDED"}},
		{"missing-result", map[string]any{"success": true}},
		{"business-failure", map[string]any{"success": false, "errorCode": "FORBIDDEN", "errorMsg": "not allowed"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newContextRetryFixture(t, "ACCEPTED")
			f.response = test.response
			_, err := f.execute(t, contextRetryArgs()...)
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.Category != apperrors.CategoryAPI || len(f.requests) != 1 {
				t.Fatalf("unverifiable receipt accepted or repeated: %v requests=%v", err, f.requests)
			}
		})
	}
}

func TestCrossPlatformCoverageContextItemRetryDiscoveryFailureDoesNotWrite(t *testing.T) {
	f := newContextRetryFixture(t, "ACCEPTED")
	f.sessionError = errors.New("discovery unavailable")
	if _, err := f.execute(t, contextRetryArgs()...); !errors.Is(err, f.sessionError) || len(f.requests) != 0 {
		t.Fatalf("discovery failure ignored: %v %v", err, f.requests)
	}
}

func TestCrossPlatformCoverageContextItemRetryUnknownResultPreservesRecoveryKey(t *testing.T) {
	f := newContextRetryFixture(t, "ACCEPTED")
	f.callError = apperrors.NewAPI("unknown execution", apperrors.WithReason("published_mcp_execution_unknown"))
	_, err := f.execute(t, contextRetryArgs()...)
	if !errors.Is(err, f.callError) || !strings.Contains(err.Error(), "retry-operation") || len(f.requests) != 2 || !reflect.DeepEqual(f.requests[0], f.requests[1]) {
		t.Fatalf("unknown execution lost key or exceeded retry budget: %v %v", err, f.requests)
	}
}

func TestCrossPlatformCoverageContextItemRetryKeyGenerationFailureDoesNotConnect(t *testing.T) {
	f := newContextRetryFixture(t, "ACCEPTED")
	failure := errors.New("entropy unavailable")
	f.runtime.keyFn = func() (string, error) { return "", failure }
	_, err := f.execute(t, "--target", "space-failures", "--context-set", contextRetryTestSet)
	if !errors.Is(err, failure) || f.sessions != 0 {
		t.Fatalf("failed key generation still connected: %v sessions=%d", err, f.sessions)
	}
}

func TestCrossPlatformCoverageContextItemRetryExplicitConfirmationAndTrim(t *testing.T) {
	f := newContextRetryFixture(t, "ACCEPTED")
	f.answer = ""
	envelope, err := f.execute(t, "--yes", "--target", "space-failures", "--context-set", " "+contextRetryTestSet+" ", "--idempotency-key", " operation ")
	if err != nil || len(f.requests) != 1 || f.requests[0]["idempotencyKey"] != "operation" || envelope["outcome"] != "pending" {
		t.Fatalf("confirmed normalized request failed: %v %v %v", envelope, err, f.requests)
	}
}

// Exercise the real JSON-RPC serializer, discovery, Schema validation and
// result parser with an in-memory HTTP transport; no real network or identity.
func TestCrossPlatformCoverageContextItemRetryPublishedProtocol(t *testing.T) {
	f := newContextRetryFixture(t, "ACCEPTED")
	var methods []string
	f.runtime.sessionFn = func(_ context.Context, mcpID string, scope []string) (contextSession, error) {
		if mcpID != "10780" || !reflect.DeepEqual(scope, []string{contextRetryTestSet}) {
			t.Fatalf("wrong service/scope: %s %v", mcpID, scope)
		}
		base := transport.NewClient(&http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.Header.Get(contextScopeHeader) != contextRetryTestSet || req.Header.Get("Authorization") != "Bearer synthetic-token" {
				t.Fatalf("missing scope or synthetic identity: %v", req.Header)
			}
			var request struct {
				ID     any            `json:"id"`
				Method string         `json:"method"`
				Params map[string]any `json:"params"`
			}
			if err := json.NewDecoder(req.Body).Decode(&request); err != nil {
				return nil, err
			}
			methods = append(methods, request.Method)
			var result any
			switch request.Method {
			case "tools/list":
				result = map[string]any{"tools": []any{map[string]any{
					"name": "context_item_failures_retry", "inputSchema": map[string]any{
						"type": "object", "required": []string{"contextSetId", "idempotencyKey"}, "additionalProperties": false,
						"properties": map[string]any{"contextSetId": map[string]any{"type": "string"}, "idempotencyKey": map[string]any{"type": "string"}},
					},
				}}}
			case "tools/call":
				want := map[string]any{"contextSetId": contextRetryTestSet, "idempotencyKey": "retry-operation"}
				if request.Params["name"] != "context_item_failures_retry" || !reflect.DeepEqual(request.Params["arguments"], want) {
					t.Fatalf("unexpected wire request: %v", request.Params)
				}
				business, err := json.Marshal(f.response)
				if err != nil {
					return nil, err
				}
				result = map[string]any{"content": []any{map[string]any{"type": "text", "text": string(business)}}}
			default:
				return nil, fmt.Errorf("unexpected method %s", request.Method)
			}
			body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result})
			if err != nil {
				return nil, err
			}
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(bytes.NewReader(body)), Request: req}, nil
		})})
		client := publishedmcp.New(base, "synthetic-token", map[string]string{contextScopeHeader: scope[0]})
		return contextSession{invoke: func(ctx context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
			result, err := client.InvokeValidated(ctx, "https://mcp-gw.dingtalk.com/server/fixture", tool, args)
			return result.Result, err
		}}, nil
	}
	envelope, err := f.execute(t, contextRetryArgs()...)
	if err != nil || envelope["outcome"] != "pending" || !reflect.DeepEqual(methods, []string{"tools/list", "tools/call"}) {
		t.Fatalf("published protocol failed: %v %v methods=%v", envelope, err, methods)
	}
}
