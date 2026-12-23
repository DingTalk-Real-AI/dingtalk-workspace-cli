package helpers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/spf13/cobra"
)

type pagedCommandCall struct {
	server string
	tool   string
	args   map[string]any
	ctx    context.Context
}

type pagedCommandCaller struct {
	steps  []scriptedToolStep
	calls  []pagedCommandCall
	format string
	dry    bool
	onCall func(context.Context, int)
}

func (c *pagedCommandCaller) CallTool(ctx context.Context, serverID, toolName string, args map[string]any) (*edition.ToolResult, error) {
	copied := map[string]any{}
	for k, v := range args {
		copied[k] = v
	}
	c.calls = append(c.calls, pagedCommandCall{server: serverID, tool: toolName, args: copied, ctx: ctx})
	if c.onCall != nil {
		c.onCall(ctx, len(c.calls))
	}
	if len(c.steps) == 0 {
		return textToolResult(`{"result":{"messages":[],"hasMore":false}}`), nil
	}
	step := c.steps[len(c.calls)-1]
	if step.err != nil {
		return nil, step.err
	}
	return textToolResult(step.text), nil
}

func (c *pagedCommandCaller) Format() string { return c.format }
func (c *pagedCommandCaller) DryRun() bool   { return c.dry }
func (*pagedCommandCaller) Fields() string   { return "" }
func (*pagedCommandCaller) JQ() string       { return "" }

func runPagedCommandTest(t *testing.T, caller *pagedCommandCaller, cfg PagedMCPCommandConfig, args ...string) (map[string]any, string, error) {
	t.Helper()
	return runPagedCommandTestWithSleep(t, caller, cfg, func(time.Duration) {}, args...)
}

func runPagedCommandTestWithSleep(t *testing.T, caller *pagedCommandCaller, cfg PagedMCPCommandConfig, sleep func(time.Duration), args ...string) (map[string]any, string, error) {
	t.Helper()
	out, stderr, err := executePagedCommandTest(t, caller, cfg, sleep, &bytes.Buffer{}, args...)
	if strings.TrimSpace(out) == "" {
		return nil, stderr, err
	}
	var parsed map[string]any
	if unmarshalErr := json.Unmarshal([]byte(out), &parsed); unmarshalErr != nil {
		t.Fatalf("stdout JSON = %q, err = %v", out, unmarshalErr)
	}
	return parsed, stderr, err
}

func executePagedCommandTest(t *testing.T, caller *pagedCommandCaller, cfg PagedMCPCommandConfig, sleep func(time.Duration), stdout io.Writer, args ...string) (string, string, error) {
	t.Helper()
	return executePagedCommandTestWithContext(t, context.Background(), caller, cfg, sleep, stdout, args...)
}

func executePagedCommandTestWithContext(t *testing.T, ctx context.Context, caller *pagedCommandCaller, cfg PagedMCPCommandConfig, sleep func(time.Duration), stdout io.Writer, args ...string) (string, string, error) {
	t.Helper()
	oldDeps := deps
	oldSleep := helperSleep
	oldAfter := helperAfter
	t.Cleanup(func() {
		deps = oldDeps
		helperSleep = oldSleep
		helperAfter = oldAfter
	})
	InitDeps(caller)
	out := stdout
	errOut := &bytes.Buffer{}
	deps.Out.w = out
	deps.Out.errW = errOut
	if sleep != nil {
		helperSleep = sleep
		helperAfter = func(d time.Duration) <-chan time.Time {
			sleep(d)
			ch := make(chan time.Time, 1)
			ch <- time.Now()
			return ch
		}
	}

	cmd := &cobra.Command{
		Use:          "paged",
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return RunPagedMCPCommand(cmd, cfg)
		},
	}
	cmd.SetContext(ctx)
	cmd.Flags().String("cursor", "0", "")
	AddPagedMCPFlags(cmd)
	cmd.SetErr(errOut)
	cmd.SetArgs(args)
	err := corecmd.ExecuteForTest(cmd)
	if buf, ok := out.(*bytes.Buffer); ok {
		return buf.String(), errOut.String(), err
	}
	return "", errOut.String(), err
}

func pagedCommandMessagesConfig(fallback func(map[string]any) error) PagedMCPCommandConfig {
	if fallback == nil {
		fallback = func(map[string]any) error { return nil }
	}
	return PagedMCPCommandConfig{
		ServerID:    "chat",
		ToolName:    "search_messages_by_time_range",
		ItemPath:    "result.messages",
		CursorPath:  "result.nextCursor",
		HasMorePath: "result.hasMore",
		CursorArg:   "cursor",
		CursorKind:  PagedCursorString,
		BuildArgs: func(cmd *cobra.Command) (map[string]any, error) {
			cursor, _ := cmd.Flags().GetString("cursor")
			return map[string]any{"cursor": cursor, "limit": 2}, nil
		},
		Fallback: fallback,
	}
}

func pagedCommandConversationMessagesConfig(fallback func(map[string]any) error) PagedMCPCommandConfig {
	cfg := pagedCommandMessagesConfig(fallback)
	cfg.ItemPath = "result.conversationMessagesList"
	cfg.AggregationMode = PagedAggregationConversationMessages
	return cfg
}

func TestPagedMCPCommandDefaultUsesFallbackOnly(t *testing.T) {
	caller := &pagedCommandCaller{}
	fallbackCalls := 0
	cfg := pagedCommandMessagesConfig(func(args map[string]any) error {
		fallbackCalls++
		if args["cursor"] != "0" {
			t.Fatalf("fallback args = %#v", args)
		}
		return nil
	})
	_, _, err := runPagedCommandTest(t, caller, cfg, "--page-limit", "2", "--max-items", "1", "--page-delay", "0")
	if err != nil {
		t.Fatal(err)
	}
	if fallbackCalls != 1 || len(caller.calls) != 0 {
		t.Fatalf("fallback=%d remote=%d, want fallback only", fallbackCalls, len(caller.calls))
	}
}

func TestPagedMCPCommandRejectsInvalidConfigWhenPageAll(t *testing.T) {
	caller := &pagedCommandCaller{}
	cfg := pagedCommandMessagesConfig(nil)
	cfg.ServerID = " "

	got, _, err := runPagedCommandTest(t, caller, cfg, "--page-all")
	if err == nil || !strings.Contains(err.Error(), "server is required") {
		t.Fatalf("result=%#v err=%v, want config error", got, err)
	}
	if got != nil {
		t.Fatalf("result=%#v, want no stdout", got)
	}
	if len(caller.calls) != 0 {
		t.Fatalf("calls=%#v, want no remote call", caller.calls)
	}
}

func TestCrossPlatformCoveragePagedMCPCommandDryRunPrintsRequestAndSkipsRemote(t *testing.T) {
	caller := &pagedCommandCaller{dry: true}

	got, _, err := runPagedCommandTest(t, caller, pagedCommandMessagesConfig(nil), "--page-all", "--page-limit", "3", "--max-items", "7", "--page-delay", "0")
	if err != nil {
		t.Fatal(err)
	}
	if len(caller.calls) != 0 {
		t.Fatalf("calls=%#v, want no remote call", caller.calls)
	}
	if got["dry_run"] != true {
		t.Fatalf("dry_run=%#v, want true", got["dry_run"])
	}
	request := got["request"].(map[string]any)
	if request["server"] != "chat" || request["name"] != "search_messages_by_time_range" {
		t.Fatalf("request=%#v", request)
	}
	args := request["args"].(map[string]any)
	if args["cursor"] != "0" || args["limit"].(float64) != 2 {
		t.Fatalf("args=%#v", args)
	}
	paging := got["paging"].(map[string]any)
	if paging["pageAll"] != true || paging["pageLimit"].(float64) != 3 || paging["maxItems"].(float64) != 7 || paging["pageDelay"].(float64) != 0 {
		t.Fatalf("paging=%#v", paging)
	}
}

