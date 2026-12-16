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
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/config"
)

// Orca（https://onorca.dev）是本地 ADE。DWS 不解析 Orca 的界面，只调用其公开 CLI：
//
//	orca agent launch --agent <id> --worktree path:<dir> --surface chat --json
//	orca agent send --id orca_session_id:<id> --text <prompt> --json
//	orca agent wait <request-id> --timeout <seconds> --json
//	orca agent read orca_session_id:<id> --limit 100 --json
//
// DWS 只保存“钉钉会话 → Orca chat 会话 ID”的映射；对话历史由 Orca 自己保存。
// `agent send` 结果未知时只用 Orca 的 --retry-request 回放（不会重复发送），
// 绝不重新发送同一条消息。
const (
	orcaSessionAddressPrefix   = "orca_session_id:"
	orcaWaitMaxSeconds         = 600
	orcaReadLimit              = 100
	orcaAgentEnv               = "DWS_ORCA_AGENT"
	orcaCommandOverrideMessage = "Orca 渠道不支持 --agent-cmd 或 DWS_AGENT_CMD，自定义命令请使用 --channel custom"
	orcaConnectHelp            = "Orca Chat 与 Bot 的权限和审批由本机 Orca 管理，不接受 --agent-permission-mode、--agent-approval-mode、--yolo 或 --agent-cmd"
)

// Orca 失败分类码；Submitted 表示消息可能已进入 Orca，调用方不得自动重发。
const (
	orcaCodeUnavailable       = "orca_unavailable"
	orcaCodeLaunchFailed      = "orca_launch_failed"
	orcaCodeChatUnavailable   = "orca_chat_unavailable"
	orcaCodeSendRefused       = "orca_send_refused"
	orcaCodeResultUnknown     = "orca_result_unknown"
	orcaCodeTurnFailed        = "orca_turn_failed"
	orcaCodeTurnRefused       = "orca_turn_refused"
	orcaCodeTurnFenced        = "orca_turn_fenced"
	orcaCodeReplyUnreadable   = "orca_reply_unavailable"
	orcaCodePermissionPending = "orca_permission_pending"
)

var (
	errOrcaSessionMissing = errors.New("orca chat session missing")
	orcaAgentIDPattern    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	// Orca 在宿主无法确认 send 是否已被接收时返回这些码（见 orca src/cli/agents/agent-send-wait.ts）。
	orcaSendOutcomeUnknownCodes = map[string]bool{"runtime_timeout": true, "runtime_unavailable": true, "operation_unknown": true}
	// 这些拒绝发生在接收之前：会话已不存在或不可用，可以安全地重建 chat 再发送。
	orcaSessionMissingCodes = map[string]bool{"agent_unknown": true, "agent_invalid_id": true, "agent_unavailable": true, "agent_no_transcript": true}
)

// Test seams.
var (
	orcaExecCommand = exec.CommandContext
	// orcaShortCallTimeout bounds launch/send/read/status calls; agent wait has
	// its own --timeout plus a grace period.
	orcaShortCallTimeout = 60 * time.Second
	orcaWaitGrace        = 15 * time.Second
)

// orcaCLINames lists the Orca CLI command names. On Linux the command is
// `orca-ide` because GNOME's screen reader owns `orca`.
func orcaCLINames(goos string) []string {
	if goos == "linux" {
		return []string{"orca-ide", "orca"}
	}
	return []string{"orca"}
}

// orcaTurnError classifies an Orca failure. Submitted reports whether the
// message may already be inside Orca; such turns must never be resent.
type orcaTurnError struct {
	Code      string
	Submitted bool
	Detail    string
}

func (e *orcaTurnError) Error() string {
	if e.Detail == "" {
		return e.Code
	}
	return e.Code + ": " + e.Detail
}

type orcaCLIError struct {
	Code    string          `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

type orcaEnvelope struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result"`
	Error  *orcaCLIError   `json:"error"`
}

// orcaCallResult is one finished CLI call: a parsed envelope when stdout held
// JSON, plus the process outcome.
type orcaCallResult struct {
	env      orcaEnvelope
	parsed   bool
	exitCode int
	stderr   string
	runErr   error
}

func (r orcaCallResult) errorCode() string {
	if r.env.Error != nil {
		return r.env.Error.Code
	}
	return ""
}

