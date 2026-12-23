// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package doc

import (
	"fmt"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/localio"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
)

var MediaList = shortcut.Shortcut{
	Service: "doc", Command: "+media-list", Product: productDoc,
	Description: "列出文档正文中的图片和附件资源，含表格单元格内嵌附件",
	Intent:      "当用户要发现文档内可下载或可定位的图片、附件及其 blockId/resourceId 时使用；正文和表格单元格内嵌附件都会返回，先取得稳定 ID，再交给 +media-download，禁止提取临时 URL 后 curl。",
	Risk:        shortcut.RiskRead,
	Safety:      contract.SafetySpec{Effect: "read", Risk: "low", Confirmation: "not_required", Idempotency: "idempotent"},
	Contract: docContract("+media-list", "列出文档正文中的图片和附件资源，含表格单元格内嵌附件",
		"当用户要发现文档内可下载或可定位的图片、附件及其 blockId/resourceId 时使用；正文和表格单元格内嵌附件都会返回，先取得稳定 ID，再交给 +media-download，禁止提取临时 URL 后 curl。",
		[]string{`dws doc +media-list --node <DOC_ID>`}),
	Flags: []shortcut.Flag{{Name: "node", Type: shortcut.FlagString, Desc: "文档 ID 或 URL", Required: true}},
	Tips:  []string{`dws doc +media-list --node <DOC_ID>`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		items, complete, err := listDocMediaItems(rt, rt.Str("node"))
		if err != nil {
			return err
		}
		envelope := docEnvelope("doc.media_list", map[string]any{"nodeId": rt.Str("node"), "count": len(items), "media": items})
		warnings := []string{}
		if !complete {
			warnings = append(warnings, "表格等嵌套容器内的附件扫描未完成，结果可能缺少表格单元格附件；请稍后重试同一命令")
		}
		return rt.Output(withDocWarnings(envelope, warnings))
	},
}

var MediaInsert = shortcut.Shortcut{
	Service: "doc", Command: "+media-insert", Product: productDoc,
	Description: "上传本地图片或文件并插入文档正文",
	Intent:      "当用户要把工作目录内的本地图片或附件作为正文 block 插入在线文档时使用；组合本地校验、上传凭证、OSS PUT 和插块，失败后保留稳定 ID，禁止改走手写 HTTP。",
	Risk:        shortcut.RiskWrite,
	Safety:      contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "unknown"},
	Contract: withDryRun(docContract("+media-insert", "上传本地图片或文件并插入文档正文",
		"当用户要把工作目录内的本地图片或附件作为正文 block 插入在线文档时使用；组合本地校验、上传凭证、OSS PUT 和插块，失败后保留稳定 ID，禁止改走手写 HTTP。",
		[]string{`dws doc +media-insert --node <DOC_ID> --file ./report.pdf`, `dws doc +media-insert --node <DOC_ID> --file ./image.png --ref-block <BLOCK_ID> --where after`}), contract.CoveredPreview(contract.DryRunPreviewPlan, contract.DryRunCommandReviewed, false).WithLegacyShape()),
	Flags: []shortcut.Flag{
		{Name: "file-view", Type: shortcut.FlagString, Enum: []string{"preview", "summary"}, Desc: "附件展示方式；仅附件有效，图片拒绝；省略沿用原默认"},
		{Name: "from-clipboard", Type: shortcut.FlagBool, Desc: "读取系统剪贴板PNG，与本地file及image互斥"},
		{Name: "node", Type: shortcut.FlagString, Desc: "文档 ID 或 URL", Required: true},
		{Name: "file", Type: shortcut.FlagString, Desc: "工作目录内已存在的相对文件路径", Required: false},
		{Name: "name", Type: shortcut.FlagString, Desc: "显示名称"},
		{Name: "mime-type", Type: shortcut.FlagString, Desc: "MIME 类型"},
		{Name: "index", Type: shortcut.FlagInt, Desc: "顶层插入索引"},
		{Name: "where", Type: shortcut.FlagString, Desc: "相对参考块的位置", Enum: []string{"before", "after"}},
		{Name: "ref-block", Type: shortcut.FlagString, Desc: "参考 block ID"},
	},
	Validate:    validateDocImageInput,
	Constraints: []shortcut.Constraint{{Kind: shortcut.ConstraintExactlyOne, Flags: []string{"file", "from-clipboard"}, Description: "必须且只能提供file或from-clipboard"}, {Kind: shortcut.ConstraintCustom, Flags: []string{"file"}, Description: "--file 必须是工作目录内存在且不能经符号链接逃逸的相对文件"}},
	Tips:        []string{`dws doc +media-insert --node <DOC_ID> --file ./report.pdf`, `dws doc +media-insert --node <DOC_ID> --file ./image.png --ref-block <BLOCK_ID> --where after`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return withDocClipboard(rt, func() error { return helpers.RunDocMediaInsertShortcut(rt.Command()) })
	},
}

