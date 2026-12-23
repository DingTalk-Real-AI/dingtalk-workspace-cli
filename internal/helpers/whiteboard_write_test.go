// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0
package helpers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/spf13/cobra"
	"os"
	"path/filepath"
	"testing"
)

func TestCrossPlatformCoverageWhiteboardOPAtomicReceiptTransport(t *testing.T) {
	for _, name := range []string{"unknownStandalone", "committedUnverified", "invalidVerificationKeepsCommit", "unsupportedNoChange", "appliedEmbedded"} {
		for _, shape := range []string{"hsf", "flat", "content"} {
			t.Run(name+"/"+shape, func(t *testing.T) {
				b, err := os.ReadFile("../whiteboard/testdata/solution-91e5cb7-receipts.json")
				if err != nil {
					t.Fatal(err)
				}
				var samples map[string]any
				d := json.NewDecoder(bytes.NewReader(b))
				d.UseNumber()
				if err = d.Decode(&samples); err != nil {
					t.Fatal(err)
				}
				body := samples[name].(map[string]any)
				if shape == "flat" {
					flat := body["result"].(map[string]any)
					for _, k := range []string{"success", "errorCode", "errorMsg"} {
						if v, ok := body[k]; ok {
							flat[k] = v
						}
					}
					body = flat
				}
				if shape == "content" {
					body = map[string]any{"content": body}
				}
				encoded, _ := json.Marshal(body)
				caller := &whiteboardTestCaller{format: "json", response: func(whiteboardTestCall, int) string { return string(encoded) }}
				out := installWhiteboardTestCaller(t, caller)
				path := filepath.Join(t.TempDir(), "source.json")
				mode := "append"
				if name == "unsupportedNoChange" {
					mode = "overwrite"
				}
				source := `{"source":{"schemaVersion":"1.0","catalogVersion":"dml-v1","nodes":[{"id":"client-1","type":"group","x":10}]}}`
				if mode == "overwrite" {
					source = `{"overwrite":true,"source":{"schemaVersion":"1.0","catalogVersion":"dml-v1","nodes":[]}}`
				}
				if err := os.WriteFile(path, []byte(source), 0600); err != nil {
					t.Fatal(err)
				}
				cmd := newWhiteboardCommand()
				args := []string{"update", "--node", "board", "--source", path, "--yes"}
				tool := standaloneWhiteboardUpdateTool
				if name == "appliedEmbedded" {
					args = append(args, "--part-id", "part-a")
					tool = whiteboardUpdateTool
				} else {
					args = append(args, "--expected-revision", "101", "--request-id", "request")
					if mode == "overwrite" {
						args = append(args, "--page-id", "page-a")
					}
				}
				cmd.SetArgs(args)
				err = corecmd.ExecuteForTest(cmd)
				if len(caller.calls) != 1 || caller.calls[0].tool != tool {
					t.Fatal("replayed or rerouted", caller.calls)
				}
				if name == "appliedEmbedded" {
					if err != nil || out.Len() == 0 {
						t.Fatal(err, out.String())
					}
					return
				}
				var failure *apperrors.Error
				if !errors.As(err, &failure) || failure.ExitCode() != 1 || failure.Retryable || out.Len() != 0 {
					t.Fatalf("failure lost: %#v output=%s", err, out)
				}
				receipt := failure.Details["writeReceipt"].(map[string]any)
				if name == "invalidVerificationKeepsCommit" || name == "committedUnverified" {
					if receipt["committedRevision"] != json.Number("103") || receipt["verifiedRevision"] != nil {
						t.Fatal("lost ACK", receipt)
					}
				}
				if shape != "content" && !errors.As(errors.Unwrap(failure), new(*CLIError)) {
					t.Fatal("lost original MCP business error")
				}
			})
		}
	}
}

func TestCrossPlatformCoverageWhiteboardOPWriteErrorAndPreviewBoundaries(t *testing.T) {
	for _, scenario := range []string{"dry-run", "read-tool", "non-json-error", "error-with-ack", "malformed-legacy"} {
		t.Run(scenario, func(t *testing.T) {
			b, err := os.ReadFile("../whiteboard/testdata/solution-91e5cb7-receipts.json")
			if err != nil {
				t.Fatal(err)
			}
			var all map[string]any
			d := json.NewDecoder(bytes.NewReader(b))
			d.UseNumber()
			_ = d.Decode(&all)
			data := all["appliedEmbedded"].(map[string]any)
			encoded, _ := json.Marshal(data)
			caller := &whiteboardTestCaller{format: "json", response: func(whiteboardTestCall, int) string { return string(encoded) }}
			if scenario == "dry-run" {
				caller.dry = true
			}
			if scenario == "non-json-error" || scenario == "error-with-ack" {
				caller.err = func(whiteboardTestCall, int) error {
					message := string(encoded)
					if scenario == "non-json-error" {
						message = "unavailable response"
					}
					return &CLIError{Code: CodeMCPToolError, Message: message}
				}
			}
			if scenario == "malformed-legacy" {
				flat := data["result"].(map[string]any)
				flat["success"] = true
				flat["resultJson"] = "{"
				encoded, _ = json.Marshal(flat)
			}
			installWhiteboardTestCaller(t, caller)
			tool := whiteboardUpdateTool
			if scenario == "read-tool" {
				tool = whiteboardQueryTool
			}
			args := map[string]any{"nodeId": "board", "partId": "part-a", "mode": "append", "nodes": `[{"id":"client-1","type":"group","x":10}]`}
			_, _, err = CallWhiteboardUpdateResult(&cobra.Command{}, tool, args)
			if err == nil {
				t.Fatal("unconfirmed result became success")
			}
			if scenario == "dry-run" || scenario == "read-tool" {
				if len(caller.calls) != 0 || apperrors.ExitCode(err) != 3 {
					t.Fatal("preview reached write", err)
				}
				return
			}
			if len(caller.calls) != 1 {
				t.Fatal("replayed", caller.calls)
			}
			if scenario != "non-json-error" {
				var failure *apperrors.Error
				if !errors.As(err, &failure) || failure.Details["committedRevision"] != json.Number("103") {
					t.Fatal("lost ACK on conflicting error", err)
				}
			}
		})
	}
}

