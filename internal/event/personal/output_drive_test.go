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
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/transport"
)

const (
	driveNodeUUID       = "0123456789abcdef0123456789abcdef"
	driveGroupCID       = "cidQ=+xABCDEFghijk"
	driveCreatePayload  = `{"bizid":"BIZ_CREATE","event_time":1700000000100,"corpid":"CORP_PLACEHOLDER","orgId":"ORG_PLACEHOLDER","uid":"UID_PLACEHOLDER","filterSubId":"sub-1","body":{"schemaVersion":1,"resourceType":"my_file","nodeId":"NODE_PLACEHOLDER","name":"NAME_PLACEHOLDER","nodeType":"file","contentType":"alidoc"}}`
	driveRenamePayload  = `{"bizid":"BIZ_RENAME","event_time":1700000000200,"body":{"schemaVersion":1,"resourceType":"node","nodeId":"NODE_PLACEHOLDER","name":"NEW_NAME_PLACEHOLDER","change":{"newName":"NEW_NAME_PLACEHOLDER","oldName":"OLD_NAME_PLACEHOLDER"}}}`
	driveCommentPayload = `{"bizid":"BIZ_COMMENT","event_time":1700000000300,"body":{"schemaVersion":1,"resourceType":"my_wiki","nodeId":"NODE_PLACEHOLDER","comment":{"commentKey":"COMMENT_PLACEHOLDER","content":"CONTENT_PLACEHOLDER","contentTruncated":true}}}`
	driveMemberPayload  = `{"bizid":"BIZ_MEMBER","event_time":1700000000400,"body":{"schemaVersion":1,"resourceType":"team_file","nodeId":"NODE_PLACEHOLDER","permission":{"mode":"add","outer":true,"members":[{"userId":"STAFF_PLACEHOLDER","role":"manager","oldRole":"editor"},{"deptId":"DEPT_PLACEHOLDER","role":"editor"}]}}}`
	driveSharePayload   = `{"bizid":"BIZ_SHARE","event_time":1700000000500,"body":{"schemaVersion":1,"resourceType":"node","nodeId":"NODE_PLACEHOLDER","permission":{"mode":"share","outer":false,"oldShareScope":{"visibility":"private","canSearch":false},"shareScope":{"visibility":"org","partnerIncluded":true,"nodeRole":"editor","canSearch":true,"canRecommend":true,"requirePassword":true,"expireAt":1700003600000,"expireDays":7}}}}`
)

func driveEventData(key, payload string) string {
	return `{"eventId":"platform-event","eventKey":"` + key + `","occurredAtMs":1234,"subId":"sub-1","payload":` + payload + `}`
}

func driveOutputFields(t *testing.T, value any) map[string]any {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"UID_PLACEHOLDER", "ORG_PLACEHOLDER", "CORP_PLACEHOLDER", "receivers", "password"} {
		if strings.Contains(string(encoded), leak) {
			t.Fatalf("output leaked %s: %s", leak, encoded)
		}
	}
	var fields map[string]any
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	return fields
}

var driveNodeEventKeys = []string{
	EventDriveNodeCreate, EventDriveNodeEdit, EventDriveNodeRecycle, EventDriveNodeRename,
	EventDriveNodeCommentCreate, EventDriveNodeCommentModify, EventDriveNodeCommentDelete,
	EventDriveNodeMemberAdd, EventDriveNodeMemberModify, EventDriveNodeMemberRemove,
	EventDriveNodeShareScopeChange,
}

