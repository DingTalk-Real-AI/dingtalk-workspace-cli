// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package helpers

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestCrossPlatformCoverageAitableCatalogReadDryRun(t *testing.T) {
	caller := &aitableTestCaller{dryRun: true}
	out := installAitableDeps(t, caller)
	if err := renderAitableCatalogRead(context.Background(), "get_fields", map[string]any{"tableId": "tbl"}); err != nil {
		t.Fatal(err)
	}
	preview := out.String()
	if len(caller.calls) != 0 || !strings.Contains(preview, `"executed": false`) ||
		!strings.Contains(preview, `"tool": "get_fields"`) || !strings.Contains(preview, `"tableId": "tbl"`) {
		t.Fatalf("incorrect preview: %s, calls: %v", preview, caller.calls)
	}
}

func TestCrossPlatformCoverageAitableCatalogReadRetryProgress(t *testing.T) {
	testseam.Swap(t, &helperAfter, func(time.Duration) <-chan time.Time {
		ready := make(chan time.Time)
		close(ready)
		return ready
	})
	for _, format := range []string{"json", "table"} {
		t.Run(format, func(t *testing.T) {
			caller := &scriptedToolCaller{format: format, steps: []scriptedToolStep{{
				text: `{"status":"error","error":{"code":"GET_FIELDS_ERROR","message":"Read failed","retryable":true}}`,
			}}}
			installScriptedCaller(t, caller)
			stderr, err := os.CreateTemp(t.TempDir(), "stderr")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = stderr.Close() })
			testseam.Swap(t, &os.Stderr, stderr)

			err = callAitableToolContext(context.Background(), "get_fields", nil)
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.ServerDiag.ServerErrorCode != "GET_FIELDS_ERROR" ||
				!typed.Retryable || caller.calls != aitableMaxRetries+1 {
				t.Fatalf("unexpected retry result: %v, calls: %d", err, caller.calls)
			}
			progress, err := os.ReadFile(stderr.Name())
			if err != nil {
				t.Fatal(err)
			}
			if format == "json" && len(progress) != 0 {
				t.Fatalf("retry progress would corrupt JSON on stderr: %q", progress)
			}
			if format == "table" && strings.Count(string(progress), "[aitable retry") != aitableMaxRetries {
				t.Fatalf("missing human-readable retry progress: %q", progress)
			}
		})
	}
}

func TestCrossPlatformCoverageAitableCatalogReadErrorFallbacks(t *testing.T) {
	t.Run("wrapped gateway error projects only unresolved selectors", func(t *testing.T) {
		original := apperrors.NewAPI(
			`{"status":"error","error":{
				"code":"FIELD_NOT_FOUND","type":"INPUT_ERROR","message":"Fields not visible",
				"details":{"unresolvedFieldSelectors":[null,"","fld"],"private":"fixture-only"}
			}}`,
			apperrors.WithReason("business_error"),
		)
		var typed *apperrors.Error
		err := aitableCatalogReadError("get_fields", "", original)
		if !errors.As(err, &typed) || typed.ServerDiag.ServerErrorCode != "FIELD_NOT_FOUND" ||
			typed.Message != "Fields not visible" || typed.Details["mcpErrorType"] != "INPUT_ERROR" || len(typed.Details) != 2 {
			t.Fatalf("incorrect wrapped gateway error: %#v / %v", typed, err)
		}
		selectors, ok := typed.Details["unresolvedFieldSelectors"].([]string)
		if !ok || len(selectors) != 1 || selectors[0] != "fld" {
			t.Fatalf("leaked or lost unresolved selectors: %#v", typed.Details)
		}
	})

	t.Run("non-JSON gateway failure retains original error", func(t *testing.T) {
		original := &CLIError{Code: CodeMCPToolError, Message: "gateway response was not JSON"}
		if got := aitableCatalogReadError("get_fields", "", original); got != original {
			t.Fatalf("gateway failure changed: got %v, want %v", got, original)
		}
	})

	t.Run("legacy envelope without business code uses the public message", func(t *testing.T) {
		caller := &aitableTestCaller{responses: []string{
			`{"status":"error","error":{"message":"Read failed","details":{"internal":"fixture-only"}}}`,
		}}
		installAitableDeps(t, caller)
		var legacy *CLIError
		err := renderAitableCatalogRead(context.Background(), "get_fields", nil)
		if !errors.As(err, &legacy) || legacy.Code != CodeMCPToolError ||
			legacy.Message != "Read failed" || len(caller.calls) != 1 {
			t.Fatalf("legacy failure was not safely displayed: %v, calls: %v", err, caller.calls)
		}
	})

	t.Run("typed envelope without message keeps its business code", func(t *testing.T) {
		caller := &aitableTestCaller{responses: []string{
			`{"status":"error","error":{"code":"FIELD_NOT_FOUND","message":"  ","retryable":false}}`,
		}}
		installAitableDeps(t, caller)
		var typed *apperrors.Error
		err := renderAitableCatalogRead(context.Background(), "get_fields", nil)
		if !errors.As(err, &typed) || typed.ServerDiag.ServerErrorCode != "FIELD_NOT_FOUND" ||
			typed.Message != "AI table directory read failed" || !typed.RetryableSet || typed.Retryable || len(caller.calls) != 1 {
			t.Fatalf("missing-message failure lost its public contract: %v, calls: %v", err, caller.calls)
		}
	})
}
