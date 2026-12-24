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
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/config"
	"github.com/spf13/cobra"
)

const (
	agyCommandOverrideMessage = "Antigravity CLI 渠道不支持 --agent-cmd 或 DWS_AGENT_CMD，自定义命令请使用 --channel custom"

	agyCodePermissionDenied = "agy_permission_denied"
	agyCodeAuthRequired     = "agy_auth_required"
	agyCodeInvalidModel     = "agy_invalid_model"
	agyCodeUnavailable      = "agy_unavailable"
	agyCodeIncompatible     = "agy_incompatible"
	agyCodeNeedsInput       = "agy_needs_input"
	agyCodeBackendError     = "agy_backend_error"
	agyCodeTurnInterrupted  = "agy_turn_interrupted"
	agyCodeTurnFailed       = "agy_turn_failed"

	agyStderrLimit        = 64 * 1024
	agyMaxStdoutLineBytes = 4 * 1024 * 1024
)

var (
	agyExecCommandContext = exec.CommandContext
	agyPipe               = os.Pipe
	agyPreflightTimeout   = 15 * time.Second
	agyResultDrainGrace   = time.Second
	agyResultExitGrace    = 2 * time.Second
	agyWaitDelay          = time.Second
)

const agyAskSettingsJSON = `{
  "toolPermission": "strict",
  "allowNonWorkspaceAccess": false,
  "notifications": false,
  "permissions": {
    "deny": [
      "read_file(*)",
      "write_file(*)",
      "command(*)",
      "mcp(*)",
      "read_url(*)",
      "execute_url(*)"
    ]
  }
}
`

// agyTurnError classifies an Antigravity CLI failure and provides the single
// sanitized Chinese message across robot, digital employee, and LocalRunner.
type agyTurnError struct {
	Code              string
	Cause             error
	DeniedLabels      []string
	AttachmentBlocked bool
}

func (e *agyTurnError) Unwrap() error { return e.Cause }

func (e *agyTurnError) Error() string {
	switch e.Code {
	case agyCodePermissionDenied:
		if e.AttachmentBlocked {
			return "Antigravity CLI 当前 ask 受限模式已禁用本地文件读取，无法处理图片或附件；如需放行请加 --agent-permission-mode bypass 或 --yolo"
		}
		if len(e.DeniedLabels) > 0 {
			return fmt.Sprintf("Antigravity CLI 当前受限模式拒绝了工具权限（%s），未生成回复；如需放行请加 --agent-permission-mode bypass 或 --yolo", strings.Join(e.DeniedLabels, "、"))
		}
		return "Antigravity CLI 当前受限模式拒绝了工具权限，未生成回复；如需放行请加 --agent-permission-mode bypass 或 --yolo"
	case agyCodeAuthRequired:
		return "本机 Antigravity CLI 尚未登录，请先执行 agy login 后重试"
	case agyCodeInvalidModel:
		return "模型或思考强度配置无效或冲突，请运行 agy models 核对 --agent-model"
	case agyCodeUnavailable:
		return "本机 Antigravity CLI 不可用，请确认已正确安装 agy 后重试"
	case agyCodeIncompatible:
		return "本机 Antigravity CLI 版本不兼容当前无头协议，请升级 agy 后重试"
	case agyCodeNeedsInput:
		return "Antigravity CLI 当前等待交互确认，无头模式无法交互响应；如需放行请加 --agent-permission-mode bypass 或 --yolo"
	case agyCodeBackendError:
		var status runnerBackendStatus
		if errors.As(e.Cause, &status) && status >= 400 && status <= 599 {
			return fmt.Sprintf("AI 后端调用失败（HTTP %d），请稍后重试或用 --agent-model 检查模型配置", int(status))
		}
		return "AI 后端调用失败，请稍后重试或用 --agent-model 检查模型配置"
	case agyCodeTurnInterrupted:
		return "Antigravity CLI 本轮执行已中断，请重试"
	default:
		return "Antigravity CLI 本轮执行失败，请稍后重试"
	}
}

func agyError(err error) *agyTurnError {
	ae, _ := errors.AsType[*agyTurnError](err)
	return ae
}

