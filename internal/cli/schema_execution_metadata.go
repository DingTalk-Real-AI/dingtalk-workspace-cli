// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package cli

import (
	"encoding/json"
	"sort"
	"strconv"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/interfacesnapshot"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// Publish only spellings the argv pipeline actually accepts. The concept
// generator already removed blocks, hints and ambiguous names. Native hidden
// aliases (such as drive +info --node-id) bypass semantic normalization.
func publishParameterAliases(cmd *cobra.Command, path string, params []ParameterSpec) {
	entry, _ := LookupParamAlias(path)
	aliases := make(map[string][]string)
	for alias, target := range entry.Aliases {
		aliases[target] = append(aliases[target], alias)
	}
	for _, flag := range validatedLocalFlags(cmd) {
		if flag.Hidden && flag.AliasOf != "" {
			aliases[flag.AliasOf] = append(aliases[flag.AliasOf], flag.Name)
		}
	}
	for i := range params {
		params[i].Aliases = aliases[params[i].Name]
	}
}

// Validate the native alias origin, type and target with the same interface
// snapshot used for compatibility. Avoid walking commands with no candidates.
func validatedLocalFlags(cmd *cobra.Command) []interfacesnapshot.Flag {
	var hasHiddenMetadata bool
	cmd.Flags().VisitAll(func(f *pflag.Flag) {
		if f.Hidden && len(f.Annotations) != 0 {
			hasHiddenMetadata = true
		}
	})
	if hasHiddenMetadata {
		snapshot := interfacesnapshot.Capture(cmd)
		if snapshot.Validate() == nil {
			for _, leaf := range snapshot.Commands {
				if leaf.Path == cmd.CommandPath() {
					return leaf.LocalFlags
				}
			}
		}
	}
	return nil
}

// These legacy shortcuts have reviewed, stable JSON paths. Never copy a
// shadow unified declaration to a command that does not emit it.
func legacyResponse(path string) (*contract.ResultSpec, *contract.PaginationSpec) {
	result := &contract.ResultSpec{Outcomes: []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, DataRootPath: "data"}
	page := &contract.PaginationSpec{Kind: contract.PaginationKindCursor}
	switch path {
	case "chat +chat-messages":
		result.DataRootPath = "$"
		result.DataSchema = json.RawMessage(`{"type":"object","properties":{"messages":{"type":"array","description":"本次读取的消息","items":{"type":"object"}}}}`)
		page.CursorParameter, page.MetaPath, page.NextTokenPath, page.CompletePath = "page-token", "$", "nextPageToken", "complete"
		page.PageSize = &contract.IntBoundsSpec{Min: new(int64(1))}
	case "aitable +record-query":
		// Legacy single-page and --all reads can omit data.complete on success.
		// A missing field is not false. Check data.hasMore and the query mode.
		result.DataSchema = json.RawMessage(`{"type":"object","properties":{"records":{"type":"array","description":"本次查询的记录","items":{"type":"object"}}}}`)
		page.CursorParameter, page.MetaPath, page.NextTokenPath, page.CompletePath = "cursor", "data", "data.nextCursor", "data.complete"
		page.PageSize = &contract.IntBoundsSpec{Default: new(int64(100)), Min: new(int64(1)), Max: new(int64(100))}
		// --page-limit is an independent request budget, incompatible with --all.
		page.AutoPage = &contract.AutoPageBounds{EnableParameter: "all", MaxItemsParameter: "max-records", MaxItems: &contract.IntBoundsSpec{Default: new(int64(10000)), Min: new(int64(1)), Max: new(int64(10000))}}
	case "doc +create":
		result.DataSchema = json.RawMessage(`{"type":"object","properties":{"nodeId":{"type":"string","description":"创建成功后返回的文档节点标识"}}}`)
		page = nil
	default:
		return nil, nil
	}
	return result, page
}

// Root array properties and the completion bit come from the actual result
// schema. Do not infer either from translated descriptions or example JSON.
func publishResponse(cmd *cobra.Command, path string, result *contract.ResultSpec, page *contract.PaginationSpec) (*contract.ResultSpec, *contract.PaginationSpec) {
	shape := output.ActiveContract(cmd)
	if shape == output.ContractLegacy {
		result, page = legacyResponse(path)
	} else if path == "aitable +form-submit" {
		// The leaf declares a root-level composite and a keyed data envelope
		// as separate alternatives. No single envelope or path fits both.
		return result, page
	} else if result != nil {
		result = new(*result)
		result.DataRootPath = "data"
	}
	if page != nil {
		page = page.Clone()
		publishBounds(cmd, path, page)
	}
	if result == nil {
		return nil, page
	}
	result.EnvelopeShape = string(shape)
	prefix := "data."
	if result.DataRootPath == "$" {
		prefix = ""
	}
	var schema struct {
		Properties map[string]struct{ Type string }
	}
	// Validation of the complete data_schema remains in NormalizeResultSpec.
	_ = json.Unmarshal(result.DataSchema, &schema)
	if page != nil && schema.Properties["complete"].Type == "boolean" {
		page.CompletePath = prefix + "complete"
	}
	if len(result.Collections) == 0 {
		for name, prop := range schema.Properties {
			if prop.Type == "array" && name != "warnings" && name != "failures" && name != "scopeLedger" {
				result.Collections = append(result.Collections, contract.ResultCollectionSpec{Path: prefix + name})
			}
		}
		sort.Slice(result.Collections, func(i, j int) bool { return result.Collections[i].Path < result.Collections[j].Path })
	}
	return result, page
}

// Read defaults from Cobra. Only add maxima for reviewed validators. A
// missing maximum must not be interpreted as unlimited by callers.
func flagBounds(cmd *cobra.Command, name string, min int64) *contract.IntBoundsSpec {
	b := &contract.IntBoundsSpec{Min: new(min)}
	if f := cmd.Flags().Lookup(name); f != nil {
		if v, err := strconv.ParseInt(f.DefValue, 10, 64); err == nil && v >= min {
			b.Default = new(v)
		}
	}
	return b
}

func publishBounds(cmd *cobra.Command, path string, p *contract.PaginationSpec) {
	var pageMax int64
	switch path {
	case "chat +chat-messages":
		pageMax = 500
	case "chat +recent-conversations", "mail +triage", "oa +list-cc", "oa +list-executed", "oa +list-submitted", "oa +my-initiated":
		p.PageSize = flagBounds(cmd, "limit", 1)
		p.PageSize.Max = new(int64(100))
		pageMax = 500
	case "mail +search-mail", "calendar +agenda":
		size := int64(20)
		if path == "calendar +agenda" {
			size = 100
		}
		p.PageSize = &contract.IntBoundsSpec{Default: new(size), Min: new(int64(1)), Max: new(int64(100))}
		pageMax = 500
	case "minutes +search", "minutes +list-all", "minutes +list-mine", "minutes +list-shared":
		p.PageSize = flagBounds(cmd, "limit", 1)
	case "drive +list", "wiki +node-list":
		p.PageSize = flagBounds(cmd, "limit", 1)
		p.PageSize.Max = new(int64(50))
	default:
		return
	}
	if cmd.Flags().Lookup("page-all") == nil {
		return
	}
	limit := "page-limit"
	if path == "drive +list" {
		limit = "max-pages"
	}
	auto := &contract.AutoPageBounds{EnableParameter: "page-all", PageLimitParameter: limit, PageLimit: flagBounds(cmd, limit, 1)}
	if pageMax > 0 {
		auto.PageLimit.Max = new(pageMax)
	}
	if cmd.Flags().Lookup("max-items") != nil {
		min := int64(0)
		if path == "drive +list" {
			min = 1
		}
		auto.MaxItemsParameter = "max-items"
		auto.MaxItems = flagBounds(cmd, "max-items", min)
	}
	p.AutoPage = auto
}

// MCP transport honors Retry-After on retriable responses. Worker counts,
// default page delays and retry backoff are not service quotas.
func serviceLimits(path string, iface contract.InterfaceSpec) *contract.RateLimitSpec {
	if iface.Mode == contract.InterfaceModeMCP && iface.Ref != nil || path == "chat +chat-messages" || path == "aitable +record-query" || path == "doc +create" {
		return &contract.RateLimitSpec{RespectRetryAfter: new(true)}
	}
	return nil
}