func TestCrossPlatformCoverageWhiteboardOPOptionalNullKeepsLegacyResultJSON(t *testing.T) {
	caller := &whiteboardTestCaller{response: func(whiteboardTestCall, int) string {
		return `{"success":true,"nodeId":"board","partId":"part-a","writeReceipt":null,"resultJson":"{\"mode\":\"append\",\"message\":\"completed\",\"createdNodeIds\":[\"fixed-1\"],\"idMap\":{\"client-1\":\"fixed-1\"},\"deletedNodeCount\":0}"}`
	}}
	installWhiteboardTestCaller(t, caller)
	data, r, err := CallWhiteboardUpdateResult(&cobra.Command{}, whiteboardUpdateTool, map[string]any{"nodeId": "board", "partId": "part-a", "mode": "append", "nodes": `[{"id":"client-1","type":"group","x":10}]`})
	if err != nil || r != nil || data["resultJson"].(map[string]any)["message"] != "completed" || len(caller.calls) != 1 {
		t.Fatalf("legacy nullable DTO changed: %#v %v", data, err)
	}
}

func TestCrossPlatformCoverageWhiteboardGatewayFailureBoundaries(t *testing.T) {
	for _, name := range []string{"legacy-placeholder", "typed-unknown", "unknown-with-recovery-unavailable", "business-error-without-ack"} {
		t.Run(name, func(t *testing.T) {
			args := map[string]any{"nodeId": "board", "partId": "part-a", "mode": "overwrite", "nodes": `[{"id":"client-1"}]`}
			caller := &whiteboardTestCaller{response: func(whiteboardTestCall, int) string {
				return `{"success":true,"nodeId":"board","partId":"part-a","writeReceipt":{"createdNodeIds":null},"resultJson":"{\"pageId\":\"page\",\"mode\":\"overwrite\",\"message\":\"replaced\",\"createdNodeIds\":[\"fixed-1\"],\"idMap\":{\"client-1\":\"fixed-1\"},\"deletedNodeCount\":1}"}`
			}}
			var original error
			hasReceipt := name == "typed-unknown" || name == "unknown-with-recovery-unavailable"
			if hasReceipt {
				options := []apperrors.Option{
					apperrors.WithOperation("whiteboard/" + whiteboardUpdateTool),
					apperrors.WithDetails(map[string]any{"writeReceipt": map[string]any{"receiptVersion": "2.0", "status": "UNKNOWN", "guid": "original-guid"}}),
				}
				if name == "unknown-with-recovery-unavailable" {
					options = append(options, apperrors.WithServerKey(whiteboardServerID), apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: "WHITEBOARD_RECOVERY_UNAVAILABLE"}))
				}
				original = apperrors.NewAPI("original unknown", options...)
			} else if name == "business-error-without-ack" {
				original = &CLIError{Code: CodeMCPToolError, Message: `{}`}
			}
			if original != nil {
				caller.err = func(whiteboardTestCall, int) error { return original }
			}
			installWhiteboardTestCaller(t, caller)
			cmd := &cobra.Command{}
			cmd.SetContext(context.Background())
			data, receipt, err := CallWhiteboardUpdateResult(cmd, whiteboardUpdateTool, args)
			if len(caller.calls) != 1 {
				t.Fatal("write replayed", caller.calls)
			}
			if name == "legacy-placeholder" {
				if err != nil || receipt != nil || data["writeReceipt"] != nil || data["resultJson"].(map[string]any)["mode"] != "overwrite" {
					t.Fatalf("legacy ACK lost or promoted: %#v %#v %v", data, receipt, err)
				}
			} else if err == nil || !errors.Is(err, original) || data != nil {
				t.Fatalf("original failure lost: %#v %#v %v", data, receipt, err)
			} else if hasReceipt && (receipt == nil || receipt.Data["guid"] != "original-guid" || err != original) {
				t.Fatal("unknown evidence lost", receipt)
			}
		})
	}
}