func agyPermissionDeniedError(actions []agyDeniedAction) *agyTurnError {
	return &agyTurnError{
		Code:         agyCodePermissionDenied,
		DeniedLabels: sanitizeAgyDeniedActions(actions),
	}
}

func agyAttachmentDeniedError() *agyTurnError {
	return &agyTurnError{
		Code:              agyCodePermissionDenied,
		AttachmentBlocked: true,
	}
}

func agyOptions(cmd *cobra.Command) (connectAgentOptions, error) {
	if cmd.Flags().Changed("agent-cmd") || strings.TrimSpace(os.Getenv("DWS_AGENT_CMD")) != "" {
		return connectAgentOptions{}, apperrors.NewValidation(agyCommandOverrideMessage)
	}
	yolo, err := resolveAgentYoloModeWithDefault(cmd, false)
	if err != nil {
		return connectAgentOptions{}, err
	}
	opts := readConnectAgentOptions(cmd, yolo)
	if _, _, err := parseAgyModel(opts.Model); err != nil {
		return connectAgentOptions{}, err
	}
	return opts, nil
}

func parseAgyModel(raw string) (model, effort string, err error) {
	if raw == "" {
		return "", "", nil
	}
	if strings.ContainsAny(raw, " \t\r\n\x00") {
		return "", "", apperrors.NewValidation("Antigravity CLI 的 --agent-model 格式为 <model>[#<effort>]，不能包含空白或控制字符")
	}
	m, eff, hasEffort := strings.Cut(raw, "#")
	if m == "" || strings.HasPrefix(m, "-") {
		return "", "", apperrors.NewValidation("Antigravity CLI 的 --agent-model 模型名无效，格式为 <model>[#<effort>]")
	}
	if !hasEffort {
		return m, "", nil
	}
	if eff == "" || strings.Contains(eff, "#") || strings.HasPrefix(eff, "-") {
		return "", "", apperrors.NewValidation("Antigravity CLI 的 --agent-model 思考强度无效，支持 none|low|medium|high|xhigh|max")
	}
	eff = strings.ToLower(eff)
	switch eff {
	case "none", "low", "medium", "high", "xhigh", "max":
		return m, eff, nil
	default:
		return "", "", apperrors.NewValidation("Antigravity CLI 的 --agent-model 思考强度仅支持 none|low|medium|high|xhigh|max")
	}
}

func agyBinaryNames(spec agentSpec, goos string) []string {
	names := append([]string(nil), spec.bins...)
	if goos == "windows" {
		if localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localAppData != "" {
			names = append(names, filepath.Join(localAppData, "agy", "bin", "agy.exe"))
		} else if home := homeDir(); home != "" {
			names = append(names, filepath.Join(home, "AppData", "Local", "agy", "bin", "agy.exe"))
		}
		return names
	}
	if home := homeDir(); home != "" {
		names = append(names, filepath.Join(home, ".local", "bin", "agy"))
	}
	return names
}

func locateAgyBinary(spec agentSpec) (string, bool) {
	return locateBinary(agyBinaryNames(spec, runtime.GOOS), nil)
}

func agySubprocessEnv() []string {
	return agySubprocessEnvFrom(os.Environ())
}

func agySubprocessEnvFrom(base []string) []string {
	env := make([]string, 0, len(base)+4)
	for _, entry := range base {
		key, _, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		upper := strings.ToUpper(key)
		if strings.HasPrefix(upper, "DWS_") || strings.HasPrefix(upper, "ANTIGRAVITY_") {
			continue
		}
		switch upper {
		case "AGY_CLI_DISABLE_AUTO_UPDATE", "AGY_CLI_GRAPHICS", "AGY_CLI_OSC94":
			continue
		}
		env = append(env, entry)
	}
	return append(env,
		"DWS_DUMP_RAW=0",
		"AGY_CLI_DISABLE_AUTO_UPDATE=true",
		"AGY_CLI_GRAPHICS=off",
		"AGY_CLI_OSC94=off",
	)
}

func agyHomeScope() string {
	if home := homeDir(); home != "" {
		return canonicalAgyScopePath(filepath.Join(home, ".gemini", "antigravity-cli"))
	}
	return "default"
}

