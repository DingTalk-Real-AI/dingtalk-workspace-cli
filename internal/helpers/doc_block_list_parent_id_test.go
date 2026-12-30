package helpers

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
)

func executeDocBlockListCommand(t *testing.T, caller *docReadScopeCaller, args ...string) (*bytes.Buffer, error) {
	t.Helper()
	output := installDocReadScopeCaller(t, caller)
	root := newDocCommand()
	root.SetOut(output)
	root.SilenceErrors = true
	root.SilenceUsage = true
	root.SetArgs(args)
	return output, corecmd.ExecuteForTest(root)
}

// D7WE-1665: --parent-id must reach list_document_blocks as parentId exactly
// when set, and the default request must stay byte-identical to the legacy one.
func TestCrossPlatformCoverageDocBlockListParentIDRequests(t *testing.T) {
	t.Setenv("DINGTALK_AGENT", "")
	for _, tc := range []struct {
		name string
		args []string
		want map[string]any
	}{
		{"default unchanged", []string{"block", "list", "--node", "n"}, map[string]any{"nodeId": "n"}},
		{"parent only", []string{"block", "list", "--node", "n", "--parent-id", "tbl-1"}, map[string]any{"nodeId": "n", "parentId": "tbl-1"}},
		{"parent with element", []string{"block", "list", "--node", "n", "--parent-id", "tr-1", "--content-format", "element"}, map[string]any{"nodeId": "n", "parentId": "tr-1", "format": "element"}},
		{"parent with filters", []string{"block", "list", "--node", "n", "--parent-id", "tc-1", "--block-type", "paragraph", "--start-index", "0", "--end-index", "5"}, map[string]any{"nodeId": "n", "parentId": "tc-1", "blockType": "paragraph", "startIndex": 0, "endIndex": 5}},
		{"empty parent omitted", []string{"block", "list", "--node", "n", "--parent-id", ""}, map[string]any{"nodeId": "n"}},
		{"block-id still works", []string{"block", "list", "--node", "n", "--block-id", "b-1", "--content-format", "jsonml"}, map[string]any{"nodeId": "n", "blockId": "b-1", "format": "jsonml"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &docReadScopeCaller{text: `{"blocks":[],"hasMore":false}`}
			if _, err := executeDocBlockListCommand(t, caller, tc.args...); err != nil {
				t.Fatal(err)
			}
			if len(caller.calls) != 1 {
				t.Fatalf("calls = %#v, want exactly one RPC", caller.calls)
			}
			call := caller.calls[0]
			if call.tool != "list_document_blocks" || !reflect.DeepEqual(call.args, tc.want) {
				t.Fatalf("request = %s %#v, want list_document_blocks %#v", call.tool, call.args, tc.want)
			}
		})
	}
}

