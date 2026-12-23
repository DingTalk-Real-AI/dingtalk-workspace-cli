// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package aitable

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestCrossPlatformCoverageRecordProjectedBatches(t *testing.T) {
	testseam.Swap(t, &recordReadbackWait, func(context.Context, time.Duration) error { t.Fatal("unexpected readback backoff"); return nil })
	stored := map[string]bool{}
	for _, n := range []int{25, 25, 101} {
		offset := len(stored)
		records := make([]map[string]any, n)
		for i := range records {
			records[i] = map[string]any{"recordId": fmt.Sprintf("r%d", offset+i), "cells": map[string]any{"U": []any{map[string]any{"userRef": "ref"}}, "C": 12.51, "R": map[string]any{"markdown": "**name** [doc](https://example.org)"}}}
		}
		writes := 0
		caller := &upsertByKeyCaller{callFn: func(_ int, _, tool string, args map[string]any) (string, error) {
			switch tool {
			case "record_upsert":
				writes++
				for _, row := range args["records"].([]any) {
					stored[recordID(row.(map[string]any))] = true
				}
				return `{"acknowledged":true}`, nil
			case "get_fields":
				return `{"fields":[{"fieldId":"U","type":"user"},{"fieldId":"C","type":"currency"},{"fieldId":"R","type":"richText"}]}`, nil
			case "query_records":
				rows := []map[string]any{}
				for _, id := range args["recordIds"].([]string) {
					if !stored[id] {
						t.Fatal("read before write", id)
					}
					rows = append(rows, map[string]any{"recordId": id, "cells": map[string]any{"U": []any{map[string]any{"userId": "id", "corpId": "corp"}}, "C": "13", "R": map[string]any{"markdown": "name [doc](https://example.org)"}}})
				}
				return mustJSONText(t, map[string]any{"records": rows}), nil
			default:
				return "", fmt.Errorf("unexpected %s", tool)
			}
		}}
		out, err := runRecordBatchCLI(t, caller, "+record-upsert", records)
		if err != nil || !strings.Contains(out, projectedVerification) || !strings.Contains(out, "unprovableFields") || !strings.Contains(out, projectionWarning) || len(stored) != offset+n || writes != (n+recordBatchSize-1)/recordBatchSize {
			t.Fatalf("%d rows, writes=%d, err=%v, output=%s", n, writes, err, out)
		}
	}
}

func TestCrossPlatformCoverageRecordRichTextMismatch(t *testing.T) {
	for _, actual := range []string{"lost", "**x** [go](https://wrong.example)", "[go](https://a.example) x"} {
		caller := &upsertByKeyCaller{steps: []upsertByKeyStep{{text: `{"updatedCount":1}`}, {text: mustJSONText(t, map[string]any{"records": []any{map[string]any{"recordId": "r", "cells": map[string]any{"R": map[string]any{"markdown": actual}}}}})}, {text: `{"fields":[{"fieldId":"R","type":"richText"}]}`}}}
		_, err := runRecordBatchCLI(t, caller, "+record-upsert", []map[string]any{{"recordId": "r", "cells": map[string]any{"R": map[string]any{"markdown": "x [go](https://a.example)"}}}})
		var typed *apperrors.Error
		if !errors.As(err, &typed) || typed.ExitCode() != 1 || typed.Details["result"].(compositeResult).Verification["readback"] != "mismatch" || len(caller.calls) != 3 {
			t.Fatal(actual, err, caller.calls)
		}
	}
}

func TestCrossPlatformCoverageRecordProjectionBoundaries(t *testing.T) {
	list := func(k string, v any) []any { return []any{map[string]any{k: v}} }
	for _, tc := range []struct {
		kind      string
		got, want any
		ok        bool
	}{
		{"department", list("deptId", int64(3)), list("deptId", "3"), true},
		{"department", list("deptId", 2), list("deptId", "3"), false},
		{"group", list("cid", "7"), list("openConversationId", "open"), true},
		{"group", list("cid", "7"), list("cid", false), false},
		{"group", []any{map[string]any{"cid": "7", "openConversationId": "other"}}, list("openConversationId", "open"), false},
		{"group", []any{map[string]any{"cid": "7", "openConversationId": "open"}}, list("openConversationId", "open"), true},
		{"group", list("name", "group"), list("openConversationId", "open"), false},
		{"user", nil, list("userRef", "ref"), false}, {"currency", "8", 7.1, false}, {"currency", "7e0", 7.1, false}, {"text", 1, "x", false},
	} {
		if got := projectedRecordValue(tc.got, tc.want, tc.kind); got != tc.ok {
			t.Fatal(tc, got)
		}
	}
	for _, pair := range [][2]string{{"**bold**\nline", "bold line"}, {"<https://example.org>", "[https://example.org](https://example.org)"}, {"![a](image)", "![a](image)"}, {"    code", "code"}, {"a <b>tag</b>", "a tag"}, {`a <span style="color:red">red</span>`, "a red"}, {"a <custom>v</custom>", "a <custom>v</custom>"}} {
		if richTextSkeleton(pair[0]) != richTextSkeleton(pair[1]) {
			t.Fatal(pair)
		}
	}
}

func TestCrossPlatformCoverageRecordProjectionRequiresWriteReceipt(t *testing.T) {
	for _, command := range []string{"+record-upsert-by-key", "+record-upsert"} {
		caller := &upsertByKeyCaller{callFn: func(i int, _, tool string, _ map[string]any) (string, error) {
			switch tool {
			case "query_records":
				return `{"records":[{"recordId":"r1","cells":{"C":"13","fldKey":"TASK-1"}}]}`, nil
			case "get_fields":
				return `{"fields":[{"fieldId":"C","type":"currency"}]}`, nil
			default:
				return "", errors.New("no receipt")
			}
		}}
		var err error
		if command == "+record-upsert-by-key" {
			_, err = runRecordFieldCLI(t, caller, command, map[string]any{"C": 12.51})
		} else {
			_, err = runRecordBatchCLI(t, caller, command, []map[string]any{{"recordId": "r1", "cells": map[string]any{"C": 12.51}}})
		}
		if err == nil {
			t.Fatal("projection recovered an unacknowledged write", command)
		}
	}
}

func TestCrossPlatformCoverageProjectedCreationPairsAmbiguousRows(t *testing.T) {
	row := func(key, value string) map[string]any {
		return map[string]any{"cells": map[string]any{"group": []any{map[string]any{key: value}}}}
	}
	actual := []map[string]any{row("cid", "1"), row("cid", "2")}
	resolver := resolvedRecordFieldTypeResolver([]map[string]any{{"fieldId": "group", "type": "group"}})
	if err := matchCreatedCells([]map[string]any{row("openConversationId", "opaque"), row("cid", "1")}, actual, resolver); err != nil || len(resolver.projected) != 1 {
		t.Fatal("unmatched exact row", err, resolver.projected)
	}
	if err := matchCreatedCells([]map[string]any{row("cid", "1"), row("cid", "1")}, actual, resolver); err == nil {
		t.Fatal("accepted duplicate lost write")
	}
}
