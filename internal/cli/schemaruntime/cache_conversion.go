// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package schemaruntime

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli/schemacachepb"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
)

func registryFieldsToProto(in SchemaRegistry) *schemacachepb.RegistryFields {
	return &schemacachepb.RegistryFields{Kind: in.Kind, Level: in.Level, Source: in.Source, AgentMetadata: bytesToProto(in.AgentMetadata)}
}

func registryFromProductProto(in *schemacachepb.SchemaProductCache) SchemaRegistry {
	fields := in.GetRegistry()
	return SchemaRegistry{
		Kind: fields.GetKind(), Level: fields.GetLevel(), Source: fields.GetSource(),
		AgentMetadata: bytesFromProto(fields.GetAgentMetadata()),
		Products:      []ProductSpec{productFromProto(in.GetProduct())},
	}
}

// commandLookupToShards groups the lookup by product and serializes each
// product's CommandMetaEntryList once, so meta decode can keep the rows as
// opaque bytes until a single product's shard is actually needed.
func commandLookupToShards(in map[string]CommandMeta) (*schemacachepb.CommandMetaEntryShardList, error) {
	byProduct := make(map[string][]*schemacachepb.CommandMetaEntry)
	for key, meta := range in {
		row := commandMetaToProto(meta)
		row.LookupPath = key
		byProduct[meta.Identity.ProductID] = append(byProduct[meta.Identity.ProductID], row)
	}
	out := &schemacachepb.CommandMetaEntryShardList{Items: make([]*schemacachepb.CommandMetaEntryShard, 0, len(byProduct))}
	for _, productID := range sortedMapKeys(byProduct) {
		rows := byProduct[productID]
		sort.Slice(rows, func(i, j int) bool { return rows[i].LookupPath < rows[j].LookupPath })
		blob, err := MarshalSchemaCacheDeterministic(&schemacachepb.CommandMetaEntryList{Items: rows})
		if err != nil {
			return nil, fmt.Errorf("marshal command entries for product %q: %w", productID, err)
		}
		out.Items = append(out.Items, &schemacachepb.CommandMetaEntryShard{
			ProductId: productID, EntryCount: uint64(len(rows)), Entries: blob,
		})
	}
	return out, nil
}

const commandMetaSelectionListCount = 5

// aliasesPresentBit is the only presence bit on a row; it marks Identity.Aliases
// present-empty versus nil. The five Selection lists carry their own bits inside
// the serialized selection payload.
const aliasesPresentBit = uint32(1)

// cloneList copies into a runtime-owned slice so no generated backing slice
// escapes, and preserves present-empty: protobuf collapses an empty repeated
// field to absent, so only the presence bit can restore the distinction.
func cloneList(values []string) []string {
	out := make([]string, len(values))
	copy(out, values)
	return out
}

func selectionProtoLists(in *schemacachepb.CommandSelectionPayload) [commandMetaSelectionListCount][]string {
	return [commandMetaSelectionListCount][]string{in.UseWhen, in.AvoidWhen, in.Prerequisites, in.Tips, in.Examples}
}

func commandMetaToProto(in CommandMeta) *schemacachepb.CommandMetaEntry {
	out := &schemacachepb.CommandMetaEntry{
		CliPath: in.Identity.CLIPath, Canonical: in.Identity.Canonical, ProductId: in.Identity.ProductID, Title: in.Identity.Title,
		Aliases: slices.Clone(in.Identity.Aliases),
	}
	if in.Identity.Aliases != nil {
		out.ListsPresent = aliasesPresentBit
	}
	return out
}

// commandIdentityFromProto decodes only the Identity half of a row and never
// touches Safety or Selection, so a cache read can validate every row without
// decoding those strings for all of them.
func commandIdentityFromProto(in *schemacachepb.CommandMetaEntry) CommandIdentity {
	identity := CommandIdentity{
		CLIPath: in.CliPath, Canonical: in.Canonical, ProductID: in.ProductId, Title: in.Title,
	}
	if in.ListsPresent&aliasesPresentBit != 0 {
		identity.Aliases = cloneList(in.Aliases)
	}
	return identity
}

func validateCommandMetaListPresence(in *schemacachepb.CommandMetaEntry) error {
	if in.ListsPresent&^aliasesPresentBit != 0 {
		return fmt.Errorf("unknown metadata list presence bits")
	}
	if len(in.Aliases) != 0 && in.ListsPresent&aliasesPresentBit == 0 {
		return fmt.Errorf("nonempty metadata list has no presence bit")
	}
	return nil
}

// commandMetaFromProto decodes the Identity-only Meta index row. Safety and
// Selection come from the command payload file via commandPayloadFromProto.
func commandMetaFromProto(in *schemacachepb.CommandMetaEntry) CommandMeta {
	return CommandMeta{Identity: commandIdentityFromProto(in)}
}

// commandPayloadToProto carries the Safety and Selection half of a command into
// its product's payload shard, keeping them out of the Meta index.
func commandPayloadToProto(path string, in CommandMeta) *schemacachepb.CommandPayloadEntry {
	selection := &schemacachepb.CommandSelectionPayload{
		AgentSummary:  in.Selection.AgentSummary,
		UseWhen:       slices.Clone(in.Selection.UseWhen),
		AvoidWhen:     slices.Clone(in.Selection.AvoidWhen),
		Prerequisites: slices.Clone(in.Selection.Prerequisites),
		Tips:          slices.Clone(in.Selection.Tips),
		Examples:      slices.Clone(in.Selection.Examples),
	}
	for bit, list := range selectionProtoLists(selection) {
		if list != nil {
			selection.ListsPresent |= 1 << bit
		}
	}
	return &schemacachepb.CommandPayloadEntry{
		LookupPath:   path,
		Effect:       in.Safety.Effect,
		Risk:         in.Safety.Risk,
		Confirmation: in.Safety.Confirmation,
		Idempotency:  in.Safety.Idempotency,
		Selection:    selection,
		Identity:     commandMetaToProto(in),
	}
}

