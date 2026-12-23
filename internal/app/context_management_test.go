package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

type contextManagementCall struct {
	tool string
	args map[string]any
}

type contextManagementFixture struct {
	calls       []contextManagementCall
	respond     func(string, map[string]any) (transport.ToolCallResult, error)
	input       *string
	sessionErr  error
	discoveries int
}

func (f *contextManagementFixture) run(t *testing.T, dry bool, argv ...string) (map[string]any, error) {
	t.Helper()
	definitions, err := os.ReadFile("testdata/context_management_tools.json")
	if err != nil {
		t.Fatal(err)
	}
	var snapshot struct {
		Tools []struct {
			Name        string
			InputSchema map[string]any
		}
	}
	if err := json.Unmarshal(definitions, &snapshot); err != nil {
		t.Fatal(err)
	}
	schemas := map[string]map[string]any{}
	for _, tool := range snapshot.Tools {
		schemas[tool.Name] = tool.InputSchema
	}
	r := &contextRuntime{flags: &GlobalFlags{DryRun: dry}}
	r.sessionFn = func(_ context.Context, mcpID string, scope []string) (contextSession, error) {
		f.discoveries++
		if f.sessionErr != nil {
			return contextSession{}, f.sessionErr
		}
		if mcpID != "10780" || !reflect.DeepEqual(scope, []string{"cs-test"}) {
			t.Fatalf("wrong service or scope: %s %v", mcpID, scope)
		}
		return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
			copy := make(map[string]any, len(args))
			for k, v := range args {
				copy[k] = v
			}
			f.calls = append(f.calls, contextManagementCall{tool, copy})
			schema, exists := schemas[tool]
			if !exists {
				t.Fatalf("tool absent from published input contracts: %s", tool)
			}
			if err := contextPublishedInputValidator(tool)(args, schema); err != nil {
				t.Fatalf("%s does not match published schema: %v: %v", tool, args, err)
			}
			props := schema["properties"].(map[string]any)
			for key := range args {
				if _, ok := props[key]; !ok {
					t.Fatalf("unexpected MCP argument %s for %s", key, tool)
				}
			}
			if f.respond != nil {
				return f.respond(tool, args)
			}
			return contextTestResult(t, map[string]any{"success": true, "result": map[string]any{
				"contextSetId": "cs-test", "generation": json.Number("9007199254740993"),
				"accessVersion": json.Number("9007199254740995"), "items": []any{}, "nextCursor": "", "status": "READY", "deleted": true,
				"contractVersion": 1, "organizationWideEnabled": false, "outcome": "COMMITTED",
				"committedAccessVersion": json.Number("9007199254740995"), "grantIds": []any{},
			}}), nil
		}}, nil
	}
	root := newContextCommandWithRuntime(r)
	root.PersistentFlags().Bool("yes", false, "确认写操作")
	root.SetIn(strings.NewReader("yes\n"))
	if f.input != nil {
		root.SetIn(strings.NewReader(*f.input))
	}
	var buf bytes.Buffer
	root.SetOut(&buf)
	root.SetErr(&buf)
	root.SetArgs(argv)
	cmd, err := corecmd.ExecuteCForTest(root)
	if err != nil {
		return nil, err
	}
	if _, _, err := output.EmitStoredResult(cmd); err != nil {
		return nil, err
	}
	var result map[string]any
	if err := json.Unmarshal(buf.Bytes(), &result); err != nil {
		t.Fatalf("output: %v: %s", err, buf.String())
	}
	return result, nil
}

func TestCrossPlatformCoverageContextManagementSurface(t *testing.T) {
	cases := []struct{ path, canonical, effect string }{
		{"ec stat", "ec.set_get", "read"},
		{"ec space edit", "ec.set_update", "write"},
		{"ec rm", "ec.set_delete", "destructive"},
		{"ec acl get", "ec.set_access_get", "read"},
		{"ec acl set", "ec.set_access_organization", "write"},
		{"ec acl ls", "ec.set_member_list", "read"},
		{"ec acl grant", "ec.set_member_grant", "write"},
		{"ec acl update", "ec.set_member_update", "write"},
		{"ec acl revoke", "ec.set_member_revoke", "write"},
	}
	root := newECTrialTestRoot()
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			cmd, rest, err := root.Find(strings.Fields(tc.path))
			if err != nil || len(rest) != 0 || cmd.RunE == nil {
				t.Fatalf("command missing: %v %v", rest, err)
			}
			tool := schemaContractPayloadForBoundCanonicals(t, root, tc.canonical).Tools[tc.canonical]
			if tool["effect"] != tc.effect || tool["result"] == nil {
				t.Fatalf("contract: %v", tool)
			}
			want := "not_required"
			if tc.effect != "read" {
				want = "user_required"
			}
			if tool["confirmation"] != want {
				t.Fatalf("confirmation: %v", tool)
			}
		})
	}
}

