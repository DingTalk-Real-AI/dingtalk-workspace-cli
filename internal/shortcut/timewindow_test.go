// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package shortcut

import (
	"strings"
	"testing"
	"time"
	_ "time/tzdata"
)

func TestCrossPlatformCoverageLookbackDaysFlag(t *testing.T) {
	flag := LookbackDaysFlag()
	if flag.Name != "days" || flag.Type != FlagInt || flag.Default != "" || flag.Required || !strings.Contains(flag.Desc, "1-3650") {
		t.Fatalf("expected optional --days with explicit bounds and no implicit window, got %+v", flag)
	}
}

func TestCrossPlatformCoverageLookbackWindowPreservesCalendarDayAcrossDST(t *testing.T) {
	location, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 3, 8, 12, 0, 0, 0, location)
	start, end := LookbackWindow(now, 1)
	if end != now || start.Hour() != now.Hour() || end.Sub(start) != 23*time.Hour {
		t.Fatalf("window = %v to %v, want one calendar day across the offset change", start, end)
	}
}
