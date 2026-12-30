package helpers

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contractfinal"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/spf13/cobra"
)

type aitableTestCall struct {
	server string
	tool   string
	args   map[string]any
}

type aitableTestCaller struct {
	responses []string
	errors    []error
	calls     []aitableTestCall
	dryRun    bool
}

func (c *aitableTestCaller) CallTool(_ context.Context, server, tool string, args map[string]any) (*edition.ToolResult, error) {
	c.calls = append(c.calls, aitableTestCall{server: server, tool: tool, args: args})
	index := len(c.calls) - 1
	if index < len(c.errors) && c.errors[index] != nil {
		return nil, c.errors[index]
	}
	response := `{"success":true}`
	switch tool {
	case "create_base", "update_base", "copy_base", "update_table":
		response = `{"status":"success","data":{"baseId":"b","tableId":"t"}}`
	case "list_comments":
		response = `{"success":true,"data":{"comments":[],"hasMore":false,"nextToken":null}}`
	case "create_comment", "reply_comment", "update_comment", "delete_comment":
		response = `{"success":true,"data":{"topicId":"topic-1","commentKey":"comment-1"}}`
	case "query_record_ids":
		response = `{"success":true,"data":{"recordIds":[],"nextCursor":null}}`
	case "get_share_form_config":
		response = `{"success":true,"data":{"baseId":"b","tableId":"t","viewId":"v","enabled":true,"status":1,"shareFormUuid":"share-1","formCover":"https://example.test/cover.png"}}`
	case "update_share_form":
		response = `{"success":true,"data":{"baseId":"b","tableId":"t","viewId":"v","enabled":true,"status":1,"shareFormUuid":"share-1","formCover":"https://example.test/cover.png","cpSynced":true}}`
	}
	if index < len(c.responses) {
		response = c.responses[index]
	}
	return textToolResult(response), nil
}
func (c *aitableTestCaller) CallReadTool(ctx context.Context, server, tool string, args map[string]any) (*edition.ToolResult, error) {
	return c.CallTool(ctx, server, tool, args)
}
func (*aitableTestCaller) Format() string { return "json" }
func (c *aitableTestCaller) DryRun() bool { return c.dryRun }
func (*aitableTestCaller) Fields() string { return "" }
func (*aitableTestCaller) JQ() string     { return "" }

func installAitableDeps(t *testing.T, caller *aitableTestCaller) *bytes.Buffer {
	t.Helper()
	oldDeps, oldArgs := deps, os.Args
	t.Cleanup(func() { deps, os.Args = oldDeps, oldArgs })
	InitDeps(caller)
	out := &bytes.Buffer{}
	deps.Out.w, deps.Out.errW = out, out
	os.Args = []string{"dws", "aitable"}
	return out
}

