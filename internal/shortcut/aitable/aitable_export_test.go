// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package aitable

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"github.com/spf13/cobra"
)

func runShortcutExportWithCapturedStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	capturePath := filepath.Join(t.TempDir(), "stdout.json")
	f, err := os.Create(capturePath)
	if err != nil {
		t.Fatal(err)
	}
	origStdout := os.Stdout
	os.Stdout = f
	runErr := fn()
	os.Stdout = origStdout
	_ = f.Close()
	raw, readErr := os.ReadFile(capturePath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	return string(raw), runErr
}

func TestCrossPlatformCoverageAitableShortcutExportDataGatewaySafeTimeoutAndPoll(t *testing.T) {
	pending := `{"status":"success","data":{"taskId":"task-sc-1","status":"pending"}}`
	done := `{"status":"success","data":{"taskId":"task-sc-1","status":"success","downloadUrl":"https://example.com/sc.xlsx"}}`
	caller := &upsertByKeyCaller{
		steps: []upsertByKeyStep{
			{text: pending},
			{text: done},
		},
	}

	cmd := &cobra.Command{Use: "+export-data"}
	cmd.Flags().String("base-id", "base-sc", "")
	cmd.Flags().String("task-id", "", "")
	cmd.Flags().String("scope", "table", "")
	cmd.Flags().String("format", "excel", "")
	cmd.Flags().String("table-id", "tbl-sc", "")
	cmd.Flags().String("view-id", "", "")
	cmd.Flags().Int("timeout-ms", 0, "")
	_ = cmd.Flags().Set("base-id", "base-sc")
	_ = cmd.Flags().Set("scope", "table")
	_ = cmd.Flags().Set("format", "excel")
	_ = cmd.Flags().Set("table-id", "tbl-sc")
	cmd.SetContext(context.Background())

	out, err := runShortcutExportWithCapturedStdout(t, func() error {
		helpers.InitDepsForTest(t, caller)
		rt := shortcut.RuntimeContextForTest(cmd, ExportData)
		return ExportData.Execute(rt)
	})
	if err != nil {
		t.Fatalf("+export-data failed: %v", err)
	}
	if len(caller.calls) != 2 {
		t.Fatalf("call count = %d, want 2", len(caller.calls))
	}
	if got := caller.calls[0].args["timeoutMs"]; got != helpers.AitableExportGatewaySafeTimeoutMS {
		t.Fatalf("first timeoutMs = %#v, want %d", got, helpers.AitableExportGatewaySafeTimeoutMS)
	}
	wantSecond := map[string]any{
		"baseId":    "base-sc",
		"taskId":    "task-sc-1",
		"timeoutMs": helpers.AitableExportGatewaySafeTimeoutMS,
	}
	if !reflect.DeepEqual(caller.calls[1].args, wantSecond) {
		t.Fatalf("second args = %#v, want %#v", caller.calls[1].args, wantSecond)
	}
	if !strings.Contains(out, "https://example.com/sc.xlsx") {
		t.Fatalf("missing downloadUrl in output: %s", out)
	}

	// Explicit --timeout-ms stays single-shot with the caller's exact value.
	callerExplicit := &upsertByKeyCaller{
		steps: []upsertByKeyStep{{text: pending}},
	}
	_ = cmd.Flags().Set("timeout-ms", "1500")
	if _, err := runShortcutExportWithCapturedStdout(t, func() error {
		helpers.InitDepsForTest(t, callerExplicit)
		rt2 := shortcut.RuntimeContextForTest(cmd, ExportData)
		return ExportData.Execute(rt2)
	}); err != nil {
		t.Fatalf("+export-data explicit timeout-ms failed: %v", err)
	}
	if len(callerExplicit.calls) != 1 || callerExplicit.calls[0].args["timeoutMs"] != 1500 {
		t.Fatalf("explicit calls = %#v", callerExplicit.calls)
	}
}
