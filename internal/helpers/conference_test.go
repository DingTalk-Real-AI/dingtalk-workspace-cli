// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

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
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
)

type conferenceNilResultCaller struct {
	*sportFakeCaller
}

func (conferenceNilResultCaller) CallTool(_ context.Context, _, _ string, _ map[string]any) (*edition.ToolResult, error) {
	return nil, nil
}

func runConferenceCommandOutput(t *testing.T, args ...string) (map[string]any, error) {
	t.Helper()
	ctx, _ := output.WithResultStore(context.Background())
	root := newConferenceCommand()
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

func TestCrossPlatformCoverageConferenceRootIsTopLevelVisible(t *testing.T) {
	root := newConferenceCommand()
	if root.Hidden {
		t.Fatal("conference 根命令应作为顶层公开产品可见")
	}
	if root.Name() != "conference" {
		t.Fatalf("root.Name() = %q, want conference", root.Name())
	}
}

func TestCrossPlatformCoverageConferenceMemberListRequiresIdentifier(t *testing.T) {
	InitDepsForTest(t, &sportFakeCaller{blocks: 1, text: `{"members":[]}`})
	_, err := runConferenceCommandOutput(t, "member", "list")
	if err == nil {
		t.Fatal("缺少会议标识时应返回校验错误")
	}
}

func TestCrossPlatformCoverageConferenceMemberListNormalizesRoomCodeAndMapsPagination(t *testing.T) {
	raw := `{"conferenceId":"room-1","roomCode":"123456789","meetingStatus":"ONGOING","totalCount":2,"hasMore":true,"nextToken":"tok-2","members":[{"openDingTalkId":"oid-1","nickname":"Alice"}]}`
	fake := &sportFakeCaller{blocks: 1, text: raw}
	InitDepsForTest(t, fake)

	envelope, err := runConferenceCommandOutput(t, "member", "list", "--room-code", "123 456-789", "--max-results", "20")
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.calls) != 1 || fake.calls[0] != "conference/list_meeting_members" {
		t.Fatalf("应调用 conference/list_meeting_members，实际: %v", fake.calls)
	}
	wantArgs := map[string]any{"roomCode": "123456789", "maxResults": 20}
	if len(fake.arguments) != 1 || !reflect.DeepEqual(fake.arguments[0], wantArgs) {
		t.Fatalf("工具入参不符：got=%#v want=%#v", fake.arguments, wantArgs)
	}
	if envelope["outcome"] != "success" {
		t.Fatalf("outcome = %v, want success", envelope["outcome"])
	}
	data, _ := envelope["data"].(map[string]any)
	if members, ok := data["members"].([]any); !ok || len(members) != 1 {
		t.Fatalf("最终 CLI 信封应暴露扁平 data.members：%#v", data)
	}
	if data["conferenceId"] != "room-1" || data["meetingStatus"] != "ONGOING" {
		t.Fatalf("最终 CLI 信封 data 元信息不符：%#v", data)
	}
	meta, _ := envelope["meta"].(map[string]any)
	pagination, _ := meta["pagination"].(map[string]any)
	if pagination["endpoint_exhausted"] != false || pagination["next_token"] != "tok-2" {
		t.Fatalf("meta.pagination 不符：%#v", pagination)
	}
	if meta["count"] != float64(1) {
		t.Fatalf("meta.count = %v, want 1", meta["count"])
	}
}

