// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

const (
	contextWikiListTool       = "context_wiki_list"
	contextWikiStatusTool     = "context_wiki_status"
	contextWikiListTreeTool   = "list_wiki"
	contextWikiPageTool       = "context_wiki_page_get"
	contextWikiEditDetailTool = "context_wiki_page_edit_detail"
	contextWikiEditTool       = "context_wiki_page_edit"
	contextWikiOperationTool  = "context_wiki_page_operation_get"

	contextWikiTreeDefaultLimit = 50
	contextWikiTreeMaxPathBytes = 1024
	contextWikiTreeMaxCursor    = 65536
	contextReadDefaultMaxBytes  = 32768
)

var (
	contextWikiTreeUUIDPattern    = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	contextWikiTreeEncodedPattern = regexp.MustCompile(`(?i)%(?:2f|5c|00|2e)`)
)

func mountContextWiki(root *cobra.Command, runtime *contextRuntime) {
	wiki := contextGroup("wiki", "浏览 Wiki、按已保存规则重建 Wiki、查询编译变更清单与页面历史/差异")
	scope := corecmd.FlagSpec{Name: "context-set", Usage: "目标知识空间 ID (必填)", Required: true, MarkRequired: true, Trim: true, Bind: "contextSetId"}
	version := corecmd.FlagSpec{Name: "version-token", Usage: "先前读取返回的原始版本标记", Trim: true, OmitEmpty: true, Bind: "versionToken"}
	wikiID := corecmd.FlagSpec{Name: "wiki-id", Usage: "列表返回的 Wiki ID；省略按空间聚合", Trim: true, OmitEmpty: true, Bind: "wikiId"}
	pageID := corecmd.FlagSpec{Name: "page-id", Usage: "同一空间目录返回的页面 ID (必填)", Required: true, MarkRequired: true, Trim: true, Bind: "pageId"}
	window := []corecmd.FlagSpec{
		{Name: "page-size", Usage: "当前授权响应窗口每页条数 (1–100)", Kind: corecmd.KindInt, Default: "20", Bind: "localPageSize"},
		{Name: "cursor", Usage: "上次响应的 meta.pagination.next_token；数据变化时需重新开始", Trim: true, Bind: "localCursor"},
	}
	wiki.AddCommand(
		newContextWikiReadCommand(runtime, "ec wiki ls", "wiki_list", contextWikiListTool, "列出空间生成的 Wiki", append([]corecmd.FlagSpec{scope}, window...), "items"),
		newContextWikiReadCommand(runtime, "ec wiki stat", "wiki_get", contextWikiStatusTool, "读取 Wiki 构建和发布状态", append([]corecmd.FlagSpec{scope, wikiID, version, {Name: "view", Usage: "状态视图", Default: "status", Enum: []string{"status"}, Bind: "localView"}}, window...), "sources"),
		newContextWikiRebuildCommand(runtime, false),
		newContextWikiRebuildCommand(runtime, true),
		newContextWikiBuildChangesCommand(runtime),
		newContextWikiPageRevisionsCommand(runtime),
		newContextWikiPageRevisionCommand(runtime),
		newContextWikiPageDiffCommand(runtime),
	)
	readScope, readPage, readVersion := scope, pageID, version
	readScope.Required, readScope.MarkRequired, readScope.OmitEmpty = false, false, true
	readPage.Required, readPage.MarkRequired, readPage.OmitEmpty = false, false, true
	readScope.Usage = "【按页面 ID 模式，与 --read-ref 互斥】读取或编辑 Wiki 页面时必填的空间 ID"
	readPage.Usage = "【按页面 ID 模式，与 --read-ref 互斥】Wiki 页面 ID，须与 --context-set 同用"
	readVersion.Usage = "【按页面 ID 模式，与 --read-ref 互斥】先前读取返回的原始版本标记"
	root.AddCommand(
		newContextWikiTreeCommand(runtime),
		newContextWikiReadCommand(runtime, "ec read", "wiki_page_get", contextWikiPageTool, "按 readRef 读取原文或 Wiki 正文（支持分段续读），兼容按页面 ID 读取可编辑 Wiki", []corecmd.FlagSpec{
			{Name: "read-ref", Usage: "【按引用模式，推荐】检索、目录或图谱返回的真实 readRef（wiki://、raw://）；续读原样传入 nextReadRef（优先短游标 cur1_，兼容 rc1.、wc1.；有效期 5 分钟，仅限 ec read 续读，过期返回 REF_EXPIRED 时需通过 ec search 或 ec tree 重新定位）", Bind: "localReadRef", OmitEmpty: true},
			{Name: "max-bytes", Usage: "【按引用模式】单段 UTF-8 正文读取上限（1–65536 字节，默认 32768；长文档建议传 65536）", Kind: corecmd.KindInt, Default: strconv.Itoa(contextReadDefaultMaxBytes), Bind: "localMaxBytes"},
			{Name: "detail", Usage: "【按引用模式】输出细节：simple（默认精简；配 --match 仅返回命中及上下文）或 full（完整安全过滤字段及正文）", Default: contextDetailSimple, Enum: []string{contextDetailSimple, contextDetailFull}, Bind: "localDetail"},
			{Name: "match", Usage: "【按引用模式】在当前已授权回读的正文中本地字面定位（不自动扫库、不传给上游）；保留原始换行与行内空白", Bind: "localMatch", OmitEmpty: true},
			{Name: "context-lines", Usage: "【按引用模式】配合 --match 返回命中行前后上下文行数（0–20，默认 0）", Kind: corecmd.KindInt, Default: "0", Bind: "localContextLines"},
			readScope, readPage, readVersion,
			{Name: "view", Usage: "【按页面 ID 模式，与 --read-ref 互斥】content 返回展示正文；edit 返回可编辑 Markdown 与页面类型", Default: "content", Enum: []string{"content", "edit"}, Bind: "localPageView"},
			{Name: "max-content-length", Usage: "【按页面 ID 模式，与 --read-ref 互斥】展示正文长度上限（默认 20000；仍须检查返回的 truncated）", Kind: corecmd.KindInt, Default: "20000", Bind: "maxContentLength"},
			{Name: "task-id", Usage: "【按页面 ID 模式，与 --read-ref 互斥】兼容用法；查询编辑任务优先使用 ec wiki task status", Trim: true, OmitEmpty: true, Bind: "taskId"},
		}, ""), newContextWikiEditCommand(runtime, []corecmd.FlagSpec{scope, pageID, version,
			{Name: "content", Usage: "完整 Markdown 正文 (必填)；支持 @文件或 - 从 stdin 读取", Required: true, MarkRequired: true, Bind: "bodyMd", Input: []string{corecmd.InputFile, corecmd.InputStdin}},
			{Name: "note", Usage: "修改说明", OmitEmpty: true, Bind: "note"},
			{Name: "idempotency-key", Usage: "稳定操作键；结果未知时用同一键和正文重试", Trim: true, OmitEmpty: true, Bind: "idempotencyKey"},
		}))
	task := contextGroup("task", "Wiki 编辑任务")
	task.AddCommand(newContextWikiReadCommand(runtime, "ec wiki task status", "wiki_edit_status", contextWikiOperationTool, "查询 Wiki 页面编辑任务结果", []corecmd.FlagSpec{
		scope, pageID, version,
		{Name: "task-id", Usage: "编辑回执中的异步任务 ID", Required: true, MarkRequired: true, Trim: true, Bind: "taskId"},
	}, ""))
	wiki.AddCommand(task)
	root.AddCommand(wiki)
}

