// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	authpkg "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/profilemetadata"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
	"strings"
)

// Resolve against the runner's effective directory without credentials,
// discovery, metadata migration, or writes, including in dry-run.
func (r *runtimeRunner) ValidateAitableAppReadonlyProfile(selector string) error {
	selector = strings.TrimSpace(selector)
	if !strings.Contains(selector, ",") {
		return nil
	}
	identity, err := profilemetadata.ResolveReadOnly(defaultConfigDir(), selector)
	if err != nil || identity == nil {
		return apperrors.NewValidation("App 只读入口一次仅支持一个 --profile；请对每个身份分别执行",
			apperrors.WithReason("app_readonly_multi_profile_unsupported"), apperrors.WithExecutionStarted(false), apperrors.WithRetryable(false))
	}
	return nil
}

func aitableAppReadonlyProfileUnavailable() error {
	return apperrors.NewDiscovery("调用器无法确认 App 只读请求的单一身份；未执行能力发现或业务调用",
		apperrors.WithReason("app_readonly_profile_unavailable"), apperrors.WithRetryable(false))
}

// SupportsMCPBooleanParameter fetches fresh, authenticated tools/list for every
// selected profile. No disk/process capability cache can outlive a rollback.
// Metadata proves the parameter contract only; deployment/routing readiness is
// a separate release gate, since an old Provider may silently ignore it.
func (r *runtimeRunner) SupportsMCPBooleanParameter(ctx context.Context, product, tool, parameter string) (bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	profile := authpkg.RuntimeProfile()
	selections, multi, err := runnerResolveMultiProfileSelections(defaultConfigDir(), profile)
	if err != nil {
		return false, apperrors.NewValidation(err.Error())
	}
	profiles := []string{profile}
	if multi {
		profiles = nil
		for _, selection := range selections {
			profiles = append(profiles, profileRuntimeSelector(selection.Profile, selection.Selector))
		}
	}
	if len(profiles) == 0 {
		return false, nil
	}
	for _, selected := range profiles {
		tools, err := runnerListProductTools(r, ctx, product, tool, selected)
		if err != nil {
			return false, err
		}
		if !toolHasBooleanParameter(tools, tool, parameter) {
			return false, nil
		}
	}
	return true, nil
}

func toolHasBooleanParameter(tools []transport.ToolDescriptor, name, parameter string) bool {
	count := 0
	supported := false
	for _, tool := range tools {
		if tool.Name != name {
			continue
		}
		count++
		properties, _ := tool.InputSchema["properties"].(map[string]any)
		property, _ := properties[parameter].(map[string]any)
		supported = booleanParameterAllowsFalse(property)
	}
	return count == 1 && supported
}

func booleanParameterAllowsFalse(property map[string]any) bool {
	if property["type"] != "boolean" {
		return false
	}
	if value, exists := property["const"]; exists && value != false {
		return false
	}
	if raw, exists := property["enum"]; exists {
		values, ok := raw.([]any)
		if !ok {
			return false
		}
		allowed := false
		for _, value := range values {
			if value == false {
				allowed = true
			}
		}
		if !allowed {
			return false
		}
	}
	// Do not infer support through an unresolved/conditional schema.
	for _, key := range []string{"$ref", "oneOf", "anyOf", "allOf", "not", "if", "then", "else"} {
		if _, exists := property[key]; exists {
			return false
		}
	}
	return true
}
