package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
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

	auditManualTokenMarkerActive = auth.ManualTokenMarkerActive
	auditResolveProfileMetadata  = auth.ResolveProfileMetadataReadOnly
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

func auditFallbackActor(configDir, profile string) audit.Actor {
	if hasOpaqueEditionTokenStorage(edition.Get()) {
		return audit.Actor{}
	}
	if strings.TrimSpace(profile) == "" {
		manual, err := auditManualTokenMarkerActive(configDir)
		if err != nil {
			auditReport("read manual token marker failed: %v", err)
			return audit.Actor{}
		}
		// A manual login replaces the default credential while leaving the
		// organization profiles on disk.
		if manual {
			actor, _ := runtimeTokenManager.CachedActorForProfile(configDir, profile)
			return actor
		}
	}

	metadata, err := auditResolveProfileMetadata(configDir, profile)
	if err != nil {
		auditReport("resolve actor for profile %q failed: %v", profile, err)
		return audit.Actor{}
	}
	if metadata != nil {
		return audit.Actor{
			UserID:   metadata.UserID,
			Name:     metadata.UserName,
			CorpID:   metadata.CorpID,
			CorpName: metadata.CorpName,
		}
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

	actor, agentID := auditIdentity(defaultConfigDir(), profile, resolvedActor, actorKnown)

	result := "success"
	var errCat, errReason string
	if retErr != nil {
		result = "error"
		errCat, errReason = classifyAuditError(retErr)
	}

	params := invocation.Params
	if reason := audit.LocalReason(ctx); reason != "" {
		// Keep CLI-only metadata in its own audit namespace. Never mutate the
		// invocation: its Params are the actual MCP request arguments.
		params = make(map[string]any, len(invocation.Params)+1)
		for key, value := range invocation.Params {
			params[key] = value
		}
		params["_local"] = map[string]any{"reason": reason}
	}
	paramsSummary := logging.SanitizeArguments(params, 1024)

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
