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
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	orcaBotEnv                     = "DWS_ORCA_BOT"
	orcaTerminalEnv                = "DWS_ORCA_TERMINAL"
	orcaBotInboxLimit              = 100
	orcaCodeBotRefused             = "orca_bot_refused"
	maxBotMailboxFallbackWorktrees = 5
)

var (
	orcaTerminalPattern = regexp.MustCompile(`^term_[A-Za-z0-9_-]+$`)
	orcaBotChatPattern  = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
)

func (f *orcaForwarder) sessionKey(convID string) string {
	if f.bot == "" {
		return convID
	}
	return f.bot + "\x00" + convID
}

type orcaBotTerminal struct {
	Handle        string          `json:"handle"`
	Title         string          `json:"title"`
	PaneTitle     string          `json:"paneTitle"`
	Connected     bool            `json:"connected"`
	AgentIdentity json.RawMessage `json:"agentIdentity"`
}

func (f *orcaForwarder) showBotTerminal(ctx context.Context, handle string, managed bool) bool {
	res := f.botTerminalCall(ctx, "terminal", "show", "--terminal", handle)
	var out struct {
		Terminal orcaBotTerminal `json:"terminal"`
	}
	return res.runErr == nil && res.env.OK && json.Unmarshal(res.env.Result, &out) == nil &&
		out.Terminal.Handle == handle && (!managed || out.Terminal.Connected) &&
		(len(out.Terminal.AgentIdentity) == 0 || string(out.Terminal.AgentIdentity) == "null")
}

func (f *orcaForwarder) botTerminalCall(ctx context.Context, args ...string) orcaCallResult {
	callCtx, cancel := context.WithTimeout(ctx, orcaShortCallTimeout)
	defer cancel()
	return f.call(callCtx, append(args, "--environment", "local"))
}

func (f *orcaForwarder) botMailbox(ctx context.Context) (string, error) {
	if f.terminalOverride != "" {
		if f.showBotTerminal(ctx, f.terminalOverride, false) {
			return f.terminalOverride, nil
		}
		return "", &orcaTurnError{Code: orcaCodeBotRefused, Detail: "请在 Orca 中保持专用普通 shell 终端打开，并检查 " + orcaTerminalEnv}
	}

	// Share one mailbox across conversation queues. Each turn pins its own
	// handle for both send and inbox even if another turn later replaces it.
	f.launchMu.Lock()
	defer f.launchMu.Unlock()
	if handle := f.mailboxHandles.id(f.mailboxTitle); orcaTerminalPattern.MatchString(handle) &&
		f.showBotTerminal(ctx, handle, true) {
		return handle, nil
	}

	unavailable := &orcaTurnError{Code: orcaCodeBotRefused, Detail: "无法准备 Orca Bot 收件终端，请检查本机 Orca 和工作区"}
	list := f.botTerminalCall(ctx, "terminal", "list", "--limit", "1000")
	var listed struct {
		Terminals []orcaBotTerminal `json:"terminals"`
		Truncated bool              `json:"truncated"`
	}
	if list.runErr != nil || !list.env.OK || json.Unmarshal(list.env.Result, &listed) != nil || listed.Terminals == nil {
		return "", unavailable
	}
	for _, terminal := range listed.Terminals {
		if (terminal.Title == f.mailboxTitle || terminal.PaneTitle == f.mailboxTitle) &&
			terminal.Connected && orcaTerminalPattern.MatchString(terminal.Handle) {
			if !f.showBotTerminal(ctx, terminal.Handle, true) {
				return "", unavailable
			}
			f.mailboxHandles.set(f.mailboxTitle, terminal.Handle)
			return terminal.Handle, nil
		}
	}
	// An incomplete listing cannot establish that the mailbox is gone.
	if listed.Truncated {
		return "", unavailable
	}

	var handle string
	var triedPreferred string
	if f.workDir != "" {
		triedPreferred = "path:" + f.workDir
		var retryable bool
		handle, retryable = f.createBotMailboxOnWorktree(ctx, triedPreferred)
		if handle == "" && !retryable {
			return "", unavailable
		}
	}
	if handle == "" {
		candidates, ok := f.botMailboxFallbackWorktrees(ctx, triedPreferred)
		if !ok {
			return "", unavailable
		}
		if len(candidates) == 0 {
			return "", &orcaTurnError{Code: orcaCodeBotRefused, Detail: "Orca 中没有可用的本机工作区，请打开工作区或设置 --agent-workdir"}
		}
		for _, worktree := range candidates {
			var retryable bool
			handle, retryable = f.createBotMailboxOnWorktree(ctx, worktree)
			if handle != "" || !retryable {
				break
			}
		}
		if handle == "" {
			return "", unavailable
		}
	}
	// Persist the receipt even if the shell is still starting. The next turn
	// can verify it without creating a second mailbox.
	f.mailboxHandles.set(f.mailboxTitle, handle)
	if !f.showBotTerminal(ctx, handle, true) {
		return "", unavailable
	}
	return handle, nil
}

