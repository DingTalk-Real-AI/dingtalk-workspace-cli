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
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/transport"
)

// MessageEventOutput is the stable business-facing output for personal
// message receive events. Schema output is generated from these tags so the
// documented fields cannot drift from the values written by consume.
type MessageEventOutput struct {
	Type                 string                `json:"type" description:"事件类型，固定为当前 event_key"`
	EventID              string                `json:"event_id" description:"事件 ID，可用于去重"`
	Timestamp            int64                 `json:"timestamp" description:"事件发生时间戳" format:"timestamp_ms"`
	SubscribeID          string                `json:"subscribe_id" description:"订阅 ID"`
	MessageID            string                `json:"message_id" description:"开放消息 ID" format:"open_message_id"`
	ConversationID       string                `json:"conversation_id" description:"会话 ID" format:"open_conversation_id"`
	Sender               string                `json:"sender" description:"发送人展示名"`
	SenderOpenDingTalkID string                `json:"sender_open_dingtalk_id" description:"发送人开放 ID" format:"open_dingtalk_id"`
	Content              string                `json:"content" description:"消息正文"`
	CreateTime           string                `json:"create_time" description:"消息创建时间"`
	EventTime            int64                 `json:"event_time" description:"消息事件时间戳" format:"timestamp_ms"`
	QuotedMessage        *MessageEventContext  `json:"quoted_message,omitempty" description:"引用回复所引用的原消息；非引用回复时不输出"`
	ForwardMessages      []MessageEventContext `json:"forward_messages,omitempty" description:"合并转发包含的原消息列表；非合并转发时不输出"`
}

// MessageEventContext preserves the business context nested under a quoted
// reply or merged-forward message. Keep these fields structured instead of
// parsing the localized outer content summary.
type MessageEventContext struct {
	MessageID            string `json:"message_id" description:"内部消息的开放消息 ID" format:"open_message_id"`
	ConversationID       string `json:"conversation_id" description:"内部消息原来所在的会话 ID" format:"open_conversation_id"`
	Sender               string `json:"sender" description:"内部消息发送人展示名；服务端未提供时可能为空或为 null 字符串"`
	SenderOpenDingTalkID string `json:"sender_open_dingtalk_id" description:"内部消息发送人开放 ID；服务端未提供时为空" format:"open_dingtalk_id"`
	Content              string `json:"content" description:"内部消息正文；媒体消息可能包含 mediaId 等下载定位信息"`
	CreateTime           string `json:"create_time" description:"内部消息创建时间"`
}

type ReadEventOutput struct {
	Type                 string `json:"type" description:"事件类型，固定为当前 event_key"`
	EventID              string `json:"event_id" description:"事件 ID，可用于去重"`
	Timestamp            int64  `json:"timestamp" description:"事件发生时间戳" format:"timestamp_ms"`
	SubscribeID          string `json:"subscribe_id" description:"订阅 ID"`
	MessageID            string `json:"message_id" description:"被读取消息的开放消息 ID" format:"open_message_id"`
	ConversationID       string `json:"conversation_id" description:"会话 ID" format:"open_conversation_id"`
	Reader               string `json:"reader" description:"读取消息的用户展示名"`
	ReaderOpenDingTalkID string `json:"reader_open_dingtalk_id" description:"读取消息的用户开放 ID" format:"open_dingtalk_id"`
	Sender               string `json:"sender" description:"原消息发送人展示名"`
	SenderOpenDingTalkID string `json:"sender_open_dingtalk_id" description:"原消息发送人开放 ID" format:"open_dingtalk_id"`
	ReadTime             string `json:"read_time" description:"消息读取时间"`
	EventTime            int64  `json:"event_time" description:"消息事件时间戳" format:"timestamp_ms"`
}

type RecallEventOutput struct {
	Type                   string `json:"type" description:"事件类型，固定为当前 event_key"`
	EventID                string `json:"event_id" description:"事件 ID，可用于去重"`
	Timestamp              int64  `json:"timestamp" description:"事件发生时间戳" format:"timestamp_ms"`
	SubscribeID            string `json:"subscribe_id" description:"订阅 ID"`
	MessageID              string `json:"message_id" description:"被撤回消息的开放消息 ID" format:"open_message_id"`
	ConversationID         string `json:"conversation_id" description:"会话 ID" format:"open_conversation_id"`
	Recaller               string `json:"recaller" description:"撤回消息的用户展示名"`
	RecallerOpenDingTalkID string `json:"recaller_open_dingtalk_id" description:"撤回消息的用户开放 ID" format:"open_dingtalk_id"`
	Sender                 string `json:"sender" description:"原消息发送人展示名"`
	SenderOpenDingTalkID   string `json:"sender_open_dingtalk_id" description:"原消息发送人开放 ID" format:"open_dingtalk_id"`
	RecallTime             string `json:"recall_time" description:"消息撤回时间"`
	EventTime              int64  `json:"event_time" description:"消息事件时间戳" format:"timestamp_ms"`
}

type ReactionEventOutput struct {
	Type                   string `json:"type" description:"事件类型，固定为当前 event_key"`
	EventID                string `json:"event_id" description:"事件 ID，可用于去重"`
	Timestamp              int64  `json:"timestamp" description:"事件发生时间戳" format:"timestamp_ms"`
	SubscribeID            string `json:"subscribe_id" description:"订阅 ID"`
	MessageID              string `json:"message_id" description:"收到表情回应的开放消息 ID" format:"open_message_id"`
	ConversationID         string `json:"conversation_id" description:"会话 ID" format:"open_conversation_id"`
	Operator               string `json:"operator" description:"执行表情回应操作的用户展示名"`
	OperatorOpenDingTalkID string `json:"operator_open_dingtalk_id" description:"执行表情回应操作的用户开放 ID" format:"open_dingtalk_id"`
	ReactionName           string `json:"reaction_name" description:"表情回应名称"`
	ReactionText           string `json:"reaction_text" description:"表情回应文本"`
	OperationType          string `json:"operation_type" description:"表情回应操作类型"`
	OperationTime          string `json:"operation_time" description:"表情回应操作时间"`
	Sender                 string `json:"sender" description:"原消息发送人展示名"`
	SenderOpenDingTalkID   string `json:"sender_open_dingtalk_id" description:"原消息发送人开放 ID" format:"open_dingtalk_id"`
	EventTime              int64  `json:"event_time" description:"消息事件时间戳" format:"timestamp_ms"`
}

type baseEventOutput struct {
	Type        string `json:"type" description:"事件类型，固定为当前 event_key"`
	EventID     string `json:"event_id" description:"事件 ID，可用于去重"`
	Timestamp   int64  `json:"timestamp" description:"事件发生时间戳" format:"timestamp_ms"`
	SubscribeID string `json:"subscribe_id" description:"订阅 ID"`
}

// FriendDwsRequestReceivedBody mirrors the lippi-friend event payload for
// unmarshalling before projecting the stable CLI output.
type FriendDwsRequestReceivedBody struct {
	SrcOpenDingTalkID  string `json:"src_open_dingtalk_id"`
	SrcName            string `json:"src_name"`
	DestOpenDingTalkID string `json:"dest_open_dingtalk_id"`
	Remark             string `json:"remark"`
	Source             int    `json:"source"`
	BizType            int    `json:"biz_type"`
	ApplyTime          int64  `json:"apply_time"`
}

// FriendDwsFriendAddedBody mirrors the lippi-friend event payload for
// unmarshalling before projecting the stable CLI output.
type FriendDwsFriendAddedBody struct {
	FriendOpenDingTalkID string `json:"friend_open_dingtalk_id"`
	FriendName           string `json:"friend_name"`
	EstablishTime        int64  `json:"establish_time"`
	Direction            string `json:"direction"`
}

// personalFriendRequestReceivedPayload matches the DWS personal event
// transport envelope whose business fields live under the body key.
type personalFriendRequestReceivedPayload struct {
	BizID     string                       `json:"bizid"`
	EventTime int64                        `json:"event_time"`
	UID       int64                        `json:"uid"`
	OrgID     int64                        `json:"orgId"`
	Body      FriendDwsRequestReceivedBody `json:"body"`
}

// personalFriendAddedPayload matches the DWS personal event transport
// envelope whose business fields live under the body key.
type personalFriendAddedPayload struct {
	BizID     string                   `json:"bizid"`
	EventTime int64                    `json:"event_time"`
	UID       int64                    `json:"uid"`
	OrgID     int64                    `json:"orgId"`
	Body      FriendDwsFriendAddedBody `json:"body"`
}

// FriendRequestReceivedOutput is the reviewed projection for the contact
// friend-request-received event. Field names match the lippi-friend
// FriendDwsRequestReceivedBody payload contract.
type FriendRequestReceivedOutput struct {
	Type               string `json:"type" description:"事件类型，固定为当前 event_key"`
	EventID            string `json:"event_id" description:"事件 ID，可用于去重"`
	Timestamp          int64  `json:"timestamp" description:"事件发生时间戳" format:"timestamp_ms"`
	SubscribeID        string `json:"subscribe_id" description:"订阅 ID"`
	SrcOpenDingTalkID  string `json:"src_open_dingtalk_id" description:"发起人开放 ID" format:"open_dingtalk_id"`
	SrcName            string `json:"src_name" description:"发起人展示名"`
	DestOpenDingTalkID string `json:"dest_open_dingtalk_id" description:"接收人开放 ID" format:"open_dingtalk_id"`
	Remark             string `json:"remark" description:"好友申请验证留言"`
	Source             int    `json:"source" description:"好友申请来源"`
	BizType            int    `json:"biz_type" description:"好友申请业务类型"`
	ApplyTime          int64  `json:"apply_time" description:"好友申请时间戳" format:"timestamp_ms"`
}

// FriendAddedOutput is the reviewed projection for the contact friend-added
// event. Field names match the lippi-friend FriendDwsFriendAddedBody payload
// contract.
type FriendAddedOutput struct {
	Type                 string `json:"type" description:"事件类型，固定为当前 event_key"`
	EventID              string `json:"event_id" description:"事件 ID，可用于去重"`
	Timestamp            int64  `json:"timestamp" description:"事件发生时间戳" format:"timestamp_ms"`
	SubscribeID          string `json:"subscribe_id" description:"订阅 ID"`
	FriendOpenDingTalkID string `json:"friend_open_dingtalk_id" description:"对方开放 ID" format:"open_dingtalk_id"`
	FriendName           string `json:"friend_name" description:"对方展示名"`
	EstablishTime        int64  `json:"establish_time" description:"好友关系建立时间戳" format:"timestamp_ms"`
	Direction            string `json:"direction" description:"当前用户视角：active 为主动添加对方，passive 为对方添加当前用户"`
}

// ContactEmpDwsBody mirrors the organization service contact employee-change
// event body. A title change and a dept change arrive as separate events, and
// each event only carries the fields the subscriber is allowed to see.
type ContactEmpDwsBody struct {
	OrgID         int64                  `json:"orgId"`
	TargetUID     int64                  `json:"targetUid"`
	StaffID       string                 `json:"staffId"`
	ChangedFields []string               `json:"changedFields"`
	Title         *ContactEmpTitleChange `json:"title,omitempty"`
	Dept          *ContactEmpDeptChange  `json:"dept,omitempty"`
	OccurTime     int64                  `json:"occurTime"`
}

type ContactEmpTitleChange struct {
	Prev string `json:"prev"`
	Curr string `json:"curr"`
}

type ContactEmpDeptChange struct {
	PrevChains [][]int64 `json:"prevChains"`
	CurChains  [][]int64 `json:"curChains"`
}

// personalContactEmpChangePayload matches the DWS personal event transport
// envelope whose business fields live under the body key.
type personalContactEmpChangePayload struct {
	BizID     string            `json:"bizid"`
	EventTime int64             `json:"event_time"`
	CorpID    string            `json:"corpid"`
	OrgID     int64             `json:"orgId"`
	UID       int64             `json:"uid"`
	Body      ContactEmpDwsBody `json:"body"`
}

