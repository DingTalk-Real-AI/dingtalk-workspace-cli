// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"fmt"
	"maps"
	"slices"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/mcpschema"
)

const (
	contextMemberGrantTool = "context_set_member_grant"
	contextFilePrepareTool = "context_file_prepare"
	contextArrayItem       = "[]"
)

var (
	contextGrantDateTimePaths         = [][]string{{"members", contextArrayItem, "expiresAt"}}
	contextDirectSourceDateTimePaths  = contextSourceDateTimePaths([]string{"sources", contextArrayItem, "feishuArchive"})
	contextWrappedSourceDateTimePaths = contextSourceDateTimePaths([]string{"sources", contextArrayItem, "source", "feishuArchive"})
)

func contextSourceDateTimePaths(archive []string) [][]string {
	return [][]string{
		slices.Concat(archive, []string{"startDateTime"}),
		slices.Concat(archive, []string{"calendarRanges", contextArrayItem, "startDateTime"}),
		slices.Concat(archive, []string{"calendarRanges", contextArrayItem, "endDateTime"}),
	}
}

func contextPublishedInputValidator(tool string) func(map[string]any, map[string]any) error {
	var reviewedPaths [][]string
	switch tool {
	case contextMemberGrantTool:
		reviewedPaths = contextGrantDateTimePaths
	case contextCompleteCreateTool, contextCompleteAddTool, contextFilePrepareTool:
		reviewedPaths = contextDirectSourceDateTimePaths
	case contextSetCreateTool, contextSourceAddTool, contextSourceValidateTool:
		reviewedPaths = contextWrappedSourceDateTimePaths
	}

	return func(args, schema map[string]any) error {
		switch tool {
		case contextCompleteCreateTool, contextCompleteAddTool, contextFilePrepareTool:
			if contextHasSourceUID(args) && !contextPublishedSupportsSourceUID(schema) {
				return apperrors.NewDiscovery("当前发布的 MCP 工具未声明来源成员字段 sourceUid，请求尚未发送",
					apperrors.WithReason("context_source_uid_contract_unavailable"),
					apperrors.WithExecutionStarted(false),
					apperrors.WithHint("使用已上架并支持 sourceUid 的 MCP 版本后，再提交原来源清单。"))
			}
		}
		if tool == contextSpaceUpgradeTool {
			properties, _ := schema["properties"].(map[string]any)
			id, _ := properties["contextSetId"].(map[string]any)
			methods, _ := properties["learningMethods"].(map[string]any)
			item, _ := methods["items"].(map[string]any)
			if id["type"] != "string" || methods["type"] != "array" || item["type"] != "string" {
				return contextUpgradeContractUnavailable()
			}
		}
		if tenant, _ := args["tenantId"].(string); tenant != "" && !contextPublishedSupportsTenant(schema, tenant) {
			return apperrors.NewDiscovery("已发布的知识空间工具未声明所选空间类型，请求尚未发送",
				apperrors.WithReason("context_space_type_contract_unavailable"))
		}
		if spaceType, _ := args["spaceType"].(string); tool == contextSetListTool && spaceType != "" && !contextPublishedSupportsSpaceType(schema, spaceType) {
			return apperrors.NewDiscovery("已发布的 list_spaces 工具未声明 spaceType 筛选参数，请求尚未发送",
				apperrors.WithReason("context_space_type_contract_unavailable"),
				apperrors.WithExecutionStarted(false),
				apperrors.WithHint("使用已发布支持 spaceType 的 MCP 10780 版本后，再按空间类型筛选。"))
		}
		if _, selected := args["learningMethods"]; tool == contextCompleteCreateTool && selected {
			properties, _ := schema["properties"].(map[string]any)
			field, _ := properties["learningMethods"].(map[string]any)
			items, _ := field["items"].(map[string]any)
			if field["type"] != "array" || items["type"] != "string" {
				return apperrors.NewDiscovery("当前 MCP 版本尚未开放知识空间学习方式，请求尚未发送",
					apperrors.WithReason("context_learning_methods_contract_unavailable"),
					apperrors.WithExecutionStarted(false),
					apperrors.WithHint("使用已上架并支持学习方式的 MCP 版本后再创建。"))
			}
		}
		if _, selected := args[contextWikiRulesKey]; selected && (tool == contextCompleteCreateTool || tool == contextSetProfileUpdateTool) {
			properties, _ := schema["properties"].(map[string]any)
			field, _ := properties[contextWikiRulesKey].(map[string]any)
			if field["type"] != "object" {
				return apperrors.NewDiscovery("当前发布的 MCP 版本尚未开放 Wiki 学习规则对象，请求尚未发送",
					apperrors.WithReason("context_wiki_learning_instructions_contract_unavailable"),
					apperrors.WithExecutionStarted(false),
					apperrors.WithHint("使用已上架并支持 Wiki 学习规则对象的 MCP 版本后再提交。"))
			}
		}
		var formats [][]string
		for _, path := range reviewedPaths {
			var adapted bool
			schema, adapted = contextAdaptDateTimeSchema(schema, path)
			if adapted {
				formats = append(formats, path)
			}
		}
		if err := mcpschema.ValidateInputSchema(args, schema); err != nil {
			return err
		}
		for _, path := range formats {
			if err := contextValidateDateTimeValue(args, path, "$"); err != nil {
				return err
			}
		}
		return nil
	}
}