// commandPayloadFromProto restores one complete CommandMeta row: identity from
// the embedded entry, Safety and Selection from the payload fields.
func commandPayloadFromProto(in *schemacachepb.CommandPayloadEntry) CommandMeta {
	selection := in.GetSelection()
	var lists [commandMetaSelectionListCount][]string
	if selection != nil {
		for bit, values := range selectionProtoLists(selection) {
			if selection.ListsPresent&(1<<bit) != 0 {
				lists[bit] = cloneList(values)
			}
		}
	}
	identity := commandIdentityFromProto(in.GetIdentity())
	return CommandMeta{
		Identity: identity,
		Safety: CommandSafety{
			Effect: in.Effect, Risk: in.Risk, Confirmation: in.Confirmation, Idempotency: in.Idempotency,
		},
		Selection: CommandSelection{
			AgentSummary: selection.GetAgentSummary(), UseWhen: lists[0], AvoidWhen: lists[1],
			Prerequisites: lists[2], Tips: lists[3], Examples: lists[4],
		},
	}
}

func overviewToProto(in SchemaOverview) *schemacachepb.SchemaOverviewCache {
	products := &schemacachepb.OverviewProductList{Items: make([]*schemacachepb.OverviewProduct, len(in.Products))}
	for i, product := range in.Products {
		products.Items[i] = &schemacachepb.OverviewProduct{
			Id: product.ID, ToolCount: product.ToolCount, SchemaPath: product.SchemaPath,
			SummaryKind: overviewSummaryKindToProto(product.SummaryKind), Summary: product.Summary,
		}
	}
	return &schemacachepb.SchemaOverviewCache{
		Registry: &schemacachepb.RegistryFields{Kind: in.Kind, Level: in.Level, Source: in.Source, AgentMetadata: bytesToProto(in.AgentMetadata)},
		Products: products, ToolCount: in.ToolCount,
	}
}

func overviewFromProto(in *schemacachepb.SchemaOverviewCache) SchemaOverview {
	fields := in.GetRegistry()
	out := SchemaOverview{
		Kind: fields.GetKind(), Level: fields.GetLevel(), Source: fields.GetSource(), AgentMetadata: bytesFromProto(fields.GetAgentMetadata()),
		ToolCount: in.GetToolCount(),
	}
	if in.GetProducts() != nil {
		out.Products = make([]OverviewProduct, len(in.Products.Items))
		for i, product := range in.Products.Items {
			out.Products[i] = OverviewProduct{
				ID: product.GetId(), ToolCount: product.GetToolCount(), SchemaPath: product.GetSchemaPath(),
				SummaryKind: overviewSummaryKindFromProto(product.GetSummaryKind()), Summary: product.GetSummary(),
			}
		}
	}
	return out
}

func overviewSummaryKindToProto(in OverviewSummaryKind) schemacachepb.OverviewSummaryKind {
	switch in {
	case OverviewSummaryAgentSummary:
		return schemacachepb.OverviewSummaryKind_OVERVIEW_SUMMARY_KIND_AGENT_SUMMARY
	case OverviewSummaryUseWhen:
		return schemacachepb.OverviewSummaryKind_OVERVIEW_SUMMARY_KIND_USE_WHEN
	case OverviewSummaryDescription:
		return schemacachepb.OverviewSummaryKind_OVERVIEW_SUMMARY_KIND_DESCRIPTION
	default:
		return schemacachepb.OverviewSummaryKind_OVERVIEW_SUMMARY_KIND_UNSPECIFIED
	}
}

func overviewSummaryKindFromProto(in schemacachepb.OverviewSummaryKind) OverviewSummaryKind {
	switch in {
	case schemacachepb.OverviewSummaryKind_OVERVIEW_SUMMARY_KIND_AGENT_SUMMARY:
		return OverviewSummaryAgentSummary
	case schemacachepb.OverviewSummaryKind_OVERVIEW_SUMMARY_KIND_USE_WHEN:
		return OverviewSummaryUseWhen
	case schemacachepb.OverviewSummaryKind_OVERVIEW_SUMMARY_KIND_DESCRIPTION:
		return OverviewSummaryDescription
	default:
		return OverviewSummaryNone
	}
}

func locatorsToProto(in map[string]string) *schemacachepb.LocatorEntryList {
	keys := sortedMapKeys(in)
	out := &schemacachepb.LocatorEntryList{Items: make([]*schemacachepb.LocatorEntry, len(keys))}
	for i, key := range keys {
		out.Items[i] = &schemacachepb.LocatorEntry{LookupPath: key, ProductId: in[key]}
	}
	return out
}

func descriptorsToProto(in []ProductDescriptor) *schemacachepb.ProductDescriptorList {
	out := &schemacachepb.ProductDescriptorList{Items: make([]*schemacachepb.ProductDescriptor, len(in))}
	for i, descriptor := range in {
		out.Items[i] = &schemacachepb.ProductDescriptor{
			ProductId: descriptor.ProductID, Offset: descriptor.Offset, Length: descriptor.Length, Sha256: cloneBytes(descriptor.SHA256[:]),
		}
	}
	return out
}

func descriptorsFromProto(in *schemacachepb.ProductDescriptorList) []ProductDescriptor {
	if in == nil {
		return nil
	}
	out := make([]ProductDescriptor, len(in.Items))
	for i, descriptor := range in.Items {
		out[i] = ProductDescriptor{ProductID: descriptor.GetProductId(), Offset: descriptor.GetOffset(), Length: descriptor.GetLength()}
		copy(out[i].SHA256[:], descriptor.GetSha256())
	}
	return out
}

