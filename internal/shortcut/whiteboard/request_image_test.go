package whiteboard

import (
	"context"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/spf13/cobra"
	"os"
	"path/filepath"
	"testing"
)

func TestRequestImageReceiptUsesSandbox(t *testing.T) {
	root := t.TempDir()
	var rootErr error
	root, rootErr = filepath.EvalSymlinks(root)
	if rootErr != nil {
		t.Fatal(rootErr)
	}
	ctx := execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer, FS: execctx.FSContext{Mode: execctx.FSModeJailed, AllowedRoot: root, WorkDir: root}})
	testseam.Swap(t, &imageReceiptDirectory, func() (string, error) { t.Fatal("host receipt directory read"); return "", nil })
	cmd := &cobra.Command{Use: "fixture"}
	cmd.Flags().String("node", "fixture", "")
	cmd.Flags().String("part-id", "", "")
	cmd.Flags().String("page-id", "page", "")
	cmd.SetContext(ctx)
	rt := shortcut.RuntimeContextForTest(cmd, InsertImage)
	path, err := persistImageReceipt(rt, &imagePreflight{fileDigest: "digest"}, map[string]any{"resourceId": "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	if rel, err := filepath.Rel(root, path); err != nil || !filepath.IsLocal(rel) {
		t.Fatalf("receipt outside jail: %q %v", path, err)
	}
	if err := updateImageReceipt(path, true, true, ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	disabled := execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer, FS: execctx.FSContext{Mode: execctx.FSModeDisabled}})
	cmd.SetContext(disabled)
	if _, err := persistImageReceipt(rt, &imagePreflight{}, nil); err == nil {
		t.Fatal("disabled receipt written")
	}
	if _, err := inspectLocalImage(path, disabled); err == nil {
		t.Fatal("disabled image read")
	}
}