func contextWikiContract(name, title, example string, flags []corecmd.FlagSpec) corecmd.ContractDecl {
	parameters := make([]contract.ParamDecl, 0, len(flags))
	for _, flag := range flags {
		param := contract.ParamDecl{Name: flag.Name, Description: flag.Usage}
		if !strings.HasPrefix(flag.Bind, "local") {
			param.Property = flag.Bind
		}
		parameters = append(parameters, param)
	}
	return corecmd.ContractDecl{
		Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: name, CanonicalPath: "ec." + name, CLIPath: example, PrimaryCLIPath: example},
		Description: title, Parameters: parameters,
		Interface: contextCompositeInterface("按当前身份调用固定 MCP 10780，业务参数选择单个空间并同时设置空间 Header；服务端校验权限"),
		Selection: contract.SelectionSpec{AgentSummary: title, UseWhen: []string{title + "时"}, AvoidWhen: []string{"来源学习进度使用 ec item status；Wiki 目录不包含全部正文"}, Examples: []string{"dws " + example + " --context-set <空间ID>"}},
		Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomePending, contract.ResultOutcomeFailure}, map[string]any{
			"contextSetId":   map[string]any{"type": "string", "description": "本次选择的知识空间 ID"},
			"result":         map[string]any{"type": "object", "description": "原始业务字段；保留版本、截断信息、异步状态和审核回执", "additionalProperties": true},
			"idempotencyKey": map[string]any{"type": "string", "description": "编辑使用的稳定操作键"},
		}),
	}
}