// ContactEmpChangeOutput is the reviewed projection for the contact
// employee-change event. Business field names match the organization service
// ContactEmpChangeEvent body contract so flatten output can be mapped back to
// the source event without a second translation table.
type ContactEmpChangeOutput struct {
	Type          string                 `json:"type" description:"事件类型，固定为当前 event_key"`
	EventID       string                 `json:"event_id" description:"事件 ID，可用于去重"`
	Timestamp     int64                  `json:"timestamp" description:"事件发生时间戳" format:"timestamp_ms"`
	SubscribeID   string                 `json:"subscribe_id" description:"订阅 ID"`
	BizID         string                 `json:"bizid" description:"投递幂等 ID；同一次变更重投时保持不变"`
	CorpID        string                 `json:"corpid" description:"企业 corpId"`
	OrgID         int64                  `json:"orgId" description:"组织 ID"`
	TargetUID     int64                  `json:"targetUid" description:"发生职位/部门变更的员工 uid"`
	StaffID       string                 `json:"staffId" description:"发生职位/部门变更的员工 staffId"`
	ChangedFields []string               `json:"changedFields" description:"本条事件实际下发的可见字段：title（职位）或 dept（部门）"`
	Title         *ContactEmpTitleChange `json:"title,omitempty" description:"职位变更前后值；仅职位事件输出"`
	Dept          *ContactEmpDeptChange  `json:"dept,omitempty" description:"部门变更前后部门链；仅部门事件输出，已过滤订阅者不可见部门"`
	OccurTime     int64                  `json:"occurTime" description:"变更发生时间戳" format:"timestamp_ms"`
}

// AppEventOutput is the generic projection for event keys outside the
// built-in registry, such as application events. The business payload passes
// through verbatim under the payload key, matching the jq_root_path
// ".payload" that the event schema document publishes for these events.
type AppEventOutput struct {
	Type                 string          `json:"type" description:"事件类型，固定为当前 event_key"`
	EventID              string          `json:"event_id" description:"事件 ID，可用于去重"`
	Timestamp            int64           `json:"timestamp" description:"事件发生时间戳" format:"timestamp_ms"`
	SubscribeID          string          `json:"subscribe_id" description:"订阅 ID"`
	PayloadSchemaVersion string          `json:"payload_schema_version,omitempty" description:"业务 Schema 版本，对应信封 payloadSchemaVersion"`
	Payload              json.RawMessage `json:"payload" description:"业务 payload，结构由应用事件已发布 Schema 定义"`
}

// GroupLifecycleEventOutput is intentionally conservative until stable group
// event payload samples are available. Payload keeps unknown business fields
// while transport identity and routing metadata remain available only in raw
// output.
type GroupLifecycleEventOutput struct {
	Type        string         `json:"type" description:"事件类型，固定为当前 event_key"`
	EventID     string         `json:"event_id" description:"事件 ID，可用于去重"`
	Timestamp   int64          `json:"timestamp" description:"事件发生时间戳" format:"timestamp_ms"`
	SubscribeID string         `json:"subscribe_id" description:"订阅 ID"`
	Payload     map[string]any `json:"payload" description:"群生命周期事件业务数据，字段以服务端实际推送为准" additional_properties:"true"`
}

// CardActionEventOutput preserves the interactive-card callback payload at
// runtime so reviewed fields and future business extensions survive unchanged.
// Its schema is described separately by cardActionSchemaOutput.
type CardActionEventOutput struct {
	Type        string         `json:"type" description:"事件类型，固定为当前 event_key"`
	EventID     string         `json:"event_id" description:"事件 ID，可用于去重"`
	Timestamp   int64          `json:"timestamp" description:"事件发生时间戳" format:"timestamp_ms"`
	SubscribeID string         `json:"subscribe_id" description:"订阅 ID"`
	Payload     map[string]any `json:"payload" description:"互动卡片回调业务数据，字段以服务端实际推送为准" additional_properties:"true"`
}

// cardActionSchemaOutput describes the reviewed shape observed in real card
// callbacks. Runtime projection deliberately continues to use
// CardActionEventOutput so fields added by the card business are preserved.
type cardActionSchemaOutput struct {
	Type        string                  `json:"type" description:"事件类型，固定为当前 event_key"`
	EventID     string                  `json:"event_id" description:"事件 ID，可用于去重"`
	Timestamp   int64                   `json:"timestamp" description:"事件中心事件时间戳" format:"timestamp_ms"`
	SubscribeID string                  `json:"subscribe_id" description:"订阅 ID"`
	Payload     cardActionPayloadSchema `json:"payload" description:"互动卡片回调业务数据；保留未声明的扩展字段" additional_properties:"true"`
}

type openCardSchemaObject struct{}

type cardActionPayloadSchema struct {
	SchemaExtensions openCardSchemaObject `json:"-" additional_properties:"true"`
	Body             cardActionBodySchema `json:"body" description:"互动卡片操作回调正文" additional_properties:"true"`
	EventTime        int64                `json:"event_time" description:"卡片回调业务事件时间戳" format:"timestamp_ms"`
}

type cardActionBodySchema struct {
	SchemaExtensions       openCardSchemaObject                `json:"-" additional_properties:"true"`
	ActionData             cardActionDataSchema                `json:"actionData" description:"结构化卡片操作数据" additional_properties:"true"`
	BizInfoDTO             cardActionBizInfoSchema             `json:"bizInfoDTO" description:"卡片业务标识" additional_properties:"true"`
	Context                cardActionStringContextSchema       `json:"context" description:"字符串化兼容上下文；结构化读取优先使用 actionData.context" additional_properties:"true"`
	ConversationContextDTO cardActionConversationContextSchema `json:"conversationContextDTO" description:"卡片所在会话上下文" additional_properties:"true"`
	Extension              map[string]string                   `json:"extension" description:"卡片扩展字段；值可能是 JSON 字符串，应按需解析"`
	OperatorDTO            cardActionOperatorSchema            `json:"operatorDTO" description:"触发卡片操作的用户信息" additional_properties:"true"`
	SpaceID                string                              `json:"spaceId" description:"卡片所在空间标识；保持原值，不拆解"`
	SpaceType              string                              `json:"spaceType" description:"卡片所在空间类型，例如 im_single"`
	TriggerTimestamp       int64                               `json:"triggerTimestamp" description:"客户端触发卡片操作的时间戳" format:"timestamp_ms"`
}

type cardActionDataSchema struct {
	SchemaExtensions openCardSchemaObject    `json:"-" additional_properties:"true"`
	Context          cardActionContextSchema `json:"context" description:"首选的结构化卡片业务上下文" additional_properties:"true"`
}

type cardActionContextSchema struct {
	SchemaExtensions        openCardSchemaObject              `json:"-" additional_properties:"true"`
	Answers                 map[string]cardActionAnswerSchema `json:"answers" description:"按问题 ID 索引的回答"`
	CreateUID               string                            `json:"createUid" description:"上下文创建用户 UID；按服务端原始字符串保留"`
	OrgID                   string                            `json:"orgId" description:"上下文组织 ID；按服务端原始字符串保留"`
	Outcome                 string                            `json:"outcome" description:"卡片交互结果，例如 answered；不限定枚举"`
	Questions               []cardActionQuestionSchema        `json:"questions" description:"卡片问题定义；通过 id 与 answers 的键关联"`
	SourceProjectionVersion string                            `json:"sourceProjectionVersion" description:"来源投影协议版本"`
	SourceTurnID            string                            `json:"sourceTurnId" description:"触发该卡片的来源回合 ID"`
}

type cardActionAnswerSchema struct {
	SchemaExtensions openCardSchemaObject `json:"-" additional_properties:"true"`
	Custom           string               `json:"custom,omitempty" description:"用户填写的自定义答案；空字符串表示未填写"`
	Selected         []string             `json:"selected" description:"用户选择的选项 ID；空数组是合法的未选择状态"`
}

type cardActionQuestionSchema struct {
	SchemaExtensions openCardSchemaObject     `json:"-" additional_properties:"true"`
	AllowCustom      bool                     `json:"allowCustom" description:"是否允许输入自定义答案"`
	Header           string                   `json:"header" description:"问题标题"`
	ID               string                   `json:"id" description:"问题 ID；用于索引 answers"`
	InputKind        string                   `json:"inputKind,omitempty" description:"特殊输入类型，例如 person；不限定枚举"`
	Options          []cardActionOptionSchema `json:"options" description:"问题选项"`
	Prompt           string                   `json:"prompt" description:"问题提示文案"`
	Selection        string                   `json:"selection" description:"选择模式，例如 single 或 multiple；不限定枚举"`
}

type cardActionOptionSchema struct {
	SchemaExtensions openCardSchemaObject `json:"-" additional_properties:"true"`
	Description      string               `json:"description,omitempty" description:"选项说明"`
	ID               string               `json:"id" description:"选项 ID；与 answers.selected 中的值关联"`
	Label            string               `json:"label" description:"选项展示文本"`
}

type cardActionBizInfoSchema struct {
	SchemaExtensions openCardSchemaObject `json:"-" additional_properties:"true"`
	AppKey           string               `json:"appKey" description:"产生卡片回调的业务应用标识"`
	BizID            string               `json:"bizId" description:"卡片业务 ID"`
}

type cardActionStringContextSchema struct {
	SchemaExtensions        openCardSchemaObject `json:"-" additional_properties:"true"`
	Answers                 string               `json:"answers" description:"answers 的 JSON 字符串兼容副本"`
	CreateUID               string               `json:"createUid" description:"上下文创建用户 UID 字符串"`
	OrgID                   string               `json:"orgId" description:"上下文组织 ID 字符串"`
	Outcome                 string               `json:"outcome" description:"卡片交互结果字符串"`
	Questions               string               `json:"questions" description:"questions 的 JSON 字符串兼容副本"`
	SourceProjectionVersion string               `json:"sourceProjectionVersion" description:"来源投影协议版本"`
	SourceTurnID            string               `json:"sourceTurnId" description:"触发该卡片的来源回合 ID"`
}

type cardActionConversationContextSchema struct {
	SchemaExtensions openCardSchemaObject `json:"-" additional_properties:"true"`
	CID              string               `json:"cid" description:"卡片所在会话标识；保持原值，不拆解"`
}

type cardActionOperatorSchema struct {
	SchemaExtensions  openCardSchemaObject `json:"-" additional_properties:"true"`
	OperatorUserAgent string               `json:"operatorUserAgent" description:"触发操作的客户端 User-Agent，仅用于必要诊断"`
	UID               int64                `json:"uid" description:"触发卡片操作的用户 UID"`
}

type OAApprovalTaskCreatedOutput struct {
	Type              string `json:"type" description:"事件类型，固定为当前 event_key"`
	EventID           string `json:"event_id" description:"事件 ID，可用于去重"`
	Timestamp         int64  `json:"timestamp" description:"事件发生时间戳" format:"timestamp_ms"`
	SubscribeID       string `json:"subscribe_id" description:"订阅 ID"`
	ProcessInstanceID string `json:"process_instance_id" description:"审批实例 ID"`
	ProcessCode       string `json:"process_code" description:"审批流程模板编码"`
	TaskID            string `json:"task_id" description:"审批任务 ID"`
	StaffID           string `json:"staff_id,omitempty" description:"审批事件的 staffId，来自 payload.body.staffId；服务端未提供或为空时不输出"`
	ActivityID        string `json:"activity_id,omitempty" description:"审批事件的 activityId，来自 payload.body.activityId；服务端未提供或为空时不输出"`
	CorpID            string `json:"corp_id,omitempty" description:"审批事件的企业 ID，来自 payload.body.corpId；服务端未提供或为空时不输出"`
	BusinessID        string `json:"business_id,omitempty" description:"审批业务编号，来自 payload.body.businessId；服务端未提供或为空时不输出"`
	Title             string `json:"title" description:"审批标题"`
	Status            string `json:"status" description:"审批任务状态"`
	CreateTime        int64  `json:"create_time" description:"审批任务创建时间" format:"timestamp_ms"`
	EventTime         int64  `json:"event_time" description:"审批任务事件业务时间" format:"timestamp_ms"`
}

