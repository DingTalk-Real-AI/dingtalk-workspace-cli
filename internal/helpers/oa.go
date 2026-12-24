package helpers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

// computeFileMD5 is the function used to calculate file MD5. Tests can override via direct assignment.
var computeFileMD5 = fileMD5Hex

func decodeOARequest(raw string) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewBufferString(raw))
	dec.UseNumber()
	var request map[string]any
	if err := dec.Decode(&request); err != nil || request == nil {
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("JSON 请求不能为 null")
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("JSON 请求包含多余内容")
	}
	return request, nil
}

func oaFormValues(raw string) ([]map[string]string, error) {
	var values map[string]string
	if err := json.Unmarshal([]byte(raw), &values); err != nil {
		return nil, err
	}
	result := make([]map[string]string, 0, len(values))
	for name, value := range values {
		result = append(result, map[string]string{"name": name, "value": value})
	}
	return result, nil
}

func parseOAAttachmentFileInfos(raw string) ([]map[string]any, error) {
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	var items []map[string]any
	if err := decoder.Decode(&items); err != nil {
		return nil, fmt.Errorf("--file-infos JSON 解析失败: %w", err)
	}
	if err := rejectTrailingOAAttachmentJSON(decoder); err != nil {
		return nil, err
	}
	if len(items) < 1 || len(items) > 10 {
		return nil, fmt.Errorf("--file-infos 必须包含 1 至 10 个文件")
	}

	infos := make([]map[string]any, 0, len(items))
	for index, item := range items {
		for name := range item {
			if name != "spaceId" && name != "fileId" {
				return nil, fmt.Errorf("--file-infos 第 %d 项包含未知字段 %q", index+1, name)
			}
		}

		spaceValue, ok := item["spaceId"]
		if !ok {
			return nil, fmt.Errorf("--file-infos 第 %d 项缺少 spaceId", index+1)
		}
		spaceID, ok := spaceValue.(json.Number)
		if !ok {
			return nil, fmt.Errorf("--file-infos 第 %d 项 spaceId 必须是数字", index+1)
		}

		fileValue, ok := item["fileId"]
		if !ok {
			return nil, fmt.Errorf("--file-infos 第 %d 项缺少 fileId", index+1)
		}
		fileID, ok := fileValue.(string)
		if !ok {
			return nil, fmt.Errorf("--file-infos 第 %d 项 fileId 必须是字符串", index+1)
		}
		fileID = strings.TrimSpace(fileID)
		if fileID == "" {
			return nil, fmt.Errorf("--file-infos 第 %d 项 fileId 不能为空", index+1)
		}

		infos = append(infos, map[string]any{"spaceId": spaceID, "fileId": fileID})
	}
	return infos, nil
}

func rejectTrailingOAAttachmentJSON(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return fmt.Errorf("--file-infos JSON 包含多余内容")
		}
		return fmt.Errorf("--file-infos JSON 解析失败: %w", err)
	}
	return nil
}

func validateOAAttachmentFileInfos(cmd *cobra.Command, _ []string) error {
	raw, _ := cmd.Flags().GetString("file-infos")
	_, err := parseOAAttachmentFileInfos(raw)
	return err
}

func validateOAPreviewFileIDs(cmd *cobra.Command, _ []string) error {
	fileIDs, _ := cmd.Flags().GetStringSlice("file-ids")
	if len(fileIDs) > 20 {
		return fmt.Errorf("--file-ids 最多包含 20 个附件 ID")
	}
	for index, fileID := range fileIDs {
		if strings.TrimSpace(fileID) == "" {
			return fmt.Errorf("--file-ids 第 %d 项不能为空", index+1)
		}
	}
	return nil
}

func callOAAttachmentResult(cmd *cobra.Command, tool string, args map[string]any) (output.CommandResult, error) {
	return callOAAttachmentResultCtx(cmd.Context(), tool, args)
}

// callOAAttachmentResultCtx 复用统一结果投影逻辑，但允许调用方传入自定义 context
// （例如 upload 命令的 10 分钟超时）：调用 oa/<tool>，提取 result 并包装为 output.Success。
func callOAAttachmentResultCtx(ctx context.Context, tool string, args map[string]any) (output.CommandResult, error) {
	data, err := CallMCPToolDataOnServer(ctx, "oa", tool, args)
	if err != nil {
		return nil, err
	}
	response, ok := data.(map[string]any)
	if !ok {
		return nil, apperrors.NewInternal(fmt.Sprintf("oa/%s 返回值不是 JSON 对象", tool))
	}
	result, ok := response["result"]
	if !ok {
		return nil, apperrors.NewInternal(fmt.Sprintf("oa/%s 返回值缺少 result", tool))
	}
	return output.Success(result), nil
}

// validateOAAttachmentCommitResult 校验 commit_attachment_upload_info 的原始 result
// 包含构造 DDAttachment 所需的全部必需字段，并将 spaceId/fileSize 归一化为声明的 integer
// 类型（int64），确保输出始终符合 ResultSpec schema。当字段缺失或类型错误时返回 Validation
// 错误，避免 Agent 拿到空 fileId 后组装无效的审批表单。
func validateOAAttachmentCommitResult(result any) (map[string]any, error) {
	resultMap, ok := result.(map[string]any)
	if !ok || resultMap == nil {
		return nil, apperrors.NewValidation("oa/commit_attachment_upload_info 返回值 result 不是有效的 JSON 对象")
	}

	// spaceId — 接受 string 或 number，归一化为 int64
	switch v := resultMap["spaceId"].(type) {
	case string:
		if strings.TrimSpace(v) == "" {
			return nil, apperrors.NewValidation("oa/commit_attachment_upload_info 返回值缺少必需字段 spaceId")
		}
		parsed, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err != nil {
			return nil, apperrors.NewValidation("oa/commit_attachment_upload_info 返回值字段 spaceId 不是有效整数")
		}
		resultMap["spaceId"] = parsed
	case float64:
		// numeric spaceId — keep as-is (already matches JSON number)
	case json.Number:
		parsed, err := v.Int64()
		if err != nil {
			return nil, apperrors.NewValidation("oa/commit_attachment_upload_info 返回值字段 spaceId 不是有效整数")
		}
		resultMap["spaceId"] = parsed
	default:
		return nil, apperrors.NewValidation("oa/commit_attachment_upload_info 返回值缺少必需字段 spaceId")
	}

	// fileName — must be non-empty string
	if s, ok := resultMap["fileName"].(string); !ok || strings.TrimSpace(s) == "" {
		return nil, apperrors.NewValidation("oa/commit_attachment_upload_info 返回值缺少必需字段 fileName")
	}

	// fileSize — must be > 0 (number)，归一化 json.Number → int64
	switch v := resultMap["fileSize"].(type) {
	case float64:
		if v <= 0 {
			return nil, apperrors.NewValidation("oa/commit_attachment_upload_info 返回值字段 fileSize 必须大于 0")
		}
	case json.Number:
		parsed, err := v.Int64()
		if err != nil || parsed <= 0 {
			return nil, apperrors.NewValidation("oa/commit_attachment_upload_info 返回值字段 fileSize 必须大于 0")
		}
		resultMap["fileSize"] = parsed
	default:
		return nil, apperrors.NewValidation("oa/commit_attachment_upload_info 返回值缺少必需字段 fileSize")
	}

	// fileId — must be non-empty string
	if s, ok := resultMap["fileId"].(string); !ok || strings.TrimSpace(s) == "" {
		return nil, apperrors.NewValidation("oa/commit_attachment_upload_info 返回值缺少必需字段 fileId")
	}

	return resultMap, nil
}

// parseOAAttachmentUploadInfo 解析 oa/init_attachment_upload_info 的返回，提取首个上传地址、
// 签名请求头与 uploadKey。OA 的返回结构为 result.resourceUrls([]string)、result.headers(object)、
// result.uploadKey(string)，与钉盘 doc 的 resourceUrl（单数）不同，因此单独实现。
func parseOAAttachmentUploadInfo(text string) (resourceURL string, headers map[string]string, uploadKey string, err error) {
	var data map[string]any
	if err = json.Unmarshal([]byte(text), &data); err != nil {
		return "", nil, "", apperrors.NewInternal(fmt.Sprintf("解析 init_attachment_upload_info 返回失败: %v", err))
	}
	result, ok := data["result"].(map[string]any)
	if !ok {
		return "", nil, "", apperrors.NewInternal("oa/init_attachment_upload_info 返回值缺少 result")
	}

	uploadKey, _ = result["uploadKey"].(string)
	if strings.TrimSpace(uploadKey) == "" {
		return "", nil, "", apperrors.NewValidation("oa/init_attachment_upload_info 返回值缺少 uploadKey")
	}

	rawURLs, ok := result["resourceUrls"].([]any)
	if !ok || len(rawURLs) == 0 {
		return "", nil, "", apperrors.NewValidation("oa/init_attachment_upload_info 返回值缺少 resourceUrls")
	}
	resourceURL, _ = rawURLs[0].(string)
	if strings.TrimSpace(resourceURL) == "" {
		return "", nil, "", apperrors.NewValidation("oa/init_attachment_upload_info 首个 resourceUrls 为空")
	}

	rawHeaders, ok := result["headers"].(map[string]any)
	if !ok {
		return "", nil, "", apperrors.NewValidation("oa/init_attachment_upload_info 返回值缺少 headers")
	}
	headers = make(map[string]string)
	for key, value := range rawHeaders {
		if str, ok := value.(string); ok {
			headers[key] = str
		}
	}
	if strings.TrimSpace(headers["Authorization"]) == "" || strings.TrimSpace(headers["x-oss-date"]) == "" {
		return "", nil, "", apperrors.NewValidation("oa/init_attachment_upload_info headers 缺少必需的签名字段 Authorization 或 x-oss-date")
	}
	return resourceURL, headers, uploadKey, nil
}

// runOAAttachmentUpload 端到端上传审批附件：init 获取 OSS 上传凭证 → HTTP PUT 上传文件字节
// → commit 提交入库，一条命令完成三步。PUT 复用包级 httpPutFile（它会删除 Content-Type 并
// 写入签名请求头，避免钉钉 OSS SignatureDoesNotMatch），不要在此重复实现。
func runOAAttachmentUpload(cmd *cobra.Command, _ []string) error {
	filePath := strings.TrimSpace(mustGetFlag(cmd, "file"))
	if filePath == "" {
		return apperrors.NewValidation("--file 不能为空")
	}
	info, err := os.Stat(filePath)
	if err != nil {
		return apperrors.NewValidation(fmt.Sprintf("无法读取文件 %s: %v", filePath, err))
	}
	if info.IsDir() {
		return apperrors.NewValidation(fmt.Sprintf("%s 是目录，不是文件", filePath))
	}
	fileSize := info.Size()

	fileName := strings.TrimSpace(mustGetFlag(cmd, "file-name"))
	if fileName == "" {
		fileName = filepath.Base(filePath)
	}

	md5Hex := strings.TrimSpace(mustGetFlag(cmd, "md5"))
	if md5Hex == "" {
		md5Hex, err = computeFileMD5(filePath)
		if err != nil {
			return apperrors.NewInternal(fmt.Sprintf("计算文件 MD5 失败: %v", err))
		}
	}

	// --dry-run：本地只读工作（校验、Stat、大小、文件名、MD5）已完成，
	// 在任何远程调用（init/PUT/commit）之前 early return，输出 plan 预览。
	// 本命令是 RolloutUnifiedActive，必须经 output.StoreResult 存入统一结果，
	// 不能直接 PrintJSON（否则框架报 "returned without a CommandResult"）。
	// 不伪造 uploadKey/resourceURL/fileId/spaceId——它们只能由远程调用返回。
	if deps.Caller.DryRun() {
		return output.StoreResult(cmd.Context(), output.Success(map[string]any{
			"dry_run":      true,
			"executed":     false,
			"preview_kind": "plan",
			"operation":    "attachment_upload",
			"source":       "oa",
			"file":         filePath,
			"file_name":    fileName,
			"file_size":    fileSize,
			"md5":          md5Hex,
			"steps": []map[string]any{
				{
					"tool":   "oa/init_attachment_upload_info",
					"args":   map[string]any{"fileName": fileName, "fileSize": fileSize, "md5": md5Hex},
					"status": "planned",
				},
				{
					"tool":   "HTTP PUT",
					"args":   map[string]any{"file": filePath, "fileSize": fileSize},
					"status": "planned",
				},
				{
					"tool":     "oa/commit_attachment_upload_info",
					"args":     map[string]any{"fileName": fileName, "fileSize": fileSize},
					"requires": []string{"uploadKey from oa/init_attachment_upload_info"},
					"status":   "planned",
				},
			},
		}, output.WithDryRun()))
	}

	ctx, cancel := context.WithTimeout(cmd.Context(), filePutFlowTimeout())
	defer cancel()

	// Step 1: 初始化上传，拿到 OSS 上传地址、签名头与 uploadKey。
	initText, err := callMCPToolReturnTextOnServer(ctx, "oa", "init_attachment_upload_info", map[string]any{
		"fileName": fileName,
		"fileSize": float64(fileSize),
		"md5":      md5Hex,
	})
	if err != nil {
		return err
	}
	resourceURL, headers, uploadKey, err := parseOAAttachmentUploadInfo(initText)
	if err != nil {
		return err
	}

	// Step 2: HTTP PUT 文件字节到 OSS（复用 httpPutFile，勿重复实现）。
	if err := httpPutFile(ctx, resourceURL, headers, filePath, fileSize); err != nil {
		return err
	}

	// Step 3: 提交上传信息完成入库，校验必需字段后以统一输出渲染 commit 结果。
	commitData, err := CallMCPToolDataOnServer(ctx, "oa", "commit_attachment_upload_info", map[string]any{
		"fileName":  fileName,
		"uploadKey": uploadKey,
		"fileSize":  float64(fileSize),
	})
	if err != nil {
		return err
	}
	commitResp, ok := commitData.(map[string]any)
	if !ok {
		return apperrors.NewInternal("oa/commit_attachment_upload_info 返回值不是 JSON 对象")
	}
	commitResult, _ := commitResp["result"]
	normalized, err := validateOAAttachmentCommitResult(commitResult)
	if err != nil {
		return err
	}
	return output.StoreResult(cmd.Context(), output.Success(normalized))
}