func TestCrossPlatformCoverageConferenceMemberListNestedEnvelopeEmitsFlatDataMembers(t *testing.T) {
	raw := `{"success":true,"conferenceId":"room-9","result":{"roomCode":"987654321","meetingStatus":"ENDED","totalCount":0,"hasMore":false,"members":[]}}`
	fake := &sportFakeCaller{blocks: 1, text: raw}
	InitDepsForTest(t, fake)

	envelope, err := runConferenceCommandOutput(t, "member", "list", "--room-code", "987654321")
	if err != nil {
		t.Fatal(err)
	}
	if envelope["outcome"] != "success" {
		t.Fatalf("outcome = %v, want success", envelope["outcome"])
	}
	data, _ := envelope["data"].(map[string]any)
	if _, hasResult := data["result"]; hasResult {
		t.Fatalf("最终 CLI 信封不应残留外层 result 包裹：%#v", data)
	}
	if members, ok := data["members"].([]any); !ok || len(members) != 0 {
		t.Fatalf("合法空名单应保留 data.members 空数组：%#v", data)
	}
	if data["conferenceId"] != "room-9" || data["roomCode"] != "987654321" {
		t.Fatalf("外层元信息应合入扁平 data：%#v", data)
	}
	meta, _ := envelope["meta"].(map[string]any)
	pagination, _ := meta["pagination"].(map[string]any)
	if pagination["endpoint_exhausted"] != true {
		t.Fatalf("尾页 endpoint_exhausted 应为 true：%#v", pagination)
	}
	if meta["count"] != float64(0) {
		t.Fatalf("meta.count = %v, want 0", meta["count"])
	}
}

func TestCrossPlatformCoverageConferenceMemberListNextTokenPagination(t *testing.T) {
	raw := `{"conferenceId":"room-1","roomCode":"123456789","meetingStatus":"ENDED","totalCount":2,"hasMore":false,"members":[{"openDingTalkId":"oid-2","nickname":"Bob"}]}`
	fake := &sportFakeCaller{blocks: 1, text: raw}
	InitDepsForTest(t, fake)

	envelope, err := runConferenceCommandOutput(t, "member", "list", "--next-token", "tok-2")
	if err != nil {
		t.Fatal(err)
	}
	wantArgs := map[string]any{"nextToken": "tok-2"}
	if len(fake.arguments) != 1 || !reflect.DeepEqual(fake.arguments[0], wantArgs) {
		t.Fatalf("翻页入参不符：got=%#v want=%#v", fake.arguments, wantArgs)
	}
	meta, _ := envelope["meta"].(map[string]any)
	pagination, _ := meta["pagination"].(map[string]any)
	if pagination["endpoint_exhausted"] != true {
		t.Fatalf("尾页 endpoint_exhausted 应为 true：%#v", pagination)
	}
}

func TestCrossPlatformCoverageConferenceMemberListDryRunSkipsToolCall(t *testing.T) {
	fake := &sportFakeCaller{dryRun: true}
	InitDepsForTest(t, fake)

	envelope, err := runConferenceCommandOutput(t, "--dry-run", "member", "list", "--room-code", "123-456-789")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"tool":      "list_meeting_members",
		"arguments": map[string]any{"roomCode": "123456789"},
		"executed":  false,
	}
	if envelope["dry_run"] != true || !reflect.DeepEqual(envelope["data"], want) || len(fake.calls) != 0 {
		t.Fatalf("dry-run 结果不符：envelope=%#v calls=%v", envelope, fake.calls)
	}
}

