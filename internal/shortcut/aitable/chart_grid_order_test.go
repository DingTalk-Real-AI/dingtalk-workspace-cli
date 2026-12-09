// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package aitable

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestCrossPlatformCoverageFieldOrderNormalizationBoundaries(t *testing.T) {
	for _, tc := range []struct {
		input any
		want  any
	}{
		{input: nil, want: nil},
		{input: map[string]any{"direction": "ASC"}, want: map[string]any{"direction": "ASC"}},
		{input: []any{nil, 7, map[string]any{"direction": 1}, map[string]any{"direction": "forward"}},
			want: []any{nil, 7, map[string]any{"direction": 1}, map[string]any{"direction": "forward"}}},
	} {
		if got := normalizeFieldOrderDirections(tc.input); !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("invalid or missing rule changed: got=%#v want=%#v", got, tc.want)
		}
	}
}

func TestCrossPlatformCoverageGridViewOrderReadback(t *testing.T) {
	for _, key := range []string{"viewSort", "viewGroup"} {
		for _, input := range []string{"asc", "ASC", "desc", "DESC"} {
			var config map[string]any
			if err := json.Unmarshal([]byte(`{"chartType":"GRID_VIEW","`+key+`":[{"fieldId":"rank","direction":"`+input+`"}]}`), &config); err != nil {
				t.Fatal(err)
			}
			var actual map[string]any
			bytes, _ := json.Marshal(config)
			_ = json.Unmarshal(bytes, &actual)
			rule := actual[key].([]any)[0].(map[string]any)
			rule["direction"] = map[string]string{"asc": "ASC", "ASC": "asc", "desc": "DESC", "DESC": "desc"}[input]
			if !verifyChartConfiguration(map[string]any{"config": actual}, config, nil) {
				t.Fatalf("valid direction projection did not verify: %s %s", key, input)
			}
			if config[key].([]any)[0].(map[string]any)["direction"] != input {
				t.Fatal("verification mutated input")
			}
			rule["fieldId"] = "wrong-field"
			if verifyChartConfiguration(map[string]any{"config": actual}, config, nil) {
				t.Fatal("different sort/group field verified")
			}
			rule["fieldId"] = "rank"
			rule["direction"] = map[string]string{"asc": "desc", "ASC": "desc", "desc": "asc", "DESC": "asc"}[input]
			if verifyChartConfiguration(map[string]any{"config": actual}, config, nil) {
				t.Fatal("opposite direction verified")
			}
		}
	}
	if chartConfigValueMatches("BAR", "viewSort", []any{map[string]any{"direction": "ASC"}}, []any{map[string]any{"direction": "asc"}}) {
		t.Fatal("GRID_VIEW compatibility escaped into another chart type")
	}
}

func TestCrossPlatformCoverageKanbanPresetDirectionReadback(t *testing.T) {
	want := map[string]any{"group": []any{map[string]any{"fieldId": "department", "direction": "ASC"}}}
	view := map[string]any{"viewType": "Kanban", "group": []any{map[string]any{"fieldId": "department", "direction": "asc"}}}
	if !presetViewMatches(view, "Kanban", want) {
		t.Fatal("effective Kanban group direction case did not verify")
	}
	view["group"] = []any{map[string]any{"fieldId": "department", "direction": "desc"}}
	if presetViewMatches(view, "Kanban", want) {
		t.Fatal("opposite Kanban direction verified")
	}
}