type OAApprovalTaskFinishedOutput struct {
	Type              string `json:"type" description:"事件类型，固定为当前 event_key"`
	EventID           string `json:"event_id" description:"事件 ID，可用于去重"`
	Timestamp         int64  `json:"timestamp" description:"事件发生时间戳" format:"timestamp_ms"`
	SubscribeID       string `json:"subscribe_id" description:"订阅 ID"`
	ProcessInstanceID string `json:"process_instance_id" description:"审批实例 ID"`
	ProcessCode       string `json:"process_code" description:"审批流程模板编码"`
	StaffID           string `json:"staff_id,omitempty" description:"审批事件的 staffId，来自 payload.body.staffId；服务端未提供或为空时不输出"`
	ActivityID        string `json:"activity_id,omitempty" description:"审批事件的 activityId，来自 payload.body.activityId；服务端未提供或为空时不输出"`
	CorpID            string `json:"corp_id,omitempty" description:"审批事件的企业 ID，来自 payload.body.corpId；服务端未提供或为空时不输出"`
	BusinessID        string `json:"business_id,omitempty" description:"审批业务编号，来自 payload.body.businessId；服务端未提供或为空时不输出"`
	TaskID            string `json:"task_id" description:"审批任务 ID"`
	Title             string `json:"title" description:"审批标题"`
	Status            string `json:"status" description:"审批任务状态"`
	Result            string `json:"result" description:"审批任务处理结果，值以服务端实际推送为准"`
	CreateTime        int64  `json:"create_time" description:"审批任务创建时间" format:"timestamp_ms"`
	FinishTime        int64  `json:"finish_time" description:"审批任务完成时间" format:"timestamp_ms"`
	EventTime         int64  `json:"event_time" description:"审批任务事件业务时间" format:"timestamp_ms"`
}

type OAApprovalTaskRedirectedOutput struct {
	Type              string `json:"type" description:"事件类型，固定为当前 event_key"`
	EventID           string `json:"event_id" description:"事件 ID，可用于去重"`
	Timestamp         int64  `json:"timestamp" description:"事件发生时间戳" format:"timestamp_ms"`
	SubscribeID       string `json:"subscribe_id" description:"订阅 ID"`
	ProcessInstanceID string `json:"process_instance_id" description:"审批实例 ID"`
	ProcessCode       string `json:"process_code" description:"审批流程模板编码"`
	StaffID           string `json:"staff_id,omitempty" description:"审批事件的 staffId，来自 payload.body.staffId；服务端未提供或为空时不输出"`
	ActivityID        string `json:"activity_id,omitempty" description:"审批事件的 activityId，来自 payload.body.activityId；服务端未提供或为空时不输出"`
	CorpID            string `json:"corp_id,omitempty" description:"审批事件的企业 ID，来自 payload.body.corpId；服务端未提供或为空时不输出"`
	BusinessID        string `json:"business_id,omitempty" description:"审批业务编号，来自 payload.body.businessId；服务端未提供或为空时不输出"`
	TaskID            string `json:"task_id" description:"原审批任务 ID"`
	Title             string `json:"title" description:"审批标题"`
	Status            string `json:"status" description:"原审批任务状态"`
	Result            string `json:"result" description:"审批任务转交结果，值以服务端实际推送为准"`
	CreateTime        int64  `json:"create_time" description:"原审批任务创建时间" format:"timestamp_ms"`
	FinishTime        int64  `json:"finish_time" description:"原审批任务转交完成时间" format:"timestamp_ms"`
	EventTime         int64  `json:"event_time" description:"审批任务转交事件业务时间" format:"timestamp_ms"`
}

type OAApprovalInstanceStartedOutput struct {
	Type              string `json:"type" description:"事件类型，固定为当前 event_key"`
	EventID           string `json:"event_id" description:"事件 ID，可用于去重"`
	Timestamp         int64  `json:"timestamp" description:"事件发生时间戳" format:"timestamp_ms"`
	SubscribeID       string `json:"subscribe_id" description:"订阅 ID"`
	ProcessInstanceID string `json:"process_instance_id" description:"审批实例 ID"`
	ProcessCode       string `json:"process_code" description:"审批流程模板编码"`
	StaffID           string `json:"staff_id,omitempty" description:"审批事件的 staffId，来自 payload.body.staffId；服务端未提供或为空时不输出"`
	ActivityID        string `json:"activity_id,omitempty" description:"审批事件的 activityId，来自 payload.body.activityId；服务端未提供或为空时不输出"`
	CorpID            string `json:"corp_id,omitempty" description:"审批事件的企业 ID，来自 payload.body.corpId；服务端未提供或为空时不输出"`
	BusinessID        string `json:"business_id,omitempty" description:"审批业务编号，来自 payload.body.businessId；服务端未提供或为空时不输出"`
	Title             string `json:"title" description:"审批标题"`
	Status            string `json:"status" description:"审批实例状态"`
	CreateTime        int64  `json:"create_time" description:"审批实例创建时间" format:"timestamp_ms"`
	EventTime         int64  `json:"event_time" description:"审批实例事件业务时间" format:"timestamp_ms"`
}

type OAApprovalInstanceCCOutput struct {
	Type              string `json:"type" description:"事件类型，固定为当前 event_key"`
	EventID           string `json:"event_id" description:"事件 ID，可用于去重"`
	Timestamp         int64  `json:"timestamp" description:"事件发生时间戳" format:"timestamp_ms"`
	SubscribeID       string `json:"subscribe_id" description:"订阅 ID"`
	ProcessInstanceID string `json:"process_instance_id" description:"审批实例 ID"`
	ProcessCode       string `json:"process_code" description:"审批流程模板编码"`
	StaffID           string `json:"staff_id,omitempty" description:"审批事件的 staffId，来自 payload.body.staffId；服务端未提供或为空时不输出"`
	ActivityID        string `json:"activity_id,omitempty" description:"审批事件的 activityId，来自 payload.body.activityId；服务端未提供或为空时不输出"`
	CorpID            string `json:"corp_id,omitempty" description:"审批事件的企业 ID，来自 payload.body.corpId；服务端未提供或为空时不输出"`
	BusinessID        string `json:"business_id,omitempty" description:"审批业务编号，来自 payload.body.businessId；服务端未提供或为空时不输出"`
	Title             string `json:"title" description:"审批标题"`
	Status            string `json:"status" description:"审批实例到达抄送节点时的状态"`
	CreateTime        int64  `json:"create_time" description:"审批实例创建时间" format:"timestamp_ms"`
	CCTime            *int64 `json:"cc_time,omitempty" description:"审批抄送时间，来自 payload.body.ccTime；服务端未提供或为 null 时不输出" format:"timestamp_ms"`
	EventTime         int64  `json:"event_time" description:"审批抄送事件业务时间" format:"timestamp_ms"`
}

type OAApprovalInstanceTerminatedOutput struct {
	Type              string `json:"type" description:"事件类型，固定为当前 event_key"`
	EventID           string `json:"event_id" description:"事件 ID，可用于去重"`
	Timestamp         int64  `json:"timestamp" description:"事件发生时间戳" format:"timestamp_ms"`
	SubscribeID       string `json:"subscribe_id" description:"订阅 ID"`
	ProcessInstanceID string `json:"process_instance_id" description:"审批实例 ID"`
	ProcessCode       string `json:"process_code" description:"审批流程模板编码"`
	StaffID           string `json:"staff_id,omitempty" description:"审批事件的 staffId，来自 payload.body.staffId；服务端未提供或为空时不输出"`
	ActivityID        string `json:"activity_id,omitempty" description:"审批事件的 activityId，来自 payload.body.activityId；服务端未提供或为空时不输出"`
	CorpID            string `json:"corp_id,omitempty" description:"审批事件的企业 ID，来自 payload.body.corpId；服务端未提供或为空时不输出"`
	BusinessID        string `json:"business_id,omitempty" description:"审批业务编号，来自 payload.body.businessId；服务端未提供或为空时不输出"`
	Title             string `json:"title" description:"审批标题"`
	Status            string `json:"status" description:"审批实例状态"`
	CreateTime        int64  `json:"create_time" description:"审批实例创建时间" format:"timestamp_ms"`
	FinishTime        int64  `json:"finish_time" description:"审批实例终止时间" format:"timestamp_ms"`
	EventTime         int64  `json:"event_time" description:"审批实例终止事件业务时间" format:"timestamp_ms"`
}

type OAApprovalInstanceFinishedOutput struct {
	Type              string `json:"type" description:"事件类型，固定为当前 event_key"`
	EventID           string `json:"event_id" description:"事件 ID，可用于去重"`
	Timestamp         int64  `json:"timestamp" description:"事件发生时间戳" format:"timestamp_ms"`
	SubscribeID       string `json:"subscribe_id" description:"订阅 ID"`
	ProcessInstanceID string `json:"process_instance_id" description:"审批实例 ID"`
	ProcessCode       string `json:"process_code" description:"审批流程模板编码"`
	StaffID           string `json:"staff_id,omitempty" description:"审批事件的 staffId，来自 payload.body.staffId；服务端未提供或为空时不输出"`
	ActivityID        string `json:"activity_id,omitempty" description:"审批事件的 activityId，来自 payload.body.activityId；服务端未提供或为空时不输出"`
	CorpID            string `json:"corp_id,omitempty" description:"审批事件的企业 ID，来自 payload.body.corpId；服务端未提供或为空时不输出"`
	BusinessID        string `json:"business_id,omitempty" description:"审批业务编号，来自 payload.body.businessId；服务端未提供或为空时不输出"`
	Title             string `json:"title" description:"审批标题"`
	Status            string `json:"status" description:"审批实例状态"`
	Result            string `json:"result" description:"审批实例处理结果，值以服务端实际推送为准"`
	CreateTime        int64  `json:"create_time" description:"审批实例创建时间" format:"timestamp_ms"`
	FinishTime        int64  `json:"finish_time" description:"审批实例完成时间" format:"timestamp_ms"`
	EventTime         int64  `json:"event_time" description:"审批实例事件业务时间" format:"timestamp_ms"`
}

// VoIPCallReceiveInviteOutput is the stable business-facing output emitted
// when the current user receives a VoIP call invitation. BizID is preserved
// because it is the business event's retry-stable deduplication key.
type VoIPCallReceiveInviteOutput struct {
	Type                 string `json:"type" description:"事件类型，固定为当前 event_key"`
	EventID              string `json:"event_id" description:"transport 事件 ID，可用于传输层去重"`
	Timestamp            int64  `json:"timestamp" description:"事件发生时间戳" format:"timestamp_ms"`
	SubscribeID          string `json:"subscribe_id" description:"订阅 ID"`
	BizID                string `json:"biz_id" description:"业务事件唯一 ID；同一事件重试时保持不变，可用于业务去重"`
	CorpID               string `json:"corp_id" description:"事件所属组织的 corpId"`
	CallID               string `json:"call_id" description:"通话会话 ID"`
	CallerUID            string `json:"caller_uid" description:"主叫用户标识；读取上游 callerUserId，并按字符串保留原值"`
	CallerCorpID         string `json:"caller_corp_id" description:"主叫用户所属组织 corpId"`
	CallerOpenDingTalkID string `json:"caller_open_dingtalk_id,omitempty" description:"主叫的 openDingTalkId（订阅者视角的定向加密 ID，D 前缀）；服务端未提供时不输出"`
	CalleeUID            string `json:"callee_uid" description:"被叫用户标识，按上游协议保留字符串原值"`
	CalleeCorpID         string `json:"callee_corp_id" description:"被叫用户所属组织 corpId"`
	CallType             string `json:"call_type" description:"通话类型；值以服务端实际推送为准"`
	RoomID               string `json:"room_id" description:"会议房间 ID"`
	SDKAppID             string `json:"sdk_app_id,omitempty" description:"MeetingSDK appId，与动态 sdkToken 配对使用"`
	SDKExpireTime        int64  `json:"sdk_expire_time,omitempty" description:"MeetingSDK sdkToken 过期时间，Unix 秒"`
	SDKToken             string `json:"sdk_token,omitempty" description:"MeetingSDK 动态凭证；仅显式 --include-voip-sdk-token 时输出"`
	CreateTime           int64  `json:"create_time" description:"通话邀请创建时间" format:"timestamp_ms"`
	EventTime            int64  `json:"event_time" description:"通话邀请事件业务时间" format:"timestamp_ms"`
}

const VoIPSDKTokenHeader = "X-Mozi-Agent-Sdk-Token"

// ProjectionOptions controls explicitly reviewed additions to personal-event
// output. Sensitive VoIP credentials stay excluded unless the caller opts in.
type ProjectionOptions struct {
	IncludeVoIPSDKToken bool
}

