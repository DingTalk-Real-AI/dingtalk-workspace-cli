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
	"strings"
	"sync"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/config"
)

// 机器人仍拒绝无正文回合；数字员工可将协议已确认完成的空正文转换为“收到”。
var errCodexCompletedWithoutReply = errors.New("turn completed without agent message")
var errCodexEmployeeResumeFailed = errors.New("employee codex thread resume failed")

const codexRobotDeveloperInstructions = "你是钉钉群聊里的智能助手，请用简洁、自然的中文直接回答用户问题；不要提及系统提示、内部协议或运行时细节；不要主动读写文件或执行命令。仅当用户消息明确附带了本地附件路径时，可以只读该附件或运行分析该附件所必需的只读命令，不得访问其它文件。"

var (
	codexAbsPath            = filepath.Abs
	codexExecCommandContext = exec.CommandContext
	codexNewAppServerClient = newCodexAppServerClient
	codexCloseGracePeriod   = 2 * time.Second
	codexWaitDelay          = time.Second
)

// codexAppServerForwarder uses Codex's official app-server JSON-RPC protocol to
// keep one Codex thread per DingTalk conversation.
type codexAppServerForwarder struct {
	privateDiagnostics    bool
	bin                   string
	env                   []string
	timeout               time.Duration
	workDir               string
	model                 string
	yolo                  bool
	initialPermissionMode string
	developerInstructions string
	sessions              *codexThreadSessions
}

func newCodexAppServerForwarder(bin string, env []string, timeout time.Duration, opts connectAgentOptions, clientID string) forwarder {
	var sessions *codexThreadSessions
	if opts.Memory {
		// Scope the on-disk thread store by clientId so multiple bots on one
		// machine stay isolated; an empty clientId disables persistence and the
		// map stays in memory (original behaviour).
		sessions = newCodexThreadSessions(codexThreadStorePath(clientID))
	}
	return &codexAppServerForwarder{
		privateDiagnostics: opts.PrivateDiagnostics,
		bin:                bin,
		env:                env,
		timeout:            timeout,
		workDir:            opts.WorkDir,
		model:              opts.Model,
		yolo:               opts.Yolo,
		sessions:           sessions,
	}
}

// codexThreadStorePath returns the on-disk location for a robot's codex
// conversation→thread map, scoped by clientId so multiple bots on one machine
// stay isolated: <config dir>/connect/<clientId>/codex-threads.json. It mirrors
// the Claude-family connectSessionStorePath layout but uses a distinct filename
// so the two stores never collide. An empty clientId means "do not persist"
// (in-memory only). The clientId is sanitized with the same rule as the connect
// lock file so it is always filesystem-safe.
func codexThreadStorePath(clientID string) string {
	if clientID == "" {
		return ""
	}
	return filepath.Join(config.DefaultConfigDir(), "connect", sanitizeLockID(clientID), "codex-threads.json")
}

// resetSession drops the conversation's Codex thread so the next message starts
// a fresh one. Implements sessionResetter for the built-in /new and /clear
// commands. A no-op when per-conversation memory is disabled.
func (f *codexAppServerForwarder) resetSession(convID string) {
	if f.sessions != nil {
		f.sessions.reset(convID)
		f.sessions.reset(codexManagedConversationKey(convID))
	}
}

func (f *codexAppServerForwarder) canStream() bool { return true }

func (f *codexAppServerForwarder) label() string {
	memo := "stateless"
	if f.sessions != nil {
		memo = "thread-memory"
	}
	return fmt.Sprintf("codex-app-server:%s (%s)", f.bin, memo)
}

func (f *codexAppServerForwarder) forward(ctx context.Context, convID, text string) (string, error) {
	return f.forwardStream(ctx, convID, text, nil)
}

func (f *codexAppServerForwarder) forwardWithAttachments(ctx context.Context, convID, text string, attachments []connectMediaAttachment) (string, error) {
	return f.forwardStreamWithAttachments(ctx, convID, text, attachments, nil)
}

