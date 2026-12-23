// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0.

package cmdutil

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
)

func TestCrossPlatformCoverageFlexibleTimeZones(t *testing.T) {
	for _, tc := range []struct{ zone, input, want string }{
		{"Asia/Shanghai", "2026-12-09T20:00:00Z", "2026-12-09T20:00:00Z"},
		{"America/New_York", "2026-12-09T23:01:02.123456-07:00", "2026-12-09T23:01:02.123456-07:00"},
		{"America/New_York", "2026-11-20", "2026-11-20T00:00:00-05:00"},
		{"", "2026-11-20 13:42", "2026-11-20T13:42:00+08:00"},
		{"", "20261120", "2026-11-20T00:00:00+08:00"},
		{"invalid/zone", "1774332000", "2026-03-24T06:00:00Z"},
		{"invalid/zone", "1774332000000", "2026-03-24T06:00:00Z"},
	} {
		t.Setenv("DWS_TIMEZONE", tc.zone)
		got, err := ParseFlexibleTime("start", tc.input)
		if err != nil || got.Format(time.RFC3339Nano) != tc.want {
			t.Fatalf("%q in %s = %v, %v; want %s", tc.input, tc.zone, got, err, tc.want)
		}
	}
	for _, tc := range []struct{ zone, value string }{{"", ""}, {"", "invalid"}, {"bad/zone", "2026-11-20"}} {
		t.Setenv("DWS_TIMEZONE", tc.zone)
		_, err := ParseISOTimeToMillis("end", tc.value)
		var classified timeInputError
		if !errors.As(err, &classified) || classified.ExitCode() != 3 || classified.ErrorCategory() != "validation" {
			t.Fatalf("unclassified %v", err)
		}
	}
}

func TestCrossPlatformCoverageGlobalFlagSuggestionDistance(t *testing.T) {
	root := &cobra.Command{Use: "dws"}
	root.PersistentFlags().String("client-id", "", "")
	leaf := &cobra.Command{Use: "list"}
	root.AddCommand(leaf)
	leaf.InheritedFlags()
	for _, tc := range []struct {
		name    string
		suggest bool
	}{{"clint-id", true}, {"parent-id", false}, {"dient-id", false}} {
		fix := SuggestFlagFix(leaf, fmt.Errorf("unknown flag: --%s", tc.name))
		if strings.Contains(fix.Suggestion, "Did you mean --client-id") != tc.suggest || fix.AutoFixFlag != "" {
			t.Fatalf("%s: %+v", tc.name, fix)
		}
	}
}