type TodoTaskCreatedOutput struct {
	Type            string   `json:"type" description:"事件类型，固定为当前 event_key"`
	EventID         string   `json:"event_id" description:"事件 ID，可用于去重"`
	Timestamp       int64    `json:"timestamp" description:"事件发生时间戳" format:"timestamp_ms"`
	SubscribeID     string   `json:"subscribe_id" description:"订阅 ID"`
	TaskID          string   `json:"task_id" description:"待办任务 ID"`
	Subject         string   `json:"subject" description:"待办标题"`
	CreatorID       string   `json:"creator_id" description:"创建者 staffId"`
	ExecutorIDs     []string `json:"executor_ids" description:"执行者 staffId 列表"`
	ParticipantIDs  []string `json:"participant_ids" description:"参与者 staffId 列表"`
	Priority        int64    `json:"priority" description:"待办优先级"`
	StatusStage     int64    `json:"status_stage" description:"状态阶段：0 未开始、1 进行中、2 正常完成、3 异常完成"`
	PlanStartDate   *int64   `json:"plan_start_date,omitempty" description:"计划开始时间" format:"timestamp_ms"`
	PlanFinishDate  *int64   `json:"plan_finish_date,omitempty" description:"计划结束时间" format:"timestamp_ms"`
	StartDate       *int64   `json:"start_date,omitempty" description:"实际开始时间" format:"timestamp_ms"`
	FinishDate      *int64   `json:"finish_date,omitempty" description:"实际结束时间" format:"timestamp_ms"`
	Description     string   `json:"description" description:"待办描述"`
	Source          string   `json:"source" description:"待办来源"`
	SourceID        string   `json:"source_id" description:"来源业务 ID"`
	BizTag          string   `json:"biz_tag" description:"业务标识"`
	ParentID        *string  `json:"parent_id,omitempty" description:"父任务 ID"`
	IsMultiExecutor bool     `json:"is_multi_executor" description:"是否多执行者待办"`
	SceneType       string   `json:"scene_type" description:"待办场景类型"`
	CreateTime      int64    `json:"create_time" description:"待办创建时间" format:"timestamp_ms"`
}

type TodoTaskUpdatedOutput struct {
	Type            string   `json:"type" description:"事件类型，固定为当前 event_key"`
	EventID         string   `json:"event_id" description:"事件 ID，可用于去重"`
	Timestamp       int64    `json:"timestamp" description:"事件发生时间戳" format:"timestamp_ms"`
	SubscribeID     string   `json:"subscribe_id" description:"订阅 ID"`
	TaskID          string   `json:"task_id" description:"待办任务 ID"`
	Subject         string   `json:"subject" description:"待办标题"`
	CreatorID       string   `json:"creator_id" description:"创建者 staffId"`
	ExecutorIDs     []string `json:"executor_ids" description:"执行者 staffId 列表"`
	ParticipantIDs  []string `json:"participant_ids" description:"参与者 staffId 列表"`
	Priority        int64    `json:"priority" description:"待办优先级"`
	StatusStage     int64    `json:"status_stage" description:"新状态阶段：0 未开始、1 进行中、2 正常完成、3 异常完成"`
	OldStatusStage  int64    `json:"old_status_stage" description:"更新前状态阶段"`
	PlanStartDate   *int64   `json:"plan_start_date,omitempty" description:"计划开始时间" format:"timestamp_ms"`
	PlanFinishDate  *int64   `json:"plan_finish_date,omitempty" description:"计划结束时间" format:"timestamp_ms"`
	StartDate       *int64   `json:"start_date,omitempty" description:"实际开始时间" format:"timestamp_ms"`
	FinishDate      *int64   `json:"finish_date,omitempty" description:"实际结束时间" format:"timestamp_ms"`
	Description     string   `json:"description" description:"待办描述"`
	Source          string   `json:"source" description:"待办来源"`
	SourceID        string   `json:"source_id" description:"来源业务 ID"`
	BizTag          string   `json:"biz_tag" description:"业务标识"`
	ParentID        *string  `json:"parent_id,omitempty" description:"父任务 ID"`
	IsMultiExecutor bool     `json:"is_multi_executor" description:"是否多执行者待办"`
	SceneType       string   `json:"scene_type" description:"待办场景类型"`
	CreateTime      int64    `json:"create_time" description:"待办创建时间" format:"timestamp_ms"`
	UpdateTime      int64    `json:"update_time" description:"待办更新时间" format:"timestamp_ms"`
}

type TodoTaskDeletedOutput struct {
	Type        string `json:"type" description:"事件类型，固定为当前 event_key"`
	EventID     string `json:"event_id" description:"事件 ID，可用于去重"`
	Timestamp   int64  `json:"timestamp" description:"事件发生时间戳" format:"timestamp_ms"`
	SubscribeID string `json:"subscribe_id" description:"订阅 ID"`
	TaskID      string `json:"task_id" description:"待办任务 ID"`
	Subject     string `json:"subject" description:"被删除的待办标题"`
	CreatorID   string `json:"creator_id" description:"创建者 staffId"`
	CreateTime  int64  `json:"create_time" description:"待办创建时间" format:"timestamp_ms"`
	DeleteTime  int64  `json:"delete_time" description:"待办删除时间" format:"timestamp_ms"`
}

type GroupMemberEventOutput struct {
	Type                   string                   `json:"type" description:"事件类型，固定为当前 event_key"`
	EventID                string                   `json:"event_id" description:"事件 ID，可用于去重"`
	Timestamp              int64                    `json:"timestamp" description:"事件发生时间戳" format:"timestamp_ms"`
	SubscribeID            string                   `json:"subscribe_id" description:"订阅 ID"`
	ConversationID         string                   `json:"conversation_id" description:"发生成员变更的群会话 ID" format:"open_conversation_id"`
	Operator               string                   `json:"operator" description:"执行成员变更操作的用户展示名，系统操作或成员自行退出时可能为空"`
	OperatorOpenDingTalkID string                   `json:"operator_open_dingtalk_id" description:"执行成员变更操作的用户开放 ID，系统操作或成员自行退出时可能为空" format:"open_dingtalk_id"`
	Members                []GroupMemberEventMember `json:"members" description:"本次加入或退出的成员列表"`
	EventTime              int64                    `json:"event_time" description:"群成员变更事件时间戳" format:"timestamp_ms"`
}

type GroupMemberEventMember struct {
	Nick           string `json:"nick" description:"成员展示名"`
	OpenDingTalkID string `json:"open_dingtalk_id" description:"成员开放 ID" format:"open_dingtalk_id"`
}

type personalEventData struct {
	EventID              string          `json:"eventId"`
	EventKey             string          `json:"eventKey"`
	OccurredAtMS         int64           `json:"occurredAtMs"`
	SubID                string          `json:"subId"`
	PayloadSchemaVersion string          `json:"payloadSchemaVersion"`
	Payload              json.RawMessage `json:"payload"`
}

var marshalPersonalTransportData = json.Marshal

// ProjectTransportOutput preserves the transport envelope used by the default
// non-flatten output mode while removing sensitive VoIP invitation fields and
// validating/re-encoding the public AI table body without internal routing data.
// Callers that explicitly opt into raw debugging bypass this projector.
func ProjectTransportOutput(ev transport.Event) (any, error) {
	return ProjectTransportOutputWithOptions(ev, ProjectionOptions{})
}

// ProjectTransportOutputWithOptions preserves the transport envelope while
// applying the VoIP and meeting sensitive-field disclosure policies.
func ProjectTransportOutputWithOptions(ev transport.Event, options ProjectionOptions) (any, error) {
	data, err := decodePersonalEventData(ev.Data)
	if err != nil {
		if isAITableEvent(ev.EventType) || isAITableRawEventData(ev.Data) {
			return aitableProjectionFailure(ev, "invalid_event_data")
		}
		if isVoIPEvent(ev.EventType) || IsMeetingEvent(ev.EventType) {
			return baseEventOutput{
				Type:        ev.EventType,
				EventID:     ev.EventID,
				Timestamp:   ev.EventBornTime,
				SubscribeID: ev.SubscribeID,
			}, fmt.Errorf("decode personal event data for safe transport output: %w", err)
		}
		return ev, nil
	}

	if isAITableOutputEvent(ev.EventType, data) {
		return projectAITableOutput(ev, data, false)
	}
	voip := isVoIPEvent(ev.EventType) || isVoIPEvent(data.EventKey)
	meeting := !voip && (IsMeetingEvent(ev.EventType) || IsMeetingEvent(data.EventKey))
	if !voip && !meeting {
		return ev, nil
	}

	kind := "VoIP"
	var sanitizedPayload json.RawMessage
	if voip {
		sanitizedPayload, err = redactVoIPSensitiveFields(data.Payload, options.IncludeVoIPSDKToken)
	} else {
		kind = "meeting"
		sanitizedPayload, err = redactMeetingTransportPayload(data.Payload)
	}
	if err != nil {
		return baseEventOutput{
			Type:        firstNonEmptyOutput(ev.EventType, data.EventKey),
			EventID:     firstNonEmptyOutput(data.EventID, ev.EventID),
			Timestamp:   firstNonZeroOutput(data.OccurredAtMS, ev.EventBornTime),
			SubscribeID: firstNonEmptyOutput(ev.SubscribeID, data.SubID),
		}, fmt.Errorf("redact personal %s payload for safe transport output: %w", kind, err)
	}
	data.Payload = sanitizedPayload
	encoded, err := marshalPersonalTransportData(data)
	if err != nil {
		return baseEventOutput{
			Type:        firstNonEmptyOutput(ev.EventType, data.EventKey),
			EventID:     firstNonEmptyOutput(data.EventID, ev.EventID),
			Timestamp:   firstNonZeroOutput(data.OccurredAtMS, ev.EventBornTime),
			SubscribeID: firstNonEmptyOutput(ev.SubscribeID, data.SubID),
		}, fmt.Errorf("encode redacted personal %s transport data: %w", kind, err)
	}

	safe := ev
	safe.Data = string(encoded)
	if meeting || !options.IncludeVoIPSDKToken {
		safe.Headers = removeHeaderEqualFold(ev.Headers, VoIPSDKTokenHeader)
	}
	return safe, nil
}

func removeHeaderEqualFold(headers map[string]string, name string) map[string]string {
	if len(headers) == 0 {
		return headers
	}
	result := make(map[string]string, len(headers))
	for key, value := range headers {
		if strings.EqualFold(strings.TrimSpace(key), name) {
			continue
		}
		result[key] = value
	}
	return result
}

func headerValueEqualFold(headers map[string]string, name string) string {
	for key, value := range headers {
		if strings.EqualFold(strings.TrimSpace(key), name) {
			return value
		}
	}
	return ""
}

func redactVoIPSensitiveFields(raw json.RawMessage, includeSDKToken bool) (json.RawMessage, error) {
	return redactSensitivePayloadFields(raw, false, func(normalized string) bool {
		return normalized == "roomcode" || (normalized == "sdktoken" && !includeSDKToken)
	})
}

func redactSensitivePayloadFields(raw json.RawMessage, allowNestedNull bool, shouldDrop func(normalizedKey string) bool) (json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, fmt.Errorf("payload is missing")
	}
	return redactPayloadJSONValue(trimmed, allowNestedNull, shouldDrop)
}

func redactPayloadJSONValue(trimmed json.RawMessage, allowNestedNull bool, shouldDrop func(normalizedKey string) bool) (json.RawMessage, error) {
	trimmed = bytes.TrimSpace(trimmed)
	if len(trimmed) == 0 || (!allowNestedNull && bytes.Equal(trimmed, []byte("null"))) {
		return nil, fmt.Errorf("payload is missing")
	}

	switch trimmed[0] {
	case '{':
		var object map[string]json.RawMessage
		if err := json.Unmarshal(trimmed, &object); err != nil {
			return nil, err
		}
		for key, value := range object {
			normalized := strings.NewReplacer("_", "", "-", "").Replace(strings.ToLower(key))
			if shouldDrop(normalized) {
				delete(object, key)
				continue
			}
			redacted, err := redactPayloadJSONValue(value, allowNestedNull, shouldDrop)
			if err != nil {
				return nil, err
			}
			object[key] = redacted
		}
		return json.Marshal(object)
	case '[':
		var values []json.RawMessage
		if err := json.Unmarshal(trimmed, &values); err != nil {
			return nil, err
		}
		for i, value := range values {
			redacted, err := redactPayloadJSONValue(value, allowNestedNull, shouldDrop)
			if err != nil {
				return nil, err
			}
			values[i] = redacted
		}
		return json.Marshal(values)
	default:
		if !json.Valid(trimmed) {
			return nil, fmt.Errorf("invalid JSON value")
		}
		return append(json.RawMessage(nil), trimmed...), nil
	}
}

func firstNonZeroOutput(values ...int64) int64 {
	for _, value := range values {
		if value != 0 {
			return value
		}
	}
	return 0
}