func newContextWikiReadCommand(runtime *contextRuntime, path, name, tool, title string, flags []corecmd.FlagSpec, collection string) *cobra.Command {
	decl := contextWikiContract(name, title, path, flags)
	long := title + "。空间 ID 同时写入业务参数与范围 Header；身份由平台注入。列表、目录和聚合状态在当前授权响应内分页，数据变化会使游标失效。异步编辑任务使用 wiki task status 查询，受理和待审核不代表已生效。"
	if tool == contextWikiListTool {
		const guidance = "若 Wiki 列表暂不可用，浏览已有页面可尝试 ec tree，并将目录返回的 readRef 原样传给 ec read --read-ref。保留列表失败回执供排查。"
		long += " " + guidance
		decl.Selection.AvoidWhen = append(decl.Selection.AvoidWhen, guidance)
	}
	if collection != "" {
		decl.Pagination = &contract.PaginationSpec{Kind: contract.PaginationKindCursor, CursorParameter: "cursor", MetaPath: contract.PaginationMetaPath, EndpointExhaustedPath: contract.PaginationExhaustedPath, NextTokenPath: contract.PaginationNextTokenPath}
	}
	// Examples must contain the leaf's required page identity too.
	helpExamples := decl.Selection.Examples
	if name == "wiki_page_get" {
		long = "支持两种互斥读取模式：\n" +
			"1. 统一按引用回读模式（推荐，--read-ref）：原样传入 ec search、ec tree 或图谱工具返回的 readRef（wiki://、raw://），可用参数为 --read-ref、--max-bytes（默认 32768、上限 65536，长文档建议传 65536 以减少翻页）、--detail（默认 simple 精简，传 full 获取完整安全过滤字段）、--match 与 --context-lines（在当前已授权回读的正文中本地字面定位，保留原始换行、行内空白与整行/跨段残片标记；未读完时的未命中只针对已读范围，不自动扫库，不把辅助参数传给上游）。续读时将 nextReadRef 原样传给 --read-ref，沿用所需的匹配条件，不自行计算字节偏移（优先 27 字符短游标 cur1_，兼容旧 rc1.、wc1. 长句柄；有效期 5 分钟，仅限 ec read 续读，不可跨工具混用；返回 REF_EXPIRED 时需通过 ec search 或 ec tree 重新定位）。\n" +
			"2. 旧按页面 ID 读取/编辑 Wiki 模式（与 --read-ref 互斥）：传 --context-set 与 --page-id，可选 --view（content 返回展示正文；edit 返回可编辑 Markdown）、--max-content-length、--version-token、--task-id；查询编辑任务优先使用 ec wiki task status。"
		long += "\n统一引用按回读时最新已发布版本读取。分开查看 evidenceReview.evidenceState（证据可用性）与 coverageState（覆盖完整性），并核对 hasMore 和 nextReadRef。VERSION_MISMATCH 时丢弃旧片段从头重读，REF_EXPIRED 时通过 ec search 或 ec tree 在原授权范围重新定位，权限受限时立即停止。"
		long += "\n\n" + contextCitationGuidance
		decl.Interface = contextCompositeInterface("按引用调用 10780 的 read（默认 maxBytes=32768、上限 65536；--detail/--match/--context-lines 仅本地处理），按 Wiki 页面 ID 调用 context_wiki_page_get 或 context_wiki_page_edit_detail")
		decl.Selection.UseWhen = []string{"已有 search、tree 或图谱返回的 readRef（wiki://、raw://）或续读游标 nextReadRef，或需按页面 ID 读取可编辑 Wiki 正文时"}
		decl.Selection.Examples = []string{
			"dws " + path + " --read-ref 'wiki://<空间UUID>/p/pid_xxxxxxxxxxxx' --max-bytes 65536 --format json",
			"dws " + path + " --read-ref 'raw://<空间UUID>/doc' --match '<字面文本>' --context-lines 2 --format json",
		}
		helpExamples = []string{
			"dws " + path + " --read-ref 'wiki://<空间UUID>/p/pid_xxxxxxxxxxxx' --max-bytes 65536 --format json",
			"dws " + path + " --read-ref 'raw://<空间UUID>/doc' --match '<字面文本>' --context-lines 2 --format json",
			"dws " + path + " --read-ref '<回读引用或 nextReadRef（cur1_ / rc1. / wc1.）>' --detail full --format json",
			"dws " + path + " --context-set <空间ID> --page-id <页面ID> --format json",
		}
		decl.Selection.AvoidWhen = append(decl.Selection.AvoidWhen, "查询编辑回执任务使用 ec wiki task status")
		for i := range decl.Parameters {
			switch decl.Parameters[i].Name {
			case "read-ref":
				decl.Parameters[i].Property = "readRef"
			case "max-bytes":
				decl.Parameters[i].Property = "maxBytes"
			}
		}
		fields := contextRetrievalResultFields("")
		for key, spec := range map[string]struct{ fieldType, description string }{
			"title":           {"string", "文档或 Wiki 页面标题"},
			"kind":            {"string", "回读内容来源类型：raw（原文）或 wiki（Wiki 页面）"},
			"content":         {"string", "本次回读返回的 UTF-8 正文片段（使用 --match 且 --detail simple 时默认省略）"},
			"location":        {"object", "本次回读片段在正文中的字节定位信息（含 unit、start、end、totalBytes）"},
			"appliedMaxBytes": {"integer", "服务端实际生效的单次读取字节上限"},
			"version":         {"string", "回读内容的业务版本标识（按统一引用回读时默认剥离内部摘要）"},
			"pageType":        {"string", "Wiki 页面类型（如 homepage、index 或普通内容页；仅 Wiki 回读时返回）"},
			"path":            {"string", "文档或 Wiki 页面在知识空间内的相对路径"},
			"resourceId":      {"string", "底层知识来源或文档资源 ID"},
			"fileType":        {"string", "原文文件类型或扩展名（如 md、pdf、docx；仅原文回读时返回）"},
		} {
			fields[key] = contextLearningField(spec.fieldType, spec.description)
		}
		fields["contextSetId"] = contextLearningField("string", "正文所属的知识空间 ID")
		fields["nextReadRef"] = map[string]any{"type": []string{"string", "null"}, "description": "下一段正文的续读引用（优先短游标 cur1_，兼容 rc1./wc1.；有效期 5 分钟，仅限 ec read 原样传入）"}
		fields["hasMore"] = contextLearningField("boolean", "仍有后续正文，不能按全文引用")
		fields["match"] = contextLearningField("object", "使用 --match 时的本地字面定位摘要（含查询词、命中数、行号基准与已读范围完整性）")
		fields["matches"] = map[string]any{"type": "array", "description": "使用 --match 时的本地字面命中行与上下文（保留原始换行与行内空白，标注整行或跨段残片）", "items": map[string]any{"type": "object", "additionalProperties": true}}
		fields["evidenceReview"] = contextEvidenceSchema("按引用回读时的证据可用性与覆盖完整性评估")
		fields["result"] = contextLearningField("object", "页面回读结果")
		decl.Result = contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomePartialFailure, contract.ResultOutcomePending, contract.ResultOutcomeFailure}, fields)
	} else if name == "wiki_edit_status" {
		decl.Selection.Examples = []string{"dws " + path + " --context-set <空间ID> --page-id <页面ID> --task-id <编辑回执任务ID>"}
		helpExamples = decl.Selection.Examples
	}
	spec := corecmd.Spec{
		Use: path[strings.LastIndex(path, " ")+1:], Short: title, Long: long,
		Flags: flags, Safety: contextReadSafety(), Contract: decl, OutputRollout: output.RolloutUnifiedActive, Example: strings.Join(helpExamples, "\n"),
		Validate: func(cmd *cobra.Command, _ []string) error {
			if name == "wiki_page_get" {
				if cmd.Flags().Changed("read-ref") {
					ref, _ := cmd.Flags().GetString("read-ref")
					limit, _ := cmd.Flags().GetInt("max-bytes")
					if strings.TrimSpace(ref) == "" || limit < 1 || limit > 65536 {
						return apperrors.NewValidation("需要有效的 --read-ref，--max-bytes 必须在 1–65536 之间")
					}
					for _, flag := range []string{"context-set", "page-id", "version-token", "view", "task-id", "max-content-length"} {
						if cmd.Flags().Changed(flag) {
							return apperrors.NewValidation("--read-ref 与按 Wiki 页面读取的参数互斥")
						}
					}
					if cmd.Flags().Changed("match") {
						pattern, _ := cmd.Flags().GetString("match")
						if pattern == "" || !utf8.ValidString(pattern) || len(pattern) > contextReadMatchMaxBytes {
							return apperrors.NewValidation("--match 需为非空有效 UTF-8 字面文本且最多 1024 字节")
						}
					}
					if cmd.Flags().Changed("context-lines") {
						if !cmd.Flags().Changed("match") {
							return apperrors.NewValidation("--context-lines 仅能与 --match 同用")
						}
						lines, _ := cmd.Flags().GetInt("context-lines")
						if lines < 0 || lines > contextReadMatchMaxContextLines {
							return apperrors.NewValidation("--context-lines 必须在 0–20 之间")
						}
					}
					return nil
				}
				id, _ := cmd.Flags().GetString("page-id")
				if id == "" || cmd.Flags().Changed("max-bytes") || cmd.Flags().Changed("match") || cmd.Flags().Changed("context-lines") || cmd.Flags().Changed("detail") {
					return apperrors.NewValidation("按 Wiki 页面读取需要 --context-set 和 --page-id。--max-bytes、--match、--context-lines、--detail 仅用于 --read-ref")
				}
			}
			return contextWikiValidate(cmd, collection != "")
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			if name == "wiki_page_get" && stringMapValue(args, "localReadRef") != "" {
				matchPattern, _ := c.Command().Flags().GetString("match")
				contextLines, _ := c.Command().Flags().GetInt("context-lines")
				detail, _ := c.Command().Flags().GetString("detail")
				return runtime.retrieveWithOptions(c, contextReadTool, map[string]any{"readRef": args["localReadRef"], "maxBytes": args["localMaxBytes"]}, "", false, contextRetrievalOptions{
					Detail:       detail,
					Match:        matchPattern,
					HasMatch:     c.Command().Flags().Changed("match"),
					ContextLines: contextLines,
				})
			}
			remote := contextWikiRemoteArgs(args)
			selectedTool := tool
			if stringMapValue(remote, "taskId") != "" {
				selectedTool = contextWikiOperationTool
				delete(remote, "maxContentLength")
			} else if stringMapValue(args, "localPageView") == "edit" {
				selectedTool = contextWikiEditDetailTool
				delete(remote, "maxContentLength")
			}
			if c.DryRun() || runtime.dryRun() {
				return contextWikiPreview(selectedTool, remote), nil
			}
			id := stringMapValue(remote, "contextSetId")
			session, err := runtime.session(c.Command().Context(), contextSourceMCPID, []string{id})
			if err != nil {
				return nil, err
			}
			result, err := session.call(c.Command().Context(), selectedTool, remote)
			if err != nil {
				return nil, err
			}
			result = contextLearningFailureHints(result)
			if selectedTool == contextWikiOperationTool {
				return contextWikiOperationResult(id, remote, result)
			}
			if stringMapValue(result, "contextSetId") != id {
				return nil, contextWikiInvalidResult()
			}
			if collection != "" {
				return contextWikiWindow(selectedTool, remote, result, args, collection)
			}
			if selectedTool == contextWikiEditDetailTool {
				_, bodyPresent := result["bodyMd"].(string)
				if stringMapValue(result, "pageId") != stringMapValue(remote, "pageId") || stringMapValue(result, "type") == "" || !bodyPresent {
					return nil, contextWikiInvalidResult()
				}
				return output.Success(map[string]any{"contextSetId": id, "result": result}), nil
			}
			page, ok := result["page"].(map[string]any)
			if !ok || stringMapValue(page, "pageId") != stringMapValue(remote, "pageId") {
				return nil, contextWikiInvalidResult()
			}
			return output.Success(map[string]any{"contextSetId": id, "result": result}), nil
		},
	}
	return newContextLeaf(spec)
}

