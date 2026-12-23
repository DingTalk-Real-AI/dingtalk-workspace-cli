// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package helpers

import (
	"testing"
)

func TestCrossPlatformCoverageCollectJSONMLMediaItemsFindsTableCellAndBodyMedia(t *testing.T) {
	blocks := []any{
		map[string]any{
			"id":     "block-1",
			"jsonml": `["p",{"uuid":"block-1"},"plain text"]`,
		},
		map[string]any{
			"id":     "block-2",
			"jsonml": `["table",{"uuid":"block-2"},["tc",{},["card",{"cardType":"hetu","resourceId":"11111111-2222-3333-4444-555555555555","name":"无标题演示文稿.pptx","metadata":{"id":"99999999-8888-7777-6666-555555555555","type":"application/x-alidocs-plugin-attachment"}}]]]`,
		},
		map[string]any{
			"id":     "block-3",
			"jsonml": `["p",{"uuid":"block-3"},["img",{"resourceId":"aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee","src":"https://oss.example.com/img.png"}]]`,
		},
	}
	rows := CollectJSONMLMediaItems(blocks)
	if len(rows) != 2 {
		t.Fatalf("rows = %#v", rows)
	}
	if rows[0]["resourceId"] != "11111111-2222-3333-4444-555555555555" || rows[0]["location"] != "table-cell" || rows[0]["blockId"] != "block-2" || rows[0]["name"] != "无标题演示文稿.pptx" {
		t.Fatalf("table-cell row = %#v", rows[0])
	}
	if rows[1]["resourceId"] != "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee" || rows[1]["location"] != "body" || rows[1]["blockId"] != "block-3" || rows[1]["resourceUrl"] != "https://oss.example.com/img.png" {
		t.Fatalf("body image row = %#v", rows[1])
	}
}

func TestCrossPlatformCoverageCollectJSONMLMediaItemsHandlesDirectArraysAndNestedTables(t *testing.T) {
	blocks := []any{
		[]any{"table", map[string]any{"uuid": "tbl-outer"},
			[]any{"tc", map[string]any{},
				[]any{"table", map[string]any{"uuid": "tbl-inner"},
					[]any{"tc", map[string]any{},
						[]any{"card", map[string]any{"resourceId": "cccccccc-dddd-eeee-ffff-000000000000", "resourceUrl": "https://oss.example.com/att.bin"}},
					},
				},
			},
		},
	}
	rows := CollectJSONMLMediaItems(blocks)
	if len(rows) != 1 || rows[0]["location"] != "table-cell" || rows[0]["blockId"] != "tbl-outer" || rows[0]["resourceId"] != "cccccccc-dddd-eeee-ffff-000000000000" {
		t.Fatalf("nested table rows = %#v", rows)
	}
}

func TestCrossPlatformCoverageMergeMediaItemsDedupesBodyAndKeepsTableCellRows(t *testing.T) {
	body := []map[string]any{
		{"blockId": "block-1", "resourceId": "shared-id-1", "resourceUrl": "https://oss.example.com/body.png"},
	}
	nested := []map[string]any{
		{"blockId": "block-1", "resourceId": "shared-id-1", "location": "body"},
		{"blockId": "block-2", "resourceId": "shared-id-1", "location": "table-cell"},
		{"blockId": "block-2", "resourceId": "shared-id-1", "location": "table-cell"},
		{"blockId": "block-3", "resourceUrl": "https://oss.example.com/table.png", "location": "table-cell"},
	}
	merged := MergeMediaItems(body, nested)
	if len(merged) != 3 {
		t.Fatalf("merged = %#v", merged)
	}
	if merged[0]["resourceId"] != "shared-id-1" || merged[1]["location"] != "table-cell" || merged[2]["resourceUrl"] != "https://oss.example.com/table.png" {
		t.Fatalf("merged order/content = %#v", merged)
	}
}

func TestCrossPlatformCoverageMergeMediaItemsKeepsRowsWithoutIdentityKeys(t *testing.T) {
	merged := MergeMediaItems(
		[]map[string]any{{"blockId": "block-1", "name": "no-id-row"}},
		nil,
	)
	if len(merged) != 1 || merged[0]["name"] != "no-id-row" {
		t.Fatalf("rows without resourceId/resourceUrl must pass through: %#v", merged)
	}
}

func TestCrossPlatformCoverageCollectJSONMLMediaItemsSkipsMalformedElementsAndBareMediaMaps(t *testing.T) {
	blocks := []any{
		[]any{"only-tag"},
		[]any{123, map[string]any{}},
		[]any{"  ", map[string]any{}},
		[]any{"card", "attrs-not-map"},
		[]any{"not-an-element"},
		map[string]any{"wrapper": map[string]any{"resourceId": "bare-map-id", "name": "bare.png"}},
	}
	rows := CollectJSONMLMediaItems(blocks)
	if len(rows) != 1 {
		t.Fatalf("rows = %#v", rows)
	}
	row := rows[0]
	if row["resourceId"] != "bare-map-id" || row["name"] != "bare.png" || row["location"] != "body" {
		t.Fatalf("bare media map row = %#v", row)
	}
}