func (r orcaCallResult) errorMessage() string {
	if r.env.Error != nil && strings.TrimSpace(r.env.Error.Message) != "" {
		return r.env.Error.Message
	}
	if s := strings.TrimSpace(r.stderr); s != "" {
		return s
	}
	if r.runErr != nil {
		return r.runErr.Error()
	}
	return ""
}

// orcaForwarder drives a chat agent inside the local Orca app through the Orca
// CLI. Each DingTalk conversation maps to one Orca chat (orca_session_id),
// persisted per digital employee so context survives restarts.
type orcaForwarder struct {
	localRunner        bool
	legacyRunnerChats  *opencodeSessions // old default-agent keys lack Agent provenance
	bin                string
	env                []string
	timeout            time.Duration
	workDir            string
	bot                string
	terminalOverride   string
	mailboxTitle       string
	mailboxHandles     *opencodeSessions
	agent              string
	model              string
	privateDiagnostics bool
	sessions           *opencodeSessions // convID→orca session id; nil = stateless
	launchMu           sync.Mutex
}

func newOrcaForwarder(bin string, env []string, timeout time.Duration, opts connectAgentOptions, clientID string) (forwarder, error) {
	if err := validateOrcaOptions(opts); err != nil {
		return nil, err
	}
	workDir := strings.TrimSpace(opts.WorkDir)
	if workDir != "" {
		if abs, err := filepath.Abs(workDir); err == nil {
			workDir = abs
		}
	}
	bot := strings.TrimSpace(opts.OrcaBot)
	path := orcaSessionStorePath(clientID)
	var sessions, mailboxHandles *opencodeSessions
	var mailboxTitle string
	terminalOverride := strings.TrimSpace(opts.OrcaTerminal)
	if bot != "" {
		if terminalOverride == "" {
			// The title is stable across restarts and distinct across scopes, bots and workdirs.
			digest := sha256.Sum256([]byte(path + "\x00" + bot + "\x00" + workDir))
			mailboxTitle = fmt.Sprintf("dws-orca-bot-%x", digest[:8])
			mailboxPath := ""
			if path != "" {
				mailboxPath = filepath.Join(filepath.Dir(path), "orca-bot-mailboxes.json")
			}
			mailboxHandles = newOpencodeSessions(mailboxPath)
		}
		if path != "" {
			path = filepath.Join(filepath.Dir(path), "orca-bot-sessions.json")
		}
	}
	if opts.Memory {
		sessions = newOpencodeSessions(path)
	}
	return &orcaForwarder{
		bin:                bin,
		env:                env,
		timeout:            timeout,
		workDir:            workDir,
		agent:              strings.TrimSpace(opts.OrcaAgent),
		bot:                bot,
		terminalOverride:   terminalOverride,
		mailboxTitle:       mailboxTitle,
		mailboxHandles:     mailboxHandles,
		model:              strings.TrimSpace(opts.Model),
		privateDiagnostics: opts.PrivateDiagnostics,
		sessions:           sessions,
	}, nil
}

func validateOrcaOptions(opts connectAgentOptions) error {
	if bot := strings.TrimSpace(opts.OrcaBot); bot != "" {
		if strings.ContainsAny(bot, "\r\n\x00") {
			return apperrors.NewValidation(orcaBotEnv + " 必须是 orca bot list 中的 Bot 名称")
		}
		if terminal := strings.TrimSpace(opts.OrcaTerminal); terminal != "" && !orcaTerminalPattern.MatchString(terminal) {
			return apperrors.NewValidation(orcaTerminalEnv + " 需要指定 Orca 中保持打开的普通 shell 终端句柄（term_…）")
		}
		return nil
	}
	if strings.TrimSpace(opts.WorkDir) == "" {
		return apperrors.NewValidation("orca 渠道需要 --agent-workdir 指向已在 Orca 中打开的文件夹或 worktree")
	}
	if agent := strings.TrimSpace(opts.OrcaAgent); agent != "" && !orcaAgentIDPattern.MatchString(agent) {
		return apperrors.NewValidation(fmt.Sprintf("%s 不是有效的 Orca Agent ID（取值见 orca agent installed）", orcaAgentEnv))
	}
	return nil
}

