// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package helpers

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/open-dingtalk/dingtalk-stream-sdk-go/chatbot"
)

func opencode2Fixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	t.Setenv("DWS_AGENT_CMD", "")
	t.Setenv("DWS_CONNECT_NO_INSTALL", "1")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("OC1_VERSION", "1.19.0")
	t.Setenv("OC2_VERSION", "opencode v2.5.1")
	writeShellExecutable(t, dir, "opencode", `echo "$OC1_VERSION"`)
	writeShellExecutable(t, dir, "opencode2", `
        test -z "$DWS_CLIENT_ID$DWS_CLIENT_SECRET$DWS_ACCESS_TOKEN$DWS_TOKEN" || exit 5
        if [ -z "$OPENCODE_PASSWORD" ]; then echo "$OC2_VERSION"; exit 0; fi
        test -n "$OPENCODE_DB" || exit 6
        printf '{"url":"%s"}\n' "$OC2_URL"
        read -r ignored
    `)
	return dir
}

func TestCrossPlatformCoverageOpenCode2ReadOnlyPreviews(t *testing.T) {
	clearChannelEnv(t)
	dir := t.TempDir()
	marker := filepath.Join(dir, "executed")
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	t.Setenv("DWS_CONNECT_NO_INSTALL", "1")
	t.Setenv("OC_PREVIEW_MARKER", marker)
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	path := writeShellExecutable(t, dir, "opencode", `echo started > "$OC_PREVIEW_MARKER"; echo "$OC_ALIAS_VERSION"`)
	if connectCliStatus("opencode2")["installed"] != false {
		t.Fatal("ambiguous alias advertised as v2")
	}
	if err := os.Link(path, testExecutablePath(dir, "opencode2")); err != nil {
		t.Fatal(err)
	}
	if connectCliStatus("opencode")["installed"] != true || !strings.Contains(connectCliStatus("opencode2")["installHint"].(string), "候选路径") {
		t.Fatal("a shared path cannot establish the version")
	}
	for _, name := range []string{"opencode", "opencode2"} {
		if _, _, err := runDevDomainErrorCase(t, &captureRunner{}, "dev", "connect", "--channel", name, "--unified-app-id", "fixture", "--dry-run"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := execRunnerCommandForTest(t, "detect"); err != nil {
		t.Fatal(err)
	}
	if out, err := execRunnerCommandForTest(t, "connect", "--type", "dq", "--channel", "auto", "--dry-run"); err != nil || !strings.Contains(out, `"channel": "opencode"`) {
		t.Fatalf("auto preview %v %s", err, out)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("read-only probe executed a candidate: %v", err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+filepath.Dir(sh))
	for version, want := range map[string]string{"v1.19.0": "opencode", "opencode v2.5.1": "opencode2"} {
		t.Setenv("OC_ALIAS_VERSION", version)
		if got, err := resolveRunnerChannel(newRunnerConnectCommand()); err != nil || got != want {
			t.Fatalf("auto channel for %s = %q, %v", version, got, err)
		}
	}
}

func TestCrossPlatformCoverageOpenCode2Wiring(t *testing.T) {
	clearChannelEnv(t)
	dir := opencode2Fixture(t)
	for _, channel := range []string{"auto", "invalid"} {
		_, _, err := runDevDomainErrorCase(t, &captureRunner{}, "dev", "connect", "--channel", channel)
		requireDevValidationError(t, err, "opencode2")
	}
	if _, err := resolveRunnerChannel(newRunnerConnectCommand()); err != nil {
		t.Fatalf("no installed agent found: %v", err)
	}
	for _, k := range []string{"DWS_CLIENT_ID", "DWS_CLIENT_SECRET", "DWS_ACCESS_TOKEN", "DWS_TOKEN", "OPENCODE_PASSWORD", "OPENCODE_SERVER_PASSWORD", "OPENCODE_DB"} {
		t.Setenv(k, "private")
	}
	v2 := agentSpecs["opencode2"]
	if _, ok := connectChannels["opencode2"]; !ok || !slices.Contains(digitalEmployeeChannels(), "opencode2") || !slices.Contains(runnerSupportedChannels(), "opencode2") || !slices.Equal(runnerChannelCapabilities("opencode2"), []string{runnerCapStreaming, runnerCapCancel}) {
		t.Fatal("missing entry point")
	}
	if strings.Join(v2.install, " ") != "npm i -g @opencode/cli" || !strings.Contains(v2.hint, "@opencode/cli") || v2.modelFlag != "--model" || agentSpecs["opencode"].install[3] != "opencode-ai" {
		t.Fatal("installer mismatch")
	}
	if buildConnectPlan("opencode2", "", "")["method"] != "stream-bridge-opencode2-server" || connectAgentOptionsPayload("opencode2", connectAgentOptions{Memory: true})["memory"] != "per-conversation-opencode2-server" || connectAgentOptionsPayload("opencode2", connectAgentOptions{})["memory"] != "disabled" {
		t.Fatal("preview")
	}
	t.Setenv("DWS_AGENT_CHANNEL", "opencode2")
	if out, err := execRunnerCommandForTest(t, "detect", "--format", "json"); err != nil || !strings.Contains(out, `"detectedChannel": "opencode2"`) {
		t.Fatalf("detect: %v %s", err, out)
	}
	preview, err := execRunnerCommandForTest(t, "connect", "--type", "dq", "--channel", "opencode2", "--dry-run")
	if err != nil || !strings.Contains(preview, `"channel": "opencode2"`) || !strings.Contains(preview, `"permissionMode": "ask"`) || !strings.Contains(preview, `"streaming"`) || !strings.Contains(preview, `"cancel"`) {
		t.Fatalf("runner preview: %v %s", err, preview)
	}
	if got := connectCliStatus("opencode2")["path"]; got != testExecutablePath(dir, "opencode2") {
		t.Fatalf("unexpected v2 path %v", got)
	}
	one, err := forwarderForChannel("opencode", "same", connectAgentOptions{Memory: true})
	if err != nil {
		t.Fatal(err)
	}
	two, err := forwarderForChannel("opencode2", "same", connectAgentOptions{Memory: true, PrivateDiagnostics: true, Model: "provider/model/sub#fast"})
	if err != nil {
		t.Fatal(err)
	}
	f := two.(*opencode2Forwarder)
	defer f.close()
	if !f.canStream() || !strings.Contains(f.label(), "opencode2") || f.model["variant"] != "fast" || f.model["id"] != "model/sub" || f.sessions.path == one.(*opencodeForwarder).sessions.path || f.db == "opencode.db" {
		t.Fatal("v1/v2 isolation or model contract")
	}
	if _, err := newLocalAgentForwarder("opencode2", "", connectAgentOptions{Command: "unsafe"}); err == nil {
		t.Fatal("exec fallback")
	}
	if f, err := newLocalAgentForwarder("opencode2", "", connectAgentOptions{Model: "no-provider"}); err == nil || f != nil {
		t.Fatal("invalid model accepted")
	}
	for _, v := range []string{"v1.2.3", "garbage 2.5.1", "v2", "v2.1.0\n1.0.0", "opencode v1.2.3", ""} {
		if opencode2Version.MatchString(v) {
			t.Fatalf("accepted version %q", v)
		}
	}
	for _, v := range []string{"2.5.1", "opencode v2.0.0-beta.1", "v10.0.0+build"} {
		if !opencode2Version.MatchString(v) {
			t.Fatal(v)
		}
	}
	t.Setenv("OC2_VERSION", "unknown")
	if _, _, err := resolveExecAgent("opencode2"); err == nil {
		t.Fatal("v1 accepted")
	}
	t.Setenv("OC1_VERSION", "opencode v2.5.1")
	if argv, _, err := resolveExecAgent("opencode2"); err != nil || argv[0] != testExecutablePath(dir, "opencode") {
		t.Fatalf("alias %v %v", argv, err)
	}
	if _, _, err := resolveExecAgent("opencode"); err == nil {
		t.Fatal("v2 selected for v1")
	}
	if got := opencode2Executable(filepath.Join(dir, "opencode2.CMD")); got != filepath.Join(dir, "node_modules", "@opencode", "cli", "bin", "opencode.exe") {
		t.Fatal(got)
	}
	t.Setenv("OC1_VERSION", "1.0.0")
	t.Setenv("DWS_CONNECT_NO_INSTALL", "")
	// The installer fixture never touches global npm state.
	writeShellExecutable(t, dir, "npm", `exit 0`)
	if _, _, err := resolveExecAgent("opencode2"); err == nil {
		t.Fatal("install without a verified binary")
	}
	if err := os.MkdirAll(filepath.Join(opencode2Prefix(), "bin"), 0700); err != nil {
		t.Fatal(err)
	}
	bin := writeShellExecutable(t, filepath.Join(opencode2Prefix(), "bin"), "opencode2", `echo v2.5.1`)
	if got, _, err := resolveExecAgent("opencode2"); err != nil || got[0] != bin {
		t.Fatalf("independent prefix: %v %v", got, err)
	}
}

func TestCrossPlatformCoverageOpenCode2Events(t *testing.T) {
	const admit = `data: {"type":"session.inbox.delivered","data":{"sessionID":"ses_x","inboxID":"msg_x"}}` + "\n\n"
	frame := func(typ, extra string) string {
		return fmt.Sprintf("data: {\"type\":%q,\"data\":{\"sessionID\":\"ses_x\"%s}}\r\n\r\n", typ, extra)
	}
	run := func(raw string, emit func(agentProgress)) (string, error) {
		scanner := bufio.NewScanner(strings.NewReader(raw))
		scanner.Buffer(nil, 5<<20)
		return readOpencode2Turn(t.Context(), scanner, "ses_x", "msg_x", emit)
	}
	raw := ": heartbeat\n\n" + frame("session.execution.interrupted", "") + frame("session.execution.failed", "") + frame("session.text.ended", `,"text":"old"`) + admit +
		"data: {\"type\":\"session.text.delta\",\ndata: \"data\":{\"sessionID\":\"ses_other\",\"delta\":\"private\"}}\n\n" +
		frame("session.reasoning.delta", `,"delta":"private"`) + frame("session.instructions.updated", `,"delta":{"value":"private"}`) +
		frame("session.tool.input.started", `,"id":"a","name":"read","input":"private"`) +
		frame("session.tool.called", `,"id":"a"`) + frame("session.tool.success", `,"id":"a","content":"private"`) +
		frame("session.tool.called", `,"id":"b"`) + frame("session.tool.failed", `,"id":"b","error":"private"`) +
		frame("session.text.delta", `,"delta":"你"`) + frame("session.text.delta", `,"delta":"好"`) + frame("session.text.ended", `,"text":"你好"`) +
		frame("session.text.ended", `,"ordinal":1,"text":"！"`) + frame("session.execution.succeeded", "")
	var events []agentProgress
	reply, err := run(raw, func(p agentProgress) { events = append(events, p) })
	if err != nil || reply != "你好！" || len(events) != 7 || events[0].Text != "文件读取" || events[1].Status != "completed" || events[3].Status != "failed" || events[5].Text != "你好" || strings.Contains(fmt.Sprint(events), "private") {
		t.Fatalf("%q %v %+v", reply, err, events)
	}
	for _, bad := range []string{
		"data: not-json\n\n", "data: " + strings.Repeat("x", 4<<20) + "\n\n", admit, admit + frame("session.text.delta", `,"delta":{}`),
		admit + frame("session.execution.interrupted", ""), admit + frame("session.execution.failed", `,"error":"private"`),
		admit + frame("session.inbox.delivered", `,"inboxID":"another"`), frame("permission.asked", ""), frame("form.created", `,"form":{"sessionID":"ses_x"}`),
	} {
		if out, err := run(bad, nil); err == nil || out != "" || strings.Contains(err.Error(), "private") {
			t.Fatalf("protocol accepted or leaked: %s %v", out, err)
		}
	}
	if _, err := run(frame("session.inbox.cancelled", `,"inboxID":"msg_x"`), nil); !errors.Is(err, errRunnerBackend) {
		t.Fatal(err)
	}
	if reply, err := run(admit+frame("session.execution.succeeded", ""), nil); err != nil || reply == "" {
		t.Fatal("empty completion")
	}
	if _, err := run(frame("session.execution.failed", ""), nil); !errors.Is(err, errRunnerBackend) {
		t.Fatal(err)
	}
	if _, err := run(frame("session.execution.started", "")+frame("session.execution.failed", "")+admit+frame("session.execution.succeeded", ""), nil); !errors.Is(err, errRunnerBackend) {
		t.Fatalf("missed failure before delivery: %v", err)
	}
}

func TestCrossPlatformCoverageOpenCode2Startup(t *testing.T) {
	ctx := t.Context()
	for _, opts := range []connectAgentOptions{{WorkDir: filepath.Join(t.TempDir(), "missing")}, {Model: "wrong"}, {Model: "x/y#"}, {Model: "x#/y"}} {
		if _, err := newOpencode2Forwarder("bin", 0, opts, ""); err == nil {
			t.Fatal("bad config")
		}
	}
	bin := filepath.Join(t.TempDir(), "missing")
	cmd := exec.Command(bin)
	cmd.Stdin = strings.NewReader("")
	if _, err := startOpencode2(ctx, cmd); err == nil {
		t.Fatal("pre-bound stdin")
	}
	if _, err := startOpencode2(ctx, exec.Command(bin)); err == nil {
		t.Fatal("missing executable")
	}
	a := opencode2Announcement{ready: make(chan string, 1)}
	if _, err := a.Write(bytes.Repeat([]byte{'a'}, 4097)); err == nil {
		t.Fatal("oversized announcement")
	}
	for _, s := range []string{"https://remote:12", "http://127.0.0.1:42@attacker", "http://127.0.0.1:3/path", "http://localhost:1", "http://[::]:12"} {
		if opencode2LocalURL.MatchString(s) {
			t.Fatal(s)
		}
	}
	for _, body := range []string{`exit 1`, `echo '{"url":"http://remote:5333"}'; read -r x`} {
		stub := writeShellExecutable(t, t.TempDir(), "oc", body)
		if _, err := startOpencode2(ctx, exec.Command(stub)); err == nil {
			t.Fatal("unexpected handshake")
		}
	}
	waited, cancel := context.WithCancel(ctx)
	cancel()
	stub := writeShellExecutable(t, t.TempDir(), "oc", "read -r x")
	if _, err := startOpencode2(waited, exec.Command(stub)); !errors.Is(err, context.Canceled) {
		t.Fatalf("startup: %v", err)
	}
	f, _ := newOpencode2Forwarder(bin, 0, connectAgentOptions{Memory: true}, "")
	if _, err := f.ensure(waited); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := f.forward(ctx, "", "x"); err == nil {
		t.Fatal("missing executable")
	}
	if _, err := f.forward(waited, "", "x"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	f.sessions.m["x"] = "ses_test"
	if err := f.clearSession(ctx, "x"); err == nil {
		t.Fatal("clear failed server")
	}
	if err := f.clearSession(ctx, "y"); err != nil {
		t.Fatal(err)
	}
	f.sessions.m["x"] = "../bad"
	if err := f.clearSession(ctx, "x"); err == nil {
		t.Fatal("clear unsafe ID")
	}
	_ = f.close()
	f.resetSession("x")
	if f.prepare(ctx) == nil || f.clearSession(ctx, "x") == nil {
		t.Fatal("closed accepted work")
	}
}

func TestCrossPlatformCoverageOpenCode2Turns(t *testing.T) {
	dir := opencode2Fixture(t)
	var created, deleted, interrupted, patches, models, health atomic.Int32
	var stale, restricted, failDelete, failInterrupt, busy, queued atomic.Bool
	var cancelledInbox, submissions atomic.Int32
	type prompt struct {
		ID, Text string
		Files    []map[string]string
	}
	prompts := make(chan prompt, 1)
	started := make(chan bool, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pw, ok := r.BasicAuth()
		if !ok || user != "opencode" || pw == "" {
			t.Error("missing Basic auth")
			w.WriteHeader(401)
			return
		}
		path := strings.TrimPrefix(r.URL.Path, "/api")
		switch {
		case path == "/info":
			health.Add(1)
			fmt.Fprint(w, `{"version":"2.5.1","pid":1}`)
		case path == "/session" || r.Method == "PATCH":
			var spec struct {
				Model       map[string]string
				Permissions []map[string]string
			}
			if err := json.NewDecoder(r.Body).Decode(&spec); err != nil {
				t.Error(err)
			}
			if spec.Permissions[0]["effect"] != "deny" || (len(spec.Permissions) == 1) != restricted.Load() {
				t.Errorf("permissions: %v", spec.Permissions)
			}
			if r.Method == "PATCH" {
				patches.Add(1)
				w.WriteHeader(204)
				return
			}
			if spec.Model["id"] != "m" {
				t.Errorf("model %v", spec.Model)
			}
			created.Add(1)
			fmt.Fprint(w, `{"data":{"id":"ses_native"}}`)
		case path == "/session/ses_native" && r.Method == "GET":
			if stale.Load() {
				w.WriteHeader(404)
				fmt.Fprint(w, `{"_tag":"SessionNotFoundError"}`)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"id": "ses_native", "location": map[string]string{"directory": dir}}})
		case path == "/session/ses_native/model":
			models.Add(1)
			w.WriteHeader(204)
		case path == "/session/active":
			if busy.Load() {
				fmt.Fprint(w, `{"data":{"ses_native":{"type":"running"}}}`)
			} else {
				fmt.Fprint(w, `{"data":{"ses_other":{"type":"running"}}}`)
			}
		case path == "/session/ses_native/inbox":
			if queued.Load() {
				fmt.Fprint(w, `{"data":[{}]}`)
			} else {
				fmt.Fprint(w, `{"data":[]}`)
			}
		case strings.HasPrefix(path, "/session/ses_native/inbox/msg_") && r.Method == "DELETE":
			cancelledInbox.Add(1)
			w.WriteHeader(204)
		case path == "/session/ses_native/prompt":
			submissions.Add(1)
			var p prompt
			if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
				t.Error(err)
			}
			if p.Text == "file" && (len(p.Files) != 1 || !strings.HasPrefix(p.Files[0]["uri"], "file:///") || !strings.Contains(p.Files[0]["uri"], "%23")) {
				t.Errorf("file transport %v", p.Files)
			}
			fmt.Fprintf(w, `{"data":{"id":%q,"sessionID":"ses_native"}}`, p.ID)
			prompts <- p
		case path == "/event":
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"type\":\"server.connected\"}\n\n")
			w.(http.Flusher).Flush()
			var p prompt
			select {
			case p = <-prompts:
			case <-r.Context().Done():
				return
			}
			if p.Text == "hold" {
				started <- true
				<-r.Context().Done()
				return
			}
			fmt.Fprintf(w, "data: {\"type\":\"session.inbox.delivered\",\"data\":{\"sessionID\":\"ses_native\",\"inboxID\":%q}}\n\n", p.ID)
			fmt.Fprint(w, `data: {"type":"session.tool.called","data":{"id":"call","sessionID":"ses_native"}}

data: {"type":"session.text.delta","data":{"sessionID":"ses_native","delta":"ok"}}

data: {"type":"session.execution.succeeded","data":{"sessionID":"ses_native"}}

`)
		case path == "/session/ses_native/interrupt":
			interrupted.Add(1)
			if failInterrupt.Load() {
				busy.Store(true)
				w.WriteHeader(503)
				return
			}
			w.WriteHeader(200)
		case path == "/session/ses_native" && r.Method == "DELETE":
			if failDelete.Load() {
				w.WriteHeader(500)
				return
			}
			deleted.Add(1)
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected route %s %s", r.Method, path)
			w.WriteHeader(400)
		}
	}))
	defer srv.Close()
	t.Setenv("OC2_URL", srv.URL)
	opts := connectAgentOptions{WorkDir: dir, Memory: true, Model: "p/m", PrivateDiagnostics: true, Timeout: 10 * time.Second}
	ctx := t.Context()
	agent, err := newLocalAgentForwarder("opencode2", "employee", opts)
	if err != nil {
		t.Fatal(err)
	}
	f := agent.(*opencode2Forwarder)
	defer f.close()
	if err := prepareEmployeeForwarder(ctx, f); err != nil || created.Load() != 0 || health.Load() != 1 {
		t.Fatalf("preflight %v", err)
	}
	var answers, tools []string
	sink := func(p agentProgress) {
		if p.Kind == "tool" {
			tools = append(tools, p.Status)
		} else {
			answers = append(answers, p.Text)
		}
	}
	ctx = context.WithValue(ctx, agentProgressKey{}, sink)
	if got, err := forwardEmployeeTurn(ctx, f, "a", "hello"); err != nil || got != "ok" || runnerSessions(f, "a").currentID() != "ses_native" {
		t.Fatalf("first %q %v", got, err)
	}
	file := filepath.Join(dir, "file #.txt")
	if err := os.WriteFile(file, []byte("text"), 0600); err != nil {
		t.Fatal(err)
	}
	files := []connectMediaAttachment{{LocalPath: file}}
	got, err := forwardConnectTurn(ctx, f, "a", "file", files, func(s string) { answers = append(answers, s) })
	if err != nil || got != "ok" || !slices.Equal(answers, []string{"ok", "ok"}) || len(tools) != 4 || models.Load() != 1 || patches.Load() != 1 {
		t.Fatalf("stream %q %v %v %v", got, err, answers, tools)
	}
	if text, got := opencode2Files(file, []connectMediaAttachment{{LocalPath: file, MediaType: "video"}, {LocalPath: dir}}); len(got) != 0 || strings.Contains(text, file) {
		t.Fatalf("unsafe file: %q %v", text, got)
	}
	if _, err := forwardEmployeeTurn(ctx, f, "a", "/new"); err != nil || runnerSessions(f, "a").currentID() != "" || deleted.Load() != 0 {
		t.Fatal("reset")
	}
	if _, err := f.forwardWithAttachments(ctx, "a", "file", files); err != nil {
		t.Fatal(err)
	}
	failDelete.Store(true)
	if err := f.clearSession(ctx, "a"); err == nil || runnerSessions(f, "a").currentID() == "" {
		t.Fatal("lost mapping on failed delete")
	}
	t.Run("robot clear failure", func(t *testing.T) {
		robot, err := newOpencode2Forwarder(f.bin, 0, opts, "robot")
		if err != nil {
			t.Fatal(err)
		}
		defer robot.close()
		if err := robot.prepare(ctx); err != nil {
			t.Fatal(err)
		}
		msg := connectorMessage("clear", "/clear")
		robot.sessions.m[msg.ConversationId] = "ses_native"
		replier, _ := runConnectorScenario(t, []*chatbot.BotCallbackDataModel{msg}, robot, nil, nil, nil, 1)
		if robot.sessionID(msg.ConversationId) != "ses_native" || !strings.Contains(replier.payloads[0], "已保留会话关联") {
			t.Fatalf("failed deletion reply: %q", replier.payloads[0])
		}
	})
	failDelete.Store(false)
	if _, err := forwardEmployeeTurn(ctx, f, "a", "/clear"); err != nil || deleted.Load() != 1 || runnerSessions(f, "a").currentID() != "" {
		t.Fatal("clear")
	}
	// Restart a dead private process without repeating a submitted prompt.
	beforeRestart := health.Load()
	_ = f.server.stdin.Close()
	<-f.server.done
	if err := f.server.json(ctx, "GET", "/info", nil, nil); err == nil {
		t.Fatal("request after process exit")
	}
	if err := f.prepare(ctx); err != nil || health.Load() != beforeRestart+1 {
		t.Fatalf("restart %v", err)
	}
	_ = f.close()

	restricted.Store(true)
	runner, err := runnerNewForwarder(ctx, runnerBinding{Channel: "opencode2", Options: opts, BindingID: "local"})
	if err != nil {
		t.Fatal(err)
	}
	rf := runner.(*opencode2Forwarder)
	defer rf.close()
	worker := runnerWorker{fwd: rf}
	task := runnerClaimedTask{Instruction: "ask"}
	reply, id, err := worker.forwardTurn(ctx, "key", "", task, nil)
	if err != nil || reply != "ok" || id != "ses_native" {
		t.Fatalf("reported ID %q %v", id, err)
	}
	task.ResumeStrict = true
	_, resumed, err := worker.forwardTurn(ctx, "other", id, task, nil)
	if err != nil || resumed != id {
		t.Fatalf("resume %q %v", resumed, err)
	}
	stale.Store(true)
	before := created.Load()
	if _, _, err := worker.forwardTurn(ctx, "other", id, task, nil); !errors.Is(err, errRunnerResumeStrictFailed) || created.Load() != before {
		t.Fatalf("strict stale: %v", err)
	}
	if _, err := rf.forward(ctx, "other", "rebuild"); err != nil || created.Load() != before+1 {
		t.Fatal("missing soft rebuild", err)
	}
	stale.Store(false)
	failInterrupt.Store(true)
	rf.timeout = 1 * time.Second
	if _, err := rf.forward(ctx, "key", "hold"); !errors.Is(err, context.DeadlineExceeded) || interrupted.Load() != 1 || cancelledInbox.Load() != 1 {
		t.Fatalf("timeout %v", err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("timeout before admission")
	}
	rf.timeout = 0
	failInterrupt.Store(false)
	previous, permissions := submissions.Load(), patches.Load()
	for _, blocked := range []string{"active", "queued"} {
		if _, err := rf.forward(ctx, "key", blocked); !errors.Is(err, errRunnerBackend) || submissions.Load() != previous || patches.Load() != permissions {
			t.Fatalf("reused %s session after failed interrupt: %v", blocked, err)
		}
		busy.Store(false)
		queued.Store(true)
	}
	queued.Store(false)
	finished := make(chan error, 1)
	go func() { _, err := rf.forward(ctx, "key", "hold"); finished <- err }()
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("prompt not admitted")
	}
	if err := rf.close(); err != nil {
		t.Fatal(err)
	}
	if err := <-finished; !errors.Is(err, context.Canceled) || interrupted.Load() != 2 {
		t.Fatalf("close %v", err)
	}
	opts.Yolo = true
	opts.Memory = false
	runner, err = runnerNewForwarder(ctx, runnerBinding{Channel: "opencode2", Options: opts})
	if err != nil {
		t.Fatal(err)
	}
	yf := runner.(*opencode2Forwarder)
	defer yf.close()
	if yf.restrictRunner || yf.permissions()[0]["effect"] != "allow" || yf.sessions != nil || yf.db != ":memory:" {
		t.Fatal("yolo stateless mode")
	}
}

