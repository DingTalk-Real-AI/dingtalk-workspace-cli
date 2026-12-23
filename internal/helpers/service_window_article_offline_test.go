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
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
)

// article 创作类（draft/preview/publish）本期未挂回 article 组，但叶子构造函数、
// 入参装配与校验钩子按「恢复注册即生效」保留。本文件的用例直接把未注册叶子挂到
// 最小 root 上执行：命令树不再从 newServiceWindowCommand 查找这些叶子，恢复注册
// 后用例同样成立。

// newServiceWindowLeafRoot 以 app root 的形态补齐全局 flag（--yes/--dry-run/
// --format），让未注册叶子走正式的确认门与统一结果渲染路径。
func newServiceWindowLeafRoot(leaf *cobra.Command) *cobra.Command {
	root := &cobra.Command{Use: serviceWindowServerID}
	root.PersistentFlags().Bool("yes", false, "")
	root.PersistentFlags().Bool("dry-run", false, "")
	root.PersistentFlags().String("format", "json", "")
	root.AddCommand(leaf)
	return root
}

// runServiceWindowLeafOutput 经准备后的最小命令树与统一渲染器返回实际 JSON 信封。
// args 前必须带上叶子命令名：Cobra 先在 root 上按子命令剥离 flag，未把叶子
// local flag 注册到 root 时，裸 flag 起始的 argv 会被误判为命令名。
func runServiceWindowLeafOutput(t *testing.T, factory func() *cobra.Command, args ...string) (map[string]any, error) {
	t.Helper()
	ctx, _ := output.WithResultStore(context.Background())
	leaf := factory()
	root := newServiceWindowLeafRoot(leaf)
	root.SetContext(ctx)
	var stdout strings.Builder
	root.SetOut(&stdout)
	root.SetErr(io.Discard)
	root.SetArgs(append([]string{leaf.Name()}, args...))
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

// runServiceWindowLeafValidationCases 验证未注册叶子的参数校验失败一律为
// validation（退出码 3）且不发起远端调用。
func runServiceWindowLeafValidationCases(t *testing.T, leaf func() *cobra.Command, cases [][]string) {
	t.Helper()
	for _, args := range cases {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			fake := &sportFakeCaller{blocks: 1, text: serviceWindowSuccessFixture}
			InitDepsForTest(t, fake)
			_, err := runServiceWindowLeafOutput(t, leaf, append(append([]string{}, args...), "--yes")...)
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

// TestCrossPlatformCoverageServiceWindowPreviewAssemblesContent 覆盖未注册的
// article preview：DOC_URL 来源通过校验，装配只带 content 与开关（无 audience）。
func TestCrossPlatformCoverageServiceWindowPreviewAssemblesContent(t *testing.T) {
	fake := &sportFakeCaller{blocks: 1, text: serviceWindowSuccessFixture}
	InitDepsForTest(t, fake)
	if _, err := runServiceWindowLeafOutput(t, newServiceWindowArticlePreviewCommand,
		"--title", "季度总结",
		"--content-source", "DOC_URL",
		"--doc-url", "https://alidocs.dingtalk.com/i/abc",
		"--comment-enable",
		"--sw-account-id", "ding123",
		"--yes",
	); err != nil {
		t.Fatalf("执行失败：%v", err)
	}
	wantCall := serviceWindowServerID + "/create_article_preview"
	if len(fake.calls) != 1 || fake.calls[0] != wantCall {
		t.Fatalf("应恰好调用一次 %s，实际: %v", wantCall, fake.calls)
	}
	want := map[string]any{
		"swAccountId":   "ding123",
		"commentEnable": true,
		"content": map[string]any{
			"title": "季度总结", "contentSource": "DOC_URL",
			"docUrl": "https://alidocs.dingtalk.com/i/abc",
		},
	}
	if !reflect.DeepEqual(fake.arguments[0], want) {
		t.Fatalf("预览入参不符：got=%v want=%v", fake.arguments[0], want)
	}
}

// TestCrossPlatformCoverageServiceWindowPublishFromDraft 覆盖未注册的 article
// publish 基于草稿发布：只下发 recordId/publishMode，不携带 content。
func TestCrossPlatformCoverageServiceWindowPublishFromDraft(t *testing.T) {
	fake := &sportFakeCaller{blocks: 1, text: serviceWindowSuccessFixture}
	InitDepsForTest(t, fake)
	if _, err := runServiceWindowLeafOutput(t, newServiceWindowArticlePublishCommand,
		"--record-id", "123",
		"--publish-mode", "IMMEDIATE",
		"--push-scope", "ALL",
		"--yes",
	); err != nil {
		t.Fatalf("执行失败：%v", err)
	}
	wantCall := serviceWindowServerID + "/create_article_publish"
	if len(fake.calls) != 1 || fake.calls[0] != wantCall {
		t.Fatalf("应恰好调用一次 %s，实际: %v", wantCall, fake.calls)
	}
	want := map[string]any{
		"recordId":    123,
		"publishMode": "IMMEDIATE",
		"audience":    map[string]any{"pushScope": "ALL"},
	}
	if !reflect.DeepEqual(fake.arguments[0], want) {
		t.Fatalf("草稿发布入参不符：got=%v want=%v", fake.arguments[0], want)
	}
}

// TestCrossPlatformCoverageServiceWindowArticleValidators 直接覆盖创作类校验钩子
// 的全部条件分支。这些钩子在执行路径上排在框架 Enum/Required 之后，非法枚举值
// 到不了业务校验；直接调用钩子才能验证业务判定本身，并锁住框架声明被改动时的
// 兜底行为。
func TestCrossPlatformCoverageServiceWindowArticleValidators(t *testing.T) {
	content := func(text string) map[string]string {
		return map[string]string{"content-source": "INLINE", "content": text}
	}
	inlineContent := map[string]string{
		"title": "T", "content-source": "INLINE", "content": serviceWindowJSONContent,
	}

	cases := []struct {
		name  string
		leaf  func() *cobra.Command
		flags map[string]string
		call  func(*cobra.Command) error
		want  bool // true 表示校验通过
	}{
		{name: "preview missing title", leaf: newServiceWindowArticlePreviewCommand,
			flags: content(serviceWindowJSONContent), call: serviceWindowValidateContentSource},
		{name: "preview inline missing content", leaf: newServiceWindowArticlePreviewCommand,
			flags: map[string]string{"title": "T", "content-source": "INLINE"}, call: serviceWindowValidateContentSource},
		{name: "preview inline invalid content", leaf: newServiceWindowArticlePreviewCommand,
			flags: map[string]string{"title": "T", "content-source": "INLINE", "content": "<p>HTML</p>"},
			call:  serviceWindowValidateContentSource},
		{name: "preview doc url missing", leaf: newServiceWindowArticlePreviewCommand,
			flags: map[string]string{"title": "T", "content-source": "DOC_URL"}, call: serviceWindowValidateContentSource},
		{name: "preview unsupported source", leaf: newServiceWindowArticlePreviewCommand,
			flags: map[string]string{"title": "T", "content-source": "HTML"}, call: serviceWindowValidateContentSource},
		{name: "preview doc url ok", leaf: newServiceWindowArticlePreviewCommand,
			flags: map[string]string{"title": "T", "content-source": "DOC_URL", "doc-url": "https://docs/x"},
			call:  serviceWindowValidateContentSource, want: true},
		{name: "preview plain http cover", leaf: newServiceWindowArticlePreviewCommand,
			flags: map[string]string{"title": "T", "content-source": "DOC_URL", "doc-url": "https://docs/x",
				"cover": "http://img/cover.png"},
			call: serviceWindowValidateCover, want: true},
		{name: "preview cover absolute path", leaf: newServiceWindowArticlePreviewCommand,
			flags: map[string]string{"cover": "/Users/x/cover.png"}, call: serviceWindowValidateCover},
		{name: "preview cover file scheme", leaf: newServiceWindowArticlePreviewCommand,
			flags: map[string]string{"cover": "file:///Users/x/cover.png"}, call: serviceWindowValidateCover},
		{name: "preview cover windows path", leaf: newServiceWindowArticlePreviewCommand,
			flags: map[string]string{"cover": `C:\cover.png`}, call: serviceWindowValidateCover},
		{name: "preview cover relative path", leaf: newServiceWindowArticlePreviewCommand,
			flags: map[string]string{"cover": "./cover.png"}, call: serviceWindowValidateCover},
		{name: "preview cover parent relative path", leaf: newServiceWindowArticlePreviewCommand,
			flags: map[string]string{"cover": "../cover.png"}, call: serviceWindowValidateCover},
		{name: "preview cover opaque token", leaf: newServiceWindowArticlePreviewCommand,
			flags: map[string]string{"cover": "media-id-123"}, call: serviceWindowValidateCover, want: true},
		{name: "draft content source failure propagates", leaf: newServiceWindowArticleDraftCommand,
			flags: content(serviceWindowJSONContent), call: serviceWindowValidateArticleContent},
		{name: "draft tag keys without scope", leaf: newServiceWindowArticleDraftCommand,
			flags: mergeFlags(inlineContent, map[string]string{"tag-keys": "t1"}),
			call:  serviceWindowValidateArticleContent},
		{name: "draft all scope with tag keys", leaf: newServiceWindowArticleDraftCommand,
			flags: mergeFlags(inlineContent, map[string]string{"push-scope": "ALL", "tag-keys": "t1"}),
			call:  serviceWindowValidateArticleContent},
		{name: "draft tag scope without keys", leaf: newServiceWindowArticleDraftCommand,
			flags: mergeFlags(inlineContent, map[string]string{"push-scope": "TAG"}),
			call:  serviceWindowValidateArticleContent},
		{name: "draft unsupported scope", leaf: newServiceWindowArticleDraftCommand,
			flags: mergeFlags(inlineContent, map[string]string{"push-scope": "SOME"}),
			call:  serviceWindowValidateAudience},
		{name: "draft tag scope ok", leaf: newServiceWindowArticleDraftCommand,
			flags: mergeFlags(inlineContent, map[string]string{"push-scope": "TAG", "tag-keys": "t1,t2"}),
			call:  serviceWindowValidateArticleContent, want: true},
		{name: "publish immediate with schedule", leaf: newServiceWindowArticlePublishCommand,
			flags: map[string]string{"publish-mode": "IMMEDIATE", "schedule-time": "2026-12-08T16:00:00+08:00"},
			call:  validatePublishLeaf},
		{name: "publish schedule missing time", leaf: newServiceWindowArticlePublishCommand,
			flags: map[string]string{"publish-mode": "SCHEDULE"}, call: validatePublishLeaf},
		{name: "publish schedule invalid time", leaf: newServiceWindowArticlePublishCommand,
			flags: map[string]string{"publish-mode": "SCHEDULE", "schedule-time": "2026-12-08"},
			call:  validatePublishLeaf},
		{name: "publish unsupported mode", leaf: newServiceWindowArticlePublishCommand,
			flags: map[string]string{"publish-mode": "LATER"}, call: validatePublishLeaf},
		{name: "publish record with content", leaf: newServiceWindowArticlePublishCommand,
			flags: map[string]string{"publish-mode": "IMMEDIATE", "record-id": "12",
				"title": "T", "content-source": "INLINE", "content": serviceWindowJSONContent},
			call: validatePublishLeaf},
		{name: "publish record non positive", leaf: newServiceWindowArticlePublishCommand,
			flags: map[string]string{"publish-mode": "IMMEDIATE", "record-id": "0"},
			call:  validatePublishLeaf},
		{name: "publish neither record nor content", leaf: newServiceWindowArticlePublishCommand,
			flags: map[string]string{"publish-mode": "IMMEDIATE"}, call: validatePublishLeaf},
		{name: "publish content missing title", leaf: newServiceWindowArticlePublishCommand,
			flags: map[string]string{"publish-mode": "IMMEDIATE", "content-source": "INLINE",
				"content": serviceWindowJSONContent},
			call: validatePublishLeaf},
		{name: "publish content missing source", leaf: newServiceWindowArticlePublishCommand,
			flags: map[string]string{"publish-mode": "IMMEDIATE", "title": "T", "content": serviceWindowJSONContent},
			call:  validatePublishLeaf},
		{name: "publish direct content ok", leaf: newServiceWindowArticlePublishCommand,
			flags: map[string]string{"publish-mode": "SCHEDULE", "schedule-time": "2026-12-08T16:00:00+08:00",
				"title": "T", "content-source": "INLINE", "content": serviceWindowJSONContent,
				"push-scope": "ALL"},
			call: validatePublishLeaf, want: true},
		{name: "publish record ok", leaf: newServiceWindowArticlePublishCommand,
			flags: map[string]string{"publish-mode": "IMMEDIATE", "record-id": "123"}, call: validatePublishLeaf,
			want: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := tc.leaf()
			for name, value := range tc.flags {
				if err := cmd.Flags().Set(name, value); err != nil {
					t.Fatalf("设置 --%s 失败：%v", name, err)
				}
			}
			err := tc.call(cmd)
			if tc.want {
				if err != nil {
					t.Fatalf("校验应通过，实际：%v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("非法参数应被拒绝")
			}
			if code := apperrors.ExitCode(err); code != ExitValidation {
				t.Fatalf("校验失败应返回 validation(3)，实际退出码 %d: %v", code, err)
			}
		})
	}
}

// validatePublishLeaf 适配 serviceWindowValidatePublish 的位置参数签名，便于
// 与其余单参校验钩子共用一张用例表。
func validatePublishLeaf(cmd *cobra.Command) error {
	return serviceWindowValidatePublish(cmd, nil)
}

// mergeFlags 返回 base 与 extra 的合并副本，避免用例间共享 map。
func mergeFlags(base, extra map[string]string) map[string]string {
	merged := make(map[string]string, len(base)+len(extra))
	for name, value := range base {
		merged[name] = value
	}
	for name, value := range extra {
		merged[name] = value
	}
	return merged
}

// TestCrossPlatformCoverageServiceWindowJSONMLRejections 覆盖 JSONML 结构解析的
// 其余拒绝分支：嵌套过深、空数组节点、首元素非标签名，以及非字符串/数组节点。
func TestCrossPlatformCoverageServiceWindowJSONMLRejections(t *testing.T) {
	deep := `"leaf"`
	for i := 0; i <= serviceWindowContentMaxDepth; i++ {
		deep = `["p",{},` + deep + `]`
	}
	for _, raw := range []string{
		`["root",{},[]]`,
		`["root",{},[123]]`,
		`["root",{},` + deep + `]`,
	} {
		if _, err := serviceWindowValidateV2Content(raw); err == nil {
			t.Fatalf("非法 JSONML %q 应被拒绝", raw)
		} else if code := apperrors.ExitCode(err); code != ExitValidation {
			t.Fatalf("JSONML 结构错误应返回 validation(3)，实际 %d: %v", code, err)
		}
	}
	var text strings.Builder
	if err := serviceWindowCollectContentText(123, 0, &text); err == nil {
		t.Fatal("非字符串/数组节点应被拒绝")
	}
}

// TestCrossPlatformCoverageServiceWindowPlainTextLengthSkips 覆盖 plainTextLength
// 补齐的跳过分支：空白正文、非 INLINE 来源、非法正文与零字数正文。
func TestCrossPlatformCoverageServiceWindowPlainTextLengthSkips(t *testing.T) {
	for _, content := range []map[string]any{
		{"contentSource": "INLINE", "content": "   "},
		{"contentSource": "DOC_URL", "docUrl": "https://docs/x"},
		{"contentSource": "INLINE", "content": "<p>HTML</p>"},
		{"contentSource": "INLINE", "content": `["root",{}]`},
		{"content": serviceWindowJSONContent},
	} {
		serviceWindowApplyPlainTextLength(content)
		if _, ok := content["plainTextLength"]; ok {
			t.Fatalf("不应补 plainTextLength，实际 %v", content)
		}
	}
}
