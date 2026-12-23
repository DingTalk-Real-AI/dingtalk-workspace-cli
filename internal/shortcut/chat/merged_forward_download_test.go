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
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestCrossPlatformCoverageForwardedDownloadMissingRootIdentity(t *testing.T) {
	t.Chdir(t.TempDir())
	testseam.Swap(t, &resourceDownload, func(context.Context, *http.Client, string, map[string]string, string, bool) (int64, error) {
		return 3, nil
	})
	outer := map[string]any{
		"messageId":       "outer",
		"forwardMessages": []any{map[string]any{"messageId": "image", "conversationId": "src", "mediaId": "@photo"}},
	}
	const downloadTool = "im/get_resource_download_url"
	newCaller := func() *larkAlignmentCaller {
		return &larkAlignmentCaller{responses: map[string]string{
			"im/list_messages_by_ids": `{"result":{"messages":[{"messageId":"outer","conversationId":"actual",
				"forwardMessages":[{"messageId":"image","conversationId":"src","mediaId":"@photo"}]}]}}`,
			downloadTool: `{"result":{"resourceUrl":"https://download.dingtalk.com/photo.png"}}`,
		}}
	}
	checkDownload := func(t *testing.T, f *larkAlignmentCaller, conversationID string) {
		t.Helper()
		if f.callCounts[downloadTool] != 1 {
			t.Fatalf("expected one download: %#v", f.calls)
		}
		args := f.calls[len(f.calls)-1].args
		if args["openMessageId"] != "outer" || args["openConversationId"] != conversationID || args["resourceId"] != "@photo" {
			t.Fatalf("unexpected download request: %#v", args)
		}
	}
	t.Run("single looks up the outer conversation", func(t *testing.T) {
		f := newCaller()
		helpers.InitDeps(f)
		child := listMessageProjectOne(outer)["forwarded"].([]map[string]any)[0]
		ref := child["resourceRefs"].([]map[string]any)[0]
		download := ref["download"].(map[string]any)
		args := []string{"chat", download["shortcut"].(string), "--output", "photo.png"}
		for key, value := range download["arguments"].(map[string]any) {
			args = append(args, "--"+key, value.(string))
		}
		root := newPlatformCoverageRoot()
		root.SetArgs(args)
		if err := corecmd.ExecuteForTest(root); err != nil {
			t.Fatal(err)
		}
		if f.callCounts["im/list_messages_by_ids"] != 1 {
			t.Fatalf("expected one message lookup: %#v", f.calls)
		}
		checkDownload(t, f, "actual")
	})
	t.Run("batch uses the supplied conversation only", func(t *testing.T) {
		f := newCaller()
		rt := optimizationRuntime(t, f, MessagesMget, map[string]string{"download-resources": "true", "output-dir": "./downloads"})
		ledger, err := DownloadMessageResourcesWithCause(rt, []map[string]any{outer}, "group")
		if err != nil || ledger["downloadedCount"] != 1 || len(f.calls) != 1 {
			t.Fatalf("batch download: %#v, %v, calls %#v", ledger, err, f.calls)
		}
		checkDownload(t, f, "group")
	})
	t.Run("batch cannot supply a missing message ID", func(t *testing.T) {
		f := newCaller()
		rt := optimizationRuntime(t, f, MessagesMget, map[string]string{"download-resources": "true", "output-dir": "./downloads"})
		noID := map[string]any{"conversationId": "group", "forwardMessages": outer["forwardMessages"]}
		ledger, err := DownloadMessageResourcesWithCause(rt, []map[string]any{noID}, "group")
		if err == nil || ledger["failedCount"] != 1 || len(f.calls) != 0 {
			t.Fatalf("batch accepted unidentified message: %#v, %v, calls %#v", ledger, err, f.calls)
		}
	})
}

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
