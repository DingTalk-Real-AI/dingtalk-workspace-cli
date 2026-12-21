// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package helpers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/open-dingtalk/dingtalk-stream-sdk-go/chatbot"
)

// The real subprocess handles pipes and cancellation. Only protocol responses
// are scripted; no test ever resolves a developer's installed Paseo.
type paseoFixture struct {
	mu          sync.Mutex
	dir, sh     string
	calls       []string
	history     []map[string]string
	overrides   map[string]string
	follower    *exec.Cmd
	waitStarted chan struct{}
}

func fakePaseo(t *testing.T) *paseoFixture {
	t.Helper()
	clearChannelEnv(t)
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	t.Setenv("DWS_AGENT_MODEL", "")
	t.Setenv("DWS_AGENT_WORKDIR", "")
	t.Setenv("PASEO_HOME", t.TempDir())
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	specs := maps.Clone(agentSpecs)
	spec := specs["paseo"]
	spec.bins = []string{sh}
	spec.globs = nil
	specs["paseo"] = spec
	testseam.Swap(t, &agentSpecs, specs)
	p := &paseoFixture{dir: filepath.Clean(t.TempDir()), sh: sh, overrides: map[string]string{}}
	testseam.Swap(t, &paseoCommand, p.command)
	return p
}

func (p *paseoFixture) command(ctx context.Context, bin string, args ...string) *exec.Cmd {
	p.mu.Lock()
	defer p.mu.Unlock()
	op := args[0]
	if op == "logs" && args[1] == "-f" {
		op = "follow"
	}
	p.calls = append(p.calls, strings.Join(args, " "))
	result, override := p.overrides[op]
	if !override {
		switch op {
		case "status":
			result = `{"connectedDaemon":"reachable","serverId":"daemon","providers":[{"provider":"a","available":true}]}`
		case "provider":
			result = `[{"provider":"a","status":"available","enabled":"Enabled"},{"provider":"b","status":"available","enabled":"Disabled"}]`
		case "workspace":
			result = `{"workspaceId":"w1"}`
		case "run", "send":
			prompt := args[len(args)-1]
			if op == "send" {
				data, err := os.ReadFile(args[slices.Index(args, "--prompt-file")+1])
				if err != nil {
					panic(err)
				}
				prompt = string(data)
			} else {
				p.history = nil
			}
			p.history = append(p.history, map[string]string{"type": "user_message", "text": prompt}, map[string]string{"type": "assistant_message", "text": "progress"}, map[string]string{"type": "tool_call"}, map[string]string{"type": "assistant_message", "text": "reply:" + prompt})
			result = `{"agentId":"native","status":"running"}`
		case "inspect":
			result = fmt.Sprintf(`{"Id":"native","Provider":"a","Status":"idle","Cwd":%q}`, p.dir)
		case "wait":
			result = `{"agentId":"native","status":"idle"}`
		case "logs":
			data, _ := json.Marshal(p.history)
			result = fmt.Sprintf(`{"agentId":"native","items":%s}`, data)
		case "follow":
			// run has already persisted the first prompt when logs starts.
			if !slices.Contains(args, "--tail") {
				first, _ := json.Marshal(p.history[0])
				result = string(first) + "\n"
			}
			result += `{"type":"reasoning","text":"private"}
{"type":"assistant_message","text":"A"}
{"type":"tool_call","callId":"1","name":"bash","status":"running","input":"private"}
{"type":"tool_call","callId":"1","status":"completed","result":"private"}
{"type":"tool_call","callId":"2","name":"private","status":"failed"}
{"type":"assistant_message","text":"B"}`
		case "stop":
			result = `{"stoppedCount":1,"agentIds":["native"]}`
		case "delete":
			result = `{"deletedCount":1,"agentIds":["native"]}`
		default:
			panic("unexpected command " + op)
		}
	}
	if op == "follow" {
		p.follower = exec.CommandContext(ctx, p.sh, "-c", "cat; echo '--- Following logs' >&2; exec sleep 30")
		p.follower.Stdin = strings.NewReader(result + "\n")
		return p.follower
	}
	if result == "block" {
		if p.waitStarted != nil {
			close(p.waitStarted)
			p.waitStarted = nil
		}
		r, w := io.Pipe()
		context.AfterFunc(ctx, func() { _ = w.Close() })
		cmd := exec.CommandContext(ctx, p.sh, "-c", "read _")
		cmd.Stdin = r
		return cmd
	}
	script := "cat"
	if strings.HasPrefix(result, "!") {
		delete(p.overrides, op)
		script = "cat >&2; exit 1"
		result = fmt.Sprintf(`{"error":{"code":%q,"message":"private"}}`, result[1:])
	} else if op == "wait" && strings.Contains(result, "timeout") {
		delete(p.overrides, op)
	}
	cmd := exec.CommandContext(ctx, p.sh, "-c", script)
	cmd.Stdin = strings.NewReader(result)
	return cmd
}

func (p *paseoFixture) driver(t *testing.T, memory bool) *paseoForwarder {
	t.Helper()
	f, err := forwarderForChannel("paseo", "scope", connectAgentOptions{WorkDir: p.dir, Memory: memory})
	if err != nil {
		t.Fatal(err)
	}
	if err = prepareEmployeeForwarder(t.Context(), f); err != nil {
		t.Fatal(err)
	}
	return f.(*paseoForwarder)
}

