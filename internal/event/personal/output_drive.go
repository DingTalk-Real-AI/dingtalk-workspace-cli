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

package personal

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const (
	driveErrInvalidData       = "invalid_data"
	driveErrMissingPayload    = "missing_payload"
	driveErrInvalidPayload    = "invalid_payload"
	driveErrMissingField      = "missing_required_field"
	driveErrInvalidFieldType  = "invalid_field_type"
	driveErrInvalidFieldValue = "invalid_field_value"
)

// DriveNode outputs list every field explicitly because schemaForStruct skips
// embedded structs.
type DriveNodeEventOutput struct {
	Type        string `json:"type" description:"事件类型，user_drive_node_* 之一"`
	EventID     string `json:"event_id" description:"平台投递事件 ID；仅用于排查，业务去重使用 biz_id"`
	Timestamp   int64  `json:"timestamp" description:"平台事件时间戳" format:"timestamp_ms"`
	SubscribeID string `json:"subscribe_id" description:"个人事件订阅 ID"`
	BizID       string `json:"biz_id" description:"单事件业务幂等键，重投保持不变，按此去重；不假定等于 event_id"`
	EventTime   int64  `json:"event_time" description:"业务事件发生时间，重投保持不变；需要排序时按此字段，不依赖到达顺序" format:"timestamp_ms"`

	SchemaVersion      int    `json:"schema_version" description:"body 协议版本，首版 1"`
	ResourceType       string `json:"resource_type" description:"资源真实场域（事件实际发生的域，可能与订阅场域不同）"`
	NodeID             string `json:"node_id" description:"节点 dentryUuid，与文档链接 token、dws/MCP nodeId 同值"`
	Name               string `json:"name,omitempty" description:"节点当前名称；缺失时省略"`
	NodeType           string `json:"node_type,omitempty" description:"节点类型：folder / file"`
	ContentType        string `json:"content_type,omitempty" description:"内容类型：alidoc/document/image/video/audio/archive/other"`
	OpenConversationID string `json:"open_conversation_id,omitempty" description:"仅群场域事件携带的群 openConversationId"`

	Change     *DriveNodeChange     `json:"change,omitempty" description:"变化层，仅 rename 事件携带"`
	Comment    *DriveNodeComment    `json:"comment,omitempty" description:"评论层，仅评论三事件携带"`
	Permission *DriveNodePermission `json:"permission,omitempty" description:"权限层，仅成员三事件与共享范围变更携带"`

	ProjectionError string `json:"projection_error,omitempty" description:"仅异常记录出现：错误类别与字段路径，如 missing_required_field:node_id；存在时不含业务字段，不作为业务事件处理"`
}

type DriveNodeChange struct {
	NewName string `json:"new_name" description:"重命名后的节点名称"`
	OldName string `json:"old_name,omitempty" description:"重命名前的名称；有可靠来源才输出"`
}

type DriveNodeComment struct {
	CommentID        string `json:"comment_id" description:"评论 ID；服务端将 commentKey/newCommentId/commentId 按优先级合并输出，与 dws/MCP 评论接口返回的 commentKey 同值"`
	Content          string `json:"content,omitempty" description:"评论内容；删除事件或缺失时省略"`
	ContentTruncated bool   `json:"content_truncated" description:"评论内容是否被截断"`
}

type DriveNodePermission struct {
	Members       []DriveNodePermissionMember `json:"members,omitempty" description:"按类型拍平的成员变动列表，成员三事件携带"`
	Mode          string                      `json:"mode,omitempty" description:"权限变动模式"`
	Outer         bool                        `json:"outer" description:"是否涉及外部协作"`
	OldShareScope *DriveNodeShareScope        `json:"old_share_scope,omitempty" description:"变更前共享范围；缺失时省略"`
	ShareScope    *DriveNodeShareScope        `json:"share_scope,omitempty" description:"变更后共享范围；共享范围变更事件必有"`
}

type DriveNodePermissionMember struct {
	UserID             string `json:"user_id,omitempty" description:"成员 userId（staffId）；缺失时省略"`
	OpenConversationID string `json:"open_conversation_id,omitempty" description:"群成员 openConversationId；缺失时省略"`
	DeptID             string `json:"dept_id,omitempty" description:"部门成员 deptId；缺失时省略"`
	Role               string `json:"role,omitempty" description:"变动后角色；缺失时省略"`
	OldRole            string `json:"old_role,omitempty" description:"变动前角色；缺失时省略"`
}

