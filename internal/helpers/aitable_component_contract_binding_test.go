// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package helpers

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contractfinal"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
)

const componentContractFixture = `{"status":"success","data":{"contracts":{"version":"1.0.0","validation":{"versionBinding":true},"byType":{"SUMMARY":{"schemaDigest":"digest","schema":{"type":"object"}}}}}}`

func TestCrossPlatformCoverageAitableExplicitComponentContractWrites(t *testing.T) {
	for _, action := range []string{"create", "update"} {
		for _, version := range []string{"", "1.0.0"} {
			caller := &aitableTestCaller{}
			if version != "" {
				caller.responses = append(caller.responses, componentContractFixture)
			}
			args := []string{"chart", action, "--base-id", "B", "--dashboard-id", "D", "--config", `{"chartType":"SUMMARY","sheet":"S","custom":{"zero":0,"flag":false,"clear":null}}`}
			if action == "create" {
				args = append(args, "--layout", `{"x":0,"y":0,"w":12,"h":4}`)
				caller.responses = append(caller.responses, `{"status":"success","data":{"baseId":"B","dashboardId":"D","meta":{"schemaVersion":2,"schemaVersionTypeVerified":true},"charts":[]}}`)
			} else {
				args = append(args, "--chart-id", "C")
			}
			if version != "" {
				args = append(args, "--component-contract-version", version)
			}
			caller.responses = append(caller.responses, `{"status":"success","data":{"chartId":"C","componentContractVersion":"1.0.0"}}`)
			InitDepsForTest(t, caller)
			root := newAitableCommand()
			root.SetArgs(args)
			if err := corecmd.ExecuteForTest(root); err != nil {
				t.Fatal(err)
			}
			write := caller.calls[len(caller.calls)-1]
			if write.tool != action+"_chart" {
				t.Fatal(caller.calls)
			}
			if version == "" {
				if _, present := write.args["componentContractVersion"]; present || caller.calls[0].tool == "get_dashboard_widget_templates" {
					t.Fatalf("legacy payload/request count changed: %#v", caller.calls)
				}
			} else if write.args["componentContractVersion"] != version || caller.calls[0].tool != "get_dashboard_widget_templates" || caller.calls[0].args["includeSchema"] != true || !reflect.DeepEqual(caller.calls[0].args["chartTypes"], []string{"SUMMARY"}) {
				t.Fatalf("missing explicit version or wrong preflight: %#v", caller.calls)
			}
			config := write.args["config"].(map[string]any)
			if len(config) != 3 || !reflect.DeepEqual(config["custom"], map[string]any{"zero": float64(0), "flag": false, "clear": nil}) {
				t.Fatalf("version polluted/changed config: %#v", config)
			}
		}
	}
}

func TestCrossPlatformCoverageAitableComponentContractTemplates(t *testing.T) {
	for _, include := range []bool{false, true} {
		caller := &aitableAppCaller{response: `{"status":"success","data":{"SUMMARY":{"chartType":"SUMMARY"},"contracts":{"version":"1.0.0"}}}`}
		args := []string{"chart", "templates", "--chart-types", "SUMMARY"}
		if include {
			args = append(args, "--include-schema=true")
		}
		if err := executeAitableImprovementForTest(t, caller, args...); err != nil || len(caller.calls) != 1 {
			t.Fatal(err, caller.calls)
		}
		value, present := caller.calls[0].args["includeSchema"]
		if include && value != true || !include && present {
			t.Fatal("explicit/default schema request changed", caller.calls)
		}
	}
}

func TestCrossPlatformCoverageAitableMissingComponentAcknowledgementNeverReplays(t *testing.T) {
	for _, raw := range []string{
		`{"status":"success","data":{"chartId":"candidate"}}`,
		`{"status":"success","data":{"chartId":"","componentContractVersion":"other"}}`,
		`{"data":{"componentContractVersion":"1.0.0"}}`, "not-json", "null",
	} {
		for _, tool := range []string{"create_chart", "update_chart"} {
			caller := &aitableAppCaller{response: raw}
			InitDepsForTest(t, caller)
			args := map[string]any{"baseId": "B", "dashboardId": "D", "componentContractVersion": "1.0.0"}
			if tool == "update_chart" {
				args["chartId"] = "original"
			}
			err := callAitableChartWriteWithContract(t.Context(), tool, args)
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.ExecutionStarted == nil || !*typed.ExecutionStarted || typed.Retryable || typed.Details["deliveryStatus"] != "unknown" || len(caller.calls) != 1 {
				t.Fatalf("unacknowledged write became success/no-write or replayed: %#v error=%v calls=%#v", typed, err, caller.calls)
			}
			if _, invented := typed.Details["mutationSubmitted"]; invented {
				t.Fatal("invented submission evidence", typed.Details)
			}
			if tool == "update_chart" && typed.Details["chartId"] != "original" {
				t.Fatal("lost original update identity", typed.Details)
			}
		}
	}
	caller := &aitableAppCaller{response: `{"status":"error","error":{"code":"UPDATE_CHART_FAILED","message":"rejected"}}`}
	InitDepsForTest(t, caller)
	if err := callAitableChartWriteWithContract(t.Context(), "update_chart", map[string]any{"componentContractVersion": "1.0.0"}); err == nil || len(caller.calls) != 1 {
		t.Fatal(err, caller.calls)
	}
	caller = &aitableAppCaller{response: `{"status":"success","data":{}}`}
	InitDepsForTest(t, caller)
	if err := callAitableChartWriteWithContract(t.Context(), "update_chart", map[string]any{"componentContractVersion": "1.0.0", "baseId": 0, "dashboardId": ""}); err == nil || len(caller.calls) != 1 {
		t.Fatal(err, caller.calls)
	}
}

