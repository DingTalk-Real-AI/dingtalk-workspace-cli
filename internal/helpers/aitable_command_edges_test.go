package helpers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contractfinal"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
)

type aitableCommandCoverageCaller struct {
	viewType string
	err      error
	response map[string]string
}

type aitableCommandContextKey struct{}

type aitableCommandContextCaller struct {
	value any
}

func (c *aitableCommandContextCaller) CallTool(ctx context.Context, _, _ string, _ map[string]any) (*edition.ToolResult, error) {
	c.value = ctx.Value(aitableCommandContextKey{})
	return nil, context.Canceled
}

func (*aitableCommandContextCaller) Format() string { return "json" }
func (*aitableCommandContextCaller) DryRun() bool   { return false }
func (*aitableCommandContextCaller) Fields() string { return "" }
func (*aitableCommandContextCaller) JQ() string     { return "" }

func (c *aitableCommandCoverageCaller) CallTool(_ context.Context, _, tool string, _ map[string]any) (*edition.ToolResult, error) {
	if c.err != nil {
		return nil, c.err
	}
	if response, ok := c.response[tool]; ok {
		return textToolResult(response), nil
	}
	viewType := c.viewType
	if viewType == "" {
		viewType = "Grid"
	}
	var response string
	switch tool {
	case "get_views":
		response = fmt.Sprintf(`{"data":{"views":[{"viewId":"view","viewType":%q,"kanbanCard":{},"galleryCard":{},"ganttTimebar":{},"aggregate":{},"filter":[],"sort":[],"group":[],"visibleFieldIds":[],"custom":{"widthMap":{}}}]}}`, viewType)
	case "list_form_views":
		response = `{"data":[{"viewId":"view","title":"Form"}]}`
	case "query_records":
		response = `{"data":{"records":[],"hasMore":false,"nextCursor":""}}`
	case "query_record_ids":
		response = `{"data":{"recordIds":[],"nextCursor":null}}`
	case "list_comments":
		response = `{"data":{"comments":[],"hasMore":false,"nextToken":null}}`
	case "create_comment", "reply_comment", "update_comment", "delete_comment":
		response = `{"data":{"topicId":"topic-1","commentKey":"comment-1"}}`
	default:
		response = `{"success":true,"data":{}}`
	}
	return textToolResult(response), nil
}

func (*aitableCommandCoverageCaller) Format() string { return "json" }
func (*aitableCommandCoverageCaller) DryRun() bool   { return false }
func (*aitableCommandCoverageCaller) Fields() string { return "" }
func (*aitableCommandCoverageCaller) JQ() string     { return "" }

func runAitableCoverageCommand(t *testing.T, caller edition.ToolCaller, args ...string) error {
	t.Helper()
	InitDeps(caller)
	deps.Out.w = io.Discard
	deps.Out.errW = io.Discard
	root := newAitableCommand()
	installExampleGlobalFlags(root)
	root.SilenceErrors = true
	root.SilenceUsage = true
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.SetArgs(args)
	return corecmd.ExecuteContextForTest(root, context.Background())
}

func TestCrossPlatformCoverageAitableRecordIDsProjectsUnifiedPagination(t *testing.T) {
	payload, meta, err := normalizeAitableRecordIDsResult(map[string]any{
		"recordIds":  []any{"record-1", "record-2"},
		"nextCursor": "next-2",
	}, map[string]any{"cursor": "next-1"})
	if err != nil {
		t.Fatalf("normalize record ids: %v", err)
	}
	if _, exists := payload["nextCursor"]; exists {
		t.Fatalf("payload leaked nextCursor: %#v", payload)
	}
	if len(payload["recordIds"].([]any)) != 2 || meta == nil || meta.Count == nil || *meta.Count != 2 {
		t.Fatalf("payload/meta count = %#v / %#v", payload, meta)
	}
	if meta.Pagination == nil || meta.Pagination.EndpointExhausted || meta.Pagination.NextToken != "next-2" || meta.Pagination.Pages != 1 || meta.Pagination.Items != 2 {
		t.Fatalf("pagination = %#v", meta.Pagination)
	}
}

func TestCrossPlatformCoverageAitableRecordIDsRejectsMalformedResult(t *testing.T) {
	for name, page := range map[string]map[string]any{
		"missing ids":    {"nextCursor": nil},
		"invalid id":     {"recordIds": []any{""}},
		"invalid cursor": {"recordIds": []any{}, "nextCursor": true},
		"stalled cursor": {"recordIds": []any{}, "nextCursor": "same"},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := normalizeAitableRecordIDsResult(page, map[string]any{"cursor": "same"})
			if err == nil {
				t.Fatalf("accepted malformed page: %#v", page)
			}
		})
	}
}

func TestCrossPlatformCoverageAitableUnifiedResultBoundaryBranches(t *testing.T) {
	caller := &aitableTestCaller{responses: []string{`[]`}}
	installAitableDeps(t, caller)
	if _, err := callAitableUnifiedDataContext(context.Background(), "create_comment", map[string]any{}); err == nil || !strings.Contains(err.Error(), "不是 JSON 对象") {
		t.Fatalf("non-object envelope error = %v", err)
	}

	for name, value := range map[string]any{
		"int": int(1), "int8": int8(1), "int16": int16(1), "int32": int32(1), "int64": int64(1),
		"uint": uint(1), "uint8": uint8(1), "uint16": uint16(1), "uint32": uint32(1), "uint64": uint64(1),
		"float": float64(1), "number": json.Number("1"),
	} {
		if !aitableJSONInteger(value) {
			t.Errorf("aitableJSONInteger(%s=%T) = false", name, value)
		}
	}
	for name, value := range map[string]any{
		"fraction": 1.5, "nan": math.NaN(), "positive infinity": math.Inf(1),
		"invalid number": json.Number("1.5"), "string": "1",
	} {
		if aitableJSONInteger(value) {
			t.Errorf("aitableJSONInteger(%s=%v) = true", name, value)
		}
	}

	if _, _, err := normalizeAitableRecordIDsResult(nil, nil); err == nil || !strings.Contains(err.Error(), "不是 JSON 对象") {
		t.Fatalf("nil record-id page error = %v", err)
	}
	dryCaller := &aitableTestCaller{dryRun: true}
	if err := runAitableCoverageCommand(t, dryCaller, "record", "ids", "--base-id=b", "--table-id=t"); err != nil {
		t.Fatalf("record ids dry-run: %v", err)
	}
	if len(dryCaller.calls) != 0 {
		t.Fatalf("record ids dry-run called MCP: %#v", dryCaller.calls)
	}
}

func TestCrossPlatformCoverageAitableDryRunEmitterDataMatchesFinalResultSchema(t *testing.T) {
	tests := []struct {
		name string
		path string
		args []string
	}{
		{name: "record ids", path: "aitable record ids", args: []string{"record", "ids", "--base-id=b", "--table-id=t"}},
		{name: "form share url", path: "aitable form share url", args: []string{"form", "share", "url", "--base-id=b", "--table-id=t", "--view-id=v", "--qr-file=preview.png"}},
		{name: "comment list", path: "aitable comment list", args: []string{"comment", "list", "--base-id=b", "--table-id=t", "--record-id=r"}},
		{name: "comment create", path: "aitable comment create", args: []string{"comment", "create", "--base-id=b", "--table-id=t", "--record-id=r", "--content=preview"}},
		{name: "comment reply", path: "aitable comment reply", args: []string{"comment", "reply", "--base-id=b", "--table-id=t", "--record-id=r", "--topic-id=topic", "--comment-key=comment", "--content=preview"}},
		{name: "comment update", path: "aitable comment update", args: []string{"comment", "update", "--base-id=b", "--table-id=t", "--record-id=r", "--topic-id=topic", "--comment-key=comment", "--content=preview"}},
		{name: "comment delete", path: "aitable comment delete", args: []string{"comment", "delete", "--base-id=b", "--table-id=t", "--record-id=r", "--topic-id=topic", "--comment-key=comment"}},
		{name: "psql list", path: "aitable psql", args: []string{"psql", "-d", "b", "-l"}},
		{name: "psql describe", path: "aitable psql", args: []string{"psql", "-d", "b", "-t", "t"}},
		{name: "psql query", path: "aitable psql", args: []string{"psql", "-d", "b", "-c", "SELECT 1"}},
		{name: "entity search", path: "aitable entity search", args: []string{"entity", "search", "--entity-type=PERSON", "--keyword=preview"}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			caller := &aitableTestCaller{dryRun: true}
			out := installAitableDeps(t, caller)
			root := newAitableCommand()
			installExampleGlobalFlags(root)
			root.SetOut(out)
			root.SetErr(out)
			root.SetArgs(append(append([]string(nil), test.args...), "--dry-run"))
			root.SilenceErrors = true
			root.SilenceUsage = true
			ctx, _ := output.WithResultStore(context.Background())
			executed, err := root.ExecuteContextC(ctx)
			if err == nil {
				_, _, err = output.EmitStoredResult(executed)
			}
			if err != nil {
				t.Fatalf("emit dry-run result: %v\n%s", err, out.String())
			}
			if len(caller.calls) != 0 {
				t.Fatalf("dry-run invoked MCP: %#v", caller.calls)
			}

			var envelope map[string]any
			if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
				t.Fatalf("decode emitted envelope: %v\n%s", err, out.String())
			}
			if envelope["dry_run"] != true {
				t.Fatalf("emitted envelope is not marked dry-run: %#v", envelope)
			}
			leaf := findCLIPath(root, test.path)
			final, ok := contractfinal.RuntimeContractFinal(leaf)
			if !ok || final.Result == nil {
				t.Fatalf("%s has no final Result Schema", test.path)
			}
			var schema map[string]any
			if err := json.Unmarshal(final.Result.DataSchema, &schema); err != nil {
				t.Fatalf("decode final Result Schema: %v", err)
			}
			if !aitableTestJSONSchemaMatches(schema, envelope["data"]) {
				t.Fatalf("emitted data does not match final Result Schema\ndata=%#v\nschema=%s", envelope["data"], final.Result.DataSchema)
			}
		})
	}
}

func aitableTestJSONSchemaMatches(schema map[string]any, value any) bool {
	if alternatives, ok := schema["oneOf"].([]any); ok {
		matches := 0
		for _, alternative := range alternatives {
			if candidate, ok := alternative.(map[string]any); ok && aitableTestJSONSchemaMatches(candidate, value) {
				matches++
			}
		}
		return matches == 1
	}
	if constant, ok := schema["const"]; ok && !reflect.DeepEqual(constant, value) {
		return false
	}
	switch schema["type"] {
	case "object":
		object, ok := value.(map[string]any)
		if !ok {
			return false
		}
		required, _ := schema["required"].([]any)
		for _, raw := range required {
			if _, exists := object[raw.(string)]; !exists {
				return false
			}
		}
		properties, _ := schema["properties"].(map[string]any)
		for name, property := range properties {
			if child, exists := object[name]; exists && !aitableTestJSONSchemaMatches(property.(map[string]any), child) {
				return false
			}
		}
		if schema["additionalProperties"] == false {
			for name := range object {
				if _, declared := properties[name]; !declared {
					return false
				}
			}
		}
	case "array":
		if _, ok := value.([]any); !ok {
			return false
		}
	case "string":
		if _, ok := value.(string); !ok {
			return false
		}
	case "boolean":
		if _, ok := value.(bool); !ok {
			return false
		}
	}
	return true
}

func TestCrossPlatformCoverageAitableRecordIDsDeclaresUnifiedPagination(t *testing.T) {
	leaf := findCLIPath(newAitableCommand(), "aitable record ids")
	if leaf == nil {
		t.Fatal("missing aitable record ids")
	}
	final, ok := contractfinal.RuntimeContractFinal(leaf)
	if !ok || final.Result == nil || final.Pagination == nil || final.Pagination.CursorParameter != "cursor" {
		t.Fatalf("record ids result/pagination contract = %#v", final)
	}
	if strings.Contains(string(final.Result.DataSchema), "nextCursor") || strings.Contains(string(final.Result.DataSchema), `"data"`) {
		t.Fatalf("record ids data schema duplicates envelope/pagination: %s", final.Result.DataSchema)
	}
	if output.CommandRollout(leaf) != output.RolloutUnifiedActive {
		t.Fatalf("record ids rollout = %q", output.CommandRollout(leaf))
	}
}

