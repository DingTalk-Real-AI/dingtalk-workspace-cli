// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func TestCrossPlatformCoverageContextWikiHistoryDeclaredAndSchema(t *testing.T) {
	cases := []struct {
		path, canonical string
		flags           []string
		wantLong        []string
		forbidLong      []string
	}{
		{
			"ec wiki build-changes", "ec.wiki_build_changes",
			[]string{"context-set", "task-id", "limit", "offset"},
			[]string{"SPACE_CONFIGURE", "ZERO_CHANGE"},
			[]string{"需空间查看权限"},
		},
		{
			"ec wiki revisions", "ec.wiki_page_revisions",
			[]string{"context-set", "page-id", "after", "limit", "include-deleted"},
			[]string{"KNOWLEDGE_MANAGE", "空间管理员权限", "来源授权"},
			[]string{"需空间查看权限"},
		},
		{
			"ec wiki revision", "ec.wiki_page_revision",
			[]string{"context-set", "page-id", "version"},
			[]string{"KNOWLEDGE_MANAGE", "空间管理员权限", "来源授权"},
			[]string{"需空间查看权限"},
		},
		{
			"ec wiki diff", "ec.wiki_page_diff",
			[]string{"context-set", "page-id", "from", "to"},
			[]string{"KNOWLEDGE_MANAGE", "空间管理员权限", "来源授权"},
			[]string{"需空间查看权限"},
		},
	}
	root := newECTrialTestRoot()
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			cmd, rest, err := root.Find(strings.Fields(tc.path))
			if err != nil || len(rest) != 0 || cmd.CommandPath() != "dws "+tc.path {
				t.Fatalf("missing command %s: cmd=%v rest=%v err=%v", tc.path, cmd, rest, err)
			}
			for _, flag := range tc.flags {
				if cmd.Flags().Lookup(flag) == nil {
					t.Errorf("missing flag --%s", flag)
				}
			}
			for _, want := range tc.wantLong {
				if !strings.Contains(cmd.Long, want) {
					t.Errorf("command %s Long missing %q: %s", tc.path, want, cmd.Long)
				}
			}
			for _, bad := range tc.forbidLong {
				if strings.Contains(cmd.Long, bad) {
					t.Errorf("command %s Long still contains stale wording %q: %s", tc.path, bad, cmd.Long)
				}
			}
			tool := schemaContractPayloadForBoundCanonicals(t, root, tc.canonical).Tools[tc.canonical]
			if tool["availability"] != "available" || tool["result"] == nil || tool["effect"] != "read" || tool["confirmation"] != "not_required" {
				t.Fatalf("unexpected schema contract: %#v", tool)
			}
		})
	}
}

