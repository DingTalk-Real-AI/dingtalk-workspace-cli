// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
)

func TestCrossPlatformCoverageContextPublishedSourceUID(t *testing.T) {
	for _, tool := range []string{contextCompleteCreateTool, contextCompleteAddTool, contextFilePrepareTool} {
		t.Run(tool, func(t *testing.T) {
			itemProps := map[string]any{}
			schema := map[string]any{"type": "object", "properties": map[string]any{
				"sources": map[string]any{"type": "array", "items": map[string]any{"type": "object", "properties": itemProps}},
			}}
			source := map[string]any{}
			args := map[string]any{"sources": []any{source}}
			validate := contextPublishedInputValidator(tool)
			if err := validate(args, schema); err != nil {
				t.Fatalf("legacy manifest: %v", err)
			}
			source["sourceUid"] = json.Number("9223372036854775807")
			for _, oldType := range []string{"", "string"} {
				if oldType != "" {
					itemProps["sourceUid"] = map[string]any{"type": oldType}
				}
				var typed *apperrors.Error
				if err := validate(args, schema); !errors.As(err, &typed) || typed.Reason != "context_source_uid_contract_unavailable" ||
					typed.ExecutionStarted == nil || *typed.ExecutionStarted {
					t.Fatalf("missing or incompatible UID contract: %v", err)
				}
				hint := contextWriteRecoveryHint(newContextSourceAddCommand(&contextRuntime{}), "ec add-resource", typed)
				if !strings.Contains(hint, "尚未发出") || !strings.Contains(hint, "sourceUid") {
					t.Fatalf("pre-submit recovery guidance lost sourceUid: %s", hint)
				}
			}
			for _, numberType := range []string{"integer", "number"} {
				itemProps["sourceUid"] = map[string]any{"type": numberType}
				if err := validate(args, schema); err != nil {
					t.Fatalf("valid %s schema: %v", numberType, err)
				}
			}
		})
	}
}

func TestCrossPlatformCoverageContextPublishedDateTimeFields(t *testing.T) {
	// Input shapes from the production MCP 10780 tools/list capture on 2026-11-13.
	raw, err := os.ReadFile("testdata/context_published_10780_input_schemas.json")
	if err != nil {
		t.Fatal(err)
	}
	var snapshot struct {
		Tools []struct {
			Name        string
			InputSchema map[string]any
		}
	}
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		t.Fatal(err)
	}
	extraArgs := map[string]string{
		contextCompleteCreateTool: `{"name":"fixture","idempotencyKey":"fixture"}`,
		contextFilePrepareTool:    `{"idempotencyKey":"fixture","files":[]}`,
		contextCompleteAddTool:    `{"contextSetId":"fixture","expectedGeneration":7,"idempotencyKey":"fixture"}`,
		contextSetCreateTool:      `{"name":"fixture","idempotencyKey":"fixture"}`,
		contextSourceValidateTool: `{}`,
		contextSourceAddTool:      `{"expectedGeneration":7,"idempotencyKey":"fixture"}`,
	}
	for _, tool := range snapshot.Tools {
		initial, ok := extraArgs[tool.Name]
		if !ok {
			continue
		}
		t.Run(tool.Name, func(t *testing.T) {
			before, err := json.Marshal(tool.InputSchema)
			if err != nil {
				t.Fatal(err)
			}
			var args map[string]any
			if err := json.Unmarshal([]byte(initial), &args); err != nil {
				t.Fatal(err)
			}
			rangeArgs := map[string]any{
				"calendarId": "calendar-fixture", "startDateTime": "2026-11-18T09:30:00+08:00", "endDateTime": "2026-11-18T10:00:00+08:00",
			}
			archive := map[string]any{"resourceDomain": "CALENDAR", "calendarRanges": []any{rangeArgs}}
			source := map[string]any{"sourceType": "FEISHU_ARCHIVE", "platform": "FEISHU", "feishuArchive": archive}
			item := source
			switch tool.Name {
			case contextSetCreateTool, contextSourceValidateTool, contextSourceAddTool:
				item = map[string]any{"clientItemId": "item-fixture", "source": source}
			}
			args["sources"] = []any{item}

			validate := contextPublishedInputValidator(tool.Name)
			if err := validate(args, tool.InputSchema); err != nil {
				t.Fatalf("valid RFC3339 dates: %v", err)
			}
			rangeArgs["endDateTime"] = "2026-11-18T10:00:00"
			if err := validate(args, tool.InputSchema); err == nil || !strings.Contains(err.Error(), "endDateTime must be a valid RFC3339") {
				t.Fatalf("invalid calendar date accepted or misclassified: %v", err)
			}
			rangeArgs["endDateTime"] = "2026-11-18T10:00:00+08:00"
			archive["startDateTime"] = "2026-11-18"
			if err := validate(args, tool.InputSchema); err == nil || !strings.Contains(err.Error(), "feishuArchive.startDateTime must be a valid RFC3339") {
				t.Fatalf("invalid archive date accepted or misclassified: %v", err)
			}
			after, err := json.Marshal(tool.InputSchema)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(before, after) {
				t.Fatal("validation mutated the discovered schema")
			}
		})
	}
}

