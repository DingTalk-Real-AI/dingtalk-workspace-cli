package helpers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

const sheetCardJSONML = `["card",{"cardType":"hetu","workbookId":"WB_NODE_1","sheetId":"","metadata":{"id":"meta-1","type":"application/x-alidocs-plugin-zongheng"},"uuid":"BLOCK_SHEET_1"},["span",{"data-type":"text"},["span",{"data-type":"leaf"},""]]]`

const sheetElementPayload = `{"success":true,"totalCount":2,"hasMore":false,"blocks":[` +
	`{"blockType":"paragraph","index":0,"element":{"blockType":"paragraph","id":"BLOCK_P_1","index":0,"paragraph":{"text":"前言"}}},` +
	`{"blockType":"unknown","index":1,"element":{"blockType":"unknown","id":"BLOCK_SHEET_1","index":1,"unknown":{"rawType":"card"}}}]}`

var sheetJsonmlPayload = `{"blocks":[` +
	`{"blockId":"BLOCK_P_1","blockType":"p","index":0,"jsonml":"[\"p\",{\"uuid\":\"BLOCK_P_1\"}]"` + `},` +
	`{"blockId":"BLOCK_SHEET_1","blockType":"card","index":1,"jsonml":` + mustMarshalString(sheetCardJSONML) + `}]}`

func mustMarshalString(s string) string {
	out, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(out)
}

func executeDocSheetCommand(t *testing.T, caller *scriptedToolCaller, args ...string) (*bytes.Buffer, error) {
	t.Helper()
	stdout, _, err := executeDocSheetCommandWithCode(t, caller, args...)
	return stdout, err
}

func executeDocSheetCommandWithCode(t *testing.T, caller *scriptedToolCaller, args ...string) (*bytes.Buffer, int, error) {
	t.Helper()
	installScriptedCaller(t, caller)
	testseam.Swap(t, &os.Args, []string{"dws", "doc"})
	stdout := &bytes.Buffer{}
	deps.Out.w = stdout
	root := newDocCommand()
	root.PersistentFlags().String("format", "json", "Output format")
	root.SilenceErrors = true
	root.SilenceUsage = true
	root.SetOut(stdout)
	root.SetArgs(args)
	ctx, _ := output.WithResultStore(context.Background())
	cmd, err := corecmd.ExecuteContextCForTest(root, ctx)
	if err != nil {
		return stdout, -1, err
	}
	code, _, err := output.EmitStoredResult(cmd)
	return stdout, code, err
}

func decodeDocSheetOutput(t *testing.T, stdout *bytes.Buffer) map[string]any {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("decode output %q: %v", stdout.String(), err)
	}
	return got
}

func TestDocBlockListIdentifiesEmbeddedSheetBlock(t *testing.T) {
	caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{
		{text: sheetElementPayload},
		{text: sheetJsonmlPayload},
	}}
	stdout, err := executeDocSheetCommand(t, caller, "block", "list", "--node", "DOC_1", "--format", "json")
	if err != nil {
		t.Fatalf("block list: %v", err)
	}
	got := decodeDocSheetOutput(t, stdout)
	blocks, _ := got["blocks"].([]any)
	if len(blocks) != 2 {
		t.Fatalf("blocks = %#v", got["blocks"])
	}
	sheet, _ := blocks[1].(map[string]any)
	if sheet["blockType"] != "sheet" {
		t.Fatalf("blockType = %#v, want sheet", sheet["blockType"])
	}
	element, _ := sheet["element"].(map[string]any)
	if element["blockType"] != "sheet" || element["id"] != "BLOCK_SHEET_1" {
		t.Fatalf("element = %#v", element)
	}
	sheetAttr, _ := element["sheet"].(map[string]any)
	if sheetAttr["workbookId"] != "WB_NODE_1" {
		t.Fatalf("workbookId = %#v", sheetAttr["workbookId"])
	}
	if _, hasUnknown := element["unknown"]; hasUnknown {
		t.Fatalf("unknown should be removed: %#v", element)
	}
	if sheet["index"] != float64(1) {
		t.Fatalf("index = %#v, want 1", sheet["index"])
	}
	if caller.calls != 2 {
		t.Fatalf("calls = %d, want 2 (element + jsonml)", caller.calls)
	}
	if caller.argsLog[1]["format"] != "jsonml" {
		t.Fatalf("second call format = %#v", caller.argsLog[1]["format"])
	}
	paragraph, _ := blocks[0].(map[string]any)
	if paragraph["blockType"] != "paragraph" {
		t.Fatalf("paragraph changed: %#v", paragraph)
	}
}

