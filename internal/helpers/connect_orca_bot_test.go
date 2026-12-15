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
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

const fakeOrcaBotScript = `#!/bin/sh
d="$ORCA_FAKE_DIR"
printf '%s\n' "$*" >> "$d/log"
if [ -n "$DWS_CLIENT_SECRET$DWS_ACCESS_TOKEN" ]; then
  echo 'unexpected credentials' >> "$d/log"
  exit 1
fi
case "$1 $2" in
"worktree ps")
  if [ -f "$d/worktree_ps.json" ]; then
    cat "$d/worktree_ps.json"
    if [ -f "$d/worktree_ps_fail" ]; then exit 1; fi
  else
    echo '{"ok":true,"result":{"worktrees":[
      {"hostId":"ssh:remote","address":{"environment":"local","worktree":"id:remote"}},
      {"hostId":"local","isArchived":true,"address":{"environment":"local","worktree":"id:archived"}},
      {"hostId":"local","address":{"environment":"local","worktree":"folder:workspace"}}
    ]}}'
  fi;;
"terminal list")
  if [ -f "$d/handle" ]; then
    printf '{"ok":true,"result":{"terminals":[{"handle":"%s","title":"%s","connected":true}]}}\n' "$(cat "$d/handle")" "$(cat "$d/title")"
  else
    echo '{"ok":true,"result":{"terminals":[]}}'
  fi;;
"terminal create")
  test "$3" = --worktree && test "$5" = --title && test "$7" = --environment || exit 1
  if [ -f "$d/create_error.json" ]; then
    cat "$d/create_error.json"
    exit 1
  fi
  if [ -f "$d/reject_selectors" ]; then
    while IFS='|' read -r sel errjson; do
      if [ "$4" = "$sel" ]; then
        if [ -n "$errjson" ]; then
          printf '%s\n' "$errjson"
        else
          echo '{"ok":false,"error":{"code":"selector_not_found","message":"selector_not_found"}}'
        fi
        exit 1
      fi
    done < "$d/reject_selectors"
  fi
  printf '%s' "$6" > "$d/title"
  printf '%s' term_created > "$d/handle"
  echo '{"ok":true,"result":{"terminal":{"handle":"term_created"}}}';;
"terminal show")
  if [ "$4" = term_test ] || { [ -f "$d/handle" ] && [ "$4" = "$(cat "$d/handle")" ]; }; then
    printf '{"ok":true,"result":{"terminal":{"handle":"%s","connected":true,"agentIdentity":null}}}\n' "$4"
  else
    echo '{"ok":false,"error":{"code":"terminal_handle_stale","message":"private backend details"}}'
    exit 1
  fi;;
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
	clearChannelEnv(t)
	t.Setenv("DWS_ORCA_AGENT", "")
	t.Setenv("DWS_ORCA_BOT", "")
	t.Setenv("DWS_ORCA_TERMINAL", "")
	o := newFakeOrca(t, mode)
	if err := os.WriteFile(o.bin, []byte(fakeOrcaBotScript), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", o.dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return o
}

func TestCrossPlatformCoverageOrcaBotConnectSelection(t *testing.T) {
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
	if _, err := newOrcaForwarder("orca", nil, 0, connectAgentOptions{OrcaBot: "bot", OrcaTerminal: "--invalid"}, ""); err == nil {
		t.Fatal("accepted an invalid terminal override")
	}
	if _, err := digitalEmployeeOptions(cmd); err == nil {
		t.Fatal("unset bot should restore chat mode's workdir requirement")
	}
}

func TestCrossPlatformCoverageOrcaBotReplyAndPersistedChat(t *testing.T) {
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
		o.count("agent ") != 0 || o.count("terminal create ") != 0 || o.count("terminal list ") != 0 {
		t.Fatal(log)
	}
}

func TestCrossPlatformCoverageOrcaBotManagedMailbox(t *testing.T) {
	for _, entry := range []string{"employee", "dev"} {
		t.Run(entry, func(t *testing.T) {
			o := fakeOrcaBot(t, "")
			t.Setenv(orcaBotEnv, "Example Bot")
			t.Setenv(orcaTerminalEnv, "")
			t.Setenv("DWS_AGENT_CMD", "")
			t.Setenv("DWS_AGENT_WORKDIR", "")
			t.Setenv("DWS_CLIENT_SECRET", "secret")
			t.Setenv("DWS_ACCESS_TOKEN", "token")

			var opts connectAgentOptions
			var err error
			selector := "folder:workspace"
			if entry == "employee" {
				cmd := newDeapConnectCommand()
				if err := cmd.Flags().Set("channel", "orca"); err != nil {
					t.Fatal(err)
				}
				opts, err = digitalEmployeeOptions(cmd)
				// Exercise the background adapter's serialized options.
				if err == nil {
					config, marshalErr := json.Marshal(digitalEmployeeAdapterConfig{Options: opts})
					if marshalErr != nil {
						t.Fatal(marshalErr)
					}
					var restored digitalEmployeeAdapterConfig
					err = json.Unmarshal(config, &restored)
					opts = restored.Options
				}
			} else {
				cmd := newDevAppRobotConnectCommand(nil)
				if err := cmd.Flags().Set("agent-workdir", o.dir); err != nil {
					t.Fatal(err)
				}
				opts, err = connectAgentOptionsFromCommand(cmd)
				selector = "path:" + o.dir
			}
			if err != nil {
				t.Fatal(err)
			}
			opts.Memory = false
			newForwarder := func() forwarder {
				t.Helper()
				f, err := forwarderForChannel("orca", "test-mailbox", opts)
				if err != nil {
					t.Fatal(err)
				}
				return f
			}
			turn := func(f forwarder, handle string) {
				t.Helper()
				sends := o.count("orchestration send ")
				got, err := f.forward(context.Background(), "conv", "question")
				lines := strings.Split(strings.TrimSpace(o.log()), "\n")
				if err != nil || got != "bot reply" || o.count("orchestration send ") != sends+1 ||
					!strings.Contains(lines[len(lines)-2], "--from "+handle+" ") ||
					!strings.Contains(lines[len(lines)-1], "--terminal "+handle+" ") {
					t.Fatalf("reply=%q err=%v\n%s", got, err, o.log())
				}
			}
			f := newForwarder()
			if log := o.log(); log != "" {
				t.Fatal(log)
			}
			if entry == "employee" {
				if err := prepareEmployeeForwarder(context.Background(), f); err != nil {
					t.Fatal(err)
				}
				if o.count("terminal create ") != 1 || o.count("orchestration send ") != 0 {
					t.Fatal(o.log())
				}
			}
			turn(f, "term_created")
			turn(f, "term_created")
			turn(newForwarder(), "term_created")
			if o.count("terminal list ") != 1 || o.count("terminal create ") != 1 ||
				!strings.Contains(o.log(), "terminal create --worktree "+selector+" --title dws-orca-bot-") {
				t.Fatal(o.log())
			}

			// Orca restarted and reminted the same titled terminal's handle.
			handleFile := filepath.Join(o.dir, "handle")
			if err := os.WriteFile(handleFile, []byte("term_reminted"), 0o600); err != nil {
				t.Fatal(err)
			}
			turn(newForwarder(), "term_reminted")
			if o.count("terminal list ") != 2 || o.count("terminal create ") != 1 {
				t.Fatal(o.log())
			}
			turn(newForwarder(), "term_reminted")
			if o.count("terminal list ") != 2 {
				t.Fatal(o.log())
			}

			// The terminal was closed. Recreate it once, then persist the new handle.
			if err := os.Remove(handleFile); err != nil {
				t.Fatal(err)
			}
			turn(newForwarder(), "term_created")
			turn(newForwarder(), "term_created")
			if o.count("terminal list ") != 3 || o.count("terminal create ") != 2 ||
				o.count("terminal close ") != 0 || strings.Contains(o.log(), "unexpected credentials") {
				t.Fatal(o.log())
			}
		})
	}
}

func TestCrossPlatformCoverageOrcaBotStaleChat(t *testing.T) {
	for _, chat := range []string{"stale", "closed"} {
		t.Run(chat, func(t *testing.T) {
			o := fakeOrcaBot(t, "")
			f := o.forwarder(connectAgentOptions{OrcaBot: "bot", OrcaTerminal: "term_test", Memory: true}, 10*time.Second)
			f.sessions.set(f.sessionKey("conv"), chat)
			got, err := f.forward(context.Background(), "conv", "question")
			if err != nil || got != "bot reply" || o.count("orchestration send ") != 2 ||
				!strings.Contains(o.log(), "--chat "+chat+" ") || !strings.Contains(o.log(), "--chat new ") {
				t.Fatalf("reply=%q err=%v\n%s", got, err, o.log())
			}
		})
	}
}

func TestCrossPlatformCoverageOrcaBotUnknownTurn(t *testing.T) {
	for _, mode := range []string{"unknown", "timeout", "unreadable"} {
		t.Run(mode, func(t *testing.T) {
			o := fakeOrcaBot(t, mode)
			f := o.forwarder(connectAgentOptions{OrcaBot: "bot", OrcaTerminal: "term_test", Memory: true}, 3*time.Second)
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

func TestCrossPlatformCoverageOrcaBotMailboxWorktreeFallback(t *testing.T) {
	t.Run("unopened workdir falls back to existing regular local worktree before botHome and deleted worktree", func(t *testing.T) {
		o := fakeOrcaBot(t, "")
		unopenedDir := filepath.Clean(t.TempDir())
		openRepoDir := filepath.Clean(t.TempDir())
		openBotDir := filepath.Clean(t.TempDir())
		deletedDir := filepath.Join(filepath.Clean(t.TempDir()), "deleted-worktree")

		if err := os.WriteFile(filepath.Join(o.dir, "reject_selectors"), []byte("path:"+unopenedDir+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		worktreePS, err := json.Marshal(map[string]any{
			"ok": true,
			"result": map[string]any{
				"worktrees": []map[string]any{
					{"hostId": "ssh:remote", "isArchived": false, "path": openRepoDir, "address": map[string]any{"environment": "local", "worktree": "id:remote"}},
					{"hostId": "local", "isArchived": true, "path": openRepoDir, "address": map[string]any{"environment": "local", "worktree": "id:archived"}},
					{"hostId": "local", "isArchived": false, "path": deletedDir, "botHome": false, "address": map[string]any{"environment": "local", "worktree": "id:stale-deleted"}},
					{"hostId": "local", "isArchived": false, "path": openBotDir, "botHome": true, "address": map[string]any{"environment": "local", "worktree": "folder:bot-home"}},
					{"hostId": "local", "isArchived": false, "path": openRepoDir, "botHome": false, "address": map[string]any{"environment": "local", "worktree": "id:repo-open"}},
				},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(o.dir, "worktree_ps.json"), worktreePS, 0o600); err != nil {
			t.Fatal(err)
		}

		f := o.forwarder(connectAgentOptions{OrcaBot: "Example Bot", WorkDir: unopenedDir, Memory: false}, 5*time.Second)
		got, err := f.forward(context.Background(), "conv", "hello")
		if err != nil || got != "bot reply" {
			t.Fatalf("reply=%q err=%v\n%s", got, err, o.log())
		}
		log := o.log()
		if o.count("worktree ps ") != 1 || o.count("terminal create ") != 2 ||
			!strings.Contains(log, "terminal create --worktree path:"+unopenedDir+" ") ||
			!strings.Contains(log, "terminal create --worktree id:repo-open ") ||
			strings.Contains(log, "id:stale-deleted") || strings.Contains(log, "folder:bot-home") {
			t.Fatalf("unexpected fallback sequence:\n%s", log)
		}

		// Subsequent turn reuses cached mailbox without calling worktree ps or terminal create again.
		got, err = f.forward(context.Background(), "conv", "second")
		if err != nil || got != "bot reply" || o.count("worktree ps ") != 1 || o.count("terminal create ") != 2 {
			t.Fatalf("second turn reply=%q err=%v\n%s", got, err, o.log())
		}
	})

	t.Run("prefers existing botHome over deleted regular worktree and skips rejected candidate with effectsApplied=false", func(t *testing.T) {
		o := fakeOrcaBot(t, "")
		unopenedDir := filepath.Clean(t.TempDir())
		openBotDir := filepath.Clean(t.TempDir())
		secondBotDir := filepath.Clean(t.TempDir())
		deletedDir := filepath.Join(filepath.Clean(t.TempDir()), "deleted-worktree")

		reject := strings.Join([]string{
			"path:" + unopenedDir,
			`folder:bot-1|{"ok":false,"error":{"code":"worktree_unavailable","message":"busy","data":{"effectsApplied":false}}}`,
		}, "\n") + "\n"
		if err := os.WriteFile(filepath.Join(o.dir, "reject_selectors"), []byte(reject), 0o600); err != nil {
			t.Fatal(err)
		}
		worktreePS, err := json.Marshal(map[string]any{
			"ok": true,
			"result": map[string]any{
				"worktrees": []map[string]any{
					{"hostId": "local", "isArchived": false, "path": deletedDir, "botHome": false, "address": map[string]any{"environment": "local", "worktree": "id:stale-deleted"}},
					{"hostId": "local", "isArchived": false, "path": openBotDir, "botHome": true, "address": map[string]any{"environment": "local", "worktree": "folder:bot-1"}},
					{"hostId": "local", "isArchived": false, "path": secondBotDir, "botHome": true, "address": map[string]any{"environment": "local", "worktree": "folder:bot-2"}},
				},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(o.dir, "worktree_ps.json"), worktreePS, 0o600); err != nil {
			t.Fatal(err)
		}

		f := o.forwarder(connectAgentOptions{OrcaBot: "Example Bot", WorkDir: unopenedDir, Memory: false}, 5*time.Second)
		got, err := f.forward(context.Background(), "conv", "hello")
		if err != nil || got != "bot reply" {
			t.Fatalf("reply=%q err=%v\n%s", got, err, o.log())
		}
		log := o.log()
		if o.count("terminal create ") != 3 || !strings.Contains(log, "folder:bot-1") || !strings.Contains(log, "folder:bot-2") ||
			strings.Contains(log, "id:stale-deleted") {
			t.Fatalf("unexpected fallback attempts:\n%s", log)
		}
	})

	t.Run("fails closed without second terminal create on uncertain error", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			body string
		}{
			{name: "runtime_timeout", body: `{"ok":false,"error":{"code":"runtime_timeout","message":"timed out"}}`},
			{name: "runtime_unavailable", body: `{"ok":false,"error":{"code":"runtime_unavailable","message":"offline","data":{"effectsApplied":false}}}`},
			{name: "unparsed_output", body: `not-json`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				o := fakeOrcaBot(t, "")
				if err := os.WriteFile(filepath.Join(o.dir, "create_error.json"), []byte(tc.body), 0o600); err != nil {
					t.Fatal(err)
				}
				f := o.forwarder(connectAgentOptions{OrcaBot: "Example Bot", WorkDir: o.dir, Memory: false}, 5*time.Second)
				_, err := f.forward(context.Background(), "conv", "hello")
				requireOrcaError(t, err, orcaCodeBotRefused, false)
				if o.count("terminal create ") != 1 || o.count("worktree ps ") != 0 || o.count("orchestration send ") != 0 {
					t.Fatalf("must fail closed with 1 create and 0 fallback:\n%s", o.log())
				}
			})
		}
	})

	t.Run("reports missing workspace when unopened workdir has no local worktree fallback", func(t *testing.T) {
		o := fakeOrcaBot(t, "")
		unopenedDir := filepath.Clean(t.TempDir())
		if err := os.WriteFile(filepath.Join(o.dir, "reject_selectors"), []byte("path:"+unopenedDir+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(o.dir, "worktree_ps.json"), []byte(`{"ok":true,"result":{"worktrees":[]}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		f := o.forwarder(connectAgentOptions{OrcaBot: "Example Bot", WorkDir: unopenedDir, Memory: false}, 5*time.Second)
		_, err := f.forward(context.Background(), "conv", "hello")
		oe := requireOrcaError(t, err, orcaCodeBotRefused, false)
		if !strings.Contains(oe.Detail, "没有可用的本机工作区") || o.count("worktree ps ") != 1 || o.count("terminal create ") != 1 {
			t.Fatalf("err=%+v\n%s", oe, o.log())
		}
	})

	t.Run("caps fallback candidates, orders missing botHome last, fails closed on unknown code, and stops on canceled ctx", func(t *testing.T) {
		if orcaTerminalCreateSelectorRejected(orcaCallResult{
			parsed: true,
			env:    orcaEnvelope{OK: false, Error: &orcaCLIError{Code: "custom_error"}},
		}) {
			t.Fatal("unknown error without effectsApplied=false must not retry")
		}

		o := fakeOrcaBot(t, "")
		unopenedDir := filepath.Clean(t.TempDir())
		missingBotDir := filepath.Join(filepath.Clean(t.TempDir()), "missing-bot-home")
		worktreePS, err := json.Marshal(map[string]any{
			"ok": true,
			"result": map[string]any{
				"worktrees": []map[string]any{
					{"hostId": "local", "isArchived": false, "path": missingBotDir, "botHome": true, "address": map[string]any{"environment": "local", "worktree": "folder:missing-bot"}},
					{"hostId": "local", "isArchived": false, "address": map[string]any{"environment": "local", "worktree": "id:w1"}},
					{"hostId": "local", "isArchived": false, "address": map[string]any{"environment": "local", "worktree": "id:w2"}},
					{"hostId": "local", "isArchived": false, "address": map[string]any{"environment": "local", "worktree": "id:w3"}},
					{"hostId": "local", "isArchived": false, "address": map[string]any{"environment": "local", "worktree": "id:w4"}},
					{"hostId": "local", "isArchived": false, "address": map[string]any{"environment": "local", "worktree": "id:w5"}},
					{"hostId": "local", "isArchived": false, "address": map[string]any{"environment": "local", "worktree": "id:w6"}},
				},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(o.dir, "worktree_ps.json"), worktreePS, 0o600); err != nil {
			t.Fatal(err)
		}
		f := o.forwarder(connectAgentOptions{OrcaBot: "Example Bot", WorkDir: unopenedDir, Memory: false}, 5*time.Second)
		candidates, ok := f.botMailboxFallbackWorktrees(context.Background(), "path:"+unopenedDir)
		if !ok || len(candidates) != maxBotMailboxFallbackWorktrees || candidates[0] != "id:w1" {
			t.Fatalf("candidates=%v ok=%v", candidates, ok)
		}

		// Canceled right after preferred path rejection skips worktree ps.
		ctx1, cancel1 := context.WithCancel(context.Background())
		baseExec := orcaExecCommand
		testseam.Swap(t, &orcaExecCommand, func(c context.Context, name string, args ...string) *exec.Cmd {
			if len(args) >= 2 && args[0] == "terminal" && args[1] == "create" {
				cancel1()
			}
			return baseExec(context.Background(), name, args...)
		})
		if err := os.WriteFile(filepath.Join(o.dir, "reject_selectors"), []byte("path:"+unopenedDir+"\nid:w1\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := f.botMailbox(ctx1); err == nil {
			t.Fatal("expected error when canceled after preferred worktree rejection")
		}

		// Canceled right before trying fallback candidate stops loop immediately.
		ctx2, cancel2 := context.WithCancel(context.Background())
		testseam.Swap(t, &orcaExecCommand, func(c context.Context, name string, args ...string) *exec.Cmd {
			if len(args) >= 2 && args[0] == "worktree" && args[1] == "ps" {
				cancel2()
			}
			return baseExec(context.Background(), name, args...)
		})
		if _, err := f.botMailbox(ctx2); err == nil {
			t.Fatal("expected error when canceled before fallback create loop")
		}
	})
}
