// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import _ "embed"

const contextFindSpecID = "knowledge-retrieval"
const contextFindSpecReadCommand = "dws ec spec read --id " + contextFindSpecID + " --format json"
const contextWikiMissGuidance = "Wiki 未命中不能证明知识不存在。页面可读时索引仍可能在更新。用 dws ec wiki stat --context-set <ID> 查进度。在原授权范围内，按目录浏览 Wiki 页面用 dws ec tree --context-set <空间UUID> 再以 readRef 回读正文，允许查原文且尚未查过时用 dws ec search --source raw。"
const contextFindSpecGuidance = contextWikiMissGuidance + "需要了解检索参数、空间范围、Wiki、RAG 与图谱的可用范围、文字引用、图片核对、原文链接或逐步收窄问题的方法时，按需读取知识检索最佳实践 " + contextFindSpecReadCommand + "。已掌握时可直接复用。"

//go:embed context_scenarios/knowledge-retrieval-v4.md
var contextFindSpec string

func contextFindScenario() contextScenarioDetail {
	return contextScenarioDetail{
		contextScenarioSummary: contextScenarioSummary{
			ID:              contextFindSpecID,
			Name:            "知识检索最佳实践",
			Summary:         "按问题选择空间、页面或分片，逐步核验缺失事实",
			UseWhen:         []string{"根据已有资料回答问题，查找或核验事实和来源", "选择页面、分片或按已有线索逐步收窄检索", "查询当前组织中有权访问的客户或业务关系"},
			AvoidWhen:       []string{"只需目录或权限时按相应命令查询", "构建知识空间时使用对应构建 SPEC"},
			RequiredInputs:  []string{},
			SpecVersion:     "V4",
			WorkflowVersion: 4,
		},
		SpecMarkdown: contextFindSpec,
		Workflow: []contextScenarioStep{
			{
				ID: "query", Title: "按检索目的选择输入",
				Preconditions: []string{
					"ec search 和 ec graph-search 需要非空 --query。按目录浏览 Wiki 页面用 ec tree --context-set <空间UUID>（可选 --path、--limit、--cursor）。",
					"ec customer-graph-search 至少提供 --query、--type 或 --filters 之一。列出客户可只传 --type customer。ec customer-graph-get 用回执中的 --id。",
				},
				Commands:           []string{"dws ec search --help", "dws ec tree --help", "dws ec customer-graph-search --help"},
				CompletionEvidence: []string{"所选命令需要的问题、筛选条件或标识符"},
			},
			{
				ID: "scope", Title: "选择知识空间",
				Preconditions:      []string{"检索知识空间时填写已知空间 ID，未限定空间时省略。查客户图谱时核对当前组织及登录身份的客户图谱权限"},
				Commands:           []string{"dws ec search --help", "dws ec customer-graph-search --help"},
				CompletionEvidence: []string{"知识空间范围或当前组织的客户图谱访问范围"},
			},
			{
				ID: "sources", Title: "选择适用的检索来源",
				Preconditions:      []string{"按查询目的选择语义检索（ec search，默认精简，--detail full 查看完整明细）、Wiki 目录浏览（ec tree）、正文回读（ec read，支持 --match/--context-lines 本地字面定位）或图谱查询。分开依据 evidenceReview 的证据可用性与覆盖完整性决策，部分失败时保留已核实证据及覆盖状态"},
				Commands:           []string{"dws ec search --help", "dws ec tree --help", "dws ec read --help", "dws ec graph-search --help", "dws ec graph-expand --help", "dws ec customer-graph-search --help", "dws ec customer-graph-get --help"},
				CompletionEvidence: []string{"已核实的来源、适用范围及本次未覆盖部分"},
			},
		},
		Limitations: []string{"原文、Wiki 和图谱的可检索范围取决于空间当前可用产物。部分覆盖时核对 sourceResults 和 errors。"},
	}
}
