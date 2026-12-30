// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	authpkg "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/mcptypes"
)

const (
	contextProductID    = "ec"
	contextServerPath   = "/server/" + contextSourceMCPID
	contextDQProductID  = "ec-dq"
	contextDQServerPath = "/server/" + contextDQMCPID
)

func contextMCPServerTarget(mcpID string) (string, string, error) {
	switch mcpID {
	case "", contextSourceMCPID:
		return contextProductID, contextServerPath, nil
	case contextDQMCPID:
		return contextDQProductID, contextDQServerPath, nil
	default:
		return "", "", apperrors.NewValidation(fmt.Sprintf("不支持的 EC MCP 服务 ID %q", mcpID), apperrors.WithReason("context_source_endpoint_invalid"))
	}
}

// Only the product endpoint belongs in the registry. Each session owns its
// scope, so concurrent requests never change the shared runner or other tools.
func (r *contextRuntime) runnerSession(ctx context.Context, mcpID string, scope []string) (contextSession, error) {
	base, ok := r.runner.(*runtimeRunner)
	if !ok || base == nil || base.transport == nil {
		return contextSession{}, fmt.Errorf("EC MCP runner is not configured")
	}
	productKey, serverPath, err := contextMCPServerTarget(mcpID)
	if err != nil {
		return contextSession{}, err
	}
	runner := *base
	if r.flags != nil {
		runner.globalFlags = r.flags
	}
	profile := authpkg.RuntimeProfile()
	if _, multi, err := runnerResolveMultiProfileSelections(defaultConfigDir(), profile); err != nil {
		return contextSession{}, apperrors.NewValidation(err.Error())
	} else if multi {
		return contextSession{}, apperrors.NewValidation("EC 操作请使用单个 --profile，以同一身份校验和调用工具")
	}
	if _, err := runner.resolveAuthSnapshot(ctx); err != nil {
		return contextSession{}, err
	}
	endpoint := "https://mcp-gw.dingtalk.com" + serverPath
	selected := activeDingTalkGatewayEndpoint(endpoint)
	_, plugin := LookupPluginAuth(productKey)
	_, rootPlugin := LookupPluginAuth(contextProductID)
	if plugin || rootPlugin || hasDirectRuntimeEndpointOverride(productKey) || hasDirectRuntimeEndpointOverride(contextProductID) ||
		!strings.HasPrefix(selected, "https://") || !isDingTalkMCPGatewayEndpoint(selected) {
		return contextSession{}, apperrors.NewAPI("Context 当前 MCP 环境不是可信的钉钉网关", apperrors.WithReason("context_source_endpoint_invalid"))
	}
	AppendDynamicServer(mcptypes.ServerDescriptor{
		Key: productKey, Endpoint: endpoint, CLI: mcptypes.CLIOverlay{ID: productKey},
	})
	if flags := runner.globalFlags; flags != nil && flags.Timeout > 0 {
		runner.transport = runner.transport.WithHTTPTimeout(time.Duration(flags.Timeout) * time.Second)
	}
	runner.transport = runner.transport.WithRedirectsDisabled()
	client := runner.transport.HTTPClient
	client.Transport = contextScopeTransport{next: client.Transport, scope: strings.Join(scope, ","), serverPath: serverPath}
	return contextSession{invoke: func(ctx context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
		tools, err := runner.listProductTools(ctx, productKey, tool, profile)
		if err != nil {
			return transport.ToolCallResult{}, fmt.Errorf("发现已发布 MCP 工具: %w", err)
		}
		normalized, err := contextValidatedArgs(tools, tool, args)
		if err != nil {
			return transport.ToolCallResult{}, err
		}
		return contextRunTool(ctx, runner, productKey, tool, normalized)
	}}, nil
}

type contextScopeTransport struct {
	next       http.RoundTripper
	scope      string
	serverPath string
}

func (t contextScopeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	expectedPath := t.serverPath
	if expectedPath == "" {
		expectedPath = contextServerPath
	}
	if req.URL.Scheme != "https" || !isDingTalkMCPGatewayHost(req.URL.Hostname()) || req.URL.RequestURI() != expectedPath {
		return nil, errors.New("EC 请求地址与固定 MCP 地址不一致")
	}
	req = req.Clone(req.Context())
	req.Header.Del(contextScopeHeader)
	if t.scope != "" {
		req.Header.Set(contextScopeHeader, t.scope)
	}
	return t.next.RoundTrip(req)
}

