// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package whiteboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/whiteboard/opennodes"
)

func TestCrossPlatformCoverageWhiteboardExactQueryRevisionEvidence(t *testing.T) {
	for _, embedded := range []bool{false, true} {
		for _, revision := range []int{0, 13, math.MaxInt32} {
			options := QueryOptions{Target: Target{NodeID: "node"}, Revision: revision, RevisionChanged: true}
			if embedded {
				options.PartID, options.PartIDChanged = "part", true
			}
			call, err := BuildQueryCall(options)
			if err != nil || call.Args["revision"] != revision {
				t.Fatalf("lost exact revision: %#v %v", call, err)
			}
			if err := RequireQueryRevision(call, map[string]any{"revision": json.Number(fmt.Sprint(revision))}); err != nil {
				t.Fatal(err)
			}
		}
		for _, revision := range []int{-1, math.MaxInt32 + 1} {
			if _, err := BuildQueryCall(QueryOptions{Target: Target{NodeID: "node", PartID: "part", PartIDChanged: embedded}, Revision: revision, RevisionChanged: true}); err == nil {
				t.Fatalf("invalid query revision %d accepted", revision)
			}
		}
	}
	call := Call{Tool: EmbeddedQueryTool, Args: map[string]any{"revision": 13}}
	for _, revision := range []any{13, int64(13), float64(13), json.Number("13")} {
		if err := RequireQueryRevision(call, map[string]any{"content": map[string]any{"revision": revision}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, revision := range []any{nil, "13", true, -1, int64(-1), float64(-1), math.NaN(), math.Inf(1), 13.5, float64(math.MaxInt32) + 1, json.Number("13.5"), json.Number("9223372036854775808"), 14, json.Number("2147483648")} {
		err := RequireQueryRevision(call, map[string]any{"revision": revision})
		var typed *apperrors.Error
		if !errors.As(err, &typed) || apperrors.ExitCode(err) != 1 || typed.Retryable || !typed.RetryableSet || typed.FailureStage != "response_validation" {
			t.Fatalf("unproven revision lost API failure/no-retry contract: %#v %v", revision, err)
		}
		wantReason := "invalid_revision"
		if revision == 14 {
			wantReason = "query_revision_mismatch"
		}
		if typed.Reason != wantReason {
			t.Fatalf("revision %v failure reason = %q, want %q", revision, typed.Reason, wantReason)
		}
	}
	if err := RequireQueryRevision(call, map[string]any{"resultJson": map[string]any{"revision": 13}}); err == nil {
		t.Fatal("nested snapshot field mistaken for top-level DOC revision")
	}
	if err := RequireQueryRevision(Call{Args: map[string]any{"revision": "bad"}}, nil); err == nil {
		t.Fatal("invalid exact-query state accepted")
	}
	legacy, err := BuildQueryCall(QueryOptions{Target: Target{NodeID: "node"}, Revision: 13})
	if err != nil || legacy.Args["revision"] != nil || RequireQueryRevision(legacy, nil) != nil {
		t.Fatalf("omitted option changed legacy latest query: %#v %v", legacy, err)
	}
}

func TestCrossPlatformCoverageWhiteboardResolveKindPreservesEmbeddedCompatibility(t *testing.T) {
	tests := []struct {
		name    string
		target  Target
		want    Kind
		wantErr bool
	}{
		{name: "omitted part defaults standalone", target: Target{NodeID: "wb"}, want: KindStandalone},
		{name: "explicit part selects embedded", target: Target{NodeID: "doc", PartID: " part ", PartIDChanged: true}, want: KindEmbedded},
		{name: "explicit empty part fails", target: Target{NodeID: "doc", PartIDChanged: true}, wantErr: true},
		{name: "explicit blank part fails", target: Target{NodeID: "doc", PartID: "  ", PartIDChanged: true}, wantErr: true},
		{name: "blank node fails", target: Target{NodeID: "  "}, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveKind(tc.target)
			if (err != nil) != tc.wantErr || got != tc.want {
				t.Fatalf("ResolveKind() = %q, %v; want %q err=%v", got, err, tc.want, tc.wantErr)
			}
		})
	}
}

func TestCrossPlatformCoverageWhiteboardBuildQueryCallRoutesExactlyOnce(t *testing.T) {
	embedded, err := BuildQueryCall(QueryOptions{Target: Target{NodeID: " doc ", PartID: " part ", PartIDChanged: true}})
	if err != nil {
		t.Fatal(err)
	}
	if embedded.Kind != KindEmbedded || embedded.Tool != EmbeddedQueryTool || !reflect.DeepEqual(embedded.Args, map[string]any{"nodeId": "doc", "partId": "part"}) {
		t.Fatalf("embedded = %#v", embedded)
	}
	standalone, err := BuildQueryCall(QueryOptions{Target: Target{NodeID: "wb"}, View: "all", ViewChanged: true})
	if err != nil {
		t.Fatal(err)
	}
	if standalone.Kind != KindStandalone || standalone.Tool != StandaloneQueryTool || !reflect.DeepEqual(standalone.Args, map[string]any{"nodeId": "wb", "view": "all"}) {
		t.Fatalf("standalone = %#v", standalone)
	}
	page, err := BuildQueryCall(QueryOptions{Target: Target{NodeID: "wb"}, View: "page", ViewChanged: true, PageID: "p1", PageIDChanged: true})
	if err != nil || page.Args["pageId"] != "p1" {
		t.Fatalf("page = %#v err=%v", page, err)
	}
	for _, options := range []QueryOptions{
		{Target: Target{NodeID: "  "}},
		{Target: Target{NodeID: "doc", PartID: "part", PartIDChanged: true}, View: "all", ViewChanged: true},
		{Target: Target{NodeID: "wb"}, ViewChanged: true},
		{Target: Target{NodeID: "wb"}, View: "page", ViewChanged: true},
		{Target: Target{NodeID: "wb"}, PageID: "p", PageIDChanged: true},
		{Target: Target{NodeID: "wb"}, View: "bad", ViewChanged: true},
	} {
		if _, err := BuildQueryCall(options); err == nil {
			t.Fatalf("options %#v unexpectedly succeeded", options)
		}
	}
}

func TestCrossPlatformCoverageWhiteboardBuildUpdateCallPreservesOldArgsAndValidatesStandalone(t *testing.T) {
	embedded, err := BuildUpdateCall(UpdateOptions{
		Target: Target{NodeID: "doc", PartID: "part", PartIDChanged: true},
		Mode:   "append", NodesJSON: `[{"id":"n1"}]`,
	})
	if err != nil {
		t.Fatal(err)
	}
	wantEmbedded := map[string]any{"nodeId": "doc", "partId": "part", "mode": "append", "nodes": `[{"id":"n1"}]`}
	if embedded.Tool != EmbeddedUpdateTool || !reflect.DeepEqual(embedded.Args, wantEmbedded) {
		t.Fatalf("embedded = %#v", embedded)
	}

	standalone, err := BuildUpdateCall(UpdateOptions{
		Target: Target{NodeID: "wb"}, Mode: "overwrite", NodesJSON: "[]",
		PageID: "page", PageIDChanged: true,
		ExpectedRevision: 12, ExpectedRevisionChanged: true,
		RequestID: "req-1", RequestIDChanged: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if standalone.Tool != StandaloneUpdateTool || standalone.Args["expectedRevision"] != 12 || standalone.Args["requestId"] != "req-1" || standalone.Args["pageId"] != "page" {
		t.Fatalf("standalone = %#v", standalone)
	}
	for _, options := range []UpdateOptions{
		{Target: Target{NodeID: "  "}, Mode: "append", NodesJSON: "[]"},
		{Target: Target{NodeID: "wb"}, Mode: "invalid", NodesJSON: "[]"},
		{Target: Target{NodeID: "wb"}, Mode: "append"},
		{Target: Target{NodeID: "wb"}, Mode: "append", NodesJSON: "[]", PageIDChanged: true},
		{Target: Target{NodeID: "doc", PartID: "part", PartIDChanged: true}, Mode: "append", NodesJSON: "[]", ExpectedRevisionChanged: true},
		{Target: Target{NodeID: "doc", PartID: "part", PartIDChanged: true}, Mode: "overwrite", NodesJSON: "[]", PageID: "page", PageIDChanged: true},
		{Target: Target{NodeID: "wb"}, Mode: "append", NodesJSON: "[]", RequestID: "r", RequestIDChanged: true},
		{Target: Target{NodeID: "wb"}, Mode: "append", NodesJSON: "[]", ExpectedRevision: -1, ExpectedRevisionChanged: true},
		{Target: Target{NodeID: "wb"}, Mode: "append", NodesJSON: "[]", ExpectedRevisionChanged: true, RequestIDChanged: true},
		{Target: Target{NodeID: "wb"}, Mode: "append", NodesJSON: "[]", ExpectedRevisionChanged: true, RequestID: "bad space", RequestIDChanged: true},
		{Target: Target{NodeID: "wb"}, Mode: "overwrite", NodesJSON: "[]", ExpectedRevisionChanged: true, RequestID: "r", RequestIDChanged: true},
	} {
		if _, err := BuildUpdateCall(options); err == nil {
			t.Fatalf("options %#v unexpectedly succeeded", options)
		}
	}
	for _, requestID := range []string{"request-1", " request_2 "} {
		if err := ValidateCreateRequestID(requestID); err != nil {
			t.Fatalf("ValidateCreateRequestID(%q): %v", requestID, err)
		}
	}
	for _, requestID := range []string{"", "bad request", string(make([]byte, 129))} {
		if err := ValidateCreateRequestID(requestID); err == nil {
			t.Fatalf("ValidateCreateRequestID(%q) unexpectedly succeeded", requestID)
		}
	}
}

func TestCrossPlatformCoverageWhiteboardPresentationOrderIsFrameOnly(t *testing.T) {
	valid := []map[string]any{
		{"id": "frame", "type": "frame", "presentationOrder": float64(0)},
		{"id": "shape", "type": "shape", "zIndex": float64(1)},
	}
	if err := ValidateOpenNodesPresentationOrder(valid); err != nil {
		t.Fatalf("valid nodes rejected: %v", err)
	}

	invalid := []map[string]any{
		{"id": "shape", "type": "shape", "presentationOrder": float64(0)},
	}
	err := ValidateOpenNodesPresentationOrder(invalid)
	if err == nil {
		t.Fatal("shape presentationOrder unexpectedly accepted")
	}
	for _, want := range []string{"/source/nodes/0/presentationOrder", "仅允许用于 frame", "zIndex"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not contain %q", err, want)
		}
	}
	var typed *opennodes.PresentationOrderValidationError
	if !errors.As(err, &typed) {
		t.Fatalf("validation wrapper lost typed cause: %v", err)
	}
}
