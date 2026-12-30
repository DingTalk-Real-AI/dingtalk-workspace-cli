// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package cli

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

func TestCrossPlatformCoverageTodoRelatedTasksLimitAlias(t *testing.T) {
	const path = "todo +get-related-tasks"
	entry, _ := LookupParamAlias(path)
	if target, ok := entry.ResolveAlias("limit"); !ok || target != "max-items" {
		t.Fatalf("--limit resolved to %q, active=%v", target, ok)
	}
	leaf, err := queryDeliverySchemaPayload([]string{path})
	if err != nil {
		t.Fatal(err)
	}
	params := schemaMap(leaf["parameters"])
	maxItems := params["max-items"]
	if maxItems["type"] != "integer" || maxItems["required"] != false ||
		!slices.Equal(schemaStringSlice(maxItems["aliases"]), []string{"limit"}) || params["limit"] != nil {
		t.Fatalf("expected one optional integer with alias limit, got %v", params)
	}
}

func TestCrossPlatformCoverageDriveDownloadSchemaAliases(t *testing.T) {
	cmd := &cobra.Command{Use: "+download"}
	cmd.Flags().String("output", "", "")
	params := []ParameterSpec{{Name: "output"}}
	publishParameterAliases(cmd, "drive +download", params)
	aliases := params[0].Aliases
	if slices.Contains(aliases, "output-dir") || !slices.Contains(aliases, "output-path") || !slices.Contains(aliases, "out") {
		t.Fatalf("unexpected drive download output aliases: %v", aliases)
	}
}

func TestCrossPlatformCoverageCommandMetadataSources(t *testing.T) {
	cmd := &cobra.Command{Use: "demo"}
	cmd.Flags().String("node", "", "")
	cmd.Flags().String("node-id", "", "")
	if err := cmd.Flags().MarkHidden("node-id"); err != nil {
		t.Fatal(err)
	}
	corecmd.AnnotateFlagAlias(cmd, "node-id", "node")
	params := []ParameterSpec{{Name: "node"}}
	publishParameterAliases(cmd, "drive +info", params)
	aliases := params[0].Aliases
	if !slices.Contains(aliases, "file-id") || !slices.Contains(aliases, "node-id") || slices.Contains(aliases, "dentry-id") {
		t.Fatalf("aliases %v", aliases)
	}
	corecmd.AnnotateFlagAlias(cmd, "node-id", "missing-target")
	publishParameterAliases(cmd, "drive +info", params)
	if slices.Contains(params[0].Aliases, "node-id") || !slices.Contains(params[0].Aliases, "file-id") {
		t.Fatalf("invalid native alias must not suppress concept aliases: %v", params[0].Aliases)
	}
	if serviceLimits("local", contract.InterfaceSpec{}) != nil || !*serviceLimits("doc +create", contract.InterfaceSpec{}).RespectRetryAfter {
		t.Fatal("unexpected retry policy")
	}
	page := &contract.PaginationSpec{Kind: "cursor", CursorParameter: "cursor"}
	result := &contract.ResultSpec{DataSchema: json.RawMessage(`{"properties":{"complete":{"type":"boolean"},"items":{"type":"array"},"rows":{"type":"array"},"warnings":{"type":"array"}}}`)}
	for _, path := range []string{"chat +chat-messages", "aitable +record-query", "doc +create", "demo shadow"} {
		r, p := publishResponse(cmd, path, result, page)
		if path == "demo shadow" {
			if r != nil || p != nil {
				t.Fatal("published shadow result")
			}
			continue
		}
		if r.EnvelopeShape != "legacy" || p != nil && p.MetaPath == contract.PaginationMetaPath {
			t.Fatalf("%s mismatch %+v %+v", path, r, p)
		}
		if path == "aitable +record-query" && (p.AutoPage.PageLimit != nil || *p.PageSize.Max != 100 || r.Collections[0].Path != "data.records") {
			t.Fatal("record request budget confused with automatic paging")
		}
	}
	output.SetCommandRollout(cmd, output.RolloutUnifiedActive)
	if r, _ := publishResponse(cmd, "aitable +form-submit", result, nil); r.EnvelopeShape != "" || r.DataRootPath != "" || !reflect.DeepEqual(r.DataSchema, result.DataSchema) {
		t.Fatalf("mixed form receipts must retain their own paths: %+v", r)
	}
	if r, _ := publishResponse(cmd, "demo blank", nil, nil); r != nil {
		t.Fatal("invented result")
	}
	cmd.Flags().Bool("page-all", false, "")
	cmd.Flags().Int("page-limit", 50, "")
	cmd.Flags().Int("max-pages", 20, "")
	cmd.Flags().Int("limit", 10, "")
	cmd.Flags().Int("max-items", 500, "")
	for _, path := range []string{"chat +recent-conversations", "calendar +agenda", "mail +search-mail", "minutes +search", "drive +list", "wiki +node-list", "demo list"} {
		r, p := publishResponse(cmd, path, result, page)
		if r.EnvelopeShape != "unified" || r.DataRootPath != "data" || p.CompletePath != "data.complete" || !reflect.DeepEqual(r.Collections, []contract.ResultCollectionSpec{{Path: "data.items"}, {Path: "data.rows"}}) {
			t.Fatalf("bad data paths %v %v", r, p)
		}
		if path == "drive +list" && (p.AutoPage.PageLimitParameter != "max-pages" || *p.AutoPage.MaxItems.Min != 1 || *p.PageSize.Max != 50) {
			t.Fatal("drive bounds")
		}
		if path == "chat +recent-conversations" && (*p.AutoPage.PageLimit.Max != 500 || *p.AutoPage.PageLimit.Default != 50) {
			t.Fatal("chat bounds")
		}
	}
	if page.PageSize != nil || page.AutoPage != nil || result.EnvelopeShape != "" {
		t.Fatal("mutated shared contract")
	}
}

