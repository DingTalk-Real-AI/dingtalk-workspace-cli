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

// Synthetic transport envelope modeled on the pre-release capture shape
// (D7WE-122 E2E, my_file create): resource identity is nested under
// body.resource, and the envelope carries extra transport fields
// (audit/delivery/source/subject/tenant). All identity values are synthetic;
// cross-field relationships (payload.uid==subject.uid,
// payload.corpid==tenant.corpId, payload.orgId==tenant.orgId,
// filterSubId==subId) mirror the live contract.
const driveLiveCreateEnvelope = `{"audit":{"msgIdMetaq":"0123456789ABCDEF0123456789ABCDEF","traceId":"0a1111111111111111111111111111"},"deliveredAt":"2023-11-14T22:13:20.100Z","delivery":"realtime","eventId":"e0000000000000000000000000000001","eventKey":"user_drive_node_create","occurredAt":"2023-11-14T22:13:20.100Z","occurredAtMs":1700000000100,"payload":{"uid":100000001,"corpid":"ding11111111111111111111111111111111","bizid":"33333333333333333333333333333333","filterSubId":"subId-22222222222222222222222222222222","body":{"schemaVersion":1,"resource":{"name":"synthetic-file.txt","nodeType":"file","contentType":"document","nodeId":"fedcba9876543210fedcba9876543210"},"eventKey":"user_drive_node_create","resourceType":"my_file"},"event_time":1699999999900,"orgId":100000002},"receivedAt":"2023-11-14T22:13:20.100Z","schemaVersion":"v1","source":{"channel":"dingtalk","tag":"user_drive_node_create"},"subId":"subId-22222222222222222222222222222222","subject":{"isSelfLoop":false,"uid":100000001},"tenant":{"clientId":"ding0000000000000000","corpId":"ding11111111111111111111111111111111","orgId":100000002}}`

func TestCrossPlatformCoverageDriveNodeLiveEnvelopeProjection(t *testing.T) {
	out, err := ProjectOutput(transport.Event{Data: driveLiveCreateEnvelope})
	if err != nil {
		t.Fatalf("project live envelope: %v", err)
	}
	c, ok := out.(DriveNodeEventOutput)
	if !ok {
		t.Fatalf("output type %T", out)
	}
	if c.Type != EventDriveNodeCreate ||
		c.EventID != "e0000000000000000000000000000001" ||
		c.Timestamp != 1700000000100 ||
		c.SubscribeID != "subId-22222222222222222222222222222222" ||
		c.BizID != "33333333333333333333333333333333" ||
		c.EventTime != 1699999999900 ||
		c.SchemaVersion != 1 ||
		c.ResourceType != "my_file" ||
		c.NodeID != "fedcba9876543210fedcba9876543210" ||
		c.Name != "synthetic-file.txt" ||
		c.NodeType != "file" ||
		c.ContentType != "document" ||
		c.Change != nil || c.Comment != nil || c.Permission != nil ||
		c.ProjectionError != "" {
		t.Fatalf("unexpected projection: %#v", c)
	}

	encoded, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{
		"100000001",                            // uid
		"ding11111111111111111111111111111111", // corpid
		"100000002",                            // orgId
		"filterSubId", "receivers", "password",
		"0a1111111111111111111111111111",   // traceId
		"0123456789ABCDEF0123456789ABCDEF", // msgIdMetaq
		"ding0000000000000000",             // tenant clientId
	} {
		if strings.Contains(string(encoded), leak) {
			t.Fatalf("output leaked %q: %s", leak, encoded)
		}
	}
}

func TestCrossPlatformCoverageDriveNodeResourceShapeFallback(t *testing.T) {
	// Nested resource wins; flat access-guide keys fill fields the nested
	// resource omits.
	payload := `{"bizid":"BIZ_MIXED","event_time":1700000000100,"body":{"schemaVersion":1,"resourceType":"my_file","name":"FLAT_NAME","openConversationId":"cidFLAT==","resource":{"nodeId":"` + driveNodeUUID + `","name":"NESTED_NAME","nodeType":"file","contentType":"document"}}}`
	out, err := ProjectOutput(transport.Event{Data: driveEventData(EventDriveNodeCreate, payload)})
	if err != nil {
		t.Fatal(err)
	}
	c := out.(DriveNodeEventOutput)
	if c.NodeID != driveNodeUUID || c.Name != "NESTED_NAME" || c.NodeType != "file" ||
		c.ContentType != "document" || c.OpenConversationID != "cidFLAT==" {
		t.Fatalf("mixed shape: %#v", c)
	}

	// Nested resource without nodeId and no flat nodeId is still a missing
	// required field, not a silent pass.
	bad := `{"bizid":"BIZ_BAD","event_time":1700000000100,"body":{"schemaVersion":1,"resourceType":"my_file","resource":{"name":"NO_ID"}}}`
	_, err = ProjectOutput(transport.Event{Data: driveEventData(EventDriveNodeCreate, bad)})
	if err == nil || !strings.Contains(err.Error(), "missing_required_field:node_id") {
		t.Fatalf("expected missing node_id, got %v", err)
	}
}