func contextWikiValidate(cmd *cobra.Command, paginated bool) error {
	id, _ := cmd.Flags().GetString("context-set")
	if err := contextSourceSetID(strings.TrimSpace(id)); err != nil {
		return err
	}
	for _, name := range []string{"page-id", "wiki-id", "task-id", "version-token", "idempotency-key"} {
		if flag := cmd.Flags().Lookup(name); flag != nil {
			value, _ := cmd.Flags().GetString(name)
			if len(value) > 8192 || strings.IndexFunc(value, unicode.IsControl) >= 0 {
				return apperrors.NewValidation("--" + name + " 包含无效字符或超过长度上限")
			}
		}
	}
	if paginated {
		size, _ := cmd.Flags().GetInt("page-size")
		if size < 1 || size > 100 {
			return apperrors.NewValidation("--page-size 必须在 1–100 之间")
		}
		cursor, _ := cmd.Flags().GetString("cursor")
		if _, _, err := contextWikiCursor(strings.TrimSpace(cursor)); err != nil {
			return err
		}
	}
	if cmd.Flags().Lookup("max-content-length") != nil {
		limit, _ := cmd.Flags().GetInt("max-content-length")
		task, _ := cmd.Flags().GetString("task-id")
		view, _ := cmd.Flags().GetString("view")
		if view == "edit" && (strings.TrimSpace(task) != "" || cmd.Flags().Changed("max-content-length")) {
			return apperrors.NewValidation("编辑正文视图不能指定 --task-id 或 --max-content-length")
		}
		if limit <= 0 || (strings.TrimSpace(task) != "" && cmd.Flags().Changed("max-content-length")) {
			return apperrors.NewValidation("正文长度必须为正数；查询任务不能指定 --max-content-length")
		}
	}
	return nil
}

func contextWikiRemoteArgs(args map[string]any) map[string]any {
	remote := make(map[string]any, len(args))
	for key, value := range args {
		if !strings.HasPrefix(key, "local") {
			remote[key] = value
		}
	}
	return remote
}

func contextWikiPreview(tool string, args map[string]any) output.CommandResult {
	return output.Success(map[string]any{"contextSetId": args["contextSetId"], "result": map[string]any{"tool": tool, "arguments": args, "executed": false}}, output.WithDryRun())
}

func contextWikiInvalidResult() error {
	return apperrors.NewAPI("Wiki 响应缺少有效业务字段或与所选资源不一致", apperrors.WithReason("context_wiki_invalid_response"))
}

