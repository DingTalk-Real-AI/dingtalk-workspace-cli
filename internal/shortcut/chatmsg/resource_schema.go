// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package chatmsg

// ResourceRefsSchema describes the two actions available on message resources.
const ResourceRefsSchema = `{"type":"array","description":"媒体、文件下载或文件夹浏览引用","items":{"type":"object","description":"资源引用","properties":{
	"type":{"type":"string","description":"资源类型 mediaId、fileId 或 dentryUuid"},
	"resourceIdType":{"type":"string","description":"与 type 相同的资源 ID 类型"},
	"resourceType":{"type":"string","description":"文件夹为 folder"},
	"download":{"type":"object","description":"仅 mediaId/fileId，使用 +messages-resource-download","additionalProperties":true},
	"browse":{"type":"object","description":"仅 dentryUuid 文件夹，不提供 download","properties":{
		"shortcut":{"type":"string","description":"+messages-resource-folder"},
		"ready":{"type":"boolean","description":"是否可浏览"},
		"arguments":{"type":"object","description":"浏览参数","properties":{"folder":{"type":"string","description":"文件夹 dentryUuid"}}}}},
	"resourceId":{"description":"稳定资源 ID"},"messageId":{"description":"资源所属消息 ID"},"openConversationId":{"description":"资源所属会话 ID"},"name":{"type":"string","description":"资源名称；仅下层返回时存在"}
},"additionalProperties":true}}`
