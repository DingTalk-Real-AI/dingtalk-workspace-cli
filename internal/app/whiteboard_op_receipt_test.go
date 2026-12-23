// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/audit"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/executor"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/safety"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type whiteboardReceiptRunner struct {
	runtime  *runtimeRunner
	endpoint string
}

func (r whiteboardReceiptRunner) Run(ctx context.Context, inv executor.Invocation) (executor.Result, error) {
	return r.runtime.executeInvocation(ctx, r.endpoint, inv)
}

// Uses actual HTTP JSON-RPC, transport number/shape decoding, runtime business
// classification and ToolCaller conversion. Endpoint responses remain synthetic.
func TestCrossPlatformCoverageWhiteboardOPReceiptActualAdapter(t *testing.T) {
	for _, leaf := range []string{"update", "+update"} {
		for _, shape := range []string{"object", "text", "structured"} {
			for _, name := range []string{"unknownStandalone", "committedUnverified", "invalidVerificationKeepsCommit", "unsupportedNoChange", "appliedEmbedded", "javaReceiptDTO", "isErrorApplied", "largeAck", "scanBlocked", "scanReported", "invalidReceiptVersion", "foreignReceiptTarget", "unknownReceiptStatus", "contentUnknown", "resultUnknown", "contentUnknownNoInner", "resultUnknownNoInner"} {
				t.Run(leaf+"/"+shape+"/"+name, func(t *testing.T) {
					b, err := os.ReadFile("../whiteboard/testdata/solution-91e5cb7-receipts.json")
					if err != nil {
						t.Fatal(err)
					}
					var samples map[string]any
					d := json.NewDecoder(bytes.NewReader(b))
					d.UseNumber()
					if err := d.Decode(&samples); err != nil {
						t.Fatal(err)
					}
					sample := name
					unbound := name == "invalidReceiptVersion" || name == "foreignReceiptTarget" || name == "unknownReceiptStatus"
					conflicting := strings.Contains(name, "Unknown")
					if name == "isErrorApplied" || name == "javaReceiptDTO" || name == "scanBlocked" || name == "scanReported" || unbound || conflicting {
						sample = "appliedEmbedded"
					}
					if name == "largeAck" {
						sample = "committedUnverified"
					}
					body := samples[sample].(map[string]any)
					if conflicting {
						fields := maps.Clone(body["result"].(map[string]any)["writeReceipt"].(map[string]any))
						fields["status"], fields["commitState"], fields["submitted"] = "UNKNOWN", "unknown", nil
						fields["committedRevision"], fields["verifiedRevision"] = nil, nil
						if strings.HasSuffix(name, "NoInner") {
							delete(body["result"].(map[string]any), "writeReceipt")
						}
						if strings.HasPrefix(name, "content") {
							body = map[string]any{"success": true, "writeReceipt": fields, "content": body}
						} else {
							body["writeReceipt"] = fields
						}
					}
					if name == "javaReceiptDTO" {
						body["result"].(map[string]any)["writeReceipt"].(map[string]any)["class"] = "com.dingtalk.doc.solution.api.result.mcp.whiteboard.WhiteboardWriteReceipt"
					}
					if unbound {
						fields := body["result"].(map[string]any)["writeReceipt"].(map[string]any)
						fields[map[string]string{"invalidReceiptVersion": "receiptVersion", "foreignReceiptTarget": "nodeId", "unknownReceiptStatus": "status"}[name]] = "unrecognized-or-conflicting"
						fields["committedRevision"] = json.Number("9223372036854775806")
						body["errorCode"] = "ORIGINAL_PROVIDER_CODE"
					}
					if name == "largeAck" {
						body["result"].(map[string]any)["committedRevision"] = json.Number("9223372036854775806")
						body["result"].(map[string]any)["writeReceipt"].(map[string]any)["committedRevision"] = json.Number("9223372036854775806")
					}
					t.Chdir(t.TempDir())
					t.Setenv("DWS_CONFIG_DIR", t.TempDir())
					t.Cleanup(CloseFileLogger)
					source := `{"source":{"schemaVersion":"1.0","catalogVersion":"dml-v1","nodes":[{"id":"client-1","type":"group","x":10}]}}`
					if name == "unsupportedNoChange" {
						source = `{"overwrite":true,"source":{"schemaVersion":"1.0","catalogVersion":"dml-v1","nodes":[]}}`
					}
					args := []string{"whiteboard", leaf, "--node", "board", "--yes", "--format", "json"}
					if leaf == "update" {
						path := filepath.Join(".", "source.json")
						if err := os.WriteFile(path, []byte(source), 0600); err != nil {
							t.Fatal(err)
						}
						args = append(args, "--source", path)
					} else {
						args = append(args, "--source", source)
					}
					embedded := sample == "appliedEmbedded"
					if embedded {
						args = append(args, "--part-id", "part-a")
					} else {
						args = append(args, "--expected-revision", "101", "--request-id", "request", "--page-id", "page-a")
					}
					var calls []map[string]any
					var callsMu sync.Mutex
					server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						var req map[string]any
						if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
							t.Error(err)
							return
						}
						callsMu.Lock()
						calls = append(calls, req)
						callsMu.Unlock()
						params := req["params"].(map[string]any)
						payload := body
						if params["name"] == "read_whiteboard_content" {
							payload = map[string]any{"success": true, "result": map[string]any{"nodeId": "board", "partId": "part-a", "revision": 103, "resultJson": map[string]any{"schemaVersion": "1.0", "catalogVersion": "dml-v1", "pages": []any{map[string]any{"id": "page-a", "nodes": []any{map[string]any{"id": "fixed-1", "type": "group", "x": 10}}}}}, "resultSummary": map[string]any{"nodeCount": 1, "pageCount": 1, "readOnlyNodeCount": 0, "unknownNodeCount": 0, "resultBytes": 1, "resultSha256": "synthetic"}}}
						}
						result := map[string]any{"content": payload, "isError": name == "isErrorApplied"}
						encoded, _ := json.Marshal(payload)
						if shape == "text" {
							result["content"] = []any{map[string]any{"type": "text", "text": string(encoded)}}
						}
						if shape == "structured" {
							delete(result, "content")
							result["structuredContent"] = payload
						}
						w.Header().Set("Content-Type", "application/json")
						_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req["id"], "result": result})
					}))
					defer server.Close()
					testseam.Swap(t, &edition.Get().ClassifyToolResult, func(data map[string]any) error {
						payload := data
						if r, ok := data["result"].(map[string]any); ok {
							payload = r
						}
						if payload["writeReceipt"] != nil {
							t.Fatal("receipt reached generic auth/retry classification")
						}
						return nil
					})
					flags := &GlobalFlags{Token: "synthetic-local-only", Format: "json"}
					runner := whiteboardReceiptRunner{&runtimeRunner{transport: transport.NewClient(server.Client()), globalFlags: flags, auditSink: audit.NopSink{}}, server.URL}
					if name == "scanBlocked" {
						runner.runtime.scanner = coverageScanner{safety.Report{Scanned: true, Findings: []safety.Finding{{}}}}
						runner.runtime.enforceContentScan = true
					}
					if name == "scanReported" {
						runner.runtime.scanner = coverageScanner{safety.Report{Scanned: true}}
						runner.runtime.includeScanReport = true
					}

					testseam.Swap(t, &os.Args, append([]string{"dws"}, args...))
					root := NewRootCommand()
					helpers.InitDepsForTest(t, newToolCallerAdapter(runner, flags))
					var stdout, stderr bytes.Buffer
					root.SetOut(&stdout)
					root.SetErr(&stderr)
					root.SetArgs(args)
					cmd, err := root.ExecuteC()
					callsMu.Lock()
					observedCalls := append([]map[string]any(nil), calls...)
					callsMu.Unlock()
					applied := name == "appliedEmbedded" || name == "javaReceiptDTO" || name == "scanReported"
					wantCalls := 1
					if applied && leaf == "+update" {
						wantCalls = 2
					}
					if len(observedCalls) != wantCalls {
						t.Fatalf("replayed or missing request: %d %v", len(observedCalls), err)
					}
					if applied {
						if err != nil {
							t.Fatal(err, stderr.String())
						}
						if leaf == "+update" {
							last := observedCalls[1]["params"].(map[string]any)["arguments"].(map[string]any)
							if last["revision"] != float64(103) {
								t.Fatal("not exact version", last)
							}
							if name == "javaReceiptDTO" {
								var envelope map[string]any
								if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
									t.Fatal(err)
								}
								publicReceipt := envelope["data"].(map[string]any)["receipt"].(map[string]any)
								if _, exists := publicReceipt["class"]; exists || body["result"].(map[string]any)["writeReceipt"].(map[string]any)["class"] == nil {
									t.Fatal("transport metadata leaked or original evidence lost")
								}
								for _, compact := range []bool{false, true} {
									query := []string{"--cli-path", "whiteboard +update"}
									if compact {
										query = append(query, "--compact")
									}
									leaf := executeShortcutSchemaQuery(t, query...)
									compiler := jsonschema.NewCompiler()
									compiler.DefaultDraft(jsonschema.Draft2020)
									const resource = "https://dws.test/whiteboard-update-result.json"
									if err := compiler.AddResource(resource, leaf["result"].(map[string]any)["data_schema"]); err != nil {
										t.Fatal(err)
									}
									schema, err := compiler.Compile(resource)
									if err != nil {
										t.Fatal(err)
									}
									if err := schema.Validate(envelope["data"]); err != nil {
										t.Fatalf("compact=%t actual CLI output violates Schema: %v", compact, err)
									}
								}
							}
						}
						return
					}
					if err == nil || stdout.Len() != 0 {
						t.Fatalf("ordinary success escaped: %v %s", err, stdout.String())
					}
					info := errorInfoFromExecutionError(err)
					if info.Retryable || info.Details == nil || info.ExitCode != 1 {
						t.Fatalf("lost failure facts: %+v", info)
					}
					if name == "largeAck" && fmt.Sprint(info.Details["committedRevision"]) != "9223372036854775806" {
						t.Fatal("truncated Long ACK", info)
					}
					if unbound {
						saved := info.Details["writeReceipt"].(map[string]any)
						if fmt.Sprint(saved["committedRevision"]) != "9223372036854775806" || saved["guid"] != "guid" || saved["requestId"] != "request" || info.Details["committedRevision"] != nil {
							t.Fatalf("lost or promoted unbound reported ACK: %+v", info)
						}
					}
					if name == "committedUnverified" || name == "invalidVerificationKeepsCommit" || name == "isErrorApplied" || name == "scanBlocked" {
						if fmt.Sprint(info.Details["committedRevision"]) != "103" {
							t.Fatal("lost original ACK", info)
						}
					}
					if code, ok := body["errorCode"].(string); ok && info.UpstreamCode != code {
						t.Fatalf("upstream code lost: %s %+v", code, info)
					}
					code, emitErr := output.EmitResult(cmd, output.Failure(info))
					if emitErr != nil || code != 1 || !strings.Contains(stdout.String(), `"outcome": "failure"`) {
						t.Fatal(code, emitErr, stdout.String())
					}
					if apperrors.ExitCode(err) != 1 {
						t.Fatal(err)
					}
				})
			}
		}
	}
}