func newOAAttachmentCommand() *cobra.Command {
	attachmentCmd := newGroupCommand(&cobra.Command{
		Use:   "attachment",
		Short: "审批附件授权、上传、下载与链接管理",
		RunE:  groupRunE,
	})

	downloadURLCmd := NewLeafCommand(LeafSpec{
		Use:           "download-url",
		Short:         "获取审批附件下载链接",
		Example:       "  dws oa approval attachment download-url --instance-id <processInstanceId> --file-id <fileId>",
		Server:        "oa",
		Tool:          "get_attachment_download_url",
		OutputRollout: output.RolloutUnifiedActive,
		ResultCall:    callOAAttachmentResult,
		Flags: []LeafFlag{
			{Name: "instance-id", Usage: "审批实例 ID (必填)", Bind: "processInstanceId", Trim: true, Required: true, MarkRequired: true},
			{Name: "file-id", Usage: "审批附件文件 ID (必填)", Bind: "fileId", Trim: true, Required: true, MarkRequired: true},
			{Name: "with-comment-attachment", Usage: "是否包含评论中的附件", Kind: LeafBool, Bind: "withCommentAttachment"},
		},
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "oa",
				Name:           "get_attachment_download_url",
				CanonicalPath:  "oa.get_attachment_download_url",
				CLIPath:        "oa approval attachment download-url",
				PrimaryCLIPath: "oa approval attachment download-url",
			},
			Description: "获取审批附件下载授权并生成临时下载链接",
			Result: &contract.ResultSpec{
				Outcomes:       []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				DataSchema:     json.RawMessage(`{"type":"object","description":"审批附件临时下载信息","properties":{"spaceId":{"type":"integer","description":"审批附件所在钉盘空间 ID"},"agentId":{"type":"integer","description":"审批应用 Agent ID"},"downloadUri":{"type":"string","description":"带临时授权签名的附件下载链接"},"class":{"type":"string","description":"服务端响应类型标识"},"fileId":{"type":"string","description":"审批附件文件 ID"}},"required":["spaceId","agentId","downloadUri","fileId"],"additionalProperties":true}`),
				SensitivePaths: []string{"downloadUri"},
			},
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "oa", RPCName: "get_attachment_download_url"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "获取审批实例中指定附件的临时下载链接",
				UseWhen:      []string{"已从审批详情获得 processInstanceId 和 fileId，需要获取附件下载链接时"},
				AvoidWhen: []string{
					"只需查看审批表单和附件元数据时使用 dws oa approval detail",
					"需要将附件真正保存到本地时不要误认为本命令会下载文件；它只返回链接",
				},
				Examples: []string{"dws oa approval attachment download-url --instance-id <processInstanceId> --file-id <fileId>"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "instance-id", Property: "processInstanceId", InterfaceType: "string"},
				{Name: "file-id", Property: "fileId", InterfaceType: "string"},
				{Name: "with-comment-attachment", Property: "withCommentAttachment", InterfaceType: "boolean"},
			},
		},
	})

	authorizeDownloadCmd := NewLeafCommand(LeafSpec{
		Use:           "authorize-download",
		Short:         "授权当前用户下载审批钉盘文件",
		Long:          "批量授权当前用户下载指定的审批钉盘文件。",
		Example:       `  dws oa approval attachment authorize-download --file-infos '[{"spaceId":27827223951,"fileId":"232271651278"}]'`,
		Server:        "oa",
		Tool:          "auth_download_file",
		OutputRollout: output.RolloutUnifiedActive,
		ResultCall:    callOAAttachmentResult,
		Flags: []LeafFlag{
			{
				Name: "file-infos", Usage: "审批钉盘文件信息 JSON 数组 (必填)",
				Bind: "fileInfos", Trim: true, Required: true, MarkRequired: true,
				Transform: func(raw string) (any, error) {
					return parseOAAttachmentFileInfos(raw)
				},
			},
		},
		Constraints: []LeafConstraint{{
			Kind: corecmd.Custom, Flags: []string{"file-infos"},
			Description: "文件信息列表必须包含 1 至 10 项",
		}},
		Validate: validateOAAttachmentFileInfos,
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "oa",
				Name:           "auth_download_file",
				CanonicalPath:  "oa.auth_download_file",
				CLIPath:        "oa approval attachment authorize-download",
				PrimaryCLIPath: "oa approval attachment authorize-download",
			},
			Description: "批量授权当前用户下载指定的审批钉盘文件",
			Result: &contract.ResultSpec{
				Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				DataSchema: json.RawMessage(`{"type":"boolean","description":"是否成功为当前用户授予审批钉盘文件下载权限"}`),
			},
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "oa", RPCName: "auth_download_file"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "使用审批钉盘 spaceId/fileId 批量授权当前用户下载文件",
				UseWhen:      []string{"已有一个或多个审批钉盘文件的 spaceId 和 fileId，需要为当前用户取得下载权限时"},
				AvoidWhen: []string{
					"需要生成单个审批附件下载链接时使用 attachment download-url",
					"需要授权在审批单内预览附件时使用 attachment authorize-preview",
				},
				Examples: []string{`dws oa approval attachment authorize-download --file-infos '[{"spaceId":27827223951,"fileId":"232271651278"}]'`},
			},
			Parameters: []contract.ParamDecl{
				{Name: "file-infos", Property: "fileInfos", InterfaceType: "array"},
			},
		},
	})

	authorizePreviewCmd := NewLeafCommand(LeafSpec{
		Use:           "authorize-preview",
		Short:         "授权当前用户预览审批附件",
		Long:          "批量授权当前用户预览审批单中的附件。",
		Example:       "  dws oa approval attachment authorize-preview --instance-id <processInstanceId> --file-ids <fileId1>,<fileId2>",
		Server:        "oa",
		Tool:          "auth_preview_attachment",
		OutputRollout: output.RolloutUnifiedActive,
		ResultCall:    callOAAttachmentResult,
		Flags: []LeafFlag{
			{Name: "instance-id", Usage: "审批实例 ID (必填)", Bind: "processInstanceId", Trim: true, Required: true, MarkRequired: true},
			{Name: "file-ids", Usage: "附件 ID 列表，多个用逗号分隔 (必填)", Kind: LeafStringSlice, Bind: "fileIdList", Required: true, MarkRequired: true},
			{Name: "with-comment-attachment", Usage: "是否包含评论中的附件", Kind: LeafBool, Bind: "withCommentAttachment"},
		},
		Constraints: []LeafConstraint{{
			Kind: corecmd.Custom, Flags: []string{"file-ids"},
			Description: "附件 ID 列表最多包含 20 项且每项不能为空",
		}},
		Validate: validateOAPreviewFileIDs,
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "oa",
				Name:           "auth_preview_attachment",
				CanonicalPath:  "oa.auth_preview_attachment",
				CLIPath:        "oa approval attachment authorize-preview",
				PrimaryCLIPath: "oa approval attachment authorize-preview",
			},
			Description: "批量授权当前用户预览审批单中的附件",
			Result: &contract.ResultSpec{
				Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				DataSchema: json.RawMessage(`{"type":"object","description":"审批附件预览授权信息","properties":{"spaceId":{"type":"integer","description":"审批附件所在钉盘空间 ID"},"agentId":{"type":"integer","description":"审批应用 Agent ID"},"class":{"type":"string","description":"服务端响应类型标识"}},"required":["spaceId","agentId"],"additionalProperties":true}`),
			},
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "oa", RPCName: "auth_preview_attachment"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "按审批实例和附件 ID 列表授权当前用户预览附件",
				UseWhen:      []string{"已有 processInstanceId 和附件 fileId 列表，需要在审批场景中批量取得预览权限时"},
				AvoidWhen: []string{
					"需要下载权限而不是预览权限时使用 attachment authorize-download",
					"需要直接获得单个附件临时下载链接时使用 attachment download-url",
				},
				Examples: []string{"dws oa approval attachment authorize-preview --instance-id <processInstanceId> --file-ids <fileId1>,<fileId2>"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "instance-id", Property: "processInstanceId", InterfaceType: "string"},
				{Name: "file-ids", Property: "fileIdList", InterfaceType: "array"},
				{Name: "with-comment-attachment", Property: "withCommentAttachment", InterfaceType: "boolean"},
			},
		},
	})

	uploadCmd := &cobra.Command{
		Use:   "upload",
		Short: "上传本地文件为审批附件（初始化+PUT+提交，一步完成）",
		Long: `上传本地文件为审批附件（三步自动完成）。

流程:
  1. 初始化上传信息，获取 OSS 上传地址与凭证 (oa/init_attachment_upload_info)
  2. HTTP PUT 上传文件二进制到 OSS
  3. 提交上传信息完成入库 (oa/commit_attachment_upload_info)

--file-name 不传时默认用文件名；--md5 不传时自动计算。`,
		Example: `  dws oa approval attachment upload --file ./合同.pdf
  dws oa approval attachment upload --file ./report.xlsx --file-name Q1报表.xlsx
  dws oa approval attachment upload --file ./data.bin --md5 d41d8cd98f00b204e9800998ecf8427e`,
		RunE: runOAAttachmentUpload,
	}
	DeclareLeafMetadata(uploadCmd, LeafSpec{
		OutputRollout: output.RolloutUnifiedActive,
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "low",
			Confirmation: "not_required", Idempotency: "unknown",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "oa",
				Name:           "attachment_upload",
				CanonicalPath:  "oa.attachment_upload",
				CLIPath:        "oa approval attachment upload",
				PrimaryCLIPath: "oa approval attachment upload",
			},
			Description: "上传本地文件为审批附件，一条命令完成初始化、HTTP PUT 与提交入库",
			DryRun:      &contract.DryRunSpec{PreviewKind: "plan", RemoteReads: false},
			Result: &contract.ResultSpec{
				Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				DataSchema: json.RawMessage(`{"type":"object","description":"审批附件上传提交结果","properties":{"spaceId":{"type":"integer","description":"审批附件所在钉盘空间 ID"},"fileName":{"type":"string","description":"文件名"},"fileSize":{"type":"integer","description":"文件字节数"},"class":{"type":"string","description":"服务端响应类型标识"},"fileType":{"type":"string","description":"文件类型"},"fileId":{"type":"string","description":"文件 ID"}},"required":["spaceId","fileName","fileSize","fileId"],"additionalProperties":true}`),
			},
			Interface: &contract.InterfaceSpec{
				Mode:         "composite",
				Availability: "available",
				Reason:       "命令包含多个 RPC（init/commit）与本地 HTTP PUT 步骤，不能绑定为单一 interface_ref",
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "上传本地文件为审批附件，自动完成初始化+PUT+提交三步",
				UseWhen:      []string{"用户要把本地文件作为审批附件上传（首选一条命令自动完成凭证+PUT+提交）时"},
				AvoidWhen: []string{
					"仅需为已有附件授权下载或预览时使用 attachment authorize-download / authorize-preview",
					"仅需获取已有附件临时下载链接时使用 attachment download-url",
				},
				Examples: []string{"dws oa approval attachment upload --file ./合同.pdf --format json"},
			},
		},
	})
	uploadCmd.Flags().String("file", "", "本地文件路径 (必填)")
	uploadCmd.Flags().String("file-name", "", "完整文件名，例如 合同.pdf (默认使用文件名)")
	uploadCmd.Flags().String("md5", "", "文件原始字节内容的 MD5，32位十六进制字符串 (可选，不传则自动计算)")
	_ = uploadCmd.MarkFlagRequired("file")

	attachmentCmd.AddCommand(downloadURLCmd, authorizeDownloadCmd, authorizePreviewCmd, uploadCmd)
	return attachmentCmd
}

// oaAdminQueryMaxPageSize is the pageSize upper bound of
// get_process_instances_by_admin.
const oaAdminQueryMaxPageSize = float64(20)

func normalizeOAAdminQueryValidation(err error) error {
	return apperrors.NormalizeValidation(err, apperrors.WithReason("invalid_flag_value"))
}

// validateOARequestProcessCode checks the processCode field of a decoded
// --request payload: the tool requires it, and the backend answers a bad
// processCode with success:true and an empty list, so reject it client-side.
func validateOARequestProcessCode(request map[string]any) error {
	v, ok := request["processCode"]
	if !ok {
		return fmt.Errorf("--request 缺少必填字段 processCode")
	}
	s, ok := v.(string)
	if !ok || s == "" {
		return fmt.Errorf("--request processCode 必须为非空字符串")
	}
	return nil
}

// validateOARequestPageSize checks the pageSize field of a decoded
// --request payload (json.Number values from decodeOARequest).
func validateOARequestPageSize(request map[string]any) error {
	v, ok := request["pageSize"]
	if !ok {
		return nil
	}
	n, ok := v.(json.Number)
	if !ok {
		return fmt.Errorf("pageSize 必须为数字")
	}
	f, err := n.Float64()
	if err != nil || f < 1 || f > oaAdminQueryMaxPageSize {
		return fmt.Errorf("pageSize 必须在 1-%d 之间，got: %s", int(oaAdminQueryMaxPageSize), n.String())
	}
	return nil
}

// oaAdminTimeLayout is the startTime/endTime wire format of
// get_process_instances_by_admin since the 2026-08 MCP contract update
// (both fields changed from epoch millis to strings).
const oaAdminTimeLayout = "2006-01-02 15:04:05"

// oaAdminTimeLayoutHint is the user-facing spelling of the layout used in
// error messages.
const oaAdminTimeLayoutHint = "yyyy-MM-dd HH:mm:ss"

var oaAdminTimeZone = time.FixedZone("Asia/Shanghai", 8*3600)

// formatOAAdminQueryTime renders a millisecond timestamp into the
// yyyy-MM-dd HH:mm:ss string required by get_process_instances_by_admin.
func formatOAAdminQueryTime(ms int64) string {
	return time.UnixMilli(ms).In(oaAdminTimeZone).Format(oaAdminTimeLayout)
}

// validateOARequestTimeRange checks startTime/endTime of a decoded
// --request payload: startTime is required, both must be
// yyyy-MM-dd HH:mm:ss strings, and endTime must be strictly after
// startTime (matching simple mode's ValidateTimeRange).
func validateOARequestTimeRange(request map[string]any) error {
	startRaw, ok := request["startTime"]
	if !ok {
		return fmt.Errorf("--request 缺少必填字段 startTime")
	}
	startStr, ok := startRaw.(string)
	if !ok {
		return fmt.Errorf("startTime 必须为 %s 格式字符串", oaAdminTimeLayoutHint)
	}
	start, err := time.ParseInLocation(oaAdminTimeLayout, startStr, oaAdminTimeZone)
	if err != nil {
		return fmt.Errorf("startTime 必须为 %s 格式，got: %s", oaAdminTimeLayoutHint, startStr)
	}
	endRaw, ok := request["endTime"]
	if !ok {
		return nil
	}
	endStr, ok := endRaw.(string)
	if !ok {
		return fmt.Errorf("endTime 必须为 %s 格式字符串", oaAdminTimeLayoutHint)
	}
	end, err := time.ParseInLocation(oaAdminTimeLayout, endStr, oaAdminTimeZone)
	if err != nil {
		return fmt.Errorf("endTime 必须为 %s 格式，got: %s", oaAdminTimeLayoutHint, endStr)
	}
	if !end.After(start) {
		return fmt.Errorf("--request endTime 必须晚于 startTime")
	}
	return nil
}

// ──────────────────────────────────────────────────────────
// dws oa — OA 审批
// MCP tools（tools/list）: get_todo_tasks, get_processInstance_detail,
// approve_processInstance, reject_processInstance, revoke_processInstance,
// get_processInstance_records, list_initiated_instances, list_pending_tasks,
// list_user_visible_process, append_task, search_form, oa_ding_user, revert_task,
// get_inst_revert_activities, get_process_schema, forecast_process,
// start_process_instance, get_process_instances_by_admin,
// get_attachment_download_url, auth_download_file,
// auth_preview_attachment, init_attachment_upload_info, commit_attachment_upload_info
// ──────────────────────────────────────────────────────────

const oaApprovalListDateLayout = "2006-01-02"

type oaApprovalListOptions struct {
	includeCreateBefore bool
	includeLegacyRange  bool
	includeUnreadOnly   bool
	includeSizeAlias    bool
	includeStatus       bool
}

var oaApprovalListStringProperties = []struct {
	flag     string
	property string
}{
	{flag: "query", property: "query"},
	{flag: "process-code", property: "processCode"},
	{flag: "originator-user-id", property: "originatorUserId"},
	{flag: "create-time-from", property: "createTimeFrom"},
	{flag: "create-time-to", property: "createTimeTo"},
	{flag: "finish-time-from", property: "finishTimeFrom"},
	{flag: "finish-time-to", property: "finishTimeTo"},
}

func oaApprovalListParamDecls(options oaApprovalListOptions) []contract.ParamDecl {
	pageProperty := "pageNumber"
	if options.includeLegacyRange {
		pageProperty = ""
	}
	params := []contract.ParamDecl{
		{Name: "page", Property: pageProperty},
		{Name: "limit", Property: "pageSize"},
	}
	for _, binding := range oaApprovalListStringProperties {
		params = append(params, contract.ParamDecl{Name: binding.flag, Property: binding.property})
	}
	if options.includeStatus {
		params = append(params, contract.ParamDecl{Name: "process-instance-status", Property: "processInstanceStatus"})
	}
	if options.includeCreateBefore {
		params = append(params, contract.ParamDecl{Name: "create-before", Property: "createBefore"})
	}
	if options.includeLegacyRange {
		params = append(params,
			contract.ParamDecl{Name: "start"},
			contract.ParamDecl{Name: "end"},
		)
	}
	if options.includeUnreadOnly {
		params = append(params, contract.ParamDecl{Name: "unread-only", Property: "unreadOnly"})
	}
	return params
}

func oaApprovalListArgs(cmd *cobra.Command, options oaApprovalListOptions) (map[string]any, error) {
	page, err := oaApprovalListIntFlag(cmd, "page", 1)
	if err != nil {
		return nil, err
	}
	limit, err := oaApprovalListIntFlag(cmd, "limit", 20)
	if err != nil {
		return nil, err
	}
	if options.includeSizeAlias && cmd.Flags().Changed("size") {
		limit, err = oaApprovalListIntFlag(cmd, "size", 20)
		if err != nil {
			return nil, err
		}
	}
	if page <= 0 {
		return nil, apperrors.NewValidation("--page 必须大于 0")
	}
	if limit <= 0 || limit > 100 {
		return nil, apperrors.NewValidation("--limit 必须在 1 到 100 之间")
	}

	args := map[string]any{"pageNumber": page, "pageSize": limit}
	for _, binding := range oaApprovalListStringProperties {
		value, _ := cmd.Flags().GetString(binding.flag)
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if strings.HasPrefix(binding.flag, "create-time-") || strings.HasPrefix(binding.flag, "finish-time-") {
			if _, err := time.Parse(oaApprovalListDateLayout, value); err != nil {
				return nil, apperrors.NewValidation("--" + binding.flag + " 必须是 yyyy-MM-dd 格式")
			}
		}
		args[binding.property] = value
	}
	if options.includeStatus {
		if value, _ := cmd.Flags().GetString("process-instance-status"); strings.TrimSpace(value) != "" {
			args["processInstanceStatus"] = strings.TrimSpace(value)
		}
	}
	if options.includeCreateBefore {
		value, _ := cmd.Flags().GetString("create-before")
		if value = strings.TrimSpace(value); value != "" {
			args["createBefore"] = value
		}
	}
	if options.includeLegacyRange {
		for _, binding := range []struct {
			flag     string
			property string
		}{{flag: "start", property: "createTimeFrom"}, {flag: "end", property: "createTimeTo"}} {
			value, _ := cmd.Flags().GetString(binding.flag)
			value = strings.TrimSpace(value)
			if value == "" {
				continue
			}
			if _, exists := args[binding.property]; exists {
				return nil, apperrors.NewValidation("--" + binding.flag + " 不能与对应的 yyyy-MM-dd 日期参数同时使用")
			}
			parsed, parseErr := time.Parse(time.RFC3339, value)
			if parseErr != nil {
				return nil, apperrors.NewValidation("--" + binding.flag + " 必须是 ISO-8601 格式")
			}
			args[binding.property] = parsed.Format(oaApprovalListDateLayout)
		}
	}
	for _, pair := range [][2]string{{"createTimeFrom", "createTimeTo"}, {"finishTimeFrom", "finishTimeTo"}} {
		fromRaw, fromOK := args[pair[0]].(string)
		toRaw, toOK := args[pair[1]].(string)
		if !fromOK || !toOK {
			continue
		}
		from, _ := time.Parse(oaApprovalListDateLayout, fromRaw)
		to, _ := time.Parse(oaApprovalListDateLayout, toRaw)
		if from.After(to) {
			return nil, apperrors.NewValidation(pair[0] + " 不能晚于 " + pair[1])
		}
	}
	if options.includeUnreadOnly && cmd.Flags().Changed("unread-only") {
		value, _ := cmd.Flags().GetBool("unread-only")
		args["unreadOnly"] = value
	}
	return args, nil
}

