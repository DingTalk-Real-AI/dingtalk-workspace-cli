// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License").

package app

import _ "embed"

const contextPublicURLSummarySpecID = "summarize-public-url"

//go:embed context_scenarios/summarize-public-url-v1.md
var contextPublicURLSummarySpec string

func contextPublicURLSummaryScenario() contextScenarioDetail {
	return contextScenarioDetail{
		contextScenarioSummary: contextScenarioSummary{
			ID:      contextPublicURLSummarySpecID,
			Name:    "总结公开链接并保存到个人知识空间",
			Summary: "总结用户给出的公开文章，未指定目标时优先复用可写个人空间，确认无匹配后按文章主题创建个人空间",
			UseWhen: []string{"用户提供互联网公开 URL，明确要求总结，未指定知识空间且未要求不保存"},
			AvoidWhen: []string{
				"仅给链接、只读、未要求总结、链接非公开或无法证实公开",
				"用户指定空间时遵循原指令，明确不保存时只返回总结",
			},
			RequiredInputs:  []string{"url", "summaryRequest"},
			SpecVersion:     "V2",
			WorkflowVersion: 2,
		},
		SpecMarkdown: contextPublicURLSummarySpec,
		Workflow: []contextScenarioStep{
			{
				ID: "summarize", Title: "读取公开原文并总结",
				Preconditions:      []string{"核对 URL 可公开访问，仅依据实际读取的正文总结"},
				Commands:           []string{"dws ec -h"},
				CompletionEvidence: []string{"原文标题、来源 URL、总结和核心主题"},
			},
			{
				ID: "match", Title: "核对可写个人空间与候选内容",
				Preconditions: []string{
					"核对当前身份实际可写的已有个人空间，结合名称、描述及真实知识标题和正文判断",
					"多个候选都匹配时按核心主题、用途和内容延续性选一个，匹配接近时优先适合长期积累的空间",
					"查询失败或证据不足时补查，仍不能判断时请用户指定目标，不将未知当作无匹配",
				},
				Commands: []string{
					"dws ec ls --space-type PERSONAL --format json", "dws ec stat --help",
					"dws ec acl get --help", "dws ec source ls --help", "dws ec item ls --help",
					"dws ec search --help", "dws ec tree --help", "dws ec read --help",
				},
				CompletionEvidence: []string{"目标空间 ID、类型、写权限及匹配依据，或成功确认无匹配、暂无法判断的实际原因"},
			},
			{
				ID: "create", Title: "无匹配时创建个人空间",
				Preconditions: []string{
					"仅在成功查询并复核后确认没有匹配的可写个人空间时执行，包括尚无个人空间",
					"提炼适合持续积累的上位主题，保持明确的收录边界；创建仅限个人空间",
					"场景无需额外确认创建意图或命名；使用 CLI 时遵循创建命令的确认与授权要求，结果不明先核对原请求",
				},
				ConfirmationRequired: true,
				Commands:             []string{"dws ec mkdir --space-type PERSONAL --help", "dws ec stat --help"},
				CompletionEvidence:   []string{"回读新空间的真实 ID、个人类型和写权限，作为后续接入目标"},
			},
			{
				ID: "save", Title: "接入总结并回读",
				Preconditions: []string{
					"只向已核验的同一个个人空间接入包含原文标题、来源 URL 和总结的 Markdown 文件",
					"场景无需重复确认保存意图；使用 CLI 时履行当前写命令的确认与授权要求",
					"结果不明时先核对原任务，避免重复写入",
				},
				ConfirmationRequired: true,
				Commands:             []string{"dws ec put --help", "dws ec task status --help", "dws ec item status --help"},
				CompletionEvidence:   []string{"返回总结及实际空间，按本次回执区分已受理、已保存、失败和状态不明"},
			},
		},
		Limitations: []string{
			"场景发现和阅读为本地只读。Agent 负责读取链接、判断语义及执行后续业务操作",
			"通过现有 CLI 写命令时需遵循其确认门禁，不能直接用场景匹配替代命令确认",
		},
	}
}
