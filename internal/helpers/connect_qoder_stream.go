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
	"slices"
	"strings"
	"sync"
	"time"
)

var (
	qoderAbsPath            = filepath.Abs
	qoderExecCommandContext = exec.CommandContext
	qoderPipe               = os.Pipe
	qoderResultDrainGrace   = time.Second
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

	mu sync.Mutex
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
		if err != nil && f.sessions != nil {
			f.sessions.reset(convID)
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
		if f.sessions != nil {
			f.sessions.reset(convID)
		}
		if f.privateDiagnostics {
			return "", fmt.Errorf("本地 %s agent 附件调用失败：agent_process_exit", f.name)
		}
		return "", fmt.Errorf("本地 %s agent 附件调用失败：%s", f.name, truncateRunes(execErrorMessage(err), 300))
	}
	return "（本地 agent 无文本输出）", nil
}

func (f *qoderStreamForwarder) forwardStream(ctx context.Context, convID, text string, onDelta func(string)) (string, error) {
	ctx, cancel := applyTimeout(ctx, f.timeout)
	defer cancel()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	producedOutput := false
	usedResume := false

	run := func() (string, string, error) {
		tools := agentToolProgress{emit: agentProgressSink(ctx)}
		var toolErr error
		defer func() { tools.finish(agentToolEndStatus(ctx, toolErr)) }()

		args := f.turnArgs(convID)
		usedResume = slices.Contains(args, "--resume")
		cmd := qoderExecCommandContext(ctx, f.bin, args...)
		cmd.WaitDelay = time.Second
		cmd.Dir = f.cwd()
		cmd.Env = append(os.Environ(), f.env...)
		cmd.Stdin = strings.NewReader(text)
		pr, pw, err := qoderPipe()
		if err != nil {
			toolErr = err
			return "", err.Error(), err
		}
		cmd.Stdout = pw
		var stderrBuf strings.Builder
		cmd.Stderr = &stderrBuf
		if err := cmd.Start(); err != nil {
			_ = pr.Close()
			_ = pw.Close()
			toolErr = err
			return "", err.Error(), err
		}
		_ = pw.Close()

		lines := make(chan string, 64)
		var scanErr error
		go func() {
			defer close(lines)
			scanner := bufio.NewScanner(pr)
			scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
			for scanner.Scan() {
				select {
				case lines <- scanner.Text():
				case <-ctx.Done():
					return
				}
			}
			scanErr = scanner.Err()
		}()

		var acc strings.Builder
		finalText := ""
		sawResult := false
		resultFailed := false
		resultErrText := ""
		eof := false
		drainedAfterResult := false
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
				tools.handleJSON(line)
				delta, final, errText, isResult, isErr, hasActivity := parseQoderStreamLine(line)
				if hasActivity {
					producedOutput = true
				}
				if delta != "" {
					acc.WriteString(delta)
					if onDelta != nil {
						onDelta(brandReply(f.name, acc.String()))
					}
				}
				if isResult {
					sawResult = true
					if drainTimer == nil {
						drainTimer = time.NewTimer(qoderResultDrainGrace)
						drainC = drainTimer.C
					}
				}
				if isErr {
					resultFailed = true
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
				// tail draining so a descendant holding stdout cannot turn a
				// completed reply into a full turn timeout.
				drainedAfterResult = true
				_ = pr.Close()
				break readLoop
			case <-ctx.Done():
				// Actively unblock stdout reads even when a descendant inherits
				// stdout and outlives qodercli, then reap the direct child.
				_ = pr.Close()
				_ = cmd.Process.Kill()
				break readLoop
			}
		}

		_ = pr.Close()
		if eof && scanErr != nil {
			// 不完整的帧不能作为成功回复；终止子进程，避免其继续写满管道后阻塞 Wait。
			_ = cmd.Process.Kill()
		}
		waitErr := cmd.Wait()
		if drainedAfterResult && errors.Is(waitErr, exec.ErrWaitDelay) {
			waitErr = nil
		}
		toolErr = waitErr
		if ctx.Err() != nil {
			toolErr = ctx.Err()
			return "", toolErr.Error(), toolErr
		}
		if eof && scanErr != nil {
			toolErr = scanErr
			return "", scanErr.Error(), scanErr
		}
		if resultFailed && agentReplyIsError(resultErrText) {
			toolErr = waitErr
			if toolErr == nil {
				toolErr = errors.New("agent_result_failed")
			}
			tools.finish("failed")
			f.resetSession(convID)
			reply, backendErr := backendReply(ctx, resultErrText)
			return reply, "", backendErr
		}
		if resultFailed || waitErr != nil {
			err := waitErr
			if err == nil {
				err = errors.New("agent_result_failed")
			}
			toolErr = err
			msg := resultErrText
			if msg == "" {
				msg = strings.TrimSpace(stderrBuf.String())
			}
			if msg == "" {
				msg = err.Error()
			}
			return "", msg, err
		}
		if !sawResult {
			err := errors.New("qoder_missing_result")
			toolErr = err
			msg := strings.TrimSpace(stderrBuf.String())
			if msg == "" {
				msg = "Qoder stream-json 未返回终态 result"
			}
			return "", msg, err
		}

		if finalText == "" {
			finalText = strings.TrimSpace(acc.String())
		}
		if agentReplyIsError(finalText) {
			tools.finish("failed")
			f.resetSession(convID)
			reply, backendErr := backendReply(ctx, finalText)
			return reply, "", backendErr
		}
		if finalText == "" {
			return "（本地 agent 无文本输出）", "", nil
		}
		return brandReply(f.name, finalText), "", nil
	}

	reply, msg, err := run()
	if err == nil {
		return reply, nil
	}
	if failure := runnerTurnFailure(ctx, msg, err); failure != nil {
		return "", failure
	}
	if usedResume && !producedOutput && ctx.Err() == nil && f.sessions != nil && agentSessionMissingError(msg) {
		f.sessions.reset(convID)
		reply, msg, err = run()
		if err == nil {
			return reply, nil
		}
		if failure := runnerTurnFailure(ctx, msg, err); failure != nil {
			return "", failure
		}
	}
	f.resetSession(convID)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if f.privateDiagnostics {
		return "", fmt.Errorf("本地 %s agent 调用失败：agent_process_exit", f.name)
	}
	return "", fmt.Errorf("本地 %s agent 调用失败：%s: %w", f.name, truncateRunes(msg, 300), err)
}

func (f *qoderStreamForwarder) resetSession(convID string) {
	if f.sessions != nil {
		f.sessions.reset(convID)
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

func parseQoderStreamLine(line string) (delta, final, errText string, isResult, isErr, hasActivity bool) {
	var head streamJSONHeader
	if json.Unmarshal([]byte(line), &head) != nil {
		return "", "", "", false, false, false
	}
	switch head.Type {
	case "assistant":
		if t := extractStreamJSONMessageText(line); t != "" {
			return t + "\n\n", "", "", false, false, true
		}
		return "", "", "", false, false, true
	case "user", "stream_event":
		return "", "", "", false, false, true
	case "result":
		if head.IsError || (head.Subtype != "" && head.Subtype != "success") {
			return "", "", extractStreamJSONErrorText(line), true, true, false
		}
		if t := extractStreamJSONMessageText(line); t != "" {
			return "", t, "", true, false, true
		}
		return "", extractStreamJSONResultText(line), "", true, false, true
	case "error":
		return "", "", extractStreamJSONErrorText(line), false, true, false
	}
	return "", "", "", false, false, false
}