func TestCrossPlatformCoverageContextSCOnlyManagementHidden(t *testing.T) {
	root := newECTrialTestRoot()
	registry, err := cli.BuildEffectiveCommandRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"ec refresh", "ec archive", "ec mcp", "ec mcp set", "ec task watch", "ec task watch update"} {
		cmd := exactCommandForTest(root, path)
		if cmd == nil || !cmd.Hidden {
			t.Fatalf("expected hidden SC entry %s", path)
		}
		if _, exists := registry.ByCLIPath[path]; exists {
			t.Errorf("hidden entry still in Agent Schema: %s", path)
		}
	}
}

func TestCrossPlatformCoverageContextSCOnlyManagementRejectsDataset(t *testing.T) {
	for _, args := range [][]string{
		{"refresh", "--mode", "full", "--expected-generation", "7"},
		{"refresh", "--mode", "incremental"},
		{"archive", "--archived=false", "--expected-generation", "7"},
		{"mcp", "set", "--target", "space", "--enabled=true"},
		{"task", "watch", "update", "--enabled=false", "--interval-minutes", "60"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			f := &contextManagementFixture{}
			_, err := f.run(t, false, append(args, "--context-set", learningDatasetID)...)
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.Reason != "context_dataset_operation_unavailable" || len(f.calls) != 0 {
				t.Fatalf("expected local rejection before any MCP call, calls=%v err=%v", f.calls, err)
			}
		})
	}
}

func TestCrossPlatformCoverageContextManagementDispatch(t *testing.T) {
	cases := []struct {
		args          []string
		tool, outcome string
	}{
		{[]string{"stat", "--view", "metadata"}, "context_set_metadata_get", "success"},
		{[]string{"space", "edit", "--description", ""}, "context_set_profile_update", "success"},
		{[]string{"refresh", "--mode", "incremental"}, "context_set_refresh_incremental", "pending"},
		{[]string{"refresh", "--mode", "full"}, "context_set_refresh_full", "pending"},
		{[]string{"archive", "--archived=false"}, "context_set_archive_update", "pending"},
		{[]string{"rm"}, "context_set_delete", "success"},
		{[]string{"mcp", "set", "--target", "space", "--enabled=false"}, "context_set_mcp_update", "success"},
		{[]string{"acl", "get"}, contextACLGetTool, "success"},
		{[]string{"acl", "set", "--enabled=false"}, contextACLOrgTool, "success"},
		{[]string{"acl", "ls"}, contextACLListTool, "success"},
		{[]string{"acl", "grant", "--bindings", `[{"principal":{"type":"USER","id":"123"},"spaceRole":"SPACE_MEMBER","contentVisibility":"SOURCE_ACL"}]`}, contextACLGrantTool, "success"},
		{[]string{"acl", "update", "--grant-id", "grant-1", "--space-role", "SPACE_ADMIN", "--content-visibility", "SPACE_ALL"}, contextACLUpdateTool, "success"},
		{[]string{"acl", "revoke", "--grant-id", "grant-1"}, contextACLRevokeTool, "success"},
	}
	for _, tc := range cases {
		t.Run(tc.tool, func(t *testing.T) {
			f := &contextManagementFixture{}
			result, err := f.run(t, false, append(tc.args, "--context-set", "cs-test")...)
			if err != nil {
				t.Fatal(err)
			}
			last := f.calls[len(f.calls)-1]
			if last.tool != tc.tool || last.args["contextSetId"] != "cs-test" || result["outcome"] != tc.outcome {
				t.Fatalf("%+v %v", last, result)
			}
		})
	}
}

