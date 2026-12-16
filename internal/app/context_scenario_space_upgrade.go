// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import _ "embed"

const contextSpaceUpgradeSpecID = "upgrade-space-learning"

//go:embed context_scenarios/upgrade-space-learning-v1.md
var contextSpaceUpgradeSpec string

func contextSpaceUpgradeScenario() contextScenarioDetail {
	return contextScenarioDetail{
		contextScenarioSummary: contextScenarioSummary{
			ID: contextSpaceUpgradeSpecID, Name: "为已有空间开启 Wiki 或图谱",
			Summary:         "核对目标空间和已有策略，按确认的目标策略升档并回读进度",
			UseWhen:         []string{"为已有 Dataset 空间增加 Wiki 或图谱能力"},
			AvoidWhen:       []string{"创建新空间、修改基础资料、重试失败条目或只查询学习状态"},
			RequiredInputs:  []string{"contextSetId", "learningMethods"},
			SpecVersion:     "V1",
			WorkflowVersion: 1,
		},
		SpecMarkdown: contextSpaceUpgradeSpec,
		Workflow: []contextScenarioStep{
			{ID: "scope", Title: "确认目标空间及现状", Commands: []string{"dws ec ls --help", "dws ec stat --help"},
				CompletionEvidence: []string{"真实 Dataset UUID、当前学习策略和空间配置权限"}},
			{ID: "upgrade", Title: "确认并提交完整目标策略", ConfirmationRequired: true,
				Commands: []string{"dws ec space upgrade --help"}, CompletionEvidence: []string{"已获确认的空间和目标策略、服务端保存的学习策略"}},
			{ID: "verify", Title: "回读配置和产物", Commands: []string{"dws ec stat --help", "dws ec item status --help", "dws ec tree --help", "dws ec graph-search --help"},
				CompletionEvidence: []string{"当前学习进度与可读产物，或明确记录尚在构建"}},
		},
		Limitations: []string{"升级保留已有能力。任务 ID 是可选回执，确认进度应按空间查询。"},
	}
}