func payloadDescriptorsToProto(in []CommandPayloadDescriptor) *schemacachepb.CommandPayloadDescriptorList {
	out := &schemacachepb.CommandPayloadDescriptorList{Items: make([]*schemacachepb.CommandPayloadDescriptor, len(in))}
	for i, descriptor := range in {
		out.Items[i] = &schemacachepb.CommandPayloadDescriptor{
			ProductId: descriptor.ProductID, Offset: descriptor.Offset, Length: descriptor.Length, Sha256: cloneBytes(descriptor.SHA256[:]),
			HeaderLength: descriptor.HeaderLength, HeaderSha256: cloneBytes(descriptor.HeaderSHA256[:]),
		}
	}
	return out
}

func payloadDescriptorsFromProto(in *schemacachepb.CommandPayloadDescriptorList) []CommandPayloadDescriptor {
	if in == nil {
		return nil
	}
	out := make([]CommandPayloadDescriptor, len(in.Items))
	for i, descriptor := range in.Items {
		out[i] = CommandPayloadDescriptor{ProductID: descriptor.GetProductId(), Offset: descriptor.GetOffset(), Length: descriptor.GetLength(), HeaderLength: descriptor.GetHeaderLength()}
		copy(out[i].SHA256[:], descriptor.GetSha256())
		copy(out[i].HeaderSHA256[:], descriptor.GetHeaderSha256())
	}
	return out
}

func productToProto(in ProductSpec) (*schemacachepb.ProductSpec, error) {
	tools, err := toolsToProto(in.Tools)
	if err != nil {
		return nil, err
	}
	selection, err := selectionToProtoExact(in.Selection)
	if err != nil {
		return nil, err
	}
	return &schemacachepb.ProductSpec{
		Id: in.ID, Name: in.Name, Description: in.Description, Runtime: in.Runtime, Tools: tools,
		Selection: selection, FieldProvenance: provenanceToProto(in.FieldProvenance),
	}, nil
}

func productFromProto(in *schemacachepb.ProductSpec) ProductSpec {
	return ProductSpec{
		ID: in.GetId(), Name: in.GetName(), Description: in.GetDescription(), Runtime: in.GetRuntime(),
		Tools: toolsFromProto(in.GetTools()), Selection: selectionFromProto(in.GetSelection()), FieldProvenance: provenanceFromProto(in.GetFieldProvenance()),
	}
}

func toolsToProto(in []ToolSpec) (*schemacachepb.ToolList, error) {
	if in == nil {
		return nil, nil
	}
	out := &schemacachepb.ToolList{Items: make([]*schemacachepb.ToolSpec, len(in))}
	for i, tool := range in {
		result, err := resultToProto(tool.Result)
		if err != nil {
			return nil, fmt.Errorf("tool %q result: %w", tool.Identity.CanonicalPath, err)
		}
		wait, err := waitToProto(tool.Wait)
		if err != nil {
			return nil, fmt.Errorf("tool %q wait: %w", tool.Identity.CanonicalPath, err)
		}
		selection, err := selectionToProtoExact(tool.Selection)
		if err != nil {
			return nil, fmt.Errorf("tool %q selection: %w", tool.Identity.CanonicalPath, err)
		}
		out.Items[i] = &schemacachepb.ToolSpec{
			Identity: toolIdentityToProto(tool.Identity), Display: tool.Display, Title: tool.Title, Description: tool.Description,
			MetadataSource: tool.MetadataSource, Parameters: parametersToProto(tool.Parameters), Constraints: constraintsToProto(tool.Constraints),
			Positionals: positionalsToProto(tool.Positionals), DryRun: dryRunToProto(tool.DryRun), Result: result,
			Pagination: paginationToProto(tool.Pagination), RateLimit: rateLimitToProto(tool.RateLimit), Safety: safetyToProto(tool.Safety), Interface: interfaceToProto(tool.Interface),
			Selection: selection, FieldProvenance: provenanceToProto(tool.FieldProvenance), Wait: wait,
		}
	}
	return out, nil
}

func toolsFromProto(in *schemacachepb.ToolList) []ToolSpec {
	if in == nil {
		return nil
	}
	out := make([]ToolSpec, len(in.Items))
	for i, tool := range in.Items {
		out[i] = ToolSpec{
			Identity: toolIdentityFromProto(tool.GetIdentity()), Display: tool.GetDisplay(), Title: tool.GetTitle(), Description: tool.GetDescription(),
			MetadataSource: tool.GetMetadataSource(), Parameters: parametersFromProto(tool.GetParameters()), Constraints: constraintsFromProto(tool.GetConstraints()),
			Positionals: positionalsFromProto(tool.GetPositionals()), DryRun: dryRunFromProto(tool.GetDryRun()), Result: resultFromProto(tool.GetResult()),
			Pagination: paginationFromProto(tool.GetPagination()), RateLimit: rateLimitFromProto(tool.GetRateLimit()), Safety: safetyFromProto(tool.GetSafety()), Interface: interfaceFromProto(tool.GetInterface()),
			Selection: selectionFromProto(tool.GetSelection()), FieldProvenance: provenanceFromProto(tool.GetFieldProvenance()), Wait: waitFromProto(tool.GetWait()),
		}
	}
	return out
}

func parametersToProto(in []ParameterSpec) *schemacachepb.ParameterList {
	if in == nil {
		return nil
	}
	out := &schemacachepb.ParameterList{Items: make([]*schemacachepb.ParameterSpec, len(in))}
	for i, parameter := range in {
		out.Items[i] = &schemacachepb.ParameterSpec{
			Name: parameter.Name, Type: parameter.Type, Description: parameter.Description, Property: parameter.Property,
			Required: parameter.Required, CliRequired: parameter.CLIRequired, RequiredWhen: parameter.RequiredWhen,
			DefaultValue: bytesToProto(parameter.Default), InterfaceDefault: bytesToProto(parameter.InterfaceDefault), Example: bytesToProto(parameter.Example),
			Format: parameter.Format, Enum: stringsToProto(parameter.Enum), InterfaceDescription: parameter.InterfaceDescription,
			InterfaceType: parameter.InterfaceType, FieldProvenance: provenanceToProto(parameter.FieldProvenance),
			Aliases: stringsToProto(parameter.Aliases),
		}
		if contract.IsLocalSearchTimeUnion(parameter.AnyOf) {
			out.Items[i].StringAlternatives = &schemacachepb.StringAlternativeList{Items: []*schemacachepb.StringAlternative{
				{Assertion: &schemacachepb.StringAlternative_Format{Format: parameter.AnyOf[0].Format}},
				{Assertion: &schemacachepb.StringAlternative_Format{Format: parameter.AnyOf[1].Format}},
				{Assertion: &schemacachepb.StringAlternative_Pattern{Pattern: parameter.AnyOf[2].Pattern}},
			}}
		} else {
			out.Items[i].AnyOf = formatAlternativesToProto(parameter.AnyOf)
		}
	}
	return out
}

