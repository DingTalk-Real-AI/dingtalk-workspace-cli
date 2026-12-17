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
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/config"
	"github.com/spf13/cobra"
)

// T3 Code 是本地 ADE。DWS 只通过公开 CLI 驱动已注册项目中的线程：
//
//	t3 thread list --project <absWorkDir> --json
//	t3 thread show <threadId> --messages 1 --json
//	t3 thread start --wait --json [--provider <p> --model <m>] <absWorkDir> -
//	t3 thread send --wait --json <threadId> -
//
// DWS 不操作 T3 内部文件，不静默调用 `t3 project add`，也不伪造流式或远端取消。
const t3codeCommandOverrideMessage = "T3 Code 渠道不支持 --agent-cmd 或 DWS_AGENT_CMD，自定义命令请使用 --channel custom"

// T3 Code 失败分类码；Submitted=true 表示消息可能已提交到 T3 Server，调用方不得自动重发。
const (
	t3codeCodeUnavailable      = "t3code_unavailable"
	t3codeCodeProjectNotFound  = "t3code_project_not_found"
	t3codeCodeIncompatible     = "t3code_incompatible"
	t3codeCodeModelRequired    = "t3code_model_required"
	t3codeCodeNeedsInput       = "t3code_needs_input"
	t3codeCodeTurnFailed       = "t3code_turn_failed"
	t3codeCodeReplyUnavailable = "t3code_reply_unavailable"
	t3codeCodeWaitCancelled    = "t3code_wait_cancelled"
	t3codeCodeResultUnknown    = "t3code_result_unknown"
)

var (
	errT3CodeThreadMissing = errors.New("t3code thread missing")
	errT3CodeThreadInvalid = errors.New("t3code thread invalid for resume")

	// Test seams (swap via testseam.Swap).
	t3codeExecCommand      = exec.CommandContext
	t3codePreflightTimeout = 15 * time.Second
	t3codeShowTimeout      = 30 * time.Second
	t3codeWaitDelay        = 2 * time.Second
)

// t3codeTurnError classifies a T3 Code failure and serves as the single
// sanitized Chinese message source across robot, digital employee, and runner.
type t3codeTurnError struct {
	Code        string
	Submitted   bool
	MemorySaved bool
	BrokenBin   bool
	ThreadID    string
}

func (e *t3codeTurnError) Error() string {
	switch e.Code {
	case t3codeCodeUnavailable:
		if e.BrokenBin {
			return "本机 `t3` 启动脚本指向的 T3 Code 桌面端已移动或被移除，请重新安装或打开一次 T3 Code 桌面端以更新 `t3` 命令。"
		}
		return "暂时无法连接本机 T3 Code，本轮消息未发送。请确认 T3 Code 桌面端正在运行且 `t3` 命令可用后重试。"
	case t3codeCodeProjectNotFound:
		return "目标目录尚未在 T3 Code 中注册或原线程归属异常，本轮消息未发送。请先在 T3 Code 桌面端打开该目录（或手动执行 `t3 project add`）后核对。"
	case t3codeCodeIncompatible:
		if e.Submitted {
			return "本机 T3 Code 服务端或 CLI 版本不兼容，但本轮消息可能已提交。请升级 T3 Code 并先核对原线程状态，避免重复执行。"
		}
		return "本机 T3 Code 版本不支持当前 `t3 thread` 命令或输出异常，本轮消息未发送。请升级 T3 Code 后重试。"
	case t3codeCodeModelRequired:
		return "当前 T3 Code 项目尚未配置默认模型，本轮消息未发送。请先在 T3 Code 中设置默认模型，或通过 `--agent-model <provider>/<model>` 指定模型后重试。"
	case t3codeCodeNeedsInput:
		if !e.Submitted {
			return "当前 T3 Code 线程正在等待多个问题回答，本轮消息未发送。请先在 T3 Code 桌面端完成回答后重试。"
		}
		if e.MemorySaved {
			return "T3 Code 线程正在等待回答或确认，本轮已提交未自动重发。请在 T3 Code 桌面端处理，单问题时也可直接回复继续。"
		}
		return "T3 Code 线程正在等待回答或确认，本轮已提交未自动重发。当前未开启会话记忆，请前往 T3 Code 桌面端处理。"
	case t3codeCodeTurnFailed:
		return "T3 Code 中的本轮任务执行失败或已中断，请在 T3 Code 原线程中查看状态，未自动重发。"
	case t3codeCodeReplyUnavailable:
		return "T3 Code 已完成本轮任务，但暂时未返回可读回复，请到 T3 Code 原线程查看结果，避免重复执行。"
	case t3codeCodeWaitCancelled:
		return "已停止等待，但本轮消息已提交给本机 T3 Code，可能仍在继续执行。请到 T3 Code 原线程核对或手动停止，未自动重发。"
	default:
		if e.Submitted {
			return "本轮消息可能已提交到本机 T3 Code，结果暂未确认。请先在 T3 Code 原线程查看任务状态，避免重复执行。"
		}
		return "暂时无法连接本机 T3 Code，本轮消息未发送。请确认 T3 Code 桌面端正在运行后重试。"
	}
}