type personalMessagePayload struct {
	EventTime int64 `json:"event_time"`
	Body      struct {
		CreateTime           string                   `json:"createTime"`
		Sender               string                   `json:"sender"`
		OpenMessageID        string                   `json:"openMessageId"`
		SenderOpenDingTalkID string                   `json:"senderOpenDingTalkId"`
		OpenConversationID   string                   `json:"openConversationId"`
		Content              string                   `json:"content"`
		QuotedMessage        *personalMessageContext  `json:"quotedMessage"`
		ForwardMessages      []personalMessageContext `json:"forwardMessages"`
	} `json:"body"`
}

type personalMessageContext struct {
	CreateTime           string `json:"createTime"`
	Sender               string `json:"sender"`
	OpenMessageID        string `json:"openMessageId"`
	SenderOpenDingTalkID string `json:"senderOpenDingTalkId"`
	OpenConversationID   string `json:"openConversationId"`
	Content              string `json:"content"`
}

type personalReadPayload struct {
	EventTime int64 `json:"event_time"`
	Body      struct {
		MessageID            string `json:"openMessageId"`
		ConversationID       string `json:"openConversationId"`
		Reader               string `json:"reader"`
		ReaderOpenDingTalkID string `json:"readerOpenDingTalkId"`
		Sender               string `json:"sender"`
		SenderOpenDingTalkID string `json:"senderOpenDingTalkId"`
		ReadTime             string `json:"msgReadTime"`
	} `json:"body"`
}

type personalRecallPayload struct {
	EventTime int64 `json:"event_time"`
	Body      struct {
		MessageID              string `json:"openMessageId"`
		ConversationID         string `json:"openConversationId"`
		Recaller               string `json:"recaller"`
		RecallerOpenDingTalkID string `json:"recallerOpenDingTalkId"`
		Sender                 string `json:"sender"`
		SenderOpenDingTalkID   string `json:"senderOpenDingTalkId"`
		RecallTime             string `json:"msgRecallTime"`
	} `json:"body"`
}

type personalReactionPayload struct {
	EventTime int64                `json:"event_time"`
	Body      personalReactionBody `json:"body"`
}

type personalReactionBody struct {
	MessageID              string `json:"openSourceMessageId"`
	ConversationID         string `json:"openConversationId"`
	Operator               string `json:"oper"`
	OperatorOpenDingTalkID string `json:"-"`
	ReactionName           string `json:"emotionName"`
	ReactionText           string `json:"emotionText"`
	OperationType          string `json:"operateType"`
	OperationTime          string `json:"operateTime"`
	Sender                 string `json:"sender"`
	SenderOpenDingTalkID   string `json:"senderOpenDingTalkId"`
}

type personalGroupMemberPayload struct {
	EventTime int64                   `json:"event_time"`
	Body      personalGroupMemberBody `json:"body"`
}

type personalGroupMemberBody struct {
	ConversationID         string                      `json:"openConversationId"`
	Operator               string                      `json:"operNick"`
	OperatorOpenDingTalkID string                      `json:"-"`
	Members                []personalGroupMemberRecord `json:"members"`
}

type personalGroupMemberRecord struct {
	Nick           string `json:"nick"`
	OpenDingTalkID string `json:"openDingTalkId"`
}

type personalOAApprovalPayload struct {
	EventTime int64                  `json:"event_time"`
	Body      personalOAApprovalBody `json:"body"`
}

type personalOAApprovalBody struct {
	ProcessInstanceID string `json:"processInstanceId"`
	ProcessCode       string `json:"processCode"`
	TaskID            string `json:"taskId"`
	StaffID           string `json:"staffId"`
	ActivityID        string `json:"activityId"`
	CorpID            string `json:"corpId"`
	BusinessID        string `json:"businessId"`
	CCTime            *int64 `json:"ccTime"`
	Title             string `json:"title"`
	Status            string `json:"status"`
	Result            string `json:"result"`
	CreateTime        int64  `json:"createTime"`
	FinishTime        int64  `json:"finishTime"`
}

type personalVoIPCallReceiveInvitePayload struct {
	BizID     string                            `json:"bizid"`
	EventTime int64                             `json:"event_time"`
	CorpID    string                            `json:"corpid"`
	Body      personalVoIPCallReceiveInviteBody `json:"body"`
}

type personalVoIPCallReceiveInviteBody struct {
	CallID               string              `json:"callId"`
	CallerUserID         voIPUserIdentifier  `json:"callerUserId"`
	LegacyCallerUID      voIPUserIdentifier  `json:"callerUid"`
	CallerCorpID         string              `json:"callerCorpId"`
	CallerOpenDingTalkID string              `json:"callerOpenDingTalkId"`
	CalleeUID            voIPUserIdentifier  `json:"calleeUid"`
	CalleeCorpID         string              `json:"calleeCorpId"`
	CallType             string              `json:"callType"`
	RoomID               string              `json:"roomId"`
	SDKAuth              personalVoIPSDKAuth `json:"sdkAuth"`
	CreateTime           int64               `json:"createTime"`
}

type personalVoIPSDKAuth struct {
	AppID      string `json:"appId"`
	ExpireTime int64  `json:"expireTime"`
	SDKToken   string `json:"sdkToken"`
}

// voIPUserIdentifier preserves the String contract introduced by the VoIP
// provider while accepting legacy Long payloads during a rolling deployment.
// The stable flattened output is always a string.
type voIPUserIdentifier string

func (id *voIPUserIdentifier) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err == nil {
		*id = voIPUserIdentifier(value)
		return nil
	}

	var legacy int64
	if err := json.Unmarshal(data, &legacy); err != nil {
		return fmt.Errorf("VoIP user identifier must be a string or legacy integer: %w", err)
	}
	*id = voIPUserIdentifier(strconv.FormatInt(legacy, 10))
	return nil
}

type personalTodoPayload struct {
	Body personalTodoBody `json:"body"`
}

type personalTodoBody struct {
	TaskID          string   `json:"taskId"`
	Subject         string   `json:"subject"`
	CreatorID       string   `json:"creatorId"`
	ExecutorIDs     []string `json:"executorIds"`
	ParticipantIDs  []string `json:"participantIds"`
	Priority        int64    `json:"priority"`
	StatusStage     int64    `json:"statusStage"`
	OldStatusStage  int64    `json:"oldStatusStage"`
	PlanStartDate   *int64   `json:"planStartDate"`
	PlanFinishDate  *int64   `json:"planFinishDate"`
	StartDate       *int64   `json:"startDate"`
	FinishDate      *int64   `json:"finishDate"`
	Description     string   `json:"description"`
	Source          string   `json:"source"`
	SourceID        string   `json:"sourceId"`
	BizTag          string   `json:"bizTag"`
	ParentID        *string  `json:"parentId"`
	IsMultiExecutor bool     `json:"isMultiExecutor"`
	SceneType       string   `json:"sceneType"`
	CreateTime      int64    `json:"createTime"`
	UpdateTime      int64    `json:"updateTime"`
	DeleteTime      int64    `json:"deleteTime"`
}

func (b *personalReactionBody) UnmarshalJSON(data []byte) error {
	// encoding/json otherwise falls back to case-insensitive field matching.
	// Read this protocol field from a map so only operOpenDingtalkId is accepted.
	type bodyAlias personalReactionBody
	var decoded bodyAlias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if raw, ok := fields["operOpenDingtalkId"]; ok {
		if err := json.Unmarshal(raw, &decoded.OperatorOpenDingTalkID); err != nil {
			return fmt.Errorf("decode operOpenDingtalkId: %w", err)
		}
	}

	*b = personalReactionBody(decoded)
	return nil
}

func (b *personalGroupMemberBody) UnmarshalJSON(data []byte) error {
	// Keep the protocol spelling strict: encoding/json would otherwise accept
	// operOpenDingTalkId through case-insensitive fallback matching.
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}

	type bodyAlias personalGroupMemberBody
	var decoded bodyAlias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	if raw, ok := fields["operOpenDingtalkId"]; ok {
		if err := json.Unmarshal(raw, &decoded.OperatorOpenDingTalkID); err != nil {
			return fmt.Errorf("decode operOpenDingtalkId: %w", err)
		}
	}

	*b = personalGroupMemberBody(decoded)
	return nil
}

// ProjectOutput converts the transport envelope into the stable personal
// event output. On malformed VoIP, calendar, card, meeting, AI table or YiDA data it returns a safe typed output
// so sensitive transport fields cannot leak through the projection fallback;
// legacy event families keep their original-envelope fallback behavior.
func ProjectOutput(ev transport.Event) (any, error) {
	return ProjectOutputWithOptions(ev, ProjectionOptions{})
}

