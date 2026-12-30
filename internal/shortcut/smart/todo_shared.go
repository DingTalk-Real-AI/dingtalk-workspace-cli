// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package smart

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/i18n"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut/internal/collabpaging"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/paging"
)

// todoPageSize is the per-page fetch size for get_user_todos_in_current_org.
// The real backend currently returns an empty page for pageSize=50 while
// pageSize=20 works, so keep this aligned with the public +get-my-tasks default
// instead of pushing the maximum. todoMaxPages caps total pages so a runaway
// list can never loop unbounded (40 * 20 = 800 todos, well past any realistic
// backlog a single user filters/matches against).
const (
	todoPageSize = 20
	todoMaxPages = 40
)

func todoStatefulPreviewExampleDispositions() []contract.ExampleDisposition {
	index := 0
	return []contract.ExampleDisposition{{
		Index: &index, Mode: contract.ExampleDispositionModeContractOnly,
		ReasonCode: contract.ExampleDispositionReasonStatefulPreflight,
		Reason:     "dry-run must resolve the current remote todo or user identity before preview; the isolated Agent example runner has no remote fixture",
		Reviewed:   true,
	}}
}

// shortcutListAllTodoCards pages through get_user_todos_in_current_org, merging
// every page's todoCards into one slice so callers match/filter across the FULL
// list instead of silently seeing only the first page. base carries the call's
// fixed params. Only a validated hasMore=false proves completion.
func shortcutListAllTodoCards(rt *shortcut.RuntimeContext, base map[string]any) (collabpaging.Rows, error) {
	// Mutation preflight must never act on a partial match.
	rows, r := fetchTodoCards(rt, base, false)
	if r.Err != nil {
		return nil, r.Err
	}
	return rows, nil
}

func readTodoCards(rt *shortcut.RuntimeContext, base map[string]any) (collabpaging.Rows, paging.Result) {
	return fetchTodoCards(rt, base, true)
}

func fetchTodoCards(rt *shortcut.RuntimeContext, base map[string]any, allowNullEnd bool) (collabpaging.Rows, paging.Result) {
	all := collabpaging.Rows{}
	page := 0
	result := paging.FetchAll(rt.Command().Context(), func(ctx context.Context, _ string) (paging.Page, error) {
		page++
		params := make(map[string]any, len(base)+2)
		for k, v := range base {
			params[k] = v
		}
		params["pageNum"] = strconv.Itoa(page)
		params["pageSize"] = strconv.Itoa(todoPageSize)
		data, err := rt.CallMCPReadDataContext(ctx, "todo", "get_user_todos_in_current_org", params)
		if err != nil {
			return paging.Page{}, err
		}
		cards, more, err := shortcutTodoCardsStrict(data, allowNullEnd)
		if err != nil {
			return paging.Page{}, err
		}
		all = append(all, cards...)
		next := ""
		if more {
			next = strconv.Itoa(page + 1)
		}
		return paging.Page{Collected: len(cards), NextCursor: next, Exhausted: !more}, nil
	}, paging.Options{PageLimit: todoMaxPages, InitialCursor: "1"})
	if result.StopReason == paging.StopPageLimit || result.StopReason == paging.StopCursorCycle {
		result.Err = shortcutTodoResponseError("pagination_limit_reached", "待办分页达到上限或游标循环，未读取全部记录")
	} else if !result.Complete && result.Err == nil {
		result.Err = shortcutTodoResponseError("pagination_incomplete", "待办分页未耗尽")
	}
	return all, result
}