// orcaSessionStorePath returns <config dir>/connect/<scope>/orca-sessions.json;
// an empty scope keeps the mapping in memory only.
func orcaSessionStorePath(clientID string) string {
	if clientID == "" {
		return ""
	}
	return filepath.Join(config.DefaultConfigDir(), "connect", sanitizeLockID(clientID), "orca-sessions.json")
}

func (f *orcaForwarder) label() string {
	memo := "stateless"
	if f.sessions != nil {
		memo = "chat-session-memory"
	}
	if f.bot != "" {
		return fmt.Sprintf("orca-cli:%s (bot=%s, %s)", f.bin, f.bot, memo)
	}
	agent := f.agent
	if agent == "" {
		agent = "orca-default"
	}
	return fmt.Sprintf("orca-cli:%s (agent=%s, %s)", f.bin, agent, memo)
}

// Group-chat replies are one-shot; Orca's turn is awaited with agent wait.
func (f *orcaForwarder) canStream() bool { return false }

func (f *orcaForwarder) forwardStream(ctx context.Context, convID, text string, _ func(string)) (string, error) {
	return f.forward(ctx, convID, text)
}

// forwardWithAttachments keeps attachments as the local paths already listed in
// the prompt: Orca chat agents read local files themselves, and `orca agent
// send` has no attachment parameter.
func (f *orcaForwarder) forwardWithAttachments(ctx context.Context, convID, text string, _ []connectMediaAttachment) (string, error) {
	return f.forward(ctx, convID, text)
}

// resetSession forgets the conversation's Orca chat (the chat stays in Orca);
// the next message launches a new chat. Backs /new and /clear.
func (f *orcaForwarder) resetSession(convID string) {
	if f.sessions != nil {
		// Keep the snapshot and its disk write ordered with sessionFor and
		// rememberBotChat, including writes from other conversation queues.
		f.launchMu.Lock()
		defer f.launchMu.Unlock()
		f.sessions.reset(f.sessionKey(convID))
	}
}

func (f *orcaForwarder) forward(ctx context.Context, convID, text string) (string, error) {
	ctx, cancel := applyTimeout(ctx, f.timeout)
	defer cancel()

	if f.bot != "" {
		return f.forwardBot(ctx, convID, text)
	}

	if err := ctx.Err(); err != nil {
		return "", err
	}
	sessionID, fresh, err := f.sessionFor(ctx, convID)
	if err != nil {
		return "", err
	}
	// agent wait identifies the turn, but agent read has no request IDs.
	// Snapshot every reused chat. A fresh launch starts with no history.
	var before []orcaEntry
	if !fresh {
		readCtx, cancel := context.WithTimeout(ctx, orcaShortCallTimeout)
		history, readErr := f.runnerHistory(readCtx, sessionID, false)
		cancel()
		if readErr != nil && !errors.Is(readErr, errOrcaSessionMissing) {
			return "", readErr
		}
		before, err = history.Entries, readErr
	}
	var requestID, orcaSessionID string
	if err == nil {
		requestID, orcaSessionID, err = f.send(ctx, sessionID, text)
	}
	if errors.Is(err, errOrcaSessionMissing) {
		if turn, _ := runnerTurnFrom(ctx); turn.strictID != "" || (f.localRunner && !fresh) {
			return "", errRunnerResumeStrictFailed
		}
		if f.localRunner {
			return "", &orcaTurnError{Code: orcaCodeChatUnavailable}
		}
		// Nothing was sent: the stored chat is gone. Start a new one once.
		f.resetSession(convID)
		if fresh {
			return "", &orcaTurnError{Code: orcaCodeChatUnavailable, Detail: "新建的 Orca chat 不接受消息"}
		}
		if sessionID, _, err = f.sessionFor(ctx, convID); err != nil {
			return "", err
		}
		before = nil
		requestID, orcaSessionID, err = f.send(ctx, sessionID, text)
		if errors.Is(err, errOrcaSessionMissing) {
			f.resetSession(convID)
			return "", &orcaTurnError{Code: orcaCodeChatUnavailable, Detail: "新建的 Orca chat 不接受消息"}
		}
	}
	if err != nil {
		return "", err
	}
	// Never rebind from a mismatched receipt: the snapshot belongs to sessionID.
	if orcaSessionID != sessionID {
		return "", &orcaTurnError{Code: orcaCodeResultUnknown, Submitted: true}
	}
	if err := f.wait(ctx, convID, requestID, orcaSessionID); err != nil {
		return "", err
	}
	// The turn has ended; reading is side-effect free, so it is not bound to the
	// (possibly nearly expired) turn deadline.
	readCtx, readCancel := context.WithTimeout(context.WithoutCancel(ctx), orcaShortCallTimeout)
	defer readCancel()
	return f.read(readCtx, orcaSessionID, text, before)
}