type t3codeCallResult struct {
	stdout   string
	stderr   string
	exitCode int
	runErr   error
	ctxErr   error
}

type t3codeThreadSummary struct {
	ThreadID  string `json:"threadId"`
	ProjectID string `json:"projectId"`
}

type t3codeShowResponse struct {
	Thread *struct {
		ThreadID  string `json:"threadId"`
		ProjectID string `json:"projectId"`
		Archived  bool   `json:"archived"`
		ReadOnly  bool   `json:"readOnly"`
	} `json:"thread"`
}

type t3codeTurnOutput struct {
	ThreadID  string  `json:"threadId"`
	ProjectID string  `json:"projectId"`
	Status    string  `json:"status"`
	Reply     *string `json:"reply"`
}

// t3codeBinaryNames lists `t3` lookup candidates: PATH (`t3`), `$T3CODE_HOME/bin/t3`,
// then `~/.t3/bin/t3`. Never hardcodes `.app` paths.
func t3codeBinaryNames(spec agentSpec) []string {
	names := append([]string(nil), spec.bins...)
	if t3Home := strings.TrimSpace(os.Getenv("T3CODE_HOME")); t3Home != "" {
		names = append(names, filepath.Join(t3Home, "bin", "t3"))
	}
	if home := homeDir(); home != "" {
		names = append(names, filepath.Join(home, ".t3", "bin", "t3"))
	}
	return names
}

func locateT3CodeBinary(spec agentSpec) (string, bool) {
	return locateBinary(t3codeBinaryNames(spec), nil)
}

// t3codeSubprocessEnv strips all DWS_* variables and T3CODE_THREAD_ID
// (case-insensitive), keeps T3CODE_HOME, and forces DWS_DUMP_RAW=0.
func t3codeSubprocessEnv(base []string) []string {
	env := make([]string, 0, len(base)+1)
	for _, entry := range base {
		key, _, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		upper := strings.ToUpper(key)
		if strings.HasPrefix(upper, "DWS_") || upper == "T3CODE_THREAD_ID" {
			continue
		}
		env = append(env, entry)
	}
	return append(env, "DWS_DUMP_RAW=0")
}

func parseT3CodeModel(raw string) (provider, model string, err error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", nil
	}
	if strings.ContainsAny(trimmed, " \t\r\n\x00") {
		return "", "", apperrors.NewValidation("T3 Code 的 --agent-model 格式为 <provider>/<model>，不能包含空白或控制字符")
	}
	p, m, ok := strings.Cut(trimmed, "/")
	if !ok || p == "" || m == "" || strings.HasPrefix(p, "-") || strings.HasPrefix(m, "-") {
		return "", "", apperrors.NewValidation("T3 Code 的 --agent-model 格式必须为 <provider>/<model>（例如 codex/gpt-5.3-codex）")
	}
	return p, m, nil
}

func validateT3CodeOptions(opts connectAgentOptions) error {
	if strings.TrimSpace(opts.WorkDir) == "" {
		return apperrors.NewValidation("t3code 渠道需要 --agent-workdir 指向已在 T3 Code 中注册的项目目录")
	}
	_, _, err := parseT3CodeModel(opts.Model)
	return err
}

