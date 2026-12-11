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

package helpers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const folderListingFixture = `{"result":{
	"root":{"fileId":"folder-1","name":"项目资料"},
	"complete":true,"truncated":false,"stopReason":"none",
	"children":[
		{"fileId":"f-readme","name":"README.md","type":"file","size":5},
		{"fileId":"d-docs","name":"docs","type":"folder","childrenComplete":true,"children":[
			{"fileId":"f-spec","name":"spec.txt","type":"file"},
			{"fileId":"d-empty","name":"empty","type":"folder","childrenComplete":true,"children":[]}
		]}
	]}}`

func decodeFolderFixture(t *testing.T, raw string) map[string]any {
	t.Helper()
	var data map[string]any
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		t.Fatal(err)
	}
	return data
}

func TestCrossPlatformCoverageExpandMessageResourceFolder(t *testing.T) {
	folder, ok := ExpandMessageResourceFolder(decodeFolderFixture(t, folderListingFixture))
	if !ok {
		t.Fatal("folder listing was not recognised")
	}
	if folder.RootID != "folder-1" || folder.RootName != "项目资料" || !folder.Complete || len(folder.Incomplete) != 0 {
		t.Fatalf("folder = %#v", folder)
	}
	got := make([]string, 0, len(folder.Files))
	for _, file := range folder.Files {
		got = append(got, file.FileID+"@"+strings.Join(append(append([]string{}, file.Dir...), file.Name), "/"))
	}
	want := []string{"f-readme@README.md", "f-spec@docs/spec.txt"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("files = %v, want %v", got, want)
	}

	// Ordinary file download payloads and errors must never look like folders.
	for _, notFolder := range []string{
		`{"result":{"downloadUrl":"https://example.com/a.zip"}}`,
		`{"success":true}`,
		`{"result":{"root":{"name":"no id"},"children":[]}}`,
		`{"result":{"root":{"fileId":"x"},"complete":true}}`,
	} {
		if _, ok := ExpandMessageResourceFolder(decodeFolderFixture(t, notFolder)); ok {
			t.Errorf("payload %s was treated as a folder", notFolder)
		}
	}
}

func TestCrossPlatformCoverageExpandMessageResourceFolderDisclosesGaps(t *testing.T) {
	folder, ok := ExpandMessageResourceFolder(decodeFolderFixture(t, `{
		"root":{"fileId":"folder-1","name":"root"},
		"complete":false,"truncated":true,"stopReason":"error",
		"errors":[{"fileId":"d-locked","stage":"list","errorCode":"403","errorMsg":"无权限"}],
		"children":[
			{"fileId":"f-ok","name":"ok.txt","type":"file"},
			{"fileId":"d-locked","name":"locked","type":"folder","childrenComplete":false},
			{"name":"broken.txt","type":"file"}
		]}`))
	if !ok {
		t.Fatal("folder listing was not recognised")
	}
	if folder.Complete || len(folder.Files) != 1 || folder.Files[0].FileID != "f-ok" {
		t.Fatalf("folder = %#v", folder)
	}
	joined := strings.Join(folder.Incomplete, "\n")
	for _, want := range []string{"stopReason=error", "无权限", "子目录未展开: locked", "缺少 fileId: broken.txt"} {
		if !strings.Contains(joined, want) {
			t.Errorf("incomplete notes missing %q:\n%s", want, joined)
		}
	}
}

func TestCrossPlatformCoverageConnectDownloadMessageFolderPreservesTree(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("bytes of " + strings.TrimPrefix(r.URL.Path, "/")))
	}))
	defer server.Close()

	var calls []string
	call := func(_ context.Context, serverID, tool string, args map[string]any) (string, error) {
		calls = append(calls, serverID+"/"+tool)
		switch serverID + "/" + tool {
		case "im/list_message_resource_folder":
			if args["folder"] != "folder-1" || args["recursive"] != true {
				t.Fatalf("folder args = %#v", args)
			}
			return folderListingFixture, nil
		case "drive/download_file":
			id := fmt.Sprint(args["fileId"])
			if id == "f-spec" {
				return "", errors.New("permission denied")
			}
			return fmt.Sprintf(`{"result":{"downloadUrl":%q}}`, server.URL+"/"+id), nil
		}
		t.Fatalf("unexpected call %s/%s", serverID, tool)
		return "", nil
	}
	client := &aiCardClient{httpClient: server.Client()}
	folder, ok := client.downloadMessageFolderWithCall(context.Background(), "folder-1", call)
	if !ok {
		t.Fatal("folder was not recognised")
	}
	root := filepath.Join(os.TempDir(), "dws-connect-media")
	t.Cleanup(func() { _ = os.RemoveAll(filepath.Dir(folder.Dir)) })
	if filepath.Base(folder.Dir) != "项目资料" || filepath.Dir(filepath.Dir(folder.Dir)) != root {
		t.Fatalf("folder dir = %q", folder.Dir)
	}
	if len(folder.Files) != 1 || folder.Files[0].FileName != "README.md" {
		t.Fatalf("files = %#v", folder.Files)
	}
	got, err := os.ReadFile(folder.Files[0].LocalPath)
	if err != nil || string(got) != "bytes of f-readme" {
		t.Fatalf("README = %q, %v", got, err)
	}
	if len(folder.Notes) != 1 || !strings.Contains(folder.Notes[0], "docs/spec.txt") {
		t.Fatalf("notes = %#v", folder.Notes)
	}

	// Cleanup removes the nested files and every directory they leave empty.
	cleanupConnectMediaAttachments(folder.Files)
	if _, err := os.Stat(filepath.Dir(folder.Dir)); !os.IsNotExist(err) {
		t.Fatalf("folder container still exists: %v", err)
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("media root must survive cleanup: %v", err)
	}
}

