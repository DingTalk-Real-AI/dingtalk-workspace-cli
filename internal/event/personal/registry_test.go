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
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestCatalogEnabledEvents(t *testing.T) {
	items := Catalog("", true, false)
	keys := make([]string, 0, len(items))
	for _, item := range items {
		keys = append(keys, item.EventKey)
		if item.Status != StatusEnabled {
			t.Fatalf("%s status = %q, want enabled", item.EventKey, item.Status)
		}
	}
	want := []string{
		EventMention,
		EventSingleChat,
		EventInChat,
		EventFromUser,
		EventAllSingleChat,
		EventAllGroupChat,
		EventReadO2O,
		EventReadGroup,
		EventRecallO2O,
		EventRecallGroup,
		EventReactionO2O,
		EventReactionGroup,
		EventGroupUpdated,
		EventGroupMemberAdded,
		EventGroupMemberExited,
		EventGroupDisbanded,
		EventOAApprovalTaskCreated,
		EventOAApprovalTaskFinished,
		EventOAApprovalTaskRedirected,
		EventOAApprovalInstanceStarted,
		EventOAApprovalInstanceCC,
		EventOAApprovalInstanceTerminated,
		EventOAApprovalInstanceFinished,
		EventYidaApprovalTaskCreated,
		EventYidaApprovalTaskFinished,
		EventYidaApprovalTaskRedirected,
		EventYidaApprovalInstanceStarted,
		EventYidaApprovalInstanceCC,
		EventYidaApprovalInstanceFinished,
		EventYidaFormRecordCreated,
		EventYidaFormRecordEdited,
		EventYidaFormRecordDeleted,
		EventYidaFormRecordCommented,
		EventVoIPCallReceiveInvite,
		EventVoIPCallEnded,
		EventTodoTaskCreated,
		EventTodoTaskUpdated,
		EventTodoTaskDeleted,
		EventCardAction,
		EventFriendRequestReceived,
		EventFriendAdded,
		EventContactEmpModify,
		EventMinutesTaskCreated,
		EventMinutesSummaryGenerated,
		EventMailMessageCreated,
		EventCalendarEventChanged,
		EventMeetingStarted,
		EventMeetingMemberJoined,
		EventMeetingEnded,
		EventMeetingInvited,
		EventDriveNodeCreate,
		EventDriveNodeEdit,
		EventDriveNodeRecycle,
		EventDriveNodeRename,
		EventDriveNodeCommentCreate,
		EventDriveNodeCommentModify,
		EventDriveNodeCommentDelete,
		EventDriveNodeMemberAdd,
		EventDriveNodeMemberModify,
		EventDriveNodeMemberRemove,
		EventDriveNodeShareScopeChange,
		EventAITableRecordCreated,
		EventAITableRecordUpdated,
		EventAITableRecordDeleted,
		EventAITableFieldCreated,
		EventAITableFieldUpdated,
		EventAITableFieldDeleted,
		EventAITableViewCreated,
		EventAITableViewUpdated,
		EventAITableViewDeleted,
		EventAITableTableCreated,
		EventAITableTableUpdated,
		EventAITableTableDeleted,
		EventAITableDashboardCreated,
		EventAITableDashboardUpdated,
		EventAITableDashboardDeleted,
	}
	if !reflect.DeepEqual(keys, want) {
		t.Fatalf("keys = %#v, want %#v", keys, want)
	}
}

func TestCardActionEventCatalogDefinitionAndSchema(t *testing.T) {
	items := Catalog("card", true, false)
	if len(items) != 1 {
		t.Fatalf("Catalog(card) = %#v, want one event", items)
	}
	item := items[0]
	if item.EventKey != EventCardAction || item.Category != "card" || item.RuleType != "all" || item.Status != StatusEnabled || !item.Public {
		t.Fatalf("Catalog(card)[0] = %#v, want public enabled card/all event", item)
	}
	if len(item.RequiredParams) != 0 || item.Constraints != nil || item.Auth["identity"] != "user" {
		t.Fatalf("Catalog(card)[0] parameters/auth = %#v/%#v/%#v", item.RequiredParams, item.Constraints, item.Auth)
	}

	doc := BuildSchemaDocumentForMode(item, true)
	if doc.JQRootPath != "." {
		t.Fatalf("jq_root_path = %q, want .", doc.JQRootPath)
	}
	properties, ok := doc.Schema["properties"].(map[string]any)
	if !ok || len(properties) != 5 {
		t.Fatalf("schema.properties = %#v, want five stable top-level fields", doc.Schema["properties"])
	}
	for _, name := range []string{"type", "event_id", "timestamp", "subscribe_id", "payload"} {
		if _, ok := properties[name].(map[string]any); !ok {
			t.Fatalf("schema.properties.%s = %#v, want object", name, properties[name])
		}
	}
	payload := properties["payload"].(map[string]any)
	if payload["type"] != "object" || payload["additionalProperties"] != true {
		t.Fatalf("schema.properties.payload = %#v, want open object", payload)
	}
	payloadProperties := payload["properties"].(map[string]any)
	eventTime := payloadProperties["event_time"].(map[string]any)
	if eventTime["type"] != "integer" || eventTime["format"] != "timestamp_ms" {
		t.Fatalf("schema payload.event_time = %#v", eventTime)
	}
	body := payloadProperties["body"].(map[string]any)
	if body["additionalProperties"] != true {
		t.Fatalf("schema payload.body = %#v, want open object", body)
	}
	bodyProperties := body["properties"].(map[string]any)
	for _, name := range []string{
		"actionData", "bizInfoDTO", "context", "conversationContextDTO", "extension",
		"operatorDTO", "spaceId", "spaceType", "triggerTimestamp",
	} {
		if _, ok := bodyProperties[name].(map[string]any); !ok {
			t.Fatalf("schema payload.body.%s = %#v, want object", name, bodyProperties[name])
		}
	}

	actionData := bodyProperties["actionData"].(map[string]any)
	context := actionData["properties"].(map[string]any)["context"].(map[string]any)
	if actionData["additionalProperties"] != true || context["additionalProperties"] != true {
		t.Fatalf("schema actionData/context must remain open: %#v/%#v", actionData, context)
	}
	contextProperties := context["properties"].(map[string]any)
	for _, name := range []string{"answers", "createUid", "orgId", "outcome", "questions", "sourceProjectionVersion", "sourceTurnId"} {
		if _, ok := contextProperties[name].(map[string]any); !ok {
			t.Fatalf("schema actionData.context.%s = %#v, want object", name, contextProperties[name])
		}
	}
	if contextProperties["createUid"].(map[string]any)["type"] != "string" || contextProperties["orgId"].(map[string]any)["type"] != "string" {
		t.Fatalf("schema context UID/org types = %#v/%#v", contextProperties["createUid"], contextProperties["orgId"])
	}
	answers := contextProperties["answers"].(map[string]any)
	answerSchema, ok := answers["additionalProperties"].(map[string]any)
	if !ok || answerSchema["type"] != "object" || answerSchema["additionalProperties"] != true {
		t.Fatalf("schema context.answers = %#v, want typed dynamic values", answers)
	}
	answerProperties := answerSchema["properties"].(map[string]any)
	selected := answerProperties["selected"].(map[string]any)
	if selected["type"] != "array" || selected["items"].(map[string]any)["type"] != "string" {
		t.Fatalf("schema answers.*.selected = %#v", selected)
	}
	questions := contextProperties["questions"].(map[string]any)
	questionSchema := questions["items"].(map[string]any)
	if questionSchema["additionalProperties"] != true {
		t.Fatalf("schema questions[] = %#v, want open object", questionSchema)
	}
	questionProperties := questionSchema["properties"].(map[string]any)
	for _, name := range []string{"allowCustom", "header", "id", "inputKind", "options", "prompt", "selection"} {
		if _, ok := questionProperties[name].(map[string]any); !ok {
			t.Fatalf("schema questions[].%s = %#v, want object", name, questionProperties[name])
		}
	}
	optionSchema := questionProperties["options"].(map[string]any)["items"].(map[string]any)
	if optionSchema["additionalProperties"] != true {
		t.Fatalf("schema questions[].options[] = %#v, want open object", optionSchema)
	}
	optionProperties := optionSchema["properties"].(map[string]any)
	for _, name := range []string{"description", "id", "label"} {
		if optionProperties[name].(map[string]any)["type"] != "string" {
			t.Fatalf("schema questions[].options[].%s = %#v, want string", name, optionProperties[name])
		}
	}
	legacyContext := bodyProperties["context"].(map[string]any)["properties"].(map[string]any)
	if legacyContext["answers"].(map[string]any)["type"] != "string" || legacyContext["questions"].(map[string]any)["type"] != "string" {
		t.Fatalf("schema string context answers/questions = %#v/%#v", legacyContext["answers"], legacyContext["questions"])
	}
	extension := bodyProperties["extension"].(map[string]any)
	if extension["additionalProperties"].(map[string]any)["type"] != "string" {
		t.Fatalf("schema extension = %#v, want string values", extension)
	}
	operatorProperties := bodyProperties["operatorDTO"].(map[string]any)["properties"].(map[string]any)
	if operatorProperties["uid"].(map[string]any)["type"] != "integer" {
		t.Fatalf("schema operatorDTO.uid = %#v, want integer", operatorProperties["uid"])
	}
}

