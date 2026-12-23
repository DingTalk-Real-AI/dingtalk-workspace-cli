// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package output

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/itchyny/gojq"
	"github.com/spf13/cobra"
)

// Optional envelope members may be legitimately absent.
var optionalResultKeys = []string{
	"error", "meta", "operation", "pagination", "warnings", "warning", "_notice", "identity", "dry_run",
	"complete", "stopReason", "truncated", "hasMore", "nextCursor", "nextToken", "nextPageToken", "next_command",
}

func jqDiagnosticWriter(cmd *cobra.Command, stderr io.Writer, jq string) io.Writer {
	if cmd != nil && strings.TrimSpace(jq) != "" {
		if quiet, _ := cmd.Flags().GetBool("quiet"); quiet {
			return io.Discard
		}
	}
	return stderr
}

func jqMissHint(query *gojq.Query, payload any) string {
	object, ok := payload.(map[string]any)
	if !ok || len(object) == 0 {
		return ""
	}
	key := jqMissingRootKey(query, object, false)
	if key == "" {
		return ""
	}
	details := fmt.Sprintf("available top-level keys: [%s]", strings.Join(sortedMapKeys(object), ", "))
	for _, container := range []string{"data", "result"} {
		if inner, ok := object[container].(map[string]any); ok && len(inner) > 0 {
			details += fmt.Sprintf("; .%s keys: [%s]", container, strings.Join(sortedMapKeys(inner), ", "))
		}
	}
	return fmt.Sprintf("--jq 读取的顶层路径 %q 不在本次返回中，空值不代表没有数据 (%s)", "."+key, details)
}

// Inspect lookups that evaluate against the input object. Inputs to the right
// of a pipe, and iteration filters such as map, have a different receiver.
// A short-circuiting generator may stop before the right branch of a comma.
func jqMissingRootKey(query *gojq.Query, object map[string]any, skipCommaRight bool) string {
	if query == nil {
		return ""
	}
	if query.Term == nil {
		if query.Op == gojq.OpAlt {
			return "" // The expression already handles absence.
		}
		key := jqMissingRootKey(query.Left, object, skipCommaRight)
		if key == "" && query.Op == gojq.OpComma && !skipCommaRight {
			return jqMissingRootKey(query.Right, object, false)
		}
		return key
	}
	switch term := query.Term; term.Type {
	case gojq.TermTypeIndex:
		return absentJQKey(jqIndexKey(term.Index), object)
	case gojq.TermTypeIdentity:
		if len(term.SuffixList) != 0 {
			return absentJQKey(jqIndexKey(term.SuffixList[0].Index), object)
		}
	case gojq.TermTypeArray:
		return jqMissingRootKey(term.Array.Query, object, skipCommaRight)
	case gojq.TermTypeQuery:
		return jqMissingRootKey(term.Query, object, skipCommaRight)
	case gojq.TermTypeObject:
		for _, field := range term.Object.KeyVals {
			key := jqMissingRootKey(field.Val, object, skipCommaRight)
			if field.Val == nil {
				if field.KeyString != nil && len(field.KeyString.Queries) == 0 {
					key = absentJQKey(field.KeyString.Str, object)
				} else {
					key = absentJQKey(field.Key, object)
				}
			}
			if key != "" {
				return key
			}
		}
	case gojq.TermTypeFunc:
		args := term.Func.Args
		switch term.Func.Name {
		case "select", "last":
			for _, arg := range args {
				if key := jqMissingRootKey(arg, object, skipCommaRight); key != "" {
					return key
				}
			}
		case "first", "isempty":
			if len(args) == 1 {
				return jqMissingRootKey(args[0], object, true)
			}
		case "any", "all":
			// The two-argument form evaluates its generator on the input.
			// Its condition and the one-argument form inspect each element.
			if len(args) == 2 {
				return jqMissingRootKey(args[0], object, true)
			}
		}
	}
	return ""
}

func jqIndexKey(index *gojq.Index) string {
	if index == nil || index.IsSlice {
		return ""
	}
	if index.Name != "" {
		return index.Name
	}
	if str := index.Str; str != nil && len(str.Queries) == 0 {
		return str.Str
	}
	if key := index.Start; key != nil && key.Term != nil && key.Term.Type == gojq.TermTypeString &&
		len(key.Term.Str.Queries) == 0 && len(key.Term.SuffixList) == 0 {
		return key.Term.Str.Str
	}
	return ""
}

func absentJQKey(key string, object map[string]any) string {
	if _, exists := object[key]; exists || slices.Contains(optionalResultKeys, key) {
		return ""
	}
	return key
}
