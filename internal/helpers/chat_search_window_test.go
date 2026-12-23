// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package helpers

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
)

func TestCrossPlatformCoverageChatSearchAtomicWindow(t *testing.T) {
	const full = `{"result":[{"openConversationId":"g1"}],"hasMore":false}`
	const wider = `{"result":{"groups":[{"openConversationId":"g1"},{"openConversationId":"g2"}],"hasMore":false}}`
	groups := make([]map[string]any, 100)
	for i := range groups {
		groups[i] = map[string]any{"openConversationId": fmt.Sprintf("g%d", i+1)}
	}
	maxWindow, err := json.Marshal(map[string]any{"result": groups, "hasMore": false})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		pages     []string
		extra     []string
		wantStop  string
		wantCount int
		fail      bool
	}{
		{"widen and deduplicate", []string{full, wider}, nil, "complete", 2, false},
		{"one page budget", []string{full}, []string{"--page-limit", "1"}, "page_limit", 1, false},
		{"maximum still full", []string{full, string(maxWindow)}, nil, "invalid_pagination", 100, true},
		{"probe has more", []string{full, `{"result":[{"openConversationId":"g1"}],"hasMore":true,"nextCursor":"n"}`, wider}, nil, "complete", 2, false},
		{"single item budget", []string{full}, []string{"--max-items", "1"}, "max_items", 1, false},
		{"wide window exceeds budget", []string{full, string(maxWindow)}, []string{"--max-items", "2"}, "max_items", 2, false},
		{"resumed window", []string{full}, []string{"--cursor", "resume"}, "complete", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &chatThreadCaller{responseQueues: map[string][]string{"im/search_groups": tc.pages}}
			args := append([]string{"search", "--query", "项目", "--limit", "1", "--page-all", "--page-delay", "0"}, tc.extra...)
			out, err := executeAtomicThreadCommandOutput(t, caller, args...)
			if (err != nil) != tc.fail || len(caller.calls) != len(tc.pages) {
				t.Fatalf("calls=%#v err=%v output=%s", caller.calls, err, out)
			}
			if len(tc.pages) > 1 && (caller.calls[0].args["limit"] != 1 || caller.calls[1].args["limit"] != 100 || caller.calls[1].args["cursor"] != "0" || caller.calls[1].args["keyword"] != "项目") {
				t.Fatalf("probe changed search: %#v", caller.calls)
			}
			if len(tc.pages) > 2 && caller.calls[2].args["cursor"] != "n" {
				t.Fatalf("lost cursor after probe: %#v", caller.calls)
			}
			var payload map[string]any
			if err := json.Unmarshal(out, &payload); err != nil {
				t.Fatalf("decode %s: %v", out, err)
			}
			if data, ok := payload["data"].(map[string]any); ok {
				payload = data
			}
			state, _ := payload["paging"].(map[string]any)
			if state["complete"] != (tc.wantStop == "complete") || state["stopReason"] != tc.wantStop || state["pages"] != float64(len(tc.pages)) || state["total"] != float64(tc.wantCount) || state["lastCursor"] == "0" {
				t.Fatalf("paging=%#v", state)
			}
		})
	}
}

func TestCrossPlatformCoverageChatSearchAtomicProbeFailure(t *testing.T) {
	const full = `{"result":[{"openConversationId":"g1"}],"hasMore":false}`
	for _, tc := range []struct {
		name, response string
		cause          error
		code           int
	}{
		{"auth", "", apperrors.NewAuth("expired"), 2},
		{"api", "", apperrors.NewAPI("read failed"), 1},
		{"bad envelope", `{"result":[]}`, nil, 1},
		{"missing id", `{"result":[{"openConversationId":"invalid-prefix"},{}],"hasMore":false}`, nil, 1},
		{"missing continuation", `{"result":[],"hasMore":true}`, nil, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &chatThreadCaller{responseQueues: map[string][]string{"im/search_groups": {full, tc.response}}, secondPageErr: tc.cause}
			out, err := executeAtomicThreadCommandOutput(t, caller, "search", "--query", "项目", "--limit", "1", "--page-all", "--page-delay", "0")
			if apperrors.ExitCode(err) != tc.code || len(caller.calls) != 2 {
				t.Fatalf("err=%v calls=%v output=%s", err, caller.calls, out)
			}
			var payload map[string]any
			if err := json.Unmarshal(out, &payload); err != nil {
				t.Fatal(err)
			}
			state, _ := payload["paging"].(map[string]any)
			if state["complete"] != false || state["total"] != float64(1) || state["partial"] != true || state["lastCursor"] == "0" || strings.Contains(string(out), "invalid-prefix") {
				t.Fatalf("lost partial or leaked internal cursor: %s", out)
			}
		})
	}
}

func TestCrossPlatformCoverageChatSearchAtomicFirstWindowFailure(t *testing.T) {
	caller := &chatThreadCaller{responses: map[string]string{"im/search_groups": `{"result":[]}`}}
	out, err := executeAtomicThreadCommandOutput(t, caller, "search", "--query", "项目", "--limit", "1", "--page-all")
	if apperrors.ExitCode(err) != 1 || len(caller.calls) != 1 || len(out) != 0 {
		t.Fatalf("err=%v calls=%v output=%s", err, caller.calls, out)
	}
}