var MediaDownload = shortcut.Shortcut{
	Service: "doc", Command: "+media-download", Product: productDoc,
	Description: "安全下载文档正文附件到工作目录",
	Intent:      "当用户已从 +media-list 拿到真实 resourceId，要把正文附件保存到工作目录时使用；CLI 内部换取临时链接并原子下载，默认拒绝覆盖；覆盖已有文件用 +download-overwrite。",
	Risk:        shortcut.RiskRead,
	Safety:      contract.SafetySpec{Effect: "read", Risk: "low", Confirmation: "not_required", Idempotency: "idempotent"},
	Contract: docContract("+media-download", "安全下载文档正文附件到工作目录",
		"当用户已从 +media-list 拿到真实 resourceId，要把正文附件保存到工作目录时使用；CLI 内部换取临时链接并原子下载，默认拒绝覆盖；覆盖已有文件用 +download-overwrite。",
		[]string{`dws doc +media-download --node <DOC_ID> --resource-id <RESOURCE_ID> --output ./downloads/`}),
	Flags: []shortcut.Flag{
		{Name: "node", Type: shortcut.FlagString, Desc: "文档 ID 或 URL", Required: true},
		{Name: "resource-id", Type: shortcut.FlagString, Desc: "附件 resourceId；--resource-id 必须是附件回执返回的 UUID", Required: true},
		{Name: "output", Type: shortcut.FlagString, Default: ".", Desc: "工作目录内相对路径（文件或目录）"},
	},
	Validate: func(rt *shortcut.RuntimeContext) error {
		if err := validateDocResourceID(rt.Str("resource-id")); err != nil {
			return err
		}
		return localio.ValidateOutput(rt.Str("output"))
	},
	Constraints: []shortcut.Constraint{
		{Kind: shortcut.ConstraintCustom, Flags: []string{"resource-id"}, Description: "--resource-id 必须是附件回执返回的 UUID"},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"output"}, Description: "--output 必须是工作目录内相对路径；默认 no-clobber"},
	},
	Tips:    []string{`dws doc +media-download --node <DOC_ID> --resource-id <RESOURCE_ID> --output ./downloads/`},
	Execute: executeMediaDownload,
}