type DriveNodeShareScope struct {
	Visibility      string `json:"visibility,omitempty" description:"共享可见性"`
	PartnerIncluded bool   `json:"partner_included" description:"是否包含外部协作者"`
	NodeRole        string `json:"node_role,omitempty" description:"共享授予的节点角色"`
	CanSearch       bool   `json:"can_search" description:"是否可被搜索"`
	CanRecommend    bool   `json:"can_recommend" description:"是否可被推荐"`
	RequirePassword bool   `json:"require_password" description:"是否需要访问密码；密码本体永不输出"`
	ExpireAt        int64  `json:"expire_at,omitempty" description:"共享过期时间" format:"timestamp_ms"`
	ExpireDays      int64  `json:"expire_days,omitempty" description:"共享有效天数"`
}

// driveProjectionErrorOutput never carries raw data, payload or body.
type driveProjectionErrorOutput struct {
	Type            string `json:"type"`
	EventID         string `json:"event_id"`
	Timestamp       int64  `json:"timestamp"`
	SubscribeID     string `json:"subscribe_id"`
	BizID           string `json:"biz_id,omitempty"`
	ProjectionError string `json:"projection_error"`
}

// drivePayload mirrors the official envelope: platform routing fields stay in
// the transport layer; only business fields are projected. The first live
// pre-release payload (2026-11-23) nests resource identity under body.resource;
// the access-guide flat body keys remain accepted per field.
type drivePayload struct {
	BizID     string     `json:"bizid"`
	EventTime *int64     `json:"event_time"`
	Body      *driveBody `json:"body"`
}

type driveResourceBody struct {
	NodeID             string `json:"nodeId"`
	Name               string `json:"name"`
	NodeType           string `json:"nodeType"`
	ContentType        string `json:"contentType"`
	OpenConversationID string `json:"openConversationId"`
}

type driveBody struct {
	SchemaVersion      *int               `json:"schemaVersion"`
	ResourceType       string             `json:"resourceType"`
	Resource           *driveResourceBody `json:"resource"`
	NodeID             string             `json:"nodeId"`
	Name               string             `json:"name"`
	NodeType           string             `json:"nodeType"`
	ContentType        string             `json:"contentType"`
	OpenConversationID string             `json:"openConversationId"`
	Change             *struct {
		NewName string `json:"newName"`
		OldName string `json:"oldName"`
	} `json:"change"`
	Comment    *driveCommentBody `json:"comment"`
	Permission *struct {
		Members []struct {
			UserID             string `json:"userId"`
			OpenConversationID string `json:"openConversationId"`
			DeptID             string `json:"deptId"`
			Role               string `json:"role"`
			OldRole            string `json:"oldRole"`
		} `json:"members"`
		Mode          string               `json:"mode"`
		Outer         *bool                `json:"outer"`
		OldShareScope *driveShareScopeBody `json:"oldShareScope"`
		ShareScope    *driveShareScopeBody `json:"shareScope"`
	} `json:"permission"`
}

// driveCommentBody accepts the live event envelope field commentId and the
// access-guide/MCP interface name commentKey. id() prefers the live value so
// the decode entry layer tolerates both without changing the output contract.
type driveCommentBody struct {
	CommentID        string `json:"commentId"`
	CommentKey       string `json:"commentKey"`
	Content          string `json:"content"`
	ContentTruncated *bool  `json:"contentTruncated"`
}

func (c *driveCommentBody) id() string {
	if c == nil {
		return ""
	}
	if strings.TrimSpace(c.CommentID) != "" {
		return c.CommentID
	}
	return c.CommentKey
}

type driveShareScopeBody struct {
	Visibility      string `json:"visibility"`
	PartnerIncluded *bool  `json:"partnerIncluded"`
	NodeRole        string `json:"nodeRole"`
	CanSearch       *bool  `json:"canSearch"`
	CanRecommend    *bool  `json:"canRecommend"`
	RequirePassword *bool  `json:"requirePassword"`
	ExpireAt        *int64 `json:"expireAt"`
	ExpireDays      *int64 `json:"expireDays"`
}

// applyResource lifts the live nested body.resource identity onto the flat
// fields; nested values win, access-guide flat keys fill the gaps.
func (b *driveBody) applyResource() {
	if b == nil || b.Resource == nil {
		return
	}
	if b.Resource.NodeID != "" {
		b.NodeID = b.Resource.NodeID
	}
	if b.Resource.Name != "" {
		b.Name = b.Resource.Name
	}
	if b.Resource.NodeType != "" {
		b.NodeType = b.Resource.NodeType
	}
	if b.Resource.ContentType != "" {
		b.ContentType = b.Resource.ContentType
	}
	if b.Resource.OpenConversationID != "" {
		b.OpenConversationID = b.Resource.OpenConversationID
	}
}

