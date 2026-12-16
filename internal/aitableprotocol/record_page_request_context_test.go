// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package aitableprotocol

import (
	"context"
	"testing"
)

func TestCrossPlatformCoverageRecordPageRequestContext(t *testing.T) {
	parent := context.Background()
	bounded := WithSingleRecordPageRequest(parent)

	cases := []struct {
		name    string
		ctx     context.Context
		product string
		tool    string
		want    bool
	}{
		{"bounded record query", bounded, "aitable", "query_records", true},
		{"original context", parent, "aitable", "query_records", false},
		{"other product", bounded, "aitable-helper", "query_records", false},
		{"other tool", bounded, "aitable", "record_upsert", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsSingleRecordPageRequest(tc.ctx, tc.product, tc.tool); got != tc.want {
				t.Errorf("IsSingleRecordPageRequest(%q, %q) = %t, want %t", tc.product, tc.tool, got, tc.want)
			}
		})
	}
}