func TestPagedMCPCommandValidateConfigRejectsMissingRequiredFields(t *testing.T) {
	tests := []struct {
		name string
		edit func(*PagedMCPCommandConfig)
		want string
	}{
		{
			name: "server",
			edit: func(cfg *PagedMCPCommandConfig) {
				cfg.ServerID = ""
			},
			want: "server is required",
		},
		{
			name: "tool",
			edit: func(cfg *PagedMCPCommandConfig) {
				cfg.ToolName = ""
			},
			want: "tool is required",
		},
		{
			name: "item path",
			edit: func(cfg *PagedMCPCommandConfig) {
				cfg.ItemPath = ""
			},
			want: "item path is required",
		},
		{
			name: "cursor path",
			edit: func(cfg *PagedMCPCommandConfig) {
				cfg.CursorPath = ""
			},
			want: "cursor path is required",
		},
		{
			name: "hasMore path",
			edit: func(cfg *PagedMCPCommandConfig) {
				cfg.HasMorePath = ""
			},
			want: "hasMore path is required",
		},
		{
			name: "cursor arg",
			edit: func(cfg *PagedMCPCommandConfig) {
				cfg.CursorArg = ""
			},
			want: "cursor arg is required",
		},
		{
			name: "build args callback",
			edit: func(cfg *PagedMCPCommandConfig) {
				cfg.BuildArgs = nil
			},
			want: "callbacks are required",
		},
		{
			name: "fallback callback",
			edit: func(cfg *PagedMCPCommandConfig) {
				cfg.Fallback = nil
			},
			want: "callbacks are required",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := pagedCommandMessagesConfig(nil)
			tt.edit(&cfg)
			err := validatePagedConfig(cfg)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err=%v, want %q", err, tt.want)
			}
		})
	}
}

func TestCrossPlatformCoveragePagedMCPCommandStringCursorAggregatesAndPageLimit(t *testing.T) {
	caller := &pagedCommandCaller{steps: []scriptedToolStep{
		{text: `{"result":{"messages":[{"id":"m1"}],"hasMore":true,"nextCursor":"c2"}}`},
		{text: `{"result":{"messages":[{"id":"m2"}],"hasMore":true,"nextCursor":"c3"}}`},
	}}
	got, _, err := runPagedCommandTest(t, caller, pagedCommandMessagesConfig(nil), "--page-all", "--page-limit", "2", "--page-delay", "0")
	if err != nil {
		t.Fatal(err)
	}
	items := got["result"].(map[string]any)["messages"].([]any)
	result := got["result"].(map[string]any)
	paging := got["paging"].(map[string]any)
	if len(items) != 2 || paging["truncated"] != true || paging["pages"].(float64) != 2 {
		t.Fatalf("result = %#v", got)
	}
	if paging["requestSatisfied"] != false || paging["sourceExhausted"] != false {
		t.Fatalf("paging=%#v, want an unsatisfied page-budget stop", paging)
	}
	if result["hasMore"] != true || result["nextCursor"] != "c3" {
		t.Fatalf("result=%#v, want final page-limit cursor state", result)
	}
	if caller.calls[0].args["cursor"] != "0" || caller.calls[1].args["cursor"] != "c2" {
		t.Fatalf("call args = %#v", caller.calls)
	}
}

func TestPagedMCPCommandStringCursorAggregatesAndSyncsCompletionFields(t *testing.T) {
	caller := &pagedCommandCaller{steps: []scriptedToolStep{
		{text: `{"result":{"messages":[{"id":"m1"}],"hasMore":true,"nextCursor":"c2"}}`},
		{text: `{"result":{"messages":[{"id":"m2"}],"hasMore":false,"nextCursor":""}}`},
	}}

	got, _, err := runPagedCommandTest(t, caller, pagedCommandMessagesConfig(nil), "--page-all", "--page-delay", "0")
	if err != nil {
		t.Fatal(err)
	}
	result := got["result"].(map[string]any)
	items := result["messages"].([]any)
	if len(items) != 2 || result["hasMore"] != false || result["nextCursor"] != "" {
		t.Fatalf("result=%#v, want complete aggregate with final cursor state", result)
	}
	paging := got["paging"].(map[string]any)
	if paging["truncated"] != false || paging["hasMore"] != false || paging["lastCursor"] != "" {
		t.Fatalf("paging=%#v, want complete pagination metadata", paging)
	}
	if paging["requestSatisfied"] != true || paging["sourceExhausted"] != true {
		t.Fatalf("paging=%#v, want a satisfied source-exhausted request", paging)
	}
}

func TestCrossPlatformCoveragePagedMCPCommandConversationMessagesMergeSameConversation(t *testing.T) {
	caller := &pagedCommandCaller{steps: []scriptedToolStep{
		{text: `{"result":{"conversationMessagesList":[{"openConversationId":"cid1","title":"群1","messages":[{"id":"m1"}]}],"hasMore":true,"nextCursor":"c2"}}`},
		{text: `{"result":{"conversationMessagesList":[{"openConversationId":"cid1","title":"ignored","messages":[{"id":"m2"}]}],"hasMore":false,"nextCursor":""}}`},
	}}
	got, _, err := runPagedCommandTest(t, caller, pagedCommandConversationMessagesConfig(nil), "--page-all", "--page-delay", "0")
	if err != nil {
		t.Fatal(err)
	}
	conversations := got["result"].(map[string]any)["conversationMessagesList"].([]any)
	if len(conversations) != 1 {
		t.Fatalf("conversations=%#v, want one merged conversation", conversations)
	}
	conversation := conversations[0].(map[string]any)
	messages := conversation["messages"].([]any)
	if conversation["title"] != "群1" || len(messages) != 2 {
		t.Fatalf("conversation=%#v, want preserved title and two messages", conversation)
	}
	paging := got["paging"].(map[string]any)
	if paging["total"].(float64) != 2 {
		t.Fatalf("paging=%#v, want total message count 2", paging)
	}
}

func TestPagedMCPCommandConversationMessagesPreserveFirstConversationOrder(t *testing.T) {
	caller := &pagedCommandCaller{steps: []scriptedToolStep{
		{text: `{"result":{"conversationMessagesList":[{"openConversationId":"cid2","messages":[{"id":"m2"}]},{"openConversationId":"cid1","messages":[{"id":"m1"}]}],"hasMore":true,"nextCursor":"c2"}}`},
		{text: `{"result":{"conversationMessagesList":[{"openConversationId":"cid3","messages":[{"id":"m3"}]}],"hasMore":false,"nextCursor":""}}`},
	}}
	got, _, err := runPagedCommandTest(t, caller, pagedCommandConversationMessagesConfig(nil), "--page-all", "--page-delay", "0")
	if err != nil {
		t.Fatal(err)
	}
	conversations := got["result"].(map[string]any)["conversationMessagesList"].([]any)
	gotIDs := []string{
		conversations[0].(map[string]any)["openConversationId"].(string),
		conversations[1].(map[string]any)["openConversationId"].(string),
		conversations[2].(map[string]any)["openConversationId"].(string),
	}
	if strings.Join(gotIDs, ",") != "cid2,cid1,cid3" {
		t.Fatalf("conversation order=%v", gotIDs)
	}
}

