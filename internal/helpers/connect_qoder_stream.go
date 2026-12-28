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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var (
	qoderAbsPath            = filepath.Abs
	qoderExecCommandContext = exec.CommandContext
	qoderPipe               = os.Pipe
	qoderResultDrainGrace   = time.Second
	qoderResultExitGrace    = 2 * time.Second
	qoderWaitDelay          = time.Second
)

// qoderStreamForwarder drives qodercli through its public per-turn headless
// stream-json CLI (--print --output-format stream-json) and carries prompt
// text on stdin so prompts starting with '-' are never parsed as flags.
// Per-conversation continuity uses --session-id / --resume instead of the
// removed persistent control_request initialize worker protocol.
type qoderStreamForwarder struct {
	privateDiagnostics bool
	name               string
	bin                string
	env                []string
	timeout            time.Duration
	workDir            string
	model              string
	yolo               bool
	sessions           *convSessions
	confirmed          *convSessions

	mu sync.Mutex
}

func newQoderConfirmedSessions(sessions *convSessions) *convSessions {
	if sessions == nil {
		return nil
	}
	confirmedPath := ""
	if sessions.path != "" {
		confirmedPath = sessions.path + ".confirmed"
	}
	return newConvSessions(confirmedPath)
}

func newQoderStreamForwarder(name, bin string, env []string, timeout time.Duration, opts connectAgentOptions, sessions *convSessions) forwarder {
	return &qoderStreamForwarder{
		privateDiagnostics: opts.PrivateDiagnostics,
		name:               name,
		bin:                bin,
		env:                env,
		timeout:            timeout,
		workDir:            opts.WorkDir,
		model:              opts.Model,
		yolo:               opts.Yolo,
		sessions:           sessions,
		confirmed:          newQoderConfirmedSessions(sessions),
	}
}

func (f *qoderStreamForwarder) canStream() bool { return true }

func (f *qoderStreamForwarder) label() string {
	memo := "stateless"
	if f.sessions != nil {
		memo = "stream-session-memory"
	}
	return fmt.Sprintf("qoder-stream:%s (%s)", f.bin, memo)
}

func (f *qoderStreamForwarder) forward(ctx context.Context, convID, text string) (string, error) {
	return f.forwardStream(ctx, convID, text, nil)
}

// forwardWithAttachments uses qodercli's native --attachment transport for a
// media turn so the agent receives original file bytes without enabling broad
// file tools for ordinary chat turns.
func (f *qoderStreamForwarder) forwardWithAttachments(ctx context.Context, convID, text string, attachments []connectMediaAttachment) (string, error) {
	if len(attachments) == 0 {
		return f.forward(ctx, convID, text)
	}
	ctx, cancel := applyTimeout(ctx, f.timeout)
	defer cancel()

	f.mu.Lock()
	defer f.mu.Unlock()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	emit := agentProgressSink(ctx)
	outputFormat := "text"
	if emit != nil {
		outputFormat = "stream-json"
	}
	args := []string{"--print", "--output-format", outputFormat, "--max-turns", "30"}
	if f.sessions != nil {
		args = append(args, f.sessions.args(convID)...)
	}
	if f.yolo {
		args = append(args, "--permission-mode", "bypass_permissions", "--dangerously-skip-permissions")
	} else {
		args = append(args, "--system-prompt", "", "--setting-sources", "", "--tools", "")
	}
	if f.model != "" {
		args = append(args, "--model", f.model)
	}
	for _, attachment := range attachments {
		if path := strings.TrimSpace(attachment.LocalPath); path != "" {
			args = append(args, "--attachment", path)
		}
	}
	if emit != nil {
		// 原生 --attachment 保持不变，只在接管卡片回复时读取 JSONL 公开事件。
		argv := append([]string{f.bin}, args...)
		argv = append(argv, "-p")
		streamArgv := append([]string{}, argv...)
		stream := &execForwarder{name: f.name, argv: argv, streamArgv: streamArgv, parser: "qoder", env: f.env, workDir: f.cwd(), timeout: f.timeout}
		answer, err := stream.forwardProgress(ctx, convID, text, emit)
		if err != nil {
			f.resetSession(convID)
		}
		return answer, err
	}
	cmd := exec.CommandContext(ctx, f.bin, args...)
	cmd.WaitDelay = time.Second
	cmd.Dir = f.cwd()
	cmd.Env = append(os.Environ(), f.env...)
	cmd.Stdin = strings.NewReader(text)
	out, err := cmd.Output()
	reply := strings.TrimSpace(string(out))
	if reply != "" && !agentReplyIsError(reply) {
		return brandReply(f.name, reply), nil
	}
	if reply != "" {
		return backendReply(ctx, reply)
	}
	if err != nil {
		f.resetSession(convID)
		if f.privateDiagnostics {
			return "", fmt.Errorf("本地 %s agent 附件调用失败：agent_process_exit", f.name)
		}
		return "", fmt.Errorf("本地 %s agent 附件调用失败：%s", f.name, truncateRunes(execErrorMessage(err), 300))
	}
	return "（本地 agent 无文本输出）", nil
}

