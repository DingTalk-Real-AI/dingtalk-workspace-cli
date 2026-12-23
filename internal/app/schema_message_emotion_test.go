// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"strings"
	"testing"
)

func TestCrossPlatformCoverageMessageEmotionResultSchema(t *testing.T) {
	for _, path := range []string{"chat +chat-messages", "chat +search-msg"} {
		t.Run(path, func(t *testing.T) {
			for _, compact := range []bool{false, true} {
				args := []string{"--cli-path", path}
				if compact {
					args = append(args, "--compact")
				}
				payload := executeShortcutSchemaQuery(t, args...)
				summary, _ := payload["agent_summary"].(string)
				for _, term := range []string{"isEmotion", "emotionType", "SYSTEM/CUSTOM", "独立原值透传", "缺省省略", "false/null"} {
					if !strings.Contains(summary, term) {
						t.Fatalf("compact=%v: missing %q in agent summary %q", compact, term, summary)
					}
				}
				// These existing dual_validate leaves still emit legacy output. Publishing
				// the unified-envelope Result would disagree with their runtime contract.
				if path == "chat +chat-messages" {
					result, _ := payload["result"].(map[string]any)
					collections, _ := result["collections"].([]any)
					if result["envelope_shape"] != "legacy" || result["data_root_path"] != "$" || len(collections) != 1 {
						t.Fatalf("compact=%v: expected legacy history result: %v", compact, result)
					}
					list, _ := collections[0].(map[string]any)
					if list["path"] != "messages" {
						t.Fatalf("compact=%v: unexpected history path: %v", compact, list)
					}
				} else if _, published := payload["result"]; published {
					t.Fatalf("compact=%v: dual_validate must keep the shadow result internal", compact)
				}
			}
		})
	}
}

func TestCrossPlatformCoverageMessageMetadataSchema(t *testing.T) {
	for _, path := range []string{"chat +chat-messages", "chat +search-msg", "chat +messages-mget"} {
		t.Run(path, func(t *testing.T) {
			for _, args := range [][]string{{"--cli-path", path}, {"--cli-path", path, "--compact"}} {
				payload := executeShortcutSchemaQuery(t, args...)
				summary, _ := payload["agent_summary"].(string)
				for _, term := range []string{"senderId", "senderType", "sendType", "contact", "flowStatus", "缺省字段省略"} {
					if !strings.Contains(summary, term) {
						t.Errorf("%v missing %q in agent summary %q", args, term, summary)
					}
				}
			}
		})
	}
}