func TestCrossPlatformCoveragePagedMCPCommandConversationMessagesMaxItemsTruncatesMessages(t *testing.T) {
	caller := &pagedCommandCaller{steps: []scriptedToolStep{
		{text: `{"result":{"conversationMessagesList":[{"openConversationId":"cid1","messages":[{"id":"m1"},{"id":"m2"}]},{"openConversationId":"cid2","messages":[{"id":"m3"},{"id":"m4"}]}],"hasMore":true,"nextCursor":"c2"}}`},
	}}
	got, _, err := runPagedCommandTest(t, caller, pagedCommandConversationMessagesConfig(nil), "--page-all", "--max-items", "3", "--page-delay", "0")
	if err != nil {
		t.Fatal(err)
	}
	conversations := got["result"].(map[string]any)["conversationMessagesList"].([]any)
	if len(conversations) != 2 {
		t.Fatalf("conversations=%#v, want two conversations", conversations)
	}
	secondMessages := conversations[1].(map[string]any)["messages"].([]any)
	paging := got["paging"].(map[string]any)
	if len(secondMessages) != 1 || paging["total"].(float64) != 3 || paging["truncated"] != true {
		t.Fatalf("result=%#v", got)
	}
}

func TestPagedMCPCommandConversationMessagesMissingListOnFinalPageIsEmpty(t *testing.T) {
	caller := &pagedCommandCaller{steps: []scriptedToolStep{
		{text: `{"result":{"hasMore":false,"nextCursor":""}}`},
	}}
	got, _, err := runPagedCommandTest(t, caller, pagedCommandConversationMessagesConfig(nil), "--page-all", "--page-delay", "0")
	if err != nil {
		t.Fatal(err)
	}
	conversations := got["result"].(map[string]any)["conversationMessagesList"].([]any)
	if len(conversations) != 0 {
		t.Fatalf("conversations=%#v, want empty", conversations)
	}
}

func TestPagedMCPCommandConversationMessagesLaterFailureOutputsPartial(t *testing.T) {
	caller := &pagedCommandCaller{steps: []scriptedToolStep{
		{text: `{"result":{"conversationMessagesList":[{"openConversationId":"cid1","messages":[{"id":"m1"}]}],"hasMore":true,"nextCursor":"c2"}}`},
		{err: errors.New("page failed")},
	}}
	got, stderr, err := runPagedCommandTest(t, caller, pagedCommandConversationMessagesConfig(nil), "--page-all", "--page-delay", "0")
	if err == nil || !strings.Contains(stderr, "pagination stopped") {
		t.Fatalf("err=%v stderr=%q", err, stderr)
	}
	conversations := got["result"].(map[string]any)["conversationMessagesList"].([]any)
	paging := got["paging"].(map[string]any)
	if len(conversations) != 1 || paging["partial"] != true || paging["itemsFetched"].(float64) != 1 {
		t.Fatalf("result=%#v", got)
	}
}

func TestCrossPlatformCoveragePagedMCPCommandConversationMessagesAddErrorsOutputPartial(t *testing.T) {
	tests := []struct {
		name     string
		response string
		want     string
	}{
		{
			name:     "conversation item not object",
			response: `{"result":{"conversationMessagesList":["bad"],"hasMore":false,"nextCursor":""}}`,
			want:     "conversation item must be object",
		},
		{
			name:     "conversation missing openConversationId",
			response: `{"result":{"conversationMessagesList":[{"messages":[]}],"hasMore":false,"nextCursor":""}}`,
			want:     "missing openConversationId",
		},
		{
			name:     "conversation messages not array",
			response: `{"result":{"conversationMessagesList":[{"openConversationId":"cid1","messages":"bad"}],"hasMore":false,"nextCursor":""}}`,
			want:     "conversation messages must be array",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			caller := &pagedCommandCaller{steps: []scriptedToolStep{{text: tt.response}}}
			got, stderr, err := runPagedCommandTest(t, caller, pagedCommandConversationMessagesConfig(nil), "--page-all", "--page-delay", "0")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("result=%#v err=%v, want %q", got, err, tt.want)
			}
			if !strings.Contains(stderr, "pagination stopped at page 1") {
				t.Fatalf("stderr=%q", stderr)
			}
			paging := got["paging"].(map[string]any)
			if paging["partial"] != true || paging["itemsFetched"].(float64) != 0 {
				t.Fatalf("paging=%#v", paging)
			}
		})
	}
}

func TestPagedMCPCommandConversationMessagesMaxItemsTruncatesAtConversationBoundary(t *testing.T) {
	caller := &pagedCommandCaller{steps: []scriptedToolStep{
		{text: `{"result":{"conversationMessagesList":[{"openConversationId":"cid1","messages":[{"id":"m1"},{"id":"m2"}]},{"openConversationId":"cid2","messages":[{"id":"m3"},{"id":"m4"}]}],"hasMore":true,"nextCursor":"c2"}}`},
	}}
	got, _, err := runPagedCommandTest(t, caller, pagedCommandConversationMessagesConfig(nil), "--page-all", "--max-items", "2", "--page-delay", "0")
	if err != nil {
		t.Fatal(err)
	}
	conversations := got["result"].(map[string]any)["conversationMessagesList"].([]any)
	paging := got["paging"].(map[string]any)
	if len(conversations) != 1 || paging["total"].(float64) != 2 || paging["truncated"] != true {
		t.Fatalf("result=%#v", got)
	}
}

func TestPagedMCPCommandConversationMessagesAcceptsMissingMessages(t *testing.T) {
	messages, err := conversationMessages(map[string]any{"openConversationId": "cid1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 0 {
		t.Fatalf("messages=%#v, want empty", messages)
	}
}

func TestPagedMCPCommandConversationMessagesRejectsCorruptExistingMessages(t *testing.T) {
	collection := newPagedCollection(PagedMCPCommandConfig{AggregationMode: PagedAggregationConversationMessages})
	collection.items = []any{map[string]any{"openConversationId": "cid1", "messages": "bad"}}
	collection.conversationIndex["cid1"] = 0

	err := collection.Add([]any{map[string]any{"openConversationId": "cid1", "messages": []any{map[string]any{"id": "m2"}}}})
	if err == nil || !strings.Contains(err.Error(), "conversation messages must be array") {
		t.Fatalf("err=%v, want corrupt existing messages error", err)
	}
}

func TestCrossPlatformCoveragePagedMCPCommandResponseShapeErrors(t *testing.T) {
	tests := []struct {
		name     string
		response string
		want     string
	}{
		{
			name:     "items not array",
			response: `{"result":{"messages":"bad","hasMore":false}}`,
			want:     "result.messages must be array",
		},
		{
			name:     "missing hasMore",
			response: `{"result":{"messages":[]}}`,
			want:     "missing result.hasMore",
		},
		{
			name:     "hasMore not bool",
			response: `{"result":{"messages":[],"hasMore":"yes"}}`,
			want:     "result.hasMore must be boolean",
		},
		{
			name:     "missing next cursor",
			response: `{"result":{"messages":[{"id":"m1"}],"hasMore":true}}`,
			want:     "missing result.nextCursor",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			caller := &pagedCommandCaller{steps: []scriptedToolStep{{text: tt.response}}}
			got, _, err := runPagedCommandTest(t, caller, pagedCommandMessagesConfig(nil), "--page-all", "--page-delay", "0")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("result=%#v err=%v, want %q", got, err, tt.want)
			}
			if got != nil {
				t.Fatalf("result=%#v, want no partial stdout", got)
			}
		})
	}
}

