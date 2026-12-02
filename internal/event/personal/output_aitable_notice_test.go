package personal

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/transport"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// The event envelope carries the source change details as an opaque body.
func notableNoticeEvent(t *testing.T, key string, change func(map[string]any)) transport.Event {
	t.Helper()
	object, _, _ := aitableEventParts(key)
	metaKey := object
	if object == "table" {
		metaKey = "sheet"
	}
	detail := map[string]any{
		"objectId": "object-example", "sheetId": "sheet-example",
		"fieldValues": map[string]any{"text": "变更后内容", "empty": nil, "list": []any{}, "large": json.Number("9007199254740999"), "enabled": false},
		"rank":        "a1", "updater": map[string]any{"uid": "INTERNAL_CANARY"},
		metaKey: map[string]any{"name": "变更后名称", "config": map[string]any{"empty": nil, "options": []any{}}, "creator": "INTERNAL_CANARY", "orgId": "INTERNAL_CANARY", "unknown": "INTERNAL_CANARY"},
	}
	if object == "view" {
		meta := detail[metaKey].(map[string]any)
		meta["custom"] = meta["config"]
		delete(meta, "config")
	}
	if object == "dashboard" {
		delete(detail, "sheetId")
	}
	if object == "record" {
		detail["recordDataVersion"] = json.Number("9007199254740997")
	}
	body := map[string]any{"docId": json.Number("9007199254740993"), "orgId": "INTERNAL_CANARY", "operatorUid": "INTERNAL_CANARY", "eventType": key, "source": "WEB", "body": detail}
	payload := map[string]any{"bizid": "source-id-example", "event_time": 1795080000123, "uid": "INTERNAL_CANARY", "receivers": map[string]any{"uids": []string{"INTERNAL_CANARY"}}, "body": body}
	if change != nil {
		change(payload)
	}
	raw, err := json.Marshal(map[string]any{"eventId": "event-example", "eventKey": key, "occurredAtMs": 1795080000123, "subId": "sub-example", "payload": payload})
	if err != nil {
		t.Fatal(err)
	}
	return transport.Event{Type: transport.FrameTypeEvent, EventID: "event-example", EventType: key, EventBornTime: 1795080000123, SubscribeID: "sub-example", Data: string(raw), Headers: map[string]string{"private": "INTERNAL_CANARY"}}
}

func TestCrossPlatformCoverageAITableNotableNotices(t *testing.T) {
	for _, def := range Catalog("aitable", true, false) {
		t.Run(def.EventKey, func(t *testing.T) {
			ev := notableNoticeEvent(t, def.EventKey, nil)
			for _, flatten := range []bool{false, true} {
				project := ProjectTransportOutput
				if flatten {
					project = ProjectOutput
				}
				out, err := project(ev)
				if err != nil {
					t.Fatal(err)
				}
				assertAITableSchema(t, BuildSchemaDocumentForMode(def, flatten).Schema, out)
				fields := aitableJSON(t, out)
				var notice map[string]any
				if flatten {
					if _, exists := fields["schema_version"]; exists {
						t.Fatal("fabricated source schema version")
					}
					notice = fields["notification"].(map[string]any)
				} else {
					var data map[string]any
					if err := json.Unmarshal([]byte(fields["data"].(string)), &data); err != nil {
						t.Fatal(err)
					}
					content := BuildSchemaDocument(def).Schema["properties"].(map[string]any)["data"].(map[string]any)["content_schema"].(map[string]any)
					assertAITableSchema(t, content, data)
					notice = data["payload"].(map[string]any)["body"].(map[string]any)
				}
				if notice["document_id"] != "9007199254740993" || notice["detail_status"] != "partial" || notice["projection"] != "notable_dws_notice" {
					t.Fatal(notice)
				}
				if strings.Contains(def.EventKey, "_record_") && notice["record_data_version"] != "9007199254740997" {
					t.Fatal("version precision lost")
				}
				if strings.HasSuffix(def.EventKey, "_deleted") {
					if notice["after"] != nil || notice["value_format"] != nil {
						t.Fatal("delete retained old values")
					}
				} else {
					after := notice["after"].(map[string]any)
					if notice["value_format"] != "notable_core" {
						t.Fatal("missing value format")
					}
					if strings.Contains(def.EventKey, "_record_") {
						values := after["fieldValues"].(map[string]any)
						if values["text"] != "变更后内容" || values["empty"] != nil || values["enabled"] != false || len(values["list"].([]any)) != 0 || after["rank"] != "a1" {
							t.Fatal("lost record after values")
						}
					} else {
						config := "config"
						if strings.Contains(def.EventKey, "_view_") {
							config = "custom"
						}
						if after["name"] != "变更后名称" || after[config] == nil {
							t.Fatal("lost metadata after values")
						}
					}
				}
				encoded, _ := json.Marshal(fields)
				if strings.Contains(string(encoded), "INTERNAL_CANARY") || strings.Contains(string(encoded), "baseId") {
					t.Fatal("internal audit field leaked or docId masqueraded as baseId")
				}
				if strings.Contains(string(encoded), "before_after_unavailable") || strings.Contains(string(encoded), "internal_values_omitted") || notice["before"] != nil {
					t.Fatal("still requires before values")
				}
				if strings.Contains(def.EventKey, "_record_") && !strings.HasSuffix(def.EventKey, "_deleted") {
					raw, _ := json.Marshal(out)
					if !strings.Contains(string(raw), "9007199254740999") {
						t.Fatal("record value precision lost")
					}
				}
			}
		})
	}
}

