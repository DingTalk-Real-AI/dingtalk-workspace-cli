// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package helpers

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestRunnerCodexStrictResumeLive(t *testing.T) {
	if os.Getenv("DWS_RUNNER_CODEX_LIVE") != "1" {
		t.Skip("requires local Codex")
	}
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	b := runnerBinding{BindingID: "test-runner", Channel: "codex", Options: connectAgentOptions{Memory: true, WorkDir: t.TempDir(), CodexInitialPermissionMode: "ask"}}
	channel, err := runnerNewForwarder(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	bridge := &fakeRunnerBridge{}
	w := &runnerWorker{binding: b, client: bridge, fwd: channel}
	for i, token := range []string{"DWS_LOCAL_A7", "DWS_LOCAL_B8"} {
		task := runnerClaimedTask{TaskID: token, AssignmentID: token, SessionKey: token, Instruction: "不要调用工具，不要读写文件，只返回这串文本：" + token}
		if i > 0 {
			task.ResumeSessionID = bridge.completions[0].Meta.ExternalSessionID
			task.ResumeStrict = true
		}
		w.executeTask(ctx, task)
		if len(bridge.completions) != i+1 {
			t.Fatal("missing completion")
		}
		reply := bridge.completions[i]
		if reply.Status != "completed" || strings.TrimSpace(reply.OutputText) != token || reply.Meta.ExternalSessionID == "" || i > 0 && reply.Meta.ExternalSessionID != task.ResumeSessionID {
			t.Fatalf("turn %d: status=%s error=%s expected text=%v", i+1, reply.Status, reply.ErrorCode, reply.OutputText == token)
		}
	}
}

// 显式启用后使用真实 app-server 和无工具回合，验证跨进程恢复及人工权限变化。
func TestEmployeeCodexPermissionInheritanceLive(t *testing.T) {
	if os.Getenv("DWS_CODEX_PERMISSION_LIVE") != "1" {
		t.Skip("set DWS_CODEX_PERMISSION_LIVE=1 to run real local Codex turns")
	}
	bin, err := exec.LookPath("codex")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	// 模拟本机默认完全访问；只改本测试子进程 argv，不改用户配置。
	testseam.Swap(t, &codexExecCommandContext, func(ctx context.Context, bin string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, bin, append(args, "-c", `sandbox_mode="danger-full-access"`)...)
	})
	work := t.TempDir()
	open := func() *codexAppServerClient {
		c, err := newCodexAppServerClient(ctx, bin, nil, work)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(c.close)
		if err := c.initialize(ctx); err != nil {
			t.Fatal(err)
		}
		return c
	}
	call := func(c *codexAppServerClient, method string, params map[string]any) json.RawMessage {
		id := c.requestID()
		if err := c.send(map[string]any{"id": id, "method": method, "params": params}); err != nil {
			t.Fatal(err)
		}
		raw, err := c.waitResponse(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	c := open()
	thread, err := c.startThread(ctx, map[string]any{"cwd": work, "sandbox": "workspace-write", "approvalPolicy": "on-request", "approvalsReviewer": "user"})
	if err != nil {
		t.Fatal(err)
	}
	const prompt = "这是本地权限继承测试。不要调用任何工具，不要读写文件，不要创建子任务，只回复 C9_P_LOCAL_OK。"
	if _, err := c.runTurn(ctx, thread, prompt, nil, nil); err != nil {
		t.Fatal(err)
	}
	c.close()
	f := &codexAppServerForwarder{bin: bin, workDir: work, sessions: newCodexThreadSessions(""), developerInstructions: "仅执行用户明确授权的本地测试。"}
	f.sessions.setThreadID("test", thread)
	for _, tc := range []struct{ mode, policy, reviewer string }{
		{"workspaceWrite", "on-request", "user"},
		{"dangerFullAccess", "never", "user"},
		{"readOnly", "on-request", "user"},
		{"workspaceWrite", "on-request", "auto_review"},
	} {
		c = open()
		params, err := c.employeeResumeParams(ctx, thread)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.resumeThread(ctx, params); err != nil {
			t.Fatal(err)
		}
		call(c, "thread/settings/update", map[string]any{"threadId": thread, "sandboxPolicy": map[string]string{"type": tc.mode}, "approvalPolicy": tc.policy, "approvalsReviewer": tc.reviewer})
		if _, err := c.runTurn(ctx, thread, prompt, nil, nil); err != nil {
			t.Fatal(err)
		}
		c.close()
		answer, err := f.forward(ctx, "test", prompt)
		if err != nil || !strings.Contains(answer, "C9_P_LOCAL_OK") {
			t.Fatalf("真实续接失败: %q %v", answer, err)
		}
		c = open()
		params, err = c.employeeResumeParams(ctx, thread)
		if err != nil {
			t.Fatal(err)
		}
		raw := call(c, "thread/resume", params)
		var actual struct {
			Approval string                `json:"approvalPolicy"`
			Reviewer string                `json:"approvalsReviewer"`
			Sandbox  struct{ Type string } `json:"sandbox"`
		}
		if json.Unmarshal(raw, &actual) != nil || actual.Sandbox.Type != tc.mode || actual.Approval != tc.policy || actual.Reviewer != tc.reviewer {
			t.Fatalf("恢复权限改变: %+v, expected %+v", actual, tc)
		}
		c.close()
		t.Logf("thread=%s sandbox=%s approval=%s reviewer=%s preserved", thread, tc.mode, tc.policy, tc.reviewer)
	}
}

// 离线真机协议验证：在隔离 CODEX_HOME 中开启 sandbox_workspace_write.network_access = true，
// 验证 Runner 的 auto-review 首轮与跨进程 resume 均保持 auto_review + networkAccess=true，
// 且原会话被改为 dangerFullAccess 时 resume 仍强制收敛回 workspaceWrite。
func TestRunnerCodexAutoReviewAndNetworkResumeProtocolLive(t *testing.T) {
	if os.Getenv("DWS_RUNNER_CODEX_LIVE") != "1" {
		t.Skip("requires local Codex")
	}
	bin, err := exec.LookPath("codex")
	if err != nil {
		t.Fatal(err)
	}
	codexHome := t.TempDir()
	cfg := "[sandbox_workspace_write]\nnetwork_access = true\nexclude_tmpdir_env_var = false\nexclude_slash_tmp = false\n"
	if err := os.WriteFile(codexHome+"/config.toml", []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", codexHome)
	work := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	open := func() *codexAppServerClient {
		c, err := newCodexAppServerClient(ctx, bin, nil, work)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.initialize(ctx); err != nil {
			c.close()
			t.Fatal(err)
		}
		return c
	}

	f := &codexAppServerForwarder{
		bin:                   bin,
		workDir:               work,
		developerInstructions: runnerCodexDeveloperInstructions,
		initialPermissionMode: "auto-review",
		sessions:              newCodexThreadSessions(""),
	}

	c1 := open()
	startID := c1.requestID()
	if err := c1.send(map[string]any{"id": startID, "method": "thread/start", "params": f.threadParams("")}); err != nil {
		c1.close()
		t.Fatal(err)
	}
	startRaw, err := c1.waitResponse(ctx, startID)
	if err != nil {
		c1.close()
		t.Fatal(err)
	}
	var startRes struct {
		Thread   struct{ ID string } `json:"thread"`
		Approval string              `json:"approvalPolicy"`
		Reviewer string              `json:"approvalsReviewer"`
		Sandbox  struct {
			Type          string `json:"type"`
			NetworkAccess bool   `json:"networkAccess"`
		} `json:"sandbox"`
	}
	if err := json.Unmarshal(startRaw, &startRes); err != nil || startRes.Thread.ID == "" {
		c1.close()
		t.Fatalf("start parse failed: %v raw=%s", err, startRaw)
	}
	if startRes.Approval != "on-request" || startRes.Reviewer != "auto_review" || startRes.Sandbox.Type != "workspaceWrite" || !startRes.Sandbox.NetworkAccess {
		c1.close()
		t.Fatalf("unexpected start permissions: %+v", startRes)
	}
	// Persist rollout via settings update (including an attempted escalation to dangerFullAccess).
	updID := c1.requestID()
	if err := c1.send(map[string]any{
		"id": updID, "method": "thread/settings/update",
		"params": map[string]any{"threadId": startRes.Thread.ID, "sandboxPolicy": map[string]string{"type": "dangerFullAccess"}, "approvalPolicy": "never", "approvalsReviewer": "user"},
	}); err != nil {
		c1.close()
		t.Fatal(err)
	}
	if _, err := c1.waitResponse(ctx, updID); err != nil {
		c1.close()
		t.Fatal(err)
	}
	c1.close()

	// Process 2: Runner resumes the same thread; must enforce auto_review + workspaceWrite AND keep networkAccess=true.
	c2 := open()
	defer c2.close()
	params, err := f.runnerResumeParams(ctx, c2, startRes.Thread.ID)
	if err != nil {
		t.Fatalf("runnerResumeParams failed: %v", err)
	}
	resumeID := c2.requestID()
	if err := c2.send(map[string]any{"id": resumeID, "method": "thread/resume", "params": params}); err != nil {
		t.Fatal(err)
	}
	resumeRaw, err := c2.waitResponse(ctx, resumeID)
	if err != nil {
		t.Fatalf("thread/resume failed: %v", err)
	}
	if err := verifyCodexResumedPermissions(resumeRaw, params); err != nil {
		t.Fatalf("verifyCodexResumedPermissions failed: %v raw=%s", err, resumeRaw)
	}
	var resumeRes struct {
		Thread   struct{ ID string } `json:"thread"`
		Approval string              `json:"approvalPolicy"`
		Reviewer string              `json:"approvalsReviewer"`
		Sandbox  struct {
			Type                string `json:"type"`
			NetworkAccess       bool   `json:"networkAccess"`
			ExcludeTmpdirEnvVar bool   `json:"excludeTmpdirEnvVar"`
			ExcludeSlashTmp     bool   `json:"excludeSlashTmp"`
		} `json:"sandbox"`
	}
	if err := json.Unmarshal(resumeRaw, &resumeRes); err != nil {
		t.Fatal(err)
	}
	if resumeRes.Thread.ID != startRes.Thread.ID ||
		resumeRes.Approval != "on-request" ||
		resumeRes.Reviewer != "auto_review" ||
		resumeRes.Sandbox.Type != "workspaceWrite" ||
		!resumeRes.Sandbox.NetworkAccess ||
		resumeRes.Sandbox.ExcludeTmpdirEnvVar ||
		resumeRes.Sandbox.ExcludeSlashTmp {
		t.Fatalf("unexpected resumed permissions: %+v", resumeRes)
	}
	t.Logf("live verified: thread=%s reviewer=%s sandbox=%s networkAccess=%v", resumeRes.Thread.ID, resumeRes.Reviewer, resumeRes.Sandbox.Type, resumeRes.Sandbox.NetworkAccess)
}
