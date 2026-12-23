// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package shortcut

import (
	"fmt"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/cmdutil"
)

// LocalSearchTimeParam declares the reviewed input formats for a search bound.
func LocalSearchTimeParam(name string) contract.ParamDecl {
	return contract.ParamDecl{Name: name, AnyOf: []contract.FormatAlternative{
		{Format: "date"}, {Format: "date-time"}, {Pattern: contract.LocalSearchTimePattern},
	}}
}

// ParseLocalSearchTime parses an explicit search bound in the process time zone
// unless the input supplies its own offset. The date result identifies an
// entire calendar day when a caller is constructing a range.
func ParseLocalSearchTime(flag, value string) (parsed time.Time, date bool, err error) {
	for _, layout := range cmdutil.FlexTimeLayouts {
		switch layout {
		case "2006/01/02 15:04:05", "2006/01/02", "20060102":
			continue
		}
		if parsed, err = time.ParseInLocation(layout, value, time.Local); err == nil {
			return parsed, layout == time.DateOnly, nil
		}
	}
	return time.Time{}, false, apperrors.NewValidation(fmt.Sprintf("--%s 必须是 YYYY-MM-DD、本地日期时间或 RFC3339 时间", flag))
}

// LocalSearchBounds returns optional time bounds. A date end (or a date start
// without an end) uses the next local midnight as an exclusive upper bound.
func LocalSearchBounds(startValue, endValue string) (start, end time.Time, exclusiveEnd bool, err error) {
	var startDate bool
	if startValue != "" {
		start, startDate, err = ParseLocalSearchTime("start", startValue)
		if err != nil {
			return
		}
	}
	if endValue != "" {
		end, exclusiveEnd, err = ParseLocalSearchTime("end", endValue)
		if err != nil {
			return
		}
	} else if startDate {
		end, exclusiveEnd = start, true
	}
	if exclusiveEnd {
		end = end.AddDate(0, 0, 1)
	}
	return
}
