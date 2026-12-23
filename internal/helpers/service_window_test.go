// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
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
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
)

// runServiceWindowCommandOutput 经准备后的命令树与统一渲染器返回实际 JSON 信封。
func runServiceWindowCommandOutput(t *testing.T, args ...string) (map[string]any, error) {
	t.Helper()
	ctx, _ := output.WithResultStore(context.Background())
	root := newServiceWindowCommand()
	root.SetContext(ctx)
	root.PersistentFlags().Bool("yes", false, "")
	root.PersistentFlags().Bool("dry-run", false, "")
	root.PersistentFlags().String("format", "json", "")
	var stdout strings.Builder
	root.SetOut(&stdout)
	root.SetErr(io.Discard)
	root.SetArgs(args)
	executed, err := corecmd.ExecuteCForTest(root)
	if err != nil {
		return nil, err
	}
	_, emitted, err := output.EmitStoredResult(executed)
	if err != nil {
		return nil, err
	}
	if !emitted {
		return nil, nil
	}
	var envelope map[string]any
	if err := json.Unmarshal([]byte(stdout.String()), &envelope); err != nil {
		t.Fatalf("解析统一结果失败：%v\n%s", err, stdout.String())
	}
	return envelope, nil
}

func runServiceWindowCommand(t *testing.T, args ...string) error {
	t.Helper()
	_, err := runServiceWindowCommandOutput(t, args...)
	return err
}

const serviceWindowSuccessFixture = `{"success":true,"errorCode":null,"errorMsg":null,"result":true}`

// serviceWindowJSONContent 是 V2 文档 JSON 正文样例（纯文本「正文内容」4 字，
// 未显式传 --plain-text-length 时 CLI 会自动补 4）。
const serviceWindowJSONContent = `["root",{},["p",{},["span",{"data-type":"text"},["span",{"data-type":"leaf"},"正文内容"]]]]`

// serviceWindowCase 描述一个工具叶子的最小可执行调用与期望入参。
type serviceWindowCase struct {
	tool  string
	write bool
	args  []string
	want  map[string]any
}