func TestCrossPlatformCoverageConnectDownloadMessageFolderRejectsNonFolder(t *testing.T) {
	client := &aiCardClient{httpClient: http.DefaultClient}
	for name, call := range map[string]chatRecordToolCall{
		"lookup error": func(context.Context, string, string, map[string]any) (string, error) {
			return "", errors.New("not a folder")
		},
		"not json": func(context.Context, string, string, map[string]any) (string, error) {
			return "plain text", nil
		},
		"file payload": func(context.Context, string, string, map[string]any) (string, error) {
			return `{"result":{"downloadUrl":"https://example.com/a"}}`, nil
		},
	} {
		if _, ok := client.downloadMessageFolderWithCall(context.Background(), "file-1", call); ok {
			t.Errorf("%s: treated as folder", name)
		}
	}
}

type folderMediaClient struct {
	*fakeConnectMedia
	folder   connectFolderDownload
	isFolder bool
	asked    []string
}

func (c *folderMediaClient) downloadMessageFolder(_ context.Context, fileID string) (connectFolderDownload, bool) {
	c.asked = append(c.asked, fileID)
	return c.folder, c.isFolder
}

func TestCrossPlatformCoverageAssembleConnectTurnMediaExpandsFolder(t *testing.T) {
	media := &folderMediaClient{
		fakeConnectMedia: &fakeConnectMedia{messageErr: errors.New("folder cannot be downloaded as a file")},
		isFolder:         true,
		folder: connectFolderDownload{
			Dir:  "/tmp/dws-connect-media/id/项目资料",
			Name: "项目资料",
			Files: []connectMediaAttachment{
				{LocalPath: "/tmp/dws-connect-media/id/项目资料/README.md", FileName: "README.md", MediaType: "file"},
				{LocalPath: "/tmp/dws-connect-media/id/项目资料/docs/a.png", FileName: "docs/a.png", MediaType: "image"},
			},
			Notes: []string{"docs/spec.txt 下载失败: permission denied"},
		},
	}
	prompt, attachments := assembleConnectTurnMedia("看看这个", "client", "sender", media, nil,
		[]fileInboundInfo{{FileID: "folder-1", FileName: "项目资料"}}, nil)
	if len(media.asked) != 1 || media.asked[0] != "folder-1" {
		t.Fatalf("folder probe = %#v", media.asked)
	}
	if len(attachments) != 2 || attachments[1].MediaType != "image" {
		t.Fatalf("attachments = %#v", attachments)
	}
	for _, want := range []string{"看看这个", "文件夹「项目资料」", "/tmp/dws-connect-media/id/项目资料", "- docs/a.png", "permission denied"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt missing %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "原始内容下载失败") {
		t.Errorf("folder must not be reported as a failed file:\n%s", prompt)
	}

	// A non-folder keeps the original failure message.
	media.isFolder = false
	prompt, attachments = assembleConnectTurnMedia("", "client", "sender", media, nil,
		[]fileInboundInfo{{FileID: "file-1", FileName: "a.bin"}}, nil)
	if len(attachments) != 0 || !strings.Contains(prompt, "原始内容下载失败") {
		t.Fatalf("non-folder prompt = %q attachments = %#v", prompt, attachments)
	}

	// Empty folders are reported as empty, not as failures.
	media.isFolder = true
	media.folder = connectFolderDownload{Name: "空", Dir: "/tmp/x"}
	prompt, _ = assembleConnectTurnMedia("", "client", "sender", media, nil,
		[]fileInboundInfo{{FileID: "folder-2", FileName: "空"}}, nil)
	if !strings.Contains(prompt, "该文件夹为空") {
		t.Fatalf("empty folder prompt = %q", prompt)
	}
}

func TestCrossPlatformCoverageForwardedFolderEntryIsRecoverable(t *testing.T) {
	info, ok := recoveredForwardAttachment(chatRecordMessage{
		OpenMessageID: "m1",
		Content:       "[文件夹] 项目资料 fileId: folder-1",
	})
	if !ok || info.FileID != "folder-1" || info.FileName != "项目资料" {
		t.Fatalf("forwarded folder = %#v ok=%v", info, ok)
	}
}