// ProjectOutputWithOptions converts the transport envelope while exposing
// sensitive VoIP credentials only after an explicit caller opt-in.
func ProjectOutputWithOptions(ev transport.Event, options ProjectionOptions) (any, error) {
	data, err := decodePersonalEventData(ev.Data)
	if err != nil {
		if isYidaEvent(ev.EventType) {
			return yidaProjectionError(baseEventOutput{
				Type: ev.EventType, EventID: ev.EventID, Timestamp: ev.EventBornTime, SubscribeID: ev.SubscribeID,
			}, "invalid_data")
		}
		if isAITableEvent(ev.EventType) || isAITableRawEventData(ev.Data) {
			return aitableProjectionFailure(ev, "invalid_event_data")
		}
		if isVoIPEvent(ev.EventType) || ev.EventType == EventCalendarEventChanged || ev.EventType == EventMailMessageCreated {
			return baseEventOutput{
				Type:        ev.EventType,
				EventID:     ev.EventID,
				Timestamp:   ev.EventBornTime,
				SubscribeID: ev.SubscribeID,
			}, fmt.Errorf("decode personal event data: %w", err)
		}
		if isCardActionEvent(ev.EventType) {
			return CardActionEventOutput{
				Type:        ev.EventType,
				EventID:     ev.EventID,
				Timestamp:   ev.EventBornTime,
				SubscribeID: ev.SubscribeID,
				Payload:     map[string]any{},
			}, fmt.Errorf("decode personal event data: %w", err)
		}
		if IsMeetingEvent(ev.EventType) {
			output, _ := meetingProjectionError(baseEventOutput{
				Type:        ev.EventType,
				EventID:     ev.EventID,
				Timestamp:   ev.EventBornTime,
				SubscribeID: ev.SubscribeID,
			}, "", meetingErrInvalidData)
			return output, fmt.Errorf("decode personal event data: %w", err)
		}
		if IsDriveNodeEvent(ev.EventType) {
			output, _ := driveProjectionError(baseEventOutput{
				Type:        ev.EventType,
				EventID:     ev.EventID,
				Timestamp:   ev.EventBornTime,
				SubscribeID: ev.SubscribeID,
			}, "", driveErrInvalidData)
			return output, fmt.Errorf("decode personal event data: %w", err)
		}
		return ev, fmt.Errorf("decode personal event data: %w", err)
	}

	eventType := firstNonEmptyOutput(ev.EventType, data.EventKey)
	eventID := firstNonEmptyOutput(data.EventID, ev.EventID)
	timestamp := data.OccurredAtMS
	if timestamp == 0 {
		timestamp = ev.EventBornTime
	}
	subscribeID := firstNonEmptyOutput(ev.SubscribeID, data.SubID)
	base := baseEventOutput{
		Type:        eventType,
		EventID:     eventID,
		Timestamp:   timestamp,
		SubscribeID: subscribeID,
	}
	if isYidaEvent(ev.EventType) || isYidaEvent(data.EventKey) {
		if ev.EventType != "" && data.EventKey != "" && ev.EventType != data.EventKey {
			if !isYidaEvent(base.Type) {
				base.Type = data.EventKey
			}
			return yidaProjectionError(base, "event_key_mismatch")
		}
		return projectYidaEvent(base, data.Payload)
	}
	if isAITableOutputEvent(ev.EventType, data) {
		return projectAITableOutput(ev, data, true)
	}

	if isMessageReceiveEvent(eventType) {
		var payload personalMessagePayload
		if err := decodeRequiredPayload(data.Payload, &payload); err != nil {
			return ev, fmt.Errorf("decode personal message payload: %w", err)
		}
		var quotedMessage *MessageEventContext
		if payload.Body.QuotedMessage != nil {
			projected := projectMessageEventContext(*payload.Body.QuotedMessage)
			quotedMessage = &projected
		}
		var forwardMessages []MessageEventContext
		if len(payload.Body.ForwardMessages) > 0 {
			forwardMessages = make([]MessageEventContext, 0, len(payload.Body.ForwardMessages))
			for _, message := range payload.Body.ForwardMessages {
				forwardMessages = append(forwardMessages, projectMessageEventContext(message))
			}
		}
		return MessageEventOutput{
			Type:                 eventType,
			EventID:              eventID,
			Timestamp:            timestamp,
			SubscribeID:          subscribeID,
			MessageID:            payload.Body.OpenMessageID,
			ConversationID:       payload.Body.OpenConversationID,
			Sender:               payload.Body.Sender,
			SenderOpenDingTalkID: payload.Body.SenderOpenDingTalkID,
			Content:              payload.Body.Content,
			CreateTime:           payload.Body.CreateTime,
			EventTime:            payload.EventTime,
			QuotedMessage:        quotedMessage,
			ForwardMessages:      forwardMessages,
		}, nil
	}

	switch {
	case eventType == EventMailMessageCreated:
		return projectMailEvent(base, data.Payload)
	case eventType == EventCalendarEventChanged:
		return projectCalendarEvent(base, data.Payload)
	case isMinutesEvent(eventType):
		return projectMinutesEvent(ev, base, data.Payload)
	case IsMeetingEvent(eventType):
		return projectMeetingEvent(base, data.Payload)
	case IsDriveNodeEvent(eventType):
		return projectDriveNodeEvent(base, data.Payload)
	case isReadEvent(eventType):
		return projectReadEvent(ev, base, data.Payload)
	case isRecallEvent(eventType):
		return projectRecallEvent(ev, base, data.Payload)
	case isReactionEvent(eventType):
		return projectReactionEvent(ev, base, data.Payload)
	case isGroupMemberEvent(eventType):
		return projectGroupMemberEvent(ev, base, data.Payload)
	case isGroupLifecycleEvent(eventType):
		payload, err := decodeConservativePayload(data.Payload)
		if err != nil {
			return ev, fmt.Errorf("decode personal group lifecycle payload: %w", err)
		}
		return GroupLifecycleEventOutput{
			Type:        base.Type,
			EventID:     base.EventID,
			Timestamp:   base.Timestamp,
			SubscribeID: base.SubscribeID,
			Payload:     payload,
		}, nil
	case isCardActionEvent(eventType):
		payload, err := decodeConservativePayload(data.Payload)
		if err != nil {
			return CardActionEventOutput{
				Type:        base.Type,
				EventID:     base.EventID,
				Timestamp:   base.Timestamp,
				SubscribeID: base.SubscribeID,
				Payload:     map[string]any{},
			}, fmt.Errorf("decode personal card action payload: %w", err)
		}
		return CardActionEventOutput{
			Type:        base.Type,
			EventID:     base.EventID,
			Timestamp:   base.Timestamp,
			SubscribeID: base.SubscribeID,
			Payload:     payload,
		}, nil
	case isOAEvent(eventType):
		return projectOAApprovalEvent(ev, base, data.Payload)
	case isVoIPEvent(eventType):
		return projectVoIPCallReceiveInviteEvent(base, data.Payload, ev.Headers, options)
	case isTodoEvent(eventType):
		return projectTodoEvent(ev, base, data.Payload)
	case isFriendRequestReceivedEvent(eventType):
		return projectFriendRequestReceivedEvent(ev, base, data.Payload)
	case isFriendAddedEvent(eventType):
		return projectFriendAddedEvent(ev, base, data.Payload)
	case eventType == EventContactEmpModify:
		return projectContactEmpChangeEvent(ev, base, data.Payload)
	case eventType == EventXiaodingTaskAvailable:
		return projectXiaodingTaskAvailableEvent(ev, base, data.Payload)
	default:
		if _, ok := Lookup(eventType); !ok || eventType == EventLocal {
			// Application events, future official events, and local events
			// keep the business payload
			// verbatim under the payload key, matching the jq_root_path
			// ".payload" published by the event schema document.
			return AppEventOutput{
				Type:                 eventType,
				EventID:              eventID,
				Timestamp:            timestamp,
				SubscribeID:          subscribeID,
				PayloadSchemaVersion: strings.TrimSpace(data.PayloadSchemaVersion),
				Payload:              data.Payload,
			}, nil
		}
		return ev, fmt.Errorf("unsupported personal event type %q", eventType)
	}
}

func projectVoIPCallReceiveInviteEvent(base baseEventOutput, raw json.RawMessage, headers map[string]string, options ProjectionOptions) (any, error) {
	var payload personalVoIPCallReceiveInvitePayload
	if err := decodeRequiredPayload(raw, &payload); err != nil {
		return base, fmt.Errorf("decode personal VoIP payload: %w", err)
	}
	if strings.TrimSpace(payload.BizID) == "" {
		return base, fmt.Errorf("decode personal VoIP payload: bizid is required")
	}

	callerUID := string(payload.Body.CallerUserID)
	if strings.TrimSpace(callerUID) == "" {
		callerUID = string(payload.Body.LegacyCallerUID)
	}
	output := VoIPCallReceiveInviteOutput{
		Type:                 base.Type,
		EventID:              base.EventID,
		Timestamp:            base.Timestamp,
		SubscribeID:          base.SubscribeID,
		BizID:                payload.BizID,
		CorpID:               payload.CorpID,
		CallID:               payload.Body.CallID,
		CallerUID:            callerUID,
		CallerCorpID:         payload.Body.CallerCorpID,
		CallerOpenDingTalkID: payload.Body.CallerOpenDingTalkID,
		CalleeUID:            string(payload.Body.CalleeUID),
		CalleeCorpID:         payload.Body.CalleeCorpID,
		CallType:             payload.Body.CallType,
		RoomID:               payload.Body.RoomID,
		SDKAppID:             payload.Body.SDKAuth.AppID,
		SDKExpireTime:        payload.Body.SDKAuth.ExpireTime,
		CreateTime:           payload.Body.CreateTime,
		EventTime:            payload.EventTime,
	}
	if options.IncludeVoIPSDKToken {
		output.SDKToken = payload.Body.SDKAuth.SDKToken
		if strings.TrimSpace(output.SDKToken) == "" {
			output.SDKToken = headerValueEqualFold(headers, VoIPSDKTokenHeader)
		}
	}
	return output, nil
}

func projectTodoEvent(ev transport.Event, base baseEventOutput, raw json.RawMessage) (any, error) {
	var payload personalTodoPayload
	if err := decodeRequiredPayload(raw, &payload); err != nil {
		return ev, fmt.Errorf("decode personal Todo payload: %w", err)
	}
	if strings.TrimSpace(payload.Body.TaskID) == "" {
		return ev, fmt.Errorf("decode personal Todo payload: taskId is required")
	}

	switch base.Type {
	case EventTodoTaskCreated:
		return TodoTaskCreatedOutput{
			Type:            base.Type,
			EventID:         base.EventID,
			Timestamp:       base.Timestamp,
			SubscribeID:     base.SubscribeID,
			TaskID:          payload.Body.TaskID,
			Subject:         payload.Body.Subject,
			CreatorID:       payload.Body.CreatorID,
			ExecutorIDs:     payload.Body.ExecutorIDs,
			ParticipantIDs:  payload.Body.ParticipantIDs,
			Priority:        payload.Body.Priority,
			StatusStage:     payload.Body.StatusStage,
			PlanStartDate:   payload.Body.PlanStartDate,
			PlanFinishDate:  payload.Body.PlanFinishDate,
			StartDate:       payload.Body.StartDate,
			FinishDate:      payload.Body.FinishDate,
			Description:     payload.Body.Description,
			Source:          payload.Body.Source,
			SourceID:        payload.Body.SourceID,
			BizTag:          payload.Body.BizTag,
			ParentID:        payload.Body.ParentID,
			IsMultiExecutor: payload.Body.IsMultiExecutor,
			SceneType:       payload.Body.SceneType,
			CreateTime:      payload.Body.CreateTime,
		}, nil
	case EventTodoTaskUpdated:
		return TodoTaskUpdatedOutput{
			Type:            base.Type,
			EventID:         base.EventID,
			Timestamp:       base.Timestamp,
			SubscribeID:     base.SubscribeID,
			TaskID:          payload.Body.TaskID,
			Subject:         payload.Body.Subject,
			CreatorID:       payload.Body.CreatorID,
			ExecutorIDs:     payload.Body.ExecutorIDs,
			ParticipantIDs:  payload.Body.ParticipantIDs,
			Priority:        payload.Body.Priority,
			StatusStage:     payload.Body.StatusStage,
			OldStatusStage:  payload.Body.OldStatusStage,
			PlanStartDate:   payload.Body.PlanStartDate,
			PlanFinishDate:  payload.Body.PlanFinishDate,
			StartDate:       payload.Body.StartDate,
			FinishDate:      payload.Body.FinishDate,
			Description:     payload.Body.Description,
			Source:          payload.Body.Source,
			SourceID:        payload.Body.SourceID,
			BizTag:          payload.Body.BizTag,
			ParentID:        payload.Body.ParentID,
			IsMultiExecutor: payload.Body.IsMultiExecutor,
			SceneType:       payload.Body.SceneType,
			CreateTime:      payload.Body.CreateTime,
			UpdateTime:      payload.Body.UpdateTime,
		}, nil
	case EventTodoTaskDeleted:
		return TodoTaskDeletedOutput{
			Type:        base.Type,
			EventID:     base.EventID,
			Timestamp:   base.Timestamp,
			SubscribeID: base.SubscribeID,
			TaskID:      payload.Body.TaskID,
			Subject:     payload.Body.Subject,
			CreatorID:   payload.Body.CreatorID,
			CreateTime:  payload.Body.CreateTime,
			DeleteTime:  payload.Body.DeleteTime,
		}, nil
	default:
		return ev, fmt.Errorf("unsupported personal Todo event type %q", base.Type)
	}
}

func projectFriendRequestReceivedEvent(ev transport.Event, base baseEventOutput, raw json.RawMessage) (any, error) {
	var payload personalFriendRequestReceivedPayload
	if err := decodeRequiredPayload(raw, &payload); err != nil {
		return ev, fmt.Errorf("decode personal friend request received payload: %w", err)
	}
	body := payload.Body
	// Fail closed on missing identity: a friend request without the pairwise
	// openDingTalkIds cannot be routed or answered by the downstream agent.
	if strings.TrimSpace(body.SrcOpenDingTalkID) == "" {
		return ev, fmt.Errorf("decode personal friend request received payload: src_open_dingtalk_id is required")
	}
	if strings.TrimSpace(body.DestOpenDingTalkID) == "" {
		return ev, fmt.Errorf("decode personal friend request received payload: dest_open_dingtalk_id is required")
	}
	return FriendRequestReceivedOutput{
		Type:               base.Type,
		EventID:            base.EventID,
		Timestamp:          base.Timestamp,
		SubscribeID:        base.SubscribeID,
		SrcOpenDingTalkID:  body.SrcOpenDingTalkID,
		SrcName:            body.SrcName,
		DestOpenDingTalkID: body.DestOpenDingTalkID,
		Remark:             body.Remark,
		Source:             body.Source,
		BizType:            body.BizType,
		ApplyTime:          body.ApplyTime,
	}, nil
}

func projectFriendAddedEvent(ev transport.Event, base baseEventOutput, raw json.RawMessage) (any, error) {
	var payload personalFriendAddedPayload
	if err := decodeRequiredPayload(raw, &payload); err != nil {
		return ev, fmt.Errorf("decode personal friend added payload: %w", err)
	}
	body := payload.Body
	// Fail closed on missing identity or an unknown direction: the friend
	// openDingTalkId is the only actionable identity and direction is an
	// enumerated field (active=我发起, passive=对方发起).
	if strings.TrimSpace(body.FriendOpenDingTalkID) == "" {
		return ev, fmt.Errorf("decode personal friend added payload: friend_open_dingtalk_id is required")
	}
	switch body.Direction {
	case "active", "passive":
	default:
		return ev, fmt.Errorf("decode personal friend added payload: direction must be \"active\" or \"passive\", got %q", body.Direction)
	}
	return FriendAddedOutput{
		Type:                 base.Type,
		EventID:              base.EventID,
		Timestamp:            base.Timestamp,
		SubscribeID:          base.SubscribeID,
		FriendOpenDingTalkID: body.FriendOpenDingTalkID,
		FriendName:           body.FriendName,
		EstablishTime:        body.EstablishTime,
		Direction:            body.Direction,
	}, nil
}

