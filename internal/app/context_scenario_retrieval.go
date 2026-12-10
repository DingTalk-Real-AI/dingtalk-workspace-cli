// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import _ "embed"

const contextFindSpecID = "knowledge-retrieval"
const contextFindSpecReadCommand = "dws ec spec read --id " + contextFindSpecID + " --format json"
const contextFindSpecGuidance = "需要了解检索参数、空间范围、Wiki、RAG 与图谱的可用范围、正文引用或逐步收窄问题的方法时，按需读取知识检索最佳实践 " + contextFindSpecReadCommand + "。已掌握时可直接复用。"

//go:embed context_scenarios/knowledge-retrieval-v4.md
var contextFindSpec string

func contextFindScenario() contextScenarioDetail {
	return contextScenarioDetail{
		contextScenarioSummary: contextScenarioSummary{
			ID:              contextFindSpecID,
			Name:            "知识检索最佳实践",
			Summary:         "按问题选择空间、页面或分片，逐步核验缺失事实",
			UseWhen:         []string{"根据已有资料回答问题，查找或核验事实和来源", "选择页面、分片或按已有线索逐步收窄检索"},
			AvoidWhen:       []string{"只需目录或权限时按相应命令查询", "构建知识空间时使用对应构建 SPEC"},
			RequiredInputs:  []string{"query"},
			SpecVersion:     "V4",
			WorkflowVersion: 3,
		},
		SpecMarkdown: contextFindSpec,
		Workflow: []contextScenarioStep{
			{
				ID: "query", Title: "明确检索问题",
				Preconditions:      []string{"用非空字符串描述要查找的问题或事实"},
				Commands:           []string{"dws ec search --help"},
				CompletionEvidence: []string{"实际检索问题"},
			},
			{
				ID: "scope", Title: "选择知识空间",
				Preconditions:      []string{"已明确空间时填写实际 ID。未限定空间时省略"},
				Commands:           []string{"dws ec search --help"},
				CompletionEvidence: []string{"指定的空间 ID 或自动检索范围"},
			},
			{
				ID: "sources", Title: "选择适用的检索来源",
				Preconditions:      []string{"按查询目的选择语义检索、对象定位、字面匹配或图谱。部分失败时保留已核实证据及覆盖状态"},
				Commands:           []string{"dws ec search --help", "dws ec find --help", "dws ec grep --help", "dws ec read --help", "dws ec graph-search --help", "dws ec graph-expand --help"},
				CompletionEvidence: []string{"已核实的来源、适用范围及本次未覆盖部分"},
			},
		},
		Limitations: []string{"原文、Wiki 和图谱的可检索范围取决于空间当前可用产物。部分覆盖时核对 sourceResults 和 errors。"},
	}
}
