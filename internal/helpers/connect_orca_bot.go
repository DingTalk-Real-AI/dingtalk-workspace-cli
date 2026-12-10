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
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	orcaBotEnv         = "DWS_ORCA_BOT"
	orcaTerminalEnv    = "DWS_ORCA_TERMINAL"
	orcaBotInboxLimit  = 100
	orcaCodeBotRefused = "orca_bot_refused"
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

func (f *orcaForwarder) checkBotTerminal(ctx context.Context) error {
	res := f.call(ctx, []string{"terminal", "show", "--terminal", f.terminal, "--environment", "local"})
	var out struct {
		Terminal struct {
			Handle        string          `json:"handle"`
			AgentIdentity json.RawMessage `json:"agentIdentity"`
		} `json:"terminal"`
	}
	if res.runErr != nil || !res.env.OK || json.Unmarshal(res.env.Result, &out) != nil ||
		out.Terminal.Handle != f.terminal ||
		(len(out.Terminal.AgentIdentity) > 0 && string(out.Terminal.AgentIdentity) != "null") {
		return &orcaTurnError{Code: orcaCodeBotRefused, Detail: "请在 Orca 中保持专用普通 shell 终端打开，并检查 " + orcaTerminalEnv}
	}
	return nil
}

func (f *orcaForwarder) forwardBot(ctx context.Context, convID, text string) (string, error) {
	checkCtx, cancel := context.WithTimeout(ctx, orcaShortCallTimeout)
	err := f.checkBotTerminal(checkCtx)
	cancel()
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
	requestID, admittedChat, err := f.sendBot(ctx, chat, text)
	if chat != "new" && errors.Is(err, errOrcaSessionMissing) {
		f.resetSession(convID)
		chat = "new"
		requestID, admittedChat, err = f.sendBot(ctx, chat, text)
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
	reply, session, err := f.waitBot(ctx, requestID, chat)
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

func (f *orcaForwarder) sendBot(ctx context.Context, chat, text string) (string, string, error) {
	if ctx.Err() != nil {
		return "", "", &orcaTurnError{Code: orcaCodeBotRefused, Detail: "Orca Bot 发送前等待超时"}
	}
	callCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), orcaShortCallTimeout)
	defer cancel()
	args := []string{"orchestration", "send", "--to", "bot:" + f.bot, "--from", f.terminal,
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

func (f *orcaForwarder) waitBot(ctx context.Context, requestID, chat string) (string, string, error) {
	poll := time.NewTicker(time.Second)
	defer poll.Stop()
	args := []string{"orchestration", "inbox", "--terminal", f.terminal, "--full",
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
