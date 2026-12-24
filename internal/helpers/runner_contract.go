// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package helpers

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/config"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
)

const (
	runnerCLIPath = "dev runner"
	runnerTypeDQ  = "dq"

	xiaodingRunnerServerID = "xiaoding-runner"
	xiaodingRunnerTarget   = "xiaoding"

	runnerProtocolVersion   = "xiaoding.runner/v2"
	runnerVersionDefault    = "0.1.0"
	runnerDefaultHeartbeat  = 25 * time.Second
	runnerDefaultEventPoll  = 3 * time.Second
	runnerUnregisterTimeout = 5 * time.Second
	runnerReadyTimeout      = 45 * time.Second
	runnerClaimWaitMaxMS    = 2000
	runnerMaxEventTextBytes = 12 * 1024
	runnerMaxOutputBytes    = 64*1024 - 128

	runnerOpELTaskV1         = "el.task.v1"
	runnerOpELOrcaBotV1      = "el.orca_bot.v1"
	runnerCapStreaming       = "streaming"
	runnerCapCancel          = "cancel"
	runnerEventKindPhase     = "phase"
	runnerEventKindDelta     = "delta"
	runnerEventKindToolStart = "tool_start"
	runnerEventKindToolEnd   = "tool_end"

	runnerToolRegister   = "local_runner_register"
	runnerToolHeartbeat  = "local_runner_heartbeat"
	runnerToolList       = "local_runner_list"
	runnerToolClaim      = "local_runner_claim"
	runnerToolStart      = "local_runner_start"
	runnerToolEvent      = "local_runner_event"
	runnerToolComplete   = "local_runner_complete"
	runnerToolUnregister = "local_runner_unregister"
	runnerToolNotify     = "local_runner_notify"

	runnerNotifyKindNeedsYou            = "needs_you"
	runnerNotifyKindAutomationCompleted = "automation_completed"
	runnerNotifyKindAutomationFailed    = "automation_failed"
	runnerNotifyKindAutomationWaiting   = "automation_waiting"
	runnerNotifyKindBotReport           = "bot_report"

	runnerErrUnauthorized            = "UNAUTHORIZED"
	runnerErrOrgForbidden            = "ORG_FORBIDDEN"
	runnerErrRunnerRevoked           = "RUNNER_REVOKED"
	runnerErrRunnerNotFound          = "RUNNER_NOT_FOUND"
	runnerErrTaskConflict            = "TASK_CONFLICT"
	runnerErrInvalidArgument         = "INVALID_ARGUMENT"
	runnerErrServiceDisabled         = "SERVICE_DISABLED"
	runnerErrRateLimited             = "RATE_LIMITED"
	runnerErrProactiveNotifyDisabled = "PROACTIVE_NOTIFY_DISABLED"
	runnerErrNotifyOutcomeUnknown    = "NOTIFY_OUTCOME_UNKNOWN"
	runnerErrNotifyDeliveryFailed    = "NOTIFY_DELIVERY_FAILED"
	runnerErrNotifyRouteUnavailable  = "NOTIFY_ROUTE_UNAVAILABLE"
)

var (
	runnerConfigDir = config.DefaultConfigDir
	runnerHostname  = os.Hostname
	runnerNow       = time.Now
)

type runnerRPCError struct {
	Tool    string
	Code    string
	Message string
}

func (e *runnerRPCError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("%s (%s): %s", e.Tool, e.Code, e.Message)
	}
	return fmt.Sprintf("%s (%s)", e.Tool, e.Code)
}

func runnerErrorCode(err error) string {
	var rpcErr *runnerRPCError
	if errors.As(err, &rpcErr) && rpcErr != nil {
		return strings.TrimSpace(rpcErr.Code)
	}
	// The CLI adapter can classify success=false before returning MCP content.
	var apiErr *apperrors.Error
	if errors.As(err, &apiErr) && apiErr != nil {
		return strings.TrimSpace(apiErr.ServerDiag.ServerErrorCode)
	}
	return ""
}

func isRunnerTerminalRPCError(err error) bool {
	switch runnerErrorCode(err) {
	case runnerErrUnauthorized, runnerErrOrgForbidden, runnerErrRunnerRevoked, runnerErrRunnerNotFound, runnerErrServiceDisabled:
		return true
	default:
		return false
	}
}

// ── Hidden MCP DTOs ──────────────────────────────────────────────────────────

