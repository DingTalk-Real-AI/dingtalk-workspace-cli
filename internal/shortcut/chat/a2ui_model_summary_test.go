// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
package chat

import (
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
)

func TestCrossPlatformCoverageMessagesSendA2UIModelSummary(t *testing.T) {
	for _, target := range [][]string{{"--group", "cid"}, {"--open-dingtalk-id", "DAAAAAAAAAAAiE"}} {
		for _, value := range []string{"", "\t\n\u0085\u00a0\u3000", " {\"业务\":\"结果 🐳\"}\n ", strings.Repeat("中", 2730) + "ab", strings.Repeat("中", 2731)} {
			f := &larkAlignmentCaller{}
			args := append([]string{"+messages-send", "--a2ui-messages", `["{\"version\":\"v1.0\"}"]`, "--summary-for-model", value, "--card-summary", "public", "--xpn-content", "notification", "--yes"}, target...)
			_, err := runChatParity(t, f, args...)
			if len(value) > 8192 {
				if apperrors.ExitCode(err) != 3 || len(f.calls) != 0 {
					t.Fatalf("err=%v calls=%d", err, len(f.calls))
				}
				continue
			}
			if err != nil || len(f.calls) != 1 {
				t.Fatalf("err=%v calls=%d", err, len(f.calls))
			}
			got, present := f.calls[0].args["summaryForModel"]
			if present != (strings.TrimSpace(value) != "") || (present && got != value) {
				t.Fatal("model context changed or omission lost")
			}
			if f.calls[0].args["summary"] != "public" || f.calls[0].args["xpnContent"] != "notification" {
				t.Fatal("model context changed public metadata")
			}
		}
	}
	for _, flag := range []string{"--summary-for-model=", "--summary-for-model=context"} {
		f := &larkAlignmentCaller{}
		_, err := runChatParity(t, f, "+messages-send", "--group", "cid", "--text", "ordinary", flag, "--yes")
		if apperrors.ExitCode(err) != 3 || len(f.calls) != 0 {
			t.Fatalf("card-only flag reached text transport: %v", err)
		}
	}
	f := &larkAlignmentCaller{}
	rt := optimizationRuntime(t, f, MessagesSend, map[string]string{"a2ui-messages": `["message"]`, "summary-for-model": strings.Repeat("a", 8193)})
	if err := executeMessagesSendUserShare(rt, "cid", "", "a2ui"); apperrors.ExitCode(err) != 3 || len(f.calls) != 0 {
		t.Fatalf("execution boundary accepted oversized context: %v", err)
	}
}
