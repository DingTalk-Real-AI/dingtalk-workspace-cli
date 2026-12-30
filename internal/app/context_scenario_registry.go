// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
)

const contextScenarioRouting = "Context 用于企业、团队和个人知识空间构建、资料接入、空间与 Wiki 浏览、基于知识的检索问答及相关管理。使用 Context 时，先理解用户 query 的目标、范围与已知信息，优先判断是否存在适用场景。需要了解场景时执行 dws ec spec ls --format json，匹配后通过 dws ec spec read --id <场景ID> --format json 取得完整 SPEC。已掌握适用 SPEC 时可复用，不要求每次查询；已判断无适用场景时也不必重复查目录。执行按本次需求和适用 SPEC 核验，不能以查询次数判断。没有匹配场景时，不得因此中止任务；根据 dws ec -h 查找对应命令，必要时读取叶子 Help 后继续执行。不要强行套用不适用的 SPEC。回退仍须遵守用户授权、真实接口能力、写操作确认和已确认的资料范围及排除条件。"

//go:embed context_scenarios/create-enterprise-space-v6.md
var contextEnterpriseSpec string

//go:embed context_scenarios/create-team-space-v8.md
var contextTeamSpec string

type contextScenarioFallback struct {
	OnNoMatch     string   `json:"onNoMatch"`
	HelpCommands  []string `json:"helpCommands"`
	StopOnNoMatch bool     `json:"stopOnNoMatch"`
}

type contextScenarioSummary struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Summary         string   `json:"summary"`
	UseWhen         []string `json:"useWhen"`
	AvoidWhen       []string `json:"avoidWhen"`
	RequiredInputs  []string `json:"requiredInputs"`
	SpecVersion     string   `json:"specVersion"`
	WorkflowVersion int      `json:"workflowVersion"`
	SpecSHA256      string   `json:"specSha256"`
	ReadCommand     string   `json:"readCommand"`
}

type contextScenarioStep struct {
	ID                   string   `json:"id"`
	Title                string   `json:"title"`
	Preconditions        []string `json:"preconditions"`
	ConfirmationRequired bool     `json:"confirmationRequired"`
	Commands             []string `json:"commands"`
	CompletionEvidence   []string `json:"completionEvidence"`
}

type contextScenarioDetail struct {
	contextScenarioSummary
	SpecMarkdown    string                  `json:"specMarkdown"`
	Workflow        []contextScenarioStep   `json:"workflow"`
	RoutingGuidance string                  `json:"routingGuidance"`
	Limitations     []string                `json:"limitations"`
	Fallback        contextScenarioFallback `json:"fallback"`
}

func contextScenarioFallbackRule() contextScenarioFallback {
	return contextScenarioFallback{OnNoMatch: "continue_with_command_help", HelpCommands: []string{"dws ec -h"}, StopOnNoMatch: false}
}