// rejectT3CodeOverrideFlags enforces the shared command/permission override
// boundary for robot, digital employee, and runner entry points.
func rejectT3CodeOverrideFlags(cmd *cobra.Command) error {
	flags := cmd.Flags()
	if flags.Changed("agent-cmd") || strings.TrimSpace(os.Getenv("DWS_AGENT_CMD")) != "" {
		return apperrors.NewValidation(t3codeCommandOverrideMessage)
	}
	if flags.Changed("agent-permission-mode") || flags.Changed("agent-approval-mode") || flags.Changed("yolo") ||
		strings.TrimSpace(os.Getenv("DWS_AGENT_PERMISSION_MODE")) != "" ||
		strings.TrimSpace(os.Getenv("DWS_AGENT_APPROVAL_MODE")) != "" {
		return apperrors.NewValidation("T3 Code 渠道的执行权限与审批由本机 T3 Code 管理，请移除 --agent-permission-mode、--agent-approval-mode、--yolo 并取消设置 DWS_AGENT_PERMISSION_MODE、DWS_AGENT_APPROVAL_MODE")
	}
	return nil
}

func t3codeInstanceScope() string {
	if t3Home := strings.TrimSpace(os.Getenv("T3CODE_HOME")); t3Home != "" {
		if abs, err := filepath.Abs(t3Home); err == nil {
			return filepath.Clean(abs)
		}
		return filepath.Clean(t3Home)
	}
	if home := homeDir(); home != "" {
		return filepath.Clean(filepath.Join(home, ".t3"))
	}
	return "default"
}

// t3codeSessionStorePath isolates conversation→threadId mappings by
// (scope, T3CODE_HOME/instance, absWorkDir).
func t3codeSessionStorePath(scope, instance, absWorkDir string) string {
	if scope == "" {
		return ""
	}
	digest := runnerScopeHash(instance + "\x00" + absWorkDir)
	return filepath.Join(config.DefaultConfigDir(), "connect", sanitizeLockID(scope), "t3code", digest, "t3code-sessions.json")
}

// t3codeForwarder drives threads in a local T3 Code server through the `t3` CLI.
type t3codeForwarder struct {
	bin       string
	timeout   time.Duration
	workDir   string
	provider  string
	model     string
	sessions  *convSessions  // convID → threadId; nil when stateless
	projectMu sync.Mutex     // guards projectID
	projectID string         // resolved T3 projectId for workDir
	locks     runnerKeyLocks // serializes per native threadId (or convID on Turn 1)
}

func newT3CodeForwarder(bin string, timeout time.Duration, opts connectAgentOptions, scope string) (forwarder, error) {
	if strings.TrimSpace(opts.WorkDir) == "" {
		return nil, apperrors.NewValidation("t3code 渠道需要 --agent-workdir 指向已在 T3 Code 中注册的项目目录")
	}
	provider, model, err := parseT3CodeModel(opts.Model)
	if err != nil {
		return nil, err
	}
	absWorkDir, err := filepath.Abs(strings.TrimSpace(opts.WorkDir))
	if err != nil {
		return nil, apperrors.NewValidation("t3code 渠道的 --agent-workdir 路径无效")
	}
	info, statErr := os.Stat(absWorkDir)
	if statErr != nil || !info.IsDir() {
		return nil, apperrors.NewValidation("t3code 渠道的 --agent-workdir 必须是存在的目录")
	}
	var sessions *convSessions
	if opts.Memory {
		sessions = newConvSessions(t3codeSessionStorePath(scope, t3codeInstanceScope(), absWorkDir))
	}
	return &t3codeForwarder{
		bin:      bin,
		timeout:  timeout,
		workDir:  absWorkDir,
		provider: provider,
		model:    model,
		sessions: sessions,
	}, nil
}

func (f *t3codeForwarder) label() string {
	memo := "stateless"
	if f.sessions != nil {
		memo = "thread-memory"
	}
	if f.provider != "" && f.model != "" {
		return fmt.Sprintf("t3code-cli:%s (%s/%s, %s)", f.bin, f.provider, f.model, memo)
	}
	return fmt.Sprintf("t3code-cli:%s (%s)", f.bin, memo)
}

func (f *t3codeForwarder) canStream() bool { return false }

func (f *t3codeForwarder) forwardStream(ctx context.Context, convID, text string, _ func(string)) (string, error) {
	return f.forward(ctx, convID, text)
}