func (p *paseoFixture) count(op string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, args := range p.calls {
		if strings.HasPrefix(args, op+" ") {
			n++
		}
	}
	return n
}

func TestCrossPlatformCoveragePaseoWiring(t *testing.T) {
	p := fakePaseo(t)
	if !slices.Contains(runnerSupportedChannels(), "paseo") || !slices.Contains(digitalEmployeeChannels(), "paseo") || !slices.Equal(runnerChannelCapabilities("paseo"), []string{"streaming", "cancel"}) {
		t.Fatal("missing channel or capabilities")
	}
	if buildConnectPlan("paseo", "", "")["method"] != "stream-bridge-paseo-cli" || connectAgentOptionsPayload("paseo", connectAgentOptions{Memory: true})["memory"] != "per-conversation-paseo-agent" {
		t.Fatal("bad preview")
	}
	if _, _, err := runDevDomainErrorCase(t, &captureRunner{}, "dev", "connect", "--channel", "paseo", "--unified-app-id", "fixture", "--dry-run"); err != nil {
		t.Fatal(err)
	}
	if out, err := execRunnerCommandForTest(t, "connect", "--channel", "paseo", "--type", "dq", "--dry-run"); err != nil || !strings.Contains(out, `"permissionMode": "paseo"`) {
		t.Fatal(out, err)
	}
	if len(p.calls) != 0 || connectCliStatus("paseo")["autoInstall"] != false {
		t.Fatal("preview launched a process")
	}
	for _, flag := range []string{"--yolo=false", "--agent-approval-mode=ask", "--agent-permission-mode=ask", "--agent-cmd=x"} {
		cmd := newDeapConnectCommand()
		if err := cmd.ParseFlags([]string{"--channel", "paseo", flag}); err != nil {
			t.Fatal(err)
		}
		if _, err := digitalEmployeeOptions(cmd); err == nil {
			t.Fatal(flag)
		}
		if _, err := parseRunnerAgentOptions(cmd, "paseo"); err == nil {
			t.Fatal(flag)
		}
	}
	for _, k := range []string{"DWS_AGENT_PERMISSION_MODE", "DWS_AGENT_APPROVAL_MODE", "DWS_AGENT_CMD"} {
		t.Setenv(k, "x")
		if _, err := connectOptionsForChannel(newDeapConnectCommand(), "paseo"); err == nil {
			t.Fatal(k)
		}
		t.Setenv(k, "")
	}
	t.Setenv("DWS_AGENT_CMD", "bad")
	if _, _, err := resolveExecAgent("paseo"); err == nil {
		t.Fatal("command override")
	}
	if _, err := newLocalAgentForwarder("paseo", "", connectAgentOptions{}); err == nil {
		t.Fatal("factory override")
	}
	if strings.Contains(agentNotInstalled("paseo", "", "install").Error(), "DWS_AGENT_CMD") {
		t.Fatal("bad hint")
	}
	for _, k := range []string{"PASEO_AGENT_ID", "PASEO_WORKSPACE_ID", "PASEO_SERVER_ID", "PASEO_CALLER_AGENT_ID", "PASEO_HOST", "DWS_ACCESS_TOKEN", "dws_secret", "DWS_DUMP_RAW"} {
		t.Setenv(k, "private")
	}
	env := paseoSubprocessEnv()
	if !slices.Contains(env, "DWS_DUMP_RAW=0") || !slices.Contains(env, "PASEO_HOME="+os.Getenv("PASEO_HOME")) || slices.ContainsFunc(env, func(s string) bool { return strings.HasSuffix(s, "=private") }) {
		t.Fatal("unsafe environment")
	}
	for _, raw := range []string{"a/", "/m", "a#", "a#b#c", "a#b/c", "a b", "-a", "a/--model", "a#-x", "a/m#--help"} {
		if _, err := parsePaseoModel(raw); err == nil {
			t.Fatal(raw)
		}
	}
	if m, err := parsePaseoModel("a#high"); err != nil || m.thinking != "high" || m.model != "" {
		t.Fatal(m, err)
	}
	if _, err := newPaseoForwarder("", 0, connectAgentOptions{WorkDir: filepath.Join(p.dir, "missing")}, ""); err == nil {
		t.Fatal("bad dir")
	}
	if _, err := newPaseoForwarder("", 0, connectAgentOptions{Model: "a#"}, ""); err == nil {
		t.Fatal("bad model")
	}
}

