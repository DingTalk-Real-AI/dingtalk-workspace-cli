// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package responsecheck

import (
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/paging"
)

// StringCursorPage reads cursor signals for endpoints that use hasMore or
// an explicitly empty next cursor to mark exhaustion.
func StringCursorPage(data map[string]any) paging.Page {
	var cursor string
	var hasMore, hasMoreKnown, cursorKnown bool
	var visit func(map[string]any) bool
	visit = func(object map[string]any) bool {
		if value, present := object["hasMore"]; present && value != nil {
			more, valid := value.(bool)
			if !valid || (hasMoreKnown && hasMore != more) {
				return false
			}
			hasMore, hasMoreKnown = more, true
		}
		for _, key := range []string{"nextCursor", "next_cursor", "cursor"} {
			if value, present := object[key]; present && value != nil {
				token, valid := value.(string)
				if !valid {
					return false
				}
				token = strings.TrimSpace(token)
				if cursorKnown && cursor != token {
					return false
				}
				cursor, cursorKnown = token, true
			}
		}
		for _, key := range []string{"data", "result", "pagination", "page"} {
			if nested, ok := object[key].(map[string]any); ok {
				if !visit(nested) {
					return false
				}
			}
		}
		return true
	}
	switch {
	case !visit(data) || (hasMoreKnown && !hasMore && cursor != ""):
		return paging.Page{StopReason: paging.StopInvalidPagination}
	case cursor != "":
		return paging.Page{NextCursor: cursor}
	case hasMore:
		return paging.Page{StopReason: paging.StopMissingCursor}
	case hasMoreKnown || cursorKnown:
		return paging.Page{Exhausted: true}
	default:
		return paging.Page{StopReason: paging.StopMissingPagination}
	}
}