type runnerRegisterRequest struct {
	BindingID       string   `json:"bindingId"`
	Name            string   `json:"name"`
	Channel         string   `json:"channel"`
	ProtocolVersion string   `json:"protocolVersion"`
	RunnerVersion   string   `json:"runnerVersion"`
	Location        string   `json:"location,omitempty"`
	WorkspaceName   string   `json:"workspaceName,omitempty"`
	Operations      []string `json:"operations"`
	Tags            []string `json:"tags"`
	Capabilities    []string `json:"capabilities"`
	MaxConcurrency  int      `json:"maxConcurrency"`
	BotsJSON        string   `json:"botsJson,omitempty"`
	ExtJSON         string   `json:"extJson,omitempty"`
}

type runnerRegisterData struct {
	BindingID                string `json:"bindingId"`
	State                    string `json:"state"`
	HeartbeatIntervalSeconds int    `json:"heartbeatIntervalSeconds"`
	HeartbeatTTLSeconds      int    `json:"heartbeatTtlSeconds"`
	HasPendingTasks          bool   `json:"hasPendingTasks"`
	BindingLimitReached      bool   `json:"bindingLimitReached,omitempty"`
	OrcaBotsEnabled          bool   `json:"orcaBotsEnabled,omitempty"`
	ProactiveNotifyEnabled   *bool  `json:"proactiveNotifyEnabled,omitempty"`
	ConfigJSON               string `json:"configJson,omitempty"`
}

type runnerHeartbeatRequest struct {
	BindingID      string   `json:"bindingId"`
	RunnerVersion  string   `json:"runnerVersion"`
	ActiveTasks    int      `json:"activeTasks"`
	MaxConcurrency int      `json:"maxConcurrency"`
	Tags           []string `json:"tags"`
	Capabilities   []string `json:"capabilities"`
	Operations     []string `json:"operations"`
	BotsJSON       string   `json:"botsJson,omitempty"`
	ExtJSON        string   `json:"extJson,omitempty"`
}

type runnerHeartbeatData struct {
	BindingID              string `json:"bindingId"`
	Online                 bool   `json:"online"`
	Revoked                bool   `json:"revoked"`
	HasPendingTasks        bool   `json:"hasPendingTasks"`
	ServerTimeMs           int64  `json:"serverTimeMs"`
	OrcaBotsEnabled        bool   `json:"orcaBotsEnabled,omitempty"`
	ProactiveNotifyEnabled *bool  `json:"proactiveNotifyEnabled,omitempty"`
	ConfigJSON             string `json:"configJson,omitempty"`
}

type runnerListRequest struct {
	IncludeOffline bool `json:"includeOffline"`
}

type runnerRemoteInfo struct {
	BindingID       string   `json:"bindingId"`
	Name            string   `json:"name"`
	Channel         string   `json:"channel"`
	Location        string   `json:"location,omitempty"`
	WorkspaceName   string   `json:"workspaceName,omitempty"`
	State           string   `json:"state"`
	Online          bool     `json:"online"`
	ActiveTasks     int      `json:"activeTasks"`
	MaxConcurrency  int      `json:"maxConcurrency"`
	Tags            []string `json:"tags,omitempty"`
	Capabilities    []string `json:"capabilities,omitempty"`
	LastHeartbeatMs int64    `json:"lastHeartbeatMs"`
}

type runnerListData struct {
	Runners []runnerRemoteInfo `json:"runners"`
}

type runnerClaimRequest struct {
	BindingID      string   `json:"bindingId"`
	AssignmentID   string   `json:"assignmentId,omitempty"`
	ExpectedTaskID string   `json:"expectedTaskId,omitempty"`
	WaitMs         int      `json:"waitMs"`
	Operations     []string `json:"operations,omitempty"`
}

type runnerClaimedTask struct {
	TaskID            string `json:"taskId"`
	AssignmentID      string `json:"assignmentId"`
	BindingID         string `json:"bindingId"`
	RunID             string `json:"runId"`
	SessionKey        string `json:"sessionKey"`
	PredecessorTaskID string `json:"predecessorTaskId"`
	Operation         string `json:"operation"`
	Instruction       string `json:"instruction"`
	ResumeSessionID   string `json:"resumeSessionId"`
	ResumeStrict      bool   `json:"resumeStrict"`
	InputJSON         string `json:"inputJson"`
	DeadlineMs        int64  `json:"deadlineMs"`
}

