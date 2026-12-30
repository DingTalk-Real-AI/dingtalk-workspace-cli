// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package cmdutil

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // Ship IANA locations on systems without a zoneinfo database.
)

// FlexTimeLayouts is the ordered list of time formats tried by ParseISOTimeToMillis.
var FlexTimeLayouts = []string{
	time.RFC3339,
	"2006-01-02T15:04:05Z",
	"2006-01-02T15:04:05-07:00",
	"2006-01-02T15:04:05",
	"2006-01-02 15:04:05",
	"2006-01-02T15:04",
	"2006-01-02 15:04",
	"2006-01-02",
	"2006/01/02 15:04:05",
	"2006/01/02",
	"20060102",
}

// timeInputError supplies the same classification to legacy and unified callers.
type timeInputError struct{ error }

func (timeInputError) ExitCode() int         { return 3 }
func (timeInputError) ErrorCategory() string { return "validation" }

// ParseFlexibleTime retains an explicit offset. Only wall-clock inputs depend
// on DWS_TIMEZONE. Ten and thirteen decimal digits denote seconds and millis.
func ParseFlexibleTime(flagName, value string) (time.Time, error) {
	value = strings.Trim(strings.TrimSpace(value), "\"'")
	if value == "" {
		return time.Time{}, timeInputError{fmt.Errorf("flag --%s is required", flagName)}
	}
	if isDecimalDigits(value) && (len(value) == 10 || len(value) == 13) {
		n, _ := strconv.ParseInt(value, 10, 64) // at most thirteen decimal digits
		if len(value) == 10 {
			return time.Unix(n, 0).UTC(), nil
		}
		return time.UnixMilli(n).UTC(), nil
	}
	if instant, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return instant, nil
	}
	loc, err := timeInputLocation()
	if err != nil {
		return time.Time{}, err
	}
	for _, layout := range FlexTimeLayouts {
		if instant, err := time.ParseInLocation(layout, value, loc); err == nil {
			return instant, nil
		}
	}
	return time.Time{}, timeInputError{fmt.Errorf("cannot parse time for --%s (input: %q)\n  hint: supported formats: RFC3339, YYYY-MM-DD HH:mm:ss, YYYY-MM-DD", flagName, value)}
}

func timeInputLocation() (*time.Location, error) {
	zone := strings.TrimSpace(os.Getenv("DWS_TIMEZONE"))
	if zone == "" {
		zone = "Asia/Shanghai"
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return nil, timeInputError{fmt.Errorf("invalid DWS_TIMEZONE %q: %w", zone, err)}
	}
	return loc, nil
}

// ParseISOTimeToMillis projects the shared parser onto epoch milliseconds.
func ParseISOTimeToMillis(flagName, value string) (int64, error) {
	instant, err := ParseFlexibleTime(flagName, value)
	if err != nil {
		return 0, err
	}
	return instant.UnixMilli(), nil
}

// ParseCalendarListBoundary returns epoch milliseconds for list_calendar_events.
// A date-only --end includes that day, but the service excludes its upper bound.
func ParseCalendarListBoundary(flagName, value string) (int64, error) {
	instant, err := ParseFlexibleTime(flagName, value)
	if err != nil {
		return 0, err
	}
	// Keep the original date in UTC: parsing a missing local midnight can
	// normalize it to the previous day. Explicit instants must not move.
	raw := strings.Trim(strings.TrimSpace(value), "\"'")
	for _, layout := range []string{time.DateOnly, "2006/01/02", "20060102"} {
		if day, err := time.Parse(layout, raw); err == nil {
			if flagName == "end" {
				day = day.AddDate(0, 0, 1)
			}
			return calendarDayStart(day, instant.Location()).UnixMilli(), nil
		}
	}
	return instant.UnixMilli(), nil
}

// CalendarListDayWindow includes today through the validated day offset.
// Add dates in UTC before resolving either local boundary: a midnight gap
// must not carry its shifted wall clock into the other end of the interval.
func CalendarListDayWindow(now time.Time, days int) (start, end int64, err error) {
	loc, err := timeInputLocation()
	if err != nil {
		return 0, 0, err
	}
	today, err := time.Parse(time.DateOnly, now.In(loc).Format(time.DateOnly))
	if err != nil {
		return 0, 0, timeInputError{err}
	}
	return calendarDayStart(today, loc).UnixMilli(), calendarDayStart(today.AddDate(0, 0, days+1), loc).UnixMilli(), nil
}

// Walk zone intervals from before the earliest possible local midnight.
// Pick the first occurrence on a rollback, or the first valid time after a gap.
func calendarDayStart(day time.Time, loc *time.Location) time.Time {
	cursor := day.Add(-24 * time.Hour).In(loc)
	for {
		_, offset := cursor.Zone()
		midnight := day.Add(-time.Duration(offset) * time.Second)
		if midnight.Before(cursor) {
			return cursor
		}
		_, next := cursor.ZoneBounds()
		if next.IsZero() || !next.After(cursor) || midnight.Before(next) {
			return midnight.In(loc)
		}
		cursor = next
	}
}

func isDecimalDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// ValidateTimeRange checks that endMs is strictly after startMs.
func ValidateTimeRange(startMs, endMs int64) error {
	if endMs <= startMs {
		return fmt.Errorf("--end must be after --start\n  hint: swap the values or adjust the time range")
	}
	return nil
}
