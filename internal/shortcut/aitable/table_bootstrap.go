// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package aitable

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/aitablenavigation"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/aitableprotocol"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
)

var TableBootstrap = shortcut.Shortcut{
	OutputRollout: output.RolloutUnifiedActive,
	Service:       "aitable",
	Command:       "+table-bootstrap",
	Product:       serverMain,
	Description:   "在已有 Base 中一次创建数据表和字段，自动分片并读回验证",
	Intent:        "当你已有 baseId、需要新增一张带完整字段结构的数据表时使用；替代 table create 后连续 field create 和手工验证。",
	Risk:          shortcut.RiskWrite,
	Safety: contract.SafetySpec{
		Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "non_idempotent",
	},
	Contract: aitableCompositeContractWithResult(
		"+table-bootstrap",
		"在已有 Base 中一次创建数据表和字段，自动分片并读回验证",
		"当你已有 baseId、需要新增一张带完整字段结构的数据表时使用；替代 table create 后连续 field create 和手工验证。",
		"需要同时新建 Base 用 +base-bootstrap；复制现有表用 +table-copy；只补字段用 field create",
		`dws aitable +table-bootstrap --base-id BASE_ID --name "任务" --fields '[{"fieldName":"标题","type":"text"}]'`,
		aitableTableBootstrapResultSpec(),
	),
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "目标 Base ID", Required: true},
		{Name: "name", Type: shortcut.FlagString, Desc: "新数据表名称", Required: true},
		{Name: "fields", Type: shortcut.FlagString, Desc: "字段结构 JSON 数组；字段对象使用 fieldName/type/config，可选 description/aiConfig", Required: true},
	},
	Tips: []string{
		`dws aitable +table-bootstrap --base-id BASE_ID --name "任务" --fields '[{"fieldName":"标题","type":"text"}]'`,
	},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return executeTableBootstrap(rt)
	},
}

type createdTableStructure struct {
	TableID    string
	Fields     []map[string]any
	Warnings   []string
	Navigation map[string]any
}

var bootstrapFieldAllowedKeys = map[string]bool{
	"fieldName":   true,
	"type":        true,
	"config":      true,
	"description": true,
	"aiConfig":    true,
}

