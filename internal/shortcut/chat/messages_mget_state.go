// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
package chat

import (
	"cmp"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut/chatmsg"
)

const mgetPinPageSize = 100

type mgetStatePage struct {
	matches  map[string]bool
	complete bool
	scope    map[string]any
}

func enrichMgetMessageState(rt *shortcut.RuntimeContext, raw, projected []map[string]any) map[string]any {
	pins := map[string]mgetStatePage{}
	pinScopes := []map[string]any{}
	complete := true
	for _, message := range raw {
		cid := mgetID(chatmsg.ConversationID(message))
		if _, queried := pins[cid]; queried {
			continue
		}
		page := mgetStatePage{scope: map[string]any{"status": "conversation_missing", "complete": false}}
		if cid != "" {
			page = queryMgetStatePage(rt, "list_pin_messages",
				map[string]any{"openConversationId": cid, "cid": cid, "count": mgetPinPageSize},
				mgetPinPageSize, "messages", "pinMessages", "pinnedMessages", "items", "list", "result", "data")
			page.scope["conversationId"] = cid
		}
		pins[cid] = page
		pinScopes = append(pinScopes, page.scope)
		complete = complete && page.complete
	}

	favorites := mgetStatePage{complete: true, scope: map[string]any{"status": "no_messages", "complete": true}}
	if len(raw) > 0 {
		favorites = queryMgetStatePage(rt, "list_message_favorites", flagListRequestParams(0, flagListMaxPageSize),
			flagListMaxPageSize, "items", "favorites", "messageFavorites", "list", "result", "data")
	}
	for _, message := range projected {
		id := mgetID(message["messageId"])
		cid := mgetID(message["conversationId"])
		pins[cid].apply(message, id, "pinned")
		favorites.apply(message, id, "favorited")
	}
	return map[string]any{"pinQueries": pinScopes, "favoriteQuery": favorites.scope, "complete": complete && favorites.complete}
}

func queryMgetStatePage(rt *shortcut.RuntimeContext, tool string, args map[string]any, pageSize int, keys ...string) mgetStatePage {
	page := mgetStatePage{matches: map[string]bool{}, scope: map[string]any{
		"pageSize": pageSize, "pagesFetched": 0, "complete": false,
	}}
	data, err := rt.CallMCPData("im", tool, args)
	if err != nil {
		page.scope["status"] = "lookup_failed"
		return page
	}
	page.scope["pagesFetched"] = 1
	items, known := messageCollection(data, keys...)
	if !known {
		page.scope["status"] = "response_shape_unknown"
		return page
	}
	// Only the open message identity is comparable to messages-mget's requested IDs.
	allIdentified := true
	for _, item := range items {
		canonicalID, _ := item["openMessageId"].(string)
		legacyID, _ := item["openMsgId"].(string)
		id := cmp.Or(strings.TrimSpace(canonicalID), strings.TrimSpace(legacyID))
		if id == "" {
			allIdentified = false
			continue
		}
		page.matches[id] = true
	}
	pagination := chatmsg.Pagination(data)
	hasMore, paginationKnown := pagination["hasMore"].(bool)
	page.scope["paginationKnown"] = paginationKnown
	if paginationKnown {
		page.scope["hasMore"] = hasMore
	}
	if cursor := pagination["nextCursor"]; cursor != nil {
		page.scope["nextCursor"] = cursor
	}
	page.scope["returnedCount"] = len(items)
	page.complete = allIdentified && paginationKnown && !hasMore && pagination["nextCursor"] == nil
	page.scope["complete"] = page.complete
	page.scope["status"] = "partial"
	if page.complete {
		page.scope["status"] = "complete"
	}
	return page
}

func (page mgetStatePage) apply(message map[string]any, id, key string) {
	if page.matches[id] {
		message[key] = true
	} else if id != "" && page.complete {
		message[key] = false
	}
}
