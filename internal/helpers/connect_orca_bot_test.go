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
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const fakeOrcaBotScript = `#!/bin/sh
d="$ORCA_FAKE_DIR"
printf '%s\n' "$*" >> "$d/log"
if [ -n "$DWS_CLIENT_SECRET$DWS_ACCESS_TOKEN" ]; then
  echo 'unexpected credentials' >> "$d/log"
  exit 1
fi
case "$1 $2" in
"terminal show") echo '{"ok":true,"result":{"terminal":{"handle":"term_test"}}}';;
"orchestration send")
  chat="$8"
  cat > "$d/prompt"
  case "$chat" in
  stale) echo '{"ok":false,"error":{"code":"bot_chat_not_found","message":"private backend details"}}'; exit 1;;
  closed) echo '{"ok":false,"error":{"code":"session_not_live","message":"Agent session closed has ended: its chat was closed. No message was sent."}}'; exit 1;;
  esac
  if [ "$ORCA_FAKE_MODE" = unknown ]; then
    echo '{"ok":false,"error":{"code":"runtime_timeout","message":"private backend details","data":{"orchestrationRequestId":"maybe"}}}'
    exit 1
  fi
  if [ "$chat" = new ]; then chat=chat-1; fi
  printf '{"ok":true,"result":{"message":{"id":"req-1","to_handle":"orca_session_id:%s"}}}\n' "$chat";;
"orchestration inbox")
  case "$ORCA_FAKE_MODE" in
  timeout) echo '{"ok":true,"result":{"messages":[]}}';;
  unreadable) echo '{"ok":true,"result":{"messages":[{"type":"status","thread_id":"req-1","from_handle":"orca_session_id:chat-1","payload":"{\"requestId\":\"req-1\",\"botAnswer\":{}}"}]}}';;
  *) cat <<'JSON'
{"ok":true,"result":{"messages":[
  {"type":"question","thread_id":"req-1","from_handle":"orca_session_id:chat-1","payload":"{\"requestId\":\"req-1\",\"botAnswer\":{}}","body":"wrong type"},
  {"type":"status","thread_id":"old","from_handle":"orca_session_id:chat-1","payload":"{\"requestId\":\"req-1\",\"botAnswer\":{}}","body":"wrong thread"},
  {"type":"status","thread_id":"req-1","from_handle":"orca_session_id:chat-1","payload":"{\"requestId\":\"old\",\"botAnswer\":{}}","body":"wrong request"},
  {"type":"status","thread_id":"req-1","from_handle":"orca_session_id:chat-1","payload":"{\"requestId\":\"req-1\",\"botAnswer\":null}","body":"missing answer"},
  {"type":"status","thread_id":"req-1","from_handle":"term_test","payload":"{\"requestId\":\"req-1\",\"botAnswer\":{}}","body":"wrong sender type"},
  {"type":"status","thread_id":"req-1","from_handle":"orca_session_id:other","payload":"{\"requestId\":\"req-1\",\"botAnswer\":{}}","body":"wrong chat"},
  {"type":"status","thread_id":"req-1","from_handle":"orca_session_id:chat-1","payload":"{\"requestId\":\"req-1\",\"botAnswer\":{}}","body":"bot reply"}
]}}
JSON
  esac;;
*) exit 1;;
esac
`

