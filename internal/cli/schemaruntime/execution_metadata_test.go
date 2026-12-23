// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package schemaruntime

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli/schemacachepb"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	"google.golang.org/protobuf/proto"
)

func TestCrossPlatformCoverageCommandMetadataCodec(t *testing.T) {
	tool := waitFixtureTool(nil)
	tool.Parameters = []ParameterSpec{{Name: "cursor", Aliases: []string{"token"}}, {Name: "all"}, {Name: "limit"}}
	tool.DryRun = contract.CoveredPreview(contract.DryRunPreviewPlan, contract.DryRunCommandReviewed, true).WithLegacyShape()
	tool.RateLimit = &contract.RateLimitSpec{Scope: "organization", MaxConcurrency: new(int64(2)), RequestsPerSec: new(0.5), Burst: new(int64(2)), MinIntervalMS: new(int64(10)), RespectRetryAfter: new(false)}
	tool.Result = &contract.ResultSpec{EnvelopeShape: "legacy", DataRootPath: "data", DataSchema: json.RawMessage(`{"type":"object"}`), Outcomes: []contract.ResultOutcome{contract.ResultOutcomeSuccess}, Collections: []contract.ResultCollectionSpec{{Path: "data.items"}}}
	tool.Pagination = &contract.PaginationSpec{Kind: contract.PaginationKindCursor, CursorParameter: "cursor", MetaPath: "data", CompletePath: "data.complete", NextTokenPath: "data.next", PageSize: &contract.IntBoundsSpec{Min: new(int64(1)), Default: new(int64(10)), Max: new(int64(20))}, AutoPage: &contract.AutoPageBounds{EnableParameter: "all", PageLimitParameter: "limit", PageLimit: &contract.IntBoundsSpec{Min: new(int64(1))}}}
	tool = tool.normalized()
	if err := tool.Validate(); err != nil {
		t.Fatal(err)
	}
	encoded, err := toolsToProto([]ToolSpec{tool})
	if err != nil {
		t.Fatal(err)
	}
	data, err := MarshalSchemaCacheDeterministic(encoded)
	if err != nil {
		t.Fatal(err)
	}
	decoded := new(schemacachepb.ToolList)
	if err := proto.Unmarshal(data, decoded); err != nil {
		t.Fatal(err)
	}
	if err := rejectUnknownFieldsAndEnums(decoded); err != nil {
		t.Fatal(err)
	}
	got := toolsFromProto(decoded)[0]
	if !reflect.DeepEqual(got, tool) {
		t.Fatalf("cache lost metadata: %#v vs %#v", got, tool)
	}
	full, err := got.ToPayload()
	if err != nil {
		t.Fatal(err)
	}
	compact := Compact(full)
	summary, err := got.ToSummaryPayload()
	if err != nil || summary["parameters"] != nil || summary["rate_limit"] == nil || !reflect.DeepEqual(full["rate_limit"], summary["rate_limit"]) || !reflect.DeepEqual(compact["rate_limit"], summary["rate_limit"]) {
		t.Fatalf("summary quota %v, %v", summary, err)
	}
	if !reflect.DeepEqual(full["dry_run"], map[string]any{"preview_kind": "plan", "remote_reads": true}) ||
		!reflect.DeepEqual(compact["dry_run_coverage"], full["dry_run_coverage"]) ||
		full["dry_run_coverage"].(map[string]any)["coverage"] != "command_reviewed" {
		t.Fatalf("lost atomic preview or separate grade: %v", compact)
	}
	p := compact["parameters"].(map[string]any)["cursor"].(map[string]any)
	if !reflect.DeepEqual(p["aliases"], []string{"token"}) {
		t.Fatalf("compact aliases %v", p)
	}
	// The old, minimal consumer must still see all the fields it knows.
	var old struct {
		Parameters map[string]struct{ Required bool }
		Result     struct{ Outcomes []string }
	}
	raw, err := json.Marshal(full)
	if err != nil || json.Unmarshal(raw, &old) != nil || len(old.Parameters) != 3 || len(old.Result.Outcomes) != 1 {
		t.Fatalf("legacy projection %s", raw)
	}
	decoded.Items[0].Result.Collections[0].ProtoReflect().SetUnknown([]byte{0x70, 1})
	if err := rejectUnknownFieldsAndEnums(decoded); err == nil {
		t.Fatal("unknown nested field accepted")
	}
	if SchemaCacheDTOVersion != 7 {
		t.Fatal("cache version must cover execution metadata and typed string alternatives")
	}
	for _, bad := range []func(*ToolSpec){
		func(s *ToolSpec) { s.RateLimit = &contract.RateLimitSpec{} },
		func(s *ToolSpec) { s.Parameters[0].Aliases = []string{"cursor"} },
		func(s *ToolSpec) { s.Pagination.AutoPage.EnableParameter = "missing" },
		func(s *ToolSpec) { s.Pagination.CursorParameter = "token" },
		func(s *ToolSpec) { s.Result = nil },
	} {
		other := tool.normalized()
		bad(&other)
		if other.Validate() == nil {
			t.Errorf("accepted inconsistent projections: %#v", other)
		}
	}
	if err := tool.Validate(); err != nil {
		t.Fatalf("normalization mutated source %v", err)
	}
	plain := waitFixtureTool(nil)
	wire, err := toolsToProto([]ToolSpec{plain})
	if err != nil {
		t.Fatal(err)
	}
	basic, err := toolsFromProto(wire)[0].ToPayload()
	if err != nil || basic["dry_run"] != nil || basic["rate_limit"] != nil || basic["pagination"] != nil || basic["result"] != nil {
		t.Fatalf("unexpected optional metadata %v %v", basic, err)
	}
}