func TestCrossPlatformCoveragePaseoPreflight(t *testing.T) {
	p := fakePaseo(t)
	for _, tc := range []struct{ status, providers, model, want string }{
		{`{"connectedDaemon":"unreachable"}`, "", "", "daemon"},
		{"bad", "", "", "daemon"},
		{"", "!UNAVAILABLE", "", "provider"},
		{"", "[]", "", "unavailable"},
		{"", "", "b", "unavailable"},
		{`{"connectedDaemon":"reachable","providers":[{"provider":"a","available":false}]}`, "", "", "unavailable"},
		{`{"connectedDaemon":"reachable"}`, `[{"provider":"a","status":"available","enabled":"Enabled"},{"provider":"b","status":"available","enabled":"Enabled"}]`, "", "ambiguous"},
	} {
		p.overrides = map[string]string{}
		if tc.status != "" {
			p.overrides["status"] = tc.status
		}
		if tc.providers != "" {
			p.overrides["provider"] = tc.providers
		}
		f, err := newPaseoForwarder(p.sh, 0, connectAgentOptions{Model: tc.model}, "")
		if err != nil {
			t.Fatal(err)
		}
		if err = prepareEmployeeForwarder(t.Context(), f); err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private") {
			t.Fatal(tc, err)
		}
	}
	p.overrides = map[string]string{}
	f := p.driver(t, true)
	p.overrides["status"] = `{"connectedDaemon":"reachable","serverId":"other"}`
	other := p.driver(t, true)
	if f.workspaceDir == other.workspaceDir || f.sessions.path == other.sessions.path || p.count("workspace")+p.count("run") > 0 {
		t.Fatal("preflight isolation")
	}
}

func TestCrossPlatformCoveragePaseoLazyPreflight(t *testing.T) {
	p := fakePaseo(t)
	raw, err := newPaseoForwarder(p.sh, 0, connectAgentOptions{Memory: true, WorkDir: p.dir}, "")
	if err != nil {
		t.Fatal(err)
	}
	f := raw.(*paseoForwarder)
	var wg sync.WaitGroup
	for _, prompt := range []string{"first", "second"} {
		wg.Go(func() {
			if reply, err := f.forward(t.Context(), "c", prompt); err != nil || reply != "reply:"+prompt {
				t.Error(reply, err)
			}
		})
	}
	wg.Wait()
	if !filepath.IsAbs(f.workspaceDir) || p.count("status") != 1 || p.count("run") != 1 || p.count("send") != 1 {
		t.Fatal(f.workspaceDir, p.calls)
	}
}

func TestCrossPlatformCoveragePaseoWorkspace(t *testing.T) {
	p := fakePaseo(t)
	ctx := t.Context()
	a, b := p.driver(t, true), p.driver(t, false)
	var wg sync.WaitGroup
	for _, f := range []*paseoForwarder{a, b} {
		wg.Go(func() {
			if id, err := f.workspace(ctx, ""); err != nil || id != "w1" {
				t.Error(id, err)
			}
		})
	}
	wg.Wait()
	if p.count("workspace") != 1 {
		t.Fatal("created duplicate workspaces", p.calls)
	}
	p.overrides["workspace"] = `{"workspaceId":"w2"}`
	for _, f := range []*paseoForwarder{a, b} {
		if id, err := f.workspace(ctx, "w1"); err != nil || id != "w2" {
			t.Fatal(id, err)
		}
	}
	if p.count("workspace") != 2 {
		t.Fatal("stale receipt evicted replacement", p.calls)
	}
}

func TestCrossPlatformCoveragePaseoTurns(t *testing.T) {
	p := fakePaseo(t)
	ctx := t.Context()
	f := p.driver(t, true)
	if !f.canStream() || !strings.Contains(f.label(), "paseo") {
		t.Fatal("capabilities")
	}
	f.model, f.thinking = "m", "high"
	p.overrides["run"] = "!WORKSPACE_NOT_FOUND"
	p.overrides["wait"] = `{"agentId":"native","status":"timeout"}`
	var frames []agentProgress
	files := []connectMediaAttachment{{LocalPath: "image.PNG"}, {LocalPath: "note.pdf"}}
	reply, err := f.forwardProgress(ctx, "c", "-hello", func(v agentProgress) { frames = append(frames, v) }, files...)
	if err != nil || reply != "reply:-hello" || p.count("workspace") != 2 || p.count("wait") != 2 {
		t.Fatal(reply, err, p.calls)
	}
	if len(frames) != 5 || frames[0].Text != "A" || frames[4].Text != "AB" || frames[2].Status != "completed" || frames[3].Status != "failed" || strings.Contains(fmt.Sprint(frames), "private") || p.follower.ProcessState == nil {
		t.Fatal(frames)
	}
	calls := strings.Join(p.calls, "\n")
	for _, want := range []string{"--isolation local", "--background", "--provider a", "--model m --thinking high", "--image ", "image.PNG --workspace w1 -- -hello", "logs -f --json native"} {
		if !strings.Contains(calls, want) {
			t.Fatal(want, calls)
		}
	}
	if strings.Count(calls, "run --json --no-wait --provider a") != 2 {
		t.Fatal("workspace retry corrupted run arguments", calls)
	}
	if strings.Contains(calls, "note.pdf") {
		t.Fatal("non-image forwarded as image")
	}
	f = p.driver(t, true)
	p.overrides["follow"] = `{"type":"user_message","text":"again"}
{"type":"assistant_message","text":"AB"}`
	var delta string
	reply, err = f.forwardStream(ctx, "c", "again", func(s string) { delta = s })
	if err != nil || reply != "reply:again" || delta != "AB" || p.count("send") != 1 || p.count("workspace") != 2 {
		t.Fatal(reply, err, p.calls)
	}
	for i, args := range p.calls {
		if strings.HasPrefix(args, "send ") {
			if p.calls[i-1] != "logs -f --tail 0 --json native" {
				t.Fatal("resume must follow new events before send", p.calls)
			}
			if !strings.Contains(args, "--no-wait --behavior queue --prompt-file") {
				t.Fatal(args)
			}
			path := strings.TrimSuffix(strings.Split(args, "--prompt-file ")[1], " --json")
			if _, err = os.Stat(path); !os.IsNotExist(err) {
				t.Fatal("prompt file left behind")
			}
		}
	}
	f.resetSession("c")
	if runnerSessions(f, "c").currentID() != "" || p.count("delete") != 0 {
		t.Fatal("/new deleted agent")
	}
	if _, err = f.forwardWithAttachments(ctx, "c", "again", files); err != nil || p.count("workspace") != 2 {
		t.Fatal(err)
	}
	for _, bad := range []string{`{"deletedCount":0,"agentIds":["native"]}`, `{"deletedCount":1,"agentIds":["else"]}`, "!FAILED"} {
		p.overrides["delete"] = bad
		if err = f.clearSession(ctx, "c"); err == nil || runnerSessions(f, "c").currentID() != "native" {
			t.Fatal("unconfirmed delete unbound")
		}
	}
	p.overrides["delete"] = "!AGENT_NOT_FOUND"
	if err = f.clearSession(ctx, "c"); err != nil || runnerSessions(f, "c").currentID() != "" {
		t.Fatal(err)
	}
	if err = f.clearSession(ctx, "c"); err != nil {
		t.Fatal(err)
	}
}

