// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
)

func TestCrossPlatformCoverageContextCreateOmitsWikiInstructions(t *testing.T) {
	runtime := &contextRuntime{flags: &GlobalFlags{DryRun: true}}
	tool := schemaContractPayloadForBoundCanonicals(t, newECTrialTestRoot(), "ec.set_create").Tools["ec.set_create"]
	params := tool["parameters"].(map[string]any)

	removed := []struct {
		flag, property string
	}{
		{"wiki-instructions", "wikiInstructions"},
		{"wiki-page-instructions", "wikiPageInstructions"},
		{"wiki-directory-instructions", "wikiDirectoryInstructions"},
	}
	args := map[string]any{
		"name":        "验收个人空间",
		"spaceType":   "PERSONAL",
		"sourcesFile": contextManifest(t, `[{"sourceType":"KNOWLEDGE_BASE","platform":"DINGTALK","sourceIds":["wiki-fixture"]}]`),
	}
	for _, rule := range removed {
		if _, exists := params[rule.flag]; exists {
			t.Fatalf("removed flag still present in Schema: %s", rule.flag)
		}
		command := newContextSetCreateCommand(runtime)
		command.SetArgs([]string{"--name", "验收个人空间", "--" + rule.flag, "test"})
		if err := corecmd.ExecuteForTest(command); err == nil || !strings.Contains(err.Error(), "unknown flag") {
			t.Fatalf("--%s returned %v", rule.flag, err)
		}
		args[rule.property] = "stale input"
	}
	preview, _, err := runtime.completeCreate(context.Background(), args)
	if err != nil {
		t.Fatal(err)
	}
	request := preview["request"].(map[string]any)
	for _, rule := range removed {
		if _, exists := request[rule.property]; exists {
			t.Fatalf("removed field still sent: %s", rule.property)
		}
	}
	if request["tenantId"] != "pc" || !reflect.DeepEqual(request["learningMethods"], []any{"emb"}) {
		t.Fatalf("personal creation changed: %v", request)
	}
	sources := request["sources"].([]any)
	if len(sources) != 1 || sources[0].(map[string]any)["sourceType"] != "KNOWLEDGE_BASE" {
		t.Fatalf("knowledge-base source changed: %v", sources)
	}
}