func parametersFromProto(in *schemacachepb.ParameterList) []ParameterSpec {
	if in == nil {
		return nil
	}
	out := make([]ParameterSpec, len(in.Items))
	for i, parameter := range in.Items {
		out[i] = ParameterSpec{
			Name: parameter.GetName(), Type: parameter.GetType(), Description: parameter.GetDescription(), Property: parameter.GetProperty(),
			Required: parameter.GetRequired(), CLIRequired: parameter.GetCliRequired(), RequiredWhen: parameter.GetRequiredWhen(),
			Default: bytesFromProto(parameter.GetDefaultValue()), InterfaceDefault: bytesFromProto(parameter.GetInterfaceDefault()), Example: bytesFromProto(parameter.GetExample()),
			Format: parameter.GetFormat(), Enum: stringsFromProto(parameter.GetEnum()), InterfaceDescription: parameter.GetInterfaceDescription(),
			InterfaceType: parameter.GetInterfaceType(), FieldProvenance: provenanceFromProto(parameter.GetFieldProvenance()),
			AnyOf: parameterAlternativesFromProto(parameter), Aliases: stringsFromProto(parameter.GetAliases()),
		}
	}
	return out
}

func parameterAlternativesFromProto(p *schemacachepb.ParameterSpec) []contract.FormatAlternative {
	if mixed := p.GetStringAlternatives(); mixed != nil {
		out := make([]contract.FormatAlternative, len(mixed.Items))
		for i, item := range mixed.Items {
			out[i] = contract.FormatAlternative{Format: item.GetFormat(), Pattern: item.GetPattern()}
		}
		return out
	}
	return formatAlternativesFromProto(p.GetAnyOf())
}

func formatAlternativesToProto(in []contract.FormatAlternative) *schemacachepb.StringList {
	if len(in) == 0 {
		return nil
	}
	values := make([]string, len(in))
	for i, alternative := range in {
		values[i] = alternative.Format
	}
	return &schemacachepb.StringList{Items: values}
}

func formatAlternativesFromProto(in *schemacachepb.StringList) []contract.FormatAlternative {
	if in == nil || len(in.Items) == 0 {
		return nil
	}
	out := make([]contract.FormatAlternative, len(in.Items))
	for i, value := range in.Items {
		out[i] = contract.FormatAlternative{Format: value}
	}
	return out
}

func toolIdentityToProto(in contract.ToolIdentitySpec) *schemacachepb.ToolIdentity {
	return &schemacachepb.ToolIdentity{
		ProductId: in.ProductID, SourceProductId: in.SourceProductID, Name: in.Name, CliName: in.CLIName,
		CanonicalPath: in.CanonicalPath, Path: in.Path, CliPath: in.CLIPath, PrimaryCliPath: in.PrimaryCLIPath,
		Group: in.Group, Aliases: stringsToProto(in.Aliases), IsAlias: in.IsAlias, Source: in.Source,
	}
}

func toolIdentityFromProto(in *schemacachepb.ToolIdentity) contract.ToolIdentitySpec {
	return contract.ToolIdentitySpec{
		ProductID: in.GetProductId(), SourceProductID: in.GetSourceProductId(), Name: in.GetName(), CLIName: in.GetCliName(),
		CanonicalPath: in.GetCanonicalPath(), Path: in.GetPath(), CLIPath: in.GetCliPath(), PrimaryCLIPath: in.GetPrimaryCliPath(),
		Group: in.GetGroup(), Aliases: stringsFromProto(in.GetAliases()), IsAlias: in.GetIsAlias(), Source: in.GetSource(),
	}
}

func constraintsToProto(in contract.RuntimeSchemaConstraints) *schemacachepb.Constraints {
	return &schemacachepb.Constraints{
		MutuallyExclusive: stringListsToProto(in.MutuallyExclusive), RequireOneOf: stringListsToProto(in.RequireOneOf), RequireTogether: stringListsToProto(in.RequireTogether),
	}
}

func constraintsFromProto(in *schemacachepb.Constraints) contract.RuntimeSchemaConstraints {
	if in == nil {
		return contract.RuntimeSchemaConstraints{}
	}
	return contract.RuntimeSchemaConstraints{
		MutuallyExclusive: stringListsFromProto(in.GetMutuallyExclusive()), RequireOneOf: stringListsFromProto(in.GetRequireOneOf()), RequireTogether: stringListsFromProto(in.GetRequireTogether()),
	}
}

func positionalsToProto(in []contract.RuntimeSchemaPositional) *schemacachepb.PositionalList {
	if in == nil {
		return nil
	}
	out := &schemacachepb.PositionalList{Items: make([]*schemacachepb.Positional, len(in))}
	for i, value := range in {
		out.Items[i] = &schemacachepb.Positional{Name: value.Name, Type: value.Type, Description: value.Description, Required: value.Required, Variadic: value.Variadic, Index: int64(value.Index)}
	}
	return out
}

