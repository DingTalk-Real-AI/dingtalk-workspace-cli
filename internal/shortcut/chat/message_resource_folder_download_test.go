// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package chat

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func runFolderResourceLedger(t *testing.T, command string, fake *larkAlignmentCaller, message map[string]any) map[string]any {
	t.Helper()
	helpers.InitDeps(fake)
	var ledger map[string]any
	shortcut.Register(shortcut.Shortcut{
		Service: "chat",
		Command: command,
		Flags:   MessageResourceDownloadFlags(),
		Execute: func(rt *shortcut.RuntimeContext) error {
			ledger = DownloadMessageResources(rt, []map[string]any{message}, "")
			return nil
		},
	})
	root := newPlatformCoverageRoot()
	root.SetArgs([]string{"chat", command, "--download-resources", "--output-dir", "./downloads"})
	if err := corecmd.ExecuteForTest(root); err != nil {
		t.Fatal(err)
	}
	return ledger
}

func stubResourceDownloadWritesURL(t *testing.T) {
	t.Helper()
	testseam.Swap(t, &resourceDownload, func(
		_ context.Context,
		_ *http.Client,
		resourceURL string,
		_ map[string]string,
		dest string,
		_ bool,
	) (int64, error) {
		if err := os.WriteFile(dest, []byte(resourceURL), 0o600); err != nil {
			return 0, err
		}
		return int64(len(resourceURL)), nil
	})
}

func TestCrossPlatformCoverageMessageFolderResourceDownloadsTree(t *testing.T) {
	resetResourceDownloadHooks(t)
	t.Chdir(t.TempDir())
	stubResourceDownloadWritesURL(t)
	fake := &larkAlignmentCaller{
		responses: map[string]string{
			"im/list_message_resource_folder": `{"result":{
				"root":{"fileId":"folder-1","name":"项目资料"},
				"complete":true,"stopReason":"none",
				"children":[
					{"fileId":"f-readme","name":"README.md","type":"file"},
					{"fileId":"d-docs","name":"docs","type":"folder","childrenComplete":true,"children":[
						{"fileId":"f-spec","name":"spec.txt","type":"file"}
					]}
				]}}`,
		},
		sequenceResponses: map[string][]string{
			// The folder itself has no single-file download URL.
			"drive/download_file": {
				`{"success":true}`,
				`{"result":{"downloadUrl":"https://download.dingtalk.com/readme"}}`,
				`{"result":{"downloadUrl":"https://download.dingtalk.com/spec"}}`,
			},
		},
	}
	ledger := runFolderResourceLedger(t, "+folder-resource-download", fake, map[string]any{
		"openMessageId": "msg-1",
		"content":       "[文件夹] 项目资料 fileId: folder-1",
	})

	if ledger["ok"] != true || ledger["downloadedCount"] != 2 || ledger["failedCount"] != 0 {
		t.Fatalf("ledger = %#v", ledger)
	}
	for path, want := range map[string]string{
		filepath.Join("downloads", "项目资料", "README.md"):        "https://download.dingtalk.com/readme",
		filepath.Join("downloads", "项目资料", "docs", "spec.txt"): "https://download.dingtalk.com/spec",
	} {
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q", path, got, err, want)
		}
	}
	downloads, _ := ledger["downloads"].([]map[string]any)
	if downloads[1]["folderId"] != "folder-1" || downloads[1]["folderPath"] != "docs/spec.txt" ||
		downloads[1]["localPath"] != "downloads/项目资料/docs/spec.txt" {
		t.Fatalf("folder download row = %#v", downloads[1])
	}
}

func TestCrossPlatformCoverageMessageFolderResourceDisclosesIncompleteFolder(t *testing.T) {
	resetResourceDownloadHooks(t)
	t.Chdir(t.TempDir())
	stubResourceDownloadWritesURL(t)
	fake := &larkAlignmentCaller{
		responses: map[string]string{
			"im/list_message_resource_folder": `{"result":{
				"root":{"fileId":"folder-1","name":"项目资料"},
				"complete":false,"truncated":true,"stopReason":"budget",
				"children":[{"fileId":"f-readme","name":"README.md","type":"file"}]}}`,
		},
		sequenceResponses: map[string][]string{
			"drive/download_file": {
				`{"success":true}`,
				`{"result":{"downloadUrl":"https://download.dingtalk.com/readme"}}`,
			},
		},
	}
	ledger := runFolderResourceLedger(t, "+folder-resource-partial", fake, map[string]any{
		"openMessageId": "msg-1",
		"content":       "[文件夹] 项目资料 fileId: folder-1",
	})
	if ledger["ok"] != false || ledger["partial"] != true || ledger["downloadedCount"] != 1 || ledger["failedCount"] != 1 {
		t.Fatalf("ledger = %#v", ledger)
	}
	failures, _ := ledger["failures"].([]map[string]any)
	if failures[0]["stage"] != "folder-list" || failures[0]["folderId"] != "folder-1" {
		t.Fatalf("failure = %#v", failures[0])
	}
}

func TestCrossPlatformCoverageMessageFileResourceFailureKeepsOriginalError(t *testing.T) {
	resetResourceDownloadHooks(t)
	t.Chdir(t.TempDir())
	stubResourceDownloadWritesURL(t)
	// Not a folder: the folder probe returns a non-folder payload, so the
	// original download error must be reported unchanged.
	fake := &larkAlignmentCaller{}
	ledger := runFolderResourceLedger(t, "+file-resource-failure", fake, map[string]any{
		"openMessageId": "msg-1",
		"content":       "[文件] a.zip fileId: file-1",
	})
	failures, _ := ledger["failures"].([]map[string]any)
	if ledger["failedCount"] != 1 || len(failures) != 1 || failures[0]["resourceId"] != "file-1" {
		t.Fatalf("ledger = %#v", ledger)
	}
	if _, folder := failures[0]["folderId"]; folder {
		t.Fatalf("non-folder failure must not carry folder fields: %#v", failures[0])
	}
	if fake.callCounts["im/list_message_resource_folder"] != 1 {
		t.Fatalf("folder probe calls = %#v", fake.callCounts)
	}
}