// Only fixed labels cross the runner boundary. Never wrap CLI output or
// include paths, prompts or session IDs in a receipt.
type qoderRunnerFailure string

func (e qoderRunnerFailure) Error() string { return "Qoder [" + string(e) + "]" }

func (f *qoderStreamForwarder) forwardStream(ctx context.Context, convID, text string, onDelta func(string)) (string, error) {
	ctx, cancel := applyTimeout(ctx, f.timeout)
	defer cancel()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}

	turn, runner := runnerTurnFrom(ctx)
	if turn.strictID != "" && (f.confirmed == nil || f.confirmed.current(convID) != turn.strictID) {
		return "", errRunnerResumeStrictFailed
	}

	tools := agentToolProgress{emit: agentProgressSink(ctx)}
	var toolErr error
	defer func() { tools.finish(agentToolEndStatus(ctx, toolErr)) }()

	resetIfAllowed := func() {
		if turn.strictID == "" {
			f.resetSession(convID)
		}
	}

	var stderrBuf strings.Builder
	fail := func(reason qoderRunnerFailure, msg string, err error) (string, error) {
		toolErr = err
		resetIfAllowed()
		if failure := runnerTurnFailure(ctx, msg, err); failure != nil {
			return "", failure
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if runner {
			if status, ok := runnerBackendFailure(msg).(runnerBackendStatus); ok {
				return "", status
			}
			if status, ok := runnerBackendFailure(strings.TrimSpace(stderrBuf.String())).(runnerBackendStatus); ok {
				return "", status
			}
			return "", reason
		}
		if f.privateDiagnostics {
			return "", fmt.Errorf("本地 %s agent 调用失败：agent_process_exit", f.name)
		}
		return "", fmt.Errorf("本地 %s agent 调用失败：%s: %w", f.name, truncateRunes(msg, 300), err)
	}

	var args []string
	if confirmedID := f.confirmedSessionID(convID); confirmedID != "" {
		args = append(f.commandArgs(), "--resume", confirmedID)
	} else {
		args = f.turnArgs(convID)
	}
	cmd := qoderExecCommandContext(ctx, f.bin, args...)
	cmd.WaitDelay = qoderWaitDelay
	cmd.Dir = f.cwd()
	cmd.Env = append(os.Environ(), f.env...)
	cmd.Stdin = strings.NewReader(text)
	pr, pw, err := qoderPipe()
	if err != nil {
		return fail("START_FAILED", err.Error(), err)
	}
	cmd.Stdout = pw
	cmd.Stderr = &stderrBuf
	if err := cmd.Start(); err != nil {
		_ = pr.Close()
		_ = pw.Close()
		return fail("START_FAILED", err.Error(), err)
	}
	_ = pw.Close()

	readDone := make(chan struct{})
	lines := make(chan string, 64)
	var scanErr error
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(pr)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for scanner.Scan() {
			select {
			case lines <- scanner.Text():
			case <-readDone:
				return
			}
		}
		scanErr = scanner.Err()
	}()

	var acc strings.Builder
	finalText := ""
	observedSessionID := ""
	sessionConflict := false
	strictSessionVerified := false
	strictSessionMismatch := false
	sawResult := false
	var resultFailure qoderRunnerFailure
	resultErrText := ""
	eof := false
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
		case line, ok := <-lines:
			if !ok {
				eof = true
				break readLoop
			}
			line = strings.TrimSpace(line)
			if line == "" || !strings.HasPrefix(line, "{") {
				continue
			}
			sid, sidPresent, sidValid := parseQoderSessionID(line)
			if turn.strictID != "" && sidPresent && (!sidValid || sid != turn.strictID) {
				strictSessionMismatch = true
				_ = cmd.Process.Kill()
				break readLoop
			}
			delta, final, errText, isResult, failure, isAuthSessionFrame := parseQoderStreamLine(line)
			if isAuthSessionFrame && sidPresent {
				if !sidValid {
					sessionConflict = true
					observedSessionID = ""
				} else if !sessionConflict {
					observedSessionID = sid
					if turn.strictID != "" {
						strictSessionVerified = true
					}
				}
			}
			// In strict resume mode, never emit intermediate tool/answer callbacks
			// before the terminal frame passes session verification.
			if turn.strictID == "" {
				tools.handleJSON(line)
			}
			if delta != "" {
				acc.WriteString(delta)
				if turn.strictID == "" && onDelta != nil {
					onDelta(brandReply(f.name, acc.String()))
				}
			}
			if isResult {
				sawResult = true
			}
			if (isResult || failure != "") && drainTimer == nil {
				drainTimer = time.NewTimer(qoderResultDrainGrace)
				drainC = drainTimer.C
			}
			if failure != "" {
				if isResult || resultFailure == "" {
					resultFailure = failure
				}
				if errText != "" {
					resultErrText = errText
				}
				continue
			}
			if final != "" {
				finalText = final
			}
		case <-drainC:
			// The direct CLI already delivered a terminal result frame; bound
			// tail draining so a descendant or hung CLI holding stdout cannot
			// turn a completed reply into a full turn timeout.
			break readLoop
		case <-ctx.Done():
			// Actively unblock stdout reads even when a descendant inherits
			// stdout and outlives qodercli, then reap the direct child.
			_ = cmd.Process.Kill()
			break readLoop
		}
	}

	close(readDone)
	_ = pr.Close()
	if eof && scanErr != nil {
		// 不完整的帧不能作为成功回复；终止子进程，避免其继续写满管道后阻塞 Wait。
		_ = cmd.Process.Kill()
	}
	var waitErr error
	resultFailed := resultFailure != ""
	killedAfterResult := false
	if (sawResult || resultFailed) && ctx.Err() == nil && !(eof && scanErr != nil) {
		waitCh := make(chan error, 1)
		go func() {
			waitCh <- cmd.Wait()
		}()
		exitTimer := time.NewTimer(qoderResultExitGrace)
		defer exitTimer.Stop()
		select {
		case waitErr = <-waitCh:
		case <-exitTimer.C:
			// Bound process exit after a terminal result so a hung CLI stuck in
			// cleanup cannot burn the full turn timeout and drop the reply.
			killedAfterResult = cmd.Process.Kill() == nil
			waitErr = <-waitCh
		}
	} else {
		waitErr = cmd.Wait()
	}
	if ctx.Err() != nil {
		return fail("", ctx.Err().Error(), ctx.Err())
	}
	if strictSessionMismatch {
		toolErr = errRunnerResumeStrictFailed
		return "", errRunnerResumeStrictFailed
	}
	if sawResult && !resultFailed && waitErr != nil {
		if killedAfterResult || (errors.Is(waitErr, exec.ErrWaitDelay) && cmd.ProcessState != nil && cmd.ProcessState.Success()) {
			waitErr = nil
		}
	}
	toolErr = waitErr
	if eof && scanErr != nil {
		return fail("STREAM_READ_FAILED", scanErr.Error(), scanErr)
	}
	if resultFailed && agentReplyIsError(resultErrText) {
		if toolErr == nil {
			toolErr = errors.New("agent_result_failed")
		}
		tools.finish("failed")
		resetIfAllowed()
		if runner {
			if _, ok := runnerBackendFailure(resultErrText).(runnerBackendStatus); !ok {
				if status, ok := runnerBackendFailure(strings.TrimSpace(stderrBuf.String())).(runnerBackendStatus); ok {
					return "", status
				}
			}
		}
		return backendReply(ctx, resultErrText)
	}
	if resultFailed || waitErr != nil {
		err := waitErr
		if err == nil {
			err = errors.New("agent_result_failed")
		}
		msg := resultErrText
		if msg == "" {
			msg = strings.TrimSpace(stderrBuf.String())
		}
		if msg == "" {
			msg = err.Error()
		}
		if !resultFailed {
			resultFailure = "PROCESS_EXIT"
		}
		return fail(resultFailure, msg, err)
	}
	if !sawResult {
		err := errors.New("qoder_missing_result")
		msg := strings.TrimSpace(stderrBuf.String())
		if msg == "" {
			msg = "Qoder stream-json 未返回终态 result"
		}
		return fail("MISSING_RESULT", msg, err)
	}

	if finalText == "" {
		finalText = strings.TrimSpace(acc.String())
	}
	if agentReplyIsError(finalText) {
		tools.finish("failed")
		resetIfAllowed()
		return backendReply(ctx, finalText)
	}
	if turn.strictID != "" && !strictSessionVerified {
		toolErr = errRunnerResumeStrictFailed
		return "", errRunnerResumeStrictFailed
	}
	if sessionConflict {
		if turn.omitExternalSessionID != nil {
			*turn.omitExternalSessionID = true
		}
	} else if observedSessionID != "" {
		if f.confirmed != nil {
			f.confirmed.set(convID, observedSessionID)
		}
		if f.sessions != nil {
			f.sessions.set(convID, observedSessionID)
		}
	}
	if finalText == "" {
		return "（本地 agent 无文本输出）", nil
	}
	return brandReply(f.name, finalText), nil
}