// Synthetic envelope modeled on the pre-release comment capture shape
// (D7WE-122 E2E round 2, my_wiki comment_create): the live comment layer
// carries commentId, not the access-guide/MCP interface name commentKey. The
// decode entry layer must accept commentId so the event projects instead of
// falling back to missing_required_field:comment.comment_id. All identity
// values are synthetic.
const driveLiveCommentCreateEnvelope = `{"audit":{"msgIdMetaq":"FEDCBA9876543210FEDCBA9876543210","traceId":"0b1111111111111111111111111111"},"deliveredAt":"2023-11-14T22:13:20.300Z","delivery":"realtime","eventId":"e0000000000000000000000000000002","eventKey":"user_drive_node_comment_create","occurredAt":"2023-11-14T22:13:20.300Z","occurredAtMs":1700000000300,"payload":{"uid":100000001,"corpid":"ding44444444444444444444444444444444","bizid":"66666666666666666666666666666666","filterSubId":"subId-55555555555555555555555555555555","body":{"schemaVersion":1,"resource":{"name":"synthetic-comment-doc","nodeType":"file","contentType":"alidoc","nodeId":"abcdef0123456789abcdef0123456789"},"eventKey":"user_drive_node_comment_create","comment":{"commentId":"1700000000200777777777777777777777777777777777","content":"合成测试评论"},"resourceType":"my_wiki"},"event_time":1700000000200,"orgId":400000004},"receivedAt":"2023-11-14T22:13:20.300Z","schemaVersion":"v1","source":{"channel":"dingtalk","tag":"user_drive_node_comment_create"},"subId":"subId-55555555555555555555555555555555","subject":{"isSelfLoop":false,"uid":100000001},"tenant":{"clientId":"ding0000000000000000","corpId":"ding44444444444444444444444444444444","orgId":400000004}}`

func TestCrossPlatformCoverageDriveNodeLiveCommentProjection(t *testing.T) {
	out, err := ProjectOutput(transport.Event{Data: driveLiveCommentCreateEnvelope})
	if err != nil {
		t.Fatalf("project live comment envelope: %v", err)
	}
	c, ok := out.(DriveNodeEventOutput)
	if !ok {
		t.Fatalf("output type %T", out)
	}
	if c.Type != EventDriveNodeCommentCreate ||
		c.BizID != "66666666666666666666666666666666" ||
		c.EventTime != 1700000000200 ||
		c.ResourceType != "my_wiki" ||
		c.NodeID != "abcdef0123456789abcdef0123456789" ||
		c.ContentType != "alidoc" ||
		c.ProjectionError != "" {
		t.Fatalf("unexpected projection: %#v", c)
	}
	if c.Comment == nil {
		t.Fatalf("comment layer missing: %#v", c)
	}
	if c.Comment.CommentID != "1700000000200777777777777777777777777777777777" ||
		c.Comment.Content != "合成测试评论" ||
		c.Comment.ContentTruncated {
		t.Fatalf("unexpected comment: %#v", c.Comment)
	}

	encoded, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{
		"100000001",                            // uid
		"ding44444444444444444444444444444444", // corpid
		"400000004",                            // orgId
		"filterSubId", "receivers", "password",
		"0b1111111111111111111111111111",   // traceId
		"FEDCBA9876543210FEDCBA9876543210", // msgIdMetaq
		"ding0000000000000000",             // tenant clientId
	} {
		if strings.Contains(string(encoded), leak) {
			t.Fatalf("output leaked %q: %s", leak, encoded)
		}
	}
}

func TestCrossPlatformCoverageDriveNodeCommentIDAlias(t *testing.T) {
	base := func(comment string) string {
		return `{"bizid":"BIZ_ALIAS","event_time":1700000000300,"body":{"schemaVersion":1,"resourceType":"my_wiki","nodeId":"` + driveNodeUUID + `","comment":` + comment + `}}`
	}
	// Live commentId wins when both keys are present.
	both := base(`{"commentId":"LIVE_ID","commentKey":"GUIDE_ID","content":"c"}`)
	out, err := ProjectOutput(transport.Event{Data: driveEventData(EventDriveNodeCommentCreate, both)})
	if err != nil {
		t.Fatal(err)
	}
	if c := out.(DriveNodeEventOutput); c.Comment == nil || c.Comment.CommentID != "LIVE_ID" {
		t.Fatalf("commentId should win: %#v", c.Comment)
	}
	// Access-guide commentKey alone still projects (backward compatible).
	guide := base(`{"commentKey":"GUIDE_ID","content":"c"}`)
	out, err = ProjectOutput(transport.Event{Data: driveEventData(EventDriveNodeCommentModify, guide)})
	if err != nil {
		t.Fatal(err)
	}
	if c := out.(DriveNodeEventOutput); c.Comment == nil || c.Comment.CommentID != "GUIDE_ID" {
		t.Fatalf("commentKey fallback failed: %#v", c.Comment)
	}
	// Neither key present is still a missing required field, not a silent pass.
	none := base(`{"content":"c"}`)
	_, err = ProjectOutput(transport.Event{Data: driveEventData(EventDriveNodeCommentDelete, none)})
	if err == nil || !strings.Contains(err.Error(), "missing_required_field:comment.comment_id") {
		t.Fatalf("expected missing comment.comment_id, got %v", err)
	}
}