func (f *codexAppServerForwarder) forwardStream(ctx context.Context, convID, text string, onDelta func(string)) (string, error) {
	return f.forwardStreamWithAttachments(ctx, convID, text, nil, onDelta)
}

func (f *codexAppServerForwarder) forwardStreamWithAttachments(ctx context.Context, convID, text string, attachments []connectMediaAttachment, onDelta func(string)) (string, error) {
	return f.forwardAppServer(ctx, convID, text, attachments, onDelta)
}

func (f *codexAppServerForwarder) forwardAppServer(ctx context.Context, convID, text string, attachments []connectMediaAttachment, onDelta func(string)) (string, error) {
	ctx, cancel := applyTimeout(ctx, f.timeout)
	defer cancel()

	var state *codexThreadState
	if f.sessions != nil {
		state = f.sessions.state(convID)
		state.mu.Lock()
		defer state.mu.Unlock()
	}

	cli, err := codexNewAppServerClient(ctx, f.bin, f.env, f.cwd())
	if err != nil {
		return "", err
	}
	defer cli.close()

	if err := cli.initialize(ctx); err != nil {
		return "", err
	}

	_ = state // held only for its per-conversation turn lock (see above)
	managed := agentProgressSink(ctx) != nil
	sessionKey := convID
	if managed {
		sessionKey = codexManagedConversationKey(convID)
	}
	params := func(threadID string) map[string]any {
		p := f.threadParams(threadID)
		if managed {
			if threadID == "" {
				p["developerInstructions"] = p["developerInstructions"].(string) + "\n\n" + codexManagedReplyContext
			} else {
				// 沿用托管会话初始化说明；本轮员工策略继续由应用上下文维护。
				delete(p, "developerInstructions")
			}
		}
		return p
	}
	threadID := ""
	if f.sessions != nil {
		threadID = f.sessions.threadID(sessionKey)
	}
	turn, runner := runnerTurnFrom(ctx)
	if turn.strictID != "" && threadID != turn.strictID {
		return "", resumeWrongThread
	}
	if runner && threadID != "" {
		threadID, err = f.resumeRunnerThread(ctx, cli, threadID, turn)
		if err != nil {
			return "", err
		}
		if threadID == "" {
			f.sessions.setThreadID(sessionKey, "")
		}
	} else if threadID != "" {
		resumeParams := params(threadID)
		if f.developerInstructions != "" {
			resumeParams, err = cli.employeeResumeParams(ctx, threadID)
		}
		var resumed string
		if err == nil {
			resumed, err = cli.resumeThread(ctx, resumeParams)
		}
		if err != nil {
			if f.developerInstructions != "" {
				if codexThreadHasActiveWriter(err) || errors.Is(err, errCodexSavedPermissions) {
					reply, sharedErr := codexForwardDesktopTurn(ctx, threadID, text, attachments, onDelta, f.developerInstructions)
					if sharedErr != nil {
						return "", fmt.Errorf("%w: %w", errCodexEmployeeResumeFailed, sharedErr)
					}
					return reply, nil
				}
				// 员工恢复失败不能悄悄丢掉上下文，保留映射，等待恢复或显式 /new。
				return "", fmt.Errorf("%w: %w", errCodexEmployeeResumeFailed, err)
			}
			if !f.privateDiagnostics {
				fmt.Fprintf(os.Stderr, "[connect][codex] resume thread %s 失败，重建会话: %v\n", threadID, err)
			}
			threadID = ""
			f.sessions.setThreadID(sessionKey, "")
		} else {
			threadID = resumed
		}
	}
	if threadID == "" {
		started, err := cli.startThread(ctx, params(""))
		if err != nil {
			return "", err
		}
		threadID = started
		if f.sessions != nil {
			f.sessions.setThreadID(sessionKey, threadID)
		}
	}

	instructions := f.developerInstructions
	if managed && instructions != "" {
		// 保留公共员工策略更新，同时明确当前回合由运行时独占卡片投递。
		instructions += "\n\n" + codexManagedReplyContext
	}
	reply, err := cli.runTurnWithContext(ctx, threadID, text, attachments, onDelta, instructions)
	if err != nil {
		return "", err
	}
	return reply, nil
}