// D7WE-1665 / D7WE-1020: server-enriched hetu attachment fields (id/name/url)
// and tableRow/tableCell blockTypes must survive the CLI output path verbatim,
// including deep nesting inside table cells. The CLI must not strip, rename or
// downgrade them to unknown.
func TestCrossPlatformCoverageDocBlockListNestedPayloadPassthrough(t *testing.T) {
	t.Setenv("DINGTALK_AGENT", "")
	for _, tc := range []struct {
		name    string
		args    []string
		payload string
	}{
		{
			name:    "element deep nested hetu attachment",
			args:    []string{"block", "list", "--node", "n", "--parent-id", "tc-1"},
			payload: `{"blocks":[{"blockId":"p-1","blockType":"paragraph","element":{"blockType":"paragraph","paragraph":{"text":"见方案文档"}}},{"blockId":"att-1","blockType":"attachment","element":{"blockType":"attachment","attachment":{"id":"att-1","name":"方案文档.adoc","url":"https://alidocs.dingtalk.com/i/nodes/EXAMPLE","resourceId":"res-1"}}}],"hasMore":false,"totalCount":2}`,
		},
		{
			name:    "element table row and cell block types",
			args:    []string{"block", "list", "--node", "n", "--parent-id", "tbl-1"},
			payload: `{"blocks":[{"blockId":"tr-1","blockType":"tableRow","element":{"blockType":"tableRow","tableRow":{},"children":[{"blockId":"tc-1","blockType":"tableCell","element":{"blockType":"tableCell","tableCell":{}}}]}}],"hasMore":false,"totalCount":1}`,
		},
		{
			name:    "jsonml hetu id name url preserved",
			args:    []string{"block", "list", "--node", "n", "--content-format", "jsonml"},
			payload: `{"blocks":[{"blockId":"p-1","jsonml":"[\"p\",{\"uuid\":\"p-1\"},[\"hetu\",{\"id\":\"node-1\",\"name\":\"方案文档\",\"url\":\"https://alidocs.dingtalk.com/i/nodes/EXAMPLE\",\"cardType\":\"hetu\"},\"\"]]"}],"hasMore":false}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &docReadScopeCaller{text: tc.payload}
			output, err := executeDocBlockListCommand(t, caller, tc.args...)
			if err != nil {
				t.Fatal(err)
			}
			var want, got any
			if err := json.Unmarshal([]byte(tc.payload), &want); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(output.Bytes(), &got); err != nil {
				t.Fatalf("output is not JSON: %v\n%s", err, output.String())
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("output lost server fields:\n got %#v\nwant %#v", got, want)
			}
			if strings.Contains(output.String(), `"unknown"`) {
				t.Fatalf("output downgraded a blockType to unknown: %s", output.String())
			}
		})
	}
}

// D7WE-1665: the server rejects parentId+jsonml with
// invalidRequest.inputArgs.invalid (pre-env trace 1e2db3e517980322056541001d2b93),
// so the CLI must reject the combination before any RPC. jsonml stays valid
// for top-level queries without --parent-id.
func TestCrossPlatformCoverageDocBlockListRejectsParentIDWithJSONML(t *testing.T) {
	t.Setenv("DINGTALK_AGENT", "")
	caller := &docReadScopeCaller{text: `{"blocks":[],"hasMore":false}`}
	_, err := executeDocBlockListCommand(t, caller, "block", "list", "--node", "n", "--parent-id", "tc-1", "--content-format", "jsonml")
	if err == nil || !strings.Contains(err.Error(), "--parent-id") || !strings.Contains(err.Error(), "jsonml") {
		t.Fatalf("err=%v, want validation naming --parent-id and jsonml", err)
	}
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Category != apperrors.CategoryValidation || apperrors.ExitCode(err) != 3 {
		t.Fatalf("error = %#v, want typed validation with exit code 3", err)
	}
	if len(caller.calls) != 0 {
		t.Fatalf("rejected combination must not reach RPC: %#v", caller.calls)
	}
}

func TestCrossPlatformCoverageDocBlockListParentIDHelp(t *testing.T) {
	caller := &docReadScopeCaller{}
	output, err := executeDocBlockListCommand(t, caller, "block", "list", "--help")
	if err != nil {
		t.Fatal(err)
	}
	if len(caller.calls) != 0 {
		t.Fatalf("help must not call RPC: %#v", caller.calls)
	}
	if !strings.Contains(output.String(), "--parent-id") {
		t.Fatalf("help missing --parent-id:\n%s", output.String())
	}
}

// block list --parent-id is a parent block UUID, not a parent folder ID. The
// cross-product "父文件夹" alias group must not expand folder synonyms onto
// this command, where RunE would silently swallow them.
func TestCrossPlatformCoverageDocBlockListRejectsFolderAliases(t *testing.T) {
	root := newDocCommand()
	list, _, err := root.Find([]string{"block", "list"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"folder", "parent-folder", "parent-folder-id", "parent-node-id"} {
		if list.Flags().Lookup(name) != nil {
			t.Fatalf("block list must not register folder alias --%s", name)
		}
	}
	for _, name := range []string{"folder", "parent-folder", "parent-folder-id", "parent-node-id"} {
		t.Run(name, func(t *testing.T) {
			caller := &docReadScopeCaller{text: `{"blocks":[],"hasMore":false}`}
			_, err := executeDocBlockListCommand(t, caller, "block", "list", "--node", "n", "--"+name, "x")
			if err == nil || !strings.Contains(err.Error(), "unknown flag") || len(caller.calls) != 0 {
				t.Fatalf("err=%v calls=%#v, want unknown flag before any RPC", err, caller.calls)
			}
		})
	}
}