var MediaPreview = shortcut.Shortcut{
	Service: "doc", Command: "+media-preview", Product: productDoc,
	Description: "下载正文媒体到受控临时目录并返回预览路径",
	Intent:      "当用户要临时查看文档附件或图片内容而不指定持久保存路径时使用；下载到独立临时目录并返回 artifact 路径；默认拒绝覆盖，覆盖已有文件用 +download-overwrite。",
	Risk:        shortcut.RiskRead,
	Safety:      contract.SafetySpec{Effect: "read", Risk: "low", Confirmation: "not_required", Idempotency: "idempotent"},
	Contract: docContract("+media-preview", "下载正文媒体到受控临时目录并返回预览路径",
		"当用户要临时查看文档附件或图片内容而不指定持久保存路径时使用；下载到独立临时目录并返回 artifact 路径；默认拒绝覆盖，覆盖已有文件用 +download-overwrite。",
		[]string{`dws doc +media-preview --node <DOC_ID> --resource-id <RESOURCE_ID>`}),
	Flags: []shortcut.Flag{
		{Name: "output", Shorthand: "o", Type: shortcut.FlagString, Desc: "可选：持久保存到工作目录内相对路径；不传使用临时目录"},
		{Name: "node", Type: shortcut.FlagString, Desc: "文档 ID 或 URL", Required: true},
		{Name: "resource-id", Type: shortcut.FlagString, Desc: "附件 resourceId；--resource-id 必须是附件回执返回的 UUID", Required: true},
	},
	Validate: func(rt *shortcut.RuntimeContext) error {
		if err := validateDocResourceID(rt.Str("resource-id")); err != nil {
			return err
		}
		if rt.Changed("output") {
			return localio.ValidateOutput(rt.Str("output"))
		}
		return nil
	},
	Constraints: []shortcut.Constraint{{Kind: shortcut.ConstraintCustom, Flags: []string{"resource-id"}, Description: "--resource-id 必须是附件回执返回的 UUID"}},
	Tips:        []string{`dws doc +media-preview --node <DOC_ID> --resource-id <RESOURCE_ID>`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		if rt.Changed("output") {
			return executeMediaDownload(rt)
		}
		if rt.DryRun() {
			return rt.Output(docEnvelope("doc.media_preview", map[string]any{"executed": false, "nodeId": rt.Str("node"), "resourceId": rt.Str("resource-id"), "output": "managed_temp_dir"}))
		}
		data, err := rt.CallMCPData(productDoc, "download_doc_attachment", map[string]any{"nodeId": rt.Str("node"), "resourceId": rt.Str("resource-id")})
		if err != nil {
			return docMediaResolveFailure(rt, rt.Str("node"), rt.Str("resource-id"), err)
		}
		dir, err := docMkdirTemp("", "dws-doc-preview-*")
		if err != nil {
			return err
		}
		result, err := downloadResolvedResource(rt, data, dir, ".")
		if err != nil {
			_ = docRemoveAll(dir)
			return docMediaRecoveryError("doc_media_preview_failed", "download", rt.Str("node"), rt.Str("resource-id"), err)
		}
		if result.SizeBytes <= 0 {
			_ = docRemoveAll(dir)
			return docMediaRecoveryError("doc_media_empty_download", "verify", rt.Str("node"), rt.Str("resource-id"), fmt.Errorf("下载结果为空"))
		}
		return rt.Output(docEnvelope("doc.media_preview", map[string]any{"nodeId": rt.Str("node"), "resourceId": rt.Str("resource-id"), "previewPath": result.AbsolutePath, "sizeBytes": result.SizeBytes, "verified": true}))
	},
}

var ResourceUpdate = shortcut.Shortcut{
	Service: "doc", Command: "+resource-update", Product: productDoc,
	Description: "从本地图片或 HTTPS URL 设置文档封面",
	Intent:      "当用户要设置或替换文档顶部封面图时使用；本地图片会先上传，HTTPS URL 由服务端转存。",
	Risk:        shortcut.RiskWrite,
	Safety:      contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "idempotent"},
	Contract: withDryRun(docContract("+resource-update", "从本地图片或 HTTPS URL 设置文档封面",
		"当用户要设置或替换文档顶部封面图时使用；本地图片会先上传，HTTPS URL 由服务端转存。",
		[]string{`dws doc +resource-update --node <DOC_ID> --image https://example.com/cover.png`, `dws doc +resource-update --node <DOC_ID> --file ./cover.png`}), contract.CoveredPreview(contract.DryRunPreviewRequest, contract.DryRunCommandReviewed, false).WithLegacyShape()),
	Flags: []shortcut.Flag{
		{Name: "from-clipboard", Type: shortcut.FlagBool, Desc: "读取系统剪贴板PNG，与本地file及image互斥"},
		{Name: "position", Type: shortcut.FlagString, Default: "0.5", Desc: "封面竖直位置[0,1]，0顶部、1底部；沿用原子接口坐标"},
		{Name: "node", Type: shortcut.FlagString, Desc: "文档 ID 或 URL", Required: true},
		{Name: "image", Type: shortcut.FlagString, Desc: "HTTPS 封面图片 URL"},
		{Name: "file", Type: shortcut.FlagString, Desc: "工作目录内已存在封面图片的相对路径"},
	},
	Validate: validateDocImageInput,
	Constraints: []shortcut.Constraint{
		{Kind: shortcut.ConstraintExactlyOne, Flags: []string{"image", "file", "from-clipboard"}, Description: "image/file/from-clipboard 必须且只能提供一个"},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"file"}, Description: "提供 --file 时必须是工作目录内已存在且不通过符号链接逃逸的相对路径"},
	},
	Tips: []string{`dws doc +resource-update --node <DOC_ID> --image https://example.com/cover.png`, `dws doc +resource-update --node <DOC_ID> --file ./cover.png`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return withDocClipboard(rt, func() error { return helpers.RunDocResourceUpdateShortcut(rt.Command()) })
	},
}