func TestCrossPlatformCoveragePaseoStreamBoundary(t *testing.T) {
	p := fakePaseo(t)
	f := p.driver(t, true)
	p.overrides["follow"] = `{"type":"assistant_message","text":"old"}
{"type":"user_message","text":"other"}
{"type":"tool_call","callId":"old","status":"completed"}
{"type":"assistant_message","text":"other"}
{"type":"user_message","text":"our\nturn"}
{"type":"assistant_message","text":"current"}
{"type":"tool_call","callId":"ours","status":"running"}
{"type":"user_message","text":"next"}
{"type":"assistant_message","text":"next"}
{"type":"tool_call","callId":"next","status":"failed"}
{"type":"user_message","text":"our\nturn"}
{"type":"assistant_message","text":"again"}`
	var tools []agentProgress
	ctx := context.WithValue(t.Context(), agentProgressKey{}, func(v agentProgress) { tools = append(tools, v) })
	var frames []string
	prompt := " our\r\nturn "
	reply, err := f.forwardStream(ctx, "c", prompt, func(s string) { frames = append(frames, s) })
	if err != nil || reply != "reply: our\r\nturn" || !slices.Equal(frames, []string{"current"}) || len(tools) != 1 || tools[0].ID != "tool-ours" {
		t.Fatal(reply, err, frames, tools)
	}
}

func TestCrossPlatformCoveragePaseoBoundary(t *testing.T) {
	p := fakePaseo(t)
	f := p.driver(t, true)
	ctx := t.Context()
	p.overrides["logs"] = `{"agentId":"native","items":[{"type":"assistant_message","text":"old"}]}`
	if reply, err := f.forward(ctx, "c", "q"); reply != "" || paseoError(err) == nil {
		t.Fatal(reply, err)
	}
	delete(p.overrides, "logs")
	before, err := f.logs(ctx, "native")
	if err != nil {
		t.Fatal(err)
	}
	var extra []json.RawMessage
	if err = json.Unmarshal([]byte(`[{"type":"user_message","text":" q "},{"type":"assistant_message","text":"answer"},{"type":"tool_call"}]`), &extra); err != nil {
		t.Fatal(err)
	}
	good := slices.Concat(before, extra)
	replaced := slices.Clone(good)
	replaced[0] = extra[1]
	if paseoReply(before, good, "q") != "answer" {
		t.Fatal("tool fallback")
	}
	for _, bad := range [][]json.RawMessage{before[:1], before, replaced, slices.Concat(good, extra), slices.Concat(before, extra[:1]), slices.Concat(before, extra[1:])} {
		if got := paseoReply(before, bad, "q"); got != "" {
			t.Fatal(got)
		}
	}
	if paseoReply(before, good, "another") != "" {
		t.Fatal("mismatched user")
	}
	p.overrides["logs"] = `{"agentId":"native","items":[]}`
	if _, err = f.forward(ctx, "c", "next"); paseoError(err) == nil || p.count("send") != 1 || p.count("run") != 1 {
		t.Fatal(err, p.calls)
	}
	p.overrides["logs"] = `{"agentId":"other","items":[]}`
	if _, err = f.forward(ctx, "c", "again"); err == nil || p.count("send") != 1 {
		t.Fatal(err)
	}
}

func TestCrossPlatformCoveragePaseoReplyParagraphs(t *testing.T) {
	var items []json.RawMessage
	if err := json.Unmarshal([]byte(`[
		{"type":"user_message","text":"a\r\nb\nc"},
		{"type":"assistant_message","text":"one"},
		{"type":"assistant_message","text":"two\n"},
		{"type":"assistant_message","text":"three"}
	]`), &items); err != nil {
		t.Fatal(err)
	}
	if got := paseoReply(nil, items, "a\nb\r\nc"); got != "one\n\ntwo\nthree" {
		t.Fatalf("reply = %q", got)
	}
}

