package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
)

const contextTestDocumentLink = "https://alidocs.dingtalk.com/i/nodes/docfixture123456789"

type contextDocumentReplyCaller struct {
	contextDocumentTestCaller
	reply *edition.ToolResult
	err   error
}

func (c contextDocumentReplyCaller) CallTool(_ context.Context, product, tool string, args map[string]any) (*edition.ToolResult, error) {
	if product != docProductID || tool != docGetDocumentInfoTool || args["nodeId"] != "docfixture123456789" {
		return nil, fmt.Errorf("unexpected document lookup: %s %s %v", product, tool, args)
	}
	return c.reply, c.err
}

func TestCrossPlatformCoverageContextDocumentLookupChecksTypeAndAccess(t *testing.T) {
	valid := `{"nodeId":"docfixture123456789","nodeType":"file","extension":"adoc","contentType":"ALIDOC"}`
	for _, tc := range []struct{ name, payload, reason string }{
		{"result wrapper", `{"result":` + valid + `}`, ""},
		{"data wrapper", `{"data":` + valid + `}`, ""},
		{"missing content", "", "context_document_info_missing"},
		{"malformed content", `{`, "context_document_info_invalid"},
		{"access denied", `{"success":false}`, "context_document_info_failed"},
		{"wrong document", strings.Replace(valid, "ALIDOC", "SHEET", 1), "context_document_type_unsupported"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := contextDocumentReplyCaller{}
			if tc.payload != "" {
				caller.reply = &edition.ToolResult{Content: []edition.ContentBlock{{Type: "image"}, {Type: "text", Text: tc.payload}}}
			}
			rows, err := (&contextRuntime{caller: caller}).documentSources(t.Context(), []string{contextTestDocumentLink})
			if tc.reason != "" {
				requireContextReason(t, err, tc.reason)
				return
			}
			if err != nil || len(rows) != 1 {
				t.Fatalf("verified document rejected: %v %v", rows, err)
			}
			row := rows[0].(map[string]any)
			if row["clientItemId"] != "doc-1" || row["source"].(map[string]any)["externalSourceId"] != "docfixture123456789" {
				t.Fatalf("wrong source reference: %v", row)
			}
		})
	}
	readErr := errors.New("document service unavailable")
	if _, err := (&contextRuntime{caller: contextDocumentReplyCaller{err: readErr}}).documentSources(t.Context(), []string{contextTestDocumentLink}); !errors.Is(err, readErr) {
		t.Fatal(err)
	}
	runtime := &contextRuntime{caller: contextDocumentTestCaller{}}
	if _, err := runtime.documentSources(t.Context(), nil); err == nil {
		t.Fatal("empty source list accepted")
	}
	for _, tc := range []struct {
		links  []string
		reason string
	}{
		{[]string{"https://example.invalid/not-a-document"}, "context_document_url_unsupported"},
		{[]string{contextTestDocumentLink, contextTestDocumentLink}, "context_duplicate_source"},
	} {
		_, err := runtime.documentSources(t.Context(), tc.links)
		requireContextReason(t, err, tc.reason)
	}
}

