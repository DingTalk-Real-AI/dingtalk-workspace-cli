package app

import (
	"context"
	"errors"
	"fmt"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"os"
	"runtime"
	"sync"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/audit"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/executor"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/logging"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
)

var (
	auditSinkOnce   sync.Once
	auditCloseOnce  sync.Once
	sharedAuditSink audit.Sink
)

// setupAuditSink builds the process-wide audit sink once and caches it so the
// runner and the shutdown hook share a single writer/forwarder instance.
func setupAuditSink() audit.Sink {
	auditSinkOnce.Do(func() {
		sink, err := audit.BuildSink(defaultConfigDir(), auditReport)
		if err != nil {
			auditReport("initialization failed, audit disabled for this session: %v", err)
			sharedAuditSink = audit.NopSink{}
			return
		}
		sharedAuditSink = sink
	})
	return sharedAuditSink
}

// CloseAuditSink flushes in-flight remote forwards and closes the audit writer.
// It is invoked from an unconditional defer in Execute so the drain happens for
// both successful and failed commands (Cobra skips PersistentPostRunE when RunE
// returns an error). The sync.Once makes repeated calls safe.
func CloseAuditSink() {
	auditCloseOnce.Do(func() {
		if sharedAuditSink == nil {
			return
		}
		if err := sharedAuditSink.Close(); err != nil {
			auditReport("close failed: %v", err)
		}
	})
}

// auditReport routes non-fatal audit-subsystem diagnostics to the structured
// file log (always, when available) and to stderr when DWS_AUDIT_DEBUG is set,
// so init/write/forward failures are observable instead of silently swallowed.
func auditReport(format string, args ...any) {
	msg := "audit: " + fmt.Sprintf(format, args...)
	if l := FileLoggerInstance(); l != nil {
		l.Warn(msg)
	}
	if audit.DebugEnabled() {
		fmt.Fprintln(os.Stderr, "[dws] "+msg)
	}
}

// auditIdentity resolves attribution without opening the credential store.
func auditIdentity(configDir, profile string, actor audit.Actor, actorKnown bool) (audit.Actor, string) {
	if !actorKnown {
		actor = auditFallbackActor(configDir, profile)
	}

	agentID := ""
	if id := auth.Load(configDir); id != nil {
		agentID = id.AgentID
	}

	return actor, agentID
}

var auditFallbackActor = func(configDir, profile string) audit.Actor {
	if hasOpaqueEditionTokenStorage(edition.Get()) {
		return audit.Actor{}
	}
	actor, _ := runtimeTokenManager.CachedActorForProfile(configDir, profile)
	return actor
}

func emitAudit(ctx context.Context, sink audit.Sink, execID string, invokeStart time.Time, invocation executor.Invocation, endpoint string, retErr error, cliVersion string) {
	emitAuditWithActor(ctx, sink, execID, invokeStart, invocation, endpoint, retErr, cliVersion, auth.RuntimeProfile(), audit.Actor{}, false)
}

func emitAuditWithActor(ctx context.Context, sink audit.Sink, execID string, invokeStart time.Time, invocation executor.Invocation, endpoint string, retErr error, cliVersion, profile string, resolvedActor audit.Actor, actorKnown bool) {
	if sink == nil {
		return
	}
	if _, ok := sink.(audit.NopSink); ok {
		return
	}

	var actor audit.Actor
	var agentID string
	if ec, ok := execctx.From(ctx); ok && ec.Mode == execctx.ModeServer {
		actor = audit.Actor{UserID: ec.Auth.UserID, CorpID: ec.Auth.CorpID}
		agentID = ec.Trace.AgentName
	} else {
		actor, agentID = auditIdentity(defaultConfigDir(), profile, resolvedActor, actorKnown || retErr != nil)
	}

	result := "success"
	var errCat, errReason string
	if retErr != nil {
		result = "error"
		errCat, errReason = classifyAuditError(retErr)
	}

	params := invocation.Params
	if invocation.CanonicalProduct == xiaodingRunnerProductID {
		params = map[string]any{}
		for _, key := range []string{"bindingId", "assignmentId", "taskId", "status"} {
			if value, ok := invocation.Params[key]; ok {
				params[key] = value
			}
		}
		if body, ok := invocation.Params["outputText"].(string); ok {
			params["outputBytes"] = len(body)
		}
	} else if reason := audit.LocalReason(ctx); reason != "" {
		// Keep CLI-only metadata in its own audit namespace. Never mutate the
		// invocation: its Params are the actual MCP request arguments.
		params = make(map[string]any, len(invocation.Params)+1)
		for key, value := range invocation.Params {
			params[key] = value
		}
		params["_local"] = map[string]any{"reason": reason}
	}
	if execctx.IsServerMode(ctx) {
		params = redactRequestArguments(ctx, params).(map[string]any)
	}
	paramsSummary := execctx.Redact(ctx, logging.SanitizeArguments(params, 1024))
	errReason = execctx.Redact(ctx, errReason)

	evt := &audit.Event{
		Timestamp:     invokeStart,
		ExecutionID:   execID,
		AgentID:       agentID,
		Actor:         actor,
		Product:       invocation.CanonicalProduct,
		Command:       invocation.Tool,
		Endpoint:      transport.RedactURL(endpoint),
		ParamsSummary: paramsSummary,
		Result:        result,
		ErrCategory:   errCat,
		ErrReason:     errReason,
		DurationMs:    time.Since(invokeStart).Milliseconds(),
		CLIVersion:    cliVersion,
		OS:            runtime.GOOS,
		Arch:          runtime.GOARCH,
	}

	if err := sink.Emit(evt); err != nil {
		auditReport("emit event failed (exec %s): %v", execID, err)
	}
}

func classifyAuditError(err error) (category, reason string) {
	if err == nil {
		return "", ""
	}
	var typed *apperrors.Error
	if errors.As(err, &typed) {
		return string(typed.Category), typed.Reason
	}
	return "unknown", err.Error()
}

// Scrub before serialization/truncation so escaped or long credentials cannot
// survive as partial secrets in an audit summary. The input is never mutated.
func redactRequestArguments(ctx context.Context, value any) any {
	switch v := value.(type) {
	case string:
		return execctx.Redact(ctx, v)
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, x := range v {
			out[execctx.Redact(ctx, k)] = redactRequestArguments(ctx, x)
		}
		return out
	case map[string]string:
		out := make(map[string]string, len(v))
		for k, x := range v {
			out[execctx.Redact(ctx, k)] = execctx.Redact(ctx, x)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, x := range v {
			out[i] = redactRequestArguments(ctx, x)
		}
		return out
	case []string:
		out := make([]string, len(v))
		for i, x := range v {
			out[i] = execctx.Redact(ctx, x)
		}
		return out
	default:
		return value
	}
}
