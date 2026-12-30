package helpers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/aitableprotocol"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/audit"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/i18n"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut/responsecheck"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/paging"
	"github.com/spf13/cobra"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
)

// parseBoolFlag reads a string flag and parses it as a boolean, accepting the
// natural `--flag true` / `--flag false` space syntax. Registering these
// switches as String (not Bool) flags avoids cobra swallowing `false` as a
// positional arg — which silently inverted `--enabled false` into enable.
func parseBoolFlag(cmd *cobra.Command, name string) (bool, error) {
	raw := strings.TrimSpace(mustGetFlag(cmd, name))
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("--%s 只接受 true 或 false，got %q", name, raw)
	}
	return v, nil
}

const formShareURLPrefix = "https://alidocs.dingtalk.com/notable/share/form/"

const aitableFormShareGetResultSchema = `{
  "type":"object",
  "description":"表单分享配置的服务端真实状态",
  "properties":{
    "baseId":{"type":"string","description":"Base ID"},
    "tableId":{"type":"string","description":"数据表 ID"},
    "viewId":{"type":"string","description":"表单视图 ID"},
    "enabled":{"type":"boolean","description":"分享是否开启"},
    "punished":{"type":"boolean","description":"当前表单是否被处罚"},
    "status":{"type":"integer","description":"服务端分享状态 code"},
		"shareFormUuid":{"type":["string","null"],"description":"服务端生成的分享表单 UUID；未创建时为空"},
    "formCover":{"type":["string","null"],"description":"当前生效的分享卡片封面；旧服务端可能为空"},
    "formName":{"type":["string","null"],"description":"当前分享表单名称"},
    "formDesc":{"type":["string","null"],"description":"当前分享表单描述"},
` + aitableFormShareConfigProperties + `
  },
  "required":["baseId","tableId","viewId","enabled","status"],
  "additionalProperties":true
}`

// Both read and update results publish the same external configuration facts.
// Optional fields preserve compatibility with servers that have not shipped them.
const aitableFormShareConfigProperties = `
    "shareFormUrl":{"type":["string","null"],"description":"服务端标准填写链接 /notable/share/form/{shareFormUuid}；未开启、受处罚或无 UUID 时为空"},
    "authTypeCode":{"type":["integer","null"],"description":"填写权限：0 企业内、1 钉钉登录用户、2 指定成员、6 免登录，3/4/5 为教育业务"},
    "authData":{"type":["string","null"],"description":"公开成员 JSON；用户身份为 userId/corpId，其他成员保留 id/corpId；不能直接作为 userId 列表写回；null 可能表示身份不可用，应检查 warnings"},
    "submitTimesLimit":{"type":["integer","null"],"description":"服务端生效的总提交次数上限，0 不限制，可能受服务端动态上限归一"},
    "submitTimesUserLimit":{"type":["integer","null"],"description":"单用户限制的频率。0 不限，1 总次数，2 每日，3 每收集期，4 每周，5 双周，6 每月，7 每季度，-1 未知。"},
    "submitTimesUserLimitCount":{"type":["integer","null"],"description":"单用户在对应频率区间内的提交次数。null 或缺失表示未取得回读值。"},
    "formStartTime":{"type":["integer","null"],"description":"生效时间的毫秒时间戳；0 清除对应限制，null 表示未提供回读值"},
    "formEndTime":{"type":["integer","null"],"description":"失效时间的毫秒时间戳；0 清除对应限制，null 表示未提供回读值"},
    "anonymousSubmit":{"type":["boolean","null"],"description":"是否匿名填写，与免登录权限独立"},
    "loadLastSubmit":{"type":["boolean","null"],"description":"是否允许提交后查看和修改"},
    "submitRecordViewMode":{"type":["integer","null"],"enum":[0,1,null],"description":"提交后查看范围：0 最近一次，1 全部历史"},
    "replyNotice":{"type":["boolean","null"],"description":"是否开启提交后的简单通知，不表示已实际投递消息"},
    "shareUidList":{"type":["string","null"],"description":"当前组织外部 userId 的逗号分隔通知接收人列表；空字符串表示无接收人，null 可能表示身份不可用，应检查 warnings"},
    "warnings":` + aitableFormShareWarningsSchema

const aitableFormShareWarningsSchema = `{
  "type":"array","description":"MCP 提供的安全提示；成员身份不可用不代表配置被清空，不得据此清空或重放写入",
  "items":{"type":"object","properties":{
    "action":{"type":"string","description":"服务端建议的人工核验动作，不自动执行"},
    "reason":{"type":"string","description":"字段不可用或需要关注的原因"},
    "priority":{"type":"string","description":"服务端提示优先级"}
  },"anyOf":[{"required":["action"]},{"required":["reason"]}],"additionalProperties":false}
}`

// Atomic previews omit data.dry_run; Shortcut previews include it. Both are
// non-executed requests, not server state or evidence of CP synchronization.
const aitableFormShareDryRunResultSchema = `{
  "type":"object",
  "description":"未执行远端调用的 dry-run 请求预览；success 仅表示预览成功，不代表分享配置或 CP 已更新",
  "properties":{
    "tool":{"type":"string","description":"原计划调用的 MCP Tool 名称"},
    "arguments":{"type":"object","description":"原计划发送的参数，不是服务端状态","additionalProperties":true},
    "executed":{"type":"boolean","const":false,"description":"远端调用未执行，恒为 false"},
    "dry_run":{"type":"boolean","const":true,"description":"Shortcut 预览附带的 dry-run 标记，原子命令省略"}
  },
  "required":["tool","arguments","executed"],
  "additionalProperties":false
}`

// AitableFormShareGetResultSpec is shared by the atomic command and its Shortcut alias.
func AitableFormShareGetResultSpec() *contract.ResultSpec {
	return &contract.ResultSpec{
		Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
		DataSchema: json.RawMessage(`{"oneOf":[` + aitableFormShareGetResultSchema + `,` + aitableFormShareDryRunResultSchema + `]}`),
	}
}

// AitableFormShareUpdateResultSpec is shared by the atomic command and its Shortcut alias.
func AitableFormShareUpdateResultSpec() *contract.ResultSpec {
	return &contract.ResultSpec{
		Outcomes: []contract.ResultOutcome{
			contract.ResultOutcomeSuccess,
			contract.ResultOutcomePartialFailure,
			contract.ResultOutcomeFailure,
		},
		DataSchema: json.RawMessage(`{"oneOf":[` + aitableFormShareUpdateResultSchema + `,` + aitableFormSharePartialResultSchema + `,` + aitableFormShareDryRunResultSchema + `]}`),
	}
}

const aitableFormShareUpdateResultSchema = `{
  "type":"object",
  "description":"已完成服务端回读与 CP 投影校验的表单分享终态；baseId/tableId/viewId 必须逐项与本次请求完全一致，本次显式请求的 enabled/formName/formDesc 必须与响应回读值一致；其他已回读的请求配置按数值、成员集合及服务端允许的归一语义比对；旧服务端缺失字段、身份不可用或资源 ID 无对应证明时计入 unverified 且 verified=false",
  "properties":{
    "baseId":{"type":"string","description":"Base ID"},
    "tableId":{"type":"string","description":"数据表 ID"},
    "viewId":{"type":"string","description":"表单视图 ID"},
    "enabled":{"type":"boolean","description":"服务端真实分享开关状态"},
    "status":{"type":"integer","description":"服务端真实分享状态 code"},
    "shareFormUuid":{"type":["string","null"],"description":"服务端生成的分享表单 UUID；关闭分享时仍保留已有值"},
    "formCover":{"type":["string","null"],"description":"当前生效的分享卡片封面；旧服务端发布窗口内可能为空"},
    "cpSynced":{"type":"boolean","const":true,"description":"服务端终态是否已同步到表单视图 CP；成功结果恒为 true"},
    "formName":{"type":["string","null"],"description":"服务端最终生效的分享表单名称"},
    "formDesc":{"type":["string","null"],"description":"服务端最终生效的分享表单描述"},
` + aitableFormShareConfigProperties + `,
    "verified":{"type":"boolean","description":"本次显式请求是否全部按回读值及允许的归一语义验证；缺失回读、身份不可用或资源 ID 无对应证明时为 false"},
    "unverified":{"type":"array","items":{"type":"string"},"description":"本次显式请求中缺少回读值、外部身份或资源 ID 对应证明的字段；无此类字段时整个键省略"}
  },
  "required":["baseId","tableId","viewId","enabled","status","cpSynced","verified"],
  "additionalProperties":true
}`

func parseAitableJSONObjectFlag(name, raw string, requireNonEmpty bool) (map[string]any, error) {
	var value map[string]any
	if err := json.Unmarshal([]byte(raw), &value); err != nil || value == nil {
		if err != nil {
			return nil, apperrors.NewValidation(fmt.Sprintf("--%s must be a valid JSON object: %v", name, err))
		}
		return nil, apperrors.NewValidation(fmt.Sprintf("--%s must be a JSON object, got null", name))
	}
	if requireNonEmpty && len(value) == 0 {
		return nil, apperrors.NewValidation(fmt.Sprintf("--%s must be a non-empty JSON object", name))
	}
	return value, nil
}

func parseAitableRoleMembersFlag(raw string) ([]any, error) {
	var members []any
	if err := json.Unmarshal([]byte(raw), &members); err != nil || members == nil {
		if err != nil {
			return nil, apperrors.NewValidation(fmt.Sprintf("--members 必须是 JSON 数组: %v", err))
		}
		return nil, apperrors.NewValidation("--members 必须是 JSON 数组，不能是 null")
	}
	if err := aitableprotocol.NormalizeRoleMembers(members); err != nil {
		return nil, apperrors.NewValidation(err.Error())
	}
	return members, nil
}

// resolveAitableExportFormat keeps the historical `--format excel` spelling
// executable without advertising it as the business contract. `--format` is
// the root output-format flag, so new calls use `--export-format excel
// --format json`; only non-output values are treated as the legacy export
// format.
func resolveAitableExportFormat(cmd *cobra.Command) string {
	if value, _ := cmd.Flags().GetString("export-format"); strings.TrimSpace(value) != "" {
		return strings.TrimSpace(value)
	}
	legacy, _ := cmd.Flags().GetString("format")
	legacy = strings.TrimSpace(legacy)
	switch strings.ToLower(legacy) {
	case "", "json", "table", "raw", "pretty", "ndjson", "csv":
		return ""
	default:
		return legacy
	}
}

// ──────────────────────────────────────────────────────────
// dws aitable — AI 表格
// 中文 tool name 映射: CLI 英文命令 → MCP 中文 tool name
// ──────────────────────────────────────────────────────────

// resolveRecordsFlag resolves the records JSON string from either --records,
// --records-file (reads from file), or --fields (alias for --records).
// Priority: --records-file > --records > --fields
func resolveRecordsFlag(cmd *cobra.Command) (string, error) {
	// Priority 1: --records-file (read JSON from file, best for Windows/long payloads)
	if filePath, _ := cmd.Flags().GetString("records-file"); filePath != "" {
		filePath = strings.TrimSpace(filePath)
		data, err := os.ReadFile(filePath)
		if err != nil {
			return "", fmt.Errorf("--records-file read failed: %w\n  hint: ensure the file path is correct and the file contains valid JSON", err)
		}
		content := strings.TrimSpace(string(data))
		if content == "" {
			return "", fmt.Errorf("--records-file is empty: %s", filePath)
		}
		return content, nil
	}

	// Priority 2: --records (standard usage)
	if v := mustGetFlag(cmd, "records"); v != "" {
		return v, nil
	}

	// Priority 3: --fields (common LLM mistake, treat as alias for --records)
	if v, _ := cmd.Flags().GetString("fields"); v != "" {
		return v, nil
	}

	return "", fmt.Errorf("missing required flag(s): --records (example: --records '[{\"cells\":{\"fldTextId\":\"文本内容\"}}]')\n  hint: for large payloads or Windows, use --records-file ./path/to/records.json")
}

// resolveWorkflowDSL reads --dsl from inline JSON, @file, or stdin (-), then
// decodes the MCP-facing workflow-dsl/v1 object. Detailed DSL validation stays
// on the workflow service so callers receive its structured issues response.
func resolveWorkflowDSL(cmd *cobra.Command) (map[string]any, error) {
	raw := mustGetFlag(cmd, "dsl")
	switch {
	case raw == "-":
		data, err := io.ReadAll(cmd.InOrStdin())
		if err != nil {
			return nil, fmt.Errorf("--dsl stdin read failed: %w", err)
		}
		raw = string(data)
	case strings.HasPrefix(raw, "@"):
		path := strings.TrimSpace(strings.TrimPrefix(raw, "@"))
		if path == "" {
			return nil, fmt.Errorf("--dsl file path must not be empty\n  hint: use --dsl @workflow.json")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("--dsl file read failed: %w\n  hint: ensure the file exists and contains a workflow-dsl/v1 JSON object", err)
		}
		raw = string(data)
	}

	if strings.TrimSpace(raw) == "" {
		return nil, fmt.Errorf("--dsl must not be empty\n  hint: pass inline JSON, @workflow.json, or - for stdin")
	}

	var dsl map[string]any
	if err := json.Unmarshal([]byte(raw), &dsl); err != nil {
		return nil, fmt.Errorf("--dsl JSON parse failed: %w\n  hint: --dsl must be a workflow-dsl/v1 JSON object", err)
	}
	if dsl == nil {
		return nil, fmt.Errorf("--dsl must be a JSON object, got null")
	}
	return dsl, nil
}

// executeAitableWorkflowPublish executes a publish exactly once, then requires
// the reviewed valid/flowId envelope before rendering any success output.
// create_workflow is non-idempotent, so transport uncertainty is never retried.
func executeAitableWorkflowPublish(ctx context.Context, toolName string, args map[string]any) error {
	if deps.Caller.DryRun() {
		return CallMCPToolOnServerContext(ctx, "aitable", toolName, args)
	}
	raw, err := callMCPToolReturnTextOnServer(ctx, "aitable", toolName, args)
	if err != nil {
		return err
	}
	var envelope map[string]any
	if err := json.Unmarshal([]byte(raw), &envelope); err != nil || envelope == nil {
		return fmt.Errorf("%s response is not a JSON object", toolName)
	}
	valid, validFound, flowID, err := strictAitableWorkflowPublishResult(envelope)
	if err != nil {
		return fmt.Errorf("%s response validation failed: %w", toolName, err)
	}
	if !validFound {
		return fmt.Errorf("%s response is missing valid", toolName)
	}
	if !valid {
		return fmt.Errorf("%s returned valid=false; inspect issues and correct the workflow DSL", toolName)
	}
	if flowID == "" {
		return fmt.Errorf("%s response is missing a non-empty flowId", toolName)
	}
	return RenderLegacyMCPText(toolName, raw)
}

func strictAitableWorkflowPublishResult(envelope map[string]any) (valid bool, validFound bool, flowID string, err error) {
	var visit func(map[string]any) error
	visit = func(object map[string]any) error {
		if raw, exists := object["valid"]; exists {
			value, ok := raw.(bool)
			if !ok {
				return fmt.Errorf("valid must be boolean, got %T", raw)
			}
			if validFound && valid != value {
				return fmt.Errorf("conflicting valid values")
			}
			valid, validFound = value, true
		}
		for _, key := range []string{"flowId", "workflowId"} {
			raw, exists := object[key]
			if !exists {
				continue
			}
			value, ok := raw.(string)
			value = strings.TrimSpace(value)
			if !ok || value == "" {
				return fmt.Errorf("%s must be a non-empty string", key)
			}
			if flowID != "" && flowID != value {
				return fmt.Errorf("conflicting workflow IDs")
			}
			flowID = value
		}
		for _, key := range []string{"data", "result", "response"} {
			if nested, ok := object[key].(map[string]any); ok {
				if err := visit(nested); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if envelope == nil {
		return false, false, "", fmt.Errorf("empty response")
	}
	if err := visit(envelope); err != nil {
		return false, false, "", err
	}
	return valid, validFound, flowID, nil
}

func validateWorkflowRunFlags(cmd *cobra.Command, _ []string) error {
	tableID, _ := cmd.Flags().GetString("table-id")
	tableID = strings.TrimSpace(tableID)
	recordIDs, _ := cmd.Flags().GetStringSlice("record-ids")
	cleaned := make([]string, 0, len(recordIDs))
	seen := make(map[string]struct{}, len(recordIDs))
	for _, recordID := range recordIDs {
		recordID = strings.TrimSpace(recordID)
		if recordID == "" {
			continue
		}
		if _, ok := seen[recordID]; ok {
			return apperrors.NewValidation(fmt.Sprintf("--record-ids 不能包含重复值 %q", recordID))
		}
		seen[recordID] = struct{}{}
		cleaned = append(cleaned, recordID)
	}
	if cmd.Flags().Changed("table-id") && tableID == "" {
		return apperrors.NewValidation("--table-id 不能为空")
	}
	if cmd.Flags().Changed("record-ids") && len(cleaned) == 0 {
		return apperrors.NewValidation("--record-ids 必须包含 1 到 5 个非空记录 ID")
	}
	if len(cleaned) > 5 {
		return apperrors.NewValidation(fmt.Sprintf("--record-ids 最多支持 5 个记录 ID，got %d", len(cleaned)))
	}
	if (tableID != "") != (len(cleaned) > 0) {
		return apperrors.NewValidation("--table-id 与 --record-ids 必须同时提供；定时触发工作流则两者都不传")
	}
	return nil
}

func validateWorkflowHistoryFlags(cmd *cobra.Command, _ []string) error {
	if cmd.Flags().Changed("page") {
		page, _ := cmd.Flags().GetInt("page")
		if page < 0 {
			return apperrors.NewValidation(fmt.Sprintf("--page 必须 >= 0，got %d", page))
		}
	}
	if cmd.Flags().Changed("size") {
		size, _ := cmd.Flags().GetInt("size")
		if size < 1 || size > 100 {
			return apperrors.NewValidation(fmt.Sprintf("--size 必须在 [1, 100] 范围内，got %d", size))
		}
	}
	for _, name := range []string{"after-time", "before-time"} {
		if !cmd.Flags().Changed(name) {
			continue
		}
		value, _ := cmd.Flags().GetInt(name)
		if value < 0 {
			return apperrors.NewValidation(fmt.Sprintf("--%s 必须是 >= 0 的 Unix 毫秒时间戳，got %d", name, value))
		}
	}
	if cmd.Flags().Changed("after-time") && cmd.Flags().Changed("before-time") {
		afterTime, _ := cmd.Flags().GetInt("after-time")
		beforeTime, _ := cmd.Flags().GetInt("before-time")
		if afterTime >= beforeTime {
			return apperrors.NewValidation(fmt.Sprintf("--after-time 必须小于 --before-time，got %d >= %d", afterTime, beforeTime))
		}
	}
	return nil
}

// recordQueryFetchAll implements --all auto-pagination for record query.
// It preserves the legacy --all error protocol and publishes already-read
// rows when the command deadline would otherwise discard them.
func recordQueryFetchAll(ctx context.Context, toolArgs map[string]any, pageLimit int) error {
	const serverID = "aitable"

	requestArgs := make(map[string]any, len(toolArgs))
	for key, value := range toolArgs {
		requestArgs[key] = value
	}
	initialCursor, _ := requestArgs["cursor"].(string)
	fromStart := strings.TrimSpace(initialCursor) == ""
	shortPageLimit, _ := requestArgs["limit"].(int)
	if shortPageLimit == 0 {
		shortPageLimit = 100 // query_records 的服务端默认页大小。
	}
	if requestArgs["recordIds"] != nil {
		shortPageLimit = 0 // 按 ID 读取不使用扫描分页规则。
	}

	effectivePageLimit := pageLimit
	if pageLimit == 0 {
		effectivePageLimit = paging.UnlimitedPageLimit
	}
	var scanTotal *int
	seenRecords := map[string]bool{}
	result := paging.FetchAll(ctx, func(ctx context.Context, cursor string) (paging.Page, error) {
		if cursor == "" {
			delete(requestArgs, "cursor")
		} else {
			requestArgs["cursor"] = cursor
		}
		toolResult, err := deps.Caller.CallTool(ctx, serverID, "query_records", requestArgs)
		if err != nil {
			return paging.Page{}, err
		}
		if toolResult == nil {
			return paging.Page{}, fmt.Errorf("query_records returned a nil result")
		}
		for _, content := range toolResult.Content {
			if content.Type == "text" && strings.TrimSpace(content.Text) != "" {
				// 手动续读缺少游标之前的行数。有总数时不能仅凭短页确认结束。
				page, err := parseRecordQueryPage(content.Text, shortPageLimit, fromStart || scanTotal == nil)
				if err != nil {
					return paging.Page{}, err
				}
				if shortPageLimit > 0 && page.TotalCount != nil {
					if scanTotal != nil && *scanTotal != *page.TotalCount {
						return paging.Page{StopReason: paging.StopInvalidPagination}, fmt.Errorf("query_records totalCount changed between pages")
					}
					scanTotal = page.TotalCount
				}
				for _, raw := range page.Records {
					// parseRecordQueryPage has already validated every object.
					record := raw.(map[string]any)
					rawID, present := record["recordId"]
					if !present {
						rawID = record["id"]
					}
					id := ""
					switch v := rawID.(type) {
					case string:
						id = v
					case json.Number:
						id = v.String()
					}
					if id == "" {
						return paging.Page{}, fmt.Errorf("record item is missing recordId")
					}
					if seenRecords[id] {
						return paging.Page{}, fmt.Errorf("record pagination repeated recordId; completeness cannot be established")
					}
					seenRecords[id] = true
				}
				// 从头扫描要求总数相等，续读时已读行数也不能超过全量总数。
				if page.Exhausted && scanTotal != nil && (len(seenRecords) > *scanTotal || (fromStart && len(seenRecords) < *scanTotal)) {
					page.Exhausted, page.StopReason = false, paging.StopMissingPagination
				}
				return page, nil
			}
		}
		return paging.Page{}, fmt.Errorf("query_records returned no non-empty text content")
	}, paging.Options{
		PageLimit:      effectivePageLimit,
		InterPageDelay: paging.DefaultInterPageDelay,
		InitialCursor:  initialCursor,
	})

	switch {
	case result.StopReason == paging.StopDeadline && result.Pages == 0:
		return PagingError(result, "aitable.query_records.all")
	case result.StopReason == paging.StopDeadline:
		// Publish the retained window while the command can still write it.
	case result.StopReason == paging.StopMissingPagination && result.RawCount > 0:
		// Older responses still provide data, even when they omit terminal evidence.
	case !result.Complete:
		return recordQueryIncompleteError(result, pageLimit)
	default:
		fmt.Fprintf(os.Stderr, "[pagination] complete: %d pages, %d fetched records\n", result.Pages, len(result.Records))
	}
	mergedData := map[string]any{
		"records":      result.Records,
		"fetchedCount": len(result.Records),
		"hasMore":      result.HasMore,
		"pages":        result.Pages,
	}
	AddPagingOutcome(mergedData, result)
	if result.LastCursor != "" {
		mergedData["nextCursor"] = result.LastCursor
	}
	if result.TotalCount != nil {
		mergedData["totalCount"] = *result.TotalCount
	}
	return deps.Out.PrintJSON(map[string]any{"data": mergedData})
}

func parseRecordQueryPage(text string, shortPageLimit int, allowShortPage bool) (paging.Page, error) {
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var response map[string]any
	if err := decoder.Decode(&response); err != nil {
		return paging.Page{}, fmt.Errorf("query_records returned invalid JSON: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return paging.Page{}, fmt.Errorf("query_records returned more than one JSON value")
		}
		return paging.Page{}, fmt.Errorf("query_records returned trailing invalid JSON: %w", err)
	}
	if response == nil {
		return paging.Page{}, fmt.Errorf("query_records returned null instead of an object")
	}
	// HTTP 200 仍可能携带业务错误；必须先分类，不能将错误信封当成空末页。
	if err := ClassifyMCPResponseText(text); err != nil {
		return paging.Page{}, err
	}
	if cursor := RecordQueryGuardCursor(response); cursor != "" {
		return paging.Page{}, NonResumableCursorResponseError(cursor, true)
	}

	payload := response
	if rawData, exists := response["data"]; exists {
		data, ok := rawData.(map[string]any)
		if !ok {
			return paging.Page{}, fmt.Errorf("query_records data must be an object, got %T", rawData)
		}
		payload = data
	}

	page := responsecheck.StringCursorPage(response)
	if page.StopReason == paging.StopMissingCursor || page.StopReason == paging.StopInvalidPagination {
		return page, fmt.Errorf("query_records returned invalid pagination: %s", page.StopReason)
	}
	var err error
	if shortPageLimit > 0 {
		err = WalkRecordQueryMetadata(response, func(meta map[string]any) error {
			count, err := parseOptionalNonNegativeInt(meta["totalCount"])
			if err != nil || count == nil {
				return err
			}
			if page.TotalCount != nil && *page.TotalCount != *count {
				return fmt.Errorf("conflicting values")
			}
			page.TotalCount = count
			return nil
		})
	} else {
		page.TotalCount, err = parseOptionalNonNegativeInt(payload["totalCount"])
	}
	if err != nil {
		return paging.Page{}, fmt.Errorf("query_records totalCount: %w", err)
	}
	if explicitEmptyRecordQueryPage(response) && page.NextCursor == "" {
		page.Records, page.Exhausted, page.StopReason = []any{}, true, ""
		return page, nil
	}
	rawRecords, exists := payload["records"]
	if !exists {
		if page.NextCursor != "" {
			return paging.Page{}, fmt.Errorf("query_records response is missing records")
		}
		return page, nil
	}
	records, ok := rawRecords.([]any)
	if !ok {
		return paging.Page{}, fmt.Errorf("query_records records must be an array, got %T", rawRecords)
	}
	for index, record := range records {
		if _, ok := record.(map[string]any); !ok {
			return paging.Page{}, fmt.Errorf("query_records records[%d] must be an object, got %T", index, record)
		}
	}

	page.Records = records
	if allowShortPage && page.StopReason == paging.StopMissingPagination && RecordQueryShortPage(response, shortPageLimit) {
		page.Exhausted, page.StopReason = true, ""
	}
	return page, nil
}

// WalkRecordQueryMetadata 与 StringCursorPage 使用相同的分页容器，避免遗漏前页总数。
// 不进入 records，用户字段中同名的 totalCount 不属于分页信息。
func WalkRecordQueryMetadata(data map[string]any, visit func(map[string]any) error) error {
	if err := visit(data); err != nil {
		return err
	}
	for _, key := range []string{"data", "result", "pagination", "page"} {
		if nested, ok := data[key].(map[string]any); ok {
			if err := WalkRecordQueryMetadata(nested, visit); err != nil {
				return err
			}
		}
	}
	return nil
}

// RecordQueryShortPage 仅在没有分页信号时识别 query_records 的成功末页。
// MCP 对不足 limit 的扫描页（含零命中）不签发游标，网关可能保留或省略 nextCursor:null。
// 只接受明确成功的这两种回包，满页或存在其他分页证据时仍走原校验。
func RecordQueryShortPage(response map[string]any, limit int) bool {
	data, _ := response["data"].(map[string]any)
	records, ok := data["records"].([]any)
	if !ok || len(records) >= limit || response["success"] != true || response["status"] != "success" {
		return false
	}
	for key, value := range data {
		if key == "records" || (key == "nextCursor" && value == nil) {
			continue
		}
		return false
	}
	for _, key := range []string{"records", "result", "page", "pagination", "totalCount"} {
		if _, present := response[key]; present {
			return false
		}
	}
	if raw := response["error"]; raw != nil {
		detail, ok := raw.(map[string]any)
		return ok && len(detail) == 0
	}
	return true
}

// explicitEmptyRecordQueryPage recognizes the service's reviewed zero-match
// wire shape. Missing records alone is not enough: only a successful envelope
// with an empty data object and no error is a terminal empty page.
func explicitEmptyRecordQueryPage(response map[string]any) bool {
	if response == nil || response["success"] != true || response["status"] != "success" {
		return false
	}
	payload, ok := response["data"].(map[string]any)
	if !ok || len(payload) != 0 {
		return false
	}
	if rawError, exists := response["error"]; exists && rawError != nil {
		errorObject, ok := rawError.(map[string]any)
		if !ok || len(errorObject) != 0 {
			return false
		}
	}
	return true
}

func parseOptionalNonNegativeInt(value any) (*int, error) {
	if value == nil {
		return nil, nil
	}
	var parsed int64
	switch typed := value.(type) {
	case json.Number:
		integer, err := typed.Int64()
		if err != nil {
			return nil, fmt.Errorf("must be an integer, got %q", typed)
		}
		parsed = integer
	case float64:
		if math.Trunc(typed) != typed {
			return nil, fmt.Errorf("must be an integer, got %v", typed)
		}
		parsed = int64(typed)
	case int:
		parsed = int64(typed)
	case int64:
		parsed = typed
	default:
		return nil, fmt.Errorf("must be a non-negative integer, got %T", value)
	}
	if parsed < 0 || int64(int(parsed)) != parsed {
		return nil, fmt.Errorf("must fit a non-negative int, got %d", parsed)
	}
	result := int(parsed)
	return &result, nil
}

func recordQueryIncompleteError(result paging.Result, pageLimit int) error {
	if recovery := recordQueryCursorError(result.Err); recovery != nil {
		// 只保留诊断计数，不提供旧记录和续传 cursor，防止调用方拼接不同查询版本。
		recovery.Details["page_limit"] = pageLimit
		recovery.Details["incomplete_result"] = map[string]any{
			"discardedCount": len(result.Records), "pages": result.Pages,
			"attempts": result.Attempts, "complete": false, "stopReason": result.StopReason,
		}
		return recovery
	}
	var raw apperrors.RawStderrError
	if errors.As(result.Err, &raw) {
		return result.Err
	}
	incomplete := map[string]any{
		"records":      result.Records,
		"fetchedCount": len(result.Records),
		"pages":        result.Pages,
		"attempts":     result.Attempts,
		"hasMore":      result.HasMore,
	}
	AddPagingOutcome(incomplete, result)
	if result.LastCursor != "" {
		incomplete["cursor"] = result.LastCursor
	}
	if result.TotalCount != nil {
		incomplete["totalCount"] = *result.TotalCount
	}

	details := map[string]any{"page_limit": pageLimit, "incomplete_result": incomplete}
	if result.Pages > 0 && result.StopReason == paging.StopFetchError {
		details["partialResult"] = map[string]any{"data": incomplete}
	}
	retryable := result.HasMore || result.StopReason == paging.StopFetchError
	hint := "preserve the incomplete result and only resume if a cursor is provided"
	if result.StopReason == paging.StopCursorCycle {
		retryable = false
		hint = "do not retry the same query; preserve the incomplete records and report the upstream cursor cycle"
	} else if result.StopReason == paging.StopPageLimit {
		hint = "rerun with --page-limit 0 to require a complete result, or resume from details.cursor"
	}
	message := fmt.Sprintf("record pagination incomplete after %d successful page(s) and %d fetched record(s)", result.Pages, len(result.Records))
	return NewIncompleteResultError(message, result.Err, retryable,
		apperrors.WithOperation("aitable.query_records.all"),
		apperrors.WithServerKey("aitable"),
		apperrors.WithOrigin("mcp"),
		apperrors.WithFailureStage("pagination"),
		apperrors.WithExecutionStarted(true),
		apperrors.WithReason("pagination_"+string(result.StopReason)),
		apperrors.WithHint(hint),
		apperrors.WithDetails(details),
	)
}

// ─── filters 格式校验 ──────────────────────────────────────────────────────
//
// validateFiltersStructure 校验 --filters 传入的 JSON 结构是否符合规范。
// 正确格式：{"operator":"and|or","operands":[{"operator":"eq","operands":["fieldId","value"]}]}
// 常见错误：传入 MCP 格式的数组 [{"fieldId":"xxx","operator":"is","value":["xxx"]}]
//
//	或缺少根节点的 and/or 包装直接传入比较操作符。
func validateFiltersStructure(parsed any, rawJSON string) error {
	if parsed == nil {
		return nil
	}

	filterMap, ok := parsed.(map[string]any)
	if !ok {
		// 根节点不是对象（可能是数组），给出明确提示
		return fmt.Errorf(`invalid --filters structure: root must be a JSON object with "operator":"and|or", got array or non-object.
  Correct format: {"operator":"and","operands":[{"operator":"eq","operands":["<fieldId>","<value>"]}]}
  Hint: wrap your conditions in {"operator":"and","operands":[...]}`)
	}

	op, hasOp := filterMap["operator"]
	if !hasOp {
		return fmt.Errorf(`invalid --filters structure: missing "operator" field at root level.
  Correct format: {"operator":"and","operands":[{"operator":"eq","operands":["<fieldId>","<value>"]}]}`)
	}

	opStr, isStr := op.(string)
	if !isStr {
		return fmt.Errorf(`invalid --filters structure: "operator" must be a string, got %T`, op)
	}

	opLower := strings.ToLower(opStr)
	if opLower != "and" && opLower != "or" {
		// 根节点 operator 不是 and/or，可能是直接传了比较操作符如 "eq"、"is" 等
		return fmt.Errorf(`invalid --filters structure: root "operator" must be "and" or "or", got %q.
  Correct format: {"operator":"and","operands":[{"operator":"%s","operands":["<fieldId>","<value>"]}]}
  Hint: wrap your condition in {"operator":"and","operands":[<your_condition>]}`, opStr, opStr)
	}

	operands, hasOperands := filterMap["operands"]
	if !hasOperands {
		return fmt.Errorf(`invalid --filters structure: missing "operands" array at root level.
  Correct format: {"operator":"and","operands":[{"operator":"eq","operands":["<fieldId>","<value>"]}]}`)
	}

	operandsArr, isArr := operands.([]any)
	if !isArr {
		return fmt.Errorf(`invalid --filters structure: "operands" must be an array, got %T`, operands)
	}

	// 校验每个子条件的 operator 是否为合法值
	for i, item := range operandsArr {
		cond, ok := item.(map[string]any)
		if !ok {
			return fmt.Errorf("invalid --filters operands[%d]: condition must be a JSON object", i)
		}
		childOp, has := cond["operator"]
		if !has {
			return fmt.Errorf(`invalid --filters operands[%d]: missing "operator"`, i)
		}
		childOpStr, isStr := childOp.(string)
		if !isStr {
			return fmt.Errorf(`invalid --filters operands[%d]: "operator" must be a string, got %T`, i, childOp)
		}
		if msg, bad := unsupportedFilterOperators[childOpStr]; bad {
			return fmt.Errorf("unsupported filter operator %q in operands[%d]: %s", childOpStr, i, msg)
		}
		if suggestion := suggestOperator(childOpStr); suggestion != "" {
			return fmt.Errorf(`invalid filter operator %q in operands[%d]. Did you mean %q?
  Supported operators: eq, ne, gt, lt, gte, lte, contain, exclusive, exist, un_exist, any_of, all_of, none_of, date_eq, before, after, not_before, not_after
  Hint: use "eq" for equals, "ne" for not-equals, "contain" for text contains;
        date fields use date_eq/before/after/not_before/not_after (NOT eq/gte/contain)`, childOpStr, i, suggestion)
		}
		if err := validateRecordQueryFilterValueShape(cond); err != nil {
			return fmt.Errorf("invalid --filters operands[%d]: %w", i, err)
		}
	}

	return nil
}

func validateRecordQueryFilterValueShape(condition map[string]any) error {
	operator, _ := condition["operator"].(string)
	if message, unsupported := unsupportedFilterOperators[operator]; unsupported {
		return fmt.Errorf("unsupported filter operator %q: %s", operator, message)
	}
	if !validFilterOperators[operator] {
		return fmt.Errorf("unsupported filter operator %q", operator)
	}
	rawOperands, hasOperands := condition["operands"]
	operands, operandsAreArray := rawOperands.([]any)
	if operator == "and" || operator == "or" {
		if !hasOperands || !operandsAreArray {
			return fmt.Errorf("logical operator %s requires an operands array", operator)
		}
		if len(operands) == 0 {
			return fmt.Errorf("logical operator %s requires at least one condition", operator)
		}
		for index, raw := range operands {
			child, ok := raw.(map[string]any)
			if !ok {
				return fmt.Errorf("logical operand %d must be a condition object", index)
			}
			if err := validateRecordQueryFilterValueShape(child); err != nil {
				return fmt.Errorf("logical operand %d: %w", index, err)
			}
		}
		return nil
	}
	switch operator {
	case "date_eq", "before", "after", "not_before", "not_after":
		var value any
		if len(operands) >= 2 {
			value = operands[1]
		} else if shorthand, ok := condition["value"]; ok {
			value = shorthand
		} else {
			return nil
		}
		switch value := value.(type) {
		case string:
			if strings.TrimSpace(value) != "" {
				return nil
			}
		default:
			if isJSONInteger(value) {
				return nil
			}
		}
		return fmt.Errorf("record query operator %s requires a date/RFC3339 string or Unix-millisecond JSON number; relative/exact objects belong to view update filter", operator)
	}
	return nil
}

// normalizeFilters 将 MCP 格式的子条件（fieldId/operator/value 对象）
// 自动转换为底层 API 需要的 operands 数组格式。
// 输入: {"operator":"and","operands":[{"fieldId":"X","operator":"eq","value":"Y"}]}
// 输出: {"operator":"and","operands":[{"operator":"eq","operands":["X","Y"]}]}
// 如果子条件已经是 operands 格式则不做转换。
func normalizeFilters(parsed any) any {
	if parsed == nil {
		return nil
	}
	filterMap, ok := parsed.(map[string]any)
	if !ok {
		return parsed
	}
	if fieldID, hasFieldID := filterMap["fieldId"]; hasFieldID {
		// MCP shorthand leaf: {fieldId,operator,value} becomes the persisted
		// view/record leaf shape before any strict structure validation runs.
		normalized := map[string]any{"operator": filterMap["operator"]}
		if value, hasValue := filterMap["value"]; hasValue {
			normalized["operands"] = []any{fieldID, value}
		} else {
			normalized["operands"] = []any{fieldID}
		}
		return normalized
	}

	operands, has := filterMap["operands"]
	if !has {
		return parsed
	}
	operandsArr, isArr := operands.([]any)
	if !isArr {
		return parsed
	}

	normalized := make([]any, 0, len(operandsArr))
	for _, item := range operandsArr {
		cond, ok := item.(map[string]any)
		if !ok {
			normalized = append(normalized, item)
			continue
		}
		normalized = append(normalized, normalizeFilters(cond))
	}

	return map[string]any{
		"operator": filterMap["operator"],
		"operands": normalized,
	}
}

type aitableStatsItem struct {
	FieldID   string `json:"fieldId"`
	StatsType string `json:"statsType"`
}

func aitableStatsValidationf(format string, args ...any) error {
	return apperrors.NewValidation(fmt.Sprintf(format, args...))
}

func parseAitableStatsItems(raw string, uniqueFields bool, maxItems int) ([]map[string]any, error) {
	var items []aitableStatsItem
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return nil, aitableStatsValidationf("--stats 必须是 JSON 数组: %v", err)
	}
	var strictItems []aitableStatsItem
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&strictItems); err != nil {
		return nil, aitableStatsValidationf("--stats 包含不支持的字段: %v", err)
	}
	items = strictItems
	if len(items) == 0 {
		return nil, aitableStatsValidationf("--stats 至少需要一个统计项")
	}
	if maxItems > 0 && len(items) > maxItems {
		return nil, aitableStatsValidationf("--stats 单次最多支持 %d 个统计项，got %d", maxItems, len(items))
	}

	seenFields := make(map[string]struct{}, len(items))
	out := make([]map[string]any, 0, len(items))
	for index, item := range items {
		item.FieldID = strings.TrimSpace(item.FieldID)
		item.StatsType = strings.TrimSpace(item.StatsType)
		if item.FieldID == "" || item.StatsType == "" {
			return nil, aitableStatsValidationf("--stats[%d] 的 fieldId 和 statsType 均不能为空", index)
		}
		if uniqueFields {
			if _, exists := seenFields[item.FieldID]; exists {
				return nil, aitableStatsValidationf("--stats 中 fieldId %q 重复；query_records_stats 要求同一字段的多个统计类型拆成多次调用", item.FieldID)
			}
			seenFields[item.FieldID] = struct{}{}
		}
		if item.StatsType != strings.ToUpper(item.StatsType) {
			return nil, aitableStatsValidationf("--stats[%d].statsType 必须使用大写枚举值，got %q", index, item.StatsType)
		}
		out = append(out, map[string]any{"fieldId": item.FieldID, "statsType": item.StatsType})
	}
	return out, nil
}

func parseAitableObjectFlag(name, raw string) (map[string]any, error) {
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	var value map[string]any
	if err := decoder.Decode(&value); err != nil {
		return nil, aitableStatsValidationf("--%s 必须是 JSON 对象: %v", name, err)
	}
	if value == nil {
		return nil, aitableStatsValidationf("--%s 必须是 JSON 对象，不能是 null", name)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return nil, aitableStatsValidationf("--%s 只能包含一个 JSON 对象", name)
		}
		return nil, aitableStatsValidationf("--%s 包含无效的尾随内容: %v", name, err)
	}
	return value, nil
}

func validateAitableStatsFilters(value map[string]any, rawJSON string) error {
	if err := validateFiltersStructure(value, rawJSON); err != nil {
		return aitableStatsValidationf("%v", err)
	}
	return nil
}

func validateAitableArrayDSL(name, raw string) error {
	var value []any
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		return aitableStatsValidationf("--%s 必须是 JSON 数组字符串: %v", name, err)
	}
	if len(value) == 0 {
		return aitableStatsValidationf("--%s 至少需要一个条目", name)
	}
	for index, item := range value {
		if _, ok := item.(map[string]any); !ok {
			return aitableStatsValidationf("--%s[%d] 必须是 JSON 对象，got %T", name, index, item)
		}
	}
	return nil
}

func validateAitableGroupedStatsSort(groupRaw, sortRaw string) error {
	if strings.TrimSpace(sortRaw) == "" {
		return nil
	}
	if strings.TrimSpace(groupRaw) == "" {
		return aitableStatsValidationf("--sort 仅能用于分组统计；请同时传入 --group")
	}

	parseFieldIDs := func(name, raw string) ([]string, error) {
		var items []map[string]any
		if err := json.Unmarshal([]byte(raw), &items); err != nil {
			return nil, aitableStatsValidationf("--%s 必须是 JSON 对象数组: %v", name, err)
		}
		fieldIDs := make([]string, 0, len(items))
		for index, item := range items {
			fieldID, ok := item["fieldId"].(string)
			fieldID = strings.TrimSpace(fieldID)
			if !ok || fieldID == "" {
				return nil, aitableStatsValidationf("--%s[%d].fieldId 必须是非空字符串", name, index)
			}
			fieldIDs = append(fieldIDs, fieldID)
		}
		return fieldIDs, nil
	}

	groupFieldIDs, err := parseFieldIDs("group", groupRaw)
	if err != nil {
		return err
	}
	sortFieldIDs, err := parseFieldIDs("sort", sortRaw)
	if err != nil {
		return err
	}
	groupSet := make(map[string]struct{}, len(groupFieldIDs))
	for _, fieldID := range groupFieldIDs {
		groupSet[fieldID] = struct{}{}
	}
	for _, fieldID := range sortFieldIDs {
		if _, exists := groupSet[fieldID]; !exists {
			return aitableStatsValidationf("--sort 字段 %q 必须同时出现在 --group 中", fieldID)
		}
	}
	return nil
}

// normalizeViewConfigFilter 将 view config 中的 filter 字段规范化为服务端要求的数组格式。
// 服务端 POJO 要求 config.filter 为 []FilterRule（JSON array）。
// 兼容输入格式：
//   - 传入单个叶子对象 {"operator":"eq","operands":[...]} → 自动 wrap 为 [对象]
//   - 叶子条件使用 MCP 简写格式 {fieldId,operator,value} → 自动 normalize 为 operands 格式
//   - and/or 逻辑组不属于通用 view config 校验契约；专用 view update filter 入口单独处理
func normalizeViewConfigFilter(filterVal any) any {
	switch v := filterVal.(type) {
	case []any:
		// 已经是数组格式，对每个元素做子条件 normalize
		for i, item := range v {
			v[i] = normalizeFilters(item)
		}
		return v
	case map[string]any:
		// 对象格式，先 normalize 子条件，再 wrap 为数组
		normalized := normalizeFilters(v)
		return []any{normalized}
	default:
		return filterVal
	}
}

// ensureArray 确保值为 JSON array 格式，如果是对象则 wrap 为 [对象]。
func ensureArray(val any) any {
	switch v := val.(type) {
	case []any:
		return v
	case map[string]any:
		return []any{v}
	default:
		return val
	}
}

// knownViewConfigKeys 是 update_view.config 接受的全部 key。
// 与服务端 UpdateViewConfigInput.java 1:1 对齐，更新时请同步。
var knownViewConfigKeys = map[string]bool{
	"visibleFieldIds": true,
	"filter":          true,
	"sort":            true,
	"group":           true,
	"fieldWidths":     true,
	"aggregate":       true,
	"kanbanCard":      true,
	"ganttTimebar":    true,
	"galleryCard":     true,
}

// viewConfigKeyToAttrSubcmd 列出"看似 view config 字段、但服务端走独立工具"的 key
// 映射到正确的 dws CLI 子命令路径，便于在 normalizeViewConfigBlock 给精准引导。
// 当用户错把这类 key 塞进 --config 时，CLI 立即提示替代命令而非让 server 静默忽略。
var viewConfigKeyToAttrSubcmd = map[string]string{
	"flags":              "dws aitable view lock --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID [--off]（设置/解除锁定）",
	"frozenColCount":     "dws aitable view update frozen-cols --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --count N",
	"cellHeight":         "dws aitable view update row-height --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --cell-height N",
	"rowHeightLevel":     "dws aitable view update row-height --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --cell-height N（请用像素值，不是 level）",
	"conditionalFormats": "dws aitable view update fill-color-rule --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --json '[...]'",
}

// normalizeViewConfigBlock 校验 config map 中的 key 合法性并对 filter/sort/group
// 做服务端要求的数组格式自动修正。本函数原地修改 cfgMap，并在遇到非法格式时返回 error。
// 同时把 "可能不被支持" 的 unknown key 提示打到 stderr（不阻断）。
func normalizeViewConfigBlock(cfgMap map[string]any) error {
	var unknownKeys []string
	var routedKeys []string // unknownKeys 中"应使用独立子命令"的子集
	for k := range cfgMap {
		if !knownViewConfigKeys[k] {
			unknownKeys = append(unknownKeys, k)
			if _, ok := viewConfigKeyToAttrSubcmd[k]; ok {
				routedKeys = append(routedKeys, k)
			}
		}
	}
	if len(routedKeys) > 0 {
		fmt.Fprintf(os.Stderr, "⚠️  以下 key 不能通过 view update --config 修改（服务端走独立工具），请改用对应子命令：\n")
		for _, k := range routedKeys {
			fmt.Fprintf(os.Stderr, "   - %s → %s\n", k, viewConfigKeyToAttrSubcmd[k])
		}
	}
	// 仍保留泛化 warning，覆盖既不在白名单也不在 routed 表里的真·未知 key
	var trulyUnknown []string
	for _, k := range unknownKeys {
		if _, routed := viewConfigKeyToAttrSubcmd[k]; !routed {
			trulyUnknown = append(trulyUnknown, k)
		}
	}
	if len(trulyUnknown) > 0 {
		fmt.Fprintf(os.Stderr, "⚠️  warning: config 中包含可能不被支持的 key: %v，服务端可能会静默忽略这些配置\n", trulyUnknown)
		fmt.Fprintf(os.Stderr, "   当前 view config 支持的 key: visibleFieldIds, filter, sort, group, fieldWidths(仅Grid视图), aggregate(仅Grid视图), kanbanCard(仅Kanban视图), ganttTimebar(仅Gantt视图), galleryCard(仅Gallery视图)\n")
	}
	if filterVal, hasFilter := cfgMap["filter"]; hasFilter && filterVal != nil {
		switch filterVal.(type) {
		case []any, map[string]any:
			normalized := normalizeViewConfigFilter(filterVal)
			// The guarded input types are exactly the two cases normalized to an
			// array; keeping an unreachable fallback here only obscures that
			// invariant and makes the protocol branch impossible to exercise.
			filters := normalized.([]any)
			if err := validateViewConfigFilter(filters); err != nil {
				return err
			}
			cfgMap["filter"] = filters
		default:
			return apperrors.NewValidation(fmt.Sprintf("invalid config.filter: must be a JSON array or object, got %T\n"+
				"  hint: view config filter 格式为叶子条件数组: [{\"operator\":\"eq\",\"operands\":[\"fieldId\",\"value\"]}]\n"+
				"  注意: 与 record query --filters（对象格式）不同，view config filter 外层必须是数组", filterVal),
				apperrors.WithReason("invalid_view_filter"), apperrors.WithRetryable(false))
		}
	}
	if sortVal, hasSort := cfgMap["sort"]; hasSort && sortVal != nil {
		switch sortVal.(type) {
		case []any, map[string]any:
			cfgMap["sort"] = ensureArray(sortVal)
		default:
			return fmt.Errorf("invalid config.sort: must be a JSON array, got %T\n"+
				"  hint: sort 格式: [{\"fieldId\":\"fldXXX\",\"direction\":\"asc|desc\"}]", sortVal)
		}
	}
	if groupVal, hasGroup := cfgMap["group"]; hasGroup && groupVal != nil {
		switch groupVal.(type) {
		case []any, map[string]any:
			cfgMap["group"] = ensureArray(groupVal)
		default:
			return fmt.Errorf("invalid config.group: must be a JSON array, got %T\n"+
				"  hint: group 格式: [{\"fieldId\":\"fldXXX\",\"direction\":\"asc|desc\"}]", groupVal)
		}
	}
	return nil
}

// validateViewConfigFilter 只负责 config.filter 的外层类型与通用结构。
func validateViewConfigFilter(filterVal any) error {
	filters, ok := filterVal.([]any)
	if !ok {
		return apperrors.NewValidation("invalid config.filter: view filter 必须是 JSON 数组",
			apperrors.WithReason("invalid_view_filter"), apperrors.WithRetryable(false))
	}
	if err := validateAitableViewFilter(filters, nil); err != nil {
		return apperrors.NewValidation("invalid config.filter: "+err.Error(),
			apperrors.WithReason("invalid_view_filter"), apperrors.WithRetryable(false))
	}
	return nil
}

// normalizeAndValidateViewConfig 在 create/update --config 写入前补齐与
// view update filter 相同的字段类型校验和实体名称解析。
func normalizeAndValidateViewConfig(ctx context.Context, baseID, tableID string, cfgMap map[string]any) error {
	if err := normalizeViewConfigBlock(cfgMap); err != nil {
		return err
	}
	filterValue, hasFilter := cfgMap["filter"]
	if !hasFilter || filterValue == nil {
		return nil
	}
	filter := filterValue.([]any)
	if len(filter) == 0 {
		return nil
	}
	fieldTypes, err := loadAitableFieldTypes(ctx, baseID, tableID)
	if err != nil {
		return err
	}
	if err := validateAitableViewFilter(filter, fieldTypes); err != nil {
		return apperrors.NewValidation("invalid config.filter: "+err.Error(),
			apperrors.WithReason("invalid_view_filter"), apperrors.WithRetryable(false))
	}
	normalized, _, err := normalizeAitableViewFilterEntities(
		filter, fieldTypes, nativeAitableEntityReader{ctx: ctx})
	if err != nil {
		return err
	}
	cfgMap["filter"] = normalized
	return nil
}

// normalizeAitableViewUpdateFilter 只服务于 view update filter 专用入口。
// 它保留服务端需要的根 AND/OR 结构，同时返回叶子数组供原有校验逻辑使用。
func normalizeAitableViewUpdateFilter(filterVal any) (filter []any, leaves []any, err error) {
	normalized := normalizeViewConfigFilter(filterVal)
	filter, ok := normalized.([]any)
	if !ok {
		return nil, nil, apperrors.NewValidation("invalid config.filter: view filter 必须是 JSON 数组或对象",
			apperrors.WithReason("invalid_view_filter"), apperrors.WithRetryable(false))
	}

	leaves = filter
	for index, raw := range filter {
		condition, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		operator, _ := condition["operator"].(string)
		operator = strings.TrimSpace(operator)
		if operator != "and" && operator != "or" {
			continue
		}
		if len(filter) != 1 || index != 0 {
			return nil, nil, apperrors.NewValidation(fmt.Sprintf("invalid config.filter: %s 逻辑根节点必须是 filter 数组中的唯一元素", operator),
				apperrors.WithReason("invalid_view_filter"), apperrors.WithRetryable(false))
		}
		operands, ok := condition["operands"].([]any)
		if !ok {
			return nil, nil, apperrors.NewValidation("invalid config.filter[0].operands: 必须是叶子条件数组",
				apperrors.WithReason("invalid_view_filter"), apperrors.WithRetryable(false))
		}
		for operandIndex, operand := range operands {
			leaf, ok := operand.(map[string]any)
			if !ok {
				return nil, nil, apperrors.NewValidation(fmt.Sprintf("invalid config.filter[0].operands[%d]: 必须是叶子条件对象", operandIndex),
					apperrors.WithReason("invalid_view_filter"), apperrors.WithRetryable(false))
			}
			childOperator, _ := leaf["operator"].(string)
			childOperator = strings.TrimSpace(childOperator)
			if childOperator == "and" || childOperator == "or" {
				return nil, nil, apperrors.NewValidation(fmt.Sprintf("invalid config.filter[0].operands[%d]: 不支持嵌套逻辑组 %q；当前只支持一层统一 AND 或 OR", operandIndex, childOperator),
					apperrors.WithReason("invalid_view_filter"), apperrors.WithRetryable(false))
			}
		}
		condition["operator"] = operator
		leaves = operands
		break
	}
	if err := validateViewConfigFilter(leaves); err != nil {
		return nil, nil, err
	}
	return filter, leaves, nil
}

// validFilterOperators 是 MCP 支持的合法过滤操作符集合
var validFilterOperators = map[string]bool{
	"eq": true, "ne": true, "gt": true, "lt": true, "gte": true, "lte": true,
	"contain": true, "exclusive": true, "exist": true, "un_exist": true,
	"any_of": true, "all_of": true, "none_of": true,
	"date_eq": true, "before": true, "after": true, "not_before": true, "not_after": true,
	"and": true, "or": true, // 仅允许作为唯一顶层逻辑组，子条件不能继续嵌套
}

// unsupportedFilterOperators 列出产品层面未实现、会静默返回 0 条记录的操作符，
// 直接给出明确替代方案而非泛化的拼写建议（避免被 suggestOperator 误判为拼写错误）。
//
// 二者均经集成测试验证：后端对 date 字段静默返回 0 条，前端筛选 UI 也无对应选项。
//   - date_between：区间过滤 → 用 not_before + not_after 组合表达范围
//   - from_now：相对天数过滤 → 自行计算日期后用 not_before/not_after
var unsupportedFilterOperators = map[string]string{
	"date_between": `date 字段不支持区间(between)过滤。请用 not_before + not_after 两个条件组合表达范围，例如：` +
		`{"operator":"and","operands":[{"operator":"not_before","operands":["fldXXX","2026-05-01"]},{"operator":"not_after","operands":["fldXXX","2026-05-31"]}]}`,
	"from_now": `date 字段不支持 from_now(相对天数)过滤。请自行计算目标日期后改用 not_before / not_after，` +
		`例如"未来7天内"= not_before(今天) + not_after(今天+7)。`,
}

// operatorAliases 常见错误拼写到正确操作符的映射
var operatorAliases = map[string]string{
	"equal": "eq", "equals": "eq", "is": "eq", "==": "eq",
	"neq": "ne", "not_eq": "ne", "not_equal": "ne", "not_equals": "ne", "is_not": "ne", "!=": "ne",
	"like": "contain", "contains": "contain", "include": "contain",
	"greater_than": "gt", "less_than": "lt",
	"greater_than_or_equal": "gte", "less_than_or_equal": "lte",
}

// suggestOperator 检查操作符是否合法，如果不合法则返回建议值，合法返回空字符串
func suggestOperator(op string) string {
	if validFilterOperators[op] {
		return ""
	}
	if suggestion, ok := operatorAliases[op]; ok {
		return suggestion
	}
	// 未知操作符，建议 eq
	return "eq"
}

// ─── aitable 专用重试 wrapper ──────────────────────────────────────────────
//
// 仅影响 aitable 产品线，不影响其他钉钉业务（calendar/contact/chat 等）。
// 只读 MCP 工具在网络瞬断、服务端 5xx 或 retryable:true 时可以自动
// 指数退避重试。写工具禁止在该层自动重放：超时可能只是响应丢失，
// 服务端副作用可能已经发生，必须由上层按真实 ID/唯一键读回后再决定。

const aitableMaxRetries = 3

// callAitableToolContext 保留命令上下文中的委托身份和取消信号。
// 只有显式列入只读白名单的工具才会自动重试。
func callAitableToolContext(ctx context.Context, toolName string, args map[string]any) error {
	if ctx == nil {
		ctx = context.Background()
	}
	call := callMCPToolContext
	switch toolName {
	case "get_base", "get_tables", "get_fields":
		call = renderAitableCatalogRead
	}
	if !isAitableReadRetryTool(toolName) {
		return call(ctx, toolName, args)
	}
	_, err := callAitableReadWithRetry(ctx, toolName, func(callCtx context.Context) (struct{}, error) {
		return struct{}{}, call(callCtx, toolName, args)
	})
	return err
}

// callAitableUnifiedDataContext executes an AI Table tool through the same
// retry policy as the legacy output path, then unwraps the MCP envelope's data.
// Unified callers declare concrete result schemas, so a missing data member is
// an invalid upstream response rather than an acknowledgement-only success.
func callAitableUnifiedDataContext(ctx context.Context, toolName string, args map[string]any) (any, error) {
	return callAitableUnifiedDataOnServerContext(ctx, "aitable", toolName, args)
}

func callAitableUnifiedDataOnServerContext(ctx context.Context, serverID, toolName string, args map[string]any) (any, error) {
	call := func(callCtx context.Context) (any, error) {
		return CallMCPToolDataOnServer(callCtx, serverID, toolName, args)
	}
	var (
		raw any
		err error
	)
	if isAitableReadRetryTool(toolName) {
		raw, err = callAitableReadWithRetry(ctx, toolName, call)
	} else {
		raw, err = call(ctx)
	}
	if err != nil {
		return nil, err
	}
	envelope, ok := raw.(map[string]any)
	if !ok || envelope == nil {
		return nil, apperrors.NewInternal(fmt.Sprintf("%s/%s 返回值不是 JSON 对象", serverID, toolName))
	}
	data, ok := envelope["data"]
	if !ok || data == nil {
		return nil, apperrors.NewInternal(fmt.Sprintf("%s/%s 返回值缺少非空 data", serverID, toolName))
	}
	return data, nil
}

func aitableUnifiedDryRunResult(toolName string, args map[string]any) (output.CommandResult, bool) {
	if deps == nil || deps.Caller == nil || !deps.Caller.DryRun() {
		return nil, false
	}
	return output.Success(map[string]any{
		"tool": toolName, "arguments": args, "executed": false,
	}, output.WithDryRun()), true
}

var aitableUnifiedDryRunDataSchema = json.RawMessage(`{
  "type":"object","description":"未执行远端调用的 dry-run 请求预览",
  "properties":{
    "tool":{"type":"string","description":"原计划调用的 MCP Tool 名称"},
    "arguments":{"type":"object","description":"原计划发送的参数","additionalProperties":true},
    "executed":{"type":"boolean","description":"远端调用是否已经执行；dry-run 中恒为 false","const":false}
  },
  "required":["tool","arguments","executed"],"additionalProperties":false
}`)

// aitableResultSchemaWithDryRun publishes the generic request preview as an
// explicit alternative to the leaf's executed business result. This keeps the
// final unified envelope valid against the same Result Schema in both modes.
func aitableResultSchemaWithDryRun(description string, businessSchema json.RawMessage) json.RawMessage {
	descriptionJSON, _ := json.Marshal(description)
	return json.RawMessage(`{"description":` + string(descriptionJSON) + `,"oneOf":[` +
		string(businessSchema) + `,` + string(aitableUnifiedDryRunDataSchema) + `]}`)
}

func aitableJSONInteger(value any) bool {
	switch typed := value.(type) {
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return true
	case float64:
		return !math.IsNaN(typed) && !math.IsInf(typed, 0) && math.Trunc(typed) == typed
	case json.Number:
		_, err := typed.Int64()
		return err == nil
	default:
		return false
	}
}

func callAitableRecordIDsResult(cmd *cobra.Command, args map[string]any) (output.CommandResult, error) {
	if result, ok := aitableUnifiedDryRunResult("query_record_ids", args); ok {
		return result, nil
	}
	data, err := callAitableUnifiedDataContext(cmd.Context(), "query_record_ids", args)
	if err != nil {
		return nil, err
	}
	payload, meta, err := normalizeAitableRecordIDsResult(data, args)
	if err != nil {
		return nil, err
	}
	return output.Success(payload, output.WithMeta(meta)), nil
}

func normalizeAitableRecordIDsResult(data any, args map[string]any) (map[string]any, *output.Meta, error) {
	page, ok := data.(map[string]any)
	if !ok || page == nil {
		return nil, nil, apperrors.NewInternal(fmt.Sprintf("aitable/query_record_ids 的 data 不是 JSON 对象，而是 %T", data))
	}
	recordIDs, ok := page["recordIds"].([]any)
	if !ok {
		return nil, nil, apperrors.NewInternal("aitable/query_record_ids 的 data.recordIds 不是数组")
	}
	for index, value := range recordIDs {
		recordID, ok := value.(string)
		if !ok || strings.TrimSpace(recordID) == "" {
			return nil, nil, apperrors.NewInternal(fmt.Sprintf("aitable/query_record_ids 的 data.recordIds[%d] 不是非空字符串", index))
		}
	}
	nextCursor := ""
	if raw, exists := page["nextCursor"]; exists && raw != nil {
		var valid bool
		nextCursor, valid = raw.(string)
		if !valid {
			return nil, nil, apperrors.NewInternal("aitable/query_record_ids 的 data.nextCursor 不是字符串或 null")
		}
	}
	nextCursor = strings.TrimSpace(nextCursor)
	if current, _ := args["cursor"].(string); nextCursor != "" && strings.TrimSpace(current) == nextCursor {
		return nil, nil, apperrors.NewInternal("aitable/query_record_ids 返回了未前进的 nextCursor")
	}
	// nextCursor 在上面已校验为字符串；空值表示终页，非空值表示仍有后续页，
	// 因而可以直接构造同一份已验证状态，不保留不可达的错误分支。
	pagination := &output.Pagination{EndpointExhausted: nextCursor == "", NextToken: nextCursor}
	pagination.Pages = 1
	pagination.Items = len(recordIDs)
	payload := make(map[string]any, len(page)-1)
	for key, value := range page {
		if key != "nextCursor" {
			payload[key] = value
		}
	}
	return payload, &output.Meta{Count: output.NewCount(len(recordIDs)), Pagination: pagination}, nil
}

// callAitableCompatibleReadToolContext falls back only when the preferred
// read-only tool name is absent. Other failures are returned unchanged.
func callAitableCompatibleReadToolContext(ctx context.Context, preferred, legacy string, args map[string]any) error {
	err := callAitableToolContext(ctx, preferred, args)
	if !apperrors.IsMCPToolNotFound(err) {
		return err
	}
	return callAitableToolContext(ctx, legacy, args)
}

// callAitableReadToolTextContext applies the same reviewed retry policy as
// callAitableToolContext while preserving the read response for a composite
// command's validation step. The read channel also remains safe under dry-run.
func callAitableReadToolTextContext(ctx context.Context, toolName string, args map[string]any) (string, error) {
	return callAitableReadWithRetry(ctx, toolName, func(callCtx context.Context) (string, error) {
		return CallMCPReadToolTextOnServerContext(callCtx, "aitable", toolName, args)
	})
}

func callAitableReadWithRetry[T any](ctx context.Context, toolName string, call func(context.Context) (T, error)) (T, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var zero T
	var lastErr error
	for attempt := 0; attempt <= aitableMaxRetries; attempt++ {
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		if attempt > 0 {
			backoff := time.Duration(1<<(attempt-1)) * time.Second
			// JSON errors are written to stderr, so keep retry progress out of that stream.
			if caller := GetCaller(); caller == nil || !strings.EqualFold(strings.TrimSpace(caller.Format()), "json") {
				fmt.Fprintf(os.Stderr, "[aitable retry %d/%d] %s after %v...\n", attempt, aitableMaxRetries, toolName, backoff)
			}
			select {
			case <-ctx.Done():
				return zero, ctx.Err()
			case <-helperAfter(backoff):
			}
		}

		value, err := call(ctx)
		if toolName == "query_records" {
			err = RecordQueryRecoveryError(err)
		}
		if err == nil {
			return value, nil
		}
		if !isAitableRetryableError(err) {
			return zero, err
		}
		lastErr = err
	}
	return zero, lastErr
}

// callAitableHelperToolContext 向辅助服务及其重试传递同一调用上下文。
// 写操作不重试；读操作沿用主服务的只读白名单。
func callAitableHelperToolContext(ctx context.Context, toolName string, args map[string]any) error {
	server := "aitable-helper"
	if !isAitableReadRetryTool(toolName) {
		return CallMCPToolOnServerContext(ctx, server, toolName, args)
	}
	_, err := callAitableReadWithRetry(ctx, toolName, func(callCtx context.Context) (struct{}, error) {
		return struct{}{}, CallMCPToolOnServerContext(callCtx, server, toolName, args)
	})
	return err
}

func callAitableHelperResult(cmd *cobra.Command, toolName string, args map[string]any) (output.CommandResult, error) {
	if result, ok := aitableUnifiedDryRunResult(toolName, args); ok {
		return result, nil
	}
	call := func(ctx context.Context) (any, error) {
		return CallMCPToolDataOnServer(ctx, "aitable-helper", toolName, args)
	}
	var raw any
	var err error
	if isAitableReadRetryTool(toolName) {
		raw, err = callAitableReadWithRetry(cmd.Context(), toolName, call)
	} else {
		raw, err = call(cmd.Context())
	}
	if err != nil {
		return nil, err
	}
	envelope, _ := raw.(map[string]any)
	if toolName == "update_share_form" {
		return AitableFormShareUpdateResult(envelope, args), nil
	}
	return AitableFormShareGetResult(envelope)
}

// 显式白名单避免以名称前缀推断工具副作用，新增工具在审阅前默认不重试。
var aitableReadRetryTools = map[string]struct{}{
	"get_base":                      {},
	"get_base_primary_doc_id":       {},
	"get_cell_doc":                  {},
	"get_chart":                     {},
	"get_chart_share":               {},
	"get_dashboard":                 {},
	"get_dashboard_config_example":  {},
	"get_dashboard_share":           {},
	"get_dashboard_widgets_example": {},
	"get_fields":                    {},
	"get_hidden_fields_of_view":     {},
	"get_tables":                    {},
	"get_views":                     {},
	"get_workflow_dsl_docs":         {},
	"edit_workflow_example":         {},
	"get_cell_height_of_view":       {},
	"get_frozen_columns_of_view":    {},
	"get_record_share_url":          {},
	"get_role":                      {},
	"get_share_form_config":         {},
	"get_view_lock_status":          {},
	"get_workflow":                  {},
	"list_bases":                    {},
	"list_comments":                 {},
	"list_form_fields":              {},
	"list_form_views":               {},
	"list_my_form_submissions":      {},
	"list_roles":                    {},
	"list_workflows":                {},
	"query_empty_records":           {},
	"query_record_history":          {},
	"query_record_ids":              {},
	"query_records":                 {},
	"query_records_stats":           {},
	"query_user_roles":              {},
	"query_stats":                   {},
	"search_bases":                  {},
	"search_templates":              {},
}

func isAitableReadRetryTool(toolName string) bool {
	_, ok := aitableReadRetryTools[toolName]
	return ok
}

// ─── view 子命令公共 helper ──────────────────────────────────────────

// getViewRaw 调用 get_views 服务端 filter 单个 viewId，返回原始视图 map 与 viewType。
// 当响应中没有目标视图、解析失败、或服务端报错时，返回带 CLIError 的错误。
// 该函数是 view get/update <attr> 子命令共用的 preflight。
func getViewRaw(ctx context.Context, baseID, tableID, viewID string) (view map[string]any, viewType string, err error) {
	args := map[string]any{
		"baseId":  baseID,
		"tableId": tableID,
		"viewIds": []string{viewID},
	}
	raw, err := callMCPToolReturnText(ctx, "get_views", args)
	if err != nil {
		return nil, "", err
	}
	var parsed map[string]any
	if e := json.Unmarshal([]byte(raw), &parsed); e != nil {
		return nil, "", &CLIError{
			Code:    CodeMCPToolError,
			Message: fmt.Sprintf("get_views response is not valid JSON: %v", e),
		}
	}
	data, _ := parsed["data"].(map[string]any)
	views, _ := data["views"].([]any)
	if len(views) == 0 {
		return nil, "", &CLIError{
			Code:       CodeMCPToolError,
			Message:    fmt.Sprintf("view %s not found in table %s", viewID, tableID),
			Suggestion: "用 dws aitable view get --table-id <tableId> 查看可用 viewId 列表",
		}
	}
	view, _ = views[0].(map[string]any)
	if view == nil {
		return nil, "", &CLIError{
			Code:    CodeMCPToolError,
			Message: "get_views[0] is not a JSON object",
		}
	}
	vt, _ := view["viewType"].(string)
	return view, vt, nil
}

// requireViewType 校验实际 viewType 是否在白名单 expected 中，不在则返回带建议的 CLIError。
func requireViewType(actual, attr string, expected []string) error {
	for _, e := range expected {
		if actual == e {
			return nil
		}
	}
	return &CLIError{
		Code: CodeMCPToolError,
		Message: fmt.Sprintf("view type %q does not support attribute %q (only %v)",
			actual, attr, expected),
		Suggestion: fmt.Sprintf("请选择一个 %v 类型的视图 viewId 后重试，或用 view get 查看完整视图配置", expected),
	}
}

// AnnotateViewUpdateError 仅在服务端返回 INVALID_UPDATE_VIEW_REQUEST（视图类型与所传配置块
// 不匹配）时，补充与本地 requireViewType 一致口径的排错建议，避免出现两套说法；其余错误原样
// 返回，不重试、不改控制流。
func AnnotateViewUpdateError(err error) error {
	if err == nil {
		return nil
	}
	if aitableServerDiag(err).ServerErrorCode != "INVALID_UPDATE_VIEW_REQUEST" {
		return err
	}
	return &CLIError{
		Code:       CodeMCPToolError,
		Message:    err.Error(),
		ServerCode: "INVALID_UPDATE_VIEW_REQUEST",
		Suggestion: "视图类型与所传配置块不匹配（kanbanCard / ganttTimebar / galleryCard 仅适用于对应视图类型）；请用 view get 查看完整视图配置，改用与该视图类型匹配的配置块后重试",
	}
}

// dispatchCardKey 把 "card" 子命令分发到 kanbanCard / galleryCard 服务端字段名。
// 仅 Kanban、Gallery 两类视图支持 card；其他视图返回 CLIError。
func dispatchCardKey(viewType string) (string, error) {
	switch viewType {
	case "Kanban":
		return "kanbanCard", nil
	case "Gallery":
		return "galleryCard", nil
	default:
		return "", requireViewType(viewType, "card", []string{"Kanban", "Gallery"})
	}
}

// walkViewPath 按 dotted path（如 "custom.widthMap"）从 view map 中投影子字段；
// 中途遇到非 map 或不存在返回 nil。
func walkViewPath(view map[string]any, path string) any {
	if path == "" {
		return nil
	}
	var cur any = view
	for _, seg := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[seg]
	}
	return cur
}

// printViewSubBlock 把已经从 view get 响应里投影出的子块包成标准 envelope
// {status, data, error} 输出，与 callAitableTool 的响应形态一致；测试 / agent /
// jq 都按 .data 取值。子块为 nil 时输出 data:{}。
func printViewSubBlock(block any) error {
	if block == nil {
		block = map[string]any{}
	}
	envelope := map[string]any{
		"status": "success",
		"data":   block,
		"error":  map[string]any{},
	}
	return deps.Out.PrintJSON(envelope)
}

// findFormViewByID 从 list_form_views 响应里递归定位 viewId 匹配的表单对象。
// 服务端的 viewIds 过滤参数当前不生效（返回全表所有表单），故 form get 在客户端
// 侧按 viewId 精确筛出单条，避免退化成等价 form list。
func findFormViewByID(node any, viewID string) (map[string]any, bool) {
	switch v := node.(type) {
	case map[string]any:
		if id, _ := v["viewId"].(string); id == viewID {
			return v, true
		}
		for _, val := range v {
			if found, ok := findFormViewByID(val, viewID); ok {
				return found, true
			}
		}
	case []any:
		for _, el := range v {
			if found, ok := findFormViewByID(el, viewID); ok {
				return found, true
			}
		}
	}
	return nil, false
}

// collectStringFlag 把 cmd 上 flagName 的字符串值（若非空）以 jsonKey 写入 out map。
func collectStringFlag(cmd *cobra.Command, flagName, jsonKey string, out map[string]any) {
	if v, _ := cmd.Flags().GetString(flagName); v != "" {
		out[jsonKey] = v
	}
}

// collectBoolFlag 在 flag 被显式设置时（cmd.Flags().Changed），把 bool 值以 jsonKey 写入 out。
// 区别于 GetBool 一定写入默认 false。
func collectBoolFlag(cmd *cobra.Command, flagName, jsonKey string, out map[string]any) {
	if !cmd.Flags().Changed(flagName) {
		return
	}
	v, _ := cmd.Flags().GetBool(flagName)
	out[jsonKey] = v
}

// mergeUpdateBlock 把 --json 解析的 baseObj 与 typed flag 收集的 typedFields 合并。
// typedFields 优先（覆盖 baseObj 同 key），冲突时在 stderr 给出提示便于用户排查。
// 当 jsonStr 为空时仅返回 typedFields；当 typedFields 为空时仅返回 jsonStr 解析结果。
func mergeUpdateBlock(jsonStr string, typedFields map[string]any) (map[string]any, error) {
	out := map[string]any{}
	if jsonStr != "" {
		m, err := parseAitableJSONObjectFlag("json", jsonStr, false)
		if err != nil {
			return nil, err
		}
		for k, v := range m {
			out[k] = v
		}
	}
	for k, v := range typedFields {
		if _, exists := out[k]; exists {
			fmt.Fprintf(os.Stderr, "⚠️  --json 与 typed flag 同时设置了 %q，使用 typed flag 的值\n", k)
		}
		out[k] = v
	}
	return out, nil
}

// callUpdateViewWithBlock 组装 update_view 的 toolArgs 并调用。
// blockKey 为 config 子块的服务端 key（如 "kanbanCard"）；当 blockKey == ""
// 时直接把 extra 合并到 toolArgs 顶层（供 name 子命令传 newViewName 用）。
func callUpdateViewWithBlock(ctx context.Context, baseID, tableID, viewID, blockKey string, blockValue any, extra map[string]any) error {
	toolArgs := map[string]any{
		"baseId":  baseID,
		"tableId": tableID,
		"viewId":  viewID,
	}
	if blockKey != "" {
		toolArgs["config"] = map[string]any{blockKey: blockValue}
	}
	for k, v := range extra {
		toolArgs[k] = v
	}
	return callAitableToolContext(ctx, "update_view", toolArgs)
}

// isAitableRetryableError 判断 aitable MCP 调用错误是否值得重试。
// 仅对网络类错误重试，业务错误（参数/权限/资源不存在）不重试。
func isAitableRetryableError(err error) bool {
	if err == nil {
		return false
	}
	if retryable, explicit := aitableExplicitRetryable(err); explicit {
		return retryable
	}
	msg := strings.ToLower(err.Error())

	// 网络瞬态错误
	retryablePatterns := []string{
		"timeout", "deadline exceeded", "connection reset",
		"connection refused", "broken pipe", "eof",
		"network is unreachable", "i/o timeout",
		"tls handshake", "server misbehaving", "temporary failure",
		"no such host",
	}
	for _, p := range retryablePatterns {
		if strings.Contains(msg, p) {
			return true
		}
	}

	// 服务端 5xx（网关/内部错误）
	if strings.Contains(msg, "system_error") || strings.Contains(msg, "internal_error") ||
		strings.Contains(msg, "service_unavailable") || strings.Contains(msg, "gateway_timeout") {
		return true
	}

	return false
}

// parseFieldsJSON parses a --fields value as a JSON array, tolerating
// a {"fields": [...]} wrapper that AI Agents sometimes produce.
func parseFieldsJSON(raw string) ([]any, error) {
	var fields []any
	if err := json.Unmarshal([]byte(raw), &fields); err == nil {
		return fields, nil
	}
	var wrapper map[string]any
	if err := json.Unmarshal([]byte(raw), &wrapper); err == nil {
		if arr, ok := wrapper["fields"].([]any); ok {
			return arr, nil
		}
	}
	return nil, fmt.Errorf("--fields JSON parse failed: expect a JSON array [...]\n  hint: example: '[{\"fieldName\":\"名称\",\"type\":\"text\"}]'")
}

func validateAitableFieldDefinitions(fields []any) error {
	for index, raw := range fields {
		field, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("--fields[%d] 必须是 JSON 对象", index)
		}
		name, ok := field["fieldName"].(string)
		if !ok {
			return fmt.Errorf("--fields[%d].fieldName 必须是字符串", index)
		}
		if err := aitableprotocol.ValidateFieldName(name); err != nil {
			return fmt.Errorf("--fields[%d].fieldName: %w", index, err)
		}
	}
	return nil
}

// resolveFormUpdateTitle 折叠 form update 的 --title / --name 别名为单个 title 值。
// 优先 --title，未设置时回退到 --name；两者都未传返回 ""。
// 抽出独立函数便于单测覆盖。
func resolveFormUpdateTitle(cmd *cobra.Command) string {
	if v, _ := cmd.Flags().GetString("title"); v != "" {
		return v
	}
	if v, _ := cmd.Flags().GetString("name"); v != "" {
		return v
	}
	return ""
}

// runAitableViewGetAttr projects one view attribute from get_views.
// attrUse is the CLI subcommand name (for viewType error messages).
func runAitableViewGetAttr(cmd *cobra.Command, attrUse, blockKey string, viewTypeWhitelist []string, dynamicDispatch bool) error {
	if err := validateRequiredFlags(cmd, "table-id", "view-id"); err != nil {
		return err
	}
	baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
	if err != nil {
		return err
	}
	view, viewType, err := getViewRaw(cmd.Context(), baseID, mustGetFlag(cmd, "table-id"), mustGetFlag(cmd, "view-id"))
	if err != nil {
		return err
	}
	key := blockKey
	if dynamicDispatch {
		key, err = dispatchCardKey(viewType)
		if err != nil {
			return err
		}
	} else if len(viewTypeWhitelist) > 0 {
		if err := requireViewType(viewType, attrUse, viewTypeWhitelist); err != nil {
			return err
		}
	}
	// blockKey 支持 dotted path（如 "custom.widthMap"），供 read 路径
	// 投影到嵌套字段。服务端某些属性（fieldWidths）写入走 config.<key>，
	// 但 get_views 响应里落到 view.custom.<sub>，read/write 路径不对称。
	return printViewSubBlock(walkViewPath(view, key))
}

// viewUpdateCommonPreflight validates base-id/table-id/view-id; when needed it
// loads viewType via get_views and returns the dispatched blockKey.
func viewUpdateCommonPreflight(cmd *cobra.Command, attr string,
	viewTypeWhitelist []string, dynamicDispatch bool,
) (baseID, tableID, viewID, blockKey string, err error) {
	if err = validateRequiredFlags(cmd, "table-id", "view-id"); err != nil {
		return
	}
	baseID, err = mustFlagOrFallback(cmd, "base-id", "base")
	if err != nil {
		return
	}
	tableID = mustGetFlag(cmd, "table-id")
	viewID = mustGetFlag(cmd, "view-id")
	blockKey = attr
	if dynamicDispatch || len(viewTypeWhitelist) > 0 {
		_, viewType, e := getViewRaw(cmd.Context(), baseID, tableID, viewID)
		if e != nil {
			err = e
			return
		}
		if dynamicDispatch {
			blockKey, err = dispatchCardKey(viewType)
			if err != nil {
				return
			}
		} else if err = requireViewType(viewType, attr, viewTypeWhitelist); err != nil {
			return
		}
	}
	return
}

func runAitableViewUpdateArray(cmd *cobra.Command, blockKey string) error {
	baseID, tableID, viewID, _, err := viewUpdateCommonPreflight(cmd, blockKey, nil, false)
	if err != nil {
		return err
	}
	jsonStr, _ := cmd.Flags().GetString("json")
	if jsonStr == "" {
		return fmt.Errorf("必须指定 --json 传入 %s JSON 数组", blockKey)
	}
	var parsed any
	if err := json.Unmarshal([]byte(jsonStr), &parsed); err != nil {
		return fmt.Errorf("--json 解析失败: %v", err)
	}
	cfgMap := map[string]any{blockKey: parsed}
	if err := normalizeViewConfigBlock(cfgMap); err != nil {
		return err
	}
	return callUpdateViewWithBlock(cmd.Context(), baseID, tableID, viewID, blockKey, cfgMap[blockKey], nil)
}

func runAitableViewUpdateFilter(cmd *cobra.Command) error {
	baseID, tableID, viewID, _, err := viewUpdateCommonPreflight(cmd, "filter", nil, false)
	if err != nil {
		return err
	}
	jsonStr, _ := cmd.Flags().GetString("json")
	if jsonStr == "" {
		return fmt.Errorf("必须指定 --json 传入 filter JSON 数组")
	}
	var parsed any
	if err := json.Unmarshal([]byte(jsonStr), &parsed); err != nil {
		return fmt.Errorf("--json 解析失败: %v", err)
	}
	filter, leaves, err := normalizeAitableViewUpdateFilter(parsed)
	if err != nil {
		return err
	}
	fieldTypes, err := loadAitableFieldTypes(cmd.Context(), baseID, tableID)
	if err != nil {
		return err
	}
	if err := validateAitableViewFilter(leaves, fieldTypes); err != nil {
		return apperrors.NewValidation(err.Error())
	}
	filter, resolutionPerformed, err := normalizeAitableViewFilterEntities(
		filter, fieldTypes, nativeAitableEntityReader{ctx: cmd.Context()})
	if err != nil {
		return err
	}
	toolArgs := map[string]any{
		"baseId": baseID, "tableId": tableID, "viewId": viewID,
		"config": map[string]any{"filter": filter},
	}
	if deps.Caller.DryRun() {
		return deps.Out.PrintJSON(map[string]any{
			"dry_run": true, "executed": false, "resolutionPerformed": resolutionPerformed,
			"tool": "update_view", "arguments": toolArgs,
		})
	}
	writeResponse, err := callMCPToolReturnTextOnServer(cmd.Context(), "aitable", "update_view", toolArgs)
	if err != nil {
		return err
	}
	expectedFilter := aitableViewFilterReadBackExpectation(writeResponse, viewID, filter)
	var actual any
	var readBackErr error
	readBackUnknown := false
	for attempt := 0; attempt < aitableViewFilterReadbackAttempts; attempt++ {
		if attempt > 0 {
			backoff := time.Duration(1<<(attempt-1)) * time.Second
			if backoff > 8*time.Second {
				backoff = 8 * time.Second
			}
			aitableViewFilterReadbackSleep(backoff)
		}
		view, _, err := getViewRaw(cmd.Context(), baseID, tableID, viewID)
		if err != nil {
			readBackUnknown = false
			readBackErr = err
			continue
		}
		actualViewID, _ := view["viewId"].(string)
		if actualViewID != viewID {
			readBackUnknown = false
			readBackErr = fmt.Errorf("update_view read-back returned viewId %q, want %q", actualViewID, viewID)
			continue
		}
		matched, unknown, comparedActual := compareAitableViewFilterReadBack(view, expectedFilter, fieldTypes)
		actual = comparedActual
		if matched {
			readBackUnknown = false
			readBackErr = nil
			break
		}
		if unknown {
			// get_views may return an internal person key that cannot be compared
			// with the external userId/corpId or userRef sent to update_view. Keep
			// retrying for a comparable projection, but never call this a mismatch.
			readBackUnknown = true
			readBackErr = fmt.Errorf("update_view filter read-back is unknown because entity identity cannot be compared safely")
		} else {
			readBackUnknown = false
			readBackErr = fmt.Errorf("update_view filter read-back mismatch: got %s, want %s", compactJSON(actual), compactJSON(expectedFilter))
		}
	}
	if readBackErr != nil {
		message := "视图筛选已提交，但写后状态无法确认；不要重复执行更新: " + readBackErr.Error()
		actions := []string{"读取 view get filter 确认当前筛选", "确认真实状态前不要自动重放 update_view"}
		if readBackUnknown {
			message = "视图筛选已提交，但实体身份的写后状态无法安全验证；不要重复执行更新"
			actions[1] = "在获得可比较的外部实体身份前不要自动重放 update_view"
		}
		// update_view has already returned success. Any unresolved read-back state
		// is therefore unknown, never a safe signal to replay the mutation.
		return apperrors.NewAPI(
			message,
			apperrors.WithOperation("aitable.view_update_filter"),
			apperrors.WithReason("view_filter_verification_unknown"),
			apperrors.WithFailureStage("read_back_verification"),
			apperrors.WithExecutionStarted(true),
			apperrors.WithRetryable(false),
			apperrors.WithActions(actions...),
			apperrors.WithDetails(map[string]any{
				"status":              "unknown",
				"executed":            true,
				"verified":            false,
				"baseId":              baseID,
				"tableId":             tableID,
				"viewId":              viewID,
				"filter":              filter,
				"resolutionPerformed": resolutionPerformed,
			}),
			apperrors.WithCause(readBackErr),
		)
	}
	return deps.Out.PrintJSON(map[string]any{
		"success": true,
		"data": map[string]any{
			"baseId": baseID, "tableId": tableID, "viewId": viewID,
			"filter": filter, "verified": true, "resolutionPerformed": resolutionPerformed,
		},
	})
}

const aitableViewFilterReadbackAttempts = 6

var aitableViewFilterReadbackSleep = time.Sleep

func persistedViewFilterMatches(actual any, expected any) bool {
	if reflect.DeepEqual(actual, expected) {
		return true
	}
	actualRoot, actualOK := canonicalAitableViewFilter(actual)
	expectedRoot, expectedOK := canonicalAitableViewFilter(expected)
	if !actualOK || !expectedOK {
		return false
	}
	return reflect.DeepEqual(actualRoot, expectedRoot)
}

// canonicalAitableViewFilter normalizes the two response shapes observed from
// get_views without changing any nested JSON scalar types:
//   - a flat persisted leaf array means an implicit AND;
//   - a singleton array containing an explicit and/or root is already canonical;
//   - recent MCP versions may return a leaf or explicit root object directly.
func canonicalAitableViewFilter(value any) (map[string]any, bool) {
	switch typed := value.(type) {
	case []any:
		if len(typed) == 1 {
			if root, ok := typed[0].(map[string]any); ok && isAitableViewLogicalOperator(root["operator"]) {
				return root, true
			}
		}
		return map[string]any{
			"operator": "and",
			"operands": append([]any{}, typed...),
		}, true
	case map[string]any:
		if !isAitableViewLogicalOperator(typed["operator"]) {
			return map[string]any{"operator": "and", "operands": []any{typed}}, true
		}
		if _, ok := typed["operands"].([]any); !ok {
			return nil, false
		}
		return typed, true
	default:
		return nil, false
	}
}

func loadAitableFieldTypes(ctx context.Context, baseID, tableID string) (map[string]string, error) {
	raw, err := callMCPReadToolReturnTextOnServer(ctx, "aitable", "get_fields", map[string]any{"baseId": baseID, "tableId": tableID})
	if err != nil {
		return nil, err
	}
	var payload any
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return nil, fmt.Errorf("get_fields response is not valid JSON: %v", err)
	}
	fields, ok := findAitableObjectList(payload, "fields", "fieldList")
	if !ok {
		return nil, fmt.Errorf("get_fields response is missing the fields collection")
	}
	types := make(map[string]string, len(fields))
	for index, field := range fields {
		fieldID, _ := field["fieldId"].(string)
		if strings.TrimSpace(fieldID) == "" {
			fieldID, _ = field["id"].(string)
		}
		fieldType, _ := field["type"].(string)
		if strings.TrimSpace(fieldType) == "" {
			fieldType, _ = field["fieldType"].(string)
		}
		if strings.TrimSpace(fieldID) == "" || strings.TrimSpace(fieldType) == "" {
			return nil, fmt.Errorf("get_fields field %d is missing fieldId or type", index)
		}
		types[strings.TrimSpace(fieldID)] = strings.TrimSpace(fieldType)
	}
	return types, nil
}

func findAitableObjectList(value any, names ...string) ([]map[string]any, bool) {
	wanted := make([]string, 0, len(names))
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		name = strings.ToLower(name)
		if !seen[name] {
			wanted = append(wanted, name)
			seen[name] = true
		}
	}
	var walk func(any) ([]map[string]any, bool)
	walk = func(current any) ([]map[string]any, bool) {
		switch typed := current.(type) {
		case map[string]any:
			keys := make([]string, 0, len(typed))
			for key := range typed {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, name := range wanted {
				for _, key := range keys {
					if !strings.EqualFold(key, name) {
						continue
					}
					items, ok := typed[key].([]any)
					if !ok {
						return nil, false
					}
					out := make([]map[string]any, 0, len(items))
					for _, item := range items {
						object, ok := item.(map[string]any)
						if !ok {
							return nil, false
						}
						out = append(out, object)
					}
					return out, true
				}
			}
			for _, key := range keys {
				if found, ok := walk(typed[key]); ok {
					return found, true
				}
			}
		case []any:
			for _, child := range typed {
				if found, ok := walk(child); ok {
					return found, true
				}
			}
		}
		return nil, false
	}
	return walk(value)
}

func validateAitableViewFilter(filter []any, fieldTypes map[string]string) error {
	logicalRoot := false
	if len(filter) == 1 {
		if root, ok := filter[0].(map[string]any); ok {
			logicalRoot = isAitableViewLogicalOperator(root["operator"])
		}
	}
	for index, raw := range filter {
		condition, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("filter[%d] must be an object", index)
		}
		if isAitableViewLogicalOperator(condition["operator"]) && !logicalRoot {
			return fmt.Errorf("filter[%d]: view filter only supports a single top-level and/or root", index)
		}
		if err := validateAitableViewFilterCondition(condition, fieldTypes, logicalRoot); err != nil {
			return fmt.Errorf("filter[%d]: %w", index, err)
		}
	}
	return nil
}

func validateAitableViewFilterCondition(condition map[string]any, fieldTypes map[string]string, allowLogical bool) error {
	operator, _ := condition["operator"].(string)
	operator = strings.TrimSpace(operator)
	if operator == "" {
		return fmt.Errorf("unsupported operator %q", operator)
	}
	if !isValidAitableViewFilterOperator(operator) {
		if suggestion := suggestOperator(operator); suggestion != "" {
			return fmt.Errorf("unsupported operator %q; did you mean %q", operator, suggestion)
		}
		return fmt.Errorf("unsupported operator %q", operator)
	}
	operands, ok := condition["operands"].([]any)
	if !ok {
		return fmt.Errorf("operator %s requires an operands array", operator)
	}
	if isAitableViewLogicalOperator(operator) {
		if !allowLogical {
			return fmt.Errorf("view filter does not support nested boolean groups")
		}
		if len(operands) == 0 {
			return fmt.Errorf("logical operator %s requires at least one condition; pass [] to clear all filters", operator)
		}
		for index, raw := range operands {
			child, ok := raw.(map[string]any)
			if !ok {
				return fmt.Errorf("logical operator %s operand %d must be a condition object", operator, index)
			}
			if err := validateAitableViewFilterCondition(child, fieldTypes, false); err != nil {
				return fmt.Errorf("logical operator %s operand %d: %w", operator, index, err)
			}
		}
		return nil
	}
	wantOperands := 2
	if operator == "exist" || operator == "un_exist" {
		wantOperands = 1
	}
	if len(operands) != wantOperands {
		return fmt.Errorf("operator %s requires %d operands", operator, wantOperands)
	}
	fieldID, ok := operands[0].(string)
	fieldID = strings.TrimSpace(fieldID)
	if !ok || fieldID == "" {
		return fmt.Errorf("operator %s requires a fieldId as its first operand", operator)
	}
	fieldType, exists := fieldTypes[fieldID]
	if fieldTypes != nil && !exists {
		return fmt.Errorf("filter references unknown fieldId %q", fieldID)
	}
	if fieldTypes == nil {
		return nil
	}
	isDateField := isAitableDateFieldType(fieldType)
	isDateOperator := isAitableDateFilterOperator(operator)
	if isDateField && !isDateOperator {
		return fmt.Errorf("operator %s is invalid for %s field %s; use date_eq/from_now/before/after/not_before/not_after/exist/un_exist", operator, fieldType, fieldID)
	}
	if isDateOperator && !isDateField && operator != "exist" && operator != "un_exist" {
		return fmt.Errorf("operator %s requires a date/createdTime/lastModifiedTime field, got %s", operator, fieldType)
	}
	if isDateField && len(operands) == 2 {
		if err := validateAitableViewDateFilterValue(operator, operands[1]); err != nil {
			return err
		}
	}
	if operator == "any_of" || operator == "all_of" || operator == "none_of" {
		if !strings.EqualFold(fieldType, "multipleSelect") && !strings.EqualFold(fieldType, "multiSelect") {
			return fmt.Errorf("operator %s requires a multipleSelect field, got %s", operator, fieldType)
		}
		if operator == "any_of" {
			if values, ok := operands[1].([]any); ok {
				if err := validateAitableMultiSelectOptionNames(values); err != nil {
					return err
				}
				return fmt.Errorf("multipleSelect any_of with multiple values is not supported by the persisted view protocol; use one scalar option or separate views")
			}
		}
		if err := validateAitableMultiSelectFilterValue(operands[1]); err != nil {
			return err
		}
	}
	return nil
}

func validateAitableMultiSelectOptionNames(values []any) error {
	if len(values) == 0 {
		return fmt.Errorf("multipleSelect any_of array must not be empty")
	}
	for index, value := range values {
		text, ok := value.(string)
		text = strings.TrimSpace(text)
		if !ok || text == "" {
			return fmt.Errorf("multipleSelect any_of value %d must be a non-empty option-name string", index)
		}
	}
	return nil
}

func isAitableDateFieldType(fieldType string) bool {
	return strings.EqualFold(fieldType, "date") ||
		strings.EqualFold(fieldType, "createdTime") ||
		strings.EqualFold(fieldType, "lastModifiedTime")
}

func isAitableDateFilterOperator(operator string) bool {
	switch operator {
	case "date_eq", "from_now", "before", "after", "not_before", "not_after", "exist", "un_exist":
		return true
	default:
		return false
	}
}

func isValidAitableViewFilterOperator(operator string) bool {
	return validFilterOperators[operator] || operator == "from_now"
}

func isAitableViewLogicalOperator(value any) bool {
	operator, ok := value.(string)
	return ok && (operator == "and" || operator == "or")
}

func validateAitableViewDateFilterValue(operator string, value any) error {
	switch operator {
	case "date_eq":
		return validateAitableViewDateEqValue(value)
	case "from_now":
		return validateAitableViewFromNowValue(value)
	case "before", "after", "not_before", "not_after":
		if text, ok := value.(string); ok && strings.TrimSpace(text) != "" {
			return nil
		}
		if isJSONInteger(value) {
			return nil
		}
		return fmt.Errorf("operator %s requires a non-empty date/RFC3339 string or Unix-millisecond JSON integer", operator)
	default:
		return nil
	}
}

func validateAitableViewDateEqValue(value any) error {
	scheme, ok := value.(map[string]any)
	if !ok {
		return fmt.Errorf(`operator date_eq requires a structured date Scheme: {"type":"relative","period":"day|week|month|year","offset":<JSON number>} or {"type":"exact","timestamp":<Unix-millisecond JSON integer>}`)
	}
	typeName, _ := scheme["type"].(string)
	switch typeName {
	case "relative":
		period, _ := scheme["period"].(string)
		switch period {
		case "day", "week", "month", "year":
		default:
			return fmt.Errorf("operator date_eq relative period must be day, week, month, or year, got %q", period)
		}
		if !isJSONInteger(scheme["offset"]) {
			return fmt.Errorf("operator date_eq relative offset must be a JSON integer number, not a string")
		}
		return nil
	case "exact":
		if !isJSONInteger(scheme["timestamp"]) {
			return fmt.Errorf("operator date_eq exact timestamp must be a Unix-millisecond JSON integer, not a string")
		}
		return nil
	default:
		return fmt.Errorf("operator date_eq Scheme type must be relative or exact, got %q", typeName)
	}
}

func validateAitableViewFromNowValue(value any) error {
	scheme, ok := value.(map[string]any)
	if !ok {
		return fmt.Errorf(`operator from_now requires {"type":"relative","period":"day","offset":"<signed days>"}`)
	}
	if typeName, _ := scheme["type"].(string); typeName != "relative" {
		return fmt.Errorf("operator from_now Scheme type must be relative, got %q", typeName)
	}
	if period, _ := scheme["period"].(string); period != "day" {
		return fmt.Errorf("operator from_now period must be day, got %q", period)
	}
	offset, ok := scheme["offset"].(string)
	if !ok || strings.TrimSpace(offset) != offset || offset == "" {
		return fmt.Errorf("operator from_now offset must be a JSON string containing signed days, not a number")
	}
	if _, err := strconv.ParseInt(offset, 10, 64); err != nil || strings.HasPrefix(offset, "+") {
		return fmt.Errorf("operator from_now offset must be a base-10 JSON string such as \"7\" or \"-30\"")
	}
	return nil
}

func isJSONInteger(value any) bool {
	switch typed := value.(type) {
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return true
	case float32:
		return !math.IsInf(float64(typed), 0) && typed == float32(math.Trunc(float64(typed)))
	case float64:
		return !math.IsInf(typed, 0) && !math.IsNaN(typed) && typed == math.Trunc(typed)
	case json.Number:
		_, err := typed.Int64()
		return err == nil
	default:
		return false
	}
}

func validateAitableMultiSelectFilterValue(value any) error {
	if typed, ok := value.(string); ok && strings.TrimSpace(typed) != "" {
		return nil
	}
	return fmt.Errorf("multipleSelect filter value must be one option-name string; the persisted view protocol does not support a multi-value OR expression")
}

func compactJSON(value any) string {
	raw, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprintf("%#v", value)
	}
	return string(raw)
}

func newAitableCommand() *cobra.Command {
	// Product-level Agent routing Decl (migrated from selection/aitable.json
	// products.aitable). Catalog assembly stamps provenance contract_final.
	contract.RegisterProductDecl(contract.ProductDecl{
		ID: "aitable",
		HelpReferences: contract.HelpReferences{
			RelatedSkills: []string{"dingtalk-aitable"},
			Documentation: []contract.HelpDocumentation{
				contract.SkillDocumentation("AI 表格深度指南", "dingtalk-aitable", "references/aitable.md"),
			},
		},
		Selection: contract.ProductSelectionDecl{
			AgentSummary: "管理 AI 表格 Base、应用模式、数据表、字段、内置 AI 插件、字段编组、记录、记录评论、视图、表单、仪表盘、权限、访问密钥、导入导出及自动化工作流。",
			UseWhen: []string{
				"需要读取或管理 AI 表格中的结构、数据、记录评论、应用模式、视图、权限、访问密钥、导入导出或工作流时",
			},
			AvoidWhen: []string{
				"目标是在线电子表格单元格读写时用 sheet；普通文档用 doc",
			},
		},
	})
	root := newGroupCommand(&cobra.Command{
		Use:   "aitable",
		Short: "AI 表格操作",
		Long: `管理钉钉 AI 表格：Base 管理、应用模式、数据表、字段、记录、记录评论、视图、表单、仪表盘、图表、访问密钥、导入导出。

命令结构:
  dws aitable base              [list|search|get|get-primary-doc-id|create|update|delete|copy]    Base 管理
  dws aitable app               [get|update|page|widget]                                          应用模式管理
  dws aitable table             [get|create|update|delete]                                        数据表管理
  dws aitable field             [get|create|update|delete|search-options|run-ai|ai-plugins]       字段管理
  dws aitable field-group       [list|create|update|ungroup|move-fields]                          字段编组管理
  dws aitable record            [query|ids|stats|group-stats|create|create-sub|update|delete]     记录管理
  dws aitable comment           [list|create|reply|update|delete]                                 记录评论管理
  dws aitable view              [get|create|update|delete]                                        视图管理
  dws aitable entity            search                                                            人员、部门与群组候选搜索
  dws aitable form              [list|delete|update|submit]                                       表单管理
  dws aitable form field        [list|update|hide]                                                表单字段管理
  dws aitable form share        [get|update|notify]                                               表单分享管理
  dws aitable workflow          [edit-example|create|update|enable|disable|run|history|get|list]  自动化工作流管理
  dws aitable dashboard         [get|create|update|delete|config-example]                         仪表盘管理
  dws aitable chart             [get|create|update|delete|widgets-example]                        图表管理
  dws aitable export            data                                                              数据导出
  dws aitable import            [upload|data]                                                     数据导入
  dws aitable attachment        [upload|remove]                                                   附件管理
  dws aitable template          search                                                            模板搜索
  dws aitable section           [create|rename|delete|reorder|list-empty|list-nodes|move-node]    文件夹与节点管理
  dws aitable supabase api-key  [create|list|revoke]                                              SQL Sheet 访问密钥管理`,
		RunE:                       groupRunE,
		SuggestionsMinimumDistance: 2, // Enable "Did you mean ...?" for typos
	})

	// ── base: Base 管理 ─────────────────────────────────────────

	baseCmd := newGroupCommand(&cobra.Command{Use: "base", Short: "Base 管理", RunE: groupRunE})

	baseGetPrimaryDocIdCmd := &cobra.Command{
		Use:   "get-primary-doc-id",
		Short: "获取主键文档ID",
		Long: `根据 baseId、tableId 和 recordId 获取主键文档对应的文档信息。
当 AI 表格使用文档类型作为主键字段时，可以通过此命令获取对应文档的 dentryUuid，
进而利用该 uuid 去获取文档的内容以及做其他操作。
返回 data.exists 明确表示文档是否已创建：exists=true 时同时返回 data.nodeId；
exists=false 时不要猜测 nodeId，可调用 record primary-doc-create 创建。`,
		Example: `  dws aitable base get-primary-doc-id --base-id BASE_ID --table-id TABLE_ID --record-id RECORD_ID
  # 查询 baseId: dws aitable base list
  # 查询 tableId: dws aitable base get --base-id <baseId>
  # 查询 recordId: dws aitable record query --base-id <baseId> --table-id <tableId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "base-id", "table-id", "record-id"); err != nil {
				return err
			}
			baseID, _ := mustFlagOrFallback(cmd, "base-id", "base")
			return callAitableCompatibleReadToolContext(cmd.Context(), "get_cell_doc", "get_base_primary_doc_id", map[string]any{
				"baseId":   baseID,
				"tableId":  mustGetFlag(cmd, "table-id"),
				"recordId": mustGetFlag(cmd, "record-id"),
			})
		},
	}
	DeclareLeafMetadata(baseGetPrimaryDocIdCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "base_get_primary_doc_id",
				CanonicalPath:  "aitable.base_get_primary_doc_id",
				CLIPath:        "aitable base get-primary-doc-id",
				PrimaryCLIPath: "aitable base get-primary-doc-id",
			},
			Description: "查询某记录的主键文档是否存在，并在已创建时返回文档 ID。",
			Interface: aitableCompositeInterface(
				"The CLI prefers aitable/get_cell_doc and conditionally falls back to aitable/get_base_primary_doc_id when the preferred tool is unavailable."),
			Selection: contract.SelectionSpec{
				AgentSummary: "查询某记录的主键文档是否存在，并在已创建时返回文档 ID。",
				UseWhen:      []string{"已知 base/table/record，需要确认 primaryDoc 是否已创建或获取文档 ID 时"},
				AvoidWhen:    []string{"等价视角也可用 record primary-doc-get；创建主键文档用 record primary-doc-create"},
				Examples:     []string{"dws aitable base get-primary-doc-id --base-id <BASE_ID> --table-id <TABLE_ID> --record-id <RECORD_ID>"},
			},
		},
	})

	baseListCmd := &cobra.Command{
		Use:   "list",
		Short: "获取 AI 表格列表",
		Long: `列出当前用户可访问的 AI 表格 Base。默认返回最近访问结果，支持分页游标续取。返回 baseId 与 baseName，后续可直接用于 base get。
` + AitableBaseListFallbackGuidance + `

注意: base list 仅返回最近访问过的 Base，不是全部 Base。
空 bases 不表示遍历结束；只要 nextCursor 非空（hasMore=true）就应继续翻页。returnedCount 仅统计当前页；不会从 summary 推测已过滤数量。
新创建或未在钉钉前端打开过的 Base 可能不会出现在此列表中。
如需按名称查找表格，请优先使用 base search 命令。`,
		Example: `  dws aitable base list
  dws aitable base list --limit 5 --cursor NEXT_CURSOR`,
		RunE: func(cmd *cobra.Command, args []string) error {
			toolArgs := map[string]any{}
			if v, _ := cmd.Flags().GetInt("limit"); v > 0 {
				toolArgs["limit"] = v
			}
			if v, _ := cmd.Flags().GetString("cursor"); v != "" {
				toolArgs["cursor"] = v
			}
			return callAitableCompatibleReceipt(cmd.Context(), "list_bases", toolArgs)
		},
	}
	DeclareLeafMetadata(baseListCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "base_list",
				CanonicalPath:  "aitable.base_list",
				CLIPath:        "aitable base list",
				PrimaryCLIPath: "aitable base list",
			},
			Description: "列出最近访问的 AI 表格 Base。" + AitableBaseListFallbackGuidance,
			Interface:   aitableMCPInterface("list_bases"),
			Selection: contract.SelectionSpec{
				AgentSummary: "列出最近访问的 AI 表格 Base。" + AitableBaseListFallbackGuidance,
				UseWhen:      []string{"只需浏览最近打开过的 Base 时"},
				AvoidWhen:    []string{"按名称查找优先 base search；详情用 base get"},
				Examples:     []string{"dws aitable base list"},
			},
		},
	})

	baseSearchCmd := &cobra.Command{
		Use:   "search",
		Short: "搜索 AI 表格",
		Long: `按名称关键词搜索 AI 表格 Base。返回 baseId/baseName，结果按相关性排序。返回的 baseId 可直接用于 base get 等后续工具。
` + AitableBaseListFallbackGuidance + `
不传关键词时返回最近访问的 Base 列表。`,
		Example: `  dws aitable base search --query "项目管理"
  dws aitable base search`,
		RunE: func(cmd *cobra.Command, args []string) error {
			query := flagOrFallback(cmd, "query", "keyword")
			if query == "" {
				toolArgs := map[string]any{}
				if v, _ := cmd.Flags().GetString("cursor"); v != "" {
					toolArgs["cursor"] = v
				}
				return callAitableToolContext(cmd.Context(), "list_bases", toolArgs)
			}
			toolArgs := map[string]any{
				"query": query,
			}
			if v, _ := cmd.Flags().GetString("cursor"); v != "" {
				toolArgs["cursor"] = v
			}
			return callAitableToolContext(cmd.Context(), "search_bases", toolArgs)
		},
	}
	DeclareLeafMetadata(baseSearchCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "base_search",
				CanonicalPath:  "aitable.base_search",
				CLIPath:        "aitable base search",
				PrimaryCLIPath: "aitable base search",
			},
			Description: "按名称搜索 AI 表格 Base（优先于仅最近访问的 list）。" + AitableBaseListFallbackGuidance,
			Interface:   aitableMCPInterface("search_bases"),
			Selection: contract.SelectionSpec{
				AgentSummary: "按名称搜索 AI 表格 Base（优先于仅最近访问的 list）。" + AitableBaseListFallbackGuidance,
				UseWhen:      []string{"用户要找某个 AI 表格/多维表，按名称检索时优先使用"},
				AvoidWhen:    []string{"只要最近访问列表用 base list；已知 baseId 取详情用 base get；电子表格 axls 用 sheet"},
				Examples:     []string{"dws aitable base search --query \"项目\""},
			},
		},
	})

	baseGetCmd := &cobra.Command{
		Use:   "get",
		Short: "获取 AI 表格信息",
		Long: `获取指定 Base 的资源目录级信息，返回 baseName、tables、dashboards 的 summary 信息（不含字段与记录详情）。
这是当前 Base 级目录入口：后续如需 tableId 或 dashboardId，优先从这里读取；table 详情再调用 table get，dashboard 详情再调用 get_dashboard`,
		Example: `  dws aitable base get --base-id BASE_ID  # 查询 baseId: dws aitable base list`,
		RunE: func(cmd *cobra.Command, args []string) error {
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			return callAitableToolContext(cmd.Context(), "get_base", map[string]any{
				"baseId": baseID,
			})
		},
	}
	DeclareLeafMetadata(baseGetCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "base_get",
				CanonicalPath:  "aitable.base_get",
				CLIPath:        "aitable base get",
				PrimaryCLIPath: "aitable base get",
			},
			Description: "获取 Base 信息及 tables/dashboards 目录。",
			Interface:   aitableMCPInterface("get_base"),
			Selection: contract.SelectionSpec{
				AgentSummary: "获取 Base 信息及 tables/dashboards 目录。",
				UseWhen:      []string{"已知 baseId，需要看 Base 元数据与下属 tableId/dashboardId 时"},
				AvoidWhen:    []string{"搜 Base 用 search；取字段详情用 field get / table get"},
				Examples:     []string{"dws aitable base get --base-id <BASE_ID>"},
			},
		},
	})

	const baseTemplateIDDescription = "创建 Base 使用的模板 ID，可通过 template search 获取。省略时使用默认空白模板，允许零张数据表"
	baseCreateCmd := &cobra.Command{
		Use:   "create",
		Short: "创建 AI 表格",
		Long: `创建一个新的 AI 表格 Base。省略 --template-id 时使用服务端默认空白模板，允许零张数据表。
需要预置表时请显式选择含表模板。创建成功返回 baseId/baseName，实际表目录以 table list 为准。
如果需要创建在特定的文件夹路径下，则需要传递 folderId，这个是知识库节点的 ID，调用文档的相关服务可以获取。
MCP 层会进一步兼容同字段传入的标准节点 URL，并在创建前解析出实际生效的节点 ID。` + "\n" + AitableNavigationGuidance,
		Example: `  dws aitable base create --name "项目跟踪"
  dws aitable base create --name "项目跟踪" --folder-id FOLDER_ID`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "name"); err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseName": mustGetFlag(cmd, "name"),
			}
			if v, _ := cmd.Flags().GetString("folder-id"); v != "" {
				toolArgs["folderId"] = v
			}
			if v, _ := cmd.Flags().GetString("workspace-id"); v != "" {
				toolArgs["workspaceId"] = v
			}
			if v, _ := cmd.Flags().GetString("template-id"); v != "" {
				toolArgs["templateId"] = v
			}
			return ExecuteAitableNavigationResult(cmd, "create_base", toolArgs)
		},
	}
	DeclareLeafMetadata(baseCreateCmd, LeafSpec{
		OutputRollout: output.RolloutUnifiedActive,
		Safety:        aitableSafetyCreate(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "base_create",
				CanonicalPath:  "aitable.base_create",
				CLIPath:        "aitable base create",
				PrimaryCLIPath: "aitable base create",
			},
			Description: "创建 AI 表格 Base。" + AitableNavigationGuidance,
			Result:      AitableNavigationBusinessResultSpec(),
			Interface:   aitableMCPInterface("create_base"),
			Selection: contract.SelectionSpec{
				AgentSummary: "创建 AI 表格 Base。" + AitableNavigationGuidance,
				UseWhen:      []string{"需要新建一份 AI 多维表（able）时"},
				AvoidWhen:    []string{"创建在线电子表格用 sheet create；复制已有 Base 用 base copy"},
				Examples:     []string{"dws aitable base create --name \"项目跟踪\""},
			},
			Parameters: []contract.ParamDecl{
				{Name: "name", Property: "baseName"},
				{Name: "workspace-id", Property: "workspaceId"},
			},
		},
	})

	baseUpdateCmd := &cobra.Command{
		Use:   "update",
		Short: "更新 AI 表格",
		Long:  `更新 Base 名称（可选备注）。当前不支持修改主题、封面等扩展属性。` + AitableNavigationGuidance,
		Example: `  dws aitable base update --base-id BASE_ID --name "新名称"
  # 查询 baseId: dws aitable base list`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "name"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":      baseID,
				"newBaseName": mustGetFlag(cmd, "name"),
			}
			if v, _ := cmd.Flags().GetString("desc"); v != "" {
				toolArgs["description"] = v
			}
			return ExecuteAitableNavigationResult(cmd, "update_base", toolArgs)
		},
	}
	DeclareLeafMetadata(baseUpdateCmd, LeafSpec{
		OutputRollout: output.RolloutUnifiedActive,
		Safety:        aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "base_update",
				CanonicalPath:  "aitable.base_update",
				CLIPath:        "aitable base update",
				PrimaryCLIPath: "aitable base update",
			},
			Description: "更新 Base 名称。" + AitableNavigationGuidance,
			Result:      AitableNavigationBusinessResultSpec(),
			Interface:   aitableMCPInterface("update_base"),
			Selection: contract.SelectionSpec{
				AgentSummary: "更新 Base 名称。" + AitableNavigationGuidance,
				UseWhen:      []string{"需要重命名 AI 表格 Base 时"},
				AvoidWhen:    []string{"改数据表名用 table update；删 Base 用 base delete"},
				Examples:     []string{"dws aitable base update --base-id <BASE_ID> --name \"新名称\""},
			},
			Parameters: []contract.ParamDecl{
				{Name: "desc", Property: "description"},
				{Name: "name", Property: "newBaseName"},
			},
		},
	})

	baseDeleteCmd := &cobra.Command{
		Use:     "delete",
		Short:   "删除 AI 表格",
		Long:    `删除整个 Base，包括其中的所有数据表和记录（高风险、不可逆）。成功后应无法通过 base get / base search 读取到该 Base`,
		Example: `  dws aitable base delete --base-id BASE_ID --yes  # 查询 baseId: dws aitable base list`,
		RunE: func(cmd *cobra.Command, args []string) error {
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":  baseID,
				"confirm": true,
			}
			if v, _ := cmd.Flags().GetString("reason"); v != "" {
				toolArgs["reason"] = v
			}
			return callAitableToolContext(cmd.Context(), "delete_base", toolArgs)
		},
	}
	DeclareLeafMetadata(baseDeleteCmd, LeafSpec{
		Safety: aitableSafetyDestructive(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "base_delete",
				CanonicalPath:  "aitable.base_delete",
				CLIPath:        "aitable base delete",
				PrimaryCLIPath: "aitable base delete",
			},
			Description: "删除整个 Base 及其中的所有数据表和记录（不可逆，需确认）。",
			Interface:   aitableMCPInterface("delete_base"),
			Selection: contract.SelectionSpec{
				AgentSummary: "删除整个 Base 及其中的所有数据表和记录（不可逆，需确认）。",
				UseWhen:      []string{"用户明确要求永久删除整个 Base 时"},
				AvoidWhen:    []string{"只删其中一张数据表用 table delete；删记录用 record delete"},
				Examples:     []string{"dws aitable base delete --base-id <BASE_ID>"},
			},
		},
	})

	baseCopyCmd := &cobra.Command{
		Use:   "copy",
		Short: "复制 AI 表格",
		Long: `复制 AI 表格。支持完整复制或仅复制结构（不含数据）。
复制操作会创建一个新的 Base，包含原 Base 的表、字段、视图等配置。
如果选择仅复制结构（--only-struct），则不会复制实际的记录数据。

权限要求：需要对源 Base 有"阅读"权限；指定目标文件夹时，还需对该文件夹有"编辑"权限。
--base-id 支持 Base ID 或标准 Base 节点 URL。--target-folder-id 支持 dentryUuid、标准节点 URL 或 Drive 文件夹 URL；不传时复制到源 Base 所在工作区根目录。` + "\n" + AitableNavigationGuidance,
		Example: `  dws aitable base copy --base-id BASE_ID
	  dws aitable base copy --base-id BASE_ID --target-folder-id FOLDER_NODE_ID
	  dws aitable base copy --base-id BASE_ID --target-folder-id FOLDER_NODE_ID --only-struct
	  dws aitable base copy --base-id BASE_URL --target-folder-id FOLDER_URL`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "base-id"); err != nil {
				return err
			}
			baseID := mustGetFlag(cmd, "base-id")
			onlyCopyMeta, _ := cmd.Flags().GetBool("only-struct")
			toolArgs := map[string]any{
				"baseId":       baseID,
				"onlyCopyMeta": onlyCopyMeta,
			}
			if targetFolderID, _ := cmd.Flags().GetString("target-folder-id"); strings.TrimSpace(targetFolderID) != "" {
				toolArgs["targetFolderId"] = strings.TrimSpace(targetFolderID)
			}
			return ExecuteAitableNavigationResult(cmd, "copy_base", toolArgs)
		},
	}
	DeclareLeafMetadata(baseCopyCmd, LeafSpec{
		OutputRollout: output.RolloutUnifiedActive,
		Safety:        aitableSafetyCreate(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "base_copy",
				CanonicalPath:  "aitable.base_copy",
				CLIPath:        "aitable base copy",
				PrimaryCLIPath: "aitable base copy",
			},
			Description: "复制整个 Base，可选目标文件夹或仅复制结构。" + AitableNavigationGuidance,
			Result:      AitableNavigationBusinessResultSpec(),
			Interface:   aitableMCPInterface("copy_base"),
			Selection: contract.SelectionSpec{
				AgentSummary: "复制整个 Base；未指定目标时复制到源 Base 工作区根目录。" + AitableNavigationGuidance,
				UseWhen:      []string{"需要复制 AI 表格，可选指定目标文件夹或 --only-struct 时"},
				AvoidWhen:    []string{"新建空白 Base 用 base create"},
				Examples:     []string{"dws aitable base copy --base-id <BASE_ID>", "dws aitable base copy --base-id <BASE_URL> --target-folder-id <FOLDER_URL>"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "base-id", Property: "baseId", Required: boolPtr(true)},
				{Name: "target-folder-id", Property: "targetFolderId"},
				{Name: "only-struct", Property: "onlyCopyMeta"},
			},
		},
	})

	// ── table: 数据表管理 ───────────────────────────────────────

	tableCmd := newGroupCommand(&cobra.Command{Use: "table", Short: "数据表管理", RunE: groupRunE})

	tableGetCmd := &cobra.Command{
		Use:   "get",
		Short: "获取数据表",
		Long: `批量获取指定 Tables（数据表）的表级信息、字段目录与视图目录。
会返回 tables 列表；每个 table 直接包含 tableId、tableName、description、fields、views；
字段列表仅包含 fieldId、fieldName、type、description；views 仅包含 viewId、viewName、type。
若需读取字段的完整配置，请再调用 field get。`,
		Example: `  dws aitable table get --base-id BASE_ID
  dws aitable table get --base-id BASE_ID --table-ids tbl1,tbl2
  # 查询 baseId: dws aitable base list`,
		RunE: func(cmd *cobra.Command, args []string) error {
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId": baseID,
			}
			if v, _ := cmd.Flags().GetString("table-ids"); v != "" {
				toolArgs["tableIds"] = parseCSVValues(v)
			}
			return callAitableToolContext(cmd.Context(), "get_tables", toolArgs)
		},
	}
	DeclareLeafMetadata(tableGetCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "table_get",
				CanonicalPath:  "aitable.table_get",
				CLIPath:        "aitable table get",
				PrimaryCLIPath: "aitable table get",
			},
			Description: "获取数据表结构（字段+视图目录）。",
			Result:      AitableTablesNavigationResultSpec(),
			Interface:   aitableMCPInterface("get_tables"),
			Selection: contract.SelectionSpec{
				AgentSummary: "获取数据表结构（字段+视图目录）。",
				UseWhen:      []string{"需要字段 fieldId 或视图目录以继续 record/field 操作时优先 table get"},
				AvoidWhen:    []string{"只关心 Base 级 tables 列表可先 base get；字段完整配置也可用 field get"},
				Examples:     []string{"dws aitable table get --base-id BASE_ID"},
			},
		},
	})

	tableCreateCmd := &cobra.Command{
		Use:   "create",
		Short: "创建数据表",
		Long: `在指定 Base 中新建表格，并可在创建时附带初始化一批基础字段。
建表时单次最多附带 15 个字段；若 fields 为空，服务会自动补一个名为"标题"的 primaryDoc 首列。
若 tableName 与当前 Base 下已有表重名，服务会自动续号为"原名 1 / 原名 2 ..."，并在 summary 中返回当前表名。
如需添加更多字段，或在已有表中增加字段，请使用 create_fields。

--fields 参数说明：
建表时随附创建的初始字段列表，至少包含 1 个字段，单次最多 15 个。若传空数组 []，系统会自动补一个名为"标题"的 primaryDoc 首列。
建议在此处定义结构清晰的基础字段（如文本、数字、日期、单选等）；
复杂字段先核对对应 MCP 配置契约；当前生产 field create 的工具 Schema 只显式列出 config.options，其他配置不能仅凭类型枚举认定可用。

每个字段对象包含：
  fieldName（必填）: 字段名称，长度为 1～150 个 UTF-16 字符
  type（必填）: 字段类型，可选值与 config 结构详见下方字段参考
  config（可选）: 字段配置，结构因 type 而异，详见下方参考

字段类型参考（括号内为 config 键，* 表示必填，无括号表示无需 config）：
  text: 文本 | number: 数字 (formatter) | singleSelect: 单选 (options*)
  multipleSelect: 多选 (options*) | date: 日期 (formatter)
  currency: 货币 (currencyType, formatter) | user: 人员 (multiple)
  department: 部门 (multiple) | group: 群组 (multiple)
  progress: 进度 (formatter, customizeRange, min, max) | rating: 评分 (min, max, icon)
  checkbox: 勾选 | attachment: 附件 | url: 链接 | richText: 富文本
  telephone: 电话 | email: 邮件 | idCard: 身份证 | barcode: 条码
  geolocation: 地理位置 | address: 行政区域 | primaryDoc: 文档 (仅限第一列) | formula: 公式
  filterUp: 查找引用 (targetSheet*, filters*, valuesField*, aggregator*) — 只读字段，不能通过 record create/update 写入
  lookup: 关联引用 (associateField*, valuesField*, aggregator*) — 只读字段，不能通过 record create/update 写入
  unidirectionalLink: 单向关联 (linkedTableId*, multiple)
  bidirectionalLink: 双向关联 (linkedTableId*, multiple)
  creator/lastModifier/createdTime/lastModifiedTime: 系统字段

config 结构参考：
  formatter（number）: INT|FLOAT_1|FLOAT_2|FLOAT_3|FLOAT_4|THOUSAND|THOUSAND_FLOAT|PERCENT|PERCENT_FLOAT
  formatter（date）: YYYY-MM-DD | YYYY-MM-DD HH:mm | YYYY-MM-DD HH:mm:ss | YYYY/MM/DD | YYYY/MM/DD HH:mm
  formatter（currency）: 可省略（默认 FLOAT_2）；若需指定小数位可用 INT|FLOAT_1|FLOAT_2|FLOAT_3|FLOAT_4
  formatter（progress）: 固定填 "PERCENT"
  currencyType（currency）: CNY|HKD|USD|EUR|GBP|MOP|VND|JPY|KRW|AED|AUD|BRL|CAD|CHF|INR|IDR|MXN|MYR|PHP|PLN|RUB|SGD|THB|TRY|TWD
  options（singleSelect/multipleSelect）: [{"name":"选项名"}, ...] — id 由系统生成，创建时只需传 name；更新时已有选项建议回传原 id
  multiple（user/department/group/unidirectionalLink/bidirectionalLink）: true（多选，默认）| false（单选）
  progress: {"formatter":"PERCENT"} | 自定义范围: {"formatter":"PERCENT","min":0,"max":1,"customizeRange":true}
  rating: {"min":1,"max":5,"icon":"star"} — max 范围 1~10
  formula: {"formula":"[单价] * [数量]"} — 使用 AI 表格公式字符串格式，方括号内填写表内字段名
  filterUp: {"targetSheet":"<目标表ID>","filters":[{"fieldId":"<目标表字段ID>","operator":"equal|contain","value":"常量值","currentSheetFieldId":"<本表字段ID>","link":"AND|OR"}],"valuesField":"<目标表字段ID>","aggregator":"SUM|AVERAGE|COUNT|MAX|MIN|CONCATENATE"}
    filters 说明：operator 仅支持 equal/contain；value 与 currentSheetFieldId 二选一（value=常量匹配，currentSheetFieldId=按本表字段动态匹配）；link 为多条件逻辑（AND/OR），单条件可省略，多条件必须统一
  lookup: {"associateField":"<关联字段ID>","valuesField":"<目标字段ID>","aggregator":"SUM|AVERAGE|COUNT|MAX|MIN|CONCATENATE"}
  unidirectionalLink/bidirectionalLink: {"linkedTableId":"<tableId>","multiple":true} — 反向关联端由系统自动创建，MCP 对外协议无需额外参数

已知边界：
  formula 字段依赖服务端支持；生产 create_fields 的工具 Schema 尚未显式列出 config.formula，不能据创建回执认定表达式已生效。建表的 config 与单独建字段的 config 契约不同；必须独立读回表达式及计算值。
  关联字段创建对底层主键约束严格；即使已传 linkedTableId，也可能因下游返回"主键不存在不允许创建关联字段"而失败。

示例：
  [{"fieldName":"任务名称","type":"text"},
   {"fieldName":"优先级","type":"singleSelect","config":{"options":[{"name":"高"},{"name":"中"},{"name":"低"}]}},
   {"fieldName":"截止日期","type":"date","config":{"formatter":"YYYY-MM-DD"}},
   {"fieldName":"负责人","type":"user","config":{"multiple":false}}]`,
		Example: `  dws aitable table create --base-id BASE_ID --name "任务表" \
    --fields '[{"fieldName":"任务名称","type":"text"},{"fieldName":"优先级","type":"singleSelect","config":{"options":[{"name":"高"},{"name":"中"},{"name":"低"}]}}]'
  # 查询 baseId: dws aitable base list`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "base-id", "name"); err != nil {
				return err
			}
			fieldsStr := mustGetFlag(cmd, "fields")
			fields, err := parseFieldsJSON(fieldsStr)
			if err != nil {
				return err
			}
			if err := validateAitableFieldDefinitions(fields); err != nil {
				return err
			}
			baseID, _ := mustFlagOrFallback(cmd, "base-id", "base")
			toolArgs := map[string]any{
				"baseId":    baseID,
				"tableName": flagOrFallback(cmd, "name", "table-name"),
				"fields":    fields,
			}
			if v, _ := cmd.Flags().GetString("description"); v != "" {
				toolArgs["description"] = v
			}
			return callAitableCreateWithWait(cmd, "create_table", toolArgs, fields)
		},
	}
	tableCreateCmd.Long += "\n\n" + aitableCreateWaitHelp
	DeclareLeafMetadata(tableCreateCmd, LeafSpec{
		Safety: aitableSafetyCreate(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "table_create",
				CanonicalPath:  "aitable.table_create",
				CLIPath:        "aitable table create",
				PrimaryCLIPath: "aitable table create",
			},
			Description: "在 Base 下创建数据表（可带 fields，空数组会补标题列）。",
			Result:      AitableObjectNavigationResultSpec(),
			Interface:   aitableMCPInterface("create_table"),
			Selection: contract.SelectionSpec{
				AgentSummary: "在 Base 下创建数据表（可带 fields，空数组会补标题列）。",
				UseWhen:      []string{"需要在已有 Base 中新建一张数据表时"},
				AvoidWhen:    []string{"新建整个 Base 用 base create；只加字段用 field create"},
				Examples:     []string{"dws aitable table create --base-id <BASE_ID> --name \"任务\" --fields '[]'"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "name", Property: "tableName"},
				{Name: "description", Property: "description"},
			},
		},
	})

	tableUpdateCmd := &cobra.Command{
		Use:   "update",
		Short: "更新数据表",
		Long: `更新指定 Table（数据表）的名称、备注说明、行命名规则。
--name / --description / --record-name-key 至少传一项；三者可同时使用。

--record-name-key（行命名规则）取值是固定枚举键，不是字段 ID。常用值：
  ji_lu / project / task / event / question / customer / order /
  contact / item / issue / ticket / candidate / opportunity / meeting / member / okr 等
完整枚举集合较大，由服务端校验；传非法 key 会被拒。`,
		Example: `  dws aitable table update --base-id BASE_ID --table-id TABLE_ID --name "新表名"
  dws aitable table update --base-id BASE_ID --table-id TABLE_ID --description "项目阶段任务表"
  dws aitable table update --base-id BASE_ID --table-id TABLE_ID --record-name-key task
  dws aitable table update --base-id BASE_ID --table-id TABLE_ID --name "客户" --record-name-key customer
  # 查询 baseId: dws aitable base list
  # 查询 tableId: dws aitable table get --base-id <baseId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id"); err != nil {
				return err
			}
			name, _ := cmd.Flags().GetString("name")
			desc, _ := cmd.Flags().GetString("description")
			rnKey, _ := cmd.Flags().GetString("record-name-key")
			if name == "" && desc == "" && rnKey == "" {
				return fmt.Errorf("--name / --description / --record-name-key 至少指定一项")
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":  baseID,
				"tableId": mustGetFlag(cmd, "table-id"),
			}
			if name != "" {
				toolArgs["newTableName"] = name
			}
			if desc != "" {
				toolArgs["description"] = desc
			}
			if rnKey != "" {
				toolArgs["recordNameKey"] = rnKey
			}
			return callAitableToolContext(cmd.Context(), "update_table", toolArgs)
		},
	}
	DeclareLeafMetadata(tableUpdateCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "table_update",
				CanonicalPath:  "aitable.table_update",
				CLIPath:        "aitable table update",
				PrimaryCLIPath: "aitable table update",
			},
			Description: "重命名数据表。",
			Interface:   aitableMCPInterface("update_table"),
			Selection: contract.SelectionSpec{
				AgentSummary: "重命名数据表。",
				UseWhen:      []string{"需要修改数据表名称时"},
				AvoidWhen:    []string{"改字段用 field update；删表用 table delete；调字段顺序用 view update visibleFieldIds"},
				Examples:     []string{"dws aitable table update --base-id <BASE_ID> --table-id <TABLE_ID> --name \"新表名\""},
			},
			Parameters: []contract.ParamDecl{
				{Name: "name", Property: "newTableName"},
			},
		},
	})

	tableDeleteCmd := &cobra.Command{
		Use:   "delete",
		Short: "删除数据表",
		Long: `删除指定 tableId 的整张数据表及其记录和视图（不可逆，高风险）。
调用前请先通过 get_base / get_tables 确认目标表 ID 与名称。
当前允许删除 Base 中最后一张表；执行前请确认你的目标不是误删整个 Base 的最后一份表结构。`,
		Example: `  dws aitable table delete --base-id BASE_ID --table-id TABLE_ID --yes
  # 查询 baseId: dws aitable base list
  # 查询 tableId: dws aitable table get --base-id <baseId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id"); err != nil {
				return err
			}
			tableID := mustGetFlag(cmd, "table-id")
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":  baseID,
				"tableId": tableID,
				"confirm": true,
			}
			if v, _ := cmd.Flags().GetString("reason"); v != "" {
				toolArgs["reason"] = v
			}
			return callAitableToolContext(cmd.Context(), "delete_table", toolArgs)
		},
	}
	DeclareLeafMetadata(tableDeleteCmd, LeafSpec{
		Safety: aitableSafetyDestructive(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "table_delete",
				CanonicalPath:  "aitable.table_delete",
				CLIPath:        "aitable table delete",
				PrimaryCLIPath: "aitable table delete",
			},
			Description: "删除指定数据表及其记录和视图（不可逆，需确认）。",
			Interface:   aitableMCPInterface("delete_table"),
			Selection: contract.SelectionSpec{
				AgentSummary: "删除指定数据表及其记录和视图（不可逆，需确认）。",
				UseWhen:      []string{"用户明确要求删除整张数据表时"},
				AvoidWhen:    []string{"只删字段用 field delete；只删记录用 record delete"},
				Examples:     []string{"dws aitable table delete --base-id <BASE_ID> --table-id <TABLE_ID>"},
			},
		},
	})

	// ── field: 字段管理 ─────────────────────────────────────────

	fieldCmd := newGroupCommand(&cobra.Command{Use: "field", Short: "字段管理", RunE: groupRunE})

	fieldGetCmd := &cobra.Command{
		Use:   "get",
		Short: "获取字段详情",
		Long: `批量获取指定字段的详细信息，包括 fieldId、名称、类型、description 以及类型相关完整配置（如格式化、选项等）。
传 fieldIds 时单次最多获取 10 个字段；若需更多字段，请拆分多次调用。
适用于在 table get 拿到字段目录后，按需展开少量字段的完整配置，避免大 options 字段放大 table get 返回值。

必填参数：
--table-id (必填)：表格 ID，必须先通过 dws aitable table get --base-id <baseId> 获取 tableId
--base-id (必填)：Base ID，可通过 dws aitable base list 或 dws aitable base search 获取`,
		Example: `  dws aitable field get --base-id BASE_ID --table-id TABLE_ID
  dws aitable field get --base-id BASE_ID --table-id TABLE_ID --field-ids fld1,fld2
  # 查询 baseId: dws aitable base list
  # 查询 tableId: dws aitable table get --base-id <baseId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":  baseID,
				"tableId": mustGetFlag(cmd, "table-id"),
			}
			if v, _ := cmd.Flags().GetString("field-ids"); v != "" {
				toolArgs["fieldIds"] = parseCSVValues(v)
			}
			return callAitableToolContext(cmd.Context(), "get_fields", toolArgs)
		},
	}
	DeclareLeafMetadata(fieldGetCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "field_get",
				CanonicalPath:  "aitable.field_get",
				CLIPath:        "aitable field get",
				PrimaryCLIPath: "aitable field get",
			},
			Description: "获取字段完整配置。",
			Interface:   aitableMCPInterface("get_fields"),
			Selection: contract.SelectionSpec{
				AgentSummary: "获取字段完整配置。",
				UseWhen:      []string{"需要字段类型/config（选项、公式等）详情时"},
				AvoidWhen:    []string{"表级字段目录也可用 table get；创建字段用 field create；不可用本命令改类型"},
				Examples:     []string{"dws aitable field get --base-id <BASE_ID> --table-id <TABLE_ID>"},
			},
		},
	})

	fieldCreateCmd := &cobra.Command{
		Use:   "create",
		Short: "创建字段",
		Long: `在已有表格中批量新增字段。适用于建表后补充基础字段；复杂字段的可用配置受下方 MCP 契约边界限制。
单次最多创建 15 个字段；若超过该数量，请拆分多次调用。
允许部分成功，返回结果会逐项说明每个字段是否创建成功；失败项会返回 reason 说明失败原因。
系统会按数组顺序依次创建，返回结果顺序与入参保持一致，并逐项标明成功/失败状态。

每个字段对象包含：
  fieldName（必填）: 字段名称，长度为 1～150 个 UTF-16 字符
  type（必填）: text|number|singleSelect|multipleSelect|date|currency|user|department|group|progress|rating|checkbox|attachment|url|richText|telephone|email|idCard|barcode|geolocation|address|primaryDoc|formula|filterUp|lookup|unidirectionalLink|bidirectionalLink|creator|lastModifier|createdTime|lastModifiedTime；object 仅用于已支持的 builtin 模板（如快递/OCR），不作为任意普通字段类型。
  config（可选）: 当前生产 MCP create_fields 的工具 Schema 只显式列出 options，格式 {"options":[{"name":"选项名"}]}，适用于 singleSelect/multipleSelect。
    公式 config.formula、数字/日期 formatter、关联 linkedTableId 等非 options 配置尚需核对服务端完整契约与发布；CLI 原样透传 config 不代表网关或服务端已支持。不要重复试写或把回执中的 fieldId 当作配置已生效。
    字段类型枚举不等于当前 MCP 支持该类型的全部配置；table create 使用独立契约。
  aiConfig（可选）: AI 字段配置，原样交给 MCP 校验与转换。配置插件须已在目标 MCP 部署。
    - 内置插件：type="builtin"、pluginId、formData、referFieldIds；可选 autoRecompute，不要求 prompt/outputType。
    - 通用 AI 的 outputType（必填）: text|select|multiSelect|number|currency|image|video
    - 通用 AI 的 prompt（必填）: [{"type":"text","value":"..."}, {"type":"fieldRef","fieldId":"..."}]
    - imageConfig（可选）: outputType=image 时可用，配置 resolution 和 aiGeneratedWatermark
    - videoConfig（可选）: outputType=video 时可用，配置 aspectRatio、resolution、duration
    - autoRecompute（可选）: 引用字段变化后是否自动重算
    - enableThinking（可选）: 是否启用深度思考
    - enableWebSearch（可选）: 是否启用联网搜索`,
		Example: `  dws aitable field create --base-id BASE_ID --table-id TABLE_ID \
    --fields '[{"fieldName":"状态","type":"singleSelect","config":{"options":[{"name":"待办"},{"name":"进行中"},{"name":"已完成"}]}}]'
  dws aitable field create --base-id BASE_ID --table-id TABLE_ID --name "优先级" --type singleSelect --config '{"options":[{"name":"高"},{"name":"低"}]}'
  # 查询 baseId: dws aitable base list
  # 查询 tableId: dws aitable table get --base-id <baseId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id"); err != nil {
				return err
			}

			var fields []any
			fieldsStr, _ := cmd.Flags().GetString("fields")
			name, _ := cmd.Flags().GetString("name")
			typ, _ := cmd.Flags().GetString("type")

			// Resolve aliases: --field-name → --name, --field-type → --type
			if name == "" {
				if alias, _ := cmd.Flags().GetString("field-name"); alias != "" {
					name = alias
				}
			}
			if typ == "" {
				if alias, _ := cmd.Flags().GetString("field-type"); alias != "" {
					typ = alias
				}
			}

			if fieldsStr != "" {
				var err error
				fields, err = parseFieldsJSON(fieldsStr)
				if err != nil {
					return err
				}
			} else if name != "" && typ != "" {
				field := map[string]any{
					"fieldName": name,
					"type":      typ,
				}
				cfg, _ := cmd.Flags().GetString("config")
				optionsStr, _ := cmd.Flags().GetString("options")
				if cfg != "" {
					configMap, err := parseAitableJSONObjectFlag("config", cfg, false)
					if err != nil {
						return err
					}
					if optionsStr != "" {
						var optionsArr []any
						if err := json.Unmarshal([]byte(optionsStr), &optionsArr); err != nil {
							return fmt.Errorf("--options JSON parse failed: %w\n  hint: options must be a JSON array like '[{\"name\":\"高\"},{\"name\":\"低\"}]'", err)
						}
						configMap["options"] = optionsArr
					}
					field["config"] = configMap
				} else if optionsStr != "" {
					var optionsArr []any
					if err := json.Unmarshal([]byte(optionsStr), &optionsArr); err != nil {
						return fmt.Errorf("--options JSON parse failed: %w\n  hint: options must be a JSON array like '[{\"name\":\"高\"},{\"name\":\"低\"}]'", err)
					}
					field["config"] = map[string]any{"options": optionsArr}
				}
				if aiCfg, _ := cmd.Flags().GetString("ai-config"); aiCfg != "" {
					aiConfig, err := parseAitableJSONObjectFlag("ai-config", aiCfg, false)
					if err != nil {
						return err
					}
					field["aiConfig"] = aiConfig
				}
				fields = []any{field}
			} else {
				return fmt.Errorf("must specify either --fields OR both --name and --type")
			}
			if err := validateAitableFieldDefinitions(fields); err != nil {
				return err
			}

			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			return callAitableCreateWithWait(cmd, "create_fields", map[string]any{
				"baseId":  baseID,
				"tableId": mustGetFlag(cmd, "table-id"),
				"fields":  fields,
			}, fields)
		},
	}
	fieldCreateCmd.Long += "\n\n" + aitableCreateWaitHelp + "\n未使用 --wait 时，success 表示创建回执，不代表字段已可读；verificationStatus=pending/unknown 需只读核对。"
	fieldCreateCmd.Long += "\n返回携带 Web 对象定位参数的 url/links；实际定位由 Web 页面处理，链接不代表写后核验完成。"
	DeclareLeafMetadata(fieldCreateCmd, LeafSpec{
		Safety: aitableSafetyCreate(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "field_create",
				CanonicalPath:  "aitable.field_create",
				CLIPath:        "aitable field create",
				PrimaryCLIPath: "aitable field create",
			},
			Description: "创建字段（单字段或批量，单次最多 15 个）。 返回携带目标标识的对象访问链接；实际定位由 Web 页面处理。",
			Result:      aitableNavigationResultSpec(true),
			Interface:   aitableMCPInterface("create_fields"),
			Selection: contract.SelectionSpec{
				AgentSummary: "创建字段（单字段或批量，单次最多 15 个）。",
				UseWhen:      []string{"需要在已有表中新增一列或多列字段，或按已发现的内置插件配置创建 AI 字段时"},
				AvoidWhen:    []string{"改字段名/配置用 field update（不可改类型）；删字段用 field delete；调列顺序用 view update"},
				Examples:     []string{"dws aitable field create --base-id <BASE_ID> --table-id <TABLE_ID> --name \"状态\" --type singleSelect"},
			},
			// Agent may still use --name/--type as a single-field path.
			Parameters: []contract.ParamDecl{
				{Name: "fields", Required: boolPtr(true), InterfaceType: "array"},
				{Name: "ai-config", Description: aitableBuiltinAIConfigDescription},
			},
		},
	})

	fieldUpdateCmd := &cobra.Command{
		Use:   "update",
		Short: "更新字段",
		Long: `更新指定字段的名称、说明、字段配置或 AI 配置。不可变更字段类型（type 不可修改）。
newFieldName、description、config、aiConfig 至少传入一项。
内置 AI 使用 aiConfig.type="builtin"、pluginId、formData、referFieldIds 和可选 autoRecompute；不要求通用 AI 的 prompt/outputType。CLI 原样透传，由 MCP 校验和转换。
verificationStatus=pending 仅表示待核实，继续只读 field get 核对，不重放写入。

注意：更新 singleSelect/multipleSelect 的 options 时，需传入完整列表（含已有选项），
系统以新列表整体覆盖，不是追加。为避免已有单元格因 option id 变化而丢数据，
更新时已有选项应尽量回传原 id；新增选项无需传 id。
如果请求中传入的 option id 在当前字段配置中不存在，系统会丢弃该 id，并按新增选项处理；
若 id 合法但 name 改了，属于正常更新，会保留该 id。`,
		Example: `  dws aitable field update --base-id BASE_ID --table-id TABLE_ID --field-id FIELD_ID --name "新字段名"
  dws aitable field update --base-id BASE_ID --table-id TABLE_ID --field-id FIELD_ID --config '{"options":[{"name":"A"},{"name":"B"}]}'
  dws aitable field update --base-id BASE_ID --table-id TABLE_ID --field-id FIELD_ID --ai-config '{"outputType":"text","prompt":[{"type":"text","value":"请总结"}]}'
  # 查询 baseId: dws aitable base list
  # 查询 tableId: dws aitable table get --base-id <baseId>
  # 查询 fieldId: dws aitable field get --base-id <baseId> --table-id <tableId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "field-id"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":  baseID,
				"tableId": mustGetFlag(cmd, "table-id"),
				"fieldId": mustGetFlag(cmd, "field-id"),
			}
			if v, _ := cmd.Flags().GetString("name"); v != "" {
				if err := aitableprotocol.ValidateFieldName(v); err != nil {
					return fmt.Errorf("--name: %w", err)
				}
				toolArgs["newFieldName"] = v
			}
			if cmd.Flags().Changed("description") {
				toolArgs["description"], _ = cmd.Flags().GetString("description")
			}
			if v, _ := cmd.Flags().GetString("config"); v != "" {
				config, err := parseAitableJSONObjectFlag("config", v, false)
				if err != nil {
					return err
				}
				toolArgs["config"] = config
			}
			if v, _ := cmd.Flags().GetString("ai-config"); v != "" {
				aiConfig, err := parseAitableJSONObjectFlag("ai-config", v, false)
				if err != nil {
					return err
				}
				toolArgs["aiConfig"] = aiConfig
			}
			if _, ok := toolArgs["newFieldName"]; !ok && !cmd.Flags().Changed("description") {
				if _, ok := toolArgs["config"]; !ok {
					if _, ok := toolArgs["aiConfig"]; !ok {
						return fmt.Errorf("must specify at least one of --name, --description, --config, --ai-config")
					}
				}
			}
			return callAitableToolContext(cmd.Context(), "update_field", toolArgs)
		},
	}
	fieldUpdateCmd.Long += "\n返回携带 Web 对象定位参数的 url/links；实际定位由 Web 页面处理，链接不代表写后核验完成。"
	DeclareLeafMetadata(fieldUpdateCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "field_update",
				CanonicalPath:  "aitable.field_update",
				CLIPath:        "aitable field update",
				PrimaryCLIPath: "aitable field update",
			},
			Description: "更新字段名或配置（不可变更字段类型）。 返回携带目标标识的对象访问链接；实际定位由 Web 页面处理。",
			Result:      aitableNavigationResultSpec(false),
			Interface:   aitableMCPInterface("update_field"),
			Selection: contract.SelectionSpec{
				AgentSummary: "更新字段名或配置（不可变更字段类型）。",
				UseWhen:      []string{"需要重命名字段、改选项/公式或更新已确认的内置/通用 AI 配置，且字段类型不变时"},
				AvoidWhen:    []string{"换类型需删重建；删除用 field delete；新增用 field create"},
				Examples:     []string{"dws aitable field update --base-id <BASE_ID> --table-id <TABLE_ID> --field-id <FIELD_ID> --name \"新字段名\""},
			},
			Parameters: []contract.ParamDecl{
				{Name: "name", Property: "newFieldName"},
				{Name: "description", Property: "description", InterfaceType: "string"},
				{Name: "ai-config", Property: "aiConfig", Description: aitableBuiltinAIConfigDescription},
			},
		},
	})

	fieldSearchOptionsCmd := &cobra.Command{
		Use:   "search-options",
		Short: "搜索单选/多选字段的选项",
		Long: `搜索指定单选/多选字段的 options 列表，支持按关键词模糊匹配（大小写不敏感、contains 模式）。
目标字段必须是 singleSelect 或 multipleSelect 类型，否则返回错误。
不传 --keyword 时返回该字段全部 options。
适用于 options 较多时按关键词缩小范围，避免通过 field get 拉取完整字段配置。
若需读取字段的完整配置（含 options 之外的属性），请使用 field get。`,
		Example: `  dws aitable field search-options --base-id BASE_ID --table-id TABLE_ID --field-id FIELD_ID
  dws aitable field search-options --base-id BASE_ID --table-id TABLE_ID --field-id FIELD_ID --keyword 已完成
  dws aitable field search-options --base-id BASE_ID --table-id TABLE_ID --field-id FIELD_ID --limit 100
  # 查询 baseId: dws aitable base list
  # 查询 tableId: dws aitable table get --base-id <baseId>
  # 查询 fieldId: dws aitable field get --base-id <baseId> --table-id <tableId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "field-id"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":  baseID,
				"tableId": mustGetFlag(cmd, "table-id"),
				"fieldId": mustGetFlag(cmd, "field-id"),
			}
			if v, _ := cmd.Flags().GetString("keyword"); v != "" {
				toolArgs["keyword"] = v
			}
			if v, _ := cmd.Flags().GetInt("limit"); v > 0 {
				toolArgs["limit"] = v
			}
			return callMCPToolContext(cmd.Context(), "search_field_options", toolArgs)
		},
	}
	DeclareLeafMetadata(fieldSearchOptionsCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "field_search_options",
				CanonicalPath:  "aitable.field_search_options",
				CLIPath:        "aitable field search-options",
				PrimaryCLIPath: "aitable field search-options",
			},
			Description: "搜索单选/多选字段的选项。",
			Interface:   aitableMCPInterface("search_field_options"),
			Selection: contract.SelectionSpec{
				AgentSummary: "搜索单选/多选字段的选项。",
				UseWhen:      []string{"需要模糊查找 singleSelect/multipleSelect 选项值时"},
				AvoidWhen:    []string{"非选项字段不要用；改选项配置用 field update"},
				Examples:     []string{"dws aitable field search-options --base-id <BASE_ID> --table-id <TABLE_ID> --field-id <FIELD_ID> --keyword \"进行中\""},
			},
		},
	})

	fieldDeleteCmd := &cobra.Command{
		Use:   "delete",
		Short: "删除字段",
		Long: `删除指定 Table 中的一个字段（Field），删除操作不可逆。禁止删除主字段，且禁止删除最后一个字段

此操作不可逆，会永久删除字段及其所有数据。
必须提供准确的 baseId、tableId 和 fieldId，不得使用名称代替 ID。
若字段不存在或无权限，将返回错误。`,
		Example: `  dws aitable field delete --base-id BASE_ID --table-id TABLE_ID --field-id FIELD_ID --yes
  # 查询 baseId: dws aitable base list
  # 查询 tableId: dws aitable table get --base-id <baseId>
  # 查询 fieldId: dws aitable field get --base-id <baseId> --table-id <tableId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "field-id"); err != nil {
				return err
			}
			fieldID := mustGetFlag(cmd, "field-id")
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			return callAitableToolContext(cmd.Context(), "delete_field", map[string]any{
				"baseId":  baseID,
				"tableId": mustGetFlag(cmd, "table-id"),
				"fieldId": fieldID,
				"confirm": true,
			})
		},
	}
	DeclareLeafMetadata(fieldDeleteCmd, LeafSpec{
		Safety: aitableSafetyDestructive(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "field_delete",
				CanonicalPath:  "aitable.field_delete",
				CLIPath:        "aitable field delete",
				PrimaryCLIPath: "aitable field delete",
			},
			Description: "删除字段（不可逆，需确认）。",
			Interface:   aitableMCPInterface("delete_field"),
			Selection: contract.SelectionSpec{
				AgentSummary: "删除字段（不可逆，需确认）。",
				UseWhen:      []string{"用户明确要求删除某列字段时"},
				AvoidWhen:    []string{"隐藏表单题目用 form field hide；调视图可见列用 view update"},
				Examples:     []string{"dws aitable field delete --base-id <BASE_ID> --table-id <TABLE_ID> --field-id <FIELD_ID>"},
			},
		},
	})

	fieldRunAICmd := &cobra.Command{
		Use:   "run-ai",
		Short: "提交 AI 字段运行任务（异步）",
		Long: `触发一个或多个 AI 字段的运行任务。单次最多 10 个字段、500 条记录。
省略 --record-ids 时会整列运行；传入时仅运行指定记录。
该命令只提交任务，不等待 AI 计算完成。逐字段 status 的含义：
- submitted：仅在返回真实非空 taskId 时确认受理，不证明计算完成。
- conflict：仅表示服务端明确返回的结构化幂等冲突，不将其他异常归为冲突。
- failed：明确拒绝提交；unknown：是否受理未知，保留回执，禁止自动重新触发。
返回的文档链接可用于查看进度和结果。已有单元格非空、固定等待结束均不能证明本轮完成；
本轮任务的终态与目标记录结果可读需要独立核验。`,
		Example: `  dws aitable field run-ai --base-id BASE_ID --table-id TABLE_ID --field-ids fldAI1,fldAI2
  dws aitable field run-ai --base-id BASE_ID --table-id TABLE_ID --field-ids fldAI --record-ids rec1,rec2`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "field-ids"); err != nil {
				return err
			}
			fieldIDs := parseCSVValues(mustGetFlag(cmd, "field-ids"))
			if len(fieldIDs) == 0 || len(fieldIDs) > 10 {
				return fmt.Errorf("--field-ids 必须包含 1～10 个字段 ID，got %d", len(fieldIDs))
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":   baseID,
				"tableId":  mustGetFlag(cmd, "table-id"),
				"fieldIds": fieldIDs,
			}
			if raw, _ := cmd.Flags().GetString("record-ids"); raw != "" {
				recordIDs := parseCSVValues(raw)
				if len(recordIDs) == 0 || len(recordIDs) > 500 {
					return fmt.Errorf("--record-ids 必须包含 1～500 个记录 ID，got %d", len(recordIDs))
				}
				toolArgs["recordIds"] = recordIDs
			}
			return callAitableToolContext(cmd.Context(), "run_ai_field", toolArgs)
		},
	}
	DeclareLeafMetadata(fieldRunAICmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID: "aitable", Name: "field_run_ai", CanonicalPath: "aitable.field_run_ai",
				CLIPath: "aitable field run-ai", PrimaryCLIPath: "aitable field run-ai",
			},
			Description: "提交 AI 字段运行任务；submitted 必须有真实非空 taskId，仅证明受理，不证明本轮计算完成。",
			Interface:   aitableMCPInterface("run_ai_field"),
			Result:      aitableRunAIFieldResultSpec(),
			Selection: contract.SelectionSpec{
				AgentSummary: "异步提交 AI 字段任务，按字段保留 submitted/conflict/failed/unknown；submitted 需真实非空 taskId，仅证明受理。",
				UseWhen:      []string{"用户明确要求新触发整列 AI 字段，或指定记录的 AI 字段运行任务时；省略 record-ids 会整列运行"},
				AvoidWhen: []string{
					"只查询已有任务进度、等待本轮结果或恢复受理未知的提交时，不重新触发 run-ai；unknown 保留回执并只读核验",
					"普通公式重算不使用；已有单元格非空或固定等待结束均不能证明本轮 AI 任务完成，需核验本轮终态与目标结果可读",
				},
				Examples: []string{"dws aitable field run-ai --base-id <BASE_ID> --table-id <TABLE_ID> --field-ids <FIELD_ID>"},
			},
		},
	})

	// ── record: 记录管理 ────────────────────────────────────────

	recordCmd := newGroupCommand(&cobra.Command{Use: "record", Short: "记录管理", RunE: groupRunE})

	recordQueryCmd := &cobra.Command{
		Use:   "query",
		Short: "获取行记录",
		Long: `查询指定表格中的记录，支持两种模式：
- 按 ID 取：传入 --record-ids（单次最多 100 个），直接获取指定记录。忽略 filters 和 sort。
- 条件查：通过 --filters 过滤、--sort 排序、--cursor 分页遍历全表。
两种模式均可通过 --field-ids（单次最多 100 个）限制返回字段以节省 token。
--all 输出 data.complete、data.stopReason 和 data.warnings。接近命令时限时保留已读页。只有实际返回有效续页游标时才可继续。

重要说明（公式、引用、关联字段）：
默认情况下，公式字段（formula）、引用字段（lookup）、关联字段（association）不会返回数据。
如需返回这些字段的值，必须在 --field-ids 参数中显式指定这些字段的列 ID。
例如：--field-ids "fldTextId,fldFormulaId,fldLookupId,fldAssocId"

--filters 结构（最外层必须是并列关系 and 或 or）：
{"operator":"and","operands":[{"operator":"<op>","operands":["<fieldId>","<value>"]}]}
  操作符：eq(等于) ne(不等于) exist(有值) un_exist(为空)
          lt gt lte gte(数值比较) contain exclusive(文本)
          all_of any_of none_of(多选)
          date_eq before after not_before not_after(日期)
  注意：查询指定数据前必须先用 field get（不加 --field-ids）完整读一遍表头，
        拿到所有字段的 fieldId/name/type/config，先确定用户条件对应哪个字段，
        再按该字段类型解析值并传入查询条件；禁止跳过读表头凭猜测选字段。
  注意：singleSelect/multipleSelect 过滤前必须先通过 field get 或 field search-options 唯一解析，filter 传稳定 option ID；multipleSelect 的比较值必须传 option ID 数组。
  注意：人员、部门、群组字段禁止直接传姓名、部门名或群名。必须先分别调用
        dws aisearch person --keyword "<姓名>" --dimension name、
        dws contact +resolve-dept --name "<部门名>"、
        dws chat +chat-search --query "<群名>"
        唯一解析 userId、deptId、openConversationId，再按字段协议传结构化 ID 数组，
        例如 [{"userId":"u1"}]、[{"departmentId":"d1"}]、[{"cid":"cid1"}]；零命中或多命中必须先消歧。
  注意：date 日期字段 只能用 date_eq/before/after/not_before/not_after，值传日期串(如 "2026-05-22")；
        通用 eq/gte/lte/contain 对日期字段无效会返回 0 条；不支持区间(date_between)和相对(from_now)，
        范围用 not_before+not_after 组合。不要传 view update filter 使用的 relative/exact 日期 Scheme。

分页说明：普通扫描某页恰好返回 limit 条时可能带 nextCursor；用它续页后若查询成功且 records=[]、nextCursor 为空，这是正常末页，不是异常或漏查。成功空页若 nextCursor 非空则继续，nextCursor 为空则正常完成。
若返回 INVALID_CURSOR 或 CURSOR_SNAPSHOT_CHANGED，必须丢弃旧累计结果和游标，不传 --cursor 从第一页重查；CURSOR_SNAPSHOT_UNAVAILABLE 需先等待服务修复；CURSOR_OFFSET_LIMIT 表示排序 offset 已达上限（100000），须先收窄 --filters（或改用 --record-ids/分段条件）再从第一页重查，直接重查会再次触顶。不会自动重跑整条命令或其中的写入步骤。

--sort 结构：[{"fieldId":"<fieldId>","direction":"asc|desc"}]
  示例：[{"fieldId":"fldPriorityId","direction":"asc"},{"fieldId":"fldDueDateId","direction":"desc"}]
  注意：排序方向字段必须使用 direction（值为 asc 或 desc）`,
		Example: `  dws aitable record query --base-id BASE_ID --table-id TABLE_ID
  dws aitable record query --base-id BASE_ID --table-id TABLE_ID --record-ids rec1,rec2
  dws aitable record query --base-id BASE_ID --table-id TABLE_ID --filters '{"operator":"and","operands":[{"operator":"eq","operands":["fld_user",[{"userId":"u1"}]]}]}'
  dws aitable record query --base-id BASE_ID --table-id TABLE_ID --query "关键词" --limit 50
  dws aitable record query --base-id BASE_ID --table-id TABLE_ID --field-ids "fldTextId,fldFormulaId,fldLookupId"
  # 查询 baseId: dws aitable base list
  # 查询 tableId: dws aitable table get --base-id <baseId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id"); err != nil {
				return err
			}
			tableID := mustGetFlag(cmd, "table-id")

			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":  baseID,
				"tableId": tableID,
			}
			if v, _ := cmd.Flags().GetString("record-ids"); v != "" {
				toolArgs["recordIds"] = parseCSVValues(v)
			}
			if v, _ := cmd.Flags().GetString("field-ids"); v != "" {
				toolArgs["fieldIds"] = parseCSVValues(v)
			}
			if v, _ := cmd.Flags().GetString("filters"); v != "" {
				parsed, err := aitableprotocol.ParseRecordFilters(v)
				if err != nil {
					return apperrors.NewValidation(err.Error())
				}
				toolArgs["filters"] = parsed
			}
			if v, _ := cmd.Flags().GetString("sort"); v != "" {
				var sortArr []map[string]any
				if err := json.Unmarshal([]byte(v), &sortArr); err != nil {
					return apperrors.NewValidation(fmt.Sprintf("--sort must be a valid JSON array of objects: %v", err))
				}
				if sortArr == nil {
					return apperrors.NewValidation("--sort must be a JSON array of objects, got null")
				}
				// 兼容处理：用户传 "order" 时自动转为 "direction"
				for i := range sortArr {
					if val, ok := sortArr[i]["order"]; ok {
						if _, hasDirection := sortArr[i]["direction"]; !hasDirection {
							sortArr[i]["direction"] = val
							delete(sortArr[i], "order")
						}
					}
				}
				toolArgs["sort"] = sortArr
			}
			if v, _ := cmd.Flags().GetString("query"); v != "" {
				toolArgs["keyword"] = v
			} else if v, _ := cmd.Flags().GetString("keyword"); v != "" {
				toolArgs["keyword"] = v
			}
			if v, _ := cmd.Flags().GetInt("limit"); v > 0 {
				toolArgs["limit"] = v
			} else if v, _ := cmd.Flags().GetInt("page-size"); v > 0 {
				// --page-size is a hidden alias for --limit
				toolArgs["limit"] = v
			}
			if v, _ := cmd.Flags().GetString("cursor"); v != "" {
				toolArgs["cursor"] = v
			}

			if cmd.Flags().Changed("view-id") {
				viewID, _ := cmd.Flags().GetString("view-id")
				if deps.Caller.DryRun() {
					return deps.Out.PrintJSON(map[string]any{"dry_run": true, "executed": false, "viewId": viewID, "plan": []string{"get_views: validate exact identity and compile filter/sort", "query_records: apply compiled view defaults"}, "arguments": toolArgs})
				}
				toolArgs, err = AITableQueryWithView(cmd.Context(), toolArgs, viewID, false)
				if err != nil {
					return err
				}
			}
			// --all: 自动翻页，合并所有页的 records 后统一输出
			fetchAll, _ := cmd.Flags().GetBool("all")
			if !fetchAll || deps.Caller.DryRun() {
				return callAitableToolContext(cmd.Context(), "query_records", toolArgs)
			}
			// The flag default is already 50; an explicit zero means unlimited.
			pageLimit, _ := cmd.Flags().GetInt("page-limit")
			return recordQueryFetchAll(cmd.Context(), toolArgs, pageLimit)
		},
	}
	DeclareLeafMetadata(recordQueryCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "query_records",
				CanonicalPath:  "aitable.query_records",
				CLIPath:        "aitable record query",
				PrimaryCLIPath: "aitable record query",
				Aliases:        []string{"aitable record list"},
			},
			Description: "查询/搜索记录（filters/sort/分页/--all；cells 键为 fieldId）。",
			Interface:   aitableMCPInterface("query_records"),
			Selection: contract.SelectionSpec{
				AgentSummary: "查询/搜索记录（filters/sort/分页/--all；cells 键为 fieldId）。",
				UseWhen:      []string{"查看、筛选、全文搜索或遍历记录时的主入口"},
				AvoidWhen:    []string{"已知 recordId 窄查可用 record get；空行用 query-empty；写入用 create/update；电子表格单元格用 sheet"},
				Examples:     []string{"dws aitable record query --base-id <BASE_ID> --table-id <TABLE_ID>"},
			},
			Parameters: []contract.ParamDecl{
				// query→keyword is also in versioned bindings; keep a leaf-local
				// ParamDecl so the mapping survives binding/hint churn.
				{Name: "query", Property: "keyword"},
				{Name: "view-id", Description: "先读 get_views 并转换为 query_records 筛选/排序；不透传 viewId"},
				{Name: "record-ids", Property: "recordIds", Required: boolPtr(false), InterfaceType: "array"},
				{Name: "field-ids", Property: "fieldIds", InterfaceType: "array"},
				{Name: "filters", Property: "filters", InterfaceType: "object"},
				{Name: "sort", Property: "sort", InterfaceType: "array"},
			},
		},
	})

	recordIDsCmd := &cobra.Command{
		Use:   "ids",
		Short: "分页获取记录 ID",
		Long: `按表内顺序分页返回记录 ID，不读取 cells 明细。单页默认 100 条、最多 100 条。
续页状态位于统一结果的 meta.pagination：endpoint_exhausted=false 时，将 next_token 通过 --cursor 传回继续翻页。`,
		Example: `  dws aitable record ids --base-id BASE_ID --table-id TABLE_ID
  dws aitable record ids --base-id BASE_ID --table-id TABLE_ID --cursor NEXT_CURSOR --limit 100`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{"baseId": baseID, "tableId": mustGetFlag(cmd, "table-id")}
			if limit, _ := cmd.Flags().GetInt("limit"); cmd.Flags().Changed("limit") {
				if limit < 1 || limit > 100 {
					return apperrors.NewValidation(fmt.Sprintf("--limit 必须在 1～100 之间，got %d", limit))
				}
				toolArgs["limit"] = limit
			}
			if cursor, _ := cmd.Flags().GetString("cursor"); cursor != "" {
				toolArgs["cursor"] = cursor
			}
			result, err := callAitableRecordIDsResult(cmd, toolArgs)
			if err != nil {
				return err
			}
			return output.StoreResult(cmd.Context(), result)
		},
	}
	DeclareLeafMetadata(recordIDsCmd, LeafSpec{
		Safety:        aitableSafetyRead(),
		OutputRollout: output.RolloutUnifiedActive,
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID: "aitable", Name: "record_ids", CanonicalPath: "aitable.record_ids",
				CLIPath: "aitable record ids", PrimaryCLIPath: "aitable record ids",
			},
			Description: "轻量分页枚举记录 ID，不读取 cells。",
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest, RemoteReads: false},
			Interface:   aitableMCPInterface("query_record_ids"),
			Result:      aitableRecordIDsResultSpec(),
			Pagination:  &contract.PaginationSpec{Kind: contract.PaginationKindCursor, CursorParameter: "cursor"},
			Selection: contract.SelectionSpec{
				AgentSummary: "轻量分页枚举记录 ID，不读取 cells。",
				UseWhen:      []string{"需要遍历全表 recordId 再交给批量工具时"},
				AvoidWhen:    []string{"需要字段值时用 record query；已知 ID 时无需调用"},
				Examples:     []string{"dws aitable record ids --base-id <BASE_ID> --table-id <TABLE_ID>"},
			},
		},
	})

	recordStatsCmd := &cobra.Command{
		Use:   "stats",
		Short: "整表或过滤后的字段聚合统计",
		Long: `对单张数据表执行不分组的服务端聚合，底层调用 query_records_stats。
适用于记录计数、求和、平均值、最大值、最小值、中位数、去重数、完整率等标量统计。

--stats 是 JSON 数组，单次最多 20 项；每项必须包含 fieldId 和大写 statsType。
同一个 fieldId 不能在一次请求中重复，如需对同一字段计算多个指标，请拆成多次调用。
常用 statsType：COUNT、COUNT_COLUMN、SUM、AVG、MAX、MIN、MEDIAN、STANDARD_DEVIATION、RANGE、
DISTINCT、DISTINCT_RATIO、EXISTS、UN_EXISTS、EXIST_RATIO、UN_EXIST_RATIO、CHECKED、UN_CHECKED、
CHECKED_RATIO、UN_CHECKED_RATIO、LATEST_DATE、EARLIEST_DATE、DATE_RANGE、DATE_RANGE_MONTH。
LATEST_DATE / EARLIEST_DATE 的结果为 RFC3339 时间字符串。

需要统计全部匹配记录时不要传 --limit；limit 会改变参与统计的记录范围。
lt/gt/lte/gte 的过滤值必须使用 JSON 数字；单选/多选过滤建议使用 field get 返回的选项 ID。`,
		Example: `  dws aitable record stats --base-id BASE_ID --table-id TABLE_ID --stats '[{"fieldId":"fldAmount","statsType":"SUM"}]'
  dws aitable record stats --base-id BASE_ID --table-id TABLE_ID --filters '{"operator":"and","operands":[{"operator":"gt","operands":["fldAmount",0]}]}' --stats '[{"fieldId":"fldTitle","statsType":"COUNT"}]'`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "stats"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			stats, err := parseAitableStatsItems(mustGetFlag(cmd, "stats"), true, 20)
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":  baseID,
				"tableId": mustGetFlag(cmd, "table-id"),
				"stats":   stats,
			}
			if raw, _ := cmd.Flags().GetString("filters"); raw != "" {
				filters, err := parseAitableObjectFlag("filters", raw)
				if err != nil {
					return err
				}
				if err := validateAitableStatsFilters(filters, raw); err != nil {
					return err
				}
				toolArgs["filters"] = normalizeFilters(filters)
			}
			if raw, _ := cmd.Flags().GetString("sort"); raw != "" {
				if err := validateAitableArrayDSL("sort", raw); err != nil {
					return err
				}
				// query_records_stats 的 MCP Schema 将 sort 定义为 JSON 数组编码后的字符串，
				// 与 query_records 使用的数组类型不同。
				toolArgs["sort"] = raw
			}
			if value, _ := cmd.Flags().GetInt("limit"); cmd.Flags().Changed("limit") {
				if value <= 0 {
					return aitableStatsValidationf("--limit 必须大于 0；统计全部匹配记录时请省略该参数")
				}
				toolArgs["limit"] = value
			}
			if value, _ := cmd.Flags().GetString("keyword"); value != "" {
				toolArgs["keyword"] = value
			}
			if value, _ := cmd.Flags().GetString("search-field-ids"); value != "" {
				toolArgs["searchFieldIds"] = parseCSVValues(value)
			}
			if value, _ := cmd.Flags().GetString("data-version"); value != "" {
				toolArgs["dataVersion"] = value
			}
			return callAitableToolContext(cmd.Context(), "query_records_stats", toolArgs)
		},
	}
	DeclareLeafMetadata(recordStatsCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "query_records_stats",
				CanonicalPath:  "aitable.query_records_stats",
				CLIPath:        "aitable record stats",
				PrimaryCLIPath: "aitable record stats",
			},
			Description: "对整表或过滤后的记录执行不分组字段聚合。",
			Interface:   aitableMCPInterface("query_records_stats"),
			Selection: contract.SelectionSpec{
				AgentSummary: "对整表或过滤后的记录执行不分组字段聚合。",
				UseWhen:      []string{"需要记录总数、SUM/AVG/MAX/MIN、中位数、去重数、完整率等标量统计时，优先服务端聚合"},
				AvoidWhen:    []string{"需要按字段分组或使用 query_stats 高级聚合时用 record group-stats；需要行级明细时用 record query"},
				Examples:     []string{`dws aitable record stats --base-id <BASE_ID> --table-id <TABLE_ID> --stats '[{"fieldId":"<FIELD_ID>","statsType":"COUNT"}]'`},
			},
			Parameters: []contract.ParamDecl{
				{Name: "base-id", Property: "baseId", Required: boolPtr(true)},
				{Name: "table-id", Property: "tableId", Required: boolPtr(true)},
				{Name: "stats", Property: "stats", Required: boolPtr(true), InterfaceType: "array"},
				{Name: "filters", Property: "filters", InterfaceType: "object"},
				{Name: "search-field-ids", Property: "searchFieldIds", InterfaceType: "array"},
				{Name: "data-version", Property: "dataVersion"},
			},
			Result: aitableRecordsStatsResultSpec(),
		},
	})

	recordGroupStatsCmd := &cobra.Command{
		Use:   "group-stats",
		Short: "分组、去重及高级聚合统计",
		Long: `对单张数据表执行分组或高级服务端聚合，底层调用 query_stats，最多返回 1000 个分组。
适用于按一个或多个字段分组、条件唯一实体计数，以及 distinct、distinct_ratio 等高级统计。

--stats 与 record stats 使用同一套大写 statsType，支持 SUM、AVG、COUNT、MAX、MIN、
MEDIAN、DISTINCT、DISTINCT_RATIO 等服务端统计动作。
--group 是 JSON 数组编码后的字符串，不分组的 DISTINCT 标量统计可以省略。
--sort 只对分组字段排序，fieldId 必须同时出现在 --group 中；--limit 在聚合和排序完成后截断结果。`,
		Example: `  dws aitable record group-stats --base-id BASE_ID --table-id TABLE_ID --group '[{"fieldId":"fldCategory","direction":"ASC","fieldConfig":null,"arraySplitMode":true}]' --sort '[{"fieldId":"fldCategory","direction":"DESC"}]' --stats '[{"fieldId":"fldAmount","statsType":"SUM"}]'
  dws aitable record group-stats --base-id BASE_ID --table-id TABLE_ID --stats '[{"fieldId":"fldStore","statsType":"DISTINCT"}]'`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "stats"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			stats, err := parseAitableStatsItems(mustGetFlag(cmd, "stats"), false, 20)
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":  baseID,
				"tableId": mustGetFlag(cmd, "table-id"),
				"stats":   stats,
			}
			if raw, _ := cmd.Flags().GetString("filters"); raw != "" {
				filters, err := parseAitableObjectFlag("filters", raw)
				if err != nil {
					return err
				}
				if err := validateAitableStatsFilters(filters, raw); err != nil {
					return err
				}
				toolArgs["filters"] = normalizeFilters(filters)
			}
			groupRaw, _ := cmd.Flags().GetString("group")
			if groupRaw != "" {
				if err := validateAitableArrayDSL("group", groupRaw); err != nil {
					return err
				}
				toolArgs["group"] = groupRaw
			}
			sortRaw, _ := cmd.Flags().GetString("sort")
			if sortRaw != "" {
				if err := validateAitableArrayDSL("sort", sortRaw); err != nil {
					return err
				}
				if err := validateAitableGroupedStatsSort(groupRaw, sortRaw); err != nil {
					return err
				}
				toolArgs["sortDsl"] = sortRaw
			}
			if value, _ := cmd.Flags().GetInt("limit"); cmd.Flags().Changed("limit") {
				if value < 1 || value > 1000 {
					return aitableStatsValidationf("--limit 必须在 [1, 1000] 范围内，got %d", value)
				}
				toolArgs["limit"] = value
			}
			if value, _ := cmd.Flags().GetString("data-version"); value != "" {
				toolArgs["dataVersion"] = value
			}
			return callAitableToolContext(cmd.Context(), "query_stats", toolArgs)
		},
	}
	DeclareLeafMetadata(recordGroupStatsCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "query_stats",
				CanonicalPath:  "aitable.query_stats",
				CLIPath:        "aitable record group-stats",
				PrimaryCLIPath: "aitable record group-stats",
			},
			Description: "按字段分组，或执行去重等高级聚合统计。",
			Interface:   aitableMCPInterface("query_stats"),
			Selection: contract.SelectionSpec{
				AgentSummary: "按字段分组，或执行去重等高级聚合统计。",
				UseWhen:      []string{"需要各分类/实体的分组统计，或对满足条件的门店、客户、商品等执行 DISTINCT 唯一计数时"},
				AvoidWhen:    []string{"普通不分组 COUNT/SUM/AVG/MAX/MIN 优先用 record stats；原始记录 Top N 明细用 record query；需要对聚合结果排序、取 Top N 或排名时用 psql"},
				Examples:     []string{`dws aitable record group-stats --base-id <BASE_ID> --table-id <TABLE_ID> --stats '[{"fieldId":"<FIELD_ID>","statsType":"DISTINCT"}]'`},
			},
			Parameters: []contract.ParamDecl{
				{Name: "base-id", Property: "baseId", Required: boolPtr(true)},
				{Name: "table-id", Property: "tableId", Required: boolPtr(true)},
				{Name: "stats", Property: "stats", Required: boolPtr(true), InterfaceType: "array"},
				{Name: "filters", Property: "filters", InterfaceType: "object"},
				{Name: "group", Property: "group"},
				{Name: "sort", Property: "sortDsl"},
				{Name: "data-version", Property: "dataVersion"},
			},
			Result: aitableGroupedStatsResultSpec(),
		},
	})

	recordCreateCmd := &cobra.Command{
		Use:   "create",
		Short: "新增记录",
		Long: `在指定表格中批量新增记录。

records 为待创建的记录列表 JSON 数组，单次最多 100 条。
每条记录包含 cells 字段，key 支持 fieldId 或当前表内唯一字段名；推荐通过 table get 获取真实 fieldId，字段名须精确匹配。value 为写入值。

可选 --client-token 必须是 UUID v4。调用前持久化 token；网络超时或回执丢失后禁止自动重放创建，使用原 baseId/tableId/token 调用 +record-write-result 只读对账；
收到重复 token 错误时停止重试并查询实际写入结果，不要换新 token 盲目重放。

注意：filterUp（查找引用）和 lookup（关联引用）字段为只读字段，不能通过 record create/update 写入值。

各类型写入格式：
  text → "文本内容"
  number → 123 或 123.45（也接受字符串 "123"）
  singleSelect → "选项名称"，或 {"id":"opt_xxx","name":"进行中"}；id 为准
  multipleSelect → ["选项名1","选项名2"]，或 [{"id":"opt_a","name":"标签A"},...]
  date → "2026-03-15"、"2026-03-15 09:00"、"2026-03-15T09:00:00+08:00" 或整数毫秒时间戳（允许 0 和负值）；含时区字符串和毫秒时间戳按固定 UTC+8 转为分钟精度，秒和毫秒不保留，转换后的年份须在 0001–9999
    合法日期读出统一为东八区 RFC3339 字符串，不保留原始输入类型。写入后查询读回示例：
    1788883200000 → "2026-09-09T00:00:00+08:00"；0 → "1970-01-01T08:00:00+08:00"；-60000 → "1970-01-01T07:59:00+08:00"
  checkbox → true | false
  user → [{"userId":"staff_001","corpId":"dingxxxxxxxx"}]
  department → [{"deptId":"52528700"}]
  group → [{"cid":"74577067501"}] 或 [{"openConversationId":"xxx"}]（二选一；MCP 转换并持久化 cid）
  url → {"text":"显示文字","link":"https://..."}；也兼容直接传 URL 字符串
  richText → {"markdown":"**加粗**\n普通文字\n"}
  telephone/email/barcode/idCard → 字符串
  attachment → 见下方附件引用协议
  unidirectionalLink/bidirectionalLink → {"linkedRecordIds":["recXXX","recYYY"]}
  creator/lastModifier/createdTime/lastModifiedTime → 系统自动回填，不建议手动写入

Windows 用户注意：如果 --records JSON 很长（超过命令行长度限制），请使用 --records-file 参数指定一个 JSON 文件路径，
CLI 会自动从文件中读取内容作为 --records 的值。这样可以避免 shell 引号转义和命令行截断问题。` + "\n\n" + aitableprotocol.AttachmentReferenceHelp,
		Example: `  dws aitable record create --base-id BASE_ID --table-id TABLE_ID --records '[{"cells":{"fldTextId":"文本内容","fldNumId":123}}]'
  dws aitable record create --base-id BASE_ID --table-id TABLE_ID --records-file ./data/records.json
  # 查询 baseId: dws aitable base list
  # 查询 tableId: dws aitable table get --base-id <baseId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id"); err != nil {
				return err
			}
			clientToken, _ := cmd.Flags().GetString("client-token")
			clientToken = strings.TrimSpace(clientToken)
			if err := aitableprotocol.ValidateClientToken(clientToken); err != nil {
				return fmt.Errorf("--client-token: %w", err)
			}
			var records []any
			// Hidden shortcut: --cells → auto-construct --records '[{"cells":...}]'
			if singleCells, _ := cmd.Flags().GetString("cells"); singleCells != "" {
				recs, _ := cmd.Flags().GetString("records")
				recsFile, _ := cmd.Flags().GetString("records-file")
				fieldsAlias, _ := cmd.Flags().GetString("fields")
				if recs == "" && recsFile == "" && fieldsAlias == "" {
					var cellsObj map[string]any
					if err := json.Unmarshal([]byte(singleCells), &cellsObj); err != nil {
						return fmt.Errorf("--cells JSON parse failed: %w\n  hint: cells must be a JSON object like '{\"fldId\":\"value\"}'", err)
					}
					records = []any{map[string]any{"cells": cellsObj}}
				}
			}
			if records == nil {
				recordsStr, err := resolveRecordsFlag(cmd)
				if err != nil {
					return err
				}
				if err := json.Unmarshal([]byte(recordsStr), &records); err != nil {
					return fmt.Errorf("--records JSON parse failed: %w\n  hint: records must be a JSON array like '[{\"cells\":{\"fldId\":\"value\"}}]'", err)
				}
			}
			if err := aitableprotocol.ValidateCreateRows(records, false); err != nil {
				return apperrors.NewValidation(err.Error())
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":  baseID,
				"tableId": mustGetFlag(cmd, "table-id"),
				"records": records,
			}
			if clientToken != "" {
				toolArgs["clientToken"] = clientToken
			}
			return callAitableCompatibleReceipt(cmd.Context(), "create_records", toolArgs)
		},
	}
	DeclareLeafMetadata(recordCreateCmd, LeafSpec{
		Safety: aitableSafetyCreate(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "record_create",
				CanonicalPath:  "aitable.record_create",
				CLIPath:        "aitable record create",
				PrimaryCLIPath: "aitable record create",
			},
			Description: "新增记录（cells key 支持 fieldId 或当前表内唯一字段名，推荐 fieldId）。",
			Interface:   aitableMCPInterface("create_records"),
			Selection: contract.SelectionSpec{
				AgentSummary: "新增记录（cells key 支持 fieldId 或当前表内唯一字段名，推荐 fieldId）。",
				UseWhen:      []string{"需要插入新行数据时"},
				AvoidWhen:    []string{"更新已有行用 record update；有则更无则增用 upsert；批量同 patch 用 batch-update"},
				Examples:     []string{"dws aitable record create --base-id <BASE_ID> --table-id <TABLE_ID> --records '[{\"cells\":{\"fldXXX\":\"值\"}}]'"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "client-token", Property: "clientToken"},
			},
		},
	})

	recordCreateSubCmd := &cobra.Command{
		Use:   "create-sub",
		Short: "在父记录下创建子记录",
		Long: `在指定父记录下批量创建子记录，单次最多 100 条。
records 的 cells 写入格式与 record create 相同，每行至少有一个非 null 字段值，无需手动写入 hierarchy 字段。
层级字段准备失败且回执为 PARTIALLY_COMPLETED 时，选项可能已新增。` + aitableprotocol.SubRecordPartialHint + `
可选 --client-token 必须是 UUID v4；调用前持久化 token，超时后禁止自动重放。当前 +record-write-result 不支持子记录模式；需按已有记录 ID 及父子关系只读核实，不能声称子记录创建完成。`,
		Example: `  dws aitable record create-sub --base-id BASE_ID --table-id TABLE_ID --parent-record-id recParent --records '[{"cells":{"fldTitle":"子任务"}}]'`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "parent-record-id"); err != nil {
				return err
			}
			recordsRaw, err := resolveRecordsFlag(cmd)
			if err != nil {
				return err
			}
			var records []any
			if err := json.Unmarshal([]byte(recordsRaw), &records); err != nil {
				return fmt.Errorf("--records JSON parse failed: %w", err)
			}
			if len(records) == 0 || len(records) > 100 {
				return fmt.Errorf("--records 必须包含 1～100 条记录，got %d", len(records))
			}
			if err := aitableprotocol.ValidateCreateRows(records, false); err != nil {
				return apperrors.NewValidation(err.Error())
			}
			clientToken, _ := cmd.Flags().GetString("client-token")
			clientToken = strings.TrimSpace(clientToken)
			if err := aitableprotocol.ValidateClientToken(clientToken); err != nil {
				return fmt.Errorf("--client-token: %w", err)
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId": baseID, "tableId": mustGetFlag(cmd, "table-id"),
				"parentRecordId": mustGetFlag(cmd, "parent-record-id"), "records": records,
			}
			if viewID, _ := cmd.Flags().GetString("view-id"); viewID != "" {
				toolArgs["viewId"] = viewID
			}
			if clientToken != "" {
				toolArgs["clientToken"] = clientToken
			}
			return callAitableToolContext(cmd.Context(), "create_sub_records", toolArgs)
		},
	}
	DeclareLeafMetadata(recordCreateSubCmd, LeafSpec{
		Safety: aitableSafetyCreate(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID: "aitable", Name: "record_create_sub", CanonicalPath: "aitable.record_create_sub",
				CLIPath: "aitable record create-sub", PrimaryCLIPath: "aitable record create-sub",
			},
			Description: "在父记录下批量创建子记录。",
			Interface:   aitableMCPInterface("create_sub_records"),
			Result:      aitableCreateSubRecordsResultSpec(),
			Selection: contract.SelectionSpec{
				AgentSummary: "在父记录下批量创建子记录。",
				UseWhen:      []string{"数据表已使用父子记录，需要在已知父记录下新增子项时"},
				AvoidWhen:    []string{"普通平级记录用 record create；不要手工写 hierarchy 字段"},
				Examples:     []string{"dws aitable record create-sub --base-id <BASE_ID> --table-id <TABLE_ID> --parent-record-id <RECORD_ID> --records '[{\"cells\":{\"fldTitle\":\"子任务\"}}]'"},
			},
			Parameters: []contract.ParamDecl{{Name: "parent-record-id", Property: "parentRecordId"}, {Name: "view-id", Property: "viewId"}, {Name: "client-token", Property: "clientToken"}},
		},
	})

	recordUpdateCmd := &cobra.Command{
		Use:   "update",
		Short: "更新记录",
		Long: `批量更新指定记录的字段值，只需传入需修改的字段，未传入的字段保持原值。

records 为待更新的记录内容列表 JSON 数组，单次最多 100 条。
每条记录必须包含 recordId 和 cells 字段。cells 的写入格式与 record create 相同（详见 record create --help）。

cells key 支持 fieldId 或当前表内精确匹配的唯一字段名；fieldId 是推荐写法，不是 cells 唯一合法的字段寻址方式。
独立回读只证明当前值，不证明首次操作的历史归因。清空期望为空列表，字段类型与空值契约成立且独立回读确认为空时，当前值可 verified；原 unknown/unconfirmed 回执保留，不为刷新 verified 而再次写入。

Windows 用户注意：如果 --records JSON 很长，请使用 --records-file 参数指定一个 JSON 文件路径。` + "\n\n" + aitableprotocol.RecordWriteInputHelp + "\n\n" + aitableprotocol.AtomicRecordAttachmentRecoveryHelp + "\n\n" + aitableprotocol.AttachmentReferenceHelp + "\n\n" + aitableprotocol.RecordRecoveryReviewHelp,
		Example: `  dws aitable record update --base-id BASE_ID --table-id TABLE_ID --records '[{"recordId":"recXXX","cells":{"fldStatusId":"已完成"}}]'
  dws aitable record update --base-id BASE_ID --table-id TABLE_ID --records-file ./data/updates.json
  # 查询 baseId: dws aitable base list
  # 查询 tableId: dws aitable table get --base-id <baseId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id"); err != nil {
				return err
			}
			// Hidden shortcut: --record-id + --cells → auto-construct --records
			singleRecID, _ := cmd.Flags().GetString("record-id")
			singleCells, _ := cmd.Flags().GetString("cells")
			if singleRecID != "" || singleCells != "" {
				if singleRecID == "" || singleCells == "" {
					return fmt.Errorf("--record-id and --cells must be used together\n  hint: dws aitable record update --base-id BASE --table-id TBL --record-id recXXX --cells '{\"fldId\":\"value\"}'")
				}
				var cellsObj map[string]any
				if err := json.Unmarshal([]byte(singleCells), &cellsObj); err != nil {
					return fmt.Errorf("--cells JSON parse failed: %w\n  hint: cells must be a JSON object like '{\"fldId\":\"value\"}'", err)
				}
				baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
				if err != nil {
					return err
				}
				return callAitableToolContext(cmd.Context(), "update_records", map[string]any{
					"baseId":  baseID,
					"tableId": mustGetFlag(cmd, "table-id"),
					"records": []any{map[string]any{"recordId": singleRecID, "cells": cellsObj}},
				})
			}
			recordsStr, err := resolveRecordsFlag(cmd)
			if err != nil {
				return err
			}
			var records []any
			if err := json.Unmarshal([]byte(recordsStr), &records); err != nil {
				return fmt.Errorf("--records JSON parse failed: %w\n  hint: records must be a JSON array like '[{\"recordId\":\"recXXX\",\"cells\":{\"fldId\":\"value\"}}]'", err)
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			return callAitableToolContext(cmd.Context(), "update_records", map[string]any{
				"baseId":  baseID,
				"tableId": mustGetFlag(cmd, "table-id"),
				"records": records,
			})
		},
	}
	DeclareLeafMetadata(recordUpdateCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "record_update",
				CanonicalPath:  "aitable.record_update",
				CLIPath:        "aitable record update",
				PrimaryCLIPath: "aitable record update",
			},
			Description: "更新已有记录字段（先 query 拿 recordId；只传需改字段）。",
			Interface:   aitableMCPInterface("update_records"),
			Selection: contract.SelectionSpec{
				AgentSummary: "更新已有记录字段（先 query 拿 recordId；只传需改字段）。",
				UseWhen:      []string{"需要修改已有记录若干字段时"},
				AvoidWhen:    []string{"新建用 create；多条共用同一 cells patch 用 batch-update；混合创建/更新用 upsert"},
				Examples:     []string{"dws aitable record update --base-id <BASE_ID> --table-id <TABLE_ID> --records '[{\"recordId\":\"recXXX\",\"cells\":{\"fldYYY\":\"新值\"}}]'"},
			},
		},
	})

	recordDeleteCmd := &cobra.Command{
		Use:   "delete",
		Short: "删除行记录",
		Long: `在指定数据表中仅删除 record-ids 指定的记录（不可逆，数据将永久丢失）。
单次最多删除 100 条；超出请拆分多次调用。
调用前建议先通过 record query 确认目标记录 ID 与内容，避免误删。`,
		Example: `  dws aitable record delete --base-id BASE_ID --table-id TABLE_ID --record-ids rec1,rec2 --yes
  # 查询 baseId: dws aitable base list
  # 查询 tableId: dws aitable table get --base-id <baseId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "record-ids"); err != nil {
				return err
			}
			recordIDs := mustGetFlag(cmd, "record-ids")
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			return callAitableToolContext(cmd.Context(), "delete_records", map[string]any{
				"baseId":    baseID,
				"tableId":   mustGetFlag(cmd, "table-id"),
				"recordIds": parseCSVValues(recordIDs),
				"confirm":   true,
			})
		},
	}
	DeclareLeafMetadata(recordDeleteCmd, LeafSpec{
		Safety: aitableSafetyDestructive(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "record_delete",
				CanonicalPath:  "aitable.record_delete",
				CLIPath:        "aitable record delete",
				PrimaryCLIPath: "aitable record delete",
			},
			Description: "仅删除指定数据表中的目标记录（不可逆，需确认）。",
			Interface:   aitableMCPInterface("delete_records"),
			Selection: contract.SelectionSpec{
				AgentSummary: "仅删除指定数据表中的目标记录（不可逆，需确认）。",
				UseWhen:      []string{"用户明确要求删除一条或多条记录时"},
				AvoidWhen:    []string{"先 query 确认目标；删字段/表用 field/table delete"},
				Examples:     []string{"dws aitable record delete --base-id <BASE_ID> --table-id <TABLE_ID> --record-ids <ID>"},
			},
		},
	})

	recordBatchUpdateCmd := &cobra.Command{
		Use:   "batch-update",
		Short: "批量更新记录（同一 cells 应用到多条 recordId）",
		Long: `将同一份 cells JSON 批量应用到多条记录上。适合"统一标记完成 / 统一改负责人 / 统一清空某字段"等场景。

与 record update 的区别：
  - record update         每条记录可有不同 cells，参数是 records JSON 数组
  - record batch-update   所有记录共享同一份 cells（CLI 客户端展开后调用相同 MCP 工具）

单次最多 100 条；超出请拆分多次调用。
cells 写入格式与 record update / record create 相同（详见 record create --help）。
附件清空优先使用 []。上游链路可能丢弃显式 null，不要依赖 null 清空；未传入的字段保持原值。
只读字段（formula / filterUp / lookup / 系统字段）不能写入。

CLI 行为：客户端把 --record-ids 拆开后构造 [{recordId, cells}, ...] 调用 update_records；
当前服务端尚未提供 broadcast patch 工具，所以本命令是纯语义包装，不省网络体积，仅省 LLM 构造 prompt 的 token。`,
		Example: `  dws aitable record batch-update --base-id BASE_ID --table-id TABLE_ID \
    --record-ids rec1,rec2,rec3 --cells '{"fldStatusId":"已完成"}'
  dws aitable record batch-update --base-id BASE_ID --table-id TABLE_ID \
    --record-ids rec1,rec2 --cells '{"fldOwnerId":[{"userId":"staff_001"}]}'
  # 查询 baseId: dws aitable base list
  # 查询 tableId: dws aitable table get --base-id <baseId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "record-ids", "cells"); err != nil {
				return err
			}
			recordIDs := parseCSVValues(mustGetFlag(cmd, "record-ids"))
			if len(recordIDs) == 0 {
				return fmt.Errorf("--record-ids must not be empty\n  hint: provide comma-separated recordIds")
			}
			if len(recordIDs) > 100 {
				return fmt.Errorf("--record-ids exceeds limit: got %d, max 100\n  hint: split into multiple batch-update calls", len(recordIDs))
			}
			cellsRaw := mustGetFlag(cmd, "cells")
			var cells map[string]any
			if err := json.Unmarshal([]byte(cellsRaw), &cells); err != nil {
				return fmt.Errorf("--cells JSON parse failed: %w\n  hint: --cells must be a JSON object like '{\"fldXXX\":\"value\"}'", err)
			}
			if len(cells) == 0 {
				return fmt.Errorf("--cells must not be empty\n  hint: provide at least one fieldId → value mapping")
			}
			records := make([]any, 0, len(recordIDs))
			for _, rid := range recordIDs {
				records = append(records, map[string]any{
					"recordId": rid,
					"cells":    cells,
				})
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			return callAitableToolContext(cmd.Context(), "update_records", map[string]any{
				"baseId":  baseID,
				"tableId": mustGetFlag(cmd, "table-id"),
				"records": records,
			})
		},
	}
	DeclareLeafMetadata(recordBatchUpdateCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "record_batch_update",
				CanonicalPath:  "aitable.record_batch_update",
				CLIPath:        "aitable record batch-update",
				PrimaryCLIPath: "aitable record batch-update",
			},
			Description: "把同一份 cells 批量应用到多条 recordIds。",
			Interface:   aitableCompositeInterface("Reviewed composite wrapper: the CLI expands record IDs and shared cells into the pinned aitable/update_records request, so it is not a direct parameter-equivalent RPC projection."),
			Selection: contract.SelectionSpec{
				AgentSummary: "把同一份 cells 批量应用到多条 recordIds。",
				UseWhen:      []string{"多条记录要写入相同字段补丁时"},
				AvoidWhen:    []string{"各记录 cells 不同用 record update；新建用 create"},
				Examples:     []string{"dws aitable record batch-update --base-id BASE_ID --table-id TABLE_ID --record-ids rec1,rec2 --cells '{\"fldXXX\":\"值\"}'"},
			},
		},
	})

	// record query-empty：查询完全没填用户字段的空行
	recordQueryEmptyCmd := &cobra.Command{
		Use:   "query-empty",
		Short: "查询完全没填用户字段的空行",
		Long: `按表内顺序扫描一页，过滤出"完全没填用户字段"的空行。
- 空行定义：除系统字段（recordId / 创建人 / 创建时间 / 修改人 / 修改时间）外，所有 cell 都是 null、空字符串、空集合或空 Map。
- --limit 是扫描预算（不是返回数）：可能扫了 100 条但全部非空，本页返回空数组。
- 翻页：返回 nextCursor 非空时把它传回继续扫；nextCursor 为空才表示扫完全表。成功返回 records 为空且 nextCursor 为空属于正常完成，不是异常。

返回 data: {records: [...], nextCursor: "..."}。`,
		Example: `  dws aitable record query-empty --base-id BASE_ID --table-id TABLE_ID
  dws aitable record query-empty --base-id BASE_ID --table-id TABLE_ID --limit 50
  # 翻页：第二页传上次返回的 nextCursor
  dws aitable record query-empty --base-id BASE_ID --table-id TABLE_ID --cursor <上次的nextCursor>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":  baseID,
				"tableId": mustGetFlag(cmd, "table-id"),
			}
			if cmd.Flags().Changed("limit") {
				limit, _ := cmd.Flags().GetInt("limit")
				if limit < 1 || limit > 100 {
					return fmt.Errorf("--limit 范围 [1, 100]，got %d", limit)
				}
				toolArgs["limit"] = limit
			}
			if v, _ := cmd.Flags().GetString("cursor"); v != "" {
				toolArgs["cursor"] = v
			}
			return callAitableHelperToolContext(cmd.Context(), "query_empty_records", toolArgs)
		},
	}
	DeclareLeafMetadata(recordQueryEmptyCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "record_query_empty",
				CanonicalPath:  "aitable.record_query_empty",
				CLIPath:        "aitable record query-empty",
				PrimaryCLIPath: "aitable record query-empty",
			},
			Description: "查询完全未填用户字段的空行。",
			Interface:   aitableHelperMCPInterface("query_empty_records"),
			Selection: contract.SelectionSpec{
				AgentSummary: "查询完全未填用户字段的空行。",
				UseWhen:      []string{"需要找出空白记录以便清理时"},
				AvoidWhen:    []string{"普通条件查询用 record query"},
				Examples:     []string{"dws aitable record query-empty --base-id <BASE_ID> --table-id <TABLE_ID> --limit 50"},
			},
		},
	})

	// record history-list：按 recordId 查变更历史
	recordHistoryListCmd := &cobra.Command{
		Use:   "history-list",
		Short: "查询行记录变更历史",
		Long: `按 recordId 查询单条记录的变更历史。
返回字段（每条 history item）：
- type              变更类型（如 field_change / record_create）
- action            操作动作（create / update / delete）
- newValue          变更后的值（JSON 字符串）
- oldValue          变更前的值（JSON 字符串）
- operateTime       操作时间（毫秒级时间戳）
- typeChangedFields 类型变更的字段信息（JSON 字符串）
- version           版本号

分页用 --offset / --limit；--limit 范围 [1, 50]，默认 20。`,
		Example: `  dws aitable record history-list --base-id BASE_ID --table-id TABLE_ID --record-id REC_ID
  dws aitable record history-list --base-id BASE_ID --table-id TABLE_ID --record-id REC_ID --limit 50 --offset 0
  # 查询 recordId: dws aitable record query --base-id <baseId> --table-id <tableId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "record-id"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":   baseID,
				"tableId":  mustGetFlag(cmd, "table-id"),
				"recordId": mustGetFlag(cmd, "record-id"),
			}
			if cmd.Flags().Changed("offset") {
				offset, _ := cmd.Flags().GetInt("offset")
				if offset < 0 {
					return fmt.Errorf("--offset 必须 >= 0，got %d", offset)
				}
				toolArgs["offset"] = offset
			}
			if cmd.Flags().Changed("limit") {
				limit, _ := cmd.Flags().GetInt("limit")
				if limit < 1 || limit > 50 {
					return fmt.Errorf("--limit 范围 [1, 50]，got %d", limit)
				}
				toolArgs["limit"] = limit
			}
			return callAitableHelperToolContext(cmd.Context(), "query_record_history", toolArgs)
		},
	}
	DeclareLeafMetadata(recordHistoryListCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "record_history_list",
				CanonicalPath:  "aitable.record_history_list",
				CLIPath:        "aitable record history-list",
				PrimaryCLIPath: "aitable record history-list",
			},
			Description: "查询单条记录变更历史。",
			Interface:   aitableHelperMCPInterface("query_record_history"),
			Selection: contract.SelectionSpec{
				AgentSummary: "查询单条记录变更历史。",
				UseWhen:      []string{"需要审计某条记录的历史变更时"},
				AvoidWhen:    []string{"当前字段值用 record get/query"},
				Examples:     []string{"dws aitable record history-list --base-id <BASE_ID> --table-id <TABLE_ID> --record-id <RECORD_ID>"},
			},
		},
	})

	// record share-url：批量获取 record 分享链接
	recordShareUrlCmd := &cobra.Command{
		Use:   "share-url",
		Short: "批量获取记录分享链接",
		Long: `按 recordId 批量获取记录分享链接。
单次最多 20 条；可选 --view-id 生成带视图上下文的链接。

返回 data.items 数组，每项 {recordId, shareUrl}；shareUrl 为 null 表示该条获取失败。`,
		Example: `  dws aitable record share-url --base-id BASE_ID --table-id TABLE_ID --record-ids rec1,rec2,rec3
  dws aitable record share-url --base-id BASE_ID --table-id TABLE_ID --record-ids rec1 --view-id viw_VIP
  # 查询 recordId: dws aitable record query --base-id <baseId> --table-id <tableId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "record-ids"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			recordIDs := parseCSVValues(mustGetFlag(cmd, "record-ids"))
			if len(recordIDs) == 0 {
				return fmt.Errorf("--record-ids 必须至少包含 1 个 ID")
			}
			if len(recordIDs) > 20 {
				return fmt.Errorf("--record-ids 单次最多 20 条，got %d", len(recordIDs))
			}
			toolArgs := map[string]any{
				"baseId":    baseID,
				"tableId":   mustGetFlag(cmd, "table-id"),
				"recordIds": recordIDs,
			}
			if v, _ := cmd.Flags().GetString("view-id"); v != "" {
				toolArgs["viewId"] = v
			}
			return callAitableHelperToolContext(cmd.Context(), "get_record_share_url", toolArgs)
		},
	}
	DeclareLeafMetadata(recordShareUrlCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "record_share_url",
				CanonicalPath:  "aitable.record_share_url",
				CLIPath:        "aitable record share-url",
				PrimaryCLIPath: "aitable record share-url",
			},
			Description: "批量获取记录分享链接（最多 20）。",
			Interface:   aitableHelperMCPInterface("get_record_share_url"),
			Selection: contract.SelectionSpec{
				AgentSummary: "批量获取记录分享链接（最多 20）。",
				UseWhen:      []string{"需要生成记录分享 URL 时"},
				AvoidWhen:    []string{"查记录内容用 query/get"},
				Examples:     []string{"dws aitable record share-url --base-id <BASE_ID> --table-id <TABLE_ID> --record-ids id1,id2"},
			},
		},
	})

	// record upsert：按 recordId 是否存在自动拆分 create / update
	recordUpsertCmd := &cobra.Command{
		Use:   "upsert",
		Short: "批量创建或更新记录（Upsert）",
		Long: `按 records 列表自动判断是创建还是更新：
- 带 recordId 的项 → 走 update（按 recordId 局部更新 cells）
- 不带 recordId 的项 → 走 create（生成新 recordId）

records JSON 结构与 record update 完全一致：[{"recordId": "<可选>", "cells": {...}}, ...]
单次最多 100 条（创建 + 更新合计）。
cells 写入格式见 record create --help（key 支持 fieldId 或当前表内唯一字段名，推荐 fieldId；value 按字段类型）。

可选 --client-token 必须是 UUID v4，仅作用于创建分组，建议发送前生成并持久化。
超时、回执丢失或收到重复 token 错误时，禁止重放整个 upsert（即使使用同一 token）。
使用原 Base/Table/clientToken 调用 aitable +record-write-result 对账创建分组，
并按输入 recordId 独立读回更新分组；unknown 不能证明未写入，不要换新 token 补写。

返回 data: {createdRecordIds: [...], updatedRecordIds: [...]}，分别按链路汇总。



Windows 用户注意：如果 --records JSON 很长，请使用 --records-file 参数指定一个 JSON 文件路径。` + "\n\n" + aitableprotocol.RecordWriteInputHelp + "\n\n" + aitableprotocol.AtomicRecordAttachmentRecoveryHelp + "\n\n" + aitableprotocol.AttachmentReferenceHelp + "\n\n" + aitableprotocol.RecordRecoveryReviewHelp,
		Example: `  # 混合：第 1 条更新（带 recordId），第 2 条创建（不带）
  dws aitable record upsert --base-id BASE_ID --table-id TABLE_ID --records '[
    {"recordId":"rec1","cells":{"fldStatusId":"已完成"}},
    {"cells":{"fldTitleId":"新任务","fldStatusId":"待办"}}
  ]'
  dws aitable record upsert --base-id BASE_ID --table-id TABLE_ID --records-file ./batch.json`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id"); err != nil {
				return err
			}
			recordsStr, err := resolveRecordsFlag(cmd)
			if err != nil {
				return err
			}
			var records []any
			if err := json.Unmarshal([]byte(recordsStr), &records); err != nil {
				return fmt.Errorf("--records JSON parse failed: %w\n  hint: records must be a JSON array like '[{\"recordId\":\"rec1\",\"cells\":{\"fldId\":\"value\"}},{\"cells\":{\"fldId\":\"new\"}}]'", err)
			}
			if len(records) == 0 {
				return fmt.Errorf("--records 必须至少包含 1 条记录")
			}
			if len(records) > 100 {
				return fmt.Errorf("--records 单次最多 100 条，got %d", len(records))
			}
			if err := aitableprotocol.ValidateCreateRows(records, true); err != nil {
				return apperrors.NewValidation(err.Error())
			}
			clientToken, _ := cmd.Flags().GetString("client-token")
			clientToken = strings.TrimSpace(clientToken)
			if err := aitableprotocol.ValidateClientToken(clientToken); err != nil {
				return fmt.Errorf("--client-token: %w", err)
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":  baseID,
				"tableId": mustGetFlag(cmd, "table-id"),
				"records": records,
			}
			if clientToken != "" {
				toolArgs["clientToken"] = clientToken
			}
			return callAitableHelperToolContext(cmd.Context(), "record_upsert", toolArgs)
		},
	}
	DeclareLeafMetadata(recordUpsertCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "record_upsert",
				CanonicalPath:  "aitable.record_upsert",
				CLIPath:        "aitable record upsert",
				PrimaryCLIPath: "aitable record upsert",
			},
			Description: "批量创建或更新（有 recordId 更新，无则创建）。",
			Interface:   aitableHelperMCPInterface("record_upsert"),
			Selection: contract.SelectionSpec{
				AgentSummary: "批量创建或更新（有 recordId 更新，无则创建）。",
				UseWhen:      []string{"一批记录中部分新建部分更新时"},
				AvoidWhen:    []string{"纯新建用 create；纯更新用 update"},
				Examples:     []string{"dws aitable record upsert --base-id <BASE_ID> --table-id <TABLE_ID> --records '[{\"cells\":{\"fldXXX\":\"值\"}}]'"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "records", Required: boolPtr(true), InterfaceType: "array"},
				{Name: "client-token", Property: "clientToken"},
			},
		},
	})

	// record primary-doc-get：查询主键文档
	recordPrimaryDocGetCmd := &cobra.Command{
		Use:   "primary-doc-get",
		Short: "查询记录的主键文档",
		Long: `查询指定记录关联的主键文档 nodeId。
返回的 nodeId 可直接用于 dws doc read/update 的 --node 参数来读写文档内容。
若该记录尚未创建主键文档，nodeId 为 null。`,
		Example: `  dws aitable record primary-doc-get --base-id BASE_ID --table-id TABLE_ID --record-id RECORD_ID`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "record-id"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			return callAitableCompatibleReadToolContext(cmd.Context(), "get_cell_doc", "get_base_primary_doc_id", map[string]any{
				"baseId":   baseID,
				"tableId":  mustGetFlag(cmd, "table-id"),
				"recordId": mustGetFlag(cmd, "record-id"),
			})
		},
	}
	DeclareLeafMetadata(recordPrimaryDocGetCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "record_primary_doc_get",
				CanonicalPath:  "aitable.record_primary_doc_get",
				CLIPath:        "aitable record primary-doc-get",
				PrimaryCLIPath: "aitable record primary-doc-get",
			},
			Description: "查询记录主键文档 nodeId。",
			Interface: aitableCompositeInterface(
				"The CLI prefers aitable/get_cell_doc and conditionally falls back to aitable/get_base_primary_doc_id when the preferred tool is unavailable."),
			Selection: contract.SelectionSpec{
				AgentSummary: "查询记录主键文档 nodeId。",
				UseWhen:      []string{"需要打开记录关联的主键文档时"},
				AvoidWhen:    []string{"仅创建主键文档时用 primary-doc-create；正文读写改用 doc"},
				Examples:     []string{"dws aitable record primary-doc-get --base-id <BASE_ID> --table-id <TABLE_ID> --record-id <RECORD_ID>"},
			},
		},
	})

	// record primary-doc-create：创建主键文档
	recordPrimaryDocCreateCmd := &cobra.Command{
		Use:   "primary-doc-create",
		Short: "为记录创建主键文档",
		Long: `为指定记录创建主键文档（幂等：已存在则返回已有文档的 nodeId）。
返回的 nodeId 可直接用于 dws doc read/update 的 --node 参数来读写文档内容。
fieldId 必须是 primaryDoc 类型的字段。`,
		Example: `  dws aitable record primary-doc-create --base-id BASE_ID --table-id TABLE_ID --field-id FIELD_ID --record-id RECORD_ID`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "field-id", "record-id"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":   baseID,
				"tableId":  mustGetFlag(cmd, "table-id"),
				"fieldId":  mustGetFlag(cmd, "field-id"),
				"recordId": mustGetFlag(cmd, "record-id"),
			}
			if value, _ := cmd.Flags().GetString("doc-name"); value != "" {
				toolArgs["docName"] = value
			}
			if value, _ := cmd.Flags().GetString("template-doc-id"); value != "" {
				toolArgs["templateDocId"] = value
			}
			return callAitableToolContext(cmd.Context(), "create_cell_doc", toolArgs)
		},
	}
	DeclareLeafMetadata(recordPrimaryDocCreateCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "record_primary_doc_create",
				CanonicalPath:  "aitable.record_primary_doc_create",
				CLIPath:        "aitable record primary-doc-create",
				PrimaryCLIPath: "aitable record primary-doc-create",
			},
			Description: "为记录创建主键文档（幂等；field 须 primaryDoc 类型）。",
			Interface:   aitableMCPInterface("create_cell_doc"),
			Selection: contract.SelectionSpec{
				AgentSummary: "为记录创建主键文档（幂等；field 须 primaryDoc 类型）。",
				UseWhen:      []string{"记录尚无主键文档，需要创建时"},
				AvoidWhen:    []string{"仅查询用 primary-doc-get"},
				Examples:     []string{"dws aitable record primary-doc-create --base-id <BASE_ID> --table-id <TABLE_ID> --record-id <RECORD_ID> --field-id <FIELD_ID>"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "doc-name", Property: "docName"},
				{Name: "template-doc-id", Property: "templateDocId"},
			},
		},
	})

	// ── template: 模板搜索 ──────────────────────────────────────

	templateCmd := newGroupCommand(&cobra.Command{Use: "template", Short: "模板搜索", RunE: groupRunE})

	templateSearchCmd := &cobra.Command{
		Use:   "search",
		Short: "搜索模板",
		Long: `按名称关键词搜索 AI 表格模板，支持分页。
返回每个模板的 templateId、name、description，以及分页信息 hasMore / nextCursor。
返回的 templateId 可直接用于 base create。
模板预览链接可通过 https://docs.dingtalk.com/table/template/{templateId} 拼接得到
不传关键词时返回热门模板。`,
		Example: `  dws aitable template search --query "项目管理"
  dws aitable template search`,
		RunE: func(cmd *cobra.Command, args []string) error {
			toolArgs := map[string]any{}
			if q := flagOrFallback(cmd, "query", "keyword"); q != "" {
				toolArgs["query"] = q
			}
			if v, _ := cmd.Flags().GetInt("limit"); v > 0 {
				toolArgs["limit"] = v
			}
			if v, _ := cmd.Flags().GetString("cursor"); v != "" {
				toolArgs["cursor"] = v
			}
			return callAitableToolContext(cmd.Context(), "search_templates", toolArgs)
		},
	}
	DeclareLeafMetadata(templateSearchCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "template_search",
				CanonicalPath:  "aitable.template_search",
				CLIPath:        "aitable template search",
				PrimaryCLIPath: "aitable template search",
			},
			Description: "搜索 AI 表格模板。",
			Interface:   aitableMCPInterface("search_templates"),
			Selection: contract.SelectionSpec{
				AgentSummary: "搜索 AI 表格模板。",
				UseWhen:      []string{"按关键词找 AI 表格模板时"},
				AvoidWhen:    []string{"电子表格模板用 sheet template search"},
				Examples:     []string{"dws aitable template search --query \"项目管理\""},
			},
		},
	})

	// ── attachment: 附件管理 ──────────────────────────────────────

	attachmentCmd := newGroupCommand(&cobra.Command{Use: "attachment", Short: "附件管理", RunE: groupRunE})

	attachmentUploadCmd := &cobra.Command{
		Use:   "upload",
		Short: "准备附件上传",
		Long: `为 attachment 字段文件申请带容量校验的 OSS 直传地址。

该命令只负责准备上传（获取 uploadUrl 和 fileToken），不直接上传文件。
实际文件需由客户端在 MCP 外通过 PUT 请求上传到返回的 uploadUrl，并原样携带返回的 uploadHeaders。

完整流程:
  1. dws aitable attachment upload --base-id <BASE_ID> --file-name photo.png --size 1024
     → 获取 uploadUrl、uploadHeaders 和 fileToken
  2. 为 uploadHeaders 的每一项分别传入 -H；以下假设还返回 X-Upload-Signed：
     curl -X PUT "<uploadUrl>" \
       -H "Content-Type: <uploadHeaders 中 Content-Type 的原值>" \
       -H "X-Upload-Signed: <uploadHeaders 中 X-Upload-Signed 的原值>" \
       --data-binary @photo.png
     → 上传文件到 OSS
  3. dws aitable record create --base-id <BASE_ID> --table-id <TABLE_ID> \
       --records '[{"cells":{"fldAttachId":[{"fileToken":"<fileToken>"}]}}]'
     → 将 fileToken 写入 attachment 字段

注意:
  PUT 请求必须原样携带返回的 uploadHeaders，其中 Content-Type 是本次签名使用的 MIME type。
  未返回 X-Upload-Signed 时删除对应 -H 行；返回其他头时继续逐项添加 -H，不只传示例中的两个头。
  省略 mime-type 时同样使用返回值，不自行猜测或追加 charset。`,
		Example: `  dws aitable attachment upload --base-id BASE_ID --file-name report.xlsx --size 204800
  dws aitable attachment upload --base-id BASE_ID --file-name photo.png --size 1024 --mime-type image/png
  # 查询 baseId: dws aitable base list`,
		RunE: func(cmd *cobra.Command, args []string) error {
			// 手动校验必填参数(避免 validateRequiredFlags 对 Int64 的误判)
			if !cmd.Flags().Changed("base-id") {
				return fmt.Errorf("missing required flag --base-id")
			}
			if !cmd.Flags().Changed("file-name") {
				return fmt.Errorf("missing required flag --file-name")
			}
			if !cmd.Flags().Changed("size") {
				return fmt.Errorf("missing required flag --size")
			}

			size, _ := cmd.Flags().GetInt64("size")

			toolArgs := map[string]any{
				"baseId":   mustGetFlag(cmd, "base-id"),
				"fileName": mustGetFlag(cmd, "file-name"),
				"size":     size,
			}
			if v, _ := cmd.Flags().GetString("mime-type"); v != "" {
				toolArgs["mimeType"] = v
			}
			return callAitableToolContext(cmd.Context(), "prepare_attachment_upload", toolArgs)
		},
	}
	DeclareLeafMetadata(attachmentUploadCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "attachment_upload",
				CanonicalPath:  "aitable.attachment_upload",
				CLIPath:        "aitable attachment upload",
				PrimaryCLIPath: "aitable attachment upload",
			},
			Description: "准备 AI 表格附件上传凭证（不要用钉盘 drive）。",
			Interface:   aitableMCPInterface("prepare_attachment_upload"),
			Selection: contract.SelectionSpec{
				AgentSummary: "准备 AI 表格附件上传凭证（不要用钉盘 drive）。",
				UseWhen:      []string{"需要把文件作为记录附件字段上传时"},
				AvoidWhen:    []string{"禁止改用 drive upload；电子表格附件用 sheet media-upload"},
				Examples:     []string{"dws aitable attachment upload --base-id BASE_ID --file-name report.xlsx --size 204800"},
			},
			// size is validated in RunE (Int64); publish required via ParamDecl
			Parameters: []contract.ParamDecl{
				{Name: "size", Required: boolPtr(true)},
			},
		},
	})

	attachmentRemoveCmd := &cobra.Command{
		Use:   "remove",
		Short: "删除记录附件",
		Long: `删除指定记录中的附件：
- 仅传 --field-id：清空该附件字段
- 仅传 --resource-ids：在该记录所有附件字段中删除匹配附件
- 两者都传：只在指定字段中删除匹配附件

该操作为 best-effort，服务端下游没有 CAS 能力，并发修改同一附件字段时存在覆盖窗口。`,
		Example: `  dws aitable attachment remove --base-id BASE_ID --table-id TABLE_ID --record-id RECORD_ID --field-id FIELD_ID --yes
  dws aitable attachment remove --base-id BASE_ID --table-id TABLE_ID --record-id RECORD_ID --resource-ids res1,res2 --yes`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "base-id", "table-id", "record-id"); err != nil {
				return err
			}
			fieldID, _ := cmd.Flags().GetString("field-id")
			resourceRaw, _ := cmd.Flags().GetString("resource-ids")
			if strings.TrimSpace(fieldID) == "" && strings.TrimSpace(resourceRaw) == "" {
				return fmt.Errorf("必须至少指定 --field-id 或 --resource-ids；不允许无范围删除")
			}
			toolArgs := map[string]any{
				"baseId": mustGetFlag(cmd, "base-id"), "tableId": mustGetFlag(cmd, "table-id"),
				"recordId": mustGetFlag(cmd, "record-id"),
			}
			if strings.TrimSpace(fieldID) != "" {
				toolArgs["fieldId"] = strings.TrimSpace(fieldID)
			}
			if strings.TrimSpace(resourceRaw) != "" {
				resourceIDs := parseCSVValues(resourceRaw)
				if len(resourceIDs) == 0 {
					return fmt.Errorf("--resource-ids 必须包含至少一个附件 resourceId")
				}
				toolArgs["resourceIds"] = resourceIDs
			}
			return callAitableToolContext(cmd.Context(), "remove_attachments", toolArgs)
		},
	}
	DeclareLeafMetadata(attachmentRemoveCmd, LeafSpec{
		Safety: aitableSafetyDestructive(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID: "aitable", Name: "attachment_remove", CanonicalPath: "aitable.attachment_remove",
				CLIPath: "aitable attachment remove", PrimaryCLIPath: "aitable attachment remove",
			},
			Description: "删除记录附件（需确认，存在并发覆盖窗口）。",
			Interface:   aitableMCPInterface("remove_attachments"),
			Result:      aitableRemoveAttachmentsResultSpec(),
			Selection: contract.SelectionSpec{
				AgentSummary: "删除记录附件（需确认，存在并发覆盖窗口）。",
				UseWhen:      []string{"需要清空附件字段或按 resourceId 删除附件时"},
				AvoidWhen:    []string{"只上传附件时用 attachment upload；并发编辑同一记录时先协调写入窗口"},
				Examples:     []string{"dws aitable attachment remove --base-id <BASE_ID> --table-id <TABLE_ID> --record-id <RECORD_ID> --field-id <FIELD_ID>"},
			},
		},
	})

	// ── view: 视图管理 ───────────────────────────────────────────

	viewCmd := newGroupCommand(&cobra.Command{Use: "view", Short: "视图管理", RunE: groupRunE})

	viewGetCmd := &cobra.Command{
		Use:   "get",
		Short: "获取视图详情",
		Long: `获取指定数据表（Table）中的视图（View）完整信息，包括列顺序、筛选、排序、分组、条件格式、自定义配置等。
支持两种模式：
- 显式选择：传入 --view-ids，按入参顺序返回这些视图；单次最多 10 个。
- 默认全量：省略 --view-ids，返回当前表下全部视图，顺序与当前表视图目录一致。` + "\n" + aitableprotocol.ConditionalFormatReadHelp,
		Example: `  dws aitable view get --base-id BASE_ID --table-id TABLE_ID
  dws aitable view get --base-id BASE_ID --table-id TABLE_ID --view-ids view1,view2
  # 查询 baseId: dws aitable base list
  # 查询 tableId: dws aitable table get --base-id <baseId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":  baseID,
				"tableId": mustGetFlag(cmd, "table-id"),
			}
			if v, _ := cmd.Flags().GetString("view-ids"); v != "" {
				toolArgs["viewIds"] = parseCSVValues(v)
			}
			return callAitableToolContext(cmd.Context(), "get_views", toolArgs)
		},
	}
	newHybridGroupCommand(viewGetCmd)

	// ─── view get <attr> 子命令：按属性投影 view 响应 ──────────────
	// card/timebar/aggregate 需要 viewType 校验；filter/sort/group/visible-fields/field-widths 不需要。
	viewGetCardCmd := &cobra.Command{
		Use:   "card",
		Short: "获取视图 card 配置",
		Long: `获取指定视图的 card 配置。
适用视图：Kanban / Gallery。返回对应视图的卡片配置子块（kanbanCard 或 galleryCard）。`,
		Example: `  dws aitable view get card --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAitableViewGetAttr(cmd, "card", "", nil, true)
		},
	}
	DeclareLeafMetadata(viewGetCardCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "view_get_card",
				CanonicalPath:  "aitable.view_get_card",
				CLIPath:        "aitable view get card",
				PrimaryCLIPath: "aitable view get card",
			},
			Description: "读取卡片视图配置",
			Interface:   aitableMCPInterface("get_views"),
			Selection: contract.SelectionSpec{
				AgentSummary: "读取卡片视图配置",
				UseWhen:      []string{"查看卡片视图展示配置时"},
				AvoidWhen:    []string{"修改用 update card"},
				Examples:     []string{"dws aitable view get card --base-id <BASE_ID> --table-id <TABLE_ID> --view-id <VIEW_ID>"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "view-id", Property: "viewIds"},
			},
		},
	})

	viewGetTimebarCmd := &cobra.Command{
		Use:   "timebar",
		Short: "获取视图 timebar 配置",
		Long: `获取指定视图的 timebar 配置。
适用视图：Gantt。返回 ganttTimebar 子块（startField / endField / displayFieldId / timelineScale / colorConfigs / officialHoliday）。`,
		Example: `  dws aitable view get timebar --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAitableViewGetAttr(cmd, "timebar", "ganttTimebar", []string{"Gantt"}, false)
		},
	}
	DeclareLeafMetadata(viewGetTimebarCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "view_get_timebar",
				CanonicalPath:  "aitable.view_get_timebar",
				CLIPath:        "aitable view get timebar",
				PrimaryCLIPath: "aitable view get timebar",
			},
			Description: "读取时间条配置",
			Interface:   aitableMCPInterface("get_views"),
			Selection: contract.SelectionSpec{
				AgentSummary: "读取时间条配置",
				UseWhen:      []string{"查看甘特/时间条配置时"},
				AvoidWhen:    []string{"修改用 update timebar"},
				Examples:     []string{"dws aitable view get timebar --base-id <BASE_ID> --table-id <TABLE_ID> --view-id <VIEW_ID>"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "view-id", Property: "viewIds"},
			},
		},
	})

	viewGetAggregateCmd := &cobra.Command{
		Use:   "aggregate",
		Short: "获取视图 aggregate 配置",
		Long: `获取指定视图的 aggregate 配置。
适用视图：Grid。返回字段聚合统计配置（map[fieldId]→AggregateAction）。`,
		Example: `  dws aitable view get aggregate --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAitableViewGetAttr(cmd, "aggregate", "aggregate", []string{"Grid"}, false)
		},
	}
	DeclareLeafMetadata(viewGetAggregateCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "view_get_aggregate",
				CanonicalPath:  "aitable.view_get_aggregate",
				CLIPath:        "aitable view get aggregate",
				PrimaryCLIPath: "aitable view get aggregate",
			},
			Description: "读取视图聚合配置",
			Interface:   aitableMCPInterface("get_views"),
			Selection: contract.SelectionSpec{
				AgentSummary: "读取视图聚合配置",
				UseWhen:      []string{"查看视图聚合指标时"},
				AvoidWhen:    []string{"修改用 view update aggregate"},
				Examples:     []string{"dws aitable view get aggregate --base-id <BASE_ID> --table-id <TABLE_ID> --view-id <VIEW_ID>"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "view-id", Property: "viewIds"},
			},
		},
	})

	viewGetFilterCmd := &cobra.Command{
		Use:   "filter",
		Short: "获取视图 filter 配置",
		Long: `获取指定视图的 filter 配置。
返回视图当前的筛选规则。所有视图类型都支持。
日期 Scheme 中的 offset/timestamp JSON 类型属于协议的一部分，读取时不会把 number 与 string 视为等价。`,
		Example: `  dws aitable view get filter --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAitableViewGetAttr(cmd, "filter", "filter", nil, false)
		},
	}
	DeclareLeafMetadata(viewGetFilterCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "view_get_filter",
				CanonicalPath:  "aitable.view_get_filter",
				CLIPath:        "aitable view get filter",
				PrimaryCLIPath: "aitable view get filter",
			},
			Description: "读取视图筛选",
			Interface:   aitableMCPInterface("get_views"),
			Selection: contract.SelectionSpec{
				AgentSummary: "读取视图筛选",
				UseWhen:      []string{"查看视图 filter 规则时"},
				AvoidWhen:    []string{"修改用 update filter；记录级临时筛选用 record query --filters"},
				Examples:     []string{"dws aitable view get filter --base-id <BASE_ID> --table-id <TABLE_ID> --view-id <VIEW_ID>"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "view-id", Property: "viewIds"},
			},
		},
	})

	viewGetSortCmd := &cobra.Command{
		Use:   "sort",
		Short: "获取视图 sort 配置",
		Long: `获取指定视图的 sort 配置。
返回视图当前的排序规则数组。所有视图类型都支持。`,
		Example: `  dws aitable view get sort --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAitableViewGetAttr(cmd, "sort", "sort", nil, false)
		},
	}
	DeclareLeafMetadata(viewGetSortCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "view_get_sort",
				CanonicalPath:  "aitable.view_get_sort",
				CLIPath:        "aitable view get sort",
				PrimaryCLIPath: "aitable view get sort",
			},
			Description: "读取视图排序",
			Interface:   aitableMCPInterface("get_views"),
			Selection: contract.SelectionSpec{
				AgentSummary: "读取视图排序",
				UseWhen:      []string{"查看排序规则时"},
				AvoidWhen:    []string{"修改用 update sort；临时排序可用 record query --sort"},
				Examples:     []string{"dws aitable view get sort --base-id <BASE_ID> --table-id <TABLE_ID> --view-id <VIEW_ID>"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "view-id", Property: "viewIds"},
			},
		},
	})

	viewGetGroupCmd := &cobra.Command{
		Use:   "group",
		Short: "获取视图 group 配置",
		Long: `获取指定视图的 group 配置。
返回视图当前的分组规则数组。所有视图类型都支持。`,
		Example: `  dws aitable view get group --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAitableViewGetAttr(cmd, "group", "group", nil, false)
		},
	}
	DeclareLeafMetadata(viewGetGroupCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "view_get_group",
				CanonicalPath:  "aitable.view_get_group",
				CLIPath:        "aitable view get group",
				PrimaryCLIPath: "aitable view get group",
			},
			Description: "读取视图分组",
			Interface:   aitableMCPInterface("get_views"),
			Selection: contract.SelectionSpec{
				AgentSummary: "读取视图分组",
				UseWhen:      []string{"查看分组规则时"},
				AvoidWhen:    []string{"修改用 update group"},
				Examples:     []string{"dws aitable view get group --base-id <BASE_ID> --table-id <TABLE_ID> --view-id <VIEW_ID>"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "view-id", Property: "viewIds"},
			},
		},
	})

	viewGetVisibleFieldsCmd := &cobra.Command{
		Use:   "visible-fields",
		Short: "获取视图 visible-fields 配置",
		Long: `获取指定视图的 visible-fields 配置。
返回视图当前可见字段 ID 列表（即 columns 字段，按显示顺序）。所有视图类型都支持。`,
		Example: `  dws aitable view get visible-fields --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAitableViewGetAttr(cmd, "visible-fields", "columns", nil, false)
		},
	}
	DeclareLeafMetadata(viewGetVisibleFieldsCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "view_get_visible_fields",
				CanonicalPath:  "aitable.view_get_visible_fields",
				CLIPath:        "aitable view get visible-fields",
				PrimaryCLIPath: "aitable view get visible-fields",
			},
			Description: "读取可见字段及顺序",
			Interface:   aitableMCPInterface("get_views"),
			Selection: contract.SelectionSpec{
				AgentSummary: "读取可见字段及顺序",
				UseWhen:      []string{"查看视图可见列顺序时"},
				AvoidWhen:    []string{"调整顺序/显隐用 update visible-fields（这是调字段顺序的入口）"},
				Examples:     []string{"dws aitable view get visible-fields --base-id <BASE_ID> --table-id <TABLE_ID> --view-id <VIEW_ID>"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "view-id", Property: "viewIds"},
			},
		},
	})

	viewGetFieldWidthsCmd := &cobra.Command{
		Use:   "field-widths",
		Short: "获取视图 field-widths 配置",
		Long: `获取指定视图的 field-widths 配置。
适用视图：Grid。返回字段列宽映射（map[fieldId]→width）。注意服务端响应里落在 custom.widthMap，read 路径已自动投影到此。`,
		Example: `  dws aitable view get field-widths --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAitableViewGetAttr(cmd, "field-widths", "custom.widthMap", []string{"Grid"}, false)
		},
	}
	DeclareLeafMetadata(viewGetFieldWidthsCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "view_get_field_widths",
				CanonicalPath:  "aitable.view_get_field_widths",
				CLIPath:        "aitable view get field-widths",
				PrimaryCLIPath: "aitable view get field-widths",
			},
			Description: "读取 Grid 列宽",
			Interface:   aitableMCPInterface("get_views"),
			Selection: contract.SelectionSpec{
				AgentSummary: "读取 Grid 列宽",
				UseWhen:      []string{"查看字段列宽映射时"},
				AvoidWhen:    []string{"修改用 update field-widths"},
				Examples:     []string{"dws aitable view get field-widths --base-id <BASE_ID> --table-id <TABLE_ID> --view-id <VIEW_ID>"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "view-id", Property: "viewIds"},
			},
		},
	})

	viewGetHiddenFieldsCmd := &cobra.Command{
		Use:     "hidden-fields",
		Short:   "获取视图隐藏字段",
		Long:    `获取指定视图中被隐藏的字段 ID 列表。该结果由服务端直接计算，不依赖客户端用全字段减去 visible-fields 推断。`,
		Example: `  dws aitable view get hidden-fields --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "view-id"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			return callAitableToolContext(cmd.Context(), "get_hidden_fields_of_view", map[string]any{
				"baseId":  baseID,
				"tableId": mustGetFlag(cmd, "table-id"),
				"viewId":  mustGetFlag(cmd, "view-id"),
			})
		},
	}
	DeclareLeafMetadata(viewGetHiddenFieldsCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "view_get_hidden_fields",
				CanonicalPath:  "aitable.view_get_hidden_fields",
				CLIPath:        "aitable view get hidden-fields",
				PrimaryCLIPath: "aitable view get hidden-fields",
			},
			Description: "读取视图中被隐藏的字段 ID。",
			Interface:   aitableMCPInterface("get_hidden_fields_of_view"),
			Result:      aitableHiddenFieldsResultSpec(),
			Selection: contract.SelectionSpec{
				AgentSummary: "读取视图中被隐藏的字段 ID。",
				UseWhen:      []string{"需要准确获取某个视图当前隐藏字段时"},
				AvoidWhen:    []string{"需要可见字段及顺序时用 view get visible-fields；调整显隐时用 view update visible-fields"},
				Examples:     []string{"dws aitable view get hidden-fields --base-id <BASE_ID> --table-id <TABLE_ID> --view-id <VIEW_ID>"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "base-id", Property: "baseId", Required: boolPtr(true)},
				{Name: "table-id", Property: "tableId", Required: boolPtr(true)},
				{Name: "view-id", Property: "viewId", Required: boolPtr(true)},
			},
		},
	})

	viewGetCmd.AddCommand(
		viewGetCardCmd,
		viewGetTimebarCmd,
		viewGetAggregateCmd,
		viewGetFilterCmd,
		viewGetSortCmd,
		viewGetGroupCmd,
		viewGetVisibleFieldsCmd,
		viewGetFieldWidthsCmd,
		viewGetHiddenFieldsCmd,
	)

	viewCreateCmd := &cobra.Command{
		Use:   "create",
		Short: "创建视图",
		Long: `在指定数据表（Table）下创建一个新视图（View）。
当前稳定支持的 viewType：Grid、FormDesigner、Gantt、Calendar、Kanban、Gallery。
按状态等字段分列、以记录卡片管理和流转的看板使用 --view-type Kanban；指标趋势分析使用 dashboard create，已有仪表盘或 App 页面内的看板组件使用 chart create 或 app widget create。
若未传 --name，则会按视图类型自动生成不重名名称。
首列字段是每条数据的索引，不支持删除、移动或隐藏。`,
		Example: `  dws aitable view create --base-id BASE_ID --table-id TABLE_ID --view-type Grid
  dws aitable view create --base-id BASE_ID --table-id TABLE_ID --view-type Kanban --name "看板视图"
  dws aitable view create --base-id BASE_ID --table-id TABLE_ID --view-type Grid --config '{"visibleFieldIds":["fld1","fld2"]}'
  # 查询 baseId: dws aitable base list
  # 查询 tableId: dws aitable table get --base-id <baseId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "view-type"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			if err := validateAitableViewType(mustGetFlag(cmd, "view-type")); err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":   baseID,
				"tableId":  mustGetFlag(cmd, "table-id"),
				"viewType": mustGetFlag(cmd, "view-type"),
			}
			if v, _ := cmd.Flags().GetString("name"); v != "" {
				toolArgs["viewName"] = v
			}
			if v, _ := cmd.Flags().GetString("view-sub-type"); v != "" {
				toolArgs["viewSubType"] = v
			}
			if v, _ := cmd.Flags().GetString("desc"); v != "" {
				viewDescription, err := parseAitableJSONObjectFlag("desc", v, false)
				if err != nil {
					return err
				}
				toolArgs["viewDescription"] = viewDescription
			}
			if v, _ := cmd.Flags().GetString("config"); v != "" {
				cfgMap, err := parseAitableJSONObjectFlag("config", v, false)
				if err != nil {
					return err
				}
				if err := normalizeAndValidateViewConfig(cmd.Context(), baseID, mustGetFlag(cmd, "table-id"), cfgMap); err != nil {
					return err
				}
				toolArgs["config"] = cfgMap
			}
			return callMCPToolContext(cmd.Context(), "create_view", toolArgs)
		},
	}
	viewCreateCmd.Long += "\n返回携带 Web 对象定位参数的 url/links；实际定位由 Web 页面处理，链接不代表写后核验完成。"
	DeclareLeafMetadata(viewCreateCmd, LeafSpec{
		Safety: aitableSafetyCreate(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "view_create",
				CanonicalPath:  "aitable.view_create",
				CLIPath:        "aitable view create",
				PrimaryCLIPath: "aitable view create",
			},
			Description: viewCreateCmd.Long,
			Result:      aitableNavigationResultSpec(false),
			Interface:   aitableMCPInterface("create_view"),
			Selection: contract.SelectionSpec{
				AgentSummary: "创建数据表视图；按列管理记录卡片的看板使用 Kanban。",
				UseWhen:      []string{"需要新建 Grid/Kanban/Gantt/Calendar/Gallery/FormDesigner 视图；按状态等字段分列管理记录卡片时选 Kanban；创建表单也可用 form create"},
				AvoidWhen:    []string{"指标趋势分析的仪表盘用 dashboard create；已有仪表盘或 App 页面内的 KANBAN_VIEW 组件用 chart create 或 app widget create", "更新视图配置用对应 view update-*；删除用 view delete"},
				Examples: []string{
					"dws aitable view create --base-id <BASE_ID> --table-id <TABLE_ID> --view-type Grid --name \"默认表格\"",
					"dws aitable view create --base-id <BASE_ID> --table-id <TABLE_ID> --view-type Kanban --name \"项目状态看板\"",
				},
			},
			Parameters: []contract.ParamDecl{
				{Name: "desc", Property: "viewDescription"},
				{Name: "name", Property: "viewName"},
			},
		},
	})

	viewUpdateCmd := &cobra.Command{
		Use:   "update",
		Short: "更新视图",
		Long: `更新指定视图（View）的名称、描述或配置。
当前稳定支持更新：--name、--desc、--config（含 visibleFieldIds、filter、sort、group、fieldWidths）。
fieldWidths 仅支持 Grid 视图。
首列字段是每条数据的索引，不支持删除、移动或隐藏。`,
		Example: `  dws aitable view update --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --name "新视图名"
  dws aitable view update --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --config '{"visibleFieldIds":["fld1","fld2","fld3"]}'
  # 查询 viewId: dws aitable view get --base-id <baseId> --table-id <tableId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "view-id"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":  baseID,
				"tableId": mustGetFlag(cmd, "table-id"),
				"viewId":  mustGetFlag(cmd, "view-id"),
			}
			if v, _ := cmd.Flags().GetString("name"); v != "" {
				toolArgs["newViewName"] = v
			}
			if v, _ := cmd.Flags().GetString("desc"); v != "" {
				viewDescription, err := parseAitableJSONObjectFlag("desc", v, false)
				if err != nil {
					return err
				}
				toolArgs["viewDescription"] = viewDescription
			}
			if v, _ := cmd.Flags().GetString("config"); v != "" {
				cfgMap, err := parseAitableJSONObjectFlag("config", v, false)
				if err != nil {
					return err
				}
				if err := normalizeAndValidateViewConfig(cmd.Context(), baseID, mustGetFlag(cmd, "table-id"), cfgMap); err != nil {
					return err
				}
				toolArgs["config"] = cfgMap
			}
			return callAitableToolContext(cmd.Context(), "update_view", toolArgs)
		},
	}
	newHybridGroupCommand(viewUpdateCmd)

	// ─── view update <attr> 子命令：按属性局部更新 ────────────────────

	// view update card: 同时支持 Kanban / Gallery，preflight 拿 viewType dispatch
	viewUpdateCardCmd := &cobra.Command{
		Use:   "card",
		Short: "更新视图 card 配置（Kanban / Gallery）",
		Long: `按属性局部更新视图的 card 配置。preflight 调 get_views 拿 viewType 后分发：
  - Kanban → kanbanCard {coverFieldId, coverResizeMode, hiddenFieldTitle}
  - Gallery → galleryCard {coverMode, coverFieldId, coverResizeMode, displayFieldName}
typed flag 与 --json 同时存在时，typed flag 优先。--no-cover 与 --cover-field-id 互斥。`,
		Example: `  dws aitable view update card --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --cover-field-id fldXXX --cover-resize-mode contain
  dws aitable view update card --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --no-cover
  dws aitable view update card --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --cover-mode auto       # Gallery
  dws aitable view update card --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --json '{"hiddenFieldTitle":true}'`,
		RunE: func(cmd *cobra.Command, args []string) error {
			// flag 级互斥先校验，避免无效请求触发 preflight GET
			noCover, _ := cmd.Flags().GetBool("no-cover")
			coverFieldID, _ := cmd.Flags().GetString("cover-field-id")
			if noCover && coverFieldID != "" {
				return fmt.Errorf("--no-cover 与 --cover-field-id 互斥，请只指定一个")
			}
			baseID, tableID, viewID, blockKey, err := viewUpdateCommonPreflight(cmd, "card", nil, true)
			if err != nil {
				return err
			}
			typed := map[string]any{}
			if noCover {
				typed["coverFieldId"] = "NONE"
			} else if coverFieldID != "" {
				typed["coverFieldId"] = coverFieldID
			}
			collectStringFlag(cmd, "cover-resize-mode", "coverResizeMode", typed)
			// 以下两个为 Kanban / Gallery 独占字段，但 server 端不强校验，多传也不会报错
			collectBoolFlag(cmd, "hidden-field-title", "hiddenFieldTitle", typed)
			collectStringFlag(cmd, "cover-mode", "coverMode", typed)
			collectBoolFlag(cmd, "display-field-name", "displayFieldName", typed)
			jsonStr, _ := cmd.Flags().GetString("json")
			block, err := mergeUpdateBlock(jsonStr, typed)
			if err != nil {
				return err
			}
			return callUpdateViewWithBlock(cmd.Context(), baseID, tableID, viewID, blockKey, block, nil)
		},
	}
	DeclareLeafMetadata(viewUpdateCardCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "view_update_card",
				CanonicalPath:  "aitable.view_update_card",
				CLIPath:        "aitable view update card",
				PrimaryCLIPath: "aitable view update card",
			},
			Description: "更新卡片视图配置 返回携带目标标识的对象访问链接；实际定位由 Web 页面处理。",
			Result:      aitableNavigationResultSpec(false),
			Interface:   aitableCompositeInterface("The CLI performs an aitable/get_views preflight, locally transforms the requested configuration, and then calls aitable/update_view; the two-call workflow has no single direct MCP interface."),
			Selection: contract.SelectionSpec{
				AgentSummary: "更新卡片视图配置",
				UseWhen:      []string{"调整卡片封面/标题字段时"},
				AvoidWhen:    []string{"只读用 get card"},
				Examples: []string{
					"dws aitable view update card --base-id BASE_ID --table-id TABLE_ID --view-id KANBAN_ID --cover-field-id fldAttachment --cover-resize-mode contain",
					"dws aitable view update card --base-id BASE_ID --table-id TABLE_ID --view-id KANBAN_ID --no-cover",
				},
			},
			Parameters: []contract.ParamDecl{
				{Name: "json", Required: boolPtr(false)},
			},
		},
	})

	viewUpdateTimebarCmd := &cobra.Command{
		Use:   "timebar",
		Short: "更新视图 timebar 配置（仅 Gantt）",
		Long: `按属性局部更新 Gantt 视图的 ganttTimebar 配置。
子字段：startField / endField (date 字段) / displayFieldId / timelineScale (year|quarter|month|weeks) /
colorConfigs (JSON 数组) / officialHoliday (bool)。
` + aitableprotocol.GanttColorHelp,
		Example: `  dws aitable view update timebar --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --start-field fldStart --end-field fldEnd --timeline-scale month
  dws aitable view update timebar --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --json '{"colorConfigs":[]}'`,
		RunE: func(cmd *cobra.Command, args []string) error {
			baseID, tableID, viewID, blockKey, err := viewUpdateCommonPreflight(cmd, "ganttTimebar", []string{"Gantt"}, false)
			if err != nil {
				return err
			}
			typed := map[string]any{}
			collectStringFlag(cmd, "start-field", "startField", typed)
			collectStringFlag(cmd, "end-field", "endField", typed)
			collectStringFlag(cmd, "display-field-id", "displayFieldId", typed)
			collectStringFlag(cmd, "timeline-scale", "timelineScale", typed)
			collectBoolFlag(cmd, "official-holiday", "officialHoliday", typed)
			if v, _ := cmd.Flags().GetString("color-configs"); v != "" {
				var arr []any
				if err := json.Unmarshal([]byte(v), &arr); err != nil {
					return fmt.Errorf("--color-configs 必须是 JSON 数组: %w", err)
				}
				typed["colorConfigs"] = arr
			}
			jsonStr, _ := cmd.Flags().GetString("json")
			block, err := mergeUpdateBlock(jsonStr, typed)
			if err != nil {
				return err
			}
			return callUpdateViewWithBlock(cmd.Context(), baseID, tableID, viewID, blockKey, block, nil)
		},
	}
	DeclareLeafMetadata(viewUpdateTimebarCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "view_update_timebar",
				CanonicalPath:  "aitable.view_update_timebar",
				CLIPath:        "aitable view update timebar",
				PrimaryCLIPath: "aitable view update timebar",
			},
			Description: "更新时间条配置 返回携带目标标识的对象访问链接；实际定位由 Web 页面处理。",
			Result:      aitableNavigationResultSpec(false),
			Interface:   aitableCompositeInterface("The CLI performs an aitable/get_views preflight, locally transforms the requested configuration, and then calls aitable/update_view; the two-call workflow has no single direct MCP interface."),
			Selection: contract.SelectionSpec{
				AgentSummary: "更新时间条配置",
				UseWhen:      []string{"调整甘特时间条字段时"},
				AvoidWhen:    []string{"只读用 get timebar"},
				Examples: []string{
					"dws aitable view update timebar --base-id BASE_ID --table-id TABLE_ID --view-id GANTT_ID --start-field fldStart --end-field fldEnd --timeline-scale month",
					"dws aitable view update timebar --base-id BASE_ID --table-id TABLE_ID --view-id GANTT_ID --official-holiday=true",
				},
			},
			Parameters: []contract.ParamDecl{
				{Name: "json", Property: "config.ganttTimebar", Required: boolPtr(false)},
				{Name: "color-configs", Property: "config.ganttTimebar.colorConfigs", Description: aitableprotocol.GanttColorHelp},
				{Name: "display-field-id", Property: "config.ganttTimebar.displayFieldId"},
				{Name: "end-field", Property: "config.ganttTimebar.endField"},
				{Name: "official-holiday", Property: "config.ganttTimebar.officialHoliday"},
				{Name: "start-field", Property: "config.ganttTimebar.startField"},
				{Name: "timeline-scale", Property: "config.ganttTimebar.timelineScale"},
			},
		},
	})

	viewUpdateAggregateCmd := &cobra.Command{
		Use:   "aggregate",
		Short: "更新视图字段聚合统计（仅 Grid）",
		Long: `更新 Grid 视图的 aggregate 配置。value 为 map[fieldId]→AggregateAction string，
传 null 清除单个字段聚合。便捷 flag：--field-id / --action 单字段写入；--clear-field-id 单/多清除。`,
		Example: `  dws aitable view update aggregate --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --field-id fldX --action SUM
  dws aitable view update aggregate --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --clear-field-id fldX,fldY
  dws aitable view update aggregate --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --json '{"fldA":"AVG","fldB":"MAX"}'`,
		RunE: func(cmd *cobra.Command, args []string) error {
			baseID, tableID, viewID, blockKey, err := viewUpdateCommonPreflight(cmd, "aggregate", []string{"Grid"}, false)
			if err != nil {
				return err
			}
			typed := map[string]any{}
			fldID, _ := cmd.Flags().GetString("field-id")
			action, _ := cmd.Flags().GetString("action")
			if (fldID == "") != (action == "") {
				return fmt.Errorf("--field-id 与 --action 必须同时指定（或同时省略）")
			}
			if fldID != "" {
				typed[fldID] = action
			}
			if v, _ := cmd.Flags().GetString("clear-field-id"); v != "" {
				for _, k := range parseCSVValues(v) {
					typed[k] = nil
				}
			}
			jsonStr, _ := cmd.Flags().GetString("json")
			block, err := mergeUpdateBlock(jsonStr, typed)
			if err != nil {
				return err
			}
			return callUpdateViewWithBlock(cmd.Context(), baseID, tableID, viewID, blockKey, block, nil)
		},
	}
	DeclareLeafMetadata(viewUpdateAggregateCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "view_update_aggregate",
				CanonicalPath:  "aitable.view_update_aggregate",
				CLIPath:        "aitable view update aggregate",
				PrimaryCLIPath: "aitable view update aggregate",
			},
			Description: "更新视图聚合配置 返回携带目标标识的对象访问链接；实际定位由 Web 页面处理。",
			Result:      aitableNavigationResultSpec(false),
			Interface:   aitableCompositeInterface("The CLI performs an aitable/get_views preflight, locally transforms the requested configuration, and then calls aitable/update_view; the two-call workflow has no single direct MCP interface."),
			Selection: contract.SelectionSpec{
				AgentSummary: "更新视图聚合配置",
				UseWhen:      []string{"需要改聚合指标时"},
				AvoidWhen:    []string{"只读用 get aggregate"},
				Examples:     []string{"dws aitable view update aggregate --base-id BASE_ID --table-id TABLE_ID --view-id GRID_ID --field-id fldX --action SUM"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "json", Required: boolPtr(false)},
			},
		},
	})

	viewUpdateFieldWidthsCmd := &cobra.Command{
		Use:   "field-widths",
		Short: "更新视图字段列宽（仅 Grid）",
		Long:  `更新 Grid 视图的字段列宽。value 为 map[fieldId]→width(int)，可单字段或批量。`,
		Example: `  dws aitable view update field-widths --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --field-id fldX --width 200
  dws aitable view update field-widths --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --json '{"fldA":120,"fldB":200}'`,
		RunE: func(cmd *cobra.Command, args []string) error {
			baseID, tableID, viewID, blockKey, err := viewUpdateCommonPreflight(cmd, "fieldWidths", []string{"Grid"}, false)
			if err != nil {
				return err
			}
			typed := map[string]any{}
			fldID, _ := cmd.Flags().GetString("field-id")
			width, _ := cmd.Flags().GetInt("width")
			if (fldID == "") != !cmd.Flags().Changed("width") {
				return fmt.Errorf("--field-id 与 --width 必须同时指定（或同时省略）")
			}
			if fldID != "" {
				typed[fldID] = width
			}
			jsonStr, _ := cmd.Flags().GetString("json")
			block, err := mergeUpdateBlock(jsonStr, typed)
			if err != nil {
				return err
			}
			return callUpdateViewWithBlock(cmd.Context(), baseID, tableID, viewID, blockKey, block, nil)
		},
	}
	DeclareLeafMetadata(viewUpdateFieldWidthsCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "view_update_field_widths",
				CanonicalPath:  "aitable.view_update_field_widths",
				CLIPath:        "aitable view update field-widths",
				PrimaryCLIPath: "aitable view update field-widths",
			},
			Description: "更新 Grid 列宽 返回携带目标标识的对象访问链接；实际定位由 Web 页面处理。",
			Result:      aitableNavigationResultSpec(false),
			Interface:   aitableCompositeInterface("The CLI performs an aitable/get_views preflight, locally transforms the requested configuration, and then calls aitable/update_view; the two-call workflow has no single direct MCP interface."),
			Selection: contract.SelectionSpec{
				AgentSummary: "更新 Grid 列宽",
				UseWhen:      []string{"调整列宽时"},
				AvoidWhen:    []string{"只读用 get field-widths"},
				Examples:     []string{"dws aitable view update field-widths --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --field-id fldX --width 200"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "json", Required: boolPtr(false)},
			},
		},
	})

	viewUpdateVisibleFieldsCmd := &cobra.Command{
		Use:   "visible-fields",
		Short: "更新视图可见字段列表",
		Long: `按属性更新视图的 visibleFieldIds（即列顺序）。传入的字段 ID 列表
完全替换原有顺序；首列字段不可隐藏。所有视图类型都支持。`,
		Example: `  dws aitable view update visible-fields --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --field-ids fld1,fld2,fld3
  dws aitable view update visible-fields --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --json '["fld1","fld2"]'`,
		RunE: func(cmd *cobra.Command, args []string) error {
			baseID, tableID, viewID, _, err := viewUpdateCommonPreflight(cmd, "visibleFieldIds", nil, false)
			if err != nil {
				return err
			}
			var fieldIDs []string
			if v, _ := cmd.Flags().GetString("field-ids"); v != "" {
				fieldIDs = parseCSVValues(v)
			}
			if jsonStr, _ := cmd.Flags().GetString("json"); jsonStr != "" {
				var arr []any
				if err := json.Unmarshal([]byte(jsonStr), &arr); err != nil {
					return fmt.Errorf("--json 必须是字符串数组: %w", err)
				}
				// --json 优先（与其他 update 子命令"typed 优先"相反，因为 visible-fields
				// 不存在 key-level 合并；只能整组替换）。若同时设置则提示。
				if len(fieldIDs) > 0 {
					fmt.Fprintf(os.Stderr, "⚠️  --json 与 --field-ids 同时设置，使用 --json 的值\n")
				}
				fieldIDs = nil
				for _, e := range arr {
					if s, ok := e.(string); ok {
						fieldIDs = append(fieldIDs, s)
					} else {
						return fmt.Errorf("--json 数组元素必须是字符串，got %T", e)
					}
				}
			}
			if len(fieldIDs) == 0 {
				return fmt.Errorf("必须指定 --field-ids 或 --json 之一")
			}
			return callUpdateViewWithBlock(cmd.Context(), baseID, tableID, viewID, "visibleFieldIds", fieldIDs, nil)
		},
	}
	DeclareLeafMetadata(viewUpdateVisibleFieldsCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "view_update_visible_fields",
				CanonicalPath:  "aitable.view_update_visible_fields",
				CLIPath:        "aitable view update visible-fields",
				PrimaryCLIPath: "aitable view update visible-fields",
			},
			Description: "更新可见字段列表与顺序 返回携带目标标识的对象访问链接；实际定位由 Web 页面处理。",
			Result:      aitableNavigationResultSpec(false),
			Interface:   aitableMCPInterface("update_view"),
			Selection: contract.SelectionSpec{
				AgentSummary: "更新可见字段列表与顺序",
				UseWhen:      []string{"用户要移动字段/调整列顺序时必须走本命令"},
				AvoidWhen:    []string{"没有独立 field reorder；只读用 get visible-fields；首列字段须保留第一位"},
				Examples:     []string{"dws aitable view update visible-fields --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --field-ids fld1,fld2,fld3"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "field-ids", Property: "config.visibleFieldIds", Required: boolPtr(true)},
				{Name: "json", Property: "config.visibleFieldIds"},
			},
		},
	})

	// view update filter / sort / group：纯 --json 入口，复用 normalize helper 做数组化
	viewUpdateFilterCmd := &cobra.Command{
		Use:   "filter",
		Short: "更新视图 filter 配置",
		Long: `按属性更新视图的 filter 数组每项为 {operator,operands} 配置（整组替换）。
[{"operator":"and","operands":[{"operator":"eq","operands":["fldX","value"]}]}]
若传对象会自动 wrap 为数组；空数组 [] 清空筛选；neq/not_eq 会明确提示改用 ne；其他非法格式拒绝。

叶子条件数组默认按 AND；OR 必须使用唯一根节点 [{"operator":"or","operands":[...]}]。
仅支持一层 AND/OR，根节点的 operands 只能是叶子条件，不能继续嵌套逻辑组。

View 日期 Scheme（不要与 record query 的日期字符串协议混用）：
- 今天/本周/本月/今年等相对周期：date_eq + {"type":"relative","period":"day|week|month|year","offset":JSON整数}
- 过去/未来 X 天：from_now + {"type":"relative","period":"day","offset":"有符号天数字符串"}
- 指定日期：date_eq + {"type":"exact","timestamp":Unix毫秒JSON整数}

类型是协议的一部分：date_eq.relative.offset 和 exact.timestamp 必须是 JSON number；
from_now.offset 必须是 JSON string。写入后命令会独立读取并按原始 JSON 类型验证。

人员、部门、群组字段必须使用结构化稳定身份，或显式传 {"entityName":"显示名称"}：
- user/person：{"userId":"...","corpId":"..."} 或 {"userRef":"..."}
- department：{"departmentId":"..."}；只有名称时传 {"entityName":"客户成功部"}
- group：{"cid":"..."} 或 {"openConversationId":"..."}，二选一；转换由 MCP 负责
名称只在唯一精确匹配时自动解析；重名、模糊、未找到或候选不完整时不会执行 update_view。
实体字段不接受含义不明的裸字符串。`,
		Example: `  # 本月：offset 是 JSON number
  dws aitable view update filter --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --json '[{"operator":"and","operands":[{"operator":"date_eq","operands":["fldDate",{"type":"relative","period":"month","offset":0}]}]}]'
  # 过去 30 天：offset 是 JSON string
  dws aitable view update filter --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --json '[{"operator":"and","operands":[{"operator":"from_now","operands":["fldDate",{"type":"relative","period":"day","offset":"-30"}]}]}]'
  # 指定日期：timestamp 是目标时区当天 00:00 的 Unix 毫秒 JSON number
  dws aitable view update filter --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --json '[{"operator":"and","operands":[{"operator":"date_eq","operands":["fldDate",{"type":"exact","timestamp":1786896000000}]}]}]'
  # 单层 OR
  dws aitable view update filter --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --json '[{"operator":"or","operands":[{"operator":"eq","operands":["fldStatus","待办"]},{"operator":"eq","operands":["fldStatus","进行中"]}]}]'
  # 部门名称会先只读解析为唯一 departmentId，再执行一次更新
  dws aitable view update filter --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --json '[{"operator":"and","operands":[{"operator":"eq","operands":["fldDept",{"entityName":"客户成功部"}]}]}]'`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAitableViewUpdateFilter(cmd)
		},
	}
	DeclareLeafMetadata(viewUpdateFilterCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "view_update_filter",
				CanonicalPath:  "aitable.view_update_filter",
				CLIPath:        "aitable view update filter",
				PrimaryCLIPath: "aitable view update filter",
			},
			Description: "更新视图筛选 返回携带目标标识的对象访问链接；实际定位由 Web 页面处理。",
			Result:      aitableNavigationResultSpec(false),
			Interface:   aitableMCPInterface("update_view"),
			Selection: contract.SelectionSpec{
				AgentSummary: "更新视图筛选",
				UseWhen:      []string{"固化视图筛选条件时；实体显示名称需要先解析为稳定身份；相对日期必须使用 View 专用 Scheme 并保留 JSON number/string 类型"},
				AvoidWhen:    []string{"一次性查询过滤用 record query --filters；不要把 View 日期对象传给 record query，不要把实体名称作为裸字符串；群组 cid 与 openConversationId 不能同时提供"},
				Examples:     []string{"dws aitable view update filter --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --json '[{\"operator\":\"and\",\"operands\":[{\"operator\":\"date_eq\",\"operands\":[\"fldDate\",{\"type\":\"relative\",\"period\":\"month\",\"offset\":0}]}]}]'"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "json", Property: "config.filter", Required: boolPtr(true)},
			},
		},
	})

	viewUpdateSortCmd := &cobra.Command{
		Use:   "sort",
		Short: "更新视图 sort 配置",
		Long: `按属性更新视图的 sort 数组每项为 {fieldId,direction} 配置（整组替换）。
[{"fieldId":"fldX","direction":"asc"}]
若传对象会自动 wrap 为数组；其他非法格式拒绝。`,
		Example: `  dws aitable view update sort --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --json '[{"fieldId":"fldX","direction":"asc"}]'`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAitableViewUpdateArray(cmd, "sort")
		},
	}
	DeclareLeafMetadata(viewUpdateSortCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "view_update_sort",
				CanonicalPath:  "aitable.view_update_sort",
				CLIPath:        "aitable view update sort",
				PrimaryCLIPath: "aitable view update sort",
			},
			Description: "更新视图排序 返回携带目标标识的对象访问链接；实际定位由 Web 页面处理。",
			Result:      aitableNavigationResultSpec(false),
			Interface:   aitableMCPInterface("update_view"),
			Selection: contract.SelectionSpec{
				AgentSummary: "更新视图排序",
				UseWhen:      []string{"固化视图排序时"},
				AvoidWhen:    []string{"一次性查询排序用 record query --sort"},
				Examples:     []string{"dws aitable view update sort --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --json '[{\"fieldId\":\"fldX\",\"direction\":\"asc\"}]'"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "json", Property: "config.sort"},
			},
		},
	})

	viewUpdateGroupCmd := &cobra.Command{
		Use:   "group",
		Short: "更新视图 group 配置",
		Long: `按属性更新视图的 group 数组每项为 {fieldId,direction} 配置（整组替换）。
[{"fieldId":"fldX","direction":"asc"}]
若传对象会自动 wrap 为数组；其他非法格式拒绝。`,
		Example: `  dws aitable view update group --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --json '[{"fieldId":"fldX","direction":"asc"}]'`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAitableViewUpdateArray(cmd, "group")
		},
	}
	DeclareLeafMetadata(viewUpdateGroupCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "view_update_group",
				CanonicalPath:  "aitable.view_update_group",
				CLIPath:        "aitable view update group",
				PrimaryCLIPath: "aitable view update group",
			},
			Description: "更新视图分组 返回携带目标标识的对象访问链接；实际定位由 Web 页面处理。",
			Result:      aitableNavigationResultSpec(false),
			Interface:   aitableMCPInterface("update_view"),
			Selection: contract.SelectionSpec{
				AgentSummary: "更新视图分组",
				UseWhen:      []string{"设置分组字段时"},
				AvoidWhen:    []string{"只读用 get group"},
				Examples:     []string{"dws aitable view update group --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --json '[{\"fieldId\":\"fldX\",\"direction\":\"asc\"}]'"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "json", Property: "config.group"},
			},
		},
	})

	viewUpdateNameCmd := &cobra.Command{
		Use:     "name",
		Short:   "重命名视图（= view update --name 的便捷子命令）",
		Long:    `重命名指定视图，等价于 dws aitable view update --name X。无 config 参数。`,
		Example: `  dws aitable view update name --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --name "新视图名"`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "view-id", "name"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			newName, _ := cmd.Flags().GetString("name")
			return callUpdateViewWithBlock(cmd.Context(), baseID, mustGetFlag(cmd, "table-id"), mustGetFlag(cmd, "view-id"),
				"", nil, map[string]any{"newViewName": newName})
		},
	}
	DeclareLeafMetadata(viewUpdateNameCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "view_update_name",
				CanonicalPath:  "aitable.view_update_name",
				CLIPath:        "aitable view update name",
				PrimaryCLIPath: "aitable view update name",
			},
			Description: "重命名视图 返回携带目标标识的对象访问链接；实际定位由 Web 页面处理。",
			Result:      aitableNavigationResultSpec(false),
			Interface:   aitableMCPInterface("update_view"),
			Selection: contract.SelectionSpec{
				AgentSummary: "重命名视图",
				UseWhen:      []string{"只需改视图名称时"},
				AvoidWhen:    []string{"改筛选/排序等用对应 update-*"},
				Examples:     []string{"dws aitable view update name --base-id <BASE_ID> --table-id <TABLE_ID> --view-id <VIEW_ID> --name \"新视图名\""},
			},
			Parameters: []contract.ParamDecl{
				{Name: "name", Property: "newViewName"},
			},
		},
	})

	viewUpdateCmd.AddCommand(
		viewUpdateCardCmd, viewUpdateTimebarCmd, viewUpdateAggregateCmd,
		viewUpdateFieldWidthsCmd, viewUpdateVisibleFieldsCmd,
		viewUpdateFilterCmd, viewUpdateSortCmd, viewUpdateGroupCmd,
		viewUpdateNameCmd,
	)

	// ─── 新增子命令：lock / frozen-cols / row-height / fill-color-rule / duplicate ───

	// commonViewArgs: lock/frozen-cols/row-height 等独立工具的公共三元组拼装
	commonViewArgs := func(cmd *cobra.Command) (map[string]any, error) {
		if err := validateRequiredFlags(cmd, "table-id", "view-id"); err != nil {
			return nil, err
		}
		baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"baseId":  baseID,
			"tableId": mustGetFlag(cmd, "table-id"),
			"viewId":  mustGetFlag(cmd, "view-id"),
		}, nil
	}

	// view get lock：调 get_view_lock_status
	viewGetLockCmd := &cobra.Command{
		Use:   "lock",
		Short: "获取视图锁定状态",
		Long: `获取指定视图的锁定状态。返回 {baseId, tableId, viewId, locked: <bool>}：
locked 为 true 表示视图已锁定，false 表示未锁定。`,
		Example: `  dws aitable view get lock --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID`,
		RunE: func(cmd *cobra.Command, args []string) error {
			toolArgs, err := commonViewArgs(cmd)
			if err != nil {
				return err
			}
			return callAitableHelperToolContext(cmd.Context(), "get_view_lock_status", toolArgs)
		},
	}
	DeclareLeafMetadata(viewGetLockCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "view_get_lock",
				CanonicalPath:  "aitable.view_get_lock",
				CLIPath:        "aitable view get lock",
				PrimaryCLIPath: "aitable view get lock",
			},
			Description: "读取视图锁状态",
			Interface:   aitableHelperMCPInterface("get_view_lock_status"),
			Selection: contract.SelectionSpec{
				AgentSummary: "读取视图锁状态",
				UseWhen:      []string{"确认视图是否锁定时"},
				AvoidWhen:    []string{"加锁用 view lock"},
				Examples:     []string{"dws aitable view get lock --base-id <BASE_ID> --table-id <TABLE_ID> --view-id <VIEW_ID>"},
			},
		},
	})

	// view lock：调 lock_or_unlock_view（默认 action=lock，--off 时 action=unlock）
	viewLockCmd := &cobra.Command{
		Use:   "lock",
		Short: "锁定/解锁视图",
		Long: `锁定指定视图，禁止他人编辑。默认锁定；传 --off 解锁。
返回 {baseId, tableId, viewId, action, locked}。`,
		Example: `  dws aitable view lock --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID
  dws aitable view lock --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --off`,
		RunE: func(cmd *cobra.Command, args []string) error {
			toolArgs, err := commonViewArgs(cmd)
			if err != nil {
				return err
			}
			action := "lock"
			if off, _ := cmd.Flags().GetBool("off"); off {
				action = "unlock"
			}
			toolArgs["action"] = action
			return callAitableHelperToolContext(cmd.Context(), "lock_or_unlock_view", toolArgs)
		},
	}
	DeclareLeafMetadata(viewLockCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "view_lock",
				CanonicalPath:  "aitable.view_lock",
				CLIPath:        "aitable view lock",
				PrimaryCLIPath: "aitable view lock",
			},
			Description: "锁定或管理视图锁。",
			Interface:   aitableHelperMCPInterface("lock_or_unlock_view"),
			Selection: contract.SelectionSpec{
				AgentSummary: "锁定或管理视图锁。",
				UseWhen:      []string{"需要锁定视图防止他人改配置时"},
				AvoidWhen:    []string{"查看锁状态用 view get lock"},
				Examples:     []string{"dws aitable view lock --base-id <BASE_ID> --table-id <TABLE_ID> --view-id <VIEW_ID>"},
			},
		},
	})

	// view get frozen-cols：调 get_frozen_columns_of_view
	viewGetFrozenColsCmd := &cobra.Command{
		Use:   "frozen-cols",
		Short: "获取视图冻结列数",
		Long: `获取指定视图当前冻结的左侧列数。
返回 {baseId, tableId, viewId, count}：count 为 null 表示视图未显式设置冻结列。`,
		Example: `  dws aitable view get frozen-cols --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID`,
		RunE: func(cmd *cobra.Command, args []string) error {
			toolArgs, err := commonViewArgs(cmd)
			if err != nil {
				return err
			}
			return callAitableHelperToolContext(cmd.Context(), "get_frozen_columns_of_view", toolArgs)
		},
	}
	DeclareLeafMetadata(viewGetFrozenColsCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "view_get_frozen_cols",
				CanonicalPath:  "aitable.view_get_frozen_cols",
				CLIPath:        "aitable view get frozen-cols",
				PrimaryCLIPath: "aitable view get frozen-cols",
			},
			Description: "读取冻结列",
			Interface:   aitableHelperMCPInterface("get_frozen_columns_of_view"),
			Selection: contract.SelectionSpec{
				AgentSummary: "读取冻结列",
				UseWhen:      []string{"查看冻结列数时"},
				AvoidWhen:    []string{"修改用 update frozen-cols"},
				Examples:     []string{"dws aitable view get frozen-cols --base-id <BASE_ID> --table-id <TABLE_ID> --view-id <VIEW_ID>"},
			},
		},
	})

	// view update frozen-cols：调 set_frozen_columns_of_view，--count int 必填
	viewUpdateFrozenColsCmd := &cobra.Command{
		Use:   "frozen-cols",
		Short: "更新视图冻结列数",
		Long: `设置视图冻结列数。--count N 表示从首列起冻结 N 列；--count 0 表示取消冻结。
返回 {baseId, tableId, viewId, count}。`,
		Example: `  dws aitable view update frozen-cols --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --count 1
  dws aitable view update frozen-cols --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --count 0`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "view-id"); err != nil {
				return err
			}
			if !cmd.Flags().Changed("count") {
				return fmt.Errorf("必须指定 --count")
			}
			count, _ := cmd.Flags().GetInt("count")
			if count < 0 {
				return fmt.Errorf("--count 必须 >= 0，got %d", count)
			}
			toolArgs, err := commonViewArgs(cmd)
			if err != nil {
				return err
			}
			toolArgs["count"] = count
			return callAitableHelperToolContext(cmd.Context(), "set_frozen_columns_of_view", toolArgs)
		},
	}
	DeclareLeafMetadata(viewUpdateFrozenColsCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "view_update_frozen_cols",
				CanonicalPath:  "aitable.view_update_frozen_cols",
				CLIPath:        "aitable view update frozen-cols",
				PrimaryCLIPath: "aitable view update frozen-cols",
			},
			Description: "更新冻结列",
			Interface:   aitableHelperMCPInterface("set_frozen_columns_of_view"),
			Selection: contract.SelectionSpec{
				AgentSummary: "更新冻结列",
				UseWhen:      []string{"设置冻结列数时"},
				AvoidWhen:    []string{"只读用 get frozen-cols"},
				Examples:     []string{"dws aitable view update frozen-cols --base-id <BASE_ID> --table-id <TABLE_ID> --view-id <VIEW_ID> --count 1"},
			},
		},
	})

	// view get row-height：调 get_cell_height_of_view
	viewGetRowHeightCmd := &cobra.Command{
		Use:   "row-height",
		Short: "获取视图行高（单元格高度）",
		Long: `获取指定视图当前的单元格行高，单位为像素。
返回 {baseId, tableId, viewId, cellHeight}：cellHeight 为 null 表示视图未显式设置（前端实际显示回落到默认 32px）。`,
		Example: `  dws aitable view get row-height --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID`,
		RunE: func(cmd *cobra.Command, args []string) error {
			toolArgs, err := commonViewArgs(cmd)
			if err != nil {
				return err
			}
			return callAitableHelperToolContext(cmd.Context(), "get_cell_height_of_view", toolArgs)
		},
	}
	DeclareLeafMetadata(viewGetRowHeightCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "view_get_row_height",
				CanonicalPath:  "aitable.view_get_row_height",
				CLIPath:        "aitable view get row-height",
				PrimaryCLIPath: "aitable view get row-height",
			},
			Description: "读取行高",
			Interface:   aitableHelperMCPInterface("get_cell_height_of_view"),
			Selection: contract.SelectionSpec{
				AgentSummary: "读取行高",
				UseWhen:      []string{"查看行高配置时"},
				AvoidWhen:    []string{"修改用 update row-height"},
				Examples:     []string{"dws aitable view get row-height --base-id <BASE_ID> --table-id <TABLE_ID> --view-id <VIEW_ID>"},
			},
		},
	})

	// view update row-height：调 set_cell_height_of_view，--cell-height int 必填（像素）
	viewUpdateRowHeightCmd := &cobra.Command{
		Use:   "row-height",
		Short: "更新视图行高（单元格高度）",
		Long: `设置视图单元格高度，单位为像素。--cell-height 必填，合法档位 32 / 56 / 88 / 128，默认 32。
返回 {baseId, tableId, viewId, cellHeight}。`,
		Example: `  dws aitable view update row-height --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --cell-height 32
  dws aitable view update row-height --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --cell-height 56`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "view-id"); err != nil {
				return err
			}
			if !cmd.Flags().Changed("cell-height") {
				return fmt.Errorf("必须指定 --cell-height（像素整数）")
			}
			cellHeight, _ := cmd.Flags().GetInt("cell-height")
			if cellHeight <= 0 {
				return fmt.Errorf("--cell-height 必须 > 0，got %d", cellHeight)
			}
			toolArgs, err := commonViewArgs(cmd)
			if err != nil {
				return err
			}
			toolArgs["cellHeight"] = cellHeight
			return callAitableHelperToolContext(cmd.Context(), "set_cell_height_of_view", toolArgs)
		},
	}
	DeclareLeafMetadata(viewUpdateRowHeightCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "view_update_row_height",
				CanonicalPath:  "aitable.view_update_row_height",
				CLIPath:        "aitable view update row-height",
				PrimaryCLIPath: "aitable view update row-height",
			},
			Description: "更新行高",
			Interface:   aitableHelperMCPInterface("set_cell_height_of_view"),
			Selection: contract.SelectionSpec{
				AgentSummary: "更新行高",
				UseWhen:      []string{"调整视图行高时"},
				AvoidWhen:    []string{"只读用 get row-height"},
				Examples:     []string{"dws aitable view update row-height --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --cell-height 32"},
			},
		},
	})

	// view get fill-color-rule：server 没独立 get 工具，从 view.conditionalFormats 投影
	viewGetFillColorRuleCmd := &cobra.Command{
		Use:   "fill-color-rule",
		Short: "获取视图 fill-color-rule 配置",
		Long: `获取指定视图的 fill-color-rule 配置。
读取视图当前的条件填色规则（conditionalFormats 数组）。所有视图类型都支持。`,
		Example: `  dws aitable view get fill-color-rule --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAitableViewGetAttr(cmd, "fill-color-rule", "conditionalFormats", nil, false)
		},
	}
	DeclareLeafMetadata(viewGetFillColorRuleCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "view_get_fill_color_rule",
				CanonicalPath:  "aitable.view_get_fill_color_rule",
				CLIPath:        "aitable view get fill-color-rule",
				PrimaryCLIPath: "aitable view get fill-color-rule",
			},
			Description: "读取填充色规则",
			Interface:   aitableMCPInterface("get_views"),
			Selection: contract.SelectionSpec{
				AgentSummary: "读取填充色规则",
				UseWhen:      []string{"查看条件填色规则时"},
				AvoidWhen:    []string{"修改用 update fill-color-rule"},
				Examples:     []string{"dws aitable view get fill-color-rule --base-id <BASE_ID> --table-id <TABLE_ID> --view-id <VIEW_ID>"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "view-id", Property: "viewIds"},
			},
		},
	})

	// view update fill-color-rule：调 set_view_fill_color_rule，--json 数组必填
	viewUpdateFillColorRuleCmd := &cobra.Command{
		Use:   "fill-color-rule",
		Short: "更新视图数据高亮规则",
		Long:  aitableprotocol.ConditionalFormatHelp,
		Example: `  dws aitable view update fill-color-rule --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --json '[]'
  dws aitable view update fill-color-rule --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --json '[{"type":"cell","formatFieldId":"fldX","format":{"color":"red_light"},"filters":[{"fieldId":"fldX","symbol":"EQ","value":true}]}]'`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "view-id"); err != nil {
				return err
			}
			jsonStr, _ := cmd.Flags().GetString("json")
			if jsonStr == "" {
				return apperrors.NewValidation("必须指定 --json 传入 conditionalFormats JSON 数组")
			}
			arr, err := aitableprotocol.ParseConditionalFormatsJSON(jsonStr)
			if err != nil {
				return err
			}
			toolArgs, err := commonViewArgs(cmd)
			if err != nil {
				return err
			}
			toolArgs["conditionalFormats"] = arr
			// set_view_fill_color_rule 部署在 aitable 主 server（不是 aitable-helper），
			// 与其他 set_view_* 工具的归属不同，单独走 callAitableTool。
			return callAitableToolContext(cmd.Context(), "set_view_fill_color_rule", toolArgs)
		},
	}
	DeclareLeafMetadata(viewUpdateFillColorRuleCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "view_update_fill_color_rule",
				CanonicalPath:  "aitable.view_update_fill_color_rule",
				CLIPath:        "aitable view update fill-color-rule",
				PrimaryCLIPath: "aitable view update fill-color-rule",
			},
			Description: "更新填充色规则",
			Interface:   aitableMCPInterface("set_view_fill_color_rule"),
			Selection: contract.SelectionSpec{
				AgentSummary: "更新填充色规则",
				UseWhen:      []string{"设置视图条件填色时"},
				AvoidWhen:    []string{"只读用 get fill-color-rule"},
				Examples:     []string{"dws aitable view update fill-color-rule --base-id BASE_ID --table-id TABLE_ID --view-id GRID_ID --json '[]'"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "json", Property: "conditionalFormats"},
			},
		},
	})

	// view duplicate：调 duplicate_view，源视图字段名是 sourceViewId（与 server 对齐）
	viewDuplicateCmd := &cobra.Command{
		Use:   "duplicate",
		Short: "复制视图",
		Long: `复制指定视图，生成一个配置完全相同的新视图。
若不传 --new-name，由系统默认命名（一般为"原视图名 (副本)"）。`,
		Example: `  dws aitable view duplicate --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID
  dws aitable view duplicate --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --new-name "副本视图"`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "view-id"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":       baseID,
				"tableId":      mustGetFlag(cmd, "table-id"),
				"sourceViewId": mustGetFlag(cmd, "view-id"),
			}
			if v, _ := cmd.Flags().GetString("new-name"); v != "" {
				toolArgs["newViewName"] = v
			}
			return callAitableHelperToolContext(cmd.Context(), "duplicate_view", toolArgs)
		},
	}
	DeclareLeafMetadata(viewDuplicateCmd, LeafSpec{
		Safety: aitableSafetyCreate(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "view_duplicate",
				CanonicalPath:  "aitable.view_duplicate",
				CLIPath:        "aitable view duplicate",
				PrimaryCLIPath: "aitable view duplicate",
			},
			Description: "复制视图。",
			Interface:   aitableHelperMCPInterface("duplicate_view"),
			Selection: contract.SelectionSpec{
				AgentSummary: "复制视图。",
				UseWhen:      []string{"需要基于现有视图复制一份时"},
				AvoidWhen:    []string{"新建空白视图用 view create"},
				Examples:     []string{"dws aitable view duplicate --base-id <BASE_ID> --table-id <TABLE_ID> --view-id <VIEW_ID>"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "new-name", Property: "newViewName"},
				{Name: "view-id", Property: "sourceViewId"},
			},
		},
	})

	// 把上面新增的子命令补挂到对应父级（与 view get/update 已有的 AddCommand 调用各自累加）
	viewGetCmd.AddCommand(
		viewGetLockCmd,
		viewGetFrozenColsCmd,
		viewGetRowHeightCmd,
		viewGetFillColorRuleCmd,
	)
	viewUpdateCmd.AddCommand(
		viewUpdateFrozenColsCmd,
		viewUpdateRowHeightCmd,
		viewUpdateFillColorRuleCmd,
	)
	// viewLockCmd / viewDuplicateCmd 挂在 viewCmd 顶层（与 view get / view update 同级），
	// 在文件末尾的 viewCmd.AddCommand(...) 调用里追加。

	viewDeleteCmd := &cobra.Command{
		Use:   "delete",
		Short: "删除视图",
		Long: `删除指定视图（View）。该操作不可逆。
禁止删除数据表中的最后一个视图；锁定视图不允许删除。`,
		Example: `  dws aitable view delete --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --yes
  # 查询 viewId: dws aitable view get --base-id <baseId> --table-id <tableId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "view-id"); err != nil {
				return err
			}
			viewID := mustGetFlag(cmd, "view-id")
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			return callAitableToolContext(cmd.Context(), "delete_view", map[string]any{
				"baseId":  baseID,
				"tableId": mustGetFlag(cmd, "table-id"),
				"viewId":  viewID,
				"confirm": true,
			})
		},
	}
	DeclareLeafMetadata(viewDeleteCmd, LeafSpec{
		Safety: aitableSafetyDestructive(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "view_delete",
				CanonicalPath:  "aitable.view_delete",
				CLIPath:        "aitable view delete",
				PrimaryCLIPath: "aitable view delete",
			},
			Description: "删除视图（不可删最后一个/锁定视图；需确认）。",
			Interface:   aitableMCPInterface("delete_view"),
			Selection: contract.SelectionSpec{
				AgentSummary: "删除视图（不可删最后一个/锁定视图；需确认）。",
				UseWhen:      []string{"用户明确要求删除某个视图时"},
				AvoidWhen:    []string{"删表单视图也可用 form delete；锁定视图需先解锁"},
				Examples:     []string{"dws aitable view delete --base-id <BASE_ID> --table-id <TABLE_ID> --view-id <VIEW_ID>"},
			},
		},
	})

	// ── form: 表单管理 ──────────────────────────────────────────

	formCmd := newGroupCommand(&cobra.Command{Use: "form", Short: "表单管理", RunE: groupRunE})
	formFieldCmd := newGroupCommand(&cobra.Command{Use: "field", Short: "表单字段管理", RunE: groupRunE})
	formShareCmd := newGroupCommand(&cobra.Command{Use: "share", Short: "表单分享管理", RunE: groupRunE})
	formShareURLCmd := &cobra.Command{
		Use:     "url",
		Short:   "获取可复制的表单分享链接",
		Long:    "读取分享配置，返回可复制的标准表单链接；--qr-file 可生成本地 PNG 二维码（工作目录内相对路径，不覆盖已有文件）。分享未开启或被处罚时失败。发送链接复用 chat +dm。",
		Example: `  dws aitable form share url --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "view-id"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId": baseID, "tableId": mustGetFlag(cmd, "table-id"), "viewId": mustGetFlag(cmd, "view-id"),
			}
			if preview, ok := aitableUnifiedDryRunResult("get_share_form_config", toolArgs); ok {
				return output.StoreResult(cmd.Context(), preview)
			}
			// Match share get's allowlisted read retries while retaining legacy
			// helper discovery. Publish the link/QR only after the read succeeds.
			raw, err := callAitableReadWithRetry(cmd.Context(), "get_share_form_config", func(ctx context.Context) (string, error) {
				return callMCPToolReturnTextOnServer(ctx, "aitable-helper", "get_share_form_config", toolArgs)
			})
			if err != nil {
				return err
			}
			return writeFormShareURL(cmd, raw)
		},
	}
	DeclareLeafMetadata(formShareURLCmd, LeafSpec{
		Safety:        aitableSafetyRead(),
		OutputRollout: output.RolloutUnifiedActive,
		Contract: LeafContract{
			Identity:    contract.ToolIdentitySpec{ProductID: "aitable", Name: "form_share_url", CanonicalPath: "aitable.form_share_url", CLIPath: "aitable form share url", PrimaryCLIPath: "aitable form share url"},
			Description: "根据分享配置生成可复制的标准表单链接。",
			Interface:   aitableCompositeInterface("CLI reads get_share_form_config and projects the canonical share URL from shareFormUuid."),
			Selection:   contract.SelectionSpec{AgentSummary: "获取可复制的表单分享链接。", UseWhen: []string{"需要复制、发送或交给二维码工具的表单链接时"}, AvoidWhen: []string{"需要修改分享配置时用 form share update"}, Examples: []string{"dws aitable form share url --base-id <BASE_ID> --table-id <TABLE_ID> --view-id <VIEW_ID>"}},
			Parameters: []contract.ParamDecl{
				{Name: "base-id", Property: "baseId", Required: boolPtr(true)},
				{Name: "table-id", Property: "tableId", Required: boolPtr(true)},
				{Name: "view-id", Property: "viewId", Required: boolPtr(true)},
				{Name: "qr-file", Description: "本地 PNG 二维码输出路径"},
			},
			Result: &contract.ResultSpec{Outcomes: []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, DataSchema: aitableResultSchemaWithDryRun("标准表单链接与可选本地二维码", json.RawMessage(`{"type":"object","properties":{"shareFormUuid":{"type":"string","description":"表单分享 ID"},"shareUrl":{"type":"string","description":"可复制的标准表单链接"},"copyableUrl":{"type":"string","description":"同 shareUrl"},"qrFile":{"type":"string","description":"生成的 PNG 文件绝对路径"}},"required":["shareFormUuid","shareUrl","copyableUrl"]}`))},
		},
	})
	formShareCmd.AddCommand(formShareURLCmd)

	formListCmd := &cobra.Command{
		Use:     "list",
		Short:   "列出表单视图",
		Long:    `列出指定数据表下的所有表单视图，返回 viewId、name 及服务端可用的 title、createdAt、shareFormUuid、shareFormUrl。列表链接是候选地址；发送前用 form share url 确认当前分享已开启且未受处罚，不能只凭 UUID 判断可填写。`,
		Example: `  dws aitable form list --base-id BASE_ID --table-id TABLE_ID`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			return callAitableHelperToolContext(cmd.Context(), "list_form_views", map[string]any{
				"baseId":  baseID,
				"tableId": mustGetFlag(cmd, "table-id"),
			})
		},
	}
	DeclareLeafMetadata(formListCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "form_list",
				CanonicalPath:  "aitable.form_list",
				CLIPath:        "aitable form list",
				PrimaryCLIPath: "aitable form list",
			},
			Description: "列出表单视图。",
			Interface:   aitableCompositeInterface("Reviewed unpinned remote adapter: this executable CLI wrapper calls a remote helper that is absent from the pinned MCP metadata snapshot; no single pinned semantically equivalent interface_ref can represent the command."),
			Selection: contract.SelectionSpec{
				AgentSummary: "列出表单视图。",
				UseWhen:      []string{"需要枚举某表下的表单时"},
				AvoidWhen:    []string{"普通视图列表用 view list；详情用 form get"},
				Examples:     []string{"dws aitable form list --base-id <BASE_ID> --table-id <TABLE_ID>"},
			},
		},
	})

	formCreateCmd := &cobra.Command{
		Use:   "create",
		Short: "创建表单视图",
		Long: `在指定数据表下通过表单专用接口创建一个新的表单视图。
可在创建时设置描述、是否允许重复提交及提交成功提示。`,
		Example: `  dws aitable form create --base-id BASE_ID --table-id TABLE_ID --name "员工信息收集"
	  dws aitable form create --base-id BASE_ID --table-id TABLE_ID --name "用户调研" --description "2026 年度调研" --allow-many-times false`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "name"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":  baseID,
				"tableId": mustGetFlag(cmd, "table-id"),
				"name":    mustGetFlag(cmd, "name"),
			}
			if description, _ := cmd.Flags().GetString("description"); strings.TrimSpace(description) != "" {
				toolArgs["description"] = description
			}
			if cmd.Flags().Changed("allow-many-times") {
				allowManyTimes, err := parseBoolFlag(cmd, "allow-many-times")
				if err != nil {
					return err
				}
				toolArgs["allowManyTimes"] = allowManyTimes
			}
			if submitMessage, _ := cmd.Flags().GetString("submit-message"); strings.TrimSpace(submitMessage) != "" {
				toolArgs["submitMessage"] = submitMessage
			}
			return callAitableToolContext(cmd.Context(), "create_form_view", toolArgs)
		},
	}
	formCreateCmd.Long += "\n返回携带 Web 对象定位参数的 url/links；实际定位由 Web 页面处理，链接不代表写后核验完成。"
	DeclareLeafMetadata(formCreateCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "not_required", Idempotency: "non_idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "form_create",
				CanonicalPath:  "aitable.form_create",
				CLIPath:        "aitable form create",
				PrimaryCLIPath: "aitable form create",
			},
			Description: "通过表单专用接口创建表单视图。",
			Interface:   aitableMCPInterface("create_form_view"),
			Result:      aitableCreateFormResultSpec(),
			Selection: contract.SelectionSpec{
				AgentSummary: "创建表单视图（推荐路径；也可用 view create FormDesigner）。",
				UseWhen:      []string{"需要为数据表创建收集表单时"},
				AvoidWhen:    []string{"改表单标题/描述用 form update；删表单用 form delete"},
				Examples:     []string{"dws aitable form create --base-id BASE_ID --table-id TABLE_ID --name \"员工信息收集\""},
			},
			Parameters: []contract.ParamDecl{
				{Name: "base-id", Property: "baseId", Required: boolPtr(true)},
				{Name: "table-id", Property: "tableId", Required: boolPtr(true)},
				{Name: "name", Property: "name", Required: boolPtr(true)},
				{Name: "description", Property: "description"},
				{Name: "allow-many-times", Property: "allowManyTimes", InterfaceType: "boolean"},
				{Name: "submit-message", Property: "submitMessage"},
			},
		},
	})

	formGetCmd := &cobra.Command{
		Use:   "get",
		Short: "获取单个表单视图详情",
		Long: `按 viewId 获取单个表单视图的元信息（name/title/createdAt/shareFormUuid）。
内部拉取 list_form_views 后在客户端按 viewId 精确筛出单条（服务端的 viewIds
过滤参数当前不生效，会返回全表所有表单，故在此侧过滤）。data 即命中的表单对象。`,
		Example: `  dws aitable form get --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "view-id"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			viewID := mustGetFlag(cmd, "view-id")
			raw, err := callMCPToolReturnTextOnServer(cmd.Context(), "aitable-helper", "list_form_views", map[string]any{
				"baseId":  baseID,
				"tableId": mustGetFlag(cmd, "table-id"),
			})
			if err != nil {
				return err
			}
			var parsed any
			if e := json.Unmarshal([]byte(raw), &parsed); e != nil {
				return &CLIError{
					Code:    CodeMCPToolError,
					Message: fmt.Sprintf("list_form_views response is not valid JSON: %v", e),
				}
			}
			form, ok := findFormViewByID(parsed, viewID)
			if !ok {
				return &CLIError{
					Code:       CodeMCPToolError,
					Message:    fmt.Sprintf("form view %s not found in table", viewID),
					Suggestion: "用 dws aitable form list --base-id <baseId> --table-id <tableId> 查看可用 viewId 列表",
				}
			}
			return printViewSubBlock(form)
		},
	}
	DeclareLeafMetadata(formGetCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "form_get",
				CanonicalPath:  "aitable.form_get",
				CLIPath:        "aitable form get",
				PrimaryCLIPath: "aitable form get",
			},
			Description: "按 viewId 获取表单详情。",
			Interface:   aitableCompositeInterface("The CLI calls unpinned aitable-helper/list_form_views and locally selects the requested viewId because the remote response is not a direct single-form projection."),
			Selection: contract.SelectionSpec{
				AgentSummary: "按 viewId 获取表单详情。",
				UseWhen:      []string{"已知表单 viewId，需要看表单配置时"},
				AvoidWhen:    []string{"列表用 form list；更新用 form update"},
				Examples:     []string{"dws aitable form get --base-id <BASE_ID> --table-id <TABLE_ID> --view-id <VIEW_ID>"},
			},
		},
	})

	formDeleteCmd := &cobra.Command{
		Use:   "delete",
		Short: "删除表单",
		Long: `删除指定数据表下的表单视图（不可逆）。
调用前建议先通过 form list 确认目标视图。`,
		Example: `  dws aitable form delete --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --yes
  # 查询 viewId: dws aitable form list --base-id <baseId> --table-id <tableId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "view-id"); err != nil {
				return err
			}
			viewID := mustGetFlag(cmd, "view-id")
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			return callAitableHelperToolContext(cmd.Context(), "delete_form_view", map[string]any{
				"baseId":  baseID,
				"tableId": mustGetFlag(cmd, "table-id"),
				"viewId":  viewID,
			})
		},
	}
	DeclareLeafMetadata(formDeleteCmd, LeafSpec{
		Safety: aitableSafetyDestructive(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "form_delete",
				CanonicalPath:  "aitable.form_delete",
				CLIPath:        "aitable form delete",
				PrimaryCLIPath: "aitable form delete",
			},
			Description: "删除表单（不可逆，需确认）。",
			Interface:   aitableCompositeInterface("Reviewed unpinned remote adapter: this executable CLI wrapper calls a remote helper that is absent from the pinned MCP metadata snapshot; no single pinned semantically equivalent interface_ref can represent the command."),
			Selection: contract.SelectionSpec{
				AgentSummary: "删除表单（不可逆，需确认）。",
				UseWhen:      []string{"用户明确要求删除表单视图时"},
				AvoidWhen:    []string{"删普通视图用 view delete；只隐藏题目用 form field hide"},
				Examples:     []string{"dws aitable form delete --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID"},
			},
		},
	})

	formUpdateCmd := &cobra.Command{
		Use:   "update",
		Short: "更新表单配置",
		Long: i18n.T(`更新表单整体配置（标题、描述）。
--title（或其等价别名 --name）、--description 或 --clear-description=true 至少传入一项。
--clear-description=true 清除填写页及已有分享配置的说明，与 --description 互斥。已有分享时检查 shareConfigSynced。
--title 与 --name 完全等价；同时传入时以 --title 优先。`),
		Example: `  dws aitable form update --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --title "员工信息收集"
  dws aitable form update --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --name "员工信息收集"
  dws aitable form update --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --description "请如实填写"`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "view-id"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			title := resolveFormUpdateTitle(cmd)
			description, _ := cmd.Flags().GetString("description")
			descriptionSet := cmd.Flags().Changed("description")
			clearDescription, _ := cmd.Flags().GetBool("clear-description")
			if clearDescription && descriptionSet {
				return apperrors.NewValidation(i18n.T("--description 与 --clear-description 互斥"))
			}
			if title == "" && description == "" && !clearDescription {
				return apperrors.NewValidation(i18n.T("至少传入 --title（或 --name）、--description 或 --clear-description"))
			}
			toolArgs := map[string]any{
				"baseId":  baseID,
				"tableId": mustGetFlag(cmd, "table-id"),
				"viewId":  mustGetFlag(cmd, "view-id"),
			}
			if title != "" {
				toolArgs["title"] = title
			}
			// 省略时保留原说明。随标题传空串只清空填写页，不能转成会清除分享说明的 clearDescription。
			if descriptionSet {
				toolArgs["description"] = description
			}
			if clearDescription {
				restore, err := prepareFormHelperWrite(cmd, "update_form_info", "clearDescription", "boolean")
				if err != nil {
					return err
				}
				defer restore()
				toolArgs["clearDescription"] = true
			}
			return callAitableHelperToolContext(cmd.Context(), "update_form_info", toolArgs)
		},
	}
	formUpdateCmd.Long += "\n返回携带 Web 对象定位参数的 url/links；实际定位由 Web 页面处理，链接不代表写后核验完成。"
	DeclareLeafMetadata(formUpdateCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "form_update",
				CanonicalPath:  "aitable.form_update",
				CLIPath:        "aitable form update",
				PrimaryCLIPath: "aitable form update",
			},
			Description: "更新表单 title/name/description。 返回携带目标标识的对象访问链接；实际定位由 Web 页面处理。",
			Parameters:  []contract.ParamDecl{{Name: "clear-description", Property: "clearDescription", InterfaceType: "boolean"}},
			Result:      aitableNavigationResultSpec(false),
			Interface:   aitableCompositeInterface("Reviewed unpinned remote adapter: this executable CLI wrapper calls a remote helper that is absent from the pinned MCP metadata snapshot; no single pinned semantically equivalent interface_ref can represent the command."),
			Selection: contract.SelectionSpec{
				AgentSummary: "更新表单 title/name/description。",
				UseWhen:      []string{"需要改表单显示名称或说明时"},
				AvoidWhen:    []string{"改表单字段显隐用 form field；删表单用 form delete"},
				Examples:     []string{"dws aitable form update --base-id <BASE_ID> --table-id <TABLE_ID> --view-id <VIEW_ID> --title \"新标题\""},
			},
		},
	})

	// ── form questions: 表单题目（form 视角的字段管理，等价于 field create / field delete） ──

	formQuestionsCmd := newGroupCommand(&cobra.Command{Use: "questions", Short: "表单题目管理（等价于 field create / delete）", RunE: groupRunE})

	formQuestionsCreateCmd := &cobra.Command{
		Use:   "create",
		Short: "向表单添加题目（等价于 field create）",
		Long: `在数据表中创建字段，即向表单添加题目。
入参与 ` + "`field create`" + ` 完全一致：可用 --fields 批量创建，或 --name + --type 单题模式。
若需将题目设为必填，创建后请用 form field update --required true 单独设置。`,
		Example: `  dws aitable form questions create --base-id BASE_ID --table-id TABLE_ID \
    --fields '[{"fieldName":"姓名","type":"text"},{"fieldName":"邮箱","type":"text"}]'
  dws aitable form questions create --base-id BASE_ID --table-id TABLE_ID --name "电话" --type "text"`,
		RunE: fieldCreateCmd.RunE,
	}
	DeclareLeafMetadata(formQuestionsCreateCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "form_questions_create",
				CanonicalPath:  "aitable.form_questions_create",
				CLIPath:        "aitable form questions create",
				PrimaryCLIPath: "aitable form questions create",
			},
			Description: "在表单侧创建题目（等价 field create）。",
			Interface:   aitableCompositeInterface("Reviewed composite wrapper: the CLI converts single-question flags or batch JSON into the pinned aitable/create_fields request, so it is not a direct parameter-equivalent RPC projection."),
			Selection: contract.SelectionSpec{
				AgentSummary: "在表单侧创建题目（等价 field create）。",
				UseWhen:      []string{"在表单场景下新增题目/字段时"},
				AvoidWhen:    []string{"直接字段管理也可用 field create；删题目用 questions delete"},
				Examples:     []string{"dws aitable form questions create --base-id BASE_ID --table-id TABLE_ID --fields '[{\"fieldName\":\"姓名\",\"type\":\"text\"},{\"fieldName\":\"邮箱\",\"type\":\"text\"}]'"},
			},
		},
	})

	formQuestionsDeleteCmd := &cobra.Command{
		Use:   "delete",
		Short: "从表单删除题目（等价于 field delete，不可逆）",
		Long: `删除指定字段（即表单题目）。**不可逆**。
入参与 ` + "`field delete`" + ` 完全一致：必须传 --field-id；当前 DWS 命令一次删除一个字段。`,
		Example: `  dws aitable form questions delete --base-id BASE_ID --table-id TABLE_ID --field-id fldXXX --yes`,
		RunE:    fieldDeleteCmd.RunE,
	}
	DeclareLeafMetadata(formQuestionsDeleteCmd, LeafSpec{
		Safety: aitableSafetyDestructive(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "form_questions_delete",
				CanonicalPath:  "aitable.form_questions_delete",
				CLIPath:        "aitable form questions delete",
				PrimaryCLIPath: "aitable form questions delete",
			},
			Description: "删除表单题目（等价 field delete，需确认语义）。",
			Interface:   aitableMCPInterface("delete_field"),
			Selection: contract.SelectionSpec{
				AgentSummary: "删除表单题目（等价 field delete，需确认语义）。",
				UseWhen:      []string{"在表单场景下删除题目/字段时"},
				AvoidWhen:    []string{"仅隐藏用 form field hide；删整个表单用 form delete"},
				Examples:     []string{"dws aitable form questions delete --base-id BASE_ID --table-id TABLE_ID --field-id fldXXX"},
			},
		},
	})

	formFieldListCmd := &cobra.Command{
		Use:   "list",
		Short: "列出表单字段",
		Long: i18n.T(`列出指定表单视图当前可见的字段及其配置。--purpose fill 按填写资格读取带版本的填写模型。
返回每个字段的 fieldId、name、type、required、hidden、description。
条件题仍返回；displayConditionStatus=available 时条件 null 或缺失表示无条件，unknown/unsupported/状态缺失不能证明无条件。
注意：hidden=true 的字段不会出现在此返回（它们在表单中已隐藏）；如需查看全部字段请用 field get。`),
		Example: `  dws aitable form field list --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "view-id"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			params := map[string]any{
				"baseId":  baseID,
				"tableId": mustGetFlag(cmd, "table-id"),
				"viewId":  mustGetFlag(cmd, "view-id"),
			}
			purpose, _ := cmd.Flags().GetString("purpose")
			if purpose == "" {
				return callAitableHelperToolContext(cmd.Context(), "list_form_fields", params)
			}
			return ReadAitableFormFillModel(cmd.Context(), params, purpose)
		},
	}
	DeclareLeafMetadata(formFieldListCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "form_field_list",
				CanonicalPath:  "aitable.form_field_list",
				CLIPath:        "aitable form field list",
				PrimaryCLIPath: "aitable form field list",
			},
			Description: "列出管理视图字段，或以 --purpose fill 读取授权后的填写模型。",
			Parameters:  []contract.ParamDecl{{Name: "purpose", Property: "purpose", InterfaceType: "string"}},
			Interface:   aitableCompositeInterface("Reviewed unpinned remote adapter: this executable CLI wrapper calls a remote helper that is absent from the pinned MCP metadata snapshot; no single pinned semantically equivalent interface_ref can represent the command."),
			Selection: contract.SelectionSpec{
				AgentSummary: "列出表单字段/题目。",
				UseWhen:      []string{"管理表单题目显隐或属性前先列出字段时", "仅有表单填写资格、需要可填写题目和版本时传 --purpose fill"},
				AvoidWhen:    []string{"更新属性用 form field update；隐藏用 hide"},
				Examples:     []string{"dws aitable form field list --base-id <BASE_ID> --table-id <TABLE_ID> --view-id <VIEW_ID>"},
			},
		},
	})

	formFieldUpdateExamples := []string{
		`dws aitable form field update --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --field-id FIELD_ID --display-condition '{"operator":"and","operands":[{"operator":"eq","operands":["SOURCE_FIELD_ID","OPTION_ID"]}]}'`,
		`dws aitable form field update --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --field-id FIELD_ID --clear-display-condition=true`,
	}
	formFieldUpdateCmd := NewLeafCommand(LeafSpec{
		Use:   "update",
		Short: "更新表单字段",
		Long: i18n.T(`更新表单字段必填、描述或条件显隐。至少传入一项更新。
--clear-field-description=true 清除题目描述，与 --field-description 互斥。
--display-condition 为单层 and/or 根与 eq [本表单单选字段ID,选项ID]，最多20条。
--clear-display-condition=true 显式清除条件，与设置互斥，保留必填和固定隐藏。
省略/null/false 不清除；不能用空对象代替清除。写后检查 verificationStatus 与 completedOperations。
多项更新非原子；未验证时返回 partial_failure，只读核对，禁止自动重放。`),
		Example: "  " + strings.Join(formFieldUpdateExamples, "\n  "),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "view-id", "field-id"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":  baseID,
				"tableId": mustGetFlag(cmd, "table-id"),
				"viewId":  mustGetFlag(cmd, "view-id"),
				"fieldId": mustGetFlag(cmd, "field-id"),
			}
			changes, err := AitableFormFieldUpdateParams(cmd)
			if err != nil {
				return err
			}
			for key, value := range changes {
				toolArgs[key] = value
			}
			return RunAitableFormFieldUpdate(cmd, toolArgs)
		},
		OutputRollout: output.RolloutUnifiedActive,
		Safety:        aitableSafetyWrite(),
		Constraints:   []LeafConstraint{{Kind: corecmd.Custom, Flags: []string{"required", "field-description", "clear-field-description", "display-condition", "clear-display-condition"}, Description: AitableFormFieldUpdateConstraint}},
		Flags: []LeafFlag{
			{Name: "base-id", Kind: LeafString, Usage: "所属 Base ID (必填)"},
			{Name: "table-id", Kind: LeafString, Usage: "所属 Table ID (必填)"},
			{Name: "view-id", Kind: LeafString, Usage: "目标表单视图 ID (必填)"},
			{Name: "field-id", Kind: LeafString, Usage: "目标字段 ID（通过 form field list 获取）(必填)"},
			{Name: "required", Kind: LeafString, Usage: "设置字段在表单中的必填状态 (true/false，可选)；" + AitableFormFieldUpdateConstraint},
			{Name: "field-description", Kind: LeafString, Usage: "设置字段在表单中的描述文案（可选）；空字符串省略，纯空白报错；" + AitableFormFieldUpdateConstraint},
			{Name: "clear-field-description", Kind: LeafBool, Usage: "显式清除题目描述；" + AitableFormFieldUpdateConstraint},
			{Name: "display-condition", Kind: LeafString, Usage: "整体替换条件 JSON：单层 and/or、1至20个 eq [字段ID,选项ID]；" + AitableFormFieldUpdateConstraint},
			{Name: "clear-display-condition", Kind: LeafBool, Usage: "显式清除条件（保留必填与固定隐藏）；" + AitableFormFieldUpdateConstraint},
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "form_field_update",
				CanonicalPath:  "aitable.form_field_update",
				CLIPath:        "aitable form field update",
				PrimaryCLIPath: "aitable form field update",
			},
			Description: "更新表单字段必填、描述和条件显隐，返回独立读回状态。",
			Interface:   aitableCompositeInterface("Reviewed unpinned remote adapter: this executable CLI wrapper calls a remote helper that is absent from the pinned MCP metadata snapshot; no single pinned semantically equivalent interface_ref can represent the command."),
			Selection: contract.SelectionSpec{
				AgentSummary: "更新表单字段必填、描述或条件显隐；保留未传配置。",
				UseWhen:      []string{"需要根据是否担任管理岗等单选答案显示题目，并保留显示时必填；或修改字段必填、描述时"},
				AvoidWhen:    []string{"隐藏字段用 form field hide；真正增删字段用 field create/delete 或 form questions"},
				Examples:     formFieldUpdateExamples,
			},
			Parameters: AitableFormFieldUpdateParameters(),
			Result:     AitableFormFieldUpdateResultSpec(),
		},
	})

	formFieldHideCmd := &cobra.Command{
		Use:   "hide",
		Short: "切换表单字段隐藏",
		Long: `切换表单视图中某个字段的隐藏/显示状态。
--hidden true：在表单中隐藏该字段（填写者不可见）
--hidden false：显示该字段`,
		Example: `  dws aitable form field hide --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --field-id FIELD_ID --hidden true
  dws aitable form field hide --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --field-id FIELD_ID --hidden false`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "view-id", "field-id"); err != nil {
				return err
			}
			hidden, err := parseBoolFlag(cmd, "hidden")
			if err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			err = callAitableHelperToolContext(cmd.Context(), "update_form_field_hidden", map[string]any{
				"baseId":  baseID,
				"tableId": mustGetFlag(cmd, "table-id"),
				"viewId":  mustGetFlag(cmd, "view-id"),
				"fieldId": mustGetFlag(cmd, "field-id"),
				"hidden":  hidden,
			})
			return AitableFormHideError(err)
		},
	}
	DeclareLeafMetadata(formFieldHideCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "form_field_hide",
				CanonicalPath:  "aitable.form_field_hide",
				CLIPath:        "aitable form field hide",
				PrimaryCLIPath: "aitable form field hide",
			},
			Description: "切换表单中字段的隐藏/显示。",
			Interface:   aitableCompositeInterface("Reviewed unpinned remote adapter: this executable CLI wrapper calls a remote helper that is absent from the pinned MCP metadata snapshot; no single pinned semantically equivalent interface_ref can represent the command."),
			Selection: contract.SelectionSpec{
				AgentSummary: "切换表单中字段的隐藏/显示。",
				UseWhen:      []string{"需要在表单中隐藏或重新显示某题目时"},
				AvoidWhen:    []string{"删除真实字段用 field delete；删表单用 form delete"},
				Examples:     []string{"dws aitable form field hide --base-id <BASE_ID> --table-id <TABLE_ID> --view-id <VIEW_ID> --field-id <FIELD_ID>"},
			},
		},
	})

	formShareGetCmd := &cobra.Command{
		Use:   "get",
		Short: "获取表单分享配置",
		Long: i18n.T(`读取指定视图当前的分享表单配置；该命令只诊断，不修改 CP。
返回 enabled、status、shareFormUuid、formCover、formName 等服务端真实信息。
单用户频率见 submitTimesUserLimit，次数见 submitTimesUserLimitCount。次数为空或缺失表示未取得回读值。
若该视图尚未创建分享配置，enabled=false、status=0。`),
		Example: `  dws aitable form share get --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "view-id"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			result, err := callAitableHelperResult(cmd, "get_share_form_config", map[string]any{
				"baseId":  baseID,
				"tableId": mustGetFlag(cmd, "table-id"),
				"viewId":  mustGetFlag(cmd, "view-id"),
			})
			if err != nil {
				return err
			}
			return output.StoreResult(cmd.Context(), result)
		},
	}
	DeclareLeafMetadata(formShareGetCmd, LeafSpec{
		Safety:        aitableSafetyRead(),
		OutputRollout: output.RolloutUnifiedActive,
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "form_share_get",
				CanonicalPath:  "aitable.form_share_get",
				CLIPath:        "aitable form share get",
				PrimaryCLIPath: "aitable form share get",
			},
			Description: "获取表单分享配置，包括当前分享状态、填写链接及提交频率和次数。",
			Interface:   aitableCompositeInterface("Reviewed unpinned remote adapter: this executable CLI wrapper calls a remote helper that is absent from the pinned MCP metadata snapshot; no single pinned semantically equivalent interface_ref can represent the command."),
			Selection: contract.SelectionSpec{
				AgentSummary: "读取表单分享状态、填写链接及提交频率和次数。",
				UseWhen:      []string{"查看表单能否填写，或核对提交频率、每周期次数及当前封面时"},
				AvoidWhen:    []string{"更新分享用 form share update"},
				Examples:     []string{"dws aitable form share get --base-id <BASE_ID> --table-id <TABLE_ID> --view-id <VIEW_ID>"},
			},
			Result: AitableFormShareGetResultSpec(),
		},
	})

	formShareUpdateCmd := &cobra.Command{
		Use:   "update",
		Short: "更新分享表单配置",
		Long: `回答契约：用户仅询问用法时，最终回答必须先给出完整命令；缺少必填 ID 时则给出带明确占位符的完整命令模板，禁止猜测。随后明确说明“未传入的分享配置保持原值”；不得执行目标写操作或声称已经执行。
发现门禁：即使 Skill 或参考文档已提供完整示例，回答前也必须实际执行一次且仅执行一次目标 leaf 的安全 help/schema 查询；不得仅依据 Skill 或参考文档直接作答。
只询问写法时，唯一允许的查询为 dws aitable form share update --help；查询过后不再重复 schema/help。最终只输出两行纯文本，无标题或代码围栏。第一行已有的必填值（包括短 ID）必须原样使用，缺少的值保留为 <BASE_ID>、<TABLE_ID>、<VIEW_ID> 等明确占位符；第二行只有存在占位符时才说明需要替换的占位符。所有 ID 已知时，第二行必须原样为：未传入的分享配置保持原值。本次仅查询 help/schema，未执行写操作。
部分更新指定视图的分享表单配置，未传入的配置保持原值。
新建表单首次开启分享且已知表单标题时，应在同一次调用中通过 --form-name 传入标题，避免分享内容缺少名称。
成功结果来自服务端写后回读，并已校验 CP 投影；读取 shareFormUuid、status、formCover 和 cpSynced，其中 cpSynced=true 才表示分享闭环完成。
成功结果还会逐项比对本次请求：响应的 baseId/tableId/viewId 必须与请求完全一致，本次显式请求的 enabled/formName/formDesc 必须与响应回读值一致；权限、匿名、查看范围、通知、时间和封面等已回读配置按数值、成员集合及服务端允许的归一语义比对，不一致即返回 partial_failure。旧服务端缺失字段、身份不可用或 formCoverResourceId 无对应证明时，会列入 data.unverified 并使 verified=false，不得声称这些字段已验证。历史成员不可用的服务端提示保留在 data.warnings，null 不代表成员被清空。
必需字段缺失、类型异常、enabled/status 相互矛盾、cpSynced=false、响应目标或已回读的显式请求值与本次请求不一致时返回 partial_failure（退出码 7）；原始响应保留在 data.succeeded[0].response，该阶段仅表示收到远端回执，失败原因在 data.failed[0].error（execution_started=true）。不得自动重放写操作或当作整体成功；DWS 不自行调用第二个 View 更新命令补偿 CP。get 不返回 cpSynced，不能用 get 回读该字段或确认 CP 已恢复；只能诊断分享配置，CP 未确认时需服务端诊断。
即使外层仍为 ok=true 或返回结构不符合契约，也不得为再次校验 CP 而执行或建议重发 form share update / +form-share-update（包括稍后传相同配置）；诊断不能新增写入，只保留回执并交由服务端排查。
除 --base-id、--table-id 和 --view-id 外，至少显式传入一个可更新参数。`,
		Example: `  dws aitable form share update --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --enabled true --form-name "活动报名"
	  dws aitable form share update --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --form-name "活动报名" --anonymous-submit true`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "view-id"); err != nil {
				return err
			}
			updatableFlags := []string{
				"enabled", "auth-type-code", "auth-data", "submit-times-limit", "submit-times-user-limit", "submit-times-user-limit-count",
				"form-start-time", "form-end-time", "form-name", "form-desc", "anonymous-submit",
				"form-start-at", "form-end-at", "load-last-submit", "submit-record-view-mode", "reply-notice",
				"share-uid-list", "form-cover", "form-cover-file", "form-cover-resource-id",
			}
			hasUpdate := false
			for _, name := range updatableFlags {
				if cmd.Flags().Changed(name) {
					hasUpdate = true
					break
				}
			}
			if !hasUpdate {
				return apperrors.NewValidation("至少需要传入一个分享表单更新参数")
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":  baseID,
				"tableId": mustGetFlag(cmd, "table-id"),
				"viewId":  mustGetFlag(cmd, "view-id"),
			}
			for _, name := range []string{"enabled", "anonymous-submit", "load-last-submit", "reply-notice"} {
				if !cmd.Flags().Changed(name) {
					continue
				}
				value, err := parseBoolFlag(cmd, name)
				if err != nil {
					return apperrors.NewValidation(err.Error())
				}
				property := map[string]string{
					"enabled": "enabled", "anonymous-submit": "anonymousSubmit",
					"load-last-submit": "loadLastSubmit", "reply-notice": "replyNotice",
				}[name]
				toolArgs[property] = value
			}
			for name, property := range map[string]string{
				"auth-type-code": "authTypeCode", "submit-times-limit": "submitTimesLimit",
				"submit-times-user-limit":       "submitTimesUserLimit",
				"submit-times-user-limit-count": "submitTimesUserLimitCount",
				"submit-record-view-mode":       "submitRecordViewMode",
			} {
				if cmd.Flags().Changed(name) {
					value, _ := cmd.Flags().GetInt(name)
					if name == "submit-record-view-mode" {
						if err := ValidateFormShareViewMode(value); err != nil {
							return err
						}
					}
					toolArgs[property] = value
				}
			}
			for name, property := range map[string]string{"form-start-time": "formStartTime", "form-end-time": "formEndTime"} {
				if cmd.Flags().Changed(name) {
					value, _ := cmd.Flags().GetInt64(name)
					toolArgs[property] = value
				}
			}
			for name, property := range map[string]string{"form-start-at": "formStartTime", "form-end-at": "formEndTime"} {
				if cmd.Flags().Changed(name) {
					value, err := ParseFormShareTime(mustGetFlag(cmd, name), name)
					if err != nil {
						return err
					}
					toolArgs[property] = value
				}
			}
			for name, property := range map[string]string{
				"auth-data": "authData", "form-name": "formName", "form-desc": "formDesc",
				"share-uid-list": "shareUidList", "form-cover": "formCover", "form-cover-resource-id": "formCoverResourceId",
			} {
				if cmd.Flags().Changed(name) {
					toolArgs[property] = mustGetFlag(cmd, name)
				}
			}
			return RunAitableFormShareUpdate(cmd, toolArgs, func(params map[string]any) error {
				result, err := callAitableHelperResult(cmd, "update_share_form", params)
				if err != nil {
					return err
				}
				return output.StoreResult(cmd.Context(), result)
			})
		},
	}
	DeclareLeafMetadata(formShareUpdateCmd, LeafSpec{
		Safety:        aitableSafetyWrite(),
		OutputRollout: output.RolloutUnifiedActive,
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "form_share_update",
				CanonicalPath:  "aitable.form_share_update",
				CLIPath:        "aitable form share update",
				PrimaryCLIPath: "aitable form share update",
			},
			Description: "部分更新表单分享配置，并返回经服务端回读和 CP 投影校验的真实终态。",
			Interface:   aitableCompositeInterface("Reviewed unpinned remote adapter: this executable CLI wrapper calls a remote helper that is absent from the pinned MCP metadata snapshot; no single pinned semantically equivalent interface_ref can represent the command."),
			Selection: contract.SelectionSpec{
				AgentSummary: "部分更新表单分享配置，并返回真实 UUID、状态、封面及 CP 同步结果。",
				UseWhen:      []string{"开启、关闭或调整表单分享配置时；成功后检查 shareFormUuid、status、formCover、cpSynced，新建表单已知标题时同一次调用传入 --form-name"},
				AvoidWhen:    []string{"只查询用 share get"},
				Examples:     []string{"dws aitable form share update --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --enabled true --form-name '活动报名'", "dws aitable form share update --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --form-name '活动报名' --anonymous-submit true"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "base-id", Property: "baseId", Required: boolPtr(true)},
				{Name: "table-id", Property: "tableId", Required: boolPtr(true)},
				{Name: "view-id", Property: "viewId", Required: boolPtr(true)},
				// Preserve the historical omitted interface_type; RunE still converts the CLI string to a JSON boolean.
				{Name: "enabled", Property: "enabled"},
				{Name: "auth-type-code", Property: "authTypeCode", InterfaceType: "number"},
				{Name: "auth-data", Property: "authData"},
				{Name: "submit-times-limit", Property: "submitTimesLimit", InterfaceType: "number"},
				{Name: "submit-times-user-limit", Property: "submitTimesUserLimit", InterfaceType: "number"},
				{Name: "submit-times-user-limit-count", Property: "submitTimesUserLimitCount", InterfaceType: "number"},
				{Name: "form-start-time", Property: "formStartTime", InterfaceType: "number"},
				{Name: "form-end-time", Property: "formEndTime", InterfaceType: "number"},
				{Name: "form-start-at", Property: "formStartTime", Description: "带时区的 RFC3339 开始时间；与 --form-start-time 二选一"},
				{Name: "form-end-at", Property: "formEndTime", Description: "带时区的 RFC3339 结束时间；与 --form-end-time 二选一"},
				{Name: "form-name", Property: "formName"},
				{Name: "form-desc", Property: "formDesc"},
				{Name: "anonymous-submit", Property: "anonymousSubmit", InterfaceType: "boolean"},
				{Name: "load-last-submit", Property: "loadLastSubmit", InterfaceType: "boolean"},
				{Name: "submit-record-view-mode", Property: "submitRecordViewMode", InterfaceType: "number", Enum: []string{"0", "1"}, Description: "提交后查看范围：0 最近一次，1 全部历史"},
				{Name: "reply-notice", Property: "replyNotice", InterfaceType: "boolean"},
				{Name: "share-uid-list", Property: "shareUidList"},
				{Name: "form-cover", Property: "formCover", Description: FormCoverURLDescription},
				{Name: "form-cover-file", Description: "本地 PNG/JPEG/GIF 图片，不超过 10 MiB"},
				{Name: "form-cover-resource-id", Property: "formCoverResourceId", Description: FormCoverResourceDescription},
			},
			Result: AitableFormShareUpdateResultSpec(),
		},
	})

	formShareNotifyCmd := &cobra.Command{
		Use:   "notify",
		Short: "通知表单填写人",
		Long: `向指定人员发送表单填写通知。--recipients 接受当前组织内逗号分隔的 userId，1-100 人；MCP 转换为内部身份，并按实际接收人去重。
成功结果 recipients 返回去重后的 userId；超时或结果不明时不要自动重发，以免重复通知。
通知渠道均可选；不传时由下游决定默认行为，显式传入时只接受 true 或 false。该操作可能真实触达用户，执行前需要确认。`,
		Example: `  dws aitable form share notify --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --recipients USER_ID_1,USER_ID_2 --send-chat true`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "view-id", "recipients"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			recipients := parseCSVValues(mustGetFlag(cmd, "recipients"))
			uniqueRecipients := make([]string, 0, len(recipients))
			seenRecipients := make(map[string]struct{}, len(recipients))
			for _, recipient := range recipients {
				if _, seen := seenRecipients[recipient]; seen {
					continue
				}
				seenRecipients[recipient] = struct{}{}
				uniqueRecipients = append(uniqueRecipients, recipient)
			}
			if len(uniqueRecipients) == 0 {
				return apperrors.NewValidation("--recipients 至少需要一个非空用户 ID")
			}
			toolArgs := map[string]any{
				"baseId":     baseID,
				"tableId":    mustGetFlag(cmd, "table-id"),
				"viewId":     mustGetFlag(cmd, "view-id"),
				"recipients": uniqueRecipients,
			}
			channelFlags := []struct {
				flag     string
				property string
			}{
				{flag: "send-chat", property: "enableSendChat"},
				{flag: "send-card", property: "enableSendCardByDingDoc"},
				{flag: "send-todo", property: "enableSendTodoTask"},
				{flag: "send-work-notice", property: "enableSendWorkNotice"},
			}
			for _, channel := range channelFlags {
				if !cmd.Flags().Changed(channel.flag) {
					continue
				}
				enabled, err := parseBoolFlag(cmd, channel.flag)
				if err != nil {
					return err
				}
				toolArgs[channel.property] = enabled
			}
			return callAitableToolContext(cmd.Context(), "notify_share_form_recipients", toolArgs)
		},
	}
	DeclareLeafMetadata(formShareNotifyCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "high",
			Confirmation: "user_required", Idempotency: "non_idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "form_share_notify",
				CanonicalPath:  "aitable.form_share_notify",
				CLIPath:        "aitable form share notify",
				PrimaryCLIPath: "aitable form share notify",
			},
			Description: "通过公开 MCP 接口通知指定人员填写表单。",
			Interface:   aitableMCPInterface("notify_share_form_recipients"),
			Result:      aitableNotifyShareFormResultSpec(),
			Selection: contract.SelectionSpec{
				AgentSummary: "通知指定人员填写表单（真实触达，需确认）。",
				UseWhen:      []string{"用户明确要求催填已分享表单且已有当前组织的收件人 userId 时；最多 100 人，通知渠道可显式指定，也可交给下游默认处理"},
				AvoidWhen:    []string{"只需获取或开启分享配置时用 form share get/update；提交后的简单通知用 reply-notice/share-uid-list；催填超时或结果不明时不自动重发"},
				Examples:     []string{"dws aitable form share notify --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --recipients USER_ID --send-chat true"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "base-id", Property: "baseId", Required: boolPtr(true)},
				{Name: "table-id", Property: "tableId", Required: boolPtr(true)},
				{Name: "view-id", Property: "viewId", Required: boolPtr(true)},
				{Name: "recipients", Property: "recipients", Required: boolPtr(true), InterfaceType: "array"},
				{Name: "send-chat", Property: "enableSendChat", InterfaceType: "boolean"},
				{Name: "send-card", Property: "enableSendCardByDingDoc", InterfaceType: "boolean"},
				{Name: "send-todo", Property: "enableSendTodoTask", InterfaceType: "boolean"},
				{Name: "send-work-notice", Property: "enableSendWorkNotice", InterfaceType: "boolean"},
			},
		},
	})

	formSubmitCmd := &cobra.Command{
		Use:   "submit",
		Short: "提交已分享表单",
		Long: `向已开启分享的表单提交一条记录。
--value ` + AitableFormSubmitValueDescription + `
显式 --client-token 在发送前保存原键。结果未证实时使用 form submission-result 只读核对。`,
		Example: `  dws aitable form submit --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --value '{"fldName":"张三"}'`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "view-id", "value"); err != nil {
				return err
			}
			value := mustGetFlag(cmd, "value")
			if _, err := parseAitableJSONObjectFlag("value", value, true); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("client-token") {
				return RunAitableKeyedFormSubmit(cmd, FormSubmissionScope{BaseID: baseID, TableID: mustGetFlag(cmd, "table-id"),
					ViewID: mustGetFlag(cmd, "view-id"), ClientToken: mustGetFlag(cmd, "client-token")}, value)
			}
			params := map[string]any{
				"baseId": baseID, "tableId": mustGetFlag(cmd, "table-id"),
				"viewId": mustGetFlag(cmd, "view-id"), "value": value,
			}
			if preview, dryRun := aitableUnifiedDryRunResult("submit_form", params); dryRun {
				return output.StoreResult(cmd.Context(), preview)
			}
			raw, err := CallMCPToolDataOnServer(cmd.Context(), "aitable", "submit_form", params)
			if err != nil {
				refusal, _ := ClassifyAitableFormSubmitError(err)
				return refusal
			}
			receipt, ok := raw.(map[string]any)
			if !ok {
				return apperrors.NewInternal(i18n.T("aitable/submit_form 返回值不是 JSON 对象"))
			}
			data := receipt["data"]
			if data == nil && receipt["status"] != "success" && receipt["success"] != true {
				return apperrors.NewInternal(i18n.T("aitable/submit_form 缺少提交回执"))
			}
			// Legacy gateways may acknowledge the write without returning a row.
			return output.StoreResult(cmd.Context(), output.Success(data, output.WithLegacyMCPSuccessFields()))
		},
	}
	DeclareLeafMetadata(formSubmitCmd, LeafSpec{
		Safety: aitableSafetyCreate(), OutputRollout: output.RolloutUnifiedActive,
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID: "aitable", Name: "form_submit", CanonicalPath: "aitable.form_submit",
				CLIPath: "aitable form submit", PrimaryCLIPath: "aitable form submit",
			},
			Description: "向已分享表单提交一条记录。",
			Interface:   aitableMCPInterface("submit_form"),
			Result:      withAitableFormSubmissionPending(aitableSubmitFormResultSpec()),
			Selection: contract.SelectionSpec{
				AgentSummary: "向已分享表单提交一条记录。",
				UseWhen:      []string{"需要模拟填写者向已发布分享表单提交数据时"},
				AvoidWhen:    []string{"后台直接写记录用 record create；未开启分享时先用 form share update"},
				Examples:     []string{"dws aitable form submit --base-id <BASE_ID> --table-id <TABLE_ID> --view-id <VIEW_ID> --value '{\"<FIELD_ID>\":\"值\"}'"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "value", InterfaceType: "string", Description: AitableFormSubmitValueDescription},
				{Name: "client-token", Property: "clientToken", InterfaceType: "string"},
			},
		},
	})

	// ── workflow: 自动化工作流管理 ────────────────────────────────

	workflowCmd := newGroupCommand(&cobra.Command{
		Use:   "workflow",
		Short: "自动化工作流管理（创建 / 更新 / 启停 / 执行 / 历史 / 查询）",
		RunE:  groupRunE,
	})

	workflowCreateCmd := &cobra.Command{
		Use:   "create",
		Short: "创建并发布自动化工作流",
		Long: `在指定 Base 中创建并发布自动化工作流。
--dsl 必须是完整的 workflow-dsl/v1 JSON 对象；涉及数据表、字段或视图的节点应使用真实的 sheetId / fieldId / viewId。

--dsl 支持内联 JSON、@文件路径，或 - 从 stdin 读取。创建属于非幂等操作，CLI 不会自动重试。
返回 data.valid、flowId、flowSchema、stepNodeIds、referenceMap、issues；即使 status=success，
valid=false 仍表示 DSL 校验或发布未通过，必须读取 issues 修正后再调用。`,
		Example: `  dws aitable workflow create --base-id BASE_ID --dsl @workflow.json --locale zh-CN
  cat workflow.json | dws aitable workflow create --base-id BASE_ID --dsl -`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "dsl"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			dsl, err := resolveWorkflowDSL(cmd)
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId": baseID,
				"dsl":    dsl,
			}
			if locale, _ := cmd.Flags().GetString("locale"); strings.TrimSpace(locale) != "" {
				toolArgs["locale"] = locale
			}
			// create_workflow is non-idempotent. Bypass the retry wrapper to
			// prevent an uncertain first response from creating a duplicate.
			return executeAitableWorkflowPublish(cmd.Context(), "create_workflow", toolArgs)
		},
	}
	workflowCreateCmd.Long += "\n返回携带 Web 对象定位参数的 url/links；实际定位由 Web 页面处理，链接不代表写后核验完成。"
	DeclareLeafMetadata(workflowCreateCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "not_required", Idempotency: "non_idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "workflow_create",
				CanonicalPath:  "aitable.workflow_create",
				CLIPath:        "aitable workflow create",
				PrimaryCLIPath: "aitable workflow create",
			},
			Description: "创建并发布 AI 表格自动化工作流。 返回携带目标标识的对象访问链接；实际定位由 Web 页面处理。",
			Result:      aitableNavigationResultSpec(false),
			Interface:   aitableCompositeInterface("The CLI calls pinned aitable/create_workflow without automatic retry, then verifies the published result through pinned workflow read interfaces."),
			Selection: contract.SelectionSpec{
				AgentSummary: "创建并发布 AI 表格自动化工作流。",
				UseWhen:      []string{"用户明确要求在已知 Base 中创建自动化，且已准备完整 workflow-dsl/v1 定义时"},
				AvoidWhen:    []string{"已有工作流要修改时用 workflow update；仅启停已有工作流用 enable/disable；请求结果不确定时先 list 核对，避免非幂等重复创建"},
				Examples:     []string{"dws aitable workflow create --base-id <BASE_ID> --dsl @workflow.json --locale zh-CN"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "base-id", Property: "baseId", Required: boolPtr(true)},
				{Name: "dsl", Property: "dsl", Required: boolPtr(true), InterfaceType: "object"},
				{Name: "locale", Property: "locale"},
			},
		},
	})

	workflowEditExampleCmd := &cobra.Command{
		Use:   "edit-example",
		Short: "获取工作流编辑文档与示例",
		Long: `返回服务端提供的 AI 表格工作流编辑文档与示例。
可作为 workflow create / workflow update 的 workflow-dsl/v1 结构参考；此命令不需要 Base ID 或其他参数。`,
		Example: `  dws aitable workflow edit-example`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return callAitableCompatibleReadToolContext(cmd.Context(), "get_workflow_dsl_docs", "edit_workflow_example", map[string]any{})
		},
	}
	DeclareLeafMetadata(workflowEditExampleCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "workflow_edit_example",
				CanonicalPath:  "aitable.workflow_edit_example",
				CLIPath:        "aitable workflow edit-example",
				PrimaryCLIPath: "aitable workflow edit-example",
			},
			Description: "获取 AI 表格工作流编辑文档与 workflow-dsl/v1 示例。",
			Interface: aitableCompositeInterface(
				"The CLI prefers aitable/get_workflow_dsl_docs and conditionally falls back to aitable/edit_workflow_example when the preferred tool is unavailable."),
			Selection: contract.SelectionSpec{
				AgentSummary: "获取 AI 表格工作流编辑文档与 workflow-dsl/v1 示例。",
				UseWhen:      []string{"创建或更新工作流前需要服务端提供的编辑文档与 workflow-dsl/v1 示例时"},
				AvoidWhen:    []string{"实际创建工作流用 workflow create；修改已有工作流用 workflow update；查询已发布定义用 workflow get"},
				Examples:     []string{"dws aitable workflow edit-example"},
			},
		},
	})

	workflowUpdateCmd := &cobra.Command{
		Use:   "update",
		Short: "更新并发布已有自动化工作流",
		Long: `在指定 Base 中更新并发布已有自动化工作流。
建议先用 workflow get 留底当前详情；--dsl 必须是完整的 workflow-dsl/v1 JSON 对象，而不是局部 patch。

--dsl 支持内联 JSON、@文件路径，或 - 从 stdin 读取。更新会发布传入的目标 DSL；请提供完整、可独立校验的 workflow-dsl/v1 对象。
返回 data.valid、flowId、flowSchema、stepNodeIds、referenceMap、issues；即使 status=success，
valid=false 仍表示 DSL 校验或发布未通过，必须读取 issues 修正后再调用。`,
		Example: `  dws aitable workflow update --base-id BASE_ID --workflow-id WORKFLOW_ID --dsl @workflow.json --locale zh-CN
  cat workflow.json | dws aitable workflow update --base-id BASE_ID --workflow-id WORKFLOW_ID --dsl -`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "workflow-id", "dsl"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			dsl, err := resolveWorkflowDSL(cmd)
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":     baseID,
				"workflowId": mustGetFlag(cmd, "workflow-id"),
				"dsl":        dsl,
			}
			if locale, _ := cmd.Flags().GetString("locale"); strings.TrimSpace(locale) != "" {
				toolArgs["locale"] = locale
			}
			return executeAitableWorkflowPublish(cmd.Context(), "update_workflow", toolArgs)
		},
	}
	workflowUpdateCmd.Long += "\n返回携带 Web 对象定位参数的 url/links；实际定位由 Web 页面处理，链接不代表写后核验完成。"
	DeclareLeafMetadata(workflowUpdateCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "workflow_update",
				CanonicalPath:  "aitable.workflow_update",
				CLIPath:        "aitable workflow update",
				PrimaryCLIPath: "aitable workflow update",
			},
			Description: "用完整 DSL 更新并发布已有 AI 表格自动化工作流。 返回携带目标标识的对象访问链接；实际定位由 Web 页面处理。",
			Result:      aitableNavigationResultSpec(false),
			Interface:   aitableCompositeInterface("The CLI calls pinned aitable/update_workflow without automatic retry, then verifies the published result through pinned workflow read interfaces."),
			Selection: contract.SelectionSpec{
				AgentSummary: "用完整 DSL 更新并发布已有 AI 表格自动化工作流。",
				UseWhen:      []string{"用户明确要求修改已知工作流，且已先留底当前详情并准备完整 workflow-dsl/v1 目标定义时"},
				AvoidWhen:    []string{"新建工作流用 create；只改变运行状态用 enable/disable；不要把局部 patch 或 workflow get 返回的 flowSchema 直接当作 DSL"},
				Examples:     []string{"dws aitable workflow update --base-id <BASE_ID> --workflow-id <FLOW_ID> --dsl @workflow.json --locale zh-CN"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "base-id", Property: "baseId", Required: boolPtr(true)},
				{Name: "dsl", Property: "dsl", Required: boolPtr(true), InterfaceType: "object"},
				{Name: "locale", Property: "locale"},
				{Name: "workflow-id", Property: "workflowId", Required: boolPtr(true)},
			},
		},
	})

	workflowEnableCmd := &cobra.Command{
		Use:   "enable",
		Short: "启用指定工作流",
		Long: `启用指定 Base 中的自动化工作流。启用后工作流将按配置的触发条件自动执行。
返回 {workflowId, enabled} 用于确认操作结果（enabled 为动作确认而非状态查询）。
可用 workflow create 创建工作流，或用 workflow list 获取已有 workflowId。`,
		Example: `  dws aitable workflow enable --base-id BASE_ID --workflow-id WORKFLOW_ID
  # 查询 workflowId: dws aitable workflow list --base-id <baseId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "workflow-id"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			return callAitableHelperToolContext(cmd.Context(), "enable_workflow", map[string]any{
				"baseId":     baseID,
				"workflowId": mustGetFlag(cmd, "workflow-id"),
			})
		},
	}
	DeclareLeafMetadata(workflowEnableCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "workflow_enable",
				CanonicalPath:  "aitable.workflow_enable",
				CLIPath:        "aitable workflow enable",
				PrimaryCLIPath: "aitable workflow enable",
			},
			Description: "启用工作流。",
			Interface:   aitableHelperMCPInterface("enable_workflow"),
			Selection: contract.SelectionSpec{
				AgentSummary: "启用工作流。",
				UseWhen:      []string{"需要重新打开已停止的自动化工作流时"},
				AvoidWhen:    []string{"禁用用 workflow disable（高危，需确认）"},
				Examples:     []string{"dws aitable workflow enable --base-id <BASE_ID> --workflow-id <FLOW_ID>"},
			},
		},
	})

	workflowDisableCmd := &cobra.Command{
		Use:   "disable",
		Short: "禁用指定工作流（高危）",
		Long: `禁用指定 Base 中的自动化工作流。禁用后工作流将不再自动触发执行。
此操作直接影响业务自动化，Runtime 要求用户明确确认。
返回 {workflowId, disabled} 用于确认操作结果（disabled 为动作确认而非状态查询）。`,
		Example: `  dws aitable workflow disable --base-id BASE_ID --workflow-id WORKFLOW_ID`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "workflow-id"); err != nil {
				return err
			}
			// 先校验所有必填 flag（含 base-id），再进入二次确认提示，
			// 避免对无效请求弹无意义的确认（与 advperm role-delete 同模式）。
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			workflowID := mustGetFlag(cmd, "workflow-id")
			return callAitableHelperToolContext(cmd.Context(), "disable_workflow", map[string]any{
				"baseId":     baseID,
				"workflowId": workflowID,
			})
		},
	}
	DeclareLeafMetadata(workflowDisableCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "high",
			Confirmation: "user_required", Idempotency: "unknown",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "workflow_disable",
				CanonicalPath:  "aitable.workflow_disable",
				CLIPath:        "aitable workflow disable",
				PrimaryCLIPath: "aitable workflow disable",
			},
			Description: "禁用工作流（高危，需确认；status 变 STOP）。",
			Interface:   aitableHelperMCPInterface("disable_workflow"),
			Selection: contract.SelectionSpec{
				AgentSummary: "禁用工作流（高危，需确认；status 变 STOP）。",
				UseWhen:      []string{"用户明确要求停止某自动化工作流时"},
				AvoidWhen:    []string{"启用用 enable；不能通过 CLI 删除工作流"},
				Examples:     []string{"dws aitable workflow disable --base-id <BASE_ID> --workflow-id <FLOW_ID>"},
			},
		},
	})

	workflowGetCmd := &cobra.Command{
		Use:   "get",
		Short: "获取单个工作流详情",
		Long: `获取指定 Base 中某个自动化工作流的详细信息（含触发条件、动作步骤等）。
返回结构由服务端 getFlowDetail 透传，agent 应按需读取关心字段。`,
		Example: `  dws aitable workflow get --base-id BASE_ID --workflow-id WORKFLOW_ID
  # 查询 workflowId: dws aitable workflow list --base-id <baseId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "workflow-id"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			return callAitableHelperToolContext(cmd.Context(), "get_workflow", map[string]any{
				"baseId":     baseID,
				"workflowId": mustGetFlag(cmd, "workflow-id"),
			})
		},
	}
	DeclareLeafMetadata(workflowGetCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "workflow_get",
				CanonicalPath:  "aitable.workflow_get",
				CLIPath:        "aitable workflow get",
				PrimaryCLIPath: "aitable workflow get",
			},
			Description: "获取工作流详情（含 flowSchema）。",
			Interface:   aitableHelperMCPInterface("get_workflow"),
			Selection: contract.SelectionSpec{
				AgentSummary: "获取工作流详情（含 flowSchema）。",
				UseWhen:      []string{"已知 workflow-id，需要看工作流定义时"},
				AvoidWhen:    []string{"列表用 list；启停用 enable/disable"},
				Examples:     []string{"dws aitable workflow get --base-id <BASE_ID> --workflow-id <FLOW_ID>"},
			},
		},
	})

	workflowListCmd := &cobra.Command{
		Use:   "list",
		Short: "列出 Base 下的工作流",
		Long: `列出指定 Base 中的自动化工作流，支持分页。
--limit 默认服务端 20，最大 100；--offset 默认 0。
返回结构由服务端 searchFlows 透传，含 workflowId、name 等字段。`,
		Example: `  dws aitable workflow list --base-id BASE_ID
  dws aitable workflow list --base-id BASE_ID --limit 50 --offset 100`,
		RunE: func(cmd *cobra.Command, args []string) error {
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{"baseId": baseID}
			if cmd.Flags().Changed("limit") {
				limit, _ := cmd.Flags().GetInt("limit")
				if limit < 1 || limit > 100 {
					return fmt.Errorf("--limit 必须在 [1, 100] 范围内，got %d", limit)
				}
				toolArgs["limit"] = limit
			}
			if cmd.Flags().Changed("offset") {
				offset, _ := cmd.Flags().GetInt("offset")
				if offset < 0 {
					return fmt.Errorf("--offset 必须 >= 0，got %d", offset)
				}
				toolArgs["offset"] = offset
			}
			return callAitableHelperToolContext(cmd.Context(), "list_workflows", toolArgs)
		},
	}
	DeclareLeafMetadata(workflowListCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "workflow_list",
				CanonicalPath:  "aitable.workflow_list",
				CLIPath:        "aitable workflow list",
				PrimaryCLIPath: "aitable workflow list",
			},
			Description: "列出 Base 下自动化工作流。",
			Interface:   aitableHelperMCPInterface("list_workflows"),
			Selection: contract.SelectionSpec{
				AgentSummary: "列出 Base 下自动化工作流。",
				UseWhen:      []string{"查看有哪些工作流及 status/flowId 时"},
				AvoidWhen:    []string{"CLI 不能新建/修改/删除工作流；启用/禁用用 enable/disable"},
				Examples:     []string{"dws aitable workflow list --base-id <BASE_ID>"},
			},
		},
	})

	workflowRunCmd := NewLeafCommand(LeafSpec{
		Use:   "run",
		Short: "执行指定自动化工作流",
		Long: `立即执行指定 Base 中的自动化工作流。此命令会启动真实的异步执行，并可能产生该工作流配置的消息发送、记录写入等副作用，因此执行前需要确认；CLI 不自动重试。

记录类触发器必须同时提供 --table-id 与 --record-ids；--table-id 必须与触发器绑定的数据表一致，--record-ids 接受 1 到 5 个不重复记录 ID。定时触发器不传这两个参数。
返回每条记录的提交状态；提交成功项包含 executionId，可用 workflow history 返回项的 instanceId 匹配执行记录。`,
		Example: `  dws aitable workflow run --base-id BASE_ID --workflow-id WORKFLOW_ID --table-id TABLE_ID --record-ids RECORD_ID_1,RECORD_ID_2
  dws aitable workflow run --base-id BASE_ID --workflow-id WORKFLOW_ID`,
		Tool: "run_workflow",
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "user_required", Idempotency: "non_idempotent",
		},
		Validate: validateWorkflowRunFlags,
		Flags: []LeafFlag{
			{Name: "base-id", Usage: "目标 Base ID (必填)", Bind: "baseId", Trim: true, Required: true, Aliases: []string{"base"}},
			{Name: "workflow-id", Usage: "目标工作流 ID (必填)", Bind: "workflowId", Trim: true, Required: true},
			{Name: "table-id", Usage: "记录类触发器绑定的 Table ID；定时触发器不传", Bind: "tableId", Trim: true, OmitEmpty: true, RequiredWhen: "record-ids is provided or the workflow uses a record-based trigger"},
			{Name: "record-ids", Usage: "触发工作流的记录 ID，逗号分隔；记录类触发器必填，1 到 5 个且不可重复", Kind: LeafStringSlice, Bind: "recordIds", RequiredWhen: "table-id is provided or the workflow uses a record-based trigger"},
		},
		Constraints: []LeafConstraint{{
			Kind:        corecmd.Custom,
			Flags:       []string{"table-id", "record-ids"},
			Description: "记录类触发器必须同时提供 --table-id 与 --record-ids；定时触发器两者都不传",
		}},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "workflow_run",
				CanonicalPath:  "aitable.workflow_run",
				CLIPath:        "aitable workflow run",
				PrimaryCLIPath: "aitable workflow run",
			},
			Description: "立即执行 AI 表格自动化工作流，并返回异步执行提交结果。",
			Interface:   aitableMCPInterface("run_workflow"),
			Selection: contract.SelectionSpec{
				AgentSummary: "立即执行已知 AI 表格自动化工作流，并获取 executionId。",
				UseWhen:      []string{"用户明确要求立即执行已知工作流，已确认真实 base-id、workflow-id、触发类型及可能产生的业务副作用；记录类触发器还需确认绑定的 table-id 和 1 到 5 个真实 record-id"},
				AvoidWhen:    []string{"仅开启后续自动触发用 workflow enable；查询工作流定义用 workflow get；查询既有执行结果用 workflow history；返回 executionId 后应以 history 的 instanceId 核对，不要在结果不确定时直接重复执行"},
				Examples: []string{
					"dws aitable workflow run --base-id <BASE_ID> --workflow-id <WORKFLOW_ID> --table-id <TABLE_ID> --record-ids <RECORD_ID>",
					"dws aitable workflow run --base-id <BASE_ID> --workflow-id <WORKFLOW_ID>",
				},
			},
			Parameters: []contract.ParamDecl{
				{Name: "base-id", Property: "baseId", Required: boolPtr(true), InterfaceType: "string"},
				{Name: "workflow-id", Property: "workflowId", Required: boolPtr(true), InterfaceType: "string"},
				{Name: "table-id", Property: "tableId", InterfaceType: "string", RequiredWhen: "record-ids is provided or the workflow uses a record-based trigger"},
				{Name: "record-ids", Property: "recordIds", InterfaceType: "array", RequiredWhen: "table-id is provided or the workflow uses a record-based trigger"},
			},
		},
	})

	workflowHistoryCmd := NewLeafCommand(LeafSpec{
		Use:   "history",
		Short: "查询工作流执行历史",
		Long: `分页查询指定 AI 表格工作流的执行历史。
可按状态和 Unix 毫秒时间范围筛选；同时提供 --after-time 与 --before-time 时，前者必须小于后者。--page 从 0 开始，--size 默认 20、最大 100。
返回 totalCount 与 list；run 返回的 executionId 可与历史项 instanceId 匹配。`,
		Example: `  dws aitable workflow history --base-id BASE_ID --workflow-id WORKFLOW_ID
  dws aitable workflow history --base-id BASE_ID --workflow-id WORKFLOW_ID --status failed --after-time 1786000000000 --before-time 1787000000000 --page 0 --size 50`,
		Tool:     "get_flow_record_list",
		Safety:   aitableSafetyRead(),
		Validate: validateWorkflowHistoryFlags,
		Flags: []LeafFlag{
			{Name: "base-id", Usage: "目标 Base ID (必填)", Bind: "baseId", Trim: true, Required: true, Aliases: []string{"base"}},
			{Name: "workflow-id", Usage: "目标工作流 ID (必填)", Bind: "flowId", Trim: true, Required: true},
			{Name: "status", Usage: "执行状态筛选；不传表示全部", Bind: "status", Trim: true, OmitEmpty: true, Enum: []string{"success", "failed", "running", "break", "untrigger"}},
			{Name: "after-time", Usage: "开始时间（Unix 毫秒）", Kind: LeafInt, Bind: "afterTime"},
			{Name: "before-time", Usage: "结束时间（Unix 毫秒）", Kind: LeafInt, Bind: "beforeTime"},
			{Name: "page", Usage: "页码，从 0 开始", Kind: LeafInt, Default: "0", Bind: "page"},
			{Name: "size", Usage: "每页条数 [1, 100]", Kind: LeafInt, Default: "20", Bind: "size"},
		},
		Constraints: []LeafConstraint{{
			Kind:        corecmd.Custom,
			Flags:       []string{"after-time", "before-time"},
			Description: "同时提供 --after-time 与 --before-time 时，--after-time 必须小于 --before-time",
		}},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "workflow_history",
				CanonicalPath:  "aitable.workflow_history",
				CLIPath:        "aitable workflow history",
				PrimaryCLIPath: "aitable workflow history",
			},
			Description: "分页查询 AI 表格自动化工作流执行历史。",
			Interface:   aitableMCPInterface("get_flow_record_list"),
			Selection: contract.SelectionSpec{
				AgentSummary: "按状态、时间和分页条件查询工作流执行历史。",
				UseWhen:      []string{"需要核对工作流是否执行、执行结果或定位 run 返回的 executionId 时；executionId 与历史项 instanceId 相同，running 为非终态"},
				AvoidWhen:    []string{"查询工作流定义用 workflow get；列出工作流用 workflow list；立即发起执行用 workflow run"},
				Examples: []string{
					"dws aitable workflow history --base-id <BASE_ID> --workflow-id <WORKFLOW_ID>",
					"dws aitable workflow history --base-id <BASE_ID> --workflow-id <WORKFLOW_ID> --status failed --page 0 --size 50",
				},
			},
			Parameters: []contract.ParamDecl{
				{Name: "base-id", Property: "baseId", Required: boolPtr(true), InterfaceType: "string"},
				{Name: "workflow-id", Property: "flowId", Required: boolPtr(true), InterfaceType: "string"},
				{Name: "status", Property: "status", InterfaceType: "string", Enum: []string{"success", "failed", "running", "break", "untrigger"}},
				{Name: "after-time", Property: "afterTime", InterfaceType: "number"},
				{Name: "before-time", Property: "beforeTime", InterfaceType: "number"},
				{Name: "page", Property: "page", InterfaceType: "number"},
				{Name: "size", Property: "size", InterfaceType: "number"},
			},
		},
	})

	// ── dashboard: 仪表盘管理 ────────────────────────────────────

	dashboardCmd := newGroupCommand(&cobra.Command{Use: "dashboard", Short: "仪表盘管理", RunE: groupRunE})

	dashboardConfigExampleCmd := &cobra.Command{
		Use:   "config-example",
		Short: "获取仪表盘配置示例",
		Long: `返回 dashboard config 的完整结构示例（JSONC 格式，含注释说明每个字段的含义和约束）。
可作为 dashboard create / dashboard update 的 --config 参数结构参考。`,
		Example: `  dws aitable dashboard config-example`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return callAitableToolContext(cmd.Context(), "get_dashboard_config_example", map[string]any{})
		},
	}
	DeclareLeafMetadata(dashboardConfigExampleCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "dashboard_config_example",
				CanonicalPath:  "aitable.dashboard_config_example",
				CLIPath:        "aitable dashboard config-example",
				PrimaryCLIPath: "aitable dashboard config-example",
			},
			Description: "查看仪表盘配置模板。",
			Interface:   aitableMCPInterface("get_dashboard_config_example"),
			Selection: contract.SelectionSpec{
				AgentSummary: "查看仪表盘配置模板。",
				UseWhen:      []string{"创建/更新仪表盘前需要参考配置 JSON 模板时"},
				AvoidWhen:    []string{"图表 widgets 模板用 chart widgets-example"},
				Examples:     []string{"dws aitable dashboard config-example"},
			},
		},
	})

	dashboardGetCmd := &cobra.Command{
		Use:   "get",
		Short: "获取仪表盘信息",
		Long: `获取指定 dashboard 的详细信息。
	返回 dashboardName、filters、layout、只读 meta，以及该 dashboard 下的 charts summary（chartId、chartName、chartType）。
	meta.schemaVersion 保持 MCP 返回的 JSON 标量类型，meta.schemaVersionTypeVerified 不被裁剪或改写；只有 verified=true 时，JSON number 2 才能作为普通 Dashboard 使用 48 列根布局的可信证据。`,
		Example: `  dws aitable dashboard get --base-id BASE_ID --dashboard-id DASHBOARD_ID
  # 查询 dashboardId: dws aitable base get --base-id <baseId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "dashboard-id"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			return callAitableToolContext(cmd.Context(), "get_dashboard", map[string]any{
				"baseId":      baseID,
				"dashboardId": mustGetFlag(cmd, "dashboard-id"),
			})
		},
	}
	DeclareLeafMetadata(dashboardGetCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "dashboard_get",
				CanonicalPath:  "aitable.dashboard_get",
				CLIPath:        "aitable dashboard get",
				PrimaryCLIPath: "aitable dashboard get",
			},
			Description: "获取仪表盘、只读 schemaVersion 类型证据及 charts 列表。",
			Interface:   aitableMCPInterface("get_dashboard"),
			Selection: contract.SelectionSpec{
				AgentSummary: "获取仪表盘及 charts 列表，并保留 meta.schemaVersion 的原始 JSON 类型证据。",
				UseWhen:      []string{"查看仪表盘配置、拿到 chartId，或规划 12/48 列根布局时"},
				AvoidWhen:    []string{"先看模板用 dashboard config-example；改配置用 dashboard update"},
				Examples:     []string{"dws aitable dashboard get --base-id <BASE_ID> --dashboard-id <DASHBOARD_ID>"},
			},
			Result: aitableDashboardGetResultSpec(),
		},
	})

	dashboardCreateCmd := &cobra.Command{
		Use:   "create",
		Short: "创建仪表盘",
		Long: `在指定 Base 下创建 dashboard。
适用于汇总指标、趋势和多张分析图。按状态等字段分列管理记录卡片的看板视图使用 view create --view-type Kanban；已有仪表盘或 App 页面内加组件使用 chart create 或 app widget create，不另建仪表盘。
调用前建议先调用 dashboard config-example 了解 --config 入参结构和要求。
返回新创建的 dashboard 详情。`,
		Example: `  dws aitable dashboard create --base-id BASE_ID --name "销售分析仪表盘"
  dws aitable dashboard create --base-id BASE_ID --config '{"name":"销售分析仪表盘",...}'
  # 先获取配置示例: dws aitable dashboard config-example`,
		RunE: func(cmd *cobra.Command, args []string) error {
			var cfg map[string]any
			if configStr, _ := cmd.Flags().GetString("config"); configStr != "" {
				var err error
				cfg, err = parseAitableJSONObjectFlag("config", configStr, false)
				if err != nil {
					return err
				}
			} else {
				cfg = make(map[string]any)
			}
			if name, _ := cmd.Flags().GetString("name"); name != "" {
				cfg["name"] = name
			}
			if len(cfg) == 0 {
				return fmt.Errorf("must specify either --config or --name")
			}
			if err := validateAitablePersistentMetadata("config", cfg); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			return callMCPToolContext(cmd.Context(), "create_dashboard", map[string]any{
				"baseId": baseID,
				"config": cfg,
			})
		},
	}
	DeclareLeafMetadata(dashboardCreateCmd, LeafSpec{
		Safety: aitableSafetyCreate(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "dashboard_create",
				CanonicalPath:  "aitable.dashboard_create",
				CLIPath:        "aitable dashboard create",
				PrimaryCLIPath: "aitable dashboard create",
			},
			Description: dashboardCreateCmd.Long,
			Result:      AitableObjectNavigationResultSpec(),
			Interface:   aitableMCPInterface("create_dashboard"),
			Selection: contract.SelectionSpec{
				AgentSummary: "创建汇总指标、趋势和多张分析图的仪表盘。",
				UseWhen:      []string{"明确需要新建仪表盘/Dashboard 汇总指标和展示趋势；名称可以含“看板”，按目标类型和用途选择"},
				AvoidWhen:    []string{"按状态等字段分列管理记录卡片的看板视图用 view create --view-type Kanban；已有仪表盘或 App 页面内加组件用 chart create 或 app widget create", "配置模板先看 config-example；删仪表盘用 delete"},
				Examples:     []string{"dws aitable dashboard create --base-id <BASE_ID> --name \"运营分析仪表盘\""},
			},
			// Agent prefers --name; runtime still accepts --config alone.
			Parameters: []contract.ParamDecl{
				{Name: "name", Property: "config.name", Required: boolPtr(true)},
			},
		},
	})

	dashboardUpdateCmd := &cobra.Command{
		Use:   "update",
		Short: "更新仪表盘",
		Long: `更新指定 dashboard 的配置。
调用前建议先调用 dashboard config-example 了解 --config 入参结构和要求。
传入需要更新的字段，未传入的字段保持原值。`,
		Example: `  dws aitable dashboard update --base-id BASE_ID --dashboard-id DASHBOARD_ID --name "新名称"
  dws aitable dashboard update --base-id BASE_ID --dashboard-id DASHBOARD_ID --config '{"name":"新名称"}'
  # 查询 dashboardId: dws aitable base get --base-id <baseId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "dashboard-id"); err != nil {
				return err
			}
			var cfg map[string]any
			if configStr, _ := cmd.Flags().GetString("config"); configStr != "" {
				var err error
				cfg, err = parseAitableJSONObjectFlag("config", configStr, false)
				if err != nil {
					return err
				}
			} else {
				cfg = make(map[string]any)
			}
			if name, _ := cmd.Flags().GetString("name"); name != "" {
				cfg["name"] = name
			}
			if len(cfg) == 0 {
				return fmt.Errorf("must specify either --config or --name")
			}
			if err := validateAitablePersistentMetadata("config", cfg); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			return callAitableToolContext(cmd.Context(), "update_dashboard", map[string]any{
				"baseId":      baseID,
				"dashboardId": mustGetFlag(cmd, "dashboard-id"),
				"config":      cfg,
			})
		},
	}
	DeclareLeafMetadata(dashboardUpdateCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "dashboard_update",
				CanonicalPath:  "aitable.dashboard_update",
				CLIPath:        "aitable dashboard update",
				PrimaryCLIPath: "aitable dashboard update",
			},
			Description: "更新仪表盘。",
			Interface:   aitableMCPInterface("update_dashboard"),
			Selection: contract.SelectionSpec{
				AgentSummary: "更新仪表盘。",
				UseWhen:      []string{"需要改仪表盘名称或配置时"},
				AvoidWhen:    []string{"用户明确要求统一按行重排并接受位置、宽高及叠放改变时用 dashboard arrange；保留混排或已有设计不追加 arrange；删除仪表盘用 delete"},
				Examples:     []string{"dws aitable dashboard update --base-id <BASE_ID> --dashboard-id <DASHBOARD_ID> --name \"新看板\""},
			},
			// Agent prefers --name; runtime still accepts --config alone.
			Parameters: []contract.ParamDecl{
				{Name: "name", Property: "config.name", Required: boolPtr(true)},
			},
		},
	})

	dashboardDeleteCmd := &cobra.Command{
		Use:   "delete",
		Short: "删除仪表盘",
		Long:  `删除指定 dashboard，会级联删除该 dashboard 下的所有 chart；删除操作不可逆。`,
		Example: `  dws aitable dashboard delete --base-id BASE_ID --dashboard-id DASHBOARD_ID --yes
  # 查询 dashboardId: dws aitable base get --base-id <baseId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "dashboard-id"); err != nil {
				return err
			}
			dashboardID := mustGetFlag(cmd, "dashboard-id")
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":      baseID,
				"dashboardId": dashboardID,
				"confirm":     true,
			}
			if v, _ := cmd.Flags().GetString("reason"); v != "" {
				toolArgs["reason"] = v
			}
			return callAitableToolContext(cmd.Context(), "delete_dashboard", toolArgs)
		},
	}
	DeclareLeafMetadata(dashboardDeleteCmd, LeafSpec{
		Safety: aitableSafetyDestructive(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "dashboard_delete",
				CanonicalPath:  "aitable.dashboard_delete",
				CLIPath:        "aitable dashboard delete",
				PrimaryCLIPath: "aitable dashboard delete",
			},
			Description: "删除仪表盘（需确认）。",
			Interface:   aitableMCPInterface("delete_dashboard"),
			Selection: contract.SelectionSpec{
				AgentSummary: "删除仪表盘（需确认）。",
				UseWhen:      []string{"用户明确要求删除仪表盘时"},
				AvoidWhen:    []string{"删图表用 chart delete"},
				Examples:     []string{"dws aitable dashboard delete --base-id <BASE_ID> --dashboard-id <DASHBOARD_ID>"},
			},
		},
	})

	// dashboard arrange：用户明确要求时统一按行重排仪表盘内的图表布局
	dashboardArrangeCmd := &cobra.Command{
		Use:   "arrange",
		Short: "统一按行重排仪表盘图表位置和尺寸",
		Long: `仅在用户明确要求统一按行重排时使用：服务端会把图表按行铺满网格，
改变各图表的位置、宽度、高度及原有叠放关系。
大小卡混排、已有设计布局、纵向叠放或明确指定坐标时保留声明布局，创建图表后不默认追加 arrange。
仪表盘网格总列数 totalColumns 通常是 12 或 48；返回字段 alignedChartCount 表示本次重排涉及的图表数。

返回 data: {baseId, dashboardId, totalColumns, alignedChartCount, layout: [...]}。
layout 数组里每项含图表的新位置（row/col/width/height）。`,
		Example: `  dws aitable dashboard arrange --base-id BASE_ID --dashboard-id DASHBOARD_ID
  # 查询 dashboardId: dws aitable base get --base-id <baseId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "dashboard-id"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":      baseID,
				"dashboardId": mustGetFlag(cmd, "dashboard-id"),
			}
			if cmd.Flags().Changed("is-app-mode") {
				v, _ := cmd.Flags().GetBool("is-app-mode")
				toolArgs["isAppMode"] = v
			}
			if cmd.Flags().Changed("expected-layout-fingerprint") {
				toolArgs["expectedLayoutFingerprint"] = mustGetFlag(cmd, "expected-layout-fingerprint")
			}
			return callAitableHelperToolContext(cmd.Context(), "align_dashboard", toolArgs)
		},
	}
	DeclareLeafMetadata(dashboardArrangeCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "dashboard_arrange",
				CanonicalPath:  "aitable.dashboard_arrange",
				CLIPath:        "aitable dashboard arrange",
				PrimaryCLIPath: "aitable dashboard arrange",
			},
			Description: "用户明确要求时统一按行重排仪表盘，改变图表位置、宽高及叠放关系。",
			Interface:   aitableHelperMCPInterface("align_dashboard"),
			Selection: contract.SelectionSpec{
				AgentSummary: "统一按行重排仪表盘，改变图表位置、宽高及叠放关系；仅用户明确要求这种排版时执行。",
				UseWhen:      []string{"用户明确要求把指定仪表盘的图表统一按行重排、等高铺满，并接受位置、宽高及叠放关系改变时"},
				AvoidWhen: []string{
					"大小卡混排、已有设计布局、纵向叠放或明确指定坐标需要保留时，不使用 arrange，也不作为创建图表的默认收尾",
					"仅查看布局或核验设计时使用 dashboard get 与 chart get；修改仪表盘名称或元数据用 dashboard update",
				},
				Examples: []string{"dws aitable dashboard arrange --base-id <base-id> --dashboard-id <dashboard-id>"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "is-app-mode", Property: "isAppMode", InterfaceType: "boolean"},
				{Name: "expected-layout-fingerprint", Property: "expectedLayoutFingerprint", InterfaceType: "string"},
			},
		},
	})

	// ── dashboard share: 仪表盘分享管理 ────────────────────────────

	dashboardShareCmd := newGroupCommand(&cobra.Command{Use: "share", Short: "仪表盘分享管理", RunE: groupRunE})

	dashboardShareGetCmd := &cobra.Command{
		Use:   "get",
		Short: "获取仪表盘分享配置",
		Long:  `查询指定 dashboard 的分享配置，返回是否开启、分享类型（PUBLIC/ORG）以及分享链接。`,
		Example: `  dws aitable dashboard share get --base-id BASE_ID --dashboard-id DASHBOARD_ID
  # 查询 dashboardId: dws aitable base get --base-id <baseId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "dashboard-id"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			return callAitableToolContext(cmd.Context(), "get_dashboard_share", map[string]any{
				"baseId":      baseID,
				"dashboardId": mustGetFlag(cmd, "dashboard-id"),
			})
		},
	}
	DeclareLeafMetadata(dashboardShareGetCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "dashboard_share_get",
				CanonicalPath:  "aitable.dashboard_share_get",
				CLIPath:        "aitable dashboard share get",
				PrimaryCLIPath: "aitable dashboard share get",
			},
			Description: "查询仪表盘分享配置（可能 404，按可重试处理）。",
			Interface:   aitableMCPInterface("get_dashboard_share"),
			Selection: contract.SelectionSpec{
				AgentSummary: "查询仪表盘分享配置（可能 404，按可重试处理）。",
				UseWhen:      []string{"查看仪表盘分享状态时"},
				AvoidWhen:    []string{"更新用 share update；不要把偶发 404 当参数错误"},
				Examples:     []string{"dws aitable dashboard share get --base-id <BASE_ID> --dashboard-id <DASHBOARD_ID>"},
			},
		},
	})

	dashboardShareUpdateCmd := &cobra.Command{
		Use:   "update",
		Short: "更新仪表盘分享配置",
		Long: `开启/关闭 dashboard 分享并可设置分享类型。
--enabled=true 表示开启分享，--enabled=false 表示关闭分享；
--share-type 仅在开启时生效，可选 PUBLIC 或 ORG。`,
		Example: `  dws aitable dashboard share update --base-id BASE_ID --dashboard-id DASHBOARD_ID --enabled true --share-type PUBLIC
  dws aitable dashboard share update --base-id BASE_ID --dashboard-id DASHBOARD_ID --enabled false`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "dashboard-id", "enabled"); err != nil {
				return err
			}
			enabled, err := parseBoolFlag(cmd, "enabled")
			if err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":      baseID,
				"dashboardId": mustGetFlag(cmd, "dashboard-id"),
				"enabled":     enabled,
			}
			if v, _ := cmd.Flags().GetString("share-type"); v != "" {
				toolArgs["shareType"] = v
			}
			if cmd.Flags().Changed("allow-back-to-doc") {
				if v, err := cmd.Flags().GetBool("allow-back-to-doc"); err == nil {
					toolArgs["allowBackToDoc"] = v
				}
			}
			return callAitableToolContext(cmd.Context(), "update_dashboard_share", toolArgs)
		},
	}
	DeclareLeafMetadata(dashboardShareUpdateCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "dashboard_share_update",
				CanonicalPath:  "aitable.dashboard_share_update",
				CLIPath:        "aitable dashboard share update",
				PrimaryCLIPath: "aitable dashboard share update",
			},
			Description: "更新仪表盘分享配置。",
			Interface:   aitableMCPInterface("update_dashboard_share"),
			Selection: contract.SelectionSpec{
				AgentSummary: "更新仪表盘分享配置。",
				UseWhen:      []string{"开启或调整仪表盘组织内分享时"},
				AvoidWhen:    []string{"查询用 share get"},
				Examples:     []string{"dws aitable dashboard share update --base-id <BASE_ID> --dashboard-id <DASHBOARD_ID> --share-type ORG"},
			},
		},
	})

	// ── chart: 图表管理 ──────────────────────────────────────────

	chartCmd := newGroupCommand(&cobra.Command{Use: "chart", Short: "图表管理", RunE: groupRunE})

	chartWidgetsExampleCmd := &cobra.Command{
		Use:   "widgets-example",
		Short: "获取图表配置示例",
		Long: `返回所有图表类型的 widget config 示例（JSONC 格式，含注释说明每个字段的含义和约束）。
可作为 chart create / chart update 的 --config 参数结构参考，根据目标图表类型选取对应示例。`,
		Example: `  dws aitable chart widgets-example`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return callAitableToolContext(cmd.Context(), "get_dashboard_widgets_example", map[string]any{})
		},
	}
	DeclareLeafMetadata(chartWidgetsExampleCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "chart_widgets_example",
				CanonicalPath:  "aitable.chart_widgets_example",
				CLIPath:        "aitable chart widgets-example",
				PrimaryCLIPath: "aitable chart widgets-example",
			},
			Description: "查看图表 widgets 配置模板。",
			Interface:   aitableMCPInterface("get_dashboard_widgets_example"),
			Selection: contract.SelectionSpec{
				AgentSummary: "查看图表 widgets 配置模板。",
				UseWhen:      []string{"创建/更新图表前需要 widgets JSON 样例时"},
				AvoidWhen:    []string{"仪表盘配置样例用 dashboard config-example"},
				Examples:     []string{"dws aitable chart widgets-example"},
			},
		},
	})

	chartGetCmd := &cobra.Command{
		Use:   "get",
		Short: "获取图表信息",
		Long: `获取指定 chart 的详细信息。
返回所属 dashboardId、chartName、chartType、widget.config 以及布局项。
返回的 config 中 sheet 为该图表引用的数据表 tableId，view 为视图 viewId。`,
		Example: `  dws aitable chart get --base-id BASE_ID --dashboard-id DASHBOARD_ID --chart-id CHART_ID
  # 查询 chartId: dws aitable dashboard get --base-id <baseId> --dashboard-id <dashboardId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "dashboard-id", "chart-id"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			return callAitableToolContext(cmd.Context(), "get_chart", map[string]any{
				"baseId":      baseID,
				"dashboardId": mustGetFlag(cmd, "dashboard-id"),
				"chartId":     mustGetFlag(cmd, "chart-id"),
			})
		},
	}
	DeclareLeafMetadata(chartGetCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "chart_get",
				CanonicalPath:  "aitable.chart_get",
				CLIPath:        "aitable chart get",
				PrimaryCLIPath: "aitable chart get",
			},
			Description: "获取图表详情。",
			Interface:   aitableMCPInterface("get_chart"),
			Selection: contract.SelectionSpec{
				AgentSummary: "获取图表详情。",
				UseWhen:      []string{"已知 dashboardId/chartId，需要看图表配置时"},
				AvoidWhen:    []string{"列表可从 dashboard get 的 charts[] 取；更新用 chart update"},
				Examples:     []string{"dws aitable chart get --base-id <BASE_ID> --dashboard-id <DASHBOARD_ID> --chart-id <CHART_ID>"},
			},
		},
	})

	chartCreateCmd := &cobra.Command{
		Use:   "create",
		Short: "创建图表",
		Long: `在指定 dashboard 下创建 chart。
调用前建议先调用 chart widgets-example 了解 --config 入参结构和要求。
可选 --component-contract-version 仅使用当前服务返回的真实版本；DWS 会先读取所选类型契约确认支持，再提交顶层版本参数。省略保持旧行为，显式绑定失败不自动降级。
--layout 为必填参数，指定图表在 dashboard 中的位置和大小。写布局前必须先读取目标 Dashboard 的 meta.schemaVersion 和 schemaVersionTypeVerified。

布局说明：
  x/y 表示横纵坐标，w/h 表示宽度/高度，单位是列数或行数。
  DWS 会在写入前自动调用 get_dashboard。已确认应用模式时传 --is-app-mode=true，强制使用 48 列；否则 schemaVersionTypeVerified=true 且 schemaVersion 是 JSON number 2 时为 48 列，其他已验证值为 12 列。类型证据缺失时命令停止，不执行 create_chart。
  parentId 省略、为空或 root-responsive-layout 时属于根布局；非根 parentId 属于组合容器或 Tab 的独立坐标系，不能套用全局 12/48 列，DWS 会停止创建。
  根据分析目标、图表类型已核实尺寸、内容和视口选择布局，允许大小卡混排和纵向叠放，不强制同行等高或每行铺满。默认尺寸不是固定占比，最小尺寸不保证页面可读。
  保留用户已声明的布局，不默认追加 arrange。前端默认纵向压缩可能使卡片上移；创建后按原 chartId 独立回读 config/layout，并在固定视口验收实际位置、标题、数值和图例。
  schemaVersion 与 isAppMode 均为只读字段，不能写入或透传到 Dashboard config。`,
		Example: `  # CONFIG_JSON 从 +chart-widgets-example 中取目标类型的完整模板，保留 name/大写 chartType/真实 sheet
  dws aitable chart create --base-id BASE_ID --dashboard-id DASHBOARD_ID \
    --config "$CONFIG_JSON" \
    --layout '{"x":0,"y":0,"w":6,"h":4}'
  # 先获取配置示例: dws aitable +chart-widgets-example`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "dashboard-id", "config", "layout"); err != nil {
				return err
			}
			config, err := parseAitableJSONObjectFlag("config", mustGetFlag(cmd, "config"), true)
			if err != nil {
				return err
			}
			if err := validateAitablePersistentMetadata("config", config); err != nil {
				return err
			}
			layout, err := parseAitableJSONObjectFlag("layout", mustGetFlag(cmd, "layout"), true)
			if err != nil {
				return err
			}
			if err := validateAitablePersistentMetadata("layout", layout); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			isAppMode, _ := cmd.Flags().GetBool("is-app-mode")
			dashboardID := mustGetFlag(cmd, "dashboard-id")
			params := map[string]any{
				"baseId":      baseID,
				"dashboardId": dashboardID,
				"config":      config,
				"layout":      layout,
			}
			if err := prepareAitableComponentContract(cmd, params); err != nil {
				return err
			}
			if err := validateAitableChartLayout(cmd.Context(), baseID, dashboardID, layout, isAppMode); err != nil {
				return err
			}
			params["isAppMode"] = isAppMode
			return callAitableChartWriteWithContract(cmd.Context(), "create_chart", params)
		},
	}
	DeclareLeafMetadata(chartCreateCmd, LeafSpec{
		Safety: aitableSafetyCreate(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "chart_create",
				CanonicalPath:  "aitable.chart_create",
				CLIPath:        "aitable chart create",
				PrimaryCLIPath: "aitable chart create",
			},
			Description: "创建图表。",
			Parameters:  []contract.ParamDecl{{Name: "component-contract-version", Property: "componentContractVersion", InterfaceType: "string"}},
			Interface: aitableCompositeInterface(
				"Reviewed read-before-write flow: an explicit component version first checks get_dashboard_widget_templates; get_dashboard verifies the target and root grid before create_chart."),
			Selection: contract.SelectionSpec{
				AgentSummary: "创建图表。",
				UseWhen:      []string{"在仪表盘下新建图表时；先参考 widgets-example"},
				AvoidWhen:    []string{"电子表格浮动图用 sheet chart；更新用 chart update"},
				Examples:     []string{`dws aitable chart create --base-id BASE_ID --dashboard-id DASHBOARD_ID --config '{"name":"状态分布","chartType":"PIE","sheet":"TABLE_ID","measureType":"field","measure":[{"value":"COUNT_FIELD_ID","externalValue":[{"type":"formula","value":"count"}]}],"dimension":[{"value":"DIMENSION_FIELD_ID","externalValue":[]}]}' --layout '{"x":0,"y":0,"w":12,"h":4}'`},
			},
		},
	})

	chartUpdateCmd := &cobra.Command{
		Use:   "update",
		Short: "更新图表",
		Long: `更新指定 chart 的完整配置，并可选更新布局。
--config 为必填参数，按完整替换语义处理：先用 chart get 取完整 config，把目标变更应用到完整副本后提交。
空对象 {} 会被拒绝；除当前 Widget Schema 明确免除外，必须保留 name、大写 chartType 和真实 sheet。
--layout 可选；只更新 config 时必须完全省略 layout，由服务端保留旧位置。传 layout 时 DWS 会先读取 Dashboard 并按与 create 相同的规则强制校验；已确认应用模式时传 --is-app-mode=true。
可选 --component-contract-version 先只读确认所选类型和版本支持，再提交顶层版本参数；省略保持旧行为，显式绑定失败不自动降级。
缺少配置结构时每个任务只读一次 +chart-widgets-example，不使用历史字段名、小写类型或其他旧结构。`,
		Example: `  dws aitable chart update --base-id BASE_ID --dashboard-id DASHBOARD_ID --chart-id CHART_ID \
    --config "$CONFIG_JSON"
  # 更新布局也必须带完整 --config：
  dws aitable chart update --base-id BASE_ID --dashboard-id DASHBOARD_ID --chart-id CHART_ID \
    --config "$CONFIG_JSON" --layout '{"x":0,"y":4,"w":12,"h":4}'
  # 查询 chartId: dws aitable dashboard get --base-id <baseId> --dashboard-id <dashboardId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "dashboard-id", "chart-id", "config"); err != nil {
				return err
			}
			config, err := parseAitableJSONObjectFlag("config", mustGetFlag(cmd, "config"), true)
			if err != nil {
				return err
			}
			if err := validateAitablePersistentMetadata("config", config); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":      baseID,
				"dashboardId": mustGetFlag(cmd, "dashboard-id"),
				"chartId":     mustGetFlag(cmd, "chart-id"),
				"config":      config,
			}
			if err := prepareAitableComponentContract(cmd, toolArgs); err != nil {
				return err
			}
			if v, _ := cmd.Flags().GetString("layout"); v != "" {
				layout, err := parseAitableJSONObjectFlag("layout", v, true)
				if err != nil {
					return err
				}
				if err := validateAitablePersistentMetadata("layout", layout); err != nil {
					return err
				}
				isAppMode, _ := cmd.Flags().GetBool("is-app-mode")
				if err := validateAitableChartLayout(
					cmd.Context(), baseID, mustGetFlag(cmd, "dashboard-id"), layout, isAppMode); err != nil {
					return err
				}
				toolArgs["layout"] = layout
				toolArgs["isAppMode"] = isAppMode
			}
			return callAitableChartWriteWithContract(cmd.Context(), "update_chart", toolArgs)
		},
	}
	DeclareLeafMetadata(chartUpdateCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "chart_update",
				CanonicalPath:  "aitable.chart_update",
				CLIPath:        "aitable chart update",
				PrimaryCLIPath: "aitable chart update",
			},
			Description: "更新图表。",
			Interface: aitableCompositeInterface(
				"Reviewed conditional read-before-write flow: explicit component versions check get_dashboard_widget_templates; layout updates also check get_dashboard; legacy config-only updates call update_chart directly."),
			Selection: contract.SelectionSpec{
				AgentSummary: "更新图表。",
				UseWhen:      []string{"调整已有图表 widgets/配置时"},
				AvoidWhen:    []string{"新建用 create；删除用 delete"},
				Examples: []string{
					`dws aitable chart update --base-id BASE_ID --dashboard-id DASHBOARD_ID --chart-id CHART_ID --config '{"name":"状态分布","chartType":"PIE","sheet":"TABLE_ID","measureType":"field","measure":[{"value":"COUNT_FIELD_ID","externalValue":[{"type":"formula","value":"count"}]}],"dimension":[{"value":"DIMENSION_FIELD_ID","externalValue":[]}]}'`,
					`dws aitable chart update --base-id BASE_ID --dashboard-id DASHBOARD_ID --chart-id CHART_ID --config '{"name":"状态分布","chartType":"PIE","sheet":"TABLE_ID","measureType":"field","measure":[{"value":"COUNT_FIELD_ID","externalValue":[{"type":"formula","value":"count"}]}],"dimension":[{"value":"DIMENSION_FIELD_ID","externalValue":[]}]}' --layout '{"x":0,"y":4,"w":12,"h":4}'`,
				},
			},
			Parameters: []contract.ParamDecl{
				{Name: "config", Required: boolPtr(true), InterfaceType: "object"},
				{Name: "component-contract-version", Property: "componentContractVersion", InterfaceType: "string"},
			},
		},
	})

	chartDeleteCmd := &cobra.Command{
		Use:   "delete",
		Short: "删除图表",
		Long:  `删除指定 chart，并同步删除其在 dashboard 中对应的布局项。删除操作不可逆。`,
		Example: `  dws aitable chart delete --base-id BASE_ID --dashboard-id DASHBOARD_ID --chart-id CHART_ID --yes
  # 查询 chartId: dws aitable dashboard get --base-id <baseId> --dashboard-id <dashboardId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "dashboard-id", "chart-id"); err != nil {
				return err
			}
			chartID := mustGetFlag(cmd, "chart-id")
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":      baseID,
				"dashboardId": mustGetFlag(cmd, "dashboard-id"),
				"chartId":     chartID,
				"confirm":     true,
			}
			ctx := audit.WithLocalReason(cmd.Context(), mustGetFlag(cmd, "reason"))
			return callAitableToolContext(ctx, "delete_chart", toolArgs)
		},
	}
	DeclareLeafMetadata(chartDeleteCmd, LeafSpec{
		Safety: aitableSafetyDestructive(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "chart_delete",
				CanonicalPath:  "aitable.chart_delete",
				CLIPath:        "aitable chart delete",
				PrimaryCLIPath: "aitable chart delete",
			},
			Description: "删除图表（需确认）。",
			Interface:   aitableMCPInterface("delete_chart"),
			Selection: contract.SelectionSpec{
				AgentSummary: "删除图表（需确认）。",
				UseWhen:      []string{"用户明确要求删除仪表盘中的图表时"},
				AvoidWhen:    []string{"删整个仪表盘用 dashboard delete"},
				Examples:     []string{"dws aitable chart delete --base-id <BASE_ID> --dashboard-id <DASHBOARD_ID> --chart-id <CHART_ID>"},
			},
		},
	})

	// ── chart share: 图表分享管理 ────────────────────────────────

	chartShareCmd := newGroupCommand(&cobra.Command{Use: "share", Short: "图表分享管理", RunE: groupRunE})

	chartShareGetCmd := &cobra.Command{
		Use:   "get",
		Short: "获取图表分享配置",
		Long:  `查询指定 chart 的分享配置，返回是否开启、分享类型（PUBLIC/ORG）以及分享链接。`,
		Example: `  dws aitable chart share get --base-id BASE_ID --dashboard-id DASHBOARD_ID --chart-id CHART_ID
  # 查询 chartId: dws aitable dashboard get --base-id <baseId> --dashboard-id <dashboardId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "dashboard-id", "chart-id"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			return callAitableToolContext(cmd.Context(), "get_chart_share", map[string]any{
				"baseId":      baseID,
				"dashboardId": mustGetFlag(cmd, "dashboard-id"),
				"chartId":     mustGetFlag(cmd, "chart-id"),
			})
		},
	}
	DeclareLeafMetadata(chartShareGetCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "chart_share_get",
				CanonicalPath:  "aitable.chart_share_get",
				CLIPath:        "aitable chart share get",
				PrimaryCLIPath: "aitable chart share get",
			},
			Description: "获取图表分享配置（稳定返回 enabled）。",
			Interface:   aitableMCPInterface("get_chart_share"),
			Selection: contract.SelectionSpec{
				AgentSummary: "获取图表分享配置（稳定返回 enabled）。",
				UseWhen:      []string{"查看图表分享开关时"},
				AvoidWhen:    []string{"仪表盘分享用 dashboard share get"},
				Examples:     []string{"dws aitable chart share get --base-id <BASE_ID> --dashboard-id <DASHBOARD_ID> --chart-id <CHART_ID>"},
			},
		},
	})

	chartShareUpdateCmd := &cobra.Command{
		Use:   "update",
		Short: "更新图表分享配置",
		Long: `开启/关闭 chart 分享并可设置分享类型。
--enabled=true 表示开启分享，--enabled=false 表示关闭分享；
--share-type 仅在开启时生效，可选 PUBLIC 或 ORG。`,
		Example: `  dws aitable chart share update --base-id BASE_ID --dashboard-id DASHBOARD_ID --chart-id CHART_ID --enabled true --share-type ORG
  dws aitable chart share update --base-id BASE_ID --dashboard-id DASHBOARD_ID --chart-id CHART_ID --enabled false`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "dashboard-id", "chart-id", "enabled"); err != nil {
				return err
			}
			enabled, err := parseBoolFlag(cmd, "enabled")
			if err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":      baseID,
				"dashboardId": mustGetFlag(cmd, "dashboard-id"),
				"chartId":     mustGetFlag(cmd, "chart-id"),
				"enabled":     enabled,
			}
			if v, _ := cmd.Flags().GetString("share-type"); v != "" {
				toolArgs["shareType"] = v
			}
			if cmd.Flags().Changed("allow-back-to-doc") {
				if v, err := cmd.Flags().GetBool("allow-back-to-doc"); err == nil {
					toolArgs["allowBackToDoc"] = v
				}
			}
			return callAitableToolContext(cmd.Context(), "update_chart_share", toolArgs)
		},
	}
	DeclareLeafMetadata(chartShareUpdateCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "chart_share_update",
				CanonicalPath:  "aitable.chart_share_update",
				CLIPath:        "aitable chart share update",
				PrimaryCLIPath: "aitable chart share update",
			},
			Description: "更新图表分享配置。",
			Interface:   aitableMCPInterface("update_chart_share"),
			Selection: contract.SelectionSpec{
				AgentSummary: "更新图表分享配置。",
				UseWhen:      []string{"开启或关闭图表分享时"},
				AvoidWhen:    []string{"查询用 share get"},
				Examples:     []string{"dws aitable chart share update --base-id <BASE_ID> --dashboard-id <DASHBOARD_ID> --chart-id <CHART_ID> --share-type ORG"},
			},
		},
	})

	// ── export / import: 数据导入导出 ────────────────────────────

	exportCmd := newGroupCommand(&cobra.Command{Use: "export", Short: "数据导出", RunE: groupRunE})

	exportDataCmd := &cobra.Command{
		Use:   "data",
		Short: "导出数据",
		Long: `导出 AI 表格数据的统一入口。
不传 --task-id 时，根据 --scope / --export-format 创建新的导出任务，并同步等待结果；
若在等待窗口内完成，则直接返回 downloadUrl 和 fileName。
传入 --task-id 时，继续等待该任务，不会重新创建。

scope 可选值：all（整个 Base）、table（指定数据表）、view（指定视图）。
export-format 可选值：excel、attachment、excel_and_attachment、excel_with_inline_images。`,
		Example: `  dws aitable export data --base-id BASE_ID --scope all --export-format excel --format json
  dws aitable export data --base-id BASE_ID --scope table --table-id TABLE_ID --export-format excel --format json
  dws aitable export data --base-id BASE_ID --scope view --table-id TABLE_ID --view-id VIEW_ID --export-format excel --format json
  dws aitable export data --base-id BASE_ID --task-id TASK_ID --format json
  # 查询 baseId: dws aitable base list`,
		RunE: func(cmd *cobra.Command, args []string) error {
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId": baseID,
			}
			taskID, _ := cmd.Flags().GetString("task-id")
			taskID = strings.TrimSpace(taskID)
			exportFormat := resolveAitableExportFormat(cmd)
			if taskID != "" {
				if exportFormat != "" || cmd.Flags().Changed("scope") || cmd.Flags().Changed("table-id") || cmd.Flags().Changed("view-id") {
					return fmt.Errorf("--task-id is mutually exclusive with --scope, --export-format, --table-id, and --view-id")
				}
				toolArgs["taskId"] = taskID
			} else {
				if err := validateRequiredFlags(cmd, "scope"); err != nil {
					return err
				}
				if exportFormat == "" {
					return fmt.Errorf("missing required flag(s): --export-format")
				}
				scope := strings.ToLower(strings.TrimSpace(mustGetFlag(cmd, "scope")))
				switch scope {
				case "all":
					if cmd.Flags().Changed("table-id") || cmd.Flags().Changed("view-id") {
						return fmt.Errorf("--scope=all does not accept --table-id or --view-id")
					}
				case "table":
					if err := validateRequiredFlags(cmd, "table-id"); err != nil {
						return err
					}
					if cmd.Flags().Changed("view-id") {
						return fmt.Errorf("--scope=table does not accept --view-id")
					}
				case "view":
					if err := validateRequiredFlags(cmd, "table-id", "view-id"); err != nil {
						return err
					}
				default:
					return fmt.Errorf("--scope must be one of all, table, or view, got %q", scope)
				}
				exportFormat = strings.ToLower(strings.TrimSpace(exportFormat))
				switch exportFormat {
				case "excel", "attachment", "excel_and_attachment", "excel_with_inline_images":
				default:
					return fmt.Errorf("--export-format must be one of excel, attachment, excel_and_attachment, or excel_with_inline_images, got %q", exportFormat)
				}
				toolArgs["scope"] = scope
				toolArgs["format"] = exportFormat
				if v, _ := cmd.Flags().GetString("table-id"); v != "" {
					toolArgs["tableId"] = v
				}
				if v, _ := cmd.Flags().GetString("view-id"); v != "" {
					toolArgs["viewId"] = v
				}
			}
			explicitTimeoutMS := false
			if v, _ := cmd.Flags().GetInt("timeout-ms"); v > 0 {
				toolArgs["timeoutMs"] = v
				explicitTimeoutMS = true
			}
			return RunAitableExportData(cmd, cmd.Context(), toolArgs, explicitTimeoutMS)
		},
	}
	DeclareLeafMetadata(exportDataCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "export_data",
				CanonicalPath:  "aitable.export_data",
				CLIPath:        "aitable export data",
				PrimaryCLIPath: "aitable export data",
			},
			Description: "导出数据（异步：可能返回 taskId 需继续轮询）。",
			Interface:   aitableMCPInterface("export_data"),
			Selection: contract.SelectionSpec{
				AgentSummary: "导出数据（异步：可能返回 taskId 需继续轮询）。",
				UseWhen:      []string{"需要导出 Base/表/视图数据为文件时；scope=table 需 table-id，scope=view 需 table+view"},
				AvoidWhen:    []string{"导入用 import；电子表格导出用 sheet export"},
				Examples:     []string{"dws aitable export data --base-id <BASE_ID> --scope table --table-id <TABLE_ID> --export-format excel"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "export-format", Property: "format"},
			},
		},
	})

	importCmd := newGroupCommand(&cobra.Command{Use: "import", Short: "数据导入", RunE: groupRunE})

	// ── advperm: 高级权限 / 自定义角色 ────────────────────────────

	advpermCmd := newGroupCommand(&cobra.Command{Use: "advperm", Short: "高级权限管理（开关 / 角色查看与删除）", RunE: groupRunE})

	advpermEnableCmd := &cobra.Command{
		Use:   "enable",
		Short: "开启高级权限总开关",
		Long: `开启指定 Base 的高级权限总开关。
开启后，advperm role-list / role-get 等角色配置才会真正生效。`,
		Example: `  dws aitable advperm enable --base-id BASE_ID
  # 查询 baseId: dws aitable base list`,
		RunE: func(cmd *cobra.Command, args []string) error {
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			return callAitableHelperToolContext(cmd.Context(), "set_advanced_permission", map[string]any{
				"baseId":  baseID,
				"enabled": true,
			})
		},
	}
	DeclareLeafMetadata(advpermEnableCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "advperm_enable",
				CanonicalPath:  "aitable.advperm_enable",
				CLIPath:        "aitable advperm enable",
				PrimaryCLIPath: "aitable advperm enable",
			},
			Description: "开启 Base 高级权限总开关。",
			Interface:   aitableHelperMCPInterface("set_advanced_permission"),
			Selection: contract.SelectionSpec{
				AgentSummary: "开启 Base 高级权限总开关。",
				UseWhen:      []string{"需要让自定义角色规则生效时先开启总开关"},
				AvoidWhen:    []string{"关闭总开关用 advperm disable（高危）；角色 CRUD 用 role-*"},
				Examples:     []string{"dws aitable advperm enable --base-id <BASE_ID>"},
			},
		},
	})

	advpermDisableCmd := &cobra.Command{
		Use:   "disable",
		Short: "关闭高级权限总开关（高危）",
		Long: `关闭指定 Base 的高级权限总开关。
关闭后，所有自定义角色配置都不再生效，全员回退到默认权限。
此操作影响范围较大，请确认后再操作（需 --yes 确认）。
要求：调用者必须是该 AI 表格的管理员/Owner，否则返回 401 AUTH_ERROR，
message: "the current user must be a manager (administrator) of this base to manage roles or advanced permission"。`,
		Example: `  dws aitable advperm disable --base-id BASE_ID --yes`,
		RunE: func(cmd *cobra.Command, args []string) error {
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			// 先确认 baseID 合法再进入二次确认提示，避免对无效请求弹无意义的确认。
			return callAitableHelperToolContext(cmd.Context(), "set_advanced_permission", map[string]any{
				"baseId":  baseID,
				"enabled": false,
			})
		},
	}
	DeclareLeafMetadata(advpermDisableCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "high",
			Confirmation: "user_required", Idempotency: "unknown",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "advperm_disable",
				CanonicalPath:  "aitable.advperm_disable",
				CLIPath:        "aitable advperm disable",
				PrimaryCLIPath: "aitable advperm disable",
			},
			Description: "关闭高级权限总开关（高危，需确认；全员回退默认权限）。",
			Interface:   aitableHelperMCPInterface("set_advanced_permission"),
			Selection: contract.SelectionSpec{
				AgentSummary: "关闭高级权限总开关（高危，需确认；全员回退默认权限）。",
				UseWhen:      []string{"用户明确要求关闭高级权限使自定义角色失效时"},
				AvoidWhen:    []string{"开启用 enable；删单个角色用 role-delete"},
				Examples:     []string{"dws aitable advperm disable --base-id <BASE_ID>"},
			},
		},
	})

	advpermRoleListCmd := &cobra.Command{
		Use:   "role-list",
		Short: "列出 Base 下所有角色",
		Long: `列出指定 Base 下的全部角色，返回 enabled 标志、defaultRole 与 roles 列表。
roles 同时包含自定义角色和系统角色，用 system (boolean) 字段区分（旧版本里叫 isSystem，服务端已统一为 system）。
subRoles[].display.* 提供人类可读标签（authLevelLabel / targetTypeLabel / permissionScopeNote 等）。
roles[].members 返回角色成员配置；仍需独立身份真实访问测试才能证明权限实际生效。
非管理员也可调用此命令读取角色配置。`,
		Example: `  dws aitable advperm role-list --base-id BASE_ID
  # 查询 baseId: dws aitable base list`,
		RunE: func(cmd *cobra.Command, args []string) error {
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			return callAitableHelperToolContext(cmd.Context(), "list_roles", map[string]any{
				"baseId": baseID,
			})
		},
	}
	DeclareLeafMetadata(advpermRoleListCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "advperm_role_list",
				CanonicalPath:  "aitable.advperm_role_list",
				CLIPath:        "aitable advperm role-list",
				PrimaryCLIPath: "aitable advperm role-list",
			},
			Description: "列出 Base 下全部角色（含系统角色与自定义）。",
			Interface:   aitableHelperMCPInterface("list_roles"),
			Selection: contract.SelectionSpec{
				AgentSummary: "列出 Base 下全部角色（含系统角色与自定义）。",
				UseWhen:      []string{"需要枚举角色并区分 custom vs system_ 时"},
				AvoidWhen:    []string{"单角色详情用 role-get"},
				Examples:     []string{"dws aitable advperm role-list --base-id <BASE_ID>"},
			},
		},
	})

	advpermRoleGetCmd := &cobra.Command{
		Use:   "role-get",
		Short: "获取单个角色完整配置",
		Long:  `获取指定 Base 下单个角色的完整配置，含 subRoles 与字段/行级权限。`,
		Example: `  dws aitable advperm role-get --base-id BASE_ID --role-id ROLE_ID
  # 查询 roleId: dws aitable advperm role-list --base-id <baseId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "role-id"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			return callAitableHelperToolContext(cmd.Context(), "get_role", map[string]any{
				"baseId": baseID,
				"roleId": mustGetFlag(cmd, "role-id"),
			})
		},
	}
	DeclareLeafMetadata(advpermRoleGetCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "advperm_role_get",
				CanonicalPath:  "aitable.advperm_role_get",
				CLIPath:        "aitable advperm role-get",
				PrimaryCLIPath: "aitable advperm role-get",
			},
			Description: "获取单角色完整配置（含 subRoles）。",
			Interface:   aitableHelperMCPInterface("get_role"),
			Selection: contract.SelectionSpec{
				AgentSummary: "获取单角色完整配置（含 subRoles）。",
				UseWhen:      []string{"已知 roleId，需要看字段/行级规则时"},
				AvoidWhen:    []string{"列表用 role-list；更新用 role-update"},
				Examples:     []string{"dws aitable advperm role-get --base-id <BASE_ID> --role-id <ROLE_ID>"},
			},
		},
	})

	advpermRoleCreateCmd := &cobra.Command{
		Use:   "role-create",
		Short: "创建自定义角色",
		Long: `在指定 Base 下创建一个自定义角色（系统角色禁止通过本命令创建）。
必填 --base-id 与 --name；可选 --role-type / --flow-type / --sub-roles。
--sub-roles 为 JSON 数组，每项 {targetId, targetType, authLevel, appId?, config?}。
  - targetType: sheet / dashboard / app
  - authLevel: manage / edit-own / edit-custom-field / edit-field-range / read / none
返回新建角色的完整配置（同 role-get 出参）。
要求：调用者必须是该 AI 表格的管理员/Owner；Base 须已开启高级权限。`,
		Example: `  dws aitable advperm role-create --base-id BASE_ID --name "市场可读" --sub-roles '[{"targetId":"<sheetId>","targetType":"sheet","authLevel":"read"}]'
  dws aitable advperm role-create --base-id BASE_ID --name "纯角色无权限"   # 后续可通过 role-update 增量补 subRoles`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "name"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId": baseID,
				"name":   mustGetFlag(cmd, "name"),
			}
			if v, _ := cmd.Flags().GetString("role-type"); v != "" {
				toolArgs["roleType"] = v
			}
			if v, _ := cmd.Flags().GetString("flow-type"); v != "" {
				toolArgs["flowType"] = v
			}
			if v, _ := cmd.Flags().GetString("sub-roles"); v != "" {
				var subRoles any
				if err := json.Unmarshal([]byte(v), &subRoles); err != nil {
					return fmt.Errorf("--sub-roles 解析失败: %v\n  hint: 需要 JSON 数组，每项 {targetId, targetType, authLevel, appId?, config?}", err)
				}
				if _, ok := subRoles.([]any); !ok {
					return fmt.Errorf("--sub-roles 必须是 JSON 数组，got %T", subRoles)
				}
				toolArgs["subRoles"] = subRoles
			}
			return callAitableHelperToolContext(cmd.Context(), "create_role", toolArgs)
		},
	}
	DeclareLeafMetadata(advpermRoleCreateCmd, LeafSpec{
		Safety: aitableSafetyCreate(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "advperm_role_create",
				CanonicalPath:  "aitable.advperm_role_create",
				CLIPath:        "aitable advperm role-create",
				PrimaryCLIPath: "aitable advperm role-create",
			},
			Description: "创建自定义角色（可选同时指定 sub-roles）。",
			Interface:   aitableHelperMCPInterface("create_role"),
			Selection: contract.SelectionSpec{
				AgentSummary: "创建自定义角色（可选同时指定 sub-roles）。",
				UseWhen:      []string{"需要新增自定义权限角色时"},
				AvoidWhen:    []string{"系统角色不可当自定义创建；删除用 role-delete；成员绑定需 Web"},
				Examples:     []string{"dws aitable advperm role-create --base-id <BASE_ID> --name \"市场可读\""},
			},
		},
	})

	advpermRoleUpdateCmd := &cobra.Command{
		Use:   "role-update",
		Short: "增量更新自定义角色配置（patch 语义）",
		Long: `按 PATCH 语义增量更新指定自定义角色。系统角色禁止更新。
必填 --base-id 与 --role-id；可选 --name / --role-type / --flow-type / --sub-roles。
未传的字段保持不变；传 --sub-roles 时服务端按 (targetId, targetType) 合并到现有
subRoles，入参中的 sub 整体替换该 sub，入参未提及的 sub 保留不变（不需要先调
role-get 自行 merge）。
要求：调用者必须是该 AI 表格的管理员/Owner；Base 须已开启高级权限。`,
		Example: `  dws aitable advperm role-update --base-id BASE_ID --role-id ROLE_ID --name "新名字"
  dws aitable advperm role-update --base-id BASE_ID --role-id ROLE_ID --sub-roles '[{"targetId":"<sheetId>","targetType":"sheet","authLevel":"edit-own"}]'
  # 查询 roleId: dws aitable advperm role-list --base-id <baseId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "role-id"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId": baseID,
				"roleId": mustGetFlag(cmd, "role-id"),
			}
			if v, _ := cmd.Flags().GetString("name"); v != "" {
				toolArgs["name"] = v
			}
			if v, _ := cmd.Flags().GetString("role-type"); v != "" {
				toolArgs["roleType"] = v
			}
			if v, _ := cmd.Flags().GetString("flow-type"); v != "" {
				toolArgs["flowType"] = v
			}
			if v, _ := cmd.Flags().GetString("sub-roles"); v != "" {
				var subRoles any
				if err := json.Unmarshal([]byte(v), &subRoles); err != nil {
					return fmt.Errorf("--sub-roles 解析失败: %v\n  hint: 需要 JSON 数组，每项 {targetId, targetType, authLevel, appId?, config?}", err)
				}
				if _, ok := subRoles.([]any); !ok {
					return fmt.Errorf("--sub-roles 必须是 JSON 数组，got %T", subRoles)
				}
				toolArgs["subRoles"] = subRoles
			}
			return callAitableHelperToolContext(cmd.Context(), "patch_role", toolArgs)
		},
	}
	DeclareLeafMetadata(advpermRoleUpdateCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "advperm_role_update",
				CanonicalPath:  "aitable.advperm_role_update",
				CLIPath:        "aitable advperm role-update",
				PrimaryCLIPath: "aitable advperm role-update",
			},
			Description: "增量更新自定义角色（PATCH）。",
			Interface:   aitableHelperMCPInterface("patch_role"),
			Selection: contract.SelectionSpec{
				AgentSummary: "增量更新自定义角色（PATCH）。",
				UseWhen:      []string{"需要改角色名或合并 sub-roles 时"},
				AvoidWhen:    []string{"创建用 role-create；删除用 role-delete"},
				Examples:     []string{"dws aitable advperm role-update --base-id <BASE_ID> --role-id <ROLE_ID> --name \"新角色名\""},
			},
		},
	})

	advpermRoleDeleteCmd := &cobra.Command{
		Use:   "role-delete",
		Short: "删除自定义角色（不可逆）",
		Long: `删除 Base 下指定的自定义角色（system=true 的系统角色禁删，服务端返回 600 / "Illegal argument"）。
删除操作不可逆，请先通过 advperm role-list 确认目标 roleId（必须是数字 long 字符串，传 owner / manager 等字符串 meta-id 会被服务端拒为 INVALID_PARAMS）。
要求：
  - 该 Base 已开启高级权限，否则返回 ADVANCED_PERMISSION_DISABLED / USER_ERROR；
  - 调用者必须是该 AI 表格的管理员/Owner，否则返回 401 AUTH_ERROR，
    message: "the current user must be a manager (administrator) of this base to manage roles or advanced permission"。`,
		Example: `  dws aitable advperm role-delete --base-id BASE_ID --role-id ROLE_ID --yes
  # 查询 roleId: dws aitable advperm role-list --base-id <baseId>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "role-id"); err != nil {
				return err
			}
			// 先校验所有必填 flag（含 base-id），再进入二次确认提示，避免对无效请求弹无意义的确认。
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			roleID := mustGetFlag(cmd, "role-id")
			return callAitableHelperToolContext(cmd.Context(), "delete_role", map[string]any{
				"baseId": baseID,
				"roleId": roleID,
			})
		},
	}
	DeclareLeafMetadata(advpermRoleDeleteCmd, LeafSpec{
		Safety: aitableSafetyDestructive(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "advperm_role_delete",
				CanonicalPath:  "aitable.advperm_role_delete",
				CLIPath:        "aitable advperm role-delete",
				PrimaryCLIPath: "aitable advperm role-delete",
			},
			Description: "删除自定义角色（需确认；系统角色禁删；需管理员）。",
			Interface:   aitableHelperMCPInterface("delete_role"),
			Selection: contract.SelectionSpec{
				AgentSummary: "删除自定义角色（需确认；系统角色禁删；需管理员）。",
				UseWhen:      []string{"用户明确要求删除自定义角色时"},
				AvoidWhen:    []string{"关闭全部高级权限用 advperm disable；系统角色不可删"},
				Examples:     []string{"dws aitable advperm role-delete --base-id <BASE_ID> --role-id <ROLE_ID>"},
			},
		},
	})

	advpermRoleMembersAddCmd := newAitableRoleMembersAddCommand()
	advpermRoleMembersUpdateCmd := newAitableRoleMembersUpdateCommand()
	advpermRoleCopyCmd := newAitableRoleCopyCommand()
	advpermRoleQueryUserCmd := newAitableRoleQueryUserCommand()

	importUploadCmd := &cobra.Command{
		Use:   "upload",
		Short: "准备导入文件上传",
		Long: `为导入任务申请 OSS 直传地址。返回 uploadUrl 和 importId。
客户端应通过 HTTP PUT 将原始文件字节流上传至 uploadUrl。
上传完成后将 importId 传入 import data 即可触发导入。

完整流程:
  1. dws aitable import upload --base-id BASE_ID --file-name data.xlsx --file-size 204800
     → 获取 uploadUrl 和 importId
  2. curl -X PUT "<uploadUrl>" --data-binary @data.xlsx
     → 上传文件到 OSS
  3. dws aitable import data --import-id <importId>
     → 触发导入`,
		Example: `  dws aitable import upload --base-id BASE_ID --file-name data.xlsx --file-size 204800
  # 查询 baseId: dws aitable base list`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "file-name"); err != nil {
				return err
			}
			fileSize, _ := cmd.Flags().GetInt64("file-size")
			if fileSize <= 0 {
				return fmt.Errorf("flag --file-size is required and must be a positive integer")
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":   baseID,
				"fileName": mustGetFlag(cmd, "file-name"),
				"fileSize": fileSize,
			}
			if names, _ := cmd.Flags().GetStringSlice("table-names"); len(names) > 0 {
				toolArgs["tableNames"] = names
			}
			return callAitableToolContext(cmd.Context(), "prepare_import_upload", toolArgs)
		},
	}
	DeclareLeafMetadata(importUploadCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "import_upload",
				CanonicalPath:  "aitable.import_upload",
				CLIPath:        "aitable import upload",
				PrimaryCLIPath: "aitable import upload",
			},
			Description: "申请导入文件上传凭证。",
			Interface:   aitableMCPInterface("prepare_import_upload"),
			Selection: contract.SelectionSpec{
				AgentSummary: "申请导入文件上传凭证。",
				UseWhen:      []string{"导入前需要上传文件凭证时"},
				AvoidWhen:    []string{"触发导入用 import data；附件字段上传用 attachment upload"},
				Examples:     []string{"dws aitable import upload --base-id BASE_ID --file-name data.xlsx --file-size 204800"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "table-names", Property: "tableNames", InterfaceType: "array"},
			},
		},
	})

	importDataCmd := &cobra.Command{
		Use:   "data",
		Short: "导入数据",
		Long: `将已通过 import upload 上传完成的文件导入 AI 表格。
支持两种模式：
  1. 新建表导入（默认）：不传 --table-id，每个 Sheet 会新建为独立的数据表
  2. 追加导入：传入 --table-id，数据将作为新行追加到该已有表中

工具内部会等待导入完成，大多数情况下一次调用即可拿到最终结果。
若在 timeout 内未完成，再次传入相同 importId 继续等待，无需重新提交任务。

追加导入时的注意事项：
  - 系统按列名自动匹配字段，源文件列名须与目标表字段名一致
  - 若需自定义映射关系，使用 --field-mapping 指定（key=目标表字段名，value=源文件列名）
  - 多 Sheet 文件默认使用第一个 Sheet，可通过 --src-sheet-name 指定
` + AitableNavigationGuidance,
		Example: `  # 新建表导入
  dws aitable import data --import-id IMPORT_ID
  # 追加到已有表
  dws aitable import data --import-id IMPORT_ID --table-id TABLE_ID
  # 指定表头行和源 Sheet
  dws aitable import data --import-id IMPORT_ID --table-id TABLE_ID --header-row 2 --src-sheet-name "Sheet1"`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "import-id"); err != nil {
				return err
			}
			toolArgs := map[string]any{
				"importId": mustGetFlag(cmd, "import-id"),
			}
			if v, _ := cmd.Flags().GetString("table-id"); v != "" {
				toolArgs["tableId"] = v
			}
			if v, _ := cmd.Flags().GetInt("timeout"); v > 0 {
				toolArgs["timeout"] = v
			}
			if v, _ := cmd.Flags().GetInt("header-row"); v > 0 {
				toolArgs["headerRow"] = v
			}
			if v, _ := cmd.Flags().GetString("src-sheet-name"); v != "" {
				toolArgs["srcSheetName"] = v
			}
			if v, _ := cmd.Flags().GetString("field-mapping"); v != "" {
				var mapping map[string]string
				if err := json.Unmarshal([]byte(v), &mapping); err != nil {
					return fmt.Errorf("--field-mapping must be valid JSON object: %w", err)
				}
				toolArgs["fieldMapping"] = mapping
			}
			return executeAitableImportResult(cmd, toolArgs)
		},
	}
	DeclareLeafMetadata(importDataCmd, LeafSpec{
		OutputRollout: output.RolloutUnifiedActive,
		Safety:        aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "import_data",
				CanonicalPath:  "aitable.import_data",
				CLIPath:        "aitable import data",
				PrimaryCLIPath: "aitable import data",
			},
			Description: "触发数据导入，保留同一 importId 的等待状态。" + AitableNavigationGuidance,
			Result:      aitableImportDataResultSpec(),
			Interface:   aitableMCPInterface("import_data"),
			Selection: contract.SelectionSpec{
				AgentSummary: "触发数据导入；pending 时使用同一 importId 继续等待。" + AitableNavigationGuidance,
				UseWhen:      []string{"上传凭证就绪后触发导入任务时"},
				AvoidWhen:    []string{"导出用 export data"},
				Examples:     []string{"dws aitable import data --import-id IMPORT_ID"},
			},
		},
	})

	// ── section: 文件夹与节点管理（导航树组织） ──────────────────────────────

	sectionCmd := newGroupCommand(&cobra.Command{Use: "section", Short: "文件夹与节点管理", RunE: groupRunE})

	sectionCreateCmd := &cobra.Command{
		Use:   "create",
		Short: "创建文件夹",
		Long: `在指定 Base 下创建文件夹（用于在导航树中组织 table / dashboard，类似文件夹）。
不传 --parent-section-id 或传空字符串表示创建在 Base 根目录下。
--index 为 0-based 位置，不传则追加到末尾。
返回新建文件夹的 sectionId 与 name。`,
		Example: `  dws aitable section create --base-id BASE_ID --name 我的文件夹
  dws aitable section create --base-id BASE_ID --name 子文件夹 --parent-section-id SECTION_ID --index 0
  # 查询 baseId: dws aitable base list`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "name"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId": baseID,
				"name":   mustGetFlag(cmd, "name"),
			}
			// 父文件夹 ID：空字符串=根目录是有效语义，只要用户显式传了就透传
			if cmd.Flags().Changed("parent-section-id") {
				v, _ := cmd.Flags().GetString("parent-section-id")
				toolArgs["parentSectionId"] = v
			}
			// index：0 是合法首位，用 -1 作哨兵，>=0 才透传
			if v, _ := cmd.Flags().GetInt("index"); v >= 0 {
				toolArgs["index"] = v
			}
			return callAitableHelperToolContext(cmd.Context(), "create_section", toolArgs)
		},
	}
	DeclareLeafMetadata(sectionCreateCmd, LeafSpec{
		Safety: aitableSafetyCreate(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "section_create",
				CanonicalPath:  "aitable.section_create",
				CLIPath:        "aitable section create",
				PrimaryCLIPath: "aitable section create",
			},
			Description: "在 Base 导航树创建文件夹。",
			Interface:   aitableHelperMCPInterface("create_section"),
			Selection: contract.SelectionSpec{
				AgentSummary: "在 Base 导航树创建文件夹。",
				UseWhen:      []string{"需要组织 table/dashboard/表单等节点到文件夹时"},
				AvoidWhen:    []string{"移动已有节点用 move-node；删文件夹用 section delete"},
				Examples:     []string{"dws aitable section create --base-id <BASE_ID> --name \"我的文件夹\""},
			},
		},
	})

	sectionRenameCmd := &cobra.Command{
		Use:   "rename",
		Short: "重命名文件夹",
		Long: `重命名指定文件夹。
必填 --base-id、--section-id、--new-name。
返回重命名后的 sectionId 与新的 name。`,
		Example: `  dws aitable section rename --base-id BASE_ID --section-id SECTION_ID --new-name 新名称
  # 查询 sectionId: dws aitable section list-nodes --base-id BASE_ID`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "section-id", "new-name"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":    baseID,
				"sectionId": mustGetFlag(cmd, "section-id"),
				"newName":   mustGetFlag(cmd, "new-name"),
			}
			return callAitableHelperToolContext(cmd.Context(), "rename_section", toolArgs)
		},
	}
	DeclareLeafMetadata(sectionRenameCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "section_rename",
				CanonicalPath:  "aitable.section_rename",
				CLIPath:        "aitable section rename",
				PrimaryCLIPath: "aitable section rename",
			},
			Description: "重命名文件夹。",
			Interface:   aitableHelperMCPInterface("rename_section"),
			Selection: contract.SelectionSpec{
				AgentSummary: "重命名文件夹。",
				UseWhen:      []string{"需要改导航文件夹名称时"},
				AvoidWhen:    []string{"调整顺序用 reorder；跨父级移动用 move-node"},
				Examples:     []string{"dws aitable section rename --base-id <BASE_ID> --section-id <SECTION_ID> --new-name \"新名称\""},
			},
		},
	})

	sectionDeleteCmd := &cobra.Command{
		Use:   "delete",
		Short: "删除文件夹",
		Long: `删除指定文件夹。
注意：删除操作不可逆；若文件夹下仍有 table / dashboard，下游会按既有规则处理。
返回被删除的 sectionId。`,
		Example: `  dws aitable section delete --base-id BASE_ID --section-id SECTION_ID
  # 删除前可先确认空文件夹: dws aitable section list-empty --base-id BASE_ID`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "section-id"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":    baseID,
				"sectionId": mustGetFlag(cmd, "section-id"),
			}
			return callAitableHelperToolContext(cmd.Context(), "delete_section", toolArgs)
		},
	}
	DeclareLeafMetadata(sectionDeleteCmd, LeafSpec{
		Safety: aitableSafetyDestructive(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "section_delete",
				CanonicalPath:  "aitable.section_delete",
				CLIPath:        "aitable section delete",
				PrimaryCLIPath: "aitable section delete",
			},
			Description: "删除文件夹（不可逆，需确认）。",
			Interface:   aitableHelperMCPInterface("delete_section"),
			Selection: contract.SelectionSpec{
				AgentSummary: "删除文件夹（不可逆，需确认）。",
				UseWhen:      []string{"需要删除导航文件夹时；可先 list-empty 确认是否为空"},
				AvoidWhen:    []string{"删数据表/仪表盘用 table/dashboard delete，不是 section delete"},
				Examples:     []string{"dws aitable section delete --base-id <BASE_ID> --section-id <SECTION_ID>"},
			},
		},
	})

	sectionReorderCmd := &cobra.Command{
		Use:   "reorder",
		Short: "调整文件夹顺序",
		Long: `在当前父文件夹下调整文件夹的展示顺序。
必填 --base-id、--section-id、--target-index（0-based）。
返回被调整的 sectionId。`,
		Example: `  dws aitable section reorder --base-id BASE_ID --section-id SECTION_ID --target-index 0
  # 查询 sectionId: dws aitable section list-nodes --base-id BASE_ID`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "section-id"); err != nil {
				return err
			}
			if !cmd.Flags().Changed("target-index") {
				return fmt.Errorf("--target-index 是必填参数（0-based 目标位置）")
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			targetIndex, _ := cmd.Flags().GetInt("target-index")
			toolArgs := map[string]any{
				"baseId":      baseID,
				"sectionId":   mustGetFlag(cmd, "section-id"),
				"targetIndex": targetIndex,
			}
			return callAitableHelperToolContext(cmd.Context(), "reorder_section", toolArgs)
		},
	}
	DeclareLeafMetadata(sectionReorderCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "section_reorder",
				CanonicalPath:  "aitable.section_reorder",
				CLIPath:        "aitable section reorder",
				PrimaryCLIPath: "aitable section reorder",
			},
			Description: "在当前父文件夹下调整文件夹顺序。",
			Interface:   aitableHelperMCPInterface("reorder_section"),
			Selection: contract.SelectionSpec{
				AgentSummary: "在当前父文件夹下调整文件夹顺序。",
				UseWhen:      []string{"需要改同级文件夹展示顺序时"},
				AvoidWhen:    []string{"跨父级移动用 move-node"},
				Examples:     []string{"dws aitable section reorder --base-id <BASE_ID> --section-id <SECTION_ID> --target-index 0"},
			},
		},
	})

	sectionListEmptyCmd := &cobra.Command{
		Use:   "list-empty",
		Short: "列出空文件夹",
		Long: `列出指定 Base 下所有没有任何子节点的文件夹（空文件夹），用于清理或诊断导航树。
返回按 name 升序排列的 [{sectionId, name, parentSectionId}] 列表与总数；
parentSectionId 为空串表示该文件夹在 Base 根目录下。`,
		Example: `  dws aitable section list-empty --base-id BASE_ID
  # 查询 baseId: dws aitable base list`,
		RunE: func(cmd *cobra.Command, args []string) error {
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId": baseID,
			}
			return callAitableHelperToolContext(cmd.Context(), "list_empty_sections", toolArgs)
		},
	}
	DeclareLeafMetadata(sectionListEmptyCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "section_list_empty",
				CanonicalPath:  "aitable.section_list_empty",
				CLIPath:        "aitable section list-empty",
				PrimaryCLIPath: "aitable section list-empty",
			},
			Description: "列出空文件夹。",
			Interface:   aitableHelperMCPInterface("list_empty_sections"),
			Selection: contract.SelectionSpec{
				AgentSummary: "列出空文件夹。",
				UseWhen:      []string{"清理导航树前查找空文件夹时"},
				AvoidWhen:    []string{"列出全部节点用 list-nodes"},
				Examples:     []string{"dws aitable section list-empty --base-id <BASE_ID>"},
			},
		},
	})

	sectionListNodesCmd := &cobra.Command{
		Use:   "list-nodes",
		Short: "列出全部节点",
		Long: `列出指定 Base 当前版本下的全部 nsheet 节点，包括文件夹、AI 表格、表单视图、仪表盘、文档、查询视图等。
返回按 name 升序排列的 [{nodeId, nodeType, parentSectionId, name}] 列表与总数；
parentSectionId 为空串表示该节点在 Base 根目录下。
适合在 section move-node / section reorder 等操作前用来定位节点 ID 与父级关系。`,
		Example: `  dws aitable section list-nodes --base-id BASE_ID
  # 查询 baseId: dws aitable base list`,
		RunE: func(cmd *cobra.Command, args []string) error {
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId": baseID,
			}
			return callAitableHelperToolContext(cmd.Context(), "list_nsheet_nodes", toolArgs)
		},
	}
	DeclareLeafMetadata(sectionListNodesCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "section_list_nodes",
				CanonicalPath:  "aitable.section_list_nodes",
				CLIPath:        "aitable section list-nodes",
				PrimaryCLIPath: "aitable section list-nodes",
			},
			Description: "列出 Base 导航全部节点。",
			Interface:   aitableHelperMCPInterface("list_nsheet_nodes"),
			Selection: contract.SelectionSpec{
				AgentSummary: "列出 Base 导航全部节点。",
				UseWhen:      []string{"move-node/reorder 前需要 nodeId 与 parentSectionId 时"},
				AvoidWhen:    []string{"只找空文件夹用 list-empty"},
				Examples:     []string{"dws aitable section list-nodes --base-id <BASE_ID>"},
			},
		},
	})

	sectionMoveNodeCmd := &cobra.Command{
		Use:   "move-node",
		Short: "移动节点",
		Long: `把任意 nsheet 节点（文件夹 / 多维表 / 表单视图 / 仪表盘 / 文档 / 查询视图）移动到目标文件夹下，可选同时调整全局位置。
--new-parent-section-id 传空字符串表示移动到 Base 根目录。
--target-index 为 0-based 全局下标；对文件夹节点会先 move 再调 reorder，中间步骤失败时会返回 MOVE_OK_REORDER_FAILED，可用 section reorder 重试。
服务端会自动识别节点类型，调用方无需区分文件夹与非文件夹。
返回被移动节点的 id、type、目标父级与下标。`,
		Example: `  dws aitable section move-node --base-id BASE_ID --node-id NODE_ID --new-parent-section-id SECTION_ID
  dws aitable section move-node --base-id BASE_ID --node-id NODE_ID --new-parent-section-id "" --target-index 0
  # 查询 nodeId: dws aitable section list-nodes --base-id BASE_ID`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "node-id"); err != nil {
				return err
			}
			if !cmd.Flags().Changed("new-parent-section-id") {
				return fmt.Errorf("--new-parent-section-id 是必填参数（空字符串表示移到 Base 根目录）")
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			newParentSectionID, _ := cmd.Flags().GetString("new-parent-section-id")
			toolArgs := map[string]any{
				"baseId":             baseID,
				"nodeId":             mustGetFlag(cmd, "node-id"),
				"newParentSectionId": newParentSectionID,
			}
			// targetIndex：0 是合法首位，用 -1 作哨兵，>=0 才透传
			if v, _ := cmd.Flags().GetInt("target-index"); v >= 0 {
				toolArgs["targetIndex"] = v
			}
			return callAitableHelperToolContext(cmd.Context(), "move_nsheet_node", toolArgs)
		},
	}
	DeclareLeafMetadata(sectionMoveNodeCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "section_move_node",
				CanonicalPath:  "aitable.section_move_node",
				CLIPath:        "aitable section move-node",
				PrimaryCLIPath: "aitable section move-node",
			},
			Description: "移动导航节点到新父文件夹。",
			Interface:   aitableHelperMCPInterface("move_nsheet_node"),
			Selection: contract.SelectionSpec{
				AgentSummary: "移动导航节点到新父文件夹。",
				UseWhen:      []string{"需要把 table/dashboard/文件夹等挪到另一目录时"},
				AvoidWhen:    []string{"仅同级改序对文件夹可用 reorder"},
				Examples:     []string{"dws aitable section move-node --base-id <BASE_ID> --node-id <NODE_ID> --new-parent-section-id <SECTION_ID>"},
			},
		},
	})

	// ── 注册命令树（原 init） ─────────────────────────────────────────────

	// base
	baseListCmd.Flags().Int("limit", 0, "每页数量，默认 10，最大 10")
	baseListCmd.Flags().String("cursor", "", "首次不传；传入上次返回的游标继续获取下一页")
	baseSearchCmd.Flags().String("query", "", "Base 名称关键词，建议至少 2 个字符 (必填)")
	baseSearchCmd.Flags().String("keyword", "", "--query alias")
	_ = baseSearchCmd.Flags().MarkHidden("keyword")
	baseSearchCmd.Flags().String("cursor", "", "分页游标，首次不传")
	baseGetCmd.Flags().String("base-id", "", "Base 唯一标识。优先使用 base search / base list 返回值 (必填)")
	baseCreateCmd.Flags().String("name", "", "Base 名称，1-50 字符；会去除首尾空格后校验 (必填)")
	baseCreateCmd.Flags().String("folder-id", "", "目标父节点的 dentryUuid (知识库节点 ID)，也可传入标准节点 URL，MCP 会在创建前解析出实际生效的节点 ID")
	baseCreateCmd.Flags().String("workspace-id", "", "目标知识库 ID；与 --folder-id 同时传入时以 folder-id 为准")
	baseCreateCmd.Flags().String("template-id", "", baseTemplateIDDescription)
	baseUpdateCmd.Flags().String("base-id", "", "目标 Base ID (必填)")
	baseUpdateCmd.Flags().String("name", "", "新名称，1-50 字符 (必填)")
	baseUpdateCmd.Flags().String("desc", "", "备注文本")
	baseDeleteCmd.Flags().String("base-id", "", "待删除 Base ID。建议先通过 base get 确认目标 (必填)")
	baseDeleteCmd.Flags().String("reason", "", "一句话描述删除的原因")
	baseGetPrimaryDocIdCmd.Flags().String("base-id", "", "Base ID，可通过 list_bases 或 search_bases 获取 (必填)")
	baseGetPrimaryDocIdCmd.Flags().String("table-id", "", "Table ID，可通过 list_tables 或 get_base 获取 (必填)")
	baseGetPrimaryDocIdCmd.Flags().String("record-id", "", "记录 ID (必填)")
	baseCopyCmd.Flags().String("base-id", "", "源 Base ID 或标准 Base 节点 URL (必填)")
	baseCopyCmd.Flags().String("target-folder-id", "", "可选目标文件夹 dentryUuid、标准节点 URL 或 Drive 文件夹 URL；不传时使用源 Base 工作区根目录")
	baseCopyCmd.Flags().Bool("only-struct", false, "是否仅复制结构（不含数据），默认 false 表示完整复制")
	baseCmd.AddCommand(
		baseListCmd, baseSearchCmd, baseGetCmd,
		baseCreateCmd, baseUpdateCmd, baseDeleteCmd,
		baseGetPrimaryDocIdCmd, baseCopyCmd,
	)

	// table
	tableGetCmd.Flags().String("base-id", "", "所属 Base ID（通过 base list / base search 获取）(必填)")
	tableGetCmd.Flags().String("table-ids", "", "待获取详情的 Table ID 列表（通过 base get 获取），逗号分隔，单次最多 10 个；不传则默认返回当前 Base 下全部表。建议优先显式传入，以控制返回体大小，避免上下文突增")
	tableCreateCmd.Flags().String("base-id", "", "目标 Base ID（通过 base list 获取）(必填)")
	tableCreateCmd.Flags().String("name", "", "表格名称，1~100 个字符；不能包含 / \\ ? * [ ] : 等字符 (必填)")
	tableCreateCmd.Flags().String("table-name", "", "--name 的别名")
	_ = tableCreateCmd.Flags().MarkHidden("table-name")
	tableCreateCmd.Flags().String("fields", "[]", "建表时随附创建的初始字段 JSON 数组，至少 1 个，单次最多 15 个。若传空数组 []，系统会自动补一个名为'标题'的 primaryDoc 首列")
	tableCreateCmd.Flags().String("description", "", "数据表的备注说明，可选")
	declareAitableCreateWaitFlags(tableCreateCmd)
	tableUpdateCmd.Flags().String("base-id", "", "所属 Base ID（用于定位目标表）(必填)")
	tableUpdateCmd.Flags().String("table-id", "", "目标 Table ID（通过 base get 获取）(必填)")
	tableUpdateCmd.Flags().String("name", "", "新表名。不能包含 / \\ ? * [ ] : 等特殊字符；与 --description / --record-name-key 三选一")
	tableUpdateCmd.Flags().String("description", "", "更新后的数据表备注说明；与 --name / --record-name-key 三选一")
	tableUpdateCmd.Flags().String("record-name-key", "", "行命名规则枚举键（如 task / project / event / customer 等固定枚举值）；与 --name / --description 三选一")
	tableDeleteCmd.Flags().String("base-id", "", "目标 Base ID（通过 base list 获取）(必填)")
	tableDeleteCmd.Flags().String("table-id", "", "将被删除的 Table ID（通过 base get / get_tables 获取）(必填)")
	tableDeleteCmd.Flags().String("reason", "", "一句话描述一下删除该数据表的原因，用于审计")
	tableCmd.AddCommand(
		tableGetCmd, tableCreateCmd,
		tableUpdateCmd, tableDeleteCmd,
	)

	// dws aitable table list → dws aitable table get (别名命令)
	tableListCmd := &cobra.Command{
		Use:   "list",
		Short: "获取数据表信息（dws aitable table get 的别名）",
		Long: `批量获取指定 Tables（数据表）的表级信息、字段目录与视图目录。
这是 dws aitable table get 的便捷别名，两个命令完全等价。`,
		Example: `  dws aitable table list --base-id BASE_ID
  dws aitable table list --base-id BASE_ID --table-ids tbl1,tbl2`,
		RunE: tableGetCmd.RunE,
	}
	DeclareLeafMetadata(tableListCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "table_list",
				CanonicalPath:  "aitable.table_list",
				CLIPath:        "aitable table list",
				PrimaryCLIPath: "aitable table list",
			},
			Description: "获取数据表（table get 别名）。",
			Interface:   aitableMCPInterface("get_tables"),
			Selection: contract.SelectionSpec{
				AgentSummary: "获取数据表（table get 别名）。",
				UseWhen:      []string{"使用 table list 别名读取表结构时"},
				AvoidWhen:    []string{"与 table get 等价；写表用 table create/update/delete"},
				Examples:     []string{"dws aitable table list --base-id <BASE_ID>"},
			},
		},
	})
	copyFlags(tableGetCmd, tableListCmd, "base-id", "table-ids")
	tableCmd.AddCommand(tableListCmd)

	// field
	fieldGetCmd.Flags().String("base-id", "", "Base ID（可通过 base list 获取）(必填)")
	fieldGetCmd.Flags().String("table-id", "", "Table ID（可通过 base get 获取）(必填)")
	fieldGetCmd.Flags().String("field-ids", "", "待获取详情的字段 ID 列表（通过 table get 获取），逗号分隔。单次最多 10 个。不传则返回当前身份可读的全部字段。建议按需传入以控制返回体大小")
	fieldCreateCmd.Flags().String("base-id", "", "Base ID（通过 base list 获取）(必填)")
	declareAitableCreateWaitFlags(fieldCreateCmd)
	fieldCreateCmd.Flags().String("table-id", "", "Table ID（通过 base get 获取）(必填)")
	fieldCreateCmd.Flags().String("fields", "", "待新增字段列表 JSON 数组，至少包含 1 个字段，单次最多 15 个。系统会按数组顺序依次创建，返回结果顺序与入参保持一致，并逐项标明成功/失败状态。若是单个字段可直接使用 --name/--type/--config")
	fieldCreateCmd.Flags().String("name", "", "要创建的单字段名称（与 --type 配合使用，替代 --fields）")
	fieldCreateCmd.Flags().String("field-name", "", "--name 的别名（兼容 LLM 常见误用）")
	_ = fieldCreateCmd.Flags().MarkHidden("field-name")
	fieldCreateCmd.Flags().String("type", "", "单字段类型（配合 --name）：text|number|singleSelect|multipleSelect|date|currency|user|department|group|progress|rating|checkbox|attachment|url|richText|telephone|email|idCard|barcode|geolocation|address|primaryDoc|formula|filterUp|lookup|unidirectionalLink|bidirectionalLink|creator|lastModifier|createdTime|lastModifiedTime；object 仅用于已支持的 builtin 模板（如快递/OCR）；类型枚举不保证配置可创建，生产 MCP Schema 当前只显式列出 config.options")
	fieldCreateCmd.Flags().String("field-type", "", "--type 的别名（兼容 LLM 常见误用）")
	_ = fieldCreateCmd.Flags().MarkHidden("field-type")
	fieldCreateCmd.Flags().String("config", "", "单字段的额外配置 JSON（如 options，配合 --name/--type 使用）")
	fieldCreateCmd.Flags().String("ai-config", "", "配合 --name/--type 使用；"+aitableBuiltinAIConfigDescription)
	fieldCreateCmd.Flags().String("options", "", "选项列表 JSON 数组（自动包装为 config.options），与 --name/--type 配合使用")
	_ = fieldCreateCmd.Flags().MarkHidden("options")
	fieldUpdateCmd.Flags().String("base-id", "", "Base ID（可通过 base list 获取）(必填)")
	fieldUpdateCmd.Flags().String("table-id", "", "Table ID（可通过 base get 获取）(必填)")
	fieldUpdateCmd.Flags().String("field-id", "", "Field ID（可通过 table get 获取）(必填)")
	fieldUpdateCmd.Flags().String("name", "", "更新后的字段名称，1～150 个 UTF-16 字符。不修改名称时省略")
	fieldUpdateCmd.Flags().String("description", "", "字段说明；显式空字符串清除说明，省略保留")
	fieldUpdateCmd.Flags().String("config", "", "更新后的字段配置 JSON，结构与 field create 的 config 完全一致。不修改配置时省略。更新 singleSelect/multipleSelect 的 options 时需传入完整列表，系统以新列表整体覆盖；已有选项应回传原 id，新增选项无需传 id")
	fieldUpdateCmd.Flags().String("ai-config", "", "更新后的 AI 配置，不修改时省略；"+aitableBuiltinAIConfigDescription)
	fieldDeleteCmd.Flags().String("base-id", "", "Base ID（通过 base list 获取）(必填)")
	fieldDeleteCmd.Flags().String("table-id", "", "Table ID（通过 base get 获取）(必填)")
	fieldDeleteCmd.Flags().String("field-id", "", "待删除字段 ID（通过 table get 获取）(必填)")
	fieldSearchOptionsCmd.Flags().String("base-id", "", "Base ID（通过 base list 获取）(必填)")
	fieldSearchOptionsCmd.Flags().String("table-id", "", "Table ID（通过 base get 获取）(必填)")
	fieldSearchOptionsCmd.Flags().String("field-id", "", "目标字段 ID，必须是 singleSelect 或 multipleSelect 类型；通过 table get / field get 获取 (必填)")
	fieldSearchOptionsCmd.Flags().String("keyword", "", "模糊搜索关键词，大小写不敏感，按 contains 匹配 option name；不传则返回全部 options")
	fieldSearchOptionsCmd.Flags().Int("limit", 0, "返回的最大 option 数量，默认 3000（全量返回），最大 3000；传入较小值可减少响应体积")
	fieldRunAICmd.Flags().String("base-id", "", "Base ID（通过 base list 获取）(必填)")
	fieldRunAICmd.Flags().String("table-id", "", "Table ID（通过 base get 获取）(必填)")
	fieldRunAICmd.Flags().String("field-ids", "", "AI 字段 ID 列表，逗号分隔，单次 1～10 个 (必填)")
	fieldRunAICmd.Flags().String("record-ids", "", "可选记录 ID 列表，逗号分隔，单次最多 500 条；省略时整列运行")
	fieldCmd.AddCommand(
		fieldGetCmd, fieldCreateCmd,
		fieldUpdateCmd, fieldDeleteCmd,
		fieldSearchOptionsCmd, fieldRunAICmd,
		newAitableBuiltinAIPluginsCommand(),
	)

	// dws aitable field list → dws aitable field get (别名命令)
	fieldListCmd := &cobra.Command{
		Use:   "list",
		Short: "获取字段信息（dws aitable field get 的别名）",
		Long: `批量获取指定字段的详细信息，包括 fieldId、名称、类型、description 以及类型相关完整配置。
这是 dws aitable field get 的便捷别名，两个命令完全等价。`,
		Example: `  dws aitable field list --base-id BASE_ID --table-id TABLE_ID
  dws aitable field list --base-id BASE_ID --table-id TABLE_ID --field-ids fld1,fld2`,
		RunE: fieldGetCmd.RunE,
	}
	DeclareLeafMetadata(fieldListCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "field_list",
				CanonicalPath:  "aitable.field_list",
				CLIPath:        "aitable field list",
				PrimaryCLIPath: "aitable field list",
			},
			Description: "获取字段信息（field get 别名）。",
			Interface:   aitableMCPInterface("get_fields"),
			Selection: contract.SelectionSpec{
				AgentSummary: "获取字段信息（field get 别名）。",
				UseWhen:      []string{"使用 field list 别名读取字段时"},
				AvoidWhen:    []string{"与 field get 等价"},
				Examples:     []string{"dws aitable field list --base-id <BASE_ID> --table-id <TABLE_ID>"},
			},
		},
	})
	copyFlags(fieldGetCmd, fieldListCmd, "base-id", "table-id", "field-ids")
	fieldCmd.AddCommand(fieldListCmd)

	// record
	recordQueryCmd.Flags().String("base-id", "", "Base ID（通过 base list / base search 获取）(必填)")
	recordQueryCmd.Flags().String("table-id", "", "Table ID（通过 base get 获取）(必填)")
	recordQueryCmd.Flags().String("record-ids", "", "指定要获取的记录 ID 列表，逗号分隔，单次最多 100 个。传入时按 ID 返回，忽略 filters 和 sort。适用于已知 recordId（如关联字段中的 linkedRecordIds）时的精准取数")
	recordQueryCmd.Flags().String("field-ids", "", "指定要返回的字段 ID 列表，逗号分隔。省略则返回所有字段。建议在字段较多时按需传入，可显著减少响应体积；单次最多 100 个")
	recordQueryCmd.Flags().String("filters", "", aitableprotocol.RecordFiltersHelp+"；不传则返回全部记录（受 limit 限制）")
	recordQueryCmd.Flags().String("sort", "", "排序条件 JSON 数组，按数组顺序依次生效")
	recordQueryCmd.Flags().String("query", "", "全文关键词。将对整表内容做文本匹配搜索，并返回符合条件的记录")
	recordQueryCmd.Flags().String("keyword", "", "全文关键词 (--query 的别名)")
	_ = recordQueryCmd.Flags().MarkHidden("keyword")
	recordQueryCmd.Flags().Int("limit", 0, "单次返回的最大记录数，默认 100，最大 100")
	recordQueryCmd.Flags().Int("page-size", 0, "--limit 的别名（兼容 LLM 常见误用）")
	_ = recordQueryCmd.Flags().MarkHidden("page-size")
	recordQueryCmd.Flags().String("cursor", "", "分页游标，首次查询不传；普通扫描满 limit 后可能出现成功空续页，records 为空不是错误，仍以本页 nextCursor 是否为空判断继续或完成；nextCursor 为空表示已取完全部记录")
	recordQueryCmd.Flags().Bool("all", false, "自动翻页获取完整记录集；达到 --page-limit 且仍有更多页时返回非零结构化错误，不把不完整结果作为成功输出")
	recordQueryCmd.Flags().Int("page-limit", 50, "自动翻页最大页数（仅 --all 时生效）。默认 50 页（约 5000 条）；设为 0 表示显式不限页数；超限时错误详情保留已取记录和续传 cursor")
	recordQueryCmd.Flags().String("view-id", "", "准确视图 ID；读取并转换其筛选/排序，显式 filters/sort 覆盖对应视图配置；与 record-ids 互斥")
	recordIDsCmd.Flags().String("base-id", "", "Base ID（通过 base list / base search 获取）(必填)")
	recordIDsCmd.Flags().String("table-id", "", "Table ID（通过 base get 获取）(必填)")
	recordIDsCmd.Flags().Int("limit", 0, "单页记录 ID 数量，范围 1～100；省略时服务端默认 100")
	recordIDsCmd.Flags().String("cursor", "", "分页游标；首次省略，后续原样传回 nextCursor")
	recordStatsCmd.Flags().String("base-id", "", "Base ID（通过 base get 确认目标）(必填)")
	recordStatsCmd.Flags().String("table-id", "", "Table ID（通过 table get 获取）(必填)")
	recordStatsCmd.Flags().String("stats", "", `统计项 JSON 数组（必填），例如 [{"fieldId":"fldAmount","statsType":"SUM"}]；statsType 必须大写，最多 20 项且 fieldId 不得重复`)
	recordStatsCmd.Flags().String("filters", "", "结构化过滤条件 JSON 对象；数值比较值必须是 JSON 数字")
	recordStatsCmd.Flags().String("sort", "", `参与统计记录的排序 DSL（JSON 数组字符串），例如 [{"fieldId":"fldDate","direction":"ASC"}]`)
	recordStatsCmd.Flags().Int("limit", 0, "参与统计的最大记录数；省略表示统计全部匹配记录")
	recordStatsCmd.Flags().String("keyword", "", "全文关键词，仅匹配的记录参与统计")
	recordStatsCmd.Flags().String("search-field-ids", "", "关键词搜索字段 ID 列表，逗号分隔；仅 --keyword 非空时生效")
	recordStatsCmd.Flags().String("data-version", "", "可选数据版本；通常省略以使用最新版本")
	recordGroupStatsCmd.Flags().String("base-id", "", "Base ID（通过 base get 确认目标）(必填)")
	recordGroupStatsCmd.Flags().String("table-id", "", "Table ID（通过 table get 获取）(必填)")
	recordGroupStatsCmd.Flags().String("stats", "", `统计项 JSON 数组（必填），例如 [{"fieldId":"fldAmount","statsType":"SUM"}]；statsType 必须大写，最多 20 项`)
	recordGroupStatsCmd.Flags().String("filters", "", "结构化过滤条件 JSON 对象；数值比较值必须是 JSON 数字")
	recordGroupStatsCmd.Flags().String("group", "", `分组字段 DSL（JSON 数组字符串）；不分组的 distinct 统计可省略`)
	recordGroupStatsCmd.Flags().String("sort", "", "分组结果排序 DSL（JSON 数组字符串）；排序 fieldId 必须同时出现在 --group 中")
	recordGroupStatsCmd.Flags().Int("limit", 0, "返回的分组结果数，范围 1-1000；省略使用服务端默认上限 1000")
	recordGroupStatsCmd.Flags().String("data-version", "", "可选数据版本；通常省略以使用最新版本")
	recordCreateCmd.Flags().String("base-id", "", "Base ID，可通过 base list 或 base search 获取 (必填)")
	recordCreateCmd.Flags().String("table-id", "", "Table ID，可通过 base get 获取 (必填)")
	recordCreateCmd.Flags().String("records", "", "待创建的记录列表 JSON 数组，单次最多 100 条 (必填)。"+aitableprotocol.CreateCellsHelp+aitableprotocol.AttachmentReferenceHelp)
	recordCreateCmd.Flags().String("records-file", "", "从文件读取 records JSON（替代 --records，适合 Windows 或超长数据）")
	recordCreateCmd.Flags().String("client-token", "", "可选 UUID v4 幂等键；调用前持久化，超时后保留原值并只读对账，禁止自动重放")
	recordCreateCmd.Flags().String("fields", "", "--records 的别名（兼容 LLM 常见误用）")
	_ = recordCreateCmd.Flags().MarkHidden("fields")
	recordCreateCmd.Flags().String("cells", "", "单条记录的 cells JSON 对象（自动构造 --records '[{\"cells\":...}]'）")
	_ = recordCreateCmd.Flags().MarkHidden("cells")
	recordCreateSubCmd.Flags().String("base-id", "", "Base ID，可通过 base list 或 base search 获取 (必填)")
	recordCreateSubCmd.Flags().String("table-id", "", "Table ID，可通过 base get 获取 (必填)")
	recordCreateSubCmd.Flags().String("parent-record-id", "", "父记录 ID，可通过 record query 获取 (必填)")
	recordCreateSubCmd.Flags().String("records", "", "待创建的子记录 JSON 数组，单次 1～100 条 (必填，可改用 --records-file)。"+aitableprotocol.CreateCellsHelp)
	recordCreateSubCmd.Flags().String("records-file", "", "从文件读取 records JSON（替代 --records）")
	recordCreateSubCmd.Flags().String("fields", "", "--records 的兼容别名")
	_ = recordCreateSubCmd.Flags().MarkHidden("fields")
	recordCreateSubCmd.Flags().String("view-id", "", "可选视图 ID；指定时从该视图读取 hierarchyConfig")
	recordCreateSubCmd.Flags().String("client-token", "", "可选 UUID v4 幂等键；调用前持久化，超时后只读核实父子关系，禁止自动重放")
	recordUpdateCmd.Flags().String("base-id", "", "Base ID，可通过 base list 或 base search 获取 (必填)")
	recordUpdateCmd.Flags().String("table-id", "", "Table ID，可通过 base get 获取 (必填)")
	recordUpdateCmd.Flags().String("records", "", "待更新的记录内容列表 JSON 数组，单次最多 100 条 (必填)。"+aitableprotocol.RecordWriteInputHelp+aitableprotocol.AttachmentReferenceHelp)
	recordUpdateCmd.Flags().String("records-file", "", "从文件读取 records JSON（替代 --records，适合 Windows 或超长数据）")
	recordUpdateCmd.Flags().String("fields", "", "--records 的别名（兼容 LLM 常见误用）")
	_ = recordUpdateCmd.Flags().MarkHidden("fields")
	recordUpdateCmd.Flags().String("record-id", "", "单条记录 ID（与 --cells 配合使用，自动构造 --records）")
	_ = recordUpdateCmd.Flags().MarkHidden("record-id")
	recordUpdateCmd.Flags().String("cells", "", "单条记录的 cells JSON 对象（与 --record-id 配合使用，自动构造 --records）")
	_ = recordUpdateCmd.Flags().MarkHidden("cells")
	recordDeleteCmd.Flags().String("base-id", "", "Base ID，可通过 base list 或 base search 获取 (必填)")
	recordDeleteCmd.Flags().String("table-id", "", "Table ID，可通过 base get 获取 (必填)")
	recordDeleteCmd.Flags().String("record-ids", "", "待删除的记录 ID 列表，逗号分隔，最多 100 条 (必填)")
	recordBatchUpdateCmd.Flags().String("base-id", "", "Base ID，可通过 base list 或 base search 获取 (必填)")
	recordBatchUpdateCmd.Flags().String("table-id", "", "Table ID，可通过 base get 获取 (必填)")
	recordBatchUpdateCmd.Flags().String("record-ids", "", "待更新的记录 ID 列表，逗号分隔，单次最多 100 条 (必填)")
	recordBatchUpdateCmd.Flags().String("cells", "", "要应用到所有记录的 cells JSON 对象（共享 patch），如 '{\"fldStatusId\":\"已完成\"}' (必填)")
	// record history-list 的 flags（与 record query 不复用，因为入参不同）
	recordHistoryListCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	recordHistoryListCmd.Flags().String("table-id", "", "所属 Table ID (必填)")
	recordHistoryListCmd.Flags().String("record-id", "", "目标 Record ID (必填)")
	recordHistoryListCmd.Flags().Int("offset", 0, "分页偏移量，默认 0")
	recordHistoryListCmd.Flags().Int("limit", 0, "每页返回数量，默认 20，最大 50")

	// record query-empty
	recordQueryEmptyCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	recordQueryEmptyCmd.Flags().String("table-id", "", "所属 Table ID (必填)")
	recordQueryEmptyCmd.Flags().Int("limit", 0, "单次扫描的最大记录数（扫描预算，非返回数）；范围 [1, 100]，默认 100")
	recordQueryEmptyCmd.Flags().String("cursor", "", "分页游标。首次不传；返回 nextCursor 非空时把它传回继续扫")

	// record share-url
	recordShareUrlCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	recordShareUrlCmd.Flags().String("table-id", "", "所属 Table ID (必填)")
	recordShareUrlCmd.Flags().String("record-ids", "", "目标 Record ID 列表，逗号分隔，单次最多 20 条 (必填)")
	recordShareUrlCmd.Flags().String("view-id", "", "视图 ID（可选，用于生成带视图上下文的分享链接）")

	// record upsert：复用 record update 的 records / records-file / fields 三种入参方式
	recordUpsertCmd.Flags().String("base-id", "", "Base ID，可通过 base list 或 base search 获取 (必填)")
	recordUpsertCmd.Flags().String("table-id", "", "Table ID，可通过 base get 获取 (必填)")
	recordUpsertCmd.Flags().String("records", "", "待 upsert 的记录内容列表 JSON 数组，单次最多 100 条；带 recordId 的走更新，不带的走创建 (必填，可改用 --records-file)。"+aitableprotocol.CreateCellsHelp+aitableprotocol.RecordWriteInputHelp+aitableprotocol.AttachmentReferenceHelp)
	recordUpsertCmd.Flags().String("records-file", "", "从文件读取 records JSON（避免命令行长度限制）；与 --records 互斥，优先级更高")
	recordUpsertCmd.Flags().String("client-token", "", "可选 UUID v4 幂等键，仅作用于不带 recordId 的创建分组；调用前持久化，超时后只读对账，禁止自动重放")
	recordUpsertCmd.Flags().String("fields", "", "--records 的别名 (兼容旧用法)")
	_ = recordUpsertCmd.Flags().MarkHidden("fields")

	// record primary-doc-get
	recordPrimaryDocGetCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	recordPrimaryDocGetCmd.Flags().String("table-id", "", "所属 Table ID (必填)")
	recordPrimaryDocGetCmd.Flags().String("record-id", "", "目标 Record ID (必填)")

	// record primary-doc-create
	recordPrimaryDocCreateCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	recordPrimaryDocCreateCmd.Flags().String("table-id", "", "所属 Table ID (必填)")
	recordPrimaryDocCreateCmd.Flags().String("field-id", "", "主键字段 ID，必须是 primaryDoc 类型 (必填)")
	recordPrimaryDocCreateCmd.Flags().String("record-id", "", "目标 Record ID (必填)")
	recordPrimaryDocCreateCmd.Flags().String("doc-name", "", "可选，主键文档名称")
	recordPrimaryDocCreateCmd.Flags().String("template-doc-id", "", "可选，复制该模板文档内容")

	recordCmd.AddCommand(
		recordQueryCmd, recordIDsCmd, recordStatsCmd, recordGroupStatsCmd, recordCreateCmd, recordCreateSubCmd,
		recordUpdateCmd, recordDeleteCmd,
		recordBatchUpdateCmd,
		recordHistoryListCmd,
		recordShareUrlCmd,
		recordUpsertCmd,
		recordQueryEmptyCmd,
		recordPrimaryDocGetCmd,
		recordPrimaryDocCreateCmd,
	)

	// dws aitable record list → dws aitable record query (别名命令)
	recordListCmd := &cobra.Command{
		Use:   "list",
		Short: "获取行记录（dws aitable record query 的别名）",
		Long: `查询指定表格中的记录。
这是 dws aitable record query 的便捷别名,两个命令完全等价。`,
		Example: `  dws aitable record list --base-id BASE_ID --table-id TABLE_ID
  dws aitable record list --base-id BASE_ID --table-id TABLE_ID --record-ids rec1,rec2`,
		RunE: recordQueryCmd.RunE, // 复用 recordQueryCmd 的执行逻辑
	}
	cli.AnnotateRuntimeCompatibilityEquivalence(recordQueryCmd, recordListCmd, cli.RuntimeCompatibilityEquivalence{
		ID:       "aitable.record-query-list-v1",
		Reason:   "The compatibility leaf reuses the exact record query handler and flag surface; it only preserves the historical list spelling.",
		Reviewed: true,
	})
	// 复用 recordQueryCmd 的 flags
	copyFlags(recordQueryCmd, recordListCmd, "base-id", "base", "table-id", "record-ids", "field-ids", "filters", "sort", "query", "keyword", "limit", "cursor", "page-size", "all", "page-limit", "view-id")
	_ = recordListCmd.Flags().MarkHidden("keyword")
	recordCmd.AddCommand(recordListCmd)

	// dws aitable record get → 按 recordId 取记录（record query --record-ids 的窄别名，强制必填 record-ids）
	recordGetCmd := &cobra.Command{
		Use:   "get",
		Short: "按 ID 获取记录（record query --record-ids 的便捷别名，单次最多 100 条）",
		Long: `按 recordId 精确获取一条或多条记录。
这是 dws aitable record query --record-ids 的便捷别名；强制 record-ids 必填，未暴露 filters/sort/query/cursor/limit 等查询参数。
如需关键词搜索、筛选、排序、自动翻页，请改用 dws aitable record query 或 dws aitable record list。

--field-ids 同样支持，逗号分隔，单次最多 100 个；用于控制返回字段或显式拉取计算字段。
公式（formula）、查找引用（filterUp）、关联引用（lookup）字段默认不返回值，
需在 --field-ids 中显式指定字段 ID 才会返回。`,
		Example: `  dws aitable record get --base-id BASE_ID --table-id TABLE_ID --record-ids rec1
  dws aitable record get --base-id BASE_ID --table-id TABLE_ID --record-ids rec1,rec2,rec3
  dws aitable record get --base-id BASE_ID --table-id TABLE_ID --record-ids rec1 --field-ids fldFormulaId,fldLookupId`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "record-ids"); err != nil {
				return err
			}
			return recordQueryCmd.RunE(cmd, args)
		},
	}
	DeclareLeafMetadata(recordGetCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "record_get",
				CanonicalPath:  "aitable.record_get",
				CLIPath:        "aitable record get",
				PrimaryCLIPath: "aitable record get",
			},
			Description: "按 recordIds 批量取记录（最多 100）。",
			Interface:   aitableMCPInterface("query_records"),
			Selection: contract.SelectionSpec{
				AgentSummary: "按 recordIds 批量取记录（最多 100）。",
				UseWhen:      []string{"已有 recordId 列表，只需按 ID 取字段值时"},
				AvoidWhen:    []string{"条件筛选/排序/全文搜索用 record query；不要对本命令传 filters"},
				Examples:     []string{"dws aitable record get --base-id <BASE_ID> --table-id <TABLE_ID> --record-ids <ID1,ID2>"},
			},
		},
	})
	copyFlags(recordQueryCmd, recordGetCmd, "base-id", "table-id", "record-ids", "field-ids")
	recordCmd.AddCommand(recordGetCmd)

	// template
	templateSearchCmd.Flags().String("query", "", "模板名称关键词 (必填)")
	templateSearchCmd.Flags().String("keyword", "", "--query alias")
	_ = templateSearchCmd.Flags().MarkHidden("keyword")
	templateSearchCmd.Flags().Int("limit", 0, "每页返回数量。默认 10，最大 30")
	templateSearchCmd.Flags().String("cursor", "", "分页游标。首次请求不传；后续请原样传入上次返回的 nextCursor")
	templateCmd.AddCommand(templateSearchCmd)

	// attachment
	attachmentUploadCmd.Flags().String("base-id", "", "Base ID，可通过 base list 或 base search 获取 (必填)")
	attachmentUploadCmd.Flags().String("file-name", "", "待上传的文件名，必须包含扩展名（如 report.xlsx、photo.png）(必填)")
	attachmentUploadCmd.Flags().Int64("size", 0, "文件大小（字节），必须大于 0 (必填)")
	attachmentUploadCmd.Flags().String("mime-type", "", "文件 MIME type（如 image/png），不传时根据扩展名推断")
	attachmentRemoveCmd.Flags().String("base-id", "", "Base ID (必填)")
	attachmentRemoveCmd.Flags().String("table-id", "", "Table ID (必填)")
	attachmentRemoveCmd.Flags().String("record-id", "", "目标记录 ID (必填)")
	attachmentRemoveCmd.Flags().String("field-id", "", "可选附件字段 ID；单独传入时清空该字段")
	attachmentRemoveCmd.Flags().String("resource-ids", "", "可选附件 resourceId 列表，逗号分隔")
	attachmentCmd.AddCommand(attachmentUploadCmd, attachmentRemoveCmd)

	// view
	viewGetCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	viewGetCmd.Flags().String("table-id", "", "所属 Table ID (必填)")
	viewGetCmd.Flags().String("view-ids", "", "待获取详情的 View ID 列表，逗号分隔，单次最多 10 个；不传则返回全部视图")
	viewCreateCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	viewCreateCmd.Flags().String("table-id", "", "所属 Table ID (必填)")
	viewCreateCmd.Flags().String("view-type", "", "视图类型：Grid、FormDesigner、Gantt、Calendar、Kanban、Gallery (必填)")
	viewCreateCmd.Flags().String("view-sub-type", "", "视图子类型，可选")
	viewCreateCmd.Flags().String("name", "", "视图名称，未传时自动生成")
	viewCreateCmd.Flags().String("desc", "", "视图描述 JSON，如 {\"content\":[]}")
	viewCreateCmd.Flags().String("config", "", "视图配置 JSON（含 visibleFieldIds、filter、sort、group 等）")
	viewUpdateCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	viewUpdateCmd.Flags().String("table-id", "", "所属 Table ID (必填)")
	viewUpdateCmd.Flags().String("view-id", "", "目标 View ID (必填)")
	viewUpdateCmd.Flags().String("name", "", "新的视图名称")
	viewUpdateCmd.Flags().String("desc", "", "新的视图描述 JSON，不修改时省略；如需清空可传 {\"content\":[]}")
	viewUpdateCmd.Flags().String("config", "", "视图配置更新项 JSON（含 visibleFieldIds、filter、sort、group、fieldWidths 等）")
	viewDeleteCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	viewDeleteCmd.Flags().String("table-id", "", "所属 Table ID (必填)")
	viewDeleteCmd.Flags().String("view-id", "", "要删除的 View ID (必填)")

	// view get <attr> 子命令的公共 flag（base-id / table-id / view-id）
	for _, sub := range []*cobra.Command{
		viewGetCardCmd, viewGetTimebarCmd, viewGetAggregateCmd,
		viewGetFilterCmd, viewGetSortCmd, viewGetGroupCmd,
		viewGetVisibleFieldsCmd, viewGetFieldWidthsCmd, viewGetHiddenFieldsCmd,
		viewGetLockCmd, viewGetFrozenColsCmd, viewGetRowHeightCmd, viewGetFillColorRuleCmd,
	} {
		sub.Flags().String("base-id", "", "所属 Base ID (必填)")
		sub.Flags().String("table-id", "", "所属 Table ID (必填)")
		sub.Flags().String("view-id", "", "目标 View ID (必填)")
	}

	// view update <attr> 子命令的公共 flag + typed flag
	for _, sub := range []*cobra.Command{
		viewUpdateCardCmd, viewUpdateTimebarCmd, viewUpdateAggregateCmd,
		viewUpdateFieldWidthsCmd, viewUpdateVisibleFieldsCmd,
		viewUpdateFilterCmd, viewUpdateSortCmd, viewUpdateGroupCmd,
		viewUpdateNameCmd,
		viewUpdateFrozenColsCmd, viewUpdateRowHeightCmd, viewUpdateFillColorRuleCmd,
	} {
		sub.Flags().String("base-id", "", "所属 Base ID (必填)")
		sub.Flags().String("table-id", "", "所属 Table ID (必填)")
		sub.Flags().String("view-id", "", "目标 View ID (必填)")
	}
	// card: Kanban / Gallery 共享 cover-field-id / cover-resize-mode；其他独占字段也都暴露
	viewUpdateCardCmd.Flags().String("cover-field-id", "", "封面字段 ID (Kanban / Gallery 通用)")
	viewUpdateCardCmd.Flags().Bool("no-cover", false, "清除封面 (Kanban / Gallery 通用)；与 --cover-field-id 互斥")
	viewUpdateCardCmd.Flags().String("cover-resize-mode", "", "封面缩放: cover|contain|stretch")
	viewUpdateCardCmd.Flags().Bool("hidden-field-title", false, "隐藏字段名标题 (仅 Kanban)")
	viewUpdateCardCmd.Flags().String("cover-mode", "", "封面模式 (仅 Gallery): none|auto|custom")
	viewUpdateCardCmd.Flags().Bool("display-field-name", false, "是否显示字段名 (仅 Gallery)")
	viewUpdateCardCmd.Flags().String("json", "", "完整 card 子块 JSON，与 typed flag 同时存在时 typed flag 优先")
	// timebar: Gantt 专属
	viewUpdateTimebarCmd.Flags().String("start-field", "", "开始日期字段 ID")
	viewUpdateTimebarCmd.Flags().String("end-field", "", "结束日期字段 ID")
	viewUpdateTimebarCmd.Flags().String("display-field-id", "", "时间条上显示的标题字段 ID")
	viewUpdateTimebarCmd.Flags().String("timeline-scale", "", "时间尺度: year|quarter|month|weeks")
	viewUpdateTimebarCmd.Flags().String("color-configs", "", "颜色规则 JSON 数组：FILTER 固定/条件色或 SINGLE_OPTION 跟随单选字段；完整示例见本命令 help")
	viewUpdateTimebarCmd.Flags().Bool("official-holiday", false, "是否标注法定节假日")
	viewUpdateTimebarCmd.Flags().String("json", "", "完整 ganttTimebar 子块 JSON")
	// aggregate: Grid 专属
	viewUpdateAggregateCmd.Flags().String("field-id", "", "单字段 ID（配合 --action 写入单个聚合）")
	viewUpdateAggregateCmd.Flags().String("action", "", "聚合 action: SUM|AVG|MAX|MIN|MEDIAN|RANGE|...（配合 --field-id）")
	viewUpdateAggregateCmd.Flags().String("clear-field-id", "", "清除聚合的字段 ID 列表 (CSV)")
	viewUpdateAggregateCmd.Flags().String("json", "", "完整 aggregate map JSON")
	// field-widths: Grid 专属
	viewUpdateFieldWidthsCmd.Flags().String("field-id", "", "单字段 ID（配合 --width）")
	viewUpdateFieldWidthsCmd.Flags().Int("width", 0, "字段列宽（配合 --field-id）")
	viewUpdateFieldWidthsCmd.Flags().String("json", "", "完整 fieldWidths map JSON")
	// visible-fields: 通用
	viewUpdateVisibleFieldsCmd.Flags().String("field-ids", "", "可见字段 ID 列表 (CSV)，整组替换原有顺序")
	viewUpdateVisibleFieldsCmd.Flags().String("json", "", "可见字段 ID 数组 JSON")
	// filter / sort / group: 仅 --json
	viewUpdateFilterCmd.Flags().String("json", "", "filter 数组 JSON；实体值使用结构化稳定身份或 entityName，日期保留 operator 专用 offset/timestamp JSON 类型 (必填)")
	viewUpdateSortCmd.Flags().String("json", "", "sort 数组 JSON")
	viewUpdateGroupCmd.Flags().String("json", "", "group 数组 JSON")
	// name
	viewUpdateNameCmd.Flags().String("name", "", "新视图名称 (必填)")
	// frozen-cols / row-height / fill-color-rule typed flags
	viewUpdateFrozenColsCmd.Flags().Int("count", 0, "冻结列数（>=0；0 表示取消冻结）(必填)")
	viewUpdateRowHeightCmd.Flags().Int("cell-height", 0, "单元格高度（像素），合法档位 32 / 56 / 88 / 128 (必填)")
	viewUpdateFillColorRuleCmd.Flags().String("json", "", "conditionalFormats JSON 数组（整组替换；传 [] 清空）(必填)")
	// view lock / view duplicate（顶层独立子命令）
	viewLockCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	viewLockCmd.Flags().String("table-id", "", "所属 Table ID (必填)")
	viewLockCmd.Flags().String("view-id", "", "目标 View ID (必填)")
	viewLockCmd.Flags().Bool("off", false, "解锁视图（不传则锁定）")
	viewDuplicateCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	viewDuplicateCmd.Flags().String("table-id", "", "所属 Table ID (必填)")
	viewDuplicateCmd.Flags().String("view-id", "", "源 View ID (必填)")
	viewDuplicateCmd.Flags().String("new-name", "", "新视图名称（不传则由 server 默认命名）")

	viewCmd.AddCommand(
		viewGetCmd, viewCreateCmd,
		viewUpdateCmd, viewDeleteCmd,
		viewLockCmd, viewDuplicateCmd,
	)

	// dws aitable view list → dws aitable view get (别名命令)
	viewListCmd := &cobra.Command{
		Use:   "list",
		Short: "获取视图信息（dws aitable view get 的别名）",
		Long: `批量获取指定 Table 下的视图配置（含 viewId、viewName、type、filter、sort、group、visibleFieldIds、fieldWidths 等）。
这是 dws aitable view get 的便捷别名，两个命令完全等价；不传 --view-ids 时返回当前表全部视图。`,
		Example: `  dws aitable view list --base-id BASE_ID --table-id TABLE_ID
  dws aitable view list --base-id BASE_ID --table-id TABLE_ID --view-ids viw1,viw2`,
		RunE: viewGetCmd.RunE,
	}
	DeclareLeafMetadata(viewListCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "view_list",
				CanonicalPath:  "aitable.view_list",
				CLIPath:        "aitable view list",
				PrimaryCLIPath: "aitable view list",
			},
			Description: "列出或获取视图配置。",
			Interface:   aitableMCPInterface("get_views"),
			Selection: contract.SelectionSpec{
				AgentSummary: "列出或获取视图配置。",
				UseWhen:      []string{"需要枚举视图或读取视图配置时"},
				AvoidWhen:    []string{"表单视图列表可用 form list；创建视图用 view create"},
				Examples:     []string{"dws aitable view list --base-id <BASE_ID> --table-id <TABLE_ID>"},
			},
		},
	})
	copyFlags(viewGetCmd, viewListCmd, "base-id", "table-id", "view-ids")
	viewCmd.AddCommand(viewListCmd)

	// form
	formListCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	formListCmd.Flags().String("table-id", "", "所属 Table ID (必填)")
	formGetCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	formGetCmd.Flags().String("table-id", "", "所属 Table ID (必填)")
	formGetCmd.Flags().String("view-id", "", "目标表单视图 ID (必填)")
	formCreateCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	formCreateCmd.Flags().String("table-id", "", "所属 Table ID (必填)")
	formCreateCmd.Flags().String("name", "", "新表单名称 (必填)")
	formCreateCmd.Flags().String("description", "", "表单描述")
	formCreateCmd.Flags().String("allow-many-times", "", "是否允许同一填写人重复提交 (true/false)")
	formCreateCmd.Flags().String("submit-message", "", "提交成功后展示的提示文案")
	formDeleteCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	formDeleteCmd.Flags().String("table-id", "", "所属 Table ID (必填)")
	formDeleteCmd.Flags().String("view-id", "", "目标表单视图 ID（通过 form list 获取）(必填)")
	formUpdateCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	formUpdateCmd.Flags().String("table-id", "", "所属 Table ID (必填)")
	formUpdateCmd.Flags().String("view-id", "", "目标表单视图 ID (必填)")
	formUpdateCmd.Flags().String("title", "", "表单标题（与 --name 等价，二选一）")
	formUpdateCmd.Flags().String("name", "", "表单标题（与 --title 等价）")
	formUpdateCmd.Flags().String("description", "", i18n.T("填写页说明。更新标题时省略则保留原值，随有效标题传空字符串只清空填写页说明"))
	formUpdateCmd.Flags().Bool("clear-description", false, i18n.T("显式清除填写页及已有分享配置的说明，与 --description 互斥"))
	// form questions create/delete keep the same flag surface as field create/delete,
	// but must not share flag pointers: field create ParamDecl annotates --fields as
	// required+array, and sharing would leak that into form_questions_create and break
	// merge-base schema-compatibility (fields was optional / no interface_type there).
	formQuestionsCreateCmd.Flags().String("base-id", "", "Base ID（通过 base list 获取）(必填)")
	declareAitableCreateWaitFlags(formQuestionsCreateCmd)
	formQuestionsCreateCmd.Flags().String("table-id", "", "Table ID（通过 base get 获取）(必填)")
	formQuestionsCreateCmd.Flags().String("fields", "", "待新增字段列表 JSON 数组，至少包含 1 个字段，单次最多 15 个。系统会按数组顺序依次创建，返回结果顺序与入参保持一致，并逐项标明成功/失败状态。若是单个字段可直接使用 --name/--type/--config")
	formQuestionsCreateCmd.Flags().String("name", "", "要创建的单字段名称（与 --type 配合使用，替代 --fields）")
	formQuestionsCreateCmd.Flags().String("field-name", "", "--name 的别名（兼容 LLM 常见误用）")
	_ = formQuestionsCreateCmd.Flags().MarkHidden("field-name")
	formQuestionsCreateCmd.Flags().String("type", "", "要创建的单字段类型（需要配合 --name，参考 table create 的内置类型）")
	formQuestionsCreateCmd.Flags().String("field-type", "", "--type 的别名（兼容 LLM 常见误用）")
	_ = formQuestionsCreateCmd.Flags().MarkHidden("field-type")
	formQuestionsCreateCmd.Flags().String("config", "", "单字段的额外配置 JSON（如 options，配合 --name/--type 使用）")
	formQuestionsCreateCmd.Flags().String("ai-config", "", "单字段 AI 配置 JSON（如 outputType/prompt，配合 --name/--type 使用）")
	formQuestionsDeleteCmd.Flags().String("base-id", "", "Base ID（通过 base list 获取）(必填)")
	formQuestionsDeleteCmd.Flags().String("table-id", "", "Table ID（通过 base get 获取）(必填)")
	formQuestionsDeleteCmd.Flags().String("field-id", "", "待删除字段 ID（通过 table get 获取）(必填)")
	formFieldListCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	formFieldListCmd.Flags().String("table-id", "", "所属 Table ID (必填)")
	formFieldListCmd.Flags().String("view-id", "", "目标表单视图 ID (必填)")
	formFieldListCmd.Flags().String("purpose", "", i18n.T("fill 按填写资格读取填写模型；省略沿用管理列表"))
	formFieldHideCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	formFieldHideCmd.Flags().String("table-id", "", "所属 Table ID (必填)")
	formFieldHideCmd.Flags().String("view-id", "", "目标表单视图 ID (必填)")
	formFieldHideCmd.Flags().String("field-id", "", "目标字段 ID (必填)")
	formFieldHideCmd.Flags().String("hidden", "", "true 隐藏字段，false 显示字段")
	formShareGetCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	formShareGetCmd.Flags().String("table-id", "", "所属 Table ID (必填)")
	formShareGetCmd.Flags().String("view-id", "", "目标表单视图 ID (必填)")
	formShareURLCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	formShareURLCmd.Flags().String("table-id", "", "所属 Table ID (必填)")
	formShareURLCmd.Flags().String("view-id", "", "目标表单视图 ID (必填)")
	formShareURLCmd.Flags().String("qr-file", "", "二维码 PNG 输出相对路径，不覆盖已有文件")
	formShareUpdateCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	formShareUpdateCmd.Flags().String("table-id", "", "所属 Table ID (必填)")
	formShareUpdateCmd.Flags().String("view-id", "", "目标表单视图 ID (必填)")
	formShareUpdateCmd.Flags().String("enabled", "", "分享开关：true 开启，false 关闭")
	formShareUpdateCmd.Flags().Int("auth-type-code", 0, "授权类型 code：0 企业内成员，1 钉钉用户，2 指定成员，6 免登录，3/4/5 为教育业务")
	formShareUpdateCmd.Flags().String("auth-data", "", "指定成员：当前组织 userId，逗号分隔，1-100 人；不接受内部 uid；非指定成员模式可显式传空字符串清除残留授权，未传保持原值")
	formShareUpdateCmd.Flags().Int("submit-times-limit", 0, "所有人合计提交次数上限，0 通常表示不限制")
	formShareUpdateCmd.Flags().Int("submit-times-user-limit", 0, i18n.T("单用户频率：0 不限，1 总次数，2 每日，3 每收集期，4 每周，5 双周，6 每月，7 每季度"))
	formShareUpdateCmd.Flags().Int("submit-times-user-limit-count", 0, i18n.T("对应区间每人可提交的次数，非负整数；0 清除限制并将频率设为 0，省略保留"))
	formShareUpdateCmd.Flags().Int64("form-start-time", 0, "表单生效时间，毫秒时间戳")
	formShareUpdateCmd.Flags().Int64("form-end-time", 0, "表单失效时间，毫秒时间戳")
	formShareUpdateCmd.Flags().String("form-start-at", "", "表单生效时间，带时区的 RFC3339（如 2026-09-22T09:00:00+08:00）")
	formShareUpdateCmd.Flags().String("form-end-at", "", "表单失效时间，带时区的 RFC3339（如 2026-09-22T18:00:00+08:00）")
	formShareUpdateCmd.Flags().String("form-name", "", "分享表单名称；新建表单首次开启分享时传入已知标题")
	formShareUpdateCmd.Flags().String("form-desc", "", "分享表单描述")
	formShareUpdateCmd.Flags().String("anonymous-submit", "", "是否匿名提交（不同于免登录）；免登录时必须为 true：true 或 false")
	formShareUpdateCmd.Flags().String("load-last-submit", "", "是否允许提交后查看/修改；免登录时必须为 false：true 或 false")
	formShareUpdateCmd.Flags().Int("submit-record-view-mode", 0, "提交后查看范围：0 最近一次，1 全部历史")
	formShareUpdateCmd.Flags().String("reply-notice", "", "有人填写后是否通知分享人：true 或 false")
	formShareUpdateCmd.Flags().String("share-uid-list", "", "回复通知接收人的 userId，逗号分隔，最多 100 人；空字符串清除")
	formShareUpdateCmd.Flags().String("form-cover", "", FormCoverURLDescription)
	formShareUpdateCmd.Flags().String("form-cover-file", "", "本地 PNG/JPEG/GIF 图片，最大 10 MiB；上传后同步页面与分享卡片")
	formShareUpdateCmd.Flags().String("form-cover-resource-id", "", FormCoverResourceDescription)
	formShareUpdateCmd.MarkFlagsMutuallyExclusive("form-cover", "form-cover-file", "form-cover-resource-id")
	formShareUpdateCmd.MarkFlagsMutuallyExclusive("form-start-time", "form-start-at")
	formShareUpdateCmd.MarkFlagsMutuallyExclusive("form-end-time", "form-end-at")
	// RunE checks explicit presence, so empty strings can clear optional values.
	corecmd.AnnotateConstraints(formShareUpdateCmd, []corecmd.Constraint{{
		Kind:         corecmd.AtLeastOne,
		PresenceOnly: true,
		Flags: []string{
			"enabled", "auth-type-code", "auth-data", "submit-times-limit", "submit-times-user-limit", "submit-times-user-limit-count",
			"form-start-time", "form-end-time", "form-name", "form-desc", "anonymous-submit",
			"form-start-at", "form-end-at", "load-last-submit", "reply-notice", "share-uid-list",
			"submit-record-view-mode", "form-cover", "form-cover-file", "form-cover-resource-id",
		},
	}, {Kind: corecmd.MutuallyExclusive, Flags: []string{"form-cover", "form-cover-file", "form-cover-resource-id"}},
		{Kind: corecmd.MutuallyExclusive, Flags: []string{"form-start-time", "form-start-at"}},
		{Kind: corecmd.MutuallyExclusive, Flags: []string{"form-end-time", "form-end-at"}}})
	formShareNotifyCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	formShareNotifyCmd.Flags().String("table-id", "", "所属 Table ID (必填)")
	formShareNotifyCmd.Flags().String("view-id", "", "目标表单视图 ID (必填)")
	formShareNotifyCmd.Flags().String("recipients", "", "当前组织内接收催填通知的 userId，逗号分隔，1-100 人，由 MCP 按实际成员去重 (必填)")
	formShareNotifyCmd.Flags().String("send-chat", "", "是否发送聊天消息 (true/false)")
	formShareNotifyCmd.Flags().String("send-card", "", "是否通过钉钉文档发送卡片 (true/false)")
	formShareNotifyCmd.Flags().String("send-todo", "", "是否创建待办 (true/false)")
	formShareNotifyCmd.Flags().String("send-work-notice", "", "是否发送工作通知 (true/false)")
	formSubmitCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	formSubmitCmd.Flags().String("table-id", "", "所属 Table ID (必填)")
	formSubmitCmd.Flags().String("view-id", "", "已开启分享的表单视图 ID (必填)")
	formSubmitCmd.Flags().String("value", "", AitableFormSubmitValueDescription+"（必填）")
	formSubmitCmd.Flags().String("client-token", "", i18n.T("原请求键，能力可用时发送前保存，结果不明时复用"))
	formFieldCmd.AddCommand(formFieldListCmd, formFieldUpdateCmd, formFieldHideCmd)
	formShareCmd.AddCommand(formShareGetCmd, formShareUpdateCmd, formShareNotifyCmd)
	formQuestionsCmd.AddCommand(formQuestionsCreateCmd, formQuestionsDeleteCmd)
	formCmd.AddCommand(formListCmd, formGetCmd, formCreateCmd, formDeleteCmd, formUpdateCmd, formSubmitCmd, newAitableFormSubmissionResultCommand(), newAitableFormSubmissionsCommand(), formFieldCmd, formShareCmd, formQuestionsCmd)

	// workflow
	workflowCreateCmd.Flags().String("base-id", "", "目标 Base ID (必填)")
	workflowCreateCmd.Flags().String("dsl", "", "workflow-dsl/v1 JSON 对象；支持内联 JSON、@文件路径或 - 从 stdin 读取 (必填)")
	workflowCreateCmd.Flags().String("locale", "", "请求语言，例如 zh-CN 或 zh_CN (可选)")
	workflowUpdateCmd.Flags().String("base-id", "", "目标 Base ID (必填)")
	workflowUpdateCmd.Flags().String("workflow-id", "", "目标工作流 ID (必填)")
	workflowUpdateCmd.Flags().String("dsl", "", "workflow-dsl/v1 JSON 对象；支持内联 JSON、@文件路径或 - 从 stdin 读取 (必填)")
	workflowUpdateCmd.Flags().String("locale", "", "请求语言，例如 zh-CN 或 zh_CN (可选)")
	workflowEnableCmd.Flags().String("base-id", "", "目标 Base ID (必填)")
	workflowEnableCmd.Flags().String("workflow-id", "", "目标工作流 ID (必填)")
	workflowDisableCmd.Flags().String("base-id", "", "目标 Base ID (必填)")
	workflowDisableCmd.Flags().String("workflow-id", "", "目标工作流 ID (必填)")
	workflowGetCmd.Flags().String("base-id", "", "目标 Base ID (必填)")
	workflowGetCmd.Flags().String("workflow-id", "", "目标工作流 ID (必填)")
	workflowListCmd.Flags().String("base-id", "", "目标 Base ID (必填)")
	workflowListCmd.Flags().Int("limit", 0, "分页大小 [1, 100]，不传走服务端默认 20")
	workflowListCmd.Flags().Int("offset", 0, "分页偏移量，>= 0，不传走服务端默认 0")
	workflowCmd.AddCommand(
		workflowEditExampleCmd, workflowCreateCmd, workflowUpdateCmd,
		workflowEnableCmd, workflowDisableCmd,
		workflowRunCmd, workflowHistoryCmd,
		workflowGetCmd, workflowListCmd,
	)

	// dashboard
	dashboardGetCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	dashboardGetCmd.Flags().String("dashboard-id", "", "目标 Dashboard ID（通过 base get 获取）(必填)")
	dashboardCreateCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	dashboardCreateCmd.Flags().String("config", "", "Dashboard 配置 JSON，结构参考 dashboard config-example。可用 --name 替代来快速创建空看板")
	dashboardCreateCmd.Flags().String("name", "", "新仪表盘名称（替代 --config 简化版创建空看板）")
	dashboardUpdateCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	dashboardUpdateCmd.Flags().String("dashboard-id", "", "目标 Dashboard ID (必填)")
	dashboardUpdateCmd.Flags().String("config", "", "Dashboard 配置更新项 JSON。可选，若只需改名可以用 --name 代替")
	dashboardUpdateCmd.Flags().String("name", "", "要修改的新看板名称（替代 --config 简化操作）")
	dashboardDeleteCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	dashboardDeleteCmd.Flags().String("dashboard-id", "", "目标 Dashboard ID (必填)")
	dashboardDeleteCmd.Flags().String("reason", "", "删除原因")
	dashboardArrangeCmd.Flags().String("expected-layout-fingerprint", "", "本次真实预览的 source 摘要；变化时停止，非原子 CAS")
	dashboardArrangeCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	dashboardArrangeCmd.Flags().String("dashboard-id", "", "目标 Dashboard ID (必填)")
	dashboardArrangeCmd.Flags().Bool("is-app-mode", false, "可选，只读的应用模式上下文；仅在确认目标属于应用模式时传 true，强制按 V2 48 列对齐；不传时按已验证的 schemaVersion 选择列数")
	dashboardShareGetCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	dashboardShareGetCmd.Flags().String("dashboard-id", "", "目标 Dashboard ID (必填)")
	dashboardShareUpdateCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	dashboardShareUpdateCmd.Flags().String("dashboard-id", "", "目标 Dashboard ID (必填)")
	dashboardShareUpdateCmd.Flags().String("enabled", "", "分享开关：true 开启，false 关闭 (必填)")
	dashboardShareUpdateCmd.Flags().String("share-type", "", "分享类型：PUBLIC 或 ORG（enabled=true 时生效）")
	dashboardShareUpdateCmd.Flags().Bool("allow-back-to-doc", false, "是否允许从分享页返回源 AI 表格（仅在显式传参时生效）")
	dashboardShareCmd.AddCommand(dashboardShareGetCmd, dashboardShareUpdateCmd)
	dashboardCmd.AddCommand(
		dashboardConfigExampleCmd, dashboardGetCmd,
		dashboardCreateCmd, dashboardUpdateCmd, dashboardDeleteCmd,
		dashboardArrangeCmd,
		dashboardShareCmd,
	)

	// chart
	chartGetCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	chartGetCmd.Flags().String("dashboard-id", "", "所属 Dashboard ID (必填)")
	chartGetCmd.Flags().String("chart-id", "", "目标 Chart ID（通过 dashboard get 获取）(必填)")
	chartCreateCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	chartCreateCmd.Flags().String("dashboard-id", "", "所属 Dashboard ID (必填)")
	chartCreateCmd.Flags().String("config", "", "图表配置 JSON，结构参考 chart widgets-example (必填)")
	chartCreateCmd.Flags().String("layout", "", "图表布局 JSON，如 {\"x\":0,\"y\":0,\"w\":6,\"h\":4} (必填)")
	chartCreateCmd.Flags().Bool("is-app-mode", false, "只读应用模式上下文：仅已确认应用模式时传 --is-app-mode=true，强制按 48 列校验；不写入图表配置")
	chartCreateCmd.Flags().String("component-contract-version", "", "可选，显式绑定当前 MCP contracts.version；写前只读确认版本和类型支持，旧 MCP 不支持时停止，不自动降级")
	chartUpdateCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	chartUpdateCmd.Flags().String("dashboard-id", "", "所属 Dashboard ID (必填)")
	chartUpdateCmd.Flags().String("chart-id", "", "目标 Chart ID (必填)")
	chartUpdateCmd.Flags().String("config", "", "图表配置 JSON (必填)")
	chartUpdateCmd.Flags().String("layout", "", "图表布局更新 JSON")
	chartUpdateCmd.Flags().Bool("is-app-mode", false, "只读应用模式上下文：仅已确认应用模式且更新 layout 时传 --is-app-mode=true，强制按 48 列校验；不写入图表配置")
	chartUpdateCmd.Flags().String("component-contract-version", "", "可选，显式绑定当前 MCP contracts.version；写前只读确认版本和类型支持，旧 MCP 不支持时停止，不自动降级")
	chartDeleteCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	chartDeleteCmd.Flags().String("dashboard-id", "", "所属 Dashboard ID (必填)")
	chartDeleteCmd.Flags().String("chart-id", "", "目标 Chart ID (必填)")
	chartDeleteCmd.Flags().String("reason", "", "本地命令审计备注，不发送给 MCP")
	chartShareGetCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	chartShareGetCmd.Flags().String("dashboard-id", "", "所属 Dashboard ID (必填)")
	chartShareGetCmd.Flags().String("chart-id", "", "目标 Chart ID (必填)")
	chartShareUpdateCmd.Flags().String("base-id", "", "所属 Base ID (必填)")
	chartShareUpdateCmd.Flags().String("dashboard-id", "", "所属 Dashboard ID (必填)")
	chartShareUpdateCmd.Flags().String("chart-id", "", "目标 Chart ID (必填)")
	chartShareUpdateCmd.Flags().String("enabled", "", "分享开关：true 开启，false 关闭 (必填)")
	chartShareUpdateCmd.Flags().String("share-type", "", "分享类型：PUBLIC 或 ORG（enabled=true 时生效）")
	chartShareUpdateCmd.Flags().Bool("allow-back-to-doc", false, "是否允许从分享页返回源 AI 表格（仅在显式传参时生效）")
	chartShareCmd.AddCommand(chartShareGetCmd, chartShareUpdateCmd)
	chartCmd.AddCommand(
		chartWidgetsExampleCmd, chartGetCmd,
		chartCreateCmd, chartUpdateCmd, chartDeleteCmd,
		chartShareCmd,
	)
	newAitableImprovementLeaves(fieldCmd, dashboardCmd, chartCmd)

	// export
	exportDataCmd.Flags().String("base-id", "", "Base ID (必填)")
	exportDataCmd.Flags().String("scope", "", "导出范围：all（整个 Base）、table（指定数据表）、view（指定视图）")
	exportDataCmd.Flags().String("export-format", "", "导出格式：excel、attachment、excel_and_attachment、excel_with_inline_images")
	exportDataCmd.Flags().String("task-id", "", "已有导出任务 ID，传入后继续等待（不要同时提供 scope/export-format/table-id/view-id）")
	exportDataCmd.Flags().String("table-id", "", "Table ID，scope=table 或 scope=view 时必填")
	exportDataCmd.Flags().String("view-id", "", "View ID，scope=view 时必填")
	exportDataCmd.Flags().Int("timeout-ms", 0, "单次等待超时（毫秒）；未指定时默认使用网关安全的 5000ms 并按 --timeout 预算自动续等，显式指定时按单次等待执行（最大 30000）")
	exportCmd.AddCommand(exportDataCmd)

	// import
	importUploadCmd.Flags().String("base-id", "", "Base ID (必填)")
	importUploadCmd.Flags().String("file-name", "", "文件名，须带扩展名，如 data.xlsx (必填)")
	importUploadCmd.Flags().Int64("file-size", 0, "文件大小（字节数）(必填)")
	importUploadCmd.Flags().StringSlice("table-names", nil, "可选，指定要导入的 Sheet 名称列表（逗号分隔）；不传则导入文件内所有 Sheet")
	importDataCmd.Flags().String("import-id", "", "prepare_import_upload 返回的 importId (必填)")
	importDataCmd.Flags().String("table-id", "", "目标数据表 ID。传入后数据将作为新行追加到该表中；不传则默认新建表导入")
	importDataCmd.Flags().Int("timeout", 0, "最长等待时间（秒），默认且推荐使用最大值 30")
	importDataCmd.Flags().Int("header-row", 0, "表头所在行号（从 1 开始），数据从 headerRow 的下一行开始读取。不传则自动识别表头行")
	importDataCmd.Flags().String("src-sheet-name", "", "源文件中的 Sheet 名称。多 Sheet 文件时指定从哪个 Sheet 导入数据。不传则默认使用第一个 Sheet")
	importDataCmd.Flags().String("field-mapping", "", "字段映射关系 JSON 对象。key 为目标表的字段名，value 为源文件中的列名。不传则按列名自动匹配")
	importCmd.AddCommand(importUploadCmd, importDataCmd)

	// advperm: 高级权限 / 角色
	advpermEnableCmd.Flags().String("base-id", "", "目标 Base ID (必填)")
	advpermDisableCmd.Flags().String("base-id", "", "目标 Base ID (必填)")
	advpermRoleListCmd.Flags().String("base-id", "", "目标 Base ID (必填)")
	advpermRoleGetCmd.Flags().String("base-id", "", "目标 Base ID (必填)")
	advpermRoleGetCmd.Flags().String("role-id", "", "目标角色 ID (字符串形态的 long 数字) (必填)")
	advpermRoleCreateCmd.Flags().String("base-id", "", "目标 Base ID (必填)")
	advpermRoleCreateCmd.Flags().String("name", "", "角色名称 (必填)")
	advpermRoleCreateCmd.Flags().String("role-type", "", "角色类型 (留空由下游决定默认值，如 custom)")
	advpermRoleCreateCmd.Flags().String("flow-type", "", "流程类型 (按业务需要填写，留空表示无流程绑定)")
	advpermRoleCreateCmd.Flags().String("sub-roles", "", "子角色配置 JSON 数组：[{targetId,targetType,authLevel,appId?,config?}]")
	advpermRoleUpdateCmd.Flags().String("base-id", "", "目标 Base ID (必填)")
	advpermRoleUpdateCmd.Flags().String("role-id", "", "目标自定义角色 ID (必填，系统角色禁止更新)")
	advpermRoleUpdateCmd.Flags().String("name", "", "新角色名称 (可选，不传不修改)")
	advpermRoleUpdateCmd.Flags().String("role-type", "", "角色类型 (可选)")
	advpermRoleUpdateCmd.Flags().String("flow-type", "", "流程类型 (可选)")
	advpermRoleUpdateCmd.Flags().String("sub-roles", "", "子角色配置 JSON 数组，PATCH 语义：按 (targetId,targetType) 合并入现有 subRoles，未提及的 sub 保留")
	advpermRoleDeleteCmd.Flags().String("base-id", "", "目标 Base ID (必填)")
	advpermRoleDeleteCmd.Flags().String("role-id", "", "目标自定义角色 ID（系统角色禁删） (必填)")
	advpermCmd.AddCommand(
		advpermEnableCmd, advpermDisableCmd,
		advpermRoleListCmd, advpermRoleGetCmd,
		advpermRoleCreateCmd, advpermRoleUpdateCmd,
		advpermRoleDeleteCmd,
		advpermRoleMembersAddCmd, advpermRoleMembersUpdateCmd,
		advpermRoleCopyCmd, advpermRoleQueryUserCmd,
	)

	// section
	sectionCreateCmd.Flags().String("base-id", "", "Base ID (必填)")
	sectionCreateCmd.Flags().String("name", "", "文件夹名称 (必填)")
	sectionCreateCmd.Flags().String("parent-section-id", "", "父文件夹 ID；不传或空字符串表示创建在 Base 根目录下")
	sectionCreateCmd.Flags().Int("index", -1, "在父文件夹下的目标位置（0-based）；不传则追加到末尾")
	sectionRenameCmd.Flags().String("base-id", "", "Base ID (必填)")
	sectionRenameCmd.Flags().String("section-id", "", "目标文件夹 ID (必填)")
	sectionRenameCmd.Flags().String("new-name", "", "新的文件夹名称 (必填)")
	sectionDeleteCmd.Flags().String("base-id", "", "Base ID (必填)")
	sectionDeleteCmd.Flags().String("section-id", "", "目标文件夹 ID (必填)")
	sectionReorderCmd.Flags().String("base-id", "", "Base ID (必填)")
	sectionReorderCmd.Flags().String("section-id", "", "目标文件夹 ID (必填)")
	sectionReorderCmd.Flags().Int("target-index", -1, "目标位置（0-based）(必填)")
	sectionListEmptyCmd.Flags().String("base-id", "", "Base ID (必填)")
	sectionListNodesCmd.Flags().String("base-id", "", "Base ID (必填)")
	sectionMoveNodeCmd.Flags().String("base-id", "", "Base ID (必填)")
	sectionMoveNodeCmd.Flags().String("node-id", "", "要移动的节点 ID，可以是文件夹、AI表格、表单视图、仪表盘、文档或查询视图 (必填)")
	sectionMoveNodeCmd.Flags().String("new-parent-section-id", "", "目标父文件夹 ID；空字符串表示移到 Base 根目录 (必填)")
	sectionMoveNodeCmd.Flags().Int("target-index", -1, "Base 内节点的全局位置（0-based）；不传则不调整")
	sectionCmd.AddCommand(
		sectionCreateCmd, sectionRenameCmd, sectionDeleteCmd,
		sectionReorderCmd, sectionListEmptyCmd, sectionListNodesCmd,
		sectionMoveNodeCmd,
	)

	// ── datasource: 数据源同步管理 ──────────────────────────────

	datasourceCmd := newGroupCommand(&cobra.Command{Use: "datasource", Short: "数据源同步管理", RunE: groupRunE})

	datasourceGetConfigCmd := &cobra.Command{
		Use:     "get-config",
		Short:   "获取数据源表同步配置",
		Example: `  dws aitable datasource get-config --base-id BASE_ID --table-id TABLE_ID`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			return callAitableToolContext(cmd.Context(), "get_datasource_config", map[string]any{
				"baseId":  baseID,
				"tableId": mustGetFlag(cmd, "table-id"),
			})
		},
	}
	DeclareLeafMetadata(datasourceGetConfigCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "datasource_get_config",
				CanonicalPath:  "aitable.datasource_get_config",
				CLIPath:        "aitable datasource get-config",
				PrimaryCLIPath: "aitable datasource get-config",
			},
			Description: "获取数据源表的同步配置信息。",
			Interface:   aitableMCPInterface("get_datasource_config"),
			Selection: contract.SelectionSpec{
				AgentSummary: "获取数据源表的同步配置信息。",
				UseWhen:      []string{"查看已有数据源表的配置详情时"},
				AvoidWhen:    []string{"更新配置用 datasource update；查询同步状态用 datasource sync-status"},
				Examples:     []string{"dws aitable datasource get-config --base-id <BASE_ID> --table-id <TABLE_ID>"},
			},
		},
	})
	datasourceGetConfigCmd.Flags().String("base-id", "", "Base ID (必填)")
	datasourceGetConfigCmd.Flags().String("table-id", "", "数据源表 ID (必填)")

	datasourceListSourcesCmd := &cobra.Command{
		Use:     "list-sources",
		Short:   "列出可用数据源来源",
		Example: `  dws aitable datasource list-sources --base-id BASE_ID --datasource-type OA`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "datasource-type"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			return callAitableToolContext(cmd.Context(), "list_datasource_sources", map[string]any{
				"baseId":         baseID,
				"datasourceType": mustGetFlag(cmd, "datasource-type"),
			})
		},
	}
	DeclareLeafMetadata(datasourceListSourcesCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "datasource_list_sources",
				CanonicalPath:  "aitable.datasource_list_sources",
				CLIPath:        "aitable datasource list-sources",
				PrimaryCLIPath: "aitable datasource list-sources",
			},
			Description: "列出指定 Base 下可用的数据源条目。",
			Interface:   aitableMCPInterface("list_datasource_sources"),
			Selection: contract.SelectionSpec{
				AgentSummary: "列出指定 Base 下可用的数据源条目（OA 审批模板等）。",
				UseWhen:      []string{"创建或更新数据源前需要查看可用来源时"},
				AvoidWhen:    []string{"获取字段结构用 datasource get-fields"},
				Examples:     []string{"dws aitable datasource list-sources --base-id <BASE_ID> --datasource-type OA"},
			},
		},
	})
	datasourceListSourcesCmd.Flags().String("base-id", "", "Base ID (必填)")
	datasourceListSourcesCmd.Flags().String("datasource-type", "", "数据源类型，目前支持 OA (必填)")

	validateJSONObject := func(flag, raw string) error {
		var v any
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return fmt.Errorf("--%s must be a valid JSON object: %w", flag, err)
		}
		if _, ok := v.(map[string]any); !ok {
			return fmt.Errorf("--%s must be a JSON object, got %T", flag, v)
		}
		return nil
	}
	validateAutoSyncSetting := func(raw string) error {
		return validateJSONObject("auto-sync-setting", raw)
	}

	datasourceGetFieldsCmd := &cobra.Command{
		Use:     "get-fields",
		Short:   "获取数据源可同步字段列表",
		Example: `  dws aitable datasource get-fields --base-id BASE_ID --datasource-type OA --source-config '{"processCode":"PROC-XXXX","name":"采购申请","dataType":"recent_time","recentDays":"30d","iconUrl":"https://example.com/icon.png","url":"https://example.com/oa"}'`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "datasource-type", "source-config"); err != nil {
				return err
			}
			if err := validateJSONObject("source-config", mustGetFlag(cmd, "source-config")); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			return callAitableToolContext(cmd.Context(), "get_datasource_fields", map[string]any{
				"baseId":         baseID,
				"datasourceType": mustGetFlag(cmd, "datasource-type"),
				"sourceConfig":   mustGetFlag(cmd, "source-config"),
			})
		},
	}
	DeclareLeafMetadata(datasourceGetFieldsCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "datasource_get_fields",
				CanonicalPath:  "aitable.datasource_get_fields",
				CLIPath:        "aitable datasource get-fields",
				PrimaryCLIPath: "aitable datasource get-fields",
			},
			Description: "获取指定数据源来源的可同步字段列表。",
			Interface:   aitableMCPInterface("get_datasource_fields"),
			Selection: contract.SelectionSpec{
				AgentSummary: "获取指定数据源来源的可同步字段列表（字段 ID/名称/类型/是否主键）。",
				UseWhen:      []string{"创建或更新数据源前需要查看来源的字段结构时（当前仅支持全量同步）"},
				AvoidWhen:    []string{"列出可用来源用 datasource list-sources"},
				Examples:     []string{`dws aitable datasource get-fields --base-id <BASE_ID> --datasource-type OA --source-config '{"processCode":"PROC-XXXX","name":"采购申请","dataType":"recent_time","recentDays":"30d","iconUrl":"https://example.com/icon.png","url":"https://example.com/oa"}'`},
			},
		},
	})
	datasourceGetFieldsCmd.Flags().String("base-id", "", "Base ID (必填)")
	datasourceGetFieldsCmd.Flags().String("datasource-type", "", "数据源类型，目前支持 OA (必填)")
	datasourceGetFieldsCmd.Flags().String("source-config", "", "源配置 JSON 字符串，需含 processCode、name、iconUrl、url、dataType 及对应时间字段 (必填)")

	datasourceCreateCmd := &cobra.Command{
		Use:     "create",
		Short:   "创建数据源表并触发首次同步",
		Example: `  dws aitable datasource create --base-id BASE_ID --datasource-type OA --source-config '{"processCode":"PROC-XXXX","name":"采购申请","dataType":"recent_time","recentDays":"30d","iconUrl":"https://example.com/icon.png","url":"https://example.com/oa"}'`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("field-ids") {
				return apperrors.NewValidation("--field-ids 不受支持：当前数据源仅支持全量同步，请移除此参数")
			}
			if err := validateRequiredFlags(cmd, "datasource-type", "source-config"); err != nil {
				return err
			}
			if err := validateJSONObject("source-config", mustGetFlag(cmd, "source-config")); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			auto, _ := cmd.Flags().GetBool("auto")
			toolArgs := map[string]any{
				"baseId":         baseID,
				"datasourceType": mustGetFlag(cmd, "datasource-type"),
				"sourceConfig":   mustGetFlag(cmd, "source-config"),
				"auto":           auto,
			}
			if v, _ := cmd.Flags().GetString("auto-sync-setting"); v != "" {
				if err := validateAutoSyncSetting(v); err != nil {
					return err
				}
				toolArgs["autoSyncSetting"] = v
			}
			return callAitableToolContext(cmd.Context(), "create_datasource", toolArgs)
		},
	}
	DeclareLeafMetadata(datasourceCreateCmd, LeafSpec{
		Safety: aitableSafetyCreate(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "datasource_create",
				CanonicalPath:  "aitable.datasource_create",
				CLIPath:        "aitable datasource create",
				PrimaryCLIPath: "aitable datasource create",
			},
			Description: "为指定 Base 创建数据源表并触发首次全量同步。",
			Interface:   aitableMCPInterface("create_datasource"),
			Selection: contract.SelectionSpec{
				AgentSummary: "为指定 Base 创建数据源表并触发首次全量同步，返回新建表 ID 和同步任务 ID。",
				UseWhen:      []string{"需要将外部数据源接入 AI 表格、创建新的数据源表时"},
				AvoidWhen:    []string{"已有数据源表改配置用 datasource update；仅触发同步用 datasource sync"},
				Examples:     []string{`dws aitable datasource create --base-id <BASE_ID> --datasource-type OA --source-config '{"processCode":"PROC-XXXX","name":"采购申请","dataType":"recent_time","recentDays":"30d","iconUrl":"https://example.com/icon.png","url":"https://example.com/oa"}'`},
			},
			Parameters: []contract.ParamDecl{
				{Name: "base-id", Property: "baseId", Required: boolPtr(true)},
				{Name: "datasource-type", Property: "datasourceType", Required: boolPtr(true)},
				{Name: "source-config", Property: "sourceConfig", Required: boolPtr(true)},
				{Name: "auto", Property: "auto"},
				{Name: "auto-sync-setting", Property: "autoSyncSetting"},
			},
		},
	})
	datasourceCreateCmd.Flags().String("base-id", "", "Base ID (必填)")
	datasourceCreateCmd.Flags().String("datasource-type", "", "数据源类型，目前支持 OA (必填)")
	datasourceCreateCmd.Flags().String("source-config", "", "源配置 JSON 字符串，须从 list-sources 原样透传 processCode/name/iconUrl/url，并设置 dataType 及对应时间字段 (必填)")
	datasourceCreateCmd.Flags().Bool("auto", false, "是否开启自动同步，默认 false；创建新数据源表时始终下发给下游")
	datasourceCreateCmd.Flags().String("field-ids", "", "不受支持：当前仅支持全量同步，请勿传入")
	datasourceCreateCmd.Flags().String("auto-sync-setting", "", "自动同步频率配置 JSON 字符串，仅在 --auto=true 时生效。字段：syncType（必填，hourly/scheduled）、hourlyInterval（syncType=hourly 时必填）、scheduleType（syncType=scheduled 时必填，daily/weekly/monthly）、timeValue（HH:mm）、selectedMonthDays（scheduleType=monthly 时）、selectedWeekdays（scheduleType=weekly 时）、skipNonWorkingDay")

	datasourceUpdateCmd := &cobra.Command{
		Use:     "update",
		Short:   "更新数据源表同步配置并触发同步",
		Example: `  dws aitable datasource update --base-id BASE_ID --table-id TABLE_ID --source-config '{"processCode":"PROC-XXXX","name":"采购申请","dataType":"recent_time","recentDays":"30d","iconUrl":"https://example.com/icon.png","url":"https://example.com/oa"}' --auto`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("field-ids") {
				return apperrors.NewValidation("--field-ids 不受支持：当前数据源仅支持全量同步，请移除此参数")
			}
			if err := validateRequiredFlags(cmd, "table-id"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{
				"baseId":  baseID,
				"tableId": mustGetFlag(cmd, "table-id"),
			}
			if cmd.Flags().Changed("source-config") {
				if err := validateJSONObject("source-config", mustGetFlag(cmd, "source-config")); err != nil {
					return err
				}
				toolArgs["sourceConfig"] = mustGetFlag(cmd, "source-config")
			}
			if cmd.Flags().Changed("auto") {
				auto, _ := cmd.Flags().GetBool("auto")
				toolArgs["auto"] = auto
			}
			if cmd.Flags().Changed("auto-sync-setting") {
				v := mustGetFlag(cmd, "auto-sync-setting")
				if v == "" {
					return fmt.Errorf("--auto-sync-setting 显式提供时不能为空，如需保持默认请勿传入")
				}
				if err := validateAutoSyncSetting(v); err != nil {
					return err
				}
				toolArgs["autoSyncSetting"] = v
			}
			if !cmd.Flags().Changed("source-config") {
				if !cmd.Flags().Changed("auto") && !cmd.Flags().Changed("auto-sync-setting") {
					return apperrors.NewValidation("至少需要一个配置变更：--source-config、--auto 或 --auto-sync-setting；仅触发同步请使用 datasource sync")
				}
				config, err := readAitableDatasourceSourceConfig(cmd.Context(), baseID, mustGetFlag(cmd, "table-id"))
				if err != nil {
					return err
				}
				toolArgs["sourceConfig"] = config
			}
			if err := cmd.Context().Err(); err != nil {
				return err
			}
			return callAitableToolContext(cmd.Context(), "update_datasource_config", toolArgs)
		},
	}
	DeclareLeafMetadata(datasourceUpdateCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "datasource_update",
				CanonicalPath:  "aitable.datasource_update",
				CLIPath:        "aitable datasource update",
				PrimaryCLIPath: "aitable datasource update",
			},
			Description: "更新已有数据源表的同步配置并触发一次同步。",
			Interface:   aitableMCPInterface("update_datasource_config"),
			Selection: contract.SelectionSpec{
				AgentSummary: "更新已有数据源表的同步配置并触发一次同步。",
				UseWhen:      []string{"需要修改已有数据源表的完整源配置或自动同步设置时；省略 source-config 会先读取并原样提交现有配置"},
				AvoidWhen:    []string{"创建新数据源表用 datasource create；仅触发同步用 datasource sync"},
				Examples: []string{
					`dws aitable datasource update --base-id <BASE_ID> --table-id <TABLE_ID> --source-config '{"processCode":"PROC-YYYY","name":"出差申请","dataType":"recent_time","recentDays":"30d","iconUrl":"https://example.com/icon.png","url":"https://example.com/oa"}'`,
				},
			},
			Parameters: []contract.ParamDecl{
				{Name: "base-id", Property: "baseId", Required: boolPtr(true)},
				{Name: "table-id", Property: "tableId", Required: boolPtr(true)},
				{Name: "source-config", Property: "sourceConfig", Required: boolPtr(false)},
				{Name: "auto", Property: "auto"},
				{Name: "auto-sync-setting", Property: "autoSyncSetting"},
			},
		},
	})
	datasourceUpdateCmd.Flags().String("base-id", "", "Base ID (必填)")
	datasourceUpdateCmd.Flags().String("table-id", "", "数据源表 ID (必填)")
	datasourceUpdateCmd.Flags().String("source-config", "", "可选。完整源配置 JSON 字符串，显式传入时整体覆盖；省略时先读取当前 sourceConfig 并原样提交，读取失败则不更新")
	datasourceUpdateCmd.Flags().Bool("auto", false, "可选。是否开启自动同步；仅显式设置时下发给下游，省略时保持原设置")
	datasourceUpdateCmd.Flags().String("field-ids", "", "不受支持：当前仅支持全量同步，请勿传入")
	datasourceUpdateCmd.Flags().String("auto-sync-setting", "", "可选。自动同步频率配置 JSON 字符串，仅在显式设置 --auto=true 时生效；省略时保持原有自动同步频率配置。字段：syncType（必填，hourly/scheduled）、hourlyInterval（syncType=hourly 时必填）、scheduleType（syncType=scheduled 时必填，daily/weekly/monthly）、timeValue（HH:mm）、selectedMonthDays（scheduleType=monthly 时）、selectedWeekdays（scheduleType=weekly 时）、skipNonWorkingDay")

	datasourceSyncCmd := &cobra.Command{
		Use:   "sync",
		Short: "触发数据源表手动同步",
		Long: `对已有数据源表触发一次手动同步（单次最多 5 张），仅触发任务即返回，不等待同步完成。
每张表独立提交，单表失败不影响其他表，整体仍返回 success；调用方需遍历 tasks[] 按单条 status 判断。
同步运行中的表返回 failed 状态（errorCode=SYNC_RUNNING），属幂等冲突，应视为稍后重试而非最终失败。
非数据源表（sync=false）不能用此工具触发同步，会以参数错误返回。`,
		Example: `  dws aitable datasource sync --base-id BASE_ID --table-ids TBL1,TBL2`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-ids"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			tableIDs := parseCSVValues(mustGetFlag(cmd, "table-ids"))
			if len(tableIDs) < 1 || len(tableIDs) > 5 {
				return fmt.Errorf("--table-ids requires 1-5 table IDs, got %d", len(tableIDs))
			}
			return callAitableToolContext(cmd.Context(), "run_datasource_sync", map[string]any{
				"baseId":   baseID,
				"tableIds": tableIDs,
			})
		},
	}
	DeclareLeafMetadata(datasourceSyncCmd, LeafSpec{
		Safety: aitableSafetyWrite(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "datasource_sync",
				CanonicalPath:  "aitable.datasource_sync",
				CLIPath:        "aitable datasource sync",
				PrimaryCLIPath: "aitable datasource sync",
			},
			Description: "对已有数据源表触发手动同步（单次最多 5 张），仅触发即返回。",
			Interface:   aitableMCPInterface("run_datasource_sync"),
			Selection: contract.SelectionSpec{
				AgentSummary: "对已有数据源表触发手动同步（单次最多 5 张），仅触发即返回同步任务 ID。",
				UseWhen:      []string{"需要手动触发已有数据源表的数据同步时"},
				AvoidWhen:    []string{"创建新数据源表用 datasource create；更新配置用 datasource update"},
				Examples:     []string{"dws aitable datasource sync --base-id <BASE_ID> --table-ids TBL1,TBL2"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "base-id", Property: "baseId", Required: boolPtr(true)},
				{Name: "table-ids", Property: "tableIds", Required: boolPtr(true)},
			},
		},
	})
	datasourceSyncCmd.Flags().String("base-id", "", "Base ID (必填)")
	datasourceSyncCmd.Flags().String("table-ids", "", "待触发同步的数据源表 ID 列表，逗号分隔，1-5 个 (必填)")

	datasourceSyncStatusCmd := &cobra.Command{
		Use:     "sync-status",
		Short:   "按任务 ID 查询数据源同步任务状态",
		Example: `  dws aitable datasource sync-status --base-id BASE_ID --table-id TABLE_ID --task-ids TASK1,TASK2`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "table-id", "task-ids"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			ids := parseCSVValues(mustGetFlag(cmd, "task-ids"))
			if len(ids) < 1 || len(ids) > 5 {
				return fmt.Errorf("--task-ids requires 1-5 task IDs, got %d", len(ids))
			}
			toolArgs := map[string]any{
				"baseId":  baseID,
				"tableId": mustGetFlag(cmd, "table-id"),
				"taskIds": ids,
			}
			return callAitableToolContext(cmd.Context(), "get_datasource_sync_status", toolArgs)
		},
	}
	DeclareLeafMetadata(datasourceSyncStatusCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "datasource_sync_status",
				CanonicalPath:  "aitable.datasource_sync_status",
				CLIPath:        "aitable datasource sync-status",
				PrimaryCLIPath: "aitable datasource sync-status",
			},
			Description: "按任务 ID 查询数据源同步状态；仅 RUNNING 需要继续轮询。",
			Interface:   aitableMCPInterface("get_datasource_sync_status"),
			Selection: contract.SelectionSpec{
				AgentSummary: "批量查询数据源同步任务状态。仅 RUNNING 继续轮询；FINISHED、FAILED、NOT_FOUND 为终态；UNKNOWN 不可断言且不继续轮询。整体 success 时仍需逐项检查 tasks[]。",
				UseWhen:      []string{"触发同步后需要按任务 ID 查询每个任务的完成、失败或未知状态时"},
				AvoidWhen:    []string{"触发同步用 datasource sync"},
				Examples:     []string{"dws aitable datasource sync-status --base-id <BASE_ID> --table-id <TABLE_ID> --task-ids TASK1"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "base-id", Property: "baseId", Required: boolPtr(true)},
				{Name: "table-id", Property: "tableId", Required: boolPtr(true)},
				{Name: "task-ids", Property: "taskIds", Required: boolPtr(true)},
			},
		},
	})
	datasourceSyncStatusCmd.Flags().String("base-id", "", "Base ID (必填)")
	datasourceSyncStatusCmd.Flags().String("table-id", "", "数据源表 ID (必填)")
	datasourceSyncStatusCmd.Flags().String("task-ids", "", "待查询的同步任务 ID 列表，逗号分隔，1-5 个 (必填)")

	datasourceCmd.AddCommand(
		datasourceGetConfigCmd, datasourceListSourcesCmd, datasourceGetFieldsCmd,
		datasourceCreateCmd, datasourceUpdateCmd,
		datasourceSyncCmd, datasourceSyncStatusCmd,
	)

	// 组装 aitable 命令树
	root.AddCommand(
		baseCmd, newAitableAppCommand(), tableCmd, fieldCmd, newAitableFieldGroupCommand(),
		recordCmd, newAitableCommentCommand(), viewCmd, newAitableEntityCommand(), formCmd,
		workflowCmd,
		dashboardCmd, chartCmd,
		exportCmd, importCmd,
		attachmentCmd, templateCmd,
		advpermCmd,
		sectionCmd,
		datasourceCmd,
	)

	// 批量注册 --base 作为 --base-id 的隐藏别名
	registerHiddenAlias := func(cmd *cobra.Command) {
		if cmd.Flags().Lookup("base-id") != nil && cmd.Flags().Lookup("base") == nil {
			cmd.Flags().String("base", "", "--base-id 的别名")
			_ = cmd.Flags().MarkHidden("base")
		}
	}
	for _, sub := range root.Commands() {
		registerHiddenAlias(sub)
		for _, child := range sub.Commands() {
			registerHiddenAlias(child)
			for _, grandchild := range child.Commands() {
				registerHiddenAlias(grandchild)
			}
		}
	}

	// dws aitable search → dws aitable base search (真正的别名命令)
	searchAliasCmd := &cobra.Command{
		Use:   "search",
		Short: "AI 表格搜索（dws aitable base search 的别名）",
		Long: `按名称关键词搜索 AI 表格 Base。
这是 dws aitable base search 的便捷别名,两个命令完全等价。` + "\n" + AitableBaseListFallbackGuidance,
		Example: `  dws aitable search --query "项目管理"
  dws aitable search --keyword "评测项目管理"`,
		RunE: baseSearchCmd.RunE, // 直接复用 baseSearchCmd 的执行逻辑
	}
	DeclareLeafMetadata(searchAliasCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "search",
				CanonicalPath:  "aitable.search",
				CLIPath:        "aitable search",
				PrimaryCLIPath: "aitable search",
			},
			Description: "搜索 Base（search 别名）。" + AitableBaseListFallbackGuidance,
			Interface:   aitableMCPInterface("search_bases"),
			Selection: contract.SelectionSpec{
				AgentSummary: "搜索 Base（search 别名）。" + AitableBaseListFallbackGuidance,
				UseWhen:      []string{"使用 aitable search 别名按名称找 Base 时"},
				AvoidWhen:    []string{"主路径推荐 base search"},
				Examples:     []string{"dws aitable search --query \"项目\""},
			},
		},
	})
	// 复用 baseSearchCmd 的 flags
	copyFlags(baseSearchCmd, searchAliasCmd, "query", "keyword", "cursor")
	_ = searchAliasCmd.Flags().MarkHidden("keyword")
	root.AddCommand(searchAliasCmd)

	// dws aitable list → dws aitable base list (别名命令)
	listAliasCmd := &cobra.Command{
		Use:   "list",
		Short: "获取 AI 表格列表（dws aitable base list 的别名）",
		Long: `列出当前用户可访问的 AI 表格 Base。
这是 dws aitable base list 的便捷别名,两个命令完全等价。` + "\n" + AitableBaseListFallbackGuidance,
		Example: `  dws aitable list
  dws aitable list --limit 5`,
		RunE: baseListCmd.RunE, // 复用 baseListCmd 的执行逻辑
	}
	DeclareLeafMetadata(listAliasCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "list",
				CanonicalPath:  "aitable.list",
				CLIPath:        "aitable list",
				PrimaryCLIPath: "aitable list",
			},
			Description: "列出最近 Base（list 别名）。" + AitableBaseListFallbackGuidance,
			Interface:   aitableMCPInterface("list_bases"),
			Selection: contract.SelectionSpec{
				AgentSummary: "列出最近 Base（list 别名）。" + AitableBaseListFallbackGuidance,
				UseWhen:      []string{"使用 aitable list 别名浏览最近 Base 时"},
				AvoidWhen:    []string{"主路径推荐 base list；按名搜索用 base search"},
				Examples:     []string{"dws aitable list"},
			},
		},
	})
	// 复用 baseListCmd 的 flags
	copyFlags(baseListCmd, listAliasCmd, "limit", "cursor")
	root.AddCommand(listAliasCmd)

	// dws aitable create → dws aitable base create (别名命令)
	createAliasCmd := &cobra.Command{
		Use:   "create",
		Short: "创建 AI 表格（dws aitable base create 的别名）",
		Long: `创建一个新的 AI 表格 Base。
这是 dws aitable base create 的便捷别名,两个命令完全等价。` + "\n" + AitableNavigationGuidance,
		Example: `  dws aitable create --name "项目跟踪"
  dws aitable create --name "项目跟踪" --folder-id FOLDER_ID`,
		RunE: baseCreateCmd.RunE, // 复用 baseCreateCmd 的执行逻辑
	}
	DeclareLeafMetadata(createAliasCmd, LeafSpec{
		OutputRollout: output.RolloutUnifiedActive,
		Safety:        aitableSafetyCreate(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "create",
				CanonicalPath:  "aitable.create",
				CLIPath:        "aitable create",
				PrimaryCLIPath: "aitable create",
			},
			Description: "创建 AI 表格 Base（create 别名入口）。" + AitableNavigationGuidance,
			Result:      AitableNavigationBusinessResultSpec(),
			Interface:   aitableMCPInterface("create_base"),
			Selection: contract.SelectionSpec{
				AgentSummary: "创建 AI 表格 Base（create 别名入口）。" + AitableNavigationGuidance,
				UseWhen:      []string{"走 aitable create 别名新建 Base 时"},
				AvoidWhen:    []string{"推荐主路径 aitable base create；电子表格用 sheet create"},
				Examples:     []string{"dws aitable create --name \"项目跟踪\""},
			},
			Parameters: []contract.ParamDecl{
				{Name: "name", Property: "baseName"},
				{Name: "workspace-id", Property: "workspaceId"},
			},
		},
	})
	// 独立注册 flags（不能用 copyFlags 共享指针，cobra 不支持同一 flag 绑多个命令）
	createAliasCmd.Flags().String("name", "", "Base 名称，1-50 字符；会去除首尾空格后校验 (必填)")
	createAliasCmd.Flags().String("folder-id", "", "目标父节点的 dentryUuid (知识库节点 ID)，也可传入标准节点 URL，MCP 会在创建前解析出实际生效的节点 ID")
	createAliasCmd.Flags().String("workspace-id", "", "目标知识库 ID；与 --folder-id 同时传入时以 folder-id 为准")
	createAliasCmd.Flags().String("template-id", "", baseTemplateIDDescription)
	root.AddCommand(createAliasCmd)

	// dws aitable info → dws aitable base get (别名命令)
	infoAliasCmd := &cobra.Command{
		Use:   "info",
		Short: "获取 AI 表格信息（dws aitable base get 的别名）",
		Long: `获取指定 Base 的资源目录级信息。
这是 dws aitable base get 的便捷别名,两个命令完全等价。`,
		Example: `  dws aitable info --base-id BASE_ID`,
		RunE:    baseGetCmd.RunE, // 复用 baseGetCmd 的执行逻辑
	}
	DeclareLeafMetadata(infoAliasCmd, LeafSpec{
		Safety: aitableSafetyRead(),
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "info",
				CanonicalPath:  "aitable.info",
				CLIPath:        "aitable info",
				PrimaryCLIPath: "aitable info",
			},
			Description: "获取 Base 信息（info 别名）。",
			Interface:   aitableMCPInterface("get_base"),
			Selection: contract.SelectionSpec{
				AgentSummary: "获取 Base 信息（info 别名）。",
				UseWhen:      []string{"使用 aitable info 别名查看 Base 时"},
				AvoidWhen:    []string{"主路径推荐 base get"},
				Examples:     []string{"dws aitable info --base-id <BASE_ID>"},
			},
		},
	})
	// 独立注册 flags（不能用 copyFlags 共享指针，cobra 不支持同一 flag 绑多个命令）
	infoAliasCmd.Flags().String("base-id", "", "Base 唯一标识。优先使用 base search / base list 返回值 (必填)")
	root.AddCommand(infoAliasCmd)
	root.AddCommand(newAitablePsqlCommand())
	root.AddCommand(newAitableAskCommand())
	supabase, legacyAPIKey := newAitableAPIKeyCommands()
	root.AddCommand(supabase, legacyAPIKey)
	// hint: dws aitable doc search → dws aitable base search
	root.AddCommand(hintSubCmd("doc", "use: dws aitable base search --query <关键词>"))
	// NOTE: "create" and "info" are registered as real alias commands above
	// (createAliasCmd / infoAliasCmd), do NOT add hintSubCmd with the same
	// Use name — cobra silently replaces the earlier command.

	return root
}

func callAitableAdvpermResult(cmd *cobra.Command, tool string, args map[string]any) (output.CommandResult, error) {
	if result, ok := aitableUnifiedDryRunResult(tool, args); ok {
		return result, nil
	}
	data, err := callAitableUnifiedDataContext(cmd.Context(), tool, args)
	if err != nil {
		return nil, err
	}
	return output.Success(data), nil
}

func aitableAdvpermResultSpec() *contract.ResultSpec {
	return &contract.ResultSpec{
		Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
		DataSchema: json.RawMessage(`{"type":"object","description":"高级权限 MCP 操作的服务端业务结果","additionalProperties":true}`),
	}
}

const aitableRoleMembersDescription = aitableprotocol.RoleMembersDescription

func newAitableRoleMembersAddCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use: "role-members-add", Short: "向自定义角色增量追加成员",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "role-id", "members"); err != nil {
				return err
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			members, err := parseAitableRoleMembersFlag(mustGetFlag(cmd, "members"))
			if err != nil {
				return err
			}
			result, err := callAitableAdvpermResult(cmd, "add_role_members", map[string]any{"baseId": baseID, "roleId": mustGetFlag(cmd, "role-id"), "members": members})
			if err != nil {
				return err
			}
			return output.StoreResult(cmd.Context(), result)
		},
	}
	cmd.Flags().String("base-id", "", "目标 Base ID（String） (必填)")
	cmd.Flags().String("role-id", "", "目标自定义角色 ID（long 形态 String） (必填)")
	cmd.Flags().String("members", "", "待追加成员 (必填)；"+aitableRoleMembersDescription+aitableprotocol.RoleAddPartialHelp)
	DeclareLeafMetadata(cmd, LeafSpec{Safety: contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "non_idempotent"}, OutputRollout: output.RolloutUnifiedActive, Contract: LeafContract{
		Identity:    contract.ToolIdentitySpec{ProductID: "aitable", Name: "advperm_role_members_add", CanonicalPath: "aitable.advperm_role_members_add", CLIPath: "aitable advperm role-members-add", PrimaryCLIPath: "aitable advperm role-members-add"},
		Description: "需 Base 管理员；向自定义角色增量追加成员，不移除现有成员，返回写后最新成员列表 {roleId, members}。" + aitableprotocol.RoleAddPartialHelp + aitableRoleMembersDescription, Interface: aitableMCPInterface("add_role_members"),
		Selection: contract.SelectionSpec{AgentSummary: "管理员增量追加角色成员，返回写后成员列表。", UseWhen: []string{"已取得按类型匹配的稳定成员 ID（用户为 uid 而非 userId），且只需追加成员而不移除原成员时"}, AvoidWhen: []string{"完整替换成员用 role-members-update；系统角色或非 Base 管理员不可操作"}, Examples: []string{`dws aitable advperm role-members-add --base-id <BASE_ID> --role-id <ROLE_ID> --members '[{"id":"<UID>","memberType":"2"}]'`}},
		Parameters: []contract.ParamDecl{
			{Name: "base-id", Property: "baseId", Required: boolPtr(true), InterfaceType: "string", Description: "目标 Base ID（String）"},
			{Name: "role-id", Property: "roleId", Required: boolPtr(true), InterfaceType: "string", Description: "目标自定义角色 ID（long 形态 String）"},
			{Name: "members", Property: "members", Required: boolPtr(true), InterfaceType: "array", Description: "增量追加，不移除现有成员；" + aitableRoleMembersDescription},
		},
		Result: aitableAdvpermResultSpec(),
	}})
	return cmd
}

func newAitableRoleMembersUpdateCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use: "role-members-update", Short: "完整替换角色成员并显式保留默认角色",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "role-id", "members"); err != nil {
				return err
			}
			if !cmd.Flags().Changed("default-role-mode") {
				return apperrors.NewValidation("--default-role-mode 必填；必须使用 role-list 回读的默认角色 mode")
			}
			baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
			if err != nil {
				return err
			}
			members, err := parseAitableRoleMembersFlag(mustGetFlag(cmd, "members"))
			if err != nil {
				return err
			}
			mode, _ := cmd.Flags().GetInt("default-role-mode")
			if mode < 0 || mode > 2 {
				return apperrors.NewValidation("--default-role-mode 仅支持 0、1 或 2")
			}
			params := map[string]any{"baseId": baseID, "roleId": mustGetFlag(cmd, "role-id"), "members": members, "defaultRoleMode": mode}
			if mode == 1 {
				defaultRoleID := strings.TrimSpace(mustGetFlag(cmd, "default-role-id"))
				if err := validateRequiredFlags(cmd, "default-role-id"); err != nil || defaultRoleID == "" {
					return apperrors.NewValidation("--default-role-mode=1 时必须传 --default-role-id")
				}
				params["defaultRoleId"] = defaultRoleID
			}
			result, err := callAitableAdvpermResult(cmd, "update_role_members", params)
			if err != nil {
				return err
			}
			return output.StoreResult(cmd.Context(), result)
		},
	}
	cmd.Flags().String("base-id", "", "目标 Base ID（String） (必填)")
	cmd.Flags().String("role-id", "", "目标自定义角色 ID（long 形态 String） (必填)")
	cmd.Flags().String("members", "", "完整目标成员 (必填)，非空全替换，[] 明确清空，不接受 null；"+aitableRoleMembersDescription)
	cmd.Flags().Int("default-role-mode", 0, "从 role-list 回读的 defaultRole.mode (必填)：0=无兜底、1=指定自定义角色、2=继承文档权限")
	cmd.Flags().String("default-role-id", "", "当前默认自定义角色 ID（long 形态 String）；仅 default-role-mode=1 时必填且非空")
	DeclareLeafMetadata(cmd, LeafSpec{Safety: contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "idempotent"}, OutputRollout: output.RolloutUnifiedActive, Contract: LeafContract{
		Identity:    contract.ToolIdentitySpec{ProductID: "aitable", Name: "advperm_role_members_update", CanonicalPath: "aitable.advperm_role_members_update", CLIPath: "aitable advperm role-members-update", PrimaryCLIPath: "aitable advperm role-members-update"},
		Description: "需 Base 管理员；完整替换角色成员，返回写后最新成员列表 {roleId, members}。DWS 强制 members（非空全替换，[] 清空，不接受 null）与 default-role-mode（0/1/2）；mode=1 还需 default-role-id，须按 role-list 回读值显式保留默认角色。" + aitableRoleMembersDescription, Interface: aitableMCPInterface("update_role_members"),
		Selection: contract.SelectionSpec{AgentSummary: "管理员完整替换角色成员并显式保留默认角色，返回写后成员列表。", UseWhen: []string{"已读取当前成员和 defaultRole，且要提交包含所有需保留成员的完整目标列表或用 [] 清空时"}, AvoidWhen: []string{"仅追加成员用 role-members-add；未回读 defaultRole、系统角色或非 Base 管理员不得调用"}, Examples: []string{`dws aitable advperm role-members-update --base-id <BASE_ID> --role-id <ROLE_ID> --members '[{"id":"<UID>","memberType":"2","memberIdBelongOrgId":123456}]' --default-role-mode 0`, "dws aitable advperm role-members-update --base-id <BASE_ID> --role-id <ROLE_ID> --members '[]' --default-role-mode 0"}},
		Parameters: []contract.ParamDecl{
			{Name: "base-id", Property: "baseId", Required: boolPtr(true), InterfaceType: "string", Description: "目标 Base ID（String）"},
			{Name: "role-id", Property: "roleId", Required: boolPtr(true), InterfaceType: "string", Description: "目标自定义角色 ID（long 形态 String）"},
			{Name: "members", Property: "members", Required: boolPtr(true), InterfaceType: "array", Description: "DWS 必填，非空全替换，[] 清空，不接受 null；" + aitableRoleMembersDescription},
			{Name: "default-role-mode", Property: "defaultRoleMode", Required: boolPtr(true), InterfaceType: "integer", Enum: []string{"0", "1", "2"}, Description: "DWS 必填；按 role-list 回读值保留默认角色：0=无兜底、1=指定自定义角色、2=继承文档权限"},
			{Name: "default-role-id", Property: "defaultRoleId", InterfaceType: "string", RequiredWhen: "default-role-mode=1", Description: "当前默认自定义角色 ID（long 形态 String）；仅 default-role-mode=1 时必填且非空"},
		},
		Result: aitableAdvpermResultSpec(),
	}})
	return cmd
}

func newAitableRoleCopyCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "role-copy", Short: "复制自定义角色配置（不复制成员）", RunE: func(cmd *cobra.Command, args []string) error {
		if err := validateRequiredFlags(cmd, "source-role-id"); err != nil {
			return err
		}
		baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
		if err != nil {
			return err
		}
		params := map[string]any{"baseId": baseID, "sourceRoleId": mustGetFlag(cmd, "source-role-id")}
		if cmd.Flags().Changed("name") {
			params["name"] = mustGetFlag(cmd, "name")
		}
		result, err := callAitableAdvpermResult(cmd, "copy_role", params)
		if err != nil {
			return err
		}
		return output.StoreResult(cmd.Context(), result)
	}}
	cmd.Flags().String("base-id", "", "目标 Base ID（String） (必填)")
	cmd.Flags().String("source-role-id", "", "源自定义角色 ID（long 形态 String）；系统角色不可复制 (必填)")
	cmd.Flags().String("name", "", "新角色名称（String）；省略或空字符串使用「源角色名 副本」")
	DeclareLeafMetadata(cmd, LeafSpec{Safety: contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "non_idempotent"}, OutputRollout: output.RolloutUnifiedActive, Contract: LeafContract{
		Identity:    contract.ToolIdentitySpec{ProductID: "aitable", Name: "advperm_role_copy", CanonicalPath: "aitable.advperm_role_copy", CLIPath: "aitable advperm role-copy", PrimaryCLIPath: "aitable advperm role-copy"},
		Description: "需 Base 管理员；复制自定义角色，沿用 roleType、flowType、subRoles 权限配置，不复制成员，系统角色不可复制。name 省略或空字符串使用「源角色名 副本」；返回新角色完整配置。", Interface: aitableMCPInterface("copy_role"),
		Selection: contract.SelectionSpec{AgentSummary: "复制自定义角色配置（不复制成员），返回新角色完整配置。", UseWhen: []string{"需要沿用已知自定义角色的 roleType、flowType、subRoles 创建权限配置副本时；name 省略或空字符串使用「源角色名 副本」"}, AvoidWhen: []string{"系统角色或非 Base 管理员不可复制；需要复制成员时须另用成员命令"}, Examples: []string{"dws aitable advperm role-copy --base-id <BASE_ID> --source-role-id <ROLE_ID> --name 新角色"}},
		Parameters: []contract.ParamDecl{
			{Name: "base-id", Property: "baseId", Required: boolPtr(true), InterfaceType: "string", Description: "目标 Base ID（String）"},
			{Name: "source-role-id", Property: "sourceRoleId", Required: boolPtr(true), InterfaceType: "string", Description: "源自定义角色 ID（long 形态 String）；系统角色不可复制"},
			{Name: "name", Property: "name", InterfaceType: "string", Description: "新角色名称（String）；省略或空字符串使用「源角色名 副本」"},
		},
		Result: aitableAdvpermResultSpec(),
	}})
	return cmd
}

func newAitableRoleQueryUserCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "role-query-user", Short: "查询用户实际命中的高级权限角色", RunE: func(cmd *cobra.Command, args []string) error {
		baseID, err := mustFlagOrFallback(cmd, "base-id", "base")
		if err != nil {
			return err
		}
		params := map[string]any{"baseId": baseID}
		if cmd.Flags().Changed("target-uid") {
			params["targetUid"] = mustGetFlag(cmd, "target-uid")
		}
		result, err := callAitableAdvpermResult(cmd, "query_user_roles", params)
		if err != nil {
			return err
		}
		return output.StoreResult(cmd.Context(), result)
	}}
	cmd.Flags().String("base-id", "", "目标 Base ID（String） (必填)")
	cmd.Flags().String("target-uid", "", "目标用户 uid（long 形态 String，不是 userId）；可选，省略或空字符串查询当前调用人，不替换调用身份")
	DeclareLeafMetadata(cmd, LeafSpec{Safety: aitableSafetyRead(), OutputRollout: output.RolloutUnifiedActive, Contract: LeafContract{
		Identity:    contract.ToolIdentitySpec{ProductID: "aitable", Name: "advperm_role_query_user", CanonicalPath: "aitable.advperm_role_query_user", CLIPath: "aitable advperm role-query-user", PrimaryCLIPath: "aitable advperm role-query-user"},
		Description: "查询用户实际命中的高级权限角色。targetUid 可选，省略或空字符串查询当前调用人，不替换调用身份。返回 enabled 和 roles 角色配置，不含成员；高级权限关闭时 roles 通常为空。", Interface: aitableMCPInterface("query_user_roles"),
		Selection: contract.SelectionSpec{AgentSummary: "查询用户命中角色，返回 enabled 和 roles 配置（不含成员）。", UseWhen: []string{"需要核验某用户在 Base 中命中哪些高级权限角色时；targetUid 省略或空字符串查询当前调用人，高级权限关闭时 roles 通常为空"}, AvoidWhen: []string{"targetUid 不能替代调用人身份；获取角色成员用 role-list，修改角色成员用对应写命令"}, Examples: []string{"dws aitable advperm role-query-user --base-id <BASE_ID> --target-uid <TARGET_UID>"}},
		Parameters: []contract.ParamDecl{
			{Name: "base-id", Property: "baseId", Required: boolPtr(true), InterfaceType: "string", Description: "目标 Base ID（String）"},
			{Name: "target-uid", Property: "targetUid", InterfaceType: "string", Description: "目标用户 uid（long 形态 String，不是 userId）；可选，省略或空字符串查询当前调用人，不替换调用身份"},
		},
		Result: aitableAdvpermResultSpec(),
	}})
	return cmd
}