// TestCrossPlatformCoverageServiceWindowRoutesAllTools 覆盖本期 16 个有效工具的
// 派发路由与入参装配：server 必须是 helper-only 的 service-window 端点，
// tool 必须是 MCP 侧正式英文工具名，参数键必须是服务端 DTO 字段。
// article 创作类（create_article_draft / create_article_preview /
// create_article_publish）本期下线，不在本表；装配用例把未注册叶子挂到最小
// root 离线执行，恢复注册后改用完整命令树即可。
func TestCrossPlatformCoverageServiceWindowRoutesAllTools(t *testing.T) {
	cases := []serviceWindowCase{
		{tool: "get_doc_content_meta", args: []string{"article", "resolve-doc", "--doc-url", "https://alidocs.dingtalk.com/i/abc"},
			want: map[string]any{"docUrl": "https://alidocs.dingtalk.com/i/abc"}},
		{tool: "get_article_stat_summary",
			args: []string{"article", "stat", "--record-id", "123"}, want: map[string]any{"recordId": 123}},
		{tool: "list_article_metric_users",
			args: []string{"article", "metric-users", "--record-id", "123", "--metric", "LIKE", "--size", "20"},
			want: map[string]any{"recordId": 123, "metric": "LIKE", "size": 20}},
		{tool: "get_article_metric_user_count",
			args: []string{"article", "metric-user-count", "--record-id", "123", "--metric", "VISIT"},
			want: map[string]any{"recordId": 123, "metric": "VISIT"}},
		{tool: "list_article_comments",
			args: []string{"article", "comments", "--record-id", "123", "--offset", "0", "--size", "5"},
			want: map[string]any{"recordId": 123, "size": 5}},
		{tool: "list_articles",
			args: []string{"article", "list", "--record-state", "DRAFT", "--created-by-me"},
			want: map[string]any{"recordState": "DRAFT", "createdByMe": true, "size": 10}},
		{tool: "list_follower_tags", args: []string{"tag", "list"}, want: map[string]any{}},
		{tool: "create_follower_tag", write: true,
			args: []string{"tag", "create", "--name", "高活跃粉丝"}, want: map[string]any{"name": "高活跃粉丝"}},
		{tool: "delete_follower_tag", write: true,
			args: []string{"tag", "delete", "--tag-key", "tag-uuid"}, want: map[string]any{"tagKey": "tag-uuid"}},
		{tool: "list_tag_followers",
			args: []string{"tag", "followers", "--tag-key", "tag-uuid", "--size", "5"},
			want: map[string]any{"tagKey": "tag-uuid", "size": 5}},
		{tool: "update_tag_followers", write: true,
			args: []string{"tag", "add-users", "--tag-key", "tag-uuid", "--uids", "1001,1002"},
			want: map[string]any{"tagKey": "tag-uuid", "uids": []int64{1001, 1002}}},
		{tool: "update_untag_followers", write: true,
			args: []string{"tag", "remove-users", "--tag-key", "tag-uuid", "--uids", "1002"},
			want: map[string]any{"tagKey": "tag-uuid", "uids": []int64{1002}}},
		{tool: "list_followed_accounts", args: []string{"my", "accounts"}, want: map[string]any{}},
		{tool: "list_pushed_messages",
			args: []string{"my", "messages", "--account-id", "205070996", "--size", "5"},
			want: map[string]any{"accountId": "205070996", "size": 5}},
		{tool: "list_followed_articles",
			args: []string{"my", "articles", "--account-id", "205070996-123456789", "--start-time", "2026-12-01T00:00:00+08:00"},
			want: map[string]any{"accountId": "205070996-123456789", "startTime": "2026-12-01T00:00:00+08:00", "size": 10}},
		{tool: "list_service_window_followers",
			args: []string{"follower", "list", "--page-size", "20", "--tag-key", "tag-uuid", "--skip-count"},
			want: map[string]any{"pageSize": 20, "tagKey": "tag-uuid", "skipCount": true}},
	}

	if len(cases) != 16 {
		t.Fatalf("应覆盖 16 个有效服务窗工具，实际 %d 个", len(cases))
	}

	for _, tc := range cases {
		t.Run(tc.tool, func(t *testing.T) {
			fake := &sportFakeCaller{blocks: 1, text: serviceWindowSuccessFixture}
			InitDepsForTest(t, fake)
			args := append([]string{}, tc.args...)
			if tc.write {
				args = append(args, "--yes")
			}
			if _, err := runServiceWindowCommandOutput(t, args...); err != nil {
				t.Fatalf("执行失败：%v", err)
			}
			wantCall := serviceWindowServerID + "/" + tc.tool
			if len(fake.calls) != 1 || fake.calls[0] != wantCall {
				t.Fatalf("应恰好调用一次 %s，实际: %v", wantCall, fake.calls)
			}
			if !reflect.DeepEqual(fake.arguments[0], tc.want) {
				t.Fatalf("入参不符：got=%v want=%v", fake.arguments[0], tc.want)
			}
		})
	}
}

// TestCrossPlatformCoverageServiceWindowDraftAssemblesNestedContent 验证文章内容
// 与受众的平铺 flag 会装配为 content/audience 嵌套对象，布尔开关仅显式传参才下发。
// article draft 本期未挂回 article 组，用例直接把叶子挂到最小 root 执行。
func TestCrossPlatformCoverageServiceWindowDraftAssemblesNestedContent(t *testing.T) {
	fake := &sportFakeCaller{blocks: 1, text: serviceWindowSuccessFixture}
	InitDepsForTest(t, fake)
	_, err := runServiceWindowLeafOutput(t, newServiceWindowArticleDraftCommand,
		"--title", "季度总结",
		"--content-source", "INLINE",
		"--content", serviceWindowJSONContent,
		"--cover", "https://img/cover.png",
		"--content-type", "ARTICLE",
		"--plain-text-length", "120",
		"--push-scope", "TAG",
		"--tag-keys", "t1,t2",
		"--comment-enable=false",
		"--view-stat-enable",
		"--sw-account-id", "ding123",
		"--yes",
	)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"swAccountId":    "ding123",
		"commentEnable":  false,
		"viewStatEnable": true,
		"content": map[string]any{
			"title": "季度总结", "contentSource": "INLINE", "content": serviceWindowJSONContent,
			"cover": "https://img/cover.png", "contentType": "ARTICLE", "plainTextLength": 120,
		},
		"audience": map[string]any{"pushScope": "TAG", "tagKeys": []string{"t1", "t2"}},
	}
	if !reflect.DeepEqual(fake.arguments[0], want) {
		t.Fatalf("嵌套入参不符：got=%v want=%v", fake.arguments[0], want)
	}
}