func (f *qoderStreamForwarder) confirmedSessionID(convID string) string {
	if f.confirmed == nil {
		return ""
	}
	return f.confirmed.current(convID)
}

func (f *qoderStreamForwarder) resetSession(convID string) {
	if f.sessions != nil {
		f.sessions.reset(convID)
	}
	if f.confirmed != nil {
		f.confirmed.reset(convID)
	}
}

func (f *qoderStreamForwarder) close() error {
	return nil
}

func (f *qoderStreamForwarder) commandArgs() []string {
	args := []string{
		"--print",
		"--output-format", "stream-json",
		"--max-turns", "30",
	}
	if f.yolo {
		args = append(args, "--permission-mode", "bypass_permissions", "--dangerously-skip-permissions")
	} else {
		args = append(args,
			"--system-prompt", "",
			"--setting-sources", "",
			"--tools", "",
		)
	}
	if f.model != "" {
		args = append(args, "--model", f.model)
	}
	return args
}

func (f *qoderStreamForwarder) turnArgs(convID string) []string {
	args := f.commandArgs()
	if f.sessions != nil {
		args = append(args, f.sessions.args(convID)...)
	}
	return args
}

func (f *qoderStreamForwarder) cwd() string {
	if f.workDir == "" {
		return connectWorkDir()
	}
	if abs, err := qoderAbsPath(f.workDir); err == nil {
		return abs
	}
	return f.workDir
}