func TestTodoEventCatalogDefinitions(t *testing.T) {
	items := Catalog("todo", true, false)
	wantKeys := []string{EventTodoTaskCreated, EventTodoTaskUpdated, EventTodoTaskDeleted}
	if len(items) != len(wantKeys) {
		t.Fatalf("Catalog(todo) = %#v, want %d events", items, len(wantKeys))
	}
	for i, item := range items {
		if item.EventKey != wantKeys[i] {
			t.Fatalf("Catalog(todo)[%d].event_key = %q, want %q", i, item.EventKey, wantKeys[i])
		}
		if item.Category != "todo" || item.RuleType != "all" || item.Status != StatusEnabled || !item.Public {
			t.Fatalf("Catalog(todo)[%d] = %#v, want public enabled todo/all event", i, item)
		}
		if len(item.RequiredParams) != 0 || item.Constraints != nil {
			t.Fatalf("Catalog(todo)[%d] parameters = %#v/%#v, want optional role-types", i, item.RequiredParams, item.Constraints)
		}
		if item.Auth["identity"] != "user" {
			t.Fatalf("Catalog(todo)[%d].auth = %#v, want user identity", i, item.Auth)
		}
	}
}

func TestOAEventCatalogDefinitions(t *testing.T) {
	items := Catalog("oa", true, false)
	wantKeys := []string{
		EventOAApprovalTaskCreated,
		EventOAApprovalTaskFinished,
		EventOAApprovalTaskRedirected,
		EventOAApprovalInstanceStarted,
		EventOAApprovalInstanceCC,
		EventOAApprovalInstanceTerminated,
		EventOAApprovalInstanceFinished,
	}
	if len(items) != len(wantKeys) {
		t.Fatalf("Catalog(oa) = %#v, want %d events", items, len(wantKeys))
	}
	for i, item := range items {
		if item.EventKey != wantKeys[i] {
			t.Fatalf("Catalog(oa)[%d].event_key = %q, want %q", i, item.EventKey, wantKeys[i])
		}
		if item.Category != "oa" || item.RuleType != "all" || item.Status != StatusEnabled || !item.Public {
			t.Fatalf("Catalog(oa)[%d] = %#v, want public enabled oa/all event", i, item)
		}
		if len(item.RequiredParams) != 0 || item.Constraints != nil {
			t.Fatalf("Catalog(oa)[%d] parameters = %#v/%#v, want none", i, item.RequiredParams, item.Constraints)
		}
		if item.Auth["identity"] != "user" {
			t.Fatalf("Catalog(oa)[%d].auth = %#v, want user identity", i, item.Auth)
		}
	}
}

func TestCrossPlatformCoverageYidaEventCatalogDefinitions(t *testing.T) {
	// These keys are the producer's MQ tags.
	wantKeys := []string{
		"user_yida_approval_task_created",
		"user_yida_approval_task_finished",
		"user_yida_approval_task_redirected",
		"user_yida_approval_instance_started",
		"user_yida_approval_instance_cc",
		"user_yida_approval_instance_finished",
		"user_yida_form_record_created",
		"user_yida_form_record_edited",
		"user_yida_form_record_deleted",
		"user_yida_form_record_commented",
	}
	items := Catalog("yida", true, false)
	if len(items) != len(wantKeys) {
		t.Fatalf("Catalog(yida) has %d events, want %d", len(items), len(wantKeys))
	}
	for i, item := range items {
		if item.EventKey != wantKeys[i] {
			t.Fatalf("Catalog(yida)[%d].event_key = %q, want %q", i, item.EventKey, wantKeys[i])
		}
		if !isYidaEvent(item.EventKey) || item.Category != "yida" || item.RuleType != "all" || item.Status != StatusEnabled || !item.Public {
			t.Fatalf("Catalog(yida)[%d] = %#v, want public enabled yida/all event", i, item)
		}
		if len(item.RequiredParams) != 0 || item.Constraints != nil || item.Auth["identity"] != "user" {
			t.Fatalf("Catalog(yida)[%d] = %#v, want user identity without product parameters", i, item)
		}
	}
	for _, key := range []string{EventOAApprovalTaskCreated, "user_yida_approval_instance_terminated", "user_yida_unknown"} {
		if isYidaEvent(key) {
			t.Fatalf("isYidaEvent(%q) = true, want false", key)
		}
	}
}