func TestCrossPlatformCoverageAITableNoticeAfterValues(t *testing.T) {
	for _, object := range []string{"record", "field", "view", "table", "dashboard"} {
		for _, invalid := range []string{"missing", "null", "string", "array", "unknown-only"} {
			t.Run(object+"/"+invalid, func(t *testing.T) {
				change := func(p map[string]any) {
					detail := p["body"].(map[string]any)["body"].(map[string]any)
					key := object
					if object == "record" {
						key = "fieldValues"
					} else if object == "table" {
						key = "sheet"
					}
					switch invalid {
					case "missing":
						delete(detail, key)
						if object == "record" {
							delete(detail, "rank")
						}
					case "null":
						detail[key] = nil
					case "string":
						detail[key] = "UNPARSED_CANARY"
					case "array":
						detail[key] = []any{}
					case "unknown-only":
						detail[key] = map[string]any{"unknown": "INTERNAL_CANARY"}
					}
				}
				for _, flatten := range []bool{false, true} {
					project := ProjectTransportOutput
					if flatten {
						project = ProjectOutput
					}
					created := notableNoticeEvent(t, "user_aitable_"+object+"_created", change)
					out, err := project(created)
					// Record null/empty/unknown field IDs are actual source values, not metadata.
					validRecord := object == "record" && (invalid == "null" || invalid == "unknown-only")
					if validRecord {
						if err != nil {
							t.Fatal(err)
						}
						assertAITableSchema(t, BuildSchemaDocumentForMode(mustAITableDefinition(t, created.EventType), flatten).Schema, out)
					} else if err == nil || aitableJSON(t, out)["projection_error"] != "invalid_notable_after_values" {
						t.Fatal("missing/malformed new values accepted", out, err)
					}
					deleted := notableNoticeEvent(t, "user_aitable_"+object+"_deleted", change)
					out, err = project(deleted)
					if err != nil {
						t.Fatal("delete incorrectly required values", err)
					}
					assertAITableSchema(t, BuildSchemaDocumentForMode(mustAITableDefinition(t, deleted.EventType), flatten).Schema, out)
				}
			})
		}
	}
	for _, object := range []string{"field", "view", "table", "dashboard"} {
		t.Run(object+"/metadata-boundary", func(t *testing.T) {
			ev := notableNoticeEvent(t, "user_aitable_"+object+"_updated", func(p map[string]any) {
				detail := p["body"].(map[string]any)["body"].(map[string]any)
				key, property := object, "config"
				if object == "table" {
					key = "sheet"
				} else if object == "view" {
					property = "custom"
				}
				detail["name"] = "OUTER_DETAIL_CANARY"
				detail[key] = map[string]any{property: nil}
			})
			out, err := ProjectOutput(ev)
			if err != nil {
				t.Fatal(err)
			}
			notice := aitableJSON(t, out)["notification"].(map[string]any)
			after := notice["after"].(map[string]any)
			if len(after) != 1 || after["name"] != nil {
				t.Fatal("metadata values were mixed with outer detail", after)
			}
		})
	}
}

