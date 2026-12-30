package helpers

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

var readJsonmlSingleSheet = `{"hasMore":false,"blocks":[` +
	`{"blockId":"BLOCK_P_1","blockType":"p","index":0,"jsonml":"[\"p\",{\"uuid\":\"BLOCK_P_1\"}]"},` +
	`{"blockId":"BLOCK_SHEET_1","blockType":"card","index":1,"jsonml":` + mustMarshalString(sheetCardJSONML) + `}]}`

const readSheetsPayload = `{"success":true,"sheets":[{"sheetId":"SHEET_1","name":"销量表","tabColor":null}]}`

const readCellsPayload = `{"success":true,"cells":[[{"value":"月份"},{"value":"销量"}],[{"value":"1月"},{"value":"120"}]],"rowIndices":[1,2],"colIndices":["A","B"],"hasMore":false,"returnedRange":"A1:B2","truncationReasons":[]}`

func readSteps(jsonml string) []scriptedToolStep {
	return []scriptedToolStep{
		{text: jsonml},
		{text: readSheetsPayload},
		{text: readCellsPayload},
	}
}

func assertCLIErrorCode(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error code %s, got nil", want)
	}
	var cliErr *CLIError
	if !errors.As(err, &cliErr) {
		t.Fatalf("expected CLIError, got %T: %v", err, err)
	}
	if cliErr.Code != want {
		t.Fatalf("code = %s, want %s (message: %s)", cliErr.Code, want, cliErr.Message)
	}
}