func (f *t3codeForwarder) forwardWithAttachments(ctx context.Context, convID, text string, _ []connectMediaAttachment) (string, error) {
	return f.forward(ctx, convID, text)
}

func (f *t3codeForwarder) sessionID(convID string) string {
	if f.sessions == nil {
		return ""
	}
	key := convSessionKey(convID)
	f.sessions.mu.Lock()
	defer f.sessions.mu.Unlock()
	return f.sessions.m[key]
}

func (f *t3codeForwarder) setSessionID(convID, threadID string) {
	threadID = strings.TrimSpace(threadID)
	if f.sessions == nil || threadID == "" {
		return
	}
	key := convSessionKey(convID)
	f.sessions.mu.Lock()
	defer f.sessions.mu.Unlock()
	f.sessions.m[key] = threadID
	f.sessions.persistLocked()
}

func (f *t3codeForwarder) clearSessionID(convID string) {
	if f.sessions == nil {
		return
	}
	key := convSessionKey(convID)
	f.sessions.mu.Lock()
	defer f.sessions.mu.Unlock()
	if _, ok := f.sessions.m[key]; !ok {
		return
	}
	delete(f.sessions.m, key)
	f.sessions.persistLocked()
}

func (f *t3codeForwarder) cachedProjectID() string {
	f.projectMu.Lock()
	defer f.projectMu.Unlock()
	return f.projectID
}

func (f *t3codeForwarder) setProjectID(projectID string) {
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		return
	}
	f.projectMu.Lock()
	defer f.projectMu.Unlock()
	if f.projectID == "" {
		f.projectID = projectID
	}
}

// resetSession forgets the local convID → threadId mapping (backing /new and
// /clear fallback; the thread remains in T3 Code).
func (f *t3codeForwarder) resetSession(convID string) {
	if f.sessions == nil {
		return
	}
	if release, err := f.locks.acquire(context.Background(), "conv:"+convSessionKey(convID)); err == nil {
		defer release()
	}
	f.clearSessionID(convID)
}

// preflight verifies CLI compatibility, T3 Code server reachability, and that
// workDir matches an already registered project without calling `t3 project add`.
func (f *t3codeForwarder) preflight(ctx context.Context) error {
	_, err := f.listProjectThreads(ctx)
	return err
}

func (f *t3codeForwarder) listProjectThreads(ctx context.Context) ([]t3codeThreadSummary, error) {
	callCtx, cancel := context.WithTimeout(ctx, t3codePreflightTimeout)
	defer cancel()
	res := f.call(callCtx, []string{"thread", "list", "--project", f.workDir, "--json"}, nil)
	if res.ctxErr != nil {
		return nil, &t3codeTurnError{Code: t3codeCodeUnavailable}
	}
	if isT3CodeBinaryMissing(res) {
		return nil, t3codeBinaryMissingError(res)
	}
	if res.exitCode != 0 || res.runErr != nil {
		return nil, classifyT3CodePrecheckError(res)
	}
	var threads []t3codeThreadSummary
	if err := json.Unmarshal([]byte(strings.TrimSpace(res.stdout)), &threads); err != nil {
		return nil, &t3codeTurnError{Code: t3codeCodeIncompatible}
	}
	resolved := ""
	for _, th := range threads {
		pid := strings.TrimSpace(th.ProjectID)
		if pid == "" {
			continue
		}
		if resolved == "" {
			resolved = pid
		} else if resolved != pid {
			return nil, &t3codeTurnError{Code: t3codeCodeIncompatible}
		}
	}
	f.setProjectID(resolved)
	return threads, nil
}

func (f *t3codeForwarder) forward(ctx context.Context, convID, text string) (string, error) {
	ctx, cancel := applyTimeout(ctx, f.timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return "", err
	}

	turn, _ := runnerTurnFrom(ctx)
	strict := strings.TrimSpace(turn.strictID) != ""

	targetThreadID := strings.TrimSpace(turn.strictID)
	if !strict {
		targetThreadID = f.sessionID(convID)
	}
	if targetThreadID != "" {
		return f.forwardResume(ctx, convID, targetThreadID, text, strict)
	}

	// Turn 1: lock by convID so concurrent first messages on the same
	// conversation do not launch duplicate threads.
	releaseConv, err := f.locks.acquire(ctx, "conv:"+convSessionKey(convID))
	if err != nil {
		return "", err
	}
	if existing := f.sessionID(convID); existing != "" {
		releaseConv()
		return f.forwardResume(ctx, convID, existing, text, false)
	}
	defer releaseConv()

	return f.startThread(ctx, convID, text)
}

