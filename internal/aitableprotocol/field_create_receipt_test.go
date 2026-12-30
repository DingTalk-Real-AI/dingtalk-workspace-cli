// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package aitableprotocol

import "testing"

func TestCrossPlatformCoverageFormFieldCreateBatchStates(t *testing.T) {
	rejected := map[string]any{"success": false}
	created := map[string]any{"success": true}
	for _, tc := range []struct {
		name string
		data map[string]any
		want string
	}{
		{"missing", nil, ""},
		{"malformed", map[string]any{"results": []any{false}}, ""},
		{"unknown", map[string]any{"results": []any{map[string]any{"success": false, "errorCode": "CREATE_FIELD_OUTCOME_UNKNOWN"}}}, "unknown"},
		{"failed", map[string]any{"results": []any{rejected}}, "failed"},
		{"partial", map[string]any{"results": []any{created, rejected}}, "partial"},
		{"pending", map[string]any{"results": []any{map[string]any{"success": true, "verificationStatus": "pending"}}}, "pending"},
		{"success", map[string]any{"results": []any{created}}, "success"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := CreateFieldsBatchStatus(tc.data); got != tc.want {
				t.Fatalf("status=%q want %q", got, tc.want)
			}
		})
	}
}