func TestCrossPlatformCoverageContextDocumentSourceAddReceipts(t *testing.T) {
	added := map[string]any{"clientItemId": "doc-1", "status": "ADDED", "sourceScopeId": "scope-a"}
	denied := map[string]any{"clientItemId": "doc-2", "status": "REJECTED", "errorCode": "SOURCE_FORBIDDEN"}
	for _, tc := range []struct {
		name, status, outcome, reason string
		rows                          []any
	}{
		{"mixed", "PENDING", "partial_failure", "", []any{added, denied}},
		{"all rejected", "PENDING", "failure", "context_source_not_accepted", []any{map[string]any{"clientItemId": "doc-1", "status": "REJECTED", "errorCode": "SOURCE_FORBIDDEN"}}},
		{"no aggregate status", "", "failure", "context_output_contract_missing", []any{added}},
		{"malformed receipt", "PENDING", "failure", "context_output_contract_missing", []any{true}},
		{"unknown receipt ID", "PENDING", "failure", "context_output_contract_missing", []any{denied}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			runtime := contextStubSession(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
				calls = append(calls, tool)
				switch tool {
				case contextSourceGetTool:
					return contextTestResult(t, map[string]any{"generation": 4, "hasMore": false}), nil
				case contextSourceAddTool:
					if args["contextSetId"] != "set-a" || args["expectedGeneration"] != 4 || len(args["sources"].([]any)) != len(tc.rows) || !strings.HasPrefix(stringMapValue(args, "idempotencyKey"), "dws-context-add-") {
						t.Fatalf("wrong document add request: %v", args)
					}
					return contextTestResult(t, map[string]any{"status": tc.status, "results": tc.rows}), nil
				default:
					t.Fatalf("unexpected tool %q", tool)
					return transport.ToolCallResult{}, nil
				}
			})
			runtime.caller = contextDocumentTestCaller{}
			args := []string{"add-resource", "--context-set", "set-a", "--source", contextTestDocumentLink, "--yes"}
			if len(tc.rows) == 2 {
				args = append(args, "--source", contextTestDocumentLink+"-2")
			}
			got, _ := contextGuidanceRunRoot(t, runtime, args...)
			if got["outcome"] != tc.outcome || strings.Join(calls, ",") != contextSourceGetTool+","+contextSourceAddTool {
				t.Fatalf("wrong source outcome or call sequence: %v %v", got, calls)
			}
			if tc.reason != "" && got["error"].(map[string]any)["subtype"] != tc.reason {
				t.Fatalf("expected %s, got %v", tc.reason, got)
			}
			if tc.outcome == "partial_failure" {
				data := got["data"].(map[string]any)
				if data["succeeded"].([]any)[0].(map[string]any)["id"] != "doc-1" || data["failed"].([]any)[0].(map[string]any)["id"] != "doc-2" {
					t.Fatalf("receipt channels lost: %v", data)
				}
			}
		})
	}
}

func TestCrossPlatformCoverageContextSourceReadPartialAndFailure(t *testing.T) {
	for _, args := range [][]string{{"source", "ls"}, {"source", "status"}, {"source", "status", "--wait"}} {
		for _, afterFirst := range []bool{false, true} {
			t.Run(fmt.Sprint(args, afterFirst), func(t *testing.T) {
				calls := 0
				runtime := contextStubSession(t, func(tool string, input map[string]any) (transport.ToolCallResult, error) {
					calls++
					wantTool := contextSourceStatusTool
					if args[1] == "ls" {
						wantTool = contextPersonalSourceGetTool
					}
					if tool != wantTool || input["contextSetId"] != "set-a" {
						t.Fatalf("wrong source request: %s %v", tool, input)
					}
					if calls == 1 && afterFirst {
						return contextTestResult(t, map[string]any{"contextSetId": "set-a", "status": "PENDING", "sources": []any{},
							"sourceHasMore": true, "sourceNextCursor": "next", "hasMore": true, "nextCursor": "next"}), nil
					}
					if afterFirst && input["cursor"] != "next" {
						t.Fatalf("continuation lost cursor: %v", input)
					}
					return transport.ToolCallResult{}, errors.New("fixture unavailable")
				})
				outcome, count := "failure", 1
				if afterFirst {
					outcome, count = "partial_failure", 2
				}
				got, _ := contextGuidanceRunRoot(t, runtime, append(args, "--context-set", "set-a")...)
				if got["outcome"] != outcome || calls != count {
					t.Fatalf("want %s in %d calls, got %v in %d", outcome, count, got, calls)
				}
			})
		}
	}
}