func validateBootstrapField(raw any, path string) (string, error) {
	field, ok := raw.(map[string]any)
	if !ok {
		return "", fmt.Errorf("%s 必须是 JSON 对象", path)
	}
	unknown := make([]string, 0)
	for key := range field {
		if !bootstrapFieldAllowedKeys[key] {
			unknown = append(unknown, key)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return "", fmt.Errorf("%s 包含未知属性 %q；只允许 fieldName、type、config、description、aiConfig", path, unknown[0])
	}

	name, ok := field["fieldName"].(string)
	name = strings.TrimSpace(name)
	fieldType, typeOK := field["type"].(string)
	if !ok || name == "" || !typeOK || strings.TrimSpace(fieldType) == "" {
		return "", fmt.Errorf("%s 必须包含非空字符串 fieldName 和 type", path)
	}
	if err := aitableprotocol.ValidateFieldName(field["fieldName"].(string)); err != nil {
		return "", fmt.Errorf("%s.fieldName: %w", path, err)
	}
	if config, exists := field["config"]; exists {
		if _, ok := config.(map[string]any); !ok {
			return "", fmt.Errorf("%s.config 必须是 JSON 对象", path)
		}
	}
	if raw, exists := field["aiConfig"]; exists {
		cfg, ok := raw.(map[string]any)
		if !ok {
			return "", fmt.Errorf("%s.aiConfig 必须是 JSON 对象", path)
		}
		// Shared with create_fields, which supports builtin configurations.
		// create_table capability checks run separately before any writes.
		if cfg["type"] != "builtin" {
			prompt, ok := cfg["prompt"].([]any)
			if !ok || len(prompt) == 0 {
				return "", fmt.Errorf("%s.aiConfig.prompt 必须是非空片段数组", path)
			}
			for _, raw := range prompt {
				part, ok := raw.(map[string]any)
				if !ok {
					return "", fmt.Errorf("%s.aiConfig.prompt 片段必须是对象", path)
				}
				switch part["type"] {
				case "text":
					if stringValue(part, "value") == "" {
						return "", fmt.Errorf("prompt text 片段需要 value")
					}
				case "fieldRef":
					if stringValue(part, "fieldId") == "" {
						return "", fmt.Errorf("prompt fieldRef 片段需要 fieldId")
					}
				default:
					return "", fmt.Errorf("prompt 片段 type 只支持 text/fieldRef")
				}
			}
			expected := map[string]string{"text": "text", "select": "singleSelect", "multiSelect": "multipleSelect", "number": "number", "currency": "currency", "image": "attachment", "video": "attachment"}[stringValue(cfg, "outputType")]
			if expected == "" || expected != fieldType {
				return "", fmt.Errorf("%s.aiConfig.outputType 与字段 type 不匹配", path)
			}
		}
	}
	if description, exists := field["description"]; exists {
		if _, ok := description.(string); !ok {
			return "", fmt.Errorf("%s.description 必须是字符串", path)
		}
	}
	return name, nil
}

// createTableFormatterTypes mirrors the MCP field-config check: formatter is
// accepted only on these types. The server checks it inside create_table,
// after +base-bootstrap has already created the Base, so rejecting it here
// avoids leaving an empty Base behind.
var createTableFormatterTypes = map[string]bool{"number": true, "currency": true, "date": true, "progress": true, "formula": true}

// create_table does not accept builtin aiConfig or object output. Keep that
// capability on create_fields/update_field, including the legacy config shape.
func validateCreateTableCapabilities(fields []any, path string) error {
	for index, raw := range fields {
		field, _ := raw.(map[string]any)
		aiConfig, _ := field["aiConfig"].(map[string]any)
		config, _ := field["config"].(map[string]any)
		decorator, _ := config["decoratorConfigs"].(map[string]any)
		if field["type"] == "object" || aiConfig["type"] == "builtin" || decorator["type"] == "builtin" {
			return fmt.Errorf("%s[%d] 的 builtin 配置或 object 字段不支持组合建表；请先创建普通表，再用 field create 或 field update 配置内置 AI 字段", path, index)
		}
		if fieldType, _ := field["type"].(string); config != nil && !createTableFormatterTypes[fieldType] {
			if _, exists := config["formatter"]; exists {
				return fmt.Errorf("%s[%d].config.formatter 不适用于 type=%s；只有 number、currency、date、progress、formula 支持 formatter，createdTime 等系统字段不传 config", path, index, fieldType)
			}
		}
	}
	return nil
}

func parseBootstrapFields(raw string) ([]any, error) {
	value, err := parseJSONAny("fields", raw)
	if err != nil {
		return nil, tableBootstrapValidation(fmt.Sprintf("--fields 不是合法 JSON 数组：%v", err))
	}
	fields, ok := value.([]any)
	if !ok {
		return nil, tableBootstrapValidation("--fields 必须是 JSON 数组")
	}
	if len(fields) > 100 {
		return nil, tableBootstrapValidation("--fields 最多接受 100 个字段")
	}
	seen := map[string]bool{}
	for index, rawField := range fields {
		name, err := validateBootstrapField(rawField, fmt.Sprintf("--fields[%d]", index))
		if err != nil {
			return nil, tableBootstrapValidation(err.Error())
		}
		if seen[name] {
			return nil, tableBootstrapValidation(fmt.Sprintf("--fields[%d].fieldName %q 不能重复", index, name))
		}
		seen[name] = true
	}
	return fields, nil
}

func tableBootstrapValidation(message string) error {
	return apperrors.NewValidation(message,
		apperrors.WithHint("字段对象使用 fieldName/type/config，可选 description/aiConfig；已知参数时直接执行，不需要先调用 --help"),
		apperrors.WithActions(`dws aitable +table-bootstrap --base-id BASE_ID --name "任务" --fields '[{"fieldName":"标题","type":"text"}]'`),
		apperrors.WithAvailableFlags("base-id", "name", "fields"),
	)
}

// executeTableBootstrap publishes navigation only after the new table and its
// declared fields pass independent readback; failures retain the recovery ID.
func executeTableBootstrap(rt *shortcut.RuntimeContext) error {
	fields, err := parseBootstrapFields(rt.Str("fields"))
	if err != nil {
		return err
	}
	if err := validateCreateTableCapabilities(fields, "--fields"); err != nil {
		return tableBootstrapValidation(err.Error())
	}
	baseID, tableName := rt.Str("base-id"), rt.Str("name")
	result := newCompositeResult("table_bootstrap")
	result.RequestedCount = len(fields)
	result.Resolved = map[string]any{"baseId": baseID, "tableName": tableName}
	result.Plan = []compositeStep{{Index: 1, Name: "create and verify table", Tool: "create_table", Status: "planned", Count: len(fields)}}
	if rt.DryRun() {
		result.Status = "planned"
		result.Executed = false
		return rt.Output(result)
	}

	created, err := createAndVerifyTableStructure(rt, baseID, tableName, fields)
	result.Warnings = append(result.Warnings, created.Warnings...)
	if created.TableID != "" {
		result.Resolved["tableId"] = created.TableID
		result.KnownEffects = append(result.KnownEffects, map[string]any{"tool": "create_table", "baseId": baseID, "tableId": created.TableID, "name": tableName})
		result.NextCommand = aitableRecoveryCommand("dws", "aitable", "+table-get", "--base-id", baseID, "--table-id", created.TableID, "--format", "json")
	}
	if err != nil {
		if created.TableID == "" {
			var rejection *helpers.CLIError
			// create_table preserves this exact code for a parameter rejection before creation.
			if errors.As(err, &rejection) && rejection.Code == helpers.CodeMCPToolError && rejection.ServerCode == "InvalidArgument" {
				return apperrors.NewAPI("Table creation was rejected due to invalid arguments",
					apperrors.WithReason("invalid_argument"),
					apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: rejection.ServerCode}),
					apperrors.WithRetryable(false))
			}
			result.Status = "unknown"
			result.Checkpoint = map[string]any{"step": "resolve table by exact name before retrying", "baseId": baseID, "tableName": tableName}
		} else {
			result.Status = "partial_success"
			result.Checkpoint = map[string]any{"step": "verify or repair table fields", "baseId": baseID, "tableId": created.TableID}
		}
		return compositeError(result, err, false)
	}

	result.CompletedCount = len(fields)
	result.CompletedSteps = []compositeStep{{Index: 1, Name: "create and verify table", Tool: "create_table", Status: "completed", Count: len(fields), Result: map[string]any{"tableId": created.TableID, "fieldCount": len(created.Fields)}}}
	result.Verification = map[string]any{"status": "verified", "baseId": baseID, "tableId": created.TableID, "fieldCount": len(created.Fields)}
	result.Result = map[string]any{"baseId": baseID, "tableId": created.TableID, "tableName": tableName, "fields": created.Fields}
	aitablenavigation.Preserve(result.Result, created.Navigation)
	result.NextCommand = ""
	return rt.Output(result)
}

