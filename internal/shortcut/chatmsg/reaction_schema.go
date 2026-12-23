// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package chatmsg

// ReactionIDSummary documents reaction ID fields on the message-read commands.
const ReactionIDSummary = "。上游返回的 emotionId 和 backgroundId 位于 reactions.details。"

// ReactionResultSchema describes the optional reactions field of a projected message.
const ReactionResultSchema = `{
	"type":"object",
	"description":"消息的表情回应；仅请求并存在时返回",
	"properties":{
		"counts":{"type":"array","description":"按表情汇总的数量","items":{"type":"object"}},
		"details":{"type":"array","description":"表情回应详情","items":{
			"type":"object",
			"properties":{
				"emoji":{"description":"回应表情的正文或名称"},
				"replyUsers":{"type":"array","description":"回应人展示昵称"},
				"replyUserDetails":{"type":"array","description":"带稳定 ID 的回应人","items":{"type":"object","properties":{
					"openDingTalkId":{"type":"string","description":"查询人视角的回应人 ID"},
					"name":{"type":"string","description":"档案可用时的回应人昵称"}
				}}},
				"replyUsersScope":{"type":"string","description":"人员明细的来源范围，sample 表示采样"},
				"emotionId":{"type":"string","description":"上游返回的文字表情 ID"},
				"backgroundId":{"type":"string","description":"上游返回的文字表情背景 ID"}
			}
		}}
	}
}`