// canonicalAgyScopePath normalizes symlink and macOS case-insensitive aliases
// for session-store hashing. When the leaf directory does not exist yet, it
// resolves the deepest existing ancestor so hashes stay stable before and after
// directory creation.
func canonicalAgyScopePath(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	clean := filepath.Clean(trimmed)
	if abs, err := filepath.Abs(clean); err == nil && abs != "" {
		clean = filepath.Clean(abs)
	}
	cur := clean
	var tail []string
	resolved := ""
	for {
		r, err := filepath.EvalSymlinks(cur)
		if err == nil && r != "" {
			resolved = filepath.Clean(r)
			break
		}
		if !errors.Is(err, os.ErrNotExist) {
			return clean
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return clean
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
	if runtime.GOOS == "darwin" {
		resolved = canonicalDarwinPathCase(resolved)
	}
	for i := len(tail) - 1; i >= 0; i-- {
		resolved = filepath.Join(resolved, tail[i])
	}
	return filepath.Clean(resolved)
}

// canonicalDarwinPathCase restores on-disk casing via os.ReadDir + os.Lstat +
// os.SameFile so case-insensitive APFS aliases share one key while distinct
// inodes on case-sensitive volumes remain isolated.
func canonicalDarwinPathCase(path string) string {
	clean := filepath.Clean(path)
	vol := filepath.VolumeName(clean)
	rest := strings.TrimPrefix(clean, vol)
	if !strings.HasPrefix(rest, string(os.PathSeparator)) {
		return clean
	}
	cur := vol + string(os.PathSeparator)
	parts := strings.Split(strings.TrimPrefix(rest, string(os.PathSeparator)), string(os.PathSeparator))
	for _, part := range parts {
		if part == "" {
			continue
		}
		next := filepath.Join(cur, part)
		entries, err := os.ReadDir(cur)
		if err != nil {
			cur = next
			continue
		}
		matched := ""
		for _, entry := range entries {
			if entry.Name() == part {
				matched = part
				break
			}
		}
		if matched == "" {
			if targetInfo, statErr := os.Lstat(next); statErr == nil {
				for _, entry := range entries {
					if !strings.EqualFold(entry.Name(), part) {
						continue
					}
					if candInfo, candErr := os.Lstat(filepath.Join(cur, entry.Name())); candErr == nil && os.SameFile(targetInfo, candInfo) {
						matched = entry.Name()
						break
					}
				}
			}
		}
		if matched != "" {
			cur = filepath.Join(cur, matched)
		} else {
			cur = next
		}
	}
	return filepath.Clean(cur)
}

func isAgyAskForwarder(fwd forwarder) bool {
	agyFwd, ok := fwd.(*agyForwarder)
	return ok && !agyFwd.yolo
}

func agySessionStorePath(scope, agyHome, absWorkDir string) string {
	if strings.TrimSpace(scope) == "" {
		return ""
	}
	digest := runnerScopeHash(agyHome + "\x00" + absWorkDir)
	return filepath.Join(config.DefaultConfigDir(), "connect", sanitizeLockID(scope), "agy", digest, "agy-sessions.json")
}

func writeAgyTempSettings() (string, error) {
	f, err := os.CreateTemp("", "dws-agy-settings-*.json")
	if err != nil {
		return "", err
	}
	path := f.Name()
	if _, err := f.WriteString(agyAskSettingsJSON); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

// agyForwarder drives Google Antigravity CLI (`agy`) per turn through its
// headless stream-json protocol (`--no-server --input-format stream-json
// --output-format stream-json --disable-slash-commands`).
type agyForwarder struct {
	bin      string
	timeout  time.Duration
	workDir  string
	model    string
	effort   string
	yolo     bool
	sessions *convSessions

	life   context.Context
	cancel context.CancelFunc
	mu     sync.Mutex
	active sync.WaitGroup
	locks  runnerKeyLocks
}

var (
	_ forwarder                    = (*agyForwarder)(nil)
	_ streamingForwarder           = (*agyForwarder)(nil)
	_ attachmentForwarder          = (*agyForwarder)(nil)
	_ streamingAttachmentForwarder = (*agyForwarder)(nil)
	_ progressForwarder            = (*agyForwarder)(nil)
	_ sessionResetter              = (*agyForwarder)(nil)
	_ forwarderCloser              = (*agyForwarder)(nil)
)

func newAgyForwarder(bin string, timeout time.Duration, opts connectAgentOptions, scope string) (forwarder, error) {
	model, effort, err := parseAgyModel(opts.Model)
	if err != nil {
		return nil, err
	}
	rawWorkDir := strings.TrimSpace(opts.WorkDir)
	var workDir string
	if rawWorkDir != "" {
		abs, absErr := filepath.Abs(rawWorkDir)
		if absErr != nil {
			return nil, apperrors.NewValidation("Antigravity CLI 的 --agent-workdir 路径无效")
		}
		info, statErr := os.Stat(abs)
		if statErr != nil || !info.IsDir() {
			return nil, apperrors.NewValidation("Antigravity CLI 的 --agent-workdir 必须是存在的目录")
		}
		workDir = abs
	} else {
		workDir = connectWorkDir()
		if abs, absErr := filepath.Abs(workDir); absErr == nil {
			workDir = abs
		}
	}
	canonicalWorkDir := canonicalAgyScopePath(workDir)
	var sessions *convSessions
	if opts.Memory {
		sessions = newConvSessions(agySessionStorePath(scope, agyHomeScope(), canonicalWorkDir))
	}
	life, cancel := context.WithCancel(context.Background())
	return &agyForwarder{
		bin:      bin,
		timeout:  timeout,
		workDir:  workDir,
		model:    model,
		effort:   effort,
		yolo:     opts.Yolo,
		sessions: sessions,
		life:     life,
		cancel:   cancel,
	}, nil
}

func (f *agyForwarder) label() string {
	memo := "stateless"
	if f.sessions != nil {
		memo = "stream-session-memory"
	}
	mode := "ask"
	if f.yolo {
		mode = "bypass"
	}
	return fmt.Sprintf("agy-cli:%s (%s, %s)", f.bin, mode, memo)
}

func (f *agyForwarder) canStream() bool { return true }

func (f *agyForwarder) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := agyExecCommandContext(ctx, f.bin, args...)
	cmd.Dir = f.workDir
	cmd.Env = agySubprocessEnv()
	cmd.WaitDelay = agyWaitDelay
	return cmd
}

func (f *agyForwarder) runPreflightCmd(parent, ctx context.Context, args ...string) (string, string, error) {
	cmd := f.command(ctx, args...)
	outBuf := &agyBoundedBuffer{limit: agyStderrLimit}
	errBuf := &agyBoundedBuffer{limit: agyStderrLimit}
	cmd.Stdout = outBuf
	cmd.Stderr = errBuf
	err := cmd.Run()
	if err != nil {
		if parent.Err() != nil {
			return "", "", parent.Err()
		}
		if ctx.Err() != nil {
			return "", "", ctx.Err()
		}
	}
	return outBuf.String(), errBuf.String(), err
}

var agyVersionRe = regexp.MustCompile(`(\d+)\.(\d+)(?:\.\d+)?`)

func isAgyVersionUnsupported(verOut string) bool {
	m := agyVersionRe.FindStringSubmatch(verOut)
	if len(m) < 3 {
		return false
	}
	major, err1 := strconv.Atoi(m[1])
	minor, err2 := strconv.Atoi(m[2])
	if err1 != nil || err2 != nil {
		return false
	}
	return major < 1 || (major == 1 && minor < 6)
}

func (f *agyForwarder) preflight(parent context.Context) error {
	ctx, cancel := context.WithTimeout(parent, agyPreflightTimeout)
	defer cancel()

	// 1. Verify binary availability and minimum version (>= 1.6.0 for --no-server).
	verOut, _, err := f.runPreflightCmd(parent, ctx, "--version")
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		return &agyTurnError{Code: agyCodeUnavailable}
	}
	if strings.TrimSpace(verOut) == "" {
		return &agyTurnError{Code: agyCodeUnavailable}
	}
	if isAgyVersionUnsupported(verOut) {
		return &agyTurnError{Code: agyCodeIncompatible}
	}

	// 2. Verify login state via `agy login --status`.
	loginOut, loginErr, err := f.runPreflightCmd(parent, ctx, "login", "--status")
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		if isAgyIncompatibleMessage(loginErr + "\n" + loginOut) {
			return &agyTurnError{Code: agyCodeIncompatible}
		}
		var exitErr *exec.ExitError
		if errors.Is(err, exec.ErrNotFound) || (errors.As(err, &exitErr) && exitErr.ExitCode() == 127) {
			return &agyTurnError{Code: agyCodeUnavailable}
		}
		return &agyTurnError{Code: agyCodeAuthRequired}
	}
	return nil
}

