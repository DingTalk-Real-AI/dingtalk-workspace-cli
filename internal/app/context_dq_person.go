// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

const contextDQPersonResolveTool = "resolve_person"

func newContextDQPersonResolveCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec dq person resolve"
	title := "按称呼、花名或拼音查找并核验企业内在职同事"
	example := `dws ec dq person resolve --query "怀玉" --format json`
	return newContextLeaf(corecmd.Spec{
		Use:   "resolve",
		Short: title,
		Long: "根据称呼、花名、别名、拼音、首字母或 personId/userId 定位企业内的其他在职同事（优先匹配常用协作人），返回候选人信息及准确标识（如 userId、writeToken）。\n" +
			"- 单次仅传一人，保留用户原称呼、不自行改写（1～40 字）。\n" +
			"- 仅唯一确定命中时可直接采用；存在歧义、模糊匹配或未命中时必须先向用户确认，禁止猜测或先行写入。\n" +
			"- 默认不放宽（loose=false）；仅在语音转写、明显错别字，或默认查询未命中且疑似写错字时再显式加 --loose 放宽熟人匹配。\n" +
			"- 返回的 userId/writeToken 不可当作 dws ec dq partner get 的 --person-id（ccPersonId）；查常合作伙伴请用 dws ec dq partner ls。",
		Example: "  " + example + "\n  dws ec dq person resolve --query \"怀玉\" --limit 5 --format json\n  dws ec dq person resolve --query \"坏玉\" --loose --format json",
		Flags: []corecmd.FlagSpec{
			contextRequiredFlag("query", "query", "待识别单个同事的姓名、花名、别名、拼音、首字母或 personId/userId（1～40 字，保留原称呼，每次仅传一人）"),
			{Name: "limit", Bind: "limit", Kind: corecmd.KindInt, Usage: "返回候选数量上限，1～10（默认 5）"},
			{Name: "loose", Bind: "loose", Kind: corecmd.KindBool, Usage: "放宽熟人匹配（默认 false；仅语音转写、明显错别字或默认未命中且疑似错字时传 true）"},
		},
		Safety:        contextReadSafety(),
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "dq_person_resolve", CanonicalPath: "ec.dq_person_resolve", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 11137 调用 " + contextDQPersonResolveTool + "，查找并核验企业内在职同事"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				{Name: "query", Property: "query", Required: contextBoolPtr(true), Description: "单个同事称呼或标识（1～40 字，保留原称呼）"},
				{Name: "limit", Property: "limit", InterfaceType: "integer", Description: "最多返回候选数，1～10（默认 5）"},
				{Name: "loose", Property: "loose", InterfaceType: "boolean", Description: "是否放宽熟人匹配（默认 false）"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"将姓名、花名、拼音或模糊称呼解析为具体在职同事，或核验其准确标识（userId、writeToken）"},
				AvoidWhen:    []string{"按协作紧密度列举本人重点工作伙伴用 dws ec dq partner ls；查某位伙伴的协作明细与关联事项用 dws ec dq partner get"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, contextDQCommonResultFields(nil)),
		},
		Validate: func(cmd *cobra.Command, _ []string) error {
			query := strings.TrimSpace(flagString(cmd, "query"))
			if utf8.RuneCountInString(query) > 40 {
				return apperrors.NewValidation("--query 长度须为 1～40 个字符，且每次仅传一人原称呼")
			}
			if cmd.Flags().Changed("limit") {
				limit, _ := cmd.Flags().GetInt("limit")
				if limit < 1 || limit > 10 {
					return apperrors.NewValidation("--limit 须为 1～10 的整数")
				}
			}
			return nil
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			cmd := c.Command()
			if !cmd.Flags().Changed("limit") {
				delete(args, "limit")
			}
			receipt, dry, err := runtime.invokeContextDQ(c, contextDQPersonResolveTool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			if err := contextDQCheckReceiptError(cmd, contextDQPersonResolveTool, receipt); err != nil {
				return nil, err
			}
			opts := make([]output.ResultOption, 0, 2)
			data := contextDQDataMap(receipt)
			candidates := contextDQPersonCandidates(data)
			opts = append(opts, output.WithMeta(&output.Meta{Count: output.NewCount(len(candidates))}))
			if output.ResolveFormat(cmd, output.FormatJSON) == output.FormatTable {
				opts = append(opts, output.WithTablePresentation(renderContextDQPersonResolveTable))
			}
			return output.Success(receipt, opts...), nil
		},
	})
}

func contextDQPersonCandidates(data map[string]any) []any {
	for _, key := range []string{"candidates", "matches", "persons", "people", "items"} {
		if rows, ok := data[key].([]any); ok {
			return rows
		}
	}
	return nil
}