func TestCrossPlatformCoverageAITableNoticeRankOnly(t *testing.T) {
	for _, key := range []string{EventAITableRecordCreated, EventAITableRecordUpdated} {
		ev := notableNoticeEvent(t, key, func(p map[string]any) {
			detail := p["body"].(map[string]any)["body"].(map[string]any)
			delete(detail, "fieldValues")
			detail["rank"] = "rank-after"
		})
		for _, flatten := range []bool{false, true} {
			project := ProjectTransportOutput
			if flatten {
				project = ProjectOutput
			}
			out, err := project(ev)
			if err != nil {
				t.Fatal(err)
			}
			assertAITableSchema(t, BuildSchemaDocumentForMode(mustAITableDefinition(t, key), flatten).Schema, out)
			fields := aitableJSON(t, out)
			var notice map[string]any
			if flatten {
				notice = fields["notification"].(map[string]any)
			} else {
				var data map[string]any
				_ = json.Unmarshal([]byte(fields["data"].(string)), &data)
				notice = data["payload"].(map[string]any)["body"].(map[string]any)
			}
			after := notice["after"].(map[string]any)
			if len(after) != 1 || after["rank"] != "rank-after" {
				t.Fatal("rank-only notice fabricated or lost field values", after)
			}
		}
		var envelope map[string]any
		_ = json.Unmarshal([]byte(ev.Data), &envelope)
		detail := envelope["payload"].(map[string]any)["body"].(map[string]any)["body"].(map[string]any)
		detail["rank"] = nil
		raw, _ := json.Marshal(envelope)
		ev.Data = string(raw)
		if _, err := ProjectOutput(ev); err == nil {
			t.Fatal("null rank without field values was accepted as new values")
		}
	}
}

func mustAITableDefinition(t *testing.T, key string) Definition {
	t.Helper()
	def, ok := Lookup(key)
	if !ok {
		t.Fatal(key)
	}
	return def
}

func TestCrossPlatformCoverageAITableNoticePublicBaseID(t *testing.T) {
	for _, def := range Catalog("aitable", true, false) {
		for _, keepDocID := range []bool{false, true} {
			ev := notableNoticeEvent(t, def.EventKey, func(p map[string]any) {
				body := p["body"].(map[string]any)
				body["baseId"] = "publicBaseExample"
				if keepDocID {
					body["docId"] = "IGNORED_INTERNAL_ID"
				} else {
					delete(body, "docId")
				}
			})
			for _, flatten := range []bool{false, true} {
				project := ProjectTransportOutput
				if flatten {
					project = ProjectOutput
				}
				out, err := project(ev)
				if err != nil {
					t.Fatal(err)
				}
				assertAITableSchema(t, BuildSchemaDocumentForMode(def, flatten).Schema, out)
				var notice map[string]any
				fields := aitableJSON(t, out)
				if flatten {
					notice = fields["notification"].(map[string]any)
				} else {
					var decoded map[string]any
					if err := json.Unmarshal([]byte(fields["data"].(string)), &decoded); err != nil {
						t.Fatal(err)
					}
					notice = decoded["payload"].(map[string]any)["body"].(map[string]any)
				}
				if notice["base_id"] != "publicBaseExample" || notice["document_id"] != nil {
					t.Fatal("did not prefer public baseId", notice)
				}
				raw, _ := json.Marshal(out)
				if strings.Contains(string(raw), "public_base_id_unavailable") || strings.Contains(string(raw), "IGNORED_INTERNAL_ID") {
					t.Fatal("public Base event retained legacy identity")
				}
			}
		}
	}
	for _, invalid := range []any{nil, "", "   ", 123, false, []any{}, map[string]any{}} {
		ev := notableNoticeEvent(t, EventAITableRecordUpdated, func(p map[string]any) {
			p["body"].(map[string]any)["baseId"] = invalid
		})
		if _, err := ProjectOutput(ev); err == nil {
			t.Fatal("invalid public baseId fell back to internal docId", invalid)
		}
	}
	// Reserved source identity must still be guarded if route/envelope decoding fails.
	ev := notableNoticeEvent(t, EventAITableRecordUpdated, func(p map[string]any) {
		body := p["body"].(map[string]any)
		delete(body, "docId")
		body["baseId"] = "publicBaseExample"
	})
	var data map[string]any
	_ = json.Unmarshal([]byte(ev.Data), &data)
	data["eventKey"], data["eventId"] = "wrong-route", 123
	raw, _ := json.Marshal(data)
	ev.Data, ev.EventType = string(raw), "wrong-route"
	for _, project := range []func(transport.Event) (any, error){ProjectOutput, ProjectTransportOutput} {
		out, err := project(ev)
		if err == nil || len(aitableJSON(t, out)) != 5 {
			t.Fatal("baseId-only body escaped safe failure")
		}
	}
}

