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
	"strings"
	"testing"
)

func TestCrossPlatformCoverageOrcaBotFailures(t *testing.T) {
	empty := orcaOK("terminal list", `{"terminals":[]}`)
	workspace := orcaOK("worktree ps", `{"worktrees":[{"hostId":"local","address":{"environment":"local","worktree":"id:w"}}]}`)
	for _, tc := range []struct {
		name  string
		steps []orcaStep
	}{
		{"bad list", []orcaStep{orcaOK("terminal list", "{}")}},
		{"disconnected", []orcaStep{orcaOK("terminal list", `{"terminals":[{"title":"mail","handle":"term_a","connected":true}]}`), orcaOK("terminal show", "{}")}},
		{"truncated", []orcaStep{orcaOK("terminal list", `{"terminals":[],"truncated":true}`)}},
		{"offline", []orcaStep{empty, orcaFailure("worktree ps", "offline")}},
		{"no workspace", []orcaStep{empty, orcaOK("worktree ps", `{"worktrees":[]}`)}},
		{"invalid handle", []orcaStep{empty, workspace, orcaOK("terminal create", `{"terminal":{"handle":"bad"}}`)}},
		{"unusable terminal", []orcaStep{empty, workspace, orcaOK("terminal create", `{"terminal":{"handle":"term_a"}}`), orcaOK("terminal show", "{}")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := scriptedOrca(t, tc.steps...)
			f.bot, f.mailboxTitle, f.mailboxHandles = "bot", "mail", newOpencodeSessions("")
			requireOrcaError(t, f.preflight(t.Context()), orcaCodeBotRefused, false)
		})
	}
	f := scriptedOrca(t, orcaOK("terminal show", "{}"))
	f.bot, f.terminalOverride = "bot", "term_test"
	if !strings.Contains(f.label(), "bot=bot") {
		t.Fatal(f.label())
	}
	_, err := f.forward(t.Context(), "dm", "q")
	requireOrcaError(t, err, orcaCodeBotRefused, false)
	_, _, err = f.sendBot(canceledCtx(), "term_test", "new", "q")
	requireOrcaError(t, err, orcaCodeBotRefused, false)
}

func TestCrossPlatformCoverageOrcaBotDelivery(t *testing.T) {
	show := orcaOK("terminal show", `{"terminal":{"handle":"term_test"}}`)
	for _, step := range []orcaStep{
		orcaFailure("orchestration send", "bot_chat_not_found"),
		orcaFailure("orchestration send", "bot_not_found"),
		{"orchestration send", `{"ok":false,"error":{"code":"denied","data":{"effectsApplied":false}}}`},
	} {
		t.Run("refused", func(t *testing.T) {
			f := scriptedOrca(t, show, step)
			f.bot, f.terminalOverride = "bot", "term_test"
			_, err := f.forward(t.Context(), "dm", "q")
			requireOrcaError(t, err, orcaCodeBotRefused, false)
		})
	}
	receipt := orcaOK("orchestration send", `{"message":{"id":"r","to_handle":"bot:test"}}`)
	f := scriptedOrca(t, show, receipt, orcaOK("orchestration inbox", `{"messages":[{"type":"status","thread_id":"r","from_handle":"orca_session_id:chat","payload":"{\"requestId\":\"r\",\"botAnswer\":{}}","body":" "}]}`),
		orcaFailure("orchestration inbox", "offline"))
	f.bot, f.terminalOverride = "bot", "term_test"
	got, err := f.forward(t.Context(), "dm", "q")
	if err != nil || got != "（Orca Bot 无文本输出）" || f.sessions.id(f.sessionKey("dm")) != "chat" {
		t.Fatal(got, err)
	}
	_, _, err = f.waitBot(t.Context(), "term_test", "r", "chat")
	requireOrcaError(t, err, orcaCodeResultUnknown, true)
}

func TestCrossPlatformCoverageOrcaOptions(t *testing.T) {
	clearChannelEnv(t)
	t.Setenv(orcaBotEnv, "bad\nbot")
	t.Setenv(orcaAgentEnv, "codex")
	t.Setenv(orcaTerminalEnv, "term_test")
	cmd := newDevAppRobotConnectCommand(nil)
	for _, tc := range []struct{ channel, want string }{{"invalid-channel", "未知渠道"}, {"orca", orcaBotEnv}} {
		if err := cmd.Flags().Set("channel", tc.channel); err != nil {
			t.Fatal(err)
		}
		if err := cmd.RunE(cmd, nil); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: %v", tc.channel, err)
		}
	}
	deap := newDeapConnectCommand()
	if err := deap.Flags().Set("channel", "codex"); err != nil {
		t.Fatal(err)
	}
	opts, err := digitalEmployeeOptions(deap)
	if err != nil || opts.OrcaBot != "" || opts.OrcaAgent != "" || opts.OrcaTerminal != "" {
		t.Fatal("leaked Orca settings", err)
	}
	agent := connectAgentOptionsPayload("orca", connectAgentOptions{})
	bot := connectAgentOptionsPayload("orca", connectAgentOptions{Memory: true, OrcaBot: "b", OrcaTerminal: "term_test"})
	if agent["memory"] != "disabled" || agent["orcaAgent"] != "(orca default)" || bot["memory"] != "per-conversation-orca-chat" || bot["orcaBot"] != "b" || bot["orcaTerminal"] != "term_test" {
		t.Fatal(agent, bot)
	}
	for _, tc := range []struct{ code, hint string }{{orcaCodeBotRefused, "Bot"}, {orcaCodeTurnFailed, "执行失败"}, {orcaCodeTurnRefused, "拒绝"}} {
		failure := employeeOrcaTurnFailure(&orcaTurnError{Code: tc.code})
		if failure.Execution != "failure" || !strings.Contains(failure.Reply, tc.hint) {
			t.Fatal(failure)
		}
	}
}
