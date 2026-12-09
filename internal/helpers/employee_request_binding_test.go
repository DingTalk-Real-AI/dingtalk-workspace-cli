package helpers

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/spf13/cobra"
)

func TestEmployeeRequestBindingUsesOnlySandbox(t *testing.T) {
	root, host := t.TempDir(), t.TempDir()
	t.Setenv("DWS_CONFIG_DIR", host)
	testseam.Swap(t, &deapChannelLoadBinding, func(string, string) (digitalEmployeeBinding, error) {
		t.Fatal("request read host binding seam")
		return digitalEmployeeBinding{}, nil
	})
	testseam.Swap(t, &employeeReadFile, func(string) ([]byte, error) { t.Fatal("request read host file seam"); return nil, nil })
	profile := "fixture-corp:1001"
	expected := digitalEmployeeBinding{SchemaVersion: 1, DWSProfile: profile, AgentUUID: "fixture", OperatorOpenDingTalkID: "DAAAAAAAAAAAiE", Channel: "dsh", BindingRevision: 1, BindingState: "bound", DesiredState: "running"}
	path := digitalEmployeeBindingPath(filepath.Join(root, ".dws"), profile)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(expected)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := &cobra.Command{Use: "fixture"}
	cmd.Flags().String("profile", profile, "")
	cmd.Flags().String("channel", "dsh", "")
	ctx := execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer, FS: execctx.FSContext{Mode: execctx.FSModeJailed, AllowedRoot: root, WorkDir: root}})
	cmd.SetContext(ctx)
	actual, err := employeeCommandBinding(cmd)
	if err != nil || actual != expected {
		t.Fatalf("%+v %v", actual, err)
	}
	if err := validateEmployeeMachineRevision(cmd, "fixture", 1); err != nil {
		t.Fatal(err)
	}
	if err := validateEmployeeMachineRevision(cmd, "other", 1); err == nil {
		t.Fatal("wrong identity accepted")
	}
	if err := validateEmployeeMachineRevision(cmd, "fixture", 2); err == nil {
		t.Fatal("wrong revision accepted")
	}
	if err := checkEmployeeServerOperation(expected, ctx); err != nil {
		t.Fatal(err)
	}
	if self, err := employeeBindingSelfIdentity(ctx, expected, false); err != nil || self != "" {
		t.Fatalf("optional identity: %q %v", self, err)
	}
	disabled := execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer, FS: execctx.FSContext{Mode: execctx.FSModeDisabled}})
	cmd.SetContext(disabled)
	if _, err := employeeCommandBinding(cmd); err == nil || !strings.Contains(err.Error(), "FS_ACCESS_DISABLED") {
		t.Fatalf("disabled: %v", err)
	}
	entries, err := os.ReadDir(host)
	if err != nil || len(entries) != 0 {
		t.Fatal("host state changed")
	}
}