var ResourceDownload = shortcut.Shortcut{
	Service: "doc", Command: "+resource-download", Product: productDoc,
	Description: "读取并安全下载当前文档封面",
	Intent:      "当用户要把当前文档封面保存到本地时使用；先读 style，必要时用 resourceId 换临时链接，再按安全本地下载策略保存；默认拒绝覆盖，覆盖已有文件用 +download-overwrite。",
	Risk:        shortcut.RiskRead,
	Safety:      contract.SafetySpec{Effect: "read", Risk: "low", Confirmation: "not_required", Idempotency: "idempotent"},
	Contract: docContract("+resource-download", "读取并安全下载当前文档封面",
		"当用户要把当前文档封面保存到本地时使用；先读 style，必要时用 resourceId 换临时链接，再按安全本地下载策略保存；默认拒绝覆盖，覆盖已有文件用 +download-overwrite。",
		[]string{`dws doc +resource-download --node <DOC_ID> --output ./cover.png`}),
	Flags: []shortcut.Flag{
		{Name: "node", Type: shortcut.FlagString, Desc: "文档 ID 或 URL", Required: true},
		{Name: "output", Type: shortcut.FlagString, Default: ".", Desc: "工作目录内相对路径（文件或目录）"},
	},
	Validate:    func(rt *shortcut.RuntimeContext) error { return localio.ValidateOutput(rt.Str("output")) },
	Constraints: []shortcut.Constraint{{Kind: shortcut.ConstraintCustom, Flags: []string{"output"}, Description: "--output 必须是工作目录内相对路径；默认 no-clobber"}},
	Tips:        []string{`dws doc +resource-download --node <DOC_ID> --output ./cover.png`},
	Execute:     executeResourceDownload,
}

var ResourceDelete = shortcut.Shortcut{
	Service: "doc", Command: "+resource-delete", Product: productDoc,
	Description: "幂等清除文档封面",
	Intent:      "当用户明确要移除文档当前封面时使用；发送 cover clear，重复执行保持无封面状态。",
	Risk:        shortcut.RiskHighWrite,
	Safety:      contract.SafetySpec{Effect: "destructive", Risk: "high", Confirmation: "user_required", Idempotency: "idempotent"},
	Contract: docContract("+resource-delete", "幂等清除文档封面",
		"当用户明确要移除文档当前封面时使用；发送 cover clear，重复执行保持无封面状态。",
		[]string{`dws doc +resource-delete --node <DOC_ID>`}),
	Flags: []shortcut.Flag{{Name: "node", Type: shortcut.FlagString, Desc: "文档 ID 或 URL", Required: true}},
	Tips:  []string{`dws doc +resource-delete --node <DOC_ID>`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{"nodeId": rt.Str("node"), "cover": map[string]any{"action": "clear"}}
		if rt.DryRun() {
			return rt.Output(docEnvelope("doc.resource_delete", map[string]any{"executed": false, "params": params}))
		}
		return rt.CallMCP("update_document_style", params)
	},
}

var BackgroundUpdate = shortcut.Shortcut{
	Service: "doc", Command: "+background-update", Product: productDoc,
	Description: "设置文档 #RRGGBB 背景纯色",
	Intent:      "当用户要设置在线文档背景纯色时使用；只接受 #RRGGBB，不支持背景图片。",
	Risk:        shortcut.RiskWrite,
	Safety:      contract.SafetySpec{Effect: "write", Risk: "low", Confirmation: "not_required", Idempotency: "idempotent"},
	Contract: docContract("+background-update", "设置文档 #RRGGBB 背景纯色",
		"当用户要设置在线文档背景纯色时使用；只接受 #RRGGBB，不支持背景图片。",
		[]string{`dws doc +background-update --node <DOC_ID> --color "#E8F2FE"`}),
	Flags: []shortcut.Flag{{Name: "node", Type: shortcut.FlagString, Desc: "文档 ID 或 URL", Required: true}, {Name: "color", Type: shortcut.FlagString, Desc: "#RRGGBB 背景色", Required: true}},
	Tips:  []string{`dws doc +background-update --node <DOC_ID> --color "#E8F2FE"`},
	Validate: func(rt *shortcut.RuntimeContext) error {
		color := rt.Str("color")
		if len(color) != 7 || color[0] != '#' {
			return apperrors.NewValidation("--color 必须是 #RRGGBB")
		}
		for _, char := range color[1:] {
			if !strings.ContainsRune("0123456789abcdefABCDEF", char) {
				return apperrors.NewValidation("--color 必须是 #RRGGBB")
			}
		}
		return nil
	},
	Constraints: []shortcut.Constraint{{Kind: shortcut.ConstraintCustom, Flags: []string{"color"}, Description: "#RRGGBB"}},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("update_document_style", map[string]any{"nodeId": rt.Str("node"), "background": map[string]any{"action": "set", "backgroundColor": rt.Str("color")}})
	},
}