func (f *codexAppServerForwarder) cwd() string {
	if f.workDir == "" {
		return connectWorkDir()
	}
	if abs, err := codexAbsPath(f.workDir); err == nil {
		return abs
	}
	return f.workDir
}

func (f *codexAppServerForwarder) threadParams(threadID string) map[string]any {
	if f.developerInstructions != "" {
		// 恢复参数随后从 Codex 持久化设置补齐，不使用连接默认值覆盖人工设置。
		if threadID != "" {
			return map[string]any{"threadId": threadID}
		}
		params := map[string]any{"cwd": f.cwd(), "developerInstructions": f.developerInstructions, "sandbox": "workspace-write", "approvalPolicy": "on-request", "approvalsReviewer": "auto_review"}
		if f.initialPermissionMode == "legacy-ask" {
			// 升级旧 ask 保留只读初始边界；后续越界仍由主管逐条决定。
			params["sandbox"], params["approvalsReviewer"] = "read-only", "user"
		} else if f.initialPermissionMode == "ask" {
			params["approvalsReviewer"] = "user"
		} else if f.initialPermissionMode == "bypass" {
			// 兼容显式旧模式；不把旧的 workspace-write 自动升级为完全访问。
			params["approvalPolicy"] = "never"
			params["approvalsReviewer"] = "user"
		}
		if f.model != "" {
			params["model"] = f.model
		}
		return params
	}
	sandbox := "read-only"
	if f.yolo {
		sandbox = "workspace-write"
	}
	instructions := f.developerInstructions
	if instructions == "" {
		instructions = codexRobotDeveloperInstructions
	}
	params := map[string]any{
		"approvalPolicy":        "never",
		"cwd":                   f.cwd(),
		"developerInstructions": instructions,
		"sandbox":               sandbox,
	}
	if f.model != "" {
		params["model"] = f.model
	}
	if threadID != "" {
		params["threadId"] = threadID
	}
	return params
}

// codexThreadSessions maps a DingTalk conversation to its Codex thread so
// multi-turn context survives within a conversation. The convID→threadID map
// (threads, guarded by mu) is the authoritative store and is persisted to disk
// so the context also survives a connector restart — the codex equivalent of
// the Claude-family convSessions store. An empty path keeps it in memory only
// (persistence disabled), preserving the original behaviour exactly.
//
// states holds a per-conversation lock that serializes turns within one
// conversation; it carries no thread identity of its own.
type codexThreadSessions struct {
	mu      sync.Mutex
	states  map[string]*codexThreadState // per-conversation turn lock
	threads map[string]string            // convID→threadID, persisted
	path    string                       // on-disk store; empty disables persistence
}

// codexThreadState is a per-conversation turn lock. Holding it for the duration
// of a turn keeps two messages in the same conversation from interleaving their
// app-server calls; thread identity lives in codexThreadSessions.threads.
type codexThreadState struct {
	mu sync.Mutex
}

// newCodexThreadSessions builds the session map, restoring any persisted
// convID→threadID entries from path. A missing or corrupt file degrades to an
// empty map (see loadConvSessionMap) — it never panics or blocks startup. An
// empty path means in-memory only.
func newCodexThreadSessions(path string) *codexThreadSessions {
	return &codexThreadSessions{
		states:  make(map[string]*codexThreadState),
		threads: loadConvSessionMap(path),
		path:    path,
	}
}

// codexConvKey normalizes a conversation ID into a stable, non-empty map key.
func codexConvKey(convID string) string {
	key := strings.TrimSpace(convID)
	if key == "" {
		key = "_default"
	}
	return key
}

// state returns the per-conversation turn lock, minting one on first sight.
func (s *codexThreadSessions) state(convID string) *codexThreadState {
	key := codexConvKey(convID)
	s.mu.Lock()
	defer s.mu.Unlock()
	if st, ok := s.states[key]; ok {
		return st
	}
	st := &codexThreadState{}
	s.states[key] = st
	return st
}