func TestCrossPlatformCoverageContextSourcePagingSafety(t *testing.T) {
	for _, tc := range []struct {
		name, tool, reason string
		page               func(int) map[string]any
		wantCalls          int
	}{
		{"invalid hasMore", contextSourceStatusTool, "context_output_contract_missing", func(int) map[string]any { return map[string]any{"hasMore": "yes"} }, 1},
		{"looping cursor", contextSourceStatusTool, "context_invalid_cursor", func(int) map[string]any { return map[string]any{"hasMore": true, "nextCursor": "same"} }, 2},
		{"page cap", contextSourceStatusTool, "context_page_limit", func(n int) map[string]any { return map[string]any{"hasMore": true, "nextCursor": fmt.Sprint(n)} }, contextMaxPages},
		{"wrong space", contextPersonalSourceGetTool, "context_output_contract_missing", func(int) map[string]any {
			return map[string]any{"contextSetId": "other", "sources": []any{}, "sourceHasMore": false}
		}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			runtime := contextStubSession(t, func(string, map[string]any) (transport.ToolCallResult, error) {
				calls++
				return contextTestResult(t, tc.page(calls)), nil
			})
			_, complete, err := runtime.sourcePages(t.Context(), tc.tool, "set-a", nil)
			requireContextReason(t, err, tc.reason)
			if complete || calls != tc.wantCalls {
				t.Fatalf("paging safety: complete=%t, calls=%d", complete, calls)
			}
		})
	}
	for _, tc := range []struct {
		id, reason string
		filter     []string
	}{
		{"a,b", "context_invalid_scope", nil},
		{"set-a", "context_source_id_limit", make([]string, 101)},
	} {
		_, _, err := (&contextRuntime{}).sourcePages(t.Context(), contextSourceStatusTool, tc.id, tc.filter)
		requireContextReason(t, err, tc.reason)
	}
}

