// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0
package whiteboard

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"os"
	"strings"
	"testing"
)

func opFixture(t *testing.T, name string) map[string]any {
	t.Helper()
	b, err := os.ReadFile("../../whiteboard/testdata/solution-91e5cb7-receipts.json")
	if err != nil {
		t.Fatal(err)
	}
	var all map[string]any
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if err := d.Decode(&all); err != nil {
		t.Fatal(err)
	}
	return all[name].(map[string]any)
}
func TestCrossPlatformCoverageWhiteboardOPUpdateExactRead(t *testing.T) {
	for _, embedded := range []bool{true, false} {
		for _, mode := range []string{"append", "overwrite", "clear"} {
			for _, failure := range []string{"", "wrong-version", "missing-version", "wrong-page", "wrong-property", "wrong-node", "missing-history"} {
				t.Run(strings.Join([]string{map[bool]string{true: "DOC", false: "DRAW"}[embedded], mode, failure}, "/"), func(t *testing.T) {
					data := opFixture(t, "appliedEmbedded")
					body := data["result"].(map[string]any)
					receipt := body["writeReceipt"].(map[string]any)
					args := []string{"--node", "board", "--yes"}
					tool, query := toolUpdate, toolQuery
					if embedded {
						args = append(args, "--part-id", "part-a")
					} else {
						tool, query = toolUpdateStandalone, toolQueryStandalone
						args = append(args, "--expected-revision", "101", "--request-id", "request", "--page-id", "page-a")
						delete(receipt, "partId")
						delete(body, "partId")
						receipt["docType"] = "DRAW"
					}
					nodes := `[{"id":"client-1","type":"group","x":10}]`
					actual := `[{"id":"fixed-1","type":"group","x":10}]`
					overwrite := mode != "append"
					if overwrite {
						receipt["mode"] = "overwrite"
						receipt["verificationEvidence"].(map[string]any)["inputNodeCount"] = 1
						receipt["verificationEvidence"].(map[string]any)["targetNodeCount"] = 1
					}
					if mode == "clear" {
						nodes = "[]"
						actual = "[]"
						receipt["createdNodeIds"] = []any{}
						receipt["idMap"] = map[string]any{}
						receipt["deletedNodeCount"] = 1
						receipt["verificationEvidence"].(map[string]any)["inputNodeCount"] = 0
						receipt["verificationEvidence"].(map[string]any)["targetNodeCount"] = 0
					}
					if failure == "wrong-property" {
						if mode == "clear" {
							actual = `[{"id":"extra","type":"group"}]`
						} else {
							actual = `[{"id":"fixed-1","type":"group","x":11}]`
						}
					}
					source := `{"overwrite":` + map[bool]string{true: "true", false: "false"}[overwrite] + `,"source":{"schemaVersion":"1.0","catalogVersion":"dml-v1","nodes":` + nodes + `}}`
					args = append(args, "--source", source)
					var read map[string]any
					raw := validWhiteboardQueryResponse(actual)
					if !embedded {
						raw = validStandaloneWhiteboardQueryResponse("board", "page", 103, actual)
					}
					if err := json.Unmarshal([]byte(strings.ReplaceAll(raw, "page-1", "page-a")), &read); err != nil {
						t.Fatal(err)
					}
					read["nodeId"], read["revision"] = "board", 103
					if embedded {
						read["partId"] = "part-a"
					}
					switch failure {
					case "wrong-version":
						read["revision"] = 104
					case "missing-version":
						delete(read, "revision")
					case "wrong-page":
						read["resultJson"] = strings.ReplaceAll(read["resultJson"].(string), "page-a", "other")
					case "wrong-node":
						read["nodeId"] = "other"
					case "missing-history":
						read = map[string]any{"success": false, "errorCode": "CHECKPOINT_INVALID", "errorMsg": "history missing"}
					}
					writeJSON, _ := json.Marshal(data)
					readJSON, _ := json.Marshal(map[string]any{"success": read["success"], "result": read})
					caller := &whiteboardCoverageCaller{responses: map[string][]string{tool: {string(writeJSON)}, query: {string(readJSON)}}}
					stdout, err := runWhiteboardCoverageOutput(t, Update, caller, "", args...)
					if len(caller.calls) != 2 || caller.calls[0].tool != tool || caller.calls[1].tool != query || caller.calls[1].args["revision"] != int64(103) {
						t.Fatalf("not one exact read/no replay: %#v %v", caller.calls, err)
					}
					if failure == "" {
						if err != nil {
							t.Fatal(err)
						}
						var result struct {
							Data map[string]any `json:"data"`
						}
						if json.Unmarshal(stdout, &result) != nil || result.Data["verifiedRevision"] != float64(103) || result.Data["verified"] != true {
							t.Fatalf("lost precise proof: %s", stdout)
						}
						return
					}
					var e *apperrors.Error
					if !errors.As(err, &e) || e.Retryable || e.Details["committedRevision"] != json.Number("103") {
						t.Fatalf("lost original ACK: %#v %v", e, err)
					}
					summary := e.Details["writeReceipt"].(map[string]any)
					if summary["status"] != "COMMITTED_UNVERIFIED" || summary["verifiedRevision"] != nil || summary["createdNodeIds"] != nil {
						t.Fatal("false success proof", summary)
					}
				})
			}
		}
	}
}
func TestCrossPlatformCoverageWhiteboardOPOverwriteCountsOnlyReceiptPage(t *testing.T) {
	for _, clear := range []bool{false, true} {
		for _, extraOnTarget := range []bool{false, true} {
			t.Run(fmt.Sprintf("clear=%t/extraOnTarget=%t", clear, extraOnTarget), func(t *testing.T) {
				data := opFixture(t, "appliedEmbedded")
				receipt := data["result"].(map[string]any)["writeReceipt"].(map[string]any)
				receipt["mode"] = "overwrite"
				nodes, actual := `[{"id":"client-1","type":"group","x":10}]`, `[{"id":"fixed-1","type":"group","x":10}]`
				count := 1
				if clear {
					nodes, actual, count = "[]", "[]", 0
					receipt["createdNodeIds"], receipt["idMap"] = []any{}, map[string]any{}
				}
				receipt["deletedNodeCount"] = 1
				proof := receipt["verificationEvidence"].(map[string]any)
				proof["inputNodeCount"], proof["targetNodeCount"] = count, count
				var read map[string]any
				if err := json.Unmarshal([]byte(validWhiteboardQueryResponse(actual)), &read); err != nil {
					t.Fatal(err)
				}
				read["nodeId"], read["partId"], read["revision"] = "board", "part-a", 103
				var model map[string]any
				if err := json.Unmarshal([]byte(read["resultJson"].(string)), &model); err != nil {
					t.Fatal(err)
				}
				pages := model["pages"].([]any)
				target := pages[0].(map[string]any)
				target["id"] = "page-a"
				other := map[string]any{"id": "untouched-page", "nodes": []any{map[string]any{"id": "existing", "type": "group"}}}
				if extraOnTarget {
					target["nodes"] = append(target["nodes"].([]any), other["nodes"].([]any)...)
					other["nodes"] = []any{}
				}
				model["pages"] = append([]any{other}, pages...)
				encoded, _ := json.Marshal(model)
				read["resultJson"] = string(encoded)
				summary := read["resultSummary"].(map[string]any)
				summary["nodeCount"], summary["pageCount"] = count+1, 2
				writeJSON, _ := json.Marshal(data)
				readJSON, _ := json.Marshal(read)
				caller := &whiteboardCoverageCaller{responses: map[string][]string{toolUpdate: {string(writeJSON)}, toolQuery: {string(readJSON)}}}
				source := `{"overwrite":true,"source":{"schemaVersion":"1.0","catalogVersion":"dml-v1","nodes":` + nodes + `}}`
				_, err := runWhiteboardCoverageOutput(t, Update, caller, "", "--node", "board", "--part-id", "part-a", "--source", source, "--yes")
				if len(caller.calls) != 2 || caller.calls[1].args["revision"] != int64(103) {
					t.Fatalf("not one exact read: %#v %v", caller.calls, err)
				}
				if !extraOnTarget && err != nil {
					t.Fatalf("untouched page caused false overwrite failure: %v", err)
				}
				if extraOnTarget {
					var failure *apperrors.Error
					if !errors.As(err, &failure) || failure.Details["committedRevision"] != json.Number("103") || failure.Retryable {
						t.Fatalf("target count escaped or lost ACK: %v", err)
					}
				}
			})
		}
	}
}