func TestCrossPlatformCoverageContextWikiBuildChangesSemanticsAndGuards(t *testing.T) {
	const (
		id    = "29aa2907-03de-4e40-a24b-f0d82b6b78b5"
		task  = "bt_20261223_001"
		trace = "2133d26417980185301681721d0dcd"
	)

	t.Run("changed with pagination concurrent edits and failed pages", func(t *testing.T) {
		got, err := runContextRefreshTest(t, []string{
			"wiki", "build-changes", "--context-set", id, "--task-id", task, "--limit", "100", "--offset", "0",
		}, nil, func(runtime *contextRuntime) {
			runtime.sessionFn = func(_ context.Context, mcpID string, scope []string) (contextSession, error) {
				if mcpID != contextSourceMCPID || !reflect.DeepEqual(scope, []string{id}) {
					t.Fatalf("unexpected scope: %s %v", mcpID, scope)
				}
				return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
					if tool != contextWikiBuildChangesTool {
						t.Fatalf("unexpected tool: %s", tool)
					}
					want := map[string]any{"contextSetId": id, "taskId": task, "limit": 100, "offset": 0}
					if !reflect.DeepEqual(args, want) {
						t.Fatalf("unexpected args: got %#v want %#v", args, want)
					}
					return contextTestResult(t, map[string]any{
						"success": true,
						"traceId": trace,
						"result": map[string]any{
							"version":          contextWikiBuildChangesVersion,
							"taskId":           task,
							"buildType":        "INCREMENTAL",
							"state":            "SUCCEEDED",
							"publishOutcome":   "PARTIAL_PUBLISHED",
							"changeStatus":     "CHANGED",
							"publishedVersion": "v12",
							"inputs":           []any{map[string]any{"sourceId": "doc-1"}},
							"added":            []any{map[string]any{"pageId": "pid_111111111111"}},
							"modified":         []any{map[string]any{"pageId": "pid_222222222222"}},
							"deleted":          []any{map[string]any{"pageId": "pid_333333333333"}},
							"failedPages":      []any{map[string]any{"pageId": "pid_444444444444", "error": "timeout"}},
							"concurrentManualEdits": []any{
								map[string]any{"pageId": "pid_222222222222", "manualEditPreserved": true},
							},
							"counts":     map[string]any{"added": 1, "modified": 1, "deleted": 1},
							"truncated":  false,
							"pagination": map[string]any{"offset": 0, "limit": 100, "hasMore": true},
						},
					}), nil
				}}, nil
			}
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got["outcome"] != "success" {
			t.Fatalf("unexpected outcome: %#v", got)
		}
		data := got["data"].(map[string]any)
		if data["contextSetId"] != id || data["changeStatus"] != "CHANGED" || data["publishedVersion"] != "v12" || data["traceId"] != trace {
			t.Fatalf("unexpected payload: %#v", data)
		}
		summary := data["summary"].(map[string]any)
		if summary["zeroChangeConfirmed"] != false || summary["publishedVersionStatus"] != "known" ||
			summary["hasConcurrentManualEdits"] != true || summary["hasFailedPages"] != true {
			t.Fatalf("unexpected summary: %#v", summary)
		}
		wantNext := "dws ec wiki build-changes --context-set " + id + " --task-id " + task + " --limit 100 --offset 100 --format json"
		if summary["nextCommand"] != wantNext {
			t.Fatalf("unexpected nextCommand: got %q want %q", summary["nextCommand"], wantNext)
		}
		pag := got["meta"].(map[string]any)["pagination"].(map[string]any)
		if pag["endpoint_exhausted"] != false {
			t.Fatalf("expected endpoint_exhausted=false: %#v", pag)
		}
	})

	t.Run("zero change vs unavailable vs legacy untracked vs retained previous unknown version", func(t *testing.T) {
		for _, tc := range []struct {
			name             string
			changeStatus     string
			publishOutcome   string
			publishedVersion any
			retained         map[string]any
			wantZero         bool
			wantVerStatus    string
			wantNoteSubstr   string
		}{
			{
				name:           "confirmed zero change",
				changeStatus:   "ZERO_CHANGE",
				publishOutcome: "ZERO_CHANGE_NO_PUBLISH",
				wantZero:       true,
				wantVerStatus:  "zero_change_no_publish",
				wantNoteSubstr: "零改动",
			},
			{
				name:           "unavailable is never zero change",
				changeStatus:   "UNAVAILABLE",
				publishOutcome: "UNAVAILABLE",
				wantZero:       false,
				wantVerStatus:  "unknown",
				wantNoteSubstr: "不表示零改动",
			},
			{
				name:           "legacy untracked is never zero change",
				changeStatus:   "LEGACY_UNTRACKED",
				publishOutcome: "PUBLISHED",
				wantZero:       false,
				wantVerStatus:  "unknown",
				wantNoteSubstr: "不表示零改动",
			},
			{
				name:           "retained previous with null publishedVersion stays null and marked unknown",
				changeStatus:   "UNAVAILABLE",
				publishOutcome: "RETAINED_PREVIOUS",
				retained:       map[string]any{"scopePublishedVersionPreserved": true},
				wantZero:       false,
				wantVerStatus:  "retained_previous_unknown",
				wantNoteSubstr: "已保留旧版，版本号未知",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got, err := runContextRefreshTest(t, []string{
					"wiki", "build-changes", "--context-set", id, "--task-id", task,
				}, nil, func(runtime *contextRuntime) {
					runtime.sessionFn = func(_ context.Context, _ string, _ []string) (contextSession, error) {
						return contextSession{invoke: func(_ context.Context, _ string, args map[string]any) (transport.ToolCallResult, error) {
							// Omitted --limit / --offset must not be sent as 0.
							if _, hasLimit := args["limit"]; hasLimit {
								t.Fatalf("unexpected default limit sent: %#v", args)
							}
							if _, hasOffset := args["offset"]; hasOffset {
								t.Fatalf("unexpected default offset sent: %#v", args)
							}
							return contextTestResult(t, map[string]any{
								"version":           contextWikiBuildChangesVersion,
								"taskId":            task,
								"changeStatus":      tc.changeStatus,
								"publishOutcome":    tc.publishOutcome,
								"publishedVersion":  tc.publishedVersion,
								"retainedOnFailure": tc.retained,
								"added":             []any{},
								"modified":          []any{},
								"deleted":           []any{},
								"pagination":        map[string]any{"offset": 0, "limit": 512, "hasMore": false},
							}), nil
						}}, nil
					}
				})
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				data := got["data"].(map[string]any)
				if data["publishedVersion"] != tc.publishedVersion {
					t.Fatalf("publishedVersion mutated: %#v", data["publishedVersion"])
				}
				summary := data["summary"].(map[string]any)
				if summary["zeroChangeConfirmed"] != tc.wantZero || summary["publishedVersionStatus"] != tc.wantVerStatus ||
					!strings.Contains(stringMapValue(summary, "publishedVersionNote"), tc.wantNoteSubstr) {
					t.Fatalf("unexpected summary: %#v", summary)
				}
			})
		}
	})

	t.Run("mismatch missing tool and permission denied", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			reply      func() (transport.ToolCallResult, error)
			wantReason string
			wantCode   string
			wantAction string
		}{
			{
				name: "wrong taskId rejected",
				reply: func() (transport.ToolCallResult, error) {
					return contextTestResult(t, map[string]any{"version": contextWikiBuildChangesVersion, "taskId": "other", "changeStatus": "ZERO_CHANGE"}), nil
				},
				wantReason: "context_wiki_build_changes_receipt_mismatch",
				wantAction: "dws ec wiki rebuild-status --context-set " + id + " --task-id " + task + " --format json",
			},
			{
				name: "wrong version rejected",
				reply: func() (transport.ToolCallResult, error) {
					return contextTestResult(t, map[string]any{"version": "ec.wiki.build-changes.v2", "taskId": task, "changeStatus": "ZERO_CHANGE"}), nil
				},
				wantReason: "context_wiki_build_changes_receipt_mismatch",
			},
			{
				name: "missing tool returns discovery error",
				reply: func() (transport.ToolCallResult, error) {
					return transport.ToolCallResult{}, apperrors.NewValidation("missing", apperrors.WithReason("published_mcp_tool_not_found"))
				},
				wantReason: "context_wiki_history_contract_unavailable",
				wantAction: "dws mcp published tools 10780 --format json",
			},
			{
				name: "permission denied preserved with acl action",
				reply: func() (transport.ToolCallResult, error) {
					return contextTestResult(t, map[string]any{"success": false, "errorCode": "PERMISSION_DENIED", "errorMsg": "denied", "traceId": trace}), nil
				},
				wantReason: "context_business_error",
				wantCode:   "PERMISSION_DENIED",
				wantAction: "dws ec acl get --context-set " + id + " --format json",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, err := runContextRefreshTest(t, []string{
					"wiki", "build-changes", "--context-set", id, "--task-id", task,
				}, nil, func(runtime *contextRuntime) {
					runtime.sessionFn = func(_ context.Context, _ string, _ []string) (contextSession, error) {
						return contextSession{invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
							return tc.reply()
						}}, nil
					}
				})
				var typed *apperrors.Error
				if !errors.As(err, &typed) || typed.Reason != tc.wantReason || typed.ServerDiag.ServerErrorCode != tc.wantCode {
					t.Fatalf("got %#v, want reason=%q code=%q", err, tc.wantReason, tc.wantCode)
				}
				if tc.wantAction != "" && !reflect.DeepEqual(typed.Actions, []string{tc.wantAction}) {
					t.Fatalf("got actions %v, want [%s]", typed.Actions, tc.wantAction)
				}
			})
		}
	})
}