// threadID returns the Codex thread bound to a conversation, or "" if none.
func (s *codexThreadSessions) threadID(convID string) string {
	key := codexConvKey(convID)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.threads[key]
}

// setThreadID binds a conversation to a Codex thread and persists the snapshot.
// A "" threadID forgets the binding (same as reset). Persistence is best-effort:
// a failed save only logs a warning and never blocks message handling.
func (s *codexThreadSessions) setThreadID(convID, threadID string) {
	key := codexConvKey(convID)
	s.mu.Lock()
	if threadID == "" {
		delete(s.threads, key)
	} else {
		s.threads[key] = threadID
	}
	snapshot := make(map[string]string, len(s.threads))
	for k, v := range s.threads {
		snapshot[k] = v
	}
	path := s.path
	s.mu.Unlock()
	saveConvSessionMap(path, snapshot)
}

// reset forgets a conversation's thread so the next message starts a fresh one.
// The removal is persisted so a restart does not resurrect the dropped thread.
func (s *codexThreadSessions) reset(convID string) {
	s.setThreadID(convID, "")
}

type codexAppServerClient struct {
	cmd             *exec.Cmd
	stdin           io.WriteCloser
	msgs            chan codexRPCMessage
	readErr         chan error
	done            chan struct{}
	closeOnce       sync.Once
	stderr          *lockedBuffer
	nextID          int
	approvalWG      sync.WaitGroup
	approvalReplies chan map[string]any
	approvalCancels map[int]context.CancelFunc
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type codexRPCMessage struct {
	ID     *int            `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *codexRPCError  `json:"error,omitempty"`
}

type codexRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *codexRPCError) Error() string { return e.Message }

func codexThreadHasActiveWriter(err error) bool {
	var rpc *codexRPCError
	return errors.As(err, &rpc) && rpc.Code == -32600 && strings.Contains(rpc.Message, "already has an active writer")
}

func newCodexAppServerClient(ctx context.Context, bin string, env []string, cwd string) (*codexAppServerClient, error) {
	// 连接路径会显式选择新建/恢复权限。协议不兼容时默认只读，避免配置回退造成扩权。
	cmd := codexExecCommandContext(ctx, bin, "app-server", "--stdio", "-c", `sandbox_mode="read-only"`)
	cmd.WaitDelay = codexWaitDelay
	cmd.Dir = cwd
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr := &lockedBuffer{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	cli := &codexAppServerClient{
		cmd:     cmd,
		stdin:   stdin,
		msgs:    make(chan codexRPCMessage, 64),
		readErr: make(chan error, 1),
		done:    make(chan struct{}),
		stderr:  stderr,
		nextID:  1,
	}
	go cli.readLoop(stdout)
	return cli, nil
}

func (c *codexAppServerClient) readLoop(stdout io.Reader) {
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var msg codexRPCMessage
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			c.reportReadErr(fmt.Errorf("parse app-server JSONL: %w", err))
			close(c.msgs)
			return
		}
		select {
		case c.msgs <- msg:
		case <-c.done:
			_, _ = io.Copy(io.Discard, stdout)
			return
		}
	}
	if err := scanner.Err(); err != nil {
		c.reportReadErr(err)
	} else {
		c.reportReadErr(io.EOF)
	}
	close(c.msgs)
}

func (c *codexAppServerClient) close() {
	c.closeOnce.Do(func() {
		close(c.done)
		if c.stdin != nil {
			_ = c.stdin.Close()
		}
		if c.cmd == nil || c.cmd.Process == nil {
			return
		}
		waited := make(chan struct{})
		go func() {
			_ = c.cmd.Wait()
			close(waited)
		}()
		timer := time.NewTimer(codexCloseGracePeriod)
		defer timer.Stop()
		select {
		case <-waited:
		case <-timer.C:
			_ = c.cmd.Process.Kill()
			<-waited
		}
	})
}

func (c *codexAppServerClient) reportReadErr(err error) {
	select {
	case c.readErr <- err:
	case <-c.done:
	}
}

func (c *codexAppServerClient) initialize(ctx context.Context) error {
	id := c.requestID()
	if err := c.send(map[string]any{
		"id":     id,
		"method": "initialize",
		"params": map[string]any{
			"capabilities": map[string]any{"experimentalApi": true},
			"clientInfo": map[string]any{
				"name":    "dws-devapp-robot-connect",
				"title":   "DWS DevApp Robot Connect",
				"version": "0.1.0",
			},
		},
	}); err != nil {
		return err
	}
	if _, err := c.waitResponse(ctx, id); err != nil {
		return err
	}
	return c.send(map[string]any{"method": "initialized", "params": map[string]any{}})
}

func (c *codexAppServerClient) startThread(ctx context.Context, params map[string]any) (string, error) {
	id := c.requestID()
	if err := c.send(map[string]any{"id": id, "method": "thread/start", "params": params}); err != nil {
		return "", err
	}
	return codexThreadIDFromResult(c.waitResponse(ctx, id))
}

func (c *codexAppServerClient) resumeThread(ctx context.Context, params map[string]any) (string, error) {
	id := c.requestID()
	if err := c.send(map[string]any{"id": id, "method": "thread/resume", "params": params}); err != nil {
		return "", err
	}
	result, err := c.waitResponse(ctx, id)
	if err == nil && params["approvalsReviewer"] != nil {
		err = verifyCodexResumedPermissions(result, params)
	}
	return codexThreadIDFromResult(result, err)
}

func (c *codexAppServerClient) runTurn(ctx context.Context, threadID, text string, attachments []connectMediaAttachment, onDelta func(string)) (string, error) {
	return c.runTurnWithContext(ctx, threadID, text, attachments, onDelta, "")
}

func (c *codexAppServerClient) runTurnWithContext(ctx context.Context, threadID, text string, attachments []connectMediaAttachment, onDelta func(string), instructions string) (string, error) {
	id := c.requestID()
	input := []map[string]string{{"type": "text", "text": text}}
	for _, attachment := range attachments {
		if attachment.MediaType == "image" && strings.TrimSpace(attachment.LocalPath) != "" {
			input = append(input, map[string]string{"type": "localImage", "path": attachment.LocalPath})
		}
	}
	params := map[string]any{"input": input, "threadId": threadID}
	if instructions != "" {
		// resume 不会重写已存历史中的开发者指令；通过本轮应用上下文更新员工策略，保留 thread。
		params["additionalContext"] = map[string]any{
			"dws.digital_employee_policy": map[string]string{"kind": "application", "value": instructions},
		}
	}
	if err := c.send(map[string]any{
		"id":     id,
		"method": "turn/start",
		"params": params,
	}); err != nil {
		return "", err
	}

	if codexApprovalSink(ctx) != nil {
		c.approvalReplies = make(chan map[string]any, 16)
		c.approvalCancels = map[int]context.CancelFunc{}
		defer func() {
			for _, cancel := range c.approvalCancels {
				cancel()
			}
			c.approvalWG.Wait()
		}()
	}
	activeTurn := ""
	fileChanges := map[string]json.RawMessage{}
	var acc strings.Builder
	progress := codexPublicProgress{emit: agentProgressSink(ctx)}
	for {
		msg, err := c.next(ctx)
		if err != nil {
			return "", c.withStderr("app-server stream ended before turn/completed", err)
		}
		if msg.ID != nil && msg.Method != "" {
			if msg.Method == "item/fileChange/requestApproval" {
				var p struct {
					ItemID string `json:"itemId"`
				}
				_ = json.Unmarshal(msg.Params, &p)
				msg.Params = codexApprovalWithChanges(msg.Params, fileChanges[p.ItemID])
			}
			if !c.startApproval(ctx, msg, threadID, activeTurn) {
				c.rejectServerRequest(*msg.ID, msg.Method)
			}
			continue
		}
		if msg.ID != nil && *msg.ID == id && msg.Error != nil {
			return "", fmt.Errorf("turn/start: %s", msg.Error.Message)
		}
		if msg.ID != nil && *msg.ID == id && msg.Method == "" && msg.Error == nil {
			var result struct {
				Turn struct {
					ID string `json:"id"`
				} `json:"turn"`
			}
			if json.Unmarshal(msg.Result, &result) == nil {
				activeTurn = result.Turn.ID
			}
		}
		if msg.Method == "item/started" {
			var p struct {
				ThreadID string `json:"threadId"`
				Item     struct {
					ID      string          `json:"id"`
					Type    string          `json:"type"`
					Changes json.RawMessage `json:"changes"`
				} `json:"item"`
			}
			if json.Unmarshal(msg.Params, &p) == nil && p.ThreadID == threadID && p.Item.Type == "fileChange" {
				fileChanges[p.Item.ID] = p.Item.Changes
			}
		}
		progress.handle(msg.Method, msg.Params, threadID)
		switch msg.Method {
		case "serverRequest/resolved":
			var p struct {
				RequestID int    `json:"requestId"`
				ThreadID  string `json:"threadId"`
			}
			if json.Unmarshal(msg.Params, &p) == nil && p.ThreadID == threadID {
				if cancel := c.approvalCancels[p.RequestID]; cancel != nil {
					cancel()
					delete(c.approvalCancels, p.RequestID)
				}
			}
		case "item/agentMessage/delta":
			var p struct {
				Delta    string `json:"delta"`
				ThreadID string `json:"threadId"`
			}
			if json.Unmarshal(msg.Params, &p) == nil && p.ThreadID == threadID && p.Delta != "" {
				acc.WriteString(p.Delta)
				if onDelta != nil {
					onDelta(acc.String())
				}
			}
		case "turn/completed":
			final, status, errMsg, ok := codexTurnCompletedText(msg.Params, threadID)
			if !ok {
				continue
			}
			if status == "interrupted" {
				return "", context.Canceled
			}
			if status == "failed" || errMsg != "" {
				if errMsg == "" {
					errMsg = "turn failed"
				}
				return "", fmt.Errorf("%s", errMsg)
			}
			if progress.emit != nil && status != "completed" {
				return "", fmt.Errorf("agent turn did not complete")
			}
			if final == "" {
				final = strings.TrimSpace(acc.String())
			}
			if final == "" {
				if status == "completed" {
					return "", errCodexCompletedWithoutReply
				}
				return "", fmt.Errorf("turn completion not confirmed")
			}
			return final, nil
		case "error":
			var p struct {
				ThreadID  string `json:"threadId"`
				TurnID    string `json:"turnId"`
				WillRetry bool   `json:"willRetry"`
			}
			if json.Unmarshal(msg.Params, &p) == nil {
				if p.ThreadID != "" && p.ThreadID != threadID {
					continue
				}
				if activeTurn != "" && p.TurnID != "" && p.TurnID != activeTurn {
					continue
				}
				if p.WillRetry {
					continue
				}
			}
			return "", fmt.Errorf("app-server error notification: %s", truncateRunes(string(msg.Params), 300))
		}
	}
}

func (c *codexAppServerClient) requestID() int {
	id := c.nextID
	c.nextID++
	return id
}

func (c *codexAppServerClient) send(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(c.stdin, string(b))
	return err
}

func (c *codexAppServerClient) waitResponse(ctx context.Context, id int) (json.RawMessage, error) {
	for {
		msg, err := c.next(ctx)
		if err != nil {
			return nil, c.withStderr("app-server exited before response", err)
		}
		if msg.ID != nil && msg.Method != "" {
			c.rejectServerRequest(*msg.ID, msg.Method)
			continue
		}
		if msg.ID == nil || *msg.ID != id {
			continue
		}
		if msg.Error != nil {
			return nil, msg.Error
		}
		return msg.Result, nil
	}
}

func (c *codexAppServerClient) next(ctx context.Context) (codexRPCMessage, error) {
	if err := ctx.Err(); err != nil {
		return codexRPCMessage{}, err
	}
	// The read loop reports EOF before closing msgs, so when the process
	// exits right after its last frame both channels are ready and select
	// would pick one at random — drain buffered frames (e.g. the final
	// turn/completed) before honoring a read error.
	select {
	case msg, ok := <-c.msgs:
		if !ok {
			return codexRPCMessage{}, io.EOF
		}
		return msg, nil
	default:
	}
	select {
	case msg, ok := <-c.msgs:
		if !ok {
			return codexRPCMessage{}, io.EOF
		}
		return msg, nil
	case reply := <-c.approvalReplies:
		id := reply["id"].(int)
		if cancel := c.approvalCancels[id]; cancel != nil {
			cancel()
			delete(c.approvalCancels, id)
			if err := c.send(reply); err != nil {
				return codexRPCMessage{}, err
			}
		}
		return c.next(ctx)
	case err := <-c.readErr:
		return codexRPCMessage{}, err
	case <-c.done:
		return codexRPCMessage{}, io.EOF
	case <-ctx.Done():
		return codexRPCMessage{}, ctx.Err()
	}
}

func (c *codexAppServerClient) rejectServerRequest(id int, method string) {
	_ = c.send(map[string]any{
		"id": id,
		"error": map[string]any{
			"code":    -32000,
			"message": "DWS robot connect does not support interactive Codex app-server request: " + method,
		},
	})
}

func (c *codexAppServerClient) withStderr(prefix string, err error) error {
	stderr := strings.TrimSpace(c.stderr.String())
	if stderr == "" {
		return fmt.Errorf("%s: %w", prefix, err)
	}
	return fmt.Errorf("%s: %w: %s", prefix, err, truncateRunes(stderr, 300))
}

func codexThreadIDFromResult(result json.RawMessage, err error) (string, error) {
	if err != nil {
		return "", err
	}
	var r struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if err := json.Unmarshal(result, &r); err != nil {
		return "", err
	}
	if r.Thread.ID == "" {
		return "", fmt.Errorf("app-server response missing thread.id")
	}
	return r.Thread.ID, nil
}

func codexTurnCompletedText(params json.RawMessage, wantThreadID string) (final, status, errMsg string, ok bool) {
	var p struct {
		ThreadID string `json:"threadId"`
		Turn     struct {
			Status string `json:"status"`
			Error  *struct {
				Message           string `json:"message"`
				AdditionalDetails string `json:"additionalDetails"`
			} `json:"error"`
			Items []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"items"`
		} `json:"turn"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.ThreadID != wantThreadID {
		return "", "", "", false
	}
	for i := len(p.Turn.Items) - 1; i >= 0; i-- {
		if p.Turn.Items[i].Type == "agentMessage" && strings.TrimSpace(p.Turn.Items[i].Text) != "" {
			final = strings.TrimSpace(p.Turn.Items[i].Text)
			break
		}
	}
	if p.Turn.Error != nil {
		errMsg = strings.TrimSpace(p.Turn.Error.Message)
		if p.Turn.Error.AdditionalDetails != "" {
			errMsg = strings.TrimSpace(errMsg + ": " + p.Turn.Error.AdditionalDetails)
		}
	}
	return final, p.Turn.Status, errMsg, true
}

func (c *codexAppServerClient) startApproval(ctx context.Context, msg codexRPCMessage, thread, turn string) bool {
	h := codexApprovalSink(ctx)
	if h == nil || !codexApprovalMethod(msg.Method) || turn == "" || !codexApprovalMatches(msg.Params, thread, turn) {
		return false
	}
	id := *msg.ID
	if c.approvalCancels[id] != nil {
		return true
	}
	wait, cancel := context.WithCancel(ctx)
	c.approvalCancels[id] = cancel
	c.approvalWG.Add(1)
	go func() {
		defer c.approvalWG.Done()
		allow := h(wait, msg.Method, msg.Params) && wait.Err() == nil
		reply := map[string]any{"id": id, "result": codexApprovalResult(msg.Method, msg.Params, allow)}
		select {
		case c.approvalReplies <- reply:
		case <-wait.Done():
		}
	}()
	return true
}
