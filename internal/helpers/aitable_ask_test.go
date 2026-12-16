package helpers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contractfinal"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
)

const aitableAskSuccess = `{"status":"success","data":{"understanding":"各市场门店数","assumptions":["按门店去重"],` +
	`"claims":[{"text":"临沂 15 家","evidence":"Q1"}],"droppedClaimCount":0,"queries":[],"findings":[],` +
	`"markdown":"### 问数结果\n- 临沂 15 家"}}`

func runAskCLI(t *testing.T, caller *recordQueryE2ECaller, args ...string) (string, error) {
	t.Helper()
	testseam.Protect(t, &deps)
	oldArgs := os.Args
	t.Cleanup(func() { os.Args = oldArgs })
	InitDeps(caller)
	out := &bytes.Buffer{}
	cmd := newAitableAskCommand()
	cmd.PersistentFlags().String("format", "", "test output format")
	cmd.PersistentFlags().String("jq", "", "test jq expression")
	cmd.SetOut(out)
	cmd.SetErr(out)
	cmd.SetArgs(args)
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	ctx, _ := output.WithResultStore(context.Background())
	executed, returnValue := corecmd.ExecuteContextCForTest(cmd, ctx)
	if returnValue == nil {
		code, emitted, err := output.EmitStoredResult(executed)
		if code != 0 || !emitted {
			t.Fatalf("exit code=%d emitted=%v output=%s", code, emitted, out)
		}
		returnValue = err
	}
	return out.String(), returnValue
}

func TestCrossPlatformCoverageAitableAskConclusionVerificationBoundary(t *testing.T) {
	cmd := newAitableAskCommand()
	final, ok := contractfinal.RuntimeContractFinal(cmd)
	if !ok {
		t.Fatal("missing ask contract")
	}
	for _, text := range []string{cmd.Long, final.Description, aitableAskAgentSummary} {
		for _, required := range []string{"附加语义核对失败时可能保留已有结论", "不能声称所有结论均已通过语义核验"} {
			if !strings.Contains(text, required) {
				t.Errorf("ask description missing verification boundary %q: %s", required, text)
			}
		}
	}
}

func TestCrossPlatformCoverageAitableAskPassesQuestionVerbatimAndRendersMarkdown(t *testing.T) {
	caller := &recordQueryE2ECaller{steps: []recordQueryE2EStep{{result: textToolResult(aitableAskSuccess)}}}
	out, err := runAskCLI(t, caller, "-d", " base1 ", "-q", " 10月各市场多少家 ", "--table-id", "tbl1, ,tbl2")
	if err != nil {
		t.Fatalf("ask failed: %v", err)
	}
	if !strings.Contains(out, "### 问数结果") || !strings.Contains(out, "临沂 15 家") {
		t.Fatalf("unexpected output: %s", out)
	}
	if len(caller.calls) != 1 || caller.calls[0].tool != "otable_ask" {
		t.Fatalf("unexpected calls: %#v", caller.calls)
	}
	args := caller.calls[0].args
	if args["baseId"] != "base1" || args["question"] != "10月各市场多少家" {
		t.Fatalf("unexpected args: %#v", args)
	}
	tables, ok := args["tableIds"].([]string)
	if !ok || strings.Join(tables, ",") != "tbl1,tbl2" {
		t.Fatalf("unexpected tableIds: %#v", args["tableIds"])
	}
}

func TestCrossPlatformCoverageAitableAskJSONEnvelopeOmitsEmptyTables(t *testing.T) {
	caller := &recordQueryE2ECaller{steps: []recordQueryE2EStep{{result: textToolResult(aitableAskSuccess)}}}
	out, err := runAskCLI(t, caller, "-d", "base1", "-q", "多少家", "--format", "json")
	if err != nil {
		t.Fatalf("ask json failed: %v", err)
	}
	var envelope map[string]any
	if err := json.Unmarshal([]byte(out), &envelope); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	data, _ := envelope["data"].(map[string]any)
	if envelope["ok"] != true || envelope["outcome"] != "success" || data["markdown"] == nil || envelope["meta"] != nil {
		t.Fatalf("unexpected envelope: %#v", envelope)
	}
	if _, present := caller.calls[0].args["tableIds"]; present {
		t.Fatalf("tableIds must be omitted when empty: %#v", caller.calls[0].args)
	}
}