func TestCrossPlatformCoveragePagedMCPCommandUsesExplicitPageDelay(t *testing.T) {
	var firstPage, nextPage time.Time
	caller := &pagedCommandCaller{
		steps: []scriptedToolStep{
			{text: `{"result":{"messages":[{"id":"m1"}],"hasMore":true,"nextCursor":"c2"}}`},
			{text: `{"result":{"messages":[{"id":"m2"}],"hasMore":false}}`},
		},
		onCall: func(_ context.Context, index int) {
			if index == 1 {
				firstPage = time.Now()
			} else {
				nextPage = time.Now()
			}
		},
	}
	got, _, err := runPagedCommandTest(t, caller, pagedCommandMessagesConfig(nil), "--page-all", "--page-delay", "15")
	if err != nil || got == nil || len(caller.calls) != 2 || nextPage.Sub(firstPage) < 15*time.Millisecond {
		t.Fatalf("paging result=%#v calls=%d delay=%v err=%v", got, len(caller.calls), nextPage.Sub(firstPage), err)
	}
}

func TestCrossPlatformCoveragePagedMCPCommandMaxItemsTruncatesPrecisely(t *testing.T) {
	caller := &pagedCommandCaller{steps: []scriptedToolStep{
		{text: `{"result":{"messages":[{"id":"m1"},{"id":"m2"}],"hasMore":true,"nextCursor":"c2"}}`},
	}}
	cfg := pagedCommandMessagesConfig(nil)
	cfg.BuildArgs = func(*cobra.Command) (map[string]any, error) {
		return map[string]any{"limit": 20}, nil
	}
	cfg.PageSizeArg = "limit"
	got, _, err := runPagedCommandTest(t, caller, cfg, "--page-all", "--max-items", "1", "--page-delay", "0")
	if err != nil {
		t.Fatal(err)
	}
	if len(caller.calls) != 1 || caller.calls[0].args["limit"] != 1 {
		t.Fatalf("calls = %#v, want one upstream request capped to the remaining item count", caller.calls)
	}
	items := got["result"].(map[string]any)["messages"].([]any)
	paging := got["paging"].(map[string]any)
	if len(items) != 1 || paging["total"].(float64) != 1 || paging["truncated"] != true {
		t.Fatalf("result = %#v", got)
	}
}

func TestCrossPlatformCoveragePagedMCPCommandMaxItemsStopsWhenPageExactlyReachesLimit(t *testing.T) {
	caller := &pagedCommandCaller{steps: []scriptedToolStep{
		{text: `{"result":{"messages":[{"id":"m1"},{"id":"m2"}],"hasMore":true,"nextCursor":"c2"}}`},
		{err: errors.New("second page should not run")},
	}}

	got, _, err := runPagedCommandTest(t, caller, pagedCommandMessagesConfig(nil), "--page-all", "--max-items", "2", "--page-delay", "0")
	if err != nil {
		t.Fatal(err)
	}
	items := got["result"].(map[string]any)["messages"].([]any)
	result := got["result"].(map[string]any)
	paging := got["paging"].(map[string]any)
	if len(caller.calls) != 1 || len(items) != 2 {
		t.Fatalf("calls=%#v items=%#v, want one full page", caller.calls, items)
	}
	if paging["truncated"] != true || paging["hasMore"] != true || paging["lastCursor"] != "c2" {
		t.Fatalf("paging=%#v, want safe page-boundary cursor", paging)
	}
	if result["hasMore"] != true || result["nextCursor"] != "c2" {
		t.Fatalf("result=%#v, want safe page-boundary cursor fields", result)
	}
	if _, ok := paging["truncatedWithinPage"]; ok {
		t.Fatalf("paging=%#v, want no within-page truncation marker", paging)
	}
}

func TestCrossPlatformCoveragePagedMCPCommandIdentityDedupAndRequestSatisfaction(t *testing.T) {
	cfg := pagedCommandMessagesConfig(nil)
	cfg.ItemIdentityPath = "id"
	caller := &pagedCommandCaller{steps: []scriptedToolStep{
		{text: `{"result":{"messages":[{"id":"m1"}],"hasMore":true,"nextCursor":"c2"}}`},
		{text: `{"result":{"messages":[{"id":"m1"},{"id":"m2"}],"hasMore":true,"nextCursor":"c3"}}`},
	}}

	got, _, err := runPagedCommandTest(t, caller, cfg, "--page-all", "--max-items", "2", "--page-delay", "0")
	if err != nil {
		t.Fatal(err)
	}
	items := got["result"].(map[string]any)["messages"].([]any)
	paging := got["paging"].(map[string]any)
	if len(caller.calls) != 2 || len(items) != 2 || items[0].(map[string]any)["id"] != "m1" || items[1].(map[string]any)["id"] != "m2" {
		t.Fatalf("calls=%#v items=%#v, want stable two-page dedupe", caller.calls, items)
	}
	if paging["requestSatisfied"] != true || paging["sourceExhausted"] != false || paging["hasMore"] != true {
		t.Fatalf("paging=%#v, want satisfied bounded request without source exhaustion", paging)
	}

	missingIdentity := &pagedCommandCaller{steps: []scriptedToolStep{
		{text: `{"result":{"messages":[{"text":"missing id"}],"hasMore":false,"nextCursor":""}}`},
	}}
	got, _, err = runPagedCommandTest(t, missingIdentity, cfg, "--page-all", "--page-delay", "0")
	if err == nil || !strings.Contains(err.Error(), "missing identity path id") {
		t.Fatalf("result=%#v err=%v, want fail-closed identity error", got, err)
	}
	failedPaging := got["paging"].(map[string]any)
	if failedPaging["requestSatisfied"] != false || failedPaging["itemsFetched"] != float64(0) {
		t.Fatalf("paging=%#v, want unsatisfied request with no accepted items", failedPaging)
	}

	for _, tc := range []struct {
		name     string
		response string
		want     string
	}{
		{
			name:     "non-object item",
			response: `{"result":{"messages":["bad"],"hasMore":false,"nextCursor":""}}`,
			want:     "item must be object",
		},
		{
			name:     "empty identity",
			response: `{"result":{"messages":[{"id":"  "}],"hasMore":false,"nextCursor":""}}`,
			want:     "must be non-empty",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &pagedCommandCaller{steps: []scriptedToolStep{{text: tc.response}}}
			if _, _, err := runPagedCommandTest(t, caller, cfg, "--page-all", "--page-delay", "0"); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err=%v, want %q", err, tc.want)
			}
		})
	}

	collection := newPagedCollection(cfg)
	if err := collection.Add([]any{map[string]any{"id": "m1"}, map[string]any{"id": "m2"}}); err != nil {
		t.Fatal(err)
	}
	if collection.Truncate(0) || !collection.Truncate(1) || collection.Total() != 1 {
		t.Fatalf("collection=%#v, want generic truncation to one item", collection.Values())
	}
}

func TestCrossPlatformCoverageChatSearchCommonOwnsBoundedPagination(t *testing.T) {
	caller := &pagedCommandCaller{steps: []scriptedToolStep{
		{text: `{"result":{"groups":[{"openConversationId":"cid-1","title":"one"}],"hasMore":true,"nextCursor":"c2"}}`},
		{text: `{"result":{"groups":[{"openConversationId":"cid-1","title":"duplicate"},{"openConversationId":"cid-2","title":"two"}],"hasMore":true,"nextCursor":"c3"}}`},
	}}
	InitDepsForTest(t, caller)
	var output bytes.Buffer
	deps.Out.w = &output
	cmd := newChatCommand()
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	cmd.SetArgs([]string{
		"search-common", "--nicks", "one,two", "--match-mode", "AND",
		"--limit", "100", "--page-all", "--max-items", "2", "--page-delay", "0",
	})
	if err := corecmd.ExecuteForTest(cmd); err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(output.Bytes(), &payload); err != nil {
		t.Fatalf("stdout=%q err=%v", output.String(), err)
	}
	groups := payload["result"].(map[string]any)["groups"].([]any)
	paging := payload["paging"].(map[string]any)
	if len(groups) != 2 || len(caller.calls) != 2 || caller.calls[0].args["cursor"] != "0" || caller.calls[1].args["cursor"] != "c2" {
		t.Fatalf("groups=%#v calls=%#v", groups, caller.calls)
	}
	if caller.calls[0].server != "chat" || caller.calls[0].tool != "search_common_groups" {
		t.Fatalf("first call=%#v", caller.calls[0])
	}
	if paging["requestSatisfied"] != true || paging["sourceExhausted"] != false || paging["total"].(float64) != 2 {
		t.Fatalf("paging=%#v", paging)
	}
}