func contextValidatedArgs(tools []transport.ToolDescriptor, name string, args map[string]any) (map[string]any, error) {
	var selected *transport.ToolDescriptor
	for i := range tools {
		if tools[i].Name != name {
			continue
		}
		if selected != nil {
			return nil, apperrors.NewValidation("EC 工具重名，无法确定参数定义", apperrors.WithReason("published_mcp_tool_ambiguous"))
		}
		selected = &tools[i]
	}
	if selected == nil {
		return nil, apperrors.NewValidation(fmt.Sprintf("已发布 MCP 中不存在工具 %q", name), apperrors.WithReason("published_mcp_tool_not_found"))
	}
	if len(selected.InputSchema) == 0 {
		return nil, apperrors.NewValidation("EC 工具未提供参数定义", apperrors.WithReason("published_mcp_input_schema_unavailable"))
	}
	// Validate the actual JSON types, including typed slices and large IDs.
	raw, err := json.Marshal(args)
	if err != nil {
		return nil, apperrors.NewValidation(err.Error(), apperrors.WithReason("published_mcp_tool_args_unserializable"))
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var normalized map[string]any
	if err := decoder.Decode(&normalized); err != nil {
		return nil, err
	}
	return normalized, contextPublishedInputValidator(name)(normalized, selected.InputSchema)
}

// Add-source item failures can carry a trace only in the MCP envelope.
// The ToolCaller exposes content only. Keep the envelope only until
// contextCompleteAddPayload extracts its trace on this invocation.
type contextSourceReceipt struct {
	next transport.SnapshotRecorder
	raw  json.RawMessage
}

func (r *contextSourceReceipt) RecordJSONRPC(method, endpoint string, request, response []byte) string {
	if method == "tools/call" {
		var envelope struct {
			Result json.RawMessage `json:"result"`
		}
		if json.Unmarshal(response, &envelope) == nil {
			r.raw = envelope.Result
		}
	}
	if r.next != nil {
		return r.next.RecordJSONRPC(method, endpoint, request, response)
	}
	return ""
}

func contextRunTool(ctx context.Context, runner runtimeRunner, productKey, tool string, args map[string]any) (transport.ToolCallResult, error) {
	var receipt contextSourceReceipt
	if tool == contextCompleteAddTool || tool == contextConnectorAddTool || isContextDQTool(tool) {
		receipt.next = runner.transport.SnapshotRecorder
		runner.transport = runner.transport.WithAuth("", nil)
		runner.transport.SnapshotRecorder = &receipt
	}
	caller := newRecordingToolCaller(newToolCallerAdapter(&runner, runner.globalFlags))
	reply, err := caller.CallTool(ctx, productKey, tool, args)
	if err != nil {
		classified := contextRunnerError(err)
		if isContextDQTool(tool) {
			classified = contextDQEnrichRunnerError(tool, receipt.raw, classified)
		}
		return transport.ToolCallResult{}, classified
	}
	if reply == nil || len(reply.Content) == 0 {
		return transport.ToolCallResult{}, apperrors.NewAPI("EC 未获得可确认的 MCP 回执", apperrors.WithReason("context_empty_response"))
	}
	// The adapter serializes the Runner's content map as a JSON text block.
	var payload map[string]any
	decoder := json.NewDecoder(strings.NewReader(reply.Content[0].Text))
	decoder.UseNumber()
	if err := decoder.Decode(&payload); err != nil || len(payload) == 0 {
		return transport.ToolCallResult{}, apperrors.NewAPI("EC 未获得可确认的 MCP 回执", apperrors.WithReason("context_invalid_response"))
	}
	// Runner adds success=true to flat DTOs. Do not turn them into empty envelopes.
	if _, wrapped := payload["result"]; !wrapped && payload["success"] == true && len(payload) > 1 &&
		tool != contextDatasetRefreshPolicyGetTool && tool != contextDatasetRefreshPolicySetTool {
		delete(payload, "success")
	}
	return transport.ToolCallResult{Content: payload, RawResult: receipt.raw}, nil
}

const (
	contextGenericBusinessHint   = "The API returned a business-level error. Check required parameters and values."
	contextGenericMCPToolHint    = "MCP tool returned a business error; check tool parameters and refer to skill documentation."
	contextGenericBusinessAction = "持续失败时保留 Trace ID 和 Server Code 联系服务端排查"
)

func contextRunnerError(err error) error {
	var e *apperrors.Error
	if !errors.As(err, &e) {
		return err
	}
	if e.Reason == "business_error" || e.Reason == "mcp_tool_error" {
		copy := *e
		copy.Reason = "context_business_error"
		if copy.Hint == contextGenericBusinessHint || copy.Hint == contextGenericMCPToolHint {
			copy.Hint = ""
		}
		if len(copy.Actions) == 1 && copy.Actions[0] == contextGenericBusinessAction {
			copy.Actions = nil
		}
		if isContextProductGrayDenied(e) {
			copy.Message = contextProductGrayDeniedMessage
		}
		return &copy
	}
	var callErr *transport.CallError
	if e.Operation == "tools/call" && (e.ExecutionStarted == nil || *e.ExecutionStarted) &&
		(e.Category == apperrors.CategoryDiscovery || (errors.As(err, &callErr) &&
			(callErr.Stage == transport.CallStageRequest || callErr.HTTPStatus >= 500))) {
		copy := *e
		copy.Reason = "published_mcp_execution_unknown"
		copy.Retryable, copy.RetryableSet = false, true
		copy.Hint = "请求可能已到达服务端，请先核对业务结果，不要盲目重放。"
		return &copy
	}
	return err
}