func (f *agyForwarder) beginTurn(parent context.Context) (context.Context, func(), error) {
	f.mu.Lock()
	if f.life.Err() != nil {
		f.mu.Unlock()
		return nil, nil, context.Canceled
	}
	f.active.Add(1)
	f.mu.Unlock()
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(f.life, cancel)
	return ctx, func() {
		stop()
		cancel()
		f.active.Done()
	}, nil
}

func (f *agyForwarder) close() error {
	f.cancel()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.active.Wait()
	return nil
}

func (f *agyForwarder) sessionID(conv string) string {
	id := runnerSessions(f, conv).currentID()
	if id == "" {
		return ""
	}
	if valid, err := validateRunnerResumeSessionID(id); err != nil || valid != id {
		f.sessions.reset(conv)
		return ""
	}
	return id
}

func (f *agyForwarder) saveSessionID(conv, id string) {
	if f.sessions == nil || id == "" {
		return
	}
	key := convSessionKey(conv)
	f.sessions.mu.Lock()
	f.sessions.m[key] = id
	f.sessions.persistLocked()
	f.sessions.mu.Unlock()
}

func (f *agyForwarder) resetSession(conv string) {
	if f.sessions != nil {
		unlock, _ := f.locks.acquire(context.Background(), "conv:"+convSessionKey(conv))
		defer unlock()
		f.sessions.reset(conv)
	}
}

