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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const (
	EventAITableRecordCreated         = "user_aitable_record_created"
	EventAITableRecordUpdated         = "user_aitable_record_updated"
	EventAITableRecordDeleted         = "user_aitable_record_deleted"
	EventAITableFieldCreated          = "user_aitable_field_created"
	EventAITableFieldUpdated          = "user_aitable_field_updated"
	EventAITableFieldDeleted          = "user_aitable_field_deleted"
	EventAITableViewCreated           = "user_aitable_view_created"
	EventAITableViewUpdated           = "user_aitable_view_updated"
	EventAITableViewDeleted           = "user_aitable_view_deleted"
	EventAITableTableCreated          = "user_aitable_table_created"
	EventAITableTableUpdated          = "user_aitable_table_updated"
	EventAITableTableDeleted          = "user_aitable_table_deleted"
	EventAITableDashboardCreated      = "user_aitable_dashboard_created"
	EventAITableDashboardUpdated      = "user_aitable_dashboard_updated"
	EventAITableDashboardDeleted      = "user_aitable_dashboard_deleted"
	EventMinutesTaskCreated           = "user_minutes_task_created"
	EventMinutesSummaryGenerated      = "user_minutes_summary_generated"
	EventMention                      = "user_im_message_receive_at"
	EventSingleChat                   = "user_im_message_receive_o2o"
	EventInChat                       = "user_im_message_receive_group"
	EventFromUser                     = "user_im_message_receive_user"
	EventAllSingleChat                = "user_im_message_receive_o2o_all"
	EventAllGroupChat                 = "user_im_message_receive_group_all"
	EventReadO2O                      = "user_im_message_read_o2o"
	EventReadGroup                    = "user_im_message_read_group"
	EventRecallO2O                    = "user_im_message_recall_o2o"
	EventRecallGroup                  = "user_im_message_recall_group"
	EventReactionO2O                  = "user_im_message_reaction_o2o"
	EventReactionGroup                = "user_im_message_reaction_group"
	EventGroupUpdated                 = "user_im_group_updated"
	EventGroupMemberAdded             = "user_im_group_member_added"
	EventGroupMemberExited            = "user_im_group_member_exited"
	EventGroupDisbanded               = "user_im_group_disbanded"
	EventOAApprovalTaskCreated        = "user_oa_approval_task_created"
	EventOAApprovalTaskFinished       = "user_oa_approval_task_finished"
	EventOAApprovalTaskRedirected     = "user_oa_approval_task_redirected"
	EventOAApprovalInstanceStarted    = "user_oa_approval_instance_started"
	EventOAApprovalInstanceCC         = "user_oa_approval_instance_cc"
	EventOAApprovalInstanceTerminated = "user_oa_approval_instance_terminated"
	EventOAApprovalInstanceFinished   = "user_oa_approval_instance_finished"
	EventYidaApprovalTaskCreated      = "user_yida_approval_task_created"
	EventYidaApprovalTaskFinished     = "user_yida_approval_task_finished"
	EventYidaApprovalTaskRedirected   = "user_yida_approval_task_redirected"
	EventYidaApprovalInstanceStarted  = "user_yida_approval_instance_started"
	EventYidaApprovalInstanceCC       = "user_yida_approval_instance_cc"
	EventYidaApprovalInstanceFinished = "user_yida_approval_instance_finished"
	EventYidaFormRecordCreated        = "user_yida_form_record_created"
	EventYidaFormRecordEdited         = "user_yida_form_record_edited"
	EventYidaFormRecordDeleted        = "user_yida_form_record_deleted"
	EventYidaFormRecordCommented      = "user_yida_form_record_commented"
	EventVoIPCallReceiveInvite        = "user_voip_call_receive_invite"
	EventTodoTaskCreated              = "user_todo_task_create"
	EventTodoTaskUpdated              = "user_todo_task_update"
	EventTodoTaskDeleted              = "user_todo_task_delete"
	EventCardAction                   = "user_card_action_triggered"
	EventFriendRequestReceived        = "user_contact_friend_request_received"
	EventFriendAdded                  = "user_contact_friend_added"
	EventContactEmpModify             = "user_contact_emp_modify"
	EventMailMessageCreated           = "user_mail_message_created"
	EventCalendarEventChanged         = "user_calendar_event_changed"
	EventMeetingStarted               = "user_meeting_started"
	EventMeetingMemberJoined          = "user_meeting_member_joined"
	EventMeetingEnded                 = "user_meeting_ended"
	EventMeetingInvited               = "user_meeting_invited"
	EventDriveNodeCreate              = "user_drive_node_create"
	EventDriveNodeEdit                = "user_drive_node_edit"
	EventDriveNodeRecycle             = "user_drive_node_recycle"
	EventDriveNodeRename              = "user_drive_node_rename"
	EventDriveNodeCommentCreate       = "user_drive_node_comment_create"
	EventDriveNodeCommentModify       = "user_drive_node_comment_modify"
	EventDriveNodeCommentDelete       = "user_drive_node_comment_delete"
	EventDriveNodeMemberAdd           = "user_drive_node_member_add"
	EventDriveNodeMemberModify        = "user_drive_node_member_modify"
	EventDriveNodeMemberRemove        = "user_drive_node_member_remove"
	EventDriveNodeShareScopeChange    = "user_drive_node_share_scope_change"
	EventXiaodingTaskAvailable        = "internal_xiaoding_task_available_v1"
)

const (
	StatusEnabled = "enabled"
	StatusPending = "pending"
	StatusRemote  = "remote"
)

type Definition struct {
	EventKey             string                `json:"event_key"`
	DisplayName          string                `json:"display_name"`
	Description          string                `json:"description"`
	Category             string                `json:"category"`
	RuleType             string                `json:"rule_type"`
	Status               string                `json:"status"`
	EventSource          string                `json:"event_source,omitempty"`
	ProducerUnifiedAppID string                `json:"producer_unified_app_id,omitempty"`
	Scope                string                `json:"scope,omitempty"`
	RequiredParams       []string              `json:"required_params"`
	Constraints          *ParameterConstraints `json:"constraints,omitempty"`
	Auth                 map[string]any        `json:"auth,omitempty"`
	Public               bool                  `json:"-"`
}