// TestCrossPlatformCoverageServiceWindowPublishDirectContent 验证直接带内容发布
// 时会同时下发 content 与 publishMode，未提供的受众与开关不会出现在入参中。
// article publish 本期未挂回 article 组，用例直接把叶子挂到最小 root 执行。
func TestCrossPlatformCoverageServiceWindowPublishDirectContent(t *testing.T) {
	fake := &sportFakeCaller{blocks: 1, text: serviceWindowSuccessFixture}
	InitDepsForTest(t, fake)
	if _, err := runServiceWindowLeafOutput(t, newServiceWindowArticlePublishCommand,
		"--publish-mode", "SCHEDULE",
		"--schedule-time", "2026-12-08T16:00:00+08:00",
		"--title", "季度总结",
		"--content-source", "INLINE",
		"--content", serviceWindowJSONContent,
		"--push-scope", "ALL",
		"--yes",
	); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"publishMode":  "SCHEDULE",
		"scheduleTime": "2026-12-08T16:00:00+08:00",
		"content": map[string]any{
			"title": "季度总结", "contentSource": "INLINE", "content": serviceWindowJSONContent,
			"plainTextLength": 4,
		},
		"audience": map[string]any{"pushScope": "ALL"},
	}
	if !reflect.DeepEqual(fake.arguments[0], want) {
		t.Fatalf("发布入参不符：got=%v want=%v", fake.arguments[0], want)
	}
}

// TestCrossPlatformCoverageServiceWindowDryRunSkipsToolCall 验证 dry-run 只回显
// 本地装配后的请求（含写操作），不发起远端调用。
func TestCrossPlatformCoverageServiceWindowDryRunSkipsToolCall(t *testing.T) {
	fake := &sportFakeCaller{dryRun: true}
	InitDepsForTest(t, fake)
	envelope, err := runServiceWindowCommandOutput(t,
		"--dry-run", "tag", "create", "--name", "高活跃粉丝",
	)
	if err != nil {
		t.Fatal(err)
	}
	if envelope["dry_run"] != true || len(fake.calls) != 0 {
		t.Fatalf("dry-run 不应执行工具：envelope=%v calls=%v", envelope, fake.calls)
	}
	data, ok := envelope["data"].(map[string]any)
	if !ok || data["tool"] != "create_follower_tag" || data["executed"] != false {
		t.Fatalf("dry-run 应回显工具与未执行标记，实际: %v", envelope["data"])
	}
	arguments, ok := data["arguments"].(map[string]any)
	if !ok || arguments["name"] != "高活跃粉丝" {
		t.Fatalf("dry-run 应回显装配后的 arguments，实际: %v", data["arguments"])
	}
}

// TestCrossPlatformCoverageServiceWindowArticleListPassesThroughLinks 验证 article list /
// my articles 原样透传服务端返回（含文章详情页链接 url / articleOpenId）：CLI 不定义
// 文章列表 DTO、不做字段裁剪，MCP 补齐链接字段后无需改 CLI；若输出层新增投影，本用例会失败。
func TestCrossPlatformCoverageServiceWindowArticleListPassesThroughLinks(t *testing.T) {
	const fixture = `{"success":true,"result":{"list":[{"recordId":900001,"title":"文章标题","url":"https://pre-ow.dingtalk.com/article/SWA00xxxx","articleOpenId":"SWA00xxxx"}],"total":1,"hasMore":false}}`
	for _, tc := range []struct {
		name string
		args []string
	}{
		{name: "article list", args: []string{"article", "list"}},
		{name: "my articles", args: []string{"my", "articles"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &sportFakeCaller{blocks: 1, text: fixture}
			InitDepsForTest(t, fake)
			envelope, err := runServiceWindowCommandOutput(t, tc.args...)
			if err != nil {
				t.Fatalf("执行失败：%v", err)
			}
			data, _ := envelope["data"].(map[string]any)
			result, _ := data["result"].(map[string]any)
			list, _ := result["list"].([]any)
			if len(list) != 1 {
				t.Fatalf("列表应透传 1 条，实际：%v", envelope["data"])
			}
			item, _ := list[0].(map[string]any)
			if item["url"] != "https://pre-ow.dingtalk.com/article/SWA00xxxx" || item["articleOpenId"] != "SWA00xxxx" {
				t.Fatalf("文章链接字段应原样透传，实际：%v", item)
			}
		})
	}
}