func decodeDocSheetReadData(t *testing.T, stdout *bytes.Buffer) map[string]any {
	t.Helper()
	var envelope struct {
		OK      bool           `json:"ok"`
		Outcome string         `json:"outcome"`
		Data    map[string]any `json:"data"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
		t.Fatalf("decode unified envelope %q: %v", stdout.String(), err)
	}
	if !envelope.OK || envelope.Outcome != "success" || envelope.Data == nil {
		t.Fatalf("envelope = %q", stdout.String())
	}
	if _, hasSuccess := envelope.Data["success"]; hasSuccess {
		t.Fatalf("business data must not duplicate the envelope success flag: %#v", envelope.Data)
	}
	return envelope.Data
}

func TestDocSheetReadUnifiedEnvelopeContract(t *testing.T) {
	caller := &scriptedToolCaller{format: "json", steps: readSteps(readJsonmlSingleSheet)}
	stdout, code, err := executeDocSheetCommandWithCode(t, caller, "sheet", "read", "--node", "DOC_1", "--format", "json")
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	got := decodeDocSheetReadData(t, stdout)
	if got["nodeId"] != "DOC_1" || got["blockId"] != "BLOCK_SHEET_1" || got["workbookId"] != "WB_NODE_1" {
		t.Fatalf("business data = %#v", got)
	}
}

func TestDocSheetReadMissingParamIsValidationExit(t *testing.T) {
	const secondCard = `["card",{"cardType":"hetu","workbookId":"WB_NODE_2","metadata":{"type":"application/x-alidocs-plugin-zongheng"},"uuid":"BLOCK_SHEET_2"}]`
	jsonml := `{"hasMore":false,"blocks":[` +
		`{"blockId":"BLOCK_SHEET_1","blockType":"card","index":0,"jsonml":` + mustMarshalString(sheetCardJSONML) + `},` +
		`{"blockId":"BLOCK_SHEET_2","blockType":"card","index":1,"jsonml":` + mustMarshalString(secondCard) + `}]}`
	caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{{text: jsonml}}}
	_, err := executeDocSheetCommand(t, caller, "sheet", "read", "--node", "DOC_1", "--format", "json")
	assertCLIErrorCode(t, err, CodeMissingParam)
	var cliErr *CLIError
	errors.As(err, &cliErr)
	if cliErr.ExitCode() != ExitValidation {
		t.Fatalf("exit code = %d, want %d", cliErr.ExitCode(), ExitValidation)
	}
}

func TestDocSheetReadClosedLoop(t *testing.T) {
	caller := &scriptedToolCaller{format: "json", steps: readSteps(readJsonmlSingleSheet)}
	stdout, err := executeDocSheetCommand(t, caller, "sheet", "read", "--node", "DOC_1", "--format", "json")
	if err != nil {
		t.Fatalf("doc sheet read: %v", err)
	}
	got := decodeDocSheetReadData(t, stdout)
	if got["blockId"] != "BLOCK_SHEET_1" || got["workbookId"] != "WB_NODE_1" {
		t.Fatalf("addressing echo = %#v", got)
	}
	if got["sheetId"] != "SHEET_1" || got["sheetName"] != "销量表" {
		t.Fatalf("sheet target = %#v", got)
	}
	if got["nodeId"] != "DOC_1" {
		t.Fatalf("output = %#v", got)
	}
	cells, _ := got["cells"].([]any)
	if len(cells) != 2 {
		t.Fatalf("cells = %#v", got["cells"])
	}
	header, _ := cells[0].([]any)
	first, _ := header[0].(map[string]any)
	if first["value"] != "月份" {
		t.Fatalf("header cell = %#v", first)
	}
	if got["returnedRange"] != "A1:B2" || got["hasMore"] != false {
		t.Fatalf("completion metadata = %#v", got)
	}
	if caller.calls != 3 {
		t.Fatalf("calls = %d, want 3", caller.calls)
	}
	if caller.serverLog[1] != "sheet" || caller.toolLog[1] != "get_all_sheets" {
		t.Fatalf("sheet routing = %v %v", caller.serverLog, caller.toolLog)
	}
	if caller.argsLog[1]["nodeId"] != "WB_NODE_1" {
		t.Fatalf("get_all_sheets nodeId = %#v, want workbookId", caller.argsLog[1]["nodeId"])
	}
	if caller.argsLog[2]["nodeId"] != "WB_NODE_1" || caller.argsLog[2]["sheetId"] != "SHEET_1" {
		t.Fatalf("get_cell_infos args = %#v", caller.argsLog[2])
	}
}

func TestDocSheetReadFlagPassthrough(t *testing.T) {
	caller := &scriptedToolCaller{format: "json", steps: readSteps(readJsonmlSingleSheet)}
	_, err := executeDocSheetCommand(t, caller, "sheet", "read", "--node", "DOC_1",
		"--block-id", "BLOCK_SHEET_1", "--sheet-id", "销量表", "--range", "A1:B2",
		"--value-render-option", "raw_value", "--format", "json")
	if err != nil {
		t.Fatalf("doc sheet read: %v", err)
	}
	cellArgs := caller.argsLog[2]
	if cellArgs["range"] != "A1:B2" || cellArgs["valueRenderOption"] != "raw_value" {
		t.Fatalf("cell args = %#v", cellArgs)
	}
	if cellArgs["sheetId"] != "SHEET_1" {
		t.Fatalf("sheet name must resolve to id: %#v", cellArgs)
	}
}

func TestDocSheetReadNoEmbeddedSheet(t *testing.T) {
	const noCard = `{"hasMore":false,"blocks":[{"blockId":"P1","blockType":"p","index":0,"jsonml":"[\"p\",{\"uuid\":\"P1\"}]"}]}`
	caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{{text: noCard}}}
	_, err := executeDocSheetCommand(t, caller, "sheet", "read", "--node", "DOC_1", "--format", "json")
	assertCLIErrorCode(t, err, CodeSheetNotFound)
}

func TestDocSheetReadMultipleSheetsRequireBlockID(t *testing.T) {
	const secondCard = `["card",{"cardType":"hetu","workbookId":"WB_NODE_2","metadata":{"type":"application/x-alidocs-plugin-zongheng"},"uuid":"BLOCK_SHEET_2"}]`
	jsonml := `{"hasMore":false,"blocks":[` +
		`{"blockId":"BLOCK_SHEET_1","blockType":"card","index":0,"jsonml":` + mustMarshalString(sheetCardJSONML) + `},` +
		`{"blockId":"BLOCK_SHEET_2","blockType":"card","index":1,"jsonml":` + mustMarshalString(secondCard) + `}]}`
	caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{{text: jsonml}}}
	_, err := executeDocSheetCommand(t, caller, "sheet", "read", "--node", "DOC_1", "--format", "json")
	assertCLIErrorCode(t, err, CodeMissingParam)
	var cliErr *CLIError
	errors.As(err, &cliErr)
	candidates, _ := cliErr.Details["candidates"].([]map[string]any)
	if len(candidates) != 2 {
		t.Fatalf("candidates = %#v", cliErr.Details)
	}
	if !strings.Contains(cliErr.Message, "BLOCK_SHEET_1") || !strings.Contains(cliErr.Message, "BLOCK_SHEET_2") {
		t.Fatalf("message must list candidates for legacy wire: %s", cliErr.Message)
	}

	caller2 := &scriptedToolCaller{format: "json", steps: readSteps(jsonml)}
	stdout, err := executeDocSheetCommand(t, caller2, "sheet", "read", "--node", "DOC_1", "--block-id", "BLOCK_SHEET_2", "--format", "json")
	if err != nil {
		t.Fatalf("block-id selection: %v", err)
	}
	got := decodeDocSheetReadData(t, stdout)
	if got["workbookId"] != "WB_NODE_2" || got["blockId"] != "BLOCK_SHEET_2" {
		t.Fatalf("selected card = %#v", got)
	}
}

func TestDocSheetReadBlockIDNotFound(t *testing.T) {
	caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{{text: readJsonmlSingleSheet}}}
	_, err := executeDocSheetCommand(t, caller, "sheet", "read", "--node", "DOC_1", "--block-id", "NO_SUCH_BLOCK", "--format", "json")
	assertCLIErrorCode(t, err, CodeResourceNotFound)
}

func TestDocSheetReadBlockIDNotSheet(t *testing.T) {
	caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{{text: readJsonmlSingleSheet}}}
	_, err := executeDocSheetCommand(t, caller, "sheet", "read", "--node", "DOC_1", "--block-id", "BLOCK_P_1", "--format", "json")
	assertCLIErrorCode(t, err, CodeInvalidParam)
}

func TestDocSheetReadMissingWorkbookID(t *testing.T) {
	const emptyWorkbookCard = `["card",{"cardType":"hetu","sheetId":"","metadata":{"type":"application/x-alidocs-plugin-zongheng"},"uuid":"BLOCK_SHEET_1"}]`
	jsonml := `{"hasMore":false,"blocks":[{"blockId":"BLOCK_SHEET_1","blockType":"card","index":0,"jsonml":` + mustMarshalString(emptyWorkbookCard) + `}]}`
	caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{{text: jsonml}}}
	_, err := executeDocSheetCommand(t, caller, "sheet", "read", "--node", "DOC_1", "--format", "json")
	assertCLIErrorCode(t, err, CodeEmbeddedSheetNotAddressable)
	var cliErr *CLIError
	errors.As(err, &cliErr)
	if cliErr.ExitCode() != ExitAPI {
		t.Fatalf("exit code = %d, want %d", cliErr.ExitCode(), ExitAPI)
	}
}

const whiteboardCardJSONML = `["card",{"uuid":"BLOCK_WB_1","cardType":"hetu","height":600,"metadata":{"type":"application/x-alidocs-plugin-draw","id":"wb-part-1"}},["span",{"data-type":"text"},["span",{"data-type":"leaf"},""]]]`

var readJsonmlSheetAndWhiteboard = `{"hasMore":false,"blocks":[` +
	`{"blockId":"BLOCK_SHEET_1","blockType":"card","index":0,"jsonml":` + mustMarshalString(sheetCardJSONML) + `},` +
	`{"blockId":"BLOCK_WB_1","blockType":"card","index":1,"jsonml":` + mustMarshalString(whiteboardCardJSONML) + `}]}`

func TestDocSheetReadMixedWhiteboardDefaultsToSheet(t *testing.T) {
	caller := &scriptedToolCaller{format: "json", steps: readSteps(readJsonmlSheetAndWhiteboard)}
	stdout, err := executeDocSheetCommand(t, caller, "sheet", "read", "--node", "DOC_1", "--format", "json")
	if err != nil {
		t.Fatalf("whiteboard must not count as sheet candidate: %v", err)
	}
	got := decodeDocSheetReadData(t, stdout)
	if got["blockId"] != "BLOCK_SHEET_1" || got["workbookId"] != "WB_NODE_1" {
		t.Fatalf("selected card = %#v", got)
	}
}

func TestDocSheetReadExplicitWhiteboardBlockRejected(t *testing.T) {
	caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{{text: readJsonmlSheetAndWhiteboard}}}
	_, err := executeDocSheetCommand(t, caller, "sheet", "read", "--node", "DOC_1", "--block-id", "BLOCK_WB_1", "--format", "json")
	assertCLIErrorCode(t, err, CodeInvalidParam)
}

const readTwoSheetsPayload = `{"success":true,"sheets":[{"sheetId":"SHEET_1","name":"销量表"},{"sheetId":"SHEET_2","name":"库存表"}]}`

func TestDocSheetReadRangePrefixOverridesSheetID(t *testing.T) {
	caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{
		{text: readJsonmlSingleSheet},
		{text: readTwoSheetsPayload},
		{text: readCellsPayload},
	}}
	stdout, err := executeDocSheetCommand(t, caller, "sheet", "read", "--node", "DOC_1",
		"--sheet-id", "销量表", "--range", "库存表!A1:B2", "--format", "json")
	if err != nil {
		t.Fatalf("range prefix read: %v", err)
	}
	cellArgs := caller.argsLog[2]
	if cellArgs["sheetId"] != "SHEET_2" {
		t.Fatalf("range prefix must win over --sheet-id, cell args = %#v", cellArgs)
	}
	got := decodeDocSheetReadData(t, stdout)
	if got["sheetId"] != "SHEET_2" || got["sheetName"] != "库存表" {
		t.Fatalf("echo must match actual read target: %#v", got)
	}
}

func TestDocSheetReadRangePrefixOnly(t *testing.T) {
	caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{
		{text: readJsonmlSingleSheet},
		{text: readTwoSheetsPayload},
		{text: readCellsPayload},
	}}
	stdout, err := executeDocSheetCommand(t, caller, "sheet", "read", "--node", "DOC_1",
		"--range", "库存表!A1:B2", "--format", "json")
	if err != nil {
		t.Fatalf("range prefix read: %v", err)
	}
	if caller.argsLog[2]["sheetId"] != "SHEET_2" {
		t.Fatalf("cell args = %#v", caller.argsLog[2])
	}
	got := decodeDocSheetReadData(t, stdout)
	if got["sheetId"] != "SHEET_2" || got["sheetName"] != "库存表" {
		t.Fatalf("echo = %#v", got)
	}
}

func TestDocSheetReadRangePrefixUnknownSheet(t *testing.T) {
	caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{
		{text: readJsonmlSingleSheet},
		{text: readTwoSheetsPayload},
	}}
	_, err := executeDocSheetCommand(t, caller, "sheet", "read", "--node", "DOC_1",
		"--range", "不存在!A1:B2", "--format", "json")
	assertCLIErrorCode(t, err, CodeSheetNotFound)
}

func TestDocSheetReadRejectsInvalidCellsPayload(t *testing.T) {
	for _, payload := range []string{
		`null`,
		`{}`,
		`{"success":true}`,
		`{"cells":null}`,
		`{"cells":"A1:B2"}`,
		`{"cells":[null]}`,
		`{"cells":[{"value":"x"}]}`,
	} {
		caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{
			{text: readJsonmlSingleSheet},
			{text: readSheetsPayload},
			{text: payload},
		}}
		_, err := executeDocSheetCommand(t, caller, "sheet", "read", "--node", "DOC_1", "--format", "json")
		assertCLIErrorCode(t, err, CodeMCPToolError)
	}
}

func TestDocSheetReadEmptyCellsIsLegal(t *testing.T) {
	caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{
		{text: readJsonmlSingleSheet},
		{text: readSheetsPayload},
		{text: `{"cells":[],"hasMore":false,"returnedRange":""}`},
	}}
	stdout, err := executeDocSheetCommand(t, caller, "sheet", "read", "--node", "DOC_1", "--format", "json")
	if err != nil {
		t.Fatalf("empty cells must stay success: %v", err)
	}
	got := decodeDocSheetReadData(t, stdout)
	cells, ok := got["cells"].([]any)
	if !ok || len(cells) != 0 {
		t.Fatalf("cells = %#v", got["cells"])
	}
}

func TestDocSheetReadBlockIDTargetedLookup(t *testing.T) {
	caller := &scriptedToolCaller{format: "json", steps: readSteps(readJsonmlSingleSheet)}
	_, err := executeDocSheetCommand(t, caller, "sheet", "read", "--node", "DOC_1", "--block-id", "BLOCK_SHEET_1", "--format", "json")
	if err != nil {
		t.Fatalf("block-id read: %v", err)
	}
	first := caller.argsLog[0]
	if first["blockId"] != "BLOCK_SHEET_1" {
		t.Fatalf("block-id must use server-side targeted lookup: %#v", first)
	}
	if _, hasStart := first["startIndex"]; hasStart {
		t.Fatalf("block-id must not full-scan pagination: %#v", first)
	}
	if caller.calls != 3 {
		t.Fatalf("calls = %d, want 3", caller.calls)
	}
}

func TestDocSheetReadBlockIDTargetedLookupNotFound(t *testing.T) {
	caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{{text: `{"hasMore":false,"blocks":[]}`}}}
	_, err := executeDocSheetCommand(t, caller, "sheet", "read", "--node", "DOC_1", "--block-id", "NO_SUCH_BLOCK", "--format", "json")
	assertCLIErrorCode(t, err, CodeResourceNotFound)
}

func TestDocSheetReadRPCErrorPassthrough(t *testing.T) {
	backendErr := errors.New("sheet backend unavailable")
	caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{
		{text: readJsonmlSingleSheet},
		{err: backendErr},
	}}
	_, err := executeDocSheetCommand(t, caller, "sheet", "read", "--node", "DOC_1", "--format", "json")
	if !errors.Is(err, backendErr) {
		t.Fatalf("get_all_sheets error must pass through, got %v", err)
	}

	caller2 := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{
		{text: readJsonmlSingleSheet},
		{text: readSheetsPayload},
		{err: backendErr},
	}}
	_, err = executeDocSheetCommand(t, caller2, "sheet", "read", "--node", "DOC_1", "--format", "json")
	if !errors.Is(err, backendErr) {
		t.Fatalf("get_cell_infos error must pass through, got %v", err)
	}

	permissionErr := &CLIError{Code: CodeAuthPermission, Message: "Permission denied"}
	caller3 := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{
		{text: readJsonmlSingleSheet},
		{err: permissionErr},
	}}
	_, err = executeDocSheetCommand(t, caller3, "sheet", "read", "--node", "DOC_1", "--format", "json")
	assertCLIErrorCode(t, err, CodeAuthPermission)
	var cliErr *CLIError
	errors.As(err, &cliErr)
	if cliErr.ExitCode() != ExitPermission {
		t.Fatalf("permission exit = %d, want %d", cliErr.ExitCode(), ExitPermission)
	}
}

func TestDocSheetReadRangePrefixNameCollision(t *testing.T) {
	// 甲表 ID 恰等于乙表名称：前缀按表名解析必须选中乙表（name=甲表），
	// 不能因 ID 首匹配选中甲表（name=乙表）。
	const collisionSheets = `{"success":true,"sheets":[{"sheetId":"甲表","name":"乙表"},{"sheetId":"SHEET_2","name":"甲表"}]}`
	caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{
		{text: readJsonmlSingleSheet},
		{text: collisionSheets},
		{text: readCellsPayload},
	}}
	stdout, err := executeDocSheetCommand(t, caller, "sheet", "read", "--node", "DOC_1",
		"--range", "甲表!A1:B2", "--format", "json")
	if err != nil {
		t.Fatalf("prefix name collision: %v", err)
	}
	if caller.argsLog[2]["sheetId"] != "SHEET_2" {
		t.Fatalf("prefix must resolve by name, cell args = %#v", caller.argsLog[2])
	}
	got := decodeDocSheetReadData(t, stdout)
	if got["sheetId"] != "SHEET_2" || got["sheetName"] != "甲表" {
		t.Fatalf("echo = %#v", got)
	}
}

func TestDocSheetReadRejectsNonObjectCells(t *testing.T) {
	for _, payload := range []string{
		`{"cells":[[42]]}`,
		`{"cells":[[{"value":"x"},"y"]]}`,
		`{"cells":[[null]]}`,
	} {
		caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{
			{text: readJsonmlSingleSheet},
			{text: readSheetsPayload},
			{text: payload},
		}}
		_, err := executeDocSheetCommand(t, caller, "sheet", "read", "--node", "DOC_1", "--format", "json")
		assertCLIErrorCode(t, err, CodeMCPToolError)
	}
}

func TestDocSheetReadBusinessFailureNotSuccess(t *testing.T) {
	for _, payload := range []string{
		`{"success":false,"cells":[],"message":"forbidden"}`,
		`{"result":{"success":false,"cells":[]}}`,
	} {
		caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{
			{text: readJsonmlSingleSheet},
			{text: readSheetsPayload},
			{text: payload},
		}}
		_, err := executeDocSheetCommand(t, caller, "sheet", "read", "--node", "DOC_1", "--format", "json")
		assertCLIErrorCode(t, err, CodeMCPToolError)
	}
}

func TestDocSheetReadNameMatchMissingSheetID(t *testing.T) {
	caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{
		{text: readJsonmlSingleSheet},
		{text: `{"success":true,"sheets":[{"name":"销量表"}]}`},
	}}
	_, err := executeDocSheetCommand(t, caller, "sheet", "read", "--node", "DOC_1", "--sheet-id", "销量表", "--format", "json")
	assertCLIErrorCode(t, err, CodeMCPToolError)
	if caller.calls != 2 {
		t.Fatalf("must fail before cell request, calls = %d", caller.calls)
	}
}

func TestDocSheetReadExplicitBlockMissingWorkbookID(t *testing.T) {
	const emptyWorkbookCard = `["card",{"cardType":"hetu","metadata":{"type":"application/x-alidocs-plugin-zongheng"},"uuid":"BLOCK_SHEET_1"}]`
	jsonml := `{"hasMore":false,"blocks":[{"blockId":"BLOCK_SHEET_1","blockType":"card","index":0,"jsonml":` + mustMarshalString(emptyWorkbookCard) + `}]}`
	caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{{text: jsonml}}}
	_, err := executeDocSheetCommand(t, caller, "sheet", "read", "--node", "DOC_1", "--block-id", "BLOCK_SHEET_1", "--format", "json")
	assertCLIErrorCode(t, err, CodeEmbeddedSheetNotAddressable)
}

func TestDocSheetReadSheetsUnwrapFailure(t *testing.T) {
	caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{
		{text: readJsonmlSingleSheet},
		{text: `{invalid-json`},
	}}
	_, err := executeDocSheetCommand(t, caller, "sheet", "read", "--node", "DOC_1", "--format", "json")
	assertCLIErrorCode(t, err, CodeMCPToolError)
}

func TestDocSheetReadBusinessFailureMessageControlled(t *testing.T) {
	const payload = `{"result":{"success":false,"cells":[[{"value":"secret-cell"}]]}}`
	caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{
		{text: readJsonmlSingleSheet},
		{text: readSheetsPayload},
		{text: payload},
	}}
	_, err := executeDocSheetCommand(t, caller, "sheet", "read", "--node", "DOC_1", "--format", "json")
	assertCLIErrorCode(t, err, CodeMCPToolError)
	if strings.Contains(err.Error(), "secret-cell") {
		t.Fatalf("raw cell data leaked into error message: %v", err)
	}
}

func TestDocSheetReadNestedForbiddenIsPermission(t *testing.T) {
	const payload = `{"result":{"success":false,"errorCode":"FORBIDDEN","cells":[]}}`
	caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{
		{text: readJsonmlSingleSheet},
		{text: readSheetsPayload},
		{text: payload},
	}}
	_, err := executeDocSheetCommand(t, caller, "sheet", "read", "--node", "DOC_1", "--format", "json")
	assertCLIErrorCode(t, err, CodeAuthPermission)
	var cliErr *CLIError
	errors.As(err, &cliErr)
	if cliErr.ExitCode() != ExitPermission {
		t.Fatalf("exit = %d, want %d", cliErr.ExitCode(), ExitPermission)
	}
}

func TestDocSheetReadSheetIDNotFound(t *testing.T) {
	caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{
		{text: readJsonmlSingleSheet},
		{text: readSheetsPayload},
	}}
	_, err := executeDocSheetCommand(t, caller, "sheet", "read", "--node", "DOC_1", "--sheet-id", "不存在", "--format", "json")
	assertCLIErrorCode(t, err, CodeSheetNotFound)
}

func TestDocSheetReadEmptyWorkbook(t *testing.T) {
	caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{
		{text: readJsonmlSingleSheet},
		{text: `{"success":true,"sheets":[]}`},
	}}
	_, err := executeDocSheetCommand(t, caller, "sheet", "read", "--node", "DOC_1", "--format", "json")
	assertCLIErrorCode(t, err, CodeSheetNotFound)
}

// TestCrossPlatformCoverageDocEmbeddedSheetRead 覆盖读入口编排与错误契约分支，
// 供平台覆盖门禁选择。
func TestCrossPlatformCoverageDocEmbeddedSheetRead(t *testing.T) {
	caller := &scriptedToolCaller{format: "json", steps: readSteps(readJsonmlSingleSheet)}
	stdout, err := executeDocSheetCommand(t, caller, "sheet", "read", "--node", "DOC_1", "--format", "json")
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	got := decodeDocSheetReadData(t, stdout)
	if got["workbookId"] != "WB_NODE_1" {
		t.Fatalf("got = %#v", got)
	}

	caller2 := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{
		{text: readJsonmlSingleSheet},
		{text: `{"success":true,"sheets":[{"name":"无ID表"}]}`},
	}}
	_, err = executeDocSheetCommand(t, caller2, "sheet", "read", "--node", "DOC_1", "--format", "json")
	assertCLIErrorCode(t, err, CodeMCPToolError)

	caller3 := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{
		{text: readJsonmlSingleSheet},
		{text: readSheetsPayload},
		{text: `{invalid-json`},
	}}
	_, err = executeDocSheetCommand(t, caller3, "sheet", "read", "--node", "DOC_1", "--format", "json")
	assertCLIErrorCode(t, err, CodeMCPToolError)
}
