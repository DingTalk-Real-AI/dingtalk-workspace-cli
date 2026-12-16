package localio

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestRequestLocalIONeverUsesProcessWorkingDirectory(t *testing.T) {
	testseam.Swap(t, &localGetwd, func() (string, error) { t.Error("process cwd consulted"); return "", fmt.Errorf("forbidden") })
	testseam.Swap(t, &localAbs, func(string) (string, error) { t.Error("process Abs consulted"); return "", fmt.Errorf("forbidden") })
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "input"), []byte("request"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer, FS: execctx.FSContext{Mode: execctx.FSModeJailed, AllowedRoot: root, WorkDir: root}})
	if value, err := ReadTextInputContext(ctx, "@input", nil, 100); err != nil || value != "request" {
		t.Fatal(value, err)
	}
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("download")), ContentLength: 8}, nil
	})}
	result, err := downloadWithClient(ctx, "https://example.com/file", DownloadOptions{Output: "saved"}, client)
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(result.AbsolutePath); err != nil || string(data) != "download" {
		t.Fatal(string(data), err)
	}
	if _, err := putFileWithClient(ctx, "https://example.com/put", "input", 100, client, func(string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"../outside", filepath.Join(t.TempDir(), "outside")} {
		if _, err := ReadTextInputContext(ctx, "@"+path, nil, 100); err == nil {
			t.Fatal("input escape", path)
		}
		if _, err := putFileWithClient(ctx, "https://example.com/put", path, 100, client, func(string) error { return nil }); err == nil {
			t.Fatal("upload escape", path)
		}
	}
	disabled := execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer, FS: execctx.FSContext{Mode: execctx.FSModeDisabled}})
	if _, err := ReadTextInputContext(disabled, "@input", nil, 100); err == nil || !strings.Contains(err.Error(), "FS_ACCESS_DISABLED") {
		t.Fatal(err)
	}
	if _, err := downloadWithClient(disabled, "https://example.com/file", DownloadOptions{Output: "saved"}, client); err == nil {
		t.Fatal("disabled download")
	}
	if _, err := putFileWithClient(disabled, "https://example.com/put", "input", 100, client, func(string) error { return nil }); err == nil {
		t.Fatal("disabled upload")
	}
}