func TestCrossPlatformCoverageAitableRetryWrappersExhaustAndRecover(t *testing.T) {
	oldDeps, oldSleep := deps, helperSleep
	t.Cleanup(func() { deps, helperSleep = oldDeps, oldSleep })
	helperSleep = func(time.Duration) {}
	testseam.Swap(t, &helperAfter, func(time.Duration) <-chan time.Time {
		ready := make(chan time.Time, 1)
		ready <- time.Time{}
		return ready
	})

	retryable := fmt.Errorf("timeout: retryable: true")
	caller := &aitableTestCaller{errors: []error{retryable, retryable, retryable, retryable}}
	installAitableDeps(t, caller)
	if err := callAitableToolContext(context.Background(), "get_base", nil); err == nil {
		t.Fatal("exhausted aitable retries returned nil")
	}

	caller = &aitableTestCaller{errors: []error{retryable, retryable}}
	installAitableDeps(t, caller)
	if err := callAitableHelperToolContext(context.Background(), "list_workflows", nil); err != nil {
		t.Fatalf("helper retry did not recover: %v", err)
	}

	caller = &aitableTestCaller{errors: []error{retryable, retryable, retryable, retryable}}
	installAitableDeps(t, caller)
	if err := callAitableHelperToolContext(context.Background(), "list_workflows", nil); err == nil {
		t.Fatal("exhausted helper retries returned nil")
	}

	for _, tc := range []struct {
		name   string
		tool   string
		helper bool
	}{
		{name: "main write", tool: "create_records"},
		{name: "helper write", tool: "record_upsert", helper: true},
	} {
		t.Run(tc.name+" is never replayed", func(t *testing.T) {
			writeCaller := &aitableTestCaller{errors: []error{retryable}}
			installAitableDeps(t, writeCaller)
			var err error
			if tc.helper {
				err = callAitableHelperToolContext(context.Background(), tc.tool, nil)
			} else {
				err = callAitableToolContext(context.Background(), tc.tool, nil)
			}
			if err == nil {
				t.Fatal("write timeout should remain unknown to the caller")
			}
			if got := len(writeCaller.calls); got != 1 {
				t.Fatalf("write call count = %d, want 1", got)
			}
		})
	}

	caller = &aitableTestCaller{}
	installAitableDeps(t, caller)
	//lint:ignore SA1012 This regression test verifies that the wrapper normalizes a nil context.
	if err := callAitableToolContext(nil, "get_base", nil); err != nil {
		t.Fatalf("nil context was not normalized: %v", err)
	}

	caller = &aitableTestCaller{errors: []error{retryable}}
	installAitableDeps(t, caller)
	ctx, cancel := context.WithCancel(context.Background())
	backoffPending := make(chan time.Time)
	testseam.Swap(t, &helperAfter, func(time.Duration) <-chan time.Time {
		cancel()
		return backoffPending
	})
	if err := callAitableToolContext(ctx, "get_base", nil); err != context.Canceled {
		t.Fatalf("cancel during retry backoff = %v, want %v", err, context.Canceled)
	}
}

func TestCrossPlatformCoverageAitableFieldListPreservesCommandContext(t *testing.T) {
	old := deps
	t.Cleanup(func() { deps = old })
	caller := &aitableCommandContextCaller{}
	InitDeps(caller)
	deps.Out.w = io.Discard
	deps.Out.errW = io.Discard

	root := newAitableCommand()
	installExampleGlobalFlags(root)
	root.SilenceErrors = true
	root.SilenceUsage = true
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.SetArgs([]string{"field", "list", "--base-id=b", "--table-id=t"})
	ctx := context.WithValue(context.Background(), aitableCommandContextKey{}, "field-list-context")
	if err := corecmd.ExecuteContextForTest(root, ctx); err == nil {
		t.Fatal("field list context probe unexpectedly succeeded")
	}
	if caller.value != "field-list-context" {
		t.Fatalf("field list caller context value = %#v", caller.value)
	}
}

func TestCrossPlatformCoverageAitableCommandValidationEdges(t *testing.T) {
	oldDeps, oldArgs, oldStdin, oldSleep := deps, os.Args, os.Stdin, helperSleep
	t.Cleanup(func() {
		deps, os.Args, os.Stdin, helperSleep = oldDeps, oldArgs, oldStdin, oldSleep
	})
	helperSleep = func(time.Duration) {}
	os.Args = []string{"dws", "aitable", "--yes"}
	caller := &aitableCommandCoverageCaller{}

	manyIDs := make([]string, 101)
	for i := range manyIDs {
		manyIDs[i] = fmt.Sprintf("r%d", i)
	}
	manyRecords := "[" + strings.TrimSuffix(strings.Repeat(`{"cells":{}},`, 101), ",") + "]"

	scenarios := []struct {
		name string
		args []string
	}{
		{"primary doc missing base", []string{"base", "get-primary-doc-id", "--table-id=t", "--record-id=r"}},
		{"table create invalid fields", []string{"table", "create", "--base-id=b", "--name=n", "--fields={"}},
		{"table create missing base", []string{"table", "create", "--name=n", `--fields=[{"fieldName":"N","type":"text"}]`}},
		{"field create invalid fields", []string{"field", "create", "--base-id=b", "--table-id=t", "--fields={"}},
		{"field create invalid configured options", []string{"field", "create", "--base-id=b", "--table-id=t", "--name=n", "--type=singleSelect", "--config={}", "--options={"}},
		{"field create configured options", []string{"field", "create", "--base-id=b", "--table-id=t", "--name=n", "--type=singleSelect", "--config={}", `--options=[{"name":"A"}]`}},
		{"field create scalar config", []string{"field", "create", "--base-id=b", "--table-id=t", "--name=n", "--type=text", "--config=[]"}},
		{"field create invalid options", []string{"field", "create", "--base-id=b", "--table-id=t", "--name=n", "--type=singleSelect", "--options={"}},
		{"field create options and ai", []string{"field", "create", "--base-id=b", "--table-id=t", "--name=n", "--type=singleSelect", `--options=[{"name":"A"}]`, `--ai-config={"enabled":true}`}},
		{"field update no changes", []string{"field", "update", "--base-id=b", "--table-id=t", "--field-id=f"}},
		{"query explicitly empty table", []string{"record", "query", "--base-id=b", "--table-id="}},
		{"query rich options", []string{"record", "query", "--base-id=b", "--table-id=t", "--view-id=v", "--record-ids=r1,r2", "--field-ids=f1,f2", `--filters={"operator":"and","operands":[{"operator":"eq","operands":["f","v"]}]}`, `--sort=[{"fieldId":"f","order":"desc"},{"fieldId":"g","order":"asc","direction":"desc"}]`, "--keyword=k", "--page-size=2", "--cursor=c"}},
		{"query primary options", []string{"record", "query", "--base-id=b", "--table-id=t", "--query=k", "--limit=2"}},
		{"query invalid sort", []string{"record", "query", "--base-id=b", "--table-id=t", "--sort={"}},
		{"query all default page limit", []string{"record", "query", "--base-id=b", "--table-id=t", "--all"}},
		{"query all unlimited", []string{"record", "query", "--base-id=b", "--table-id=t", "--all", "--page-limit=0"}},
		{"create invalid cells", []string{"record", "create", "--base-id=b", "--table-id=t", "--cells={"}},
		{"create cells shortcut", []string{"record", "create", "--base-id=b", "--table-id=t", `--cells={"f":"v"}`}},
		{"create invalid records", []string{"record", "create", "--base-id=b", "--table-id=t", "--records={"}},
		{"update half shortcut", []string{"record", "update", "--base-id=b", "--table-id=t", "--record-id=r"}},
		{"update invalid shortcut cells", []string{"record", "update", "--base-id=b", "--table-id=t", "--record-id=r", "--cells={"}},
		{"update shortcut missing base", []string{"record", "update", "--table-id=t", "--record-id=r", `--cells={"f":"v"}`}},
		{"update invalid records", []string{"record", "update", "--base-id=b", "--table-id=t", "--records={"}},
		{"update records", []string{"record", "update", "--base-id=b", "--table-id=t", `--records=[{"recordId":"r","cells":{}}]`}},
		{"batch empty ids", []string{"record", "batch-update", "--base-id=b", "--table-id=t", "--record-ids=,", `--cells={"f":"v"}`}},
		{"batch too many ids", []string{"record", "batch-update", "--base-id=b", "--table-id=t", "--record-ids=" + strings.Join(manyIDs, ","), `--cells={"f":"v"}`}},
		{"batch invalid cells", []string{"record", "batch-update", "--base-id=b", "--table-id=t", "--record-ids=r", "--cells={"}},
		{"batch empty cells", []string{"record", "batch-update", "--base-id=b", "--table-id=t", "--record-ids=r", "--cells={}"}},
		{"batch missing base", []string{"record", "batch-update", "--table-id=t", "--record-ids=r", `--cells={"f":"v"}`}},
		{"query empty invalid limit", []string{"record", "query-empty", "--base-id=b", "--table-id=t", "--limit=0"}},
		{"history invalid offset", []string{"record", "history-list", "--base-id=b", "--table-id=t", "--record-id=r", "--offset=-1"}},
		{"history invalid limit", []string{"record", "history-list", "--base-id=b", "--table-id=t", "--record-id=r", "--limit=0"}},
		{"share empty ids", []string{"record", "share-url", "--base-id=b", "--table-id=t", "--record-ids=,"}},
		{"share too many ids", []string{"record", "share-url", "--base-id=b", "--table-id=t", "--record-ids=" + strings.Join(manyIDs[:21], ",")}},
		{"upsert invalid records", []string{"record", "upsert", "--base-id=b", "--table-id=t", "--records={"}},
		{"upsert empty records", []string{"record", "upsert", "--base-id=b", "--table-id=t", "--records=[]"}},
		{"upsert too many records", []string{"record", "upsert", "--base-id=b", "--table-id=t", "--records=" + manyRecords}},
		{"primary doc create missing base", []string{"record", "primary-doc-create", "--table-id=t", "--field-id=f", "--record-id=r"}},
		{"attachment all options", []string{"attachment", "upload", "--base-id=b", "--file-name=x", "--size=1", "--mime-type=text/plain"}},
		{"form update no changes", []string{"form", "update", "--base-id=b", "--table-id=t", "--view-id=v"}},
		{"form field update missing base", []string{"form", "field", "update", "--table-id=t", "--view-id=v", "--field-id=f"}},
		{"form field hide missing base", []string{"form", "field", "hide", "--table-id=t", "--view-id=v", "--field-id=f", "--hidden=true"}},
		{"form share update missing base", []string{"form", "share", "update", "--table-id=t", "--view-id=v", "--enabled=true"}},
		{"dashboard create empty", []string{"dashboard", "create", "--base-id=b"}},
		{"dashboard create invalid config scalar", []string{"dashboard", "create", "--base-id=b", "--config=[]"}},
		{"dashboard create config", []string{"dashboard", "create", "--base-id=b", `--config={"name":"n"}`}},
		{"dashboard update config", []string{"dashboard", "update", "--base-id=b", "--dashboard-id=d", `--config={"name":"n"}`}},
		{"dashboard share invalid bool", []string{"dashboard", "share", "update", "--base-id=b", "--dashboard-id=d", "--enabled=invalid"}},
		{"dashboard share missing base", []string{"dashboard", "share", "update", "--dashboard-id=d", "--enabled=true"}},
		{"dashboard share all options", []string{"dashboard", "share", "update", "--base-id=b", "--dashboard-id=d", "--enabled=true", "--share-type=PUBLIC", "--allow-back-to-doc"}},
		{"chart create missing base", []string{"chart", "create", "--dashboard-id=d", `--config={"name":"n"}`, `--layout={"x":0}`}},
		{"chart update missing base", []string{"chart", "update", "--dashboard-id=d", "--chart-id=c", `--config={"name":"n"}`}},
		{"chart share invalid bool", []string{"chart", "share", "update", "--base-id=b", "--dashboard-id=d", "--chart-id=c", "--enabled=invalid"}},
		{"chart share missing base", []string{"chart", "share", "update", "--dashboard-id=d", "--chart-id=c", "--enabled=true"}},
		{"chart share all options", []string{"chart", "share", "update", "--base-id=b", "--dashboard-id=d", "--chart-id=c", "--enabled=true", "--share-type=ORG", "--allow-back-to-doc"}},
		{"workflow invalid limit", []string{"workflow", "list", "--base-id=b", "--limit=0"}},
		{"workflow invalid offset", []string{"workflow", "list", "--base-id=b", "--offset=-1"}},
		{"export create task", []string{"export", "data", "--base-id=b", "--scope=all", "--format=excel", "--table-id=t", "--view-id=v", "--timeout-ms=1"}},
		{"role create invalid json", []string{"advperm", "role-create", "--base-id=b", "--name=n", "--sub-roles={"}},
		{"role create non-array", []string{"advperm", "role-create", "--base-id=b", "--name=n", "--sub-roles={}"}},
		{"role create array", []string{"advperm", "role-create", "--base-id=b", "--name=n", "--sub-roles=[]"}},
		{"role update invalid json", []string{"advperm", "role-update", "--base-id=b", "--role-id=r", "--sub-roles={"}},
		{"role update non-array", []string{"advperm", "role-update", "--base-id=b", "--role-id=r", "--sub-roles={}"}},
		{"role update array", []string{"advperm", "role-update", "--base-id=b", "--role-id=r", "--sub-roles=[]"}},
		{"import rich options", []string{"import", "data", "--import-id=i", "--table-id=t", "--timeout=1", "--header-row=2", "--src-sheet-name=Sheet1", `--field-mapping={"A":"f"}`}},
		{"import invalid mapping", []string{"import", "data", "--import-id=i", "--field-mapping={"}},
	}
	for _, scenario := range scenarios {
		t.Run(scenario.name, func(t *testing.T) {
			if err := runAitableCoverageCommand(t, caller, scenario.args...); err != nil {
				t.Logf("command returned: %v", err)
			}
		})
	}

	formGet := []string{"form", "get", "--base-id=b", "--table-id=t", "--view-id=view"}
	_ = runAitableCoverageCommand(t, &aitableCommandCoverageCaller{err: fmt.Errorf("transport")}, formGet...)
	_ = runAitableCoverageCommand(t, &aitableCommandCoverageCaller{response: map[string]string{"list_form_views": "{"}}, formGet...)
	_ = runAitableCoverageCommand(t, &aitableCommandCoverageCaller{response: map[string]string{"list_form_views": `{}`}}, formGet...)
	_ = runAitableCoverageCommand(t, caller, formGet...)
}