func TestCrossPlatformCoveragePagedMCPCommandMaxItemsWithinPageClearsCursor(t *testing.T) {
	caller := &pagedCommandCaller{steps: []scriptedToolStep{
		{text: `{"result":{"messages":[{"id":"m1"},{"id":"m2"}],"hasMore":true,"nextCursor":"c2"}}`},
	}}

	got, _, err := runPagedCommandTest(t, caller, pagedCommandMessagesConfig(nil), "--page-all", "--max-items", "1", "--page-delay", "0")
	if err != nil {
		t.Fatal(err)
	}
	items := got["result"].(map[string]any)["messages"].([]any)
	result := got["result"].(map[string]any)
	paging := got["paging"].(map[string]any)
	if len(items) != 1 || paging["lastCursor"] != "" {
		t.Fatalf("result=%#v, want cleared cursor after within-page truncation", got)
	}
	if result["hasMore"] != true || result["nextCursor"] != "" {
		t.Fatalf("result=%#v, want no token for truncated source page", result)
	}
	if paging["truncatedWithinPage"] != true || paging["resumeCursorReliable"] != false {
		t.Fatalf("paging=%#v, want unreliable resume marker", paging)
	}
}

func TestPagedCollectionTruncateReturnsFalseWhenLimitDoesNotTrim(t *testing.T) {
	collection := newPagedCollection(PagedMCPCommandConfig{})
	if err := collection.Add([]any{map[string]any{"id": "m1"}}); err != nil {
		t.Fatal(err)
	}

	if collection.Truncate(0) {
		t.Fatal("Truncate(0) should not trim")
	}
	if collection.Truncate(1) {
		t.Fatal("Truncate(total) should not trim")
	}
	if collection.Total() != 1 || len(collection.Values()) != 1 {
		t.Fatalf("collection=%#v, want unchanged single item", collection.Values())
	}
}

func TestCrossPlatformCoveragePagedMCPCommandConversationMessagesWithinPageClearsCursor(t *testing.T) {
	caller := &pagedCommandCaller{steps: []scriptedToolStep{
		{text: `{"result":{"conversationMessagesList":[{"openConversationId":"cid1","messages":[{"id":"m1"},{"id":"m2"}]}],"hasMore":true,"nextCursor":"c2"}}`},
	}}

	got, _, err := runPagedCommandTest(t, caller, pagedCommandConversationMessagesConfig(nil), "--page-all", "--max-items", "1", "--page-delay", "0")
	if err != nil {
		t.Fatal(err)
	}
	conversations := got["result"].(map[string]any)["conversationMessagesList"].([]any)
	messages := conversations[0].(map[string]any)["messages"].([]any)
	paging := got["paging"].(map[string]any)
	if len(messages) != 1 || paging["lastCursor"] != "" {
		t.Fatalf("result=%#v, want truncated conversation without cursor", got)
	}
	if paging["truncatedWithinPage"] != true || paging["resumeCursorReliable"] != false {
		t.Fatalf("paging=%#v, want unreliable resume marker", paging)
	}
}

func TestCrossPlatformCoveragePagedMCPCommandPassesCommandContextToCaller(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	caller := &pagedCommandCaller{steps: []scriptedToolStep{
		{text: `{"result":{"messages":[{"id":"m1"}],"hasMore":false,"nextCursor":""}}`},
	}}

	out, _, err := executePagedCommandTestWithContext(t, ctx, caller, pagedCommandMessagesConfig(nil), func(time.Duration) {}, &bytes.Buffer{}, "--page-all", "--page-delay", "0")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out) == "" || len(caller.calls) != 1 {
		t.Fatalf("stdout=%q calls=%#v, want one successful call", out, caller.calls)
	}
	// The test boundary installs a result store (as production does), so the
	// caller sees a derived context; cancellation must still carry through.
	cancel()
	if caller.calls[0].ctx.Err() != context.Canceled {
		t.Fatalf("call ctx=%#v err=%v, want canceled command context", caller.calls[0].ctx, caller.calls[0].ctx.Err())
	}
}

func TestCrossPlatformCoveragePagedMCPCommandStopsWhenContextCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	caller := &pagedCommandCaller{steps: []scriptedToolStep{
		{text: `{"result":{"messages":[{"id":"m1"}],"hasMore":true,"nextCursor":"c2"}}`},
		{text: `{"result":{"messages":[{"id":"m2"}],"hasMore":false,"nextCursor":""}}`},
	}}
	caller.onCall = func(context.Context, int) { cancel() }
	var out bytes.Buffer

	stdout, stderr, err := executePagedCommandTestWithContext(t, ctx, caller, pagedCommandMessagesConfig(nil), nil, &out, "--page-all", "--page-delay", "10")
	if strings.TrimSpace(stdout) == "" {
		t.Fatal("stdout is empty, want partial pagination JSON")
	}
	if err == nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v, want context canceled", err)
	}
	if !strings.Contains(stderr, "pagination stopped at page 2") || len(caller.calls) != 1 {
		t.Fatalf("stderr=%q calls=%#v, want cancellation before second call", stderr, caller.calls)
	}
	var got map[string]any
	if unmarshalErr := json.Unmarshal([]byte(stdout), &got); unmarshalErr != nil {
		t.Fatalf("stdout JSON = %q, err = %v", stdout, unmarshalErr)
	}
	paging := got["paging"].(map[string]any)
	if paging["partial"] != true || paging["failedPage"].(float64) != 2 || paging["itemsFetched"].(float64) != 1 {
		t.Fatalf("paging=%#v, want partial cancellation metadata", paging)
	}
}

func TestCrossPlatformCoverageUnifiedPagedFailureRetainsPartialBusinessData(t *testing.T) {
	oldDeps := deps
	t.Cleanup(func() { deps = oldDeps })
	caller := &pagedCommandCaller{steps: []scriptedToolStep{
		{text: `{"result":{"messages":[{"id":"m1"}],"hasMore":true,"nextCursor":"c2"}}`},
		{err: errors.New("page two failed")},
	}}
	InitDeps(caller)
	var stdout, stderr bytes.Buffer
	deps.Out.w = &stdout
	deps.Out.errW = &stderr

	cmd := &cobra.Command{
		Use:           "paged",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return RunPagedMCPCommand(cmd, pagedCommandMessagesConfig(nil))
		},
	}
	output.SetCommandRollout(cmd, output.RolloutUnifiedActive)
	ctx, _ := output.WithResultStore(context.Background())
	cmd.SetContext(ctx)
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.Flags().String("cursor", "0", "")
	AddPagedMCPFlags(cmd)
	cmd.SetArgs([]string{"--page-all", "--page-delay", "0"})

	err := corecmd.ExecuteForTest(cmd)
	if err == nil {
		t.Fatal("unified pagination failure returned nil")
	}
	if stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("unified pagination failure leaked legacy output: stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
	var failure *PagedReadFailure
	if !errors.As(err, &failure) || failure.Error() != failure.Cause.Error() {
		t.Fatalf("error = %#v, want paged read failure preserving the cause", err)
	}
	partial := failure.PartialResult
	paging := partial["paging"].(map[string]any)
	messages := partial["result"].(map[string]any)["messages"].([]any)
	if len(messages) != 1 || paging["partial"] != true || paging["failedPage"] != 2 || paging["lastCursor"] != "c2" {
		t.Fatalf("partial business data = %#v", partial)
	}
}