type runnerClaimData struct {
	HasTask bool               `json:"hasTask"`
	Task    *runnerClaimedTask `json:"task,omitempty"`
}

type runnerStartRequest struct {
	BindingID    string   `json:"bindingId"`
	TaskID       string   `json:"taskId"`
	AssignmentID string   `json:"assignmentId"`
	Operations   []string `json:"operations,omitempty"`
}

type runnerStartData struct {
	TaskID          string `json:"taskId"`
	State           string `json:"state"`
	CancelRequested bool   `json:"cancelRequested"`
}

type runnerEventRequest struct {
	BindingID    string `json:"bindingId"`
	TaskID       string `json:"taskId"`
	AssignmentID string `json:"assignmentId"`
	Seq          int64  `json:"seq,omitempty"`
	Kind         string `json:"kind,omitempty"`
	Phase        string `json:"phase,omitempty"`
	Text         string `json:"text,omitempty"`
	ToolName     string `json:"toolName,omitempty"`
	Summary      string `json:"summary,omitempty"`
	Ts           int64  `json:"ts,omitempty"`
}

type runnerEventData struct {
	TaskID          string `json:"taskId"`
	AssignmentID    string `json:"assignmentId"`
	Seq             int64  `json:"seq"`
	LastEventSeq    int64  `json:"lastEventSeq"`
	Duplicate       bool   `json:"duplicate"`
	CancelRequested bool   `json:"cancelRequested"`
}

type runnerCompleteMeta struct {
	ExternalSessionID string `json:"externalSessionId,omitempty"`
	AgentName         string `json:"agentName,omitempty"`
	Model             string `json:"model,omitempty"`
	WorkspaceName     string `json:"workspaceName,omitempty"`
	SessionTitle      string `json:"sessionTitle,omitempty"`
}

type runnerCompleteRequest struct {
	BindingID    string             `json:"bindingId"`
	TaskID       string             `json:"taskId"`
	AssignmentID string             `json:"assignmentId"`
	Status       string             `json:"status"`
	OutputText   string             `json:"outputText,omitempty"`
	ErrorCode    string             `json:"errorCode,omitempty"`
	ErrorMsg     string             `json:"errorMsg,omitempty"`
	Meta         runnerCompleteMeta `json:"meta"`
}

type runnerCompleteData struct {
	TaskID       string `json:"taskId"`
	AssignmentID string `json:"assignmentId"`
	State        string `json:"state"`
	Duplicate    bool   `json:"duplicate"`
}

type runnerUnregisterRequest struct {
	BindingID string `json:"bindingId"`
	Reason    string `json:"reason"`
}

type runnerUnregisterData struct {
	BindingID string `json:"bindingId"`
	State     string `json:"state"`
}

type runnerNotifyRequest struct {
	BindingID    string `json:"bindingId"`
	EventID      string `json:"eventId"`
	Kind         string `json:"kind"`
	BotID        string `json:"botId,omitempty"`
	BotName      string `json:"botName,omitempty"`
	ChatID       string `json:"chatId,omitempty"`
	SessionID    string `json:"sessionId,omitempty"`
	Title        string `json:"title,omitempty"`
	Summary      string `json:"summary"`
	OccurredAtMs int64  `json:"occurredAtMs,omitempty"`
	MetaJSON     string `json:"metaJson,omitempty"`
}

type runnerNotifyData struct {
	EventID       string `json:"eventId"`
	DeliveryState string `json:"deliveryState"`
	Duplicate     bool   `json:"duplicate,omitempty"`
	MessageID     string `json:"messageId,omitempty"`
	BridgeReady   bool   `json:"bridgeReady,omitempty"`
	MetaJSON      string `json:"metaJson,omitempty"`
}

// ── Hidden MCP bridge client ─────────────────────────────────────────────────

type runnerBridgeClient interface {
	Register(ctx context.Context, req runnerRegisterRequest) (runnerRegisterData, error)
	Heartbeat(ctx context.Context, req runnerHeartbeatRequest) (runnerHeartbeatData, error)
	List(ctx context.Context, req runnerListRequest) (runnerListData, error)
	Claim(ctx context.Context, req runnerClaimRequest) (runnerClaimData, error)
	Start(ctx context.Context, req runnerStartRequest) (runnerStartData, error)
	ReportEvent(ctx context.Context, req runnerEventRequest) (runnerEventData, error)
	Complete(ctx context.Context, req runnerCompleteRequest) (runnerCompleteData, error)
	Unregister(ctx context.Context, req runnerUnregisterRequest) (runnerUnregisterData, error)
	NotifyOwner(ctx context.Context, req runnerNotifyRequest) (runnerNotifyData, error)
}