func projectContactEmpChangeEvent(ev transport.Event, base baseEventOutput, raw json.RawMessage) (any, error) {
	var payload personalContactEmpChangePayload
	if err := decodeRequiredPayload(raw, &payload); err != nil {
		return ev, fmt.Errorf("decode personal contact emp change payload: %w", err)
	}
	body := payload.Body
	// Fail closed: a delivered change must be attributable (bizid, target
	// identity) and self-describing (at least one changed field whose section
	// is present), otherwise the projection cannot be acted on.
	if strings.TrimSpace(payload.BizID) == "" {
		return ev, fmt.Errorf("decode personal contact emp change payload: bizid is required")
	}
	if body.TargetUID <= 0 || strings.TrimSpace(body.StaffID) == "" {
		return ev, fmt.Errorf("decode personal contact emp change payload: targetUid and staffId are required")
	}
	if len(body.ChangedFields) == 0 {
		return ev, fmt.Errorf("decode personal contact emp change payload: changedFields is required")
	}
	for _, field := range body.ChangedFields {
		switch field {
		case "title":
			if body.Title == nil {
				return ev, fmt.Errorf("decode personal contact emp change payload: title section is missing")
			}
		case "dept":
			if body.Dept == nil {
				return ev, fmt.Errorf("decode personal contact emp change payload: dept section is missing")
			}
		default:
			return ev, fmt.Errorf("decode personal contact emp change payload: unsupported changed field %q", field)
		}
	}
	orgID := body.OrgID
	if orgID == 0 {
		orgID = payload.OrgID
	}
	return ContactEmpChangeOutput{
		Type:          base.Type,
		EventID:       base.EventID,
		Timestamp:     base.Timestamp,
		SubscribeID:   base.SubscribeID,
		BizID:         payload.BizID,
		CorpID:        payload.CorpID,
		OrgID:         orgID,
		TargetUID:     body.TargetUID,
		StaffID:       body.StaffID,
		ChangedFields: body.ChangedFields,
		Title:         body.Title,
		Dept:          body.Dept,
		OccurTime:     body.OccurTime,
	}, nil
}

func projectMessageEventContext(message personalMessageContext) MessageEventContext {
	return MessageEventContext{
		MessageID:            message.OpenMessageID,
		ConversationID:       message.OpenConversationID,
		Sender:               message.Sender,
		SenderOpenDingTalkID: message.SenderOpenDingTalkID,
		Content:              message.Content,
		CreateTime:           message.CreateTime,
	}
}

func decodeConservativePayload(raw json.RawMessage) (map[string]any, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, fmt.Errorf("payload is missing")
	}
	var payload map[string]any
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.UseNumber()
	if err := decoder.Decode(&payload); err != nil {
		return nil, err
	}
	if len(payload) == 0 {
		return nil, fmt.Errorf("payload is empty")
	}
	for key := range payload {
		switch strings.ToLower(key) {
		case "uid", "corpid", "clientid", "filtersubid", "bizid", "orgid", "sourceid":
			delete(payload, key)
		}
	}
	return payload, nil
}

func projectReadEvent(ev transport.Event, base baseEventOutput, raw json.RawMessage) (any, error) {
	var payload personalReadPayload
	if err := decodeRequiredPayload(raw, &payload); err != nil {
		return ev, fmt.Errorf("decode personal read payload: %w", err)
	}
	return ReadEventOutput{
		Type:                 base.Type,
		EventID:              base.EventID,
		Timestamp:            base.Timestamp,
		SubscribeID:          base.SubscribeID,
		MessageID:            payload.Body.MessageID,
		ConversationID:       payload.Body.ConversationID,
		Reader:               payload.Body.Reader,
		ReaderOpenDingTalkID: payload.Body.ReaderOpenDingTalkID,
		Sender:               payload.Body.Sender,
		SenderOpenDingTalkID: payload.Body.SenderOpenDingTalkID,
		ReadTime:             payload.Body.ReadTime,
		EventTime:            payload.EventTime,
	}, nil
}

func projectRecallEvent(ev transport.Event, base baseEventOutput, raw json.RawMessage) (any, error) {
	var payload personalRecallPayload
	if err := decodeRequiredPayload(raw, &payload); err != nil {
		return ev, fmt.Errorf("decode personal recall payload: %w", err)
	}
	return RecallEventOutput{
		Type:                   base.Type,
		EventID:                base.EventID,
		Timestamp:              base.Timestamp,
		SubscribeID:            base.SubscribeID,
		MessageID:              payload.Body.MessageID,
		ConversationID:         payload.Body.ConversationID,
		Recaller:               payload.Body.Recaller,
		RecallerOpenDingTalkID: payload.Body.RecallerOpenDingTalkID,
		Sender:                 payload.Body.Sender,
		SenderOpenDingTalkID:   payload.Body.SenderOpenDingTalkID,
		RecallTime:             payload.Body.RecallTime,
		EventTime:              payload.EventTime,
	}, nil
}

func projectReactionEvent(ev transport.Event, base baseEventOutput, raw json.RawMessage) (any, error) {
	var payload personalReactionPayload
	if err := decodeRequiredPayload(raw, &payload); err != nil {
		return ev, fmt.Errorf("decode personal reaction payload: %w", err)
	}
	return ReactionEventOutput{
		Type:                   base.Type,
		EventID:                base.EventID,
		Timestamp:              base.Timestamp,
		SubscribeID:            base.SubscribeID,
		MessageID:              payload.Body.MessageID,
		ConversationID:         payload.Body.ConversationID,
		Operator:               payload.Body.Operator,
		OperatorOpenDingTalkID: payload.Body.OperatorOpenDingTalkID,
		ReactionName:           payload.Body.ReactionName,
		ReactionText:           payload.Body.ReactionText,
		OperationType:          payload.Body.OperationType,
		OperationTime:          payload.Body.OperationTime,
		Sender:                 payload.Body.Sender,
		SenderOpenDingTalkID:   payload.Body.SenderOpenDingTalkID,
		EventTime:              payload.EventTime,
	}, nil
}

func projectGroupMemberEvent(ev transport.Event, base baseEventOutput, raw json.RawMessage) (any, error) {
	var payload personalGroupMemberPayload
	if err := decodeRequiredPayload(raw, &payload); err != nil {
		return ev, fmt.Errorf("decode personal group member payload: %w", err)
	}
	if strings.TrimSpace(payload.Body.ConversationID) == "" {
		return ev, fmt.Errorf("decode personal group member payload: openConversationId is required")
	}
	if len(payload.Body.Members) == 0 {
		return ev, fmt.Errorf("decode personal group member payload: members is required")
	}

	members := make([]GroupMemberEventMember, 0, len(payload.Body.Members))
	for _, member := range payload.Body.Members {
		members = append(members, GroupMemberEventMember{
			Nick:           member.Nick,
			OpenDingTalkID: member.OpenDingTalkID,
		})
	}
	return GroupMemberEventOutput{
		Type:                   base.Type,
		EventID:                base.EventID,
		Timestamp:              base.Timestamp,
		SubscribeID:            base.SubscribeID,
		ConversationID:         payload.Body.ConversationID,
		Operator:               payload.Body.Operator,
		OperatorOpenDingTalkID: payload.Body.OperatorOpenDingTalkID,
		Members:                members,
		EventTime:              payload.EventTime,
	}, nil
}

func projectOAApprovalEvent(ev transport.Event, base baseEventOutput, raw json.RawMessage) (any, error) {
	var payload personalOAApprovalPayload
	if err := decodeRequiredPayload(raw, &payload); err != nil {
		return ev, fmt.Errorf("decode personal OA payload: %w", err)
	}
	if strings.TrimSpace(payload.Body.ProcessInstanceID) == "" {
		return ev, fmt.Errorf("decode personal OA payload: processInstanceId is required")
	}
	if isOAApprovalTaskEvent(base.Type) && strings.TrimSpace(payload.Body.TaskID) == "" {
		return ev, fmt.Errorf("decode personal OA payload: taskId is required for %s", base.Type)
	}

	switch base.Type {
	case EventOAApprovalTaskCreated:
		return OAApprovalTaskCreatedOutput{
			Type:              base.Type,
			EventID:           base.EventID,
			Timestamp:         base.Timestamp,
			SubscribeID:       base.SubscribeID,
			ProcessInstanceID: payload.Body.ProcessInstanceID,
			ProcessCode:       payload.Body.ProcessCode,
			TaskID:            payload.Body.TaskID,
			StaffID:           payload.Body.StaffID,
			ActivityID:        payload.Body.ActivityID,
			CorpID:            payload.Body.CorpID,
			BusinessID:        payload.Body.BusinessID,
			Title:             payload.Body.Title,
			Status:            payload.Body.Status,
			CreateTime:        payload.Body.CreateTime,
			EventTime:         payload.EventTime,
		}, nil
	case EventOAApprovalTaskFinished:
		return OAApprovalTaskFinishedOutput{
			Type:              base.Type,
			EventID:           base.EventID,
			Timestamp:         base.Timestamp,
			SubscribeID:       base.SubscribeID,
			ProcessInstanceID: payload.Body.ProcessInstanceID,
			ProcessCode:       payload.Body.ProcessCode,
			StaffID:           payload.Body.StaffID,
			ActivityID:        payload.Body.ActivityID,
			CorpID:            payload.Body.CorpID,
			BusinessID:        payload.Body.BusinessID,
			TaskID:            payload.Body.TaskID,
			Title:             payload.Body.Title,
			Status:            payload.Body.Status,
			Result:            payload.Body.Result,
			CreateTime:        payload.Body.CreateTime,
			FinishTime:        payload.Body.FinishTime,
			EventTime:         payload.EventTime,
		}, nil
	case EventOAApprovalTaskRedirected:
		return OAApprovalTaskRedirectedOutput{
			Type:              base.Type,
			EventID:           base.EventID,
			Timestamp:         base.Timestamp,
			SubscribeID:       base.SubscribeID,
			ProcessInstanceID: payload.Body.ProcessInstanceID,
			ProcessCode:       payload.Body.ProcessCode,
			StaffID:           payload.Body.StaffID,
			ActivityID:        payload.Body.ActivityID,
			CorpID:            payload.Body.CorpID,
			BusinessID:        payload.Body.BusinessID,
			TaskID:            payload.Body.TaskID,
			Title:             payload.Body.Title,
			Status:            payload.Body.Status,
			Result:            payload.Body.Result,
			CreateTime:        payload.Body.CreateTime,
			FinishTime:        payload.Body.FinishTime,
			EventTime:         payload.EventTime,
		}, nil
	case EventOAApprovalInstanceStarted:
		return OAApprovalInstanceStartedOutput{
			Type:              base.Type,
			EventID:           base.EventID,
			Timestamp:         base.Timestamp,
			SubscribeID:       base.SubscribeID,
			ProcessInstanceID: payload.Body.ProcessInstanceID,
			ProcessCode:       payload.Body.ProcessCode,
			StaffID:           payload.Body.StaffID,
			ActivityID:        payload.Body.ActivityID,
			CorpID:            payload.Body.CorpID,
			BusinessID:        payload.Body.BusinessID,
			Title:             payload.Body.Title,
			Status:            payload.Body.Status,
			CreateTime:        payload.Body.CreateTime,
			EventTime:         payload.EventTime,
		}, nil
	case EventOAApprovalInstanceCC:
		return OAApprovalInstanceCCOutput{
			Type:              base.Type,
			EventID:           base.EventID,
			Timestamp:         base.Timestamp,
			SubscribeID:       base.SubscribeID,
			ProcessInstanceID: payload.Body.ProcessInstanceID,
			ProcessCode:       payload.Body.ProcessCode,
			StaffID:           payload.Body.StaffID,
			ActivityID:        payload.Body.ActivityID,
			CorpID:            payload.Body.CorpID,
			BusinessID:        payload.Body.BusinessID,
			Title:             payload.Body.Title,
			Status:            payload.Body.Status,
			CreateTime:        payload.Body.CreateTime,
			CCTime:            payload.Body.CCTime,
			EventTime:         payload.EventTime,
		}, nil
	case EventOAApprovalInstanceTerminated:
		return OAApprovalInstanceTerminatedOutput{
			Type:              base.Type,
			EventID:           base.EventID,
			Timestamp:         base.Timestamp,
			SubscribeID:       base.SubscribeID,
			ProcessInstanceID: payload.Body.ProcessInstanceID,
			ProcessCode:       payload.Body.ProcessCode,
			StaffID:           payload.Body.StaffID,
			ActivityID:        payload.Body.ActivityID,
			CorpID:            payload.Body.CorpID,
			BusinessID:        payload.Body.BusinessID,
			Title:             payload.Body.Title,
			Status:            payload.Body.Status,
			CreateTime:        payload.Body.CreateTime,
			FinishTime:        payload.Body.FinishTime,
			EventTime:         payload.EventTime,
		}, nil
	case EventOAApprovalInstanceFinished:
		return OAApprovalInstanceFinishedOutput{
			Type:              base.Type,
			EventID:           base.EventID,
			Timestamp:         base.Timestamp,
			SubscribeID:       base.SubscribeID,
			ProcessInstanceID: payload.Body.ProcessInstanceID,
			ProcessCode:       payload.Body.ProcessCode,
			StaffID:           payload.Body.StaffID,
			ActivityID:        payload.Body.ActivityID,
			CorpID:            payload.Body.CorpID,
			BusinessID:        payload.Body.BusinessID,
			Title:             payload.Body.Title,
			Status:            payload.Body.Status,
			Result:            payload.Body.Result,
			CreateTime:        payload.Body.CreateTime,
			FinishTime:        payload.Body.FinishTime,
			EventTime:         payload.EventTime,
		}, nil
	default:
		return ev, fmt.Errorf("unsupported personal OA event type %q", base.Type)
	}
}

