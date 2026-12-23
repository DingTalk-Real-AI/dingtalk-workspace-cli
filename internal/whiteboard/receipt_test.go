// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0
package whiteboard

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"maps"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestCrossPlatformCoverageWhiteboardOPReceiptWrapperConsistency(t *testing.T) {
	for _, layer := range []string{"outer", "content", "result"} {
		for _, variant := range []string{"same", "null", "missing", "unknown", "empty", "scalar"} {
			t.Run(layer+"/"+variant, func(t *testing.T) {
				content := receiptSamples(t)["appliedEmbedded"].(map[string]any)
				body := content["result"].(map[string]any)
				fields := body["writeReceipt"].(map[string]any)
				content["writeReceipt"] = maps.Clone(fields)
				outer := map[string]any{"success": true, "content": content, "writeReceipt": maps.Clone(fields)}
				target := map[string]map[string]any{"outer": outer, "content": content, "result": body}[layer]
				switch variant {
				case "null":
					target["writeReceipt"] = nil
				case "missing":
					delete(target, "writeReceipt")
				case "unknown":
					unknown := maps.Clone(fields)
					unknown["status"], unknown["commitState"] = "UNKNOWN", "unknown"
					unknown["submitted"], unknown["committedRevision"], unknown["verifiedRevision"] = nil, nil, nil
					target["writeReceipt"] = unknown
				case "empty":
					target["writeReceipt"] = map[string]any{}
				case "scalar":
					target["writeReceipt"] = "UNKNOWN"
				}
				before, _ := json.Marshal(outer)
				r, err := NormalizeWriteReceipt(outer, EmbeddedUpdateTool, receiptRequest(true))
				valid := variant == "same" || (layer != "result" && (variant == "missing" || variant == "null"))
				if r == nil || (err == nil) != valid {
					t.Fatalf("receipt=%+v error=%v valid=%t", r, err, valid)
				}
				after, _ := json.Marshal(outer)
				if !bytes.Equal(before, after) {
					t.Fatal("wrapper evidence mutated")
				}
				if !valid {
					var failure *apperrors.Error
					if !errors.As(err, &failure) || failure.Retryable || failure.ExitCode() != 1 || failure.Details["verified"] != false || failure.Details["committedRevision"] != nil {
						t.Fatalf("conflict promoted or replayable: %+v", err)
					}
				}
			})
		}
	}
}

func TestCrossPlatformCoverageWhiteboardOPReceiptErrorMessageAlias(t *testing.T) {
	for _, wrapped := range []bool{false, true} {
		for _, primary := range []bool{false, true} {
			t.Run(fmt.Sprintf("wrapped=%t/primary=%t", wrapped, primary), func(t *testing.T) {
				data := receiptSamples(t)["unknownStandalone"].(map[string]any)
				delete(data, "errorMsg")
				data["errorMessage"] = "original errorMessage diagnostic"
				want := data["errorMessage"].(string)
				if primary {
					data["errorMsg"] = "primary errorMsg diagnostic"
					want = data["errorMsg"].(string)
				}
				code := data["errorCode"]
				if wrapped {
					data = map[string]any{"content": data}
				}
				_, err := NormalizeWriteReceipt(data, StandaloneUpdateTool, receiptRequest(false))
				var failure *apperrors.Error
				if !errors.As(err, &failure) || !strings.Contains(failure.Error(), want) || failure.ServerDiag.ServerErrorCode != code || failure.Retryable {
					t.Fatalf("lost diagnostic/priority/original code: %+v", err)
				}
			})
		}
	}
}

func receiptSamples(t *testing.T) map[string]any {
	t.Helper()
	b, err := os.ReadFile("testdata/solution-91e5cb7-receipts.json")
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if err = d.Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}
func receiptRequest(embedded bool) map[string]any {
	r := map[string]any{"nodeId": "board", "mode": "append", "nodes": `[{"id":"client-1","type":"group","x":10}]`}
	if embedded {
		r["partId"] = "part-a"
	} else {
		r["requestId"] = "request"
		r["expectedRevision"] = 101
	}
	return r
}

