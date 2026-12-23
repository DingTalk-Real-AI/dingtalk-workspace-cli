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
	"strconv"
	"strings"
	"unicode"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

const (
	contextWikiListTool       = "context_wiki_list"
	contextWikiStatusTool     = "context_wiki_status"
	contextWikiTreeTool       = "context_wiki_tree"
	contextWikiPageTool       = "context_wiki_page_get"
	contextWikiEditDetailTool = "context_wiki_page_edit_detail"
	contextWikiEditTool       = "context_wiki_page_edit"
	contextWikiOperationTool  = "context_wiki_page_operation_get"
)

func mountContextWiki(root *cobra.Command, runtime *contextRuntime) {
	wiki := contextGroup("wiki", "浏览 Wiki、按已保存规则重建 Wiki 或查询重建状态")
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
	)
	readScope, readPage := scope, pageID
	readScope.Required, readScope.MarkRequired, readScope.OmitEmpty = false, false, true
	readPage.Required, readPage.MarkRequired, readPage.OmitEmpty = false, false, true
	readScope.Usage = "按页面 ID 读取 Wiki 时必填的空间 ID"
	readPage.Usage = "Wiki 目录返回的页面 ID，与 --context-set 同用"
	root.AddCommand(
		newContextWikiReadCommand(runtime, "ec tree", "wiki_tree", contextWikiTreeTool, "浏览 Wiki 页面目录", append([]corecmd.FlagSpec{scope, wikiID, version}, window...), "tree.pages"),
		newContextWikiReadCommand(runtime, "ec read", "wiki_page_get", contextWikiPageTool, "读取 Wiki 页面或编辑任务结果", []corecmd.FlagSpec{
			readScope, readPage, version,
			{Name: "read-ref", Usage: "检索或前一段返回的真实 readRef，原样传入", Bind: "localReadRef", OmitEmpty: true},
			{Name: "max-bytes", Usage: "按引用读取的 UTF-8 正文大小（1–65536 字节）", Kind: corecmd.KindInt, Default: "16384", Bind: "localMaxBytes"},
			{Name: "view", Usage: "content 返回展示正文；edit 返回可编辑 Markdown 与页面类型", Default: "content", Enum: []string{"content", "edit"}, Bind: "localPageView"},
			{Name: "max-content-length", Usage: "正文长度上限；仍须检查返回的 truncated", Kind: corecmd.KindInt, Default: "20000", Bind: "maxContentLength"},
			{Name: "task-id", Usage: "兼容用法；查询编辑任务优先使用 ec wiki task status", Trim: true, OmitEmpty: true, Bind: "taskId"},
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
		Interface: contextCompositeInterface("按当前身份解析 10780，业务参数选择单个空间并同时设置空间 Header；服务端校验权限"),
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
		const guidance = "若 Wiki 列表暂不可用，浏览已有页面可尝试 ec tree，并按目录返回的页面 ID 使用 ec read。保留列表失败回执供排查。"
		long += " " + guidance
		decl.Selection.AvoidWhen = append(decl.Selection.AvoidWhen, guidance)
	}
	if tool == contextWikiTreeTool {
		const preview = "在同一登录环境执行目录项的 previewCommand，可直接读取所选页面正文。"
		long += " " + preview
		decl.Selection.AgentSummary += "。" + preview
	}
	if collection != "" {
		decl.Pagination = &contract.PaginationSpec{Kind: contract.PaginationKindCursor, CursorParameter: "cursor", MetaPath: contract.PaginationMetaPath, EndpointExhaustedPath: contract.PaginationExhaustedPath, NextTokenPath: contract.PaginationNextTokenPath}
	}
	// Examples must contain the leaf's required page identity too.
	if name == "wiki_page_get" {
		long = "有 search、find、grep 或图谱工具的 readRef 时用 --read-ref 原样回读，续读传 nextReadRef。按 Wiki 页面读取时用 ec tree 获取同一空间的页面 ID，再传 --context-set 和 --page-id。--view edit 返回可编辑 Markdown，编辑任务用 ec wiki task status 查询。"
		decl.Interface = contextCompositeInterface("按引用调用 10780 的 read，按 Wiki 页面 ID 调用 context_wiki_page_get 或 context_wiki_page_edit_detail")
		decl.Selection.UseWhen = []string{"已有证据回读引用或同一空间的 Wiki 页面 ID，需要核对正文"}
		decl.Selection.Examples = []string{"dws " + path + " --read-ref '<回读引用>'", "dws " + path + " --context-set <空间ID> --page-id <页面ID>"}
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
		for key, fieldType := range map[string]string{"title": "string", "kind": "string", "content": "string", "location": "object", "appliedMaxBytes": "integer", "version": "string", "pageType": "string", "path": "string", "resourceId": "string", "fileType": "string"} {
			fields[key] = contextLearningField(fieldType, "回读业务结果")
		}
		fields["contextSetId"] = contextLearningField("string", "正文所属的知识空间 ID")
		fields["nextReadRef"] = map[string]any{"type": []string{"string", "null"}, "description": "下一段正文的引用"}
		fields["result"] = contextLearningField("object", "页面回读结果")
		decl.Result = contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomePartialFailure, contract.ResultOutcomePending, contract.ResultOutcomeFailure}, fields)
	} else if name == "wiki_edit_status" {
		decl.Selection.Examples = []string{"dws " + path + " --context-set <空间ID> --page-id <页面ID> --task-id <编辑回执任务ID>"}
	}
	spec := corecmd.Spec{
		Use: path[strings.LastIndex(path, " ")+1:], Short: title, Long: long,
		Flags: flags, Safety: contextReadSafety(), Contract: decl, OutputRollout: output.RolloutUnifiedActive, Example: strings.Join(decl.Selection.Examples, "\n"),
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
					return nil
				}
				id, _ := cmd.Flags().GetString("page-id")
				if id == "" || cmd.Flags().Changed("max-bytes") {
					return apperrors.NewValidation("按 Wiki 页面读取需要 --context-set 和 --page-id。--max-bytes 仅用于 --read-ref")
				}
			}
			return contextWikiValidate(cmd, collection != "")
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			if name == "wiki_page_get" && stringMapValue(args, "localReadRef") != "" {
				return runtime.retrieve(c, contextReadTool, map[string]any{"readRef": args["localReadRef"], "maxBytes": args["localMaxBytes"]}, "", false)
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

// The service currently returns a single authorized response, not a remote
// cursor. Bind each local cursor to the complete response and selection; a
// changed publication or permission window must never silently skip entries.
func contextWikiWindow(tool string, remote, result, args map[string]any, path string) (output.CommandResult, error) {
	parent := result
	field := path
	if path == "tree.pages" {
		var ok bool
		parent, ok = result["tree"].(map[string]any)
		if !ok {
			return nil, contextWikiInvalidResult()
		}
		field = "pages"
	}
	items, ok := parent[field].([]any)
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
	window := items[offset:end]
	if path == "tree.pages" {
		parent = maps.Clone(parent)
		data["tree"] = parent
		window = contextWikiPreviewPages(window, stringMapValue(remote, "contextSetId"), stringMapValue(remote, "versionToken"))
	} else {
		parent = data
	}
	parent[field] = window
	next := ""
	if end < len(items) {
		next = fingerprint + ":" + strconv.Itoa(end)
	}
	return output.Success(map[string]any{"contextSetId": remote["contextSetId"], "result": data}, output.WithMeta(&output.Meta{Count: output.NewCount(end - offset), Pagination: &output.Pagination{EndpointExhausted: next == "", NextToken: next, Pages: 1, Items: end - offset}})), nil
}

func contextWikiPreviewPages(items []any, scope, version string) []any {
	// Commands in JSON may be copied to a different shell or platform. Use
	// only arguments that the shared quoting rules consider safe unquoted.
	safeSelection := helpers.ShellQuoteArg(scope) == scope && (version == "" || helpers.ShellQuoteArg(version) == version)
	pages := make([]any, len(items))
	for i, item := range items {
		pages[i] = item
		page, ok := item.(map[string]any)
		if !ok {
			continue
		}
		page = maps.Clone(page)
		delete(page, "previewCommand")
		pages[i] = page
		id := stringMapValue(page, "pageId")
		if !safeSelection || len(id) > 8192 || helpers.ShellQuoteArg(id) != id {
			continue
		}
		command := "dws ec read --context-set=" + scope + " --page-id=" + id
		if version != "" {
			command += " --version-token=" + version
		}
		page["previewCommand"] = command
	}
	return pages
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
