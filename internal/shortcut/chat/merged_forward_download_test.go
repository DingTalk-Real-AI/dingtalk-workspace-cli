package chat

import (
	"errors"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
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
	kind, messageID, conversationID, err := resolveDownloadIdentity(rt)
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
	if _, _, _, err := resolveDownloadIdentity(rt); err == nil {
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