// sessionFor returns the conversation's Orca chat, launching one when none is
// stored. fresh reports whether the chat was launched by this call.
func (f *orcaForwarder) sessionFor(ctx context.Context, convID string) (string, bool, error) {
	f.launchMu.Lock()
	defer f.launchMu.Unlock()
	if f.sessions != nil {
		if id := f.sessions.id(convID); id != "" {
			return id, false, nil
		}
	}
	if f.legacyRunnerChats != nil && f.legacyRunnerChats.id(convID) != "" {
		return "", false, errRunnerResumeStrictFailed
	}
	id, err := f.launch(ctx)
	if err != nil {
		return "", false, err
	}
	if f.sessions != nil {
		f.sessions.set(convID, id)
	}
	return id, true, nil
}

func (f *orcaForwarder) launch(ctx context.Context) (string, error) {
	agent := f.agent
	if agent == "" {
		resolved, err := f.defaultAgent(ctx)
		if err != nil {
			return "", err
		}
		agent = resolved
	}
	args := []string{"agent", "launch", "--agent", agent, "--worktree", "path:" + f.workDir, "--surface", "chat"}
	if f.model != "" {
		args = append(args, "--model", f.model)
	}
	callCtx, cancel := context.WithTimeout(ctx, orcaShortCallTimeout)
	defer cancel()
	res := f.call(callCtx, args)
	if !res.parsed || !res.env.OK {
		return "", &orcaTurnError{Code: f.unavailableOr(res, orcaCodeLaunchFailed), Detail: f.detail("Orca 启动 chat 失败", res)}
	}
	var out struct {
		Outcome struct {
			Kind      string `json:"kind"`
			SessionID string `json:"sessionId"`
		} `json:"outcome"`
	}
	if err := json.Unmarshal(res.env.Result, &out); err != nil {
		return "", &orcaTurnError{Code: orcaCodeLaunchFailed, Detail: "无法解析 orca agent launch 输出"}
	}
	if out.Outcome.Kind != "structured" || strings.TrimSpace(out.Outcome.SessionID) == "" {
		return "", &orcaTurnError{Code: orcaCodeChatUnavailable, Detail: "Orca 以终端方式启动了该 Agent；请在 Orca 设置中为它选择 Chat 模式"}
	}
	return strings.TrimSpace(out.Outcome.SessionID), nil
}

// Resolve the configured agent, or Orca's default, in the target workspace.
func (f *orcaForwarder) defaultAgent(ctx context.Context) (string, error) {
	callCtx, cancel := context.WithTimeout(ctx, orcaShortCallTimeout)
	defer cancel()
	res := f.call(callCtx, []string{"agent", "installed", "--worktree", "path:" + f.workDir})
	if !res.parsed || !res.env.OK {
		return "", &orcaTurnError{Code: f.unavailableOr(res, orcaCodeLaunchFailed), Detail: f.detail("无法读取 Orca 已安装的 Agent", res)}
	}
	var out struct {
		Agents []struct {
			ID      string `json:"id"`
			Default bool   `json:"default"`
		} `json:"agents"`
	}
	if err := json.Unmarshal(res.env.Result, &out); err != nil {
		return "", &orcaTurnError{Code: orcaCodeLaunchFailed, Detail: "无法解析 orca agent installed 输出"}
	}
	for _, a := range out.Agents {
		if ((f.agent == "" && a.Default) || a.ID == f.agent) && orcaAgentIDPattern.MatchString(a.ID) {
			return a.ID, nil
		}
	}
	if f.agent != "" {
		return "", &orcaTurnError{Code: orcaCodeLaunchFailed, Detail: "当前工作区未安装所选 Agent，请用 orca agent installed 核对"}
	}
	return "", &orcaTurnError{Code: orcaCodeLaunchFailed, Detail: fmt.Sprintf("Orca 没有默认 Agent；请设置 %s（取值见 orca agent installed）", orcaAgentEnv)}
}