func newContextWikiTreeCommand(runtime *contextRuntime) *cobra.Command {
	const guidance = "浏览单个知识空间的 Wiki 目录与页面摘要（只读，底层调用 list_wiki；具体空间类型的支持范围由服务端按能力返回）。省略 --path 时由服务端按规模自动返回完整页面列表（mode=full）或仅一级目录（mode=compact，此时按返回的 folder.path 传入 --path 逐层下钻）；传 --path \"\" 或 --path wiki 查看根目录 directory 视图。返回的 wiki_page 条目包含 wiki://<uuid>/p/pid_<12hex> 格式的 readRef，可直接原样传给 dws ec read --read-ref 读取正文。hasMore=true 时将 nextCursor 原样传给 --cursor 续页（短游标 cur1_，有效期 5 分钟，仅限 ec tree 续页且保持查询条件一致，不可跨工具混用；过期返回 REF_EXPIRED 时需重新从第一页查询）。空间尚未构建 Wiki 时返回 status=unavailable、reason=WIKI_NOT_BUILT（正常业务提示）。--page-size 为已弃用兼容别名，请改用 --limit；--wiki-id 已废弃。"
	flags := []corecmd.FlagSpec{
		{Name: "context-set", Usage: "目标知识空间 ID，36 位标准小写 UUID（来自 dws ec ls，必填）", Required: true, MarkRequired: true, Trim: true, Bind: "contextSetId"},
		{Name: "path", Usage: "可选，要钻取的 Wiki 目录路径（最多 1024 UTF-8 字节）；省略自动选 full/compact，传空串或 wiki 看根目录，传 folder.path 逐层下钻", Bind: "localPath"},
		{Name: "limit", Usage: "每页最多返回的目录或页面条目数（1–100，默认 50）", Kind: corecmd.KindInt, Default: strconv.Itoa(contextWikiTreeDefaultLimit), Bind: "limit"},
		{Name: "page-size", Usage: "已弃用，请改用 --limit；每页最多返回条数（1–100，与 --limit 互斥）", Kind: corecmd.KindInt, Default: "0", Bind: "localPageSize"},
		{Name: "cursor", Usage: "可选，原样传入上一页 nextCursor（短游标 cur1_，有效期 5 分钟，仅限 ec tree 续页且保持查询条件一致；过期返回 REF_EXPIRED 时需重新从第一页查询；最多 65536 UTF-8 字节）", OmitEmpty: true, Bind: "cursor"},
		{Name: "all", Usage: "可选增强（默认关闭）：客户端循环翻页聚合当前目录，最多 100 页，仅适合脚本导出；与 --cursor 互斥", Kind: corecmd.KindBool, Bind: "localAll"},
		{Name: "wiki-id", Usage: "已废弃：list_wiki 不再接收 dswiki_<uuid>", Bind: "localDeprecatedWikiID"},
		{Name: "version-token", Usage: "已废弃：list_wiki 不使用 version-token", Bind: "localDeprecatedVersionToken"},
	}
	parameters := []contract.ParamDecl{
		{Name: "context-set", Property: "contextSetId", InterfaceType: "string", Required: contextBoolPtr(true), Description: flags[0].Usage},
		{Name: "path", Property: "path", InterfaceType: "string", Description: flags[1].Usage},
		{Name: "limit", Property: "limit", InterfaceType: "integer", Description: flags[2].Usage},
		{Name: "page-size", Description: flags[3].Usage},
		{Name: "cursor", Property: "cursor", InterfaceType: "string", Description: flags[4].Usage},
		{Name: "all", Description: flags[5].Usage},
		{Name: "wiki-id", Description: flags[6].Usage},
		{Name: "version-token", Description: flags[7].Usage},
	}
	examples := []string{
		"dws ec tree --context-set <空间UUID> --format json",
		"dws ec tree --context-set <空间UUID> --path '<目录路径>' --limit 20 --format json",
		"dws ec tree --context-set <空间UUID> --path '<目录路径>' --limit 20 --cursor '<nextCursor>' --format json",
		"dws ec read --read-ref 'wiki://<空间UUID>/p/pid_xxxxxxxxxxxx' --max-bytes 65536 --format json",
	}
	schemaExamples := []string{
		"dws ec tree --context-set 98a997be-739f-4e99-85df-bcb8cc687de3 --format json",
		"dws ec tree --context-set 98a997be-739f-4e99-85df-bcb8cc687de3 --path wiki --limit 20 --format json",
	}
	itemsSchema := map[string]any{
		"type":        "array",
		"description": "目录项（kind=folder：kind/path/title）或页面项（kind=wiki_page：kind/path/title/description/readRef）",
		"items":       map[string]any{"type": "object", "additionalProperties": true},
	}
	decl := corecmd.ContractDecl{
		Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "wiki_tree", CanonicalPath: "ec.wiki_tree", CLIPath: "ec tree", PrimaryCLIPath: "ec tree"},
		Description: "浏览知识空间 Wiki 目录与页面摘要（list_wiki）",
		Parameters:  parameters,
		Interface:   contextCompositeInterface("通过 10780 调用 list_wiki 浏览单空间 Wiki 目录与页面摘要；身份由可信网关注入"),
		Pagination:  &contract.PaginationSpec{Kind: contract.PaginationKindCursor, CursorParameter: "cursor", MetaPath: contract.PaginationMetaPath, EndpointExhaustedPath: contract.PaginationExhaustedPath, NextTokenPath: contract.PaginationNextTokenPath},
		Selection: contract.SelectionSpec{
			AgentSummary: "浏览知识空间 Wiki 目录（full/compact/directory）并取得可直接交给 ec read 的 wiki:// readRef",
			UseWhen:      []string{"按目录结构浏览知识空间 Wiki、下钻子目录或定位页面 readRef 时"},
			AvoidWhen:    []string{"自然语言问答优先用 ec search；来源学习进度使用 ec item status"},
			Examples:     schemaExamples,
		},
		Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomePartialFailure, contract.ResultOutcomeFailure}, map[string]any{
			"status":       contextLearningField("string", "目录状态：complete、partial、unavailable 或 error"),
			"contextSetId": contextLearningField("string", "本次浏览的知识空间 UUID"),
			"mode":         map[string]any{"type": []string{"string", "null"}, "description": "目录视图模式：full、compact、directory 或 null"},
			"currentPath":  contextLearningField("string", "当前浏览的 Wiki 目录路径"),
			"items":        itemsSchema,
			"hasMore":      contextLearningField("boolean", "是否还有下一页"),
			"nextCursor":   map[string]any{"type": []string{"string", "null"}, "description": "下一页游标（短游标 cur1_，有效期 5 分钟，仅限 ec tree 原样传给 --cursor；过期返回 REF_EXPIRED 需从第一页重查）"},
			"appliedLimit": contextLearningField("integer", "服务端实际使用的每页条数上限"),
			"reason":       map[string]any{"type": []string{"string", "null"}, "description": "特殊状态原因（如 WIKI_NOT_BUILT）"},
			"hint":         contextLearningField("string", "未构建 Wiki 或紧凑目录时的可读指引"),
			"errors":       map[string]any{"type": "array", "description": "服务端返回的业务错误", "items": map[string]any{"type": "object", "additionalProperties": true}},
			"complete":     contextLearningField("boolean", "使用 --all 聚合时是否已翻完全部分页"),
			"pages":        contextLearningField("integer", "使用 --all 聚合时已读取的页数"),
			"total":        contextLearningField("integer", "部分失败时的覆盖单元数"),
			"succeeded":    map[string]any{"type": "array", "description": "部分失败时已确认的结果", "items": map[string]any{"type": "object", "additionalProperties": true}},
			"failed":       map[string]any{"type": "array", "description": "部分失败时明确失败的单元", "items": map[string]any{"type": "object", "additionalProperties": true}},
			"unknown":      map[string]any{"type": "array", "description": "部分失败时未覆盖的分页或范围", "items": map[string]any{"type": "object", "additionalProperties": true}},
			"tool":         contextLearningField("string", "dry-run 预览对应的 MCP 工具"),
			"executed":     contextLearningField("boolean", "请求是否已执行"),
			"request":      contextLearningField("object", "dry-run 预览中的工具入参"),
		}),
	}
	return newContextLeaf(corecmd.Spec{
		Use: "tree", Short: "浏览知识空间 Wiki 目录", Long: guidance + "\n\n" + contextCitationGuidance,
		Example:       "  " + strings.Join(examples, "\n  "),
		Flags:         flags,
		Safety:        contextReadSafety(),
		Contract:      decl,
		OutputRollout: output.RolloutUnifiedActive,
		Validate:      contextValidateWikiTree,
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			cmd := c.Command()
			id := strings.TrimSpace(stringMapValue(args, "contextSetId"))
			limit := args["limit"].(int)
			if cmd.Flags().Changed("page-size") {
				limit = args["localPageSize"].(int)
				_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "警告: --page-size 已弃用，请改用 --limit")
			}
			req := map[string]any{"contextSetId": id, "limit": limit}
			if cmd.Flags().Changed("path") {
				rawPath, _ := cmd.Flags().GetString("path")
				req["path"] = rawPath
			}
			if cursor := stringMapValue(args, "cursor"); cursor != "" {
				req["cursor"] = cursor
			}
			all, _ := args["localAll"].(bool)
			if c.DryRun() || runtime.dryRun() {
				preview := map[string]any{"tool": contextWikiListTreeTool, "request": req, "executed": false}
				if all {
					preview["all"] = true
				}
				return output.Success(preview, output.WithDryRun()), nil
			}
			if all {
				return runtime.listWikiTreeAll(cmd.Context(), id, req)
			}
			session, err := runtime.session(cmd.Context(), contextSourceMCPID, nil)
			if err != nil {
				return nil, err
			}
			payload, err := session.call(cmd.Context(), contextWikiListTreeTool, req)
			if err != nil {
				return nil, err
			}
			return contextWikiTreeOutput(id, payload)
		},
	})
}