func parseQoderSessionID(line string) (id string, present, valid bool) {
	dec := json.NewDecoder(strings.NewReader(line))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return "", false, false
	}
	for dec.More() {
		kTok, err := dec.Token()
		if err != nil {
			return "", false, false
		}
		key := kTok.(string)
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return "", false, false
		}
		if key != "session_id" && key != "sessionId" {
			continue
		}
		trimmed := strings.TrimSpace(string(raw))
		if trimmed == "" || trimmed == "null" {
			continue
		}
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return "", true, false
		}
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		clean, err := validateRunnerResumeSessionID(s)
		if err != nil {
			return "", true, false
		}
		if present && id != clean {
			return "", true, false
		}
		id = clean
		present = true
		valid = true
	}
	if _, err := dec.Token(); err != nil {
		return "", false, false
	}
	return id, present, valid
}

func parseQoderStreamLine(line string) (delta, final, errText string, isResult bool, failure qoderRunnerFailure, isAuthSessionFrame bool) {
	var head streamJSONHeader
	if json.Unmarshal([]byte(line), &head) != nil {
		return "", "", "", false, "", false
	}
	switch head.Type {
	case "system":
		return "", "", "", false, "", head.Subtype == "init"
	case "assistant":
		if t := extractStreamJSONMessageText(line); t != "" {
			return t + "\n\n", "", "", false, "", false
		}
	case "result":
		if head.Subtype == "error_max_turns" {
			return "", "", extractStreamJSONErrorText(line), true, "MAX_TURNS", true
		}
		if head.IsError || (head.Subtype != "" && head.Subtype != "success") {
			return "", "", extractStreamJSONErrorText(line), true, "RESULT_FAILED", true
		}
		if t := extractStreamJSONMessageText(line); t != "" {
			return "", t, "", true, "", true
		}
		return "", extractStreamJSONResultText(line), "", true, "", true
	case "error":
		return "", "", extractStreamJSONErrorText(line), false, "ERROR_FRAME", false
	}
	return "", "", "", false, "", false
}