func orcaSentPrompt(text string) string {
	// A prompt that starts with '-' must not look like a flag to Orca's parser.
	if strings.HasPrefix(text, "-") {
		return "\n" + text
	}
	return text
}

func orcaPromptMatches(got, prompt string) bool {
	return got == prompt || got == orcaSentPrompt(prompt)
}

// Check cancellation at each submission boundary, including after a relaunch.
// Only receipt recovery may proceed after cancellation of an admitted send.
func (f *orcaForwarder) send(ctx context.Context, sessionID, text string) (requestID, orcaSessionID string, err error) {
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	text = orcaSentPrompt(text)
	args := []string{"agent", "send", "--id", orcaSessionAddressPrefix + sessionID, "--text", text}
	res := f.sendCall(ctx, args)
	if !res.parsed && res.runErr != nil && isExecNotFound(res.runErr) {
		return "", "", &orcaTurnError{Code: orcaCodeUnavailable, Detail: "找不到 Orca CLI"}
	}
	if !res.parsed {
		// Killed or unparseable: the host may have admitted the message.
		return "", "", &orcaTurnError{Code: orcaCodeResultUnknown, Submitted: true, Detail: "orca agent send 结果未知，未自动重发"}
	}
	replayed := false
	if !res.env.OK {
		code := res.errorCode()
		if orcaSendOutcomeUnknownCodes[code] {
			retryID := orcaRetryRequestID(res.env.Error)
			if retryID == "" {
				return "", "", &orcaTurnError{Code: orcaCodeResultUnknown, Submitted: true, Detail: "orca agent send 结果未知，缺少回放标识，未自动重发"}
			}
			replay := f.sendCall(ctx, append(args, "--retry-request", retryID))
			if !replay.parsed || !replay.env.OK {
				return "", "", &orcaTurnError{Code: orcaCodeResultUnknown, Submitted: true, Detail: "orca agent send 结果未知，回放仍未确认，未自动重发"}
			}
			res, replayed = replay, true
		} else if orcaSessionMissingCodes[code] {
			return "", "", errOrcaSessionMissing
		} else {
			return "", "", &orcaTurnError{Code: f.unavailableOr(res, orcaCodeSendRefused), Detail: f.detail("Orca 拒绝了消息，未发送", res)}
		}
	}
	var out struct {
		Status  string `json:"status"`
		Code    string `json:"code"`
		Receipt struct {
			RequestID     string `json:"requestId"`
			OrcaSessionID string `json:"orcaSessionId"`
		} `json:"receipt"`
	}
	if err := json.Unmarshal(res.env.Result, &out); err != nil {
		return "", "", &orcaTurnError{Code: orcaCodeResultUnknown, Submitted: true, Detail: "无法解析 orca agent send 输出，未自动重发"}
	}
	if out.Status == "refused" {
		// A refusal during recovery cannot prove that the first send failed.
		// In particular, do not recreate a chat and resubmit on that basis.
		if replayed || orcaSendOutcomeUnknownCodes[out.Code] {
			return "", "", &orcaTurnError{Code: orcaCodeResultUnknown, Submitted: true}
		}
		if orcaSessionMissingCodes[out.Code] {
			return "", "", errOrcaSessionMissing
		}
		return "", "", &orcaTurnError{Code: orcaCodeSendRefused, Detail: "Orca 拒绝了消息，未发送"}
	}
	if out.Status != "accepted" || strings.TrimSpace(out.Receipt.RequestID) == "" || strings.TrimSpace(out.Receipt.OrcaSessionID) == "" {
		return "", "", &orcaTurnError{Code: orcaCodeResultUnknown, Submitted: true, Detail: "orca agent send 未返回完整回执，未自动重发"}
	}
	return strings.TrimSpace(out.Receipt.RequestID), strings.TrimSpace(out.Receipt.OrcaSessionID), nil
}

// sendCall runs one send attempt. It is detached from the turn's cancellation
// so a turn deadline cannot kill the CLI between admission and its receipt.
func (f *orcaForwarder) sendCall(ctx context.Context, args []string) orcaCallResult {
	callCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), orcaShortCallTimeout)
	defer cancel()
	return f.call(callCtx, args)
}