func TestCrossPlatformCoverageDriveNodeEventDefinitions(t *testing.T) {
	for _, key := range driveNodeEventKeys {
		t.Run(key, func(t *testing.T) {
			def, ok := Lookup(key)
			if !ok || def.Category != "drive" || !def.Public || def.Status != StatusEnabled || def.Auth["identity"] != "user" || def.RuleType != "resource" {
				t.Fatalf("definition: %#v", def)
			}
			if len(def.RequiredParams) != 1 || def.RequiredParams[0] != "resource-type" {
				t.Fatalf("required params: %#v", def.RequiredParams)
			}
			rule, param, err := BuildRuleParam(key, RuleOptions{ResourceType: "my_file"})
			if err != nil || rule != "resource" {
				t.Fatalf("rule: %s %v", rule, err)
			}
			if len(param) != 1 || param["resourceType"] != "my_file" {
				t.Fatalf("param: %#v", param)
			}
			for _, opts := range []RuleOptions{
				{UserID: "USER_PLACEHOLDER", ResourceType: "my_file"},
				{OpenDingTalkID: "OPEN_ID_PLACEHOLDER", ResourceType: "my_file"},
				{GroupID: "GROUP_PLACEHOLDER", ResourceType: "my_file"},
				{RoleTypes: []string{"creator"}, ResourceType: "my_file"},
				{RuleType: "all", ResourceType: "my_file"},
			} {
				if _, _, err := BuildRuleParam(key, opts); err == nil {
					t.Fatalf("accepted option %#v", opts)
				}
			}
			req := (&Client{}).buildCreateRequest(CreateSubscriptionRequest{EventKey: key, RuleType: rule, RuleParam: param})
			if req.FilterRule != `{"resourceType":"my_file"}` || req.EventKey != key {
				t.Fatalf("request: %#v", req)
			}
		})
	}
}

func TestCrossPlatformCoverageDriveNodeRuleParamScopes(t *testing.T) {
	uuid := driveNodeUUID
	for _, tc := range []struct {
		name         string
		opts         RuleOptions
		wantParam    map[string]any
		wantRejected bool
	}{
		{"my_file", RuleOptions{ResourceType: "my_file"}, map[string]any{"resourceType": "my_file"}, false},
		{"my_wiki", RuleOptions{ResourceType: "my_wiki"}, map[string]any{"resourceType": "my_wiki"}, false},
		{"my_file with resource-id", RuleOptions{ResourceType: "my_file", ResourceID: uuid}, nil, true},
		{"my_wiki with resource-id", RuleOptions{ResourceType: "my_wiki", ResourceID: uuid}, nil, true},
		{"team_file", RuleOptions{ResourceType: "team_file", ResourceID: uuid}, map[string]any{"resourceType": "team_file", "resourceId": uuid}, false},
		{"team_wiki", RuleOptions{ResourceType: "team_wiki", ResourceID: uuid}, map[string]any{"resourceType": "team_wiki", "resourceId": uuid}, false},
		{"node", RuleOptions{ResourceType: "node", ResourceID: uuid}, map[string]any{"resourceType": "node", "resourceId": uuid}, false},
		{"team_file missing resource-id", RuleOptions{ResourceType: "team_file"}, nil, true},
		{"node missing resource-id", RuleOptions{ResourceType: "node"}, nil, true},
		{"node invalid dentryUuid", RuleOptions{ResourceType: "node", ResourceID: "short"}, nil, true},
		{"node dentryUuid with dash", RuleOptions{ResourceType: "node", ResourceID: strings.Repeat("a", 31) + "-"}, nil, true},
		{"group", RuleOptions{ResourceType: "group", ResourceID: driveGroupCID}, map[string]any{"resourceType": "group", "resourceId": driveGroupCID}, false},
		{"group missing resource-id", RuleOptions{ResourceType: "group"}, nil, true},
		{"group multiple ids", RuleOptions{ResourceType: "group", ResourceID: driveGroupCID + "," + driveGroupCID}, nil, true},
		{"group non-cid", RuleOptions{ResourceType: "group", ResourceID: "cid"}, nil, true},
		{"org scope", RuleOptions{ResourceType: "org"}, nil, true},
		{"unknown scope", RuleOptions{ResourceType: "workspace"}, nil, true},
		{"missing scope", RuleOptions{}, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rule, param, err := BuildRuleParam(EventDriveNodeCreate, tc.opts)
			if tc.wantRejected {
				if err == nil {
					t.Fatalf("expected rejection, got rule %s param %#v", rule, param)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(param) != len(tc.wantParam) {
				t.Fatalf("param = %#v, want %#v", param, tc.wantParam)
			}
			for k, v := range tc.wantParam {
				if param[k] != v {
					t.Fatalf("param[%s] = %#v, want %#v", k, param[k], v)
				}
			}
		})
	}
}

func TestCrossPlatformCoverageDriveTargetOptionsHint(t *testing.T) {
	for _, tc := range []struct {
		name                          string
		userID, openDingTalkID, group string
		want                          string
	}{
		{"user", "someone", "", "", "--user is not supported for " + EventDriveNodeCreate + "; 文档事件请用 --resource-type/--resource-id"},
		{"open-dingtalk-id", "", "open-id", "", "--open-dingtalk-id is not supported for " + EventDriveNodeCreate + "; 文档事件请用 --resource-type/--resource-id"},
		{"group", "", "", driveGroupCID, "--group is not supported for " + EventDriveNodeCreate + "; 群空间场域请用 --resource-type group --resource-id <openConversationId>"},
		{"blank values", " ", "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateDriveTargetOptions(EventDriveNodeCreate, tc.userID, tc.openDingTalkID, tc.group)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("expected nil, got %v", err)
				}
			} else if err == nil || err.Error() != tc.want {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
			_, _, ruleErr := BuildRuleParam(EventDriveNodeCreate, RuleOptions{
				ResourceType:   "my_file",
				UserID:         tc.userID,
				OpenDingTalkID: tc.openDingTalkID,
				GroupID:        tc.group,
			})
			if tc.want == "" {
				if ruleErr != nil {
					t.Fatalf("BuildRuleParam rejected valid scope: %v", ruleErr)
				}
			} else if ruleErr == nil || ruleErr.Error() != tc.want {
				t.Fatalf("BuildRuleParam error = %v, want same hint %q", ruleErr, tc.want)
			}
		})
	}
}