func contextValidateWikiTree(cmd *cobra.Command, _ []string) error {
	if cmd.Flags().Changed("wiki-id") {
		return apperrors.NewValidation("--wiki-id 已废弃；ec tree 现已切换为 list_wiki，不再接收 dswiki_<uuid>，请仅传 --context-set（可按需搭配 --path、--limit、--cursor）")
	}
	if cmd.Flags().Changed("version-token") {
		return apperrors.NewValidation("--version-token 不适用于新版 ec tree（list_wiki），请使用 --context-set、--path、--limit 和 --cursor")
	}
	id, _ := cmd.Flags().GetString("context-set")
	if !contextWikiTreeUUIDPattern.MatchString(strings.TrimSpace(id)) {
		return apperrors.NewValidation("--context-set 须为 36 位标准小写 UUID（可从 dws ec ls 获取）", apperrors.WithReason("context_invalid_scope"))
	}
	if cmd.Flags().Changed("path") {
		rawPath, _ := cmd.Flags().GetString("path")
		if !contextValidWikiTreePath(rawPath) {
			return apperrors.NewValidation("--path 须为最多 1024 UTF-8 字节的 Wiki 相对目录（空串或 wiki 表示根目录，仅 wiki/ 下目录段允许 :: 命名空间，不能以 / 开头或含 \\、单冒号、控制字符、.、.. 及编码斜杠）")
		}
	}
	if cmd.Flags().Changed("page-size") {
		if cmd.Flags().Changed("limit") {
			return apperrors.NewValidation("--page-size 已弃用且与 --limit 互斥，请仅使用 --limit")
		}
		size, _ := cmd.Flags().GetInt("page-size")
		if size < 1 || size > 100 {
			return apperrors.NewValidation("--page-size 必须在 1–100 之间（已弃用，请改用 --limit）", apperrors.WithReason("context_page_size_invalid"))
		}
	} else {
		limit, _ := cmd.Flags().GetInt("limit")
		if limit < 1 || limit > 100 {
			return apperrors.NewValidation("--limit 必须在 1–100 之间")
		}
	}
	if cmd.Flags().Changed("cursor") {
		cursor, _ := cmd.Flags().GetString("cursor")
		if strings.TrimSpace(cursor) == "" || !utf8.ValidString(cursor) || len(cursor) > contextWikiTreeMaxCursor || strings.IndexFunc(cursor, unicode.IsControl) >= 0 {
			return apperrors.NewValidation("--cursor 须为非空有效 UTF-8 游标且最多 65536 字节", apperrors.WithReason("context_invalid_cursor"))
		}
	}
	if all, _ := cmd.Flags().GetBool("all"); all && cmd.Flags().Changed("cursor") {
		return apperrors.NewValidation("--all 与 --cursor 互斥；全量聚合请省略 --cursor 从第一页开始")
	}
	return nil
}

func contextValidWikiColonSegment(segment string) bool {
	if !strings.Contains(segment, ":") {
		return true
	}
	parts := strings.Split(segment, "::")
	if len(parts) < 2 {
		return false
	}
	for _, part := range parts {
		if strings.TrimSpace(part) == "" || strings.Contains(part, ":") {
			return false
		}
	}
	return true
}

func contextValidWikiTreePath(raw string) bool {
	if len(raw) > contextWikiTreeMaxPathBytes || !utf8.ValidString(raw) || strings.HasPrefix(raw, "/") ||
		strings.Contains(raw, "\\") || strings.IndexFunc(raw, unicode.IsControl) >= 0 ||
		contextWikiTreeEncodedPattern.MatchString(raw) {
		return false
	}
	trimmed := strings.TrimRight(raw, "/")
	if trimmed == "" || trimmed == "wiki" {
		return true
	}
	if strings.Contains(trimmed, ":") && !strings.HasPrefix(trimmed, "wiki/") {
		return false
	}
	for _, segment := range strings.Split(trimmed, "/") {
		if segment == "" || segment == "." || segment == ".." || !contextValidWikiColonSegment(segment) {
			return false
		}
	}
	canonical := trimmed
	if !strings.HasPrefix(canonical, "wiki/") {
		canonical = "wiki/" + canonical
	}
	return len(canonical) <= contextWikiTreeMaxPathBytes
}

func contextWikiTreeOutput(scope string, payload map[string]any) (output.CommandResult, error) {
	status := stringMapValue(payload, "status")
	if status == "error" {
		return nil, contextRetrievalFailure(contextWikiListTreeTool, payload)
	}
	if returned := stringMapValue(payload, "contextSetId"); returned != "" && returned != scope {
		return nil, contextWikiInvalidResult()
	}
	items, hasItems := payload["items"].([]any)
	if !hasItems {
		return nil, apperrors.NewAPI("Wiki 目录回执缺少 items 集合", apperrors.WithReason("context_output_contract_missing"), apperrors.WithDetails(map[string]any{"mcp_tool": contextWikiListTreeTool}))
	}
	if raw := payload["nextCursor"]; raw != nil {
		if _, ok := raw.(string); !ok {
			return nil, apperrors.NewAPI("Wiki 目录返回无效分页游标", apperrors.WithReason("context_invalid_cursor"), apperrors.WithDetails(map[string]any{"mcp_tool": contextWikiListTreeTool}))
		}
	}
	next := stringMapValue(payload, "nextCursor")
	hasMore, _ := payload["hasMore"].(bool)

	switch status {
	case "unavailable":
		if stringMapValue(payload, "reason") != "WIKI_NOT_BUILT" {
			return nil, contextRetrievalFailure(contextWikiListTreeTool, payload)
		}
		data := maps.Clone(payload)
		if _, exists := data["hint"]; !exists {
			data["hint"] = "该知识空间尚未构建 Wiki（WIKI_NOT_BUILT）。如需检索已有资料，请使用 dws ec search；如需开启 Wiki，请先确认空间学习方式。"
		}
		return output.Success(data, output.WithMeta(&output.Meta{
			Count:      output.NewCount(len(items)),
			Pagination: &output.Pagination{EndpointExhausted: true, Pages: 1, Items: len(items)},
		})), nil
	case "complete":
		data := payload
		if stringMapValue(payload, "mode") == "compact" && len(items) > 0 {
			if _, exists := payload["hint"]; !exists {
				data = maps.Clone(payload)
				data["hint"] = "当前为紧凑目录视图（mode=compact），仅返回一级目录；请使用 --path '<folder.path>' 逐层下钻，有 nextCursor 时原样传给 --cursor 续页。"
			}
		}
		return output.Success(data, output.WithMeta(&output.Meta{
			Count:      output.NewCount(len(items)),
			Pagination: &output.Pagination{EndpointExhausted: !hasMore && next == "", NextToken: next, Pages: 1, Items: len(items)},
		})), nil
	case "partial":
		if !hasMore && len(items) == 0 {
			return nil, contextRetrievalFailure(contextWikiListTreeTool, payload)
		}
		reason := "Wiki 目录因权限校验预算返回部分结果，请使用 nextCursor 原样传入 --cursor 续页并核对 errors"
		if !hasMore {
			reason = "Wiki 目录返回部分结果，请核对 errors 确认覆盖范围"
		}
		partial, _ := output.NewPartialData(2, []any{map[string]any{"id": "result", "result": payload}}, nil,
			[]output.PartialUnknownEntry{{ID: "coverage", Reason: reason}})
		return output.Partial(partial, output.WithMeta(&output.Meta{
			Count:      output.NewCount(len(items)),
			Pagination: &output.Pagination{EndpointExhausted: !hasMore && next == "", NextToken: next, Pages: 1, Items: len(items)},
		})), nil
	default:
		return nil, contextWikiInvalidResult()
	}
}