func TestCrossPlatformCoverageIncompleteResultErrorPreservesTypedCauseContract(t *testing.T) {
	nextRetry := time.Date(2026, 9, 8, 8, 9, 10, 0, time.UTC)
	serverRetryable := true
	cause := apperrors.NewAPI(
		"upstream throttled",
		apperrors.WithRetryable(true),
		apperrors.WithRetryAfterSeconds(17),
		apperrors.WithNextRetryAt(nextRetry),
		apperrors.WithServerKey("im"),
		apperrors.WithOrigin("mcp_gateway"),
		apperrors.WithRPCCode(-32029),
		apperrors.WithRPCData(json.RawMessage(`{"request":"safe-fixture"}`)),
		apperrors.WithServerDiag(apperrors.ServerDiagnostics{
			TraceID:         "trace-fixture",
			ServerErrorCode: "RATE_LIMITED",
			TechnicalDetail: "quota exhausted",
			ServerRetryable: &serverRetryable,
		}),
	)
	err := NewIncompleteResultError(
		"partial read",
		cause,
		false,
		apperrors.WithReason("pagination_partial_failure"),
		apperrors.WithFailureStage("pagination"),
		apperrors.WithDetails(map[string]any{"partialResult": map[string]any{"count": 1}}),
	)
	var typed *apperrors.Error
	if !errors.As(err, &typed) || !errors.Is(err, cause) {
		t.Fatalf("wrapped error = %#v, want typed cause chain", err)
	}
	if typed.Category != apperrors.CategoryAPI || typed.Reason != "pagination_partial_failure" ||
		!typed.RetryableSet || !typed.Retryable || typed.RetryAfterSeconds == nil || *typed.RetryAfterSeconds != 17 ||
		typed.NextRetryAt == nil || !typed.NextRetryAt.Equal(nextRetry) || typed.ServerKey != "im" ||
		typed.Origin != "mcp_gateway" || typed.RPCCode != -32029 ||
		string(typed.RPCData) != `{"request":"safe-fixture"}` ||
		typed.ServerDiag.TraceID != "trace-fixture" || typed.ServerDiag.ServerErrorCode != "RATE_LIMITED" {
		t.Fatalf("typed contract was not preserved: %#v", typed)
	}
	if typed.Details["partialResult"] == nil || typed.FailureStage != "pagination" {
		t.Fatalf("outer partial contract = %#v", typed)
	}

	outerOrigin := NewIncompleteResultError(
		"partial shortcut read",
		cause,
		false,
		apperrors.WithOrigin("shortcut"),
		apperrors.WithReason("resource_download_partial_failure"),
	)
	if !errors.As(outerOrigin, &typed) || typed.Origin != "shortcut" || typed.ServerKey != "im" ||
		typed.RPCCode != -32029 || typed.ServerDiag.TraceID != "trace-fixture" {
		t.Fatalf("outer origin did not win while preserving cause diagnostics: %#v", typed)
	}

	canceled := NewIncompleteResultError("cancelled after page one", context.Canceled, true)
	if !errors.As(canceled, &typed) || !errors.Is(canceled, context.Canceled) ||
		!typed.RetryableSet || typed.Retryable {
		t.Fatalf("cancellation retry contract = %#v", canceled)
	}
}

func TestCrossPlatformCoverageUnifiedPagedDryRunStoresPreview(t *testing.T) {
	oldDeps := deps
	t.Cleanup(func() { deps = oldDeps })
	caller := &pagedCommandCaller{dry: true}
	InitDeps(caller)
	var stdout bytes.Buffer
	deps.Out.w = &stdout

	cmd := &cobra.Command{
		Use:          "paged",
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return RunPagedMCPCommand(cmd, pagedCommandMessagesConfig(nil))
		},
	}
	output.SetCommandRollout(cmd, output.RolloutUnifiedActive)
	ctx, _ := output.WithResultStore(context.Background())
	cmd.SetContext(ctx)
	cmd.SetOut(&stdout)
	cmd.Flags().String("cursor", "0", "")
	AddPagedMCPFlags(cmd)
	cmd.SetArgs([]string{"--page-all", "--page-limit", "3", "--page-delay", "0"})

	executed, err := corecmd.ExecuteContextCForTest(cmd, ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(caller.calls) != 0 {
		t.Fatalf("calls = %#v, want no remote call", caller.calls)
	}
	if _, emitted, err := output.EmitStoredResult(executed); err != nil || !emitted {
		t.Fatalf("emit stored preview: emitted=%t err=%v", emitted, err)
	}
	var envelope map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
		t.Fatalf("decode unified preview: %v", err)
	}
	if envelope["ok"] != true || envelope["dry_run"] != true {
		t.Fatalf("envelope = %#v, want successful dry-run", envelope)
	}
	data, _ := envelope["data"].(map[string]any)
	if data["dry_run"] != true {
		t.Fatalf("data = %#v, want paged request preview", data)
	}
}

func TestCrossPlatformCoverageUnifiedSinglePageDryRunStoresCommandResult(t *testing.T) {
	oldDeps := deps
	t.Cleanup(func() { deps = oldDeps })
	caller := &pagedCommandCaller{dry: true}
	InitDeps(caller)
	var stdout bytes.Buffer
	deps.Out.w = &stdout

	cmd := &cobra.Command{
		Use:          "paged",
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return RunPagedMCPCommand(cmd, pagedCommandMessagesConfig(nil))
		},
	}
	output.SetCommandRollout(cmd, output.RolloutUnifiedActive)
	ctx, _ := output.WithResultStore(context.Background())
	cmd.SetContext(ctx)
	cmd.SetOut(&stdout)
	cmd.Flags().String("cursor", "0", "")
	AddPagedMCPFlags(cmd)

	executed, err := corecmd.ExecuteContextCForTest(cmd, ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(caller.calls) != 0 {
		t.Fatalf("single-page dry-run made remote calls: %#v", caller.calls)
	}
	if _, emitted, err := output.EmitStoredResult(executed); err != nil || !emitted {
		t.Fatalf("emit stored preview: emitted=%t err=%v", emitted, err)
	}
	var envelope map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
		t.Fatalf("decode unified preview: %v", err)
	}
	data, _ := envelope["data"].(map[string]any)
	paging, _ := data["paging"].(map[string]any)
	if envelope["ok"] != true || envelope["dry_run"] != true ||
		data["dry_run"] != true || paging["pageAll"] != false {
		t.Fatalf("single-page dry-run envelope = %#v", envelope)
	}
}