func TestCrossPlatformCoverageAitableFlagAndJSONNormalizers(t *testing.T) {
	cmd := &cobra.Command{Use: "test"}
	cmd.Flags().String("enabled", "", "")
	cmd.Flags().String("records", "", "")
	cmd.Flags().String("records-file", "", "")
	cmd.Flags().String("fields", "", "")
	if err := cmd.Flags().Set("enabled", "true"); err != nil {
		t.Fatal(err)
	}
	if got, err := parseBoolFlag(cmd, "enabled"); err != nil || !got {
		t.Fatalf("parseBoolFlag true = %v, %v", got, err)
	}
	_ = cmd.Flags().Set("enabled", "invalid")
	if _, err := parseBoolFlag(cmd, "enabled"); err == nil {
		t.Fatal("invalid boolean should fail")
	}
	_ = cmd.Flags().Set("enabled", "1")
	if got, err := parseBoolFlag(cmd, "enabled"); err != nil || !got {
		t.Fatalf("legacy numeric boolean alias = %v, %v", got, err)
	}

	if _, err := resolveRecordsFlag(cmd); err == nil {
		t.Fatal("missing records should fail")
	}
	_ = cmd.Flags().Set("fields", `[{"cells":{}}]`)
	if got, err := resolveRecordsFlag(cmd); err != nil || got == "" {
		t.Fatalf("fields alias = %q, %v", got, err)
	}
	_ = cmd.Flags().Set("records", `[{"cells":{"x":1}}]`)
	if got, _ := resolveRecordsFlag(cmd); !strings.Contains(got, "x") {
		t.Fatalf("records value = %q", got)
	}
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty.json")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Flags().Set("records-file", empty)
	if _, err := resolveRecordsFlag(cmd); err == nil {
		t.Fatal("empty records file should fail")
	}
	_ = cmd.Flags().Set("records-file", filepath.Join(dir, "missing"))
	if _, err := resolveRecordsFlag(cmd); err == nil {
		t.Fatal("missing records file should fail")
	}
	valid := filepath.Join(dir, "records.json")
	if err := os.WriteFile(valid, []byte("  [] \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Flags().Set("records-file", valid)
	if got, err := resolveRecordsFlag(cmd); err != nil || got != "[]" {
		t.Fatalf("records file = %q, %v", got, err)
	}

	filterCases := []any{
		nil,
		[]any{},
		map[string]any{},
		map[string]any{"operator": 1},
		map[string]any{"operator": "eq"},
		map[string]any{"operator": "and"},
		map[string]any{"operator": "and", "operands": "bad"},
		map[string]any{"operator": "and", "operands": []any{"skip", map[string]any{}, map[string]any{"operator": 1}}},
		map[string]any{"operator": "and", "operands": []any{map[string]any{"operator": "date_between"}}},
		map[string]any{"operator": "and", "operands": []any{map[string]any{"operator": "equals"}}},
		map[string]any{"operator": "and", "operands": []any{map[string]any{"operator": "eq"}}},
	}
	for index, value := range filterCases {
		err := validateFiltersStructure(value, "unused")
		if index == 0 || index == len(filterCases)-1 {
			if err != nil {
				t.Errorf("valid filter case %d: %v", index, err)
			}
		} else if err == nil {
			t.Errorf("invalid filter case %d should fail", index)
		}
	}
	viewDateScheme := map[string]any{"operator": "and", "operands": []any{
		map[string]any{"operator": "date_eq", "operands": []any{"fldDate", map[string]any{"type": "relative", "period": "month", "offset": 0}}},
	}}
	if err := validateFiltersStructure(viewDateScheme, "unused"); err == nil || !strings.Contains(err.Error(), "relative/exact objects belong to view update filter") {
		t.Fatalf("record query accepted View date Scheme: %v", err)
	}
	recordDate := map[string]any{"operator": "and", "operands": []any{
		map[string]any{"operator": "date_eq", "operands": []any{"fldDate", "2026-08-20"}},
	}}
	if err := validateFiltersStructure(recordDate, "unused"); err != nil {
		t.Fatalf("record query rejected date string protocol: %v", err)
	}
	nestedUnknown := map[string]any{"operator": "and", "operands": []any{
		map[string]any{"operator": "or", "operands": []any{map[string]any{"operator": "bogus", "operands": []any{"fldDate", "x"}}}},
	}}
	if err := validateFiltersStructure(nestedUnknown, "unused"); err == nil || !strings.Contains(err.Error(), "unsupported filter operator") {
		t.Fatalf("nested unsupported operator should fail: %v", err)
	}
	for name, nestedOperands := range map[string]any{
		"missing": nil,
		"scalar":  "bad",
		"empty":   []any{},
	} {
		nestedLogical := map[string]any{"operator": "and", "operands": []any{
			map[string]any{"operator": "or"},
		}}
		child := nestedLogical["operands"].([]any)[0].(map[string]any)
		if name != "missing" {
			child["operands"] = nestedOperands
		}
		if err := validateFiltersStructure(nestedLogical, "unused"); err == nil || !strings.Contains(err.Error(), "logical operator or requires") {
			t.Errorf("nested logical %s operands should fail: %v", name, err)
		}
	}
	fractionalDate := map[string]any{"operator": "and", "operands": []any{
		map[string]any{"operator": "date_eq", "operands": []any{"fldDate", 1786896000000.5}},
	}}
	if err := validateFiltersStructure(fractionalDate, "unused"); err == nil || !strings.Contains(err.Error(), "JSON number") {
		t.Fatalf("fractional Unix milliseconds should fail: %v", err)
	}

	input := map[string]any{"operator": "and", "operands": []any{
		"plain",
		map[string]any{"fieldId": "f1", "operator": "eq", "value": "v"},
		map[string]any{"fieldId": "f2", "operator": "exist"},
		map[string]any{"operator": "or", "operands": []any{map[string]any{"fieldId": "f3", "operator": "eq", "value": 3}}},
		map[string]any{"operator": "eq"},
	}}
	normalized := normalizeFilters(input).(map[string]any)
	if len(normalized["operands"].([]any)) != 5 {
		t.Fatalf("normalized filters = %#v", normalized)
	}
	for _, value := range []any{nil, "plain", map[string]any{}, map[string]any{"operands": "bad"}} {
		_ = normalizeFilters(value)
	}
	if got := normalizeViewConfigFilter(input); reflect.TypeOf(got).Kind() != reflect.Slice {
		t.Fatalf("view filter object = %#v", got)
	}
	_ = normalizeViewConfigFilter([]any{input})
	_ = normalizeViewConfigFilter("plain")
	for _, value := range []any{[]any{1}, map[string]any{"x": 1}, "plain"} {
		_ = ensureArray(value)
	}
}

func TestCrossPlatformCoverageAitableViewConfigAndHelpers(t *testing.T) {
	config := map[string]any{
		"filter": map[string]any{"operator": "eq", "operands": []any{"f", "v"}},
		"sort":   map[string]any{"fieldId": "f"}, "group": []any{},
		"flags": true, "unknown": true,
	}
	if err := normalizeViewConfigBlock(config); err != nil {
		t.Fatalf("normalize view config: %v", err)
	}
	for _, key := range []string{"filter", "sort", "group"} {
		if reflect.TypeOf(config[key]).Kind() != reflect.Slice {
			t.Errorf("config %s = %#v", key, config[key])
		}
	}
	if err := normalizeViewConfigBlock(map[string]any{
		"filter": []any{map[string]any{"operator": "and", "operands": []any{}}},
	}); err == nil || !strings.Contains(err.Error(), "requires at least one condition") {
		t.Fatalf("empty logical view filter wrapper was accepted: %v", err)
	}
	if err := normalizeViewConfigBlock(map[string]any{
		"filter": []any{map[string]any{"operator": "neq", "operands": []any{"f", "v"}}},
	}); err == nil || !strings.Contains(err.Error(), `did you mean "ne"`) {
		t.Fatalf("neq view filter hint = %v", err)
	}
	for _, tc := range []struct {
		name   string
		filter any
	}{
		{name: "not an array", filter: "invalid"},
		{name: "non-object item", filter: []any{"invalid"}},
		{name: "operands not array", filter: []any{map[string]any{"operator": "eq", "operands": "invalid"}}},
		{name: "wrong operand count", filter: []any{map[string]any{"operator": "eq", "operands": []any{"f"}}}},
		{name: "blank field id", filter: []any{map[string]any{"operator": "eq", "operands": []any{" ", "v"}}}},
	} {
		t.Run("view filter "+tc.name, func(t *testing.T) {
			if err := validateViewConfigFilter(tc.filter); err == nil {
				t.Fatalf("validateViewConfigFilter(%#v) returned nil", tc.filter)
			}
		})
	}
	if err := validateViewConfigFilter([]any{map[string]any{"operator": "exist", "operands": []any{"f"}}}); err != nil {
		t.Fatalf("exist view filter: %v", err)
	}
	for _, bad := range []map[string]any{{"filter": 1}, {"sort": 1}, {"group": 1}} {
		if err := normalizeViewConfigBlock(bad); err == nil {
			t.Errorf("invalid view config %#v should fail", bad)
		}
	}

	for op, want := range map[string]string{"eq": "", "equals": "eq", "unknown": "eq"} {
		if got := suggestOperator(op); got != want {
			t.Errorf("suggestOperator(%q) = %q, want %q", op, got, want)
		}
	}
	for _, tc := range []struct {
		err  error
		want bool
	}{{nil, false}, {errors.New("timeout"), true}, {errors.New("SYSTEM_ERROR"), true}, {errors.New(`{"retryable":true}`), true}, {errors.New("bad request"), false}} {
		if got := isAitableRetryableError(tc.err); got != tc.want {
			t.Errorf("isAitableRetryableError(%v) = %v", tc.err, got)
		}
	}

	if requireViewType("Grid", "sort", []string{"Grid"}) != nil || requireViewType("Gallery", "sort", []string{"Grid"}) == nil {
		t.Fatal("view type requirement mismatch")
	}
	for viewType, want := range map[string]string{"Kanban": "kanbanCard", "Gallery": "galleryCard"} {
		got, err := dispatchCardKey(viewType)
		if err != nil || got != want {
			t.Errorf("dispatchCardKey(%q) = %q, %v", viewType, got, err)
		}
	}
	if _, err := dispatchCardKey("Grid"); err == nil {
		t.Fatal("Grid card should fail")
	}
	view := map[string]any{"custom": map[string]any{"width": 10}, "scalar": 1}
	if walkViewPath(view, "custom.width") != 10 || walkViewPath(view, "") != nil || walkViewPath(view, "scalar.child") != nil {
		t.Fatal("walkViewPath mismatch")
	}
	forms := map[string]any{"data": []any{map[string]any{"viewId": "target"}}}
	if found, ok := findFormViewByID(forms, "target"); !ok || found["viewId"] != "target" {
		t.Fatalf("find form = %#v, %v", found, ok)
	}
	if _, ok := findFormViewByID([]any{"plain"}, "missing"); ok {
		t.Fatal("missing form should not be found")
	}

	cmd := &cobra.Command{Use: "flags"}
	cmd.Flags().String("name", "", "")
	cmd.Flags().String("title", "", "")
	cmd.Flags().String("text", "", "")
	cmd.Flags().Bool("enabled", false, "")
	out := map[string]any{}
	collectStringFlag(cmd, "text", "text", out)
	collectBoolFlag(cmd, "enabled", "enabled", out)
	_ = cmd.Flags().Set("text", "value")
	_ = cmd.Flags().Set("enabled", "false")
	collectStringFlag(cmd, "text", "text", out)
	collectBoolFlag(cmd, "enabled", "enabled", out)
	if out["text"] != "value" || out["enabled"] != false {
		t.Fatalf("collected flags = %#v", out)
	}
	if resolveFormUpdateTitle(cmd) != "" {
		t.Fatal("empty form title should stay empty")
	}
	_ = cmd.Flags().Set("name", "name")
	if resolveFormUpdateTitle(cmd) != "name" {
		t.Fatal("form name fallback failed")
	}
	_ = cmd.Flags().Set("title", "title")
	if resolveFormUpdateTitle(cmd) != "title" {
		t.Fatal("form title priority failed")
	}

	if _, err := mergeUpdateBlock(`[]`, nil); err == nil {
		t.Fatal("non-object update JSON should fail")
	}
	merged, err := mergeUpdateBlock(`{"x":1,"same":"json"}`, map[string]any{"same": "typed", "y": 2})
	if err != nil || merged["same"] != "typed" || merged["y"] != 2 {
		t.Fatalf("merged update = %#v, %v", merged, err)
	}
	if merged, err := mergeUpdateBlock("", map[string]any{"x": 1}); err != nil || merged["x"] != 1 {
		t.Fatalf("typed-only update = %#v, %v", merged, err)
	}

	for _, raw := range []string{`[1]`, `{"fields":[1]}`, `{}`, `{`} {
		fields, err := parseFieldsJSON(raw)
		if (raw == `[1]` || strings.Contains(raw, "fields")) && (err != nil || len(fields) != 1) {
			t.Errorf("parseFieldsJSON(%q) = %#v, %v", raw, fields, err)
		}
		if (raw == `{}` || raw == `{`) && err == nil {
			t.Errorf("parseFieldsJSON(%q) should fail", raw)
		}
	}
}

func TestCrossPlatformCoverageAitableViewConfigUsesFieldAndEntityValidation(t *testing.T) {
	t.Run("config without filter needs no field lookup", func(t *testing.T) {
		caller := &aitableTestCaller{}
		installAitableDeps(t, caller)
		config := map[string]any{"sort": []any{}}
		if err := normalizeAndValidateViewConfig(context.Background(), "base", "table", config); err != nil {
			t.Fatal(err)
		}
		if len(caller.calls) != 0 {
			t.Fatalf("unexpected calls = %#v", caller.calls)
		}
	})

	t.Run("empty filter needs no field lookup", func(t *testing.T) {
		caller := &aitableTestCaller{}
		installAitableDeps(t, caller)
		config := map[string]any{"filter": []any{}}
		if err := normalizeAndValidateViewConfig(context.Background(), "base", "table", config); err != nil {
			t.Fatal(err)
		}
		if len(caller.calls) != 0 {
			t.Fatalf("unexpected calls = %#v", caller.calls)
		}
	})

	t.Run("unknown field is rejected", func(t *testing.T) {
		caller := &aitableTestCaller{responses: []string{`{"data":{"fields":[{"fieldId":"fldText","type":"text"}]}}`}}
		installAitableDeps(t, caller)
		config := map[string]any{"filter": []any{map[string]any{
			"operator": "eq", "operands": []any{"fldMissing", "value"},
		}}}
		err := normalizeAndValidateViewConfig(context.Background(), "base", "table", config)
		if err == nil || !strings.Contains(err.Error(), "unknown fieldId") || len(caller.calls) != 1 {
			t.Fatalf("error=%v calls=%#v", err, caller.calls)
		}
	})

	t.Run("entity name is resolved before write", func(t *testing.T) {
		caller := &aitableTestCaller{responses: []string{
			`{"data":{"fields":[{"fieldId":"fldDept","type":"department"}]}}`,
			`{"data":{"candidates":[{"name":"客户成功部","department":{"departmentId":"dept-1"}}],"hasMore":false}}`,
		}}
		installAitableDeps(t, caller)
		config := map[string]any{"filter": []any{map[string]any{
			"operator": "eq", "operands": []any{"fldDept", map[string]any{"entityName": "客户成功部"}},
		}}}
		if err := normalizeAndValidateViewConfig(context.Background(), "base", "table", config); err != nil {
			t.Fatal(err)
		}
		filter := config["filter"].([]any)
		value := filter[0].(map[string]any)["operands"].([]any)[1]
		if !reflect.DeepEqual(value, map[string]any{"departmentId": "dept-1"}) || len(caller.calls) != 2 {
			t.Fatalf("value=%#v calls=%#v", value, caller.calls)
		}
	})

	t.Run("entity lookup errors are returned", func(t *testing.T) {
		caller := &aitableTestCaller{
			responses: []string{`{"data":{"fields":[{"fieldId":"fldDept","type":"department"}]}}`},
			errors:    []error{nil, context.Canceled},
		}
		installAitableDeps(t, caller)
		config := map[string]any{"filter": []any{map[string]any{
			"operator": "eq", "operands": []any{"fldDept", map[string]any{"entityName": "客户成功部"}},
		}}}
		err := normalizeAndValidateViewConfig(context.Background(), "base", "table", config)
		if !errors.Is(err, context.Canceled) || len(caller.calls) != 2 {
			t.Fatalf("error=%v calls=%#v", err, caller.calls)
		}
	})
}

func TestCrossPlatformCoverageAitableViewConfigFilterShorthandLeaves(t *testing.T) {
	tests := []struct {
		name  string
		input any
		want  []any
	}{
		{
			name:  "array leaf with value",
			input: []any{map[string]any{"fieldId": "fldText", "operator": "eq", "value": "done"}},
			want:  []any{map[string]any{"operator": "eq", "operands": []any{"fldText", "done"}}},
		},
		{
			name:  "single object leaf with value",
			input: map[string]any{"fieldId": "fldCount", "operator": "gt", "value": float64(3)},
			want:  []any{map[string]any{"operator": "gt", "operands": []any{"fldCount", float64(3)}}},
		},
		{
			name:  "exist leaf without value",
			input: []any{map[string]any{"fieldId": "fldOwner", "operator": "exist"}},
			want:  []any{map[string]any{"operator": "exist", "operands": []any{"fldOwner"}}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := normalizeViewConfigFilter(tc.input)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("normalizeViewConfigFilter() = %#v, want %#v", got, tc.want)
			}
			if err := validateViewConfigFilter(got); err != nil {
				t.Fatalf("validate normalized filter: %v", err)
			}
		})
	}

	invalid := normalizeViewConfigFilter([]any{map[string]any{"fieldId": "fldText", "operator": "equals", "value": "done"}})
	if err := validateViewConfigFilter(invalid); err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("invalid shorthand operator must still fail strict validation: %v", err)
	}
}