func (f *agyForwarder) forward(ctx context.Context, conv, text string) (string, error) {
	return f.forwardProgress(ctx, conv, text, nil)
}

func (f *agyForwarder) forwardWithAttachments(ctx context.Context, conv, text string, files []connectMediaAttachment) (string, error) {
	return f.forwardProgress(ctx, conv, text, agentProgressSink(ctx), files...)
}

func (f *agyForwarder) forwardStream(ctx context.Context, conv, text string, delta func(string)) (string, error) {
	return f.forwardStreamWithAttachments(ctx, conv, text, nil, delta)
}

func (f *agyForwarder) forwardStreamWithAttachments(ctx context.Context, conv, text string, files []connectMediaAttachment, delta func(string)) (string, error) {
	emit := agentProgressSink(ctx)
	if delta != nil {
		emit = func(p agentProgress) {
			if p.Kind == "answer" {
				delta(p.Text)
			} else if sink := agentProgressSink(ctx); sink != nil {
				sink(p)
			}
		}
	}
	return f.forwardProgress(ctx, conv, text, emit, files...)
}

func (f *agyForwarder) forwardProgress(parent context.Context, conv, text string, emit func(agentProgress), files ...connectMediaAttachment) (string, error) {
	ctx, cancelTimeout := applyTimeout(parent, f.timeout)
	defer cancelTimeout()
	ctx, finishTurn, err := f.beginTurn(ctx)
	if err != nil {
		return "", err
	}
	defer finishTurn()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if !f.yolo && len(files) > 0 {
		return "", agyAttachmentDeniedError()
	}

	key := convSessionKey(conv)
	unlockConv, err := f.locks.acquire(ctx, "conv:"+key)
	if err != nil {
		return "", err
	}
	defer unlockConv()

	turn, _ := runnerTurnFrom(ctx)
	resumeID := f.sessionID(key)
	if turn.strictID != "" && turn.strictID != resumeID {
		return "", errRunnerResumeStrictFailed
	}

	var unlockSess func()
	if resumeID != "" {
		unlockSess, err = f.locks.acquire(ctx, "session:"+resumeID)
		if err != nil {
			return "", err
		}
	}
	releaseSess := func() {
		if unlockSess != nil {
			unlockSess()
			unlockSess = nil
		}
	}
	defer releaseSess()

	reply, actualID, notFound, sawOutput, err := f.runTurnOnce(ctx, resumeID, turn.strictID, text, emit)
	// Implicit resume auto-heals once only on exact not-found with zero output;
	// reset runs before the retry so a second failure never leaves a stale ID.
	if err != nil && resumeID != "" && turn.strictID == "" && notFound && !sawOutput && ctx.Err() == nil {
		f.sessions.reset(key)
		releaseSess()
		reply, actualID, _, _, err = f.runTurnOnce(ctx, "", "", text, emit)
	}
	if err != nil {
		return "", err
	}
	if actualID != "" {
		f.saveSessionID(key, actualID)
	}
	return reply, nil
}

