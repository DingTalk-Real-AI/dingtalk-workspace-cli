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
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/spf13/cobra"
)

func execRunnerCommandForTest(t *testing.T, args ...string) (string, error) {
	t.Helper()
	root := &cobra.Command{Use: "dws"}
	root.PersistentFlags().Bool("dry-run", false, "dry run")
	root.PersistentFlags().Bool("mock", false, "mock")
	root.PersistentFlags().Bool("yes", false, "confirm")
	root.PersistentFlags().String("token", "", "token")
	root.PersistentFlags().StringP("format", "f", "json", "format")
	root.AddCommand((devHandler{}).Command(nil))
	var out, errBuf bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errBuf)
	root.SetArgs(append([]string{"dev", "runner"}, args...))
	err := corecmd.ExecuteForTest(root)
	return out.String(), err
}

func TestCrossPlatformCoverageRunnerOrcaOptions(t *testing.T) {
	clearChannelEnv(t)
	t.Setenv("DWS_ORCA_AGENT", "codex")
	t.Setenv("DWS_ORCA_BOT", "")
	t.Setenv("DWS_ORCA_TERMINAL", "")
	preview := func(args ...string) (string, error) {
		return execRunnerCommandForTest(t, append([]string{"connect", "--dry-run", "--channel", "orca"}, args...)...)
	}
	for _, tc := range []struct{ agent, want string }{{"", "-orca-codex"}, {"opencode2", "-orca-opencode2"}} {
		out, err := preview("--orca-agent", tc.agent)
		if err != nil || !strings.Contains(out, tc.want) {
			t.Fatalf("Orca preview = %q, %v", out, err)
		}
	}
	for _, args := range [][]string{{"--orca-agent", "bad agent"}, {"--agent-permission-mode", "ask"}, {"--yolo"}, {"--agent-cmd", "echo"}} {
		if _, err := preview(args...); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	if _, err := execRunnerCommandForTest(t, "connect", "--dry-run", "--channel", "codex", "--orca-agent", "codex"); err == nil {
		t.Fatal("accepted Orca option on a direct channel")
	}
	cmd := newRunnerConnectCommand()
	if err := cmd.Flags().Set("channel", "orca"); err != nil {
		t.Fatal(err)
	}
	if err := runRunnerConnect(cmd, nil); err == nil || !strings.Contains(err.Error(), "--profile") {
		t.Fatal("missing owner must fail before registration", err)
	}
	t.Setenv("DWS_ORCA_BOT", "other")
	if _, err := preview(); err == nil {
		t.Fatal("Runner must not accept both DWS_ORCA_AGENT and DWS_ORCA_BOT")
	}

	// A bare --channel orca must keep the old Chat binding, even without Bots.
	t.Setenv("DWS_ORCA_AGENT", "")
	t.Setenv("DWS_ORCA_BOT", "")
	t.Setenv("DWS_AGENT_MODEL", "gpt-5")
	if out, err := preview("--agent-memory=false"); err != nil || !strings.Contains(out, "-orca") || strings.Contains(out, "-orca-home") {
		t.Fatalf("ordinary Orca Chat preview = %q, %v", out, err)
	}
	t.Setenv("DWS_AGENT_MODEL", "")
	t.Setenv("DWS_ORCA_BOT", "weekly-report")
	if out, err := preview(); err != nil || !strings.Contains(out, "-orca-home") {
		t.Fatalf("DWS_ORCA_BOT preview = %q, %v", out, err)
	}
	t.Setenv("DWS_ORCA_BOT", "")
	if out, err := preview("--orca-bot", "codex-bot", "--max-concurrency", "2"); err != nil || !strings.Contains(out, "-orca-home") {
		t.Fatalf("--orca-bot preview = %q, %v", out, err)
	}
	for _, args := range [][]string{
		{"--orca-bot", "codex-bot", "--orca-agent", "codex"},
		{"--orca-bot", "codex-bot", "--agent-model", "gpt-5"},
		{"--orca-bot", "codex-bot", "--agent-memory=false"},
	} {
		if _, err := preview(args...); err == nil {
			t.Fatalf("accepted invalid Orca Bot args %v", args)
		}
	}
	if _, err := execRunnerCommandForTest(t, "connect", "--dry-run", "--channel", "codex", "--orca-bot", "codex-bot"); err == nil {
		t.Fatal("accepted --orca-bot on a direct channel")
	}
	t.Setenv(orcaTerminalEnv, "term_123")
	if _, err := preview(); err == nil {
		t.Fatal("accepted DWS_ORCA_TERMINAL in Runner mode")
	}
	t.Setenv(orcaTerminalEnv, "")
	t.Setenv(orcaBotsLocalEnableEnv, "0")
	if caps := runnerChannelCapabilities("orca"); len(caps) != 1 || caps[0] != runnerCapCancel {
		t.Fatalf("DWS_ORCA_BOTS=0 caps = %v", caps)
	}
	t.Setenv(orcaBotsLocalEnableEnv, "")

	// Live connect in default-bot mode resolves the local Bot before starting the worker.
	owner := &runnerIdentity{selector: "corp:user", corpID: "corp"}
	testseam.Swap(t, &runnerCurrentOwner, func() (*runnerIdentity, error) { return owner, nil })
	testseam.Swap(t, &runnerConfigDir, func() string { return t.TempDir() })
	o := newFakeOrca(t, "")
	if err := os.WriteFile(o.bin, []byte(fakeRunnerOrcaMultiBotScript), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", o.dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	var gotBinding runnerBinding
	testseam.Swap(t, &runnerWorkerFunc, func(_ context.Context, b runnerBinding) error {
		gotBinding = b
		return nil
	})
	testseam.Swap(t, &runnerNewBridgeClient, func() runnerBridgeClient { return &stubRunnerBridgeClient{} })

	if _, err := execRunnerCommandForTest(t, "connect", "--channel", "orca", "--orca-bot", "weekly-report", "--agent-workdir", o.dir, "--yes"); err != nil {
		t.Fatalf("connect default bot failed: %v", err)
	}
	if gotBinding.Options.OrcaBot != "weekly-report" {
		t.Fatalf("resolved bot = %q", gotBinding.Options.OrcaBot)
	}
	t.Setenv("ORCA_FAKE_MODE", "disabled")
	if _, err := execRunnerCommandForTest(t, "connect", "--channel", "orca", "--agent-workdir", o.dir, "--yes"); err != nil || gotBinding.Options.OrcaBot != "" || gotBinding.Name != defaultRunnerDisplayName("orca") {
		t.Fatalf("legacy Orca Chat binding = %q, bot = %q, err = %v", gotBinding.Name, gotBinding.Options.OrcaBot, err)
	}
	if _, err := execRunnerCommandForTest(t, "connect", "--channel", "orca", "--orca-bot", "weekly-report", "--agent-workdir", o.dir, "--yes"); err == nil {
		t.Fatal("expected resolveDefaultOrcaBot error when bots disabled")
	}
}

func TestCrossPlatformCoverageRunnerDetectAndConnectValidation(t *testing.T) {
	cfgDir := t.TempDir()
	testseam.Swap(t, &runnerCurrentOwner, func() (*runnerIdentity, error) { return &runnerIdentity{selector: "corp:user", corpID: "corp"}, nil })
	testseam.Swap(t, &runnerConfigDir, func() string { return cfgDir })
	testseam.Swap(t, &deapConnectConfigDir, func() string { return cfgDir })
	t.Setenv("DWS_AGENT_CHANNEL", "")
	t.Setenv("DWS_AGENT_CMD", "")
	t.Setenv("DWS_AGENT_PERMISSION_MODE", "")
	t.Setenv("DWS_AGENT_APPROVAL_MODE", "")
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("DINGTALK_AGENT", "")

	out, err := execRunnerCommandForTest(t, "detect", "--format", "json")
	if err != nil || !strings.Contains(out, `"detectedChannel": "claudecode"`) || !strings.Contains(out, `"codex"`) {
		t.Fatalf("unexpected detect output: (%s, %v)", out, err)
	}

	// Unsupported host signal degrades detectedChannel to empty.
	t.Setenv("DINGTALK_AGENT", "DING_DWS_CLAW")
	out, err = execRunnerCommandForTest(t, "detect", "--format", "json")
	if err != nil || !strings.Contains(out, `"detectedBy": "undetected"`) {
		t.Fatalf("unsupported host detect = (%s, %v)", out, err)
	}
	t.Setenv("DINGTALK_AGENT", "")
	t.Setenv("CLAUDECODE", "")

	// Dry-run previews: default ask, derived bindingId when --device-id is set, and auto->custom via --agent-cmd.
	preview, err := execRunnerCommandForTest(t, "connect", "--type", "dq", "--channel", "codex", "--device-id", "dev-1", "--dry-run")
	if err != nil || !strings.Contains(preview, `"permissionMode": "ask"`) || !strings.Contains(preview, `"bindingId": "lr-`) {
		t.Fatalf("unexpected dry-run preview: (%s, %v)", preview, err)
	}
	preview, err = execRunnerCommandForTest(t, "connect", "--channel", "auto", "--agent-cmd", "echo hi", "--dry-run")
	if err != nil || !strings.Contains(preview, `"channel": "custom"`) {
		t.Fatalf("auto+agent-cmd preview = (%s, %v)", preview, err)
	}

	// Permission / approval / yolo flag matrix.
	for _, tc := range []struct {
		flags []string
		env   map[string]string
		want  string
	}{
		{[]string{"--yolo"}, nil, "bypass"},
		{[]string{"--yolo=false"}, nil, "ask"},
		{[]string{"--agent-permission-mode", "bypass"}, nil, "bypass"},
		{[]string{"--agent-permission-mode", "auto-review"}, nil, "auto-review"},
		{[]string{"--agent-approval-mode", "yolo"}, nil, "bypass"},
		{[]string{"--agent-approval-mode", "auto-review"}, nil, "auto-review"},
		{[]string{"--agent-permission-mode", "auto-review", "--yolo=false"}, nil, "ask"},
		{nil, map[string]string{"DWS_AGENT_PERMISSION_MODE": "auto-review"}, "auto-review"},
		{nil, map[string]string{"DWS_AGENT_PERMISSION_MODE": "auto_review"}, "auto-review"},
		{nil, map[string]string{"DWS_AGENT_APPROVAL_MODE": "auto-review"}, "auto-review"},
		{nil, map[string]string{"DWS_AGENT_APPROVAL_MODE": "auto_review"}, "auto-review"},
	} {
		t.Setenv("DWS_AGENT_PERMISSION_MODE", tc.env["DWS_AGENT_PERMISSION_MODE"])
		t.Setenv("DWS_AGENT_APPROVAL_MODE", tc.env["DWS_AGENT_APPROVAL_MODE"])
		args := append([]string{"connect", "--channel", "codex", "--dry-run"}, tc.flags...)
		p, err := execRunnerCommandForTest(t, args...)
		want := `"permissionMode": "` + tc.want + `"`
		if err != nil || !strings.Contains(p, want) {
			t.Fatalf("%v env=%v: got (%s, %v), want %s", tc.flags, tc.env, p, err, want)
		}
	}
	t.Setenv("DWS_AGENT_PERMISSION_MODE", "")
	t.Setenv("DWS_AGENT_APPROVAL_MODE", "")
	for _, badAuto := range []struct {
		flags []string
		env   map[string]string
	}{
		{[]string{"--channel", "claudecode", "--agent-permission-mode", "auto-review"}, nil},
		{[]string{"--channel", "claudecode", "--agent-approval-mode", "auto-review"}, nil},
		{[]string{"--channel", "qoder"}, map[string]string{"DWS_AGENT_PERMISSION_MODE": "auto-review"}},
		{[]string{"--channel", "qoder"}, map[string]string{"DWS_AGENT_APPROVAL_MODE": "auto_review"}},
	} {
		t.Setenv("DWS_AGENT_PERMISSION_MODE", badAuto.env["DWS_AGENT_PERMISSION_MODE"])
		t.Setenv("DWS_AGENT_APPROVAL_MODE", badAuto.env["DWS_AGENT_APPROVAL_MODE"])
		args := append([]string{"connect", "--dry-run"}, badAuto.flags...)
		if _, err := execRunnerCommandForTest(t, args...); err == nil {
			t.Fatalf("expected auto-review validation error for %v env=%v", badAuto.flags, badAuto.env)
		}
	}
	t.Setenv("DWS_AGENT_PERMISSION_MODE", "")
	t.Setenv("DWS_AGENT_APPROVAL_MODE", "")

	// Validation error paths.
	notDir := filepath.Join(t.TempDir(), "file.txt")
	_ = os.WriteFile(notDir, []byte("x"), 0o600)
	for _, badArgs := range [][]string{
		{"connect", "--channel", "unknown-agent", "--dry-run"},
		{"connect", "--channel", "codex", "--max-concurrency", "0", "--dry-run"},
		{"connect", "--channel", "codex", "--device-id", "bad\nid", "--dry-run"},
		{"connect", "--channel", "codex", "--binding-id", "bad\nid", "--dry-run"},
		{"connect", "--channel", "custom", "--dry-run"},
		{"connect", "--channel", "codex", "--agent-cmd", "echo", "--dry-run"},
		{"connect", "--channel", "codex", "--agent-timeout", "-1", "--dry-run"},
		{"connect", "--channel", "codex", "--agent-workdir", notDir, "--dry-run"},
		{"connect", "--channel", "codex", "--token", "ephemeral", "--yes"},
		{"list", "--token", "ephemeral"},
	} {
		if _, err := execRunnerCommandForTest(t, badArgs...); err == nil {
			t.Fatalf("expected validation error for %v", badArgs)
		}
	}

	// Auto-detect fallback when PATH has no known CLI, and hostname fallback.
	t.Setenv("PATH", t.TempDir())
	if _, err := execRunnerCommandForTest(t, "connect", "--channel", "auto", "--dry-run"); err == nil {
		t.Fatal("expected undetected channel error with empty PATH")
	}
	testseam.Swap(t, &runnerHostname, func() (string, error) { return "", errors.New("no host") })
	if got := defaultRunnerDisplayName("codex"); got != "local-codex" {
		t.Fatalf("defaultRunnerDisplayName fallback = %q", got)
	}
	// Auto-detect finds first installed candidate on PATH.
	binDir := t.TempDir()
	if err := os.WriteFile(testExecutablePath(binDir, "codex"), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)
	if p, err := execRunnerCommandForTest(t, "connect", "--channel", "auto", "--dry-run"); err != nil || !strings.Contains(p, `"channel": "codex"`) {
		t.Fatalf("auto fallback with PATH codex = (%s, %v)", p, err)
	}

	// Invalid DWS_AGENT_PERMISSION_MODE triggers connectAgentOptionsFromCommand error.
	t.Setenv("DWS_AGENT_PERMISSION_MODE", "invalid-mode")
	if _, err := execRunnerCommandForTest(t, "connect", "--channel", "codex", "--dry-run"); err == nil {
		t.Fatal("expected invalid env permission mode error")
	}
	t.Setenv("DWS_AGENT_PERMISSION_MODE", "")
	badApprovalCmd := newDevAppRobotConnectCommand(nil)
	_ = badApprovalCmd.Flags().Set("agent-approval-mode", "bad")
	if _, err := connectAgentOptionsFromCommand(badApprovalCmd); err == nil {
		t.Fatal("expected invalid --agent-approval-mode error")
	}
	okCmd := newDevAppRobotConnectCommand(nil)
	if _, err := connectAgentOptionsFromCommand(okCmd); err != nil {
		t.Fatalf("connectAgentOptionsFromCommand default failed: %v", err)
	}
	robotAutoCmd := newDevAppRobotConnectCommand(nil)
	_ = robotAutoCmd.Flags().Set("agent-permission-mode", "auto-review")
	if _, err := connectOptionsForChannel(robotAutoCmd, "codex"); err == nil {
		t.Fatal("robot dev connect must reject auto-review because robot Codex uses fixed read-only/never")
	}

	// Mock write rejected; missing owner rejected; direct runRunnerConnect error branches.
	if _, err := execRunnerCommandForTest(t, "connect", "--channel", "codex", "--mock", "--yes"); err == nil {
		t.Fatal("--mock write should be rejected")
	} else {
		var cliErr *apperrors.Error
		if !errors.As(err, &cliErr) || cliErr.Reason != "mock_not_supported" {
			t.Fatalf("expected mock_not_supported, got %v", err)
		}
	}
	if _, err := execRunnerCommandForTest(t, "unbind", "--binding-id", "b1", "--mock", "--yes"); err == nil {
		t.Fatal("unbind --mock should fail")
	}
	testseam.Swap(t, &runnerCurrentOwner, func() (*runnerIdentity, error) { return nil, errors.New("no owner") })
	if _, err := execRunnerCommandForTest(t, "list"); err == nil {
		t.Fatal("expected owner resolution error")
	}
	// Direct call to runRunnerConnect exercises non-validated branches.
	cmd := newRunnerConnectCommand()
	cmd.Flags().Bool("dry-run", false, "")
	cmd.Flags().Bool("mock", false, "")
	_ = cmd.Flags().Set("channel", "codex")
	_ = cmd.Flags().Set("max-concurrency", "0")
	_ = cmd.Flags().Set("agent-timeout", "-1")
	if err := runRunnerConnect(cmd, nil); err == nil {
		t.Fatal("expected parseRunnerAgentOptions error")
	}
	t.Setenv("PATH", t.TempDir())
	_ = cmd.Flags().Set("channel", "auto")
	if err := runRunnerConnect(cmd, nil); err == nil {
		t.Fatal("expected resolveRunnerChannel error")
	}
	// Non-yes validate prints notice to stderr.
	cmd2 := newRunnerConnectCommand()
	cmd2.Flags().Bool("dry-run", false, "")
	cmd2.Flags().Bool("yes", false, "")
	var errOut bytes.Buffer
	cmd2.SetErr(&errOut)
	_ = cmd2.Flags().Set("channel", "codex")
	if err := validateRunnerConnect(cmd2, nil); err != nil || !strings.Contains(errOut.String(), "Runner 渠道 codex") {
		t.Fatalf("validateRunnerConnect notice = (%q, %v)", errOut.String(), err)
	}
}

func TestCrossPlatformCoverageRunnerMultiOrgOnboarding(t *testing.T) {
	dir := t.TempDir()
	testseam.Swap(t, &runnerConfigDir, func() string { return dir })
	testseam.Swap(t, &deapConnectConfigDir, func() string { return dir })
	t.Setenv("DWS_AGENT_CMD", "")
	t.Setenv("DWS_AGENT_PERMISSION_MODE", "")
	t.Setenv("DWS_AGENT_APPROVAL_MODE", "")
	previous := auth.RuntimeProfile()
	t.Cleanup(func() { auth.SetRuntimeProfile(previous) })
	auth.SetRuntimeProfile("")
	var started []runnerBinding
	testseam.Swap(t, &runnerWorkerFunc, func(_ context.Context, b runnerBinding) error {
		if b.Profile != auth.RuntimeProfile() {
			t.Fatalf("identity not pinned: %q", b.Profile)
		}
		started = append(started, b)
		return nil
	})
	const empty = `{"success":true,"data":{"runners":[]}}`
	caller := &runnerFakeMCPCaller{responses: map[string][]string{runnerToolList: {empty}}}
	InitDepsForTest(t, caller)
	connect := func(extra ...string) (string, error) {
		t.Helper()
		args := []string{"connect", "--name", "Mac-Codex", "--device-id", "dev-1", "--channel", "codex", "--yes"}
		return execRunnerCommandForTest(t, append(args, extra...)...)
	}
	if preview, err := connect("--dry-run"); err != nil || len(caller.calls) != 0 || strings.Contains(preview, `"bindingId": "lr-`) {
		t.Fatalf("offline preview without identity = %s %v", preview, err)
	}
	if _, err := connect(); err == nil || len(caller.calls) != 0 {
		t.Fatalf("missing identity: %v", err)
	}
	const metadata = `{"version":3,"currentProfile":"a:u","profiles":[{"name":"alpha","corpId":"a","corpName":"Org A","userId":"u"},{"name":"beta","corpId":"b","userId":"u"},{"name":"other","corpId":"b","userId":"v"}]}`
	if err := os.WriteFile(auth.ProfilesPath(dir), []byte(metadata), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := connect(); err == nil || !strings.Contains(err.Error(), "--profile") || len(started) != 0 {
		t.Fatalf("ambiguous first registration = %v", err)
	}
	const legacy = "lr-d7b4e45e982b41630bdb0006"
	for _, state := range []string{"ready", "disabled", "revoked"} {
		caller.responses[runnerToolList] = []string{`{"success":true,"data":{"runners":[{"bindingId":"` + legacy + `","state":"` + state + `"}]}}`}
		out, err := connect()
		if err != nil || !strings.Contains(out, "Org A") || started[len(started)-1].BindingID != legacy || auth.RuntimeProfile() != "" {
			t.Fatalf("old %s binding = %v %s", state, err, out)
		}
	}
	caller.responses[runnerToolList] = []string{`{"success":true,"data":{"runners":[{"name":"Mac-Codex","bindingId":"same-name-only"}]}}`}
	got := map[string]string{}
	for _, selector := range []string{"alpha", "beta", "b:u", "other"} {
		auth.SetRuntimeProfile(selector)
		before := len(caller.calls)
		preview, err := connect("--dry-run")
		if err != nil || len(caller.calls) != before || !strings.Contains(preview, "check_existing_binding_in_profile") {
			t.Fatalf("preview=%s %v", preview, err)
		}
		if _, err = connect(); err != nil {
			t.Fatal(err)
		}
		b := started[len(started)-1]
		got[selector] = b.BindingID
		if !strings.Contains(preview, b.BindingID) || b.BindingID == legacy || b.BindingID == "same-name-only" || auth.RuntimeProfile() != selector {
			t.Fatalf("binding %+v preview %s", b, preview)
		}
	}
	if got["alpha"] == got["beta"] || got["beta"] != got["b:u"] || got["beta"] == got["other"] {
		t.Fatalf("identity isolation: %v", got)
	}
	for _, call := range caller.calls {
		if call.toolName != runnerToolList || call.args["includeOffline"] != true || len(call.args) != 1 {
			t.Fatalf("unexpected lookup %+v", call)
		}
	}
	caller.responses[runnerToolList] = []string{`{"success":true,"data":{"runners":[{"bindingId":"` + legacy + `"},{"bindingId":"` + got["other"] + `"}]}}`}
	if _, err := connect(); err != nil || started[len(started)-1].BindingID != got["other"] {
		t.Fatalf("scoped ID should win: %v", err)
	}
	auth.SetRuntimeProfile("alpha")
	caller.responses[runnerToolList] = []string{`{"success":true,"data":{"runners":[{"name":"Mac-Codex","bindingId":"` + legacy + `"}]}}`}
	caller.responses[runnerToolUnregister] = []string{`{"success":true,"data":{"state":"disabled"}}`}
	if out, err := execRunnerCommandForTest(t, "list", "--include-offline"); err != nil || !strings.Contains(out, "Org A") || !strings.Contains(out, legacy) {
		t.Fatalf("list: %s %v", out, err)
	}
	beforeUnbind := len(caller.calls)
	if _, err := execRunnerCommandForTest(t, "unbind", "--name", "Mac-Codex"); !apperrors.IsConfirmationRequired(err) || len(caller.calls) != beforeUnbind || auth.RuntimeProfile() != "alpha" {
		t.Fatalf("unconfirmed unbind: %v, calls=%+v", err, caller.calls[beforeUnbind:])
	}
	if out, err := execRunnerCommandForTest(t, "unbind", "--name", "Mac-Codex", "--yes"); err != nil || !strings.Contains(out, "Org A") || auth.RuntimeProfile() != "alpha" {
		t.Fatalf("unbind: %s %v", out, err)
	}
	calls := caller.calls[beforeUnbind:]
	if len(calls) != 2 || calls[0].toolName != runnerToolList || calls[0].profile != "a:u" ||
		calls[1].toolName != runnerToolUnregister || calls[1].profile != "a:u" || calls[1].productID != xiaodingRunnerServerID ||
		len(calls[1].args) != 2 || calls[1].args["bindingId"] != legacy || calls[1].args["reason"] != "unbind" {
		t.Fatalf("expected one unregister for Org A: %+v", calls)
	}
	caller.responses[runnerToolList] = []string{`{"success":true,"data":{}}`}
	before := len(started)
	if _, err := connect(); err == nil || len(started) != before {
		t.Fatal("invalid list must not create a duplicate")
	}
	caller.errs = map[string]error{runnerToolList: errors.New("lookup failed")}
	if _, err := connect(); err == nil || len(started) != before {
		t.Fatal("lookup error must not create a duplicate")
	}
	n := len(caller.calls)
	if _, err := connect("--binding-id", "explicit-id"); err != nil || len(caller.calls) != n || started[len(started)-1].BindingID != "explicit-id" {
		t.Fatalf("explicit binding: %v", err)
	}
	if raw, err := os.ReadFile(auth.ProfilesPath(dir)); err != nil || string(raw) != metadata {
		t.Fatal("profile metadata changed")
	}
}

func TestCrossPlatformCoverageRunnerOrganizationHelp(t *testing.T) {
	for _, cmd := range []*cobra.Command{newDevRunnerCommand(), newRunnerConnectCommand(), newRunnerListCommand(), newRunnerUnbindCommand()} {
		var rendered bytes.Buffer
		cmd.SetOut(&rendered)
		if err := cmd.Help(); err != nil {
			t.Fatalf("%s help: %v", cmd.Name(), err)
		}
		if cmd.Name() == "connect" {
			for _, needle := range []string{"--agent-model", "本机 Agent 配置", "DWS_AGENT_MODEL", "GEMINI_MODEL"} {
				if !strings.Contains(rendered.String(), needle) {
					t.Errorf("connect help missing %s", needle)
				}
			}
		}
		for _, needle := range []string{"profile list", "--profile", "profile switch", "10 个", "离线", "--binding-id", "不会迁移", "unbind"} {
			if !strings.Contains(rendered.String(), needle) {
				t.Errorf("%s help missing %s", cmd.Name(), needle)
			}
		}
	}
}

func TestCrossPlatformCoverageRunnerConnectListUnbind(t *testing.T) {
	t.Setenv("DWS_AGENT_CMD", "")
	t.Setenv("DWS_AGENT_PERMISSION_MODE", "")
	t.Setenv("DWS_AGENT_APPROVAL_MODE", "")
	cfgDir := t.TempDir()
	testseam.Swap(t, &runnerCurrentOwner, func() (*runnerIdentity, error) { return &runnerIdentity{selector: "corp:user", corpID: "corp"}, nil })
	testseam.Swap(t, &runnerConfigDir, func() string { return cfgDir })
	testseam.Swap(t, &deapConnectConfigDir, func() string { return cfgDir })

	var ranBinding runnerBinding
	var workerErr error
	testseam.Swap(t, &runnerWorkerFunc, func(_ context.Context, b runnerBinding) error {
		ranBinding = b
		return workerErr
	})
	bridge := &fakeRunnerBridge{}
	testseam.Swap(t, &runnerNewBridgeClient, func() runnerBridgeClient { return bridge })

	workDir := t.TempDir()
	out, err := execRunnerCommandForTest(t, "connect", "--type", "dq", "--channel", "codex", "--name", "MyMac", "--device-id", "dev-1", "--agent-workdir", workDir, "--yes")
	if err != nil || !strings.Contains(out, `"status": "stopped"`) || ranBinding.Name != "MyMac" {
		t.Fatalf("connect = (%s, %v) binding=%+v", out, err, ranBinding)
	}
	// Max concurrency <= 0 clamp in direct runRunnerConnect + employeeDeviceID error + worker error.
	cmd := newRunnerConnectCommand()
	cmd.Flags().Bool("dry-run", false, "")
	cmd.Flags().Bool("mock", false, "")
	cmd.SetContext(context.Background())
	_ = cmd.Flags().Set("channel", "codex")
	_ = cmd.Flags().Set("max-concurrency", "0")
	workerErr = errors.New("worker boom")
	if err := runRunnerConnect(cmd, &runnerIdentity{selector: "corp:user", corpID: "corp"}); !errors.Is(err, workerErr) {
		t.Fatal("expected worker error")
	}
	workerErr = nil
	fileAsDir := filepath.Join(t.TempDir(), "blocker")
	_ = os.WriteFile(fileAsDir, []byte("x"), 0o600)
	testseam.Swap(t, &deapConnectConfigDir, func() string { return fileAsDir })
	if _, err := execRunnerCommandForTest(t, "connect", "--channel", "codex", "--yes"); err == nil {
		t.Fatal("expected employeeDeviceID error")
	}
	testseam.Swap(t, &deapConnectConfigDir, func() string { return cfgDir })

	// List success & error.
	bridge.listResp = runnerListData{Runners: []runnerRemoteInfo{
		{BindingID: ranBinding.BindingID, Name: "MyMac", Channel: "codex", Online: true},
	}}
	listOut, err := execRunnerCommandForTest(t, "list", "--include-offline")
	if err != nil || !strings.Contains(listOut, ranBinding.BindingID) || !strings.Contains(listOut, `"organization": "corp"`) {
		t.Fatalf("list = (%s, %v)", listOut, err)
	}
	bridge.listErr = errors.New("list failed")
	if _, err := execRunnerCommandForTest(t, "list"); err == nil {
		t.Fatal("expected list error")
	}

	// Unbind validation, dry-run, name lookup errors, live unbind, and unregister errors.
	if _, err := execRunnerCommandForTest(t, "unbind", "--yes"); err == nil {
		t.Fatal("unbind without name or binding-id should fail")
	}
	if _, err := execRunnerCommandForTest(t, "unbind", "--name", "MyMac", "--yes"); err == nil {
		t.Fatal("expected list error during unbind by name")
	}
	bridge.listErr = nil
	bridge.listResp = runnerListData{}
	if _, err := execRunnerCommandForTest(t, "unbind", "--name", "Missing", "--yes"); err == nil {
		t.Fatal("expected runner_not_found error")
	}
	bridge.listResp = runnerListData{Runners: []runnerRemoteInfo{
		{BindingID: "b1", Name: "Dup"}, {BindingID: "b2", Name: "Dup"},
	}}
	if _, err := execRunnerCommandForTest(t, "unbind", "--name", "Dup", "--yes"); err == nil {
		t.Fatal("expected duplicate name error")
	}
	bridge.listResp = runnerListData{Runners: []runnerRemoteInfo{
		{BindingID: ranBinding.BindingID, Name: "MyMac", Channel: "codex"},
	}}
	planOut, err := execRunnerCommandForTest(t, "unbind", "--name", "MyMac", "--reason", "", "--dry-run")
	if err != nil || !strings.Contains(planOut, `"action": "unbind"`) || len(bridge.unregisters) != 0 {
		t.Fatalf("unbind dry-run = (%s, %v)", planOut, err)
	}
	unbindOut, err := execRunnerCommandForTest(t, "unbind", "--name", "MyMac", "--reason", "", "--yes")
	if err != nil || !strings.Contains(unbindOut, `"unbound": true`) || !strings.Contains(unbindOut, `"organization": "corp"`) || len(bridge.unregisters) != 1 || bridge.unregisters[0].BindingID != ranBinding.BindingID {
		t.Fatalf("unbind = (%s, %v)", unbindOut, err)
	}
	bridge.unregisterErr = errors.New("server 500")
	if _, err := execRunnerCommandForTest(t, "unbind", "--binding-id", "lr-1", "--yes"); err == nil {
		t.Fatal("expected unregister error")
	}
	bridge.unregisterErr = &runnerRPCError{Tool: runnerToolUnregister, Code: runnerErrRunnerNotFound}
	remoteOut, err := execRunnerCommandForTest(t, "unbind", "--binding-id", "lr-stale-remote", "--yes")
	if err != nil || !strings.Contains(remoteOut, `"state": "unregistered"`) {
		t.Fatalf("idempotent not-found unbind = (%s, %v)", remoteOut, err)
	}
}
