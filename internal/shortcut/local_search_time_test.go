// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package shortcut

import (
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestCrossPlatformCoverageLocalSearchTimeBounds(t *testing.T) {
	loc := time.FixedZone("UTC+08", 8*60*60)
	testseam.Swap(t, &time.Local, loc)
	midnight := time.Date(2026, 11, 20, 0, 0, 0, 0, loc)
	for _, tc := range []struct {
		start, end         string
		wantStart, wantEnd time.Time
		exclusive          bool
	}{
		{},
		{"2026-11-20", "", midnight, midnight.AddDate(0, 0, 1), true},
		{"", "2026-11-20", time.Time{}, midnight.AddDate(0, 0, 1), true},
		{"2026-11-20 00:00", "2026-11-19T21:00:00Z", midnight, midnight.Add(5 * time.Hour), false},
	} {
		start, end, exclusive, err := LocalSearchBounds(tc.start, tc.end)
		if err != nil || !start.Equal(tc.wantStart) || !end.Equal(tc.wantEnd) || exclusive != tc.exclusive {
			t.Errorf("bounds(%q, %q) = %v, %v, %t, %v", tc.start, tc.end, start, end, exclusive, err)
		}
	}
	for _, pair := range [][2]string{{"2026/11/20", ""}, {"2026-11-20", "20261121"}} {
		if _, _, _, err := LocalSearchBounds(pair[0], pair[1]); err == nil {
			t.Errorf("accepted invalid date in %q", pair)
		}
	}
}

func TestCrossPlatformCoverageLocalSearchTimeParameter(t *testing.T) {
	start, end := LocalSearchTimeParam("start"), LocalSearchTimeParam("end")
	if start.Name != "start" || end.Name != "end" || !contract.IsLocalSearchTimeUnion(start.AnyOf) {
		t.Fatalf("unexpected declarations: %#v %#v", start, end)
	}
	start.AnyOf[0].Format = "time"
	if !contract.IsLocalSearchTimeUnion(end.AnyOf) {
		t.Fatalf("changing the start declaration changed the end declaration: %#v", end.AnyOf)
	}
}