func positionalsFromProto(in *schemacachepb.PositionalList) []contract.RuntimeSchemaPositional {
	if in == nil {
		return nil
	}
	out := make([]contract.RuntimeSchemaPositional, len(in.Items))
	for i, value := range in.Items {
		out[i] = contract.RuntimeSchemaPositional{Name: value.GetName(), Type: value.GetType(), Description: value.GetDescription(), Required: value.GetRequired(), Variadic: value.GetVariadic(), Index: int(value.GetIndex())}
	}
	return out
}

func dryRunToProto(in *contract.DryRunSpec) *schemacachepb.DryRun {
	if in == nil {
		return nil
	}
	return &schemacachepb.DryRun{PreviewKind: in.PreviewKind, RemoteReads: in.RemoteReads, Coverage: in.Coverage, LocalSideEffects: in.Clone().LocalSideEffects, SeparateCoverage: in.SeparateCoverage}
}

func dryRunFromProto(in *schemacachepb.DryRun) *contract.DryRunSpec {
	if in == nil {
		return nil
	}
	return &contract.DryRunSpec{PreviewKind: in.GetPreviewKind(), RemoteReads: in.GetRemoteReads(), Coverage: in.GetCoverage(), LocalSideEffects: copyOptional(in.LocalSideEffects), SeparateCoverage: in.GetSeparateCoverage()}
}

func waitToProto(in *contract.WaitSpec) (*schemacachepb.WaitSpec, error) {
	if in == nil {
		return nil, nil
	}
	var terminal *schemacachepb.WaitTerminalList
	if in.Terminal != nil {
		terminal = &schemacachepb.WaitTerminalList{Items: make([]*schemacachepb.WaitTerminalEntry, 0, len(in.Terminal))}
		for status, outcome := range in.Terminal {
			mapped, ok := resultOutcomeToProto(outcome)
			if !ok {
				return nil, fmt.Errorf("unsupported wait terminal outcome %q for status %q", outcome, status)
			}
			terminal.Items = append(terminal.Items, &schemacachepb.WaitTerminalEntry{Status: status, Outcome: mapped})
		}
		sort.Slice(terminal.Items, func(i, j int) bool { return terminal.Items[i].Status < terminal.Items[j].Status })
	}
	return &schemacachepb.WaitSpec{
		Mode: in.Mode, PollCommand: in.PollCommand, StatusQuery: in.StatusQuery,
		Terminal: terminal, PendingValues: in.PendingValues, EventKey: in.EventKey,
		MatchField: in.MatchField, ResourceQuery: in.ResourceQuery,
		DefaultTimeoutSecs: int32(in.DefaultTimeoutSecs),
	}, nil
}

func waitFromProto(in *schemacachepb.WaitSpec) *contract.WaitSpec {
	if in == nil {
		return nil
	}
	out := &contract.WaitSpec{
		Mode: in.GetMode(), PollCommand: in.GetPollCommand(), StatusQuery: in.GetStatusQuery(),
		PendingValues: in.GetPendingValues(), EventKey: in.GetEventKey(),
		MatchField: in.GetMatchField(), ResourceQuery: in.GetResourceQuery(),
		DefaultTimeoutSecs: int(in.GetDefaultTimeoutSecs()),
	}
	if in.GetTerminal() != nil {
		out.Terminal = make(map[string]contract.ResultOutcome, len(in.GetTerminal().GetItems()))
		for _, entry := range in.GetTerminal().GetItems() {
			out.Terminal[entry.GetStatus()] = resultOutcomeFromProto(entry.GetOutcome())
		}
	}
	return out
}

func resultToProto(in *contract.ResultSpec) (*schemacachepb.Result, error) {
	if in == nil {
		return nil, nil
	}
	outcomes := &schemacachepb.ResultOutcomeList{Items: make([]schemacachepb.ResultOutcome, len(in.Outcomes))}
	for i, outcome := range in.Outcomes {
		var ok bool
		outcomes.Items[i], ok = resultOutcomeToProto(outcome)
		if !ok {
			return nil, fmt.Errorf("unsupported outcome %q", outcome)
		}
	}
	out := &schemacachepb.Result{Outcomes: outcomes, DataSchema: bytesToProto(in.DataSchema), SensitivePaths: stringsToProto(in.SensitivePaths), EnvelopeShape: in.EnvelopeShape, DataRootPath: in.DataRootPath}
	for _, c := range in.Collections {
		out.Collections = append(out.Collections, &schemacachepb.ResultCollection{Path: c.Path})
	}
	return out, nil
}

func resultFromProto(in *schemacachepb.Result) *contract.ResultSpec {
	if in == nil {
		return nil
	}
	out := &contract.ResultSpec{DataSchema: bytesFromProto(in.GetDataSchema()), SensitivePaths: stringsFromProto(in.GetSensitivePaths())}
	out.EnvelopeShape, out.DataRootPath = in.GetEnvelopeShape(), in.GetDataRootPath()
	for _, c := range in.GetCollections() {
		out.Collections = append(out.Collections, contract.ResultCollectionSpec{Path: c.GetPath()})
	}
	if in.GetOutcomes() != nil {
		out.Outcomes = make([]contract.ResultOutcome, len(in.Outcomes.Items))
		for i, outcome := range in.Outcomes.Items {
			out.Outcomes[i] = resultOutcomeFromProto(outcome)
		}
	}
	return out
}

func resultOutcomeToProto(in contract.ResultOutcome) (schemacachepb.ResultOutcome, bool) {
	switch in {
	case contract.ResultOutcomeSuccess:
		return schemacachepb.ResultOutcome_RESULT_OUTCOME_SUCCESS, true
	case contract.ResultOutcomePending:
		return schemacachepb.ResultOutcome_RESULT_OUTCOME_PENDING, true
	case contract.ResultOutcomePartialFailure:
		return schemacachepb.ResultOutcome_RESULT_OUTCOME_PARTIAL_FAILURE, true
	case contract.ResultOutcomeFailure:
		return schemacachepb.ResultOutcome_RESULT_OUTCOME_FAILURE, true
	default:
		return schemacachepb.ResultOutcome_RESULT_OUTCOME_UNSPECIFIED, false
	}
}