// TestCrossPlatformCoverageServiceWindowV2ContentContract 验证 INLINE 正文必须是
// V2 文档 JSON：HTML/非 root/非法结构在本地拦截（validation 3），合法正文按
// 纯文本字数自动补 plainTextLength，显式传值不覆盖。
func TestCrossPlatformCoverageServiceWindowV2ContentContract(t *testing.T) {
	length, err := serviceWindowValidateV2Content(serviceWindowJSONContent)
	if err != nil || length != 4 {
		t.Fatalf("合法 V2 正文应得到纯文本字数 4，实际 %d / %v", length, err)
	}
	nested := `["root",{},["p",{},["span",{"data-type":"text"},["span",{"data-type":"leaf"},"第一段"]],["span",{"data-type":"text"},["span",{"data-type":"leaf"},"第二段"]]]]`
	if length, err := serviceWindowValidateV2Content(nested); err != nil || length != 6 {
		t.Fatalf("嵌套 span 应拼接文本字数 6，实际 %d / %v", length, err)
	}
	for _, raw := range []string{"", "<p>正文</p>", "not json", `{"root":{}}`, `["p",{},"x"]`, `[["root"]]`, `["root",{},["p",{},123]]`} {
		if _, err := serviceWindowValidateV2Content(raw); err == nil {
			t.Fatalf("非法正文 %q 应被拒绝", raw)
		} else if code := apperrors.ExitCode(err); code != ExitValidation {
			t.Fatalf("正文格式错误应返回 validation(3)，实际 %d: %v", code, err)
		}
	}
	content := map[string]any{"contentSource": "INLINE", "content": serviceWindowJSONContent}
	serviceWindowApplyPlainTextLength(content)
	if content["plainTextLength"] != 4 {
		t.Fatalf("应自动补 plainTextLength=4，实际 %v", content["plainTextLength"])
	}
	explicit := map[string]any{"contentSource": "INLINE", "content": serviceWindowJSONContent, "plainTextLength": 120}
	serviceWindowApplyPlainTextLength(explicit)
	if explicit["plainTextLength"] != 120 {
		t.Fatalf("显式 plainTextLength 不应被覆盖，实际 %v", explicit["plainTextLength"])
	}
	docURL := map[string]any{"contentSource": "DOC_URL", "docUrl": "https://docs/x"}
	serviceWindowApplyPlainTextLength(docURL)
	if _, ok := docURL["plainTextLength"]; ok {
		t.Fatal("DOC_URL 不应补 plainTextLength")
	}
}

// TestCrossPlatformCoverageServiceWindowUIDsTransform 验证 uid 列表转换为去重、
// 保序的数值数组，非法输入在参数校验边界失败。
func TestCrossPlatformCoverageServiceWindowUIDsTransform(t *testing.T) {
	got, err := serviceWindowUIDs(" 1002, 1001 ,1002")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []int64{1002, 1001}) {
		t.Fatalf("uid 应去重保序：%v", got)
	}
	for _, raw := range []string{"", " ", ",", "1001,", "0", "-1", "x", "1001,x", "1.5"} {
		if _, err := serviceWindowUIDs(raw); err == nil {
			t.Fatalf("非法 uid 列表 %q 应被拒绝", raw)
		}
	}
}