func orcaRetryRequestID(e *orcaCLIError) string {
	if e == nil || len(e.Data) == 0 {
		return ""
	}
	var data struct {
		OrchestrationRequestID string `json:"orchestrationRequestId"`
	}
	if json.Unmarshal(e.Data, &data) != nil {
		return ""
	}
	id := strings.TrimSpace(data.OrchestrationRequestID)
	if strings.HasPrefix(id, "-") || strings.ContainsAny(id, " \t\n\r\x00") {
		return ""
	}
	return id
}

// wait blocks until the turn that took requestID ends. Waiting is read-only, so
// timed_out simply waits again until the turn deadline (if any) runs out.
func (f *orcaForwarder) wait(ctx context.Context, convID, requestID, orcaSessionID string) error {
	timedOut := func(blockedOn string) error {
		if f.localRunner && blockedOn == "permission" {
			return &orcaTurnError{Code: orcaCodePermissionPending, Submitted: true}
		}
		detail := "等待 Orca 回复超时，本轮仍在 Orca 中执行，未自动重发"
		if blockedOn != "" {
			detail += "；Orca Agent 正在等待有人处理 " + blockedOn
		}
		return &orcaTurnError{Code: orcaCodeResultUnknown, Submitted: true, Detail: detail}
	}
	blockedOn := ""
	lastPhase, retries := "", 0
	for {
		seconds := orcaWaitMaxSeconds
		if f.localRunner {
			seconds = 15
		}
		if deadline, ok := ctx.Deadline(); ok {
			remaining := time.Until(deadline)
			if remaining < time.Second {
				return timedOut(blockedOn)
			}
			if s := int(remaining / time.Second); s < seconds {
				seconds = s
			}
		}
		callCtx, cancel := context.WithTimeout(ctx, time.Duration(seconds)*time.Second+orcaWaitGrace)
		res := f.call(callCtx, []string{"agent", "wait", requestID, "--timeout", fmt.Sprint(seconds)})
		cancel()
		if ctx.Err() != nil {
			return timedOut(blockedOn)
		}
		if !res.parsed || !res.env.OK {
			// Only re-poll the original receipt. Never retry send on a wait error.
			if f.localRunner && retries < 2 && (!res.parsed || res.errorCode() == "runtime_timeout" || res.errorCode() == "runtime_unavailable") {
				retries++
				select {
				case <-ctx.Done():
					return timedOut(blockedOn)
				case <-time.After(time.Duration(retries) * time.Second):
					continue
				}
			}
			return &orcaTurnError{Code: orcaCodeResultUnknown, Submitted: true, Detail: f.detail("无法确认 Orca 本轮结果，未自动重发", res)}
		}
		var v struct {
			RequestID string `json:"requestId"`
			SessionID string `json:"orcaSessionId"`
			Turn      string `json:"turn"`
			Status    string `json:"status"`
			Outcome   string `json:"outcome"`
			Stage     string `json:"stage"`
			BlockedOn string `json:"blockedOn"`
			Reason    string `json:"reason"`
		}
		if err := json.Unmarshal(res.env.Result, &v); err != nil {
			return &orcaTurnError{Code: orcaCodeResultUnknown, Submitted: true, Detail: "无法解析 orca agent wait 输出，未自动重发"}
		}
		if v.RequestID != requestID || (v.SessionID != "" && v.SessionID != orcaSessionID) {
			return &orcaTurnError{Code: orcaCodeResultUnknown, Submitted: true}
		}
		switch v.Status {
		case "done":
			if v.Turn != "own" {
				return &orcaTurnError{Code: orcaCodeResultUnknown, Submitted: true}
			}
			if v.Outcome == "success" {
				return nil
			}
			return &orcaTurnError{Code: orcaCodeTurnFailed, Submitted: true, Detail: "Orca 本轮结束：" + v.Outcome}
		case "timed_out":
			// Still queued or running (possibly waiting for a person in Orca);
			// keep waiting until the turn deadline, if any.
			blockedOn = v.BlockedOn
			if turn, ok := runnerTurnFrom(ctx); f.localRunner && ok && turn.progress != nil {
				phase, msg := "running", "Orca 正在处理本轮任务。"
				switch {
				case blockedOn == "permission":
					phase, msg = "waiting_permission", "请到 Orca 原会话确认授权，任务正在等待。"
				case blockedOn != "":
					phase, msg = "waiting_input", "请到 Orca 原会话查看需要处理的请求。"
				case v.Stage == "queued" || v.Stage == "turn_queued":
					phase, msg = "queued", "Orca 已接单，正在排队。"
				}
				if phase != lastPhase {
					turn.progress(agentProgress{Kind: "orca_phase", Status: phase, Text: msg})
					lastPhase = phase
				}
			}
			continue
		case "refused":
			return &orcaTurnError{Code: orcaCodeTurnRefused, Submitted: true, Detail: "Orca Agent 在开始本轮前拒绝了消息：" + v.Reason}
		case "fenced":
			if !f.localRunner {
				f.resetSession(convID)
			}
			return &orcaTurnError{Code: orcaCodeTurnFenced, Submitted: true, Detail: "Orca chat 的对话已被替换，无法跟踪本轮"}
		default: // unproven or unknown future states
			return &orcaTurnError{Code: orcaCodeResultUnknown, Submitted: true, Detail: "Orca 无法确认本轮结果（" + v.Status + "），未自动重发"}
		}
	}
}