func TestCrossPlatformCoverageOpenCode2Errors(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	f, err := newOpencode2Forwarder("oc", 0, connectAgentOptions{WorkDir: dir}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer f.cancel()
	// Switch the mock HTTP response without injecting package-global seams.
	var mode atomic.Value
	mode.Store("bad")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load().(string) {
		case "bad":
			fmt.Fprint(w, "not JSON")
		case "missing":
			w.WriteHeader(404)
			fmt.Fprint(w, `{"_tag":"LocationNotFoundError","message":"private"}`)
		case "wrong":
			fmt.Fprint(w, `{"data":{"id":"../wrong"}}`)
		case "active-error":
			if r.URL.Path == "/api/session/active" {
				w.WriteHeader(503)
				return
			}
			fmt.Fprint(w, `{"data":[]}`)
		case "patch":
			if r.URL.Path == "/api/session/ses_ok/inbox" {
				fmt.Fprint(w, `{"data":[]}`)
				return
			}
			if r.URL.Path == "/api/session/active" {
				fmt.Fprint(w, `{"data":{}}`)
				return
			}
			if r.Method == "PATCH" {
				w.WriteHeader(400)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"id": "ses_ok", "location": map[string]string{"directory": dir}}})
		case "ack", "denied":
			if r.URL.Path == "/api/event" {
				fmt.Fprint(w, "data: {\"type\":\"server.connected\"}\n\n")
				return
			}
			if mode.Load() == "denied" {
				w.WriteHeader(403)
				return
			}
			fmt.Fprint(w, `{"data":{"id":"another"}}`)
		case "redirect":
			http.Redirect(w, r, "/private", 302)
		default:
			w.WriteHeader(401)
		}
	}))
	defer srv.Close()
	s := &opencode2Server{base: srv.URL, http: srv.Client()}
	f.server = s
	if _, err := s.request(ctx, "GET", "/bad", make(chan bool)); err == nil {
		t.Fatal("invalid request")
	}
	if _, err := s.request(ctx, "GET", "/%", nil); err == nil {
		t.Fatal("unsafe path")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.request(cancelled, "GET", "/info", nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := f.session(ctx, s, "ses_ok"); err == nil {
		t.Fatal("malformed response")
	}
	if _, err := f.session(ctx, s, "../bad"); err == nil {
		t.Fatal("invalid session ID")
	}
	mode.Store("wrong")
	if _, err := f.session(ctx, s, ""); err == nil {
		t.Fatal("invalid new ID")
	}
	if _, err := f.session(ctx, s, "ses_ok"); !errors.Is(err, errRunnerResumeStrictFailed) {
		t.Fatal("wrong ID")
	}
	for _, response := range []string{"active-error", "missing"} {
		mode.Store(response)
		if err := s.requireIdle(ctx, "ses_ok"); !errors.Is(err, errRunnerBackend) {
			t.Fatal(err)
		}
	}
	if _, err := f.session(ctx, s, "ses_ok"); errors.Is(err, errOpencode2Missing) || !errors.Is(err, errRunnerBackend) || strings.Contains(err.Error(), "private") {
		t.Fatal(err)
	}
	if _, err := f.forward(ctx, "c", ""); err == nil {
		t.Fatal("create failed")
	}
	mode.Store("patch")
	if _, err := f.session(ctx, s, "ses_ok"); err == nil {
		t.Fatal("failed to reapply permissions")
	}
	if _, err := f.forward(ctx, "c", "ask"); err == nil {
		t.Fatal("invalid SSE handshake")
	}
	for _, response := range []string{"unauthorized", "ack", "denied"} {
		mode.Store(response)
		if _, err := s.prompt(ctx, "ses_ok", "", nil, nil); err == nil {
			t.Fatalf("unexpected success %s", response)
		}
	}
	mode.Store("redirect")
	t.Setenv("OC2_URL", srv.URL)
	stub := writeShellExecutable(t, t.TempDir(), "oc", `printf '{"url":"%s"}\n' "$OC2_URL"; read -r x`)
	if _, err := startOpencode2(ctx, exec.Command(stub)); !errors.Is(err, errRunnerBackend) || !strings.Contains(err.Error(), "302") {
		t.Fatalf("redirect %v", err)
	}
	f.sessions = newConvSessions("")
	f.sessions.m["x"] = "ses_ok"
	release, _ := f.locks.acquire(ctx, "session:ses_ok")
	defer release()
	if _, err := f.session(context.WithValue(ctx, runnerTurnKey{}, runnerTurn{strictID: "ses_other"}), s, "ses_ok"); !errors.Is(err, errRunnerResumeStrictFailed) {
		t.Fatal(err)
	}
	wait, stop := context.WithTimeout(ctx, 25*time.Millisecond)
	defer stop()
	if err := f.clearSession(wait, "x"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	f.timeout = 25 * time.Millisecond
	if _, err := f.forward(ctx, "x", ""); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waiting for session: %v", err)
	}
	// A non-cooperative child that keeps its stdin open is killed and reaped.
	cmd := exec.Command(writeShellExecutable(t, t.TempDir(), "oc", "read -r ignored"))
	pipe, _ := cmd.StdinPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer pipe.Close()
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	wrongPipe, writer := io.Pipe()
	defer wrongPipe.Close()
	(&opencode2Server{cmd: cmd, stdin: writer, http: srv.Client(), done: done}).stop()
	if cmd.ProcessState == nil {
		t.Fatal("child not reaped")
	}
}
