// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package responsecheck

import (
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/paging"
)

func TestCrossPlatformCoverageStringCursorPageUsesPositiveEvidence(t *testing.T) {
	tests := []struct {
		name      string
		wire      map[string]any
		next      string
		exhausted bool
		stop      paging.StopReason
	}{
		{"absent", nil, "", false, paging.StopMissingPagination},
		{"boolean end", map[string]any{"hasMore": false}, "", true, ""},
		{"empty cursor end", map[string]any{"data": map[string]any{"next_cursor": ""}}, "", true, ""},
		{"cursor alone", map[string]any{"result": map[string]any{"nextCursor": " resume "}}, "resume", false, ""},
		{"bad type", map[string]any{"hasMore": "true"}, "", false, paging.StopInvalidPagination},
		{"bad cursor type", map[string]any{"nextCursor": 42}, "", false, paging.StopInvalidPagination},
		{"missing cursor", map[string]any{"hasMore": true, "nextCursor": nil}, "", false, paging.StopMissingCursor},
		{"contradictory cursor", map[string]any{"hasMore": false, "cursor": "next"}, "", false, paging.StopInvalidPagination},
		{"conflicting cursor aliases", map[string]any{"nextCursor": "a", "cursor": "b"}, "", false, paging.StopInvalidPagination},
		{"conflicting nested booleans", map[string]any{"hasMore": false, "page": map[string]any{"hasMore": true}}, "", false, paging.StopInvalidPagination},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := StringCursorPage(test.wire)
			if got.NextCursor != test.next || got.Exhausted != test.exhausted || got.StopReason != test.stop {
				t.Fatalf("page = %+v", got)
			}
		})
	}
}