type orcaEntry struct {
	Kind      string `json:"kind"`
	Role      string `json:"role"`
	Text      string `json:"text"`
	Name      string `json:"name"`
	Shortened bool   `json:"shortened"`
}

type orcaHistory struct {
	SessionID string      `json:"orcaSessionId"`
	State     string      `json:"state"`
	Limited   bool        `json:"limited"`
	Entries   []orcaEntry `json:"entries"`
}

func (f *orcaForwarder) history(ctx context.Context, id string, submitted bool) (orcaHistory, error) {
	res := f.call(ctx, []string{"agent", "read", orcaSessionAddressPrefix + id, "--limit", fmt.Sprint(orcaReadLimit)})
	var out orcaHistory
	if !submitted && res.parsed && !res.env.OK && orcaSessionMissingCodes[res.errorCode()] {
		return out, errOrcaSessionMissing
	}
	if !res.parsed || !res.env.OK || json.Unmarshal(res.env.Result, &out) != nil || out.SessionID != id || out.Entries == nil {
		if !submitted {
			return orcaHistory{}, &orcaTurnError{Code: orcaCodeUnavailable, Detail: "无法核对 Orca 会话，本轮未发送"}
		}
		return orcaHistory{}, &orcaTurnError{Code: orcaCodeReplyUnreadable, Submitted: true, Detail: f.detail("无法读取 Orca 会话记录", res)}
	}
	return out, nil
}

func (f *orcaForwarder) read(ctx context.Context, orcaSessionID, prompt string, before []orcaEntry) (string, error) {
	out, err := f.runnerHistory(ctx, orcaSessionID, true)
	if err != nil {
		return "", err
	}
	entries, err := f.runnerReplyEntries(ctx, orcaSessionID, prompt, before, out)
	if err != nil {
		return "", err
	}
	var parts []string
	for _, e := range entries {
		// Only post-tool text belongs in the final reply.
		if e.Kind == "tool" {
			parts = nil
			continue
		}
		if e.Kind == "message" && strings.EqualFold(e.Role, "assistant") && strings.TrimSpace(e.Text) != "" {
			parts = append(parts, strings.TrimSpace(e.Text))
		}
	}
	if len(parts) == 0 {
		return "", &orcaTurnError{Code: orcaCodeReplyUnreadable, Submitted: true}
	}
	return strings.Join(parts, "\n\n"), nil
}

// preflight prepares the Bot mailbox or checks chat-mode connectivity and
// agent resolution without launching an agent.
func (f *orcaForwarder) preflight(ctx context.Context) error {
	if f.bot != "" {
		_, err := f.botMailbox(ctx)
		return err
	}
	res := f.call(ctx, []string{"status"})
	if !res.parsed || !res.env.OK {
		return &orcaTurnError{Code: orcaCodeUnavailable, Detail: f.detail("Orca 未运行或 CLI 不可用；请先启动 Orca 桌面端（orca open）", res)}
	}
	if f.agent == "" {
		_, err := f.defaultAgent(ctx)
		return err
	}
	return nil
}

