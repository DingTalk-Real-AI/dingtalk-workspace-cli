// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package contract

// LocalSearchTimePattern describes the lexical form of an offsetless local
// search time. The command still validates the date and applies its time zone.
const LocalSearchTimePattern = `^[0-9]{4}-(0[1-9]|1[0-2])-(0[1-9]|[12][0-9]|3[01])(T| +)([0-9]|[01][0-9]|2[0-3]):[0-5][0-9](:[0-5][0-9]([.,][0-9]+)?)?$`

// IsLocalSearchTimeUnion matches the one reviewed pattern-bearing alternative
// set. Branch order is part of the published shape.
func IsLocalSearchTimeUnion(branches []FormatAlternative) bool {
	return len(branches) == 3 &&
		branches[0] == (FormatAlternative{Format: "date"}) &&
		branches[1] == (FormatAlternative{Format: "date-time"}) &&
		branches[2] == (FormatAlternative{Pattern: LocalSearchTimePattern})
}