func TestCrossPlatformCoverageContextWikiPageHistoryAndDiff(t *testing.T) {
	const (
		id    = "29aa2907-03de-4e40-a24b-f0d82b6b78b5"
		page  = "pid_08405be187fd"
		trace = "213f0d6417980185057112990d0de2"
	)

	t.Run("revisions cursor pagination preserves opaque cursor verbatim and include-deleted", func(t *testing.T) {
		got, err := runContextRefreshTest(t, []string{
			"wiki", "revisions", "--context-set", id, "--page-id", page, "--after", " rev_5 ", "--limit", "20", "--include-deleted",
		}, nil, func(runtime *contextRuntime) {
			runtime.sessionFn = func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
					want := map[string]any{"contextSetId": id, "pageId": page, "after": " rev_5 ", "limit": 20, "includeDeleted": true}
					if tool != contextWikiPageRevisionsTool || !reflect.DeepEqual(args, want) {
						t.Fatalf("unexpected call: %s %#v", tool, args)
					}
					return contextTestResult(t, map[string]any{
						"success": true,
						"traceId": trace,
						"result": map[string]any{
							"complete":   false,
							"nextCursor": " rev_3 ",
							"revisions": []any{
								map[string]any{"revision": "4", "sourceType": "COMPILE", "readable": true, "contentPurged": false, "sourcesComplete": true},
								map[string]any{"revision": "3", "sourceType": "MANUAL_EDIT", "readable": false, "contentPurged": true, "sourcesComplete": true},
							},
						},
					}), nil
				}}, nil
			}
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		data := got["data"].(map[string]any)
		if data["nextCursor"] != " rev_3 " || data["complete"] != false || data["pageId"] != page {
			t.Fatalf("unexpected revisions payload: %#v", data)
		}
		pag := got["meta"].(map[string]any)["pagination"].(map[string]any)
		if pag["endpoint_exhausted"] != false || pag["next_token"] != " rev_3 " {
			t.Fatalf("unexpected pagination meta: %#v", pag)
		}
	})

	t.Run("revision success and navigation selector normalization", func(t *testing.T) {
		navPage := "dsc_" + id + "_" + page
		got, err := runContextRefreshTest(t, []string{
			"wiki", "revision", "--context-set", id, "--page-id", navPage, "--version", "2",
		}, nil, func(runtime *contextRuntime) {
			runtime.sessionFn = func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
					if tool != contextWikiPageRevisionTool || args["pageId"] != navPage || args["version"] != "2" {
						t.Fatalf("unexpected call: %s %#v", tool, args)
					}
					return contextTestResult(t, map[string]any{
						"pageId":          page,
						"slug":            "wiki/rule.md",
						"revision":        "2",
						"bodyMd":          "审批时限：5 天",
						"sourceType":      "COMPILE",
						"sourcesComplete": true,
						"sources":         []any{map[string]any{"sourceId": "doc-rule"}},
					}), nil
				}}, nil
			}
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		data := got["data"].(map[string]any)
		if data["bodyMd"] != "审批时限：5 天" || data["revision"] != "2" || data["pageId"] != page {
			t.Fatalf("unexpected revision payload: %#v", data)
		}
	})

	t.Run("diff success with numeric from/to and sources union", func(t *testing.T) {
		got, err := runContextRefreshTest(t, []string{
			"wiki", "diff", "--context-set", id, "--page-id", page, "--from", "1", "--to", "2",
		}, nil, func(runtime *contextRuntime) {
			runtime.sessionFn = func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
					if tool != contextWikiPageDiffTool || args["from"] != "1" || args["to"] != "2" {
						t.Fatalf("unexpected call: %s %#v", tool, args)
					}
					return contextTestResult(t, map[string]any{
						"pageId":          page,
						"from":            json.Number("1"),
						"to":              json.Number("2"),
						"diff":            "- 审批时限：3 天\n+ 审批时限：5 天\n",
						"truncated":       false,
						"sourcesComplete": true,
						"sources":         []any{map[string]any{"sourceId": "doc-rule-v1"}, map[string]any{"sourceId": "doc-rule-v2"}},
					}), nil
				}}, nil
			}
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		data := got["data"].(map[string]any)
		if !strings.Contains(stringMapValue(data, "diff"), "+ 审批时限：5 天") {
			t.Fatalf("unexpected diff payload: %#v", data)
		}
	})

	t.Run("purged and permission denied never downgrade to empty or latest page", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			argv       []string
			code       string
			wantAction string
		}{
			{
				name:       "revisions permission denied",
				argv:       []string{"wiki", "revisions", "--context-set", id, "--page-id", page},
				code:       "PERMISSION_DENIED",
				wantAction: "dws ec acl get --context-set " + id + " --format json",
			},
			{
				name:       "revision purged points to revisions not ec read",
				argv:       []string{"wiki", "revision", "--context-set", id, "--page-id", page, "--version", "1"},
				code:       "WIKI_CONTENT_PURGED",
				wantAction: "dws ec wiki revisions --context-set " + id + " --page-id " + page + " --format json",
			},
			{
				name:       "diff purged points to revisions not ec read",
				argv:       []string{"wiki", "diff", "--context-set", id, "--page-id", page, "--from", "1", "--to", "2"},
				code:       "WIKI_CONTENT_PURGED",
				wantAction: "dws ec wiki revisions --context-set " + id + " --page-id " + page + " --format json",
			},
			{
				name:       "diff permission denied points to acl",
				argv:       []string{"wiki", "diff", "--context-set", id, "--page-id", page, "--from", "1", "--to", "2"},
				code:       "PERMISSION_DENIED",
				wantAction: "dws ec acl get --context-set " + id + " --format json",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				calls := 0
				_, err := runContextRefreshTest(t, tc.argv, nil, func(runtime *contextRuntime) {
					runtime.sessionFn = func(_ context.Context, _ string, _ []string) (contextSession, error) {
						return contextSession{invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
							calls++
							return contextTestResult(t, map[string]any{"success": false, "errorCode": tc.code, "errorMsg": "blocked", "traceId": trace}), nil
						}}, nil
					}
				})
				var typed *apperrors.Error
				if calls != 1 || !errors.As(err, &typed) || typed.ServerDiag.ServerErrorCode != tc.code || typed.ServerDiag.TraceID != trace {
					t.Fatalf("calls=%d err=%#v", calls, err)
				}
				if !reflect.DeepEqual(typed.Actions, []string{tc.wantAction}) {
					t.Fatalf("got actions %v, want [%s]", typed.Actions, tc.wantAction)
				}
			})
		}
	})

	t.Run("malformed responses rejected", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			argv       []string
			payload    map[string]any
			wantReason string
		}{
			{
				name:       "revisions missing array",
				argv:       []string{"wiki", "revisions", "--context-set", id, "--page-id", page},
				payload:    map[string]any{"complete": true},
				wantReason: "context_wiki_history_invalid_response",
			},
			{
				name:       "revisions mismatched contextSetId",
				argv:       []string{"wiki", "revisions", "--context-set", id, "--page-id", page},
				payload:    map[string]any{"contextSetId": "other-space-id", "pageId": page, "complete": true, "revisions": []any{map[string]any{"note": "OTHER_SPACE_SECRET_REV"}}},
				wantReason: "context_wiki_history_invalid_response",
			},
			{
				name:       "revisions mismatched pageId",
				argv:       []string{"wiki", "revisions", "--context-set", id, "--page-id", page},
				payload:    map[string]any{"contextSetId": id, "pageId": "pid_ffffffffffff", "complete": true, "revisions": []any{}},
				wantReason: "context_wiki_history_invalid_response",
			},
			{
				name:       "revisions incomplete without nextCursor",
				argv:       []string{"wiki", "revisions", "--context-set", id, "--page-id", page},
				payload:    map[string]any{"pageId": page, "complete": false, "revisions": []any{}},
				wantReason: "pagination_inconsistent",
			},
			{
				name:       "revisions complete true contradicts nextCursor",
				argv:       []string{"wiki", "revisions", "--context-set", id, "--page-id", page},
				payload:    map[string]any{"pageId": page, "complete": true, "nextCursor": "rev_2", "revisions": []any{}},
				wantReason: "pagination_inconsistent",
			},
			{
				name:       "revisions missing complete and nextCursor",
				argv:       []string{"wiki", "revisions", "--context-set", id, "--page-id", page},
				payload:    map[string]any{"pageId": page, "revisions": []any{}},
				wantReason: "pagination_inconsistent",
			},
			{
				name:       "revisions non-string nextCursor",
				argv:       []string{"wiki", "revisions", "--context-set", id, "--page-id", page},
				payload:    map[string]any{"pageId": page, "complete": false, "nextCursor": 123, "revisions": []any{}},
				wantReason: "pagination_inconsistent",
			},
			{
				name:       "revisions blank nextCursor",
				argv:       []string{"wiki", "revisions", "--context-set", id, "--page-id", page},
				payload:    map[string]any{"pageId": page, "complete": false, "nextCursor": "   ", "revisions": []any{}},
				wantReason: "pagination_inconsistent",
			},
			{
				name:       "revisions non-bool complete",
				argv:       []string{"wiki", "revisions", "--context-set", id, "--page-id", page},
				payload:    map[string]any{"pageId": page, "complete": "false", "revisions": []any{}},
				wantReason: "pagination_inconsistent",
			},
			{
				name:       "revisions explicit complete null with valid cursor rejected for boolean schema",
				argv:       []string{"wiki", "revisions", "--context-set", id, "--page-id", page},
				payload:    map[string]any{"pageId": page, "complete": nil, "nextCursor": "rev_2", "revisions": []any{map[string]any{"revision": "1", "title": "OTHER_SPACE_SECRET_REV"}}},
				wantReason: "pagination_inconsistent",
			},
			{
				name:       "revisions explicit complete null with null cursor",
				argv:       []string{"wiki", "revisions", "--context-set", id, "--page-id", page},
				payload:    map[string]any{"pageId": page, "complete": nil, "nextCursor": nil, "revisions": []any{}},
				wantReason: "pagination_inconsistent",
			},
			{
				name:       "revisions arbitrary suffix pageId rejected",
				argv:       []string{"wiki", "revisions", "--context-set", id, "--page-id", "pid_0123456789ab"},
				payload:    map[string]any{"pageId": "0123456789ab", "complete": true, "revisions": []any{map[string]any{"revision": "1", "title": "OTHER_SPACE_SECRET_REV"}}},
				wantReason: "context_wiki_history_invalid_response",
			},
			{
				name:       "revisions non-canonical prefix selector rejected",
				argv:       []string{"wiki", "revisions", "--context-set", id, "--page-id", "prefix_" + page},
				payload:    map[string]any{"pageId": page, "complete": true, "revisions": []any{map[string]any{"revision": "1", "title": "OTHER_SPACE_SECRET_REV"}}},
				wantReason: "context_wiki_history_invalid_response",
			},
			{
				name:       "revisions cross-space selector rejected",
				argv:       []string{"wiki", "revisions", "--context-set", id, "--page-id", "dsc_11111111-1111-1111-1111-111111111111_" + page},
				payload:    map[string]any{"pageId": page, "complete": true, "revisions": []any{map[string]any{"revision": "1", "title": "OTHER_SPACE_SECRET_REV"}}},
				wantReason: "context_wiki_history_invalid_response",
			},
			{
				name:       "revision missing bodyMd",
				argv:       []string{"wiki", "revision", "--context-set", id, "--page-id", page, "--version", "1"},
				payload:    map[string]any{"pageId": page, "revision": "1"},
				wantReason: "context_wiki_history_invalid_response",
			},
			{
				name:       "revision arbitrary suffix pageId never leaks body",
				argv:       []string{"wiki", "revision", "--context-set", id, "--page-id", "pid_0123456789ab", "--version", "1"},
				payload:    map[string]any{"pageId": "0123456789ab", "revision": "1", "bodyMd": "WRONG_REVISION_SECRET_BODY"},
				wantReason: "context_wiki_history_invalid_response",
			},
			{
				name:       "revision cross-space selector never leaks body",
				argv:       []string{"wiki", "revision", "--context-set", id, "--page-id", "dsc_11111111-1111-1111-1111-111111111111_" + page, "--version", "1"},
				payload:    map[string]any{"pageId": page, "revision": "1", "bodyMd": "WRONG_REVISION_SECRET_BODY"},
				wantReason: "context_wiki_history_invalid_response",
			},
			{
				name:       "revision non-uuid space selector never leaks body",
				argv:       []string{"wiki", "revision", "--context-set", "not-a-uuid-space", "--page-id", "dsc_not-a-uuid-space_" + page, "--version", "1"},
				payload:    map[string]any{"pageId": page, "revision": "1", "bodyMd": "WRONG_REVISION_SECRET_BODY"},
				wantReason: "context_wiki_history_invalid_response",
			},
			{
				name:       "diff arbitrary suffix pageId never leaks diff",
				argv:       []string{"wiki", "diff", "--context-set", id, "--page-id", "pid_0123456789ab", "--from", "1", "--to", "2"},
				payload:    map[string]any{"pageId": "0123456789ab", "from": "1", "to": "2", "diff": "+WRONG_SPACE_SECRET_DIFF"},
				wantReason: "context_wiki_history_invalid_response",
			},
			{
				name:       "diff cross-space selector never leaks diff",
				argv:       []string{"wiki", "diff", "--context-set", id, "--page-id", "dsc_11111111-1111-1111-1111-111111111111_" + page, "--from", "1", "--to", "2"},
				payload:    map[string]any{"pageId": page, "from": "1", "to": "2", "diff": "+WRONG_SPACE_SECRET_DIFF"},
				wantReason: "context_wiki_history_invalid_response",
			},
			{
				name:       "revision wrong contextSetId never leaks body",
				argv:       []string{"wiki", "revision", "--context-set", id, "--page-id", page, "--version", "1"},
				payload:    map[string]any{"contextSetId": "other-space-id", "pageId": page, "revision": "1", "bodyMd": "WRONG_REVISION_SECRET_BODY"},
				wantReason: "context_wiki_history_invalid_response",
			},
			{
				name:       "revision non-string contextSetId never leaks body",
				argv:       []string{"wiki", "revision", "--context-set", id, "--page-id", page, "--version", "1"},
				payload:    map[string]any{"contextSetId": 999, "pageId": page, "revision": "1", "bodyMd": "WRONG_REVISION_SECRET_BODY"},
				wantReason: "context_wiki_history_invalid_response",
			},
			{
				name:       "revision wrong pageId",
				argv:       []string{"wiki", "revision", "--context-set", id, "--page-id", page, "--version", "1"},
				payload:    map[string]any{"pageId": "pid_ffffffffffff", "revision": "1", "bodyMd": "WRONG_REVISION_SECRET_BODY"},
				wantReason: "context_wiki_history_invalid_response",
			},
			{
				name:       "revision mismatched version never leaks body",
				argv:       []string{"wiki", "revision", "--context-set", id, "--page-id", page, "--version", "1"},
				payload:    map[string]any{"pageId": page, "revision": "2", "bodyMd": "WRONG_REVISION_SECRET_BODY"},
				wantReason: "context_wiki_history_invalid_response",
			},
			{
				name:       "revision non-integer version",
				argv:       []string{"wiki", "revision", "--context-set", id, "--page-id", page, "--version", "1"},
				payload:    map[string]any{"pageId": page, "revision": "1.5", "bodyMd": "WRONG_REVISION_SECRET_BODY"},
				wantReason: "context_wiki_history_invalid_response",
			},
			{
				name:       "diff missing diff field",
				argv:       []string{"wiki", "diff", "--context-set", id, "--page-id", page, "--from", "1", "--to", "2"},
				payload:    map[string]any{"pageId": page, "from": "1", "to": "2"},
				wantReason: "context_wiki_history_invalid_response",
			},
			{
				name:       "diff wrong contextSetId never leaks diff",
				argv:       []string{"wiki", "diff", "--context-set", id, "--page-id", page, "--from", "1", "--to", "2"},
				payload:    map[string]any{"contextSetId": "other-space-id", "pageId": page, "from": "1", "to": "2", "diff": "+WRONG_SPACE_SECRET_DIFF"},
				wantReason: "context_wiki_history_invalid_response",
			},
			{
				name:       "diff mismatched version",
				argv:       []string{"wiki", "diff", "--context-set", id, "--page-id", page, "--from", "1", "--to", "2"},
				payload:    map[string]any{"pageId": page, "from": "1", "to": "3", "diff": "+WRONG_SPACE_SECRET_DIFF"},
				wantReason: "context_wiki_history_invalid_response",
			},
			{
				name:       "diff unparseable version field",
				argv:       []string{"wiki", "diff", "--context-set", id, "--page-id", page, "--from", "1", "--to", "2"},
				payload:    map[string]any{"pageId": page, "from": "not-a-rev", "to": "2", "diff": "+WRONG_SPACE_SECRET_DIFF"},
				wantReason: "context_wiki_history_invalid_response",
			},
			{
				name:       "build-changes wrong contextSetId never leaks added",
				argv:       []string{"wiki", "build-changes", "--context-set", id, "--task-id", "bt_1"},
				payload:    map[string]any{"contextSetId": "other-space-id", "version": contextWikiBuildChangesVersion, "taskId": "bt_1", "changeStatus": "CHANGED", "added": []any{map[string]any{"title": "WRONG_SPACE_SECRET_DIFF"}}},
				wantReason: "context_wiki_build_changes_receipt_mismatch",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rt := &contextRuntime{
					sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
						return contextSession{invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
							return contextTestResult(t, tc.payload), nil
						}}, nil
					},
				}
				text, exit := contextGuidanceRunRootText(t, t.Context(), rt, io.Discard, tc.argv...)
				if exit == 0 || !strings.Contains(text, tc.wantReason) {
					t.Fatalf("got exit=%d text=%s, want %s", exit, text, tc.wantReason)
				}
				for _, secret := range []string{"WRONG_REVISION_SECRET_BODY", "WRONG_SPACE_SECRET_DIFF", "OTHER_SPACE_SECRET_REV"} {
					if strings.Contains(text, secret) {
						t.Fatalf("mismatched payload secret %q leaked in error output: %s", secret, text)
					}
				}
			})
		}

		// Integer normalization ("01" / 1.0 == 1), omitted complete with valid cursor,
		// complete=true with null cursor, and valid same-space dsc_<uuid>_pid_<12hex> normalization succeed.
		validSelector := "dsc_" + id + "_" + page
		for _, tc := range []struct {
			name    string
			argv    []string
			payload map[string]any
			check   func(t *testing.T, got map[string]any)
		}{
			{
				name:    "revisions omitted complete with valid nextCursor omits conflicting complete key",
				argv:    []string{"wiki", "revisions", "--context-set", id, "--page-id", page},
				payload: map[string]any{"pageId": page, "nextCursor": "rev_next", "revisions": []any{map[string]any{"revision": "1"}}},
				check: func(t *testing.T, got map[string]any) {
					data := got["data"].(map[string]any)
					if _, exists := data["complete"]; exists {
						t.Fatalf("omitted complete must not synthesize null/conflicting key: %#v", data)
					}
					pg := got["meta"].(map[string]any)["pagination"].(map[string]any)
					if pg["endpoint_exhausted"] != false || pg["next_token"] != "rev_next" {
						t.Fatalf("unexpected pagination meta: %#v", pg)
					}
				},
			},
			{
				name:    "revisions complete true with null nextCursor succeeds exhausted",
				argv:    []string{"wiki", "revisions", "--context-set", id, "--page-id", page},
				payload: map[string]any{"pageId": page, "complete": true, "nextCursor": nil, "revisions": []any{}},
				check: func(t *testing.T, got map[string]any) {
					pg := got["meta"].(map[string]any)["pagination"].(map[string]any)
					if pg["endpoint_exhausted"] != true || pg["next_token"] != nil {
						t.Fatalf("unexpected exhausted pagination meta: %#v", pg)
					}
				},
			},
			{
				name:    "revisions valid same-space dsc selector normalizes to pid",
				argv:    []string{"wiki", "revisions", "--context-set", id, "--page-id", validSelector},
				payload: map[string]any{"contextSetId": id, "pageId": page, "complete": true, "revisions": []any{}},
			},
			{
				name:    "revision valid same-space dsc selector normalizes to pid",
				argv:    []string{"wiki", "revision", "--context-set", id, "--page-id", validSelector, "--version", "1"},
				payload: map[string]any{"contextSetId": id, "pageId": page, "revision": "1", "bodyMd": "ok"},
			},
			{
				name:    "diff valid same-space dsc selector normalizes to pid",
				argv:    []string{"wiki", "diff", "--context-set", id, "--page-id", validSelector, "--from", "1", "--to", "2"},
				payload: map[string]any{"contextSetId": id, "pageId": page, "from": "1", "to": "2", "diff": "+ok"},
			},
			{
				name:    "revision decimal zero matches integer request",
				argv:    []string{"wiki", "revision", "--context-set", id, "--page-id", page, "--version", "01"},
				payload: map[string]any{"pageId": page, "revision": json.Number("1.0"), "bodyMd": "ok"},
			},
			{
				name:    "diff omits optional from/to fields",
				argv:    []string{"wiki", "diff", "--context-set", id, "--page-id", page, "--from", "1", "--to", "2"},
				payload: map[string]any{"pageId": page, "diff": "+line"},
			},
			{
				name:    "diff normalizes decimal zero from/to",
				argv:    []string{"wiki", "diff", "--context-set", id, "--page-id", page, "--from", "01", "--to", "02"},
				payload: map[string]any{"pageId": page, "from": json.Number("1.0"), "to": "2.0", "diff": "+line"},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got, err := runContextRefreshTest(t, tc.argv, nil, func(runtime *contextRuntime) {
					runtime.sessionFn = func(_ context.Context, _ string, _ []string) (contextSession, error) {
						return contextSession{invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
							return contextTestResult(t, tc.payload), nil
						}}, nil
					}
				})
				if err != nil || got["outcome"] != "success" {
					t.Fatalf("expected success for %s, got err=%v body=%#v", tc.name, err, got)
				}
				if tc.check != nil {
					tc.check(t, got)
				}
			})
		}
	})
}