func TestCrossPlatformCoverageAitableToolResponseAndPaginationHelpers(t *testing.T) {
	caller := &aitableTestCaller{responses: []string{`{"data":{"views":[{"viewId":"v","viewType":"Grid"}]}}`}}
	installAitableDeps(t, caller)
	view, viewType, err := getViewRaw(context.Background(), "b", "t", "v")
	if err != nil || viewType != "Grid" || view["viewId"] != "v" {
		t.Fatalf("getViewRaw success = %#v, %q, %v", view, viewType, err)
	}

	for _, response := range []string{"{", `{"data":{"views":[]}}`, `{"data":{"views":["bad"]}}`} {
		caller = &aitableTestCaller{responses: []string{response}}
		installAitableDeps(t, caller)
		if _, _, err := getViewRaw(context.Background(), "b", "t", "v"); err == nil {
			t.Errorf("getViewRaw(%q) should fail", response)
		}
	}
	caller = &aitableTestCaller{errors: []error{errors.New("offline")}}
	installAitableDeps(t, caller)
	if _, _, err := getViewRaw(context.Background(), "b", "t", "v"); err == nil {
		t.Fatal("getViewRaw transport error should fail")
	}

	caller = &aitableTestCaller{}
	out := installAitableDeps(t, caller)
	if err := printViewSubBlock(nil); err != nil || !strings.Contains(out.String(), "status") {
		t.Fatalf("print view sub-block = %q, %v", out.String(), err)
	}
	if err := callUpdateViewWithBlock(context.Background(), "b", "t", "v", "kanbanCard", map[string]any{"x": 1}, map[string]any{"extra": true}); err != nil {
		t.Fatalf("update view block: %v", err)
	}
	if err := callUpdateViewWithBlock(context.Background(), "b", "t", "v", "", nil, map[string]any{"newViewName": "name"}); err != nil {
		t.Fatalf("update view top-level: %v", err)
	}

	caller = &aitableTestCaller{responses: []string{`{"data":{"records":[{"id":1}],"totalCount":17}}`}}
	out = installAitableDeps(t, caller)
	if err := recordQueryFetchAll(context.Background(), map[string]any{}, 1); err != nil || !strings.Contains(out.String(), `"totalCount": 17`) || !strings.Contains(out.String(), `"fetchedCount": 1`) {
		t.Fatalf("paginated records = %q, %v", out.String(), err)
	}
	caller = &aitableTestCaller{responses: []string{"not-json"}}
	out = installAitableDeps(t, caller)
	if err := recordQueryFetchAll(context.Background(), map[string]any{}, 1); err == nil || out.Len() != 0 {
		t.Fatalf("invalid first page must fail without success output = %q, %v", out.String(), err)
	}
	caller = &aitableTestCaller{responses: []string{`{"records":[{"id":1}]}`}}
	installAitableDeps(t, caller)
	if err := recordQueryFetchAll(context.Background(), map[string]any{}, 0); err != nil {
		t.Fatalf("flat records pagination: %v", err)
	}
	caller = &aitableTestCaller{errors: []error{errors.New("offline")}}
	installAitableDeps(t, caller)
	if err := recordQueryFetchAll(context.Background(), map[string]any{}, 1); err == nil {
		t.Fatal("first-page pagination error should fail")
	}

	page, err := parseRecordQueryPage(`{"success":true,"status":"success","data":{}}`, 100, true)
	if err != nil || page.Records == nil || len(page.Records) != 0 {
		t.Fatalf("explicit empty query page = %#v, %v", page, err)
	}
	for _, tc := range []struct {
		name     string
		response map[string]any
		want     bool
	}{
		{name: "nil", response: nil},
		{name: "data wrong type", response: map[string]any{"success": true, "status": "success", "data": []any{}}},
		{name: "data not empty", response: map[string]any{"success": true, "status": "success", "data": map[string]any{"records": []any{}}}},
		{name: "error wrong type", response: map[string]any{"success": true, "status": "success", "data": map[string]any{}, "error": "failed"}},
		{name: "error not empty", response: map[string]any{"success": true, "status": "success", "data": map[string]any{}, "error": map[string]any{"code": 1}}},
		{name: "empty error object", response: map[string]any{"success": true, "status": "success", "data": map[string]any{}, "error": map[string]any{}}, want: true},
	} {
		t.Run("empty query page "+tc.name, func(t *testing.T) {
			if got := explicitEmptyRecordQueryPage(tc.response); got != tc.want {
				t.Fatalf("explicitEmptyRecordQueryPage(%#v) = %v, want %v", tc.response, got, tc.want)
			}
		})
	}
}