func TestCrossPlatformCoveragePagedMCPCommandPropagatesAggregatedOutputErrors(t *testing.T) {
	tests := []struct {
		name       string
		steps      []scriptedToolStep
		args       []string
		wantStderr string
	}{
		{
			name: "normal end",
			steps: []scriptedToolStep{
				{text: `{"result":{"messages":[{"id":"m1"}],"hasMore":false,"nextCursor":""}}`},
			},
			args: []string{"--page-all", "--page-delay", "0"},
		},
		{
			name: "max items truncation",
			steps: []scriptedToolStep{
				{text: `{"result":{"messages":[{"id":"m1"},{"id":"m2"}],"hasMore":true,"nextCursor":"c2"}}`},
			},
			args: []string{"--page-all", "--max-items", "1", "--page-delay", "0"},
		},
		{
			name: "page limit truncation",
			steps: []scriptedToolStep{
				{text: `{"result":{"messages":[{"id":"m1"}],"hasMore":true,"nextCursor":"c2"}}`},
			},
			args: []string{"--page-all", "--page-limit", "1", "--page-delay", "0"},
		},
		{
			name: "partial result after later failure",
			steps: []scriptedToolStep{
				{text: `{"result":{"messages":[{"id":"m1"}],"hasMore":true,"nextCursor":"c2"}}`},
				{err: errors.New("page failed")},
			},
			args:       []string{"--page-all", "--page-delay", "0"},
			wantStderr: "pagination stopped at page 2",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// TC-output-error: aggregate stdout write failures must fail the command.
			caller := &pagedCommandCaller{steps: tt.steps}
			_, stderr, err := executePagedCommandTest(t, caller, pagedCommandMessagesConfig(nil), func(time.Duration) {}, failingWriter{}, tt.args...)
			if err == nil || !strings.Contains(err.Error(), "write failed") {
				t.Fatalf("err=%v, want propagated write failure", err)
			}
			if tt.wantStderr != "" && !strings.Contains(stderr, tt.wantStderr) {
				t.Fatalf("stderr=%q, want %q", stderr, tt.wantStderr)
			}
		})
	}
}

func TestPagedMCPCommandInt64CursorAndItemsPath(t *testing.T) {
	caller := &pagedCommandCaller{steps: []scriptedToolStep{
		{text: `{"result":{"items":[{"id":"f1"}],"hasMore":true,"nextCursor":20}}`},
		{text: `{"result":{"items":[{"id":"f2"}],"hasMore":false,"nextCursor":0}}`},
	}}
	cfg := PagedMCPCommandConfig{
		ServerID:    "im",
		ToolName:    "list_message_favorites",
		ItemPath:    "result.items",
		CursorPath:  "result.nextCursor",
		HasMorePath: "result.hasMore",
		CursorArg:   "cursor",
		CursorKind:  PagedCursorInt64,
		BuildArgs: func(cmd *cobra.Command) (map[string]any, error) {
			return map[string]any{"cursor": int64(0), "size": "20"}, nil
		},
		Fallback: func(map[string]any) error { return nil },
	}
	got, _, err := runPagedCommandTest(t, caller, cfg, "--page-all", "--page-delay", "0")
	if err != nil {
		t.Fatal(err)
	}
	items := got["result"].(map[string]any)["items"].([]any)
	if len(items) != 2 || caller.calls[1].args["cursor"] != int64(20) {
		t.Fatalf("items=%#v calls=%#v", items, caller.calls)
	}
}

func TestCrossPlatformCoveragePagedMCPCommandInt64CursorRejectsNonNumericNextCursor(t *testing.T) {
	caller := &pagedCommandCaller{steps: []scriptedToolStep{
		{text: `{"result":{"items":[{"id":"f1"}],"hasMore":true,"nextCursor":"not-a-number"}}`},
	}}
	cfg := PagedMCPCommandConfig{
		ServerID:    "im",
		ToolName:    "list_message_favorites",
		ItemPath:    "result.items",
		CursorPath:  "result.nextCursor",
		HasMorePath: "result.hasMore",
		CursorArg:   "cursor",
		CursorKind:  PagedCursorInt64,
		BuildArgs: func(cmd *cobra.Command) (map[string]any, error) {
			return map[string]any{"cursor": int64(0), "size": "20"}, nil
		},
		Fallback: func(map[string]any) error { return nil },
	}
	got, stderr, err := runPagedCommandTest(t, caller, cfg, "--page-all", "--page-delay", "0")
	if err == nil || !strings.Contains(err.Error(), "base-10 int64 string") {
		t.Fatalf("err=%v, want invalid int64 cursor error", err)
	}
	if !strings.Contains(stderr, "pagination stopped at page 1:") {
		t.Fatalf("stderr=%q", stderr)
	}
	paging := got["paging"].(map[string]any)
	if paging["partial"] != true || paging["failedPage"] != float64(1) || paging["failedCursor"] != "" ||
		paging["resumeCursorReliable"] != false || paging["pagesFetched"].(float64) != 1 {
		t.Fatalf("paging = %#v", paging)
	}
	if len(caller.calls) != 1 {
		t.Fatalf("calls=%#v, want no second call with cursor 0", caller.calls)
	}
}

func TestPagedMCPCommandFirstPageFailureReturnsNoPartial(t *testing.T) {
	caller := &pagedCommandCaller{steps: []scriptedToolStep{{err: errors.New("boom")}}}
	got, _, err := runPagedCommandTest(t, caller, pagedCommandMessagesConfig(nil), "--page-all")
	if err == nil || got != nil {
		t.Fatalf("result=%#v err=%v, want first-page error without stdout", got, err)
	}
}

func TestPagedMCPCommandLaterFailureOutputsPartial(t *testing.T) {
	caller := &pagedCommandCaller{steps: []scriptedToolStep{
		{text: `{"result":{"messages":[{"id":"m1"}],"hasMore":true,"nextCursor":"c2"}}`},
		{err: errors.New("page failed")},
	}}
	got, stderr, err := runPagedCommandTest(t, caller, pagedCommandMessagesConfig(nil), "--page-all", "--page-delay", "0")
	if err == nil || !strings.Contains(stderr, "pagination stopped") {
		t.Fatalf("err=%v stderr=%q", err, stderr)
	}
	paging := got["paging"].(map[string]any)
	if paging["partial"] != true || paging["failedPage"].(float64) != 2 || paging["itemsFetched"].(float64) != 1 {
		t.Fatalf("paging = %#v", paging)
	}
}

func TestPagedMCPCommandCursorCycleOutputsPartial(t *testing.T) {
	caller := &pagedCommandCaller{steps: []scriptedToolStep{
		{text: `{"result":{"messages":[{"id":"m1"}],"hasMore":true,"nextCursor":"0"}}`},
	}}
	got, _, err := runPagedCommandTest(t, caller, pagedCommandMessagesConfig(nil), "--page-all", "--page-delay", "0")
	if err == nil {
		t.Fatal("cursor cycle should return error")
	}
	paging := got["paging"].(map[string]any)
	if paging["partial"] != true || paging["pagesFetched"].(float64) != 1 {
		t.Fatalf("paging = %#v", paging)
	}
}

func TestPagedMCPCommandSetJSONPathRejectsNonObjectIntermediate(t *testing.T) {
	root := map[string]any{"result": "not-object"}

	if setJSONPath(root, "result.messages", []any{}) {
		t.Fatal("setJSONPath should reject a non-object intermediate")
	}
	if root["result"] != "not-object" {
		t.Fatalf("root=%#v, want original intermediate preserved", root)
	}
}

func TestPagedMCPCommandCursorValueKeyCoversBoundaryKinds(t *testing.T) {
	if got := cursorValueKey(7, PagedCursorInt64); got != "7" {
		t.Fatalf("int cursor key=%q, want 7", got)
	}
	if got := cursorValueKey(nil, PagedCursorString); got != "" {
		t.Fatalf("nil string cursor key=%q, want empty", got)
	}
}

