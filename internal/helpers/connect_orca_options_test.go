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
	"os"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func runOrcaConnect(args ...string) (string, error) {
	root := newDevAppTestRoot(&captureRunner{})
	if args[0] == "dingtalk-tag" {
		root.AddCommand(deapHandler{}.Command(&captureRunner{}))
	}
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	err := corecmd.ExecuteForTest(root)
	return out.String(), err
}

func TestCrossPlatformCoverageOrcaConnectOverrides(t *testing.T) {
	clearChannelEnv(t)
	o := newFakeOrca(t, "")
	t.Setenv("PATH", o.dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("DWS_AGENT_WORKDIR", "")
	t.Setenv(orcaAgentEnv, "")
	t.Setenv(orcaTerminalEnv, "")
	for _, product := range []string{"dev", "dingtalk-tag"} {
		for _, mode := range []string{"chat", "bot"} {
			for _, stage := range []string{"preview", "connect"} {
				t.Run(product+"/"+mode+"/"+stage, func(t *testing.T) {
					args := []string{product, "connect", "--channel", "orca", "--yes"}
					if product == "dev" {
						args = append(args, "--robot-client-id", "id", "--robot-client-secret", "fixture")
					} else {
						args = append(args, "--agent-uuid", "agent-1")
					}
					if stage == "preview" {
						args = append(args, "--dry-run")
					}
					if mode == "chat" {
						t.Setenv(orcaBotEnv, "")
						args = append(args, "--agent-workdir", o.dir)
					} else {
						t.Setenv(orcaBotEnv, "bot")
					}
					checkOrcaConnect(t, args, product, mode, stage)
				})
			}
		}
	}
}

func checkOrcaConnect(t *testing.T, args []string, product, mode, stage string) {
	t.Helper()
	setupSuccessfulConnectSeams(t)
	caller := newSuccessfulConnectCaller(successfulAuthResponse(), `{"result":[{"userId":"supervisor-user","openDingTalkId":"operator"}]}`)
	InitDepsForTest(t, caller)
	adapter := &employeeSelfScopeCaptureAdapter{}
	testseam.Swap(t, &digitalEmployeeResolveAdapter, func(string) (digitalEmployeeAdapter, error) { return adapter, nil })
	stream := false
	testseam.Swap(t, &devAppRunStreamConnector, func(_ context.Context, _, _, _ string, fwd forwarder, _ *aiCardClient, _ *connectExtras) error {
		f, ok := fwd.(*orcaForwarder)
		if !ok || (f.bot != "") != (mode == "bot") {
			t.Fatalf("unexpected connector: %T", fwd)
		}
		stream = true
		return nil
	})
	for _, tc := range []struct{ key, value, hint string }{
		{"--agent-permission-mode", "ask", "本机 Orca"},
		{"--agent-approval-mode", "ask", "本机 Orca"},
		{"--agent-approval-mode", "yolo", "本机 Orca"},
		{"--yolo", "true", "本机 Orca"},
		{"--yolo", "false", "本机 Orca"},
		{"DWS_AGENT_PERMISSION_MODE", "bypass", "本机 Orca"},
		{"DWS_AGENT_APPROVAL_MODE", "ask", "本机 Orca"},
		{"--agent-cmd", "echo", "--agent-cmd"},
		{"DWS_AGENT_CMD", "echo", "DWS_AGENT_CMD"},
	} {
		t.Run(tc.key+"="+tc.value, func(t *testing.T) {
			input := args
			if strings.HasPrefix(tc.key, "--") {
				input = append(input, tc.key+"="+tc.value)
			} else {
				t.Setenv(tc.key, tc.value)
			}
			_, err := runOrcaConnect(input...)
			if err == nil || apperrors.ExitCode(err) != apperrors.ExitCodeValidation || !strings.Contains(err.Error(), tc.hint) {
				t.Fatalf("wrong validation error: %v", err)
			}
			if stream || len(caller.calls) != 0 || os.Getenv("DWS_AGENT_CMD") != "" && tc.key != "DWS_AGENT_CMD" {
				t.Fatal("rejected options caused a side effect")
			}
		})
	}
	out, err := runOrcaConnect(args...)
	if err != nil || strings.Contains(out, `"yolo"`) {
		t.Fatalf("default options: %v, %s", err, out)
	}
	if stage == "preview" {
		if stream || len(caller.calls) != 0 || !strings.Contains(out, "orca") {
			t.Fatalf("invalid preview: %s", out)
		}
	} else if product == "dev" {
		if !stream {
			t.Fatal("connector not started")
		}
	} else if adapter.config.Binding.Channel != "orca" || (adapter.config.Options.OrcaBot != "") != (mode == "bot") || adapter.config.Options.Yolo {
		t.Fatal("wrong employee adapter options")
	}
}

func TestCrossPlatformCoverageOrcaDevPreviewValidation(t *testing.T) {
	clearChannelEnv(t)
	t.Setenv("DWS_AGENT_WORKDIR", "")
	t.Setenv(orcaTerminalEnv, "")
	for _, credentials := range [][]string{{"--unified-app-id", "app"}, {"--robot-client-id", "id", "--robot-client-secret", "fixture"}} {
		args := append([]string{"dev", "connect", "--channel", "orca", "--dry-run"}, credentials...)
		t.Setenv(orcaBotEnv, "")
		t.Setenv(orcaAgentEnv, "--invalid")
		if _, err := runOrcaConnect(args...); err == nil || !strings.Contains(err.Error(), "--agent-workdir") {
			t.Fatalf("workdir: %v", err)
		}
		if _, err := runOrcaConnect(append(args, "--agent-workdir", t.TempDir())...); err == nil || !strings.Contains(err.Error(), orcaAgentEnv) {
			t.Fatalf("agent: %v", err)
		}
		t.Setenv(orcaBotEnv, "bot")
		if _, err := runOrcaConnect(args...); err != nil {
			t.Fatalf("Bot without workdir: %v", err)
		}
	}
}

func TestCrossPlatformCoverageOrcaFactoryRejectsCommand(t *testing.T) {
	for _, opts := range []connectAgentOptions{{WorkDir: t.TempDir()}, {OrcaBot: "bot"}} {
		for _, env := range []string{"", "echo"} {
			t.Setenv("DWS_AGENT_CMD", env)
			opts.Command = ""
			if env == "" {
				opts.Command = "echo"
			}
			if f, err := newLocalAgentForwarder("orca", "test", opts); f != nil || err == nil || !strings.Contains(err.Error(), "--agent-cmd") {
				t.Fatalf("custom command accepted: %T %v", f, err)
			}
		}
	}
}