func TestDocBlockListWithoutCardKeepsSingleCall(t *testing.T) {
	const plain = `{"success":true,"blocks":[{"blockType":"paragraph","index":0,"element":{"blockType":"paragraph","id":"P1","index":0,"paragraph":{"text":"hi"}}}]}`
	caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{{text: plain}}}
	stdout, err := executeDocSheetCommand(t, caller, "block", "list", "--node", "DOC_1", "--format", "json")
	if err != nil {
		t.Fatalf("block list: %v", err)
	}
	if caller.calls != 1 {
		t.Fatalf("calls = %d, want 1 (no extra jsonml call)", caller.calls)
	}
	got := decodeDocSheetOutput(t, stdout)
	blocks, _ := got["blocks"].([]any)
	first, _ := blocks[0].(map[string]any)
	if first["blockType"] != "paragraph" {
		t.Fatalf("output changed: %#v", first)
	}
}

func TestDocBlockListNonSheetCardStaysUnknown(t *testing.T) {
	const whiteboardCard = `["card",{"cardType":"hetu","metadata":{"type":"application/x-alidocs-plugin-draw","id":"wb-1"},"uuid":"BLOCK_SHEET_1"}]`
	jsonml := `{"blocks":[{"blockId":"BLOCK_SHEET_1","blockType":"card","index":1,"jsonml":` + mustMarshalString(whiteboardCard) + `}]}`
	caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{
		{text: sheetElementPayload},
		{text: jsonml},
	}}
	stdout, err := executeDocSheetCommand(t, caller, "block", "list", "--node", "DOC_1", "--format", "json")
	if err != nil {
		t.Fatalf("block list: %v", err)
	}
	got := decodeDocSheetOutput(t, stdout)
	blocks, _ := got["blocks"].([]any)
	second, _ := blocks[1].(map[string]any)
	if second["blockType"] != "unknown" {
		t.Fatalf("non-sheet card must stay unknown: %#v", second)
	}
}

func TestDocBlockListMixedWhiteboardStaysUnknown(t *testing.T) {
	const mixedElement = `{"success":true,"blocks":[` +
		`{"blockType":"unknown","index":0,"element":{"blockType":"unknown","id":"BLOCK_SHEET_1","index":0,"unknown":{"rawType":"card"}}},` +
		`{"blockType":"unknown","index":1,"element":{"blockType":"unknown","id":"BLOCK_WB_1","index":1,"unknown":{"rawType":"card"}}}]}`
	caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{
		{text: mixedElement},
		{text: readJsonmlSheetAndWhiteboard},
	}}
	stdout, err := executeDocSheetCommand(t, caller, "block", "list", "--node", "DOC_1", "--format", "json")
	if err != nil {
		t.Fatalf("block list: %v", err)
	}
	got := decodeDocSheetOutput(t, stdout)
	blocks, _ := got["blocks"].([]any)
	sheet, _ := blocks[0].(map[string]any)
	if sheet["blockType"] != "sheet" {
		t.Fatalf("sheet card must be identified: %#v", sheet)
	}
	whiteboard, _ := blocks[1].(map[string]any)
	if whiteboard["blockType"] != "unknown" {
		t.Fatalf("whiteboard card must stay unknown: %#v", whiteboard)
	}
}

func TestDocBlockListJsonmlFailureDegradesToOriginal(t *testing.T) {
	caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{
		{text: sheetElementPayload},
		{err: errors.New("jsonml backend unavailable")},
	}}
	stdout, err := executeDocSheetCommand(t, caller, "block", "list", "--node", "DOC_1", "--format", "json")
	if err != nil {
		t.Fatalf("degraded path must not fail: %v", err)
	}
	got := decodeDocSheetOutput(t, stdout)
	blocks, _ := got["blocks"].([]any)
	second, _ := blocks[1].(map[string]any)
	if second["blockType"] != "unknown" {
		t.Fatalf("original output must be preserved: %#v", second)
	}
}

func TestDocBlockListJsonmlFormatPassthrough(t *testing.T) {
	caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{{text: sheetJsonmlPayload}}}
	_, err := executeDocSheetCommand(t, caller, "block", "list", "--node", "DOC_1", "--content-format", "jsonml", "--format", "json")
	if err != nil {
		t.Fatalf("jsonml passthrough: %v", err)
	}
	if caller.calls != 1 {
		t.Fatalf("calls = %d, want 1", caller.calls)
	}
	if caller.argsLog[0]["format"] != "jsonml" {
		t.Fatalf("format = %#v", caller.argsLog[0]["format"])
	}
}

