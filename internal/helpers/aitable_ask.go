package helpers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

// The service may keep existing conclusions if additional semantic verification fails.
const aitableAskConclusionBoundary = "附加语义核对失败时可能保留已有结论，不能声称所有结论均已通过语义核验。"

const (
	aitableAskToolName      = "otable_ask"
	aitableAskMaxQuestion   = 500
	aitableAskMaxTables     = 6
	aitableAskAgentSummary  = "用自然语言向 AI 表格提问统计类问题，服务端生成并执行只读 SQL、做数据体检，返回结论和查询结果。" + aitableAskConclusionBoundary + "返回 pending 时用同一 --ask-id 继续等待。"
	aitableAskUseWhen       = "计数、去重、占比或达标率、排名、按月或按周汇总，以及“哪些周没有”“是否每周都有”等需要从表里算出数字或做判断的问题。"
	aitableAskAvoidRecord   = "需要 recordId、cells 或 cursor 做逐条后续操作时，使用 record query。"
	aitableAskAvoidWrite    = "新增、更新、删除记录或修改结构时不可使用。"
	aitableAskAvoidKnownSQL = "已经写好 SQL、只需执行时，使用 psql。"
)

var aitableAskBusinessResultSchema = json.RawMessage(`{
  "type":"object",
  "description":"问数结果：claims 中结论的数字按查询结果核对；` + aitableAskConclusionBoundary + `markdown 为可直接展示的完整结果块。status=pending 时仍在计算，用同一 askId 续等",
  "properties":{
    "status":{"type":["string","null"],"description":"done：已得出结果；pending：仍在计算，用 --ask-id 续等"},
    "askId":{"type":["string","null"],"description":"本次问数的 ID，pending 时用 --ask-id 传回继续等待"},
    "understanding":{"type":["string","null"],"description":"服务端对问题的一句话理解"},
    "assumptions":{"type":"array","items":{"type":"string"},"description":"口径假设"},
    "claims":{"type":"array","description":"服务端返回的结论，数字按查询结果核对；` + aitableAskConclusionBoundary + `","items":{"type":"object","properties":{
      "text":{"type":"string","description":"结论原文"},
      "evidence":{"type":["string","null"],"description":"依据，例如 Q1、体检1"}
    },"required":["text"],"additionalProperties":true}},
    "droppedClaimCount":{"type":"integer","description":"因数字核对或附加语义核对未通过而删除的结论条数"},
    "queries":{"type":"array","description":"实际执行的查询及结果","items":{"type":"object","additionalProperties":true}},
    "findings":{"type":"array","description":"数据体检结果","items":{"type":"object","additionalProperties":true}},
    "markdown":{"type":"string","description":"可直接展示的 Markdown 结果块"}
  },
  "required":["claims","queries","markdown"],
  "additionalProperties":true
}`)

var aitableAskResultSchema = aitableResultSchemaWithDryRun(
	"自然语言问数结果或 dry-run 请求预览",
	aitableAskBusinessResultSchema,
)

func newAitableAskCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ask",
		Short: "用自然语言向 AI 表格提问统计类问题",
		Long: "用自然语言向 AI 表格提问统计类问题。服务端生成并执行只读 SQL、做数据体检（空值、记录冲突、无记录的自然周等），" +
			"返回结论和查询结果。" + aitableAskConclusionBoundary + "默认输出可直接展示的 Markdown 结果块；回复用户时原样引用其中的数字和判断，不要自行补充统计或推断。" +
			"Agent 使用 --format json；outcome=pending 时按 meta.operation.next_command 用同一 --ask-id 继续等待，不要重新提问。" +
			"pending 的退出码 0 仅表示受理，不表示完成。全局 --timeout 默认 30 秒，长问题或续等可传 --timeout 90；客户端超时不代表服务端已停止。",
		Example: strings.Join([]string{
			`  dws aitable ask -d BASE_ID -q "10月各市场去重后拜访了多少家门店"`,
			`  dws aitable ask -d BASE_ID -q "林晓雨7到10月有哪些周没交周报" --table-id TABLE_ID`,
			`  dws aitable ask -d BASE_ID --ask-id ASK_ID   # 上次返回 pending 时继续等待`,
		}, "\n"),
		Args: cobra.NoArgs,
		RunE: runAitableAsk,
	}
	cmd.Flags().StringP("database", "d", "", "AI 表格 Base ID（必填）")
	cmd.Flags().StringP("question", "q", "", "用户的原始问题，原样传入，不要改写或拆解（与 --ask-id 二选一，不超过 500 字）")
	cmd.Flags().StringSlice("table-id", nil, "可选：限定参与问数的数据表 ID，最多 6 个；Base 内超过 6 张表时必填")
	cmd.Flags().String("ask-id", "", "可选：上次返回 pending 时的 askId，传入后继续等待该次问数（与 --question、--table-id 互斥）")
	cmd.MarkFlagsOneRequired("ask-id", "question")
	cmd.MarkFlagsMutuallyExclusive("ask-id", "question")
	cmd.MarkFlagsMutuallyExclusive("ask-id", "table-id")
	corecmd.AnnotateConstraints(cmd, []corecmd.Constraint{
		{Kind: corecmd.AtLeastOne, Flags: []string{"ask-id", "question"}},
		{Kind: corecmd.MutuallyExclusive, Flags: []string{"ask-id", "question"}},
		{Kind: corecmd.MutuallyExclusive, Flags: []string{"ask-id", "table-id"}},
	})

	DeclareLeafMetadata(cmd, LeafSpec{
		Safety:        aitableSafetyRead(),
		OutputRollout: output.RolloutUnifiedActive,
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "aitable",
				Name:           "ask",
				CanonicalPath:  "aitable.ask",
				CLIPath:        "aitable ask",
				PrimaryCLIPath: "aitable ask",
			},
			Description: "用自然语言向 AI 表格提问统计类问题，返回服务端的结论、查询结果和数据体检。" + aitableAskConclusionBoundary,
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest, RemoteReads: false},
			Result: &contract.ResultSpec{
				Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomePending, contract.ResultOutcomeFailure},
				DataSchema: aitableAskResultSchema,
			},
			Interface: &contract.InterfaceSpec{
				Mode:         "composite",
				Availability: "available",
				Reason:       "命令校验参数后调用服务端 otable_ask MCP Tool，由服务端完成 SQL 生成、执行、体检与结论核对。",
			},
			Selection: contract.SelectionSpec{
				AgentSummary: aitableAskAgentSummary,
				UseWhen:      []string{aitableAskUseWhen},
				AvoidWhen:    []string{aitableAskAvoidRecord, aitableAskAvoidWrite, aitableAskAvoidKnownSQL},
				Examples:     []string{`dws aitable ask -d <BASE_ID> -q "<用户原问题>"`},
			},
		},
	})
	return cmd
}

// runAitableAsk 校验参数后调用服务端 otable_ask。
//
// 问题原文原样透传：拆解、口径选择和 SQL 生成都由服务端完成，CLI 不做任何改写；
// 参数上限与服务端保持一致，提前拦截明显越界的请求，避免一次无意义的远程调用。
func runAitableAsk(cmd *cobra.Command, _ []string) error {
	baseID, _ := cmd.Flags().GetString("database")
	question, _ := cmd.Flags().GetString("question")
	tableIDs, _ := cmd.Flags().GetStringSlice("table-id")
	askID, _ := cmd.Flags().GetString("ask-id")

	baseID = strings.TrimSpace(baseID)
	question = strings.TrimSpace(question)
	askID = strings.TrimSpace(askID)
	if baseID == "" {
		return apperrors.NewValidation("missing required flag: --database")
	}
	// 互斥参数由命令框架校验，带 askId 时只续等同一次问数。
	if askID != "" {
		return callAitableAsk(cmd, baseID, map[string]any{"baseId": baseID, "askId": askID})
	}
	if question == "" {
		return apperrors.NewValidation("missing required flag: --question")
	}
	if len([]rune(question)) > aitableAskMaxQuestion {
		return apperrors.NewValidation(fmt.Sprintf("--question must not exceed %d characters", aitableAskMaxQuestion))
	}
	tables := make([]string, 0, len(tableIDs))
	for _, id := range tableIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			tables = append(tables, trimmed)
		}
	}
	if len(tables) > aitableAskMaxTables {
		return apperrors.NewValidation(fmt.Sprintf("--table-id accepts at most %d tables", aitableAskMaxTables))
	}

	args := map[string]any{"baseId": baseID, "question": question}
	if len(tables) > 0 {
		args["tableIds"] = tables
	}
	return callAitableAsk(cmd, baseID, args)
}