func TestCrossPlatformCoverageDashboardGetPreservesSchemaVersionTypeEvidence(t *testing.T) {
	tests := []struct {
		name          string
		schemaVersion string
	}{
		{name: "number", schemaVersion: `2`},
		{name: "string", schemaVersion: `"2"`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response := `{"status":"success","data":{"dashboardId":"dashboard","meta":{"schemaVersion":` + test.schemaVersion + `,"schemaVersionTypeVerified":true},"charts":[]}}`
			caller := &aitableTestCaller{responses: []string{response}}
			out := installAitableDeps(t, caller)
			root := newAitableCommand()
			installExampleGlobalFlags(root)
			root.SilenceErrors = true
			root.SilenceUsage = true
			root.SetArgs([]string{"dashboard", "get", "--base-id=base", "--dashboard-id=dashboard", "--format=json"})
			if err := root.ExecuteContext(context.Background()); err != nil {
				t.Fatalf("dashboard get error = %v", err)
			}
			for _, want := range []string{`"schemaVersion": ` + test.schemaVersion, `"schemaVersionTypeVerified": true`} {
				if !strings.Contains(out.String(), want) {
					t.Fatalf("dashboard output missing %s: %s", want, out.String())
				}
			}
			if len(caller.calls) != 1 || caller.calls[0].tool != "get_dashboard" {
				t.Fatalf("dashboard calls = %#v", caller.calls)
			}
		})
	}
	if spec := aitableDashboardGetResultSpec(); spec == nil || !strings.Contains(string(spec.DataSchema), "schemaVersionTypeVerified") {
		t.Fatalf("dashboard result contract is missing schemaVersion type evidence: %#v", spec)
	}
}

