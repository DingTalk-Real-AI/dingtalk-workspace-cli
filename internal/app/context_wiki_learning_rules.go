// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"encoding/json"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/jsonutil"
	"github.com/spf13/cobra"
)

const (
	contextWikiRulesFlag        = "wiki-learning-instructions"
	contextWikiRulesKey         = "wikiLearningInstructions"
	contextWikiRulesHelp        = "Wiki 学习规则 JSON 对象。可选字符串字段 wikiInstructions（通用）、wikiPageInstructions（页面）、wikiDirectoryInstructions（目录）。"
	contextSetProfileUpdateTool = "context_set_profile_update"
)

func contextWikiRulesFlagSpec() corecmd.FlagSpec {
	return corecmd.FlagSpec{
		Name: contextWikiRulesFlag, Bind: contextWikiRulesKey, Usage: contextWikiRulesHelp,
		OmitEmpty: true, Transform: contextParseWikiRules,
	}
}

func contextWikiRulesParam() contract.ParamDecl {
	return contract.ParamDecl{
		Name: contextWikiRulesFlag, Property: contextWikiRulesKey, InterfaceType: "object", Description: contextWikiRulesHelp,
	}
}

func contextValidateWikiRulesFlag(cmd *cobra.Command) error {
	if cmd.Flags().Changed(contextWikiRulesFlag) {
		raw, _ := cmd.Flags().GetString(contextWikiRulesFlag)
		if raw == "" {
			return apperrors.NewValidation("--" + contextWikiRulesFlag + " 需要 JSON 对象；清空规则请传 {}")
		}
	}
	return nil
}

func contextParseWikiRules(raw string) (any, error) {
	invalid := apperrors.NewValidation("--" + contextWikiRulesFlag + " 需要合法的 JSON 对象。只接受三个可选字符串字段，不接受重复字段或 NUL。" + contextWikiRulesHelp)
	var rules map[string]any
	if jsonutil.RejectDuplicateObjectKeys([]byte(raw)) != nil || json.Unmarshal([]byte(raw), &rules) != nil || rules == nil {
		return nil, invalid
	}
	for key, value := range rules {
		switch key {
		case "wikiInstructions", "wikiPageInstructions", "wikiDirectoryInstructions":
			text, ok := value.(string)
			if !ok || strings.ContainsRune(text, 0) {
				return nil, invalid
			}
		default:
			return nil, invalid
		}
	}
	return rules, nil
}