func TestCrossPlatformCoverageDriveNodeFilterRuleWireForm(t *testing.T) {
	for _, tc := range []struct {
		name     string
		opts     RuleOptions
		wantRule string
	}{
		{"personal", RuleOptions{ResourceType: "my_file"}, `{"resourceType":"my_file"}`},
		{"team", RuleOptions{ResourceType: "team_wiki", ResourceID: driveNodeUUID}, `{"resourceId":"` + driveNodeUUID + `","resourceType":"team_wiki"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rule, param, err := BuildRuleParam(EventDriveNodeMemberAdd, tc.opts)
			if err != nil {
				t.Fatal(err)
			}
			if rule != "resource" {
				t.Fatalf("rule = %q", rule)
			}
			req := (&Client{}).buildCreateRequest(CreateSubscriptionRequest{EventKey: EventDriveNodeMemberAdd, RuleType: rule, RuleParam: param})
			if req.FilterRule != tc.wantRule {
				t.Fatalf("filterRule = %q, want %q", req.FilterRule, tc.wantRule)
			}
			if strings.Contains(req.FilterRule, "corpId") {
				t.Fatalf("filterRule must never carry corpId: %q", req.FilterRule)
			}
		})
	}
}

func TestCrossPlatformCoverageDriveNodeEventSchemaFields(t *testing.T) {
	// All 11 events share the single DriveNodeEventOutput struct, so every
	// optional layer field appears in each event schema; only assert presence.
	common := []string{"type", "event_id", "timestamp", "subscribe_id", "biz_id", "event_time", "schema_version", "resource_type", "node_id", "projection_error", "change", "comment", "permission"}
	for _, key := range driveNodeEventKeys {
		props := outputSchema(key)["properties"].(map[string]any)
		for _, name := range common {
			if _, ok := props[name]; !ok {
				t.Fatalf("%s schema missing %s: %#v", key, name, props)
			}
		}
	}
	change := outputSchema(EventDriveNodeRename)["properties"].(map[string]any)["change"].(map[string]any)
	changeProps, _ := change["properties"].(map[string]any)
	for _, name := range []string{"new_name", "old_name"} {
		if _, ok := changeProps[name]; !ok {
			t.Fatalf("change schema missing %s: %#v", name, change)
		}
	}
	comment := outputSchema(EventDriveNodeCommentCreate)["properties"].(map[string]any)["comment"].(map[string]any)
	commentProps, _ := comment["properties"].(map[string]any)
	for _, name := range []string{"comment_id", "content", "content_truncated"} {
		if _, ok := commentProps[name]; !ok {
			t.Fatalf("comment schema missing %s: %#v", name, comment)
		}
	}
	permission := outputSchema(EventDriveNodeMemberAdd)["properties"].(map[string]any)["permission"].(map[string]any)
	permissionProps, _ := permission["properties"].(map[string]any)
	if _, ok := permissionProps["members"]; !ok {
		t.Fatalf("permission schema missing members: %#v", permission)
	}
	scope := outputSchema(EventDriveNodeShareScopeChange)["properties"].(map[string]any)["permission"].(map[string]any)
	scopeProps, _ := scope["properties"].(map[string]any)
	shareScope, _ := scopeProps["share_scope"].(map[string]any)
	shareProps, _ := shareScope["properties"].(map[string]any)
	for _, name := range []string{"visibility", "partner_included", "node_role", "can_search", "can_recommend", "require_password", "expire_at", "expire_days"} {
		if _, ok := shareProps[name]; !ok {
			t.Fatalf("share_scope schema missing %s: %#v", name, shareScope)
		}
	}
	if _, ok := shareProps["password"]; ok {
		t.Fatal("share_scope schema must never expose password")
	}
}

func TestCrossPlatformCoverageDriveNodeEventProjectionFull(t *testing.T) {
	created, err := ProjectOutput(transport.Event{Data: driveEventData(EventDriveNodeCreate, driveCreatePayload)})
	if err != nil {
		t.Fatal(err)
	}
	c := created.(DriveNodeEventOutput)
	if c.Type != EventDriveNodeCreate || c.EventID != "platform-event" || c.Timestamp != 1234 || c.SubscribeID != "sub-1" ||
		c.BizID != "BIZ_CREATE" || c.EventTime != 1700000000100 || c.SchemaVersion != 1 ||
		c.ResourceType != "my_file" || c.NodeID != "NODE_PLACEHOLDER" || c.Name != "NAME_PLACEHOLDER" ||
		c.NodeType != "file" || c.ContentType != "alidoc" || c.Change != nil || c.Comment != nil || c.Permission != nil || c.ProjectionError != "" {
		t.Fatalf("create: %#v", c)
	}
	if _, ok := driveOutputFields(t, c)["projection_error"]; ok {
		t.Fatal("valid create event must not carry projection_error")
	}

	renamed, err := ProjectOutput(transport.Event{Data: driveEventData(EventDriveNodeRename, driveRenamePayload)})
	if err != nil {
		t.Fatal(err)
	}
	r := renamed.(DriveNodeEventOutput)
	if r.BizID != "BIZ_RENAME" || r.Change == nil || r.Change.NewName != "NEW_NAME_PLACEHOLDER" || r.Change.OldName != "OLD_NAME_PLACEHOLDER" || r.Comment != nil {
		t.Fatalf("rename: %#v", r)
	}

	commented, err := ProjectOutput(transport.Event{Data: driveEventData(EventDriveNodeCommentModify, driveCommentPayload)})
	if err != nil {
		t.Fatal(err)
	}
	m := commented.(DriveNodeEventOutput)
	if m.BizID != "BIZ_COMMENT" || m.Comment == nil || m.Comment.CommentID != "COMMENT_PLACEHOLDER" ||
		m.Comment.Content != "CONTENT_PLACEHOLDER" || !m.Comment.ContentTruncated || m.Permission != nil {
		t.Fatalf("comment: %#v", m)
	}

	member, err := ProjectOutput(transport.Event{Data: driveEventData(EventDriveNodeMemberModify, driveMemberPayload)})
	if err != nil {
		t.Fatal(err)
	}
	p := member.(DriveNodeEventOutput)
	if p.BizID != "BIZ_MEMBER" || p.Permission == nil || len(p.Permission.Members) != 2 ||
		p.Permission.Members[0].UserID != "STAFF_PLACEHOLDER" || p.Permission.Members[0].Role != "manager" || p.Permission.Members[0].OldRole != "editor" ||
		p.Permission.Members[1].DeptID != "DEPT_PLACEHOLDER" || p.Permission.Members[1].UserID != "" ||
		p.Permission.Mode != "add" || !p.Permission.Outer || p.Permission.ShareScope != nil || p.Comment != nil {
		t.Fatalf("member: %#v", p)
	}

	shared, err := ProjectOutput(transport.Event{Data: driveEventData(EventDriveNodeShareScopeChange, driveSharePayload)})
	if err != nil {
		t.Fatal(err)
	}
	s := shared.(DriveNodeEventOutput)
	if s.BizID != "BIZ_SHARE" || s.Permission == nil || s.Permission.ShareScope == nil {
		t.Fatalf("share: %#v", s)
	}
	if s.Permission.OldShareScope == nil || s.Permission.OldShareScope.Visibility != "private" || s.Permission.OldShareScope.CanSearch {
		t.Fatalf("old share scope: %#v", s.Permission.OldShareScope)
	}
	sc := s.Permission.ShareScope
	if sc.Visibility != "org" || !sc.PartnerIncluded || sc.NodeRole != "editor" || !sc.CanSearch || !sc.CanRecommend || !sc.RequirePassword ||
		sc.ExpireAt != 1700003600000 || sc.ExpireDays != 7 {
		t.Fatalf("share scope: %#v", sc)
	}
}

func TestCrossPlatformCoverageDriveNodeEventProjectionMinimalOmitsOptional(t *testing.T) {
	cases := map[string]string{
		EventDriveNodeCreate: `{"bizid":"BIZ","event_time":10,"body":{"schemaVersion":1,"resourceType":"my_file","nodeId":"NODE_PLACEHOLDER"}}`,
		EventDriveNodeEdit:   `{"bizid":"BIZ","event_time":10,"body":{"schemaVersion":1,"resourceType":"my_file","nodeId":"NODE_PLACEHOLDER"}}`,
	}
	for key, payload := range cases {
		out, err := ProjectOutput(transport.Event{Data: driveEventData(key, payload)})
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		fields := driveOutputFields(t, out)
		for _, name := range []string{"name", "node_type", "content_type", "open_conversation_id", "projection_error", "change", "comment", "permission"} {
			if _, ok := fields[name]; ok {
				t.Fatalf("%s should omit %s: %#v", key, name, fields)
			}
		}
	}
}

func TestCrossPlatformCoverageDriveNodeEventProjectionUnknownType(t *testing.T) {
	base := baseEventOutput{
		Type:        "user_drive_node_unknown",
		EventID:     "platform-event",
		Timestamp:   1234,
		SubscribeID: "sub-1",
	}
	out, err := projectDriveNodeEvent(base, json.RawMessage(driveCreatePayload))
	if err == nil || err.Error() != "project personal drive node event: invalid_data" {
		t.Fatalf("error = %v, want invalid_data", err)
	}
	got, ok := out.(driveProjectionErrorOutput)
	if !ok || got.Type != base.Type || got.ProjectionError != "invalid_data" || got.BizID != "" {
		t.Fatalf("output: %#v", out)
	}
	fields := driveOutputFields(t, got)
	if len(fields) != 5 {
		t.Fatalf("error output carries business fields: %#v", fields)
	}
}

func TestCrossPlatformCoverageDriveNodeEventProjectionErrors(t *testing.T) {
	cases := []struct {
		name    string
		key     string
		payload string
		want    string
		bizID   string
	}{
		{"null payload", EventDriveNodeCreate, `null`, "missing_payload", ""},
		{"payload not object", EventDriveNodeCreate, `"text"`, "invalid_payload", ""},
		{"numeric bizid", EventDriveNodeCreate, strings.Replace(driveCreatePayload, `"bizid":"BIZ_CREATE"`, `"bizid":123`, 1), "invalid_field_type:biz_id", ""},
		{"body not object", EventDriveNodeCreate, `{"bizid":"BIZ","event_time":10,"body":123}`, "invalid_field_type:body", "BIZ"},
		{"missing body", EventDriveNodeCreate, `{"bizid":"BIZ","event_time":10}`, "missing_required_field:body", "BIZ"},
		{"null body", EventDriveNodeCreate, `{"bizid":"BIZ","event_time":10,"body":null}`, "missing_required_field:body", "BIZ"},
		{"missing bizid", EventDriveNodeCreate, strings.Replace(driveCreatePayload, `"bizid":"BIZ_CREATE",`, ``, 1), "missing_required_field:biz_id", ""},
		{"missing event_time", EventDriveNodeCreate, strings.Replace(driveCreatePayload, `"event_time":1700000000100,`, ``, 1), "missing_required_field:event_time", "BIZ_CREATE"},
		{"zero event_time", EventDriveNodeCreate, strings.Replace(driveCreatePayload, `"event_time":1700000000100`, `"event_time":0`, 1), "invalid_field_value:event_time", "BIZ_CREATE"},
		{"string event_time", EventDriveNodeCreate, strings.Replace(driveCreatePayload, `"event_time":1700000000100`, `"event_time":"x"`, 1), "invalid_field_type:event_time", "BIZ_CREATE"},
		{"missing schema_version", EventDriveNodeCreate, strings.Replace(driveCreatePayload, `"schemaVersion":1,`, ``, 1), "missing_required_field:schema_version", "BIZ_CREATE"},
		{"string schema_version", EventDriveNodeCreate, strings.Replace(driveCreatePayload, `"schemaVersion":1`, `"schemaVersion":"1"`, 1), "invalid_field_type:schema_version", "BIZ_CREATE"},
		{"missing resource_type", EventDriveNodeCreate, strings.Replace(driveCreatePayload, `"resourceType":"my_file",`, ``, 1), "missing_required_field:resource_type", "BIZ_CREATE"},
		{"numeric resource_type", EventDriveNodeCreate, strings.Replace(driveCreatePayload, `"resourceType":"my_file"`, `"resourceType":123`, 1), "invalid_field_type:resource_type", "BIZ_CREATE"},
		{"missing node_id", EventDriveNodeCreate, strings.Replace(driveCreatePayload, `"nodeId":"NODE_PLACEHOLDER",`, ``, 1), "missing_required_field:node_id", "BIZ_CREATE"},
		{"numeric node_id", EventDriveNodeCreate, strings.Replace(driveCreatePayload, `"nodeId":"NODE_PLACEHOLDER"`, `"nodeId":123`, 1), "invalid_field_type:node_id", "BIZ_CREATE"},
		{"numeric name", EventDriveNodeCreate, strings.Replace(driveCreatePayload, `"name":"NAME_PLACEHOLDER"`, `"name":123`, 1), "invalid_field_type:name", "BIZ_CREATE"},
		{"missing change on rename", EventDriveNodeRename, `{"bizid":"BIZ","event_time":10,"body":{"schemaVersion":1,"resourceType":"node","nodeId":"NODE_PLACEHOLDER"}}`, "missing_required_field:change", "BIZ"},
		{"change not object", EventDriveNodeRename, `{"bizid":"BIZ","event_time":10,"body":{"schemaVersion":1,"resourceType":"node","nodeId":"NODE_PLACEHOLDER","change":123}}`, "invalid_field_type:change", "BIZ"},
		{"missing change.new_name", EventDriveNodeRename, `{"bizid":"BIZ","event_time":10,"body":{"schemaVersion":1,"resourceType":"node","nodeId":"NODE_PLACEHOLDER","change":{"oldName":"OLD_NAME_PLACEHOLDER"}}}`, "missing_required_field:change.new_name", "BIZ"},
		{"missing comment", EventDriveNodeCommentCreate, `{"bizid":"BIZ","event_time":10,"body":{"schemaVersion":1,"resourceType":"my_wiki","nodeId":"NODE_PLACEHOLDER"}}`, "missing_required_field:comment", "BIZ"},
		{"missing comment.comment_id", EventDriveNodeCommentDelete, `{"bizid":"BIZ","event_time":10,"body":{"schemaVersion":1,"resourceType":"my_wiki","nodeId":"NODE_PLACEHOLDER","comment":{"content":"CONTENT_PLACEHOLDER"}}}`, "missing_required_field:comment.comment_id", "BIZ"},
		{"numeric comment commentKey", EventDriveNodeCommentCreate, strings.Replace(driveCommentPayload, `"commentKey":"COMMENT_PLACEHOLDER"`, `"commentKey":123`, 1), "invalid_field_type:comment.comment_id", "BIZ_COMMENT"},
		{"missing permission on member", EventDriveNodeMemberAdd, `{"bizid":"BIZ","event_time":10,"body":{"schemaVersion":1,"resourceType":"team_file","nodeId":"NODE_PLACEHOLDER"}}`, "missing_required_field:permission", "BIZ"},
		{"empty members", EventDriveNodeMemberRemove, `{"bizid":"BIZ","event_time":10,"body":{"schemaVersion":1,"resourceType":"team_file","nodeId":"NODE_PLACEHOLDER","permission":{"members":[]}}}`, "missing_required_field:permission.members", "BIZ"},
		{"member without identity", EventDriveNodeMemberAdd, `{"bizid":"BIZ","event_time":10,"body":{"schemaVersion":1,"resourceType":"team_file","nodeId":"NODE_PLACEHOLDER","permission":{"members":[{"role":"editor"}]}}}`, "missing_required_field:permission.members.user_id", "BIZ"},
		{"missing permission on share", EventDriveNodeShareScopeChange, `{"bizid":"BIZ","event_time":10,"body":{"schemaVersion":1,"resourceType":"node","nodeId":"NODE_PLACEHOLDER"}}`, "missing_required_field:permission", "BIZ"},
		{"missing share_scope", EventDriveNodeShareScopeChange, `{"bizid":"BIZ","event_time":10,"body":{"schemaVersion":1,"resourceType":"node","nodeId":"NODE_PLACEHOLDER","permission":{"mode":"share"}}}`, "missing_required_field:permission.share_scope", "BIZ"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := ProjectOutput(transport.Event{Data: driveEventData(tc.key, tc.payload)})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %s", err, tc.want)
			}
			if strings.Contains(err.Error(), "PLACEHOLDER") && tc.want == "missing_payload" {
				t.Fatalf("error leaked payload values: %v", err)
			}
			got, ok := out.(driveProjectionErrorOutput)
			if !ok {
				t.Fatalf("output type %T", out)
			}
			if got.Type != tc.key || got.EventID != "platform-event" || got.Timestamp != 1234 || got.SubscribeID != "sub-1" || got.ProjectionError != tc.want || got.BizID != tc.bizID {
				t.Fatalf("error output: %#v", got)
			}
			fields := driveOutputFields(t, got)
			for name := range fields {
				switch name {
				case "type", "event_id", "timestamp", "subscribe_id", "biz_id", "projection_error":
				default:
					t.Fatalf("error output carries %s: %#v", name, fields)
				}
			}
		})
	}
}

func TestCrossPlatformCoverageDriveNodeEventProjectionInvalidData(t *testing.T) {
	out, err := ProjectOutput(transport.Event{EventType: EventDriveNodeCreate, Data: `{`})
	if err == nil {
		t.Fatal("expected error")
	}
	got, ok := out.(driveProjectionErrorOutput)
	if !ok || got.Type != EventDriveNodeCreate || got.ProjectionError != "invalid_data" || got.BizID != "" {
		t.Fatalf("output: %#v", out)
	}
}

func TestCrossPlatformCoverageDriveFieldPath(t *testing.T) {
	for _, tc := range []struct {
		path string
		want string
	}{
		{"bizid", "biz_id"},
		{"event_time", "event_time"},
		{"body", "body"},
		{"body.schemaVersion", "schema_version"},
		{"body.resourceType", "resource_type"},
		{"body.nodeId", "node_id"},
		{"body.name", "name"},
		{"body.nodeType", "node_type"},
		{"body.contentType", "content_type"},
		{"body.openConversationId", "open_conversation_id"},
		{"body.resource", "resource"},
		{"body.resource.nodeId", "node_id"},
		{"body.resource.name", "name"},
		{"body.resource.nodeType", "node_type"},
		{"body.resource.contentType", "content_type"},
		{"body.resource.openConversationId", "open_conversation_id"},
		{"body.change", "change"},
		{"body.change.newName", "change.new_name"},
		{"body.change.oldName", "change.old_name"},
		{"body.comment", "comment"},
		{"body.comment.commentId", "comment.comment_id"},
		{"body.comment.commentKey", "comment.comment_id"},
		{"body.comment.content", "comment.content"},
		{"body.comment.contentTruncated", "comment.content_truncated"},
		{"body.permission", "permission"},
		{"body.permission.mode", "permission.mode"},
		{"body.permission.outer", "permission.outer"},
		{"body.permission.members", "permission.members"},
		{"body.permission.shareScope", "permission.share_scope"},
		{"body.permission.oldShareScope", "permission.old_share_scope"},
		{"body.other.nodeId", "payload"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			if got := driveFieldPath(tc.path); got != tc.want {
				t.Fatalf("driveFieldPath(%q) = %q, want %q", tc.path, got, tc.want)
			}
		})
	}
}

func TestCrossPlatformCoverageDriveOutputNilAndResourceLiftEdges(t *testing.T) {
	var comment *driveCommentBody
	if got := comment.id(); got != "" {
		t.Fatalf("nil comment id = %q, want empty", got)
	}
	if driveShareScopeOutput(nil) != nil {
		t.Fatal("nil share scope should project to nil")
	}
	body := &driveBody{Resource: &driveResourceBody{OpenConversationID: driveGroupCID}}
	body.applyResource()
	if body.OpenConversationID != driveGroupCID {
		t.Fatalf("resource openConversationId not lifted: %#v", body)
	}
}

func TestCrossPlatformCoverageDriveRuleParamValidationEdges(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts RuleOptions
		want string
	}{
		{"team_file numeric spaceId", RuleOptions{ResourceType: "team_file", ResourceID: "12345"}, "空间根 dentryUuid 获取"},
		{"team_wiki numeric spaceId", RuleOptions{ResourceType: "team_wiki", ResourceID: "12345"}, "空间根 dentryUuid 获取"},
		{"group invalid chars", RuleOptions{ResourceType: "group", ResourceID: "cid!!!"}, "不是合法的群会话 openConversationId"},
		{"group oversize filterRule", RuleOptions{ResourceType: "group", ResourceID: "cid" + strings.Repeat("A", 1100)}, "超过 1024 字节上限"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := BuildRuleParam(EventDriveNodeCreate, tc.opts)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want hint %q", err, tc.want)
			}
		})
	}
}
