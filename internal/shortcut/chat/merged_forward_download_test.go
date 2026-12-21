package chat

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
)

func TestCrossPlatformCoverageMergedForwardDownloadMembershipAndError(t *testing.T) {
	record := `{"result":{"messages":[{"openMessageId":"outer","openConversationId":"cid-outer","msgType":"chatRecord","forwardMessages":[{"openMessageId":"inner","openConversationId":"cid-source","content":"{\"mediaId\":\"@forwarded-image\"}"}]}]}}`
	f := &larkAlignmentCaller{responses: map[string]string{"im/list_messages_by_ids": record}}
	rt := optimizationRuntime(t, f, MessagesResourceDownload, map[string]string{
		"resource-id":          "@forwarded-image",
		"message-id":           "outer",
		"open-conversation-id": "cid-outer",
		"type":                 "mediaId",
	})
	kind, messageID, conversationID, _, err := resolveDownloadIdentity(rt)
	if err != nil || kind != "mediaId" || messageID != "outer" || conversationID != "cid-outer" {
		t.Fatalf("forwarded membership = %s %s %s %v", kind, messageID, conversationID, err)
	}

	quoted := `{"result":{"messages":[{"openMessageId":"outer","openConversationId":"cid-outer","quotedMessage":{"openMessageId":"quoted","openConversationId":"cid-outer","content":"{\"mediaId\":\"@quoted-image\"}"}}]}}`
	f = &larkAlignmentCaller{responses: map[string]string{"im/list_messages_by_ids": quoted}}
	rt = optimizationRuntime(t, f, MessagesResourceDownload, map[string]string{
		"resource-id":          "@quoted-image",
		"message-id":           "outer",
		"open-conversation-id": "cid-outer",
		"type":                 "mediaId",
	})
	if _, _, _, _, err := resolveDownloadIdentity(rt); err == nil {
		t.Fatal("quoted media was authorized by the parent message")
	}

	denied := apperrors.NewAPI("no permission", apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: "NO_PERMISSION"}))
	message := map[string]any{
		"openMessageId":      "outer",
		"openConversationId": "cid-outer",
		"forwardMessages": []any{
			map[string]any{"openMessageId": "inner", "content": map[string]any{"mediaId": "@forwarded-image"}},
		},
	}
	got := clarifyMergedForwardDownloadError(message, "@forwarded-image", denied)
	if got == denied || !strings.Contains(got.Error(), "合并转发") {
		t.Fatalf("permission error = %v", got)
	}
	if clarifyMergedForwardDownloadError(message, "@other", denied) != denied {
		t.Fatal("unrelated resource rewrote the permission error")
	}
	plain := errors.New("timeout")
	if clarifyMergedForwardDownloadError(message, "@forwarded-image", plain) != plain {
		t.Fatal("non-permission error was rewritten")
	}
}

func TestCrossPlatformCoverageDuplicateForwardedMediaStillDownloads(t *testing.T) {
	resetResourceDownloadHooks(t)
	t.Chdir(t.TempDir())
	resourceDownload = func(_ context.Context, _ *http.Client, _ string, _ map[string]string, dest string, _ bool) (int64, error) {
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return 0, err
		}
		if err := os.WriteFile(dest, []byte("png"), 0o644); err != nil {
			return 0, err
		}
		return 3, nil
	}
	record := `{"result":{"messages":[{"openMessageId":"outer","openConversationId":"cid-outer","msgType":"chatRecord","forwardMessages":[{"openMessageId":"inner-a","openConversationId":"cid-source","content":"{\"mediaId\":\"@shared-image\"}"},{"openMessageId":"inner-b","openConversationId":"cid-source","content":"{\"mediaId\":\"@shared-image\"}"}]}]}}`
	fake := &larkAlignmentCaller{responses: map[string]string{
		"im/list_messages_by_ids":      record,
		"im/get_resource_download_url": `{"result":{"resourceUrl":"https://download.dingtalk.com/shared.png"}}`,
	}}
	helpers.InitDeps(fake)
	root := newPlatformCoverageRoot()
	root.SetArgs([]string{
		"chat", "+messages-resource-download",
		"--type", "mediaId",
		"--resource-id", "@shared-image",
		"--message-id", "outer",
		"--open-conversation-id", "cid-outer",
		"--output", "shared.png",
	})
	if err := corecmd.ExecuteForTest(root); err != nil {
		t.Fatalf("duplicate forwarded media download failed: %v", err)
	}
}

