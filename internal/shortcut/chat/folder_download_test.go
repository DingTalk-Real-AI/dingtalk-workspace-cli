package chat

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut/chatmsg"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

const folderMessageJSON = `{"openMessageId":"msg","openConversationId":"cid","messageType":"file","content":"[文件夹] docs fileId: root","resources":[{"fileName":"docs","resourceId":"root","resourceType":"folder","resourceIdType":"dentryUuid"}]}`

func TestCrossPlatformCoverageFolderProjection(t *testing.T) {
	for tool, args := range map[string][]string{
		"chat/list_conversation_message_v2": {"+messages-list", "--group", "cid", "--time", "2026-01-01 00:00:00", "--no-reactions"},
		"im/list_messages_by_ids":           {"+messages-mget", "--msg-ids", "msg", "--no-reactions", "--no-threads"},
	} {
		f := &larkAlignmentCaller{responses: map[string]string{tool: `{"result":{"messages":[` + folderMessageJSON + `],"hasMore":false}}`}}
		out, err := runChatParity(t, f, args...)
		var payload struct {
			Messages []struct{ ResourceRefs []map[string]any }
		}
		if err != nil || json.Unmarshal([]byte(out), &payload) != nil || len(payload.Messages) != 1 || len(payload.Messages[0].ResourceRefs) != 1 {
			t.Fatalf("%s: %v %s", tool, err, out)
		}
		r := payload.Messages[0].ResourceRefs[0]
		b := r["browse"].(map[string]any)
		if r["type"] != "dentryUuid" ||
			r["resourceIdType"] != "dentryUuid" ||
			r["resourceType"] != "folder" ||
			r["resourceId"] != "root" ||
			r["name"] != "docs" ||
			r["download"] != nil ||
			b["shortcut"] != "+messages-resource-folder" ||
			b["arguments"].(map[string]any)["folder"] != "root" {
			t.Fatal(r)
		}
	}
	var msg map[string]any
	if err := json.Unmarshal([]byte(folderMessageJSON), &msg); err != nil {
		t.Fatal(err)
	}
	msg["fileId"] = "f"
	msg["mediaId"] = "m"
	refs := chatmsg.Resources(msg)
	if len(refs) != 3 || refs[0]["download"] == nil || refs[1]["download"] == nil || refs[2]["download"] != nil {
		t.Fatal(refs)
	}
}

func TestCrossPlatformCoverageFolderDownload(t *testing.T) {
	t.Chdir(t.TempDir())
	var msg map[string]any
	if err := json.Unmarshal([]byte(folderMessageJSON), &msg); err != nil {
		t.Fatal(err)
	}
	testseam.Swap(t, &resourceDownload, func(_ context.Context, _ *http.Client, _ string, _ map[string]string, path string, _ bool) (int64, error) {
		if filepath.Base(filepath.Dir(path)) != "downloads" || filepath.Base(path) != "safe.txt" {
			t.Fatal(path)
		}
		return 3, nil
	})
	const browse = "im/list_message_resource_folder"
	const drive = "drive/download_file"
	const tree = `"children":[{"type":"folder","fileId":"nested","children":[{"type":"file","fileId":"leaf","name":"../../safe.txt"},{"type":"file","fileId":"leaf"}]}]`
	for _, tc := range []struct {
		name, body         string
		downloaded, failed int
	}{
		{"empty", `{"complete":true,"children":[]}`, 0, 0},
		{"nested", `{"complete":true,` + tree + `}`, 1, 0},
		{"budget", `{"complete":false,"stopReason":"budget","truncated":true,` + tree + `}`, 1, 1},
		{"download failure", `{"complete":true,"children":[{"type":"file","fileId":"leaf","name":"safe.txt"},{"type":"file","fileId":"bad"}]}`, 1, 1},
		{"partial", `{"complete":false,"stopReason":"error","errors":[{"fileId":"x","stage":"list"}],` + tree + `}`, 1, 1},
		{"invalid", `{"complete":true,"children":[{"type":"file"}]}`, 0, 1},
		{"missing", `{"complete":true}`, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &larkAlignmentCaller{responses: map[string]string{browse: `{"result":` + tc.body + `}`, drive: `{"result":{"resourceUrl":"https://download.dingtalk.com/blob"}}`}}
			wantCalls := 1 + tc.downloaded
			if tc.name == "download failure" {
				f.failProductToolAt = map[string]int{drive: 2}
				wantCalls++
			}
			rt := optimizationRuntime(t, f, MessagesMget, map[string]string{"output-dir": "downloads", "download-resources": "true"})
			ledger, err := DownloadMessageResourcesWithCause(rt, []map[string]any{msg}, "")
			if (err != nil) != (tc.failed > 0) ||
				ledger["downloadedCount"] != tc.downloaded ||
				ledger["failedCount"] != tc.failed ||
				ledger["partial"] != (tc.failed*tc.downloaded > 0) ||
				len(f.calls) != wantCalls ||
				f.calls[0].args["folder"] != "root" ||
				f.calls[0].args["recursive"] != true ||
				tc.downloaded > 0 && f.calls[1].args["fileId"] != "leaf" {
				t.Fatalf("%v %#v %#v", err, ledger, f.calls)
			}
			if ledger["folderCount"] != 1 || ledger["referenceCount"] != 1 {
				t.Fatal(ledger)
			}
			if tc.name == "empty" && (ledger["expandedFileCount"] != 0 || ledger["ok"] != true) {
				t.Fatal(ledger)
			}
			if tc.name == "nested" && (ledger["expandedFileCount"] != 2 || ledger["duplicateChildCount"] != 1) {
				t.Fatal(ledger)
			}
			if tc.name == "download failure" && ledger["failures"].([]map[string]any)[0]["resourceId"] != "bad" {
				t.Fatal(ledger)
			}
			if tc.name == "partial" && ledger["failures"].([]map[string]any)[0]["nodeErrors"].([]map[string]any)[0]["fileId"] != "x" {
				t.Fatal(ledger)
			}
			if tc.name == "budget" && ledger["failures"].([]map[string]any)[0]["stopReason"] != "budget" {
				t.Fatal(ledger)
			}
		})
	}
}