func TestParseEmbeddedSheetCardEdges(t *testing.T) {
	cases := []struct {
		name  string
		entry map[string]any
		ok    bool
	}{
		{"missing blockId", map[string]any{"jsonml": sheetCardJSONML}, false},
		{"missing jsonml", map[string]any{"blockId": "B1"}, false},
		{"invalid jsonml", map[string]any{"blockId": "B1", "jsonml": "{invalid"}, false},
		{"non-card node", map[string]any{"blockId": "B1", "jsonml": `["p",{"uuid":"B1"}]`}, false},
		{"non-hetu card", map[string]any{"blockId": "B1", "jsonml": `["card",{"cardType":"other","workbookId":"W"}]`}, false},
		{"hetu without metadata", map[string]any{"blockId": "B1", "jsonml": `["card",{"cardType":"hetu","uuid":"B1"}]`}, false},
		{"whiteboard draw plugin", map[string]any{"blockId": "B1", "jsonml": `["card",{"cardType":"hetu","metadata":{"type":"application/x-alidocs-plugin-draw","id":"wb-1"},"uuid":"B1"}]`}, false},
		{"attachment plugin", map[string]any{"blockId": "B1", "jsonml": `["card",{"cardType":"hetu","workbookId":"W","metadata":{"type":"application/x-alidocs-plugin-attachment","id":"a-1"},"uuid":"B1"}]`}, false},
		{"zongheng without workbookId", map[string]any{"blockId": "B1", "jsonml": `["card",{"cardType":"hetu","metadata":{"type":"application/x-alidocs-plugin-zongheng"},"uuid":"B1"}]`}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, ok := parseEmbeddedSheetCard(tc.entry)
			if ok != tc.ok {
				t.Fatalf("ok = %v, want %v", ok, tc.ok)
			}
		})
	}
	card, ok := parseEmbeddedSheetCard(map[string]any{"blockId": "BLOCK_SHEET_1", "jsonml": sheetCardJSONML})
	if !ok || card.workbookID != "WB_NODE_1" || card.blockID != "BLOCK_SHEET_1" {
		t.Fatalf("card = %#v ok=%v", card, ok)
	}
}

// TestCrossPlatformCoverageDocEmbeddedSheetIdentification 覆盖读侧识别的兼容与
// 降级分支，供平台覆盖门禁选择。
func TestCrossPlatformCoverageDocEmbeddedSheetIdentification(t *testing.T) {
	const emptyWorkbookCard = `["card",{"cardType":"hetu","sheetId":"","metadata":{"type":"application/x-alidocs-plugin-zongheng"},"uuid":"BLOCK_SHEET_1"}]`
	jsonml := `{"blocks":[{"blockId":"BLOCK_SHEET_1","blockType":"card","index":1,"jsonml":` + mustMarshalString(emptyWorkbookCard) + `}]}`
	caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{
		{text: sheetElementPayload},
		{text: jsonml},
	}}
	stdout, err := executeDocSheetCommand(t, caller, "block", "list", "--node", "DOC_1", "--format", "json")
	if err != nil {
		t.Fatalf("block list: %v", err)
	}
	got := decodeDocSheetOutput(t, stdout)
	blocks, _ := got["blocks"].([]any)
	second, _ := blocks[1].(map[string]any)
	if second["blockType"] != "unknown" {
		t.Fatalf("card without workbookId must stay unknown: %#v", second)
	}

	envelope := `{"result":` + sheetElementPayload + `}`
	caller2 := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{
		{text: envelope},
		{text: sheetJsonmlPayload},
	}}
	stdout2, err := executeDocSheetCommand(t, caller2, "block", "list", "--node", "DOC_1", "--start-index", "0", "--end-index", "5", "--format", "json")
	if err != nil {
		t.Fatalf("envelope block list: %v", err)
	}
	var root map[string]any
	if err := json.Unmarshal(stdout2.Bytes(), &root); err != nil {
		t.Fatalf("decode envelope output: %v", err)
	}
	inner, _ := root["result"].(map[string]any)
	if inner == nil {
		t.Fatalf("envelope must be preserved: %#v", root)
	}
	innerBlocks, _ := inner["blocks"].([]any)
	identified, _ := innerBlocks[1].(map[string]any)
	if identified["blockType"] != "sheet" {
		t.Fatalf("enriched block = %#v", identified)
	}
	if caller2.argsLog[1]["startIndex"] != 0 || caller2.argsLog[1]["endIndex"] != 5 {
		t.Fatalf("range not forwarded: %#v", caller2.argsLog[1])
	}
}