func fakeOrcaBot(t *testing.T, mode string) *fakeOrca {
	t.Helper()
	o := newFakeOrca(t, mode)
	if err := os.WriteFile(o.bin, []byte(fakeOrcaBotScript), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", o.dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return o
}

func TestOrcaBotConnectSelection(t *testing.T) {
	t.Setenv(orcaBotEnv, " Example Bot ")
	t.Setenv(orcaTerminalEnv, " term_test ")
	t.Setenv(orcaAgentEnv, "existing-agent")
	t.Setenv("DWS_AGENT_WORKDIR", "")
	t.Setenv("DWS_AGENT_CMD", "")
	cmd := newDeapConnectCommand()
	if err := cmd.Flags().Set("channel", "orca"); err != nil {
		t.Fatal(err)
	}
	employee, err := digitalEmployeeOptions(cmd)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := json.Marshal(digitalEmployeeAdapterConfig{Options: employee})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(orcaBotEnv, "")
	t.Setenv(orcaTerminalEnv, "")
	var restored digitalEmployeeAdapterConfig
	if err := json.Unmarshal(cfg, &restored); err != nil {
		t.Fatal(err)
	}
	if opts := restored.Options; opts.OrcaBot != "Example Bot" || opts.OrcaTerminal != "term_test" || opts.WorkDir != "" {
		t.Fatalf("restored options: %+v", opts)
	}
	if _, err := newOrcaForwarder("orca", nil, 0, connectAgentOptions{OrcaBot: "bot"}, ""); err == nil {
		t.Fatal("accepted bot mode without a terminal")
	}
	if _, err := digitalEmployeeOptions(cmd); err == nil {
		t.Fatal("unset bot should restore chat mode's workdir requirement")
	}
}

func TestOrcaBotReplyAndPersistedChat(t *testing.T) {
	o := fakeOrcaBot(t, "")
	t.Setenv(orcaBotEnv, "Example Bot")
	t.Setenv(orcaTerminalEnv, "term_test")
	t.Setenv("DWS_CLIENT_SECRET", "secret")
	t.Setenv("DWS_ACCESS_TOKEN", "token")
	t.Setenv("DWS_AGENT_CMD", "")
	opts, err := connectAgentOptionsFromCommand(newDevAppRobotConnectCommand(nil))
	if err != nil {
		t.Fatal(err)
	}
	opts.Memory = true
	makeForwarder := func() forwarder {
		f, err := forwarderForChannel("orca", "test-bot-employee", opts)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	turn := func(f forwarder, text string) {
		got, err := f.forward(context.Background(), "conv", text)
		if err != nil || got != "bot reply" {
			t.Fatalf("reply=%q err=%v\n%s", got, err, o.log())
		}
	}
	turn(makeForwarder(), "-first\nline two")
	prompt, err := os.ReadFile(filepath.Join(o.dir, "prompt"))
	if err != nil || string(prompt) != "-first\nline two" {
		t.Fatalf("stdin = %q, %v", prompt, err)
	}
	f := makeForwarder().(*orcaForwarder)
	turn(f, "second")
	for _, control := range []string{"/new", "/clear"} {
		if _, err := forwardEmployeeTurn(context.Background(), f, "conv", control); err != nil {
			t.Fatal(err)
		}
		turn(f, "after reset")
	}
	log := o.log()
	if strings.Count(log, "--chat new ") != 3 || strings.Count(log, "--chat chat-1 ") != 1 ||
		!strings.Contains(log, "orchestration send --to bot:Example Bot --from term_test --chat new --type question --subject DingTalk --body-file - --full --environment local --json") ||
		!strings.Contains(log, "orchestration inbox --terminal term_test --full --limit 100 --environment local --json") ||
		o.count("agent ") != 0 {
		t.Fatal(log)
	}
}

func TestOrcaBotStaleChat(t *testing.T) {
	for _, chat := range []string{"stale", "closed"} {
		t.Run(chat, func(t *testing.T) {
			o := fakeOrcaBot(t, "")
			f := o.forwarder(connectAgentOptions{OrcaBot: "bot", OrcaTerminal: "term_test", Memory: true}, time.Second)
			f.sessions.set(f.sessionKey("conv"), chat)
			got, err := f.forward(context.Background(), "conv", "question")
			if err != nil || got != "bot reply" || o.count("orchestration send ") != 2 ||
				!strings.Contains(o.log(), "--chat "+chat+" ") || !strings.Contains(o.log(), "--chat new ") {
				t.Fatalf("reply=%q err=%v\n%s", got, err, o.log())
			}
		})
	}
}

func TestOrcaBotUnknownTurn(t *testing.T) {
	for _, mode := range []string{"unknown", "timeout", "unreadable"} {
		t.Run(mode, func(t *testing.T) {
			o := fakeOrcaBot(t, mode)
			f := o.forwarder(connectAgentOptions{OrcaBot: "bot", OrcaTerminal: "term_test", Memory: true}, 250*time.Millisecond)
			_, err := f.forward(context.Background(), "conv", "question")
			code := orcaCodeResultUnknown
			if mode == "unreadable" {
				code = orcaCodeReplyUnreadable
			}
			oe := requireOrcaError(t, err, code, true)
			if failure := employeeOrcaTurnFailure(oe); failure.Title != "任务结果待确认" {
				t.Fatalf("failure = %+v", failure)
			}
			if o.count("orchestration send ") != 1 || strings.Contains(err.Error(), "private backend details") {
				t.Fatalf("err=%v\n%s", err, o.log())
			}
			if mode == "unknown" && o.count("orchestration inbox ") != 0 {
				t.Fatal(o.log())
			}
			if mode != "unknown" && f.sessions.id(f.sessionKey("conv")) != "chat-1" {
				t.Fatal("accepted chat mapping was lost")
			}
		})
	}
}