func (f *t3codeForwarder) forwardResume(ctx context.Context, convID, threadID, text string, strict bool) (string, error) {
	release, err := f.locks.acquire(ctx, "thread:"+threadID)
	if err != nil {
		return "", err
	}
	defer release()

	if err := f.verifyResumeThread(ctx, threadID); err != nil {
		if errors.Is(err, errT3CodeThreadMissing) {
			if strict {
				return "", errRunnerResumeStrictFailed
			}
			f.clearSessionID(convID)
			return f.startThread(ctx, convID, text)
		}
		if errors.Is(err, errT3CodeThreadInvalid) {
			if strict {
				return "", errRunnerResumeStrictFailed
			}
			return "", &t3codeTurnError{Code: t3codeCodeProjectNotFound, ThreadID: threadID}
		}
		return "", err
	}

	return f.sendThread(ctx, convID, threadID, text, strict)
}

func (f *t3codeForwarder) verifyResumeThread(ctx context.Context, threadID string) error {
	callCtx, cancel := context.WithTimeout(ctx, t3codeShowTimeout)
	defer cancel()
	res := f.call(callCtx, []string{"thread", "show", threadID, "--messages", "1", "--json"}, nil)
	if res.ctxErr != nil {
		return &t3codeTurnError{Code: t3codeCodeUnavailable}
	}
	if isT3CodeBinaryMissing(res) {
		return t3codeBinaryMissingError(res)
	}
	if res.exitCode != 0 || res.runErr != nil {
		if isT3CodeThreadNotFoundStderr(res.stderr, threadID) {
			return errT3CodeThreadMissing
		}
		return classifyT3CodePrecheckError(res)
	}
	var out t3codeShowResponse
	if err := json.Unmarshal([]byte(strings.TrimSpace(res.stdout)), &out); err != nil || out.Thread == nil {
		return &t3codeTurnError{Code: t3codeCodeIncompatible}
	}
	if strings.TrimSpace(out.Thread.ThreadID) != threadID || out.Thread.Archived || out.Thread.ReadOnly {
		return errT3CodeThreadInvalid
	}

	expectedProjectID := f.cachedProjectID()
	var projectThreads []t3codeThreadSummary
	if expectedProjectID == "" {
		listed, listErr := f.listProjectThreads(ctx)
		if listErr != nil {
			return listErr
		}
		projectThreads = listed
		expectedProjectID = f.cachedProjectID()
	}
	if expectedProjectID != "" {
		if strings.TrimSpace(out.Thread.ProjectID) != expectedProjectID {
			return errT3CodeThreadInvalid
		}
		return nil
	}
	if !slices.ContainsFunc(projectThreads, func(th t3codeThreadSummary) bool {
		return strings.TrimSpace(th.ThreadID) == threadID
	}) {
		return errT3CodeThreadInvalid
	}
	return nil
}

func (f *t3codeForwarder) startThread(ctx context.Context, convID, text string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	args := []string{"thread", "start", "--wait", "--json"}
	if f.provider != "" && f.model != "" {
		args = append(args, "--provider", f.provider, "--model", f.model)
	}
	args = append(args, f.workDir, "-")
	res := f.call(ctx, args, strings.NewReader(text))
	reply, tid, pid, err := f.parseTurnResult(res, "")
	if err != nil {
		var t3Err *t3codeTurnError
		if errors.As(err, &t3Err) && t3Err.Code == t3codeCodeNeedsInput && tid != "" {
			f.setSessionID(convID, tid)
		}
		return "", err
	}
	f.setProjectID(pid)
	f.setSessionID(convID, tid)
	return reply, nil
}

func (f *t3codeForwarder) sendThread(ctx context.Context, convID, threadID, text string, strict bool) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	args := []string{"thread", "send", "--wait", "--json", threadID, "-"}
	res := f.call(ctx, args, strings.NewReader(text))
	reply, tid, pid, err := f.parseTurnResult(res, threadID)
	if err != nil {
		var t3Err *t3codeTurnError
		if !strict && errors.As(err, &t3Err) && t3Err.Code == t3codeCodeNeedsInput && tid != "" {
			f.setSessionID(convID, tid)
		}
		return "", err
	}
	f.setProjectID(pid)
	f.setSessionID(convID, tid)
	return reply, nil
}