func TestCrossPlatformCoverageAitableAskValidatesBeforeCalling(t *testing.T) {
	long := strings.Repeat("问", aitableAskMaxQuestion+1)
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"-q", "x"}, "--database"},
		{[]string{"-d", "b", "-q", "  "}, "--question"},
		{[]string{"-d", "b", "-q", long}, "must not exceed"},
		{[]string{"-d", "b", "-q", "x", "--table-id", "1,2,3,4,5,6,7"}, "at most 6"},
		{[]string{"-d", "b", "--ask-id", "ask1", "-q", "new question"}, "question"},
		{[]string{"-d", "b", "--ask-id", "ask1", "--table-id", "tbl1"}, "table-id"},
		{[]string{"-d", "b", "--ask-id", "ask1", "-q", ""}, "question"},
		{[]string{"-d", "b", "--ask-id", "ask1", "--table-id", ""}, "table-id"},
	}
	for _, c := range cases {
		caller := &recordQueryE2ECaller{}
		_, err := runAskCLI(t, caller, c.args...)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("args %v: error = %v, want %q", c.args, err, c.want)
		}
		if apperrors.ExitCode(err) != 3 {
			t.Fatalf("args %v: exit code = %d, want validation (3)", c.args, apperrors.ExitCode(err))
		}
		if len(caller.calls) != 0 {
			t.Fatalf("args %v must not call the tool: %#v", c.args, caller.calls)
		}
	}
}

func TestCrossPlatformCoverageAitableAskSurfacesToolErrorsAndMalformedData(t *testing.T) {
	failed := &recordQueryE2ECaller{steps: []recordQueryE2EStep{{result: textToolResult(
		`{"status":"error","error":{"code":"PG_ASK_DISABLED","message":"Natural-language data question is not enabled"}}`)}}}
	if _, err := runAskCLI(t, failed, "-d", "b", "-q", "x"); err == nil || !strings.Contains(err.Error(), "not enabled") {
		t.Fatalf("tool error = %v", err)
	}
	for _, body := range []string{
		`{"status":"success","data":[]}`,
		`{"status":"success","data":{"claims":[],"markdown":" "}}`,
		`{"status":"success","data":{"markdown":"x"}}`,
		`{"status":"success","data":{"status":"pending","claims":[],"queries":[],"markdown":"x"}}`,
		`{"status":"success","data":{"status":"pending","askId":42,"claims":[],"queries":[],"markdown":"x"}}`,
	} {
		caller := &recordQueryE2ECaller{steps: []recordQueryE2EStep{{result: textToolResult(body)}}}
		out, err := runAskCLI(t, caller, "-d", "b", "-q", "x")
		if err == nil || !strings.Contains(err.Error(), "invalid data") {
			t.Fatalf("body %s: error = %v, output = %q", body, err, out)
		}
	}
}

func TestCrossPlatformCoverageAitableAskDryRunDoesNotCallTool(t *testing.T) {
	caller := &recordQueryE2ECaller{dryRun: true}
	out, err := runAskCLI(t, caller, "-d", "b", "-q", "x", "--format", "json")
	if err != nil {
		t.Fatalf("dry-run failed: %v", err)
	}
	if len(caller.calls) != 0 || !strings.Contains(out, "otable_ask") {
		t.Fatalf("dry-run output = %s, calls = %#v", out, caller.calls)
	}
}