func TestCrossPlatformCoverageWhiteboardOPReceiptJavaClassMetadata(t *testing.T) {
	for _, tc := range []struct {
		name  string
		class any
		valid bool
	}{
		{"receiptDTO", "com.dingtalk.doc.solution.api.result.mcp.whiteboard.WhiteboardWriteReceipt", true},
		{"foreignDTO", "com.example.OtherReceipt", false},
		{"null", nil, false},
		{"number", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := receiptSamples(t)["appliedEmbedded"].(map[string]any)
			fields := data["result"].(map[string]any)["writeReceipt"].(map[string]any)
			fields["class"] = tc.class
			r, err := NormalizeWriteReceipt(data, EmbeddedUpdateTool, receiptRequest(true))
			if (err == nil) != tc.valid || r == nil || r.Committed != 103 {
				t.Fatalf("receipt=%#v error=%v", r, err)
			}
			if tc.valid {
				// The serializer hint never upgrades an invalid terminal state.
				fields["status"] = "VERIFIED"
				if _, err := NormalizeWriteReceipt(data, EmbeddedUpdateTool, receiptRequest(true)); err == nil {
					t.Fatal("Java class promoted internal VERIFIED to APPLIED")
				}
			}
		})
	}
}
func TestCrossPlatformCoverageWhiteboardOPReceiptSyntheticExamples(t *testing.T) {
	for _, name := range []string{"unknownStandalone", "committedUnverified", "appliedEmbedded", "invalidVerificationKeepsCommit", "unsupportedNoChange"} {
		t.Run(name, func(t *testing.T) {
			data := receiptSamples(t)[name].(map[string]any)
			embedded := name == "appliedEmbedded"
			request := receiptRequest(embedded)
			tool := StandaloneUpdateTool
			if embedded {
				tool = EmbeddedUpdateTool
			}
			if name == "unsupportedNoChange" {
				request["mode"] = "overwrite"
			}
			original, _ := json.Marshal(data)
			r, err := NormalizeWriteReceipt(data, tool, request)
			if r == nil || (err == nil) != (name == "appliedEmbedded") {
				t.Fatalf("receipt=%#v error=%v", r, err)
			}
			after, _ := json.Marshal(data)
			if !bytes.Equal(original, after) {
				t.Fatal("mutated supplied receipt")
			}
			if err == nil {
				if r.Committed != 103 {
					t.Fatal(r)
				}
				return
			}
			var failure *apperrors.Error
			if !errors.As(err, &failure) || failure.ExitCode() != 1 || failure.Retryable || !failure.RetryableSet || failure.ServerDiag.ServerErrorCode != data["errorCode"] {
				t.Fatalf("lost error contract: %#v", err)
			}
			saved := failure.Details["writeReceipt"].(map[string]any)
			for _, key := range []string{"createdNodeIds", "idMap", "deletedNodeCount", "verificationEvidence"} {
				if _, exists := saved[key]; exists {
					t.Fatal("non-success retained success proof", saved)
				}
			}
			if name == "invalidVerificationKeepsCommit" || name == "committedUnverified" {
				if saved["committedRevision"] != json.Number("103") || saved["status"] != "COMMITTED_UNVERIFIED" {
					t.Fatal(saved)
				}
			}
		})
	}
}
func TestCrossPlatformCoverageWhiteboardOPReceiptRejectsConflictingEvidence(t *testing.T) {
	for _, change := range []string{"receiptVersion", "status", "retryable", "nodeId", "partId", "docType", "mode", "guid", "previousRevision", "committedRevision", "verifiedRevision", "executionStarted", "submitted", "pageId", "createdNodeIds", "idMap", "deletedNodeCount", "proofRevision", "targetMatches", "createdNodesMatch", "otherTargetsUnchanged", "operationCount", "outerFailure", "count", "duplicateIDs"} {
		t.Run(change, func(t *testing.T) {
			data := receiptSamples(t)["appliedEmbedded"].(map[string]any)
			r := data["result"].(map[string]any)["writeReceipt"].(map[string]any)
			switch change {
			case "guid", "pageId":
				r[change] = ""
			case "proofRevision":
				r["verificationEvidence"].(map[string]any)["revision"] = 104
			case "targetMatches", "createdNodesMatch", "otherTargetsUnchanged":
				r["verificationEvidence"].(map[string]any)[change] = false
			case "operationCount":
				r["generationEvidence"].(map[string]any)["operationCount"] = 0
			case "outerFailure":
				data["success"] = false
			case "count":
				r["createdNodeIds"] = []any{}
			case "duplicateIDs":
				r["createdNodeIds"] = []any{"fixed-1", "fixed-1"}
			case "retryable":
				r[change] = true
			case "committedRevision":
				r[change] = json.Number("9223372036854775807")
				r["verifiedRevision"] = r[change]
			default:
				r[change] = "bad"
			}
			_, err := NormalizeWriteReceipt(data, EmbeddedUpdateTool, receiptRequest(true))
			if err == nil {
				t.Fatal("accepted", change)
			}
			var failure *apperrors.Error
			errors.As(err, &failure)
			if change == "verifiedRevision" || change == "proofRevision" {
				s := failure.Details["writeReceipt"].(map[string]any)
				if s["committedRevision"] != json.Number("103") || s["verifiedRevision"] != nil {
					t.Fatal("lost original ACK", s)
				}
			}
		})
	}
	for _, value := range []any{"invalid", map[string]any{}} {
		if _, err := NormalizeWriteReceipt(map[string]any{"writeReceipt": value}, EmbeddedUpdateTool, nil); err == nil {
			t.Fatal("invalid receipt escaped")
		}
	}
	data := map[string]any{"success": true, "resultJson": map[string]any{"message": "legacy"}}
	r, err := NormalizeWriteReceipt(data, EmbeddedUpdateTool, receiptRequest(true))
	if r != nil || err != nil {
		t.Fatal("legacy changed")
	}
	data["writeReceipt"] = nil
	if r, err := NormalizeWriteReceipt(data, EmbeddedUpdateTool, receiptRequest(true)); r != nil || err != nil {
		t.Fatal("optional Java null was treated as an OP receipt")
	}
}
func TestCrossPlatformCoverageWhiteboardOPReceiptFlatAndWrappedPayloads(t *testing.T) {
	data := receiptSamples(t)["appliedEmbedded"].(map[string]any)
	flat := ServicePayload(data)
	for _, body := range []map[string]any{data, flat, {"content": data}} {
		r, err := NormalizeWriteReceipt(body, EmbeddedUpdateTool, receiptRequest(true))
		if err != nil || r.Committed != 103 {
			t.Fatal(err)
		}
	}
	data["writeReceipt"] = map[string]any{"receiptVersion": "99"}
	if _, err := NormalizeWriteReceipt(data, EmbeddedUpdateTool, receiptRequest(true)); err == nil {
		t.Fatal("ambiguous receipt escaped")
	}
	if !reflect.DeepEqual(ServicePayload(map[string]any{"result": map[string]any{"success": true}, "success": false})["success"], false) {
		t.Fatal("inner status replaced outer status")
	}
}