func shortcutTodoCardsStrict(data map[string]any, allowNullEnd bool) ([]map[string]any, bool, error) {
	if len(data) == 0 {
		return nil, false, shortcutTodoResponseError("empty_tool_response", "服务返回空响应")
	}
	if raw, ok := data["success"]; ok {
		success, valid := raw.(bool)
		if !valid || !success {
			return nil, false, shortcutTodoResponseError("remote_failure", "响应 success 不是明确的 true")
		}
	}
	container := data
	var failureField string
	for depth := 0; depth < 5; depth++ {
		// A failure or continuation anywhere in the wrapper chain rules out
		// treating null as an empty final page. Real arrays keep their contract.
		if success, ok := container["success"]; ok && success != true {
			allowNullEnd = false
		}
		if more, ok := container["hasMore"]; ok && more != false {
			allowNullEnd = false
		}
		if token := container["nextToken"]; token != nil && token != "" {
			allowNullEnd = false
		}
		if allowNullEnd && failureField == "" {
			failureField = todoPageFailureField(container)
		}
		if raw, ok := container["todoCards"]; ok {
			if allowNullEnd && raw == nil && container["hasMore"] == false {
				if failureField != "" {
					return nil, false, shortcutTodoResponseError("remote_failure", i18n.Tf("待办响应含失败标记 %s，无法确认列表为空", failureField))
				}
				return []map[string]any{}, false, nil
			}
			items, valid := raw.([]any)
			if !valid {
				return nil, false, shortcutTodoResponseError("malformed_collection", i18n.Tf("todoCards 不是数组，实际类型为 %s", todoJSONType(raw)))
			}
			rawMore, exists := container["hasMore"]
			hasMore, valid := rawMore.(bool)
			if !exists || !valid {
				return nil, false, shortcutTodoResponseError("malformed_has_more", "响应缺少布尔 hasMore")
			}
			cards := make([]map[string]any, 0, len(items))
			for i, item := range items {
				card, valid := item.(map[string]any)
				if !valid {
					return nil, false, shortcutTodoResponseError("malformed_item", i18n.Tf("todoCards 第 %d 项不是对象，实际类型为 %s", i, todoJSONType(item)))
				}
				if shortcutTodoTaskID(card) == "" {
					return nil, false, shortcutTodoResponseError("missing_stable_id", fmt.Sprintf("todoCards 第 %d 项缺少稳定 taskId", i))
				}
				cards = append(cards, card)
			}
			return cards, hasMore, nil
		}
		raw, ok := container["result"]
		if !ok {
			raw, ok = container["data"]
		}
		if !ok {
			return nil, false, shortcutTodoResponseError("missing_collection", i18n.T("响应缺少 todoCards 容器（missing）"))
		}
		child, valid := raw.(map[string]any)
		if !valid {
			return nil, false, shortcutTodoResponseError("malformed_wrapper", "result/data 包装层不是对象")
		}
		container = child
	}
	return nil, false, shortcutTodoResponseError("missing_collection", "响应包装过深或缺少 todoCards")
}

// The MCP helper checks only the outer envelope. A nested failure must not
// become proof of an empty page. Report only the field name, never its value.
func todoPageFailureField(layer map[string]any) string {
	// A free-form message can describe a successful query in any language.
	for _, key := range []string{
		"error", "errmsg", "errorMsg", "errorMessage", "error_message",
		"errcode", "errorCode", "err_code", "error_code", "code", "status", "fail", "failed",
	} {
		value := layer[key]
		if text, ok := value.(string); ok {
			value = strings.ToLower(strings.TrimSpace(text))
		}
		if value == nil || value == "" {
			continue
		}
		switch key {
		case "error":
			// Match the outer MCP check for empty structured errors.
			if obj, ok := value.(map[string]any); ok && len(obj) == 0 {
				continue
			}
			if list, ok := value.([]any); ok && len(list) == 0 {
				continue
			}
		case "errmsg":
			if value == "ok" || value == "success" {
				continue
			}
		case "code", "status":
			switch value {
			case 0, float64(0), "0", 200, float64(200), "200", "ok", "success", "succeed":
				continue
			}
		case "errcode", "errorCode", "err_code", "error_code":
			if value == 0 || value == float64(0) || value == "0" {
				continue
			}
		case "fail", "failed":
			if value == false || value == "false" || value == 0 || value == float64(0) || value == "0" {
				continue
			}
		}
		return key
	}
	return ""
}

// Report the JSON type without including any task data in diagnostics.
func todoJSONType(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case map[string]any:
		return "object"
	case []any:
		return "array"
	case bool:
		return "boolean"
	case float64:
		return "number"
	default:
		return fmt.Sprintf("%T", v)
	}
}

func shortcutTodoResponseError(reason, message string) error {
	return apperrors.NewAPI(message,
		apperrors.WithOperation("todo/get_user_todos_in_current_org"),
		apperrors.WithOrigin("mcp"),
		apperrors.WithFailureStage("response_validation"),
		apperrors.WithRetryable(false),
		apperrors.WithReason(reason),
	)
}

func outputTodoRead(rt *shortcut.RuntimeContext, read paging.Result, payload map[string]any) error {
	if read.Err != nil {
		return collabpaging.Failure(rt, read, payload)
	}
	helpers.AddPagingOutcome(payload, read)
	return rt.Output(payload)
}
