// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import _ "embed"

//go:embed context_scenarios/create-personal-space-v3.md
var contextPersonalSpec string

func contextPersonalScenario() contextScenarioDetail {
	return contextScenarioDetail{
		contextScenarioSummary: contextScenarioSummary{
			ID:      "create-personal-space",
			Name:    "个人知识空间构建",
			Summary: "为自己沉淀有来源依据、可检索、可持续更新的个人知识，默认仅本人可用",
			UseWhen: []string{"为自己建知识库、个人 Wiki 或知识空间，将自己的学习笔记、项目复盘、工作方法等资料整理成可持续维护的个人知识"},
			AvoidWhen: []string{
				"用途是团队协作或面向企业成员建设公共知识空间时，按实际受众和建设目的匹配团队或企业场景",
				"只需在已有空间问答、上传单文件或浏览时，按 dws ec -h 查找对应命令；用途或受众不明确时先澄清",
			},
			RequiredInputs:  []string{"purpose"},
			SpecVersion:     "V3",
			WorkflowVersion: 1,
		},
		SpecMarkdown: contextPersonalSpec,
		Workflow: []contextScenarioStep{
			{
				ID: "understand", Title: "理解目的",
				Preconditions:      []string{"已掌握个人空间完整 SPEC。结合用户已给的信息确认用途、主题范围和预期产物；信息不足时先给出可调整的方案，避免擅自扩大范围"},
				Commands:           []string{"dws ec -h"},
				CompletionEvidence: []string{"明确的构建目的、个人使用场景和预期产物"},
			},
			{
				ID: "discover", Title: "发现并筛选资料",
				Preconditions: []string{
					"仅在用户明确授权的钉钉知识库和钉钉文档（均含 AI 表格）及 AI 听记内核对目录、正文、主题和时间。核实整理、保存及写入个人空间的权限",
					"按 SPEC 先排除无关内容、私聊、访问凭据、他人敏感信息和受限制资料，再综合解释取舍；自动发现和冷启动默认排除本人高敏资料",
					"本人高敏资料须由用户明确要求，且目的确有需要、仅供本人使用，确认后仅纳入最小必要范围",
				},
				Commands:           []string{"dws wiki node list --help", "dws doc read --help", "dws minutes get transcription --help"},
				CompletionEvidence: []string{"获准候选资料的类型、真实来源、权限和更新时间，以及已选、排除和暂缓材料及理由"},
			},
			{
				ID: "confirm", Title: "展示方案并确认",
				Preconditions:        []string{"展示名称、构建目的、本人所有且默认仅本人可用、资料与排除清单、学习方式和预期产物、更新安排及计划分享时的检查规则；用户调整落实后再确认"},
				ConfirmationRequired: true,
				Commands:             []string{"dws ec mkdir --help"},
				CompletionEvidence:   []string{"具体方案和真实用户确认，以及已确认的资料范围、维护方式与开放范围"},
			},
			{
				ID: "build", Title: "构建与核验",
				Preconditions: []string{
					"具体方案已获确认后，用 dws ec mkdir --space-type PERSONAL 创建，按当前 Help 提交已确认的来源，默认仅构建 RAG（emb）。显式需要单层 wiki、emb、graph 或组合时按用户选择透传 --learning-method，不强制搭配其他层",
					contextCreateReplayGuidance,
					"需要 Wiki 和目录时按完整 SPEC 编译。写前检查事实依据、真实引用、重复、合并、版本和敏感信息；未通过的内容暂缓写入",
				},
				Commands: []string{"dws ec mkdir --help", "dws ec stat --help", "dws ec item status --help", "dws ec tree --help", "dws ec read --help", "dws ec acl get --help"},
				CompletionEvidence: []string{
					"回读空间 ID、PERSONAL 类型、所有者和实际开放范围；回读来源学习状态与检索证据。启用 Wiki 时回读生成目录与正文、真实引用和适用时间或版本",
					"按实际任务状态确认构建完成；反馈实际产物、未采用或暂缓内容及后续更新方式。计划分享时重新检查敏感信息、企业或第三方资料与引用来源权限",
				},
			},
		},
		Limitations: []string{
			"本地只读引导。实际发现、授权核验、编译、写入和查询取决于当前身份、命令与服务端能力",
			"读取资料的权限不代表允许长期保存、二次加工或分享；发现、权限、类型、编译或写入无法确认时，报告具体阻塞",
		},
	}
}