func (r *contextRuntime) listWikiTreeAll(ctx context.Context, scope string, baseReq map[string]any) (output.CommandResult, error) {
	session, err := r.session(ctx, contextSourceMCPID, nil)
	if err != nil {
		return nil, err
	}
	var allItems, pageErrors []any
	var lastPayload map[string]any
	seenCursors := map[string]bool{}
	cursor := ""
	pages := 0
	partialWith := func(nextCursor, reason string, failure error) (output.CommandResult, error) {
		summary := map[string]any{
			"id":           "completed-pages",
			"contextSetId": scope,
			"mode":         lastPayload["mode"],
			"currentPath":  lastPayload["currentPath"],
			"items":        allItems,
			"pages":        pages,
			"complete":     false,
			"nextCursor":   nextCursor,
			"errors":       pageErrors,
		}
		var failed []output.PartialFailedEntry
		var unknown []output.PartialUnknownEntry
		if failure != nil {
			failed = []output.PartialFailedEntry{{ID: fmt.Sprintf("page-%d", pages+1), Error: errorInfoFromExecutionError(failure)}}
		} else {
			unknown = []output.PartialUnknownEntry{{ID: "remaining-pages", Reason: reason}}
		}
		partial, err := output.NewPartialData(2, []any{summary}, failed, unknown)
		if err != nil {
			return nil, err
		}
		return output.Partial(partial, output.WithMeta(&output.Meta{
			Count:      output.NewCount(len(allItems)),
			Pagination: &output.Pagination{EndpointExhausted: nextCursor == "", NextToken: nextCursor, Pages: pages, Items: len(allItems)},
		})), nil
	}
	for page := 1; page <= contextMaxPages; page++ {
		req := maps.Clone(baseReq)
		if cursor != "" {
			req["cursor"] = cursor
		}
		payload, err := session.call(ctx, contextWikiListTreeTool, req)
		status := stringMapValue(payload, "status")
		if err == nil && (status == "error" || (pages > 0 && status == "unavailable")) {
			err = contextRetrievalFailure(contextWikiListTreeTool, payload)
		}
		if err != nil {
			if pages > 0 {
				return partialWith(cursor, "", err)
			}
			return nil, err
		}
		if returned := stringMapValue(payload, "contextSetId"); returned != "" && returned != scope {
			if pages > 0 {
				return partialWith(cursor, "后续分页返回了不匹配的空间 ID", nil)
			}
			return nil, contextWikiInvalidResult()
		}
		items, ok := payload["items"].([]any)
		if !ok {
			if pages > 0 {
				return partialWith(cursor, "后续分页缺少 items 字段", nil)
			}
			return nil, apperrors.NewAPI("Wiki 目录回执缺少 items 集合", apperrors.WithReason("context_output_contract_missing"), apperrors.WithDetails(map[string]any{"mcp_tool": contextWikiListTreeTool}))
		}
		if status == "unavailable" {
			if page == 1 && stringMapValue(payload, "reason") == "WIKI_NOT_BUILT" {
				return contextWikiTreeOutput(scope, payload)
			}
			return nil, contextRetrievalFailure(contextWikiListTreeTool, payload)
		}
		if status != "complete" && status != "partial" {
			if pages > 0 {
				return partialWith(cursor, "后续分页返回未知状态", nil)
			}
			return nil, contextWikiInvalidResult()
		}
		if raw := payload["nextCursor"]; raw != nil {
			if _, ok := raw.(string); !ok {
				if pages > 0 {
					return partialWith(cursor, "后续分页返回无效游标类型", nil)
				}
				return nil, apperrors.NewAPI("Wiki 目录返回无效分页游标", apperrors.WithReason("context_invalid_cursor"))
			}
		}
		allItems = append(allItems, items...)
		if entries, ok := payload["errors"].([]any); ok {
			pageErrors = append(pageErrors, entries...)
		}
		lastPayload = payload
		pages = page
		next := stringMapValue(payload, "nextCursor")
		hasMore, _ := payload["hasMore"].(bool)
		if !hasMore && (status == "partial" || len(pageErrors) > 0) {
			return partialWith(next, "Wiki 目录返回部分覆盖，请核对 errors", nil)
		}
		if !hasMore && next == "" {
			if allItems == nil {
				allItems = []any{}
			}
			merged := maps.Clone(lastPayload)
			merged["items"] = allItems
			merged["hasMore"] = false
			merged["nextCursor"] = nil
			merged["pages"] = pages
			merged["complete"] = true
			return output.Success(merged, output.WithMeta(&output.Meta{
				Count:      output.NewCount(len(allItems)),
				Pagination: &output.Pagination{EndpointExhausted: true, Pages: pages, Items: len(allItems)},
			})), nil
		}
		if next == "" || seenCursors[next] {
			return partialWith(next, "分页游标缺失或重复，已停止继续翻页", nil)
		}
		seenCursors[next] = true
		cursor = next
	}
	return partialWith(cursor, fmt.Sprintf("超过安全分页上限（%d 页），可使用返回的 nextCursor 继续手动分页", contextMaxPages), nil)
}

func contextWikiWindow(tool string, remote, result, args map[string]any, path string) (output.CommandResult, error) {
	items, ok := result[path].([]any)
	if !ok {
		return nil, contextWikiInvalidResult()
	}
	encoded, err := json.Marshal([]any{tool, remote, result})
	if err != nil {
		return nil, contextWikiInvalidResult()
	}
	digest := sha256.Sum256(encoded)
	fingerprint := hex.EncodeToString(digest[:])
	previous, offset, err := contextWikiCursor(stringMapValue(args, "localCursor"))
	if err != nil {
		return nil, err
	}
	if previous != "" && (previous != fingerprint || offset >= len(items)) {
		return nil, apperrors.NewValidation("Wiki 数据或授权范围已变化，请不带 --cursor 重新查询", apperrors.WithReason("context_wiki_cursor_changed"))
	}
	size := args["localPageSize"].(int)
	end := min(offset+size, len(items))
	data := maps.Clone(result)
	data[path] = items[offset:end]
	next := ""
	if end < len(items) {
		next = fingerprint + ":" + strconv.Itoa(end)
	}
	return output.Success(map[string]any{"contextSetId": remote["contextSetId"], "result": data}, output.WithMeta(&output.Meta{Count: output.NewCount(end - offset), Pagination: &output.Pagination{EndpointExhausted: next == "", NextToken: next, Pages: 1, Items: end - offset}})), nil
}