var BackgroundDelete = shortcut.Shortcut{
	Service: "doc", Command: "+background-delete", Product: productDoc,
	Description: "清除文档背景色",
	Intent:      "当用户明确要恢复文档默认背景、移除当前背景色时使用；执行 background clear 并要求确认。",
	Risk:        shortcut.RiskWrite,
	Safety:      contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "idempotent"},
	Contract: docContract("+background-delete", "清除文档背景色",
		"当用户明确要恢复文档默认背景、移除当前背景色时使用；执行 background clear 并要求确认。",
		[]string{`dws doc +background-delete --node <DOC_ID>`}),
	Flags: []shortcut.Flag{{Name: "node", Type: shortcut.FlagString, Desc: "文档 ID 或 URL", Required: true}},
	Tips:  []string{`dws doc +background-delete --node <DOC_ID>`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{"nodeId": rt.Str("node"), "background": map[string]any{"action": "clear"}}
		if rt.DryRun() {
			return rt.Output(docEnvelope("doc.background_delete", map[string]any{"executed": false, "params": params}))
		}
		return rt.CallMCP("update_document_style", params)
	},
}

func executeMediaDownload(rt *shortcut.RuntimeContext) error {
	if rt.DryRun() {
		return rt.Output(docEnvelope("doc.media_download", map[string]any{"executed": false, "nodeId": rt.Str("node"), "resourceId": rt.Str("resource-id"), "output": rt.Str("output")}))
	}
	data, err := rt.CallMCPData(productDoc, "download_doc_attachment", map[string]any{"nodeId": rt.Str("node"), "resourceId": rt.Str("resource-id")})
	if err != nil {
		return docMediaResolveFailure(rt, rt.Str("node"), rt.Str("resource-id"), err)
	}
	cwd, err := docGetwd()
	if err != nil {
		return err
	}
	result, err := downloadResolvedResource(rt, data, cwd, rt.Str("output"))
	if err != nil {
		return docMediaRecoveryError("doc_media_download_failed", "download", rt.Str("node"), rt.Str("resource-id"), err)
	}
	if result.SizeBytes <= 0 {
		return docMediaRecoveryError("doc_media_empty_download", "verify", rt.Str("node"), rt.Str("resource-id"), fmt.Errorf("下载结果为空"))
	}
	return outputDocDownload(rt, "doc.media_download", map[string]any{"nodeId": rt.Str("node"), "resourceId": rt.Str("resource-id"), "localPath": result.RelativePath, "sizeBytes": result.SizeBytes, "verified": true})
}

func docMediaRecoveryError(reason, stage, nodeID, resourceID string, cause error) error {
	return apperrors.NewAPI(
		"文档媒体操作未完成；已保留 nodeId/resourceId，请稍后重试同一 shortcut，禁止改用临时 URL 或手写 HTTP",
		apperrors.WithOperation("doc.media_download"),
		apperrors.WithReason(reason),
		apperrors.WithFailureStage(stage),
		apperrors.WithExecutionStarted(false),
		apperrors.WithRetryable(true),
		apperrors.WithActions(
			fmt.Sprintf("dws doc +media-download --node %s --resource-id %s --output <工作目录相对路径>", nodeID, resourceID),
			"不要 curl/wget 临时 OSS URL，不要安装本地下载或文档转换依赖",
		),
		apperrors.WithDetails(map[string]any{
			"contractVersion": "doc.operation.v1",
			"status":          "incomplete",
			"nodeId":          nodeID,
			"resourceId":      resourceID,
			"stage":           stage,
		}),
		apperrors.WithCause(cause),
	)
}