func TestCrossPlatformCoverageContextManagementRejectsInvalidInputsBeforeDiscovery(t *testing.T) {
	cases := [][]string{
		{"stat"}, {"stat", "--context-set", "a,b"},
		{"stat", "--view", "BOGUS", "--context-set", "cs-test"},
		{"space", "edit", "--context-set", "cs-test"},
		{"space", "edit", "--name", " ", "--context-set", "cs-test"},
		{"space", "edit", "--name", strings.Repeat("中", 129), "--context-set", "cs-test"},
		{"refresh", "--context-set", "cs-test"},
		{"refresh", "--mode", "wrong", "--context-set", "cs-test"},
		{"archive", "--context-set", "cs-test"},
		{"mcp", "set", "--target", "user", "--enabled=true", "--context-set", "cs-test"},
		{"mcp", "set", "--target", "space", "--context-set", "cs-test"},
		{"acl", "set", "--context-set", "cs-test"},
		{"acl", "set", "--enabled=false", "--context-set", "cs-test", "--expected-access-version", "0"},
		{"acl", "ls", "--page-size", "101", "--context-set", "cs-test"},
		{"acl", "update", "--grant-id", "grant-1", "--context-set", "cs-test"},
		{"acl", "update", "--grant-id", "grant-1", "--space-role", "OWNER", "--context-set", "cs-test"},
		{"acl", "revoke", "--grant-id", "bad/id", "--context-set", "cs-test"},
		{"rm", "--idempotency-key", "bad key", "--context-set", "cs-test"},
	}
	for i, argv := range cases {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			f := &contextManagementFixture{}
			_, err := f.run(t, true, argv...)
			var typed *apperrors.Error
			if err == nil || !errors.As(err, &typed) || len(f.calls) != 0 {
				t.Fatalf("err=%v calls=%v", err, f.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageContextManagementPreservesPatchAndFalse(t *testing.T) {
	f := &contextManagementFixture{}
	if _, err := f.run(t, false, "space", "edit", "--context-set", "cs-test", "--description", "", "--color", "blue"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.calls[0].args, map[string]any{"contextSetId": "cs-test", "description": "", "color": "blue"}) {
		t.Fatalf("patch: %v", f.calls)
	}
	g := &contextManagementFixture{}
	if _, err := g.run(t, false, "archive", "--context-set", "cs-test", "--archived=false"); err != nil {
		t.Fatal(err)
	}
	args := g.calls[len(g.calls)-1].args
	if args["archived"] != false || fmt.Sprint(args["expectedGeneration"]) != "9007199254740993" {
		t.Fatalf("false/version lost: %v", args)
	}
}

func TestCrossPlatformCoverageContextManagementAccessVersionAndExplicitKey(t *testing.T) {
	f := &contextManagementFixture{}
	if _, err := f.run(t, false, "acl", "set", "--context-set", "cs-test", "--enabled=false", "--idempotency-key", "stable-key"); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 2 || f.calls[0].tool != contextACLGetTool {
		t.Fatalf("preflight: %v", f.calls)
	}
	args := f.calls[1].args
	if args["enabled"] != false || fmt.Sprint(args["expectedAccessVersion"]) != "9007199254740995" || args["idempotencyKey"] != "stable-key" {
		t.Fatalf("args: %v", args)
	}
}

func TestCrossPlatformCoverageContextManagementDryRunDoesNotDiscover(t *testing.T) {
	f := &contextManagementFixture{}
	result, err := f.run(t, true, "archive", "--context-set", "cs-test", "--archived=false")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 0 || result["data"].(map[string]any)["executed"] != false {
		t.Fatalf("dry-run: %v %v", f.calls, result)
	}
}

func TestCrossPlatformCoverageContextManagementMemberJSONValidation(t *testing.T) {
	cases := []string{`[]`, `null`, `{}`, `[{"principal":{"type":"GROUP","id":"123"},"spaceRole":"SPACE_MEMBER","contentVisibility":"SOURCE_ACL"}]`,
		`[{"principal":{"type":"USER","id":"123"},"spaceRole":"admin","contentVisibility":"SPACE_ALL"}]`,
		`[{"principal":{"type":"USER","id":"123"},"spaceRole":"SPACE_MEMBER","contentVisibility":"SOURCE_ACL","uid":"456"}]`,
		`[{"principal":{"type":"USER","id":"123"},"spaceRole":"SPACE_MEMBER","contentVisibility":"SOURCE_ACL","expiresAt":"2027-01-01"}]`,
		`[{"principal":{"type":"USER","id":"123","id":"456"},"spaceRole":"SPACE_MEMBER","contentVisibility":"SOURCE_ACL"}]`,
	}
	for i, value := range cases {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			f := &contextManagementFixture{}
			_, err := f.run(t, false, "acl", "grant", "--context-set", "cs-test", "--bindings", value)
			if err == nil || len(f.calls) != 0 {
				t.Fatalf("JSON accepted: %s: %v %v", value, err, f.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageContextManagementMemberPaginationKeepsEmptyPage(t *testing.T) {
	f := &contextManagementFixture{respond: func(tool string, args map[string]any) (transport.ToolCallResult, error) {
		if tool != contextACLListTool || args["cursor"] != "previous" || args["pageSize"] != 7 {
			t.Fatalf("page request: %s %v", tool, args)
		}
		return contextTestResult(t, map[string]any{"contractVersion": 1, "accessVersion": 1, "items": []any{}, "hasMore": true, "nextCursor": "next"}), nil
	}}
	result, err := f.run(t, false, "acl", "ls", "--context-set", "cs-test", "--cursor", "previous", "--page-size", "7")
	if err != nil {
		t.Fatal(err)
	}
	page := result["meta"].(map[string]any)["pagination"].(map[string]any)
	if page["endpoint_exhausted"] != false || page["next_token"] != "next" {
		t.Fatalf("pagination: %v", result)
	}
}

func TestCrossPlatformCoverageContextManagementPatchRejectsChangedVersion(t *testing.T) {
	f := &contextManagementFixture{respond: func(tool string, args map[string]any) (transport.ToolCallResult, error) {
		if tool != contextACLListTool {
			t.Fatalf("stale update attempted %s", tool)
		}
		if args["cursor"] == nil {
			return contextTestResult(t, map[string]any{"contractVersion": 1, "accessVersion": 3, "items": []any{}, "nextCursor": "page-2"}), nil
		}
		return contextTestResult(t, map[string]any{
			"contractVersion": 1, "accessVersion": 4,
			"items": []any{map[string]any{"grantId": "grant-1", "spaceRole": "SPACE_MEMBER", "contentVisibility": "SOURCE_ACL"}},
		}), nil
	}}
	_, err := f.run(t, false, "acl", "update", "--context-set", "cs-test", "--grant-id", "grant-1", "--space-role", "SPACE_ADMIN")
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != "context_acl_version_changed" || len(f.calls) != 2 {
		t.Fatalf("expected version conflict before write, got %v (%v)", err, f.calls)
	}
}

func TestCrossPlatformCoverageContextManagementConflictDoesNotRewriteVersion(t *testing.T) {
	f := &contextManagementFixture{respond: func(tool string, _ map[string]any) (transport.ToolCallResult, error) {
		if tool == "context_set_metadata_get" {
			return contextTestResult(t, map[string]any{"contextSetId": "cs-test", "generation": 0}), nil
		}
		return contextTestResult(t, map[string]any{"success": false, "errorCode": "VERSION_CONFLICT", "errorMsg": "changed"}), nil
	}}
	_, err := f.run(t, false, "archive", "--context-set", "cs-test", "--archived=true")
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.ServerDiag.ServerErrorCode != "VERSION_CONFLICT" || len(f.calls) != 2 || fmt.Sprint(f.calls[1].args["expectedGeneration"]) != "0" {
		t.Fatalf("conflict: %v %v", err, f.calls)
	}
}

func TestCrossPlatformCoverageContextManagementMemberInputSources(t *testing.T) {
	raw := `[{"principal":{"type":"USER","id":"123"},"spaceRole":"SPACE_MEMBER","contentVisibility":"SOURCE_ACL"}]`
	path := filepath.Join(t.TempDir(), "members.json")
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"@" + path, "-"} {
		f := &contextManagementFixture{input: &raw}
		if _, err := f.run(t, true, "acl", "grant", "--context-set", "cs-test", "--bindings", value, "--yes"); err != nil {
			t.Fatal(err)
		}
		if f.discoveries != 0 {
			t.Fatal("dry run discovered service")
		}
	}
}

func TestCrossPlatformCoverageContextACLGrantIdentityGuidance(t *testing.T) {
	for code, hint := range map[string]string{"INVALID_PARAMETER": "钉钉原生 UID", "CREATOR_BINDING_PROTECTED": "创建者授权受保护"} {
		t.Run(code, func(t *testing.T) {
			f := &contextManagementFixture{respond: func(tool string, args map[string]any) (transport.ToolCallResult, error) {
				if tool != contextACLGrantTool {
					t.Fatalf("unexpected tool %s", tool)
				}
				return contextTestResult(t, map[string]any{"success": false, "errorCode": code, "errorMsg": "grant rejected", "traceId": "grant-trace"}), nil
			}}
			_, err := f.run(t, false, "acl", "grant", "--context-set", "cs-test", "--bindings", contextACLGrantExample, "--expected-access-version", "1", "--yes")
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.ServerDiag.ServerErrorCode != code || !strings.Contains(typed.Hint, hint) || len(f.calls) != 1 || !reflect.DeepEqual(typed.Actions, []string{"dws ec acl ls --context-set cs-test --format json"}) {
				t.Fatalf("grant calls=%d, err=%+v", len(f.calls), typed)
			}
		})
	}
}