func TestCrossPlatformCoveragePaseoResumeAfterError(t *testing.T) {
	p := fakePaseo(t)
	f := p.driver(t, true)
	ctx := t.Context()
	p.overrides["wait"] = `{"agentId":"native","status":"error"}`
	_, err := f.forward(ctx, "c", "first")
	if pe := paseoError(err); pe == nil || pe.Code != paseoCodeTurnFailed {
		t.Fatal(err)
	}
	delete(p.overrides, "wait")
	p.overrides["inspect"] = fmt.Sprintf(`{"Id":"native","Provider":"a","Cwd":%q,"Status":"error","PendingPermissions":[{}]}`, p.dir)
	if _, err = f.forward(ctx, "c", "pending"); err == nil || p.count("send") != 0 {
		t.Fatal(err, p.calls)
	}
	p.overrides["inspect"] = fmt.Sprintf(`{"Id":"native","Provider":"a","Cwd":%q,"Status":"error"}`, p.dir)
	if reply, err := f.forward(ctx, "c", "next"); err != nil || reply != "reply:next" || p.count("run") != 1 || p.count("send") != 1 {
		t.Fatal(reply, err, p.calls)
	}
}

func TestCrossPlatformCoveragePaseoInvalidSessionID(t *testing.T) {
	p := fakePaseo(t)
	p.overrides["run"] = `{"agentId":"id..invalid","status":"running"}`
	bad := p.driver(t, true)
	if _, err := bad.forward(t.Context(), "c", "q"); paseoError(err) == nil || p.count("wait") != 0 || bad.sessionID("c") != "" {
		t.Fatal(err, p.calls)
	}
	delete(p.overrides, "run")
	path := p.driver(t, true).sessions.path
	saveConvSessionMap(path, map[string]string{"clear": "--all", "strict": "--all", "resume": "--all"})
	f := p.driver(t, true)
	ctx := t.Context()
	n := len(p.calls)
	if err := f.clearSession(ctx, "clear"); err != nil || len(p.calls) != n {
		t.Fatal(err, p.calls)
	}
	strict := context.WithValue(ctx, runnerTurnKey{}, runnerTurn{strictID: "--all"})
	if _, err := f.forward(strict, "strict", "q"); !errors.Is(err, errRunnerResumeStrictFailed) || len(p.calls) != n {
		t.Fatal(err, p.calls)
	}
	if got := loadConvSessionMap(path); !maps.Equal(got, map[string]string{"resume": "--all"}) {
		t.Fatal(got)
	}
	if _, err := f.forward(ctx, "resume", "q"); err != nil || p.count("run") != 2 || strings.Contains(strings.Join(p.calls, " "), "--all") {
		t.Fatal(err, p.calls)
	}
}

func TestCrossPlatformCoveragePaseoNoMemory(t *testing.T) {
	p := fakePaseo(t)
	f := p.driver(t, false)
	for _, prompt := range []string{"one", "two"} {
		var delta string
		if _, err := f.forwardStream(t.Context(), "c", prompt, func(s string) { delta = s }); err != nil || delta != "AB" {
			t.Fatal(prompt, err, delta, p.calls)
		}
	}
	for _, tc := range []struct {
		status, code string
		removed      int
	}{
		{"idle", "", 1}, {"error", paseoCodeTurnFailed, 1}, {"permission", paseoCodePermissionPending, 0}, {"bad", paseoCodeResultUnknown, 0},
	} {
		n := p.count("delete")
		p.overrides["wait"] = fmt.Sprintf(`{"agentId":"native","status":%q}`, tc.status)
		_, err := f.forward(t.Context(), "c", "q")
		if pe := paseoError(err); tc.code == "" && err != nil || tc.code != "" && (pe == nil || !pe.submitted() || pe.Code != tc.code) || p.count("delete") != n+tc.removed {
			t.Fatal(tc, err, p.calls)
		}
		if err != nil {
			failure := employeeSharedTurnFailure(err)
			if tc.status == "error" {
				if failure.Execution != "failure" || failure.Title != "任务未完成，已保留现有结果" || failure.Reply != "本轮任务执行失败。" {
					t.Fatal(failure)
				}
			} else if failure.Execution != "unknown" {
				t.Fatal(failure)
			}
		}
	}
	delete(p.overrides, "wait")
	p.overrides["logs"] = "bad"
	n := p.count("delete")
	if _, err := f.forward(t.Context(), "c", "q"); paseoError(err) == nil || p.count("delete") != n {
		t.Fatal(err)
	}
	p.overrides["run"] = `{"status":"error","agentId":"native"}`
	if _, err := f.forward(t.Context(), "c", "q"); paseoError(err) == nil {
		t.Fatal(err)
	}
}

