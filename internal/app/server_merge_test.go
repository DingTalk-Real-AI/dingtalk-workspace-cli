package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/spf13/cobra"
)

func TestServerContextDirectoryBoundary(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "example.txt"), []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer, FS: execctx.FSContext{Mode: execctx.FSModeEphemeral, AllowedRoot: dir, WorkDir: dir}})
	files, err := contextUploadDirectoryFilesForContext(ctx, ".")
	if err != nil || len(files) != 1 || files[0] != "example.txt" {
		t.Fatalf("%v %v", files, err)
	}
	if _, err := contextUploadDirectoryFilesForContext(ctx, filepath.Dir(dir)); err == nil {
		t.Fatal("directory escape")
	}
}

func TestServerGrayNeverUsesHostGrant(t *testing.T) {
	cmd := &cobra.Command{Use: "restricted", Annotations: map[string]string{cli.GrayProduct: "restricted"}}
	cmd.SetContext(execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer}))
	if err := cli.CheckGrayExecution(cmd, requestGrayAccess); err == nil {
		t.Fatal("missing request identity accepted")
	}
	if grants, err := requestGrayAccess(cmd, cli.GrayCached); err != nil || len(grants.Products) != 0 || len(grants.Commands) != 0 {
		t.Fatal("unexpected local grant")
	}
}