func contextScenarioRegistry() ([]contextScenarioDetail, string) {
	definitions := []struct {
		id, name, summary, body, specVersion string
		use, inputs, discovery               []string
		recallPath, confirmation             string
		spaceType                            string
	}{
		{
			id: "create-enterprise-space", name: "企业知识空间构建",
			summary: "按当前组织召回资料，核对标题、时间、实际阅读人数及敏感性，确认开放范围后构建企业空间",
			body:    contextEnterpriseSpec, specVersion: "V6",
			use:    []string{"用户说明企业建设目的或主题，需要从当前组织资料中选材并构建企业知识空间"},
			inputs: []string{"purpose"},
			discovery: []string{
				"按当前组织管理员身份使用 dws ec material admin-recall。按子任务寻找候选并记录覆盖缺口",
				"在线文档按 org_id + doc_id 去重，通过时间等质量筛选后须核实 read_user_cnt 至少为 5。上传文件按 org_id + node_id 去重，通过前三项质量筛选后列为待确认",
			},
			recallPath: "dws ec material admin-recall", spaceType: "ENTERPRISE",
			confirmation: "展示空间名称、默认开放范围和候选资料，标出待确认项与覆盖缺口。宿主提供确认按钮时等用户点击；纯文本交互中等待用户明确确认按其调整后的具体方案",
		},
		{
			id: "create-team-space", name: "团队知识空间构建",
			summary: "按已确认的贡献者范围逐位召回钉钉文档、钉钉知识库与 AI 听记，筛选后确认团队构建方案",
			body:    contextTeamSpec, specVersion: "V8",
			use:    []string{"用户说明团队建设目的、范围或主题，需要按指定知识贡献者的范围构建团队知识空间"},
			inputs: []string{"purpose", "contributors"},
			discovery: []string{
				"贡献者缺失时请用户补齐，不推断范围。用户指定部门时展开执行时的实际成员",
				"逐位使用真实 UID 调用 dws ec material recall，只保留钉钉文档、钉钉知识库和 AI 听记候选。按 org_id + doc_id 去重，再核对标题、创建或内容更新时间及敏感性",
			},
			recallPath: "dws ec material recall", spaceType: "TEAM",
			confirmation: "展示空间名称、知识贡献者、管理员和候选资料的名称、类型、来源、可阅读者人数。宿主提供确认按钮时等用户点击；纯文本交互中等待用户明确确认具体方案",
		},
	}
	entries := make([]contextScenarioDetail, 0, len(definitions)+4)
	for _, d := range definitions {
		workflow := []contextScenarioStep{
			{ID: "understand", Title: "理解目的", Preconditions: []string{"已掌握本场景完整 SPEC，可复用已读内容，不要求每次重查；复用用户已给事实，仅澄清缺失或冲突的必填信息"}, Commands: []string{"dws ec -h"}, CompletionEvidence: []string{"用户目的、适用范围和主题；空间类型及缺失信息的真实答复"}},
			{ID: "discover", Title: "发现并筛选资料", Preconditions: append([]string{
				"围绕用户目的查询资料，入选前读取真实目录和正文；标题、片段、历史记忆和来源校验不能替代内容核对。仅部分条目相关时选择具体文档",
				"仅使用 SPEC 白名单来源，先排除范围、授权和敏感性不合格资料，再综合排序。权限人数未知时如实标注，不把协作者或实际阅读量当作可阅读人数；不修改源权限来满足筛选",
				"按任务整理标题、入选依据和确认状态。发现结果有限时标明覆盖缺口，按子任务补充候选",
			}, d.discovery...), Commands: []string{
				d.recallPath + " --help",
				"dws doc read --help", "dws wiki node list --help", "dws drive permission get-setting --help",
			}, CompletionEvidence: []string{"召回回执、真实资料 ID、资料名称、类型、来源、读取资格和已知的可阅读人数", "已选、排除和待核验清单及理由；不能以来源校验代替发现或可见性核验"}},
			{ID: "confirm", Title: "展示方案并确认", Preconditions: []string{d.confirmation}, ConfirmationRequired: true, Commands: []string{"dws ec acl get --help"}, CompletionEvidence: []string{"具体方案与真实用户确认；泛泛初始需求不是具体方案确认"}},
			{ID: "build", Title: "构建与核验", Preconditions: []string{
				"具体方案已获确认；正常文本或产品交互均可确认同一具体方案，不重复确认已授权内容",
				"使用 dws ec mkdir --space-type " + d.spaceType + " 创建所确认类型的知识空间，默认仅构建 RAG（emb）。显式需要单层 wiki、emb、graph 或组合时按用户选择透传 --learning-method，不强制搭配其他层",
				contextCreateReplayGuidance,
				"写入前检查目的匹配、合并依据和引用；未通过部分暂缓写入",
			}, Commands: []string{"dws ec mkdir --help", "dws ec item status --help", "dws ec tree --help", "dws ec read --help", "dws ec acl get --help"}, CompletionEvidence: []string{"真实空间 ID、来源和任务终态；按实际任务状态确认完成", "写后核对学习状态、检索证据和实际权限。启用 Wiki 时回读目录与正文。生成内容不符时报告具体偏差或能力阻塞"}},
		}
		entries = append(entries, contextScenarioDetail{
			contextScenarioSummary: contextScenarioSummary{ID: d.id, Name: d.name, Summary: d.summary, UseWhen: d.use, AvoidWhen: []string{"只需已有空间问答、上传单文件或浏览时，不强套构建场景，按 Context Help 执行", "受众或贡献者范围不明确时先澄清，不凭创建关键词强套场景"}, RequiredInputs: d.inputs, SpecVersion: d.specVersion, WorkflowVersion: 2},
			SpecMarkdown:           d.body, Workflow: workflow,
			Limitations: []string{"本地只读协议，不调用模型、不读取业务资料、不自动创建或修改空间；workflow 不是执行引擎", "创建时按当前 Help 选择学习方式及来源参数", "加载 SPEC 不等于服务端强制来源白名单、敏感性筛选或贡献者边界，也不自动扩大开放范围", "发现、归属/可见性或部门范围核验、编译或写入能力不足时记录具体阻塞，不编造接口或放宽 SPEC"},
		})
	}
	entries = append(entries, contextPersonalScenario(), contextFindScenario(), contextPublicURLSummaryScenario(), contextSpaceUpgradeScenario())
	for i := range entries {
		entry := &entries[i]
		digest := sha256.Sum256([]byte(entry.SpecMarkdown))
		entry.SpecSHA256 = hex.EncodeToString(digest[:])
		entry.ReadCommand = "dws ec spec read --id " + entry.ID + " --format json"
		entry.RoutingGuidance = contextScenarioRouting
		entry.Fallback = contextScenarioFallbackRule()
	}
	// All content, metadata and execution guidance participate in the snapshot.
	encoded, _ := json.Marshal(entries) // Only concrete strings, slices, booleans and integers.
	revision := sha256.Sum256(encoded)
	return entries, hex.EncodeToString(revision[:])
}