// call runs `orca <args> --json` and parses the JSON envelope Orca prints on
// stdout (also for non-zero exits such as agent wait's timed_out = 2).
func (f *orcaForwarder) call(ctx context.Context, args []string) orcaCallResult {
	return f.callWithInput(ctx, args, nil)
}

// orcaCallerIdentityEnvKeys lists environment variables injected by Orca into
// an agent session or terminal pane that identify the parent caller. Stripping
// them from DWS's own `orca` subprocesses prevents `orca orchestration send
// --from term_...` from being fenced (`consumer_fenced`) or misattributed when
// `dws` itself was launched from inside an Orca Agent session or Orca terminal.
var orcaCallerIdentityEnvKeys = map[string]struct{}{
	"ORCA_AGENT_SESSION_ID":          {},
	"ORCA_STRUCTURED_SESSION":        {},
	"ORCA_AGENT_SESSION_SPAWN_TOKEN": {},
	"ORCA_TERMINAL_HANDLE":           {},
	"ORCA_RUN_ID":                    {},
	"ORCA_DISPATCH_ID":               {},
	"ORCA_DISPATCH_CAPABILITY":       {},
}

func orcaSubprocessEnv(base, extra []string) []string {
	env := make([]string, 0, len(base)+len(extra))
	for _, entry := range base {
		if key, _, ok := strings.Cut(entry, "="); ok {
			if _, strip := orcaCallerIdentityEnvKeys[strings.ToUpper(key)]; strip {
				continue
			}
		}
		env = append(env, entry)
	}
	return append(env, extra...)
}

func (f *orcaForwarder) callWithInput(ctx context.Context, args []string, stdin io.Reader) orcaCallResult {
	argv := append(append([]string(nil), args...), "--json")
	if f.localRunner {
		hasEnvFlag := false
		for _, a := range args {
			if a == "--environment" {
				hasEnvFlag = true
				break
			}
		}
		if !hasEnvFlag {
			argv = append(argv, "--environment", "local")
		}
	}
	cmd := orcaExecCommand(ctx, f.bin, argv...)
	cmd.Dir = f.workDir
	cmd.Stdin = stdin
	cmd.Env = orcaSubprocessEnv(os.Environ(), f.env)
	// Bound pipe drain after context cancellation so a descendant inheriting
	// stdout/stderr (especially on Windows) cannot hang cmd.Wait indefinitely.
	cmd.WaitDelay = 2 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	// A descendant holding a pipe open does not invalidate a successful exit.
	// The response still needs to pass the usual JSON checks below.
	if errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil && cmd.ProcessState.Success() {
		err = nil
	}
	res := orcaCallResult{stderr: stderr.String(), runErr: err}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		res.exitCode = exitErr.ExitCode()
	} else if err != nil {
		res.exitCode = -1
	}
	if ctx.Err() != nil {
		return res
	}
	if raw := bytes.TrimSpace(stdout.Bytes()); len(raw) > 0 && json.Unmarshal(raw, &res.env) == nil {
		res.parsed = res.env.OK || res.env.Error != nil
	}
	return res
}

// unavailableOr maps "could not reach Orca at all" to orca_unavailable.
func (f *orcaForwarder) unavailableOr(res orcaCallResult, code string) string {
	if res.runErr != nil && !res.parsed {
		return orcaCodeUnavailable
	}
	switch res.errorCode() {
	case "runtime_unavailable", "incompatible_runtime":
		return orcaCodeUnavailable
	}
	return code
}

// detail renders a user-facing message; Orca's raw text is kept out of
// digital-employee runtimes (PrivateDiagnostics).
func (f *orcaForwarder) detail(summary string, res orcaCallResult) string {
	if f.privateDiagnostics {
		if code := res.errorCode(); code != "" {
			return summary + "（" + code + "）"
		}
		return summary
	}
	msg := strings.TrimSpace(res.errorMessage())
	if code := res.errorCode(); code != "" {
		msg = code + ": " + msg
	}
	if msg == "" {
		return summary
	}
	return summary + "：" + truncateRunes(msg, 300)
}

func isExecNotFound(err error) bool {
	return errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist)
}
