// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"slices"

	authpkg "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

type aitableFormWriteParameterReader interface {
	SupportsAitableFormWriteParameter(ctx context.Context, product, tool, parameter, parameterType string) (bool, error)
}

func (a *toolCallerAdapter) SupportsAitableFormWriteParameter(ctx context.Context, product, tool, parameter, parameterType string) (bool, error) {
	reader, ok := a.runner.(aitableFormWriteParameterReader)
	if !ok {
		return false, nil
	}
	return reader.SupportsAitableFormWriteParameter(ctx, product, tool, parameter, parameterType)
}

func (r recordingToolCaller) SupportsAitableFormWriteParameter(ctx context.Context, product, tool, parameter, parameterType string) (bool, error) {
	reader, ok := r.inner.(aitableFormWriteParameterReader)
	if !ok {
		return false, nil
	}
	beginRemoteWork(ctx)
	return reader.SupportsAitableFormWriteParameter(ctx, product, tool, parameter, parameterType)
}

// SupportsAitableFormWriteParameter reads the actual write route's fresh schema for each selected profile.
func (r *runtimeRunner) SupportsAitableFormWriteParameter(ctx context.Context, product, tool, parameter, parameterType string) (bool, error) {
	if r != nil && r.globalFlags != nil && r.globalFlags.Mock {
		return true, nil
	}
	profile := authpkg.RuntimeProfile()
	selections, multi, err := runnerResolveMultiProfileSelections(defaultConfigDir(), profile)
	if err != nil {
		return false, apperrors.NewValidation(err.Error())
	}
	profiles := []string{profile}
	if multi {
		profiles = make([]string, 0, len(selections))
		for _, selection := range selections {
			profiles = append(profiles, profileRuntimeSelector(selection.Profile, selection.Selector))
		}
	}
	for _, selected := range profiles {
		tools, err := runnerListProductTools(r, ctx, product, tool, selected)
		if err != nil {
			return false, err
		}
		if !aitableFormToolDeclaresParameter(tools, tool, parameter, parameterType) {
			return false, nil
		}
	}
	return len(profiles) != 0, nil
}

func aitableFormToolDeclaresParameter(tools []transport.ToolDescriptor, name, parameter, parameterType string) bool {
	matches := 0
	supported := false
	for _, tool := range tools {
		if tool.Name != name {
			continue
		}
		matches++
		properties, _ := tool.InputSchema["properties"].(map[string]any)
		property, _ := properties[parameter].(map[string]any)
		declaredType, _ := property["type"].(string)
		supported = declaredType == parameterType || (parameterType == "integer" && declaredType == "number")
		// Both form clear flags send true. The App read-only probe checks
		// false, which would allow an update that silently skips the clear.
		if parameterType == "boolean" {
			if value, exists := property["const"]; exists && value != true {
				return false
			}
			if raw, exists := property["enum"]; exists {
				values, _ := raw.([]any)
				if !slices.Contains(values, any(true)) {
					return false
				}
			}
			// As in the read-only probe, conditional schemas cannot establish support.
			for _, key := range []string{"$ref", "oneOf", "anyOf", "allOf", "not", "if", "then", "else"} {
				if _, exists := property[key]; exists {
					return false
				}
			}
		}
	}
	return matches == 1 && supported
}