type mcpRunnerBridgeClient struct{}

func newRunnerBridgeClient() runnerBridgeClient { return mcpRunnerBridgeClient{} }

func (mcpRunnerBridgeClient) Register(ctx context.Context, req runnerRegisterRequest) (runnerRegisterData, error) {
	var out runnerRegisterData
	return out, callRunnerMCP(ctx, runnerToolRegister, req, &out)
}

func (mcpRunnerBridgeClient) Heartbeat(ctx context.Context, req runnerHeartbeatRequest) (runnerHeartbeatData, error) {
	var out runnerHeartbeatData
	return out, callRunnerMCP(ctx, runnerToolHeartbeat, req, &out)
}

func (mcpRunnerBridgeClient) List(ctx context.Context, req runnerListRequest) (runnerListData, error) {
	var out runnerListData
	if err := callRunnerMCP(ctx, runnerToolList, req, &out); err != nil {
		return out, err
	}
	if out.Runners == nil {
		return out, apperrors.NewAPI("Runner 列表响应缺少 runners，无法确认已有绑定")
	}
	return out, nil
}

func (mcpRunnerBridgeClient) Claim(ctx context.Context, req runnerClaimRequest) (runnerClaimData, error) {
	if req.WaitMs > runnerClaimWaitMaxMS {
		req.WaitMs = runnerClaimWaitMaxMS
	}
	if req.WaitMs < 0 {
		req.WaitMs = 0
	}
	var out runnerClaimData
	return out, callRunnerMCP(ctx, runnerToolClaim, req, &out)
}

func (mcpRunnerBridgeClient) Start(ctx context.Context, req runnerStartRequest) (runnerStartData, error) {
	var out runnerStartData
	return out, callRunnerMCP(ctx, runnerToolStart, req, &out)
}

func (mcpRunnerBridgeClient) ReportEvent(ctx context.Context, req runnerEventRequest) (runnerEventData, error) {
	var out runnerEventData
	return out, callRunnerMCP(ctx, runnerToolEvent, req, &out)
}

func (mcpRunnerBridgeClient) Complete(ctx context.Context, req runnerCompleteRequest) (runnerCompleteData, error) {
	var out runnerCompleteData
	return out, callRunnerMCP(ctx, runnerToolComplete, req, &out)
}

func (mcpRunnerBridgeClient) Unregister(ctx context.Context, req runnerUnregisterRequest) (runnerUnregisterData, error) {
	var out runnerUnregisterData
	return out, callRunnerMCP(ctx, runnerToolUnregister, req, &out)
}

func (mcpRunnerBridgeClient) NotifyOwner(ctx context.Context, req runnerNotifyRequest) (runnerNotifyData, error) {
	var out runnerNotifyData
	return out, callRunnerMCP(ctx, runnerToolNotify, req, &out)
}