// callAitableAsk 调用服务端 otable_ask 并输出结果；pending 时按 pending 结果返回续等命令。
func callAitableAsk(cmd *cobra.Command, baseID string, args map[string]any) error {
	if result, ok := aitableUnifiedDryRunResult(CommandContext(cmd), aitableAskToolName, args); ok {
		return output.StoreResult(cmd.Context(), result)
	}
	ctx, cancel := aitableAskOperationContext(cmd)
	defer cancel()
	ctx = WithCaller(ctx, callerForContext(ctx))
	// 按能力路由选服务：主服务（aitable）列出了 otable_ask 就用主服务，否则用辅助服务；
	// 与其它新工具的上线方式一致，工具在哪个 MCP 上架都能调到。
	server, err := resolveCompatibleToolServer(ctx, "aitable-helper", aitableAskToolName)
	if err != nil {
		return err
	}
	// 复用 psql 的统一信封解析：status=error 转为 API 错误，成功时只取 data。
	data, err := callAitableEnvelopeToolOnServer(ctx, server, aitableAskToolName, args)
	if err != nil {
		return err
	}
	render := func(out io.Writer, data any) error { return renderAitableAsk(out, data, baseID) }
	if err := render(io.Discard, data); err != nil {
		return apperrors.NewInternal(fmt.Sprintf("%s returned invalid data: %v", aitableAskToolName, err), apperrors.WithCause(err))
	}
	result := data.(map[string]any)
	if result["status"] == "pending" {
		askID := result["askId"].(string)
		return output.StoreResult(cmd.Context(), output.Pending(data, &output.OperationInfo{
			ID: askID, State: "pending", NextCommand: aitableAskNextCommand(baseID, askID),
		}, output.WithTablePresentation(render)))
	}
	return output.StoreResult(cmd.Context(), output.Success(data, output.WithTablePresentation(render)))
}

var aitableAskQuoteScopeValue = driveLatestScopeValue

func aitableAskNextCommand(baseID, askID string) string {
	base, baseOK := aitableAskQuoteScopeValue(baseID)
	ask, askOK := aitableAskQuoteScopeValue(askID)
	if !baseOK || !askOK || strings.HasPrefix(baseID, "@") || strings.HasPrefix(askID, "@") {
		return ""
	}
	return "dws aitable ask -d " + base + " --ask-id " + ask + " --format json"
}

// aitableAskOperationContext 以 --timeout 作为本次问数的截止时间。
//
// 问数在服务端要多次调用模型和执行 SQL，常需 20 秒以上；带上截止时间后调用方会把
// HTTP 超时（含等待响应头）对齐到它，不再被共享传输层 20 秒的响应头超时提前截断。
func aitableAskOperationContext(cmd *cobra.Command) (context.Context, context.CancelFunc) {
	ctx := cmd.Context()
	if seconds, err := cmd.Flags().GetInt("timeout"); err == nil && seconds > 0 {
		return context.WithTimeout(ctx, time.Duration(seconds)*time.Second)
	}
	return ctx, func() {}
}

// renderAitableAsk 保留 Markdown 原文，pending 时显示与 JSON 相同的安全续等命令。
func renderAitableAsk(out io.Writer, data any, baseID string) error {
	result, ok := data.(map[string]any)
	if !ok {
		return fmt.Errorf("ask response must be an object, got %T", data)
	}
	markdown, ok := result["markdown"].(string)
	if !ok || strings.TrimSpace(markdown) == "" {
		return fmt.Errorf("ask response is missing markdown")
	}
	if _, ok := result["claims"].([]any); !ok {
		return fmt.Errorf("ask response is missing claims")
	}
	if _, err := fmt.Fprintln(out, markdown); err != nil {
		return err
	}
	if status, _ := result["status"].(string); status == "pending" {
		askID, _ := result["askId"].(string)
		if strings.TrimSpace(askID) == "" {
			return fmt.Errorf("pending ask response is missing askId")
		}
		next := aitableAskNextCommand(baseID, askID)
		if next == "" {
			return fmt.Errorf("pending ask identifiers cannot be safely included in a continuation command")
		}
		_, err := fmt.Fprintf(out, "\n继续等待：%s\n", next)
		return err
	}
	return nil
}