func (p *paseoFixture) cancelWait(t *testing.T, turn func(context.Context) error) error {
	t.Helper()
	started := make(chan struct{})
	p.waitStarted = started
	p.overrides["wait"] = "block"
	defer delete(p.overrides, "wait")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- turn(ctx) }()
	select {
	case <-started:
		cancel()
		return <-done
	case err := <-done:
		t.Fatal("turn ended before wait", err)
	case <-time.After(5 * time.Second):
		t.Fatal("wait not started")
	}
	return nil
}

func TestCrossPlatformCoveragePaseoCancel(t *testing.T) {
	for _, tc := range []struct {
		stop    string
		running bool
	}{
		{"", false},
		{`{"stoppedCount":1,"agentIds":["another"]}`, true},
		{`{"stoppedCount":0,"agentIds":["native"]}`, false},
		{"!FAILED", true},
	} {
		p := fakePaseo(t)
		f := p.driver(t, tc.stop != "")
		if tc.stop != "" {
			p.overrides["stop"] = tc.stop
		}
		if tc.running {
			p.overrides["inspect"] = fmt.Sprintf(`{"Id":"native","Provider":"a","Cwd":%q,"Status":"running"}`, p.dir)
		}
		err := p.cancelWait(t, func(ctx context.Context) error {
			_, err := f.forward(ctx, "c", "q")
			return err
		})
		if !errors.Is(err, context.Canceled) || p.count("stop") != 1 {
			t.Fatal(err, p.calls)
		}
		if tc.stop == "" {
			if paseoError(err) != nil || p.count("delete") != 1 {
				t.Fatal(err)
			}
			continue
		}
		if pe := paseoError(err); pe == nil || !pe.submitted() || pe.Code != paseoCodeResultUnknown {
			t.Fatal(err)
		}
		if _, blocked := f.blocked.Load("native"); blocked != tc.running {
			t.Fatal(tc, blocked, p.calls)
		}
		if tc.running {
			if _, err = f.forward(t.Context(), "c", "busy"); paseoError(err) == nil || p.count("send") != 0 {
				t.Fatal("sent while still running", p.calls)
			}
			delete(p.overrides, "inspect")
			p.overrides["logs"] = "!FAILED"
			_, err = f.forward(t.Context(), "c", "missing snapshot")
			if _, blocked := f.blocked.Load("native"); !blocked || paseoError(err) == nil || p.count("send") != 0 {
				t.Fatal("unblocked without history", p.calls)
			}
		}
		reply, err := f.forward(t.Context(), "c", "more")
		if _, blocked := f.blocked.Load("native"); blocked || err != nil || reply != "reply:more" || p.count("send") != 1 || p.count("run") != 1 {
			t.Fatal(reply, err, p.calls)
		}
		if err = f.clearSession(t.Context(), "c"); err != nil || runnerSessions(f, "c").currentID() != "" {
			t.Fatal(err)
		}
	}
}

func TestCrossPlatformCoveragePaseoRunnerResume(t *testing.T) {
	p := fakePaseo(t)
	ctx := t.Context()
	fwd, err := runnerNewForwarder(ctx, runnerBinding{Channel: "paseo", BindingID: "b", Options: connectAgentOptions{WorkDir: p.dir, Memory: true}})
	if err != nil {
		t.Fatal(err)
	}
	w := runnerWorker{fwd: fwd}
	_, id, err := w.forwardTurn(ctx, "first", "", runnerClaimedTask{Instruction: "one"}, nil)
	if err != nil || id != "native" {
		t.Fatal(id, err)
	}
	var wg sync.WaitGroup
	for _, key := range []string{"second", "third"} {
		wg.Go(func() {
			reply, actual, err := w.forwardTurn(ctx, key, id, runnerClaimedTask{Instruction: key, ResumeStrict: true}, nil)
			if err != nil || reply != "reply:"+key || actual != id {
				t.Error(reply, actual, err)
			}
		})
	}
	wg.Wait()
	var ops []string
	for _, call := range p.calls {
		name := strings.Fields(call)[0]
		if name == "inspect" || name == "wait" || name == "send" || name == "logs" {
			ops = append(ops, name)
		}
	}
	if strings.Join(ops, " ") != "wait logs inspect logs send wait logs inspect logs send wait logs" {
		t.Fatal(p.calls)
	}
	for _, bad := range []string{"!AGENT_NOT_FOUND", `{"Id":"native","Archived":true}`, `{"Id":"other"}`, `{"Id":"native","Provider":"a","Status":"idle","Cwd":"missing"}`, fmt.Sprintf(`{"Id":"native","Provider":"a","Cwd":%q,"Status":"running"}`, p.dir)} {
		p.overrides["inspect"] = bad
		if _, _, err = w.forwardTurn(ctx, "second", id, runnerClaimedTask{Instruction: "q", ResumeStrict: true}, nil); !errors.Is(err, errRunnerResumeStrictFailed) || p.count("run") != 1 {
			t.Fatal(err)
		}
	}
	p.overrides["inspect"] = "!AGENT_NOT_FOUND"
	if _, err = fwd.forward(ctx, "first", "q"); err != nil || p.count("run") != 2 {
		t.Fatal(err)
	}
	p.overrides["send"] = "!FAILED"
	if _, _, err = w.forwardTurn(ctx, "new-key", id, runnerClaimedTask{Instruction: "q", ResumeStrict: true}, nil); paseoError(err) == nil || runnerSessions(fwd, "new-key").currentID() != id {
		t.Fatal("lost submitted mapping", err)
	}
}