func (f *agyForwarder) turnArgs(resumeID, settingsPath string) []string {
	args := []string{
		"--no-server",
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--disable-slash-commands",
	}
	if resumeID != "" {
		args = append(args, "--conversation", resumeID)
	}
	if f.model != "" {
		args = append(args, "--model", f.model)
	}
	if f.effort != "" {
		args = append(args, "--effort", f.effort)
	}
	if f.yolo {
		args = append(args, "--dangerously-skip-permissions")
	} else if settingsPath != "" {
		args = append(args, "--settings", settingsPath)
	}
	return args
}

type agyStdoutLine struct {
	text    string
	tooLong bool
}

func trimAgyLineEnding(s string) string {
	s = strings.TrimSuffix(s, "\n")
	return strings.TrimSuffix(s, "\r")
}

// streamAgyStdoutLines reads newline-delimited lines up to limit bytes and
// passes each line to emit. Once a line exceeds limit bytes, emit({tooLong:
// true}) is called immediately before draining the remaining bytes of that line
// to '\n' or EOF, so pre-result oversized lines without a trailing newline
// cannot block indefinitely. Returning false from emit stops streaming.
func streamAgyStdoutLines(r *bufio.Reader, limit int, emit func(agyStdoutLine) bool) error {
	for {
		chunk, readErr := r.ReadSlice('\n')
		if readErr == nil {
			if !emit(agyStdoutLine{text: trimAgyLineEnding(string(chunk))}) {
				return nil
			}
			continue
		}
		if errors.Is(readErr, io.EOF) {
			if len(chunk) > 0 {
				emit(agyStdoutLine{text: trimAgyLineEnding(string(chunk))})
			}
			return nil
		}
		if !errors.Is(readErr, bufio.ErrBufferFull) {
			return readErr
		}

		var buf []byte
		tooLong := false
		if len(chunk) <= limit {
			buf = make([]byte, len(chunk), min(limit, len(chunk)*2))
			copy(buf, chunk)
		} else {
			tooLong = true
			if !emit(agyStdoutLine{tooLong: true}) {
				return nil
			}
		}
		for errors.Is(readErr, bufio.ErrBufferFull) {
			chunk, readErr = r.ReadSlice('\n')
			if tooLong {
				continue
			}
			if len(buf)+len(chunk) > limit {
				tooLong = true
				buf = nil
				if !emit(agyStdoutLine{tooLong: true}) {
					return nil
				}
				continue
			}
			buf = append(buf, chunk...)
		}
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return readErr
		}
		if !tooLong {
			if !emit(agyStdoutLine{text: trimAgyLineEnding(string(buf))}) {
				return nil
			}
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
	}
}

