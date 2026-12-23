package helpers

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestEmployeeRequestFilesUseSandbox(t *testing.T) {
	root := t.TempDir()
	ctx := execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer, FS: execctx.FSContext{Mode: execctx.FSModeJailed, AllowedRoot: root, WorkDir: root}})
	path := filepath.Join(root, "config.json")
	if err := os.WriteFile(path, []byte(`{"name":"fixture"}`), 0600); err != nil {
		t.Fatal(err)
	}
	testseam.Swap(t, &deapAgentReadFile, func(string) ([]byte, error) { t.Fatal("host JSON reader called"); return nil, nil })
	if got, err := deapAgentReadJSONObjectFile(path, "config-file", ctx); err != nil || got["name"] != "fixture" {
		t.Fatalf("%v %v", got, err)
	}
	var data bytes.Buffer
	w := zip.NewWriter(&data)
	f, err := w.Create("fixture/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	f.Write([]byte("---\nname: fixture\ndescription: fixture\n---\nfixture\n"))
	w.Close()
	zipPath := filepath.Join(root, "skill.zip")
	if err := os.WriteFile(zipPath, data.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := deapAgentValidateSkillPackage(zipPath, ctx); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Skip(err)
	}
	if _, err := deapAgentReadJSONObjectFile(filepath.Join(outside, "config.json"), "config-file", ctx); err == nil {
		t.Fatal("outside input accepted")
	}
	disabled := execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer, FS: execctx.FSContext{Mode: execctx.FSModeDisabled}})
	if _, err := deapAgentReadJSONObjectFile(path, "config-file", disabled); err == nil || !strings.Contains(err.Error(), "FS_ACCESS_DISABLED") {
		t.Fatalf("disabled: %v", err)
	}
	if _, err := deapAgentValidateSkillPackage(zipPath, disabled); err == nil {
		t.Fatal("disabled ZIP input accepted")
	}
}
