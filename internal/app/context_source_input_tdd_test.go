// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func TestCrossPlatformCoverageContextSourceIDsMapToExistingWire(t *testing.T) {
	for _, tc := range []struct{ name, input, wire string }{
		{"document", `{"sourceType":"DOCUMENT","platform":"DINGTALK","sourceIds":["doc"]}`, `[{"sourceType":"DOCUMENT","platform":"DINGTALK","externalSourceId":"doc"}]`},
		{"knowledge base", `{"sourceType":"KNOWLEDGE_BASE","platform":"DINGTALK","sourceIds":["kb"]}`, `[{"sourceType":"KNOWLEDGE_BASE","platform":"DINGTALK","externalSourceId":"kb"}]`},
		{"directory", `{"sourceType":"DOCUMENT_DIRECTORY","platform":"DINGTALK","sourceIds":["root"],"workspaceKey":"kb"}`, `[{"sourceType":"DOCUMENT_DIRECTORY","platform":"DINGTALK","externalSourceId":"root","selection":{"workspaceKey":"kb"}}]`},
		{"im", `{"sourceType":"IM","platform":"DINGTALK","sourceIds":["cid"]}`, `[{"sourceType":"IM","platform":"DINGTALK","externalSourceId":"cid"}]`},
		{"todo batch", `{"sourceType":"TODO","platform":"DINGTALK","sourceIds":["123","456"]}`, `[{"sourceType":"TODO","platform":"DINGTALK","memberIds":["123"]},{"sourceType":"TODO","platform":"DINGTALK","memberIds":["456"]}]`},
		{"flash note", `{"sourceType":"FLASH_NOTE","platform":"DINGTALK","sourceIds":["transcript"]}`, `[{"sourceType":"FLASH_NOTE","platform":"DINGTALK","memberIds":["transcript"]}]`},
		{"mail", `{"sourceType":"MAIL","platform":"DINGTALK","mailboxId":"box","sourceIds":["m1","m2"]}`, `[{"sourceType":"MAIL","platform":"DINGTALK","externalSourceId":"box","selection":{"messageIds":"[\"m1\",\"m2\"]"}}]`},
		{"mail folders", `{"sourceType":"MAIL","platform":"DINGTALK","mailboxId":"box","folderIds":["inbox"],"startDateTime":"2026-01-01T00:00:00Z","endDateTime":"2026-01-02T00:00:00Z"}`, `[{"sourceType":"MAIL","platform":"DINGTALK","externalSourceId":"box","selection":{"folderIds":"[\"inbox\"]","startTime":"1767225600000","endTime":"1767312000000"}}]`},
		{"calendar", `{"sourceType":"CALENDAR","platform":"DINGTALK","calendarId":"cal","sourceIds":["e1","e2"]}`, `[{"sourceType":"CALENDAR","platform":"DINGTALK","calendarEvents":[{"calendarId":"cal","eventId":"e1"}]},{"sourceType":"CALENDAR","platform":"DINGTALK","calendarEvents":[{"calendarId":"cal","eventId":"e2"}]}]`},
		{"approval", `{"sourceType":"APPROVAL","platform":"DINGTALK","sourceIds":["instance"]}`, `[{"sourceType":"APPROVAL","platform":"DINGTALK","approvalInstances":[{"processInstanceId":"instance"}]}]`},
		{"business", `{"sourceType":"DOCUMENT","platform":"BUSINESS_SYSTEM","sourceIds":["business"]}`, `[{"sourceType":"DOCUMENT","platform":"BUSINESS_SYSTEM","externalSourceId":"business"}]`},
		{"feishu document", `{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","resourceDomain":"DOCUMENT","sourceIds":["doc"],"documentType":"docx"}`, `[{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","feishuArchive":{"resourceDomain":"DOCUMENT","resources":[{"id":"doc","documentType":"docx"}]}}]`},
		{"feishu wiki", `{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","resourceDomain":"WIKI","sourceIds":["wiki"]}`, `[{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","feishuArchive":{"resourceDomain":"WIKI","resources":[{"id":"wiki"}]}}]`},
		{"feishu chat", `{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","resourceDomain":"CHAT","sourceIds":["chat"],"chatType":"GROUP"}`, `[{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","feishuArchive":{"resourceDomain":"CHAT","resources":[{"id":"chat","chatType":"GROUP"}]}}]`},
		{"feishu chat start", `{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","resourceDomain":"CHAT","sourceIds":["chat"],"chatType":"GROUP","startDateTime":"2026-01-01T08:00:00+08:00"}`, `[{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","feishuArchive":{"resourceDomain":"CHAT","resources":[{"id":"chat","chatType":"GROUP"}],"startDateTime":"2026-01-01T08:00:00+08:00"}}]`},
		{"feishu minutes", `{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","resourceDomain":"MINUTES","sourceIds":["minute"]}`, `[{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","feishuArchive":{"resourceDomain":"MINUTES","resources":[{"id":"minute"}]}}]`},
		{"feishu calendar", `{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","resourceDomain":"CALENDAR","calendarId":"cal","sourceIds":["event"]}`, `[{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","feishuArchive":{"resourceDomain":"CALENDAR","resources":[{"id":"event","calendarId":"cal"}]}}]`},
		{"feishu range", `{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","resourceDomain":"CALENDAR","calendarId":"cal","startDateTime":"2026-01-01T00:00:00Z","endDateTime":"2026-01-02T00:00:00Z"}`, `[{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","feishuArchive":{"resourceDomain":"CALENDAR","calendarRanges":[{"calendarId":"cal","startDateTime":"2026-01-01T00:00:00Z","endDateTime":"2026-01-02T00:00:00Z"}]}}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := contextReadSources(contextManifest(t, "["+tc.input+"]"))
			if err != nil {
				t.Fatal(err)
			}
			var want []any
			if err := json.Unmarshal([]byte(tc.wire), &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("wire changed: got %#v, want %#v", got, want)
			}
		})
	}
}

func TestCrossPlatformCoverageContextSourceUIDManifest(t *testing.T) {
	const uid = "9223372036854775807"
	refs, err := contextReadSources(contextManifest(t, `[
		{"sourceType":"DOCUMENT","platform":"DINGTALK","sourceIds":["a","b"],"sourceUid":`+uid+`},
		{"sourceType":"DOCUMENT","platform":"DINGTALK","externalSourceId":"c","sourceUid":42},
		{"sourceType":"DOCUMENT","platform":"DINGTALK","externalSourceId":"d","sourceUid":null},
		{"sourceType":"DOCUMENT","platform":"DINGTALK","sourceIds":["e"]}
	]`))
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []any{json.Number(uid), json.Number(uid), json.Number("42"), nil, nil} {
		source := refs[i].(map[string]any)
		if got, present := source["sourceUid"]; got != want || present != (want != nil) {
			t.Fatalf("source %d has sourceUid %#v, want %#v", i, got, want)
		}
	}
	for _, invalid := range []string{"0", "-42", "4.2", `"42"`, "9223372036854775808"} {
		input := `[{"sourceType":"DOCUMENT","platform":"DINGTALK","sourceIds":["doc"],"sourceUid":` + invalid + `}]`
		if _, err := contextReadSources(contextManifest(t, input)); err == nil || !strings.Contains(err.Error(), "sourceUid") {
			t.Fatalf("sourceUid %s: got %v", invalid, err)
		}
	}
}

func TestCrossPlatformCoverageContextSourceIDsRejectAmbiguousInput(t *testing.T) {
	for _, raw := range []string{
		`{"sourceType":"TODO","platform":"DINGTALK","sourceIds":[]}`,
		`{"sourceType":"TODO","platform":"DINGTALK","sourceIds":null}`,
		`{"sourceType":"TODO","platform":"DINGTALK","sourceIds":[123]}`,
		`{"sourceType":"TODO","platform":"DINGTALK","sourceIds":["0"]}`,
		`{"sourceType":"TODO","platform":"DINGTALK","sourceIds":["01"]}`,
		`{"sourceType":"TODO","platform":"DINGTALK","sourceIds":["9223372036854775808"]}`,
		`{"sourceType":"TODO","platform":"DINGTALK","sourceIds":["123","123"]}`,
		`{"sourceType":"TODO","platform":"DINGTALK","sourceIds":["123"],"memberIds":["456"]}`,
		`{"sourceType":"TODO","platform":"DINGTALK","sourceIds":["123"],"mailboxId":"box"}`,
		`{"sourceType":"MAIL","platform":"DINGTALK","sourceIds":["m1"]}`,
		`{"sourceType":"MAIL","platform":"DINGTALK","mailboxId":"box","sourceIds":"[\"m1\"]"}`,
		`{"sourceType":"MAIL","platform":"DINGTALK","mailboxId":"box","sourceIds":["m1"],"folderIds":["inbox"]}`,
		`{"sourceType":"MAIL","platform":"DINGTALK","mailboxId":"box","sourceIds":["m1"],"selection":{"messageIds":"[\"m2\"]"}}`,
		`{"sourceType":"MAIL","platform":"DINGTALK","mailboxId":"box","folderIds":["inbox"],"startDateTime":"yesterday","endDateTime":"today"}`,
		`{"sourceType":"MAIL","platform":"DINGTALK","mailboxId":"box","folderIds":["inbox"],"startDateTime":"2026-01-02T00:00:00Z","endDateTime":"2026-01-01T00:00:00Z"}`,
		`{"sourceType":"CALENDAR","platform":"DINGTALK","sourceIds":["event"]}`,
		`{"sourceType":"DOCUMENT","platform":"DINGTALK","sourceIds":[" doc "]}`,
		`{"sourceType":"DOCUMENT","platform":"DINGTALK","sourceIds":["doc id"]}`,
		`{"sourceType":"DOCUMENT","platform":"DINGTALK","sourceIds":["doc"],"uid":1}`,
		`{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","resourceDomain":"WIKI","sourceIds":["wiki"],"chatType":"GROUP"}`,
		`{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","resourceDomain":"DOCUMENT","sourceIds":["doc"]}`,
		`{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","resourceDomain":"DOCUMENT","sourceIds":["doc"],"documentType":"invalid"}`,
		`{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","resourceDomain":"CHAT","sourceIds":["chat"],"chatType":"invalid"}`,
		`{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","resourceDomain":"CHAT","sourceIds":["chat"],"startDateTime":"2026-01-01T00:00:00Z"}`,
		`{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","resourceDomain":"CALENDAR","calendarId":"cal","sourceIds":["event"],"startDateTime":"2026-01-01T00:00:00Z","endDateTime":"2026-01-02T00:00:00Z"}`,
	} {
		t.Run(raw, func(t *testing.T) {
			if _, err := contextReadSources(contextManifest(t, "["+raw+"]")); err == nil {
				t.Fatal("ambiguous source accepted")
			}
		})
	}
	// The limit applies after deterministic expansion, before any remote call.
	ids := make([]string, 101)
	for i := range ids {
		ids[i] = strings.Repeat("a", i+1)
	}
	input, _ := json.Marshal([]any{map[string]any{"sourceType": "IM", "platform": "DINGTALK", "sourceIds": ids}})
	if _, err := contextReadSources(contextManifest(t, string(input))); err == nil {
		t.Fatal("expanded manifest limit ignored")
	}
	if _, err := contextReadSources(contextManifest(t, `[{"sourceType":"TODO","platform":"DINGTALK","sourceIds":["123"]},{"sourceType":"TODO","platform":"DINGTALK","memberIds":["123"]}]`)); err == nil {
		t.Fatal("duplicate across new and legacy forms accepted")
	}
	if _, err := contextReadSources(contextManifest(t, `[{"sourceType":"DOCUMENT","platform":"DINGTALK","sourceIds":["doc"]},{"sourceType":"DOCUMENT","platform":"DINGTALK","externalSourceId":"doc","selection":{}}]`)); err == nil {
		t.Fatal("duplicate disguised by empty optional legacy fields accepted")
	}
}

func TestCrossPlatformCoverageContextSourceIDsCommandUsesUnchangedMCP(t *testing.T) {
	for _, mode := range []string{"create", "add", "validate"} {
		t.Run(mode, func(t *testing.T) {
			sourceUID := ""
			if mode != "validate" {
				sourceUID = `,"sourceUid":9223372036854775807`
			}
			path := contextManifest(t, `[{"sourceType":"TODO","platform":"DINGTALK","sourceIds":["123"]`+sourceUID+`}]`)
			calls := 0
			r := &contextRuntime{sessionFn: func(_ context.Context, mcp string, _ []string) (contextSession, error) {
				if mcp != contextSourceMCPID {
					t.Fatal(mcp)
				}
				return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
					if tool == contextSetMetadataTool {
						return contextTestResult(t, map[string]any{"generation": 7}), nil
					}
					calls++
					source := args["sources"].([]any)[0].(map[string]any)
					if mode == "validate" {
						source = source["source"].(map[string]any)
					} else if source["sourceUid"] != json.Number("9223372036854775807") {
						t.Fatalf("sourceUid must reach the write tool exactly: %v", source)
					}
					if source["sourceIds"] != nil || !reflect.DeepEqual(source["memberIds"], []any{"123"}) {
						t.Fatal(source)
					}
					switch mode {
					case "create":
						if tool != contextCompleteCreateTool {
							t.Fatal(tool)
						}
						return contextTestResult(t, map[string]any{"contextSetId": "cs_example", "status": "ACCEPTED"}), nil
					case "add":
						if tool != contextCompleteAddTool {
							t.Fatal(tool)
						}
						return contextTestResult(t, map[string]any{"results": []any{map[string]any{"requestIndex": 0, "status": "ADDED", "sourceScopeId": "source123"}}}), nil
					default:
						if tool != contextSourceValidateTool {
							t.Fatal(tool)
						}
						return contextTestResult(t, map[string]any{"results": []any{map[string]any{"clientItemId": "doc-1", "status": "ALLOWED"}}}), nil
					}
				}}, nil
			}}
			cmd := newContextSetCreateCommand(r)
			args := []string{"--name", "test", "--sources-file", path}
			if mode == "add" {
				cmd = newContextSourceAddCommand(r)
				args = []string{"--context-set", "cs_example", "--sources-file", path}
			}
			if mode == "validate" {
				cmd = newContextSourceValidateCommand(r)
				args = []string{"--context-set", "cs_example", "--sources-file", path}
			}
			cmd.SetArgs(args)
			cmd.SetIn(strings.NewReader("yes\n"))
			if err := corecmd.ExecuteForTest(cmd); err != nil {
				t.Fatal(err)
			}
			if calls != 1 {
				t.Fatal(calls)
			}
		})
	}
}