func decodeRequiredPayload(raw json.RawMessage, target any) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return fmt.Errorf("payload is missing")
	}

	var payloadObject map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &payloadObject); err != nil {
		return err
	}
	if len(payloadObject) == 0 {
		return fmt.Errorf("payload is empty")
	}

	body, ok := payloadObject["body"]
	if !ok {
		return fmt.Errorf("payload body is missing")
	}
	body = bytes.TrimSpace(body)
	if len(body) == 0 || bytes.Equal(body, []byte("null")) {
		return fmt.Errorf("payload body is missing")
	}
	var bodyObject map[string]json.RawMessage
	if err := json.Unmarshal(body, &bodyObject); err != nil {
		return fmt.Errorf("decode payload body: %w", err)
	}
	if len(bodyObject) == 0 {
		return fmt.Errorf("payload body is empty")
	}

	return json.Unmarshal(trimmed, target)
}

func decodePersonalEventData(raw string) (personalEventData, error) {
	encoded := []byte(strings.TrimSpace(raw))
	if len(encoded) == 0 {
		return personalEventData{}, fmt.Errorf("empty data")
	}

	// Some gateways wrap the JSON object in one or more JSON strings. Peel
	// those wrappers without changing the raw transport envelope.
	for depth := 0; depth < 2; depth++ {
		var quoted string
		if err := json.Unmarshal(encoded, &quoted); err != nil {
			break
		}
		encoded = []byte(strings.TrimSpace(quoted))
	}

	var data personalEventData
	if err := json.Unmarshal(encoded, &data); err != nil {
		return personalEventData{}, err
	}
	if data.EventKey == "" && data.EventID == "" && data.OccurredAtMS == 0 && data.SubID == "" && len(data.Payload) == 0 {
		return personalEventData{}, fmt.Errorf("data is not a personal event object")
	}
	return data, nil
}

func outputSchema(eventKey string) map[string]any {
	if isAITableEvent(eventKey) {
		return aitableOutputSchema(eventKey)
	}
	if isYidaEvent(eventKey) {
		return yidaOutputSchema(eventKey)
	}
	outputType := outputTypeForEvent(eventKey)
	schema := schemaForStruct(outputType)
	properties := schema["properties"].(map[string]any)
	if property, ok := properties["type"].(map[string]any); ok {
		property["enum"] = []string{eventKey}
	}
	return schema
}

func schemaForStruct(t reflect.Type) map[string]any {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	properties := make(map[string]any, t.NumField())
	additionalProperties := false
	var required []string
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		name := strings.Split(field.Tag.Get("json"), ",")[0]
		if name == "" || name == "-" {
			if field.Tag.Get("additional_properties") == "true" {
				additionalProperties = true
			}
			continue
		}
		property := schemaForType(field.Type)
		if description := field.Tag.Get("description"); description != "" {
			property["description"] = description
		}
		if format := field.Tag.Get("format"); format != "" {
			property["format"] = format
		}
		if field.Tag.Get("additional_properties") == "true" {
			property["additionalProperties"] = true
		}
		properties[name] = property
		if field.Tag.Get("required") == "true" {
			required = append(required, name)
		}
	}
	schema := map[string]any{
		"type":       "object",
		"properties": properties,
	}
	if additionalProperties {
		schema["additionalProperties"] = true
	}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

func schemaForType(t reflect.Type) map[string]any {
	if t == reflect.TypeOf(json.RawMessage{}) {
		return map[string]any{}
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Struct:
		return schemaForStruct(t)
	case reflect.Slice, reflect.Array:
		return map[string]any{
			"type":  "array",
			"items": schemaForType(t.Elem()),
		}
	case reflect.Map:
		schema := map[string]any{"type": "object"}
		if t.Key().Kind() != reflect.String || t.Elem().Kind() == reflect.Interface {
			schema["additionalProperties"] = true
		} else {
			schema["additionalProperties"] = schemaForType(t.Elem())
		}
		return schema
	default:
		return map[string]any{"type": schemaType(t)}
	}
}

func transportEnvelopeSchema(eventKey string) map[string]any {
	eventType := reflect.TypeOf(transport.Event{})
	properties := make(map[string]any, eventType.NumField())
	for i := 0; i < eventType.NumField(); i++ {
		field := eventType.Field(i)
		name := strings.Split(field.Tag.Get("json"), ",")[0]
		property := map[string]any{"type": schemaType(field.Type)}
		switch name {
		case "type":
			property["description"] = "transport frame 类型"
			property["enum"] = []string{string(transport.FrameTypeEvent)}
		case "event_type":
			property["description"] = "事件类型"
			property["enum"] = []string{eventKey}
		case "data":
			property["description"] = "服务端业务 payload JSON 字符串"
			property["content_media_type"] = "application/json"
		case "headers":
			property["description"] = "Stream transport headers"
			property["additionalProperties"] = map[string]any{"type": "string"}
		case "event_id":
			property["description"] = "transport 事件 ID"
		case "subscribe_id":
			property["description"] = "个人事件订阅 ID"
		}
		properties[name] = property
	}
	return map[string]any{
		"type":       "object",
		"properties": properties,
	}
}

func outputTypeForEvent(eventKey string) reflect.Type {
	switch {
	case eventKey == EventLocal:
		return reflect.TypeOf(AppEventOutput{})
	case eventKey == EventMailMessageCreated:
		return reflect.TypeOf(MailEventOutput{})
	case eventKey == EventCalendarEventChanged:
		return reflect.TypeOf(CalendarEventOutput{})
	case isMinutesEvent(eventKey):
		return reflect.TypeOf(MinutesEventOutput{})
	case eventKey == EventMeetingStarted:
		return reflect.TypeOf(MeetingStartedEventOutput{})
	case eventKey == EventMeetingMemberJoined:
		return reflect.TypeOf(MeetingMemberJoinedEventOutput{})
	case eventKey == EventMeetingEnded:
		return reflect.TypeOf(MeetingEndedEventOutput{})
	case eventKey == EventMeetingInvited:
		return reflect.TypeOf(MeetingInvitedEventOutput{})
	case IsDriveNodeEvent(eventKey):
		return reflect.TypeOf(DriveNodeEventOutput{})
	case isMessageReceiveEvent(eventKey):
		return reflect.TypeOf(MessageEventOutput{})
	case isReadEvent(eventKey):
		return reflect.TypeOf(ReadEventOutput{})
	case isRecallEvent(eventKey):
		return reflect.TypeOf(RecallEventOutput{})
	case isReactionEvent(eventKey):
		return reflect.TypeOf(ReactionEventOutput{})
	case isGroupMemberEvent(eventKey):
		return reflect.TypeOf(GroupMemberEventOutput{})
	case isGroupLifecycleEvent(eventKey):
		return reflect.TypeOf(GroupLifecycleEventOutput{})
	case isCardActionEvent(eventKey):
		return reflect.TypeOf(cardActionSchemaOutput{})
	case eventKey == EventOAApprovalTaskCreated:
		return reflect.TypeOf(OAApprovalTaskCreatedOutput{})
	case eventKey == EventOAApprovalTaskFinished:
		return reflect.TypeOf(OAApprovalTaskFinishedOutput{})
	case eventKey == EventOAApprovalTaskRedirected:
		return reflect.TypeOf(OAApprovalTaskRedirectedOutput{})
	case eventKey == EventOAApprovalInstanceStarted:
		return reflect.TypeOf(OAApprovalInstanceStartedOutput{})
	case eventKey == EventOAApprovalInstanceCC:
		return reflect.TypeOf(OAApprovalInstanceCCOutput{})
	case eventKey == EventOAApprovalInstanceTerminated:
		return reflect.TypeOf(OAApprovalInstanceTerminatedOutput{})
	case eventKey == EventOAApprovalInstanceFinished:
		return reflect.TypeOf(OAApprovalInstanceFinishedOutput{})
	case isVoIPEvent(eventKey):
		return reflect.TypeOf(VoIPCallReceiveInviteOutput{})
	case eventKey == EventTodoTaskCreated:
		return reflect.TypeOf(TodoTaskCreatedOutput{})
	case eventKey == EventTodoTaskUpdated:
		return reflect.TypeOf(TodoTaskUpdatedOutput{})
	case eventKey == EventTodoTaskDeleted:
		return reflect.TypeOf(TodoTaskDeletedOutput{})
	case isFriendRequestReceivedEvent(eventKey):
		return reflect.TypeOf(FriendRequestReceivedOutput{})
	case isFriendAddedEvent(eventKey):
		return reflect.TypeOf(FriendAddedOutput{})
	case eventKey == EventContactEmpModify:
		return reflect.TypeOf(ContactEmpChangeOutput{})
	case eventKey == EventXiaodingTaskAvailable:
		return reflect.TypeOf(XiaodingTaskAvailableOutput{})
	default:
		return reflect.TypeOf(baseEventOutput{})
	}
}

func isReadEvent(eventKey string) bool {
	return eventKey == EventReadO2O || eventKey == EventReadGroup
}

func isRecallEvent(eventKey string) bool {
	return eventKey == EventRecallO2O || eventKey == EventRecallGroup
}

func isReactionEvent(eventKey string) bool {
	return eventKey == EventReactionO2O || eventKey == EventReactionGroup
}

func isGroupMemberEvent(eventKey string) bool {
	return eventKey == EventGroupMemberAdded || eventKey == EventGroupMemberExited
}

func isGroupLifecycleEvent(eventKey string) bool {
	return eventKey == EventGroupUpdated ||
		eventKey == EventGroupDisbanded
}

func isCardActionEvent(eventKey string) bool {
	return eventKey == EventCardAction
}

func isOAEvent(eventKey string) bool {
	return eventKey == EventOAApprovalTaskCreated ||
		eventKey == EventOAApprovalTaskFinished ||
		eventKey == EventOAApprovalTaskRedirected ||
		eventKey == EventOAApprovalInstanceStarted ||
		eventKey == EventOAApprovalInstanceCC ||
		eventKey == EventOAApprovalInstanceTerminated ||
		eventKey == EventOAApprovalInstanceFinished
}

func isVoIPEvent(eventKey string) bool {
	return eventKey == EventVoIPCallReceiveInvite
}

func isTodoEvent(eventKey string) bool {
	return eventKey == EventTodoTaskCreated ||
		eventKey == EventTodoTaskUpdated ||
		eventKey == EventTodoTaskDeleted
}

func isFriendRequestReceivedEvent(eventKey string) bool {
	return eventKey == EventFriendRequestReceived
}

func isFriendAddedEvent(eventKey string) bool {
	return eventKey == EventFriendAdded
}

func isOAApprovalTaskEvent(eventKey string) bool {
	return eventKey == EventOAApprovalTaskCreated ||
		eventKey == EventOAApprovalTaskFinished ||
		eventKey == EventOAApprovalTaskRedirected
}

func schemaType(t reflect.Type) string {
	switch t.Kind() {
	case reflect.String:
		return "string"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "integer"
	case reflect.Map, reflect.Struct:
		return "object"
	case reflect.Slice, reflect.Array:
		return "array"
	case reflect.Bool:
		return "boolean"
	default:
		return "object"
	}
}

func firstNonEmptyOutput(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}
