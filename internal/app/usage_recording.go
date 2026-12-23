// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package app

import (
	"context"
	"fmt"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut/usage"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
)

// recordingToolCaller decorates a ToolCaller to record the SHAPE of every MCP
// tool call into the local usage log (see internal/shortcut/usage). It is the
// single chokepoint through which helper and shortcut commands dispatch, so one
// wrapper captures all real usage. Recording never affects the call result and
// is skipped for dry-run.
type recordingToolCaller struct{ inner edition.ToolCaller }

func newRecordingToolCaller(inner edition.ToolCaller) edition.ToolCaller {
	return recordingToolCaller{inner: inner}
}

// WithCallDeadline implements helpers.CallDeadlineAligner for the wrapped caller.
func (r recordingToolCaller) WithCallDeadline(ctx context.Context) edition.ToolCaller {
	return mcpPublishedCallerWithDeadline(r, ctx)
}

func (r recordingToolCaller) CallTool(ctx context.Context, product, tool string, args map[string]any) (*edition.ToolResult, error) {
	dryRun := r.inner.DryRun()
	if !dryRun {
		beginRemoteWork(ctx)
	}
	recordedArgs := cloneToolArgs(args)
	res, err := r.inner.CallTool(ctx, product, tool, args)
	usage.Append(product, tool, recordedArgs, err == nil, dryRun)
	return res, err
}

func (r recordingToolCaller) CallReadTool(ctx context.Context, product, tool string, args map[string]any) (*edition.ToolResult, error) {
	inner, ok := r.inner.(edition.ReadToolCaller)
	if !ok {
		return nil, apperrors.NewInternal("ToolCaller read-only dry-run lookup is not configured")
	}
	beginRemoteWork(ctx)
	recordedArgs := cloneToolArgs(args)
	res, err := inner.CallReadTool(ctx, product, tool, args)
	// This is a real read even though the outer command is a dry-run. Record it
	// as such so usage evidence does not misclassify the lookup as skipped.
	usage.Append(product, tool, recordedArgs, err == nil, false)
	return res, err
}

func (r recordingToolCaller) ResolveToolProduct(ctx context.Context, products []string, tool string) (string, error) {
	inner, ok := r.inner.(toolProductResolver)
	if !ok {
		if len(products) == 0 {
			return "", fmt.Errorf("no MCP product candidates for tool %q", tool)
		}
		return products[0], nil
	}
	beginRemoteWork(ctx)
	return inner.ResolveToolProduct(ctx, products, tool)
}

// SupportsMCPTool forwards read-only discovery without recording it as a write.
func (r recordingToolCaller) SupportsMCPTool(ctx context.Context, product, tool string) (bool, error) {
	reader, ok := r.inner.(mcpToolCapabilityReader)
	if !ok {
		return false, nil
	}
	beginRemoteWork(ctx)
	return reader.SupportsMCPTool(ctx, product, tool)
}

func (r recordingToolCaller) SupportsMCPBooleanParameter(ctx context.Context, product, tool, parameter string) (bool, error) {
	reader, ok := r.inner.(mcpBooleanParameterReader)
	if !ok {
		return false, nil
	}
	beginRemoteWork(ctx)
	return reader.SupportsMCPBooleanParameter(ctx, product, tool, parameter)
}

func (r recordingToolCaller) ValidateAitableAppReadonlyProfile(selector string) error {
	validator, ok := r.inner.(aitableAppReadonlyProfileValidator)
	if !ok {
		return aitableAppReadonlyProfileUnavailable()
	}
	return validator.ValidateAitableAppReadonlyProfile(selector)
}

func (r recordingToolCaller) CallToolWithToken(
	ctx context.Context,
	token, product, tool string,
	args map[string]any,
) (*edition.ToolResult, error) {
	inner, ok := r.inner.(tokenOverrideToolCaller)
	if !ok {
		return nil, apperrors.NewInternal("ToolCaller token override is not configured")
	}
	dryRun := r.inner.DryRun()
	if !dryRun {
		beginRemoteWork(ctx)
	}
	recordedArgs := cloneToolArgs(args)
	res, err := inner.CallToolWithToken(ctx, token, product, tool, args)
	usage.Append(product, tool, recordedArgs, err == nil, dryRun)
	return res, err
}

func (r recordingToolCaller) Format() string { return r.inner.Format() }
func (r recordingToolCaller) DryRun() bool   { return r.inner.DryRun() }
func (r recordingToolCaller) Fields() string { return r.inner.Fields() }
func (r recordingToolCaller) JQ() string     { return r.inner.JQ() }

func cloneToolArgs(args map[string]any) map[string]any {
	if len(args) == 0 {
		return nil
	}
	out := make(map[string]any, len(args))
	for k, v := range args {
		out[k] = v
	}
	return out
}