func oaApprovalListIntFlag(cmd *cobra.Command, name string, fallback int) (int, error) {
	raw, _ := cmd.Flags().GetString(name)
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, apperrors.NewValidation("--" + name + " 必须是整数")
	}
	return value, nil
}

func addOAApprovalListFlags(cmd *cobra.Command, options oaApprovalListOptions) {
	pageDefault, limitDefault := "1", "20"
	if options.includeLegacyRange {
		pageDefault, limitDefault = "", ""
	}
	cmd.Flags().String("page", pageDefault, "分页页码（默认 1）")
	cmd.Flags().String("limit", limitDefault, "每页大小（默认 20，最大 100）")
	if options.includeSizeAlias {
		cmd.Flags().String("size", "", "每页大小（兼容别名）")
		cmd.Flags().Lookup("size").Hidden = true
	}
	cmd.Flags().String("query", "", "关键字搜索（可选）")
	cmd.Flags().String("process-code", "", "审批模板 code（可选）")
	cmd.Flags().String("originator-user-id", "", "审批单发起人 userId（可选）")
	if options.includeStatus {
		cmd.Flags().String("process-instance-status", "", "审批状态，如 NEW/RUNNING/COMPLETED/TERMINATED（可选）")
	}
	cmd.Flags().String("create-time-from", "", "发起时间起始，格式 yyyy-MM-dd（可选）")
	cmd.Flags().String("create-time-to", "", "发起时间截止，格式 yyyy-MM-dd，含当日（可选）")
	cmd.Flags().String("finish-time-from", "", "审批完成时间起始，格式 yyyy-MM-dd（可选）")
	cmd.Flags().String("finish-time-to", "", "审批完成时间截止，格式 yyyy-MM-dd，含当日（可选）")
	if options.includeCreateBefore {
		cmd.Flags().String("create-before", "", "创建时间（可选）")
	}
	if options.includeLegacyRange {
		cmd.Flags().String("start", "", "兼容参数：发起时间起始，ISO-8601 格式（建议使用 --create-time-from）")
		cmd.Flags().String("end", "", "兼容参数：发起时间截止，ISO-8601 格式（建议使用 --create-time-to）")
	}
	if options.includeUnreadOnly {
		cmd.Flags().Bool("unread-only", false, "仅查询未读抄送审批（可选）")
	}
}

func oaTemplateJSONFlag(name, property, usage, shape string, required bool) LeafFlag {
	return LeafFlag{Name: name, Bind: property, Usage: usage + "；支持直接 JSON、@文件或 - 标准输入", Required: required, MarkRequired: required, OmitEmpty: true, Input: []string{corecmd.InputFile, corecmd.InputStdin}, Transform: func(raw string) (any, error) {
		var value any
		if err := json.Unmarshal([]byte(raw), &value); err != nil || value == nil {
			return nil, apperrors.NewValidation("--" + name + " 必须是有效且非 null 的 JSON")
		}
		switch shape {
		case "object":
			if _, ok := value.(map[string]any); !ok {
				return nil, apperrors.NewValidation("--" + name + " 必须是 JSON 对象，不能是数组或重复编码的字符串")
			}
		case "objects", "strings":
			items, ok := value.([]any)
			if !ok {
				return nil, apperrors.NewValidation("--" + name + " 必须是 JSON 数组")
			}
			for _, item := range items {
				valid := false
				if shape == "objects" {
					_, valid = item.(map[string]any)
				} else {
					_, valid = item.(string)
				}
				if !valid {
					return nil, apperrors.NewValidation("--" + name + " 数组元素类型不正确")
				}
			}
			// RawMessage preserves explicit [] (BuildArgs omits empty Go slices),
			// while the MCP encoder still sends a JSON array, not a string.
			return json.RawMessage(raw), nil
		}
		return raw, nil
	}}
}

// validateOATemplateWriteSources keeps document and individual-flag inputs
// disjoint; the update target may also be supplied explicitly for readability.
func validateOATemplateWriteSources(cmd *cobra.Command, args []string) error {
	if err := cobra.NoArgs(cmd, args); err != nil {
		return err
	}
	if !cmd.Flags().Changed("from-document") {
		return nil
	}
	if strings.TrimSpace(mustGetFlag(cmd, "from-document")) == "" {
		return apperrors.NewValidation("--from-document 必须是 JSON 文档的绝对路径")
	}
	for _, flag := range []string{"name", "schema-content", "process-config", "description", "icon-url", "form-config", "node-config", "condition-rule", "plugin-configs", "visible-range", "manager-user-ids", "static-workflow", "append-enable", "duplicate-removal", "expected-version"} {
		if cmd.Flags().Changed(flag) {
			return apperrors.NewValidation("--from-document 不能与 --" + flag + " 混用；请在 JSON 文档中设置该字段")
		}
	}
	return nil
}

func oaTemplateDocumentArgs(cmd *cobra.Command) (map[string]any, error) {
	path := mustGetFlag(cmd, "from-document")
	if !filepath.IsAbs(path) {
		return nil, apperrors.NewValidation("--from-document 必须是 JSON 文档的绝对路径（不加 @）")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, apperrors.NewValidation("无法读取 --from-document: " + err.Error())
	}
	defer file.Close()
	stat, err := file.Stat()
	const maxSize = 4 << 20
	if err != nil || !stat.Mode().IsRegular() || stat.Size() > maxSize {
		return nil, apperrors.NewValidation("--from-document 必须是大小不超过 4 MiB 的普通文件")
	}
	raw, _ := io.ReadAll(io.LimitReader(file, maxSize+1))
	fields, err := decodeOATemplateDocument(bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf}))
	if err != nil {
		return nil, err
	}
	result := make(map[string]any, len(fields))
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		value := fields[key]
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return nil, apperrors.NewValidation(key + " 不能为 null；沿用原配置请省略该字段")
		}
		switch key {
		case "name", "description", "iconUrl", "processCode", "staticWorkflow", "appendEnable", "duplicateRemoval":
			if key == "processCode" && cmd.Name() != "update" {
				return nil, apperrors.NewValidation("创建文档不接受 processCode")
			}
			var text string
			if err := json.Unmarshal(value, &text); err != nil {
				return nil, apperrors.NewValidation(key + " 必须是字符串")
			}
			if key == "name" || key == "processCode" {
				text = strings.TrimSpace(text)
			}
			allowed := map[string][]string{"staticWorkflow": {"0", "1"}, "appendEnable": {"y", "n"}, "duplicateRemoval": {"true", "false"}}
			if choices, ok := allowed[key]; ok && !slices.Contains(choices, text) {
				return nil, apperrors.NewValidation(key + " 必须是字符串 " + strings.Join(choices, " / "))
			}
			result[key] = text
		case "schemaContent", "processConfig", "formConfig", "nodeConfig", "conditionRule":
			text := string(value)
			if len(value) > 0 && value[0] == '"' {
				_ = json.Unmarshal(value, &text)
			}
			shape := "json"
			if key == "schemaContent" || key == "processConfig" {
				shape = "object"
			}
			normalized, err := oaTemplateJSONFlag(key, key, "", shape, false).Transform(text)
			if err != nil {
				return nil, err
			}
			if err := validateOATemplateDocumentStructure(key, []byte(text)); err != nil {
				return nil, err
			}
			result[key] = normalized
		case "pluginConfigs", "visibleRange", "managerUserIds":
			if err := validateOATemplateDocumentArray(key, value); err != nil {
				return nil, err
			}
			result[key] = json.RawMessage(value)
		case "expectedVersion":
			if cmd.Name() == "update" {
				return nil, apperrors.NewValidation("更新文档不接受 expectedVersion")
			}
			var n any
			decoder := json.NewDecoder(bytes.NewReader(value))
			decoder.UseNumber()
			_ = decoder.Decode(&n)
			number, ok := n.(json.Number)
			if !ok {
				return nil, apperrors.NewValidation("expectedVersion 必须是数值")
			}
			f, err := number.Float64()
			if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
				return nil, apperrors.NewValidation("expectedVersion 必须是有限数值")
			}
			result[key] = number
		default:
			return nil, apperrors.NewValidation("JSON 文档包含不支持的字段 " + key + "；请使用 MCP 参数名（如 schemaContent）")
		}
	}
	if cmd.Name() == "update" && cmd.Flags().Changed("process-code") {
		code := strings.TrimSpace(mustGetFlag(cmd, "process-code"))
		if code == "" {
			return nil, apperrors.NewValidation("--process-code 不能为空")
		}
		if existing, ok := result["processCode"]; ok && existing != code {
			return nil, apperrors.NewValidation("--process-code 与文档 processCode 不一致")
		}
		result["processCode"] = code
	}
	required := []string{"name", "schemaContent"}
	if cmd.Name() == "update" {
		required = append(required, "processCode", "processConfig")
	}
	for _, key := range required {
		value, ok := result[key].(string)
		if !ok || strings.TrimSpace(value) == "" {
			return nil, apperrors.NewValidation("JSON 文档必填字段 " + key + " 不能为空")
		}
	}
	return result, nil
}

func decodeOATemplateDocument(raw []byte) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	token, err := decoder.Token()
	if err != nil {
		return nil, apperrors.NewValidation("文档不是有效的 JSON: " + err.Error())
	}
	if token != json.Delim('{') {
		return nil, apperrors.NewValidation("JSON 文档顶层必须是对象")
	}
	fields := map[string]json.RawMessage{}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, apperrors.NewValidation("文档 JSON 字段名无效")
		}
		key := token.(string)
		if _, exists := fields[key]; exists {
			return nil, apperrors.NewValidation("JSON 文档字段重复: " + key)
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, apperrors.NewValidation("文档 JSON 字段 " + key + " 无效: " + err.Error())
		}
		fields[key] = value
	}
	if _, err := decoder.Token(); err != nil {
		return nil, apperrors.NewValidation("文档 JSON 对象未结束")
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return nil, apperrors.NewValidation("文档 JSON 包含多余内容")
	}
	return fields, nil
}

func validateOATemplateDocumentArray(key string, raw []byte) error {
	var values []json.RawMessage
	if err := json.Unmarshal(raw, &values); err != nil || values == nil {
		return apperrors.NewValidation(key + " 必须是非 null 的 JSON 数组")
	}
	for _, value := range values {
		if key == "managerUserIds" {
			var id string
			if err := json.Unmarshal(value, &id); err != nil || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
				return apperrors.NewValidation(key + " 元素必须是字符串")
			}
			continue
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(value, &fields); err != nil || fields == nil {
			return apperrors.NewValidation(key + " 元素必须是对象")
		}
		types := map[string]string{"pluginId": "number", "pluginKey": "string", "pluginConfig": "string", "enable": "boolean"}
		if key == "visibleRange" {
			types = map[string]string{"corpId": "string", "processCode": "string", "visibleType": "number", "visibleValue": "string", "unactiveFlag": "number", "id": "number"}
		}
		names := make([]string, 0, len(fields))
		for name := range fields {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			kind, ok := types[name]
			if !ok {
				return apperrors.NewValidation(key + " 包含不支持的字段 " + name)
			}
			var decoded any
			decoder := json.NewDecoder(bytes.NewReader(fields[name]))
			decoder.UseNumber()
			_ = decoder.Decode(&decoded)
			valid := false
			switch kind {
			case "string":
				_, valid = decoded.(string)
			case "number":
				_, valid = decoded.(json.Number)
			case "boolean":
				_, valid = decoded.(bool)
			}
			if !valid {
				return apperrors.NewValidation(key + "." + name + " 必须是 " + kind)
			}
		}
	}
	return nil
}

