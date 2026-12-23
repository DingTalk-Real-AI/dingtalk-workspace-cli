package main

import "reflect"

// The checker executes from the trusted base, independently of candidate code.
const localSearchTimeAlternatives = `[{"format":"date"},{"format":"date-time"},{"pattern":"^[0-9]{4}-(0[1-9]|1[0-2])-(0[1-9]|[12][0-9]|3[01])(T| +)([0-9]|[01][0-9]|2[0-3]):[0-5][0-9](:[0-5][0-9]([.,][0-9]+)?)?$"}]`

func compatibleReviewedLocalSearchTime(toolPath, name string, oldTool, newTool toolSchema) bool {
	var cliPath string
	switch toolPath {
	case "chat/chat.shortcut_search_msg":
		if name != "start" && name != "end" && name != "start-time" && name != "end-time" {
			return false
		}
		cliPath = "chat +search-msg"
	case "minutes/minutes.shortcut_search":
		if name != "start" && name != "end" {
			return false
		}
		cliPath = "minutes +search"
	default:
		return false
	}
	if oldTool.PrimaryCLIPath != cliPath || newTool.PrimaryCLIPath != cliPath {
		return false
	}
	old, oldExists := oldTool.Parameters[name]
	next, newExists := newTool.Parameters[name]
	if !oldExists || !newExists || old.Type != `"string"` || old.Required || old.CLIRequired ||
		old.Format != "date-time" || old.AnyOf != "" || next.Format != "" || next.AnyOf != localSearchTimeAlternatives {
		return false
	}
	old.Format, old.AnyOf = next.Format, next.AnyOf
	return reflect.DeepEqual(old, next)
}