func TestCrossPlatformCoverageContextWikiHistoryValidation(t *testing.T) {
	const (
		id   = "29aa2907-03de-4e40-a24b-f0d82b6b78b5"
		page = "pid_08405be187fd"
	)
	for _, tc := range []struct {
		name string
		argv []string
	}{
		{"build-changes limit zero", []string{"wiki", "build-changes", "--context-set", id, "--task-id", "t1", "--limit", "0"}},
		{"build-changes limit over 512", []string{"wiki", "build-changes", "--context-set", id, "--task-id", "t1", "--limit", "513"}},
		{"build-changes negative offset", []string{"wiki", "build-changes", "--context-set", id, "--task-id", "t1", "--offset", "-1"}},
		{"build-changes control char task", []string{"wiki", "build-changes", "--context-set", id, "--task-id", "t1\nbad"}},
		{"revisions limit over 64", []string{"wiki", "revisions", "--context-set", id, "--page-id", page, "--limit", "65"}},
		{"revisions control char after", []string{"wiki", "revisions", "--context-set", id, "--page-id", page, "--after", "bad\x00cursor"}},
		{"revision non-numeric version", []string{"wiki", "revision", "--context-set", id, "--page-id", page, "--version", "v1"}},
		{"revision zero version", []string{"wiki", "revision", "--context-set", id, "--page-id", page, "--version", "0"}},
		{"diff invalid from", []string{"wiki", "diff", "--context-set", id, "--page-id", page, "--from", "-1", "--to", "2"}},
		{"diff invalid to", []string{"wiki", "diff", "--context-set", id, "--page-id", page, "--from", "1", "--to", "abc"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			_, err := runContextRefreshTest(t, tc.argv, nil, func(runtime *contextRuntime) {
				runtime.sessionFn = func(_ context.Context, _ string, _ []string) (contextSession, error) {
					called = true
					return contextSession{}, nil
				}
			})
			var typed *apperrors.Error
			if called || !errors.As(err, &typed) || typed.Category != apperrors.CategoryValidation {
				t.Fatalf("expected validation error without session call: called=%t err=%#v", called, err)
			}
		})
	}
}