func contextWikiCursor(value string) (string, int, error) {
	if value == "" {
		return "", 0, nil
	}
	hash, position, found := strings.Cut(value, ":")
	_, decodeErr := hex.DecodeString(hash)
	offset, parseErr := strconv.Atoi(position)
	if !found || len(hash) != 64 || decodeErr != nil || parseErr != nil || offset <= 0 {
		return "", 0, apperrors.NewValidation("--cursor 不是有效的 Wiki 响应游标")
	}
	return hash, offset, nil
}

func newContextWikiEditCommand(runtime *contextRuntime, flags []corecmd.FlagSpec) *cobra.Command {
	decl := contextWikiContract("wiki_page_edit", "替换 Wiki 页面的 Markdown 正文", "ec write", flags)
	decl.Selection.Examples = []string{"dws ec write --context-set <空间ID> --page-id <页面ID> --content '# 新正文' --dry-run"}
	decl.Selection.AvoidWhen = []string{"只需读取正文时使用 ec read；homepage/index 不允许手工编辑"}
	return newContextLeaf(corecmd.Spec{
		Use: "write", Short: "编辑 Wiki 页面", Long: "替换已授权页面的完整正文，支持 --content @文件或 -。先读编辑详情再提交，禁止编辑 homepage/index。默认要求确认；--dry-run 仅预览，不访问服务。异步任务或审核回执返回 pending，只有明确 materialized 才报告已生效。",
		Flags: flags, Safety: contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "unknown"}, Contract: decl, OutputRollout: output.RolloutUnifiedActive, Example: strings.Join(decl.Selection.Examples, "\n"),
		Validate: func(cmd *cobra.Command, _ []string) error { return contextWikiValidate(cmd, false) },
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			if c.DryRun() || runtime.dryRun() {
				return contextWikiPreview(contextWikiEditTool, args), nil
			}
			return runtime.editWikiPage(c.Command().Context(), args)
		},
	})
}

func (r *contextRuntime) editWikiPage(ctx context.Context, args map[string]any) (output.CommandResult, error) {
	id := stringMapValue(args, "contextSetId")
	session, err := r.session(ctx, contextSourceMCPID, []string{id})
	if err != nil {
		return nil, err
	}
	read := maps.Clone(args)
	delete(read, "bodyMd")
	delete(read, "note")
	delete(read, "idempotencyKey")
	detail, err := session.call(ctx, contextWikiEditDetailTool, read)
	if err != nil {
		return nil, err
	}
	pageID := stringMapValue(args, "pageId")
	pageType := strings.ToLower(strings.TrimSpace(stringMapValue(detail, "type")))
	_, bodyPresent := detail["bodyMd"].(string)
	if stringMapValue(detail, "contextSetId") != id || stringMapValue(detail, "pageId") != pageID || pageType == "" || !bodyPresent {
		return nil, contextWikiInvalidResult()
	}
	if pageType == "homepage" || pageType == "index" {
		return nil, apperrors.NewValidation("homepage/index 页面不允许手工编辑")
	}
	write := maps.Clone(args)
	key := stringMapValue(write, "idempotencyKey")
	if key == "" {
		key = "dws-context-wiki-edit-" + uuid.NewString()
		write["idempotencyKey"] = key
	}
	receipt, err := session.callIdempotent(ctx, contextWikiEditTool, write)
	if err != nil {
		return nil, fmt.Errorf("Wiki 编辑未确认；重试时保留原正文和 --idempotency-key %q: %w", key, err)
	}
	if stringMapValue(receipt, "contextSetId") != id || stringMapValue(receipt, "pageId") != pageID {
		return nil, contextWikiInvalidResult()
	}
	data := map[string]any{"contextSetId": id, "idempotencyKey": key, "result": receipt}
	if contextFailedStatus(stringMapValue(receipt, "status")) {
		return nil, apperrors.NewAPI("Wiki 页面编辑失败", apperrors.WithReason("context_wiki_edit_failed"))
	}
	if superseded, _ := receipt["superseded"].(bool); superseded {
		return nil, apperrors.NewAPI("Wiki 编辑已被后续修改覆盖", apperrors.WithReason("context_wiki_edit_superseded"))
	}
	if materialized, _ := receipt["materialized"].(bool); materialized {
		return output.Success(data), nil
	}
	task := stringMapValue(receipt, "taskId")
	if task != "" {
		state := stringMapValue(receipt, "status")
		if state == "" {
			state = "ACCEPTED"
		}
		return output.Pending(data, &output.OperationInfo{ID: task, State: state, NextCommand: contextWikiNextCommand(id, pageID, task)}), nil
	}
	if review := stringMapValue(receipt, "reviewId"); review != "" {
		return output.Pending(data, &output.OperationInfo{ID: review, State: "REVIEW_PENDING", NextCommand: contextWikiNextCommand(id, pageID, "")}), nil
	}
	return nil, contextWikiInvalidResult()
}

func contextWikiOperationResult(id string, args, result map[string]any) (output.CommandResult, error) {
	task := stringMapValue(args, "taskId")
	state := stringMapValue(result, "status")
	if stringMapValue(result, "taskId") != task || state == "" {
		return nil, contextWikiInvalidResult()
	}
	if contextFailedStatus(state) || stringMapValue(result, "outcome") == "SUPERSEDED" {
		return nil, apperrors.NewAPI("Wiki 页面编辑任务失败或被覆盖", apperrors.WithReason("context_wiki_edit_failed"), apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: stringMapValue(result, "errorCode")}))
	}
	data := map[string]any{"contextSetId": id, "result": result}
	if state == "SUCCEEDED" && (stringMapValue(result, "outcome") == "APPLIED" || stringMapValue(result, "outcome") == "NO_CHANGE") {
		return output.Success(data), nil
	}
	return output.Pending(data, &output.OperationInfo{ID: task, State: state, NextCommand: contextWikiNextCommand(id, stringMapValue(args, "pageId"), task)}), nil
}

func contextWikiNextCommand(id, page, task string) string {
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
	if task != "" {
		return "dws ec wiki task status --context-set " + quote(id) + " --page-id " + quote(page) + " --task-id " + quote(task)
	}
	return "dws ec read --context-set " + quote(id) + " --page-id " + quote(page)
}