func TestCrossPlatformCoverageAITableNoticeAfterSchema(t *testing.T) {
	for _, def := range Catalog("aitable", true, false) {
		out, err := ProjectOutput(notableNoticeEvent(t, def.EventKey, nil))
		if err != nil {
			t.Fatal(err)
		}
		compiler := jsonschema.NewCompiler()
		if err := compiler.AddResource("notice.json", aitableJSON(t, aitableNoticeSchema(def.EventKey))); err != nil {
			t.Fatal(err)
		}
		schema, err := compiler.Compile("notice.json")
		if err != nil {
			t.Fatal(err)
		}
		fields := aitableJSON(t, out)
		notice := fields["notification"].(map[string]any)
		if strings.HasSuffix(def.EventKey, "_deleted") {
			notice["after"] = map[string]any{"name": "删除前的名称"}
		} else {
			delete(notice, "after")
		}
		if schema.Validate(fields) == nil {
			t.Fatal("schema accepts missing new values or values on delete", def.EventKey)
		}
	}
}

func TestCrossPlatformCoverageAITableNotableNoticeFailures(t *testing.T) {
	mutations := map[string]func(map[string]any){
		"missing-biz":    func(p map[string]any) { delete(p, "bizid") },
		"bad-time":       func(p map[string]any) { p["event_time"] = 0 },
		"missing-time":   func(p map[string]any) { delete(p, "event_time") },
		"bad-id":         func(p map[string]any) { p["body"].(map[string]any)["docId"] = json.Number("9007199254740993.5") },
		"null-id":        func(p map[string]any) { p["body"].(map[string]any)["docId"] = nil },
		"wrong-key":      func(p map[string]any) { p["body"].(map[string]any)["eventType"] = EventAITableFieldDeleted },
		"missing-detail": func(p map[string]any) { delete(p["body"].(map[string]any), "body") },
		"empty-object":   func(p map[string]any) { p["body"].(map[string]any)["body"].(map[string]any)["objectId"] = "" },
		"missing-sheet":  func(p map[string]any) { delete(p["body"].(map[string]any)["body"].(map[string]any), "sheetId") },
		"bad-version": func(p map[string]any) {
			p["body"].(map[string]any)["body"].(map[string]any)["recordDataVersion"] = "bad"
		},
		"mixed-protocol": func(p map[string]any) { p["body"].(map[string]any)["schemaVersion"] = "2.0" },
	}
	for name, change := range mutations {
		t.Run(name, func(t *testing.T) {
			ev := notableNoticeEvent(t, EventAITableRecordCreated, change)
			for _, project := range []func(transport.Event) (any, error){ProjectOutput, ProjectTransportOutput} {
				out, err := project(ev)
				if err == nil || len(aitableJSON(t, out)) != 5 {
					t.Fatal("invalid event was not safely rejected")
				}
				assertAITableSchema(t, aitableOutputSchema(ev.EventType), out)
			}
		})
	}
	for _, key := range []string{EventAITableDashboardCreated, EventAITableRecordUpdated} {
		ev := notableNoticeEvent(t, key, nil)
		ev.EventType = "wrong-route"
		var decoded map[string]any
		_ = json.Unmarshal([]byte(ev.Data), &decoded)
		decoded["eventKey"], decoded["eventId"] = "wrong-inner", 123
		raw, _ := json.Marshal(decoded)
		ev.Data = string(raw)
		for _, project := range []func(transport.Event) (any, error){ProjectOutput, ProjectTransportOutput} {
			out, err := project(ev)
			if err == nil || len(aitableJSON(t, out)) != 5 {
				t.Fatal("malformed source event escaped guard")
			}
		}
	}
}