// createAndVerifyTableStructure creates once, reads back the returned ID and
// fields, and retains server navigation without another request. Navigation
// never substitutes for table identity or field-structure verification.
func createAndVerifyTableStructure(rt *shortcut.RuntimeContext, baseID, tableName string, fields []any) (createdTableStructure, error) {
	created := createdTableStructure{}
	initialEnd := minInt(15, len(fields))
	createData, err := rt.CallMCPWriteDataStrict(serverMain, "create_table", map[string]any{
		"baseId": baseID, "tableName": tableName, "fields": fields[:initialEnd],
	})
	created.TableID = findStringByKeys(createData, "tableId", "sheetId")
	if err != nil || created.TableID == "" {
		if err == nil {
			err = fmt.Errorf("create_table response is missing tableId")
		}
		return created, err
	}
	for offset := initialEnd; offset < len(fields); offset += 15 {
		end := minInt(offset+15, len(fields))
		if _, fieldErr := rt.CallMCPWriteDataStrict(serverMain, "create_fields", map[string]any{
			"baseId": baseID, "tableId": created.TableID, "fields": fields[offset:end],
		}); fieldErr != nil {
			created.Warnings = append(created.Warnings, fmt.Sprintf("create_fields offset %d returned an error; final read-back decides success: %v", offset, fieldErr))
		}
	}
	table, readFields, err := readCreatedTableEventually(rt, baseID, created.TableID)
	if table == nil {
		return created, err
	}
	// Readback navigation wins per key. Older readers can omit it, in which
	// case only server-provided creation navigation fills the missing keys.
	// Explicit null/empty readback values are preserved rather than replaced.
	created.Navigation = map[string]any{}
	aitablenavigation.Preserve(created.Navigation, table)
	aitablenavigation.Preserve(created.Navigation, parityResponseObject(createData))
	created.Fields = readFields
	if err == nil {
		err = verifyDeclaredFieldStructures(created.Fields, fields)
	}
	if err != nil {
		return created, err
	}
	return created, nil
}