func TestCrossPlatformCoverageAitableAskDeclaresReadContract(t *testing.T) {
	cmd := newAitableAskCommand()
	if output.CommandRollout(cmd) != output.RolloutUnifiedActive {
		t.Fatalf("rollout = %q", output.CommandRollout(cmd))
	}
	final, ok := contractfinal.RuntimeContractFinal(cmd)
	if !ok || final.Result == nil || len(final.Result.DataSchema) == 0 {
		t.Fatalf("missing result contract: %#v", final)
	}
	want := []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomePending, contract.ResultOutcomeFailure}
	if len(final.Result.Outcomes) != len(want) {
		t.Fatalf("outcomes = %v, want %v", final.Result.Outcomes, want)
	}
	for i, outcome := range want {
		if final.Result.Outcomes[i] != outcome {
			t.Fatalf("outcomes = %v, want %v", final.Result.Outcomes, want)
		}
	}
	if final.DryRun == nil || final.DryRun.RemoteReads {
		t.Fatalf("dry-run contract = %#v", final.DryRun)
	}
}

func TestCrossPlatformCoverageAitableAskRoutesToServerThatListsTool(t *testing.T) {
	for _, tc := range []struct {
		name  string
		tools map[string]map[string]bool
		want  string
	}{
		{"main listed", map[string]map[string]bool{"aitable": {"otable_ask": true}, "aitable-helper": {"otable_ask": true}}, "aitable"},
		{"helper only", map[string]map[string]bool{"aitable-helper": {"otable_ask": true}}, "aitable-helper"},
	} {
		testseam.Protect(t, &deps)
		caller := &aitableCompatibleRouteCaller{tools: tc.tools}
		InitDeps(caller)
		cmd := newAitableAskCommand()
		cmd.SetArgs([]string{"-d", "b", "-q", "x"})
		cmd.SilenceErrors, cmd.SilenceUsage = true, true
		ctx, _ := output.WithResultStore(context.Background())
		_ = corecmd.ExecuteContextForTest(cmd, ctx) // the fake returns {} without data; only the route matters here
		if len(caller.calls) != 1 || caller.calls[0].product != tc.want || caller.calls[0].tool != "otable_ask" {
			t.Fatalf("%s: calls = %#v", tc.name, caller.calls)
		}
	}
	testseam.Protect(t, &deps)
	failing := &aitableCompatibleRouteCaller{resolveErr: errors.New("discovery failed")}
	InitDeps(failing)
	cmd := newAitableAskCommand()
	cmd.SetArgs([]string{"-d", "b", "-q", "x"})
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	ctx, _ := output.WithResultStore(context.Background())
	if err := corecmd.ExecuteContextForTest(cmd, ctx); err == nil || len(failing.calls) != 0 {
		t.Fatalf("discovery failure must stop before calling: err=%v calls=%#v", err, failing.calls)
	}
}

// deadlineAligningCaller 记录 ask 交给调用方的截止时间，并返回同一个底层 caller。
type deadlineAligningCaller struct {
	*recordQueryE2ECaller
	remaining []time.Duration
}

func (c *deadlineAligningCaller) WithCallDeadline(ctx context.Context) edition.ToolCaller {
	deadline, _ := ctx.Deadline()
	c.remaining = append(c.remaining, time.Until(deadline))
	return c.recordQueryE2ECaller
}

func TestCrossPlatformCoverageAitableAskAlignsCallerWithTimeoutFlag(t *testing.T) {
	t.Run("cli", func(t *testing.T) { checkAskDeadline(t, false) })
	t.Run("request", func(t *testing.T) { checkAskDeadline(t, true) })
}
func checkAskDeadline(t *testing.T, server bool) {
	testseam.Protect(t, &deps)
	inner := &recordQueryE2ECaller{steps: []recordQueryE2EStep{{result: textToolResult(aitableAskSuccess)}}}
	caller := &deadlineAligningCaller{recordQueryE2ECaller: inner}
	if !server {
		InitDeps(caller)
	}
	cmd := newAitableAskCommand()
	cmd.PersistentFlags().String("format", "", "test output format")
	cmd.PersistentFlags().String("jq", "", "test jq expression")
	cmd.PersistentFlags().Int("timeout", 30, "test global timeout")
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"-d", "base1", "-q", "多少家", "--timeout", "45"})
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	ctx, _ := output.WithResultStore(context.Background())
	if server {
		ctx = WithCaller(execctx.With(ctx, &execctx.Context{Mode: execctx.ModeServer}), caller)
	}
	if _, err := corecmd.ExecuteContextCForTest(cmd, ctx); err != nil {
		t.Fatalf("ask failed: %v", err)
	}
	// 能力路由和工具调用都按 --timeout 对齐，不再受共享传输层 20 秒响应头超时限制
	if len(inner.calls) != 1 || len(caller.remaining) == 0 {
		t.Fatalf("calls=%d aligned=%d", len(inner.calls), len(caller.remaining))
	}
	for _, remaining := range caller.remaining {
		if remaining < 44*time.Second || remaining > 45*time.Second {
			t.Fatalf("deadline not taken from --timeout: %s", remaining)
		}
	}
}