func (f *agyForwarder) runTurnOnce(ctx context.Context, resumeID, strictID, text string, emit func(agentProgress)) (reply, actualConvID string, notFound, sawOutput bool, err error) {
	tools := &agentToolProgress{emit: emit}
	defer func() { tools.finish(agentToolEndStatus(ctx, err)) }()

	settingsPath := ""
	if !f.yolo {
		settingsPath, err = writeAgyTempSettings()
		if err != nil {
			return "", "", false, false, &agyTurnError{Code: agyCodeTurnFailed}
		}
		defer os.Remove(settingsPath)
	}

	stdinPayload, _ := json.Marshal(struct {
		Event   string `json:"event"`
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}{
		Event: "user",
		Message: struct {
			Content string `json:"content"`
		}{Content: text},
	})
	stdinPayload = append(stdinPayload, '\n')

	cmd := f.command(ctx, f.turnArgs(resumeID, settingsPath)...)
	cmd.Stdin = bytes.NewReader(stdinPayload)
	pr, pw, pipeErr := agyPipe()
	if pipeErr != nil {
		return "", "", false, false, &agyTurnError{Code: agyCodeTurnFailed}
	}
	cmd.Stdout = pw
	stderrBuf := &agyBoundedBuffer{limit: agyStderrLimit}
	cmd.Stderr = stderrBuf

	if startErr := cmd.Start(); startErr != nil {
		_ = pr.Close()
		_ = pw.Close()
		if ctx.Err() != nil {
			return "", "", false, false, ctx.Err()
		}
		if errors.Is(startErr, exec.ErrNotFound) {
			return "", "", false, false, &agyTurnError{Code: agyCodeUnavailable}
		}
		return "", "", false, false, &agyTurnError{Code: agyCodeTurnFailed}
	}
	_ = pw.Close()

	readDone := make(chan struct{})
	discardStdout := make(chan struct{})
	readerDone := make(chan struct{})
	lines := make(chan agyStdoutLine, 64)
	var readErr error
	go func() {
		defer close(readerDone)
		defer close(lines)
		reader := bufio.NewReaderSize(pr, 64*1024)
		discarding := false
		err := streamAgyStdoutLines(reader, agyMaxStdoutLineBytes, func(msg agyStdoutLine) bool {
			select {
			case <-discardStdout:
				discarding = true
				return false
			case <-readDone:
				return false
			default:
			}
			select {
			case lines <- msg:
				return true
			case <-discardStdout:
				discarding = true
				return false
			case <-readDone:
				return false
			}
		})
		if discarding {
			_, _ = io.Copy(io.Discard, reader)
			return
		}
		if err != nil {
			readErr = err
		}
	}()

	parser := newAgyStreamParser(resumeID, !f.yolo, emit, tools)
	eof := false
	preResultTooLong := false
	var drainTimer *time.Timer
	var drainC <-chan time.Time
	defer func() {
		if drainTimer != nil {
			drainTimer.Stop()
		}
	}()

readLoop:
	for {
		select {
		case msg, ok := <-lines:
			if !ok {
				eof = true
				break readLoop
			}
			if msg.tooLong {
				if !parser.sawResult {
					preResultTooLong = true
					break readLoop
				}
				// Ignore oversized trailing lines after the authoritative result so
				// stdout drains cleanly to EOF or drainTimer without hiding exit codes.
				continue
			}
			if parser.handleLine(msg.text) && drainTimer == nil {
				drainTimer = time.NewTimer(agyResultDrainGrace)
				drainC = drainTimer.C
			}
		case <-drainC:
			break readLoop
		case <-ctx.Done():
			_ = cmd.Process.Kill()
			break readLoop
		}
	}

	closeReadOnce := sync.OnceFunc(func() {
		close(readDone)
		_ = pr.Close()
	})
	if parser.sawResult && ctx.Err() == nil && !preResultTooLong {
		// Switch the reader goroutine to background discard instead of closing pr
		// before cmd.Wait, avoiding a spurious SIGPIPE on a normally exiting child.
		close(discardStdout)
	} else {
		closeReadOnce()
		if preResultTooLong || (!parser.sawResult && eof) {
			<-readerDone
			if preResultTooLong || readErr != nil {
				_ = cmd.Process.Kill()
			}
		}
	}

	// After a terminal result, always wait boundedly for natural exit and kill
	// only if the child hangs; never waive a real non-zero exit that occurred on its own.
	var waitErr error
	killedAfterResult := false
	if parser.sawResult && ctx.Err() == nil && !preResultTooLong {
		waitCh := make(chan error, 1)
		go func() {
			waitCh <- cmd.Wait()
		}()
		exitTimer := time.NewTimer(agyResultExitGrace)
		defer exitTimer.Stop()
		select {
		case waitErr = <-waitCh:
		case <-exitTimer.C:
			killedAfterResult = cmd.Process.Kill() == nil
			waitErr = <-waitCh
		}
	} else {
		waitErr = cmd.Wait()
	}
	closeReadOnce()
	<-readerDone

	sawOutput = parser.sawOutput
	if ctx.Err() != nil {
		return "", "", false, sawOutput, ctx.Err()
	}
	if preResultTooLong || (!parser.sawResult && readErr != nil) {
		return "", "", false, sawOutput, &agyTurnError{Code: agyCodeTurnFailed}
	}
	// Session ID drift overrides any parsed result to prevent cross-session leakage.
	if parser.drifted {
		if strictID != "" {
			return "", "", false, sawOutput, errRunnerResumeStrictFailed
		}
		return "", "", false, sawOutput, &agyTurnError{Code: agyCodeTurnFailed}
	}

	checkNotFound := func(raw string) (bool, error) {
		if resumeID == "" || !isAgyConversationNotFound(raw, resumeID) {
			return false, nil
		}
		if strictID != "" {
			return true, errRunnerResumeStrictFailed
		}
		return true, &agyTurnError{Code: agyCodeTurnFailed}
	}

	if !parser.sawResult {
		rawErr := strings.TrimSpace(stderrBuf.String())
		if waitErr != nil {
			var exitErr *exec.ExitError
			if errors.As(waitErr, &exitErr) && exitErr.ExitCode() == 127 {
				return "", "", false, sawOutput, &agyTurnError{Code: agyCodeUnavailable}
			}
		}
		if strictID != "" {
			if nf, nfErr := checkNotFound(rawErr); nf {
				return "", "", true, sawOutput, nfErr
			}
		}
		if parser.deniedBlocked {
			return "", "", false, sawOutput, agyPermissionDeniedError(parser.deniedActions)
		}
		if nf, nfErr := checkNotFound(rawErr); nf {
			return "", "", true, sawOutput, nfErr
		}
		return "", "", false, sawOutput, classifyAgyResultError(rawErr)
	}

	res := parser.result
	status := strings.ToUpper(strings.TrimSpace(res.Status))
	hasDenied := parser.deniedBlocked || (!f.yolo && len(res.DeniedActions) > 0)
	if status == "SUCCESS" && waitErr != nil {
		if killedAfterResult || (errors.Is(waitErr, exec.ErrWaitDelay) && cmd.ProcessState != nil && cmd.ProcessState.Success()) {
			waitErr = nil
		}
	}

	// Non-SUCCESS priority: strict not-found -> permission denial (blocks
	// implicit retry even if error text also mentions not-found) -> implicit
	// not-found -> explicit status / classified error.
	if status != "SUCCESS" {
		errText := strings.TrimSpace(res.Error)
		if errText == "" {
			errText = strings.TrimSpace(stderrBuf.String())
		}
		if strictID != "" {
			if nf, nfErr := checkNotFound(errText); nf {
				return "", "", true, sawOutput, nfErr
			}
		}
		if hasDenied {
			return "", "", false, sawOutput, agyPermissionDeniedError(append(parser.deniedActions, res.DeniedActions...))
		}
		if nf, nfErr := checkNotFound(errText); nf {
			return "", "", true, sawOutput, nfErr
		}
		switch status {
		case "CANCELED", "INTERRUPTED":
			return "", "", false, sawOutput, &agyTurnError{Code: agyCodeTurnInterrupted}
		case "WAITING":
			return "", "", false, sawOutput, &agyTurnError{Code: agyCodeNeedsInput}
		default:
			return "", "", false, sawOutput, classifyAgyResultError(errText)
		}
	}

	if waitErr != nil {
		return "", "", false, sawOutput, classifyAgyResultError(strings.TrimSpace(stderrBuf.String()))
	}

	candidateID := strings.TrimSpace(parser.resultConvID)
	if candidateID == "" {
		candidateID = strings.TrimSpace(parser.initConvID)
	}
	validID, validErr := validateRunnerResumeSessionID(candidateID)
	if validErr != nil || validID != candidateID {
		validID = ""
	}
	if strictID != "" && validID != strictID {
		return "", "", false, sawOutput, errRunnerResumeStrictFailed
	}

	if hasDenied {
		return "", "", false, sawOutput, agyPermissionDeniedError(append(parser.deniedActions, res.DeniedActions...))
	}

	finalReply := strings.TrimSpace(res.Response)
	if finalReply == "" {
		finalReply = strings.TrimSpace(parser.acc.String())
	}
	if finalReply == "" {
		finalReply = "（本地 agent 无文本输出）"
	}
	return finalReply, validID, false, sawOutput, nil
}
