// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package aitableprotocol

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestCrossPlatformCoverageTemplateErrorsCannotProducePartialConfiguration(t *testing.T) {
	if _, err := ProjectChartTemplates(`{`, []string{"LINE"}); err == nil {
		t.Fatal("malformed template accepted")
	}
	if _, err := ParseJSONC("{\"items\":[1 \t, ]}"); err != nil {
		t.Fatal(err)
	}
	resources := map[string]map[string]any{"table": {"id": "", "scalar": 1}}
	for _, value := range []any{
		map[string]any{"$ref": "table.scalar.id"}, map[string]any{"$ref": "table.id"},
		map[string]any{"nested": map[string]any{"$ref": "missing.id"}},
		[]any{map[string]any{"$ref": "missing.id"}},
	} {
		if _, err := BindReferences(value, resources); err == nil {
			t.Fatalf("invalid reference accepted: %#v", value)
		}
	}
	for _, tc := range []struct{ template, parameters map[string]any }{
		{},
		{template: map[string]any{"chartType": "LINE", "unsupported": make(chan int)}},
		{template: map[string]any{"chartType": "LINE", "value": json.Number("1e1000")}},
		{template: map[string]any{}},
		{template: map[string]any{"chartType": "LINE"}, parameters: map[string]any{"chartType": "PIE"}},
		{template: map[string]any{"chartType": "LINE"}, parameters: map[string]any{"schemaVersion": 1}},
	} {
		if _, err := ExpandChartTemplate(tc.template, tc.parameters); err == nil {
			t.Fatalf("invalid expansion accepted: %#v", tc)
		}
	}
	template := map[string]any{"chartType": "LINE", "style": map[string]any{"font": 1, "color": "red"}, "items": []any{1}}
	parameters := map[string]any{"style": map[string]any{"font": 2}, "items": []any{2, 3}, "sheet": "T"}
	got, err := ExpandChartTemplate(template, parameters)
	if err != nil || got["style"].(map[string]any)["color"] != "red" || got["style"].(map[string]any)["font"] != 2 || !reflect.DeepEqual(got["items"], []any{2, 3}) || template["style"].(map[string]any)["font"] != 1 {
		t.Fatalf("merge or original changed: got=%#v original=%#v error=%v", got, template, err)
	}
}

func TestCrossPlatformCoverageRegionCoverageRejectsInvalidCardsAndRealGaps(t *testing.T) {
	card := func(id string, x, y, w, h int) map[string]any {
		return map[string]any{"i": id, "x": x, "y": y, "w": w, "h": h}
	}
	expected := []map[string]any{card("bad", 0, 0, 2, 2)}
	if issues, err := CompareRootLayout([]map[string]any{card("bad", 0, 0, 0, 2)}, expected, 12); err != nil || len(issues) == 0 {
		t.Fatalf("invalid design missed: %v %v", issues, err)
	}
	cards := []map[string]any{card("invalid", 0, 0, 0, 4), card("left", 0, 0, 1, 4), card("late", 1, 4, 1, 2), card("gap", 1, 1, 1, 1)}
	results, err := CheckLayoutRegions(cards, []LayoutRegion{{ID: "region", X: 0, Y: 0, W: 2, H: 2}}, 12)
	if err != nil || len(results) != 1 || results[0].Covered || !reflect.DeepEqual(results[0].UncoveredColumns, []int{1}) {
		t.Fatalf("false coverage for actual gap: %#v %v", results, err)
	}
}