func TestCrossPlatformCoverageCallerForContextKeepsCallerWithoutDeadline(t *testing.T) {
	testseam.Protect(t, &deps)
	caller := &deadlineAligningCaller{recordQueryE2ECaller: &recordQueryE2ECaller{}}
	InitDeps(caller)
	if got := callerForContext(context.Background()); got != caller {
		t.Fatalf("caller without deadline was replaced: %#v", got)
	}
	if len(caller.remaining) != 0 {
		t.Fatal("aligner called without a deadline")
	}
}

func TestCrossPlatformCoverageAitableAskPendingJSONContinuation(t *testing.T) {
	testseam.Swap(t, &aitableAskQuoteScopeValue, driveLatestPosixScopeValue)
	const baseID = "base with space"
	const askID = "ask'quoted;value"
	const next = `dws aitable ask -d 'base with space' --ask-id 'ask'\''quoted;value' --format json`
	pending := `{"status":"success","data":{"status":"pending","askId":"ask'quoted;value","claims":[],"queries":[],"markdown":"仍在计算"}}`
	for _, args := range [][]string{
		{"-d", baseID, "-q", "多少家"},
		{"-d", baseID, "--ask-id", askID},
	} {
		caller := &recordQueryE2ECaller{steps: []recordQueryE2EStep{{result: textToolResult(pending)}}}
		out, err := runAskCLI(t, caller, append(args, "--format", "json")...)
		if err != nil {
			t.Fatal(err)
		}
		var envelope struct {
			OK      bool              `json:"ok"`
			Outcome string            `json:"outcome"`
			Data    map[string]any    `json:"data"`
			Meta    *output.Meta      `json:"meta"`
			Error   *output.ErrorInfo `json:"error"`
		}
		if err := json.Unmarshal([]byte(out), &envelope); err != nil {
			t.Fatal(err, out)
		}
		if !envelope.OK || envelope.Outcome != "pending" || envelope.Data["status"] != "pending" || envelope.Error != nil || envelope.Meta == nil || envelope.Meta.Operation == nil {
			t.Fatalf("pending was not preserved: %s", out)
		}
		operation := envelope.Meta.Operation
		if operation.ID != askID || operation.State != "pending" || operation.NextCommand != next || len(caller.calls) != 1 {
			t.Fatalf("operation=%#v calls=%#v", operation, caller.calls)
		}
	}
	caller := &recordQueryE2ECaller{steps: []recordQueryE2EStep{{result: textToolResult(pending)}}}
	out, err := runAskCLI(t, caller, "-d", baseID, "-q", "多少家")
	if err != nil || !strings.Contains(out, "继续等待："+next) {
		t.Fatalf("table continuation is not shell-quoted: %s err=%v", out, err)
	}
}