func TestCrossPlatformCoveragePaseoRunnerExplicitResume(t *testing.T) {
	p := fakePaseo(t)
	f := p.driver(t, true)
	f.sessions.m["chat"] = "previous"
	f.sessions.m["other"] = "native"
	w := runnerWorker{fwd: f}
	run := func(ctx context.Context, id string, strict bool) error {
		task := runnerClaimedTask{Instruction: "q", ResumeSessionID: id, ResumeStrict: strict}
		_, _, err := w.forwardTurn(ctx, "chat", id, task, nil)
		return err
	}
	for _, strict := range []bool{false, true} {
		if err := run(t.Context(), "foreign", strict); !errors.Is(err, errRunnerResumeStrictFailed) {
			t.Fatal(err)
		}
		p.overrides["inspect"] = "!AGENT_NOT_FOUND"
		if err := run(t.Context(), "native", strict); !errors.Is(err, errRunnerResumeStrictFailed) || f.sessionID("chat") != "previous" {
			t.Fatal("missing target changed mapping", err, p.calls)
		}
	}
	if p.count("send")+p.count("run") != 0 || p.count("inspect") != 2 {
		t.Fatal(p.calls)
	}
	p.history = []map[string]string{}
	err := p.cancelWait(t, func(ctx context.Context) error { return run(ctx, "native", false) })
	if !errors.Is(err, context.Canceled) || paseoError(err) != nil || p.count("send native") != 1 || p.count("stop native") != 1 {
		t.Fatal(err, p.calls)
	}
	if f.sessionID("chat") != "native" || loadConvSessionMap(f.sessions.path)["chat"] != "native" {
		t.Fatal("confirmed stop rolled back the submitted session")
	}
}

func TestCrossPlatformCoveragePaseoPermissionCheckTimeout(t *testing.T) {
	p := fakePaseo(t)
	f := p.driver(t, true)
	p.overrides["wait"] = `{"agentId":"native","status":"permission"}`
	first := connectorMessage("first", "start")
	conv := first.ConversationId
	r, _ := runConnectorScenario(t, []*chatbot.BotCallbackDataModel{first}, f, nil, nil, nil, 1)
	if _, blocked := f.blocked.Load("native"); blocked || f.sessionID(conv) != "native" || !strings.Contains(r.payloads[0], "等待授权") {
		t.Fatal(r.payloads, blocked, p.calls)
	}

	p.overrides["inspect"] = "block"
	for i, id := range []string{"second", "after-restart"} {
		if i > 0 {
			f = p.driver(t, true)
		}
		f.timeout = 150 * time.Millisecond
		next := connectorMessage(id, "continue")
		next.ConversationId = conv
		r, _ := runConnectorScenario(t, []*chatbot.BotCallbackDataModel{next}, f, nil, nil, nil, 1)
		reply := r.payloads[0]
		if reply != "（Paseo 会话检查超时，本轮未发送。如有先前任务，请先在 Paseo 中核实状态，勿重复提交。）" || strings.Contains(reply, "已自动重置会话") || strings.Contains(reply, "请重试") {
			t.Fatal(id, reply)
		}
		if p.count("inspect native") != i+1 || p.count("run") != 1 || p.count("send") != 0 || f.sessionID(conv) != "native" || loadConvSessionMap(f.sessions.path)[conv] != "native" {
			t.Fatal(id, p.calls, f.sessions.m)
		}
	}
}