func TestCrossPlatformCoverageContextSharedSourceHelpExplainsManifest(t *testing.T) {
	root := newECTrialTestRoot()
	for _, path := range []string{"ec mkdir", "ec add-resource", "ec source validate"} {
		cmd, _, err := root.Find(strings.Fields(path))
		if err != nil {
			t.Fatal(err)
		}
		var b bytes.Buffer
		cmd.SetOut(&b)
		if err := cmd.Help(); err != nil {
			t.Fatal(err)
		}
		for _, word := range []string{"sourceIds", "sourceUid", "mailboxId", "TODO", "MAIL", "FEISHU_ARCHIVE", "sourceType", "resourceDomain"} {
			if !strings.Contains(b.String(), word) {
				t.Errorf("%s help omits %s", path, word)
			}
		}
	}
	wire := schemaContractPayloadForBoundCanonicals(t, root, "ec.set_create", "ec.source_add", "ec.source_validate")
	for name, tool := range wire.Tools {
		param := tool["parameters"].(map[string]any)["sources-file"].(map[string]any)
		if !strings.Contains(param["description"].(string), "sourceIds") {
			t.Errorf("%s schema omits sourceIds", name)
		}
	}
}

func TestCrossPlatformCoverageContextConnectorSourceGuidance(t *testing.T) {
	root := newECTrialTestRoot()
	var help bytes.Buffer
	root.SetOut(&help)
	root.SetArgs([]string{"ec", "add-resource", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(help.String(), contextConnectorSourceExample) {
		t.Fatal("add-resource help must include a complete connector manifest example")
	}
	sources, err := contextReadSources(contextManifest(t, contextConnectorSourceExample))
	if err != nil || len(sources) != 1 || !contextHasConnectorSources(sources) {
		t.Fatalf("invalid documented connector manifest: %v, %v", sources, err)
	}
	tool := executeSchemaQueryWithRoot(t, newECTrialTestRoot(), "--cli-path", "ec add-resource", "--compact")
	param, _ := schemaContractMap(tool["parameters"])["sources-file"]["description"].(string)
	for _, value := range []string{"EC_CONNECTOR", "OPEN_PLATFORM", "connector ls", "connector call", "pickerRefs", "resourceLocator", "expectedCapabilityVersion", "businessGroupId", "displayName"} {
		if !strings.Contains(param, value) {
			t.Errorf("compact sources-file schema omits %q", value)
		}
	}
}

func TestCrossPlatformCoverageContextConnectorSourceRejectsInvalidSelection(t *testing.T) {
	for _, tc := range []struct{ name, old, replacement, message string }{
		{"wrong platform", "OPEN_PLATFORM", "DINGTALK", "EC_CONNECTOR / OPEN_PLATFORM"},
		{"missing reference", "resourceLocator", "otherLocator", "缺少 selection.resourceLocator"},
		{"unknown selection", "menuKey", "extra", "不支持连接器来源字段 selection.extra"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := contextManifest(t, strings.Replace(contextConnectorSourceExample, tc.old, tc.replacement, 1))
			if _, err := contextReadSources(manifest); err == nil || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("expected %q, got %v", tc.message, err)
			}
		})
	}
}

func TestCrossPlatformCoverageContextSharedVariantsExplainEachUse(t *testing.T) {
	root := newECTrialTestRoot()
	for _, tc := range []struct {
		path string
		uses []string
	}{
		{"ec stat", []string{"--view metadata", "--view runtime"}},
		{"ec item status", []string{"--source-id", "--scope space"}},
		{"ec refresh", []string{"--mode incremental", "--mode full"}},
		{"ec archive", []string{"--archived=true", "--archived=false"}},
		{"ec source log", []string{"--view pending", "--view history"}},
		{"ec put", []string{"--context-set", "--name"}},
		{"ec read", []string{"--page-id", "--task-id"}},
	} {
		t.Run(tc.path, func(t *testing.T) {
			cmd, _, err := root.Find(strings.Fields(tc.path))
			if err != nil {
				t.Fatal(err)
			}
			var b bytes.Buffer
			cmd.SetOut(&b)
			if err := cmd.Help(); err != nil {
				t.Fatal(err)
			}
			for _, use := range tc.uses {
				if !strings.Contains(b.String(), use) {
					t.Errorf("help lacks explicit use %s", use)
				}
			}
		})
	}
}