func TestCrossPlatformCoverageWhiteboardOPReceiptNumericAndUnsubmittedBoundaries(t *testing.T) {
	for _, number := range []any{int64(103), float64(103)} {
		data := receiptSamples(t)["appliedEmbedded"].(map[string]any)
		r := data["result"].(map[string]any)["writeReceipt"].(map[string]any)
		r["committedRevision"], r["verifiedRevision"] = number, number
		r["verificationEvidence"].(map[string]any)["revision"] = number
		if _, err := NormalizeWriteReceipt(data, EmbeddedUpdateTool, receiptRequest(true)); err != nil {
			t.Fatal(err)
		}
	}
	for _, number := range []any{json.Number("-1"), json.Number("9223372036854775808"), json.Number("1.5"), float64(-1), float64(1.5), float64(9007199254740992), true, nil} {
		data := receiptSamples(t)["appliedEmbedded"].(map[string]any)
		data["result"].(map[string]any)["writeReceipt"].(map[string]any)["committedRevision"] = number
		if _, err := NormalizeWriteReceipt(data, EmbeddedUpdateTool, receiptRequest(true)); err == nil {
			t.Fatal("invalid Long evidence", number)
		}
	}
	data := receiptSamples(t)["unsupportedNoChange"].(map[string]any)
	data["success"] = true
	request := receiptRequest(false)
	request["mode"] = "overwrite"
	if _, err := NormalizeWriteReceipt(data, StandaloneUpdateTool, request); err == nil {
		t.Fatal("NO_CHANGE compatibility was assumed")
	}
	r := data["result"].(map[string]any)["writeReceipt"].(map[string]any)
	r["status"] = "REJECTED"
	delete(r, "verifiedRevision")
	if _, err := NormalizeWriteReceipt(data, StandaloneUpdateTool, request); err == nil {
		t.Fatal("REJECTED became success")
	}
}

func TestCrossPlatformCoverageWhiteboardOPReceiptMappingAndUnknownFields(t *testing.T) {
	for _, scenario := range []string{"duplicate-created", "wrong-map", "malformed-request", "overwrite-count", "extra-preview-field"} {
		t.Run(scenario, func(t *testing.T) {
			data := receiptSamples(t)["appliedEmbedded"].(map[string]any)
			r := data["result"].(map[string]any)["writeReceipt"].(map[string]any)
			request := receiptRequest(true)
			switch scenario {
			case "duplicate-created":
				request["nodes"] = `[{"id":"client-1"},{"id":"client-2"}]`
				r["createdNodeIds"] = []any{"fixed-1", "fixed-1"}
				r["idMap"] = map[string]any{"client-1": "fixed-1", "client-2": "fixed-1"}
			case "wrong-map":
				r["idMap"] = map[string]any{"client-1": "wrong"}
			case "malformed-request":
				request["nodes"] = "{"
			case "overwrite-count":
				request["mode"] = "overwrite"
				r["mode"] = "overwrite"
				r["verificationEvidence"].(map[string]any)["inputNodeCount"] = 1
				r["verificationEvidence"].(map[string]any)["targetNodeCount"] = 2
			case "extra-preview-field":
				r["dryRun"] = true
			}
			request["unrelatedPrivateField"] = "synthetic-private"
			_, err := NormalizeWriteReceipt(data, EmbeddedUpdateTool, request)
			var e *apperrors.Error
			if !errors.As(err, &e) || e.Details["unrelatedPrivateField"] != nil || e.Details["nodes"] != nil || e.Details["committedRevision"] != json.Number("103") {
				t.Fatalf("invalid evidence leaked or lost ACK: %#v", e)
			}
		})
	}
}