func TestCrossPlatformCoveragePaseoPreSendChecks(t *testing.T) {
	t.Setenv("DWS_AGENT_TIMEOUT_MS", "")
	for _, tc := range []struct {
		op                      string
		blocked, strict, cancel bool
	}{
		{"conv:chat", false, false, false},
		{"agent:native", false, false, false},
		{"logs", false, false, false},
		{"inspect", true, false, false},
		{"inspect", true, false, true},
		{"logs", true, false, false},
		{"logs", true, false, true},
		{"agent:native", false, true, false},
		{"inspect", false, true, false},
		{"inspect", false, true, true},
		{"logs", false, true, false},
		{"logs", false, true, true},
	} {
		t.Run(fmt.Sprintf("%s/blocked=%t/strict=%t/cancel=%t", tc.op, tc.blocked, tc.strict, tc.cancel), func(t *testing.T) {
			p := fakePaseo(t)
			f := p.driver(t, true)
			if !tc.cancel {
				f.timeout = 150 * time.Millisecond
				if tc.op == "logs" {
					f.timeout = 500 * time.Millisecond
				}
			}
			if tc.blocked {
				f.blocked.Store("native", true)
			}
			f.sessions.m["chat"] = "native"
			if tc.strict {
				f.sessions.m["chat"] = "previous"
				f.sessions.m["other"] = "native"
			}
			original := maps.Clone(f.sessions.m)
			saveConvSessionMap(f.sessions.path, original)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if strings.Contains(tc.op, ":") {
				release, err := f.locks.acquire(ctx, tc.op)
				if err != nil {
					t.Fatal(err)
				}
				defer release()
			} else {
				p.overrides[tc.op] = "block"
				if tc.cancel {
					testseam.Swap(t, &paseoCommand, func(ctx context.Context, bin string, args ...string) *exec.Cmd {
						if args[0] == tc.op {
							cancel()
						}
						return p.command(ctx, bin, args...)
					})
				}
			}
			if tc.strict {
				bridge := &fakeRunnerBridge{}
				w := runnerWorker{binding: runnerBinding{Channel: "paseo", BindingID: "node"}, client: bridge, fwd: f}
				w.executeTask(ctx, runnerClaimedTask{TaskID: "task", AssignmentID: "a", SessionKey: "chat", Instruction: "q", ResumeSessionID: "native", ResumeStrict: true})
				want := "PASEO_CHECK_TIMEOUT"
				if tc.cancel {
					want = "CANCELLED"
				}
				if len(bridge.completions) != 1 || bridge.completions[0].ErrorCode != want {
					t.Fatal(bridge.completions, p.calls)
				}
			} else {
				_, err := f.forward(ctx, "chat", "q")
				if tc.cancel {
					if err != context.Canceled {
						t.Fatal(err)
					}
				} else if pe := paseoError(err); pe == nil || pe.Code != paseoCodeCheckTimeout || pe.submitted() || !errors.Is(err, context.DeadlineExceeded) {
					t.Fatal(err)
				}
			}
			if !tc.cancel && !strings.Contains(tc.op, ":") && p.count(tc.op) != 1 {
				t.Fatalf("expected one %s call, got %v", tc.op, p.calls)
			}
			if _, blocked := f.blocked.Load("native"); blocked != tc.blocked || p.count("run")+p.count("send") != 0 || !maps.Equal(f.sessions.m, original) || !maps.Equal(loadConvSessionMap(f.sessions.path), original) {
				t.Fatal(blocked, f.sessions.m, p.calls)
			}
		})
	}
}

func TestCrossPlatformCoveragePaseoCheckTimeoutReporting(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	err := paseoPreSendError(context.DeadlineExceeded)
	if failure := employeeSharedTurnFailure(fmt.Errorf("private: %w", err)); failure == nil || failure.Execution != "failure" || failure.Code != "paseo_check_timeout" || failure.Title != "任务未完成，已保留现有结果" || failure.Reply != err.Error() {
		t.Fatal(failure)
	}
	for _, cancelled := range []bool{false, true} {
		bridge := &fakeRunnerBridge{eventResp: runnerEventData{CancelRequested: cancelled}}
		f := &fakeRunnerProgressForwarder{fn: func(ctx context.Context, _, _ string, emit func(agentProgress)) (string, error) {
			emit(agentProgress{Kind: "progress", Text: "checking"})
			return "", err
		}}
		w := runnerWorker{binding: runnerBinding{Channel: "paseo", BindingID: "node"}, client: bridge, fwd: f}
		w.executeTask(t.Context(), runnerClaimedTask{TaskID: "task", AssignmentID: "a", Instruction: "q"})
		if len(bridge.completions) != 1 {
			t.Fatal(bridge.completions)
		}
		got := bridge.completions[0]
		if cancelled {
			if got.Status != "cancelled" || got.ErrorCode != "CANCELLED" {
				t.Fatal(got)
			}
		} else if got.Status != "failed" || got.ErrorCode != "PASEO_CHECK_TIMEOUT" || got.ErrorMsg != err.Error() {
			t.Fatal(got)
		}
	}
}

func TestCrossPlatformCoveragePaseoConfirmedStopDeadline(t *testing.T) {
	p := fakePaseo(t)
	f := p.driver(t, true)
	p.overrides["wait"] = "block"
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if err := f.wait(ctx, "native"); err != context.DeadlineExceeded || p.count("wait") != 1 || p.count("stop native") != 1 {
		t.Fatal(err, p.calls)
	}
}

func TestCrossPlatformCoveragePaseoSubmittedDeadline(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	err := paseoUnknown(context.DeadlineExceeded)
	f := &resetConnectorForwarder{basicConnectorForwarder: &basicConnectorForwarder{err: err}}
	r, _ := runConnectorScenario(t, []*chatbot.BotCallbackDataModel{connectorMessage("deadline", "q")}, f, nil, nil, nil, 1)
	if len(f.resets) != 0 || r.payloads[0] != "（"+err.Error()+"）" || strings.Contains(r.payloads[0], "重试") {
		t.Fatal(f.resets, r.payloads)
	}
	if failure := employeeSharedTurnFailure(fmt.Errorf("private: %w", err)); failure == nil || failure.Execution != "unknown" || failure.Reply != err.Error() {
		t.Fatal(failure)
	}
	bridge := &fakeRunnerBridge{}
	w := runnerWorker{binding: runnerBinding{Channel: "paseo", BindingID: "node"}, client: bridge, fwd: f}
	w.executeTask(t.Context(), runnerClaimedTask{TaskID: "task", AssignmentID: "a", Instruction: "q"})
	if len(bridge.completions) != 1 || bridge.completions[0].ErrorCode != "PASEO_RESULT_UNKNOWN" || bridge.completions[0].ErrorMsg != err.Error() {
		t.Fatal(bridge.completions)
	}
}
