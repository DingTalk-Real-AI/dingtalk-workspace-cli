// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package helpers

import (
	"errors"
	"reflect"
	"testing"
)

func TestCrossPlatformCoverageAitableCreateKeepsExplicitObjectDespiteSharedName(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		tool string
		want map[string]any
	}{
		{"kanban", []string{"view", "create", "--base-id", "B", "--table-id", "T", "--view-type", "Kanban", "--name", "项目看板"}, "create_view", map[string]any{"baseId": "B", "tableId": "T", "viewType": "Kanban", "viewName": "项目看板"}},
		{"dashboard", []string{"dashboard", "create", "--base-id", "B", "--name", "项目看板"}, "create_dashboard", map[string]any{"baseId": "B", "config": map[string]any{"name": "项目看板"}}},
		{"dashboard config only", []string{"dashboard", "create", "--base-id", "B", "--config", `{"name":"项目看板"}`}, "create_dashboard", map[string]any{"baseId": "B", "config": map[string]any{"name": "项目看板"}}},
		{"grid", []string{"view", "create", "--base-id", "B", "--table-id", "T", "--view-type", "Grid", "--name", "项目看板"}, "create_view", map[string]any{"baseId": "B", "tableId": "T", "viewType": "Grid", "viewName": "项目看板"}},
	} {
		for _, failed := range []bool{false, true} {
			t.Run(tc.name+map[bool]string{false: "/success", true: "/failure"}[failed], func(t *testing.T) {
				caller := &aitableAppCaller{}
				if failed {
					caller.err = errors.New("service unavailable")
				}
				err := executeAitableImprovementForTest(t, caller, tc.args...)
				if (err != nil) != failed {
					t.Fatalf("error = %v, failed = %v", err, failed)
				}
				if len(caller.calls) != 1 || caller.calls[0].toolName != tc.tool || !reflect.DeepEqual(caller.calls[0].args, tc.want) {
					t.Fatalf("object changed or extra write attempted: %#v", caller.calls)
				}
			})
		}
	}
}