func driveProjectionError(base baseEventOutput, bizID, reason string) (any, error) {
	return driveProjectionErrorOutput{
		Type:            base.Type,
		EventID:         base.EventID,
		Timestamp:       base.Timestamp,
		SubscribeID:     base.SubscribeID,
		BizID:           strings.TrimSpace(bizID),
		ProjectionError: reason,
	}, fmt.Errorf("project personal drive node event: %s", reason)
}

func projectDriveNodeEvent(base baseEventOutput, raw json.RawMessage) (any, error) {
	var payload drivePayload
	if bizID, reason := decodeDrivePayload(raw, &payload); reason != "" {
		return driveProjectionError(base, bizID, reason)
	}
	body := payload.Body
	body.applyResource()
	if reason := validateDriveNodeBody(payload.BizID, payload.EventTime, body); reason != "" {
		return driveProjectionError(base, payload.BizID, reason)
	}
	output := DriveNodeEventOutput{
		Type: base.Type, EventID: base.EventID, Timestamp: base.Timestamp, SubscribeID: base.SubscribeID,
		BizID: payload.BizID, EventTime: *payload.EventTime,
		SchemaVersion:      *body.SchemaVersion,
		ResourceType:       body.ResourceType,
		NodeID:             body.NodeID,
		Name:               body.Name,
		NodeType:           body.NodeType,
		ContentType:        body.ContentType,
		OpenConversationID: body.OpenConversationID,
	}
	switch base.Type {
	case EventDriveNodeCreate, EventDriveNodeEdit, EventDriveNodeRecycle:
		// Resource identity layer only.
	case EventDriveNodeRename:
		if body.Change == nil {
			return driveProjectionError(base, payload.BizID, driveErrMissingField+":change")
		}
		if strings.TrimSpace(body.Change.NewName) == "" {
			return driveProjectionError(base, payload.BizID, driveErrMissingField+":change.new_name")
		}
		output.Change = &DriveNodeChange{NewName: body.Change.NewName, OldName: body.Change.OldName}
	case EventDriveNodeCommentCreate, EventDriveNodeCommentModify, EventDriveNodeCommentDelete:
		if body.Comment == nil {
			return driveProjectionError(base, payload.BizID, driveErrMissingField+":comment")
		}
		commentID := body.Comment.id()
		if strings.TrimSpace(commentID) == "" {
			return driveProjectionError(base, payload.BizID, driveErrMissingField+":comment.comment_id")
		}
		comment := &DriveNodeComment{
			CommentID: commentID,
			Content:   body.Comment.Content,
		}
		if body.Comment.ContentTruncated != nil {
			comment.ContentTruncated = *body.Comment.ContentTruncated
		}
		output.Comment = comment
	case EventDriveNodeMemberAdd, EventDriveNodeMemberModify, EventDriveNodeMemberRemove:
		if body.Permission == nil {
			return driveProjectionError(base, payload.BizID, driveErrMissingField+":permission")
		}
		members, reason := driveMembersOutput(body.Permission.Members)
		if reason != "" {
			return driveProjectionError(base, payload.BizID, reason)
		}
		output.Permission = &DriveNodePermission{Members: members, Mode: body.Permission.Mode, Outer: driveBoolValue(body.Permission.Outer)}
	case EventDriveNodeShareScopeChange:
		if body.Permission == nil {
			return driveProjectionError(base, payload.BizID, driveErrMissingField+":permission")
		}
		if body.Permission.ShareScope == nil {
			return driveProjectionError(base, payload.BizID, driveErrMissingField+":permission.share_scope")
		}
		output.Permission = &DriveNodePermission{
			Mode:          body.Permission.Mode,
			Outer:         driveBoolValue(body.Permission.Outer),
			OldShareScope: driveShareScopeOutput(body.Permission.OldShareScope),
			ShareScope:    driveShareScopeOutput(body.Permission.ShareScope),
		}
	default:
		return driveProjectionError(base, "", driveErrInvalidData)
	}
	return output, nil
}

// decodeDrivePayload returns a best-effort bizid alongside a projection
// error reason; the reason never contains payload values.
func decodeDrivePayload(raw json.RawMessage, target *drivePayload) (string, string) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", driveErrMissingPayload
	}
	if err := json.Unmarshal(trimmed, target); err != nil {
		var typeErr *json.UnmarshalTypeError
		if errors.As(err, &typeErr) && typeErr.Field != "" {
			return target.BizID, driveErrInvalidFieldType + ":" + driveFieldPath(typeErr.Field)
		}
		return "", driveErrInvalidPayload
	}
	if target.Body == nil {
		return target.BizID, driveErrMissingField + ":body"
	}
	return "", ""
}