// Keep projection assertions in the owning package so the normal package
// coverage shard exercises contracts without cross-package instrumentation.
func TestCrossPlatformCoverageTemplateComponentContractProjection(t *testing.T) {
	contract := map[string]any{"version": "1.0.0", "byType": map[string]any{"SUMMARY": map[string]any{"schema": map[string]any{"enum": []any{"00123", false, float64(0), nil}}}}}
	template := map[string]any{"chartType": "SUMMARY"}
	body := map[string]any{"SUMMARY": template, "contracts": contract}
	projected, diagnostic, err := ProjectChartTemplateResponse(body, []string{"SUMMARY"}, true)
	if err != nil || diagnostic != "" || !reflect.DeepEqual(projected["contracts"], contract) {
		t.Fatal("contract changed or dropped", projected, diagnostic, err)
	}
	if !reflect.DeepEqual(projected["templates"], map[string]any{"SUMMARY": template}) || len(projected) != 2 {
		t.Fatal("contract polluted business templates", projected)
	}
	for _, unsolicited := range []any{contract, "broken"} {
		body["contracts"] = unsolicited
		projected, diagnostic, err := ProjectChartTemplateResponse(body, []string{"SUMMARY"}, false)
		want := map[string]any{"templates": map[string]any{"SUMMARY": template}}
		if err != nil || diagnostic != "" || !reflect.DeepEqual(projected, want) {
			t.Fatal("unsolicited contract changed the default projection", projected, diagnostic, err)
		}
	}
	body["contracts"] = "broken"
	if projected, _, err := ProjectChartTemplateResponse(body, []string{"SUMMARY"}, true); err == nil || projected != nil {
		t.Fatal("invalid contract silently downgraded", projected, err)
	}
}

func TestCrossPlatformCoverageSupportsChartComponentContract(t *testing.T) {
	const version = "1.0.0"
	schema := map[string]any{"type": "object"}
	validation := map[string]any{"versionBinding": true}
	byType := map[string]any{
		"SUMMARY": map[string]any{"schema": schema, "schemaDigest": "summary"},
		"LINE":    map[string]any{"schema": schema, "schemaDigest": "line"},
		"PIE":     map[string]any{"schema": schema},
		"BAR":     map[string]any{"schemaDigest": "bar"},
	}
	data := map[string]any{"contracts": map[string]any{
		"version": version, "validation": validation, "byType": byType,
	}}
	types := []string{"SUMMARY", "LINE"}
	if !SupportsChartComponentContract(data, version, types) {
		t.Fatal("contract with schemas and digests for both types was rejected")
	}
	if SupportsChartComponentContract(data, "2.0.0", types) {
		t.Fatal("a different contract version was accepted")
	}
	for _, chartType := range []string{"PIE", "BAR", "FUNNEL"} {
		if SupportsChartComponentContract(data, version, []string{"SUMMARY", chartType}) {
			t.Errorf("incomplete contract for %s was accepted", chartType)
		}
	}
	delete(validation, "versionBinding")
	if SupportsChartComponentContract(data, version, types) {
		t.Fatal("contract without version binding was accepted")
	}
}