func resultOutcomeFromProto(in schemacachepb.ResultOutcome) contract.ResultOutcome {
	switch in {
	case schemacachepb.ResultOutcome_RESULT_OUTCOME_SUCCESS:
		return contract.ResultOutcomeSuccess
	case schemacachepb.ResultOutcome_RESULT_OUTCOME_PENDING:
		return contract.ResultOutcomePending
	case schemacachepb.ResultOutcome_RESULT_OUTCOME_PARTIAL_FAILURE:
		return contract.ResultOutcomePartialFailure
	case schemacachepb.ResultOutcome_RESULT_OUTCOME_FAILURE:
		return contract.ResultOutcomeFailure
	default:
		return ""
	}
}

func paginationToProto(in *contract.PaginationSpec) *schemacachepb.Pagination {
	if in == nil {
		return nil
	}
	out := &schemacachepb.Pagination{Kind: in.Kind, CursorParameter: in.CursorParameter, MetaPath: in.MetaPath, EndpointExhaustedPath: in.EndpointExhaustedPath, NextTokenPath: in.NextTokenPath, CompletePath: in.CompletePath, PageSize: boundsToProto(in.PageSize)}
	if a := in.AutoPage; a != nil {
		out.AutoPage = &schemacachepb.AutoPageBounds{EnableParameter: a.EnableParameter, PageLimitParameter: a.PageLimitParameter, PageLimit: boundsToProto(a.PageLimit), MaxItemsParameter: a.MaxItemsParameter, MaxItems: boundsToProto(a.MaxItems)}
	}
	return out
}

func paginationFromProto(in *schemacachepb.Pagination) *contract.PaginationSpec {
	if in == nil {
		return nil
	}
	out := &contract.PaginationSpec{Kind: in.GetKind(), CursorParameter: in.GetCursorParameter(), MetaPath: in.GetMetaPath(), EndpointExhaustedPath: in.GetEndpointExhaustedPath(), NextTokenPath: in.GetNextTokenPath(), CompletePath: in.GetCompletePath(), PageSize: boundsFromProto(in.GetPageSize())}
	if a := in.GetAutoPage(); a != nil {
		out.AutoPage = &contract.AutoPageBounds{EnableParameter: a.EnableParameter, PageLimitParameter: a.PageLimitParameter, PageLimit: boundsFromProto(a.GetPageLimit()), MaxItemsParameter: a.MaxItemsParameter, MaxItems: boundsFromProto(a.GetMaxItems())}
	}
	return out
}

func safetyToProto(in contract.SafetySpec) *schemacachepb.Safety {
	return &schemacachepb.Safety{Effect: in.Effect, EffectSource: in.EffectSource, Risk: in.Risk, Confirmation: in.Confirmation, Idempotency: in.Idempotency}
}

func safetyFromProto(in *schemacachepb.Safety) contract.SafetySpec {
	return contract.SafetySpec{Effect: in.GetEffect(), EffectSource: in.GetEffectSource(), Risk: in.GetRisk(), Confirmation: in.GetConfirmation(), Idempotency: in.GetIdempotency()}
}

func interfaceToProto(in contract.InterfaceSpec) *schemacachepb.Interface {
	out := &schemacachepb.Interface{Mode: in.Mode, Availability: in.Availability, Reason: in.Reason}
	if in.Ref != nil {
		out.Ref = &schemacachepb.InterfaceRef{ProductId: in.Ref.ProductID, RpcName: in.Ref.RPCName}
	}
	return out
}

func interfaceFromProto(in *schemacachepb.Interface) contract.InterfaceSpec {
	if in == nil {
		return contract.InterfaceSpec{}
	}
	out := contract.InterfaceSpec{Mode: in.GetMode(), Availability: in.GetAvailability(), Reason: in.GetReason()}
	if in.GetRef() != nil {
		out.Ref = &contract.InterfaceRefSpec{ProductID: in.Ref.GetProductId(), RPCName: in.Ref.GetRpcName()}
	}
	return out
}

func selectionToProtoExact(in contract.SelectionSpec) (*schemacachepb.Selection, error) {
	dispositions, err := dispositionsToProto(in.ExampleDispositions)
	if err != nil {
		return nil, err
	}
	return &schemacachepb.Selection{
		AgentSummary: in.AgentSummary, AgentSummarySource: in.AgentSummarySource, UseWhen: stringsToProto(in.UseWhen), AvoidWhen: stringsToProto(in.AvoidWhen),
		Prerequisites: stringsToProto(in.Prerequisites), Tips: stringsToProto(in.Tips), WorkflowRefs: stringsToProto(in.WorkflowRefs), Examples: stringsToProto(in.Examples),
		ExampleDispositions: dispositions, Reviewed: boolToProto(in.Reviewed), SourceRefs: stringsToProto(in.SourceRefs), MetadataSource: in.MetadataSource,
	}, nil
}

func selectionFromProto(in *schemacachepb.Selection) contract.SelectionSpec {
	if in == nil {
		return contract.SelectionSpec{}
	}
	return contract.SelectionSpec{
		AgentSummary: in.GetAgentSummary(), AgentSummarySource: in.GetAgentSummarySource(), UseWhen: stringsFromProto(in.GetUseWhen()), AvoidWhen: stringsFromProto(in.GetAvoidWhen()),
		Prerequisites: stringsFromProto(in.GetPrerequisites()), Tips: stringsFromProto(in.GetTips()), WorkflowRefs: stringsFromProto(in.GetWorkflowRefs()), Examples: stringsFromProto(in.GetExamples()),
		ExampleDispositions: dispositionsFromProto(in.GetExampleDispositions()), Reviewed: boolFromProto(in.GetReviewed()), SourceRefs: stringsFromProto(in.GetSourceRefs()), MetadataSource: in.GetMetadataSource(),
	}
}