func TestCrossPlatformCoverageChartHelpUsesDashboardGridMetadata(t *testing.T) {
	root := newAitableCommand()
	for _, path := range [][]string{{"chart", "create"}, {"chart", "update"}} {
		command, _, err := root.Find(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"完整", "name", "大写 chartType", "sheet", "$CONFIG_JSON"} {
			if !strings.Contains(command.Long+"\n"+command.Example, want) {
				t.Fatalf("%v help missing %q:\n%s\n%s", path, want, command.Long, command.Example)
			}
		}
		for _, obsolete := range []string{"chartName", `"chartType":"bar"`, "@chart-config.json"} {
			if strings.Contains(command.Long+"\n"+command.Example, obsolete) {
				t.Fatalf("%v help contains obsolete config form %q:\n%s\n%s", path, obsolete, command.Long, command.Example)
			}
		}
	}
	create, _, _ := root.Find([]string{"chart", "create"})
	for _, want := range []string{"自动调用 get_dashboard", "--is-app-mode=true", "schemaVersionTypeVerified=true", "JSON number 2", "48 列", "12 列", "root-responsive-layout", "非根 parentId"} {
		if !strings.Contains(create.Long, want) {
			t.Fatalf("chart create help missing %q:\n%s", want, create.Long)
		}
	}
	if strings.Contains(create.Long, "仪表盘是网格布局共 12 列") {
		t.Fatalf("chart create help still fixes every dashboard to 12 columns:\n%s", create.Long)
	}
}