func TestCrossPlatformCoverageContextPublishedDateTimeRejectsOtherFormats(t *testing.T) {
	for _, tc := range []struct {
		name, tool, field, fieldType, format string
	}{
		{"unknown-format", contextMemberGrantTool, "expiresAt", "string", "uri"},
		{"wrong-type", contextMemberGrantTool, "expiresAt", "integer", "date-time"},
		{"unreviewed-field", contextMemberGrantTool, "unknownAt", "string", "date-time"},
		{"unreviewed-tool", "context_set_metadata_get", "expiresAt", "string", "date-time"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			schema := map[string]any{"type": "object", "properties": map[string]any{
				"members": map[string]any{"type": "array", "items": map[string]any{"type": "object", "properties": map[string]any{
					tc.field: map[string]any{"type": tc.fieldType, "format": tc.format},
				}}},
			}}
			err := contextPublishedInputValidator(tc.tool)(nil, schema)
			if err == nil || !strings.Contains(err.Error(), `unsupported JSON Schema keyword "format"`) {
				t.Fatalf("expected strict rejection, got %v", err)
			}
		})
	}
}

func TestCrossPlatformCoverageContextPublishedSpaceToolsRequireAdvertisedTenant(t *testing.T) {
	for _, tool := range []string{contextCompleteCreateTool, contextSetMetadataTool, "context_set_runtime_get"} {
		t.Run(tool, func(t *testing.T) {
			properties := map[string]any{"spaceType": map[string]any{"type": "string"}}
			schema := map[string]any{"type": "object", "properties": properties}
			validate := contextPublishedInputValidator(tool)
			if err := validate(nil, schema); err != nil {
				t.Fatalf("legacy request failed against legacy schema: %v", err)
			}
			args := map[string]any{"tenantId": "ek"}
			if err := validate(args, schema); err == nil || !strings.Contains(err.Error(), "请求尚未发送") {
				t.Fatalf("explicit selector must not use a legacy schema: %v", err)
			}
			properties["tenantId"] = map[string]any{"type": "string", "enum": []any{"ec", "ek"}}
			if err := validate(args, schema); err != nil {
				t.Fatalf("enterprise tenant is advertised: %v", err)
			}
			args["tenantId"] = "pc"
			if err := validate(args, schema); err == nil {
				t.Fatal("personal tenant was accepted by a schema that does not advertise it")
			}
			delete(properties["tenantId"].(map[string]any), "enum")
			if err := validate(args, schema); err != nil {
				t.Fatalf("normalized OpenDev string field is advertised: %v", err)
			}
		})
	}
}

func TestCrossPlatformCoverageContextPublishedListSpacesRequiresAdvertisedSpaceType(t *testing.T) {
	properties := map[string]any{"pageSize": map[string]any{"type": "integer"}}
	schema := map[string]any{"type": "object", "properties": properties}
	validate := contextPublishedInputValidator(contextSetListTool)
	if err := validate(map[string]any{"pageSize": 20}, schema); err != nil {
		t.Fatalf("unfiltered list_spaces should pass legacy schema: %v", err)
	}
	if err := validate(map[string]any{"spaceType": "PERSONAL"}, schema); err == nil || !strings.Contains(err.Error(), "spaceType") {
		t.Fatalf("expected unadvertised spaceType rejection, got %v", err)
	}
	properties["spaceType"] = map[string]any{"type": "string", "enum": []any{"PERSONAL", "TEAM"}}
	if err := validate(map[string]any{"spaceType": "PERSONAL"}, schema); err != nil {
		t.Fatalf("advertised PERSONAL should pass: %v", err)
	}
	if err := validate(map[string]any{"spaceType": "ENTERPRISE"}, schema); err == nil {
		t.Fatal("unadvertised ENTERPRISE enum value should be rejected")
	}
	delete(properties["spaceType"].(map[string]any), "enum")
	if err := validate(map[string]any{"spaceType": "ENTERPRISE"}, schema); err != nil {
		t.Fatalf("normalized string spaceType should pass: %v", err)
	}
}

func TestCrossPlatformCoverageContextPublishedLearningMethodsRequireAdvertisedContract(t *testing.T) {
	properties := map[string]any{"name": map[string]any{"type": "string"}}
	schema := map[string]any{"type": "object", "properties": properties, "required": []any{"name"}}
	validate := contextPublishedInputValidator(contextCompleteCreateTool)
	args := map[string]any{"name": "fixture", "learningMethods": []any{"wiki", "emb"}}
	var typed *apperrors.Error
	err := validate(args, schema)
	if !errors.As(err, &typed) || typed.Reason != "context_learning_methods_contract_unavailable" ||
		typed.ExecutionStarted == nil || *typed.ExecutionStarted {
		t.Fatalf("old schema did not refuse the write: %v", err)
	}
	err = contextUploadRecoveryError(err, "file_create_space", true, "", "", "")
	if !errors.As(err, &typed) || typed.Details["write_request_sent"] != false || typed.ExecutionStarted == nil || *typed.ExecutionStarted {
		t.Fatalf("old schema error incorrectly reported a file write: %v", err)
	}
	properties["learningMethods"] = map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
	if err := validate(args, schema); err != nil {
		t.Fatalf("new schema rejected Wiki and RAG: %v", err)
	}
}