type ParameterConstraints struct {
	RequireOneOf      [][]string `json:"require_one_of,omitempty"`
	MutuallyExclusive [][]string `json:"mutually_exclusive,omitempty"`
}

type SchemaDocument struct {
	EventKey       string                `json:"event_key"`
	DisplayName    string                `json:"display_name"`
	Description    string                `json:"description"`
	Category       string                `json:"category"`
	RuleType       string                `json:"rule_type"`
	RequiredParams []string              `json:"required_params"`
	Constraints    *ParameterConstraints `json:"constraints,omitempty"`
	JQRootPath     string                `json:"jq_root_path"`
	Schema         map[string]any        `json:"schema"`
}

type RuleOptions struct {
	Email          string
	EmailUID       string
	RuleType       string
	UserID         string
	OpenDingTalkID string
	GroupID        string
	RoleTypes      []string
	CalendarIDs    []string
	ChangeTypes    []string
	ResourceType   string
	ResourceID     string
}

type SchemaPendingError struct {
	EventKey string
}

func (e *SchemaPendingError) Error() string {
	return fmt.Sprintf("%s schema is pending; try user_im_message_receive_at or user_im_message_receive_o2o first", e.EventKey)
}

const EventLocal = "user_local_event"

var definitions = []Definition{
	{
		EventKey:       EventMention,
		DisplayName:    "@我的消息",
		Description:    "当前用户被 @ 的消息",
		Category:       "im",
		RuleType:       "at",
		Status:         StatusEnabled,
		RequiredParams: nil,
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventSingleChat,
		DisplayName:    "指定单聊消息",
		Description:    "当前用户与指定用户的单聊消息",
		Category:       "im",
		RuleType:       "singleChat",
		Status:         StatusEnabled,
		RequiredParams: nil,
		Constraints:    targetUIDConstraints(),
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventInChat,
		DisplayName:    "指定群消息",
		Description:    "当前用户所在指定会话的消息",
		Category:       "im",
		RuleType:       "group",
		Status:         StatusEnabled,
		RequiredParams: []string{"group"},
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventFromUser,
		DisplayName:    "指定发送人消息",
		Description:    "当前用户收到的指定用户发送的消息",
		Category:       "im",
		RuleType:       "sender",
		Status:         StatusEnabled,
		RequiredParams: nil,
		Constraints:    targetUIDConstraints(),
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventAllSingleChat,
		DisplayName:    "全部单聊消息",
		Description:    "当前用户收到的所有单聊消息",
		Category:       "im",
		RuleType:       "all",
		Status:         StatusEnabled,
		RequiredParams: nil,
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventAllGroupChat,
		DisplayName:    "全部群消息",
		Description:    "当前用户收到的所有群聊消息",
		Category:       "im",
		RuleType:       "all",
		Status:         StatusEnabled,
		RequiredParams: nil,
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventReadO2O,
		DisplayName:    "指定单聊消息已读",
		Description:    "当前用户在指定单聊中发送的消息被对方已读",
		Category:       "im",
		RuleType:       "singleChat",
		Status:         StatusEnabled,
		RequiredParams: nil,
		Constraints:    targetUIDConstraints(),
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventReadGroup,
		DisplayName:    "指定群消息已读",
		Description:    "当前用户在指定群聊中发送的消息被已读",
		Category:       "im",
		RuleType:       "group",
		Status:         StatusEnabled,
		RequiredParams: []string{"group"},
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventRecallO2O,
		DisplayName:    "指定单聊消息撤回",
		Description:    "指定单聊中的消息被撤回",
		Category:       "im",
		RuleType:       "singleChat",
		Status:         StatusEnabled,
		RequiredParams: nil,
		Constraints:    targetUIDConstraints(),
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventRecallGroup,
		DisplayName:    "指定群消息撤回",
		Description:    "指定群聊中的消息被撤回",
		Category:       "im",
		RuleType:       "group",
		Status:         StatusEnabled,
		RequiredParams: []string{"group"},
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventReactionO2O,
		DisplayName:    "指定单聊消息表情回应",
		Description:    "指定单聊中的消息收到表情回应（贴表情）",
		Category:       "im",
		RuleType:       "singleChat",
		Status:         StatusEnabled,
		RequiredParams: nil,
		Constraints:    targetUIDConstraints(),
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventReactionGroup,
		DisplayName:    "指定群消息表情回应",
		Description:    "指定群聊中的消息收到表情回应（贴表情）",
		Category:       "im",
		RuleType:       "group",
		Status:         StatusEnabled,
		RequiredParams: []string{"group"},
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventGroupUpdated,
		DisplayName:    "群标题变更",
		Description:    "指定群聊的标题发生变更",
		Category:       "im",
		RuleType:       "group",
		Status:         StatusEnabled,
		RequiredParams: []string{"group"},
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventGroupMemberAdded,
		DisplayName:    "群成员加入",
		Description:    "指定群聊有成员加入",
		Category:       "im",
		RuleType:       "group",
		Status:         StatusEnabled,
		RequiredParams: []string{"group"},
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventGroupMemberExited,
		DisplayName:    "群成员退出",
		Description:    "指定群聊有成员退出",
		Category:       "im",
		RuleType:       "group",
		Status:         StatusEnabled,
		RequiredParams: []string{"group"},
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventGroupDisbanded,
		DisplayName:    "群解散",
		Description:    "指定群聊被解散",
		Category:       "im",
		RuleType:       "group",
		Status:         StatusEnabled,
		RequiredParams: []string{"group"},
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventOAApprovalTaskCreated,
		DisplayName:    "审批任务创建",
		Description:    "审批任务创建，发送给审批人",
		Category:       "oa",
		RuleType:       "all",
		Status:         StatusEnabled,
		RequiredParams: nil,
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventOAApprovalTaskFinished,
		DisplayName:    "审批任务完成",
		Description:    "审批任务已完成",
		Category:       "oa",
		RuleType:       "all",
		Status:         StatusEnabled,
		RequiredParams: nil,
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventOAApprovalTaskRedirected,
		DisplayName:    "审批人任务转交",
		Description:    "审批任务已转交",
		Category:       "oa",
		RuleType:       "all",
		Status:         StatusEnabled,
		RequiredParams: nil,
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventOAApprovalInstanceStarted,
		DisplayName:    "发起审批单",
		Description:    "审批实例已发起",
		Category:       "oa",
		RuleType:       "all",
		Status:         StatusEnabled,
		RequiredParams: nil,
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventOAApprovalInstanceCC,
		DisplayName:    "审批单抄送",
		Description:    "审批实例到达抄送节点，发送给被抄送人",
		Category:       "oa",
		RuleType:       "all",
		Status:         StatusEnabled,
		RequiredParams: nil,
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventOAApprovalInstanceTerminated,
		DisplayName:    "审批单终止",
		Description:    "审批实例已终止",
		Category:       "oa",
		RuleType:       "all",
		Status:         StatusEnabled,
		RequiredParams: nil,
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventOAApprovalInstanceFinished,
		DisplayName:    "审批单完成",
		Description:    "审批实例完成，发送给审批单发起人",
		Category:       "oa",
		RuleType:       "all",
		Status:         StatusEnabled,
		RequiredParams: nil,
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	yidaEventDefinition(EventYidaApprovalTaskCreated, "宜搭审批任务创建", "审批任务创建，发送给当前处理人"),
	yidaEventDefinition(EventYidaApprovalTaskFinished, "宜搭审批任务完成", "审批任务完成，发送给已完成任务的原处理人"),
	yidaEventDefinition(EventYidaApprovalTaskRedirected, "宜搭审批任务转交", "审批任务转交，发送给原任务处理人"),
	yidaEventDefinition(EventYidaApprovalInstanceStarted, "宜搭审批单发起", "审批单发起，发送给发起人"),
	yidaEventDefinition(EventYidaApprovalInstanceCC, "宜搭审批单抄送", "审批单抄送，发送给实际抄送人"),
	yidaEventDefinition(EventYidaApprovalInstanceFinished, "宜搭审批单完成", "审批单完成，发送给发起人"),
	yidaEventDefinition(EventYidaFormRecordCreated, "宜搭表单记录创建", "表单记录创建，发送给有查看权限的操作者"),
	yidaEventDefinition(EventYidaFormRecordEdited, "宜搭表单记录编辑", "表单记录编辑，发送给有查看权限的操作者"),
	yidaEventDefinition(EventYidaFormRecordDeleted, "宜搭表单记录删除", "表单记录删除，发送给有权限访问该记录的操作者"),
	yidaEventDefinition(EventYidaFormRecordCommented, "宜搭表单记录评论", "表单记录收到评论，发送给有查看权限的评论人"),
	{
		EventKey:       EventVoIPCallReceiveInvite,
		DisplayName:    "语音通话接收邀请",
		Description:    "被叫用户收到语音通话邀请，通话已切换为会议模式",
		Category:       "voip",
		RuleType:       "all",
		Status:         StatusEnabled,
		RequiredParams: nil,
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventTodoTaskCreated,
		DisplayName:    "待办创建",
		Description:    "当前用户作为创建者、执行者或参与者的待办被创建",
		Category:       "todo",
		RuleType:       "all",
		Status:         StatusEnabled,
		RequiredParams: nil,
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventTodoTaskUpdated,
		DisplayName:    "待办更新",
		Description:    "当前用户作为创建者、执行者或参与者的待办被更新",
		Category:       "todo",
		RuleType:       "all",
		Status:         StatusEnabled,
		RequiredParams: nil,
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventTodoTaskDeleted,
		DisplayName:    "待办删除",
		Description:    "当前用户作为创建者、执行者或参与者的待办被删除",
		Category:       "todo",
		RuleType:       "all",
		Status:         StatusEnabled,
		RequiredParams: nil,
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventCardAction,
		DisplayName:    "互动卡片回调",
		Description:    "当前用户提交或操作互动卡片后收到的回调；结构化上下文位于 payload.body.actionData.context",
		Category:       "card",
		RuleType:       "all",
		Status:         StatusEnabled,
		RequiredParams: nil,
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventFriendRequestReceived,
		DisplayName:    "收到好友申请",
		Description:    "当前用户收到好友申请",
		Category:       "contact",
		RuleType:       "all",
		Status:         StatusEnabled,
		RequiredParams: nil,
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventFriendAdded,
		DisplayName:    "好友添加成功",
		Description:    "当前用户与目标用户建立好友关系",
		Category:       "contact",
		RuleType:       "all",
		Status:         StatusEnabled,
		RequiredParams: nil,
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventContactEmpModify,
		DisplayName:    "通讯录员工职位/部门变更",
		Description:    "当前用户可见的组织成员职位或部门变更；一条事件只含一个可见字段（title 或 dept），部门前后链已过滤不可见部门，不可见字段不推送；需平台完成事件登记，CLI 目录可见不代表当前环境已开通",
		Category:       "contact",
		RuleType:       "all",
		Status:         StatusEnabled,
		RequiredParams: nil,
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:    EventMinutesTaskCreated,
		DisplayName: "创建听记",
		Description: "听记对象、必要关联和默认权限初始化成功后通知符合订阅和读取权限条件的接收人；不含复用已有听记",
		Category:    "minutes",
		RuleType:    "all",
		Status:      StatusEnabled,
		Auth:        map[string]any{"identity": "user"},
		Public:      true,
	},
	{
		EventKey:    EventMinutesSummaryGenerated,
		DisplayName: "纪要生成",
		Description: "默认纪要首次生成成功、保存完成且可读取后通知符合订阅和读取权限条件的接收人；失败后首次成功计入，成功后重新生成、切换模板和人工修改不通知",
		Category:    "minutes",
		RuleType:    "all",
		Status:      StatusEnabled,
		Auth:        map[string]any{"identity": "user"},
		Public:      true,
	},
	{
		EventKey:    EventMailMessageCreated,
		DisplayName: "新邮件到达",
		Description: "按精确收信地址或邮箱账号唯一标识去监听新邮件事件",
		Category:    "mail",
		RuleType:    "all",
		Status:      StatusEnabled,
		Constraints: &ParameterConstraints{
			RequireOneOf:      [][]string{{"email", "email-uid"}},
			MutuallyExclusive: [][]string{{"email", "email-uid"}},
		},
		Auth:   map[string]any{"identity": "user"},
		Public: true,
	},
	{
		EventKey:    EventCalendarEventChanged,
		DisplayName: "日程变化",
		Description: "当前用户的主日历日程变化：创建及新增参与 eventCreated、修改 eventUpdated、取消 eventCancelled；需平台完成事件登记与日历路由配置，CLI 目录可见不代表当前环境已开通",
		Category:    "calendar",
		RuleType:    "all",
		Status:      StatusEnabled,
		Auth:        map[string]any{"identity": "user"},
		Public:      true,
	},
	{
		EventKey:    EventMeetingStarted,
		DisplayName: "会议开始",
		Description: "当前用户所在的会议开始",
		Category:    "meeting",
		RuleType:    "all",
		Status:      StatusEnabled,
		Auth:        map[string]any{"identity": "user"},
		Public:      true,
	},
	{
		EventKey:    EventMeetingMemberJoined,
		DisplayName: "参会人入会",
		Description: "当前用户所在的会议有成员加入（含本人），重新入会也会通知；仅限会议所属组织成员",
		Category:    "meeting",
		RuleType:    "all",
		Status:      StatusEnabled,
		Auth:        map[string]any{"identity": "user"},
		Public:      true,
	},
	{
		EventKey:    EventMeetingEnded,
		DisplayName: "会议结束",
		Description: "当前用户所在的会议结束",
		Category:    "meeting",
		RuleType:    "all",
		Status:      StatusEnabled,
		Auth:        map[string]any{"identity": "user"},
		Public:      true,
	},
	{
		EventKey:    EventMeetingInvited,
		DisplayName: "会议邀请",
		Description: "当前用户被邀请加入会议；含外部组织成员与 AI 数字员工，不含仅日程邀请，也不含语音通话邀请",
		Category:    "meeting",
		RuleType:    "all",
		Status:      StatusEnabled,
		Auth:        map[string]any{"identity": "user"},
		Public:      true,
	},
	{
		EventKey:       EventDriveNodeCreate,
		DisplayName:    "文档节点创建",
		Description:    "订阅场域内新建文档节点（文件/文件夹）后通知；订阅需目标资源 manager 及以上权限",
		Category:       "drive",
		RuleType:       "resource",
		Status:         StatusEnabled,
		RequiredParams: []string{"resource-type"},
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventDriveNodeEdit,
		DisplayName:    "文档节点编辑",
		Description:    "订阅场域内文档节点内容发生变化后通知；订阅需目标资源 manager 及以上权限",
		Category:       "drive",
		RuleType:       "resource",
		Status:         StatusEnabled,
		RequiredParams: []string{"resource-type"},
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventDriveNodeRecycle,
		DisplayName:    "文档节点移入回收站",
		Description:    "订阅场域内文档节点被移入回收站后通知；订阅需目标资源 manager 及以上权限",
		Category:       "drive",
		RuleType:       "resource",
		Status:         StatusEnabled,
		RequiredParams: []string{"resource-type"},
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventDriveNodeRename,
		DisplayName:    "文档节点重命名",
		Description:    "订阅场域内文档节点被重命名后通知，载荷含新旧名称；订阅需目标资源 manager 及以上权限",
		Category:       "drive",
		RuleType:       "resource",
		Status:         StatusEnabled,
		RequiredParams: []string{"resource-type"},
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventDriveNodeCommentCreate,
		DisplayName:    "文档评论创建",
		Description:    "订阅场域内文档节点新增评论后通知，载荷含评论 ID 与内容；订阅需目标资源 manager 及以上权限",
		Category:       "drive",
		RuleType:       "resource",
		Status:         StatusEnabled,
		RequiredParams: []string{"resource-type"},
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventDriveNodeCommentModify,
		DisplayName:    "文档评论修改",
		Description:    "订阅场域内文档节点评论被修改后通知，载荷含评论 ID 与内容；订阅需目标资源 manager 及以上权限",
		Category:       "drive",
		RuleType:       "resource",
		Status:         StatusEnabled,
		RequiredParams: []string{"resource-type"},
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventDriveNodeCommentDelete,
		DisplayName:    "文档评论删除",
		Description:    "订阅场域内文档节点评论被删除后通知，载荷含评论 ID；订阅需目标资源 manager 及以上权限",
		Category:       "drive",
		RuleType:       "resource",
		Status:         StatusEnabled,
		RequiredParams: []string{"resource-type"},
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventDriveNodeMemberAdd,
		DisplayName:    "文档成员新增",
		Description:    "订阅资源被添加成员后通知，载荷含成员与角色；订阅需目标资源 manager 及以上权限",
		Category:       "drive",
		RuleType:       "resource",
		Status:         StatusEnabled,
		RequiredParams: []string{"resource-type"},
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventDriveNodeMemberModify,
		DisplayName:    "文档成员变更",
		Description:    "订阅资源的成员角色发生变化后通知，载荷含成员与新旧角色；订阅需目标资源 manager 及以上权限",
		Category:       "drive",
		RuleType:       "resource",
		Status:         StatusEnabled,
		RequiredParams: []string{"resource-type"},
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventDriveNodeMemberRemove,
		DisplayName:    "文档成员移除",
		Description:    "订阅资源的成员被移除后通知，载荷含成员与原角色；订阅需目标资源 manager 及以上权限",
		Category:       "drive",
		RuleType:       "resource",
		Status:         StatusEnabled,
		RequiredParams: []string{"resource-type"},
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey:       EventDriveNodeShareScopeChange,
		DisplayName:    "文档共享范围变更",
		Description:    "订阅资源的共享范围（可见性/分享链接等）发生变化后通知，载荷含新旧共享范围；订阅需目标资源 manager 及以上权限",
		Category:       "drive",
		RuleType:       "resource",
		Status:         StatusEnabled,
		RequiredParams: []string{"resource-type"},
		Auth:           map[string]any{"identity": "user"},
		Public:         true,
	},
	{
		EventKey: EventAITableRecordCreated, DisplayName: "AI 表格记录创建",
		Description: "接收 AI 表格记录创建或恢复通知，包含记录标识及可用的变更后值。",
		Category:    "aitable", RuleType: "all", Status: StatusEnabled,
		Auth: map[string]any{"identity": "user"}, Public: true,
	},
	{
		EventKey: EventAITableRecordUpdated, DisplayName: "AI 表格记录修改",
		Description: "接收 AI 表格记录修改通知，包含记录标识及可用的变更后值。",
		Category:    "aitable", RuleType: "all", Status: StatusEnabled,
		Auth: map[string]any{"identity": "user"}, Public: true,
	},
	{
		EventKey: EventAITableRecordDeleted, DisplayName: "AI 表格记录删除",
		Description: "接收 AI 表格记录删除通知，包含记录标识，不包含已删除内容。",
		Category:    "aitable", RuleType: "all", Status: StatusEnabled,
		Auth: map[string]any{"identity": "user"}, Public: true,
	},
	{
		EventKey: EventAITableFieldCreated, DisplayName: "AI 表格字段创建",
		Description: "接收 AI 表格字段创建或恢复通知，包含字段标识及可用的变更后信息。",
		Category:    "aitable", RuleType: "all", Status: StatusEnabled,
		Auth: map[string]any{"identity": "user"}, Public: true,
	},
	{
		EventKey: EventAITableFieldUpdated, DisplayName: "AI 表格字段修改",
		Description: "接收 AI 表格字段修改通知，包含字段标识及可用的变更后信息。",
		Category:    "aitable", RuleType: "all", Status: StatusEnabled,
		Auth: map[string]any{"identity": "user"}, Public: true,
	},
	{
		EventKey: EventAITableFieldDeleted, DisplayName: "AI 表格字段删除",
		Description: "接收 AI 表格字段删除通知，包含字段标识，不包含已删除内容。",
		Category:    "aitable", RuleType: "all", Status: StatusEnabled,
		Auth: map[string]any{"identity": "user"}, Public: true,
	},
	{
		EventKey: EventAITableViewCreated, DisplayName: "AI 表格视图创建",
		Description: "接收 AI 表格视图创建或恢复通知，包含视图标识及可用的变更后信息。",
		Category:    "aitable", RuleType: "all", Status: StatusEnabled,
		Auth: map[string]any{"identity": "user"}, Public: true,
	},
	{
		EventKey: EventAITableViewUpdated, DisplayName: "AI 表格视图修改",
		Description: "接收 AI 表格视图修改通知，包含视图标识及可用的变更后信息。",
		Category:    "aitable", RuleType: "all", Status: StatusEnabled,
		Auth: map[string]any{"identity": "user"}, Public: true,
	},
	{
		EventKey: EventAITableViewDeleted, DisplayName: "AI 表格视图删除",
		Description: "接收 AI 表格视图删除通知，包含视图标识，不包含已删除内容。",
		Category:    "aitable", RuleType: "all", Status: StatusEnabled,
		Auth: map[string]any{"identity": "user"}, Public: true,
	},
	{
		EventKey: EventAITableTableCreated, DisplayName: "AI 表格数据表创建",
		Description: "接收 AI 表格数据表创建或恢复通知，包含数据表标识及可用的变更后信息。",
		Category:    "aitable", RuleType: "all", Status: StatusEnabled,
		Auth: map[string]any{"identity": "user"}, Public: true,
	},
	{
		EventKey: EventAITableTableUpdated, DisplayName: "AI 表格数据表修改",
		Description: "接收 AI 表格数据表修改通知，包含数据表标识及可用的变更后信息。",
		Category:    "aitable", RuleType: "all", Status: StatusEnabled,
		Auth: map[string]any{"identity": "user"}, Public: true,
	},
	{
		EventKey: EventAITableTableDeleted, DisplayName: "AI 表格数据表删除",
		Description: "接收 AI 表格数据表删除通知，包含数据表标识，不包含已删除内容。",
		Category:    "aitable", RuleType: "all", Status: StatusEnabled,
		Auth: map[string]any{"identity": "user"}, Public: true,
	},
	{
		EventKey: EventAITableDashboardCreated, DisplayName: "AI 表格仪表盘创建",
		Description: "接收 AI 表格仪表盘创建或恢复通知，包含仪表盘标识及可用的变更后信息。",
		Category:    "aitable", RuleType: "all", Status: StatusEnabled,
		Auth: map[string]any{"identity": "user"}, Public: true,
	},
	{
		EventKey: EventAITableDashboardUpdated, DisplayName: "AI 表格仪表盘修改",
		Description: "接收 AI 表格仪表盘修改通知，包含仪表盘标识及可用的变更后信息。",
		Category:    "aitable", RuleType: "all", Status: StatusEnabled,
		Auth: map[string]any{"identity": "user"}, Public: true,
	},
	{
		EventKey: EventAITableDashboardDeleted, DisplayName: "AI 表格仪表盘删除",
		Description: "接收 AI 表格仪表盘删除通知，包含仪表盘标识，不包含已删除内容。",
		Category:    "aitable", RuleType: "all", Status: StatusEnabled,
		Auth: map[string]any{"identity": "user"}, Public: true,
	},
	{
		EventKey: EventLocal, DisplayName: "本地事件", Category: "local",
		Description: "接收当前用户用 dws event send-local 上报的事件，支持按 type 精确过滤",
		RuleType:    "all", Status: StatusEnabled, Public: true,
		Auth: map[string]any{"identity": "user"},
	},
	{
		EventKey: EventXiaodingTaskAvailable, DisplayName: "小钉本地任务唤醒通知",
		Description: "小钉云端向本机 LocalRunner 发送的轻量任务唤醒信号，仅含 taskId、assignmentId 和 expiresAt，不含任务正文。",
		Category:    "xiaoding", RuleType: "all", Status: StatusEnabled,
		Auth: map[string]any{"identity": "user"}, Public: false,
	},
}

func targetUIDConstraints() *ParameterConstraints {
	return &ParameterConstraints{
		RequireOneOf:      [][]string{{"user", "open-dingtalk-id"}},
		MutuallyExclusive: [][]string{{"user", "open-dingtalk-id"}},
	}
}

func Definitions() []Definition {
	out := make([]Definition, 0, len(definitions))
	for _, def := range definitions {
		out = append(out, cloneDefinition(def))
	}
	return out
}

func Lookup(eventKey string) (Definition, bool) {
	for _, def := range definitions {
		if def.EventKey == eventKey {
			return cloneDefinition(def), true
		}
	}
	return Definition{}, false
}

func IsPublic(eventKey string) bool {
	def, ok := Lookup(eventKey)
	return ok && def.Public
}

func isYidaEvent(eventKey string) bool {
	if !strings.HasPrefix(eventKey, "user_yida_") {
		return false
	}
	for _, def := range definitions {
		if def.EventKey == eventKey {
			return def.Category == "yida"
		}
	}
	return false
}

func yidaEventDefinition(eventKey, displayName, description string) Definition {
	return Definition{
		EventKey:    eventKey,
		DisplayName: displayName,
		Description: description,
		Category:    "yida",
		RuleType:    "all",
		Status:      StatusEnabled,
		Auth:        map[string]any{"identity": "user"},
		Public:      true,
	}
}

func PublicAvailabilityError(eventKey string) error {
	return fmt.Errorf("event %s is not publicly available yet", eventKey)
}

func Catalog(category string, enabledOnly, includePending bool) []Definition {
	category = strings.TrimSpace(category)
	var out []Definition
	for _, def := range definitions {
		if !def.Public {
			continue
		}
		if category != "" && def.Category != category {
			continue
		}
		if enabledOnly && def.Status != StatusEnabled {
			continue
		}
		if !includePending && def.Status == StatusPending {
			continue
		}
		out = append(out, cloneDefinition(def))
	}
	return out
}

func BuildSchemaDocument(def Definition) SchemaDocument {
	return BuildSchemaDocumentForMode(def, false)
}

func BuildSchemaDocumentForMode(def Definition, flatten bool) SchemaDocument {
	requiredParams := make([]string, 0, len(def.RequiredParams))
	requiredParams = append(requiredParams, def.RequiredParams...)
	jqRootPath := ".data | fromjson"
	schema := transportEnvelopeSchema(def.EventKey)
	if flatten {
		jqRootPath = "."
		schema = outputSchema(def.EventKey)
	}
	if def.EventKey == EventLocal {
		payload := localEventPayloadSchema()
		props := schema["properties"].(map[string]any)
		if flatten {
			props["payload"] = payload
		} else {
			props["data"].(map[string]any)["content_schema"] = map[string]any{
				"type": "object", "properties": map[string]any{"payload": payload},
			}
		}
	}
	if !flatten && isAITableEvent(def.EventKey) {
		schema = aitableTransportSchema(def.EventKey)
	}
	return SchemaDocument{
		EventKey:       def.EventKey,
		DisplayName:    def.DisplayName,
		Description:    def.Description,
		Category:       def.Category,
		RuleType:       def.RuleType,
		RequiredParams: requiredParams,
		Constraints:    cloneParameterConstraints(def.Constraints),
		JQRootPath:     jqRootPath,
		Schema:         schema,
	}
}

func cloneDefinition(def Definition) Definition {
	def.RequiredParams = append([]string(nil), def.RequiredParams...)
	def.Constraints = cloneParameterConstraints(def.Constraints)
	if def.Auth != nil {
		def.Auth = cloneMap(def.Auth)
	}
	return def
}

func cloneParameterConstraints(in *ParameterConstraints) *ParameterConstraints {
	if in == nil {
		return nil
	}
	cloneGroups := func(groups [][]string) [][]string {
		out := make([][]string, len(groups))
		for i, group := range groups {
			out[i] = append([]string(nil), group...)
		}
		return out
	}
	return &ParameterConstraints{
		RequireOneOf:      cloneGroups(in.RequireOneOf),
		MutuallyExclusive: cloneGroups(in.MutuallyExclusive),
	}
}

func cloneMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

func BuildRuleParam(eventKey string, opts RuleOptions) (ruleType string, ruleParam map[string]any, err error) {
	def, ok := Lookup(eventKey)
	if !ok {
		if strings.TrimSpace(eventKey) == "" {
			return "", nil, fmt.Errorf("unknown personal event key %q", eventKey)
		}
		return buildAppEventRuleParam(eventKey, opts)
	}
	if opts.RuleType != "" && opts.RuleType != def.RuleType {
		return "", nil, fmt.Errorf("--rule %q does not match %s rule %q", opts.RuleType, eventKey, def.RuleType)
	}
	if def.Status == StatusPending {
		return "", nil, &SchemaPendingError{EventKey: eventKey}
	}
	if eventKey == EventCalendarEventChanged {
		return buildCalendarRuleParam(opts)
	}
	if opts.CalendarIDs != nil || opts.ChangeTypes != nil {
		return "", nil, fmt.Errorf("--calendar-ids/--change-types are only supported for %s", EventCalendarEventChanged)
	}
	if eventKey == EventMailMessageCreated {
		return buildMailRuleParam(opts)
	}
	userID := strings.TrimSpace(opts.UserID)
	openDingTalkID := strings.TrimSpace(opts.OpenDingTalkID)
	groupID := strings.TrimSpace(opts.GroupID)
	if def.Category == "todo" {
		if userID != "" {
			return "", nil, fmt.Errorf("--user is not supported for %s; use --role-types", eventKey)
		}
		if openDingTalkID != "" {
			return "", nil, fmt.Errorf("--open-dingtalk-id is not supported for %s; use --role-types", eventKey)
		}
		if groupID != "" {
			return "", nil, fmt.Errorf("--group is not supported for %s; use --role-types", eventKey)
		}
		roleTypes, roleErr := normalizeTodoRoleTypes(opts.RoleTypes)
		if roleErr != nil {
			return "", nil, fmt.Errorf("%s: %w", eventKey, roleErr)
		}
		return def.RuleType, map[string]any{"roleTypes": roleTypes}, nil
	}
	if len(opts.RoleTypes) > 0 {
		return "", nil, fmt.Errorf("--role-types is not supported for %s", eventKey)
	}
	switch def.RuleType {
	case "at", "all":
		if userID != "" {
			return "", nil, fmt.Errorf("--user is not supported for %s", eventKey)
		}
		if openDingTalkID != "" {
			return "", nil, fmt.Errorf("--open-dingtalk-id is not supported for %s", eventKey)
		}
		if groupID != "" {
			return "", nil, fmt.Errorf("--group is not supported for %s", eventKey)
		}
		return def.RuleType, map[string]any{}, nil
	case "singleChat":
		return buildTargetUIDRuleParam(def.RuleType, eventKey, userID, openDingTalkID, groupID)
	case "sender":
		return buildTargetUIDRuleParam(def.RuleType, eventKey, userID, openDingTalkID, groupID)
	case "group":
		if userID != "" {
			return "", nil, fmt.Errorf("--user is not supported for %s; use --group", eventKey)
		}
		if openDingTalkID != "" {
			return "", nil, fmt.Errorf("--open-dingtalk-id is not supported for %s; use --group", eventKey)
		}
		if groupID == "" {
			return "", nil, fmt.Errorf("--group is required for %s", eventKey)
		}
		// 一个 group 规则只对应一个群；多值会被服务端会话 ID 解码静默截断成单群，
		// 使调用方误以为多个群都已订阅成功。
		if strings.ContainsAny(groupID, ",，") {
			return "", nil, errors.New("--group 仅支持单个 openConversationId，多群请分别创建订阅")
		}
		return def.RuleType, map[string]any{
			"openConversationId": groupID,
		}, nil
	case "resource":
		if err := ValidateDriveTargetOptions(eventKey, userID, openDingTalkID, groupID); err != nil {
			return "", nil, err
		}
		ruleParam, err := buildDriveResourceRuleParam(eventKey, opts)
		if err != nil {
			return "", nil, err
		}
		return def.RuleType, ruleParam, nil
	default:
		return "", nil, &SchemaPendingError{EventKey: eventKey}
	}
}

// buildAppEventRuleParam handles application events (event keys outside the
// built-in catalog). The server pins their subscription to rule type "all"
// with a blank filterRule and rejects any target or filter argument, so the
// CLI mirrors that contract locally; a nil ruleParam keeps filterRule empty
// on the wire ("{}" would trip the server's FILTER_RULE_NOT_SUPPORTED guard).
func buildAppEventRuleParam(eventKey string, opts RuleOptions) (string, map[string]any, error) {
	if opts.RuleType != "" && opts.RuleType != "all" {
		return "", nil, fmt.Errorf("--rule %q does not match application event rule \"all\"", opts.RuleType)
	}
	userID := strings.TrimSpace(opts.UserID)
	openDingTalkID := strings.TrimSpace(opts.OpenDingTalkID)
	groupID := strings.TrimSpace(opts.GroupID)
	if userID != "" {
		return "", nil, fmt.Errorf("--user is not supported for application event %s", eventKey)
	}
	if openDingTalkID != "" {
		return "", nil, fmt.Errorf("--open-dingtalk-id is not supported for application event %s", eventKey)
	}
	if groupID != "" {
		return "", nil, fmt.Errorf("--group is not supported for application event %s", eventKey)
	}
	if len(opts.RoleTypes) > 0 {
		return "", nil, fmt.Errorf("--role-types is not supported for application event %s", eventKey)
	}
	return "all", nil, nil
}

func normalizeTodoRoleTypes(values []string) ([]string, error) {
	selected := make(map[string]bool, 3)
	for _, value := range values {
		for _, roleType := range strings.Split(value, ",") {
			roleType = strings.TrimSpace(roleType)
			if roleType == "" {
				continue
			}
			switch roleType {
			case "creator", "executor", "participant":
			default:
				return nil, fmt.Errorf("--role-types contains unsupported role %q; allowed values: creator, executor, participant", roleType)
			}
			if selected[roleType] {
				return nil, fmt.Errorf("--role-types contains duplicate role %q", roleType)
			}
			selected[roleType] = true
		}
	}
	if len(selected) == 0 {
		return []string{"creator", "executor", "participant"}, nil
	}
	roles := make([]string, 0, len(selected))
	for _, roleType := range []string{"creator", "executor", "participant"} {
		if selected[roleType] {
			roles = append(roles, roleType)
		}
	}
	return roles, nil
}

// ValidateDriveTargetOptions 是文档事件目标参数报错的唯一来源：
// CLI 预校验与 BuildRuleParam 共用，保证 --user/--open-dingtalk-id/--group
// 误用时两条路径都给出改用场域参数的提示，而不是通用不支持报错。
func ValidateDriveTargetOptions(eventKey, userID, openDingTalkID, groupID string) error {
	if strings.TrimSpace(userID) != "" {
		return fmt.Errorf("--user is not supported for %s; 文档事件请用 --resource-type/--resource-id", eventKey)
	}
	if strings.TrimSpace(openDingTalkID) != "" {
		return fmt.Errorf("--open-dingtalk-id is not supported for %s; 文档事件请用 --resource-type/--resource-id", eventKey)
	}
	if strings.TrimSpace(groupID) != "" {
		return fmt.Errorf("--group is not supported for %s; 群空间场域请用 --resource-type group --resource-id <openConversationId>", eventKey)
	}
	return nil
}

const driveResourceFilterRuleMaxBytes = 1024

// buildDriveResourceRuleParam generates the filterRule for drive node events.
// 口径与 songsounds CliFilterRuleParser 同步：注册入参实际两参
// （resourceType 必填 + resourceId 按场域），corpId 一律不传，由服务端
// 按请求 orgId 对个人场域换算补齐；序列化后整串不得超过 1024 字节。
func buildDriveResourceRuleParam(eventKey string, opts RuleOptions) (map[string]any, error) {
	resourceType := strings.TrimSpace(opts.ResourceType)
	if resourceType == "" {
		return nil, fmt.Errorf("--resource-type is required for %s；可选场域：my_file、my_wiki、team_file、team_wiki、node、group", eventKey)
	}
	resourceID := strings.TrimSpace(opts.ResourceID)
	switch resourceType {
	case "my_file", "my_wiki":
		if resourceID != "" {
			return nil, fmt.Errorf("--resource-id is not supported for %s；个人场域（%s）无需资源 ID", eventKey, resourceType)
		}
	case "team_file", "team_wiki", "node":
		if resourceID == "" {
			return nil, fmt.Errorf("--resource-id is required for %s（%s 场域）", eventKey, resourceType)
		}
		if !isDentryUUID(resourceID) {
			hint := "node 场域传节点 dentryUuid（与文档链接 token、doc/drive 的 nodeId 同值）"
			if resourceType != "node" {
				hint = "空间根 dentryUuid 获取：team_file 用 dws wiki space list --type orgSpace 按 spaceId 取 rootFolderId，team_wiki 用 dws wiki +node-get 取 #ROOT# 节点；不要传数字 spaceId"
			}
			return nil, fmt.Errorf("--resource-id %q 不是合法的 dentryUuid（32 位字母数字）；%s", resourceID, hint)
		}
	case "group":
		if resourceID == "" {
			return nil, fmt.Errorf("--resource-id is required for %s（group 场域）", eventKey)
		}
		// 一个订阅只对应一个群空间；多值会与服务端单会话解析冲突。
		if strings.ContainsAny(resourceID, ",，") {
			return nil, errors.New("--resource-id 仅支持单个 openConversationId，多群请分别创建订阅")
		}
		if !isOpenConversationID(resourceID) {
			return nil, fmt.Errorf("--resource-id %q 不是合法的群会话 openConversationId（cid 前缀、Base64 样式）；group 场域需传群会话 ID 且订阅人须在群内", resourceID)
		}
	default:
		return nil, fmt.Errorf("--resource-type %q 不在支持的场域内；可选：my_file、my_wiki、team_file、team_wiki、node、group", resourceType)
	}
	ruleParam := map[string]any{"resourceType": resourceType}
	if resourceID != "" {
		ruleParam["resourceId"] = resourceID
	}
	// ruleParam 只含字符串键值，json.Marshal 不会失败（同 output_aitable.go 快照序列化口径）。
	encoded, _ := json.Marshal(ruleParam)
	if len(encoded) > driveResourceFilterRuleMaxBytes {
		return nil, fmt.Errorf("filterRule 序列化后 %d 字节，超过 %d 字节上限", len(encoded), driveResourceFilterRuleMaxBytes)
	}
	return ruleParam, nil
}

func isDentryUUID(value string) bool {
	if len(value) != 32 {
		return false
	}
	for _, r := range value {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

func isOpenConversationID(value string) bool {
	if !strings.HasPrefix(value, "cid") || len(value) <= len("cid") {
		return false
	}
	rest := value[len("cid"):]
	for _, r := range rest {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '+' && r != '/' && r != '=' {
			return false
		}
	}
	return true
}

// IsDriveNodeEvent reports whether eventKey belongs to the drive node event family.
func IsDriveNodeEvent(eventKey string) bool {
	return strings.HasPrefix(eventKey, "user_drive_node_")
}

func buildTargetUIDRuleParam(ruleType, eventKey, userID, openDingTalkID, groupID string) (string, map[string]any, error) {
	if groupID != "" {
		return "", nil, fmt.Errorf("--group is not supported for %s; use --user or --open-dingtalk-id", eventKey)
	}
	if userID != "" && openDingTalkID != "" {
		return "", nil, fmt.Errorf("--user and --open-dingtalk-id are mutually exclusive for %s", eventKey)
	}
	if userID == "" && openDingTalkID == "" {
		return "", nil, fmt.Errorf("one of --user or --open-dingtalk-id is required for %s", eventKey)
	}
	if openDingTalkID != "" {
		return ruleType, map[string]any{
			"targetUid":     openDingTalkID,
			"targetUidType": "openDingtalkId",
		}, nil
	}
	return ruleType, map[string]any{
		"targetUid":     userID,
		"targetUidType": "staffId",
	}, nil
}

func BuildFilter(filterJSON string, queryCSV string) (any, string, error) {
	var parts []any
	filterJSON = strings.TrimSpace(filterJSON)
	if filterJSON != "" {
		var v any
		if err := json.Unmarshal([]byte(filterJSON), &v); err != nil {
			return nil, "", fmt.Errorf("--filter-json must be valid JSON: %w", err)
		}
		v = normalizeFilterAliases(v)
		parts = append(parts, v)
	}
	queries := splitCSV(queryCSV)
	if len(queries) > 0 {
		parts = append(parts, map[string]any{
			"field": "payload.body.content",
			"op":    "contains_any",
			"value": queries,
		})
	}
	switch len(parts) {
	case 0:
		return nil, "", nil
	case 1:
		canon, err := CanonicalJSON(parts[0])
		return parts[0], canon, err
	default:
		v := map[string]any{"and": parts}
		canon, err := CanonicalJSON(v)
		return v, canon, err
	}
}

func IdempotencyKey(identity Identity, eventKey, ruleType string, ruleParam map[string]any, filterCanonical string) string {
	ruleCanonical, _ := CanonicalJSON(ruleParam)
	sum := sha256.Sum256([]byte(strings.Join([]string{
		identity.Key(),
		eventKey,
		ruleType,
		ruleCanonical,
		filterCanonical,
	}, "\x00")))
	return "dws-cli-" + hex.EncodeToString(sum[:8])
}

func CanonicalJSON(v any) (string, error) {
	if v == nil {
		return "", nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func splitCSV(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

var filterFieldAliases = map[string]string{
	"content":                 "payload.body.content",
	"conversation_id":         "payload.body.openConversationId",
	"sender":                  "payload.body.sender",
	"sender_open_dingtalk_id": "payload.body.senderOpenDingTalkId",
}

func normalizeFilterAliases(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, value := range x {
			if k == "field" {
				if raw, ok := value.(string); ok {
					if mapped, ok := filterFieldAliases[raw]; ok {
						value = mapped
					}
				}
			} else {
				value = normalizeFilterAliases(value)
			}
			out[k] = value
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, value := range x {
			out[i] = normalizeFilterAliases(value)
		}
		return out
	default:
		return v
	}
}

func isMessageReceiveEvent(eventKey string) bool {
	switch eventKey {
	case EventMention, EventSingleChat, EventInChat, EventFromUser, EventAllSingleChat, EventAllGroupChat:
		return true
	default:
		return false
	}
}

// SupportsMessageFilter reports whether --query/--filter-json describe a
// stable message payload for this event. Action and group lifecycle events do
// not expose the same filter fields.
func SupportsMessageFilter(eventKey string) bool {
	return isMessageReceiveEvent(eventKey)
}

func IsSchemaPending(err error) bool {
	var pending *SchemaPendingError
	return errors.As(err, &pending)
}