func TestCrossPlatformCoverageChartWritesPublishCompositeRuntimeInterface(t *testing.T) {
	root := newAitableCommand()
	for _, path := range []string{"aitable chart create", "aitable chart update"} {
		leaf := findCLIPath(root, path)
		if leaf == nil {
			t.Fatalf("missing leaf %q", path)
		}
		final, ok := contractfinal.RuntimeContractFinal(leaf)
		if !ok || final.Interface == nil || final.Interface.Mode != "composite" ||
			final.Interface.Ref != nil || strings.TrimSpace(final.Interface.Reason) == "" {
			t.Fatalf("%s interface = %#v", path, final.Interface)
		}
	}
}

func TestCrossPlatformCoverageFormRuntimeInterfacesDoNotPublishWrongPinnedRef(t *testing.T) {
	root := newAitableCommand()
	paths := []string{
		"aitable form list",
		"aitable form delete",
		"aitable form update",
		"aitable form field list",
		"aitable form field update",
		"aitable form field hide",
		"aitable form share get",
		"aitable form share update",
	}
	for _, path := range paths {
		leaf := findCLIPath(root, path)
		if leaf == nil {
			t.Fatalf("missing leaf %q", path)
		}
		final, ok := contractfinal.RuntimeContractFinal(leaf)
		if !ok || final.Interface == nil || final.Interface.Mode != "composite" ||
			final.Interface.Ref != nil || !strings.Contains(final.Interface.Reason, "remote helper that is absent") {
			t.Errorf("%s interface = %#v, want unpinned remote-helper composite", path, final.Interface)
		}
	}

	get := findCLIPath(root, "aitable form get")
	final, ok := contractfinal.RuntimeContractFinal(get)
	if !ok || final.Interface == nil || final.Interface.Mode != "composite" ||
		!strings.Contains(final.Interface.Reason, "unpinned aitable-helper/list_form_views") {
		t.Fatalf("aitable form get interface = %#v", final.Interface)
	}
}

