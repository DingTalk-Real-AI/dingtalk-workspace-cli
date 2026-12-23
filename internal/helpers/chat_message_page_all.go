package helpers

import (
	"context"
	"fmt"
	"maps"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut/chatmsg"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut/targetresolver"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/paging"
	"github.com/spf13/cobra"
)

// runChatMessageListPageAll mirrors the single-page RunE argument assembly
// (mutual exclusion, default time, direction resolution, per-page limit) and
// hands the request to the time-boundary sweep instead. The single-page path
// stays byte-identical in the command's RunE.
func runChatMessageListPageAll(cmd *cobra.Command, opts pagedCommandOptions) error {
	groupID, err := chatFlagOrAlias(cmd, "conversation-id", "group", "id", "chat")
	if err != nil {
		return apperrors.NewValidation(err.Error(), apperrors.WithReason("conflicting_aliases"))
	}
	userID, _ := cmd.Flags().GetString("user")
	openDingTalkID, _ := cmd.Flags().GetString("open-dingtalk-id")
	specified := 0
	if groupID != "" {
		specified++
	}
	if userID != "" {
		specified++
	}
	if openDingTalkID != "" {
		specified++
	}
	if specified > 1 {
		return fmt.Errorf("--conversation-id, --user and --open-dingtalk-id are mutually exclusive, specify exactly one")
	}
	if specified == 0 {
		return fmt.Errorf("--conversation-id, --user or --open-dingtalk-id is required")
	}
	if openDingTalkID != "" {
		if err := targetresolver.ValidateExplicitOpenDingTalkID("--open-dingtalk-id", openDingTalkID); err != nil {
			return err
		}
	}
	if userID != "" && isOpenDingTalkID(userID) {
		openDingTalkID = userID
		userID = ""
	}
	timeVal := mustGetFlag(cmd, "time")
	defaultForward := true
	if timeVal == "" {
		timeVal = defaultChatMessageListTime()
		defaultForward = false
	}
	forward, err := resolveMessageForward(cmd, defaultForward)
	if err != nil {
		return err
	}
	direction := "older"
	if forward {
		direction = "newer"
	}
	params := map[string]any{"time": timeVal, "forward": forward}
	if v := chatIntFlagOrFallback(cmd, "limit", "size"); v > 0 {
		params["limit"] = v
	}
	if groupID != "" {
		params["openconversation_id"] = groupID
		return readAllConversationMessages(cmd, opts, "chat", "list_conversation_message_v2", params, direction)
	}
	if userID != "" {
		params["userId"] = userID
	} else {
		params["openDingTalkId"] = openDingTalkID
	}
	return readAllConversationMessages(cmd, opts, "chat", "list_individual_chat_message", params, direction)
}