func TestCrossPlatformCoverageAitableComponentContractFailsBeforeMutation(t *testing.T) {
	for _, raw := range []string{
		`{"status":"success","data":{}}`,
		strings.Replace(componentContractFixture, `"1.0.0"`, `"2.0.0"`, 1),
		strings.Replace(componentContractFixture, `"versionBinding":true`, `"versionBinding":"true"`, 1),
		strings.Replace(componentContractFixture, `"schema":{"type":"object"}`, `"schema":{}`, 1),
		strings.Replace(componentContractFixture, `"schemaDigest":"digest"`, `"schemaDigest":null`, 1),
		strings.Replace(componentContractFixture, `"SUMMARY":`, `"LINE":`, 1),
	} {
		caller := &aitableAppCaller{response: raw}
		err := executeAitableImprovementForTest(t, caller, "chart", "update", "--base-id", "B", "--dashboard-id", "D", "--chart-id", "C", "--config", `{"chartType":"SUMMARY"}`, "--component-contract-version", "1.0.0")
		var typed *apperrors.Error
		if !errors.As(err, &typed) || typed.ExecutionStarted == nil || *typed.ExecutionStarted || typed.Details["mutationSubmitted"] != false || len(caller.calls) != 1 || caller.calls[0].toolName != "get_dashboard_widget_templates" {
			t.Fatalf("unsupported/malformed contract reached write: %#v %v calls=%#v", typed, err, caller.calls)
		}
	}
	caller := &aitableAppCaller{response: "not-json"}
	if err := executeAitableImprovementForTest(t, caller, "chart", "update", "--base-id", "B", "--dashboard-id", "D", "--chart-id", "C", "--config", `{"chartType":"SUMMARY"}`, "--component-contract-version", "1.0.0"); err == nil || len(caller.calls) != 1 {
		t.Fatal("unreadable discovery authorized a write", err, caller.calls)
	}
	for _, action := range []string{"create", "update"} {
		caller := &aitableAppCaller{}
		args := []string{"chart", action, "--base-id", "B", "--dashboard-id", "D", "--config", `{"chartType":"SUMMARY"}`, "--component-contract-version", " "}
		if action == "create" {
			args = append(args, "--layout", `{"x":0,"y":0,"w":12,"h":4}`)
		} else {
			args = append(args, "--chart-id", "C")
		}
		if err := executeAitableImprovementForTest(t, caller, args...); err == nil || len(caller.calls) != 0 {
			t.Fatal("blank version reached remote", err, caller.calls)
		}
	}
}

func TestCrossPlatformCoverageAitableComponentContractDryRunAndParameters(t *testing.T) {
	caller := &aitableTestCaller{dryRun: true}
	InitDepsForTest(t, caller)
	root := newAitableCommand()
	for _, action := range []string{"create", "update"} {
		leaf, _, _ := root.Find([]string{"chart", action})
		final, ok := contractfinal.RuntimeContractFinal(leaf)
		if !ok {
			t.Fatal("missing chart contract")
		}
		found := false
		for _, p := range final.Parameters {
			if p.Name == "component-contract-version" && p.Property == "componentContractVersion" && p.InterfaceType == "string" {
				found = true
			}
		}
		if !found || leaf.Flags().Lookup("component-contract-version") == nil {
			t.Fatal("flag/parameter binding missing", action)
		}
	}
	cmd, _, _ := root.Find([]string{"chart", "update"})
	if err := cmd.Flags().Set("component-contract-version", "1.0.0"); err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"config": map[string]any{"chartType": "SUMMARY"}}
	if err := prepareAitableComponentContract(cmd, args); err != nil || len(caller.calls) != 0 || args["componentContractVersion"] != "1.0.0" {
		t.Fatal(args, err, caller.calls)
	}
}