// TestCrossPlatformCoverageServiceWindowValidation 覆盖参数校验边界：条件必填、
// 枚举与 uid 变换全部必须返回 validation（退出码 3）且不发起远端调用。
func TestCrossPlatformCoverageServiceWindowValidation(t *testing.T) {
	runServiceWindowValidationCases(t, [][]string{
		{"article", "stat"},
		{"article", "metric-users", "--record-id", "1"},
		{"article", "metric-users", "--record-id", "1", "--metric", "WATCH"},
		{"tag", "create"},
		{"tag", "delete"},
		{"tag", "add-users", "--tag-key", "k"},
		{"tag", "add-users", "--tag-key", "k", "--uids", "0"},
		{"tag", "add-users", "--tag-key", "k", "--uids", "1,x"},
		{"tag", "remove-users", "--tag-key", "k", "--uids", " , "},
		// my 组改用 accountId（MCP v3）；已废弃的 swAccountId 不得再被接受。
		{"my", "messages", "--sw-account-id", "ding123"},
		{"my", "articles", "--sw-account-id", "ding123"},
	})
}

// TestCrossPlatformCoverageServiceWindowContentValidation 覆盖文章创作类命令的
// 内容来源、正文 V2 与封面本地路径校验（validation 3，不发起远端调用）。
// article 创作类（draft/preview/publish）本期未挂回 article 组，用例直接把
// preview 叶子挂到最小 root 执行；受众与发布模式的回归用例见
// service_window_article_offline_test.go。
func TestCrossPlatformCoverageServiceWindowContentValidation(t *testing.T) {
	runServiceWindowLeafValidationCases(t, newServiceWindowArticlePreviewCommand, [][]string{
		{"--title", "T"},
		{"--title", "T", "--content-source", "INLINE", "--content", "x"},
		{"--content-source", "INLINE", "--content", "x"},
		{"--title", "T", "--content-source", "INLINE", "--content", "<p>HTML 正文</p>"},
		{"--title", "T", "--content-source", "INLINE", "--content", "[\"p\",{},\"x\"]"},
		{"--title", "T", "--content-source", "INLINE", "--content", "{\"root\":{}}"},
		{"--title", "T", "--content-source", "INLINE"},
		{"--title", "T", "--content-source", "DOC_URL"},
		{"--title", "T", "--content-source", "HTML", "--content", "x"},
		// --cover 本地路径拦截检查在创作类命令上生效。
		{"--title", "T", "--content-source", "INLINE", "--content", serviceWindowJSONContent, "--cover", "/Users/x/cover.png"},
		{"--title", "T", "--content-source", "INLINE", "--content", serviceWindowJSONContent, "--cover", "file:///Users/x/cover.png"},
		{"--title", "T", "--content-source", "INLINE", "--content", serviceWindowJSONContent, "--cover", `C:\cover.png`},
		{"--title", "T", "--content-source", "INLINE", "--content", serviceWindowJSONContent, "--cover", "./cover.png"},
		{"--title", "T", "--content-source", "INLINE", "--push-scope", "ALL"},
	})
}

// runServiceWindowValidationCases 验证参数校验失败一律为 validation（退出码 3）
// 且不发起远端调用。
func runServiceWindowValidationCases(t *testing.T, cases [][]string) {
	t.Helper()
	for _, args := range cases {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			fake := &sportFakeCaller{blocks: 1, text: serviceWindowSuccessFixture}
			InitDepsForTest(t, fake)
			err := runServiceWindowCommand(t, append(args, "--yes")...)
			if err == nil {
				t.Fatal("非法参数应被拒绝")
			}
			if code := apperrors.ExitCode(err); code != ExitValidation {
				t.Fatalf("参数校验失败应返回 validation(3)，实际退出码 %d: %v", code, err)
			}
			if len(fake.calls) != 0 {
				t.Fatalf("校验失败不得调用工具：%v", fake.calls)
			}
		})
	}
}

// TestCrossPlatformCoverageServiceWindowWritesRequireConfirmation 验证写叶子在
// 未带 --yes 时由确认门拦截，绝不触达远端。
func TestCrossPlatformCoverageServiceWindowWritesRequireConfirmation(t *testing.T) {
	cases := [][]string{
		{"tag", "create", "--name", "高活跃粉丝"},
		{"tag", "delete", "--tag-key", "k"},
		{"tag", "add-users", "--tag-key", "k", "--uids", "1"},
		{"tag", "remove-users", "--tag-key", "k", "--uids", "1"},
	}
	for _, args := range cases {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			fake := &sportFakeCaller{blocks: 1, text: serviceWindowSuccessFixture}
			InitDepsForTest(t, fake)
			err := runServiceWindowCommand(t, args...)
			if err == nil {
				t.Fatal("写操作未确认应被拦截")
			}
			if !strings.Contains(err.Error(), "确认") && !strings.Contains(err.Error(), "confirmation") {
				t.Fatalf("应返回确认错误，实际: %v", err)
			}
			if len(fake.calls) != 0 {
				t.Fatalf("未确认不得调用工具：%v", fake.calls)
			}
		})
	}
}