func TestPagedMCPCommandNormalizeCursorArgCoversBoundaryKinds(t *testing.T) {
	tests := []struct {
		name    string
		value   any
		kind    PagedCursorKind
		want    any
		wantErr string
	}{
		{
			name:  "nil string cursor",
			value: nil,
			kind:  PagedCursorString,
			want:  "",
		},
		{
			name:  "int64 cursor",
			value: int64(9),
			kind:  PagedCursorInt64,
			want:  int64(9),
		},
		{
			name:  "int cursor",
			value: 10,
			kind:  PagedCursorInt64,
			want:  int64(10),
		},
		{
			name:  "numeric string cursor",
			value: " 11 ",
			kind:  PagedCursorInt64,
			want:  int64(11),
		},
		{
			name:    "fractional float cursor",
			value:   1.5,
			kind:    PagedCursorInt64,
			wantErr: "must be an integer",
		},
		{
			name:    "unsupported cursor type",
			value:   []string{"bad"},
			kind:    PagedCursorInt64,
			wantErr: "int64-compatible",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := normalizeCursorArg(tt.value, tt.kind)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("value=%#v err=%v, want %q", tt.value, err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Fatalf("value=%#v got=%#v, want %#v", tt.value, got, tt.want)
			}
		})
	}
}

func TestCrossPlatformCoveragePagedCommandDeadlineAndEmptyPages(t *testing.T) {
	cfg := pagedCommandMessagesConfig(nil)
	t.Run("deadline before first page", func(t *testing.T) {
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()
		caller := &pagedCommandCaller{}
		out, _, err := executePagedCommandTestWithContext(t, ctx, caller, cfg, nil, &bytes.Buffer{}, "--page-all")
		var typed *apperrors.Error
		if !errors.As(err, &typed) || typed.Reason != "timeout" || !typed.Retryable ||
			apperrors.ExitCode(err) != 1 || out != "" || len(caller.calls) != 0 {
			t.Fatalf("out=%q calls=%d error=%#v", out, len(caller.calls), err)
		}
	})
	t.Run("deadline while fetching next page", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 380*time.Millisecond)
		defer cancel()
		caller := &pagedCommandCaller{
			steps: []scriptedToolStep{
				{text: `{"result":{"messages":[{"id":"first"}],"hasMore":true,"nextCursor":"after-first"}}`},
				{err: context.DeadlineExceeded},
			},
			onCall: func(ctx context.Context, index int) {
				if index == 2 {
					<-ctx.Done()
				}
			},
		}
		out, stderr, err := executePagedCommandTestWithContext(t, ctx, caller, cfg, nil, &bytes.Buffer{}, "--page-all", "--page-delay", "0")
		if err != nil || stderr != "" || !strings.Contains(out, `"stopReason": "deadline"`) ||
			!strings.Contains(out, `"id": "first"`) || !strings.Contains(out, `"lastCursor": "after-first"`) {
			t.Fatalf("out=%q stderr=%q err=%v", out, stderr, err)
		}
	})
	t.Run("empty continuation is not a terminal page", func(t *testing.T) {
		caller := &pagedCommandCaller{steps: []scriptedToolStep{
			{text: `{"result":{"messages":[{"id":"first"}],"hasMore":true,"nextCursor":""}}`},
		}}
		got, stderr, err := runPagedCommandTest(t, caller, cfg, "--page-all")
		state := got["paging"].(map[string]any)
		if err == nil || state["stopReason"] != "missing_cursor" || len(caller.calls) != 1 ||
			state["failedPage"] != float64(1) || !strings.Contains(stderr, "pagination stopped at page 1:") {
			t.Fatalf("empty cursor presented as a complete page: %#v, %v", got, err)
		}
	})
	t.Run("three empty pages with moving cursors", func(t *testing.T) {
		caller := &pagedCommandCaller{steps: []scriptedToolStep{
			{text: `{"result":{"messages":[],"hasMore":true,"nextCursor":"a"}}`},
			{text: `{"result":{"messages":[],"hasMore":true,"nextCursor":"b"}}`},
			{text: `{"result":{"messages":[],"hasMore":true,"nextCursor":"c"}}`},
		}}
		got, _, err := runPagedCommandTest(t, caller, cfg, "--page-all", "--page-delay", "0")
		if apperrors.ExitCode(err) != 1 || len(caller.calls) != 3 || got["paging"].(map[string]any)["stopReason"] != "empty_pages" {
			t.Fatalf("empty pages were treated as a valid empty result: %#v, %v", got, err)
		}
	})
}

func TestCrossPlatformCoveragePagedCommandDeadlineKeepsClassifiedFailure(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cause error
		exit  int
	}{
		{"401", apperrors.NewAuth("HTTP 401"), 2},
		{"PAT", &PATError{RawJSON: `{"code":"PAT_NO_PERMISSION"}`}, 4},
		{"429", apperrors.NewAPI("HTTP 429", apperrors.WithRetryAfterSeconds(17)), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				caller := &pagedCommandCaller{
					steps: []scriptedToolStep{
						{text: `{"result":{"messages":[{"id":"kept"}],"hasMore":true,"nextCursor":"c2"}}`},
						{err: tc.cause},
					},
					onCall: func(ctx context.Context, index int) {
						if index == 2 {
							<-ctx.Done()
						}
					},
				}
				out, _, err := executePagedCommandTestWithContext(t, ctx, caller, pagedCommandMessagesConfig(nil),
					nil, &bytes.Buffer{}, "--page-all", "--page-delay", "0")
				if !errors.Is(err, tc.cause) || apperrors.ExitCode(err) != tc.exit ||
					!strings.Contains(out, `"stopReason": "fetch_error"`) || !strings.Contains(out, `"id": "kept"`) {
					t.Fatalf("output=%s err=%v", out, err)
				}
				var typed *apperrors.Error
				if tc.exit == 1 && (!errors.As(err, &typed) || typed.RetryAfterSeconds == nil || *typed.RetryAfterSeconds != 17) {
					t.Fatalf("lost rate limit: %#v", err)
				}
			})
		})
	}
}

func TestCrossPlatformCoverageIncompleteResultErrorLegacyExitCodes(t *testing.T) {
	for _, tc := range []struct {
		cause     error
		exit      int
		category  apperrors.Category
		retryable bool
	}{
		{&CLIError{Code: CodeAuthTokenExpired}, 2, apperrors.CategoryAuth, false},
		{&CLIError{Code: CodeInvalidParam}, 3, apperrors.CategoryValidation, false},
		{&CLIError{Code: CodeUnclassified}, 5, apperrors.CategoryInternal, true},
		{&CLIError{Code: CodeAuthPermission}, 4, "permission", false},
		{&PATError{RawJSON: `{"code":"PAT_NO_PERMISSION"}`}, 4, "permission", false},
		{&apperrors.PATError{RawJSON: `{"code":"PAT_NO_PERMISSION"}`}, 4, "permission", false},
	} {
		err := NewIncompleteResultError("partial", tc.cause, true)
		if !errors.Is(err, tc.cause) || apperrors.ExitCode(err) != tc.exit {
			t.Fatalf("cause=%v returned %#v", tc.cause, err)
		}
		var typed *apperrors.Error
		if tc.exit == ExitPermission {
			if err != tc.cause || errors.As(err, &typed) {
				t.Fatalf("permission receipt was reclassified: %#v", err)
			}
			var buf bytes.Buffer
			var wire struct{ Error map[string]any }
			if apperrors.PrintJSON(&buf, err) != nil || json.Unmarshal(buf.Bytes(), &wire) != nil ||
				wire.Error["category"] != string(tc.category) || wire.Error["retryable"] != tc.retryable {
				t.Fatalf("wrong permission category or retry decision: %s", buf.String())
			}
			continue
		}
		if !errors.As(err, &typed) || typed.Category != tc.category || !typed.RetryableSet || typed.Retryable != tc.retryable {
			t.Fatalf("wrong incomplete result: %#v", err)
		}
	}
}