func TestCrossPlatformCoverageAitableFormBooleanFlagsStayTyped(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		tool     string
		argName  string
		wantBool bool
	}{
		{name: "field required", args: []string{"form", "field", "update", "--base-id=b", "--table-id=t", "--view-id=v", "--field-id=f", "--required=false"}, tool: "update_form_field", argName: "required", wantBool: false},
		{name: "field hidden", args: []string{"form", "field", "hide", "--base-id=b", "--table-id=t", "--view-id=v", "--field-id=f", "--hidden=true"}, tool: "update_form_field_hidden", argName: "hidden", wantBool: true},
		{name: "share enabled", args: []string{"form", "share", "update", "--base-id=b", "--table-id=t", "--view-id=v", "--enabled=false"}, tool: "update_share_form", argName: "enabled", wantBool: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			caller := &aitableTestCaller{}
			if err := runAitableCoverageCommand(t, caller, tc.args...); err != nil {
				t.Fatal(err)
			}
			if len(caller.calls) != 1 || caller.calls[0].tool != tc.tool {
				t.Fatalf("calls = %#v", caller.calls)
			}
			got, ok := caller.calls[0].args[tc.argName].(bool)
			if !ok || got != tc.wantBool {
				t.Fatalf("%s = %#v (%T), want bool %v", tc.argName, caller.calls[0].args[tc.argName], caller.calls[0].args[tc.argName], tc.wantBool)
			}
		})
	}

	for _, args := range [][]string{
		{"form", "field", "update", "--base-id=b", "--table-id=t", "--view-id=v", "--field-id=f", "--required=invalid"},
		{"form", "field", "hide", "--base-id=b", "--table-id=t", "--view-id=v", "--field-id=f", "--hidden=invalid"},
		{"form", "share", "update", "--base-id=b", "--table-id=t", "--view-id=v", "--enabled=yes"},
	} {
		caller := &aitableTestCaller{}
		if err := runAitableCoverageCommand(t, caller, args...); err == nil || len(caller.calls) != 0 {
			t.Fatalf("invalid boolean must fail before MCP call: err=%v calls=%#v", err, caller.calls)
		}
	}
}

func TestCrossPlatformCoverageAitableBaseCopyMatchesPublishedSnapshot(t *testing.T) {
	t.Run("omits optional target", func(t *testing.T) {
		caller := &aitableTestCaller{}
		if err := runAitableCoverageCommand(t, caller, "base", "copy", "--base-id=b"); err != nil {
			t.Fatal(err)
		}
		if len(caller.calls) != 1 || caller.calls[0].tool != "copy_base" {
			t.Fatalf("calls = %#v", caller.calls)
		}
		if _, exists := caller.calls[0].args["targetFolderId"]; exists {
			t.Fatalf("optional target leaked into request: %#v", caller.calls[0].args)
		}
	})

	t.Run("passes supported URLs through", func(t *testing.T) {
		const baseURL = "https://alidocs.dingtalk.com/i/nodes/base"
		const folderURL = "https://alidocs.dingtalk.com/i/desktop/folders/folder"
		caller := &aitableTestCaller{}
		if err := runAitableCoverageCommand(t, caller, "base", "copy", "--base-id="+baseURL, "--target-folder-id="+folderURL); err != nil {
			t.Fatal(err)
		}
		if len(caller.calls) != 1 || caller.calls[0].args["baseId"] != baseURL || caller.calls[0].args["targetFolderId"] != folderURL {
			t.Fatalf("copy args = %#v", caller.calls)
		}
	})
}

func TestCrossPlatformCoverageAitableShareFormPartialUpdateStaysTyped(t *testing.T) {
	caller := &aitableTestCaller{}
	err := runAitableCoverageCommand(t, caller,
		"form", "share", "update", "--base-id=b", "--table-id=t", "--view-id=v",
		"--enabled=false", "--auth-type-code=2", "--auth-data=u1,u2",
		"--submit-times-limit=0", "--submit-times-user-limit=4", "--submit-times-user-limit-count=2",
		"--form-start-time=1788307200000", "--form-end-time=1788393600000",
		"--form-name=活动报名", "--form-desc=请填写", "--anonymous-submit=true",
		"--load-last-submit=false", "--reply-notice=true", "--share-uid-list=u1,u2")
	if err != nil {
		t.Fatal(err)
	}
	if len(caller.calls) != 1 || caller.calls[0].tool != "update_share_form" {
		t.Fatalf("calls = %#v", caller.calls)
	}
	args := caller.calls[0].args
	expected := map[string]any{
		"enabled": false, "authTypeCode": 2, "authData": "u1,u2",
		"submitTimesLimit": 0, "submitTimesUserLimit": 4, "submitTimesUserLimitCount": 2,
		"formStartTime": int64(1788307200000), "formEndTime": int64(1788393600000),
		"formName": "活动报名", "formDesc": "请填写", "anonymousSubmit": true,
		"loadLastSubmit": false, "replyNotice": true, "shareUidList": "u1,u2",
	}
	for key, want := range expected {
		if args[key] != want {
			t.Fatalf("share form arg %s = %#v, want %#v; all args = %#v", key, args[key], want, args)
		}
	}

	withoutUpdate := &aitableTestCaller{}
	if err := runAitableCoverageCommand(t, withoutUpdate, "form", "share", "update", "--base-id=b", "--table-id=t", "--view-id=v"); err == nil || len(withoutUpdate.calls) != 0 {
		t.Fatalf("missing partial update must fail before MCP call: err=%v calls=%#v", err, withoutUpdate.calls)
	}

	transportFailure := errors.New("share update transport failed")
	failing := &aitableTestCaller{errors: []error{transportFailure}}
	if err := runAitableCoverageCommand(t, failing,
		"form", "share", "update", "--base-id=b", "--table-id=t", "--view-id=v", "--enabled=true"); !errors.Is(err, transportFailure) {
		t.Fatalf("share update transport error = %v, want %v", err, transportFailure)
	}

	dryRun := &aitableTestCaller{dryRun: true}
	if err := runAitableCoverageCommand(t, dryRun,
		"form", "share", "update", "--base-id=b", "--table-id=t", "--view-id=v", "--enabled=true", "--dry-run"); err != nil || len(dryRun.calls) != 0 {
		t.Fatalf("share update dry-run = err:%v calls:%#v", err, dryRun.calls)
	}
}