func (f *t3codeForwarder) parseTurnResult(res t3codeCallResult, expectedThreadID string) (reply, threadID, projectID string, err error) {
	rawStdout := strings.TrimSpace(res.stdout)
	var out t3codeTurnOutput
	parsed := rawStdout != "" && json.Unmarshal([]byte(rawStdout), &out) == nil
	tid := strings.TrimSpace(out.ThreadID)
	pid := strings.TrimSpace(out.ProjectID)

	// 1. Structured terminal failure in stdout always wins over cancellation,
	// stderr text, or exit code.
	if parsed && isT3CodeEndedFailureStatus(out.Status) {
		return "", tid, pid, &t3codeTurnError{Code: t3codeCodeTurnFailed, Submitted: true, ThreadID: tid}
	}

	// 2. Structured completed receipt with valid ID and non-empty reply wins
	// over a late cancellation racing with process exit.
	if res.exitCode == 0 && res.runErr == nil && parsed && out.Status == "completed" {
		if tid == "" || (expectedThreadID != "" && tid != expectedThreadID) {
			return "", "", "", &t3codeTurnError{Code: t3codeCodeResultUnknown, Submitted: true}
		}
		text := ""
		if out.Reply != nil {
			text = strings.TrimSpace(*out.Reply)
		}
		if text == "" {
			return "", tid, "", &t3codeTurnError{Code: t3codeCodeReplyUnavailable, Submitted: true, ThreadID: tid}
		}
		return text, tid, pid, nil
	}

	// 3. Cancellation / timeout without a confirmed terminal receipt.
	if res.ctxErr != nil {
		return "", "", "", &t3codeTurnError{Code: t3codeCodeWaitCancelled, Submitted: true, ThreadID: expectedThreadID}
	}

	// 4. Process launch failure or wrapper exit 127 (before reaching T3 Server).
	if isT3CodeBinaryMissing(res) {
		return "", "", "", t3codeBinaryMissingError(res)
	}

	// 5. Exit 2: ThreadNeedsInputError.
	if res.exitCode == 2 {
		if !parsed || out.Status != "waiting" || tid == "" || (expectedThreadID != "" && tid != expectedThreadID) {
			return "", "", "", &t3codeTurnError{Code: t3codeCodeResultUnknown, Submitted: true}
		}
		return "", tid, "", &t3codeTurnError{
			Code:        t3codeCodeNeedsInput,
			Submitted:   true,
			MemorySaved: f.sessions != nil,
			ThreadID:    tid,
		}
	}

	// 6. Remaining exit 0 (non-completed launch receipt such as runId:null, or invalid JSON).
	if res.exitCode == 0 && res.runErr == nil {
		return "", tid, "", &t3codeTurnError{Code: t3codeCodeResultUnknown, Submitted: true, ThreadID: tid}
	}

	// 7. Exit 1 / other non-zero exits after start/send --wait:
	if isT3CodeEndedFailureStderr(res.stderr) {
		return "", tid, "", &t3codeTurnError{Code: t3codeCodeTurnFailed, Submitted: true, ThreadID: tid}
	}
	if rawStdout == "" {
		if preErr := classifyT3CodePreSubmissionRejection(res.stderr); preErr != nil {
			return "", "", "", preErr
		}
	}
	if isT3CodeIncompatibleStderr(res.stderr) {
		return "", tid, "", &t3codeTurnError{Code: t3codeCodeIncompatible, Submitted: true, ThreadID: tid}
	}
	return "", tid, "", &t3codeTurnError{Code: t3codeCodeResultUnknown, Submitted: true, ThreadID: tid}
}

func classifyT3CodePrecheckError(res t3codeCallResult) error {
	if preErr := classifyT3CodePreSubmissionRejection(res.stderr); preErr != nil {
		return preErr
	}
	if isT3CodeIncompatibleStderr(res.stderr) {
		return &t3codeTurnError{Code: t3codeCodeIncompatible}
	}
	return &t3codeTurnError{Code: t3codeCodeUnavailable}
}

