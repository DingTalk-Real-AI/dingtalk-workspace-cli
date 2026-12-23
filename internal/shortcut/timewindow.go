// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package shortcut

import "time"

// MaxLookbackDays is the common upper bound of the --days flag.
const MaxLookbackDays = 3650

// LookbackWindow uses calendar days in the reference time's location. Callers
// keep ownership of flag validation and of their endpoint's time boundaries.
func LookbackWindow(now time.Time, days int) (start, end time.Time) {
	return now.AddDate(0, 0, -days), now
}