func TestCrossPlatformCoverageAitableShareFormExplicitEmptyUpdate(t *testing.T) {
	for flag, property := range map[string]string{"form-desc": "formDesc", "auth-data": "authData", "share-uid-list": "shareUidList"} {
		t.Run(flag, func(t *testing.T) {
			caller := &aitableTestCaller{}
			err := runAitableCoverageCommand(t, caller, "form", "share", "update", "--base-id=b", "--table-id=t", "--view-id=v", "--"+flag+"=")
			if err != nil || len(caller.calls) != 1 || caller.calls[0].args[property] != "" || len(caller.calls[0].args) != 4 {
				t.Fatalf("err=%v calls=%#v", err, caller.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageAitableShareFormInvalidBoolIsValidation(t *testing.T) {
	for _, flag := range []string{"enabled", "anonymous-submit", "load-last-submit", "reply-notice"} {
		for _, value := range []string{"", "invalid"} {
			t.Run(flag+"="+value, func(t *testing.T) {
				caller := &aitableTestCaller{}
				err := runAitableCoverageCommand(t, caller, "form", "share", "update", "--base-id=b", "--table-id=t", "--view-id=v", "--"+flag+"="+value)
				var structured *apperrors.Error
				if !errors.As(err, &structured) || structured.Category != apperrors.CategoryValidation || len(caller.calls) != 0 {
					t.Fatalf("invalid boolean must fail validation before MCP: err=%v calls=%#v", err, caller.calls)
				}
			})
		}
	}
}

func TestCrossPlatformCoverageAitableChartConfigStaysTyped(t *testing.T) {
	caller := &aitableTestCaller{responses: []string{
		`{"status":"success","data":{"baseId":"b","dashboardId":"d","meta":{"schemaVersion":2,"schemaVersionTypeVerified":true}}}`,
		`{"status":"success","data":{"chartId":"chart"}}`,
	}}
	config := `{"name":"趋势","chartType":"LINE","sheet":"tbl","smooth":true,"digits":2}`
	layout := `{"x":0,"y":0,"w":12,"h":4}`
	if err := runAitableCoverageCommand(t, caller, "chart", "create", "--base-id=b", "--dashboard-id=d", "--config="+config, "--layout="+layout); err != nil {
		t.Fatal(err)
	}
	if len(caller.calls) != 2 || caller.calls[0].tool != "get_dashboard" || caller.calls[1].tool != "create_chart" {
		t.Fatalf("calls = %#v", caller.calls)
	}
	got := caller.calls[1].args["config"].(map[string]any)
	if _, ok := got["smooth"].(bool); !ok {
		t.Fatalf("smooth type = %T", got["smooth"])
	}
	if _, ok := got["digits"].(float64); !ok {
		t.Fatalf("digits type = %T", got["digits"])
	}

	for _, args := range [][]string{
		{"chart", "create", "--base-id=b", "--dashboard-id=d", "--config={}", "--layout=" + layout},
		{"chart", "create", "--base-id=b", "--dashboard-id=d", "--config=[]", "--layout=" + layout},
		{"chart", "update", "--base-id=b", "--dashboard-id=d", "--chart-id=c", "--config=" + config, "--layout=[]"},
	} {
		invalidCaller := &aitableTestCaller{}
		err := runAitableCoverageCommand(t, invalidCaller, args...)
		var structured *apperrors.Error
		if err == nil || !errors.As(err, &structured) || structured.Category != apperrors.CategoryValidation || len(invalidCaller.calls) != 0 {
			t.Fatalf("invalid chart JSON must fail before MCP call: err=%v calls=%#v", err, invalidCaller.calls)
		}
	}
}

func TestCrossPlatformCoverageAitableChartLayoutPreflight(t *testing.T) {
	config := `{"name":"趋势","chartType":"LINE","sheet":"tbl"}`
	dashboard := func(version string, verified bool) string {
		return fmt.Sprintf(`{"status":"success","data":{"baseId":"b","dashboardId":"d","meta":{"schemaVersion":%s,"schemaVersionTypeVerified":%t}}}`, version, verified)
	}

	t.Run("numeric version two accepts 48 columns", func(t *testing.T) {
		caller := &aitableTestCaller{responses: []string{dashboard("2", true), `{"status":"success"}`}}
		err := runAitableCoverageCommand(t, caller, "chart", "create", "--base-id=b", "--dashboard-id=d",
			"--config="+config, `--layout={"x":0,"y":0,"w":48,"h":12}`)
		if err != nil {
			t.Fatal(err)
		}
		if len(caller.calls) != 2 || caller.calls[0].tool != "get_dashboard" || caller.calls[1].tool != "create_chart" {
			t.Fatalf("calls = %#v", caller.calls)
		}
	})

	t.Run("string version two stays on 12 columns", func(t *testing.T) {
		caller := &aitableTestCaller{responses: []string{dashboard(`"2"`, true)}}
		err := runAitableCoverageCommand(t, caller, "chart", "create", "--base-id=b", "--dashboard-id=d",
			"--config="+config, `--layout={"x":0,"y":0,"w":13,"h":4}`)
		if err == nil || !strings.Contains(err.Error(), "totalColumns=12") {
			t.Fatalf("error = %v", err)
		}
		if len(caller.calls) != 1 || caller.calls[0].tool != "get_dashboard" {
			t.Fatalf("write must not run: %#v", caller.calls)
		}
	})

	t.Run("unverified metadata fails closed", func(t *testing.T) {
		caller := &aitableTestCaller{responses: []string{dashboard("2", false)}}
		err := runAitableCoverageCommand(t, caller, "chart", "create", "--base-id=b", "--dashboard-id=d",
			"--config="+config, `--layout={"x":0,"y":0,"w":12,"h":4}`)
		if err == nil || !strings.Contains(err.Error(), "schemaVersionTypeVerified") || len(caller.calls) != 1 {
			t.Fatalf("error = %v calls = %#v", err, caller.calls)
		}
	})

	t.Run("confirmed app mode forces 48 without persisting context", func(t *testing.T) {
		caller := &aitableTestCaller{responses: []string{`{"status":"success","data":{"baseId":"b","dashboardId":"d"}}`, `{"status":"success"}`}}
		err := runAitableCoverageCommand(t, caller, "chart", "create", "--base-id=b", "--dashboard-id=d",
			"--config="+config, `--layout={"x":0,"y":0,"w":48,"h":12}`, "--is-app-mode=true")
		if err != nil {
			t.Fatal(err)
		}
		if len(caller.calls) != 2 || caller.calls[1].tool != "create_chart" {
			t.Fatalf("calls = %#v", caller.calls)
		}
		if caller.calls[1].args["isAppMode"] != true {
			t.Fatalf("read-only grid context was not forwarded: %#v", caller.calls[1].args)
		}
	})

	t.Run("target identity mismatch fails before write", func(t *testing.T) {
		caller := &aitableTestCaller{responses: []string{
			`{"status":"success","data":{"baseId":"b","dashboardId":"other"}}`,
		}}
		err := runAitableCoverageCommand(t, caller, "chart", "create", "--base-id=b", "--dashboard-id=d",
			"--config="+config, `--layout={"x":0,"y":0,"w":48,"h":12}`, "--is-app-mode=true")
		var structured *apperrors.Error
		if err == nil || !errors.As(err, &structured) || structured.Category != apperrors.CategoryAPI ||
			structured.FailureStage != "response_validation" || len(caller.calls) != 1 {
			t.Fatalf("identity mismatch must be an API response error before write: err=%v calls=%#v", err, caller.calls)
		}
	})

	t.Run("transient dashboard read retries before one write", func(t *testing.T) {
		testseam.Swap(t, &helperAfter, func(time.Duration) <-chan time.Time {
			ready := make(chan time.Time, 1)
			ready <- time.Time{}
			return ready
		})
		caller := &aitableTestCaller{
			errors:    []error{fmt.Errorf("timeout: retryable: true")},
			responses: []string{"", dashboard("2", true), `{"status":"success"}`},
		}
		err := runAitableCoverageCommand(t, caller, "chart", "create", "--base-id=b", "--dashboard-id=d",
			"--config="+config, `--layout={"x":0,"y":0,"w":48,"h":12}`)
		if err != nil {
			t.Fatal(err)
		}
		if len(caller.calls) != 3 || caller.calls[0].tool != "get_dashboard" ||
			caller.calls[1].tool != "get_dashboard" || caller.calls[2].tool != "create_chart" {
			t.Fatalf("calls = %#v", caller.calls)
		}
	})

	t.Run("dry run reads protocol but does not write", func(t *testing.T) {
		caller := &aitableTestCaller{
			dryRun:    true,
			responses: []string{dashboard("2", true)},
		}
		err := runAitableCoverageCommand(t, caller, "chart", "create", "--base-id=b", "--dashboard-id=d",
			"--config="+config, `--layout={"x":0,"y":0,"w":48,"h":12}`, "--dry-run")
		if err != nil {
			t.Fatal(err)
		}
		if len(caller.calls) != 1 || caller.calls[0].tool != "get_dashboard" {
			t.Fatalf("dry-run calls = %#v", caller.calls)
		}
	})

	t.Run("non-root layout stops before write", func(t *testing.T) {
		caller := &aitableTestCaller{responses: []string{dashboard("2", true)}}
		err := runAitableCoverageCommand(t, caller, "chart", "create", "--base-id=b", "--dashboard-id=d",
			"--config="+config, `--layout={"x":0,"y":0,"w":12,"h":4,"parentId":"tab-1"}`)
		if err == nil || !strings.Contains(err.Error(), "独立容器坐标系") || len(caller.calls) != 1 {
			t.Fatalf("error = %v calls = %#v", err, caller.calls)
		}
	})

	t.Run("config-only update avoids dashboard read", func(t *testing.T) {
		caller := &aitableTestCaller{responses: []string{`{"status":"success"}`}}
		err := runAitableCoverageCommand(t, caller, "chart", "update", "--base-id=b", "--dashboard-id=d", "--chart-id=c", "--config="+config)
		if err != nil {
			t.Fatal(err)
		}
		if len(caller.calls) != 1 || caller.calls[0].tool != "update_chart" {
			t.Fatalf("calls = %#v", caller.calls)
		}
	})

	t.Run("layout update reads before writing", func(t *testing.T) {
		caller := &aitableTestCaller{responses: []string{dashboard("1", true), `{"status":"success"}`}}
		err := runAitableCoverageCommand(t, caller, "chart", "update", "--base-id=b", "--dashboard-id=d", "--chart-id=c",
			"--config="+config, `--layout={"x":6,"y":0,"w":6,"h":4}`)
		if err != nil {
			t.Fatal(err)
		}
		if len(caller.calls) != 2 || caller.calls[0].tool != "get_dashboard" || caller.calls[1].tool != "update_chart" {
			t.Fatalf("calls = %#v", caller.calls)
		}
	})
}

func TestCrossPlatformCoverageAitableQueryValidationIsStructured(t *testing.T) {
	caller := &aitableTestCaller{}
	err := runAitableCoverageCommand(t, caller,
		"record", "query", "--base-id=b", "--table-id=t",
		`--filters={"operator":"and","operands":[{"operator":"or","operands":"bad"}]}`,
	)
	var structured *apperrors.Error
	if err == nil || !errors.As(err, &structured) || structured.Category != apperrors.CategoryValidation || len(caller.calls) != 0 {
		t.Fatalf("invalid query filters must be structured validation before MCP: err=%v calls=%#v", err, caller.calls)
	}
}

func TestCrossPlatformCoverageAitableViewCommandEdges(t *testing.T) {
	oldDeps, oldArgs, oldSleep := deps, os.Args, helperSleep
	t.Cleanup(func() { deps, os.Args, helperSleep = oldDeps, oldArgs, oldSleep })
	helperSleep = func(time.Duration) {}
	os.Args = []string{"dws", "aitable", "--yes"}

	type scenario struct {
		name     string
		viewType string
		args     []string
	}
	base := []string{"--base-id=b", "--table-id=t", "--view-id=view"}
	with := func(prefix []string, flags ...string) []string {
		out := append([]string(nil), prefix...)
		out = append(out, base...)
		return append(out, flags...)
	}
	scenarios := []scenario{
		{"get card unsupported", "Grid", with([]string{"view", "get", "card"})},
		{"get card", "Kanban", with([]string{"view", "get", "card"})},
		{"get timebar wrong type", "Grid", with([]string{"view", "get", "timebar"})},
		{"get timebar", "Gantt", with([]string{"view", "get", "timebar"})},
		{"get filter", "Grid", with([]string{"view", "get", "filter"})},
		{"update invalid config", "Grid", with([]string{"view", "update"}, `--config={"filter":1}`)},
		{"update normalized config", "Grid", with([]string{"view", "update"}, `--config={"filter":{"operator":"eq","operands":["f","v"]}}`)},
		{"card conflict", "Kanban", with([]string{"view", "update", "card"}, "--no-cover", "--cover-field-id=f")},
		{"card unsupported", "Grid", with([]string{"view", "update", "card"}, "--no-cover")},
		{"card no cover", "Kanban", with([]string{"view", "update", "card"}, "--no-cover", "--hidden-field-title", "--display-field-name")},
		{"card cover", "Gallery", with([]string{"view", "update", "card"}, "--cover-field-id=f", "--cover-mode=auto")},
		{"card invalid json", "Kanban", with([]string{"view", "update", "card"}, "--json=[]")},
		{"timebar wrong type", "Grid", with([]string{"view", "update", "timebar"}, "--start-field=f")},
		{"timebar invalid colors", "Gantt", with([]string{"view", "update", "timebar"}, "--color-configs={}")},
		{"timebar colors", "Gantt", with([]string{"view", "update", "timebar"}, "--color-configs=[]", "--official-holiday")},
		{"timebar invalid json", "Gantt", with([]string{"view", "update", "timebar"}, "--json=[]")},
		{"aggregate half pair", "Grid", with([]string{"view", "update", "aggregate"}, "--field-id=f")},
		{"aggregate typed clear", "Grid", with([]string{"view", "update", "aggregate"}, "--field-id=f", "--action=SUM", "--clear-field-id=x,y")},
		{"aggregate invalid json", "Grid", with([]string{"view", "update", "aggregate"}, "--json=[]")},
		{"width half pair", "Grid", with([]string{"view", "update", "field-widths"}, "--field-id=f")},
		{"width typed", "Grid", with([]string{"view", "update", "field-widths"}, "--field-id=f", "--width=120")},
		{"width invalid json", "Grid", with([]string{"view", "update", "field-widths"}, "--json=[]")},
		{"visible non-array", "Grid", with([]string{"view", "update", "visible-fields"}, "--json={}")},
		{"visible mixed array", "Grid", with([]string{"view", "update", "visible-fields"}, `--json=["f",1]`)},
		{"visible empty", "Grid", with([]string{"view", "update", "visible-fields"})},
		{"visible both", "Grid", with([]string{"view", "update", "visible-fields"}, "--field-ids=x", `--json=["f","g"]`)},
		{"filter missing json", "Grid", with([]string{"view", "update", "filter"})},
		{"filter invalid json", "Grid", with([]string{"view", "update", "filter"}, "--json={")},
		{"filter invalid shape", "Grid", with([]string{"view", "update", "filter"}, "--json=1")},
		{"filter valid object", "Grid", with([]string{"view", "update", "filter"}, `--json={"operator":"eq","operands":["f","v"]}`)},
		{"sort valid", "Grid", with([]string{"view", "update", "sort"}, `--json=[{"fieldId":"f","direction":"asc"}]`)},
		{"group valid", "Grid", with([]string{"view", "update", "group"}, `--json=[{"fieldId":"f","direction":"asc"}]`)},
		{"name missing base", "Grid", []string{"view", "update", "name", "--table-id=t", "--view-id=view", "--name=n"}},
		{"frozen negative", "Grid", with([]string{"view", "update", "frozen-cols"}, "--count=-1")},
		{"frozen missing base", "Grid", []string{"view", "update", "frozen-cols", "--table-id=t", "--view-id=view", "--count=1"}},
		{"row height invalid", "Grid", with([]string{"view", "update", "row-height"}, "--cell-height=0")},
		{"row height missing base", "Grid", []string{"view", "update", "row-height", "--table-id=t", "--view-id=view", "--cell-height=32"}},
		{"fill missing json", "Grid", with([]string{"view", "update", "fill-color-rule"})},
		{"fill invalid json", "Grid", with([]string{"view", "update", "fill-color-rule"}, "--json={")},
		{"fill non-array", "Grid", with([]string{"view", "update", "fill-color-rule"}, "--json={}")},
		{"fill valid", "Grid", with([]string{"view", "update", "fill-color-rule"}, "--json=[]")},
		{"fill missing base", "Grid", []string{"view", "update", "fill-color-rule", "--table-id=t", "--view-id=view", "--json=[]"}},
	}
	for _, item := range scenarios {
		t.Run(item.name, func(t *testing.T) {
			if err := runAitableCoverageCommand(t, &aitableCommandCoverageCaller{viewType: item.viewType}, item.args...); err != nil {
				t.Logf("command returned: %v", err)
			}
		})
	}

	// Exercise the shared view preflight's base-ID and transport-error exits.
	_ = runAitableCoverageCommand(t, &aitableCommandCoverageCaller{}, "view", "update", "visible-fields", "--table-id=t", "--view-id=view", "--field-ids=f")
	_ = runAitableCoverageCommand(t, &aitableCommandCoverageCaller{err: fmt.Errorf("transport")}, with([]string{"view", "update", "card"}, "--no-cover")...)
}

func TestCrossPlatformCoverageAitableDeleteCancellationEdges(t *testing.T) {
	oldDeps, oldArgs, oldStdin := deps, os.Args, os.Stdin
	t.Cleanup(func() { deps, os.Args, os.Stdin = oldDeps, oldArgs, oldStdin })
	os.Args = []string{"dws", "aitable"}
	input, err := os.CreateTemp(t.TempDir(), "answers")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = input.Close() })
	if _, err := input.WriteString(strings.Repeat("no\n", 20)); err != nil {
		t.Fatal(err)
	}
	if _, err := input.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	os.Stdin = input

	commands := [][]string{
		{"base", "delete", "--base-id=b"},
		{"table", "delete", "--base-id=b", "--table-id=t"},
		{"field", "delete", "--base-id=b", "--table-id=t", "--field-id=f"},
		{"record", "delete", "--base-id=b", "--table-id=t", "--record-ids=r"},
		{"view", "delete", "--base-id=b", "--table-id=t", "--view-id=v"},
		{"form", "delete", "--base-id=b", "--table-id=t", "--view-id=v"},
		{"workflow", "disable", "--base-id=b", "--workflow-id=w"},
		{"dashboard", "delete", "--base-id=b", "--dashboard-id=d"},
		{"chart", "delete", "--base-id=b", "--dashboard-id=d", "--chart-id=c"},
		{"advperm", "disable", "--base-id=b"},
		{"advperm", "role-delete", "--base-id=b", "--role-id=r"},
	}
	for _, args := range commands {
		_ = runAitableCoverageCommand(t, &aitableCommandCoverageCaller{}, args...)
	}
}

func TestCrossPlatformCoverageAitableViewFilterValidationAndReadBack(t *testing.T) {
	testseam.Swap(t, &aitableViewFilterReadbackSleep, func(time.Duration) {})
	oldArgs := os.Args
	t.Cleanup(func() { os.Args = oldArgs })
	os.Args = []string{"dws", "aitable"}
	filter := `[{"operator":"eq","operands":["fldA","x"]},{"operator":"any_of","operands":["fldMulti","A"]}]`
	fields := `{"data":{"fields":[{"fieldId":"fldA","type":"text"},{"fieldId":"fldB","type":"text"},{"fieldId":"fldMulti","type":"multipleSelect"},{"fieldId":"fldDate","type":"date"}]}}`
	readBack := `{"data":{"views":[{"viewId":"view","viewType":"Grid","filter":[{"operator":"eq","operands":["fldA","x"]},{"operator":"any_of","operands":["fldMulti","A"]}]}]}}`

	t.Run("flat leaf filters are written then exactly verified", func(t *testing.T) {
		caller := &aitableTestCaller{responses: []string{fields, `{"success":true}`, readBack}}
		err := runAitableCoverageCommand(t, caller, "view", "update", "filter", "--base-id=b", "--table-id=t", "--view-id=view", "--json="+filter)
		if err != nil || len(caller.calls) != 3 || caller.calls[0].tool != "get_fields" || caller.calls[1].tool != "update_view" || caller.calls[2].tool != "get_views" {
			t.Fatalf("verified view filter = err:%v calls:%#v", err, caller.calls)
		}
		config, _ := caller.calls[1].args["config"].(map[string]any)
		if _, ok := config["filter"].([]any); !ok {
			t.Fatalf("update_view filter encoding = %#v", caller.calls[1].args)
		}
	})

	t.Run("OR root is written then verified from canonical read-back", func(t *testing.T) {
		input := `[{"operator":"or","operands":[{"operator":"eq","operands":["fldA","x"]},{"operator":"eq","operands":["fldB","y"]}]}]`
		readBack := `{"data":{"views":[{"viewId":"view","viewType":"Grid","filter":{"operator":"or","operands":[{"operator":"eq","operands":["fldA","x"]},{"operator":"eq","operands":["fldB","y"]}]}}]}}`
		caller := &aitableTestCaller{responses: []string{fields, `{"success":true}`, readBack}}
		err := runAitableCoverageCommand(t, caller, "view", "update", "filter", "--base-id=b", "--table-id=t", "--view-id=view", "--json="+input)
		if err != nil || len(caller.calls) != 3 || caller.calls[1].tool != "update_view" || caller.calls[2].tool != "get_views" {
			t.Fatalf("OR filter verified = err:%v calls:%#v", err, caller.calls)
		}
		config, _ := caller.calls[1].args["config"].(map[string]any)
		filter, ok := config["filter"].([]any)
		if !ok || len(filter) != 1 {
			t.Fatalf("update_view OR encoding = %#v", caller.calls[1].args)
		}
		root, ok := filter[0].(map[string]any)
		operands, operandsOK := root["operands"].([]any)
		if !ok || root["operator"] != "or" || !operandsOK || len(operands) != 2 {
			t.Fatalf("update_view OR root = %#v", filter[0])
		}
	})

	t.Run("mixed nested logical groups fail closed before write", func(t *testing.T) {
		caller := &aitableTestCaller{}
		err := runAitableCoverageCommand(t, caller, "view", "update", "filter", "--base-id=b", "--table-id=t", "--view-id=view", `--json=[{"operator":"and","operands":[{"operator":"eq","operands":["fldA","x"]},{"operator":"or","operands":[{"operator":"eq","operands":["fldB","y"]}]}]}]`)
		if err == nil || !strings.Contains(err.Error(), "不支持嵌套逻辑组") || len(caller.calls) != 0 {
			t.Fatalf("nested logical filter fail-closed = err:%v calls:%#v", err, caller.calls)
		}
	})

	t.Run("group open conversation id uses normalized update response for verification", func(t *testing.T) {
		groupFields := `{"data":{"fields":[{"fieldId":"fldGroup","type":"group"}]}}`
		input := `[{"operator":"eq","operands":["fldGroup",{"openConversationId":"open-cid-1"}]}]`
		updateResponse := `{"status":"success","data":{"viewId":"view","filter":{"operator":"and","operands":[{"operator":"eq","operands":["fldGroup","cid-1"]}]}}}`
		readBack := `{"data":{"views":[{"viewId":"view","viewType":"Grid","filter":{"operator":"and","operands":[{"operator":"eq","operands":["fldGroup","cid-1"]}]}}]}}`
		caller := &aitableTestCaller{responses: []string{groupFields, updateResponse, readBack}}
		err := runAitableCoverageCommand(t, caller, "view", "update", "filter", "--base-id=b", "--table-id=t", "--view-id=view", "--json="+input)
		if err != nil || len(caller.calls) != 3 {
			t.Fatalf("group filter = err:%v calls:%#v", err, caller.calls)
		}
		config := caller.calls[1].args["config"].(map[string]any)
		leaf := config["filter"].([]any)[0].(map[string]any)
		if got := leaf["operands"].([]any)[1]; !reflect.DeepEqual(got, map[string]any{"openConversationId": "open-cid-1"}) {
			t.Fatalf("DWS converted group identifier before MCP: %#v", got)
		}
	})

	t.Run("date Scheme preserves operator-specific JSON scalar types", func(t *testing.T) {
		input := `[{"operator":"and","operands":[{"operator":"date_eq","operands":["fldDate",{"type":"relative","period":"month","offset":-1}]},{"operator":"from_now","operands":["fldDate",{"type":"relative","period":"day","offset":"-30"}]},{"operator":"date_eq","operands":["fldDate",{"type":"exact","timestamp":1786896000000}]}]}]`
		readBack := `{"data":{"views":[{"viewId":"view","viewType":"Grid","filter":{"operator":"and","operands":[{"operator":"date_eq","operands":["fldDate",{"type":"relative","period":"month","offset":-1}]},{"operator":"from_now","operands":["fldDate",{"type":"relative","period":"day","offset":"-30"}]},{"operator":"date_eq","operands":["fldDate",{"type":"exact","timestamp":1786896000000}]}]}}]}}`
		caller := &aitableTestCaller{responses: []string{fields, `{"success":true}`, readBack}}
		err := runAitableCoverageCommand(t, caller, "view", "update", "filter", "--base-id=b", "--table-id=t", "--view-id=view", "--json="+input)
		if err != nil || len(caller.calls) != 3 {
			t.Fatalf("date Scheme = err:%v calls:%#v", err, caller.calls)
		}
		config := caller.calls[1].args["config"].(map[string]any)
		root := config["filter"].([]any)[0].(map[string]any)
		conditions := root["operands"].([]any)
		relative := conditions[0].(map[string]any)["operands"].([]any)[1].(map[string]any)
		fromNow := conditions[1].(map[string]any)["operands"].([]any)[1].(map[string]any)
		exact := conditions[2].(map[string]any)["operands"].([]any)[1].(map[string]any)
		if _, ok := relative["offset"].(float64); !ok {
			t.Fatalf("date_eq relative offset type = %T, want JSON number", relative["offset"])
		}
		if _, ok := fromNow["offset"].(string); !ok {
			t.Fatalf("from_now offset type = %T, want JSON string", fromNow["offset"])
		}
		if _, ok := exact["timestamp"].(float64); !ok {
			t.Fatalf("date_eq exact timestamp type = %T, want JSON number", exact["timestamp"])
		}
	})

	t.Run("unknown field is rejected before write", func(t *testing.T) {
		caller := &aitableTestCaller{responses: []string{fields}}
		err := runAitableCoverageCommand(t, caller, "view", "update", "filter", "--base-id=b", "--table-id=t", "--view-id=view", `--json=[{"operator":"eq","operands":["missing","x"]}]`)
		if err == nil || !strings.Contains(err.Error(), "unknown fieldId") || len(caller.calls) != 1 {
			t.Fatalf("unknown filter field = err:%v calls:%#v", err, caller.calls)
		}
	})

	t.Run("eventual persisted and wrapper is retried then verified", func(t *testing.T) {
		input := `[{"operator":"any_of","operands":["fldMulti","A"]}]`
		stale := `{"data":{"views":[{"viewId":"view","viewType":"Grid","filter":{"operator":"and","operands":[]}}]}}`
		terminal := `{"data":{"views":[{"viewId":"view","viewType":"Grid","filter":{"operator":"and","operands":[{"operator":"any_of","operands":["fldMulti","A"]}]}}]}}`
		caller := &aitableTestCaller{responses: []string{fields, `{"success":true}`, stale, terminal}}
		err := runAitableCoverageCommand(t, caller, "view", "update", "filter", "--base-id=b", "--table-id=t", "--view-id=view", "--json="+input)
		if err != nil || len(caller.calls) != 4 || caller.calls[2].tool != "get_views" || caller.calls[3].tool != "get_views" {
			t.Fatalf("eventual wrapped filter = err:%v calls:%#v", err, caller.calls)
		}
	})

	t.Run("multi-select operator rejects text field", func(t *testing.T) {
		caller := &aitableTestCaller{responses: []string{fields}}
		err := runAitableCoverageCommand(t, caller, "view", "update", "filter", "--base-id=b", "--table-id=t", "--view-id=view", `--json=[{"operator":"any_of","operands":["fldA",["A"]]}]`)
		if err == nil || !strings.Contains(err.Error(), "requires a multipleSelect field") || len(caller.calls) != 1 {
			t.Fatalf("wrong filter field type = err:%v calls:%#v", err, caller.calls)
		}
	})

	t.Run("multi-select array fails closed before write", func(t *testing.T) {
		input := `[{"operator":"any_of","operands":["fldMulti",["A","B"]]}]`
		caller := &aitableTestCaller{responses: []string{fields}}
		err := runAitableCoverageCommand(t, caller, "view", "update", "filter", "--base-id=b", "--table-id=t", "--view-id=view", "--json="+input)
		if err == nil || !strings.Contains(err.Error(), "persisted view protocol") || len(caller.calls) != 1 || caller.calls[0].tool != "get_fields" {
			t.Fatalf("multi-select array fail-closed = err:%v calls:%#v", err, caller.calls)
		}
	})

	t.Run("multi-select invalid array value fails before write", func(t *testing.T) {
		input := `[{"operator":"any_of","operands":["fldMulti",["A",""]]}]`
		caller := &aitableTestCaller{responses: []string{fields}}
		err := runAitableCoverageCommand(t, caller, "view", "update", "filter", "--base-id=b", "--table-id=t", "--view-id=view", "--json="+input)
		if err == nil || !strings.Contains(err.Error(), "non-empty option-name") || len(caller.calls) != 1 {
			t.Fatalf("invalid multi-select array = err:%v calls:%#v", err, caller.calls)
		}
	})

	t.Run("date and system-time fields require date operators", func(t *testing.T) {
		fieldTypes := map[string]string{"date": "date", "created": "createdTime", "modified": "lastModifiedTime"}
		for fieldID := range fieldTypes {
			valid := []any{map[string]any{"operator": "date_eq", "operands": []any{fieldID, map[string]any{"type": "exact", "timestamp": int64(1786982400000)}}}}
			if err := validateAitableViewFilter(valid, fieldTypes); err != nil {
				t.Fatalf("date_eq for %s: %v", fieldID, err)
			}
			invalid := []any{map[string]any{"operator": "eq", "operands": []any{fieldID, "2026-08-18"}}}
			if err := validateAitableViewFilter(invalid, fieldTypes); err == nil || !strings.Contains(err.Error(), "invalid for") {
				t.Fatalf("eq for %s = %v, want date-operator error", fieldID, err)
			}
		}
	})

	t.Run("dry-run validates but performs no write or read-back", func(t *testing.T) {
		caller := &aitableTestCaller{responses: []string{fields}, dryRun: true}
		err := runAitableCoverageCommand(t, caller, "view", "update", "filter", "--base-id=b", "--table-id=t", "--view-id=view", "--json="+filter, "--dry-run")
		if err != nil || len(caller.calls) != 1 || caller.calls[0].tool != "get_fields" {
			t.Fatalf("view filter dry-run = err:%v calls:%#v", err, caller.calls)
		}
	})

	t.Run("read-back mismatch is not success", func(t *testing.T) {
		responses := []string{fields, `{"success":true}`}
		for range aitableViewFilterReadbackAttempts {
			responses = append(responses, `{"data":{"views":[{"viewId":"view","viewType":"Grid","filter":[]}]}}`)
		}
		caller := &aitableTestCaller{responses: responses}
		err := runAitableCoverageCommand(t, caller, "view", "update", "filter", "--base-id=b", "--table-id=t", "--view-id=view", "--json="+filter)
		if err == nil || !strings.Contains(err.Error(), "read-back mismatch") || len(caller.calls) != 2+aitableViewFilterReadbackAttempts {
			t.Fatalf("mismatched filter readback = err:%v calls:%#v", err, caller.calls)
		}
		requireViewFilterVerificationUnknown(t, err)
	})

	t.Run("person internal key is reported as executed verification unknown", func(t *testing.T) {
		personFields := `{"data":{"fields":[{"fieldId":"fldOwner","type":"user"}]}}`
		personFilter := `[{"operator":"eq","operands":["fldOwner",{"userId":"staff1","corpId":"ding1"}]}]`
		responses := []string{personFields, `{"success":true}`}
		for range aitableViewFilterReadbackAttempts {
			responses = append(responses, `{"data":{"views":[{"viewId":"view","viewType":"Grid","filter":{"operator":"and","operands":[{"operator":"eq","operands":["fldOwner","12345"]}]}}]}}`)
		}
		caller := &aitableTestCaller{responses: responses}
		err := runAitableCoverageCommand(t, caller, "view", "update", "filter", "--base-id=b", "--table-id=t", "--view-id=view", "--json="+personFilter)
		var typed *apperrors.Error
		if !errors.As(err, &typed) || typed.Reason != "view_filter_verification_unknown" {
			t.Fatalf("person readback error = %#v", err)
		}
		if typed.ExecutionStarted == nil || !*typed.ExecutionStarted || typed.Retryable || len(caller.calls) != 2+aitableViewFilterReadbackAttempts {
			t.Fatalf("person readback metadata = %#v, calls=%d", typed, len(caller.calls))
		}
		if typed.Details["status"] != "unknown" || typed.Details["executed"] != true || typed.Details["verified"] != false {
			t.Fatalf("person readback details = %#v", typed.Details)
		}
		if strings.Contains(fmt.Sprintf("%#v", typed.Details), "12345") {
			t.Fatalf("internal person key leaked in error details: %#v", typed.Details)
		}
	})
}

func TestCrossPlatformCoverageAitableViewConfigWritePathsLoadFieldCatalog(t *testing.T) {
	fields := `{"data":{"fields":[{"fieldId":"fldDate","type":"date"}]}}`
	config := `{"filter":[{"operator":"date_eq","operands":["fldDate",{"type":"relative","period":"day","offset":0}]}]}`
	for _, args := range [][]string{
		{"view", "create", "--base-id=b", "--table-id=t", "--view-type=Grid", "--config=" + config},
		{"view", "update", "--base-id=b", "--table-id=t", "--view-id=v", "--config=" + config},
	} {
		caller := &aitableTestCaller{responses: []string{fields, `{"status":"success"}`}}
		if err := runAitableCoverageCommand(t, caller, args...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if len(caller.calls) != 2 || caller.calls[0].tool != "get_fields" {
			t.Fatalf("%v calls = %#v", args, caller.calls)
		}
	}
}

func TestCrossPlatformCoverageAitableViewFilterFailureAndShapeEdges(t *testing.T) {
	testseam.Swap(t, &aitableViewFilterReadbackSleep, func(time.Duration) {})
	testseam.Protect(t, &os.Args)
	os.Args = []string{"dws", "aitable"}
	fields := `{"data":{"fields":[{"fieldId":"fldA","type":"text"}]}}`
	filter := `[{"operator":"eq","operands":["fldA","x"]}]`
	args := []string{"view", "update", "filter", "--base-id=b", "--table-id=t", "--view-id=view", "--json=" + filter}

	t.Run("logical root shape validation", func(t *testing.T) {
		cases := []struct {
			name  string
			input any
			want  string
		}{
			{name: "non-object condition", input: []any{"bad"}, want: "must be an object"},
			{name: "root is not sole element", input: []any{
				map[string]any{"operator": "or", "operands": []any{}},
				map[string]any{"operator": "eq", "operands": []any{"fldA", "x"}},
			}, want: "唯一元素"},
			{name: "root operands are not an array", input: []any{
				map[string]any{"operator": "or", "operands": "bad"},
			}, want: "必须是叶子条件数组"},
			{name: "root operand is not an object", input: []any{
				map[string]any{"operator": "or", "operands": []any{"bad"}},
			}, want: "必须是叶子条件对象"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if _, _, err := normalizeAitableViewUpdateFilter(tc.input); err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("normalize filter error = %v, want %q", err, tc.want)
				}
			})
		}
	})

	t.Run("canonical single leaf object uses implicit AND", func(t *testing.T) {
		leaf := map[string]any{"operator": "eq", "operands": []any{"fldA", "x"}}
		root, ok := canonicalAitableViewFilter(leaf)
		operands, operandsOK := root["operands"].([]any)
		if !ok || root["operator"] != "and" || !operandsOK || len(operands) != 1 {
			t.Fatalf("canonical leaf = %#v, %v", root, ok)
		}
		wrappedLeaf, wrappedOK := operands[0].(map[string]any)
		if !wrappedOK || wrappedLeaf["operator"] != "eq" {
			t.Fatalf("canonical wrapped leaf = %#v", operands[0])
		}
	})

	t.Run("update transport error", func(t *testing.T) {
		caller := &aitableTestCaller{responses: []string{fields}, errors: []error{nil, context.Canceled}}
		if err := runAitableCoverageCommand(t, caller, args...); err == nil || !strings.Contains(err.Error(), context.Canceled.Error()) || len(caller.calls) != 2 {
			t.Fatalf("update error = %v, calls=%#v", err, caller.calls)
		}
	})

	t.Run("readback transport errors exhaust", func(t *testing.T) {
		errs := []error{nil, nil}
		for range aitableViewFilterReadbackAttempts {
			errs = append(errs, context.DeadlineExceeded)
		}
		caller := &aitableTestCaller{responses: []string{fields, `{"success":true}`}, errors: errs}
		err := runAitableCoverageCommand(t, caller, args...)
		if err == nil || len(caller.calls) != 2+aitableViewFilterReadbackAttempts {
			t.Fatalf("readback errors = %v, calls=%d", err, len(caller.calls))
		}
		requireViewFilterVerificationUnknown(t, err)
	})

	t.Run("readback wrong identity exhausts", func(t *testing.T) {
		responses := []string{fields, `{"success":true}`}
		for range aitableViewFilterReadbackAttempts {
			responses = append(responses, `{"data":{"views":[{"viewId":"other","filter":[]}]}}`)
		}
		caller := &aitableTestCaller{responses: responses}
		err := runAitableCoverageCommand(t, caller, args...)
		if err == nil || !strings.Contains(err.Error(), "returned viewId") {
			t.Fatalf("wrong readback identity = %v", err)
		}
		requireViewFilterVerificationUnknown(t, err)
	})

	loadCases := []struct {
		name      string
		response  string
		callErr   error
		wantError string
	}{
		{name: "transport", callErr: context.Canceled, wantError: "context canceled"},
		{name: "invalid json", response: `{`, wantError: "not valid JSON"},
		{name: "missing collection", response: `{}`, wantError: "missing the fields collection"},
		{name: "missing identity", response: `{"fields":[{"type":"text"}]}`, wantError: "missing fieldId or type"},
	}
	for _, tc := range loadCases {
		t.Run("load fields "+tc.name, func(t *testing.T) {
			caller := &aitableTestCaller{responses: []string{tc.response}, errors: []error{tc.callErr}}
			installAitableDeps(t, caller)
			if _, err := loadAitableFieldTypes(context.Background(), "b", "t"); err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("load fields error = %v, want %q", err, tc.wantError)
			}
		})
	}
	t.Run("load legacy field keys", func(t *testing.T) {
		caller := &aitableTestCaller{responses: []string{`{"fieldList":[{"id":"legacy","fieldType":"text"}]}`}}
		installAitableDeps(t, caller)
		got, err := loadAitableFieldTypes(context.Background(), "b", "t")
		if err != nil || got["legacy"] != "text" {
			t.Fatalf("legacy field keys = %#v, %v", got, err)
		}
	})

	if _, ok := findAitableObjectList(map[string]any{"fields": "bad"}, "fields"); ok {
		t.Fatal("scalar fields collection must fail")
	}
	if _, ok := findAitableObjectList(map[string]any{"fields": []any{"bad"}}, "fields"); ok {
		t.Fatal("scalar field item must fail")
	}
	if got, ok := findAitableObjectList([]any{"skip", map[string]any{"nested": map[string]any{"fields": []any{map[string]any{"fieldId": "f"}}}}}, "fields"); !ok || len(got) != 1 {
		t.Fatalf("recursive fields = %#v, %v", got, ok)
	}
	if got, ok := findAitableObjectList(map[string]any{
		"fieldList": []any{map[string]any{"fieldId": "legacy"}},
		"fields":    []any{map[string]any{"fieldId": "canonical"}},
	}, "fields", "fieldList"); !ok || len(got) != 1 || got[0]["fieldId"] != "canonical" {
		t.Fatalf("declared collection priority = %#v, %v", got, ok)
	}

	invalidFilters := []struct {
		filter []any
		want   string
	}{
		{filter: []any{"bad"}, want: "must be an object"},
		{filter: []any{map[string]any{"operator": "bogus", "operands": []any{}}}, want: "unsupported operator"},
		{filter: []any{map[string]any{"operator": "eq", "operands": "bad"}}, want: "requires an operands array"},
		{filter: []any{map[string]any{"operator": "and", "operands": []any{}}}, want: "at least one condition"},
		{filter: []any{map[string]any{"operator": "and", "operands": []any{map[string]any{"operator": "or", "operands": []any{map[string]any{"operator": "eq", "operands": []any{"f", "x"}}}}}}}, want: "nested boolean"},
		{filter: []any{map[string]any{"operator": "or", "operands": []any{map[string]any{"operator": "eq", "operands": []any{"f", "x"}}}}, map[string]any{"operator": "eq", "operands": []any{"f", "y"}}}, want: "single top-level"},
		{filter: []any{map[string]any{"operator": "exist", "operands": []any{"f", "extra"}}}, want: "requires 1 operands"},
		{filter: []any{map[string]any{"operator": "eq", "operands": []any{1, "x"}}}, want: "requires a fieldId"},
		{filter: []any{map[string]any{"operator": "any_of", "operands": []any{"multi", 1}}}, want: "one option-name string"},
		{filter: []any{map[string]any{"operator": "date_eq", "operands": []any{"date", "2026-08-18"}}}, want: "structured date Scheme"},
		{filter: []any{map[string]any{"operator": "date_eq", "operands": []any{"date", map[string]any{"type": "relative", "period": "month", "offset": "-1"}}}}, want: "JSON integer number"},
		{filter: []any{map[string]any{"operator": "date_eq", "operands": []any{"date", map[string]any{"type": "exact", "timestamp": "1786982400000"}}}}, want: "Unix-millisecond JSON integer"},
		{filter: []any{map[string]any{"operator": "from_now", "operands": []any{"date", map[string]any{"type": "relative", "period": "day", "offset": -30}}}}, want: "JSON string"},
		{filter: []any{map[string]any{"operator": "from_now", "operands": []any{"date", map[string]any{"type": "relative", "period": "month", "offset": "-1"}}}}, want: "period must be day"},
		{filter: []any{map[string]any{"operator": "date_eq", "operands": []any{"f", map[string]any{"type": "relative", "period": "day", "offset": 0}}}}, want: "requires a date"},
	}
	for _, tc := range invalidFilters {
		if err := validateAitableViewFilter(tc.filter, map[string]string{"f": "text", "multi": "multipleSelect", "date": "date"}); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("validate filter %#v = %v, want %q", tc.filter, err, tc.want)
		}
	}
	if err := validateAitableMultiSelectOptionNames(nil); err == nil {
		t.Fatal("empty any_of array must fail")
	}
	if err := validateAitableMultiSelectOptionNames([]any{"ok", 1}); err == nil {
		t.Fatal("non-string any_of option must fail")
	}
	if err := validateAitableMultiSelectOptionNames([]any{"first", " second "}); err != nil {
		t.Fatalf("valid any_of option names = %v", err)
	}
	if got := compactJSON(make(chan int)); !strings.HasPrefix(got, "(chan int)") {
		t.Fatalf("compactJSON fallback = %q", got)
	}
	if persistedViewFilterMatches("bad", nil) || persistedViewFilterMatches(map[string]any{"operator": "or"}, nil) {
		t.Fatal("invalid persisted wrapper must not match")
	}
	explicit := []any{map[string]any{"operator": "or", "operands": []any{map[string]any{"operator": "eq", "operands": []any{"f", "x"}}}}}
	if !persistedViewFilterMatches(explicit[0], explicit) {
		t.Fatal("explicit persisted logical root should match its singleton-array request")
	}
}

func requireViewFilterVerificationUnknown(t *testing.T, err error) {
	t.Helper()
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != "view_filter_verification_unknown" || typed.Retryable {
		t.Fatalf("view filter verification error = %#v", err)
	}
	if typed.ExecutionStarted == nil || !*typed.ExecutionStarted || typed.Details["status"] != "unknown" || typed.Details["verified"] != false {
		t.Fatalf("view filter verification metadata = %#v", typed)
	}
}

func TestCrossPlatformCoverageAitableSnapshotThinCommands(t *testing.T) {
	testseam.Swap(t, &deps, nil)
	const token = "123e4567-e89b-42d3-a456-426614174000"
	tests := []struct {
		name  string
		tool  string
		args  []string
		check func(*testing.T, map[string]any)
	}{
		{
			name: "run ai field", tool: "run_ai_field",
			args: []string{"field", "run-ai", "--base-id=b", "--table-id=t", "--field-ids=f1,f2", "--record-ids=r1,r2"},
			check: func(t *testing.T, args map[string]any) {
				if got := args["fieldIds"].([]string); len(got) != 2 || got[1] != "f2" {
					t.Fatalf("fieldIds = %#v", got)
				}
			},
		},
		{
			name: "query record ids", tool: "query_record_ids",
			args: []string{"record", "ids", "--base-id=b", "--table-id=t", "--limit=25", "--cursor=next"},
			check: func(t *testing.T, args map[string]any) {
				if args["limit"] != 25 || args["cursor"] != "next" {
					t.Fatalf("paging args = %#v", args)
				}
			},
		},
		{
			name: "create sub records", tool: "create_sub_records",
			args: []string{"record", "create-sub", "--base-id=b", "--table-id=t", "--parent-record-id=parent", `--records=[{"cells":{"f":"v"}}]`, "--view-id=v", "--client-token=" + token},
			check: func(t *testing.T, args map[string]any) {
				if args["parentRecordId"] != "parent" || args["viewId"] != "v" || args["clientToken"] != token {
					t.Fatalf("create-sub args = %#v", args)
				}
			},
		},
		{
			name: "submit form", tool: "submit_form",
			args: []string{"form", "submit", "--base-id=b", "--table-id=t", "--view-id=v", `--value={"f":"v"}`},
			check: func(t *testing.T, args map[string]any) {
				if value, ok := args["value"].(string); !ok || value != `{"f":"v"}` {
					t.Fatalf("form value = %#v", args["value"])
				}
			},
		},
		{
			name: "remove attachments", tool: "remove_attachments",
			args: []string{"attachment", "remove", "--base-id=b", "--table-id=t", "--record-id=r", "--field-id=f", "--resource-ids=res1,res2", "--yes"},
			check: func(t *testing.T, args map[string]any) {
				if _, exists := args["confirm"]; exists {
					t.Fatalf("remove_attachments snapshot has no confirm property: %#v", args)
				}
			},
		},
		{
			name: "base create workspace id", tool: "create_base",
			args: []string{"base", "create", "--name=proj", "--workspace-id=ws-1"},
			check: func(t *testing.T, args map[string]any) {
				if args["baseName"] != "proj" || args["workspaceId"] != "ws-1" {
					t.Fatalf("create_base args = %#v", args)
				}
			},
		},
		{
			name: "table create description", tool: "create_table",
			args: []string{"table", "create", "--base-id=b", "--name=tbl", "--fields=[]", "--description=备注说明"},
			check: func(t *testing.T, args map[string]any) {
				if args["tableName"] != "tbl" || args["description"] != "备注说明" {
					t.Fatalf("create_table args = %#v", args)
				}
			},
		},
		{
			name: "import upload table names", tool: "prepare_import_upload",
			args: []string{"import", "upload", "--base-id=b", "--file-name=data.xlsx", "--file-size=1024", "--table-names=Sheet1,Sheet2"},
			check: func(t *testing.T, args map[string]any) {
				names, ok := args["tableNames"].([]string)
				if !ok || len(names) != 2 || names[0] != "Sheet1" || names[1] != "Sheet2" {
					t.Fatalf("prepare_import_upload tableNames = %#v", args["tableNames"])
				}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			caller := &aitableTestCaller{}
			if err := runAitableCoverageCommand(t, caller, tc.args...); err != nil {
				t.Fatalf("execute: %v", err)
			}
			if len(caller.calls) != 1 {
				t.Fatalf("calls = %#v", caller.calls)
			}
			call := caller.calls[0]
			if call.server == "aitable-helper" || call.tool != tc.tool {
				t.Fatalf("call = %#v, want public aitable/%s", call, tc.tool)
			}
			tc.check(t, call.args)
		})
	}
}

func TestCrossPlatformCoverageAitableRecordUpsertClientTokenBranches(t *testing.T) {
	const records = `[{"cells":{"f":"v"}}]`
	tests := []struct {
		name       string
		clientArg  string
		wantToken  string
		wantAbsent bool
		wantError  string
	}{
		{
			name:      "provided token is preserved in MCP arguments",
			clientArg: "--client-token=123e4567-e89b-42d3-a456-426614174000",
			wantToken: "123e4567-e89b-42d3-a456-426614174000",
		},
		{
			name:       "omitted token is omitted from MCP arguments",
			wantAbsent: true,
		},
		{
			name:      "invalid token is rejected before MCP call",
			clientArg: "--client-token=not-a-uuid",
			wantError: "--client-token: client-token 必须是合法的 UUID v4",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			caller := &aitableTestCaller{}
			args := []string{"record", "upsert", "--base-id=b", "--table-id=t", "--records=" + records}
			if tc.clientArg != "" {
				args = append(args, tc.clientArg)
			}
			err := runAitableCoverageCommand(t, caller, args...)
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Fatalf("error = %v, want substring %q", err, tc.wantError)
				}
				if len(caller.calls) != 0 {
					t.Fatalf("invalid token reached MCP: %#v", caller.calls)
				}
				return
			}
			if err != nil {
				t.Fatalf("execute: %v", err)
			}
			if len(caller.calls) != 1 {
				t.Fatalf("calls = %#v", caller.calls)
			}
			if caller.calls[0].server != "aitable-helper" || caller.calls[0].tool != "record_upsert" {
				t.Fatalf("call = %#v, want aitable-helper/record_upsert", caller.calls[0])
			}
			got, exists := caller.calls[0].args["clientToken"]
			if tc.wantToken != "" && got != tc.wantToken {
				t.Fatalf("clientToken = %#v, want %q", got, tc.wantToken)
			}
			if exists != !tc.wantAbsent {
				t.Fatalf("clientToken presence = %v, args = %#v", exists, caller.calls[0].args)
			}
		})
	}
}