func TestCrossPlatformCoverageAitableAskWindowsContinuation(t *testing.T) {
	testseam.Swap(t, &aitableAskQuoteScopeValue, driveLatestWindowsScopeValue)
	for _, ids := range [][2]string{{"base1", "ask1"}, {"base&value", "ask1"}, {"base1", "ask&value"}, {"@args", "ask1"}, {"base1", "@args"}} {
		body, err := json.Marshal(map[string]any{"status": "success", "data": map[string]any{
			"status": "pending", "askId": ids[1], "claims": []any{}, "queries": []any{}, "markdown": "still pending",
		}})
		if err != nil {
			t.Fatal(err)
		}
		caller := &recordQueryE2ECaller{steps: []recordQueryE2EStep{{result: textToolResult(string(body))}}}
		out, err := runAskCLI(t, caller, "-d", ids[0], "-q", "count", "--format", "json")
		if ids == [2]string{"base1", "ask1"} {
			if err != nil || !strings.Contains(out, "dws aitable ask -d base1 --ask-id ask1 --format json") {
				t.Fatal(err, out)
			}
		} else if err == nil || !strings.Contains(err.Error(), "safely included in a continuation") || out != "" {
			t.Fatalf("unsafe Windows continuation was emitted: err=%v out=%s", err, out)
		}
	}
}

func TestCrossPlatformCoverageAitableAskContinuesWithAskIDAndShowsContinuation(t *testing.T) {
	testseam.Swap(t, &aitableAskQuoteScopeValue, driveLatestPosixScopeValue)
	pending := `{"status":"success","data":{"status":"pending","askId":"a1b2","claims":[],"queries":[],` +
		`"markdown":"### 问数仍在进行"}}`
	caller := &recordQueryE2ECaller{steps: []recordQueryE2EStep{{result: textToolResult(pending)}, {result: textToolResult(aitableAskSuccess)}}}
	// JSON 调用方按 pending 处理：ok=true、outcome=pending、续等命令在 operation.next_command，参数经 shell 转义
	out, err := runAskCLI(t, caller, "-d", "base 1", "-q", "多少家", "--format", "json")
	if err != nil {
		t.Fatalf("ask failed: %v", err)
	}
	var envelope struct {
		OK      bool   `json:"ok"`
		Outcome string `json:"outcome"`
		Meta    struct {
			Operation map[string]any `json:"operation"`
		} `json:"meta"`
	}
	if err := json.Unmarshal([]byte(out), &envelope); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	op := envelope.Meta.Operation
	if !envelope.OK || envelope.Outcome != "pending" || op["id"] != "a1b2" || op["state"] != "pending" ||
		op["next_command"] != "dws aitable ask -d 'base 1' --ask-id a1b2 --format json" {
		t.Fatalf("pending must carry the continuation command: %s", out)
	}
	out, err = runAskCLI(t, caller, "-d", "base1", "--ask-id", " a1b2 ")
	if err != nil {
		t.Fatalf("continue failed: %v", err)
	}
	args := caller.calls[1].args
	if args["askId"] != "a1b2" || args["baseId"] != "base1" || args["question"] != nil {
		t.Fatalf("continuation must send only baseId and askId: %#v", args)
	}
	if !strings.Contains(out, "临沂 15 家") {
		t.Fatalf("unexpected output: %s", out)
	}
	// 续等时再给问题或表范围是误用，直接报错且不发起调用
	for _, extra := range [][]string{{"-q", "又问一次"}, {"--table-id", "tbl1"}} {
		if _, err := runAskCLI(t, caller, append([]string{"-d", "base1", "--ask-id", "a1b2"}, extra...)...); err == nil ||
			apperrors.ExitCode(err) != 3 {
			t.Fatalf("ask-id with %v must be rejected, got %v", extra, err)
		}
	}
	if len(caller.calls) != 2 {
		t.Fatalf("rejected continuations must not call the tool: %d calls", len(caller.calls))
	}
	if renderAitableAsk(&bytes.Buffer{}, map[string]any{"status": "pending", "claims": []any{}, "markdown": "x"}, "b") == nil {
		t.Fatal("pending without askId must be rejected")
	}
	if renderAitableAsk(failingWriter{}, map[string]any{"claims": []any{}, "markdown": "x"}, "b") == nil {
		t.Fatal("write failure must be returned")
	}
}
