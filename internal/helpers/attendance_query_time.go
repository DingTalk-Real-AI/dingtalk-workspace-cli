// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0.

package helpers

import (
	"fmt"
	"time"
)

const (
	attendanceDateLayout = "2006-01-02"
	attendanceTimeLayout = "2006-01-02 15:04:05"

	AttendanceApprovalDayFormat  = "YYYY-MM-DD、yyyy-MM-dd HH:mm:ss 或带时区的 RFC3339，按 CLI 本地时区取日期"
	AttendanceCheckinStartFormat = "YYYY-MM-DD 或 yyyy-MM-dd HH:mm:ss，纯日期从当天 00:00:00 开始"
	AttendanceCheckinEndFormat   = "YYYY-MM-DD 或 yyyy-MM-dd HH:mm:ss，纯日期截至当天 23:59:59"
)

// ParseAttendanceApprovalDay maps the input to a midnight in the endpoint's
// existing local calendar, including when an explicit offset crosses midnight.
func ParseAttendanceApprovalDay(value string, loc *time.Location) (time.Time, error) {
	if day, err := time.ParseInLocation(attendanceDateLayout, value, loc); err == nil {
		return day, nil
	}
	instant, err := time.ParseInLocation(attendanceTimeLayout, value, loc)
	if err != nil {
		instant, err = time.Parse(time.RFC3339, value)
		if err != nil {
			return time.Time{}, fmt.Errorf("日期格式错误，应为 %s", AttendanceApprovalDayFormat)
		}
	}
	year, month, day := instant.In(loc).Date()
	return time.Date(year, month, day, 0, 0, 0, 0, loc), nil
}

// ParseAttendanceCheckinBound expands bare dates at the endpoint's second
// precision and preserves valid explicit timestamp text on the wire.
func ParseAttendanceCheckinBound(value string, end bool) (time.Time, string, error) {
	if instant, err := time.ParseInLocation(attendanceTimeLayout, value, time.Local); err == nil {
		return instant, value, nil
	}
	day, err := time.ParseInLocation(attendanceDateLayout, value, time.Local)
	if err != nil {
		return time.Time{}, "", fmt.Errorf("日期格式错误，应为 YYYY-MM-DD 或 yyyy-MM-dd HH:mm:ss")
	}
	if end {
		day = day.AddDate(0, 0, 1).Add(-time.Second)
	}
	return day, day.Format(attendanceTimeLayout), nil
}