func TestCrossPlatformCoverageAnnotateViewUpdateError(t *testing.T) {
	if got := AnnotateViewUpdateError(nil); got != nil {
		t.Fatalf("nil input must stay nil, got %#v", got)
	}
	unrelated := apperrors.NewAPI("boom", apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: "PERMISSION_DENIED"}))
	if got := AnnotateViewUpdateError(unrelated); got != error(unrelated) {
		t.Fatalf("unrelated error must pass through unchanged, got %#v", got)
	}
	matched := apperrors.NewAPI("update rejected", apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: "INVALID_UPDATE_VIEW_REQUEST"}))
	var cli *CLIError
	if !errors.As(AnnotateViewUpdateError(matched), &cli) {
		t.Fatalf("matched error was not annotated: %#v", matched)
	}
	if cli.ServerCode != "INVALID_UPDATE_VIEW_REQUEST" || strings.TrimSpace(cli.Suggestion) == "" {
		t.Fatalf("annotated error missing code/suggestion: %#v", cli)
	}
}

func TestCrossPlatformCoverageAitableHelperOptionalPassthroughs(t *testing.T) {
	testseam.Swap(t, &deps, nil)
	const token = "123e4567-e89b-42d3-a456-426614174000"
	tests := []struct {
		name  string
		tool  string
		args  []string
		check func(*testing.T, map[string]any)
	}{
		{
			name: "record upsert client token", tool: "record_upsert",
			args: []string{"record", "upsert", "--base-id=b", "--table-id=t", `--records=[{"cells":{"f":"v"}}]`, "--client-token=" + token},
			check: func(t *testing.T, args map[string]any) {
				if args["clientToken"] != token {
					t.Fatalf("record_upsert clientToken = %#v", args["clientToken"])
				}
			},
		},
		{
			name: "dashboard arrange is app mode", tool: "align_dashboard",
			args: []string{"dashboard", "arrange", "--base-id=b", "--dashboard-id=d", "--is-app-mode=true"},
			check: func(t *testing.T, args map[string]any) {
				if args["isAppMode"] != true {
					t.Fatalf("align_dashboard isAppMode = %#v", args["isAppMode"])
				}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			caller := &aitableTestCaller{}
			if err := runAitableCoverageCommand(t, caller, tc.args...); err != nil {
				t.Fatalf("execute: %v", err)
			}
			if len(caller.calls) != 1 {
				t.Fatalf("calls = %#v", caller.calls)
			}
			call := caller.calls[0]
			if call.server != "aitable-helper" || call.tool != tc.tool {
				t.Fatalf("call = %#v, want aitable-helper/%s", call, tc.tool)
			}
			tc.check(t, call.args)
		})
	}
}