func validateDriveNodeBody(bizID string, eventTime *int64, body *driveBody) string {
	if strings.TrimSpace(bizID) == "" {
		return driveErrMissingField + ":biz_id"
	}
	if eventTime == nil {
		return driveErrMissingField + ":event_time"
	}
	if *eventTime <= 0 {
		return driveErrInvalidFieldValue + ":event_time"
	}
	if body.SchemaVersion == nil {
		return driveErrMissingField + ":schema_version"
	}
	if strings.TrimSpace(body.ResourceType) == "" {
		return driveErrMissingField + ":resource_type"
	}
	if strings.TrimSpace(body.NodeID) == "" {
		return driveErrMissingField + ":node_id"
	}
	return ""
}

func driveMembersOutput(members []struct {
	UserID             string `json:"userId"`
	OpenConversationID string `json:"openConversationId"`
	DeptID             string `json:"deptId"`
	Role               string `json:"role"`
	OldRole            string `json:"oldRole"`
}) ([]DriveNodePermissionMember, string) {
	if len(members) == 0 {
		return nil, driveErrMissingField + ":permission.members"
	}
	out := make([]DriveNodePermissionMember, 0, len(members))
	for _, member := range members {
		if strings.TrimSpace(member.UserID) == "" &&
			strings.TrimSpace(member.OpenConversationID) == "" &&
			strings.TrimSpace(member.DeptID) == "" {
			return nil, driveErrMissingField + ":permission.members.user_id"
		}
		out = append(out, DriveNodePermissionMember{
			UserID:             member.UserID,
			OpenConversationID: member.OpenConversationID,
			DeptID:             member.DeptID,
			Role:               member.Role,
			OldRole:            member.OldRole,
		})
	}
	return out, ""
}

func driveShareScopeOutput(scope *driveShareScopeBody) *DriveNodeShareScope {
	if scope == nil {
		return nil
	}
	out := &DriveNodeShareScope{
		Visibility:      scope.Visibility,
		PartnerIncluded: driveBoolValue(scope.PartnerIncluded),
		NodeRole:        scope.NodeRole,
		CanSearch:       driveBoolValue(scope.CanSearch),
		CanRecommend:    driveBoolValue(scope.CanRecommend),
		RequirePassword: driveBoolValue(scope.RequirePassword),
	}
	if scope.ExpireAt != nil && *scope.ExpireAt > 0 {
		out.ExpireAt = *scope.ExpireAt
	}
	if scope.ExpireDays != nil && *scope.ExpireDays > 0 {
		out.ExpireDays = *scope.ExpireDays
	}
	return out
}

func driveBoolValue(value *bool) bool {
	return value != nil && *value
}

// driveFieldPath maps upstream JSON paths to flatten field names.
func driveFieldPath(jsonPath string) string {
	switch jsonPath {
	case "bizid":
		return "biz_id"
	case "event_time":
		return "event_time"
	case "body":
		return "body"
	case "body.schemaVersion":
		return "schema_version"
	case "body.resourceType":
		return "resource_type"
	case "body.nodeId":
		return "node_id"
	case "body.name":
		return "name"
	case "body.nodeType":
		return "node_type"
	case "body.contentType":
		return "content_type"
	case "body.openConversationId":
		return "open_conversation_id"
	case "body.resource":
		return "resource"
	case "body.resource.nodeId":
		return "node_id"
	case "body.resource.name":
		return "name"
	case "body.resource.nodeType":
		return "node_type"
	case "body.resource.contentType":
		return "content_type"
	case "body.resource.openConversationId":
		return "open_conversation_id"
	case "body.change":
		return "change"
	case "body.change.newName":
		return "change.new_name"
	case "body.change.oldName":
		return "change.old_name"
	case "body.comment":
		return "comment"
	case "body.comment.commentId":
		return "comment.comment_id"
	case "body.comment.commentKey":
		return "comment.comment_id"
	case "body.comment.content":
		return "comment.content"
	case "body.comment.contentTruncated":
		return "comment.content_truncated"
	case "body.permission":
		return "permission"
	case "body.permission.mode":
		return "permission.mode"
	case "body.permission.outer":
		return "permission.outer"
	case "body.permission.members":
		return "permission.members"
	case "body.permission.shareScope":
		return "permission.share_scope"
	case "body.permission.oldShareScope":
		return "permission.old_share_scope"
	default:
		return "payload"
	}
}
