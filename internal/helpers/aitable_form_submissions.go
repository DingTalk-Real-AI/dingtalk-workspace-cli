// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package helpers

import (
	"encoding/json"
	"strconv"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/i18n"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

func newAitableFormSubmissionsCommand() *cobra.Command {
	description := i18n.T("只读查询本人可查看的表单提交记录。仅支持允许查看提交记录的普通登录表单。仅最近一次模式最多返回一条且不提供游标。空页仍可能返回 nextCursor，翻页时保持同一表单和收集期。")
	return NewLeafCommand(LeafSpec{
		Use:           "submissions",
		Short:         i18n.T("查看本人表单提交历史"),
		Long:          description,
		Tool:          "list_my_form_submissions",
		Safety:        aitableSafetyRead(),
		OutputRollout: output.RolloutUnifiedActive,
		Flags: []LeafFlag{
			{Name: "base-id", Bind: "baseId", Required: true, Trim: true, Usage: "Base ID"},
			{Name: "table-id", Bind: "tableId", Required: true, Trim: true, Usage: i18n.T("数据表 ID")},
			{Name: "view-id", Bind: "viewId", Required: true, Trim: true, Usage: i18n.T("表单视图 ID")},
			{Name: "collection-task-id", Bind: "collectionTaskId", OmitEmpty: true, Usage: i18n.T("指定收集期的 ID（正整数字符串）")},
			{Name: "cursor", Bind: "cursor", OmitEmpty: true, Usage: i18n.T("同一表单及收集期返回的 nextCursor")},
			{Name: "limit", Bind: "limit", Kind: LeafInt, Usage: i18n.T("每页 1 至 100 条，省略时服务端默认 50 条")},
		},
		Validate: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed("limit") {
				limit, _ := cmd.Flags().GetInt("limit")
				if limit < 1 || limit > 100 {
					return apperrors.NewValidation(i18n.T("--limit 必须在 1 到 100 之间"))
				}
			}
			for _, name := range []string{"collection-task-id", "cursor"} {
				if cmd.Flags().Changed(name) {
					value, _ := cmd.Flags().GetString(name)
					if !isPositiveFormSubmissionID(value) {
						return apperrors.NewValidation("--" + name + " 必须是正整数字符串")
					}
				}
			}
			return nil
		},
		ResultCall: func(cmd *cobra.Command, tool string, args map[string]any) (output.CommandResult, error) {
			if preview, ok := aitableUnifiedDryRunResult(tool, args); ok {
				return preview, nil
			}
			raw, err := callAitableUnifiedDataOnServerContext(cmd.Context(), "aitable-helper", tool, args)
			if err != nil {
				return nil, err
			}
			page, _ := raw.(map[string]any)
			if _, ok := page["submissions"].([]any); !ok {
				return nil, apperrors.NewInternal(i18n.T("list_my_form_submissions 返回值缺少提交记录列表"))
			}
			if cursor := page["nextCursor"]; cursor != nil {
				if value, ok := cursor.(string); !ok || !isPositiveFormSubmissionID(value) {
					return nil, apperrors.NewInternal(i18n.T("list_my_form_submissions 返回了无效的 nextCursor"))
				}
			}
			return output.Success(page), nil
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID: "aitable", Name: "form_submissions", CanonicalPath: "aitable.form_submissions",
				CLIPath: "aitable form submissions", PrimaryCLIPath: "aitable form submissions",
			},
			Description: description,
			Interface:   aitableHelperMCPInterface("list_my_form_submissions"),
			Selection: contract.SelectionSpec{
				AgentSummary: "分页读取本人已经提交的表单记录及对应收集期。",
				UseWhen:      []string{"查看我在一个表单中提交过的记录或核对以前的提交时间时"},
				AvoidWhen:    []string{"确认一笔断线提交的结果、查询其他填写人或核对全部填报人数时"},
				Examples:     []string{"dws aitable form submissions --base-id <BASE_ID> --table-id <TABLE_ID> --view-id <VIEW_ID>"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "base-id", Property: "baseId", InterfaceType: "string"},
				{Name: "table-id", Property: "tableId", InterfaceType: "string"},
				{Name: "view-id", Property: "viewId", InterfaceType: "string"},
				{Name: "collection-task-id", Property: "collectionTaskId", InterfaceType: "string"},
				{Name: "cursor", Property: "cursor", InterfaceType: "string"},
				{Name: "limit", Property: "limit", InterfaceType: "number"},
			},
			Result: &contract.ResultSpec{
				Outcomes: []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				DataSchema: aitableResultSchemaWithDryRun("本人表单提交历史页", json.RawMessage(`{
					"type":"object","required":["submissions"],
					"properties":{
						"submissions":{"type":"array","description":"本页可查看的本人提交记录","items":{"type":"object","required":["rowId","submittedAt"],"properties":{
							"rowId":{"type":"string","description":"该提交对应的行 ID"},
							"collectionTaskId":{"type":["string","null"],"description":"提交所属收集期"},
							"submittedAt":{"type":"integer","description":"提交时间，毫秒时间戳"},
							"batchId":{"type":["string","null"],"description":"批次标识"}
						}}},
						"nextCursor":{"type":["string","null"],"description":"下一页游标。缺失或为 null 表示最后一页"}
					}
				}`)),
			},
		},
	})
}

// Keep identifier validation identical for user input and the server cursor.
func isPositiveFormSubmissionID(value string) bool {
	id, err := strconv.ParseInt(value, 10, 64)
	return err == nil && id > 0 && strconv.FormatInt(id, 10) == value
}