// Only retry an explicit pre-operation lookup miss. A transient miss on a
// running binding otherwise cancels the entire worker (including its replies).
// Never register again or replay an ambiguous transport error.
func callRunnerMCP(ctx context.Context, tool string, req any, dest any) error {
	err := callRunnerMCPOnce(ctx, tool, req, dest)
	if err == nil {
		return nil
	}
	switch tool {
	case runnerToolClaim, runnerToolStart, runnerToolHeartbeat, runnerToolEvent, runnerToolComplete:
	case runnerToolUnregister:
		if u, ok := req.(runnerUnregisterRequest); !ok || u.Reason != "shutdown" {
			return err
		}
	default:
		return err
	}
	for _, delay := range []time.Duration{250 * time.Millisecond, 500 * time.Millisecond, time.Second} {
		if !runnerBindingLookupMiss(err) {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
		err = callRunnerMCPOnce(ctx, tool, req, dest)
	}
	return err
}

func runnerBindingLookupMiss(err error) bool {
	if runnerErrorCode(err) != runnerErrRunnerNotFound {
		return false
	}
	// The same code with "runner binding is not active" is a final denial.
	const missing = "runner binding not found"
	var rpc *runnerRPCError
	if errors.As(err, &rpc) && rpc != nil {
		return rpc.Message == missing
	}
	var api *apperrors.Error
	return errors.As(err, &api) && api != nil && api.Message == missing
}

func callRunnerMCPOnce(ctx context.Context, tool string, req any, dest any) error {
	if deps == nil || deps.Caller == nil {
		return apperrors.NewInternal("MCP caller is not initialized")
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return err
	}
	var args map[string]any
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	// Identity fields are gateway-injected; never forward them from CLI.
	delete(args, "corpId")
	delete(args, "userId")

	result, err := callerForContext(ctx).CallTool(ctx, xiaodingRunnerServerID, tool, args)
	if err != nil {
		// Structured output reads the typed message via errors.As.
		var apiErr *apperrors.Error
		if errors.As(err, &apiErr) && apiErr != nil && runnerErrorCode(err) == runnerErrOrgForbidden && apiErr.Message == runnerLegacyOrgError {
			guided := *apiErr
			guided.Message = runnerLegacyOrgHint
			return &guided
		}
		return err
	}
	if result == nil {
		return apperrors.NewAPI(fmt.Sprintf("%s returned empty response", tool))
	}
	var text string
	for _, block := range result.Content {
		if block.Type == "text" && strings.TrimSpace(block.Text) != "" {
			text = block.Text
			break
		}
	}
	if text == "" {
		return apperrors.NewAPI(fmt.Sprintf("%s returned no JSON payload", tool))
	}
	var env struct {
		Success   *bool           `json:"success"`
		ErrorCode string          `json:"errorCode"`
		ErrorMsg  string          `json:"errorMsg"`
		Data      json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal([]byte(text), &env); err != nil || env.Success == nil {
		return apperrors.NewAPI(fmt.Sprintf("%s returned invalid JSON envelope", tool))
	}
	if !*env.Success {
		code := strings.TrimSpace(env.ErrorCode)
		if code == "" {
			code = "UNKNOWN_ERROR"
		}
		msg := strings.TrimSpace(env.ErrorMsg)
		if code == runnerErrOrgForbidden && msg == runnerLegacyOrgError {
			msg = runnerLegacyOrgHint
		}
		return &runnerRPCError{Tool: tool, Code: code, Message: msg}
	}
	if dest != nil && len(env.Data) > 0 && strings.TrimSpace(string(env.Data)) != "null" {
		if err := json.Unmarshal(env.Data, dest); err != nil {
			return apperrors.NewAPI(fmt.Sprintf("%s returned invalid data payload", tool))
		}
	}
	return nil
}

// ── Runtime binding config & helpers ─────────────────────────────────────────

type runnerBinding struct {
	BindingID      string
	DeviceID       string
	Name           string
	Target         string
	Channel        string
	Location       string
	Tags           []string
	MaxConcurrency int
	Profile        string
	Options        connectAgentOptions
}

const runnerLegacyOrgError = "runner belongs to another organization"
const runnerLegacyOrgHint = "此 ID 属于其他企业。请用 dws profile list 核对企业，用 --profile 选择原企业，或在目标企业省略 --binding-id 重新连接。"

func legacyRunnerBindingID(deviceID, name, channel string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(deviceID) + "\x00" + strings.TrimSpace(name) + "\x00" + strings.TrimSpace(channel)))
	return fmt.Sprintf("lr-%x", sum[:12])
}

func deriveRunnerBindingID(owner, deviceID, name, channel string) string {
	sum := sha256.Sum256([]byte("runner-v2\x00" + owner + "\x00" + legacyRunnerBindingID(deviceID, name, channel)))
	return fmt.Sprintf("lr-%x", sum[:12])
}

// Only an exact ID in the authenticated owner's current organization may
// retain its old session/receipt scope. Never match a name or probe another
// profile. Include disabled and revoked records so neither is bypassed.
func resolveDefaultRunnerBinding(ctx context.Context, identity *runnerIdentity, deviceID, name, channel string) (string, error) {
	current := deriveRunnerBindingID(identity.selector, deviceID, name, channel)
	legacy := legacyRunnerBindingID(deviceID, name, channel)
	remote, err := runnerNewBridgeClient().List(ctx, runnerListRequest{IncludeOffline: true})
	if err != nil {
		return "", fmt.Errorf("无法核对当前企业的历史绑定，未注册 Runner: %w", err)
	}
	foundLegacy := false
	for _, runner := range remote.Runners {
		switch runner.BindingID {
		case current:
			return current, nil
		case legacy:
			foundLegacy = true
		}
	}
	if foundLegacy {
		return legacy, nil
	}
	if identity.needsChoice {
		return "", apperrors.NewValidation("本机有多个登录身份，当前企业 "+identity.organization()+" 未找到该节点。首次连接请用 dws profile list 核对小钉所在企业，在原命令中加 --profile <corpId:userId>。", apperrors.WithReason("runner_profile_required"))
	}
	return current, nil
}

