// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package contract

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func TestCrossPlatformCoverageCommandMetadataBounds(t *testing.T) {
	n := func(v int64) *int64 { return &v }
	for _, bad := range []RateLimitSpec{{}, {MaxConcurrency: n(0)}, {RequestsPerSec: new(math.NaN())}, {Burst: n(-2)}, {MinIntervalMS: n(0)}} {
		if bad.Validate() == nil {
			t.Fatalf("invalid quota accepted: %#v", bad)
		}
	}
	rate := &RateLimitSpec{MaxConcurrency: n(2), RequestsPerSec: new(0.5), Burst: n(2), MinIntervalMS: n(1), Scope: "account", RespectRetryAfter: new(true)}
	if rate.Validate() != nil || rate.Clone().Burst == rate.Burst || (*RateLimitSpec)(nil).Clone() != nil {
		t.Fatal("limit validation or clone")
	}
	bounds := &IntBoundsSpec{Default: n(10), Min: n(1), Max: n(100)}
	page := &PaginationSpec{Kind: PaginationKindCursor, CursorParameter: "cursor", PageSize: bounds, AutoPage: &AutoPageBounds{EnableParameter: "page-all", PageLimitParameter: "page-limit", PageLimit: bounds}}
	got, err := NormalizePaginationSpec(page, "demo.list")
	if err != nil || got.MetaPath != PaginationMetaPath || got.PageSize.Default == bounds.Default || got.AutoPage.PageLimit == bounds {
		t.Fatalf("normalized page %+v %v", got, err)
	}
	for _, invalid := range []IntBoundsSpec{{}, {Min: n(-1)}, {Default: n(0)}, {Min: n(3), Max: n(1)}, {Default: n(101), Max: n(100)}} {
		page.PageSize = &invalid
		if _, err := NormalizePaginationSpec(page, "test"); err == nil {
			t.Fatalf("invalid bounds accepted: %v", invalid)
		}
	}
	page.PageSize = nil
	page.CompletePath = "data..complete"
	if _, err := NormalizePaginationSpec(page, "demo"); err == nil {
		t.Fatal("bad complete_path")
	}
	page.CompletePath = "data.complete"
	page.MetaPath = "data"
	page.NextTokenPath = "next"
	if _, err := NormalizePaginationSpec(page, "demo"); err == nil {
		t.Fatal("bad legacy next_token_path")
	}
	page.NextTokenPath = "data.nextCursor"
	if _, err := NormalizePaginationSpec(page, "demo"); err != nil {
		t.Fatal(err)
	}
	page.MetaPath, page.NextTokenPath, page.CompletePath = "$", "nextPageToken", "complete"
	if _, err := NormalizePaginationSpec(page, "demo"); err != nil {
		t.Fatal(err)
	}
}

func TestCrossPlatformCoveragePaginationCloneNil(t *testing.T) {
	var page *PaginationSpec
	if page.Clone() != nil {
		t.Fatal("cloning an absent pagination contract must preserve nil")
	}
}

func TestCrossPlatformCoverageResultCollectionRoots(t *testing.T) {
	for _, tc := range []struct {
		shape, root, path string
		valid             bool
	}{
		{"legacy", "$", "$", true},
		{"legacy", "data", "data", true},
		{"unified", "data", "data", true},
		{"legacy", "$", "$.rows", false},
		{"legacy", "data", "$", false},
		{"unified", "data", "$", false},
		{"unified", "$", "$", false},
		{"unified", "data", "database.rows", false},
		{"legacy", "data", "data..rows", false},
		{"legacy", "$", "", false},
	} {
		spec := &ResultSpec{
			Outcomes:      []ResultOutcome{ResultOutcomeSuccess},
			DataSchema:    json.RawMessage(`{"type":"array","items":{"type":"string"}}`),
			EnvelopeShape: tc.shape,
			DataRootPath:  tc.root,
			Collections:   []ResultCollectionSpec{{Path: tc.path}},
		}
		got, err := NormalizeResultSpec(spec, "demo")
		if (err == nil) != tc.valid {
			t.Fatalf("collection %+v: %v", tc, err)
		}
		if tc.valid {
			if len(got.Collections) != 1 || got.Collections[0].Path != tc.path {
				t.Fatalf("root collection %+v changed: %+v", tc, got)
			}
			spec.Collections = append(spec.Collections, spec.Collections[0])
			if _, err := NormalizeResultSpec(spec, "demo"); err == nil {
				t.Fatalf("duplicate root accepted: %+v", tc)
			}
		}
	}
}

func TestCrossPlatformCoverageCommandMetadataEnvelope(t *testing.T) {
	r := &ResultSpec{Outcomes: []ResultOutcome{ResultOutcomeSuccess}, DataSchema: json.RawMessage(`{"type":"object"}`), EnvelopeShape: "unified", DataRootPath: "data", Collections: []ResultCollectionSpec{{Path: "data.rows"}}}
	got, err := NormalizeResultSpec(r, "demo")
	if err != nil || len(got.Collections) != 1 {
		t.Fatalf("collection: %v %v", got, err)
	}
	for _, bad := range []ResultSpec{{EnvelopeShape: "other"}, {EnvelopeShape: "unified", DataRootPath: "$"}, {DataRootPath: "data"}, {EnvelopeShape: "legacy", DataRootPath: "data", Collections: []ResultCollectionSpec{{Path: "rows"}}}} {
		bad.Outcomes, bad.DataSchema = r.Outcomes, r.DataSchema
		if _, err := NormalizeResultSpec(&bad, "demo"); err == nil {
			t.Fatalf("invalid result accepted: %+v", bad)
		}
	}
	r.EnvelopeShape, r.DataRootPath = "legacy", "$"
	if _, err := NormalizeResultSpec(r, "demo"); err != nil {
		t.Fatal(err)
	}
}

func TestCrossPlatformCoverageCommandMetadataDryRun(t *testing.T) {
	for _, d := range []DryRunSpec{
		{PreviewKind: "plan", Coverage: DryRunCommandReviewed},
		{PreviewKind: "plan", LocalSideEffects: new(true)},
		*CoveredPreview("plan", "unverified", false), *CoveredPreview("request", DryRunTransportBarrier, true),
	} {
		if d.Validate("demo") == nil {
			t.Fatalf("invalid preview accepted: %+v", d)
		}
	}
	if err := (DryRunSpec{PreviewKind: "plan"}).WithLegacyShape().Validate("demo"); err == nil {
		t.Fatal("missing review grade accepted")
	}
	old := DryRunSpec{PreviewKind: "plan"}
	if data, _ := json.Marshal(old); string(data) != `{"preview_kind":"plan"}` {
		t.Fatal(string(data))
	}
	d := CoveredPreview("request", DryRunTransportBarrier, false)
	data, err := json.Marshal(d)
	if err != nil || d.Validate("demo") != nil || d.Clone().LocalSideEffects == d.LocalSideEffects || !strings.Contains(string(data), `"remote_reads":false`) || !strings.Contains(string(data), `"local_side_effects":false`) {
		t.Fatalf("graded preview %s %v", data, err)
	}
}
