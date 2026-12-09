package app

import (
	"context"

	authpkg "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/executor"
)

func requestAuthSnapshot(ctx context.Context) (AccessTokenSnapshot, error) {
	token, err := authpkg.RequestToken(ctx)
	if err != nil {
		return AccessTokenSnapshot{}, err
	}
	ec, _ := execctx.From(ctx)
	return AccessTokenSnapshot{AccessToken: token, Source: "request", LoginRegion: authpkg.LoginRegion(ec.Auth.LoginRegion), LoginRegionKnown: true}, nil
}

func runtimeProfileForContext(ctx context.Context) string {
	if execctx.IsServerMode(ctx) {
		return ""
	}
	return authpkg.RuntimeProfile()
}

func requestHeaders(ctx context.Context, invocation executor.Invocation) map[string]string {
	if !execctx.IsServerMode(ctx) {
		return resolveMCPRequestHeadersForInvocation(invocation)
	}
	ec, _ := execctx.From(ctx)
	headers := map[string]string{}
	for key, name := range map[string]string{
		"DINGTALK_AGENT": "x-dingtalk-agent", "DINGTALK_TRACE_ID": "x-dingtalk-trace-id",
		"DINGTALK_SESSION_ID": "x-dingtalk-session-id", "DINGTALK_MESSAGE_ID": "x-dingtalk-message-id",
		"DWS_CHANNEL": "x-dws-channel",
	} {
		if value, ok := execctx.LookupEnv(ctx, key); ok {
			headers[name] = value
		}
	}
	for name, value := range map[string]string{
		"x-dingtalk-agent": ec.Trace.AgentName, "x-dingtalk-trace-id": ec.Trace.TraceID,
		"x-dingtalk-session-id": ec.Trace.SessionID, "x-dingtalk-dws-agent-code": ec.Trace.AgentCode, "x-dingtalk-message-id": ec.Trace.MessageID,
	} {
		if value != "" {
			headers[name] = value
		}
	}
	headers["claw-type"] = resolveEditionClawType(headers)
	if value, _ := parseAgentHost(requestTraceValue(ctx, ec.Trace.AgentHost, "DWS_AGENT_HOST")); value != "" {
		headers[headerDWSAgentHost] = value
	}
	if value, _ := parseAgentProduct(requestTraceValue(ctx, ec.Trace.AgentProduct, "DWS_AGENT_PRODUCT")); value != "" {
		headers["x-dws-agent-product"] = value
	}
	headers = applyAgentMetadataSnapshot(headers, requestAgentMetadata(ctx))
	return headers
}

func requestTraceValue(ctx context.Context, value, key string) string {
	if value != "" {
		return value
	}
	return envValue(ctx, key)
}
func requestAgentMetadata(ctx context.Context) agentMetadataSnapshot {
	version, versionErr := parseAgentVersion(envValue(ctx, envDWSAgentVersion))
	ext, extErr := parseAgentExt(envValue(ctx, envDWSAgentExt))
	return agentMetadataSnapshot{version: version, ext: ext, versionErr: versionErr, extErr: extErr}
}
func validateRequestHeaders(ctx context.Context) error {
	if err := requestAgentMetadata(ctx).validationError(); err != nil {
		return err
	}
	ec, _ := execctx.From(ctx)
	if _, err := parseAgentHost(requestTraceValue(ctx, ec.Trace.AgentHost, "DWS_AGENT_HOST")); err != nil {
		return err
	}
	_, err := parseAgentProduct(requestTraceValue(ctx, ec.Trace.AgentProduct, "DWS_AGENT_PRODUCT"))
	return err
}
func requestGatewayEndpoint(ctx context.Context, endpoint string) string {
	ec, _ := execctx.From(ctx)
	base := authpkg.DefaultMCPBaseURL
	if ec.Auth.LoginRegion == string(authpkg.LoginRegionInternational) {
		base = authpkg.InternationalMCPBaseURL
	}
	return activeDingTalkGatewayEndpointWithBase(endpoint, mcpGatewayBaseURL(base))
}