func TestCrossPlatformCoverageAITableNotableNoticeBoundaries(t *testing.T) {
	for _, field := range []string{"event_id", "subscribe_id"} {
		ev := notableNoticeEvent(t, EventAITableRecordUpdated, nil)
		if field == "event_id" {
			ev.EventID = "conflicting-event"
		} else {
			ev.SubscribeID = "conflicting-sub"
		}
		for _, project := range []func(transport.Event) (any, error){ProjectOutput, ProjectTransportOutput} {
			out, err := project(ev)
			if err == nil || aitableJSON(t, out)["projection_error"] != "protocol_conflict:envelope" {
				t.Fatal("conflicting envelope accepted", field)
			}
		}
	}
	fallback := notableNoticeEvent(t, EventAITableRecordUpdated, nil)
	fallback.Type, fallback.EventID, fallback.EventType, fallback.SubscribeID, fallback.EventBornTime = "", "", "", "", 0
	for _, flatten := range []bool{false, true} {
		project := ProjectTransportOutput
		if flatten {
			project = ProjectOutput
		}
		out, err := project(fallback)
		if err != nil {
			t.Fatal(err)
		}
		fields := aitableJSON(t, out)
		if fields["event_id"] != "event-example" || fields["subscribe_id"] != "sub-example" {
			t.Fatal("lost envelope fallback")
		}
		if flatten && fields["timestamp"] != float64(1795080000123) {
			t.Fatal("lost platform occurrence time")
		}
		def, _ := Lookup(EventAITableRecordUpdated)
		assertAITableSchema(t, BuildSchemaDocumentForMode(def, flatten).Schema, out)
	}
	for _, sample := range []struct {
		raw         string
		zero, valid bool
	}{
		{`"9007199254740993"`, false, true}, {`0`, true, true}, {`0`, false, false},
		{`"bad`, false, false}, {`9223372036854775808`, false, false}, {`"01"`, false, false},
	} {
		if _, ok := aitableDecimalID(json.RawMessage(sample.raw), sample.zero); ok != sample.valid {
			t.Fatal(sample)
		}
	}
	ev := notableNoticeEvent(t, EventAITableFieldCreated, func(p map[string]any) {
		p["body"].(map[string]any)["body"].(map[string]any)["recordDataVersion"] = 1
	})
	if _, err := ProjectOutput(ev); err == nil {
		t.Fatal("record version on field accepted")
	}
	ev = notableNoticeEvent(t, EventAITableRecordUpdated, func(p map[string]any) {
		p["body"].(map[string]any)["docId"] = "9007199254740993"
		p["body"].(map[string]any)["body"].(map[string]any)["recordDataVersion"] = nil
	})
	if _, err := ProjectOutput(ev); err != nil {
		t.Fatal(err)
	}
	testseam.Swap(t, &marshalPersonalTransportData, func(any) ([]byte, error) { return nil, errors.New("INTERNAL_CANARY") })
	out, err := ProjectTransportOutput(ev)
	if err == nil || len(aitableJSON(t, out)) != 5 {
		t.Fatal("marshal failure not safely rejected")
	}
}

func TestCrossPlatformCoverageAITableNoticeTimestampFallback(t *testing.T) {
	for _, test := range []struct {
		name    string
		inner   any
		present bool
		outer   int64
		want    int64
	}{
		{"platform-time", int64(9200), true, 9100, 9200},
		{"zero-platform-time", int64(0), true, 9100, 9100},
		{"missing-platform-time", nil, false, 9100, 9100},
		{"unknown-platform-time", int64(0), true, 0, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			ev := notableNoticeEvent(t, EventAITableRecordUpdated, nil)
			ev.EventBornTime = test.outer
			var envelope map[string]any
			if err := json.Unmarshal([]byte(ev.Data), &envelope); err != nil {
				t.Fatal(err)
			}
			if test.present {
				envelope["occurredAtMs"] = test.inner
			} else {
				delete(envelope, "occurredAtMs")
			}
			raw, _ := json.Marshal(envelope)
			ev.Data = string(raw)
			flat, err := ProjectOutput(ev)
			if err != nil || aitableJSON(t, flat)["timestamp"] != float64(test.want) {
				t.Fatal("incorrect flat platform timestamp", flat, err)
			}
			normal, err := ProjectTransportOutput(ev)
			if err != nil {
				t.Fatal(err)
			}
			frame := normal.(transport.Event)
			var decoded map[string]any
			if err := json.Unmarshal([]byte(frame.Data), &decoded); err != nil {
				t.Fatal(err)
			}
			if decoded["occurredAtMs"] != float64(test.want) || frame.EventBornTime != test.outer {
				t.Fatal("default mode lost timestamp fallback or altered original transport time", decoded["occurredAtMs"], frame.EventBornTime)
			}
			if decoded["payload"].(map[string]any)["event_time"] != float64(1795080000123) {
				t.Fatal("business event time was replaced with platform time")
			}
		})
	}
}
