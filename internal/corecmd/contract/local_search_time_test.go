// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package contract

import "testing"

func TestCrossPlatformCoverageLocalSearchTimeUnion(t *testing.T) {
	date := FormatAlternative{Format: "date"}
	stamp := FormatAlternative{Format: "date-time"}
	local := FormatAlternative{Pattern: LocalSearchTimePattern}
	for _, tc := range []struct {
		name     string
		branches []FormatAlternative
		want     bool
	}{
		{"reviewed union", []FormatAlternative{date, stamp, local}, true},
		{"two formats only", []FormatAlternative{date, stamp}, false},
		{"reordered formats", []FormatAlternative{stamp, date, local}, false},
		{"different pattern", []FormatAlternative{date, stamp, {Pattern: ".*"}}, false},
		{"extra format on pattern", []FormatAlternative{date, stamp, {Format: "time", Pattern: LocalSearchTimePattern}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsLocalSearchTimeUnion(tc.branches); got != tc.want {
				t.Fatalf("IsLocalSearchTimeUnion(%v) = %v, want %v", tc.branches, got, tc.want)
			}
		})
	}
}