func TestCrossPlatformCoverageAitableSnapshotThinCommandsFailClosed(t *testing.T) {
	testseam.Swap(t, &deps, nil)
	for _, tc := range []struct {
		name string
		args []string
	}{
		{name: "invalid create token", args: []string{"record", "create", "--base-id=b", "--table-id=t", `--records=[{"cells":{}}]`, "--client-token=not-a-uuid"}},
		{name: "table field name exceeds utf16 limit", args: []string{"table", "create", "--base-id=b", "--name=t", `--fields=[{"fieldName":"` + strings.Repeat("😀", 76) + `","type":"text"}]`}},
		{name: "field update rejects blank name", args: []string{"field", "update", "--base-id=b", "--table-id=t", "--field-id=f", "--name= "}},
		{name: "invalid sub record cells", args: []string{"record", "create-sub", "--base-id=b", "--table-id=t", "--parent-record-id=p", `--records=[{}]`}},
		{name: "attachment scope required", args: []string{"attachment", "remove", "--base-id=b", "--table-id=t", "--record-id=r", "--yes"}},
		{name: "form value object required", args: []string{"form", "submit", "--base-id=b", "--table-id=t", "--view-id=v", `--value=[]`}},
		{name: "record ids max limit", args: []string{"record", "ids", "--base-id=b", "--table-id=t", "--limit=101"}},
		{name: "nested view filter", args: []string{"view", "create", "--base-id=b", "--table-id=t", "--view-type=Grid", `--config={"filter":{"operator":"and","operands":[{"operator":"or","operands":[{"operator":"eq","operands":["f","x"]}]}]}}`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &aitableTestCaller{}
			if err := runAitableCoverageCommand(t, caller, tc.args...); err == nil {
				t.Fatal("expected validation error")
			}
			if len(caller.calls) != 0 {
				t.Fatalf("invalid input reached MCP: %#v", caller.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageAitableAtomicDeletesPassServiceConfirmation(t *testing.T) {
	testseam.Swap(t, &deps, nil)
	tests := []struct {
		tool string
		args []string
	}{
		{tool: "delete_base", args: []string{"base", "delete", "--base-id=b", "--yes"}},
		{tool: "delete_table", args: []string{"table", "delete", "--base-id=b", "--table-id=t", "--yes"}},
		{tool: "delete_field", args: []string{"field", "delete", "--base-id=b", "--table-id=t", "--field-id=f", "--yes"}},
		{tool: "delete_records", args: []string{"record", "delete", "--base-id=b", "--table-id=t", "--record-ids=r", "--yes"}},
		{tool: "delete_view", args: []string{"view", "delete", "--base-id=b", "--table-id=t", "--view-id=v", "--yes"}},
		{tool: "delete_dashboard", args: []string{"dashboard", "delete", "--base-id=b", "--dashboard-id=d", "--yes"}},
		{tool: "delete_chart", args: []string{"chart", "delete", "--base-id=b", "--dashboard-id=d", "--chart-id=c", "--yes"}},
	}
	for _, tc := range tests {
		t.Run(tc.tool, func(t *testing.T) {
			caller := &aitableTestCaller{}
			if err := runAitableCoverageCommand(t, caller, tc.args...); err != nil {
				t.Fatalf("execute: %v", err)
			}
			if len(caller.calls) != 1 || caller.calls[0].tool != tc.tool {
				t.Fatalf("calls = %#v", caller.calls)
			}
			if confirm, ok := caller.calls[0].args["confirm"].(bool); !ok || !confirm {
				t.Fatalf("%s confirm = %#v", tc.tool, caller.calls[0].args["confirm"])
			}
		})
	}
}

func TestCrossPlatformCoverageAitableHistoricalHelperRouting(t *testing.T) {
	caller := &aitableTestCaller{}
	installAitableDeps(t, caller)
	if err := callAitableHelperToolContext(context.Background(), "list_form_views", map[string]any{"baseId": "b", "tableId": "t"}); err != nil {
		t.Fatal(err)
	}
	if err := callAitableHelperToolContext(context.Background(), "get_cell_doc", map[string]any{"baseId": "b", "tableId": "t", "recordId": "r"}); err != nil {
		t.Fatal(err)
	}
	if err := callAitableHelperToolContext(context.Background(), "create_cell_doc", map[string]any{"baseId": "b", "tableId": "t", "fieldId": "f", "recordId": "r"}); err != nil {
		t.Fatal(err)
	}
	if len(caller.calls) != 3 || caller.calls[0].server != "aitable-helper" || caller.calls[1].server != "aitable-helper" || caller.calls[2].server != "aitable-helper" {
		t.Fatalf("routing calls = %#v", caller.calls)
	}
}

func TestCrossPlatformCoverageAitableStrictJSONFailsBeforeMCP(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{name: "record sort", args: []string{"record", "query", "--base-id=b", "--table-id=t", "--sort={"}},
		{name: "record sort null", args: []string{"record", "query", "--base-id=b", "--table-id=t", "--sort=null"}},
		{name: "field config", args: []string{"field", "update", "--base-id=b", "--table-id=t", "--field-id=f", "--config=[]"}},
		{name: "field ai config", args: []string{"field", "update", "--base-id=b", "--table-id=t", "--field-id=f", "--ai-config={"}},
		{name: "view description", args: []string{"view", "create", "--base-id=b", "--table-id=t", "--view-type=Grid", "--desc=[]"}},
		{name: "dashboard config", args: []string{"dashboard", "update", "--base-id=b", "--dashboard-id=d", "--config=[]"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			caller := &aitableTestCaller{}
			if err := runAitableCoverageCommand(t, caller, tc.args...); err == nil {
				t.Fatal("invalid JSON unexpectedly succeeded")
			}
			if len(caller.calls) != 0 {
				t.Fatalf("invalid JSON made MCP calls: %#v", caller.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageAitablePublicFormAndViewTools(t *testing.T) {
	t.Run("create form uses dedicated public tool", func(t *testing.T) {
		caller := &aitableTestCaller{}
		err := runAitableCoverageCommand(t, caller,
			"form", "create", "--base-id=b", "--table-id=t", "--name=问卷",
			"--description=说明", "--allow-many-times=false", "--submit-message=已提交")
		if err != nil {
			t.Fatalf("form create: %v", err)
		}
		if len(caller.calls) != 1 || caller.calls[0].tool != "create_form_view" {
			t.Fatalf("form create calls = %#v", caller.calls)
		}
		args := caller.calls[0].args
		if args["name"] != "问卷" || args["description"] != "说明" || args["allowManyTimes"] != false || args["submitMessage"] != "已提交" {
			t.Fatalf("form create args = %#v", args)
		}
		if _, exists := args["viewType"]; exists {
			t.Fatalf("form create leaked create_view args = %#v", args)
		}
	})

	t.Run("hidden fields uses public projection", func(t *testing.T) {
		caller := &aitableTestCaller{}
		if err := runAitableCoverageCommand(t, caller, "view", "get", "hidden-fields", "--base-id=b", "--table-id=t", "--view-id=v"); err != nil {
			t.Fatalf("hidden fields: %v", err)
		}
		if len(caller.calls) != 1 || caller.calls[0].tool != "get_hidden_fields_of_view" || caller.calls[0].args["viewId"] != "v" {
			t.Fatalf("hidden fields calls = %#v", caller.calls)
		}
	})

	t.Run("primary doc create uses public tool and optional parameters", func(t *testing.T) {
		caller := &aitableTestCaller{}
		if err := runAitableCoverageCommand(t, caller, "record", "primary-doc-create", "--base-id=b", "--table-id=t", "--field-id=f", "--record-id=r", "--doc-name=文档", "--template-doc-id=tpl"); err != nil {
			t.Fatalf("primary doc create: %v", err)
		}
		if len(caller.calls) != 1 || caller.calls[0].tool != "create_cell_doc" || caller.calls[0].args["docName"] != "文档" || caller.calls[0].args["templateDocId"] != "tpl" {
			t.Fatalf("primary doc create calls = %#v", caller.calls)
		}
	})

	t.Run("notification channels may use downstream defaults", func(t *testing.T) {
		caller := &aitableTestCaller{}
		if err := runAitableCoverageCommand(t, caller, "form", "share", "notify", "--base-id=b", "--table-id=t", "--view-id=v", "--recipients=u", "--yes"); err != nil {
			t.Fatalf("form notify with default channels: %v", err)
		}
		if len(caller.calls) != 1 || caller.calls[0].tool != "notify_share_form_recipients" {
			t.Fatalf("form notify calls = %#v", caller.calls)
		}
		for _, key := range []string{"enableSendChat", "enableSendCardByDingDoc", "enableSendTodoTask", "enableSendWorkNotice"} {
			if _, exists := caller.calls[0].args[key]; exists {
				t.Fatalf("default channel %s should be omitted: %#v", key, caller.calls[0].args)
			}
		}
	})
}

func TestCrossPlatformCoverageAitableDestructiveAndNotificationGates(t *testing.T) {
	tests := []struct {
		name string
		tool string
		args []string
	}{
		{name: "section delete", tool: "delete_section", args: []string{"section", "delete", "--base-id=b", "--section-id=s"}},
		{name: "form question delete", tool: "delete_field", args: []string{"form", "questions", "delete", "--base-id=b", "--table-id=t", "--field-id=f"}},
		{name: "form notification", tool: "notify_share_form_recipients", args: []string{"form", "share", "notify", "--base-id=b", "--table-id=t", "--view-id=v", "--recipients=u1,u1,u2", "--send-chat=true"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			withoutYes := &aitableTestCaller{}
			if err := runAitableCoverageCommand(t, withoutYes, tc.args...); err == nil {
				t.Fatal("command without --yes unexpectedly succeeded")
			}
			if len(withoutYes.calls) != 0 {
				t.Fatalf("command without --yes made calls: %#v", withoutYes.calls)
			}

			withYes := &aitableTestCaller{}
			args := append(append([]string(nil), tc.args...), "--yes")
			if err := runAitableCoverageCommand(t, withYes, args...); err != nil {
				t.Fatalf("command with --yes: %v", err)
			}
			if len(withYes.calls) != 1 || withYes.calls[0].tool != tc.tool {
				t.Fatalf("command calls = %#v", withYes.calls)
			}
			if tc.tool == "notify_share_form_recipients" {
				recipients, ok := withYes.calls[0].args["recipients"].([]string)
				if !ok || len(recipients) != 2 || recipients[0] != "u1" || recipients[1] != "u2" {
					t.Fatalf("deduplicated recipients = %#v", withYes.calls[0].args["recipients"])
				}
			}
		})
	}
}

func TestCrossPlatformCoverageAitableRejectsEmptyCreatesBeforeDispatch(t *testing.T) {
	testseam.Swap(t, &deps, nil)
	const mixed = `--records=[{"cells":{"n":0}},{"cells":{"计数":null}}]`
	for _, tc := range []struct {
		command string
		args    []string
		index   string
	}{
		{"create", []string{mixed}, "records[1].cells"},
		{"create", []string{`--cells={"x":null}`}, "records[0].cells"},
		{"create-sub", []string{"--parent-record-id=p", mixed}, "records[1].cells"},
		{"upsert", []string{`--records=[{"recordId":"r","cells":{"f":null}},{"cells":{"n":null}}]`}, "records[1].cells"},
		{"upsert", []string{`--records=[{"id":0,"cells":{"n":1}}]`}, "records[0].id"},
		{"upsert", []string{`--records=[{"record_id":42,"cells":{"n":1}}]`}, "records[0].record_id"},
	} {
		t.Run(tc.command, func(t *testing.T) {
			caller := &aitableTestCaller{}
			args := append([]string{"record", tc.command, "--base-id=b", "--table-id=t"}, tc.args...)
			err := runAitableCoverageCommand(t, caller, args...)
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.ExitCode() != 3 || !strings.Contains(err.Error(), tc.index) || len(caller.calls) != 0 {
				t.Fatalf("expected local validation at %s, err=%v calls=%v", tc.index, err, caller.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageCreateSubPartialReceipt(t *testing.T) {
	testseam.Swap(t, &os.Args, []string{"dws", "aitable"})
	testseam.Swap(t, &deps, nil)
	caller := &aitableTestCaller{responses: []string{`{"status":"error","error":{
		"code":"ENSURE_HIERARCHY_FIELD_ERROR","message":"private","retryable":false,
		"details":{"baseId":"b","tableId":"t","mutationSubmitted":true,"writeOutcome":"PARTIALLY_COMPLETED",
		"cells":{"title":"private"},"clientToken":"private","reconcileTool":"get_record_write_result"}}}`}}
	err := runAitableCoverageCommand(t, caller, "record", "create-sub", "--base-id=b", "--table-id=t",
		"--parent-record-id=p", `--records=[{"cells":{"f":"v"}}]`)
	var typed *apperrors.Error
	want := map[string]any{"baseId": "b", "tableId": "t", "mutationSubmitted": true, "writeOutcome": "PARTIALLY_COMPLETED"}
	if !errors.As(err, &typed) || typed.ExitCode() != 1 || typed.Reason != "ENSURE_HIERARCHY_FIELD_ERROR" ||
		!typed.RetryableSet || typed.Retryable || typed.ExecutionStarted == nil || !*typed.ExecutionStarted ||
		!reflect.DeepEqual(typed.Details, want) || !strings.Contains(typed.Message, "选项") || !strings.Contains(typed.Hint, "禁止自动重试") || !strings.Contains(typed.Hint, "原 token 或新 token") ||
		len(caller.calls) != 1 || caller.calls[0].tool != "create_sub_records" {
		t.Fatalf("unexpected receipt or replay: %#v calls=%v", err, caller.calls)
	}
}