func runnerScopeHash(key string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(key)))
	return fmt.Sprintf("%x", sum[:16])
}

// runnerPersonalStreamSourceID derives a stable per-device personal stream
// sourceId so multiple machines under the same DingTalk account receive
// wake-up events concurrently without sharing one cloud connection, while
// multiple Runners on the same machine still share one local event bus.
func runnerPersonalStreamSourceID(deviceID string) string {
	deviceID = strings.TrimSpace(deviceID)
	if deviceID == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("runner-stream-source-v1\x00" + deviceID))
	return fmt.Sprintf("%s-lr-%x", edition.PersonalEventSourceID(), sum[:6])
}

type runnerIdentity struct {
	selector    string
	corpID      string
	corpName    string
	needsChoice bool
}

func (id *runnerIdentity) organization() string {
	if id == nil {
		return "未确定"
	}
	if id.corpName != "" {
		return fmt.Sprintf("%q (%s)", id.corpName, id.corpID)
	}
	return id.corpID
}

var runnerCurrentOwner = func() (*runnerIdentity, error) {
	selector := auth.RuntimeProfile()
	p, multiple, err := auth.ResolveProfileChoiceReadOnly(runnerConfigDir(), selector)
	if err != nil {
		return nil, err
	}
	if p == nil || p.CorpID == "" || p.UserID == "" {
		return nil, apperrors.NewValidation("Runner 需要已登录的精确企业和用户身份，请用 dws profile list 核对后指定 --profile <corpId:userId>")
	}
	return &runnerIdentity{selector: auth.ProfileSelector(*p), corpID: p.CorpID, corpName: p.CorpName, needsChoice: multiple && strings.TrimSpace(selector) == ""}, nil
}

func runnerSupportedChannels() []string {
	channels := make([]string, 0, len(agentSpecs))
	for ch := range agentSpecs {
		channels = append(channels, ch)
	}
	sort.Strings(channels)
	return channels
}

func runnerChannelCapabilities(channel string) []string {
	switch channel {
	case "codex", "claudecode", "codebuddy", "workbuddy", "qoder", "qoderwork", "opencode", "opencode2", "paseo", "pi", "agy":
		return []string{runnerCapStreaming, runnerCapCancel}
	case "orca":
		if orcaBotLocalEnabled() {
			return []string{runnerCapCancel, runnerCapOrcaBots}
		}
		return []string{runnerCapCancel}
	default:
		return []string{runnerCapCancel}
	}
}

func runnerChannelOperations(channel string) []string {
	if channel == "orca" && orcaBotLocalEnabled() {
		return []string{runnerOpELTaskV1, runnerOpELOrcaBotV1}
	}
	return []string{runnerOpELTaskV1}
}

func sanitizeRunnerSingleLine(raw string, maxRunes int) string {
	s := strings.TrimSpace(raw)
	if idx := strings.IndexAny(s, "\r\n"); idx >= 0 {
		s = strings.TrimSpace(s[:idx])
	}
	return truncateRunes(s, maxRunes)
}

var runnerSessionIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)

func validateRunnerResumeSessionID(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if strings.HasPrefix(trimmed, "-") || strings.Contains(trimmed, "..") || !runnerSessionIDPattern.MatchString(trimmed) {
		return "", apperrors.NewValidation(fmt.Sprintf("invalid resumeSessionId %q", raw))
	}
	return trimmed, nil
}

func sanitizeRunnerWorkspaceName(workDir string) string {
	trimmed := strings.TrimSpace(workDir)
	if trimmed == "" {
		return ""
	}
	base := filepath.Base(filepath.Clean(trimmed))
	if base == "" || base == "." || base == string(filepath.Separator) || strings.ContainsAny(base, `/\`) {
		return ""
	}
	return truncateRunes(base, 128)
}
