// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	"github.com/spf13/cobra"
)

const (
	contextDQMCPID    = "11137"
	contextDQGuidance = "个人工作上下文（MCP 11137）统一使用 dws ec dq：查/管「我的知识」元信息与阅读态用 ec dq knowledge（ls/get/add/update），查/改个人工作台账待办用 ec dq work（ls/get/add/update/batch-update），查/设可打扰作息时段用 ec dq rhythm（get/set），读个人画像用 ec dq profile get，读表达口吻用 ec dq tone get，查个人业务记忆用 ec dq memory（ls/get，区别于初始化 Agent 本地记忆的 ec memory link），按姓名/花名/拼音找同事并核验标识用 ec dq person resolve，查常合作重点伙伴与协作详情用 ec dq partner（ls/get，partner get 的 --person-id 须原样取自 partner ls 的 ccPersonId，不与 person resolve 的 userId/writeToken 混用）。11137 负责个人元数据与全部增删改写；正文内容检索与 RAG 问答继续使用 10780 的 ec search / ec read，严禁用 10780 增删源代替个人知识写入。"
)

func isContextDQTool(tool string) bool {
	switch tool {
	case contextDQKnowledgeListTool, contextDQKnowledgeGetTool, contextDQKnowledgeAddTool, contextDQKnowledgeUpdateTool,
		contextDQWorkListTool, contextDQWorkGetTool, contextDQWorkAddTool, contextDQWorkUpdateTool, contextDQWorkBatchUpdateTool,
		contextDQRhythmGetTool, contextDQRhythmSetTool, contextDQProfileGetTool, contextDQToneGetTool,
		contextDQMemoryListTool, contextDQMemoryGetTool,
		contextDQPersonResolveTool, contextDQPartnerListTool, contextDQPartnerGetTool:
		return true
	default:
		return false
	}
}