// readAllConversationMessages iterates the time-boundary message-list protocol
// (next page = boundary derived from the millisecond nextCursor) until the
// source is complete or a reviewed safety bound stops it. Mirrors the shortcut
// layer readAllDirectMessages semantics; the single-page path stays in RunE.
func readAllConversationMessages(cmd *cobra.Command, opts pagedCommandOptions, serverID, toolName string, params map[string]any, direction string) error {
	if deps.Caller.DryRun() {
		return deps.Out.PrintJSON(map[string]any{
			"dry_run": true,
			"request": map[string]any{"server": serverID, "name": toolName, "args": params},
			"paging": map[string]any{
				"pageAll":   true,
				"pageLimit": opts.pageLimit,
				"maxItems":  opts.maxItems,
				"pageDelay": opts.delayMS,
			},
		})
	}
	seen := map[string]bool{}
	allItems := make([]map[string]any, 0)
	var nextPage map[string]any
	initial, _ := params["time"].(string)
	invalidShape, sourceHasMore := false, false
	read := paging.FetchAll(cmd.Context(), func(ctx context.Context, boundary string) (paging.Page, error) {
		args := cloneStringAnyMap(params)
		if boundary != "" {
			args["time"] = boundary
		}
		if opts.maxItems > 0 {
			remaining := opts.maxItems - len(allItems)
			if limit, ok := args["limit"].(int); !ok || limit > remaining {
				args["limit"] = remaining
			}
		}
		raw, err := CallMCPToolDataOnServer(ctx, serverID, toolName, args)
		if err != nil {
			return paging.Page{}, err
		}
		data, _ := raw.(map[string]any)
		if data == nil {
			invalidShape = true
			return paging.Page{}, apperrors.NewAPI("下层返回非对象响应")
		}
		items := chatmsg.ListMessageItems(data)
		page := paging.Page{RawCount: len(items)}
		for _, item := range items {
			id := chatmsg.StableMessageID(item)
			if id != "" && seen[id] {
				continue
			}
			seen[id] = true
			allItems = append(allItems, item)
			page.Collected++
		}
		info := map[string]any{}
		chatmsg.ApplyMessagePagination(info, data, items, direction)
		sourceHasMore = info["hasMore"] == true
		if info["paginationKnown"] != true {
			page.StopReason = paging.StopMissingPagination
		} else if info["hasMore"] != true {
			page.Exhausted = true
		} else {
			nextPage, _ = info["nextPage"].(map[string]any)
			page.NextCursor, _ = nextPage["time"].(string)
		}
		return page, nil
	}, paging.Options{InitialCursor: initial, PageLimit: opts.pageLimit, MaxItems: opts.maxItems, InterPageDelay: time.Duration(opts.delayMS) * time.Millisecond})
	failure := PagingError(read, serverID+"/"+toolName)
	if read.Pages == 0 && !invalidShape {
		return failure
	}
	allItems = allItems[:read.Items]
	ledger := decryptProjectedChatMessagesByPolicy(cmd, allItems)
	messages := make([]map[string]any, 0, len(allItems))
	for _, item := range allItems {
		messages = append(messages, projectChatMessageItem(item, nil))
	}
	payload := chatmsg.NewMessageListPayload(messages)
	maps.Copy(payload, ledger)
	AddPagingOutcome(payload, read)
	payload["pagesFetched"] = read.Pages
	payload["paginationKnown"] = true
	payload["hasMore"] = sourceHasMore
	payload["truncatedByPageLimit"] = read.StopReason == paging.StopPageLimit
	payload["truncatedByResultLimit"] = read.StopReason == paging.StopMaxItems
	chatmsg.ApplyTruncation(payload)
	if read.HasMore && nextPage != nil {
		payload["nextPage"] = nextPage
	}
	stage := "read"
	switch read.StopReason {
	case paging.StopComplete:
		payload["stopReason"] = "source_complete"
	case paging.StopMaxItems:
		payload["stopReason"] = "result_limit"
	case paging.StopFetchError, paging.StopCanceled:
		payload["stopReason"] = "read_failure"
		if read.Attempts == read.Pages {
			stage = "delay"
		}
	case paging.StopMissingPagination, paging.StopCursorCycle, paging.StopEmptyPages:
		stage = "pagination"
		payload["paginationKnown"] = false
		payload["stopReason"] = "pagination_error"
		failure = apperrors.NewAPI("会话消息没有可靠的 hasMore 或未前进的时间游标", apperrors.WithReason("messages_list_incomplete"))
	}
	if failure != nil {
		payload["failedCount"] = 1
		payload["failures"] = []map[string]any{{"page": read.FailurePage(), "stage": stage, "error": failure.Error()}}
		payload["partial"] = len(messages) > 0
	}
	return writeChatRead(cmd, payload, read, failure)
}

func writeChatRead(cmd *cobra.Command, payload map[string]any, read paging.Result, failure error) error {
	if failure == nil {
		return writeCommandPayload(cmd, payload)
	}
	if read.Pages > 0 {
		failure = NewIncompleteResultError("聊天分页中断，已保留已读数据", failure, read.HasMore,
			apperrors.WithFailureStage("pagination"), apperrors.WithDetails(map[string]any{"partialResult": payload}))
	}
	return ReturnIncompleteResult(cmd, output.Success(payload), PagedFailureForCommand(cmd, failure, payload), failure, func() error { return writeCommandPayload(cmd, payload) })
}