func contextHasSourceUID(args map[string]any) bool {
	sources, _ := args["sources"].([]any)
	for _, entry := range sources {
		source, _ := entry.(map[string]any)
		if source["sourceUid"] != nil {
			return true
		}
	}
	return false
}

func contextPublishedSupportsSourceUID(schema map[string]any) bool {
	properties, _ := schema["properties"].(map[string]any)
	sources, _ := properties["sources"].(map[string]any)
	items, _ := sources["items"].(map[string]any)
	sourceProperties, _ := items["properties"].(map[string]any)
	field, _ := sourceProperties["sourceUid"].(map[string]any)
	return field["type"] == "integer" || field["type"] == "number"
}

func contextPublishedSupportsTenant(schema map[string]any, tenant string) bool {
	properties, _ := schema["properties"].(map[string]any)
	field, _ := properties["tenantId"].(map[string]any)
	if field["type"] != "string" {
		return false
	}
	values, declaresEnum := field["enum"]
	if !declaresEnum {
		// OpenDev normalizes the string field and enforces the values in its
		// parameter mapping. A legacy schema does not have this field at all.
		return true
	}
	allowed, ok := values.([]any)
	return ok && slices.Contains(allowed, any(tenant))
}

func contextPublishedSupportsSpaceType(schema map[string]any, spaceType string) bool {
	properties, _ := schema["properties"].(map[string]any)
	field, _ := properties["spaceType"].(map[string]any)
	if field["type"] != "string" {
		return false
	}
	values, declaresEnum := field["enum"]
	if !declaresEnum {
		return true
	}
	allowed, ok := values.([]any)
	return ok && slices.Contains(allowed, any(spaceType))
}

// Copy only the path to a reviewed format. Keep the discovered schema intact
// for the digest and let the shared validator check the rest of the schema.
func contextAdaptDateTimeSchema(schema map[string]any, path []string) (map[string]any, bool) {
	if len(path) == 0 {
		if schema["format"] != "date-time" || schema["type"] != "string" {
			return schema, false
		}
		adapted := maps.Clone(schema)
		delete(adapted, "format")
		return adapted, true
	}

	field := path[0]
	if field == contextArrayItem {
		items, _ := schema["items"].(map[string]any)
		adapted, ok := contextAdaptDateTimeSchema(items, path[1:])
		if !ok {
			return schema, false
		}
		result := maps.Clone(schema)
		result["items"] = adapted
		return result, true
	}

	properties, _ := schema["properties"].(map[string]any)
	property, _ := properties[field].(map[string]any)
	adapted, ok := contextAdaptDateTimeSchema(property, path[1:])
	if !ok {
		return schema, false
	}
	result := maps.Clone(schema)
	properties = maps.Clone(properties)
	properties[field] = adapted
	result["properties"] = properties
	return result, true
}

func contextValidateDateTimeValue(value any, path []string, argumentPath string) error {
	if len(path) == 0 {
		if date, ok := value.(string); ok {
			if _, err := time.Parse(time.RFC3339Nano, date); err != nil {
				return apperrors.NewValidation(
					fmt.Sprintf("input schema validation failed: %s must be a valid RFC3339 date-time", argumentPath),
					apperrors.WithReason("mcp_input_schema_validation_failed"),
				)
			}
		}
		return nil
	}

	field := path[0]
	if field == contextArrayItem {
		items, _ := value.([]any)
		for i, item := range items {
			if err := contextValidateDateTimeValue(item, path[1:], fmt.Sprintf("%s[%d]", argumentPath, i)); err != nil {
				return err
			}
		}
		return nil
	}
	object, _ := value.(map[string]any)
	return contextValidateDateTimeValue(object[field], path[1:], argumentPath+"."+field)
}