func mountContextDQ(root *cobra.Command, runtime *contextRuntime) {
	dq := contextGroup("dq", "个人工作上下文（我的知识、工作台账、作息、画像、口吻、个人记忆、找同事与工作伙伴）")
	dq.Long = `个人工作上下文命令组（通过 MCP 11137 访问，由当前登录态自动注入身份，遵守单一 --profile，不传任何顶层身份字段）。

子命令分组：
  knowledge  我的知识元信息、阅读态与增删改（ls / get / add / update）
  work       个人工作台账待办、原文证据与状态流转（ls / get / add / update / batch-update）
  rhythm     上下班活跃时段与可打扰设置（get / set）
  profile    个人工作画像（get）
  tone       个人表达风格与口吻规范（get）
  memory     个人业务记忆（ls / get；用于读取工作做法、偏好约定与长期事实，区别于初始化 Agent 本地记忆文件的 dws ec memory link）
  person     查找并核验企业内在职同事（resolve；按姓名、花名、拼音等单人查询，唯一命中采用，歧义或模糊先确认）
  partner    我的重点工作伙伴列表与协作详情（ls / get；ls 取 data.data.partners[].ccPersonId 再传 partner get --person-id）

常用工作流：
  - 查未读资料 → dws ec dq knowledge ls --read-state unread,seen,opened_before,unknown --format json → 取 items[].key 调 knowledge get / update
  - 查我负责的待办 → dws ec dq work ls --category pending --format json → 取 itemId 调 work get 查原文证据与 editVersion → 传 --expected-edit-version 调 work update
  - 查/改可打扰时间 → dws ec dq rhythm get --format json → 读 overrideVersion 后调 rhythm set --start HH:MM --end HH:MM 或 --reset
  - 按称呼找同事 → dws ec dq person resolve --query "怀玉" --format json（唯一命中可采用，歧义先确认；仅错字/转写错误时再加 --loose）
  - 查常合作伙伴与详情 → dws ec dq partner ls --limit 5 --format json → 取 data.data.partners[].ccPersonId 原样传给 dws ec dq partner get --person-id "$CC_PERSON_ID" --include-items --format json

职责边界：
  - 11137（dws ec dq）管理个人元数据与全部增删改写；删除个人知识会设软删屏障并异步同步清理 10780。
  - 10780（dws ec search / read / ls）负责知识正文检索与问答；严禁用 10780 增删源代替个人知识写入。
  - person resolve 返回的 userId/writeToken 与 partner ls 返回的 ccPersonId 不可混用。`

	knowledge := contextGroup("knowledge", "「我的知识」元信息、阅读态与增删改")
	knowledge.Long = "管理个人「我的知识」清单、未读态、类型计数与增删改恢复（MCP 11137）。仅操作个人知识元信息与备注，不含文档正文；正文内容检索与问答请使用 dws ec search / read。先用 ls 获取 items[].key，再原样传给 get 或 update。"
	knowledge.AddCommand(
		newContextDQKnowledgeListCommand(runtime),
		newContextDQKnowledgeGetCommand(runtime),
		newContextDQKnowledgeAddCommand(runtime),
		newContextDQKnowledgeUpdateCommand(runtime),
	)

	work := contextGroup("work", "个人工作事项台账（待办、跟进与批量状态）")
	work.Long = "查询与维护本人工作事项台账（MCP 11137）。先用 ls（limit <= 50）按分类/到期/状态筛选取得 itemId，用 get 查看原文证据与 editVersion，再带 --expected-edit-version 调用 update，或用 batch-update 批量修改状态。"
	work.AddCommand(
		newContextDQWorkListCommand(runtime),
		newContextDQWorkGetCommand(runtime),
		newContextDQWorkAddCommand(runtime),
		newContextDQWorkUpdateCommand(runtime),
		newContextDQWorkBatchUpdateCommand(runtime),
	)

	rhythm := contextGroup("rhythm", "个人作息与可打扰时段")
	rhythm.Long = "读取、设置或重置本人上下班活跃与可打扰时段（MCP 11137）。建议先用 get 查看当前时段与 overrideVersion，再使用 set（按北京时间同日设置，开始时间须早于结束时间）或 set --reset 恢复系统推断。"
	rhythm.AddCommand(
		newContextDQRhythmGetCommand(runtime),
		newContextDQRhythmSetCommand(runtime),
	)

	profile := contextGroup("profile", "个人工作画像")
	profile.Long = "读取本人工作画像（身份、汇报关系、近期重点与工作风格，MCP 11137），返回 Markdown。仅限本人，不查他人。"
	profile.AddCommand(newContextDQProfileGetCommand(runtime))

	tone := contextGroup("tone", "个人表达风格与口吻")
	tone.Long = "读取本人表达语气与写作规范（MCP 11137），返回 Markdown。替本人起草回复、汇报或文档前按场景选 --mode、按对象选 --audience。"
	tone.AddCommand(newContextDQToneGetCommand(runtime))

	memory := contextGroup("memory", "个人业务记忆（工作做法、偏好约定与长期事实）")
	memory.Long = "查询与读取本人业务记忆（MCP 11137，包含工作做法 practice、偏好约定 preference、长期事实 fact）。本组用于读取云端个人业务记忆，与本地初始化 Agent 记忆指引文件的 dws ec memory link 完全不同。"
	memory.AddCommand(
		newContextDQMemoryListCommand(runtime),
		newContextDQMemoryGetCommand(runtime),
	)

	person := contextGroup("person", "查找并核验企业内在职同事")
	person.Long = "按姓名、花名、别名、拼音或标识查找并核验企业内其他在职同事（MCP 11137，优先匹配常用协作人）。单次保留一人原称呼；仅唯一确定命中可采用，歧义或模糊匹配先向用户确认，未命中勿猜测。按协作紧密度查我的重点工作伙伴请用 dws ec dq partner ls。"
	person.AddCommand(newContextDQPersonResolveCommand(runtime))

	partner := contextGroup("partner", "我的重点工作伙伴列表与协作详情")
	partner.Long = "按协作紧密度查询本人的重点工作伙伴及双方互动、协作资料与关联工作事项（MCP 11137）。先用 ls 获取 data.data.partners[].ccPersonId，再原样传给 get --person-id（勿混用 person resolve 的 userId/writeToken）；按姓名找同事请用 dws ec dq person resolve。"
	partner.AddCommand(
		newContextDQPartnerListCommand(runtime),
		newContextDQPartnerGetCommand(runtime),
	)

	dq.AddCommand(knowledge, work, rhythm, profile, tone, memory, person, partner)
	root.AddCommand(dq)
}

func contextDQJoinSliceArg(args map[string]any, key string) {
	if slice, ok := args[key].([]string); ok {
		if len(slice) == 0 {
			delete(args, key)
			return
		}
		args[key] = strings.Join(slice, ",")
	}
}

func contextDQWriteSafety(risk, idempotency string) contract.SafetySpec {
	return contract.SafetySpec{Effect: "write", Risk: risk, Confirmation: "user_required", Idempotency: idempotency}
}

func contextDQCommonResultFields(extra map[string]any) map[string]any {
	fields := map[string]any{
		"code":      contextLearningField("string", "服务端业务状态码（如 OK、EMPTY、PARTIAL、NEEDS_REVIEW）"),
		"message":   contextLearningField("string", "服务端说明信息"),
		"data":      contextLearningField("object", "工具返回的业务数据主体"),
		"traceId":   contextLearningField("string", "服务端链路跟踪标识"),
		"requestId": contextLearningField("string", "服务端请求标识"),
	}
	for k, v := range extra {
		fields[k] = v
	}
	return fields
}

func flagString(cmd *cobra.Command, name string) string {
	val, _ := cmd.Flags().GetString(name)
	return val
}