func TestCrossPlatformCoverageVoIPEventCatalogDefinitionAndSchema(t *testing.T) {
	items := Catalog("voip", true, false)
	if len(items) != 2 {
		t.Fatalf("Catalog(voip) = %#v, want two events", items)
	}
	inviteItem := items[0]
	if inviteItem.EventKey != EventVoIPCallReceiveInvite || inviteItem.Category != "voip" || inviteItem.RuleType != "all" || inviteItem.Status != StatusEnabled || !inviteItem.Public {
		t.Fatalf("Catalog(voip)[0] = %#v, want public enabled voip/all event", inviteItem)
	}
	if len(inviteItem.RequiredParams) != 0 || inviteItem.Constraints != nil || inviteItem.Auth["identity"] != "user" {
		t.Fatalf("Catalog(voip)[0] parameters/auth = %#v/%#v/%#v", inviteItem.RequiredParams, inviteItem.Constraints, inviteItem.Auth)
	}

	inviteDoc := BuildSchemaDocumentForMode(inviteItem, true)
	if inviteDoc.JQRootPath != "." {
		t.Fatalf("jq_root_path = %q, want .", inviteDoc.JQRootPath)
	}
	properties, ok := inviteDoc.Schema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("schema.properties = %#v", inviteDoc.Schema["properties"])
	}
	wantProperties := []string{
		"type", "event_id", "timestamp", "subscribe_id", "biz_id", "corp_id",
		"call_id", "caller_uid", "caller_corp_id", "caller_open_dingtalk_id", "callee_uid", "callee_corp_id", "call_type",
		"room_id", "sdk_app_id", "sdk_expire_time", "sdk_token", "create_time", "event_time",
	}
	if len(properties) != len(wantProperties) {
		t.Fatalf("schema.properties = %#v, want exactly %d fields", properties, len(wantProperties))
	}
	for _, name := range wantProperties {
		if _, ok := properties[name].(map[string]any); !ok {
			t.Fatalf("schema.properties.%s = %#v, want object", name, properties[name])
		}
	}
	if _, ok := properties["room_code"]; ok {
		t.Fatalf("schema.properties unexpectedly exposes sensitive room_code: %#v", properties["room_code"])
	}

	endedItem := items[1]
	if endedItem.EventKey != EventVoIPCallEnded || endedItem.Category != "voip" || endedItem.RuleType != "all" || endedItem.Status != StatusEnabled || !endedItem.Public {
		t.Fatalf("Catalog(voip)[1] = %#v, want public enabled voip/all event", endedItem)
	}
	if len(endedItem.RequiredParams) != 0 || endedItem.Constraints != nil || endedItem.Auth["identity"] != "user" {
		t.Fatalf("Catalog(voip)[1] parameters/auth = %#v/%#v/%#v", endedItem.RequiredParams, endedItem.Constraints, endedItem.Auth)
	}

	endedDoc := BuildSchemaDocumentForMode(endedItem, true)
	if endedDoc.JQRootPath != "." {
		t.Fatalf("ended jq_root_path = %q, want .", endedDoc.JQRootPath)
	}
	endedProps, ok := endedDoc.Schema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("ended schema.properties = %#v", endedDoc.Schema["properties"])
	}
	wantEndedProperties := []string{
		"type", "event_id", "timestamp", "subscribe_id", "biz_id", "event_time",
		"corp_id", "biz_type", "caller_open_dingtalk_id", "callee_open_dingtalk_id",
		"caller_nick_name", "callee_nick_name", "connected", "end_reason",
		"start_time", "connect_time", "end_time", "duration_ms", "task_id", "projection_error",
	}
	if len(endedProps) != len(wantEndedProperties) {
		t.Fatalf("ended schema.properties = %#v, want exactly %d fields", endedProps, len(wantEndedProperties))
	}
	for _, name := range wantEndedProperties {
		if _, ok := endedProps[name].(map[string]any); !ok {
			t.Fatalf("ended schema.properties.%s = %#v, want object", name, endedProps[name])
		}
	}
	for _, forbidden := range []string{"room_code", "sdk_token", "receivers"} {
		if _, ok := endedProps[forbidden]; ok {
			t.Fatalf("ended schema.properties unexpectedly exposes %s: %#v", forbidden, endedProps[forbidden])
		}
	}
	for _, name := range []string{"caller_open_dingtalk_id", "callee_open_dingtalk_id"} {
		prop := endedProps[name].(map[string]any)
		if prop["type"] != "string" || prop["format"] != "open_dingtalk_id" {
			t.Fatalf("ended schema.properties.%s = %#v, want string/open_dingtalk_id", name, prop)
		}
	}
	if prop := endedProps["connected"].(map[string]any); prop["type"] != "boolean" {
		t.Fatalf("ended schema.properties.connected = %#v, want boolean", prop)
	}
	for _, name := range []string{"event_time", "start_time", "connect_time", "end_time"} {
		prop := endedProps[name].(map[string]any)
		if prop["type"] != "integer" || prop["format"] != "timestamp_ms" {
			t.Fatalf("ended schema.properties.%s = %#v, want integer/timestamp_ms", name, prop)
		}
	}
}

func TestEventFromUserIsPublic(t *testing.T) {
	if _, ok := Lookup(EventFromUser); !ok {
		t.Fatalf("Lookup(%q) failed", EventFromUser)
	}
	if !IsPublic(EventFromUser) {
		t.Fatalf("IsPublic(%q) = false, want public", EventFromUser)
	}
}

func TestLegacyEventKeysAreUnknown(t *testing.T) {
	legacyKeys := []string{
		"user_card_action_event",
		"im_message_receive_at",
		"im_message_receive_o2o",
		"im_message_receive_group",
		"im_message_receive_user",
		"im_message_read_o2o",
		"im_message_read_group",
		"im_message_recall_o2o",
		"im_message_recall_group",
		"im_message_emotion_o2o",
		"im_message_emotion_group",
		"im_message_reaction_o2o",
		"im_message_reaction_group",
		"user_im_message_emotion_o2o",
		"user_im_message_emotion_group",
	}
	for _, key := range legacyKeys {
		if _, ok := Lookup(key); ok {
			t.Fatalf("Lookup(%q) succeeded, want unknown", key)
		}
		// Unknown keys subscribe as application events: fixed rule "all"
		// with an empty rule param.
		ruleType, ruleParam, err := BuildRuleParam(key, RuleOptions{})
		if err != nil || ruleType != "all" || len(ruleParam) != 0 {
			t.Fatalf("BuildRuleParam(%q) = (%q, %#v, %v), want application event (\"all\", {}, nil)", key, ruleType, ruleParam, err)
		}
	}
}

func TestDefinitionJSONHidesInternalSchemaIDs(t *testing.T) {
	raw, err := json.Marshal(Definitions())
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	out := string(raw)
	for _, leaked := range []string{"schema_ids", "im_msg_23", "im_msg_29"} {
		if strings.Contains(out, leaked) {
			t.Fatalf("definitions JSON leaked %q: %s", leaked, out)
		}
	}
}

func TestSchemaDocumentsDefaultToTransportEnvelope(t *testing.T) {
	for _, eventKey := range []string{
		EventMention,
		EventSingleChat,
		EventInChat,
		EventFromUser,
		EventAllSingleChat,
		EventAllGroupChat,
		EventReadO2O,
		EventReadGroup,
		EventRecallO2O,
		EventRecallGroup,
		EventReactionO2O,
		EventReactionGroup,
		EventGroupUpdated,
		EventGroupMemberAdded,
		EventGroupMemberExited,
		EventGroupDisbanded,
		EventOAApprovalTaskCreated,
		EventOAApprovalTaskFinished,
		EventOAApprovalTaskRedirected,
		EventOAApprovalInstanceStarted,
		EventOAApprovalInstanceCC,
		EventOAApprovalInstanceTerminated,
		EventOAApprovalInstanceFinished,
		EventVoIPCallReceiveInvite,
		EventVoIPCallEnded,
		EventTodoTaskCreated,
		EventTodoTaskUpdated,
		EventTodoTaskDeleted,
		EventCardAction,
		EventFriendRequestReceived,
		EventFriendAdded,
		EventContactEmpModify,
		EventMinutesTaskCreated,
		EventMinutesSummaryGenerated,
	} {
		t.Run(eventKey, func(t *testing.T) {
			def, ok := Lookup(eventKey)
			if !ok {
				t.Fatalf("Lookup(%q) failed", eventKey)
			}
			doc := BuildSchemaDocument(def)
			raw, err := json.Marshal(doc)
			if err != nil {
				t.Fatalf("Marshal() error = %v", err)
			}
			out := string(raw)
			for _, want := range []string{
				"event_key",
				"display_name",
				"description",
				"category",
				"rule_type",
				"required_params",
				"jq_root_path",
				"schema",
				"type",
				"seq",
				"event_id",
				"event_born_time",
				"event_type",
				"subscribe_id",
				"source_id",
				"data",
				"headers",
				"received_at_unix_ms",
			} {
				if !strings.Contains(out, want) {
					t.Fatalf("schema for %s missing %q: %s", eventKey, want, out)
				}
			}
			for _, leaked := range []string{
				"message.text",
				"chat.openConversationId",
				"sender.userId",
				"sender.unionId",
				"auth",
				"resolved_output_schema",
				"decoded_data_schema",
				"filter_schema",
				"payload_schema",
				"output_schema",
				"data_json_path",
				"audit",
				"tenant",
				"subject",
				"traceId",
				"msgIdMetaq",
				"at_users",
				"sender_user_id",
				"sender_open_dingtalk_id",
				"conversation_id",
				"message_id",
				"create_time",
				"event_time",
			} {
				if strings.Contains(out, leaked) {
					t.Fatalf("schema for %s leaked %q: %s", eventKey, leaked, out)
				}
			}
			if doc.JQRootPath != ".data | fromjson" {
				t.Fatalf("jq_root_path = %q, want .data | fromjson", doc.JQRootPath)
			}
			if doc.RequiredParams == nil {
				t.Fatalf("required_params = nil, want empty slice")
			}
			props, ok := doc.Schema["properties"].(map[string]any)
			if !ok {
				t.Fatalf("schema.properties = %#v, want object", doc.Schema["properties"])
			}
			wantProperties := []string{
				"type", "seq", "event_id", "event_born_time", "event_corp_id",
				"event_type", "event_unified_app_id", "event_scope", "subscribe_id",
				"source_id", "rule_type", "data", "headers", "received_at_unix_ms",
			}
			if len(props) != len(wantProperties) {
				t.Fatalf("schema.properties = %#v, want exactly %d transport fields", props, len(wantProperties))
			}
			for _, name := range wantProperties {
				if _, ok := props[name].(map[string]any); !ok {
					t.Fatalf("schema.properties.%s = %#v, want object", name, props[name])
				}
			}
		})
	}
}