func TestCrossPlatformCoverageContextSourceStatusRejectsUnconfirmedBuild(t *testing.T) {
	for _, pages := range [][]map[string]any{
		nil,
		{{"sources": []any{}}},
		{{"status": "READY", "sources": []any{}}, {"status": "PENDING"}},
		{{"status": "READY"}},
		{{"status": "READY", "sources": []any{true}}},
	} {
		_, err := contextSourceBuildState(pages, nil)
		requireContextReason(t, err, "context_output_contract_missing")
	}
	for _, tc := range []struct {
		fields map[string]any
		want   string
	}{
		{map[string]any{"progressSteps": []any{true}}, "PENDING"},
		{map[string]any{"progressSteps": []any{map[string]any{"stage": "SOURCE_SET", "status": "FAILED"}}}, "FAILED"},
		{map[string]any{"progressSteps": []any{map[string]any{"stage": "SOURCE_SET"}, map[string]any{"stage": "SOURCE_SET"}}}, "PENDING"},
		{map[string]any{"failedArtifactCount": 1}, "FAILED"},
	} {
		got, err := contextSourceBuildState([]map[string]any{{"status": "READY", "sources": []any{tc.fields}}}, nil)
		if err != nil || got != tc.want {
			t.Fatalf("expected %s, got %s %v", tc.want, got, err)
		}
	}
	if _, err := contextPagesGeneration(nil); err == nil {
		t.Fatal("missing generation accepted")
	}
	_, err := contextPagesGeneration([]map[string]any{{"generation": 1}, {"generation": 2}})
	requireContextReason(t, err, "context_generation_changed")
	if contextSourceGenerationAdvanced(nil, []string{"one", "two"}, 1) {
		t.Fatal("aggregate result inferred an individual generation")
	}
	if got := contextStatusNextCommand("set with spaces", nil); got != "dws ec item status --context-set <空间ID> --scope space" {
		t.Fatal(got)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	runtime := contextStubSession(t, func(string, map[string]any) (transport.ToolCallResult, error) {
		cancel()
		return contextTestResult(t, map[string]any{"status": "PENDING", "sources": []any{}, "hasMore": false}), nil
	})
	if _, err := runtime.waitSourceStatusAfter(ctx, "set-a", nil, time.Second, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestCrossPlatformCoverageContextSourcePreflightAndAddFailClosed(t *testing.T) {
	const dataset = "9c5b6243-2bd3-4588-b98f-125858b2aeed"
	for _, id := range []string{"set-a", dataset} {
		want := contextSourceAddTool
		if id == dataset {
			want = contextCompleteAddTool
		}
		preview, exit := contextGuidanceRunRoot(t, &contextRuntime{flags: &GlobalFlags{DryRun: true}}, "add-resource", "--context-set", id, "--source", contextTestDocumentLink, "--dry-run")
		data, _ := preview["data"].(map[string]any)
		if exit != 0 || data["tool"] != want || data["executed"] != false {
			t.Fatalf("wrong disconnected preview for %s: %v", id, preview)
		}
	}
	for _, method := range [][]string{{"source", "validate"}, {"add-resource", "--yes"}} {
		for _, phase := range []string{"source ID", "document", "session", "tool"} {
			t.Run(strings.Join(method, " ")+"/"+phase, func(t *testing.T) {
				id, url := "set-a", contextTestDocumentLink
				switch phase {
				case "source ID":
					id = "bad,id"
				case "document":
					url = "https://example.invalid/not-a-document"
				}
				calls := 0
				runtime := &contextRuntime{caller: contextDocumentTestCaller{}, sessionFn: func(context.Context, string, []string) (contextSession, error) {
					if phase == "session" {
						return contextSession{}, errors.New("session is unavailable")
					}
					return contextSession{invoke: func(context.Context, string, map[string]any) (transport.ToolCallResult, error) {
						calls++
						return transport.ToolCallResult{}, errors.New("tool is unavailable")
					}}, nil
				}}
				args := append(append([]string(nil), method...), "--context-set", id, "--source", url)
				got, exit := contextGuidanceRunRoot(t, runtime, args...)
				if exit == 0 || got["outcome"] != "failure" || (phase == "tool" && calls != 1) || (phase != "tool" && calls != 0) {
					t.Fatalf("%s failure did not stop the source command: %v, %d tool calls", phase, got, calls)
				}
			})
		}
	}
}

func TestCrossPlatformCoverageContextSourceAddRetriesGenerationConflictOnce(t *testing.T) {
	for _, tc := range []struct {
		name           string
		generation     any
		conflict       bool
		alwaysConflict bool
		wantWrites     int
		wantToolError  string
	}{
		{"invalid generation", "unknown", false, false, 0, "context_output_contract_missing"},
		{"new generation accepted", 3, true, false, 2, ""},
		{"ordinary write rejected", 3, false, false, 1, "fixture_rejection"},
		{"second conflict is surfaced", 3, true, true, 2, "fixture_conflict"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reads, writes int
			var keys []string
			runtime := contextStubSession(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
				if tool != contextSourceGetTool || args["contextSetId"] != "set-a" {
					t.Fatalf("unexpected read: %s %v", tool, args)
				}
				reads++
				g := tc.generation
				if reads == 2 {
					g = 4
				}
				return contextTestResult(t, map[string]any{"generation": g, "hasMore": false}), nil
			})
			writeSession := contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
				writes++
				keys = append(keys, stringMapValue(args, "idempotencyKey"))
				if tool != contextSourceAddTool || args["expectedGeneration"] != 2+writes {
					t.Fatalf("unexpected write: %s %v", tool, args)
				}
				if !tc.conflict {
					return transport.ToolCallResult{}, apperrors.NewAPI("rejected", apperrors.WithReason("fixture_rejection"))
				}
				if writes == 1 || tc.alwaysConflict {
					return transport.ToolCallResult{}, apperrors.NewAPI("generation changed", apperrors.WithReason("fixture_conflict"), apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: "VERSION_CONFLICT"}))
				}
				return contextTestResult(t, map[string]any{"status": "ACCEPTED"}), nil
			}}
			got, err := runtime.addDocumentSources(t.Context(), writeSession, "set-a", nil)
			if tc.wantToolError != "" {
				typed := requireContextReason(t, err, tc.wantToolError)
				if tc.alwaysConflict && (typed.ServerDiag.ServerErrorCode != "VERSION_CONFLICT" || !strings.Contains(err.Error(), "添加来源:") || len(keys) != 2 || keys[0] == keys[1]) {
					t.Fatalf("second conflict lost its error or retry identity: %v, keys %v", err, keys)
				}
			} else if err != nil || got["status"] != "ACCEPTED" || keys[0] == keys[1] {
				t.Fatalf("retry failed to bind a new key to the new generation: %v %v, keys %v", got, err, keys)
			}
			if writes != tc.wantWrites || reads != max(writes, 1) {
				t.Fatalf("expected %d writes, got %d reads and %d writes", tc.wantWrites, reads, writes)
			}
		})
	}
}

