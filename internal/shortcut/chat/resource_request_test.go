package chat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/netpolicy"
)

func TestRequestResourceDownloadRemainsRooted(t *testing.T) {
	root := t.TempDir()
	ctx := execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer, FS: execctx.FSContext{Mode: execctx.FSModeJailed, AllowedRoot: root, WorkDir: root}})
	direct := "direct"
	policy, err := netpolicy.Resolve(netpolicy.Settings{}, netpolicy.Overrides{Proxy: &direct}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer policy.CloseIdleConnections()
	ctx = netpolicy.WithPolicy(ctx, policy)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("owned artifact")) }))
	defer server.Close()
	path, rel, err := resolveRequestResourcePath(ctx, root, "downloads/", server.URL+"/fixture.txt", false, "fixture.txt")
	if err != nil || rel != filepath.Join("downloads", "fixture.txt") {
		t.Fatalf("%q %q %v", path, rel, err)
	}
	if n, err := downloadResourceAtomically(ctx, server.Client(), server.URL+"/fixture.txt", nil, path, false); err != nil || n != 14 {
		t.Fatalf("download n=%d err=%v", n, err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "owned artifact" {
		t.Fatalf("%q %v", data, err)
	}
	if _, err := downloadResourceAtomically(ctx, server.Client(), server.URL+"/fixture.txt", nil, path, false); err == nil {
		t.Fatal("no-clobber lost")
	}
	if err := validateResourceRequestOutput(ctx, filepath.Join(root, "downloads", "other.txt")); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Skip(err)
	}
	if _, _, err := resolveRequestResourcePath(ctx, root, "escape/file.txt", server.URL, false, ""); err == nil {
		t.Fatal("symlink escape accepted")
	}
	if _, _, err := resolveRequestResourcePath(ctx, root, "../file.txt", server.URL, false, ""); err == nil {
		t.Fatal("traversal accepted")
	}
	entries, err := os.ReadDir(outside)
	if err != nil || len(entries) != 0 {
		t.Fatal("outside root changed")
	}
	disabled := execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer, FS: execctx.FSContext{Mode: execctx.FSModeDisabled}})
	if err := validateResourceRequestOutput(disabled, "file.txt"); err == nil {
		t.Fatal("disabled output accepted")
	}
}