func firstT3CodeErrorLine(stderr string) string {
	for _, line := range strings.Split(stderr, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.EqualFold(trimmed, "error") {
			continue
		}
		return trimmed
	}
	return ""
}

func classifyT3CodePreSubmissionRejection(stderr string) *t3codeTurnError {
	first := strings.ToLower(firstT3CodeErrorLine(stderr))
	if first == "" {
		return nil
	}
	switch {
	case strings.HasPrefix(first, "no t3 code project matches '") || strings.HasPrefix(first, "no active project found for '"):
		return &t3codeTurnError{Code: t3codeCodeProjectNotFound}
	case strings.HasPrefix(first, "pass modelselection:") && strings.Contains(first, "has no default model"):
		return &t3codeTurnError{Code: t3codeCodeModelRequired}
	case strings.HasPrefix(first, "thread ") && strings.Contains(first, " is waiting on ") && strings.Contains(first, "answer them in t3 code"):
		return &t3codeTurnError{Code: t3codeCodeNeedsInput}
	case isT3CodeUnknownCommandStderr(first):
		return &t3codeTurnError{Code: t3codeCodeIncompatible}
	}
	return nil
}

func isT3CodeBinaryMissing(res t3codeCallResult) bool {
	return res.exitCode == 127 || (res.runErr != nil && isExecNotFound(res.runErr))
}

func t3codeBinaryMissingError(res t3codeCallResult) *t3codeTurnError {
	return &t3codeTurnError{Code: t3codeCodeUnavailable, BrokenBin: res.exitCode == 127}
}

func isT3CodeUnknownCommandStderr(firstLineLower string) bool {
	s := strings.TrimSpace(strings.TrimPrefix(firstLineLower, "error:"))
	for _, prefix := range []string{"unknown command", "unknown subcommand", "unknown flag", "unexpected argument"} {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}

func isT3CodeIncompatibleStderr(stderr string) bool {
	lower := strings.ToLower(stderr)
	return strings.Contains(lower, "has no t3_") ||
		strings.Contains(lower, "update t3 code") ||
		strings.Contains(lower, "update the t3 cli") ||
		isT3CodeUnknownCommandStderr(strings.ToLower(firstT3CodeErrorLine(stderr)))
}

func isT3CodeThreadNotFoundStderr(stderr, expectedThreadID string) bool {
	lower := strings.ToLower(stderr)
	if strings.Contains(lower, "has no t3_") || strings.Contains(lower, "tool '") {
		return false
	}
	first := strings.ToLower(firstT3CodeErrorLine(stderr))
	expected := strings.ToLower(strings.TrimSpace(expectedThreadID))
	if expected != "" && (strings.HasPrefix(first, "thread "+expected+" is no longer available") ||
		strings.HasPrefix(first, "thread "+expected+" was not found")) {
		return true
	}
	return strings.Contains(lower, "the thread was not found") ||
		strings.Contains(lower, "thread_not_found") ||
		strings.Contains(lower, "is not a thread id")
}

func isT3CodeEndedFailureStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "failed", "cancelled", "interrupted", "rolled_back":
		return true
	default:
		return false
	}
}

func isT3CodeEndedFailureStderr(stderr string) bool {
	lower := strings.ToLower(stderr)
	return strings.Contains(lower, "stopped with status failed") ||
		strings.Contains(lower, "stopped with status cancelled") ||
		strings.Contains(lower, "stopped with status interrupted") ||
		strings.Contains(lower, "stopped with status rolled_back")
}

func (f *t3codeForwarder) call(ctx context.Context, args []string, stdin io.Reader) t3codeCallResult {
	cmd := t3codeExecCommand(ctx, f.bin, args...)
	cmd.Dir = f.workDir
	cmd.Stdin = stdin
	cmd.Env = t3codeSubprocessEnv(os.Environ())
	cmd.WaitDelay = t3codeWaitDelay
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil && cmd.ProcessState.Success() {
		err = nil
	}
	res := t3codeCallResult{
		stdout: stdout.String(),
		stderr: stderr.String(),
		runErr: err,
		ctxErr: ctx.Err(),
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		res.exitCode = exitErr.ExitCode()
	} else if err != nil {
		res.exitCode = -1
	}
	return res
}