func validateOATemplateDocumentStructure(key string, raw []byte) error {
	if key != "schemaContent" && key != "processConfig" {
		return nil
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(raw, &root); err != nil {
		return apperrors.NewValidation(key + " 必须是 JSON 对象")
	}
	if key == "schemaContent" {
		type schemaItem struct {
			ComponentName string `json:"componentName"`
			Props         struct {
				ID string `json:"id"`
			} `json:"props"`
			Children []schemaItem `json:"children"`
		}
		var items []schemaItem
		if err := json.Unmarshal(root["items"], &items); err != nil || items == nil {
			return apperrors.NewValidation("schemaContent.items 必须是控件数组")
		}
		seen := map[string]bool{}
		var walkItems func([]schemaItem) error
		walkItems = func(list []schemaItem) error {
			for _, item := range list {
				if item.ComponentName == "" || strings.TrimSpace(item.Props.ID) == "" || seen[item.Props.ID] {
					return apperrors.NewValidation("schemaContent 控件必须包含 componentName 和唯一的 props.id")
				}
				seen[item.Props.ID] = true
				if len(item.Children) > 0 {
					if err := walkItems(item.Children); err != nil {
						return err
					}
				}
			}
			return nil
		}
		return walkItems(items)
	}
	seen := map[string]bool{}
	var visit func(json.RawMessage) error
	visit = func(value json.RawMessage) error {
		var node struct {
			ID         string            `json:"nodeId"`
			Type       string            `json:"type"`
			Child      json.RawMessage   `json:"childNode"`
			Conditions []json.RawMessage `json:"conditionNodes"`
		}
		if err := json.Unmarshal(value, &node); err != nil || strings.TrimSpace(node.ID) == "" || node.Type == "" || seen[node.ID] {
			return apperrors.NewValidation("processConfig 节点必须包含 type 和唯一的 nodeId")
		}
		seen[node.ID] = true
		if len(node.Child) > 0 && string(node.Child) != "null" {
			if err := visit(node.Child); err != nil {
				return err
			}
		}
		for _, child := range node.Conditions {
			if err := visit(child); err != nil {
				return err
			}
		}
		return nil
	}
	return visit(raw)
}

// oaTemplateCreateRejection uses the OAPI business code, never message matching.
func oaTemplateCreateRejection(response map[string]any) error {
	if response["success"] == true {
		return nil
	}
	code := fmt.Sprint(response["dingOpenErrcode"])
	var reason, guidance string
	switch code {
	case "810001":
		reason = "template_name_conflict"
		guidance = "请选择：重新命名后创建、更新已有模板（先定位模板并读取详情，保留已有字段 ID 和未修改配置），或取消创建。"
	case "810002":
		reason = "template_count_limit"
		guidance = "请清理无效模板或联系管理员调整模板容量后重试，也可以选择更新已有模板或取消创建；重新命名不能解决数量上限。"
	default:
		return nil
	}
	return apperrors.NewAPI(fmt.Sprintf("创建审批模板失败（dingOpenErrcode=%s，errorMsg=%v）。%s", code, response["errorMsg"], guidance),
		apperrors.WithReason(reason), apperrors.WithActions(guidance),
		apperrors.WithDetails(map[string]any{"dingOpenErrcode": response["dingOpenErrcode"], "errorMsg": response["errorMsg"]}))
}

func callOATemplateWriteResult(cmd *cobra.Command, tool string, args map[string]any) (output.CommandResult, error) {
	if cmd.Flags().Changed("from-document") {
		documentArgs, err := oaTemplateDocumentArgs(cmd)
		if err != nil {
			return nil, err
		}
		args = documentArgs
	} else {
		for flag, property := range map[string]string{"description": "description", "icon-url": "iconUrl"} {
			if !cmd.Flags().Changed(flag) {
				delete(args, property)
			}
		}
	}
	if corecmd.BoolFlag(cmd, "dry-run") || deps.Caller.DryRun() {
		return output.Success(map[string]any{"server": "oa", "tool": tool, "arguments": args, "executed": false}, output.WithDryRun()), nil
	}
	data, err := CallMCPToolDataOnServer(cmd.Context(), "oa", tool, args)
	if err != nil {
		// The shared MCP layer preserves business-error JSON in CLIError.Message.
		var toolError *CLIError
		if tool == "create_process_template" && errors.As(err, &toolError) && toolError.Code == CodeMCPToolError {
			var response map[string]any
			if json.Unmarshal([]byte(toolError.Message), &response) == nil {
				if rejection := oaTemplateCreateRejection(response); rejection != nil {
					return nil, rejection
				}
			}
		}
		return nil, err
	}
	response, ok := data.(map[string]any)
	if tool == "create_process_template" {
		if rejection := oaTemplateCreateRejection(response); rejection != nil {
			return nil, rejection
		}
	}
	if !ok || response["success"] != true || isErrorCodeValue(response["dingOpenErrcode"]) {
		return nil, apperrors.NewInternal(fmt.Sprintf("oa/%s 未返回成功响应（dingOpenErrcode=%v，errorMsg=%v）", tool, response["dingOpenErrcode"], response["errorMsg"]))
	}
	result, _ := response["result"].(map[string]any)
	code, _ := result["processCode"].(string)
	if strings.TrimSpace(code) == "" {
		return nil, apperrors.NewInternal("oa/" + tool + " result 缺少有效 processCode")
	}
	return output.Success(map[string]any{"processCode": code}), nil
}

func callOATemplateResult(cmd *cobra.Command, tool string, args map[string]any) (output.CommandResult, error) {
	data, err := CallMCPToolDataOnServer(cmd.Context(), "oa", tool, args)
	if err != nil {
		return nil, err
	}
	response, ok := data.(map[string]any)
	if !ok || response["success"] != true || isErrorCodeValue(response["dingOpenErrcode"]) {
		return nil, apperrors.NewInternal(fmt.Sprintf("oa/%s 未返回成功响应（dingOpenErrcode=%v）", tool, response["dingOpenErrcode"]))
	}
	templates, ok := response["result"].([]any)
	if !ok {
		return nil, apperrors.NewInternal("oa/" + tool + " result 必须是模板数组")
	}
	for _, item := range templates {
		if _, ok := item.(map[string]any); !ok {
			return nil, apperrors.NewInternal("oa/" + tool + " 模板记录必须是对象")
		}
	}
	if tool == "get_template_detail" && len(templates) > 1 {
		return nil, apperrors.NewInternal("oa/get_template_detail 返回了多个模板")
	}
	return output.Success(map[string]any{"templates": templates}), nil
}

func newOaCommand() *cobra.Command {
	// Product-level Agent routing Decl (migrated from selection/oa.json
	// products.oa). Catalog assembly stamps provenance contract_final.
	contract.RegisterProductDecl(contract.ProductDecl{
		ID: "oa",
		HelpReferences: contract.HelpReferences{
			RelatedSkills: []string{"dingtalk-misc"},
			Documentation: []contract.HelpDocumentation{
				contract.SkillDocumentation("OA 审批深度指南", "dingtalk-misc", "references/oa.md"),
			},
		},
		Selection: contract.ProductSelectionDecl{
			AgentSummary: "查询和处理 OA 审批实例、任务、记录、抄送、评论与附件授权，管理审批模板及表单和流程配置",
			UseWhen: []string{
				"查看待审、已办、已发起或抄送审批，并执行同意、拒绝、撤销、转交等审批动作时",
				"获取审批附件下载链接，或为当前用户授权下载、预览审批附件时",
				"查询当前组织可管理的审批模板、读取模板配置，或创建和更新审批模板时",
			},
			AvoidWhen: []string{
				"不要用于普通待办任务或工作日志；需要实时监听未来的审批任务/实例事件时使用 event consume",
			},
		},
	})
	root := newGroupCommand(&cobra.Command{
		Use:   "oa",
		Short: "OA 审批 / 同意 / 拒绝 / 撤销",
		Long:  `管理钉钉 OA 审批：待办查询、审批详情、同意、拒绝、撤销、操作记录、已发起列表、表单列表、模板管理与附件授权。`,
		RunE:  groupRunE,
	})

	approvalCmd := newGroupCommand(&cobra.Command{Use: "approval", Short: "审批管理", RunE: groupRunE})

	approvalListPendingCmd := &cobra.Command{
		Use:     "list-pending",
		Short:   "查询待我处理的审批",
		Example: `  dws oa approval list-pending --create-time-from 2026-08-01 --create-time-to 2026-08-31 --query 关键词`,
		RunE: func(cmd *cobra.Command, args []string) error {
			argsMap, err := oaApprovalListArgs(cmd, oaApprovalListOptions{includeCreateBefore: true, includeLegacyRange: true, includeSizeAlias: true})
			if err != nil {
				return err
			}
			return callMCPTool("get_todo_tasks", argsMap)
		},
	}
	DeclareLeafMetadata(approvalListPendingCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "oa",
				Name:           "list_pending_approvals",
				CanonicalPath:  "oa.list_pending_approvals",
				CLIPath:        "oa approval list-pending",
				PrimaryCLIPath: "oa approval list-pending",
			},
			Description: "查询当前登录用户待处理的审批任务列表",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "oa", RPCName: "get_todo_tasks"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "查询当前登录用户待处理的审批任务列表",
				UseWhen:      []string{"需要查看待我处理的审批单并提取 processInstanceId / 跳转链接时"},
				AvoidWhen: []string{
					"已知实例只要 taskId 时改用 dws oa approval tasks",
					"不要用本命令执行同意/拒绝",
				},
				Examples: []string{
					"dws oa approval list-pending --create-time-from 2026-08-01 --create-time-to 2026-08-31",
					"dws oa approval list-pending --query 关键词 --page 1 --limit 20",
				},
			},
			Parameters: oaApprovalListParamDecls(oaApprovalListOptions{includeCreateBefore: true, includeLegacyRange: true, includeSizeAlias: true}),
		},
	})

	approvalDetailCmd := &cobra.Command{
		Use:     "detail",
		Short:   "获取审批实例详情",
		Example: `  dws oa approval detail --instance-id <processInstanceId>  # 查询 instanceId: dws oa approval list-pending`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "instance-id"); err != nil {
				return err
			}
			return callMCPTool("get_processInstance_detail", map[string]any{
				"processInstanceId": mustGetFlag(cmd, "instance-id"),
			})
		},
	}
	DeclareLeafMetadata(approvalDetailCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "oa",
				Name:           "get_processInstance_detail",
				CanonicalPath:  "oa.get_processInstance_detail",
				CLIPath:        "oa approval detail",
				PrimaryCLIPath: "oa approval detail",
			},
			Description: "获取指定审批实例的详情信息",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "oa", RPCName: "get_processInstance_detail"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "获取指定审批实例的详情信息",
				UseWhen:      []string{"已知 processInstanceId，需要查看表单内容与当前状态详情时"},
				AvoidWhen: []string{
					"需要操作历史而非表单详情时改用 dws oa approval records",
					"该命令不会同意/拒绝/撤销",
				},
				Examples: []string{
					"dws oa approval detail --instance-id <processInstanceId>",
					"dws oa approval detail --instance-id <processInstanceId> --format json",
				},
			},
			Parameters: []contract.ParamDecl{
				{Name: "instance-id", Property: "processInstanceId"},
			},
		},
	})

	approvalApproveCmd := &cobra.Command{
		Use:   "approve",
		Short: "同意审批",
		Example: `  dws oa approval approve --instance-id <id> --task-id <taskId>  # 查询 instanceId: dws oa approval list-pending; taskId 来自 dws oa approval tasks
  dws oa approval approve --instance-id <id> --task-id <taskId> --remark "同意"`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "instance-id", "task-id"); err != nil {
				return err
			}
			taskIdNum, _ := strconv.ParseFloat(mustGetFlag(cmd, "task-id"), 64)
			argsMap := map[string]any{
				"processInstanceId": mustGetFlag(cmd, "instance-id"),
				"taskId":            taskIdNum,
			}
			if v, _ := cmd.Flags().GetString("remark"); v != "" {
				argsMap["remark"] = v
			}
			return callMCPTool("approve_processInstance", argsMap)
		},
	}
	DeclareLeafMetadata(approvalApproveCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "not_required", Idempotency: "unknown",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "oa",
				Name:           "approve_processInstance",
				CanonicalPath:  "oa.approve_processInstance",
				CLIPath:        "oa approval approve",
				PrimaryCLIPath: "oa approval approve",
			},
			Description: "同意审批",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "oa", RPCName: "approve_processInstance"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "同意审批",
				UseWhen:      []string{"已知 processInstanceId 与待办 taskId，用户明确要求同意该审批任务时"},
				AvoidWhen: []string{
					"实例或 taskId 未确认时不要同意；先用 list-pending / tasks 取 ID",
					"要拒绝时改用 dws oa approval reject；要撤销自己发起的单时改用 revoke",
				},
				Examples: []string{
					"dws oa approval approve --instance-id <id> --task-id <taskId>",
					"dws oa approval approve --instance-id <id> --task-id <taskId> --remark \"同意\"",
				},
			},
			Parameters: []contract.ParamDecl{
				{Name: "instance-id", Property: "processInstanceId"},
			},
		},
	})

	approvalRejectCmd := &cobra.Command{
		Use:     "reject",
		Short:   "拒绝审批",
		Example: `  dws oa approval reject --instance-id <id> --task-id <taskId> --remark "不同意"  # 查询 instanceId: dws oa approval list-pending; taskId 来自 dws oa approval tasks`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "instance-id", "task-id"); err != nil {
				return err
			}
			taskIdNum, _ := strconv.ParseFloat(mustGetFlag(cmd, "task-id"), 64)
			argsMap := map[string]any{
				"processInstanceId": mustGetFlag(cmd, "instance-id"),
				"taskId":            taskIdNum,
			}
			if v, _ := cmd.Flags().GetString("remark"); v != "" {
				argsMap["remark"] = v
			}
			return callMCPTool("reject_processInstance", argsMap)
		},
	}
	DeclareLeafMetadata(approvalRejectCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "not_required", Idempotency: "unknown",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "oa",
				Name:           "reject_processInstance",
				CanonicalPath:  "oa.reject_processInstance",
				CLIPath:        "oa approval reject",
				PrimaryCLIPath: "oa approval reject",
			},
			Description: "拒绝审批",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "oa", RPCName: "reject_processInstance"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "拒绝审批",
				UseWhen:      []string{"已知 processInstanceId 与 taskId，用户明确要求拒绝/驳回该审批任务时"},
				AvoidWhen: []string{
					"要同意时改用 dws oa approval approve",
					"实例、taskId 或拒绝原因未确认时不要拒绝",
				},
				Examples: []string{
					"dws oa approval reject --instance-id <id> --task-id <taskId> --remark \"不同意\"",
					"dws oa approval reject --instance-id <id> --task-id <taskId> --remark \"不符合要求\" --format json",
				},
			},
			Parameters: []contract.ParamDecl{
				{Name: "instance-id", Property: "processInstanceId"},
			},
		},
	})

	approvalRevokeCmd := &cobra.Command{
		Use:   "revoke",
		Short: "撤销已发起的审批",
		Example: `  dws oa approval revoke --instance-id <id> --yes  # 查询 instanceId: dws oa approval list-pending
  dws oa approval revoke --instance-id <id> --remark "误发起" --yes`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "instance-id"); err != nil {
				return err
			}
			instanceId := mustGetFlag(cmd, "instance-id")
			argsMap := map[string]any{
				"processInstanceId": instanceId,
			}
			if v, _ := cmd.Flags().GetString("remark"); v != "" {
				argsMap["remark"] = v
			}
			return callMCPTool("revoke_processInstance", argsMap)
		},
	}
	DeclareLeafMetadata(approvalRevokeCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "high",
			Confirmation: "user_required", Idempotency: "unknown",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "oa",
				Name:           "revoke_processInstance",
				CanonicalPath:  "oa.revoke_processInstance",
				CLIPath:        "oa approval revoke",
				PrimaryCLIPath: "oa approval revoke",
			},
			Description: "撤销当前用户已发起的审批实例",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "oa", RPCName: "revoke_processInstance"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "撤销当前用户已发起的审批实例",
				UseWhen:      []string{"用户明确要求撤销自己已发起的审批实例，且 processInstanceId 已确认时"},
				AvoidWhen: []string{
					"不是自己发起的单或 instanceId 未确认时不要撤销",
					"要拒绝别人的待办时改用 reject，不要用 revoke",
				},
				Examples: []string{"dws oa approval revoke --instance-id <instance-id>"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "instance-id", Property: "processInstanceId"},
			},
		},
	})

	approvalRecordsCmd := &cobra.Command{
		Use:     "records",
		Short:   "获取审批操作记录",
		Example: `  dws oa approval records --instance-id <processInstanceId>  # 查询 instanceId: dws oa approval list-pending`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "instance-id"); err != nil {
				return err
			}
			return callMCPTool("get_processInstance_records", map[string]any{
				"processInstanceId": mustGetFlag(cmd, "instance-id"),
			})
		},
	}
	DeclareLeafMetadata(approvalRecordsCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "oa",
				Name:           "get_processInstance_records",
				CanonicalPath:  "oa.get_processInstance_records",
				CLIPath:        "oa approval records",
				PrimaryCLIPath: "oa approval records",
			},
			Description: "获取审批操作记录",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "oa", RPCName: "get_processInstance_records"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "获取审批操作记录",
				UseWhen:      []string{"已知 processInstanceId，需要查看谁做了什么审批操作及结果时"},
				AvoidWhen: []string{
					"需要当前表单详情时改用 dws oa approval detail",
					"该命令只读历史，不处理审批",
				},
				Examples: []string{
					"dws oa approval records --instance-id <processInstanceId>",
					"dws oa approval records --instance-id <processInstanceId> --format json",
				},
			},
			Parameters: []contract.ParamDecl{
				{Name: "instance-id", Property: "processInstanceId"},
			},
		},
	})

	approvalListInitiatedCmd := &cobra.Command{
		Use:     "list-initiated",
		Short:   "查询当前用户在指定审批模板下发起的审批实例列表",
		Example: `  dws oa approval list-initiated --process-code <code> --start "2026-03-10T00:00:00+08:00" --end "2026-03-10T23:59:59+08:00" --cursor 0 --limit 20  # processCode 来自管理后台配置`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "process-code"); err != nil {
				return err
			}
			startMs, err := parseISOTimeToMillis("start", mustGetFlag(cmd, "start"))
			if err != nil {
				return err
			}
			endMs, err := parseISOTimeToMillis("end", mustGetFlag(cmd, "end"))
			if err != nil {
				return err
			}
			if err := validateTimeRange(startMs, endMs); err != nil {
				return err
			}
			nextToken, _ := strconv.ParseFloat(flagOrFallback(cmd, "cursor", "next-token"), 64)
			maxResults, _ := strconv.ParseFloat(flagOrFallback(cmd, "limit", "max-results"), 64)
			return callMCPTool("list_initiated_instances", map[string]any{
				"processCode": mustGetFlag(cmd, "process-code"),
				"startTime":   float64(startMs),
				"endTime":     float64(endMs),
				"nextToken":   nextToken,
				"maxResults":  maxResults,
			})
		},
	}
	DeclareLeafMetadata(approvalListInitiatedCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "oa",
				Name:           "list_initiated_instances",
				CanonicalPath:  "oa.list_initiated_instances",
				CLIPath:        "oa approval list-initiated",
				PrimaryCLIPath: "oa approval list-initiated",
			},
			Description: "查询当前用户在指定审批模板(processCode)下发起的审批实例列表",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "oa", RPCName: "list_initiated_instances"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "查询当前用户在指定审批模板(processCode)下发起的审批实例列表，需提供 processCode、起止时间，单次查询时间跨度不超过120天",
				UseWhen:      []string{"已知 processCode，需要按起止时间(跨度≤120天)查询自己发起的审批实例基础信息时"},
				AvoidWhen: []string{
					"不知道 processCode 时先用 dws oa approval list-forms",
					"要撤销实例时先确认 instanceId 再改用 revoke",
				},
				Examples: []string{
					"dws oa approval list-initiated --process-code <code> --start \"2026-03-10T00:00:00+08:00\" --end \"2026-03-10T23:59:59+08:00\" --cursor 0 --limit 20",
					"dws oa approval list-initiated --process-code <code> --start \"2026-03-10T00:00:00+08:00\" --end \"2026-03-10T23:59:59+08:00\" --cursor 0 --limit 20 --format json",
				},
			},
			Parameters: []contract.ParamDecl{
				{Name: "cursor", Property: "nextToken"},
				{Name: "end", Property: "endTime"},
				{Name: "limit", Property: "maxResults"},
				{Name: "start", Property: "startTime"},
			},
		},
	})

	approvalTasksCmd := &cobra.Command{
		Use:     "tasks",
		Short:   "查询待我审批的任务 ID",
		Example: `  dws oa approval tasks --instance-id <processInstanceId>  # 查询 instanceId: dws oa approval list-pending`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "instance-id"); err != nil {
				return err
			}
			return callMCPTool("list_pending_tasks", map[string]any{
				"processInstanceId": mustGetFlag(cmd, "instance-id"),
			})
		},
	}
	DeclareLeafMetadata(approvalTasksCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "oa",
				Name:           "list_pending_tasks",
				CanonicalPath:  "oa.list_pending_tasks",
				CLIPath:        "oa approval tasks",
				PrimaryCLIPath: "oa approval tasks",
			},
			Description: "查询待我审批的任务Id",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "oa", RPCName: "list_pending_tasks"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "查询待我审批的任务Id",
				UseWhen:      []string{"已知 processInstanceId，需要取得当前用户待办 taskId 以便同意或拒绝时"},
				AvoidWhen: []string{
					"还不知道实例列表时先用 dws oa approval list-pending",
					"本命令只取 taskId，不执行审批",
				},
				Examples: []string{
					"dws oa approval tasks --instance-id <processInstanceId>",
					"dws oa approval tasks --instance-id <processInstanceId> --format json",
				},
			},
			Parameters: []contract.ParamDecl{
				{Name: "instance-id", Property: "processInstanceId"},
			},
		},
	})

	approvalListFormsCmd := &cobra.Command{
		Use:     "list-forms",
		Short:   "获取当前用户可见的审批表单列表",
		Example: `  dws oa approval list-forms --cursor 0 --limit 100`,
		RunE: func(cmd *cobra.Command, args []string) error {
			cursor, _ := strconv.ParseFloat(mustGetFlag(cmd, "cursor"), 64)
			pageSize, _ := strconv.ParseFloat(flagOrFallback(cmd, "limit", "size"), 64)
			return callMCPTool("list_user_visible_process", map[string]any{
				"cursor":   cursor,
				"pageSize": pageSize,
			})
		},
	}
	DeclareLeafMetadata(approvalListFormsCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "oa",
				Name:           "list_user_visible_process",
				CanonicalPath:  "oa.list_user_visible_process",
				CLIPath:        "oa approval list-forms",
				PrimaryCLIPath: "oa approval list-forms",
			},
			Description: "获取当前用户可见的审批表单列表",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "oa", RPCName: "list_user_visible_process"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "获取当前用户可见的审批表单列表",
				UseWhen:      []string{"需要列出可见审批模板并取得 processCode 时"},
				AvoidWhen:    []string{"需要实例、任务或操作记录时不要使用；该命令只列可见模板"},
				Examples: []string{
					"dws oa approval list-forms --cursor 0 --limit 100",
					"dws oa approval list-forms --cursor 0 --limit 100 --format json",
				},
			},
			Parameters: []contract.ParamDecl{
				{Name: "limit", Property: "pageSize"},
			},
		},
	})

	// 模糊搜索表单（按 processCode 或 name 关键字）
	approvalSearchFormsCmd := &cobra.Command{
		Use:   "search-forms",
		Short: "按关键字模糊搜索当前用户可见的审批表单",
		Example: `  dws oa approval search-forms --query AI
  dws oa approval search-forms --query 报销`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "query"); err != nil {
				return err
			}
			return callMCPTool("search_form", map[string]any{
				"query": mustGetFlag(cmd, "query"),
			})
		},
	}

	// 获取审批任务的被催办人 userId
	// 仅返回 userId；发 DING 的 robotCode 由 $DINGTALK_DING_ROBOT_CODE / --robot-code 提供，content 由 agent 撰写。
	approvalDingInfoCmd := &cobra.Command{
		Use:   "ding-info",
		Short: "获取审批任务的被催办人 userId（需与 ding message send 串联使用）",
		Example: `  dws oa approval ding-info --task-id <taskId>
  # 返回的 userId 作为 --users 传入 dws ding message send：
  # dws ding message send --robot-code $DINGTALK_DING_ROBOT_CODE --users <userId逗号拼接> --content "请尽快审批"`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "task-id"); err != nil {
				return err
			}
			return callMCPTool("oa_ding_user", map[string]any{
				"taskId": mustGetFlag(cmd, "task-id"),
			})
		},
	}

	// 已经审批过的
	approvalExecutedListCmd := &cobra.Command{
		Use:     "list-executed",
		Short:   "获取当前用户已经处理过的审批单列表",
		Example: `  dws oa approval list-executed  --limit 20 --page 1 --query 关键词`,
		RunE: func(cmd *cobra.Command, args []string) error {
			argsMap, err := oaApprovalListArgs(cmd, oaApprovalListOptions{includeStatus: true})
			if err != nil {
				return err
			}
			return callMCPTool("get_done_tasks", argsMap)
		},
	}
	DeclareLeafMetadata(approvalExecutedListCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "oa",
				Name:           "get_done_tasks",
				CanonicalPath:  "oa.get_done_tasks",
				CLIPath:        "oa approval list-executed",
				PrimaryCLIPath: "oa approval list-executed",
			},
			Description: "获取员工已处理任务列表",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "oa", RPCName: "get_done_tasks"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "获取员工已处理任务列表",
				UseWhen:      []string{"需要查看当前用户已经处理过的审批单列表时"},
				AvoidWhen: []string{
					"要看待处理单时改用 dws oa approval list-pending",
					"要看自己发起或抄送时改用 list-submitted / list-cc",
				},
				Examples: []string{
					"dws oa approval list-executed --limit <pageSize> --page <pageNumber> --query 关键词",
					"dws oa approval list-executed --limit <pageSize> --page <pageNumber> --query 关键词 --format json",
				},
			},
			Parameters: oaApprovalListParamDecls(oaApprovalListOptions{includeStatus: true}),
		},
	})
	// 已发起
	approvalSubmittedListCmd := &cobra.Command{
		Use:     "list-submitted",
		Short:   "获取当前用户已发起的审批单列表",
		Example: `  dws oa approval list-submitted --limit 20 --page 1 --query 关键词`,
		RunE: func(cmd *cobra.Command, args []string) error {
			argsMap, err := oaApprovalListArgs(cmd, oaApprovalListOptions{includeStatus: true})
			if err != nil {
				return err
			}
			return callMCPTool("get_submitted_instances", argsMap)
		},
	}
	DeclareLeafMetadata(approvalSubmittedListCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "oa",
				Name:           "get_submitted_instances",
				CanonicalPath:  "oa.get_submitted_instances",
				CLIPath:        "oa approval list-submitted",
				PrimaryCLIPath: "oa approval list-submitted",
			},
			Description: "获取已提交实例列表",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "oa", RPCName: "get_submitted_instances"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "获取已提交实例列表",
				UseWhen:      []string{"需要查看当前用户已提交/发起相关的审批单列表时"},
				AvoidWhen: []string{
					"要按 processCode 与时间窗列已发起实例时也可对照 list-initiated",
					"要处理待办时改用 list-pending / tasks",
				},
				Examples: []string{
					"dws oa approval list-submitted --limit <pageSize> --page <pageNumber> --query 关键词",
					"dws oa approval list-submitted --limit <pageSize> --page <pageNumber> --query 关键词 --format json",
				},
			},
			Parameters: oaApprovalListParamDecls(oaApprovalListOptions{includeStatus: true}),
		},
	})
	// 抄送
	approvalCcListCmd := &cobra.Command{
		Use:     "list-cc",
		Short:   "获取抄送当前用户的审批单列表",
		Example: `  dws oa approval list-cc --limit 20 --page 1 --query 关键词`,
		RunE: func(cmd *cobra.Command, args []string) error {
			argsMap, err := oaApprovalListArgs(cmd, oaApprovalListOptions{includeUnreadOnly: true})
			if err != nil {
				return err
			}
			return callMCPTool("get_noticed_instances", argsMap)
		},
	}
	DeclareLeafMetadata(approvalCcListCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "oa",
				Name:           "get_noticed_instances",
				CanonicalPath:  "oa.get_noticed_instances",
				CLIPath:        "oa approval list-cc",
				PrimaryCLIPath: "oa approval list-cc",
			},
			Description: "获取抄送用户的列表",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "oa", RPCName: "get_noticed_instances"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "获取抄送用户的列表",
				UseWhen:      []string{"需要查看抄送给当前用户的审批单列表时"},
				AvoidWhen: []string{
					"要看待处理或自己发起的审批时不要使用",
					"该命令只列抄送实例，不执行审批动作",
				},
				Examples: []string{
					"dws oa approval list-cc --limit <pageSize> --page <pageNumber> --query 关键词",
					"dws oa approval list-cc --limit <pageSize> --page <pageNumber> --query 关键词 --format json",
				},
			},
			Parameters: oaApprovalListParamDecls(oaApprovalListOptions{includeUnreadOnly: true}),
		},
	})

	// 转交任务
	approvalTransferCmd := &cobra.Command{
		Use:   "redirect-task",
		Short: "转交审批任务给其他人",
		Example: `  dws oa approval redirect-task --task-id <taskId> --to-actioner-id <userId>
  dws oa approval redirect-task --task-id <taskId> --to-actioner-id <userId> --remark "请帮忙处理"`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "task-id", "to-actioner-id"); err != nil {
				return err
			}
			argsMap := map[string]any{
				"taskId":       mustGetFlag(cmd, "task-id"),
				"toActionerId": mustGetFlag(cmd, "to-actioner-id"),
			}
			if v, _ := cmd.Flags().GetString("remark"); v != "" {
				argsMap["remark"] = v
			}
			return callMCPTool("redirect_task", argsMap)
		},
	}
	DeclareLeafMetadata(approvalTransferCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "not_required", Idempotency: "unknown",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "oa",
				Name:           "redirect_task",
				CanonicalPath:  "oa.redirect_task",
				CLIPath:        "oa approval redirect-task",
				PrimaryCLIPath: "oa approval redirect-task",
			},
			Description: "转交审批任务",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "oa", RPCName: "redirect_task"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "转交审批任务",
				UseWhen:      []string{"已知 taskId 与接收人 toActionerId，用户明确要求转交审批任务时"},
				AvoidWhen: []string{
					"任务、接收人或转交意图未确认时不要转交",
					"要自己处理时改用 approve/reject",
				},
				Examples: []string{
					"dws oa approval redirect-task --task-id <taskId> --to-actioner-id <userId>",
					"dws oa approval redirect-task --task-id <taskId> --to-actioner-id <userId> --remark \"请帮忙处理\"",
				},
			},
		},
	})

	// 评论审批实例
	approvalCommentCmd := &cobra.Command{
		Use:     "oa-comments",
		Short:   "对审批实例添加评论",
		Example: `  dws oa approval oa-comments --instance-id <processInstanceId> --content "同意，请尽快处理"`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "instance-id"); err != nil {
				return err
			}
			commentText := flagOrFallback(cmd, "content", "text")
			if commentText == "" {
				return fmt.Errorf("--content is required")
			}
			return callMCPTool("dingflow_comments", map[string]any{
				"processInstanceId": mustGetFlag(cmd, "instance-id"),
				"text":              commentText,
			})
		},
	}
	DeclareLeafMetadata(approvalCommentCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "not_required", Idempotency: "unknown",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "oa",
				Name:           "dingflow_comments",
				CanonicalPath:  "oa.dingflow_comments",
				CLIPath:        "oa approval oa-comments",
				PrimaryCLIPath: "oa approval oa-comments",
			},
			Description: "用户添加审批评论",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "oa", RPCName: "dingflow_comments"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "用户添加审批评论",
				UseWhen:      []string{"已知 processInstanceId，需要为审批实例添加评论文本时"},
				AvoidWhen: []string{
					"只需同意/拒绝/转交时改用对应写命令",
					"评论内容或实例未确认时不要添加",
				},
				Examples: []string{
					"dws oa approval oa-comments --instance-id <processInstanceId> --content \"同意，请尽快处理\"",
					"dws oa approval oa-comments --instance-id <processInstanceId> --content \"同意，请尽快处理\" --format json",
				},
			},
			Parameters: []contract.ParamDecl{
				{Name: "content", Property: "text"},
				{Name: "instance-id", Property: "processInstanceId"},
			},
		},
	})

	// 审批抄送
	approvalCcCmd := &cobra.Command{
		Use:   "oa-cc-noticer",
		Short: "对审批实例进行抄送",
		Example: `  dws oa approval oa-cc-noticer --instance-id <processInstanceId> --users "68674200835816"
  dws oa approval oa-cc-noticer --instance-id <processInstanceId> --users "userId1,userId2" --operator-id "123123"`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "instance-id"); err != nil {
				return err
			}
			userListStr := flagOrFallback(cmd, "users", "user-list")
			if userListStr == "" {
				return fmt.Errorf("--users is required")
			}
			userList := strings.Split(userListStr, ",")
			argsMap := map[string]any{
				"processInstanceId": mustGetFlag(cmd, "instance-id"),
				"userList":          userList,
			}
			return callMCPTool("oa_cc_noticer", argsMap)
		},
	}
	DeclareLeafMetadata(approvalCcCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "not_required", Idempotency: "unknown",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "oa",
				Name:           "oa_cc_noticer",
				CanonicalPath:  "oa.oa_cc_noticer",
				CLIPath:        "oa approval oa-cc-noticer",
				PrimaryCLIPath: "oa approval oa-cc-noticer",
			},
			Description: "抄送审批人",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "oa", RPCName: "oa_cc_noticer"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "抄送审批人",
				UseWhen:      []string{"已知 processInstanceId，需要为审批实例追加抄送人时"},
				AvoidWhen: []string{
					"只需查看抄送列表时改用 dws oa approval list-cc",
					"实例与抄送人未确认时不要添加",
				},
				Examples: []string{
					"dws oa approval oa-cc-noticer --instance-id <processInstanceId> --users \"68674200835816\"",
					"dws oa approval oa-cc-noticer --instance-id <processInstanceId> --users \"userId1,userId2\" --operator-id \"123123\"",
				},
			},
			Parameters: []contract.ParamDecl{
				{Name: "instance-id", Property: "processInstanceId"},
				{Name: "users", Property: "userList"},
			},
		},
	})

	// 加签任务
	approvalAppendTaskCmd := &cobra.Command{
		Use:   "append-task",
		Short: "对审批任务进行加签",
		Example: `  dws oa approval append-task --instance-id <processInstanceId> --task-id <taskId> --type before --appender-user-ids "userId1,userId2" --activate-type ALL --agree-all true
  dws oa approval append-task --instance-id <processInstanceId> --task-id <taskId> --type Parallel --appender-user-ids "userId1" --activate-type ONE_BY_ONE --agree-all false`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "instance-id", "task-id", "type", "appender-user-ids", "activate-type", "agree-all"); err != nil {
				return err
			}
			typeVal := mustGetFlag(cmd, "type")
			if typeVal != "before" && typeVal != "after" && typeVal != "Parallel" {
				return fmt.Errorf("--type must be one of: before, after, Parallel, got: %s", typeVal)
			}
			activateTypeVal := mustGetFlag(cmd, "activate-type")
			if activateTypeVal != "ALL" && activateTypeVal != "ONE_BY_ONE" {
				return fmt.Errorf("--activate-type must be one of: ALL, ONE_BY_ONE, got: %s", activateTypeVal)
			}
			appenderUserIdsStr := mustGetFlag(cmd, "appender-user-ids")
			appenderUserIds := strings.Split(appenderUserIdsStr, ",")
			agreeAll, err := strconv.ParseBool(mustGetFlag(cmd, "agree-all"))
			if err != nil {
				return fmt.Errorf("--agree-all must be 'true' or 'false', got: %s", mustGetFlag(cmd, "agree-all"))
			}
			return callMCPTool("append_task", map[string]any{
				"processInstanceId": mustGetFlag(cmd, "instance-id"),
				"taskId":            mustGetFlag(cmd, "task-id"),
				"type":              typeVal,
				"appenderUserIds":   appenderUserIds,
				"activateType":      activateTypeVal,
				"agreeAll":          agreeAll,
			})
		},
	}

	// 获取任务可回退的节点信息
	approvalRevertActivitiesCmd := &cobra.Command{
		Use:   "revert-activities",
		Short: "获取审批任务可回退的节点信息（退回前必须调用，获取可回退节点列表）",
		Example: `  dws oa approval revert-activities --task-id <taskId>
  # 返回可回退节点列表，从中选择 targetActivityId 和 action`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "task-id"); err != nil {
				return err
			}
			taskIdNum, err := strconv.ParseFloat(mustGetFlag(cmd, "task-id"), 64)
			if err != nil {
				return fmt.Errorf("--task-id must be a number, got: %s", mustGetFlag(cmd, "task-id"))
			}
			return callMCPTool("get_inst_revert_activities", map[string]any{
				"taskId": taskIdNum,
			})
		},
	}

	// 退回任务（退回到审批人或发起人）
	approvalRevertTaskCmd := &cobra.Command{
		Use:   "revert-task",
		Short: "退回审批任务到指定节点（审批人或发起人）",
		Example: `  # 退回到发起人（targetActivityId 固定传 sid-startevent）
  dws oa approval revert-task --instance-id <processInstanceId> --task-id <taskId> --target-activity-id sid-startevent --action REVERT_FOR_RESUBMIT --remark "补充说明后重提"
  # 退回到某个审批节点（targetActivityId 从审批流程节点信息中获取 activityId）
  dws oa approval revert-task --instance-id <processInstanceId> --task-id <taskId> --target-activity-id <activityId> --action REVERT_FOR_APPROVAL --remark "重新审批"`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "instance-id", "task-id", "target-activity-id", "action"); err != nil {
				return err
			}
			action := mustGetFlag(cmd, "action")
			if action != "REVERT_FOR_APPROVAL" && action != "REVERT_FOR_RESUBMIT" {
				return fmt.Errorf("--action must be one of: REVERT_FOR_APPROVAL, REVERT_FOR_RESUBMIT, got: %s", action)
			}
			targetActivityId := mustGetFlag(cmd, "target-activity-id")
			// 退回发起人时，targetActivityId 固定为 sid-startevent
			if action == "REVERT_FOR_RESUBMIT" && targetActivityId != "sid-startevent" {
				return fmt.Errorf("--action=REVERT_FOR_RESUBMIT 时 --target-activity-id 必须为 sid-startevent，got: %s", targetActivityId)
			}
			taskIdNum, err := strconv.ParseFloat(mustGetFlag(cmd, "task-id"), 64)
			if err != nil {
				return fmt.Errorf("--task-id must be a number, got: %s", mustGetFlag(cmd, "task-id"))
			}
			inner := map[string]any{
				"processInstanceId": mustGetFlag(cmd, "instance-id"),
				"taskId":            taskIdNum,
				"targetActivityId":  targetActivityId,
				"revertAction":      action,
			}
			if v, _ := cmd.Flags().GetString("remark"); v != "" {
				inner["remark"] = v
			}
			return callMCPTool("revert_task", map[string]any{
				"RevertTaskRequest": inner,
			})
		},
	}

	DeclareLeafMetadata(approvalRevertActivitiesCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "oa",
				Name:           "get_inst_revert_activities",
				CanonicalPath:  "oa.get_inst_revert_activities",
				CLIPath:        "oa approval revert-activities",
				PrimaryCLIPath: "oa approval revert-activities",
			},
			Description: "获取审批任务可回退的节点信息",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "oa", RPCName: "get_inst_revert_activities"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "查询审批任务可退回的节点及对应退回方式",
				UseWhen: []string{
					"用户要退回审批任务时，先用 taskId 查询可退回节点，取得 revert-task 所需的 activityId 与 revertAction",
				},
				AvoidWhen: []string{
					"该命令只读，不执行退回；确认目标节点后改用 dws oa approval revert-task",
					"要驳回整单改用 reject，要转交他人改用 redirect-task",
				},
				Examples: []string{
					"dws oa approval revert-activities --task-id <taskId>",
					"dws oa approval revert-activities --task-id <taskId> --format json",
				},
			},
		},
	})
	DeclareLeafMetadata(approvalRevertTaskCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "not_required", Idempotency: "unknown",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "oa",
				Name:           "revert_task",
				CanonicalPath:  "oa.revert_task",
				CLIPath:        "oa approval revert-task",
				PrimaryCLIPath: "oa approval revert-task",
			},
			Description: "退回审批任务到指定节点（审批人或发起人）",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "oa", RPCName: "revert_task"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "把审批任务退回到发起人重提或某个审批节点重新审批",
				UseWhen: []string{
					"用户明确要求退回审批，且已通过 revert-activities 确认目标 activityId 与 revertAction 时",
				},
				AvoidWhen: []string{
					"未先用 revert-activities 查询可退回节点，或目标节点与退回方式未经用户确认时不要退回",
					"要直接驳回整单改用 reject，要交给他人处理改用 redirect-task",
				},
				Examples: []string{
					"dws oa approval revert-task --instance-id <processInstanceId> --task-id <taskId> --target-activity-id sid-startevent --action REVERT_FOR_RESUBMIT --remark \"补充说明后重提\"",
					"dws oa approval revert-task --instance-id <processInstanceId> --task-id <taskId> --target-activity-id <activityId> --action REVERT_FOR_APPROVAL --remark \"重新审批\"",
				},
			},
			Parameters: []contract.ParamDecl{
				{Name: "action", Property: "RevertTaskRequest.revertAction"},
				{Name: "instance-id", Property: "RevertTaskRequest.processInstanceId"},
				{Name: "remark", Property: "RevertTaskRequest.remark"},
				{Name: "target-activity-id", Property: "RevertTaskRequest.targetActivityId"},
				{Name: "task-id", Property: "RevertTaskRequest.taskId"},
			},
		},
	})

	templateListCmd := NewLeafCommand(LeafSpec{
		Use:           "list",
		Short:         "查询用户在当前组织可管理的审批模板",
		Example:       "dws oa approval template list",
		Server:        "oa",
		Tool:          "list_manage_templates",
		OutputRollout: output.RolloutUnifiedActive,
		ResultCall:    callOATemplateResult,
		Validate:      cobra.NoArgs,
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "oa",
				Name:           "list_manage_templates",
				CanonicalPath:  "oa.list_manage_templates",
				CLIPath:        "oa approval template list",
				PrimaryCLIPath: "oa approval template list",
			},
			Description: "查询用户在当前组织可管理的审批模板",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "oa", RPCName: "list_manage_templates"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "查询用户在当前组织可管理的审批模板",
				UseWhen:      []string{"需要枚举当前组织中自己有管理权限的审批模板并取得 processCode 时"},
				AvoidWhen:    []string{"需要单个模板的表单 Schema 和流程配置时使用 dws oa approval template detail；查询可发起模板时使用 dws oa approval list-forms"},
				Examples:     []string{"dws oa approval template list"},
			},
			Result: &contract.ResultSpec{
				Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				DataSchema: json.RawMessage(`{"type":"object","properties":{"templates":{"type":"array","description":"当前用户在当前组织可管理的审批模板列表","items":{"type":"object","properties":{"processCode":{"type":"string","description":"审批模板 code"},"flowTitle":{"type":"string","description":"列表中的模板名称"}},"additionalProperties":true}}},"required":["templates"],"additionalProperties":false}`),
			},
		},
	})
	templateDetailCmd := NewLeafCommand(LeafSpec{
		Use:           "detail",
		Short:         "获取审批模板详情，返回表单 Schema 和流程配置",
		Example:       "dws oa approval template detail --process-code <code>",
		Server:        "oa",
		Tool:          "get_template_detail",
		OutputRollout: output.RolloutUnifiedActive,
		ResultCall:    callOATemplateResult,
		Validate:      cobra.NoArgs,
		Flags: []LeafFlag{{
			Name: "process-code", Usage: "单个审批模板 code（必填）", Bind: "processCodes", Trim: true, Required: true, MarkRequired: true,
			Transform: func(raw string) (any, error) { return []string{raw}, nil },
		}},
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "oa",
				Name:           "get_template_detail",
				CanonicalPath:  "oa.get_template_detail",
				CLIPath:        "oa approval template detail",
				PrimaryCLIPath: "oa approval template detail",
			},
			Description: "获取审批模板详情，返回表单 Schema 和流程配置",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "oa", RPCName: "get_template_detail"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "获取审批模板详情，返回表单 Schema 和流程配置",
				UseWhen:      []string{"已知一个 processCode，需要读取审批模板的 schemaContent 和 processConfig 以检查表单和流程配置时"},
				AvoidWhen:    []string{"尚不知道可管理模板的 processCode 时先用 dws oa approval template list；查看审批实例时使用 dws oa approval detail"},
				Examples:     []string{"dws oa approval template detail --process-code <code>"},
			},
			Parameters: []contract.ParamDecl{{Name: "process-code", Property: "processCodes", InterfaceType: "array"}},
			Result: &contract.ResultSpec{
				Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				DataSchema: json.RawMessage(`{"type":"object","properties":{"templates":{"type":"array","description":"审批模板详情；schemaContent 和 processConfig 保持服务端 JSON 字符串格式","items":{"type":"object","properties":{"processCode":{"type":"string","description":"审批模板 code"},"name":{"type":"string","description":"详情中的模板名称"},"schemaContent":{"type":"string","description":"表单 Schema，内容为 JSON 字符串"},"processConfig":{"type":"string","description":"流程配置，内容为 JSON 字符串"}},"additionalProperties":true}}},"required":["templates"],"additionalProperties":false}`),
			},
		},
	})

	const templateCreateDescription = "创建新的 OA 审批模板，返回 processCode。名称唯一性和模板数量上限由创建 MCP 校验，不预查模板列表；返回同名错误时应选择重新命名后创建、更新已有模板或取消创建，不自动重试或覆盖。数量超限时需清理无效模板或联系管理员调整容量，重新命名不能解决数量上限。dry-run 仅校验参数，不能证明名称可用。建议先用 template detail 参考已有模板。支持 --from-document 绝对路径读取完整 JSON 配置（schemaContent/processConfig 对象自动转 JSON 字符串）；或逐项提供 name、schema-content；不传 process-config 时创建包含发起人节点、一个审批人节点和一个抄送人节点的默认流程。不传可见范围时全员可见。创建后使用 template detail 核对状态。"
	const templateCreateExample = `dws oa approval template create --name '出差申请' --schema-content '{"items":[{"componentName":"TextField","props":{"id":"TextField-reason","label":"出差事由","required":true}}]}'`
	templateCreateCmd := NewLeafCommand(LeafSpec{
		Use: "create", Short: "创建审批模板", Long: templateCreateDescription, Example: templateCreateExample,
		Server: "oa", Tool: "create_process_template",
		Flags: []LeafFlag{
			{Name: "from-document", Usage: "完整模板配置 JSON 文档的绝对路径；与逐项配置互斥", OmitEmpty: true},
			{Name: "name", Bind: "name", Usage: "模板名称（未提供 --from-document 时必填）", Trim: true, OmitEmpty: true, RequiredWhen: "未提供 --from-document 时必填"},
			oaTemplateJSONFlag("schema-content", "schemaContent", "表单 JSON 对象；控件 props.id 必须唯一，更新时保留已有 id", "object", false),
			oaTemplateJSONFlag("process-config", "processConfig", "流程 JSON 对象；每个节点包含 nodeId；创建不传时由服务端生成发起人、一个审批人和一个抄送人的默认流程", "object", false),
			{Name: "description", Bind: "description", Usage: "模板描述；不传则创建使用默认值/更新沿用已有；显式空字符串提交清空"},
			{Name: "icon-url", Bind: "iconUrl", Usage: "图标链接或内置标识，如 collection；不传则沿用默认或已有值"},
			oaTemplateJSONFlag("form-config", "formConfig", "节点字段权限 JSON；创建不传时所有字段可见可编辑，更新不传沿用已有", "json", false),
			oaTemplateJSONFlag("node-config", "nodeConfig", "节点配置 JSON；更新不传沿用已有", "json", false),
			oaTemplateJSONFlag("condition-rule", "conditionRule", "条件规则 JSON；流程包含条件分支时配合使用", "json", false),
			oaTemplateJSONFlag("plugin-configs", "pluginConfigs", "插件对象数组 JSON（pluginId、pluginKey、pluginConfig、enable）；更新不传沿用已有", "objects", false),
			oaTemplateJSONFlag("visible-range", "visibleRange", "可发起范围对象数组 JSON（visibleType: 0部门/1人员/2角色/3群组，visibleValue）；创建不传全员可见，更新不传沿用已有", "objects", false),
			oaTemplateJSONFlag("manager-user-ids", "managerUserIds", "表单管理员 userId 字符串数组 JSON；更新不传沿用已有", "strings", false),
			{Name: "static-workflow", Bind: "staticWorkflow", Usage: "流程类型：1 静态，0 动态；更新不传沿用已有", Enum: []string{"0", "1"}, OmitEmpty: true},
			{Name: "append-enable", Bind: "appendEnable", Usage: "是否支持加签：y 支持，n 不支持；更新不传沿用已有", Enum: []string{"y", "n"}, OmitEmpty: true},
			{Name: "duplicate-removal", Bind: "duplicateRemoval", Usage: "审批人去重：true 去重，false 不去重；更新不传沿用已有", Enum: []string{"true", "false"}, OmitEmpty: true},
			{Name: "expected-version", Bind: "expectedVersion", Usage: "乐观锁版本（仅创建接口可选数值）", Trim: true, OmitEmpty: true, Transform: func(raw string) (any, error) {
				n, err := strconv.ParseFloat(raw, 64)
				if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
					return nil, apperrors.NewValidation("--expected-version 必须是有限数值")
				}
				return n, nil
			}},
		},
		Constraints: []LeafConstraint{
			{Kind: LeafMutuallyExclusive, Flags: []string{"from-document", "name"}},
			{Kind: LeafMutuallyExclusive, Flags: []string{"from-document", "schema-content"}},
			{Kind: LeafMutuallyExclusive, Flags: []string{"from-document", "process-config"}},
			{Kind: LeafMutuallyExclusive, Flags: []string{"from-document", "description"}},
			{Kind: LeafMutuallyExclusive, Flags: []string{"from-document", "icon-url"}},
			{Kind: LeafMutuallyExclusive, Flags: []string{"from-document", "form-config"}},
			{Kind: LeafMutuallyExclusive, Flags: []string{"from-document", "node-config"}},
			{Kind: LeafMutuallyExclusive, Flags: []string{"from-document", "condition-rule"}},
			{Kind: LeafMutuallyExclusive, Flags: []string{"from-document", "plugin-configs"}},
			{Kind: LeafMutuallyExclusive, Flags: []string{"from-document", "visible-range"}},
			{Kind: LeafMutuallyExclusive, Flags: []string{"from-document", "manager-user-ids"}},
			{Kind: LeafMutuallyExclusive, Flags: []string{"from-document", "static-workflow"}},
			{Kind: LeafMutuallyExclusive, Flags: []string{"from-document", "append-enable"}},
			{Kind: LeafMutuallyExclusive, Flags: []string{"from-document", "duplicate-removal"}},
			{Kind: LeafMutuallyExclusive, Flags: []string{"from-document", "expected-version"}},
			{Kind: LeafAtLeastOne, Flags: []string{"from-document", "name"}},
			{Kind: LeafAtLeastOne, Flags: []string{"from-document", "schema-content"}}},
		Validate: validateOATemplateWriteSources, ResultCall: callOATemplateWriteResult, OutputRollout: output.RolloutUnifiedActive,
		Safety: contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "not_required", Idempotency: "unknown"},
		Contract: LeafContract{
			Identity:    contract.ToolIdentitySpec{ProductID: "oa", Name: "create_process_template", CanonicalPath: "oa.create_process_template", CLIPath: "oa approval template create", PrimaryCLIPath: "oa approval template create"},
			Description: templateCreateDescription,
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Interface:   &contract.InterfaceSpec{Mode: "mcp", Availability: "available", Ref: &contract.InterfaceRefSpec{ProductID: "oa", RPCName: "create_process_template"}},
			Selection:   contract.SelectionSpec{AgentSummary: "创建审批模板并返回 processCode", UseWhen: []string{"需要新建审批模板，已准备完整 JSON 配置文档或模板名称和表单 JSON 时；创建后用 template detail 核对返回的 processCode"}, AvoidWhen: []string{"修改已有模板使用 template update；发起审批实例使用 oa approval create；只读配置使用 template detail"}, Examples: []string{templateCreateExample}},
			Parameters: []contract.ParamDecl{{Name: "name", Property: "name", InterfaceType: "string", RequiredWhen: "未提供 --from-document 时必填"},
				{Name: "schema-content", Property: "schemaContent", InterfaceType: "string", RequiredWhen: "未提供 --from-document 时必填"},
				{Name: "process-config", Property: "processConfig", InterfaceType: "string"},
				{Name: "description", Property: "description", InterfaceType: "string"},
				{Name: "icon-url", Property: "iconUrl", InterfaceType: "string"},
				{Name: "form-config", Property: "formConfig", InterfaceType: "string"},
				{Name: "node-config", Property: "nodeConfig", InterfaceType: "string"},
				{Name: "condition-rule", Property: "conditionRule", InterfaceType: "string"},
				{Name: "plugin-configs", Property: "pluginConfigs", InterfaceType: "array"},
				{Name: "visible-range", Property: "visibleRange", InterfaceType: "array"},
				{Name: "manager-user-ids", Property: "managerUserIds", InterfaceType: "array"},
				{Name: "static-workflow", Property: "staticWorkflow", InterfaceType: "string"},
				{Name: "append-enable", Property: "appendEnable", InterfaceType: "string"},
				{Name: "duplicate-removal", Property: "duplicateRemoval", InterfaceType: "string"},
				{Name: "expected-version", Property: "expectedVersion", InterfaceType: "number"}},
			Result: &contract.ResultSpec{Outcomes: []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, DataSchema: json.RawMessage(`{"type":"object","properties":{"processCode":{"type":"string","description":"创建或更新成功的审批模板编码"}},"required":["processCode"],"additionalProperties":false}`)},
		},
	})

	const templateUpdateDescription = "更新已有 OA 审批模板，返回 processCode。更新前必须用 template detail 读取当前配置，基于原 schemaContent 和 processConfig 修改；保留已有控件 id，流程节点须包含 nodeId。支持 --from-document 绝对路径读取完整 JSON 配置，文件需包含 processCode（也可单独传 --process-code）、name、schemaContent、processConfig；或逐项提供对应参数。不传可选字段时沿用已有配置；description、icon-url 的显式空字符串及数组字段的显式 [] 会传给服务端。更新后再次读取 detail 核对结果。"
	const templateUpdateExample = `dws oa approval template update --process-code PROC-EXAMPLE --name '出差申请' --schema-content '{"items":[{"componentName":"TextField","props":{"id":"TextField-reason","label":"出差事由","required":true}}]}' --process-config '{"type":"start","name":"发起人","nodeId":"sid-startevent","properties":{}}'`
	templateUpdateCmd := NewLeafCommand(LeafSpec{
		Use: "update", Short: "更新审批模板", Long: templateUpdateDescription, Example: templateUpdateExample,
		Server: "oa", Tool: "update_process_template",
		Flags: []LeafFlag{
			{Name: "from-document", Usage: "完整模板配置 JSON 文档的绝对路径；与逐项配置互斥（更新可额外指定 process-code）", OmitEmpty: true},
			{Name: "name", Bind: "name", Usage: "模板名称（未提供 --from-document 时必填）", Trim: true, OmitEmpty: true, RequiredWhen: "未提供 --from-document 时必填"},
			oaTemplateJSONFlag("schema-content", "schemaContent", "表单 JSON 对象；控件 props.id 必须唯一，更新时保留已有 id", "object", false),
			oaTemplateJSONFlag("process-config", "processConfig", "流程 JSON 对象；每个节点包含 nodeId；创建不传时由服务端生成发起人、一个审批人和一个抄送人的默认流程", "object", false),
			{Name: "description", Bind: "description", Usage: "模板描述；不传则创建使用默认值/更新沿用已有；显式空字符串提交清空"},
			{Name: "icon-url", Bind: "iconUrl", Usage: "图标链接或内置标识，如 collection；不传则沿用默认或已有值"},
			oaTemplateJSONFlag("form-config", "formConfig", "节点字段权限 JSON；创建不传时所有字段可见可编辑，更新不传沿用已有", "json", false),
			oaTemplateJSONFlag("node-config", "nodeConfig", "节点配置 JSON；更新不传沿用已有", "json", false),
			oaTemplateJSONFlag("condition-rule", "conditionRule", "条件规则 JSON；流程包含条件分支时配合使用", "json", false),
			oaTemplateJSONFlag("plugin-configs", "pluginConfigs", "插件对象数组 JSON（pluginId、pluginKey、pluginConfig、enable）；更新不传沿用已有", "objects", false),
			oaTemplateJSONFlag("visible-range", "visibleRange", "可发起范围对象数组 JSON（visibleType: 0部门/1人员/2角色/3群组，visibleValue）；创建不传全员可见，更新不传沿用已有", "objects", false),
			oaTemplateJSONFlag("manager-user-ids", "managerUserIds", "表单管理员 userId 字符串数组 JSON；更新不传沿用已有", "strings", false),
			{Name: "static-workflow", Bind: "staticWorkflow", Usage: "流程类型：1 静态，0 动态；更新不传沿用已有", Enum: []string{"0", "1"}, OmitEmpty: true},
			{Name: "append-enable", Bind: "appendEnable", Usage: "是否支持加签：y 支持，n 不支持；更新不传沿用已有", Enum: []string{"y", "n"}, OmitEmpty: true},
			{Name: "duplicate-removal", Bind: "duplicateRemoval", Usage: "审批人去重：true 去重，false 不去重；更新不传沿用已有", Enum: []string{"true", "false"}, OmitEmpty: true},
			{Name: "process-code", Bind: "processCode", Usage: "要更新的审批模板 code（从 template detail 获取）", Trim: true, OmitEmpty: true, RequiredWhen: "未提供 --from-document 时必填"},
		},
		Constraints: []LeafConstraint{
			{Kind: LeafMutuallyExclusive, Flags: []string{"from-document", "name"}},
			{Kind: LeafMutuallyExclusive, Flags: []string{"from-document", "schema-content"}},
			{Kind: LeafMutuallyExclusive, Flags: []string{"from-document", "process-config"}},
			{Kind: LeafMutuallyExclusive, Flags: []string{"from-document", "description"}},
			{Kind: LeafMutuallyExclusive, Flags: []string{"from-document", "icon-url"}},
			{Kind: LeafMutuallyExclusive, Flags: []string{"from-document", "form-config"}},
			{Kind: LeafMutuallyExclusive, Flags: []string{"from-document", "node-config"}},
			{Kind: LeafMutuallyExclusive, Flags: []string{"from-document", "condition-rule"}},
			{Kind: LeafMutuallyExclusive, Flags: []string{"from-document", "plugin-configs"}},
			{Kind: LeafMutuallyExclusive, Flags: []string{"from-document", "visible-range"}},
			{Kind: LeafMutuallyExclusive, Flags: []string{"from-document", "manager-user-ids"}},
			{Kind: LeafMutuallyExclusive, Flags: []string{"from-document", "static-workflow"}},
			{Kind: LeafMutuallyExclusive, Flags: []string{"from-document", "append-enable"}},
			{Kind: LeafMutuallyExclusive, Flags: []string{"from-document", "duplicate-removal"}},
			{Kind: LeafAtLeastOne, Flags: []string{"from-document", "name"}},
			{Kind: LeafAtLeastOne, Flags: []string{"from-document", "schema-content"}},
			{Kind: LeafAtLeastOne, Flags: []string{"from-document", "process-code"}},
			{Kind: LeafAtLeastOne, Flags: []string{"from-document", "process-config"}}},
		Validate: validateOATemplateWriteSources, ResultCall: callOATemplateWriteResult, OutputRollout: output.RolloutUnifiedActive,
		Safety: contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "not_required", Idempotency: "unknown"},
		Contract: LeafContract{
			Identity:    contract.ToolIdentitySpec{ProductID: "oa", Name: "update_process_template", CanonicalPath: "oa.update_process_template", CLIPath: "oa approval template update", PrimaryCLIPath: "oa approval template update"},
			Description: templateUpdateDescription,
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Interface:   &contract.InterfaceSpec{Mode: "mcp", Availability: "available", Ref: &contract.InterfaceRefSpec{ProductID: "oa", RPCName: "update_process_template"}},
			Selection:   contract.SelectionSpec{AgentSummary: "更新审批模板并返回 processCode", UseWhen: []string{"需要用完整 JSON 配置文档或逐项参数修改审批模板，且已用 template detail 读取当前表单和流程配置时；保留已有控件 id，更新后再次读取核对"}, AvoidWhen: []string{"新建模板使用 template create；尚未读取原配置时先用 template detail；处理审批任务使用 oa approval approve/reject"}, Examples: []string{templateUpdateExample}},
			Parameters: []contract.ParamDecl{{Name: "name", Property: "name", InterfaceType: "string", RequiredWhen: "未提供 --from-document 时必填"},
				{Name: "schema-content", Property: "schemaContent", InterfaceType: "string", RequiredWhen: "未提供 --from-document 时必填"},
				{Name: "process-config", Property: "processConfig", InterfaceType: "string", RequiredWhen: "未提供 --from-document 时必填"},
				{Name: "description", Property: "description", InterfaceType: "string"},
				{Name: "icon-url", Property: "iconUrl", InterfaceType: "string"},
				{Name: "form-config", Property: "formConfig", InterfaceType: "string"},
				{Name: "node-config", Property: "nodeConfig", InterfaceType: "string"},
				{Name: "condition-rule", Property: "conditionRule", InterfaceType: "string"},
				{Name: "plugin-configs", Property: "pluginConfigs", InterfaceType: "array"},
				{Name: "visible-range", Property: "visibleRange", InterfaceType: "array"},
				{Name: "manager-user-ids", Property: "managerUserIds", InterfaceType: "array"},
				{Name: "static-workflow", Property: "staticWorkflow", InterfaceType: "string"},
				{Name: "append-enable", Property: "appendEnable", InterfaceType: "string"},
				{Name: "duplicate-removal", Property: "duplicateRemoval", InterfaceType: "string"},
				{Name: "process-code", Property: "processCode", InterfaceType: "string", RequiredWhen: "未提供 --from-document 时必填"}},
			Result: &contract.ResultSpec{Outcomes: []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, DataSchema: json.RawMessage(`{"type":"object","properties":{"processCode":{"type":"string","description":"创建或更新成功的审批模板编码"}},"required":["processCode"],"additionalProperties":false}`)},
		},
	})

	templateCmd := newGroupCommand(&cobra.Command{Use: "template", Short: "审批模板管理", RunE: groupRunE})
	templateCmd.AddCommand(templateListCmd, templateDetailCmd, templateCreateCmd, templateUpdateCmd)

	approvalFormSchemaCmd := &cobra.Command{
		Use: "form-schema", Short: "查询审批模板的表单 Schema",
		Example: "dws oa approval form-schema --process-code <processCode>",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "process-code"); err != nil {
				return err
			}
			return callMCPTool("get_process_schema", map[string]any{"processCode": mustGetFlag(cmd, "process-code")})
		},
	}
	DeclareLeafMetadata(approvalFormSchemaCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "oa",
				Name:           "get_process_schema",
				CanonicalPath:  "oa.get_process_schema",
				CLIPath:        "oa approval form-schema",
				PrimaryCLIPath: "oa approval form-schema",
			},
			Description: "查询审批模板的表单 Schema",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "oa", RPCName: "get_process_schema"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "查询审批模板的表单 Schema",
				UseWhen:      []string{"已从 list-forms 或 search-forms 获得 processCode，需要读取字段、选项和必填规则后再填写审批时"},
				AvoidWhen:    []string{"只需列出可用模板时使用 list-forms；不要把返回的 Schema 当作可直接提交的实例请求"},
				Examples:     []string{"dws oa approval form-schema --process-code <processCode>"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "process-code", Property: "processCode"},
			},
		},
	})
	approvalForecastCmd := &cobra.Command{
		Use: "forecast-process", Short: "根据表单值预测审批流程与自选节点",
		Example: "dws oa approval forecast-process --process-code <processCode> --dept-id <deptId> --form-values '{\"金额\":\"100\"}'",
		RunE: func(cmd *cobra.Command, args []string) error {
			if raw, _ := cmd.Flags().GetString("request"); raw != "" {
				request, err := decodeOARequest(raw)
				if err != nil {
					return fmt.Errorf("--request JSON 解析失败: %w", err)
				}
				return callMCPTool("forecast_process", map[string]any{"ProcessForecastPopRequest": request})
			}
			if err := validateRequiredFlags(cmd, "process-code", "dept-id", "form-values"); err != nil {
				return err
			}
			deptID, err := strconv.ParseInt(mustGetFlag(cmd, "dept-id"), 10, 64)
			if err != nil {
				return fmt.Errorf("--dept-id 必须为整数: %w", err)
			}
			values, err := oaFormValues(mustGetFlag(cmd, "form-values"))
			if err != nil {
				return fmt.Errorf("--form-values JSON 解析失败: %w", err)
			}
			return callMCPTool("forecast_process", map[string]any{"ProcessForecastPopRequest": map[string]any{"processCode": mustGetFlag(cmd, "process-code"), "deptId": deptID, "formComponentValues": [][]map[string]string{values}}})
		},
	}
	DeclareLeafMetadata(approvalForecastCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "oa",
				Name:           "forecast_process",
				CanonicalPath:  "oa.forecast_process",
				CLIPath:        "oa approval forecast-process",
				PrimaryCLIPath: "oa approval forecast-process",
			},
			Description: "根据表单值预测审批流程与自选节点",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "oa", RPCName: "forecast_process"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "预测审批流程与自选审批节点",
				UseWhen:      []string{"已知道 processCode 且已根据表单 Schema 组装字段，需要在发起前确认审批路径或自选节点时"},
				AvoidWhen:    []string{"需要真正创建审批单时改用 create-instance；未获得字段定义时先用 form-schema"},
				Examples: []string{
					"dws oa approval forecast-process --process-code <processCode> --dept-id <deptId> --form-values '{\"金额\":\"100\"}'",
					"dws oa approval forecast-process --request '{\"processCode\":\"PROC-xxx\",\"deptId\":123,\"formComponentValues\":[[{\"name\":\"金额\",\"value\":\"100\"}]]}'",
				},
			},
			// Simple-mode flags are mapping exclusions (encoded inside ProcessForecastPopRequest).
			Parameters: []contract.ParamDecl{
				{Name: "request", Property: "ProcessForecastPopRequest", InterfaceType: "object"},
			},
		},
	})
	// 以管理员身份查询审批实例列表
	listByAdminSimpleFlags := []string{"process-code", "start", "end", "cursor", "limit", "user-ids", "statuses"}
	approvalListByAdminCmd := &cobra.Command{
		Use: "list-by-admin", Short: "以管理员身份查询审批模板的实例列表",
		Example: `  dws oa approval list-by-admin --process-code <code> --start "2026-03-10T00:00:00+08:00" --cursor 0 --limit 20
  dws oa approval list-by-admin --request '{"processCode":"PROC-xxx","startTime":"2026-03-10 00:00:00","cursor":0,"pageSize":20,"statuses":["RUNNING"]}'`,
		PreRunE: func(cmd *cobra.Command, args []string) error {
			// Cobra 的 flag group 校验（英文报错）在 PreRunE 之后执行，
			// 这里先校验同一组约束，保证用户看到的是中文错误。
			request, _ := cmd.Flags().GetString("request")
			processCode, _ := cmd.Flags().GetString("process-code")
			if request == "" && processCode == "" {
				return apperrors.NewValidation("--request、--process-code 至少指定一个", apperrors.WithReason("invalid_flag_group"))
			}
			if request != "" {
				for _, name := range listByAdminSimpleFlags {
					if cmd.Flags().Changed(name) {
						return apperrors.NewValidation(
							fmt.Sprintf("--request 与 --%s 不能同时指定", name),
							apperrors.WithReason("invalid_flag_group"),
						)
					}
				}
			}
			if processCode != "" && !cmd.Flags().Changed("start") {
				return apperrors.NewValidation(
					"--process-code、--start 必须同时指定（缺少 --start）",
					apperrors.WithReason("invalid_flag_group"),
				)
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if raw, _ := cmd.Flags().GetString("request"); raw != "" {
				request, err := decodeOARequest(raw)
				if err != nil {
					return normalizeOAAdminQueryValidation(fmt.Errorf("--request JSON 解析失败: %w", err))
				}
				if err := validateOARequestProcessCode(request); err != nil {
					return normalizeOAAdminQueryValidation(err)
				}
				if err := validateOARequestPageSize(request); err != nil {
					return normalizeOAAdminQueryValidation(err)
				}
				if err := validateOARequestTimeRange(request); err != nil {
					return normalizeOAAdminQueryValidation(err)
				}
				return callMCPTool("get_process_instances_by_admin", map[string]any{"ProcessInstanceListQueryRequest": request})
			}
			if err := validateRequiredFlags(cmd, "process-code", "start"); err != nil {
				return normalizeOAAdminQueryValidation(err)
			}
			startMs, err := parseISOTimeToMillis("start", mustGetFlag(cmd, "start"))
			if err != nil {
				return normalizeOAAdminQueryValidation(err)
			}
			cursor, err := strconv.ParseFloat(mustGetFlag(cmd, "cursor"), 64)
			if err != nil {
				return normalizeOAAdminQueryValidation(fmt.Errorf("--cursor 必须为数字: %w", err))
			}
			if math.IsNaN(cursor) || math.IsInf(cursor, 0) {
				return normalizeOAAdminQueryValidation(fmt.Errorf("--cursor 必须为有限数字，got: %s", mustGetFlag(cmd, "cursor")))
			}
			pageSize, err := strconv.ParseFloat(mustGetFlag(cmd, "limit"), 64)
			if err != nil {
				return normalizeOAAdminQueryValidation(fmt.Errorf("--limit 必须为数字: %w", err))
			}
			if math.IsNaN(pageSize) || math.IsInf(pageSize, 0) {
				return normalizeOAAdminQueryValidation(fmt.Errorf("--limit 必须为有限数字，got: %s", mustGetFlag(cmd, "limit")))
			}
			if pageSize < 1 || pageSize > oaAdminQueryMaxPageSize {
				return normalizeOAAdminQueryValidation(fmt.Errorf("--limit 必须在 1-%d 之间，got: %s", int(oaAdminQueryMaxPageSize), mustGetFlag(cmd, "limit")))
			}
			request := map[string]any{
				"processCode": mustGetFlag(cmd, "process-code"),
				"startTime":   formatOAAdminQueryTime(startMs),
				"cursor":      cursor,
				"pageSize":    pageSize,
			}
			if v, _ := cmd.Flags().GetString("end"); v != "" {
				endMs, err := parseISOTimeToMillis("end", v)
				if err != nil {
					return normalizeOAAdminQueryValidation(err)
				}
				if err := validateTimeRange(startMs, endMs); err != nil {
					return normalizeOAAdminQueryValidation(err)
				}
				request["endTime"] = formatOAAdminQueryTime(endMs)
			}
			if v, _ := cmd.Flags().GetString("user-ids"); v != "" {
				request["userIds"] = strings.Split(v, ",")
			}
			if v, _ := cmd.Flags().GetString("statuses"); v != "" {
				request["statuses"] = strings.Split(v, ",")
			}
			return callMCPTool("get_process_instances_by_admin", map[string]any{"ProcessInstanceListQueryRequest": request})
		},
	}
	DeclareLeafMetadata(approvalListByAdminCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "oa",
				Name:           "get_process_instances_by_admin",
				CanonicalPath:  "oa.get_process_instances_by_admin",
				CLIPath:        "oa approval list-by-admin",
				PrimaryCLIPath: "oa approval list-by-admin",
			},
			Description: "以管理员身份获取审批单列表",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "oa", RPCName: "get_process_instances_by_admin"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "以管理员身份按模板、时间范围、状态与用户查询企业内审批实例列表",
				UseWhen:      []string{"具备 OA 审批管理员权限，需要跨用户统计或检索某模板下的审批实例时"},
				AvoidWhen: []string{
					"只查自己的待办/已办/已发起/抄送时改用 list-pending / list-executed / list-initiated / list-cc",
					"无 OA 管理员权限时不要使用，该命令查不到数据",
				},
				Examples: []string{
					"dws oa approval list-by-admin --process-code <code> --start \"2026-03-10T00:00:00+08:00\" --cursor 0 --limit 20",
					"dws oa approval list-by-admin --process-code <code> --start \"2026-03-10T00:00:00+08:00\" --end \"2026-03-10T23:59:59+08:00\" --statuses RUNNING,COMPLETED --user-ids \"userId1,userId2\"",
				},
			},
			// Simple-mode flags are mapping exclusions (encoded inside ProcessInstanceListQueryRequest).
			Parameters: []contract.ParamDecl{
				{Name: "request", Property: "ProcessInstanceListQueryRequest", InterfaceType: "object"},
			},
		},
	})
	approvalCreateCmd := &cobra.Command{
		Use: "create-instance", Short: "发起审批实例（需要 --yes 确认）",
		Example: "dws oa approval create-instance --process-code <processCode> --dept-id <deptId> --form-values '{\"事由\":\"测试\"}' --yes",
		RunE: func(cmd *cobra.Command, args []string) error {
			if !commandDryRun(cmd) {
				yes, _ := cmd.Flags().GetBool("yes")
				if !yes {
					return fmt.Errorf("发起审批实例会创建真实业务数据；请先核对参数，然后添加 --yes 确认执行")
				}
			}
			var request map[string]any
			if raw, _ := cmd.Flags().GetString("request"); raw != "" {
				var err error
				request, err = decodeOARequest(raw)
				if err != nil {
					return fmt.Errorf("--request JSON 解析失败: %w", err)
				}
			} else {
				if err := validateRequiredFlags(cmd, "process-code", "form-values"); err != nil {
					return err
				}
				values, err := oaFormValues(mustGetFlag(cmd, "form-values"))
				if err != nil {
					return fmt.Errorf("--form-values JSON 解析失败: %w", err)
				}
				request = map[string]any{"processCode": mustGetFlag(cmd, "process-code"), "formComponentValues": values}
				if dept, _ := cmd.Flags().GetString("dept-id"); dept != "" {
					value, err := strconv.ParseInt(dept, 10, 64)
					if err != nil {
						return fmt.Errorf("--dept-id 必须为整数: %w", err)
					}
					request["deptId"] = value
				}
				if userID, _ := cmd.Flags().GetString("originator-user-id"); userID != "" {
					request["originatorUserId"] = userID
				}
				if rawApprovers, _ := cmd.Flags().GetString("approvers"); rawApprovers != "" {
					action, _ := cmd.Flags().GetString("approvers-action-type")
					if action != "AND" && action != "OR" && action != "NONE" {
						return fmt.Errorf("--approvers-action-type 必须为 AND、OR 或 NONE")
					}
					request["approvers"] = []map[string]any{{"actionType": action, "userIds": strings.Split(rawApprovers, ",")}}
				}
				if rawCC, _ := cmd.Flags().GetString("cc-list"); rawCC != "" {
					position, _ := cmd.Flags().GetString("cc-position")
					if position != "START" && position != "FINISH" && position != "START_FINISH" {
						return fmt.Errorf("--cc-position 必须为 START、FINISH 或 START_FINISH")
					}
					request["ccList"] = strings.Split(rawCC, ",")
					request["ccPosition"] = position
				}
			}
			if err := callMCPTool("start_process_instance", map[string]any{"ProcessInstanceCreationPopRequest": request}); err != nil {
				// 已知的服务端业务拒绝（如补卡卡点已绑定审批单）翻译为中文文案；
				// 未命中时保留原始错误。
				if msg := createInstanceDenialMessage(err); msg != "" {
					return errors.New(msg)
				}
				return err
			}
			return nil
		},
	}
	DeclareLeafMetadata(approvalCreateCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "high",
			Confirmation: "user_required", Idempotency: "non_idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "oa",
				Name:           "start_process_instance",
				CanonicalPath:  "oa.start_process_instance",
				CLIPath:        "oa approval create-instance",
				PrimaryCLIPath: "oa approval create-instance",
			},
			Description: "发起审批实例（需要 --yes 确认）",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "oa", RPCName: "start_process_instance"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "发起新的审批实例",
				UseWhen:      []string{"用户确认要发起审批，且已查询表单 Schema、核对字段及审批路径后使用"},
				AvoidWhen:    []string{"只需预测流程时使用 forecast-process；用户尚未确认或字段未按 Schema 核对时不要发起"},
				Examples: []string{
					"dws oa approval create-instance --process-code <processCode> --dept-id <deptId> --form-values '{\"事由\":\"测试\"}'",
					"dws oa approval create-instance --request '{\"processCode\":\"PROC-xxx\",\"deptId\":123,\"formComponentValues\":[{\"name\":\"事由\",\"value\":\"测试\"}],\"targetSelectActioners\":[{\"actionerKey\":\"manual-node\",\"actionerStaffIds\":[\"user-id\"]}]}'",
				},
			},
			// Simple-mode flags are mapping exclusions (encoded inside ProcessInstanceCreationPopRequest).
			Parameters: []contract.ParamDecl{
				{Name: "request", Property: "ProcessInstanceCreationPopRequest", InterfaceType: "object"},
			},
		},
	})

	addOAApprovalListFlags(approvalListPendingCmd, oaApprovalListOptions{includeCreateBefore: true, includeLegacyRange: true, includeSizeAlias: true})

	approvalDetailCmd.Flags().String("instance-id", "", "审批实例 ID (必填)")
	approvalApproveCmd.Flags().String("instance-id", "", "审批实例 ID (必填)")
	approvalApproveCmd.Flags().String("task-id", "", "审批任务 ID (必填)")
	approvalApproveCmd.Flags().String("remark", "", "审批意见 (可选)")
	approvalRejectCmd.Flags().String("instance-id", "", "审批实例 ID (必填)")
	approvalRejectCmd.Flags().String("task-id", "", "审批任务 ID (必填)")
	approvalRejectCmd.Flags().String("remark", "", "审批意见 (可选)")
	approvalRevokeCmd.Flags().String("instance-id", "", "审批实例 ID (必填)")
	approvalRevokeCmd.Flags().String("remark", "", "撤销说明 (可选)")
	approvalRecordsCmd.Flags().String("instance-id", "", "审批实例 ID (必填)")
	approvalListInitiatedCmd.Flags().String("process-code", "", "表单 processCode (必填)")
	approvalListInitiatedCmd.Flags().String("start", "", "开始时间 ISO-8601 (如 2026-03-10T00:00:00+08:00)，与 end 间隔不超过120天 (必填)")
	approvalListInitiatedCmd.Flags().String("end", "", "结束时间 ISO-8601 (如 2026-03-10T23:59:59+08:00)，与 start 间隔不超过120天 (必填)")
	approvalListInitiatedCmd.Flags().String("cursor", "0", "分页游标，首次传 0")
	approvalListInitiatedCmd.Flags().String("next-token", "0", "分页游标，首次传 0")
	approvalListInitiatedCmd.Flags().Lookup("next-token").Hidden = true
	approvalListInitiatedCmd.Flags().String("limit", "20", "每页大小，最大 20")
	approvalListInitiatedCmd.Flags().String("max-results", "20", "每页大小，最大 20")
	approvalListInitiatedCmd.Flags().Lookup("max-results").Hidden = true
	approvalTasksCmd.Flags().String("instance-id", "", "审批实例 ID (必填)")
	approvalListFormsCmd.Flags().String("cursor", "0", "分页游标（默认 0，翻页传返回的 cursor）")
	approvalListFormsCmd.Flags().String("limit", "100", "每页大小（默认 100，最大 100）")
	approvalListFormsCmd.Flags().String("size", "100", "每页大小（默认 100，最大 100）")
	approvalListFormsCmd.Flags().Lookup("size").Hidden = true
	approvalSearchFormsCmd.Flags().String("query", "", "关键字（匹配 processCode 或表单名称）(必填)")
	approvalDingInfoCmd.Flags().String("task-id", "", "审批任务 ID (必填)")
	addOAApprovalListFlags(approvalExecutedListCmd, oaApprovalListOptions{includeStatus: true})
	addOAApprovalListFlags(approvalSubmittedListCmd, oaApprovalListOptions{includeStatus: true})
	addOAApprovalListFlags(approvalCcListCmd, oaApprovalListOptions{includeUnreadOnly: true})
	approvalTransferCmd.Flags().String("task-id", "", "审批任务 ID (必填)")
	approvalTransferCmd.Flags().String("to-actioner-id", "", "转交目标用户 ID (必填)")
	approvalTransferCmd.Flags().String("remark", "", "转交说明 (可选)")
	approvalCommentCmd.Flags().String("instance-id", "", "审批实例 ID (必填)")
	approvalCommentCmd.Flags().String("content", "", "评论内容 (必填)")
	approvalCommentCmd.Flags().String("text", "", "评论内容 (必填)")
	approvalCommentCmd.Flags().Lookup("text").Hidden = true
	approvalCcCmd.Flags().String("instance-id", "", "审批实例 ID (必填)")
	approvalCcCmd.Flags().String("users", "", "抄送用户 ID 列表，多个用逗号分隔 (必填)")
	approvalCcCmd.Flags().String("user-list", "", "抄送用户 ID 列表，多个用逗号分隔 (必填)")
	approvalCcCmd.Flags().Lookup("user-list").Hidden = true
	approvalCcCmd.Flags().String("operator-id", "", "操作人 ID (可选)")

	approvalAppendTaskCmd.Flags().String("instance-id", "", "审批实例 ID (必填)")
	approvalAppendTaskCmd.Flags().String("task-id", "", "审批任务 ID (必填)")
	approvalAppendTaskCmd.Flags().String("type", "", "加签类型：before（前加签），after（后加签），Parallel（并加签）(必填)")
	approvalAppendTaskCmd.Flags().String("appender-user-ids", "", "被加签用户 ID 列表，多个用逗号分隔 (必填)")
	approvalAppendTaskCmd.Flags().String("activate-type", "", "任务激活类型：ALL（或签），ONE_BY_ONE（依次审批）(必填)")
	approvalAppendTaskCmd.Flags().String("agree-all", "", "是否需要全部同意，true 或 false (必填)")

	approvalRevertActivitiesCmd.Flags().String("task-id", "", "审批任务 ID (必填)")

	approvalRevertTaskCmd.Flags().String("instance-id", "", "审批实例 ID (必填)")
	approvalRevertTaskCmd.Flags().String("task-id", "", "审批任务 ID (必填)")
	approvalRevertTaskCmd.Flags().String("target-activity-id", "", "退回到的节点 ID（退回发起人固定传 sid-startevent）(必填)")
	approvalRevertTaskCmd.Flags().String("action", "", "退回方式：REVERT_FOR_APPROVAL（退回到审批人）/ REVERT_FOR_RESUBMIT（退回到发起人）(必填)")
	approvalRevertTaskCmd.Flags().String("remark", "", "退回说明 (可选)")
	approvalFormSchemaCmd.Flags().String("process-code", "", "审批模板 processCode (必填)")
	approvalForecastCmd.Flags().String("process-code", "", "审批模板 processCode（简单模式使用；与 --request 互斥）")
	approvalForecastCmd.Flags().String("dept-id", "", "发起人部门 ID（简单模式使用；与 --request 互斥）")
	approvalForecastCmd.Flags().String("form-values", "", "表单值 JSON（简单模式使用；与 --request 互斥）")
	approvalForecastCmd.Flags().String("request", "", "完整请求 JSON（高级模式；与简单模式参数互斥）")
	approvalForecastCmd.MarkFlagsOneRequired("request", "process-code")
	approvalForecastCmd.MarkFlagsRequiredTogether("process-code", "dept-id", "form-values")
	forecastMutuallyExclusive := make([][]string, 0, 3)
	for _, name := range []string{"process-code", "dept-id", "form-values"} {
		approvalForecastCmd.MarkFlagsMutuallyExclusive("request", name)
		forecastMutuallyExclusive = append(forecastMutuallyExclusive, []string{"request", name})
	}
	cli.AnnotateRuntimeConstraints(approvalForecastCmd, cli.RuntimeSchemaConstraints{
		MutuallyExclusive: forecastMutuallyExclusive,
		RequireOneOf:      [][]string{{"request", "process-code"}},
		RequireTogether:   [][]string{{"process-code", "dept-id", "form-values"}},
	})

	approvalListByAdminCmd.Flags().String("process-code", "", "审批模板 processCode（简单模式使用；与 --request 互斥）")
	approvalListByAdminCmd.Flags().String("start", "", "开始时间 ISO-8601 (如 2026-03-10T00:00:00+08:00)（简单模式使用；与 --request 互斥）")
	approvalListByAdminCmd.Flags().String("end", "", "结束时间 ISO-8601 (如 2026-03-10T23:59:59+08:00)（可选）")
	approvalListByAdminCmd.Flags().String("cursor", "0", "分页游标，首次传 0")
	approvalListByAdminCmd.Flags().String("limit", "20", "每页大小，最大 20")
	approvalListByAdminCmd.Flags().String("user-ids", "", "按发起人 userId 过滤，多个用逗号分隔（可选）")
	approvalListByAdminCmd.Flags().String("statuses", "", "按审批状态过滤，多个用逗号分隔（可选，如 RUNNING、TERMINATED、COMPLETED）")
	approvalListByAdminCmd.Flags().String("request", "", "完整请求 JSON（高级模式；与简单模式参数互斥）")
	approvalListByAdminCmd.MarkFlagsOneRequired("request", "process-code")
	approvalListByAdminCmd.MarkFlagsRequiredTogether("process-code", "start")
	listByAdminMutuallyExclusive := make([][]string, 0, len(listByAdminSimpleFlags))
	for _, name := range listByAdminSimpleFlags {
		approvalListByAdminCmd.MarkFlagsMutuallyExclusive("request", name)
		listByAdminMutuallyExclusive = append(listByAdminMutuallyExclusive, []string{"request", name})
	}
	cli.AnnotateRuntimeConstraints(approvalListByAdminCmd, cli.RuntimeSchemaConstraints{
		MutuallyExclusive: listByAdminMutuallyExclusive,
		RequireOneOf:      [][]string{{"request", "process-code"}},
		RequireTogether:   [][]string{{"process-code", "start"}},
	})

	approvalCreateCmd.Flags().String("process-code", "", "审批模板 processCode（简单模式使用；与 --request 互斥）")
	approvalCreateCmd.Flags().String("dept-id", "-1", "发起人部门 ID")
	approvalCreateCmd.Flags().String("form-values", "", "表单值 JSON（简单模式使用；与 --request 互斥）")
	approvalCreateCmd.Flags().String("request", "", "完整请求 JSON（高级模式；与简单模式参数互斥）")
	approvalCreateCmd.Flags().String("originator-user-id", "", "审批发起人 userId")
	approvalCreateCmd.Flags().String("approvers", "", "审批人 userId 列表，多个用逗号分隔")
	approvalCreateCmd.Flags().String("approvers-action-type", "OR", "审批类型：AND、OR 或 NONE")
	approvalCreateCmd.Flags().String("cc-list", "", "抄送人 userId 列表，多个用逗号分隔")
	approvalCreateCmd.Flags().String("cc-position", "START", "抄送时点：START、FINISH 或 START_FINISH")
	approvalCreateCmd.MarkFlagsOneRequired("request", "process-code")
	approvalCreateCmd.MarkFlagsRequiredTogether("process-code", "form-values")
	createSimpleFlags := []string{"process-code", "dept-id", "form-values", "originator-user-id", "approvers", "approvers-action-type", "cc-list", "cc-position"}
	createMutuallyExclusive := make([][]string, 0, len(createSimpleFlags))
	for _, name := range createSimpleFlags {
		approvalCreateCmd.MarkFlagsMutuallyExclusive("request", name)
		createMutuallyExclusive = append(createMutuallyExclusive, []string{"request", name})
	}
	cli.AnnotateRuntimeConstraints(approvalCreateCmd, cli.RuntimeSchemaConstraints{
		MutuallyExclusive: createMutuallyExclusive,
		RequireOneOf:      [][]string{{"request", "process-code"}},
		RequireTogether:   [][]string{{"process-code", "form-values"}},
	})

	approvalCmd.AddCommand(
		approvalListPendingCmd,
		approvalDetailCmd,
		approvalApproveCmd,
		approvalRejectCmd,
		approvalRevokeCmd,
		approvalRecordsCmd,
		approvalListInitiatedCmd,
		approvalTasksCmd,
		approvalListFormsCmd,
		approvalSearchFormsCmd,
		approvalDingInfoCmd,
		approvalExecutedListCmd,
		approvalSubmittedListCmd,
		approvalCcListCmd,
		approvalTransferCmd,
		approvalCommentCmd,
		approvalCcCmd,
		approvalAppendTaskCmd,
		approvalRevertActivitiesCmd,
		approvalRevertTaskCmd,
		approvalFormSchemaCmd,
		approvalForecastCmd,
		approvalListByAdminCmd,
		approvalCreateCmd,
	)
	approvalCmd.AddCommand(newOAAttachmentCommand())
	approvalCmd.AddCommand(newOAImageCommand())
	approvalCmd.AddCommand(templateCmd)
	root.AddCommand(approvalCmd)

	return root
}

// createInstanceDenialMessage 将 start_process_instance 已知的服务端业务拒绝
// （错误文本子串匹配）翻译为面向用户的中文文案；未命中已知拒绝时返回
// 空串，调用方回退原始错误。
func createInstanceDenialMessage(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "the supply check point has already been bound to an approval"):
		return "该卡点已补卡完成或有正在进行中的审批流程，请勿重复提交"
	}
	return ""
}