func TestCrossPlatformCoverageTemplateDocumentationProjection(t *testing.T) {
	common := "// 公共说明 {含括号}\r\n"
	line := "{\n// 图表注释\n\"LINE\":{\"chartType\":\"LINE\",\"url\":\"https://example.com/a//b\",\"text\":\"\\\"quoted\\\"\"}\n}"
	body := map[string]any{
		"LINE": map[string]any{"chartType": "LINE", "nullable": nil},
		"PIE":  map[string]any{"chartType": "PIE"},
		"documentation": map[string]any{
			"common": common, "byType": map[string]any{"LINE": line, "PIE": "unused"}, "extra": true,
		},
		"extra": true,
	}
	got, diagnostic, err := ProjectChartTemplateResponse(body, []string{"LINE"}, false)
	if err != nil || diagnostic != "" {
		t.Fatalf("err=%v diagnostic=%s", err, diagnostic)
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	docs := decoded["documentation"].(map[string]any)
	byType := docs["byType"].(map[string]any)
	if len(decoded) != 2 || len(docs) != 2 || len(byType) != 1 || docs["common"] != common || byType["LINE"] != line {
		t.Fatalf("documentation changed or unrequested data leaked: %#v", decoded)
	}
	templates := decoded["templates"].(map[string]any)
	if len(templates) != 1 || !reflect.DeepEqual(templates["LINE"], body["LINE"]) {
		t.Fatalf("configuration changed: %#v", templates)
	}
	got["documentation"].(map[string]any)["byType"].(map[string]any)["LINE"] = "changed"
	if body["documentation"].(map[string]any)["byType"].(map[string]any)["LINE"] != line {
		t.Fatal("projection exposed source documentation maps")
	}
	delete(body, "documentation")
	got, diagnostic, err = ProjectChartTemplateResponse(body, []string{"LINE"}, false)
	if err != nil || diagnostic != "" || len(got) != 1 || got["templates"] == nil {
		t.Fatalf("old response no longer works: %#v %v", got, err)
	}
}

func TestCrossPlatformCoverageTemplateDocumentationIsolatesMalformedPresentField(t *testing.T) {
	for _, documentation := range []any{
		nil, "text", []any{}, map[string]any{}, make(chan int), strings.Repeat("x", (8<<20)+1),
		map[string]any{"common": nil, "byType": map[string]any{"LINE": "raw"}},
		map[string]any{"common": " ", "byType": map[string]any{"LINE": "raw"}},
		map[string]any{"common": "common", "byType": nil},
		map[string]any{"common": "common", "byType": "raw"},
		map[string]any{"common": "common", "byType": map[string]any{"PIE": "raw"}},
		map[string]any{"common": "common", "byType": map[string]any{"LINE": nil}},
		map[string]any{"common": "common", "byType": map[string]any{"LINE": 1}},
		map[string]any{"common": "common", "byType": map[string]any{"LINE": "\n\t"}},
	} {
		body := map[string]any{"LINE": map[string]any{"chartType": "LINE"}, "documentation": documentation}
		result, diagnostic, err := ProjectChartTemplateResponse(body, []string{"LINE"}, false)
		if err != nil || diagnostic == "" || len(result) != 1 || !reflect.DeepEqual(result["templates"], map[string]any{"LINE": body["LINE"]}) {
			t.Fatalf("documentation failure was not isolated: result=%#v diagnostic=%s err=%v", result, diagnostic, err)
		}
	}
	body := map[string]any{
		"LINE": map[string]any{"chartType": "LINE"}, "PIE": map[string]any{"chartType": "PIE"},
		"documentation": map[string]any{"common": "common", "byType": map[string]any{"LINE": "raw"}},
	}
	result, diagnostic, err := ProjectChartTemplateResponse(body, []string{"LINE", "PIE"}, false)
	if err != nil || diagnostic == "" || len(result) != 1 || !reflect.DeepEqual(result["templates"], map[string]any{"LINE": body["LINE"], "PIE": body["PIE"]}) {
		t.Fatalf("incomplete documentation leaked or lost templates: %#v %s %v", result, diagnostic, err)
	}
	for _, config := range []any{nil, "text", map[string]any{"chartType": "PIE"}, map[string]any{"chartType": "LINE", "invalid": make(chan int)}} {
		body["LINE"] = config
		if result, diagnostic, err := ProjectChartTemplateResponse(body, []string{"LINE"}, false); err == nil || result != nil || diagnostic != "" {
			t.Fatal("invalid configuration produced a success or documentation-only diagnostic")
		}
	}
	if result, diagnostic, err := ProjectChartTemplateResponse(map[string]any{"PIE": map[string]any{"chartType": "PIE"}}, []string{"LINE"}, false); err == nil || result != nil || diagnostic != "" {
		t.Fatal("missing configuration produced a partial result")
	}
}

func TestCrossPlatformCoverageStructuredTemplateProjection(t *testing.T) {
	if _, err := ProjectStructuredChartTemplates(make(chan int), []string{"LINE"}); err == nil {
		t.Fatal("unserializable template value accepted")
	}
	templates, err := ProjectStructuredChartTemplates(map[string]any{"LINE": map[string]any{"chartType": "LINE"}}, []string{"LINE"})
	if err != nil || len(templates) != 1 {
		t.Fatalf("%#v %v", templates, err)
	}
}