func TestCrossPlatformCoverageContextWikiHistoryHelpers(t *testing.T) {
	if v, ok := contextWikiAnyInt(42); !ok || v != 42 {
		t.Fatalf("int: %d %v", v, ok)
	}
	if v, ok := contextWikiAnyInt(int64(7)); !ok || v != 7 {
		t.Fatalf("int64: %d %v", v, ok)
	}
	if v, ok := contextWikiAnyInt(float64(9)); !ok || v != 9 {
		t.Fatalf("float64: %d %v", v, ok)
	}
	if v, ok := contextWikiAnyInt(json.Number("12")); !ok || v != 12 {
		t.Fatalf("json.Number: %d %v", v, ok)
	}
	if v, ok := contextWikiAnyInt(json.Number("0.0")); !ok || v != 0 {
		t.Fatalf("json.Number 0.0: %d %v", v, ok)
	}
	if v, ok := contextWikiAnyInt(json.Number("512.00")); !ok || v != 512 {
		t.Fatalf("json.Number 512.00: %d %v", v, ok)
	}
	for _, bad := range []json.Number{"1.5", "3.0000000000000001", "1.", "abc"} {
		if _, ok := contextWikiAnyInt(bad); ok {
			t.Fatalf("expected non-integer json.Number %q to fail", bad)
		}
	}
	if _, ok := contextWikiAnyInt("bad"); ok {
		t.Fatal("expected string to fail contextWikiAnyInt")
	}
	if contextWikiRevisionString(nil) != "" || contextWikiRevisionString(3) != "3" ||
		contextWikiRevisionString(int64(4)) != "4" || contextWikiRevisionString(float64(5)) != "5" ||
		contextWikiRevisionString(float64(5.5)) != "" || contextWikiRevisionString(json.Number("2.0")) != "2" ||
		contextWikiRevisionString(json.Number("2.5")) != "" || contextWikiRevisionString(struct{}{}) != "" {
		t.Fatal("unexpected contextWikiRevisionString result")
	}

	t.Run("build-changes decimal-zero pagination and non-integer guard", func(t *testing.T) {
		const id = "eb55a45c-2aa8-4ced-a6c8-adb5e1235846"
		const task = "36da7aa3-006f-432f-9286-047aa9fbc0de"
		pageIdx := 0
		sessionFn := func(runtime *contextRuntime) {
			runtime.sessionFn = func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
					if tool != contextWikiBuildChangesTool {
						t.Fatalf("unexpected tool: %s", tool)
					}
					pageIdx++
					if pageIdx == 1 {
						return contextTestResult(t, map[string]any{
							"success": true,
							"result": map[string]any{
								"version":          "ec.wiki.build-changes.v1",
								"taskId":           task,
								"changeStatus":     "CHANGED",
								"publishOutcome":   "PUBLISHED",
								"publishedVersion": "2",
								"added":            []any{map[string]any{"pageId": "pid_111111111111"}},
								"pagination":       map[string]any{"offset": json.Number("0.0"), "limit": json.Number("1.0"), "hasMore": true},
							},
						}), nil
					}
					if args["offset"] != 1 || args["limit"] != 1 {
						t.Fatalf("expected chained offset=1 limit=1, got %#v", args)
					}
					return contextTestResult(t, map[string]any{
						"success": true,
						"result": map[string]any{
							"version":          "ec.wiki.build-changes.v1",
							"taskId":           task,
							"changeStatus":     "CHANGED",
							"publishOutcome":   "PUBLISHED",
							"publishedVersion": "2",
							"added":            []any{map[string]any{"pageId": "pid_222222222222"}},
							"pagination":       map[string]any{"offset": json.Number("1.0"), "limit": json.Number("1.0"), "hasMore": false},
						},
					}), nil
				}}, nil
			}
		}
		first, err := runContextRefreshTest(t, []string{"wiki", "build-changes", "--context-set", id, "--task-id", task, "--limit", "1", "--offset", "0"}, nil, sessionFn)
		if err != nil {
			t.Fatalf("first page err=%v body=%v", err, first)
		}
		summary := first["data"].(map[string]any)["summary"].(map[string]any)
		wantNext := "dws ec wiki build-changes --context-set " + id + " --task-id " + task + " --limit 1 --offset 1 --format json"
		if summary["nextCommand"] != wantNext {
			t.Fatalf("unexpected nextCommand: got %v want %q", summary["nextCommand"], wantNext)
		}
		pag := first["meta"].(map[string]any)["pagination"].(map[string]any)
		if pag["endpoint_exhausted"] != false || pag["next_token"] != "1" {
			t.Fatalf("unexpected first pagination meta: %#v", pag)
		}
		second, err := runContextRefreshTest(t, []string{"wiki", "build-changes", "--context-set", id, "--task-id", task, "--limit", "1", "--offset", pag["next_token"].(string)}, nil, sessionFn)
		if err != nil {
			t.Fatalf("second page err=%v body=%v", err, second)
		}
		pag2 := second["meta"].(map[string]any)["pagination"].(map[string]any)
		if pag2["endpoint_exhausted"] != true || pag2["next_token"] != nil {
			t.Fatalf("unexpected second pagination meta: %#v", pag2)
		}
		// Non-integer offset with hasMore=true must fail closed with structured pagination_inconsistent.
		_, err = runContextRefreshTest(t, []string{"wiki", "build-changes", "--context-set", id, "--task-id", task, "--limit", "1", "--offset", "0"}, nil, func(runtime *contextRuntime) {
			runtime.sessionFn = func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
					return contextTestResult(t, map[string]any{
						"success": true,
						"traceId": "tr-bc-bad-offset",
						"result": map[string]any{
							"version":      "ec.wiki.build-changes.v1",
							"taskId":       task,
							"changeStatus": "CHANGED",
							"pagination":   map[string]any{"offset": json.Number("0.5"), "limit": json.Number("1.0"), "hasMore": true},
						},
					}), nil
				}}, nil
			}
		})
		var badErr *apperrors.Error
		if !errors.As(err, &badErr) || badErr.Reason != "pagination_inconsistent" || badErr.ServerDiag.TraceID != "tr-bc-bad-offset" {
			t.Fatalf("expected pagination_inconsistent, got %#v", err)
		}
	})

	t.Run("build-changes CHANGED pagination validation, forward offset check, schema, and UNAVAILABLE/LEGACY_UNTRACKED preservation", func(t *testing.T) {
		const id = "eb55a45c-2aa8-4ced-a6c8-adb5e1235846"
		const task = "36da7aa3-006f-432f-9286-047aa9fbc0de"

		// Schema declares pagination object/null and typed offset/limit/hasMore properties.
		for _, compact := range []bool{true, false} {
			args := []string{"--cli-path", contextWikiBuildChangesPath}
			if compact {
				args = append(args, "--compact")
			}
			leaf := executeSchemaQueryWithRoot(t, newECTrialTestRoot(), args...)
			props := leaf["result"].(map[string]any)["data_schema"].(map[string]any)["properties"].(map[string]any)
			pagSchema := props["pagination"].(map[string]any)
			pagProps := pagSchema["properties"].(map[string]any)
			if pagProps["hasMore"].(map[string]any)["type"] != "boolean" ||
				pagProps["offset"].(map[string]any)["type"] != "integer" ||
				pagProps["limit"].(map[string]any)["type"] != "integer" {
				t.Fatalf("compact=%t build-changes pagination schema drifted: %#v", compact, pagSchema)
			}
		}

		runBC := func(extraArgs []string, result map[string]any) (map[string]any, error) {
			argv := append([]string{"wiki", "build-changes", "--context-set", id, "--task-id", task}, extraArgs...)
			return runContextRefreshTest(t, argv, nil, func(runtime *contextRuntime) {
				runtime.sessionFn = func(_ context.Context, _ string, _ []string) (contextSession, error) {
					return contextSession{invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
						return contextTestResult(t, map[string]any{
							"success": true,
							"traceId": "tr-bc-pag",
							"result":  result,
						}), nil
					}}, nil
				}
			})
		}

		// Positive: UNAVAILABLE and LEGACY_UNTRACKED without pagination or with null pagination succeed without claiming endpoint_exhausted.
		for _, status := range []string{"UNAVAILABLE", "LEGACY_UNTRACKED"} {
			for _, tc := range []struct {
				name       string
				setPag     bool
				pagination any
			}{
				{"omitted pagination", false, nil},
				{"null pagination", true, nil},
				{"hasMore false pagination", true, map[string]any{"offset": 0, "limit": 512, "hasMore": false}},
			} {
				t.Run(status+"/"+tc.name, func(t *testing.T) {
					res := map[string]any{
						"version":      contextWikiBuildChangesVersion,
						"taskId":       task,
						"changeStatus": status,
					}
					if tc.setPag {
						res["pagination"] = tc.pagination
					}
					got, err := runBC(nil, res)
					if err != nil || got["outcome"] != "success" {
						t.Fatalf("%s %s failed: err=%v body=%#v", status, tc.name, err, got)
					}
					summary := got["data"].(map[string]any)["summary"].(map[string]any)
					if summary["zeroChangeConfirmed"] != false {
						t.Fatalf("%s must never confirm zero change: %#v", status, summary)
					}
					if meta, _ := got["meta"].(map[string]any); meta != nil && meta["pagination"] != nil {
						t.Fatalf("%s must not emit endpoint_exhausted pagination meta: %#v", status, meta)
					}
				})
			}
		}

		// Positive: ZERO_CHANGE without pagination succeeds with endpoint_exhausted=true.
		zeroGot, zeroErr := runBC(nil, map[string]any{
			"version": contextWikiBuildChangesVersion, "taskId": task, "changeStatus": "ZERO_CHANGE", "publishOutcome": "ZERO_CHANGE_NO_PUBLISH",
		})
		if zeroErr != nil || zeroGot["meta"].(map[string]any)["pagination"].(map[string]any)["endpoint_exhausted"] != true {
			t.Fatalf("ZERO_CHANGE omitted pagination failed: err=%v body=%#v", zeroErr, zeroGot)
		}

		// Positive: CHANGED terminal page with hasMore=false and omitted offset/limit succeeds with endpoint_exhausted=true.
		changedEndGot, changedEndErr := runBC([]string{"--offset", "10", "--limit", "5"}, map[string]any{
			"version": contextWikiBuildChangesVersion, "taskId": task, "changeStatus": "CHANGED",
			"pagination": map[string]any{"hasMore": false},
		})
		if changedEndErr != nil || changedEndGot["meta"].(map[string]any)["pagination"].(map[string]any)["endpoint_exhausted"] != true {
			t.Fatalf("CHANGED terminal hasMore=false failed: err=%v body=%#v", changedEndErr, changedEndGot)
		}

		// Negative: CHANGED missing/invalid pagination, non-bool hasMore, non-advancing/mismatched offset, invalid limit, and invalid pagination on UNAVAILABLE/LEGACY_UNTRACKED/ZERO_CHANGE.
		for _, tc := range []struct {
			name       string
			extraArgs  []string
			status     string
			setPag     bool
			pagination any
		}{
			{"CHANGED missing pagination", nil, "CHANGED", false, nil},
			{"CHANGED null pagination", nil, "CHANGED", true, nil},
			{"CHANGED non-object pagination", nil, "CHANGED", true, "bad"},
			{"CHANGED missing hasMore", nil, "CHANGED", true, map[string]any{"offset": 0, "limit": 10}},
			{"CHANGED null hasMore", nil, "CHANGED", true, map[string]any{"offset": 0, "limit": 10, "hasMore": nil}},
			{"CHANGED string hasMore true", nil, "CHANGED", true, map[string]any{"offset": 0, "limit": 10, "hasMore": "true"}},
			{"CHANGED string hasMore false", nil, "CHANGED", true, map[string]any{"offset": 0, "limit": 10, "hasMore": "false"}},
			{"CHANGED int hasMore", nil, "CHANGED", true, map[string]any{"offset": 0, "limit": 10, "hasMore": 1}},
			{"CHANGED hasMore true mismatched earlier offset", []string{"--offset", "100", "--limit", "50"}, "CHANGED", true, map[string]any{"offset": 0, "limit": 50, "hasMore": true}},
			{"CHANGED hasMore true limit 0", []string{"--offset", "10", "--limit", "5"}, "CHANGED", true, map[string]any{"offset": 10, "limit": 0, "hasMore": true}},
			{"CHANGED hasMore true missing limit", []string{"--offset", "10"}, "CHANGED", true, map[string]any{"offset": 10, "hasMore": true}},
			{"CHANGED hasMore false mismatched offset", []string{"--offset", "10"}, "CHANGED", true, map[string]any{"offset": 0, "limit": 10, "hasMore": false}},
			{"CHANGED hasMore false invalid limit", []string{"--offset", "0"}, "CHANGED", true, map[string]any{"offset": 0, "limit": 0, "hasMore": false}},
			{"UNAVAILABLE hasMore true", nil, "UNAVAILABLE", true, map[string]any{"offset": 0, "limit": 10, "hasMore": true}},
			{"UNAVAILABLE non-bool hasMore", nil, "UNAVAILABLE", true, map[string]any{"offset": 0, "limit": 10, "hasMore": "false"}},
			{"LEGACY_UNTRACKED non-object pagination", nil, "LEGACY_UNTRACKED", true, []any{}},
			{"ZERO_CHANGE hasMore true", nil, "ZERO_CHANGE", true, map[string]any{"offset": 0, "limit": 10, "hasMore": true}},
			{"ZERO_CHANGE non-bool hasMore", nil, "ZERO_CHANGE", true, map[string]any{"hasMore": "false"}},
		} {
			t.Run("negative/"+tc.name, func(t *testing.T) {
				res := map[string]any{
					"version":      contextWikiBuildChangesVersion,
					"taskId":       task,
					"changeStatus": tc.status,
				}
				if tc.setPag {
					res["pagination"] = tc.pagination
				}
				_, err := runBC(tc.extraArgs, res)
				var typed *apperrors.Error
				if !errors.As(err, &typed) || typed.Reason != "pagination_inconsistent" || typed.ServerDiag.TraceID != "tr-bc-pag" {
					t.Fatalf("%s expected pagination_inconsistent with traceId, got %#v", tc.name, err)
				}
			})
		}

		// Horizontal check: wiki revisions non-advancing cursor rejected as pagination_inconsistent.
		_, staleRevErr := runContextRefreshTest(t, []string{"wiki", "revisions", "--context-set", id, "--page-id", "pid_adc954b24ec6", "--after", "rev_5"}, nil, func(runtime *contextRuntime) {
			runtime.sessionFn = func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
					return contextTestResult(t, map[string]any{
						"success": true, "traceId": "tr-rev-stale",
						"result": map[string]any{"pageId": "pid_adc954b24ec6", "complete": false, "nextCursor": "rev_5", "revisions": []any{}},
					}), nil
				}}, nil
			}
		})
		var staleRevTyped *apperrors.Error
		if !errors.As(staleRevErr, &staleRevTyped) || staleRevTyped.Reason != "pagination_inconsistent" {
			t.Fatalf("wiki revisions non-advancing cursor expected pagination_inconsistent, got %#v", staleRevErr)
		}
	})

	t.Run("not-found error recommends ec ls instead of failing command", func(t *testing.T) {
		const id = "29aa2907-03de-4e40-a24b-f0d82b6b78b5"
		_, err := runContextRefreshTest(t, []string{"wiki", "revisions", "--context-set", id, "--page-id", "pid_adc954b24ec6"}, nil, func(runtime *contextRuntime) {
			runtime.sessionFn = func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
					return contextTestResult(t, map[string]any{
						"success":      false,
						"errorCode":    "NOT_FOUND",
						"errorMessage": "Dataset space not found",
					}), nil
				}}, nil
			}
		})
		var typed *apperrors.Error
		if !errors.As(err, &typed) || typed.ServerDiag.ServerErrorCode != "NOT_FOUND" {
			t.Fatalf("expected NOT_FOUND error, got %#v", err)
		}
		if len(typed.Actions) != 1 || typed.Actions[0] != "dws ec ls --format json" {
			t.Fatalf("expected safe diagnostic action dws ec ls, got %#v", typed.Actions)
		}
	})
}