// TestCrossPlatformCoverageServiceWindowGroupRejectsPositionals 验证分组是纯导航
// 容器：未知子命令与未声明 flag 在框架校验边界失败，不会误发远端调用。
func TestCrossPlatformCoverageServiceWindowGroupRejectsPositionals(t *testing.T) {
	for _, args := range [][]string{
		{"my", "unknown-subcommand"},
		{"article", "resolve-doc", "--unknown-flag", "x"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			fake := &sportFakeCaller{blocks: 1, text: serviceWindowSuccessFixture}
			InitDepsForTest(t, fake)
			if err := runServiceWindowCommand(t, args...); err == nil {
				t.Fatal("未知子命令/flag 应被拒绝")
			}
			if len(fake.calls) != 0 {
				t.Fatalf("校验失败不应发起远端调用，实际: %v", fake.calls)
			}
		})
	}
}

// TestCrossPlatformCoverageServiceWindowRemoteFailure 验证业务失败回执与远端
// 错误都按错误分类，不会包装成成功结果。
func TestCrossPlatformCoverageServiceWindowRemoteFailure(t *testing.T) {
	InitDepsForTest(t, nil)
	if _, err := serviceWindowCall(nil, "list_articles", nil); err == nil {
		t.Fatal("缺少 caller 时应报错")
	}
	fake := &sportFakeCaller{blocks: 1, text: `{"success":false,"errorCode":"PERMISSION_DENIED","errorMsg":"no permission"}`}
	InitDepsForTest(t, fake)
	if err := runServiceWindowCommand(t, "my", "accounts"); err == nil {
		t.Fatal("业务失败回执被当成成功")
	}
	failing := &sportFakeCaller{err: errors.New("remote failed")}
	InitDepsForTest(t, failing)
	if err := runServiceWindowCommand(t, "my", "accounts"); err == nil {
		t.Fatal("远端错误被忽略")
	}
}

// TestCrossPlatformCoverageServiceWindowRootCommandVisible 验证 service-window
// 作为公开顶层产品出现，并挂载四个分组（本期 16 个叶子）。
func TestCrossPlatformCoverageServiceWindowRootCommandVisible(t *testing.T) {
	root := newServiceWindowCommand()
	if root.Hidden {
		t.Fatal("service-window 根命令应作为公开产品出现在 dws --help（whiteboard 形态）")
	}
	if root.Name() != serviceWindowServerID {
		t.Fatalf("根命令名 = %q, want %q", root.Name(), serviceWindowServerID)
	}
	if root.Short == "" || root.Long == "" {
		t.Fatalf("根命令缺少 help 文案：short=%q long=%q", root.Short, root.Long)
	}
	for _, group := range []string{serviceWindowArticleGroup, serviceWindowTagGroup, serviceWindowMyGroup, serviceWindowFollowerGroup} {
		cmd, _, err := root.Find([]string{group})
		if err != nil || cmd == nil || cmd.Hidden {
			t.Fatalf("%s 分组应可见：cmd=%v err=%v", group, cmd, err)
		}
	}
	if got := len(root.Commands()); got != 4 {
		t.Fatalf("根命令应挂载 4 个分组，实际 %d", got)
	}
}