func TestCrossPlatformCoverageWhiteboardOPReceiptStdio(t *testing.T) {
	b, err := os.ReadFile("../whiteboard/testdata/solution-91e5cb7-receipts.json")
	if err != nil {
		t.Fatal(err)
	}
	client := transport.NewStdioClient("unused", nil, nil)
	RegisterStdioClient("whiteboard-op-fixture", client)
	t.Cleanup(StopAllStdioClients)
	testseam.Swap(t, &runnerStdioEnsureInitialized, func(*transport.StdioClient, context.Context) error { return nil })
	testseam.Swap(t, &runnerStdioListTools, func(*transport.StdioClient, context.Context) (transport.ToolsListResult, error) {
		return transport.ToolsListResult{Tools: []transport.ToolDescriptor{{Name: "update_whiteboard", InputSchema: map[string]any{"type": "object", "additionalProperties": true}}}}, nil
	})
	for _, name := range []string{"unknownStandalone", "appliedEmbedded", "isErrorApplied", "contentUnknown"} {
		t.Run(name, func(t *testing.T) {
			var all map[string]any
			d := json.NewDecoder(bytes.NewReader(b))
			d.UseNumber()
			_ = d.Decode(&all)
			sample := name
			if name == "isErrorApplied" || name == "contentUnknown" {
				sample = "appliedEmbedded"
			}
			data := all[sample].(map[string]any)
			receipt := data["result"].(map[string]any)["writeReceipt"].(map[string]any)
			receipt["docType"] = "DOC"
			receipt["partId"] = "part-a"
			if name == "contentUnknown" {
				unknown := maps.Clone(receipt)
				unknown["status"], unknown["commitState"] = "UNKNOWN", "unknown"
				unknown["submitted"], unknown["committedRevision"], unknown["verifiedRevision"] = nil, nil, nil
				data = map[string]any{"success": true, "writeReceipt": unknown, "content": data}
			}
			calls := 0
			testseam.Swap(t, &runnerStdioCallTool, func(*transport.StdioClient, context.Context, string, map[string]any) (transport.ToolCallResult, error) {
				calls++
				return transport.ToolCallResult{Content: data, IsError: name == "isErrorApplied"}, nil
			})
			args := map[string]any{"nodeId": "board", "partId": "part-a", "mode": "append", "nodes": `[{"id":"client-1","type":"group","x":10}]`}
			r := &runtimeRunner{}
			result, err := r.executeStdioInvocationAtEndpoint(context.Background(), "stdio://whiteboard-op-fixture", executor.NewHelperInvocation("fixture", "whiteboard", "update_whiteboard", args))
			if calls != 1 {
				t.Fatal("replayed", calls)
			}
			if name == "appliedEmbedded" {
				if err != nil || !result.Invocation.Implemented {
					t.Fatal(err)
				}
				return
			}
			info := errorInfoFromExecutionError(err)
			if err == nil || info.Retryable || info.Details["writeReceipt"] == nil {
				t.Fatal("lost stdio receipt", err)
			}
		})
	}
}
