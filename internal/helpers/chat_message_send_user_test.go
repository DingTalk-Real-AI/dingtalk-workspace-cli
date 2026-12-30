package helpers

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestCrossPlatformCoverageChatMessageSendContentFile(t *testing.T) {
	t.Chdir(t.TempDir())
	const body = "@./other.md\n\n**第二行**\n"
	for _, name := range []string{"msg.md", "notice", "张三 你好", "文件 名.md"} {
		if err := os.WriteFile(name, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		command, flag, value, want string
	}{
		{"message", "--content", "@./msg.md", body},
		{"message", "--content", "@msg.md", body},
		{"message", "--text", "@msg.md", body},
		{"message", "--content", "@./notice", body},
		{"message", "--content", "@notice", "@notice"},
		{"message", "--content", "@张三 你好", "@张三 你好"},
		{"message", "--content", "@张三 请看 https://example.com/doc", "@张三 请看 https://example.com/doc"},
		{"message", "--content", "@张三 12/23 复盘", "@张三 12/23 复盘"},
		{"message", "--content", "@https://example.com/msg.md", "@https://example.com/msg.md"},
		{"message", "--content", "@./文件 名.md", body},
		{"message", "--content", `@.\文件 名.md`, body},
		{"message", "--content", `@张三 请看 C:\工作 目录`, `@张三 请看 C:\工作 目录`},
		{"message", "--content", "@文件 名.md", "@文件 名.md"},
		{"message", "--content", "@./a\nb", "@./a\nb"},
		{"message", "--content", "@./a\rb", "@./a\rb"},
		{"message", "--content", "@./https://example.com/doc", "@./https://example.com/doc"},
		{"message", "--content", "@张三\u3000请看报告.md", "@张三\u3000请看报告.md"},
		{"message", "--content", "@msg.md ", "@msg.md "},
		{"message", "--text", "@msg.md\t", "@msg.md\t"},
		{"message", "--content", "@./msg.md\n", "@./msg.md\n"},
		{"message", "--content", "-", "-"},
		{"message", "", "@./msg.md", "@./msg.md"},
		{"thread", "--content", "@./msg.md", "@./msg.md"},
	} {
		args := []string{tc.command, "send", "--conversation-id=cid-fixture-chat-0001", "--format=json"}
		if tc.flag != "" {
			args = append(args, tc.flag)
		}
		args = append(args, tc.value)
		dry := &chatFilePathCaller{dryRun: true}
		out, err := executeChatFilePathCommand(t, dry, append(args, "--dry-run")...)
		if err != nil || len(dry.calls) != 0 {
			t.Fatalf("preview %v: err=%v calls=%v", args, err, dry.calls)
		}
		var preview struct {
			Data struct {
				Arguments map[string]any `json:"arguments"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(out), &preview); err != nil {
			t.Fatalf("preview %v: %v (%s)", args, err, out)
		}
		caller := &chatFilePathCaller{}
		if _, err := executeChatFilePathCommand(t, caller, args...); err != nil || len(caller.calls) != 1 {
			t.Fatalf("send %v: err=%v calls=%v", args, err, caller.calls)
		}
		content := caller.calls[0].args["content"].(string)
		var message map[string]string
		if err := json.Unmarshal([]byte(content), &message); err != nil || message["text"] != tc.want || preview.Data.Arguments["content"] != content {
			t.Fatalf("%v: preview=%v sent=%q want=%q", args, preview.Data.Arguments, content, tc.want)
		}
	}
}

func TestCrossPlatformCoverageChatMessageSendContentFileInvalid(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "outside.md")
	t.Chdir(t.TempDir())
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("empty.md", []byte(" \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("msg.md", []byte("must not be read"), 0o600); err != nil {
		t.Fatal(err)
	}
	invalid := []string{
		"@./missing", "@./missing.md", "@dir/msg.txt", `@dir\missing`, "@report.md", "@report.MD", "@../outside.md", "@/tmp/msg.md", "@./", "@empty.md",
		"@./missing file.md", "@/tmp/file with space.md", "@../outside file.md", "@~/missing file.md",
		`@.\missing file.md`, `@..\escape file.md`, `@~\missing file.md`,
		`@C:\工作 目录\msg.md`, `@c:/工作 目录/msg.md`, `@\root file.md`, `@\\server\share name\msg.md`,
		"@./msg.md ", "@ ./msg.md", "@.\\msg.md\t",
	}
	if strings.IndexFunc(outside, unicode.IsSpace) < 0 {
		invalid = append(invalid, "@"+outside)
	}
	for _, link := range []string{"./link", "./outside link"} {
		if err := os.Symlink(outside, link); err == nil {
			invalid = append(invalid, "@"+link)
		} else {
			t.Logf("symlink unavailable: %v", err)
		}
	}
	for _, value := range invalid {
		caller := &chatFilePathCaller{}
		_, err := executeChatFilePathCommand(t, caller, "message", "send", "--user=00123456", "--content", value)
		if apperrors.ExitCode(err) != 3 || len(caller.calls) != 0 {
			t.Errorf("%q: want validation before dispatch, got err=%v calls=%v", value, err, caller.calls)
		}
	}
}

func TestCrossPlatformCoverageChatMessageSendUserContentAndTitlePassthrough(t *testing.T) {
	caller := &chatFilePathCaller{}
	_, err := executeChatFilePathCommand(t, caller,
		"message", "send", "--user=00123456", "--content=正文", "--title=标题", "--uuid=key", "--format=json")
	if err != nil {
		t.Fatal(err)
	}
	if len(caller.calls) != 1 {
		t.Fatalf("calls=%#v", caller.calls)
	}
	send := caller.calls[0]
	if send.args["uuid"] != "key" || send.args["msgType"] != "markdown" {
		t.Fatalf("args=%#v", send.args)
	}
	var content map[string]string
	if err := json.Unmarshal([]byte(send.args["content"].(string)), &content); err != nil {
		t.Fatal(err)
	}
	if content["text"] != "正文" || content["title"] != "标题" {
		t.Fatalf("content=%#v", content)
	}
}

func TestCrossPlatformCoverageChatMessageSendUserShapeRoutesToOpenDingTalkID(t *testing.T) {
	caller := &chatFilePathCaller{}
	_, err := executeChatFilePathCommand(t, caller,
		"message", "send", "--user="+helperCurrentDOpenID, "--msg-type=image", "--media-id=image", "--format=json")
	if err != nil {
		t.Fatal(err)
	}
	if len(caller.calls) != 1 {
		t.Fatalf("calls=%#v", caller.calls)
	}
	send := caller.calls[0]
	if send.args["receiverOpenDingTalkId"] != helperCurrentDOpenID {
		t.Fatalf("args=%#v", send.args)
	}
	if _, exists := send.args["receiverUserId"]; exists {
		t.Fatalf("receiverUserId leaked for openDingTalkId target: %#v", send.args)
	}
}

func TestCrossPlatformCoverageChatMessageSendUserFilePathUsesUploadThenSend(t *testing.T) {
	const userID = "user-id"
	filePath := filepath.Join(t.TempDir(), "report.pdf")
	payload := []byte("pdf payload")
	if err := os.WriteFile(filePath, payload, 0o600); err != nil {
		t.Fatal(err)
	}

	caller := &chatFilePathCaller{}
	testseam.Swap(t, &httpPutFile, func(_ context.Context, _ string, _ map[string]string, _ string, _ int64) error {
		caller.sequence = append(caller.sequence, "HTTP PUT")
		return nil
	})
	err := runChatCoverageCommand(t, caller,
		"message", "send",
		"--user="+userID,
		"--msg-type=file",
		"--file-path="+filePath,
	)
	if err != nil {
		t.Fatalf("chat message send --user --file-path: %v", err)
	}
	if len(caller.calls) != 3 {
		t.Fatalf("tool calls=%#v, want init, commit, send", caller.calls)
	}
	for _, call := range caller.calls[:2] {
		if call.server != "im" || call.args["userId"] != userID {
			t.Fatalf("upload call=%#v, want userId target", call)
		}
	}
	if caller.calls[0].tool != "init_conversation_file_upload" ||
		caller.calls[1].tool != "commit_conversation_file_upload" {
		t.Fatalf("upload calls=%#v %#v", caller.calls[0], caller.calls[1])
	}
	send := caller.calls[2]
	if send.tool != "send_personal_message" || send.args["msgType"] != "file" {
		t.Fatalf("send call=%#v", send)
	}
	if send.args["receiverUserId"] != userID {
		t.Fatalf("send target=%#v", send.args)
	}
	if _, exists := send.args["openDingTalkId"]; exists {
		t.Fatalf("send leaked upload target key: %#v", send.args)
	}
}

func TestCrossPlatformCoverageChatMessageSendUserMarkdownImageDryRunRedactsAndPreviewsTarget(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private.png")
	caller := &chatFilePathCaller{dryRun: true}
	output, err := executeChatFilePathCommand(t, caller,
		"message", "send", "--user=00123456", "--content=秘密![图]("+path+")", "--format=json")
	if err != nil {
		t.Fatalf("err=%v output=%s", err, output)
	}
	if len(caller.calls) != 0 {
		t.Fatalf("dry-run made remote calls: %#v", caller.calls)
	}
	if strings.Contains(output, path) || strings.Contains(output, "秘密") {
		t.Fatalf("dry-run output leaked local content: %q", output)
	}
	var envelope map[string]any
	if err := json.Unmarshal([]byte(output), &envelope); err != nil {
		t.Fatalf("decode dry-run output: %v\n%s", err, output)
	}
	data, _ := envelope["data"].(map[string]any)
	arguments, _ := data["arguments"].(map[string]any)
	if data["dry_run"] != true {
		t.Fatalf("dry_run flag = %#v", data["dry_run"])
	}
	if data["executed"] != false {
		t.Fatalf("executed flag = %#v", data["executed"])
	}
	if arguments["imageCount"] != float64(1) {
		t.Fatalf("imageCount = %#v", arguments["imageCount"])
	}
	if arguments["receiverUserId"] != "00123456" {
		t.Fatalf("receiverUserId = %#v", arguments["receiverUserId"])
	}
}