// TestCrossPlatformCoverageServiceWindowResultEnvelope 验证非 dry-run 回执按
// serviceWindowResult 声明的 ServiceResult 信封 fail-closed：空回执、缺 success、
// 非对象与 success=false 都不能被当成成功；success=true 的空列表或无 result
// 仍是合法业务状态，原样透传。
func TestCrossPlatformCoverageServiceWindowResultEnvelope(t *testing.T) {
	for _, tc := range []struct {
		name   string
		fake   *sportFakeCaller
		accept bool
	}{
		{name: "空回执", fake: &sportFakeCaller{}},
		{name: "缺 success", fake: &sportFakeCaller{blocks: 1, text: `{"result":true}`}},
		{name: "非布尔 success", fake: &sportFakeCaller{blocks: 1, text: `{"success":"true","result":true}`}},
		{name: "非对象回执", fake: &sportFakeCaller{blocks: 1, text: `[1,2]`}},
		{name: "业务失败回执", fake: &sportFakeCaller{blocks: 1, text: `{"success":false,"errorMsg":"x"}`}},
		{name: "success 无 result", fake: &sportFakeCaller{blocks: 1, text: `{"success":true}`}, accept: true},
		{name: "success 空列表", fake: &sportFakeCaller{blocks: 1, text: `{"success":true,"result":{"list":[],"total":0}}`}, accept: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			InitDepsForTest(t, tc.fake)
			envelope, err := runServiceWindowCommandOutput(t, "my", "accounts")
			if tc.accept {
				if err != nil {
					t.Fatalf("合法回执不应报错：%v", err)
				}
				data, _ := envelope["data"].(map[string]any)
				if data["success"] != true {
					t.Fatalf("回执应原样透传：%v", envelope["data"])
				}
				return
			}
			if err == nil {
				t.Fatal("不符合 ServiceResult 信封的回执不能被当成成功")
			}
			if code := apperrors.ExitCode(err); code != ExitAPI {
				t.Fatalf("回执校验失败应返回 api(1)，实际 %d: %v", code, err)
			}
		})
	}
	// success=false 在完整执行路径已由统一层分类为业务错误，这里直调校验函数
	// 覆盖 fail-closed 兜底分支。
	if err := serviceWindowValidateResultEnvelope("tool", map[string]any{"success": false}); err == nil {
		t.Fatal("success=false 应被回执校验拒绝")
	}
	// 四类写叶子共用同一信封校验：空回执必须报错而不是声称已完成。
	for _, args := range [][]string{
		{"tag", "create", "--name", "高活跃粉丝", "--yes"},
		{"tag", "delete", "--tag-key", "k", "--yes"},
		{"tag", "add-users", "--tag-key", "k", "--uids", "1", "--yes"},
		{"tag", "remove-users", "--tag-key", "k", "--uids", "1", "--yes"},
	} {
		t.Run("写叶子空回执/"+strings.Join(args, " "), func(t *testing.T) {
			InitDepsForTest(t, &sportFakeCaller{})
			err := runServiceWindowCommand(t, args...)
			if err == nil {
				t.Fatal("空回执不能被当成写操作完成")
			}
			if code := apperrors.ExitCode(err); code != ExitAPI {
				t.Fatalf("写叶子空回执应返回 api(1)，实际 %d: %v", code, err)
			}
		})
	}
}

// TestCrossPlatformCoverageServiceWindowPageSizeLimit 验证 --size 的本地范围
// （1-200）：越界与显式 0/负数在参数校验边界拒绝且不发起远端调用；未传沿用
// 服务端默认分页（ArgDefault 10）。
func TestCrossPlatformCoverageServiceWindowPageSizeLimit(t *testing.T) {
	runServiceWindowValidationCases(t, [][]string{
		{"article", "metric-users", "--record-id", "1", "--metric", "VISIT", "--size", "201"},
		{"article", "comments", "--record-id", "1", "--size", "201"},
		{"article", "list", "--size", "201"},
		{"tag", "followers", "--tag-key", "k", "--size", "201"},
		{"my", "messages", "--size", "201"},
		{"my", "articles", "--size", "201"},
		{"my", "messages", "--size", "0"},
		{"my", "messages", "--size=-1"},
	})
	for _, tc := range []struct {
		name string
		args []string
		want int
	}{
		{name: "上限边界 200", args: []string{"my", "messages", "--size", "200"}, want: 200},
		{name: "未传使用默认 10", args: []string{"my", "messages"}, want: 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &sportFakeCaller{blocks: 1, text: serviceWindowSuccessFixture}
			InitDepsForTest(t, fake)
			if err := runServiceWindowCommand(t, tc.args...); err != nil {
				t.Fatalf("合法 size 不应报错：%v", err)
			}
			if len(fake.arguments) != 1 || fake.arguments[0]["size"] != tc.want {
				t.Fatalf("size 入参不符：%v", fake.arguments)
			}
		})
	}
}
