// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"errors"
	"reflect"
	"testing"

	authpkg "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func TestCrossPlatformCoverageAitableFormClearRequiresBooleanTrue(t *testing.T) {
	for _, tc := range []struct {
		name     string
		property map[string]any
		want     bool
	}{
		{"unrestricted", map[string]any{"type": "boolean"}, true},
		{"true only", map[string]any{"type": "boolean", "const": true}, true},
		{"both", map[string]any{"type": "boolean", "enum": []any{false, true}}, true},
		{"false only", map[string]any{"type": "boolean", "const": false}, false},
		{"restricted", map[string]any{"type": "boolean", "enum": []any{false}}, false},
		{"excludes true", map[string]any{"type": "boolean", "not": map[string]any{"const": true}}, false},
		{"reference", map[string]any{"type": "boolean", "$ref": "#/$defs/clear"}, false},
		{"string", map[string]any{"type": "boolean", "enum": []any{"true"}}, false},
		{"malformed", map[string]any{"type": "boolean", "enum": true}, false},
		{"wrong type", map[string]any{"type": "string", "const": true}, false},
	} {
		tool := transport.ToolDescriptor{Name: "update_form_info", InputSchema: map[string]any{
			"properties": map[string]any{"clearDescription": tc.property},
		}}
		if got := aitableFormToolDeclaresParameter([]transport.ToolDescriptor{tool}, tool.Name, "clearDescription", "boolean"); got != tc.want {
			t.Errorf("%s: supported=%v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestCrossPlatformCoverageAitableFormWriteSchemaUsesActualRoute(t *testing.T) {
	ctx := t.Context()
	const product, tool, param = "aitable-helper", "update_share_form", "submitTimesUserLimitCount"
	var profiles []string
	schemaErr := errors.New("tools/list unavailable")
	var schemaError error
	var failProfile string
	testseam.Swap(t, &runnerListProductTools, func(_ *runtimeRunner, _ context.Context, gotProduct, gotTool, profile string) ([]transport.ToolDescriptor, error) {
		if gotProduct != product || gotTool != tool {
			t.Fatalf("wrong route %s/%s", gotProduct, gotTool)
		}
		profiles = append(profiles, profile)
		if schemaError != nil {
			return nil, schemaError
		}
		descriptor := transport.ToolDescriptor{Name: tool}
		if profile != failProfile || failProfile == "" {
			descriptor.InputSchema = map[string]any{"properties": map[string]any{param: map[string]any{"type": "number"}}}
		}
		return []transport.ToolDescriptor{{Name: "get_share_form_config"}, descriptor}, nil
	})
	selections := []multiProfileSelection{
		{Selector: "first", Profile: authpkg.Profile{CorpID: "corp", UserID: "first"}},
		{Selector: "second", Profile: authpkg.Profile{CorpID: "corp", UserID: "second"}},
	}
	first := profileRuntimeSelector(selections[0].Profile, "first")
	second := profileRuntimeSelector(selections[1].Profile, "second")
	var multi bool
	var selectionError error
	testseam.Swap(t, &runnerResolveMultiProfileSelections, func(string, string) ([]multiProfileSelection, bool, error) {
		return selections, multi, selectionError
	})
	r := &runtimeRunner{}
	check := recordingToolCaller{inner: &toolCallerAdapter{runner: r}}
	if ok, err := check.SupportsAitableFormWriteParameter(ctx, product, tool, param, "integer"); !ok || err != nil {
		t.Fatalf("explicit numeric parameter is supported: %v %v", ok, err)
	}
	multi, failProfile = true, second
	profiles = nil
	if ok, err := check.SupportsAitableFormWriteParameter(ctx, product, tool, param, "integer"); ok || err != nil || !reflect.DeepEqual(profiles, []string{first, second}) {
		t.Fatalf("mixed profiles accepted: %v %v %#v", ok, err, profiles)
	}
	schemaError = schemaErr
	if ok, err := r.SupportsAitableFormWriteParameter(ctx, product, tool, param, "integer"); ok || !errors.Is(err, schemaErr) {
		t.Fatalf("discovery error lost: %v %v", ok, err)
	}
	selections = nil
	schemaError = nil
	if ok, err := r.SupportsAitableFormWriteParameter(ctx, product, tool, param, "integer"); ok || err != nil {
		t.Fatalf("no profiles were incorrectly accepted: %v %v", ok, err)
	}
	selectionError = errors.New("profile lookup failed")
	if ok, err := r.SupportsAitableFormWriteParameter(ctx, product, tool, param, "integer"); ok || err == nil {
		t.Fatalf("profile error lost: %v %v", ok, err)
	}
	withoutRunner := &toolCallerAdapter{}
	withoutCaller := recordingToolCaller{}
	if ok, _ := withoutRunner.SupportsAitableFormWriteParameter(ctx, product, tool, param, "integer"); ok {
		t.Fatal("incomplete runner declared support")
	}
	if ok, _ := withoutCaller.SupportsAitableFormWriteParameter(ctx, product, tool, param, "integer"); ok {
		t.Fatal("incomplete caller declared support")
	}
	if ok, err := (&runtimeRunner{globalFlags: &GlobalFlags{Mock: true}}).SupportsAitableFormWriteParameter(ctx, product, tool, param, "integer"); !ok || err != nil {
		t.Fatalf("local mock unexpectedly queried the gateway: %v %v", ok, err)
	}
}