func renderContextDQPersonResolveTable(w io.Writer, raw any) error {
	receipt, ok := raw.(map[string]any)
	if !ok {
		return output.Write(w, output.FormatTable, raw)
	}
	data := contextDQDataMap(receipt)
	candidates := contextDQPersonCandidates(data)
	status := firstNonEmpty(
		stringMapValue(data, "status"),
		stringMapValue(data, "matchStatus"),
		stringMapValue(data, "resolution"),
		stringMapValue(receipt, "code"),
	)
	needConfirm, _ := data["needConfirm"].(bool)
	hasMore, _ := data["hasMoreCandidates"].(bool)
	bestWriteToken := stringMapValue(data, "bestWriteToken")
	suggestedQuestion := stringMapValue(data, "suggestedQuestion")

	var body strings.Builder
	var statusFlags []string
	if needConfirm {
		statusFlags = append(statusFlags, "需用户确认")
	}
	if hasMore {
		statusFlags = append(statusFlags, "仍有更多候选")
	}
	suffix := ""
	if len(statusFlags) > 0 {
		suffix = " (" + strings.Join(statusFlags, "，") + ")"
	}
	fmt.Fprintf(&body, "同事核验 · 状态: %s%s · 候选数: %d\n",
		output.SanitizeForTerminal(firstNonEmpty(status, "OK")),
		suffix,
		len(candidates),
	)
	if bestWriteToken != "" && !needConfirm {
		fmt.Fprintf(&body, "唯一命中: writeToken=%s\n", output.SanitizeForTerminal(bestWriteToken))
	}
	if len(candidates) == 0 {
		if suggestedQuestion != "" {
			fmt.Fprintf(&body, "确认建议: %s\n", output.SanitizeForTerminal(suggestedQuestion))
		}
		body.WriteString("未命中同事，禁止猜测或先行写入；如怀疑错别字或语音转写误差，可显式追加 --loose 复查。\n")
		_, err := io.WriteString(w, body.String())
		return err
	}
	for i, item := range candidates {
		person, _ := item.(map[string]any)
		displayName := firstNonEmpty(stringMapValue(person, "displayName"), stringMapValue(person, "name"), stringMapValue(person, "realName"), stringMapValue(person, "nick"))
		realName := stringMapValue(person, "realName")
		nick := firstNonEmpty(stringMapValue(person, "nick"), stringMapValue(person, "nickname"))
		dept := firstNonEmpty(stringMapValue(person, "dept"), stringMapValue(person, "department"), stringMapValue(person, "deptName"))
		title := firstNonEmpty(stringMapValue(person, "title"), stringMapValue(person, "jobTitle"))
		idsMap, _ := person["ids"].(map[string]any)
		userID := firstNonEmpty(stringMapValue(idsMap, "userId"), stringMapValue(person, "userId"), stringMapValue(person, "staffId"))
		dingtalkUID := firstNonEmpty(stringMapValue(idsMap, "dingtalkUid"), stringMapValue(person, "dingtalkUid"))
		writeToken := stringMapValue(person, "writeToken")
		matchMap, _ := person["match"].(map[string]any)
		matchType := firstNonEmpty(stringMapValue(matchMap, "type"), stringMapValue(person, "matchType"))
		reason := stringMapValue(person, "reason")

		var headerParts []string
		if displayName != "" {
			headerParts = append(headerParts, output.SanitizeForTerminal(displayName))
		}
		if realName != "" && realName != displayName {
			headerParts = append(headerParts, "实名:"+output.SanitizeForTerminal(realName))
		}
		if nick != "" && nick != displayName && nick != realName {
			headerParts = append(headerParts, "花名:"+output.SanitizeForTerminal(nick))
		}
		if dept != "" {
			headerParts = append(headerParts, output.SanitizeForTerminal(dept))
		}
		if title != "" {
			headerParts = append(headerParts, output.SanitizeForTerminal(title))
		}
		if matchType != "" {
			headerParts = append(headerParts, "["+output.SanitizeForTerminal(matchType)+"]")
		}
		fmt.Fprintf(&body, "[%d] %s\n", i+1, strings.Join(headerParts, " · "))

		var idParts []string
		if userID != "" {
			idParts = append(idParts, "userId="+output.SanitizeForTerminal(userID))
		}
		if dingtalkUID != "" {
			idParts = append(idParts, "dingtalkUid="+output.SanitizeForTerminal(dingtalkUID))
		}
		if writeToken != "" {
			idParts = append(idParts, "writeToken="+output.SanitizeForTerminal(writeToken))
		}
		if len(idParts) > 0 {
			fmt.Fprintf(&body, "    %s\n", strings.Join(idParts, "  "))
		}
		if reason != "" {
			fmt.Fprintf(&body, "    依据: %s\n", output.SanitizeForTerminal(reason))
		}
	}
	if suggestedQuestion != "" {
		fmt.Fprintf(&body, "确认建议: %s\n", output.SanitizeForTerminal(suggestedQuestion))
	}
	if needConfirm || len(candidates) > 1 || (status != "" && status != "unique" && status != "OK") {
		body.WriteString("提示: 存在歧义或需确认，请先向用户核实后再采用，禁止猜测或直接写入。\n")
	}
	_, err := io.WriteString(w, body.String())
	return err
}