func TestCrossPlatformCoverageMergedForwardDownloadReusesLookupAndClassifiesPermissionOnly(t *testing.T) {
	record := `{"result":{"messages":[{"openMessageId":"outer","openConversationId":"cid-outer","msgType":"chatRecord","forwardMessages":[{"openMessageId":"inner","openConversationId":"cid-source","content":"{\"mediaId\":\"@forwarded-image\"}"}]}]}}`
	timeout := &larkAlignmentCaller{
		responses:        map[string]string{"im/list_messages_by_ids": record},
		failProductTool:  "im/get_resource_download_url",
		failProductCause: errors.New("timeout awaiting response headers"),
	}
	helpers.InitDeps(timeout)
	root := newPlatformCoverageRoot()
	root.SetArgs([]string{
		"chat", "+messages-resource-download",
		"--type", "mediaId",
		"--resource-id", "@forwarded-image",
		"--message-id", "outer",
		"--open-conversation-id", "cid-outer",
		"--output", "timeout.png",
	})
	err := corecmd.ExecuteForTest(root)
	if err == nil || strings.Contains(err.Error(), "合并转发") {
		t.Fatalf("timeout error = %v", err)
	}
	if timeout.callCounts["im/list_messages_by_ids"] != 1 {
		t.Fatalf("timeout re-queried message: %#v", timeout.callCounts)
	}

	denied := &larkAlignmentCaller{
		responses:        map[string]string{"im/list_messages_by_ids": record},
		failProductTool:  "im/get_resource_download_url",
		failProductCause: apperrors.NewAPI("no permission", apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: "NO_PERMISSION"})),
	}
	helpers.InitDeps(denied)
	root = newPlatformCoverageRoot()
	root.SetArgs([]string{
		"chat", "+messages-resource-download",
		"--type", "mediaId",
		"--resource-id", "@forwarded-image",
		"--message-id", "outer",
		"--open-conversation-id", "cid-outer",
		"--output", "denied.png",
	})
	err = corecmd.ExecuteForTest(root)
	if err == nil || !strings.Contains(err.Error(), "合并转发") {
		t.Fatalf("permission error = %v", err)
	}
	if denied.callCounts["im/list_messages_by_ids"] != 1 {
		t.Fatalf("permission path re-queried message: %#v", denied.callCounts)
	}
}

func TestCrossPlatformCoverageBatchDownloadDoesNotMisattributePermissionFailure(t *testing.T) {
	resetResourceDownloadHooks(t)
	t.Chdir(t.TempDir())
	denied := apperrors.NewAPI("no permission", apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: "NO_PERMISSION"}))
	fake := &larkAlignmentCaller{
		failProductTool:  "im/get_resource_download_url",
		failProductCause: denied,
	}
	helpers.InitDeps(fake)
	messages := []map[string]any{
		{
			"openMessageId":      "plain",
			"openConversationId": "cid",
			"content":            map[string]any{"mediaId": "@shared-image"},
		},
		{
			"openMessageId":      "outer",
			"openConversationId": "cid",
			"msgType":            "chatRecord",
			"forwardMessages": []any{
				map[string]any{"openMessageId": "inner", "openConversationId": "cid-source", "content": map[string]any{"mediaId": "@shared-image"}},
			},
		},
	}
	var ledger map[string]any
	shortcut.Register(shortcut.Shortcut{
		Service: "+coverage-chat",
		Command: "+merged-forward-batch",
		Flags:   MessageResourceDownloadFlags(),
		Execute: func(rt *shortcut.RuntimeContext) error {
			ledger = DownloadMessageResources(rt, messages, "cid")
			return nil
		},
	})
	root := newPlatformCoverageRoot()
	root.SetArgs([]string{"+coverage-chat", "+merged-forward-batch", "--download-resources", "--output-dir", "./downloads"})
	if err := corecmd.ExecuteForTest(root); err != nil {
		t.Fatal(err)
	}
	failures, _ := ledger["failures"].([]map[string]any)
	if len(failures) != 2 {
		t.Fatalf("failures = %#v", ledger)
	}
	byMessage := map[string]string{}
	for _, failure := range failures {
		byMessage[failure["messageId"].(string)] = failure["error"].(string)
	}
	if byMessage["plain"] != "no permission" {
		t.Fatalf("normal message error = %#v", byMessage)
	}
	if !strings.Contains(byMessage["outer"], "合并转发") {
		t.Fatalf("merged-forward error = %#v", byMessage)
	}
}