func dispositionsToProto(in []contract.ExampleDisposition) (*schemacachepb.ExampleDispositionList, error) {
	if in == nil {
		return nil, nil
	}
	out := &schemacachepb.ExampleDispositionList{Items: make([]*schemacachepb.ExampleDisposition, len(in))}
	for i, value := range in {
		mode, ok := dispositionModeToProto(value.Mode)
		if !ok {
			return nil, fmt.Errorf("unsupported disposition mode %q", value.Mode)
		}
		reason, ok := dispositionReasonToProto(value.ReasonCode)
		if !ok {
			return nil, fmt.Errorf("unsupported disposition reason code %q", value.ReasonCode)
		}
		out.Items[i] = &schemacachepb.ExampleDisposition{Index: intToProto(value.Index), Mode: mode, ReasonCode: reason, Reason: value.Reason, Reviewed: value.Reviewed}
	}
	return out, nil
}

func dispositionsFromProto(in *schemacachepb.ExampleDispositionList) []contract.ExampleDisposition {
	if in == nil {
		return nil
	}
	out := make([]contract.ExampleDisposition, len(in.Items))
	for i, value := range in.Items {
		out[i] = contract.ExampleDisposition{
			Index: intFromProto(value.GetIndex()), Mode: dispositionModeFromProto(value.GetMode()), ReasonCode: dispositionReasonFromProto(value.GetReasonCode()),
			Reason: value.GetReason(), Reviewed: value.GetReviewed(),
		}
	}
	return out
}

func dispositionModeToProto(in contract.ExampleDispositionMode) (schemacachepb.ExampleDispositionMode, bool) {
	switch in {
	case contract.ExampleDispositionModeContract:
		return schemacachepb.ExampleDispositionMode_EXAMPLE_DISPOSITION_MODE_CONTRACT, true
	case contract.ExampleDispositionModeDryRun:
		return schemacachepb.ExampleDispositionMode_EXAMPLE_DISPOSITION_MODE_DRY_RUN, true
	case contract.ExampleDispositionModeContractOnly:
		return schemacachepb.ExampleDispositionMode_EXAMPLE_DISPOSITION_MODE_CONTRACT_ONLY, true
	default:
		return schemacachepb.ExampleDispositionMode_EXAMPLE_DISPOSITION_MODE_UNSPECIFIED, false
	}
}

func dispositionModeFromProto(in schemacachepb.ExampleDispositionMode) contract.ExampleDispositionMode {
	switch in {
	case schemacachepb.ExampleDispositionMode_EXAMPLE_DISPOSITION_MODE_CONTRACT:
		return contract.ExampleDispositionModeContract
	case schemacachepb.ExampleDispositionMode_EXAMPLE_DISPOSITION_MODE_DRY_RUN:
		return contract.ExampleDispositionModeDryRun
	case schemacachepb.ExampleDispositionMode_EXAMPLE_DISPOSITION_MODE_CONTRACT_ONLY:
		return contract.ExampleDispositionModeContractOnly
	default:
		return ""
	}
}

func dispositionReasonToProto(in contract.ExampleDispositionReasonCode) (schemacachepb.ExampleDispositionReasonCode, bool) {
	switch in {
	case contract.ExampleDispositionReasonLocalState:
		return schemacachepb.ExampleDispositionReasonCode_EXAMPLE_DISPOSITION_REASON_CODE_LOCAL_STATE, true
	case contract.ExampleDispositionReasonStatefulPreflight:
		return schemacachepb.ExampleDispositionReasonCode_EXAMPLE_DISPOSITION_REASON_CODE_STATEFUL_PREFLIGHT, true
	default:
		return schemacachepb.ExampleDispositionReasonCode_EXAMPLE_DISPOSITION_REASON_CODE_UNSPECIFIED, false
	}
}

func dispositionReasonFromProto(in schemacachepb.ExampleDispositionReasonCode) contract.ExampleDispositionReasonCode {
	switch in {
	case schemacachepb.ExampleDispositionReasonCode_EXAMPLE_DISPOSITION_REASON_CODE_LOCAL_STATE:
		return contract.ExampleDispositionReasonLocalState
	case schemacachepb.ExampleDispositionReasonCode_EXAMPLE_DISPOSITION_REASON_CODE_STATEFUL_PREFLIGHT:
		return contract.ExampleDispositionReasonStatefulPreflight
	default:
		return ""
	}
}

func provenanceToProto(in map[string]contract.FieldProvenance) *schemacachepb.ProvenanceList {
	if in == nil {
		return nil
	}
	keys := sortedMapKeys(in)
	out := &schemacachepb.ProvenanceList{Items: make([]*schemacachepb.ProvenanceEntry, len(keys))}
	for i, key := range keys {
		value := in[key]
		out.Items[i] = &schemacachepb.ProvenanceEntry{Key: key, Value: &schemacachepb.FieldProvenance{
			Value: bytesToProto(value.Value), Source: value.Source, SourceRef: value.SourceRef, Precedence: value.Precedence,
			Resolution: value.Resolution, ReviewReason: value.ReviewReason, Candidates: candidatesToProto(value.Candidates), OverriddenCandidates: candidatesToProto(value.OverriddenCandidates),
		}}
	}
	return out
}

func provenanceFromProto(in *schemacachepb.ProvenanceList) map[string]contract.FieldProvenance {
	if in == nil {
		return nil
	}
	out := make(map[string]contract.FieldProvenance, len(in.Items))
	for _, entry := range in.Items {
		value := entry.GetValue()
		out[entry.GetKey()] = contract.FieldProvenance{
			Value: bytesFromProto(value.GetValue()), Source: value.GetSource(), SourceRef: value.GetSourceRef(), Precedence: value.GetPrecedence(),
			Resolution: value.GetResolution(), ReviewReason: value.GetReviewReason(), Candidates: candidatesFromProto(value.GetCandidates()), OverriddenCandidates: candidatesFromProto(value.GetOverriddenCandidates()),
		}
	}
	return out
}