// listDocMediaItems merges an element-format listing with a jsonml
// deep scan so media nested inside table cells (which element format
// collapses to text) is still discovered. complete=false means the nested
// scan failed; element-level items are still returned so callers can
// degrade with a warning instead of failing the whole listing.
func listDocMediaItems(rt *shortcut.RuntimeContext, nodeID string) ([]map[string]any, bool, error) {
	data, err := rt.CallMCPData(productDoc, "list_document_blocks", map[string]any{"nodeId": nodeID, "format": "element"})
	if err != nil {
		return nil, false, err
	}
	items := collectMediaItems(data)
	all, err := readAllDocumentBlocks(rt, map[string]any{"nodeId": nodeID, "format": "jsonml"})
	if err != nil {
		return items, false, nil
	}
	// readAllDocumentBlocks 的成功返回必含 blocks 数组，无需重复校验。
	blocks, _ := documentBlockEntries(all)
	items = helpers.MergeMediaItems(items, helpers.CollectJSONMLMediaItems(blocks))
	return items, true, nil
}

// docMediaResolveFailure turns a download_doc_attachment resolve failure into
// a deterministic diagnosis: when the requested resourceId is provably not one
// of the document's media resources, the error lists the real resourceIds
// instead of inviting blind retries. When the id is valid, any media row is
// URL-only (its resourceId cannot be enumerated), or the media scan cannot
// complete, the original retryable server-fault semantics are kept.
func docMediaResolveFailure(rt *shortcut.RuntimeContext, nodeID, resourceID string, cause error) error {
	fallback := func() error {
		return docMediaRecoveryError("doc_media_resolve_failed", "resolve_download", nodeID, resourceID, cause)
	}
	items, complete, err := listDocMediaItems(rt, nodeID)
	if err != nil || !complete {
		return fallback()
	}
	candidates := []string{}
	candidateSeen := map[string]bool{}
	for _, item := range items {
		id, _ := item["resourceId"].(string)
		if id == "" {
			// URL-only 行隐藏了真实 resourceId，身份清单不完整；此时把瞬时
			// 失败改判为"不属于文档"会引导用户下载错误附件，保留可重试语义。
			return fallback()
		}
		if candidateSeen[id] {
			continue
		}
		if id == resourceID {
			return fallback()
		}
		candidateSeen[id] = true
		candidates = append(candidates, id)
	}
	message := fmt.Sprintf("resourceId %s 不属于文档 %s 的正文媒体资源；表格单元格内附件的卡片 metadata.id 和块 uuid 不是 resourceId，请改用下列真实 resourceId 重试", resourceID, nodeID)
	if len(candidates) == 0 {
		message = fmt.Sprintf("resourceId %s 无法解析，且文档 %s 未发现可下载的正文媒体资源；请先执行 dws doc +media-list --node %s 确认", resourceID, nodeID, nodeID)
	}
	return apperrors.NewAPI(
		message,
		apperrors.WithOperation("doc.media_download"),
		apperrors.WithReason("doc_media_resource_id_not_in_document"),
		apperrors.WithFailureStage("resolve_download"),
		apperrors.WithExecutionStarted(false),
		apperrors.WithRetryable(false),
		apperrors.WithActions(
			"dws doc +media-list --node "+nodeID+" （使用返回的 resourceId，不要使用卡片 metadata.id 或块 uuid）",
			"dws doc +media-download --node "+nodeID+" --resource-id <上面列表中的 resourceId> --output <工作目录相对路径>",
			"不要 curl/wget 临时 OSS URL，不要安装本地下载或文档转换依赖",
		),
		apperrors.WithDetails(map[string]any{
			"contractVersion":      "doc.operation.v1",
			"status":               "incomplete",
			"nodeId":               nodeID,
			"resourceId":           resourceID,
			"stage":                "resolve_download",
			"candidateResourceIds": candidates,
			"candidateCount":       len(candidates),
		}),
		apperrors.WithCause(cause),
	)
}

