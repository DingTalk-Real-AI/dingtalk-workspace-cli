// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package aitable

import (
	"errors"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"strings"
	"testing"
)

func TestCrossPlatformCoverageAppInitializationRequiresConfirmationAndVerifiesWrite(t *testing.T) {
	for _, command := range []string{"+app-get", "+app-page-list"} {
		caller := &upsertByKeyCaller{}
		if _, err := runAITableCompositeCLI(t, caller, command, "--base-id", "B"); err == nil || len(caller.calls) != 0 {
			t.Fatalf("%s must require confirmation before sending requests: err=%v calls=%v", command, err, caller.calls)
		}
	}
	for _, created := range []bool{false, true} {
		first := parityStep(map[string]any{"status": "success", "data": map[string]any{"created": created, "app": map[string]any{"appId": "A"}}})
		read := parityStep(map[string]any{"status": "success", "data": map[string]any{"created": false, "app": map[string]any{"appId": "A"}}})
		caller := &upsertByKeyCaller{steps: []upsertByKeyStep{first, read}}
		out, err := runAITableCompositeCLI(t, caller, "+app-get", "--base-id", "B", "--yes")
		wantCalls := 1
		if created {
			wantCalls = 2
		}
		if err != nil || len(caller.calls) != wantCalls || !strings.Contains(out, `"status": "verified"`) {
			t.Fatalf("created=%t out=%s err=%v calls=%v", created, out, err, caller.calls)
		}
		for _, call := range caller.calls {
			if _, ok := call.args["autoCreate"]; ok {
				t.Fatal("legacy default changed")
			}
		}
	}
	caller := &upsertByKeyCaller{steps: []upsertByKeyStep{parityStep(map[string]any{"status": "success", "data": map[string]any{"pages": []any{}, "total": 0}})}}
	if _, err := runAITableCompositeCLI(t, caller, "+app-page-list", "--base-id", "B", "--yes"); err != nil || len(caller.calls) != 1 {
		t.Fatalf("list gate: %v %v", err, caller.calls)
	}
	// Empty text cannot establish a confirmed write result.
	caller = &upsertByKeyCaller{steps: []upsertByKeyStep{{text: ""}}}
	if _, err := runAITableCompositeCLI(t, caller, "+app-get", "--base-id", "B", "--yes"); err == nil {
		t.Fatal("strict acknowledgement disabled")
	}
}

func TestCrossPlatformCoverageAppInitializationUnknownReadbackDoesNotReplay(t *testing.T) {
	caller := &upsertByKeyCaller{steps: []upsertByKeyStep{
		parityStep(map[string]any{"status": "success", "data": map[string]any{"created": true, "app": map[string]any{"appId": "A"}}}),
		{err: errors.New("readback unavailable")},
	}}
	_, err := runAITableCompositeCLI(t, caller, "+app-get", "--base-id", "B", "--yes")
	if err == nil || len(caller.calls) != 2 {
		t.Fatalf("unknown was retried: %v %v", err, caller.calls)
	}
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Retryable {
		t.Fatalf("unknown recovery changed: %v", err)
	}
}