func (f *orcaForwarder) createBotMailboxOnWorktree(ctx context.Context, worktree string) (string, bool) {
	// Omitting --command starts Orca's default shell without an agent.
	created := f.botTerminalCall(ctx, "terminal", "create", "--worktree", worktree, "--title", f.mailboxTitle)
	var out struct {
		Terminal orcaBotTerminal `json:"terminal"`
	}
	if created.runErr == nil && created.env.OK && json.Unmarshal(created.env.Result, &out) == nil &&
		orcaTerminalPattern.MatchString(out.Terminal.Handle) {
		return out.Terminal.Handle, false
	}
	return "", orcaTerminalCreateSelectorRejected(created)
}

// orcaTerminalCreateSelectorRejected reports whether `orca terminal create`
// rejected the requested --worktree selector before creating a terminal, so
// trying another open local worktree cannot leak a duplicate mailbox terminal.
func orcaTerminalCreateSelectorRejected(res orcaCallResult) bool {
	if !res.parsed || res.env.OK {
		return false
	}
	switch res.errorCode() {
	case "selector_not_found", "worktree_not_found", "ambiguous_selector", "invalid_selector", "worktree_archived":
		return true
	case "runtime_unavailable", "runtime_timeout", "runtime_access_denied", "incompatible_runtime", "operation_unknown":
		return false
	}
	if res.env.Error != nil && len(res.env.Error.Data) > 0 {
		var data struct {
			EffectsApplied *bool `json:"effectsApplied"`
		}
		if json.Unmarshal(res.env.Error.Data, &data) == nil && data.EffectsApplied != nil && !*data.EffectsApplied {
			return true
		}
	}
	return false
}

func (f *orcaForwarder) botMailboxFallbackWorktrees(ctx context.Context, skipSelector string) ([]string, bool) {
	res := f.botTerminalCall(ctx, "worktree", "ps")
	var out struct {
		Worktrees []struct {
			HostID     string `json:"hostId"`
			IsArchived bool   `json:"isArchived"`
			Path       string `json:"path"`
			BotHome    bool   `json:"botHome"`
			Address    struct {
				Environment string `json:"environment"`
				Worktree    string `json:"worktree"`
			} `json:"address"`
		} `json:"worktrees"`
	}
	if res.runErr != nil || !res.env.OK || json.Unmarshal(res.env.Result, &out) != nil {
		return nil, false
	}
	seen := make(map[string]bool, len(out.Worktrees)+1)
	if skipSelector != "" {
		seen[skipSelector] = true
	}
	var regularReady, botHomeReady, regularMissing, botHomeMissing []string
	for _, workspace := range out.Worktrees {
		selector := strings.TrimSpace(workspace.Address.Worktree)
		if workspace.HostID != "local" || workspace.IsArchived ||
			workspace.Address.Environment != "local" || selector == "" || seen[selector] {
			continue
		}
		seen[selector] = true
		path := strings.TrimSpace(workspace.Path)
		dirReady := path == "" || isExistingDir(path)
		switch {
		case !workspace.BotHome && dirReady:
			regularReady = append(regularReady, selector)
		case workspace.BotHome && dirReady:
			botHomeReady = append(botHomeReady, selector)
		case !workspace.BotHome:
			regularMissing = append(regularMissing, selector)
		default:
			botHomeMissing = append(botHomeMissing, selector)
		}
	}
	candidates := make([]string, 0, len(regularReady)+len(botHomeReady)+len(regularMissing)+len(botHomeMissing))
	candidates = append(candidates, regularReady...)
	candidates = append(candidates, botHomeReady...)
	candidates = append(candidates, regularMissing...)
	candidates = append(candidates, botHomeMissing...)
	if len(candidates) > maxBotMailboxFallbackWorktrees {
		candidates = candidates[:maxBotMailboxFallbackWorktrees]
	}
	return candidates, true
}

func isExistingDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func (f *orcaForwarder) forwardBot(ctx context.Context, convID, text string) (string, error) {
	terminal, err := f.botMailbox(ctx)
	if err != nil {
		return "", err
	}

	key := f.sessionKey(convID)
	chat := "new"
	if f.sessions != nil {
		if id := f.sessions.id(key); orcaBotChatPattern.MatchString(id) {
			chat = id
		}
	}
	requestID, admittedChat, err := f.sendBot(ctx, terminal, chat, text)
	if chat != "new" && errors.Is(err, errOrcaSessionMissing) {
		f.resetSession(convID)
		chat = "new"
		requestID, admittedChat, err = f.sendBot(ctx, terminal, chat, text)
	}
	if errors.Is(err, errOrcaSessionMissing) {
		return "", &orcaTurnError{Code: orcaCodeBotRefused, Detail: "Orca Bot chat 不接受消息"}
	}
	if err != nil {
		return "", err
	}

	if chat == "new" && admittedChat != "" {
		chat = admittedChat
		if f.sessions != nil {
			f.rememberBotChat(key, chat)
		}
	}
	reply, session, err := f.waitBot(ctx, terminal, requestID, chat)
	if f.sessions != nil && session != "" && session != chat {
		f.rememberBotChat(key, session)
	}
	return reply, err
}