func executeResourceDownload(rt *shortcut.RuntimeContext) error {
	style, err := rt.CallMCPData(productDoc, "get_document_style", map[string]any{"nodeId": rt.Str("node")})
	if err != nil {
		return err
	}
	if rt.DryRun() {
		return rt.Output(docEnvelope("doc.resource_download", map[string]any{"executed": false, "styleResolved": true, "output": rt.Str("output")}))
	}
	resourceURL := nestedStringDeep(style, "imageUrl", "resourceUrl", "downloadUrl", "url")
	resourceID := nestedStringDeep(style, "resourceId")
	data := style
	if resourceURL == "" && resourceID != "" {
		data, err = rt.CallMCPData(productDoc, "download_doc_attachment", map[string]any{"nodeId": rt.Str("node"), "resourceId": resourceID})
		if err != nil {
			return err
		}
	} else if resourceURL != "" {
		data = map[string]any{"downloadUrl": resourceURL}
	}
	if nestedStringDeep(data, "downloadUrl", "resourceUrl", "imageUrl", "url") == "" {
		return apperrors.NewAPI("当前文档没有可下载的封面，或 style 响应缺少资源地址")
	}
	cwd, err := docGetwd()
	if err != nil {
		return err
	}
	result, err := downloadResolvedResource(rt, data, cwd, rt.Str("output"))
	if err != nil {
		return err
	}
	return outputDocDownload(rt, "doc.resource_download", map[string]any{"localPath": result.RelativePath, "sizeBytes": result.SizeBytes})
}

func downloadResolvedResource(rt *shortcut.RuntimeContext, data map[string]any, baseDir, output string) (localio.DownloadResult, error) {
	resourceURL := nestedStringDeep(data, "downloadUrl", "resourceUrl", "imageUrl", "url")
	if resourceURL == "" {
		return localio.DownloadResult{}, apperrors.NewAPI("附件下载响应缺少 downloadUrl/resourceUrl")
	}
	headers := map[string]string{}
	if raw := nestedMap(data)["headers"]; raw != nil {
		if values, ok := raw.(map[string]any); ok {
			for key, value := range values {
				if text, ok := value.(string); ok {
					headers[key] = text
				}
			}
		}
	}
	return docDownload(rt.Command().Context(), resourceURL, localio.DownloadOptions{BaseDir: baseDir, Output: output, PreferredName: nestedStringDeep(data, "fileName", "name"), Headers: headers, Overwrite: rt.Command().Name() == downloadOverwriteCommand})
}

func collectMediaItems(value any) []map[string]any {
	var out []map[string]any
	var walk func(any, string)
	walk = func(current any, inheritedID string) {
		switch typed := current.(type) {
		case map[string]any:
			blockID := blockIdentity(typed, inheritedID)
			resourceID := fmt.Sprint(typed["resourceId"])
			resourceURL := ""
			for _, key := range []string{"resourceUrl", "src", "imageUrl", "downloadUrl"} {
				if text, ok := typed[key].(string); ok && text != "" {
					resourceURL = text
					break
				}
			}
			if (resourceID != "" && resourceID != "<nil>") || resourceURL != "" {
				row := map[string]any{"blockId": blockID}
				if resourceID != "" && resourceID != "<nil>" {
					row["resourceId"] = resourceID
				}
				if resourceURL != "" {
					row["resourceUrl"] = resourceURL
				}
				for _, key := range []string{"name", "type", "mimeType", "viewType"} {
					if value, ok := typed[key]; ok {
						row[key] = value
					}
				}
				out = append(out, row)
			}
			for _, child := range typed {
				walk(child, blockID)
			}
		case []any:
			for _, child := range typed {
				walk(child, inheritedID)
			}
		}
	}
	walk(value, "")
	return out
}

func nestedStringDeep(value any, keys ...string) string {
	switch typed := value.(type) {
	case map[string]any:
		for _, key := range keys {
			if text, ok := typed[key].(string); ok && strings.TrimSpace(text) != "" {
				return strings.TrimSpace(text)
			}
		}
		for _, child := range typed {
			if found := nestedStringDeep(child, keys...); found != "" {
				return found
			}
		}
	case []any:
		for _, child := range typed {
			if found := nestedStringDeep(child, keys...); found != "" {
				return found
			}
		}
	}
	return ""
}

func init() {
	registerDocShortcuts(MediaList, MediaInsert, MediaDownload, MediaPreview, ResourceUpdate, ResourceDownload, ResourceDelete, BackgroundUpdate, BackgroundDelete)
}