func TestTodoEventSchemaDocumentsMatchOutputDTO(t *testing.T) {
	common := []string{
		"type", "event_id", "timestamp", "subscribe_id", "task_id", "subject", "creator_id",
		"executor_ids", "participant_ids", "priority", "status_stage", "plan_start_date",
		"plan_finish_date", "start_date", "finish_date", "description", "source", "source_id",
		"biz_tag", "parent_id", "is_multi_executor", "scene_type", "create_time",
	}
	tests := []struct {
		eventKey   string
		properties []string
	}{
		{eventKey: EventTodoTaskCreated, properties: common},
		{eventKey: EventTodoTaskUpdated, properties: append(append([]string(nil), common...), "old_status_stage", "update_time")},
		{eventKey: EventTodoTaskDeleted, properties: []string{
			"type", "event_id", "timestamp", "subscribe_id", "task_id", "subject", "creator_id", "create_time", "delete_time",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.eventKey, func(t *testing.T) {
			def, ok := Lookup(tt.eventKey)
			if !ok {
				t.Fatalf("Lookup(%q) failed", tt.eventKey)
			}
			doc := BuildSchemaDocumentForMode(def, true)
			if doc.JQRootPath != "." {
				t.Fatalf("jq_root_path = %q, want .", doc.JQRootPath)
			}
			props, ok := doc.Schema["properties"].(map[string]any)
			if !ok || len(props) != len(tt.properties) {
				t.Fatalf("schema.properties = %#v, want exactly %d fields", doc.Schema["properties"], len(tt.properties))
			}
			for _, name := range tt.properties {
				if _, ok := props[name].(map[string]any); !ok {
					t.Fatalf("schema.properties.%s = %#v, want object", name, props[name])
				}
			}
			if !reflect.DeepEqual(props["type"].(map[string]any)["enum"], []string{tt.eventKey}) {
				t.Fatalf("schema.properties.type.enum = %#v, want %q", props["type"], tt.eventKey)
			}
		})
	}
}

func TestFlattenedSchemaDocumentsUseMessageDTO(t *testing.T) {
	for _, eventKey := range []string{EventMention, EventSingleChat, EventInChat, EventFromUser, EventAllSingleChat, EventAllGroupChat} {
		t.Run(eventKey, func(t *testing.T) {
			def, ok := Lookup(eventKey)
			if !ok {
				t.Fatalf("Lookup(%q) failed", eventKey)
			}
			doc := BuildSchemaDocumentForMode(def, true)
			if doc.JQRootPath != "." {
				t.Fatalf("jq_root_path = %q, want .", doc.JQRootPath)
			}
			props, ok := doc.Schema["properties"].(map[string]any)
			if !ok {
				t.Fatalf("schema.properties = %#v, want object", doc.Schema["properties"])
			}
			wantProperties := []string{
				"type", "event_id", "timestamp", "subscribe_id", "message_id",
				"conversation_id", "sender", "sender_open_dingtalk_id", "content",
				"create_time", "event_time", "quoted_message", "forward_messages",
			}
			if len(props) != len(wantProperties) {
				t.Fatalf("schema.properties = %#v, want exactly %d DTO fields", props, len(wantProperties))
			}
			for _, name := range wantProperties {
				if _, ok := props[name].(map[string]any); !ok {
					t.Fatalf("schema.properties.%s = %#v, want object", name, props[name])
				}
			}
			for _, transportField := range []string{"data", "headers", "seq", "event_type"} {
				if _, ok := props[transportField]; ok {
					t.Fatalf("flattened schema exposed transport field %q", transportField)
				}
			}
			quoted := props["quoted_message"].(map[string]any)
			if quoted["type"] != "object" {
				t.Fatalf("quoted_message schema = %#v, want object", quoted)
			}
			quotedProperties, ok := quoted["properties"].(map[string]any)
			if !ok || len(quotedProperties) != 6 {
				t.Fatalf("quoted_message properties = %#v, want six context fields", quoted["properties"])
			}
			forward := props["forward_messages"].(map[string]any)
			if forward["type"] != "array" {
				t.Fatalf("forward_messages schema = %#v, want array", forward)
			}
			items, ok := forward["items"].(map[string]any)
			if !ok || items["type"] != "object" {
				t.Fatalf("forward_messages items = %#v, want object", forward["items"])
			}
		})
	}
}

func TestTargetUIDEventSchemasRequireUserOrOpenDingTalkID(t *testing.T) {
	wantConstraints := &ParameterConstraints{
		RequireOneOf:      [][]string{{"user", "open-dingtalk-id"}},
		MutuallyExclusive: [][]string{{"user", "open-dingtalk-id"}},
	}
	for _, eventKey := range []string{
		EventSingleChat,
		EventFromUser,
		EventReadO2O,
		EventRecallO2O,
		EventReactionO2O,
	} {
		t.Run(eventKey, func(t *testing.T) {
			def, ok := Lookup(eventKey)
			if !ok {
				t.Fatalf("Lookup(%q) failed", eventKey)
			}
			if len(def.RequiredParams) != 0 {
				t.Fatalf("required_params = %#v, want no unconditional parameters", def.RequiredParams)
			}
			if !reflect.DeepEqual(def.Constraints, wantConstraints) {
				t.Fatalf("constraints = %#v, want %#v", def.Constraints, wantConstraints)
			}
			doc := BuildSchemaDocument(def)
			if !reflect.DeepEqual(doc.Constraints, wantConstraints) {
				t.Fatalf("schema constraints = %#v, want %#v", doc.Constraints, wantConstraints)
			}
		})
	}

	mention, _ := Lookup(EventMention)
	if len(mention.RequiredParams) != 0 {
		t.Fatalf("mention required_params = %#v, want none", mention.RequiredParams)
	}
	if mention.Constraints != nil {
		t.Fatalf("mention constraints = %#v, want none", mention.Constraints)
	}
	group, _ := Lookup(EventInChat)
	if want := []string{"group"}; !reflect.DeepEqual(group.RequiredParams, want) {
		t.Fatalf("group required_params = %#v, want %#v", group.RequiredParams, want)
	}
	if group.Constraints != nil {
		t.Fatalf("group constraints = %#v, want none", group.Constraints)
	}
	for _, eventKey := range []string{EventAllSingleChat, EventAllGroupChat} {
		def, _ := Lookup(eventKey)
		if len(def.RequiredParams) != 0 {
			t.Fatalf("%s required_params = %#v, want none", eventKey, def.RequiredParams)
		}
		if def.Constraints != nil {
			t.Fatalf("%s constraints = %#v, want none", eventKey, def.Constraints)
		}
	}
}

func TestDefinitionCopiesDoNotMutateRegistryConstraints(t *testing.T) {
	def, ok := Lookup(EventSingleChat)
	if !ok {
		t.Fatalf("Lookup(%q) failed", EventSingleChat)
	}
	def.Constraints.RequireOneOf[0][0] = "mutated"

	again, _ := Lookup(EventSingleChat)
	if got := again.Constraints.RequireOneOf[0][0]; got != "user" {
		t.Fatalf("registry constraint mutated through lookup copy: %q", got)
	}
}

func TestActionSchemaDocumentsMatchOutputDTOs(t *testing.T) {
	tests := []struct {
		name       string
		eventKeys  []string
		properties []string
	}{
		{
			name:      "read",
			eventKeys: []string{EventReadO2O, EventReadGroup},
			properties: []string{
				"type", "event_id", "timestamp", "subscribe_id", "message_id",
				"conversation_id", "reader", "reader_open_dingtalk_id", "sender",
				"sender_open_dingtalk_id", "read_time", "event_time",
			},
		},
		{
			name:      "recall",
			eventKeys: []string{EventRecallO2O, EventRecallGroup},
			properties: []string{
				"type", "event_id", "timestamp", "subscribe_id", "message_id",
				"conversation_id", "recaller", "recaller_open_dingtalk_id", "sender",
				"sender_open_dingtalk_id", "recall_time", "event_time",
			},
		},
		{
			name:      "reaction",
			eventKeys: []string{EventReactionO2O, EventReactionGroup},
			properties: []string{
				"type", "event_id", "timestamp", "subscribe_id", "message_id",
				"conversation_id", "operator", "operator_open_dingtalk_id", "reaction_name",
				"reaction_text", "operation_type", "operation_time", "sender",
				"sender_open_dingtalk_id", "event_time",
			},
		},
	}

	for _, tt := range tests {
		for _, eventKey := range tt.eventKeys {
			t.Run(tt.name+"/"+eventKey, func(t *testing.T) {
				def, ok := Lookup(eventKey)
				if !ok {
					t.Fatalf("Lookup(%q) failed", eventKey)
				}
				doc := BuildSchemaDocumentForMode(def, true)
				if doc.JQRootPath != "." {
					t.Fatalf("jq_root_path = %q, want .", doc.JQRootPath)
				}
				props, ok := doc.Schema["properties"].(map[string]any)
				if !ok {
					t.Fatalf("schema.properties = %#v", doc.Schema["properties"])
				}
				if len(props) != len(tt.properties) {
					t.Fatalf("schema properties = %#v, want exactly %d DTO fields", props, len(tt.properties))
				}
				for _, name := range tt.properties {
					if _, ok := props[name].(map[string]any); !ok {
						t.Fatalf("schema.properties.%s = %#v, want object", name, props[name])
					}
				}
				for _, internal := range []string{"payload", "uid", "corpid", "clientId", "filterSubId", "bizid"} {
					if _, ok := props[internal]; ok {
						t.Fatalf("schema exposed internal property %q", internal)
					}
				}
			})
		}
	}
}

func TestGroupLifecycleSchemaDocumentsUseConservativePayload(t *testing.T) {
	wantProperties := []string{"type", "event_id", "timestamp", "subscribe_id", "payload"}
	for _, eventKey := range []string{EventGroupUpdated, EventGroupDisbanded} {
		t.Run(eventKey, func(t *testing.T) {
			def, ok := Lookup(eventKey)
			if !ok {
				t.Fatalf("Lookup(%q) failed", eventKey)
			}
			if want := []string{"group"}; !reflect.DeepEqual(def.RequiredParams, want) {
				t.Fatalf("required_params = %#v, want %#v", def.RequiredParams, want)
			}
			doc := BuildSchemaDocumentForMode(def, true)
			props, ok := doc.Schema["properties"].(map[string]any)
			if !ok {
				t.Fatalf("schema.properties = %#v", doc.Schema["properties"])
			}
			if len(props) != len(wantProperties) {
				t.Fatalf("schema.properties = %#v, want exactly %d fields", props, len(wantProperties))
			}
			for _, name := range wantProperties {
				if _, ok := props[name].(map[string]any); !ok {
					t.Fatalf("schema.properties.%s = %#v, want object", name, props[name])
				}
			}
			payload := props["payload"].(map[string]any)
			if payload["type"] != "object" || payload["additionalProperties"] != true {
				t.Fatalf("schema.properties.payload = %#v, want open object", payload)
			}
		})
	}
}

func TestOAEventSchemaDocumentsMatchOutputDTO(t *testing.T) {
	tests := []struct {
		eventKey   string
		properties []string
	}{
		{
			eventKey: EventOAApprovalTaskCreated,
			properties: []string{
				"type", "event_id", "timestamp", "subscribe_id", "process_instance_id",
				"staff_id", "activity_id", "corp_id", "business_id", "process_code", "task_id", "title", "status", "create_time", "event_time",
			},
		},
		{
			eventKey: EventOAApprovalTaskFinished,
			properties: []string{
				"type", "event_id", "timestamp", "subscribe_id", "process_instance_id",
				"staff_id", "activity_id", "corp_id", "business_id", "process_code", "task_id", "title", "status", "result", "create_time",
				"finish_time", "event_time",
			},
		},
		{
			eventKey: EventOAApprovalTaskRedirected,
			properties: []string{
				"type", "event_id", "timestamp", "subscribe_id", "process_instance_id",
				"staff_id", "activity_id", "corp_id", "business_id", "process_code", "task_id", "title", "status", "result", "create_time",
				"finish_time", "event_time",
			},
		},
		{
			eventKey: EventOAApprovalInstanceStarted,
			properties: []string{
				"type", "event_id", "timestamp", "subscribe_id", "process_instance_id",
				"staff_id", "activity_id", "corp_id", "business_id", "process_code", "title", "status", "create_time", "event_time",
			},
		},
		{
			eventKey: EventOAApprovalInstanceCC,
			properties: []string{
				"type", "event_id", "timestamp", "subscribe_id", "process_instance_id",
				"staff_id", "activity_id", "corp_id", "business_id", "process_code", "title", "status", "create_time", "cc_time", "event_time",
			},
		},
		{
			eventKey: EventOAApprovalInstanceTerminated,
			properties: []string{
				"type", "event_id", "timestamp", "subscribe_id", "process_instance_id",
				"staff_id", "activity_id", "corp_id", "business_id", "process_code", "title", "status", "create_time", "finish_time", "event_time",
			},
		},
		{
			eventKey: EventOAApprovalInstanceFinished,
			properties: []string{
				"type", "event_id", "timestamp", "subscribe_id", "process_instance_id",
				"staff_id", "activity_id", "corp_id", "business_id", "process_code", "title", "status", "result", "create_time", "finish_time",
				"event_time",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.eventKey, func(t *testing.T) {
			def, ok := Lookup(tt.eventKey)
			if !ok {
				t.Fatalf("Lookup(%q) failed", tt.eventKey)
			}
			doc := BuildSchemaDocumentForMode(def, true)
			if doc.JQRootPath != "." {
				t.Fatalf("jq_root_path = %q, want .", doc.JQRootPath)
			}
			props, ok := doc.Schema["properties"].(map[string]any)
			if !ok || len(props) != len(tt.properties) {
				t.Fatalf("schema.properties = %#v, want exactly %d fields", doc.Schema["properties"], len(tt.properties))
			}
			for _, name := range tt.properties {
				if _, ok := props[name].(map[string]any); !ok {
					t.Fatalf("schema.properties.%s = %#v, want object", name, props[name])
				}
			}
			eventType := props["type"].(map[string]any)
			if !reflect.DeepEqual(eventType["enum"], []string{tt.eventKey}) {
				t.Fatalf("schema.properties.type.enum = %#v, want %q", eventType["enum"], tt.eventKey)
			}
			if _, ok := props["payload"]; ok {
				t.Fatalf("schema.properties exposed generic payload: %#v", props)
			}
			for _, name := range []string{"timestamp", "create_time", "finish_time", "cc_time", "event_time"} {
				property, exists := props[name].(map[string]any)
				if !exists {
					continue
				}
				if property["type"] != "integer" || property["format"] != "timestamp_ms" {
					t.Fatalf("schema.properties.%s = %#v, want timestamp_ms integer", name, property)
				}
			}
		})
	}
}

func TestGroupMemberSchemaDocumentsMatchOutputDTO(t *testing.T) {
	wantProperties := []string{
		"type", "event_id", "timestamp", "subscribe_id", "conversation_id",
		"operator", "operator_open_dingtalk_id", "members", "event_time",
	}
	for _, eventKey := range []string{EventGroupMemberAdded, EventGroupMemberExited} {
		t.Run(eventKey, func(t *testing.T) {
			def, ok := Lookup(eventKey)
			if !ok {
				t.Fatalf("Lookup(%q) failed", eventKey)
			}
			if want := []string{"group"}; !reflect.DeepEqual(def.RequiredParams, want) {
				t.Fatalf("required_params = %#v, want %#v", def.RequiredParams, want)
			}
			doc := BuildSchemaDocumentForMode(def, true)
			props, ok := doc.Schema["properties"].(map[string]any)
			if !ok || len(props) != len(wantProperties) {
				t.Fatalf("schema.properties = %#v, want exactly %d fields", doc.Schema["properties"], len(wantProperties))
			}
			for _, name := range wantProperties {
				if _, ok := props[name].(map[string]any); !ok {
					t.Fatalf("schema.properties.%s = %#v, want object", name, props[name])
				}
			}
			members := props["members"].(map[string]any)
			if members["type"] != "array" {
				t.Fatalf("schema.properties.members = %#v, want array", members)
			}
			items, ok := members["items"].(map[string]any)
			if !ok || items["type"] != "object" {
				t.Fatalf("schema.properties.members.items = %#v, want object", members["items"])
			}
			memberProps, ok := items["properties"].(map[string]any)
			if !ok || len(memberProps) != 2 {
				t.Fatalf("schema.properties.members.items.properties = %#v", items["properties"])
			}
			for _, name := range []string{"nick", "open_dingtalk_id"} {
				if _, ok := memberProps[name].(map[string]any); !ok {
					t.Fatalf("member schema missing %q: %#v", name, memberProps)
				}
			}
			if _, ok := props["payload"]; ok {
				t.Fatalf("group member schema exposed generic payload: %#v", props)
			}
		})
	}
}

func TestBuildRuleParamMention(t *testing.T) {
	rule, param, err := BuildRuleParam(EventMention, RuleOptions{})
	if err != nil {
		t.Fatalf("BuildRuleParam() error = %v", err)
	}
	if rule != "at" {
		t.Fatalf("rule = %q, want at", rule)
	}
	if len(param) != 0 {
		t.Fatalf("param = %#v, want empty map", param)
	}
}

func TestBuildRuleParamAllEvents(t *testing.T) {
	for _, eventKey := range []string{
		EventAllSingleChat,
		EventAllGroupChat,
		EventOAApprovalTaskCreated,
		EventOAApprovalTaskFinished,
		EventOAApprovalTaskRedirected,
		EventOAApprovalInstanceStarted,
		EventOAApprovalInstanceCC,
		EventOAApprovalInstanceTerminated,
		EventOAApprovalInstanceFinished,
		EventYidaApprovalTaskCreated,
		EventVoIPCallReceiveInvite,
		EventVoIPCallEnded,
	} {
		t.Run(eventKey, func(t *testing.T) {
			rule, param, err := BuildRuleParam(eventKey, RuleOptions{})
			if err != nil {
				t.Fatalf("BuildRuleParam() error = %v", err)
			}
			if rule != "all" || len(param) != 0 {
				t.Fatalf("rule = %q, param = %#v; want all and empty map", rule, param)
			}
			for name, opts := range map[string]RuleOptions{
				"user":             {UserID: "staff-1"},
				"open-dingtalk-id": {OpenDingTalkID: "open-user-1"},
				"group":            {GroupID: "cid-1"},
			} {
				if _, _, err := BuildRuleParam(eventKey, opts); err == nil || !strings.Contains(err.Error(), "--"+name+" is not supported for "+eventKey) {
					t.Fatalf("%s error = %v, want unsupported flag", name, err)
				}
			}
		})
	}
}

func TestBuildRuleParamCardActionEventUsesEmptyObject(t *testing.T) {
	rule, param, err := BuildRuleParam(EventCardAction, RuleOptions{})
	if err != nil {
		t.Fatalf("BuildRuleParam() error = %v", err)
	}
	if rule != "all" || param == nil || len(param) != 0 {
		t.Fatalf("rule = %q, param = %#v; want all and empty map", rule, param)
	}
	for name, opts := range map[string]RuleOptions{
		"user":             {UserID: "staff-1"},
		"open-dingtalk-id": {OpenDingTalkID: "open-user-1"},
		"group":            {GroupID: "cid-1"},
		"role-types":       {RoleTypes: []string{"executor"}},
	} {
		if _, _, err := BuildRuleParam(EventCardAction, opts); err == nil || !strings.Contains(err.Error(), "--"+name+" is not supported") {
			t.Fatalf("%s error = %v, want unsupported flag", name, err)
		}
	}
}

func TestCrossPlatformCoverageBuildRuleParamTodoEvents(t *testing.T) {
	for _, eventKey := range []string{EventTodoTaskCreated, EventTodoTaskUpdated, EventTodoTaskDeleted} {
		t.Run(eventKey+"/default", func(t *testing.T) {
			rule, param, err := BuildRuleParam(eventKey, RuleOptions{})
			if err != nil {
				t.Fatalf("BuildRuleParam() error = %v", err)
			}
			want := map[string]any{"roleTypes": []string{"creator", "executor", "participant"}}
			if rule != "all" || !reflect.DeepEqual(param, want) {
				t.Fatalf("rule = %q, param = %#v; want all, %#v", rule, param, want)
			}
		})
		t.Run(eventKey+"/canonical", func(t *testing.T) {
			_, param, err := BuildRuleParam(eventKey, RuleOptions{RoleTypes: []string{"participant", "creator"}})
			if err != nil {
				t.Fatalf("BuildRuleParam() error = %v", err)
			}
			want := map[string]any{"roleTypes": []string{"creator", "participant"}}
			if !reflect.DeepEqual(param, want) {
				t.Fatalf("param = %#v, want %#v", param, want)
			}
		})
		for name, opts := range map[string]RuleOptions{
			"invalid-role":     {RoleTypes: []string{"owner"}},
			"duplicate-role":   {RoleTypes: []string{"creator", "creator"}},
			"user":             {UserID: "staff-1"},
			"open-dingtalk-id": {OpenDingTalkID: "open-id-1"},
			"group":            {GroupID: "cid-1"},
		} {
			t.Run(eventKey+"/"+name, func(t *testing.T) {
				if _, _, err := BuildRuleParam(eventKey, opts); err == nil {
					t.Fatalf("BuildRuleParam() error = nil, want validation failure")
				}
			})
		}
	}
	_, param, err := BuildRuleParam(EventTodoTaskCreated, RuleOptions{RoleTypes: []string{"creator,,participant"}})
	if err != nil {
		t.Fatalf("BuildRuleParam() empty role segment error = %v", err)
	}
	want := map[string]any{"roleTypes": []string{"creator", "participant"}}
	if !reflect.DeepEqual(param, want) {
		t.Fatalf("empty role segment param = %#v, want %#v", param, want)
	}
	if _, _, err := BuildRuleParam(EventMention, RuleOptions{RoleTypes: []string{"creator"}}); err == nil || !strings.Contains(err.Error(), "--role-types is not supported") {
		t.Fatalf("non-Todo role-types error = %v", err)
	}
}

func TestBuildRuleParamSingleChatRequiresPeer(t *testing.T) {
	_, _, err := BuildRuleParam(EventSingleChat, RuleOptions{})
	if err == nil || !strings.Contains(err.Error(), "one of --user or --open-dingtalk-id is required") {
		t.Fatalf("error = %v, want target identity requirement", err)
	}
}

func TestBuildRuleParamSingleChatUserIDMapsToStaffID(t *testing.T) {
	rule, param, err := BuildRuleParam(EventSingleChat, RuleOptions{UserID: "staff-1"})
	if err != nil {
		t.Fatalf("BuildRuleParam() error = %v", err)
	}
	if rule != "singleChat" {
		t.Fatalf("rule = %q, want singleChat", rule)
	}
	if param["targetUidType"] != "staffId" || param["targetUid"] != "staff-1" {
		t.Fatalf("param = %#v", param)
	}
}

func TestBuildRuleParamSingleChatOpenDingTalkID(t *testing.T) {
	rule, param, err := BuildRuleParam(EventSingleChat, RuleOptions{OpenDingTalkID: "open-user-1"})
	if err != nil {
		t.Fatalf("BuildRuleParam() error = %v", err)
	}
	if rule != "singleChat" {
		t.Fatalf("rule = %q, want singleChat", rule)
	}
	if param["targetUidType"] != "openDingtalkId" || param["targetUid"] != "open-user-1" {
		t.Fatalf("param = %#v", param)
	}
}

func TestBuildRuleParamSender(t *testing.T) {
	_, _, err := BuildRuleParam(EventFromUser, RuleOptions{})
	if err == nil || !strings.Contains(err.Error(), "one of --user or --open-dingtalk-id is required") {
		t.Fatalf("error = %v, want sender requirement", err)
	}

	rule, param, err := BuildRuleParam(EventFromUser, RuleOptions{UserID: "staff-1"})
	if err != nil {
		t.Fatalf("BuildRuleParam() error = %v", err)
	}
	if rule != "sender" {
		t.Fatalf("rule = %q, want sender", rule)
	}
	if param["targetUidType"] != "staffId" || param["targetUid"] != "staff-1" {
		t.Fatalf("param = %#v", param)
	}

	rule, param, err = BuildRuleParam(EventFromUser, RuleOptions{OpenDingTalkID: "open-user-1"})
	if err != nil {
		t.Fatalf("BuildRuleParam(openDingtalkId) error = %v", err)
	}
	if rule != "sender" || param["targetUidType"] != "openDingtalkId" || param["targetUid"] != "open-user-1" {
		t.Fatalf("openDingtalkId rule = %q, param = %#v", rule, param)
	}
}

func TestBuildRuleParamGroup(t *testing.T) {
	_, _, err := BuildRuleParam(EventInChat, RuleOptions{})
	if err == nil || !strings.Contains(err.Error(), "--group is required") {
		t.Fatalf("error = %v, want group requirement", err)
	}

	rule, param, err := BuildRuleParam(EventInChat, RuleOptions{GroupID: "cid-1"})
	if err != nil {
		t.Fatalf("BuildRuleParam() error = %v", err)
	}
	if rule != "group" {
		t.Fatalf("rule = %q, want group", rule)
	}
	if param["openConversationId"] != "cid-1" {
		t.Fatalf("param = %#v", param)
	}
}

func TestBuildRuleParamGroupRejectsMultiValue(t *testing.T) {
	groupEvents := []string{
		EventInChat, EventReadGroup, EventRecallGroup, EventReactionGroup,
		EventGroupUpdated, EventGroupMemberAdded, EventGroupMemberExited, EventGroupDisbanded,
	}
	multiValues := []string{"cid-1,cid-2", "cid-1, cid-2", ",cid-1", "cid-1,", "cid-1，cid-2"}

	for _, eventKey := range groupEvents {
		t.Run(eventKey, func(t *testing.T) {
			for _, groupID := range multiValues {
				if _, _, err := BuildRuleParam(eventKey, RuleOptions{GroupID: groupID}); err == nil ||
					!strings.Contains(err.Error(), "--group 仅支持单个 openConversationId，多群请分别创建订阅") {
					t.Fatalf("BuildRuleParam(%q) error = %v, want single-group rejection", groupID, err)
				}
			}
			if _, _, err := BuildRuleParam(eventKey, RuleOptions{}); err == nil ||
				!strings.Contains(err.Error(), "--group is required for "+eventKey) {
				t.Fatalf("BuildRuleParam() error = %v, want group requirement", err)
			}
			rule, param, err := BuildRuleParam(eventKey, RuleOptions{GroupID: " cid-1 "})
			if err != nil {
				t.Fatalf("BuildRuleParam(single) error = %v", err)
			}
			if rule != "group" || param["openConversationId"] != "cid-1" {
				t.Fatalf("rule = %q, param = %#v", rule, param)
			}
		})
	}
}

func TestBuildRuleParamActionEvents(t *testing.T) {
	for _, eventKey := range []string{EventReadO2O, EventRecallO2O, EventReactionO2O} {
		t.Run(eventKey, func(t *testing.T) {
			if _, _, err := BuildRuleParam(eventKey, RuleOptions{}); err == nil || !strings.Contains(err.Error(), "one of --user or --open-dingtalk-id is required for "+eventKey) {
				t.Fatalf("missing target identity error = %v", err)
			}
			if _, _, err := BuildRuleParam(eventKey, RuleOptions{GroupID: "cid-1"}); err == nil || !strings.Contains(err.Error(), "--group is not supported for "+eventKey) {
				t.Fatalf("wrong group error = %v", err)
			}
			rule, param, err := BuildRuleParam(eventKey, RuleOptions{UserID: "staff-1"})
			if err != nil {
				t.Fatal(err)
			}
			if rule != "singleChat" || param["targetUid"] != "staff-1" || param["targetUidType"] != "staffId" {
				t.Fatalf("rule = %q, param = %#v", rule, param)
			}
			rule, param, err = BuildRuleParam(eventKey, RuleOptions{OpenDingTalkID: "open-user-1"})
			if err != nil {
				t.Fatal(err)
			}
			if rule != "singleChat" || param["targetUid"] != "open-user-1" || param["targetUidType"] != "openDingtalkId" {
				t.Fatalf("openDingtalkId rule = %q, param = %#v", rule, param)
			}
		})
	}

	for _, eventKey := range []string{EventReadGroup, EventRecallGroup, EventReactionGroup, EventGroupUpdated, EventGroupMemberAdded, EventGroupMemberExited, EventGroupDisbanded} {
		t.Run(eventKey, func(t *testing.T) {
			if _, _, err := BuildRuleParam(eventKey, RuleOptions{}); err == nil || !strings.Contains(err.Error(), "--group is required for "+eventKey) {
				t.Fatalf("missing group error = %v", err)
			}
			if _, _, err := BuildRuleParam(eventKey, RuleOptions{UserID: "staff-1"}); err == nil || !strings.Contains(err.Error(), "--user is not supported for "+eventKey) {
				t.Fatalf("wrong user error = %v", err)
			}
			if _, _, err := BuildRuleParam(eventKey, RuleOptions{OpenDingTalkID: "open-user-1"}); err == nil || !strings.Contains(err.Error(), "--open-dingtalk-id is not supported for "+eventKey) {
				t.Fatalf("wrong openDingtalkId error = %v", err)
			}
			rule, param, err := BuildRuleParam(eventKey, RuleOptions{GroupID: "cid-1"})
			if err != nil {
				t.Fatal(err)
			}
			if rule != "group" || param["openConversationId"] != "cid-1" {
				t.Fatalf("rule = %q, param = %#v", rule, param)
			}
		})
	}
}

func TestBuildRuleParamRejectsWrongScopedFlags(t *testing.T) {
	if _, _, err := BuildRuleParam(EventMention, RuleOptions{UserID: "staff-1"}); err == nil || !strings.Contains(err.Error(), "--user is not supported for "+EventMention) {
		t.Fatalf("mention with user error = %v, want unsupported user", err)
	}
	if _, _, err := BuildRuleParam(EventSingleChat, RuleOptions{UserID: "staff-1", GroupID: "cid-1"}); err == nil || !strings.Contains(err.Error(), "--group is not supported for "+EventSingleChat) {
		t.Fatalf("singleChat with group error = %v, want unsupported group", err)
	}
	if _, _, err := BuildRuleParam(EventSingleChat, RuleOptions{UserID: "staff-1", OpenDingTalkID: "open-user-1"}); err == nil || !strings.Contains(err.Error(), "--user and --open-dingtalk-id are mutually exclusive for "+EventSingleChat) {
		t.Fatalf("singleChat with both identities error = %v, want mutually exclusive", err)
	}
	if _, _, err := BuildRuleParam(EventMention, RuleOptions{OpenDingTalkID: "open-user-1"}); err == nil || !strings.Contains(err.Error(), "--open-dingtalk-id is not supported for "+EventMention) {
		t.Fatalf("mention with openDingtalkId error = %v, want unsupported openDingtalkId", err)
	}
	if _, _, err := BuildRuleParam(EventInChat, RuleOptions{UserID: "staff-1", GroupID: "cid-1"}); err == nil || !strings.Contains(err.Error(), "--user is not supported for "+EventInChat) {
		t.Fatalf("group with user error = %v, want unsupported user", err)
	}
	if _, _, err := BuildRuleParam(EventInChat, RuleOptions{OpenDingTalkID: "open-user-1", GroupID: "cid-1"}); err == nil || !strings.Contains(err.Error(), "--open-dingtalk-id is not supported for "+EventInChat) {
		t.Fatalf("group with openDingtalkId error = %v, want unsupported openDingtalkId", err)
	}
}

func TestBuildFilterQueryAndJSON(t *testing.T) {
	filter, canonical, err := BuildFilter(`{"field":"conversation_id","op":"eq","value":"cid1"}`, "P0, 故障")
	if err != nil {
		t.Fatalf("BuildFilter() error = %v", err)
	}
	m := filter.(map[string]any)
	parts := m["and"].([]any)
	if len(parts) != 2 {
		t.Fatalf("parts len = %d, want 2", len(parts))
	}
	if !strings.Contains(canonical, "contains_any") {
		t.Fatalf("canonical = %s, want contains_any", canonical)
	}
	if !strings.Contains(canonical, "payload.body.content") || strings.Contains(canonical, "message.text") {
		t.Fatalf("canonical = %s, want query filter on payload.body.content only", canonical)
	}
	if !strings.Contains(canonical, "payload.body.openConversationId") || strings.Contains(canonical, "conversation_id") {
		t.Fatalf("canonical = %s, want conversation_id alias mapped to payload.body.openConversationId", canonical)
	}
}

func TestSupportsMessageFilter(t *testing.T) {
	for _, eventKey := range []string{
		EventMention,
		EventSingleChat,
		EventInChat,
		EventFromUser,
		EventAllSingleChat,
		EventAllGroupChat,
	} {
		if !SupportsMessageFilter(eventKey) {
			t.Fatalf("SupportsMessageFilter(%q) = false, want true", eventKey)
		}
	}
	for _, eventKey := range []string{
		EventReadO2O,
		EventReactionGroup,
		EventGroupUpdated,
		EventOAApprovalTaskCreated,
		EventOAApprovalTaskFinished,
		EventOAApprovalTaskRedirected,
		EventOAApprovalInstanceStarted,
		EventOAApprovalInstanceCC,
		EventOAApprovalInstanceTerminated,
		EventOAApprovalInstanceFinished,
		EventVoIPCallReceiveInvite,
		EventVoIPCallEnded,
		EventTodoTaskCreated,
		EventTodoTaskUpdated,
		EventTodoTaskDeleted,
		EventCardAction,
		"unknown_event",
	} {
		if SupportsMessageFilter(eventKey) {
			t.Fatalf("SupportsMessageFilter(%q) = true, want false", eventKey)
		}
	}
}

func TestIdempotencyKeyUsesLocalIdentityKey(t *testing.T) {
	left := Identity{LocalSubject: "refresh:left", ClientID: "client-1", SourceID: "open"}
	right := Identity{LocalSubject: "refresh:right", ClientID: "client-1", SourceID: "open"}
	ruleParam := map[string]any{"targetUid": "test-user-001", "targetUidType": "staffId"}
	leftKey := IdempotencyKey(left, EventSingleChat, "singleChat", ruleParam, "")
	rightKey := IdempotencyKey(right, EventSingleChat, "singleChat", ruleParam, "")
	if leftKey == rightKey {
		t.Fatalf("idempotency key collapsed for different local subjects: %s", leftKey)
	}
}

func TestIdempotencyKeySeparatesTargetUIDTypes(t *testing.T) {
	identity := Identity{LocalSubject: "refresh:subject", ClientID: "client-1", SourceID: "open"}
	staffIDKey := IdempotencyKey(identity, EventSingleChat, "singleChat", map[string]any{
		"targetUid":     "same-value",
		"targetUidType": "staffId",
	}, "")
	openIDKey := IdempotencyKey(identity, EventSingleChat, "singleChat", map[string]any{
		"targetUid":     "same-value",
		"targetUidType": "openDingtalkId",
	}, "")
	if staffIDKey == openIDKey {
		t.Fatalf("idempotency key collapsed for different targetUidType: %s", staffIDKey)
	}
}

func TestCrossPlatformCoverageBuildRuleParamRejectsBlankKeyAndAppEventTargets(t *testing.T) {
	if _, _, err := BuildRuleParam("   ", RuleOptions{}); err == nil || !strings.Contains(err.Error(), "unknown personal event key") {
		t.Fatalf("blank key error = %v", err)
	}
	for name, opts := range map[string]RuleOptions{
		"--open-dingtalk-id": {OpenDingTalkID: "ou-1"},
		"--group":            {GroupID: "cid-1"},
		"--role-types":       {RoleTypes: []string{"creator"}},
	} {
		if _, _, err := BuildRuleParam("app_user_demo_event", opts); err == nil || !strings.Contains(err.Error(), name) {
			t.Fatalf("%s rejection error = %v", name, err)
		}
	}
}