func TestCrossPlatformCoverageWhiteboardOPUpdateNonSuccessNeverReadsOrReplays(t *testing.T) {
	for _, name := range []string{"unknownStandalone", "committedUnverified", "invalidVerificationKeepsCommit", "unsupportedNoChange"} {
		t.Run(name, func(t *testing.T) {
			data := opFixture(t, name)
			encoded, _ := json.Marshal(data)
			source := `{"source":{"schemaVersion":"1.0","catalogVersion":"dml-v1","nodes":[{"id":"client-1","type":"group","x":10}]}}`
			if name == "unsupportedNoChange" {
				source = `{"overwrite":true,"source":{"schemaVersion":"1.0","catalogVersion":"dml-v1","nodes":[]}}`
			}
			caller := &whiteboardCoverageCaller{responses: map[string][]string{toolUpdateStandalone: {string(encoded)}}}
			err := runWhiteboardCoverage(t, Update, caller, "", "--node", "board", "--expected-revision", "101", "--request-id", "request", "--page-id", "page-a", "--source", source, "--yes")
			if err == nil || len(caller.calls) != 1 {
				t.Fatalf("non-success read/replayed: %v %#v", err, caller.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageWhiteboardOPImageCommitRecovery(t *testing.T) {
	for _, name := range []string{"unknownStandalone", "committedUnverified", "appliedEmbedded", "readback-failure", "persist-failure", "unverified-persist-failure"} {
		t.Run(name, func(t *testing.T) {
			sample := name
			if name == "readback-failure" || name == "persist-failure" {
				sample = "appliedEmbedded"
			}
			if name == "unverified-persist-failure" {
				sample = "committedUnverified"
			}
			data := opFixture(t, sample)
			body := data["result"].(map[string]any)
			receipt := body["writeReceipt"].(map[string]any)
			receipt["docType"] = "DOC"
			receipt["partId"] = "part-a"
			body["partId"] = "part-a"
			encoded, _ := json.Marshal(data)
			var read map[string]any
			if err := json.Unmarshal([]byte(strings.ReplaceAll(validWhiteboardQueryResponse(`[{"id":"fixed-1","type":"group","x":10}]`), "page-1", "page-a")), &read); err != nil {
				t.Fatal(err)
			}
			read["nodeId"], read["partId"], read["revision"] = "board", "part-a", 103
			if name == "readback-failure" {
				read["revision"] = 104
			}
			readJSON, _ := json.Marshal(read)
			caller := &whiteboardCoverageCaller{responses: map[string][]string{toolUpdate: {string(encoded)}, toolQuery: {string(readJSON)}}}
			rt := directWhiteboardRuntime(t, InsertImage, caller, "--node", "board", "--part-id", "part-a")
			parsed, err := parseWhiteboardSource(`{"source":{"schemaVersion":"1.0","catalogVersion":"dml-v1","nodes":[{"id":"client-1","type":"group","x":10}]}}`)
			if err != nil {
				t.Fatal(err)
			}
			call, err := whiteboardUpdateCall(rt, parsed)
			if err != nil {
				t.Fatal(err)
			}
			file := t.TempDir() + "/resource.json"
			if err := os.WriteFile(file, []byte(`{"uploaded":true,"committed":false,"verified":false}`), 0600); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(name, "persist-failure") {
				if err := os.Remove(file); err != nil {
					t.Fatal(err)
				}
			}
			err = commitInsertedImage(rt, nil, parsed, call, "resource", file, map[string]any{})
			if name == "appliedEmbedded" {
				if err != nil {
					t.Fatal(err)
				}
			} else {
				var e *apperrors.Error
				if !errors.As(err, &e) || e.Retryable || e.Details["uploaded"] != true || e.Details["receiptFile"] != file {
					t.Fatal("lost resource recovery", err)
				}
			}
			writes := 0
			for _, c := range caller.calls {
				if c.tool == toolUpdate {
					writes++
				}
				if c.tool != "update_whiteboard" && c.tool != "read_whiteboard_content" {
					t.Fatal("unexpected upload/replay", c)
				}
			}
			if writes != 1 {
				t.Fatal("replayed", caller.calls)
			}
			if !strings.Contains(name, "persist-failure") {
				b, _ := os.ReadFile(file)
				var saved map[string]any
				_ = json.Unmarshal(b, &saved)
				committed := name != "unknownStandalone"
				if saved["committed"] != committed || saved["verified"] != (name == "appliedEmbedded") {
					t.Fatalf("wrong resource state: %s", b)
				}
			}
		})
	}
}

func TestCrossPlatformCoverageWhiteboardOPNodeMustRemainOnReceiptPage(t *testing.T) {
	data := opFixture(t, "appliedEmbedded")
	encoded, _ := json.Marshal(data)
	var read map[string]any
	_ = json.Unmarshal([]byte(validWhiteboardQueryResponse(`[]`)), &read)
	read["nodeId"], read["partId"], read["revision"] = "board", "part-a", 103
	read["resultJson"] = map[string]any{"schemaVersion": "1.0", "catalogVersion": "dml-v1", "pages": []any{map[string]any{"id": "page-a", "nodes": []any{}}, map[string]any{"id": "other-page", "nodes": []any{map[string]any{"id": "fixed-1", "type": "group", "x": 10}}}}}
	summary := read["resultSummary"].(map[string]any)
	summary["nodeCount"], summary["pageCount"] = 1, 2
	readJSON, _ := json.Marshal(read)
	caller := &whiteboardCoverageCaller{responses: map[string][]string{toolUpdate: {string(encoded)}, toolQuery: {string(readJSON)}}}
	err := runWhiteboardCoverage(t, Update, caller, "", "--node", "board", "--part-id", "part-a", "--source", `{"source":{"schemaVersion":"1.0","catalogVersion":"dml-v1","nodes":[{"id":"client-1","type":"group","x":10}]}}`, "--yes")
	var failure *apperrors.Error
	if !errors.As(err, &failure) || failure.Reason != "readback_page_mismatch" || failure.Details["committedRevision"] != json.Number("103") || len(caller.calls) != 2 {
		t.Fatal("node on another page verified or replayed", err)
	}
}