func TestCrossPlatformCoveragePrimaryDocHelpExplainsAbsentState(t *testing.T) {
	root := newAitableCommand()
	command, _, err := root.Find([]string{"base", "get-primary-doc-id"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"data.exists", "exists=true", "data.nodeId", "exists=false", "record primary-doc-create"} {
		if !strings.Contains(command.Long, want) {
			t.Fatalf("primary doc help missing %q:\n%s", want, command.Long)
		}
	}
}

func TestCrossPlatformCoverageViewFilterHelpPublishesVerifiedDateScheme(t *testing.T) {
	root := newAitableCommand()
	command, _, err := root.Find([]string{"view", "update", "filter"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"date_eq", "from_now", `"type":"relative"`, `"type":"exact"`,
		"JSON number", "JSON string", "Unix毫秒JSON整数", "record query",
		"openConversationId", "二选一", "MCP 负责",
	} {
		if !strings.Contains(command.Long, want) {
			t.Fatalf("view update filter help missing %q:\n%s", want, command.Long)
		}
	}
	if flag := command.Flags().Lookup("json"); flag == nil || !strings.Contains(flag.Usage, "offset/timestamp") {
		t.Fatalf("view update filter --json schema description is incomplete: %#v", flag)
	}
}

func TestCrossPlatformCoverageRecordCreateHelpPublishesGroupIdentifierCompatibility(t *testing.T) {
	root := newAitableCommand()
	command, _, err := root.Find([]string{"record", "create"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"cid", "openConversationId", "二选一", "MCP"} {
		if !strings.Contains(command.Long, want) {
			t.Fatalf("record create help missing %q:\n%s", want, command.Long)
		}
	}
}
