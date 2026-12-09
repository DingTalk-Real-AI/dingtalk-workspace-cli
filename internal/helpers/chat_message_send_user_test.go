package helpers

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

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