func TestCrossPlatformCoverageWhiteboardOPReceiptRequestAndEnvelopeConflicts(t *testing.T) {
	for _, scenario := range []string{"standalone-doc-type", "outer-target", "requested-page", "requested-base", "outer-version", "append-deleted", "outer-code", "outer-message"} {
		t.Run(scenario, func(t *testing.T) {
			data := receiptSamples(t)["appliedEmbedded"].(map[string]any)
			body := data["result"].(map[string]any)
			r := body["writeReceipt"].(map[string]any)
			request := receiptRequest(true)
			tool := EmbeddedUpdateTool
			switch scenario {
			case "standalone-doc-type":
				tool = StandaloneUpdateTool
				request = receiptRequest(false)
			case "outer-target":
				body["nodeId"] = "other"
			case "requested-page":
				request["pageId"] = "other"
			case "requested-base":
				request["expectedRevision"] = 100
			case "outer-version":
				body["committedRevision"] = 104
			case "append-deleted":
				r["deletedNodeCount"] = 1
			case "outer-code":
				data["errorCode"] = "CHECKPOINT_INVALID"
			case "outer-message":
				data["errorMsg"] = "conflicting failure"
			}
			_, err := NormalizeWriteReceipt(data, tool, request)
			var e *apperrors.Error
			if !errors.As(err, &e) || e.Reason != "whiteboard_receipt_invalid" || e.Retryable {
				t.Fatalf("conflict escaped: %s %#v", scenario, e)
			}
			if scenario == "outer-version" && e.Details["committedRevision"] != json.Number("103") {
				t.Fatal("outer version replaced ACK", e.Details)
			}
		})
	}
}

func TestCrossPlatformCoverageWhiteboardOPReceiptCannotInheritInnerSuccess(t *testing.T) {
	for _, kind := range []string{"missing-outer-status", "conflicting-content-status"} {
		t.Run(kind, func(t *testing.T) {
			data := receiptSamples(t)["appliedEmbedded"].(map[string]any)
			if kind == "missing-outer-status" {
				data["result"].(map[string]any)["success"] = true
				delete(data, "success")
			} else {
				data = map[string]any{"success": false, "errorCode": "CHECKPOINT_INVALID", "content": data}
			}
			_, err := NormalizeWriteReceipt(data, EmbeddedUpdateTool, receiptRequest(true))
			var e *apperrors.Error
			if !errors.As(err, &e) || e.Details["committedRevision"] != json.Number("103") || e.Retryable {
				t.Fatal("inner status replaced outer status or lost ACK", err)
			}
		})
	}
}

func TestCrossPlatformCoverageWhiteboardOPReceiptInvalidIdentityRetainsReportedLong(t *testing.T) {
	for _, field := range []string{"receiptVersion", "status", "nodeId", "partId", "mode", "previousRevision"} {
		t.Run(field, func(t *testing.T) {
			data := receiptSamples(t)["appliedEmbedded"].(map[string]any)
			data["errorCode"] = "ORIGINAL_PROVIDER_CODE"
			fields := data["result"].(map[string]any)["writeReceipt"].(map[string]any)
			fields[field] = "unrecognized-or-conflicting"
			fields["committedRevision"] = json.Number("9223372036854775806")
			_, err := NormalizeWriteReceipt(data, EmbeddedUpdateTool, receiptRequest(true))
			var failure *apperrors.Error
			if !errors.As(err, &failure) || failure.Retryable || failure.ServerDiag.ServerErrorCode != "ORIGINAL_PROVIDER_CODE" {
				t.Fatalf("lost provider failure: %#v", err)
			}
			saved := failure.Details["writeReceipt"].(map[string]any)
			if saved["committedRevision"] != fields["committedRevision"] || saved["guid"] != "guid" || saved["requestId"] != "request" {
				t.Fatalf("lost raw reconciliation evidence: %#v", saved)
			}
			if saved["submitted"] != nil || saved["verifiedRevision"] != nil || saved["createdNodeIds"] != nil || failure.Details["committedRevision"] != nil {
				t.Fatalf("unbound reported revision became confirmed ACK: %#v", failure.Details)
			}
		})
	}
}
