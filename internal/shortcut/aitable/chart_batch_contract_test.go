// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package aitable

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
)

const chartBatchContractInput = `[
  {"config":{"chartType":"SUMMARY"},"layout":{"x":0,"y":0,"w":8,"h":8}},
  {"config":{"chartType":"SUMMARY"},"layout":{"x":8,"y":0,"w":8,"h":8}},
  {"config":{"chartType":"LINE"},"layout":{"x":16,"y":0,"w":8,"h":8}}
]`

func runVersionedChartBatch(t *testing.T, caller *upsertByKeyCaller, flags ...string) (string, error) {
	t.Helper()
	args := []string{"--base-id", "B", "--dashboard-id", "D", "--charts", chartBatchContractInput, "--yes"}
	return runAITableCompositeCLI(t, caller, "+charts-create", append(args, flags...)...)
}

func TestCrossPlatformCoverageChartBatchContractPreflightStopsBeforeWriting(t *testing.T) {
	for _, tc := range []struct {
		name     string
		flags    []string
		response string
		readErr  error
		wantRead bool
		wantExit int
		reason   string
	}{
		{name: "blank version", flags: []string{"--component-contract-version= "}},
		{name: "forced legacy route", flags: []string{"--component-contract-version=1.0.0", "--server-batch=false"}, wantExit: apperrors.ExitCodeValidation},
		{name: "batch unavailable", flags: []string{"--component-contract-version=1.0.0"}, wantExit: apperrors.ExitCodeAPI, reason: "component_contract_unavailable"},
		{name: "template read failed", readErr: errors.New("unavailable"), wantRead: true},
		{name: "version changed", response: `{"data":{"contracts":{"version":"2.0.0","validation":{"versionBinding":true}}}}`, wantRead: true},
		{name: "version binding absent", response: `{"data":{"contracts":{"version":"1.0.0"}}}`, wantRead: true},
		{name: "one type not covered", response: `{"data":{"contracts":{"version":"1.0.0","validation":{"versionBinding":true},"byType":{"SUMMARY":{"schema":{"type":"object"},"schemaDigest":"summary"}}}}}`, wantRead: true},
		{name: "digest absent", response: `{"data":{"contracts":{"version":"1.0.0","validation":{"versionBinding":true},"byType":{"SUMMARY":{"schema":{"type":"object"}}}}}}`, wantRead: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &upsertByKeyCaller{}
			flags := tc.flags
			if tc.wantRead {
				flags = []string{"--component-contract-version=1.0.0", "--server-batch=true"}
				caller.steps = []upsertByKeyStep{{text: tc.response, err: tc.readErr}}
			}
			_, err := runVersionedChartBatch(t, caller, flags...)
			if err == nil {
				t.Fatal("unverified versioned batch proceeded")
			}
			if tc.wantExit != 0 {
				var typed *apperrors.Error
				if !errors.As(err, &typed) || typed.ExitCode() != tc.wantExit || typed.Reason != tc.reason {
					t.Fatalf("unexpected preflight error: %#v", err)
				}
				if tc.reason != "" && (typed.ExecutionStarted == nil || *typed.ExecutionStarted ||
					typed.Retryable || typed.Details["mutationSubmitted"] != false) {
					t.Fatalf("missing no-write evidence for unavailable capability: %#v", typed)
				}
			}
			if tc.wantRead {
				if len(caller.calls) != 1 || caller.calls[0].tool != "get_dashboard_widget_templates" {
					t.Fatalf("unexpected calls: %+v", caller.calls)
				}
			} else if len(caller.calls) != 0 {
				t.Fatalf("rejected options dispatched calls: %+v", caller.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageChartBatchContractAcknowledgement(t *testing.T) {
	for _, tc := range []struct {
		name string
		ack  string
	}{
		{name: "version confirmed", ack: `,"componentContractVersion":"1.0.0"`},
		{name: "ack missing"},
		{name: "wrong version", ack: `,"componentContractVersion":"2.0.0"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &upsertByKeyCaller{
				capabilityFn: func(_ context.Context, product, tool string) (bool, error) {
					return product == serverMain && tool == "create_charts", nil
				},
			}
			ids := []string{"C1", "C2", "C3"}
			types := []string{"SUMMARY", "SUMMARY", "LINE"}
			readbacks := 0
			caller.callFn = func(_ int, product, tool string, args map[string]any) (string, error) {
				if product != serverMain {
					t.Fatalf("wrong product: %s", product)
				}
				switch tool {
				case "get_dashboard_widget_templates":
					if !reflect.DeepEqual(args["chartTypes"], []string{"SUMMARY", "LINE"}) || args["includeSchema"] != true {
						t.Fatalf("wrong batched template request: %#v", args)
					}
					return `{"data":{"contracts":{"version":"1.0.0","validation":{"versionBinding":true},"byType":{"SUMMARY":{"schema":{"type":"object"},"schemaDigest":"summary"},"LINE":{"schema":{"type":"object"},"schemaDigest":"line"}}}}}`, nil
				case "get_dashboard":
					return `{"data":{"baseId":"B","dashboardId":"D","meta":{"schemaVersion":2,"schemaVersionTypeVerified":true}}}`, nil
				case "create_charts":
					if args["componentContractVersion"] != "1.0.0" || len(args["charts"].([]map[string]any)) != len(ids) {
						t.Fatalf("wrong batch version or item count: %#v", args)
					}
					for _, chart := range args["charts"].([]map[string]any) {
						if _, found := chart["config"].(map[string]any)["componentContractVersion"]; found {
							t.Fatalf("version leaked into chart config: %#v", chart)
						}
					}
					return `{"status":"success","data":{"baseId":"B","dashboardId":"D","results":[{"index":0,"chartId":"C1","status":"verified","success":true},{"index":1,"chartId":"C2","status":"verified","success":true},{"index":2,"chartId":"C3","status":"verified","success":true}]` + tc.ack + `}}`, nil
				case "get_chart":
					i := readbacks
					if i >= len(ids) || args["chartId"] != ids[i] {
						t.Fatalf("wrong chart readback: %#v", args)
					}
					readbacks++
					return fmt.Sprintf(`{"data":{"baseId":"B","dashboardId":"D","chartId":%q,"config":{"chartType":%q},"layout":{"x":%d,"y":0,"w":8,"h":8}}}`, ids[i], types[i], i*8), nil
				default:
					t.Fatalf("unexpected tool %s", tool)
					return "", nil
				}
			}
			stdout, err := runVersionedChartBatch(t, caller, "--component-contract-version=1.0.0")
			if tc.name == "version confirmed" {
				var result struct {
					Data struct {
						Version     string `json:"componentContractVersion"`
						Verified    int    `json:"verifiedCount"`
						Submissions int    `json:"writeSubmissions"`
					} `json:"data"`
				}
				if err != nil || json.Unmarshal([]byte(stdout), &result) != nil ||
					result.Data.Version != "1.0.0" || result.Data.Verified != 3 || result.Data.Submissions != 1 ||
					readbacks != 3 || len(caller.calls) != 6 {
					t.Fatalf("batch failed: %v, %s, calls=%+v", err, stdout, caller.calls)
				}
				return
			}
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.Reason != "component_contract_acknowledgement_missing" ||
				typed.Details["deliveryStatus"] != "unknown" || readbacks != 0 || len(caller.calls) != 3 {
				t.Fatalf("unconfirmed version was accepted or replayed: %v, calls=%+v", err, caller.calls)
			}
			result := typed.Details["result"].(map[string]any)
			items := result["items"].([]map[string]any)
			for i, id := range ids {
				if items[i]["chartId"] != id || items[i]["status"] != "accepted" {
					t.Fatalf("lost candidate ID or accepted status: %+v", items)
				}
			}
		})
	}
}

func TestCrossPlatformCoverageChartBatchContractDryRunDoesNotReadOrWrite(t *testing.T) {
	caller := &upsertByKeyCaller{dryRun: true}
	out, err := runVersionedChartBatch(t, caller, "--component-contract-version=1.0.0", "--dry-run")
	if err != nil || len(caller.calls) != 0 || !strings.Contains(out, `"componentContractVersion":"1.0.0"`) && !strings.Contains(out, `"componentContractVersion": "1.0.0"`) {
		t.Fatalf("dry-run lost requested version or accessed MCP: %v, %s, %+v", err, out, caller.calls)
	}
}

func TestCrossPlatformCoverageChartTemplateShortcutIncludesRequestedContract(t *testing.T) {
	const response = `{"data":{"SUMMARY":{"chartType":"SUMMARY"},"contracts":{"version":"1.0.0","validation":{"versionBinding":true},"byType":{"SUMMARY":{"schema":{"type":"object"},"schemaDigest":"summary"}}}}}`
	const malformed = `{"data":{"SUMMARY":{"chartType":"SUMMARY"},"contracts":"invalid"}}`
	for _, tc := range []struct {
		name          string
		flags         []string
		response      string
		includeSchema bool
		wantRead      bool
		wantErr       bool
	}{
		{name: "contract returned", flags: []string{"--server-filter=true"}, response: response, includeSchema: true, wantRead: true},
		{name: "projection without contract", flags: []string{"--server-filter=true"}, response: `{"data":{"SUMMARY":{"chartType":"SUMMARY"}}}`, includeSchema: true, wantRead: true, wantErr: true},
		{name: "contract without schema", flags: []string{"--server-filter=true"}, response: `{"data":{"SUMMARY":{"chartType":"SUMMARY"},"contracts":{"version":"1.0.0","validation":{"versionBinding":true},"byType":{}}}}`, includeSchema: true, wantRead: true, wantErr: true},
		{name: "malformed requested contract", flags: []string{"--server-filter=true"}, response: malformed, includeSchema: true, wantRead: true, wantErr: true},
		{name: "forced legacy templates", flags: []string{"--server-filter=false"}, includeSchema: true, wantErr: true},
		{name: "server templates unavailable", includeSchema: true, wantErr: true},
		{name: "unsolicited contract", flags: []string{"--server-filter=true"}, response: response, wantRead: true},
		{name: "unsolicited malformed contract", flags: []string{"--server-filter=true", "--include-schema=false"}, response: malformed, wantRead: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &upsertByKeyCaller{steps: []upsertByKeyStep{{text: tc.response}}}
			args := append([]string{"--chart-types", "SUMMARY"}, tc.flags...)
			if tc.includeSchema {
				args = append(args, "--include-schema=true")
			}
			out, err := runAITableCompositeCLI(t, caller, "+chart-templates", args...)
			if (err != nil) != tc.wantErr {
				t.Fatalf("unexpected result: %v, %s", err, out)
			}
			if !tc.wantRead {
				if len(caller.calls) != 0 {
					t.Fatalf("schema request fell back to legacy: %+v", caller.calls)
				}
				return
			}
			if len(caller.calls) != 1 || caller.calls[0].tool != "get_dashboard_widget_templates" {
				t.Fatalf("unexpected template reads: %+v", caller.calls)
			}
			if value, present := caller.calls[0].args["includeSchema"]; present != tc.includeSchema || (present && value != true) {
				t.Fatalf("schema opt-in changed the request: %+v", caller.calls)
			}
			if !tc.wantErr && (!strings.Contains(out, `"templates"`) || strings.Contains(out, `"contracts"`) != tc.includeSchema) {
				t.Fatalf("unexpected contract projection: %s", out)
			}
		})
	}
}
