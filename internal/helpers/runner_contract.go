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

	runnerErrUnauthorized    = "UNAUTHORIZED"
	runnerErrOrgForbidden    = "ORG_FORBIDDEN"
	runnerErrRunnerRevoked   = "RUNNER_REVOKED"
	runnerErrRunnerNotFound  = "RUNNER_NOT_FOUND"
	runnerErrTaskConflict    = "TASK_CONFLICT"
	runnerErrInvalidArgument = "INVALID_ARGUMENT"
	runnerErrServiceDisabled = "SERVICE_DISABLED"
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
}

type runnerRegisterData struct {
	BindingID                string `json:"bindingId"`
	State                    string `json:"state"`
	HeartbeatIntervalSeconds int    `json:"heartbeatIntervalSeconds"`
	HeartbeatTTLSeconds      int    `json:"heartbeatTtlSeconds"`
	HasPendingTasks          bool   `json:"hasPendingTasks"`
}

type runnerHeartbeatRequest struct {
	BindingID      string   `json:"bindingId"`
	RunnerVersion  string   `json:"runnerVersion"`
	ActiveTasks    int      `json:"activeTasks"`
	MaxConcurrency int      `json:"maxConcurrency"`
	Tags           []string `json:"tags"`
	Capabilities   []string `json:"capabilities"`
	Operations     []string `json:"operations"`
}

type runnerHeartbeatData struct {
	BindingID       string `json:"bindingId"`
	Online          bool   `json:"online"`
	Revoked         bool   `json:"revoked"`
	HasPendingTasks bool   `json:"hasPendingTasks"`
	ServerTimeMs    int64  `json:"serverTimeMs"`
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
	BindingID      string `json:"bindingId"`
	AssignmentID   string `json:"assignmentId,omitempty"`
	ExpectedTaskID string `json:"expectedTaskId,omitempty"`
	WaitMs         int    `json:"waitMs"`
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
	BindingID    string `json:"bindingId"`
	TaskID       string `json:"taskId"`
	AssignmentID string `json:"assignmentId"`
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
	return out, callRunnerMCP(ctx, runnerToolList, req, &out)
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

func callRunnerMCP(ctx context.Context, tool string, req any, dest any) error {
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
		return &runnerRPCError{Tool: tool, Code: code, Message: strings.TrimSpace(env.ErrorMsg)}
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

func deriveRunnerBindingID(deviceID, name, channel string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(deviceID) + "\x00" + strings.TrimSpace(name) + "\x00" + strings.TrimSpace(channel)))
	return fmt.Sprintf("lr-%x", sum[:12])
}

func runnerScopeHash(key string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(key)))
	return fmt.Sprintf("%x", sum[:16])
}

var runnerCurrentOwner = func() (string, error) {
	p, err := auth.ResolveProfileMetadataReadOnly(runnerConfigDir(), auth.RuntimeProfile())
	if err != nil {
		return "", err
	}
	if p == nil || p.CorpID == "" || p.UserID == "" {
		return "", apperrors.NewValidation("Runner 需要已登录的精确企业和用户身份，请选择 --profile")
	}
	return auth.ProfileSelector(auth.Profile{CorpID: p.CorpID, UserID: p.UserID}), nil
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
	case "codex", "claudecode", "codebuddy", "workbuddy", "qoder", "qoderwork", "opencode", "opencode2", "pi":
		return []string{runnerCapStreaming, runnerCapCancel}
	default:
		return []string{runnerCapCancel}
	}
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