func TestCrossPlatformCoverageContextSourceWaitRejectsInvalidDeadlines(t *testing.T) {
	for _, flags := range [][]string{{"--wait-timeout", "1"}, {"--wait", "--wait-timeout", "0"}} {
		got, exit := contextGuidanceRunRoot(t, &contextRuntime{}, append([]string{"source", "status", "--context-set", "set-a"}, flags...)...)
		if exit == 0 || got["outcome"] != "failure" {
			t.Fatalf("invalid wait arguments accepted: %v", got)
		}
	}
	if got := contextAcceptedSourceIDs([]any{false, map[string]any{"receipt": false}, map[string]any{"receipt": map[string]any{"sourceScopeId": "scope-a"}}}); len(got) != 1 || got[0] != "scope-a" {
		t.Fatalf("follow-up included unconfirmed IDs: %v", got)
	}
	if _, ok := contextGeneration(make(chan int)); ok {
		t.Fatal("accepted a value that cannot be encoded as a generation")
	}
}

func TestCrossPlatformCoverageContextSourceWaitKeepsPendingReceiptOnTimeout(t *testing.T) {
	calls := 0
	runtime := contextStubSession(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
		calls++
		if tool != contextSourceStatusTool || args["contextSetId"] != "set-a" {
			t.Fatalf("wait switched operation: %s %v", tool, args)
		}
		return contextTestResult(t, map[string]any{"contextSetId": "set-a", "status": "PENDING", "sources": []any{}, "hasMore": false}), nil
	})
	got, err := runtime.waitSourceStatus(t.Context(), "set-a", nil, 50*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := got.Data().(map[string]any)
	if data["status"] != "PENDING" || data["contextSetId"] != "set-a" || calls != 1 {
		t.Fatalf("timeout lost the pending space snapshot: %v, calls=%d", data, calls)
	}
}

func TestCrossPlatformCoverageContextSourceReferenceRejectsUnknownStatus(t *testing.T) {
	calls := 0
	runtime := contextStubSession(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
		calls++
		if tool != contextCompleteAddTool {
			t.Fatalf("unexpected write route: %s %v", tool, args)
		}
		return contextTestResult(t, map[string]any{"results": []any{map[string]any{
			"requestIndex": 0, "status": "NEW_UNRECOGNIZED_STATUS", "sourceScopeId": "scope-a",
		}}}), nil
	})
	src := map[string]any{"sourceType": "DOCUMENT", "platform": "DINGTALK", "sourceIds": []string{"doc-fixture"}}
	got, err := runtime.addContextSourceReferences(t.Context(), "9c5b6243-2bd3-4588-b98f-125858b2aeed", []any{src})
	requireContextReason(t, err, "context_output_contract_missing")
	if got != nil || calls != 1 {
		t.Fatalf("unrecognized status was treated as a successful attachment: %v, calls=%d", got, calls)
	}
}

func TestCrossPlatformCoverageContextSourceWaitReturnsCallerCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	runtime := contextStubSession(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
		if tool != contextSourceStatusTool || args["contextSetId"] != "set-a" {
			t.Fatalf("wait changed source scope: %s %v", tool, args)
		}
		cancel()
		return contextTestResult(t, map[string]any{"contextSetId": "set-a", "status": "PENDING", "sources": []any{}, "hasMore": false}), nil
	})
	got, err := runtime.waitSourceStatus(ctx, "set-a", nil, time.Minute)
	if got != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled wait produced %v, %v", got, err)
	}
}
