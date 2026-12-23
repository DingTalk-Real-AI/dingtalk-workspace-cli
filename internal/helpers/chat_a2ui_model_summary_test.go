// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
package helpers

import (
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
)

func TestCrossPlatformCoverageA2UIModelSummary(t *testing.T) {
	for _, target := range [][]string{{"--conversation-id", "group-1"}, {"--open-dingtalk-id", "DAAAAAAAAAAAiE"}} {
		for _, tc := range []struct {
			name, value      string
			omitted, invalid bool
		}{
			{name: "omitted", omitted: true},
			{name: "empty"},
			{name: "unicode blank", value: "\t\n\u0085\u00a0\u3000"},
			{name: "raw JSON", value: " {\"业务\":\"结果 🐳\"}\n "},
			{name: "8192 bytes", value: strings.Repeat("中", 2730) + "ab"},
			{name: "8193 bytes", value: strings.Repeat("中", 2731), invalid: true},
		} {
			t.Run(target[0]+"/"+tc.name, func(t *testing.T) {
				caller := &scriptedToolCaller{}
				args := append([]string{"message", "send-a2ui-card", "--content", `["{\"version\":\"v1.0\"}"]`, "--summary", "public", "--xpn-content", "notification"}, target...)
				if !tc.omitted {
					args = append(args, "--summary-for-model", tc.value)
				}
				err := runNativeCardUpdate(t, caller, args...)
				if tc.invalid {
					if apperrors.ExitCode(err) != 3 || caller.calls != 0 {
						t.Fatalf("err=%v calls=%d", err, caller.calls)
					}
					return
				}
				if err != nil || caller.calls != 1 {
					t.Fatalf("err=%v calls=%d", err, caller.calls)
				}
				got, present := caller.args["summaryForModel"]
				wantPresent := strings.TrimSpace(tc.value) != ""
				if present != wantPresent || (present && got != tc.value) {
					t.Fatal("model context changed or omission lost")
				}
				if caller.args["summary"] != "public" || caller.args["xpnContent"] != "notification" || caller.args["extension"] != nil {
					t.Fatal("model context changed public metadata")
				}
			})
		}
	}
}