func TestCrossPlatformCoverageValidateCatalogStructureExecutionMetadata(t *testing.T) {
	entry := validCatalogToolEntry()
	entry["name"] = "record_create"
	entry["result"] = map[string]any{"envelope_shape": "legacy", "data_root_path": "data"}
	entry["pagination"] = map[string]any{"kind": "cursor", "cursor_parameter": "base-id", "meta_path": "data", "complete_path": "data.complete", "next_token_path": "data.next"}
	entry["rate_limit"] = map[string]any{"respect_retry_after": true}
	entry["dry_run"] = map[string]any{"preview_kind": "plan"}
	entry["dry_run_coverage"] = map[string]any{"preview_kind": "plan", "coverage": "command_reviewed", "remote_reads": false, "local_side_effects": false}
	entry["parameters"].(map[string]any)["base-id"].(map[string]any)["aliases"] = []string{"base"}
	if err := ValidateCatalogStructure(catalogPayload(t, entry)); err != nil {
		t.Fatal(err)
	}
	wire, err := schemaToolWireFromPayload(entry)
	if err != nil || wire.RateLimit == nil || wire.Parameters["base-id"].Aliases[0] != "base" {
		t.Fatalf("wire %v %v", wire, err)
	}
	// Use a delivered tool for the round trip so the provenance and safety
	// declarations are validated together with its original atomic preview.
	wire, err = schemaToolWireFromPayload(mustDeliverySchemaCatalogMaps(t).Snapshot.Tools["doc.shortcut_create_with_media"])
	if err != nil || wire.DryRun == nil || wire.DryRunCoverage == nil {
		t.Fatalf("missing delivered doc preview: %v", err)
	}
	spec, err := schemaToolSpecFromWire(wire)
	if err != nil || spec.DryRun == nil || !spec.DryRun.SeparateCoverage || spec.DryRun.Coverage != contract.DryRunCommandReviewed {
		t.Fatalf("extension did not round trip: %v, %v", spec.DryRun, err)
	}
	wire.DryRun.RemoteReads = true
	if _, err := schemaToolSpecFromWire(wire); err == nil {
		t.Fatal("conflicting dry_run_coverage accepted")
	}
}