func candidatesToProto(in []contract.FieldCandidateProvenance) *schemacachepb.CandidateList {
	if in == nil {
		return nil
	}
	out := &schemacachepb.CandidateList{Items: make([]*schemacachepb.FieldCandidate, len(in))}
	for i, value := range in {
		out.Items[i] = &schemacachepb.FieldCandidate{
			Value: bytesToProto(value.Value), Source: value.Source, SourceRef: value.SourceRef, Precedence: value.Precedence, ReviewReason: value.ReviewReason, Selected: boolToProto(value.Selected),
		}
	}
	return out
}

func candidatesFromProto(in *schemacachepb.CandidateList) []contract.FieldCandidateProvenance {
	if in == nil {
		return nil
	}
	out := make([]contract.FieldCandidateProvenance, len(in.Items))
	for i, value := range in.Items {
		out[i] = contract.FieldCandidateProvenance{
			Value: bytesFromProto(value.GetValue()), Source: value.GetSource(), SourceRef: value.GetSourceRef(), Precedence: value.GetPrecedence(), ReviewReason: value.GetReviewReason(), Selected: boolFromProto(value.GetSelected()),
		}
	}
	return out
}

func stringsToProto(in []string) *schemacachepb.StringList {
	if in == nil {
		return nil
	}
	return &schemacachepb.StringList{Items: cloneSlice(in)}
}

func stringsFromProto(in *schemacachepb.StringList) []string {
	if in == nil {
		return nil
	}
	out := make([]string, len(in.Items))
	copy(out, in.Items)
	return out
}

func stringListsToProto(in [][]string) *schemacachepb.StringListList {
	if in == nil {
		return nil
	}
	out := &schemacachepb.StringListList{Items: make([]*schemacachepb.StringList, len(in))}
	for i, item := range in {
		out.Items[i] = stringsToProto(item)
	}
	return out
}

func stringListsFromProto(in *schemacachepb.StringListList) [][]string {
	if in == nil {
		return nil
	}
	out := make([][]string, len(in.Items))
	for i, item := range in.Items {
		out[i] = stringsFromProto(item)
	}
	return out
}

func bytesToProto[T ~[]byte](in T) *schemacachepb.BytesValue {
	if in == nil {
		return nil
	}
	return &schemacachepb.BytesValue{Value: cloneBytes(in)}
}

func bytesFromProto(in *schemacachepb.BytesValue) json.RawMessage {
	if in == nil {
		return nil
	}
	out := make(json.RawMessage, len(in.Value))
	copy(out, in.Value)
	return out
}

func boolToProto(in *bool) *schemacachepb.BoolValue {
	if in == nil {
		return nil
	}
	return &schemacachepb.BoolValue{Value: *in}
}

func boolFromProto(in *schemacachepb.BoolValue) *bool {
	if in == nil {
		return nil
	}
	value := in.GetValue()
	return &value
}

func intToProto(in *int) *schemacachepb.IntValue {
	if in == nil {
		return nil
	}
	return &schemacachepb.IntValue{Value: int64(*in)}
}

func intFromProto(in *schemacachepb.IntValue) *int {
	if in == nil {
		return nil
	}
	value := int(in.GetValue())
	return &value
}

func sortedMapKeys[V any](in map[string]V) []string {
	keys := make([]string, 0, len(in))
	for key := range in {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func cloneProductExact(in ProductSpec) ProductSpec {
	out := in
	out.Tools = cloneSlice(in.Tools)
	for i := range out.Tools {
		out.Tools[i].Parameters = cloneSlice(out.Tools[i].Parameters)
		sort.SliceStable(out.Tools[i].Parameters, func(a, b int) bool { return out.Tools[i].Parameters[a].Name < out.Tools[i].Parameters[b].Name })
	}
	sort.SliceStable(out.Tools, func(i, j int) bool {
		if out.Tools[i].Identity.CanonicalPath != out.Tools[j].Identity.CanonicalPath {
			return out.Tools[i].Identity.CanonicalPath < out.Tools[j].Identity.CanonicalPath
		}
		return out.Tools[i].Identity.CLIPath < out.Tools[j].Identity.CLIPath
	})
	return out
}

func copyOptional[T any](v *T) *T {
	if v == nil {
		return nil
	}
	return new(*v)
}

func boundsToProto(b *contract.IntBoundsSpec) *schemacachepb.IntBounds {
	if b == nil {
		return nil
	}
	return &schemacachepb.IntBounds{Default: copyOptional(b.Default), Min: copyOptional(b.Min), Max: copyOptional(b.Max)}
}

func boundsFromProto(b *schemacachepb.IntBounds) *contract.IntBoundsSpec {
	if b == nil {
		return nil
	}
	return &contract.IntBoundsSpec{Default: copyOptional(b.Default), Min: copyOptional(b.Min), Max: copyOptional(b.Max)}
}

func rateLimitToProto(r *contract.RateLimitSpec) *schemacachepb.RateLimit {
	if r == nil {
		return nil
	}
	v := r.Clone()
	return &schemacachepb.RateLimit{MaxConcurrency: v.MaxConcurrency, RequestsPerSec: v.RequestsPerSec, Burst: v.Burst, MinIntervalMs: v.MinIntervalMS, Scope: v.Scope, RespectRetryAfter: v.RespectRetryAfter}
}

func rateLimitFromProto(r *schemacachepb.RateLimit) *contract.RateLimitSpec {
	if r == nil {
		return nil
	}
	return (&contract.RateLimitSpec{MaxConcurrency: r.MaxConcurrency, RequestsPerSec: r.RequestsPerSec, Burst: r.Burst, MinIntervalMS: r.MinIntervalMs, Scope: r.Scope, RespectRetryAfter: r.RespectRetryAfter}).Clone()
}