// Conversation queues serialize turns within a conversation. Different queues
// share one file, so order their snapshot writes as well.
func (f *orcaForwarder) rememberBotChat(key, chat string) {
	f.launchMu.Lock()
	defer f.launchMu.Unlock()
	f.sessions.set(key, chat)
}

func (f *orcaForwarder) sendBot(ctx context.Context, terminal, chat, text string) (string, string, error) {
	if ctx.Err() != nil {
		return "", "", &orcaTurnError{Code: orcaCodeBotRefused, Detail: "Orca Bot 发送前等待超时"}
	}
	callCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), orcaShortCallTimeout)
	defer cancel()
	args := []string{"orchestration", "send", "--to", "bot:" + f.bot, "--from", terminal,
		"--chat", chat, "--type", "question", "--subject", "DingTalk", "--body-file", "-", "--full", "--environment", "local"}
	res := f.callWithInput(callCtx, args, strings.NewReader(text))
	if res.exitCode > 0 && res.parsed && !res.env.OK {
		code := res.errorCode()
		msg := res.errorMessage()
		// The old runtime wrapped this pre-admission address error in runtime_error.
		if code == "bot_chat_not_found" ||
			(code == "runtime_error" && strings.Contains(msg, " has no chat "+chat+", so pick one that `orca bot chats")) ||
			strings.HasPrefix(msg, "Agent session "+chat+" has ended: its chat was closed. No message was sent.") {
			return "", "", errOrcaSessionMissing
		}
		var data struct {
			EffectsApplied *bool `json:"effectsApplied"`
		}
		_ = json.Unmarshal(res.env.Error.Data, &data)
		switch code {
		case "bot_not_found", "no_active_sender_terminal", "terminal_handle_stale":
			return "", "", &orcaTurnError{Code: orcaCodeBotRefused, Detail: "Orca Bot 拒绝了消息，请检查 Bot 和终端配置"}
		}
		if data.EffectsApplied != nil && !*data.EffectsApplied {
			return "", "", &orcaTurnError{Code: orcaCodeBotRefused, Detail: "Orca Bot 拒绝了消息，请检查 Bot 和终端配置"}
		}
	}
	var receipt struct {
		Message struct {
			ID string `json:"id"`
			To string `json:"to_handle"`
		} `json:"message"`
	}
	if res.runErr != nil || !res.env.OK || json.Unmarshal(res.env.Result, &receipt) != nil ||
		strings.TrimSpace(receipt.Message.ID) == "" {
		return "", "", &orcaTurnError{Code: orcaCodeResultUnknown, Submitted: true, Detail: "Orca Bot 发送结果未知，未自动重发"}
	}
	session, ok := strings.CutPrefix(receipt.Message.To, orcaSessionAddressPrefix)
	if !ok || !orcaBotChatPattern.MatchString(session) || session == "new" {
		session = ""
	}
	return receipt.Message.ID, session, nil
}

func (f *orcaForwarder) waitBot(ctx context.Context, terminal, requestID, chat string) (string, string, error) {
	poll := time.NewTicker(time.Second)
	defer poll.Stop()
	args := []string{"orchestration", "inbox", "--terminal", terminal, "--full",
		"--limit", strconv.Itoa(orcaBotInboxLimit), "--environment", "local"}
	for ctx.Err() == nil {
		callCtx, cancel := context.WithTimeout(ctx, orcaShortCallTimeout)
		res := f.call(callCtx, args)
		cancel()
		var inbox struct {
			Messages []struct {
				Type     string  `json:"type"`
				ThreadID string  `json:"thread_id"`
				From     string  `json:"from_handle"`
				Payload  string  `json:"payload"`
				Body     *string `json:"body"`
			} `json:"messages"`
		}
		if res.runErr != nil || !res.env.OK || json.Unmarshal(res.env.Result, &inbox) != nil || inbox.Messages == nil {
			break
		}
		for _, row := range inbox.Messages {
			session, ok := strings.CutPrefix(row.From, orcaSessionAddressPrefix)
			if row.Type != "status" || row.ThreadID != requestID || !ok ||
				!orcaBotChatPattern.MatchString(session) || session == "new" || (chat != "new" && chat != session) {
				continue
			}
			var payload struct {
				RequestID string                     `json:"requestId"`
				BotAnswer map[string]json.RawMessage `json:"botAnswer"`
			}
			if json.Unmarshal([]byte(row.Payload), &payload) != nil || payload.RequestID != requestID || payload.BotAnswer == nil {
				continue
			}
			if row.Body == nil {
				return "", session, &orcaTurnError{Code: orcaCodeReplyUnreadable, Submitted: true, Detail: "无法读取 Orca Bot 回复"}
			}
			reply := *row.Body
			if strings.TrimSpace(reply) == "" {
				reply = "（Orca Bot 无文本输出）"
			}
			return reply, session, nil
		}
		select {
		case <-ctx.Done():
		case <-poll.C:
		}
	}
	return "", "", &orcaTurnError{Code: orcaCodeResultUnknown, Submitted: true, Detail: "无法确认 Orca Bot 回复，未自动重发"}
}