func TestCrossPlatformCoverageConferenceMemberListValidationAndUpstreamFailures(t *testing.T) {
	InitDepsForTest(t, &sportFakeCaller{blocks: 1, text: `{"members":[]}`})
	if _, err := runConferenceCommandOutput(t, "member", "list", "--room-code", "123456789", "--max-results", "101"); err == nil {
		t.Fatal("max-results > 100 应返回校验错误")
	}

	InitDepsForTest(t, &sportFakeCaller{blocks: 1, text: `{"success":false,"errorCode":"NO_PERMISSION_OPERATION","errorMsg":"无权查看"}`})
	envelope, err := runConferenceCommandOutput(t, "member", "list", "--room-code", "123456789")
	if err != nil {
		t.Fatalf("上游业务失败应经统一失败信封返回，实际 err=%v", err)
	}
	if envelope["outcome"] != "failure" {
		t.Fatalf("outcome = %v, want failure", envelope["outcome"])
	}

	InitDepsForTest(t, &sportFakeCaller{blocks: 1, text: `not-json`})
	invalidEnv, err := runConferenceCommandOutput(t, "member", "list", "--room-code", "123456789")
	if err != nil || invalidEnv["outcome"] != "failure" {
		t.Fatalf("非法 JSON 应返回统一失败信封：env=%#v err=%v", invalidEnv, err)
	}

	for _, incomplete := range []string{`{"conferenceId":"room-1"}`, `{"members":[]}`, `{"members":[],"hasMore":true}`} {
		InitDepsForTest(t, &sportFakeCaller{blocks: 1, text: incomplete})
		incompleteEnv, err := runConferenceCommandOutput(t, "member", "list", "--room-code", "123456789")
		if err != nil || incompleteEnv["outcome"] != "failure" {
			t.Fatalf("缺分页或名单字段(%s)应返回统一失败信封：env=%#v err=%v", incomplete, incompleteEnv, err)
		}
	}

	InitDepsForTest(t, &sportFakeCaller{err: errors.New("network timeout")})
	if _, err := runConferenceCommandOutput(t, "member", "list", "--room-code", "123456789"); err == nil {
		t.Fatal("远程调用报错应向上传播")
	}

	InitDepsForTest(t, &sportFakeCaller{blocks: 1, text: `{"success":false,"errorCode":"ERR_NO_MSG"}`})
	defaultMsgEnv, err := runConferenceCommandOutput(t, "member", "list", "--room-code", "123456789")
	if err != nil || defaultMsgEnv["outcome"] != "failure" {
		t.Fatalf("无 errorMsg 的上游失败应使用默认提示返回失败信封：env=%#v err=%v", defaultMsgEnv, err)
	}

	authErr := apperrors.NewAuth("unauthenticated")
	InitDepsForTest(t, &sportFakeCaller{err: authErr})
	if _, err := runConferenceCommandOutput(t, "member", "list", "--room-code", "123456789"); !errors.Is(err, authErr) {
		t.Fatalf("非 API 分类错误应原样透传：got=%v want=%v", err, authErr)
	}

	InitDepsForTest(t, conferenceNilResultCaller{sportFakeCaller: &sportFakeCaller{}})
	nilResultEnv, err := runConferenceCommandOutput(t, "member", "list", "--room-code", "123456789")
	if err != nil || nilResultEnv["outcome"] != "failure" {
		t.Fatalf("nil ToolResult 应按空响应返回失败信封：env=%#v err=%v", nilResultEnv, err)
	}

	InitDepsForTest(t, &sportFakeCaller{blocks: 0})
	emptyBlocksEnv, err := runConferenceCommandOutput(t, "member", "list", "--room-code", "123456789")
	if err != nil || emptyBlocksEnv["outcome"] != "failure" {
		t.Fatalf("无 text block 时应按空响应返回失败信封：env=%#v err=%v", emptyBlocksEnv, err)
	}

	InitDepsForTest(t, nil)
	if _, err := conferenceMemberListCall(newConferenceMemberListCommand(), conferenceMemberListTool, map[string]any{"roomCode": "123"}); err == nil {
		t.Fatal("未初始化 caller 时应返回错误")
	}
}

func TestCrossPlatformCoverageConferenceDeprecatedCompatCommandsHiddenFromHelp(t *testing.T) {
	root := newConferenceCommand()
	var rootHelp strings.Builder
	root.SetOut(&rootHelp)
	root.SetErr(io.Discard)
	root.SetArgs([]string{"--help"})
	if err := root.Execute(); err != nil {
		t.Fatalf("conference --help: %v", err)
	}
	if strings.Contains(rootHelp.String(), "\n  meeting ") {
		t.Fatalf("conference --help 不应展示已弃用兼容组 meeting:\n%s", rootHelp.String())
	}

	memberRoot := newConferenceCommand()
	var memberHelp strings.Builder
	memberRoot.SetOut(&memberHelp)
	memberRoot.SetErr(io.Discard)
	memberRoot.SetArgs([]string{"member", "--help"})
	if err := memberRoot.Execute(); err != nil {
		t.Fatalf("conference member --help: %v", err)
	}
	if strings.Contains(memberHelp.String(), "\n  invite ") {
		t.Fatalf("conference member --help 不应展示已弃用兼容命令 invite:\n%s", memberHelp.String())
	}

	if _, err := runConferenceCommandOutput(t, "meeting", "reserve"); err == nil {
		t.Fatal("meeting reserve 应返回不可用错误")
	}
	if _, err := runConferenceCommandOutput(t, "member", "invite"); err == nil {
		t.Fatal("member invite 应返回不可用错误")
	}
}
