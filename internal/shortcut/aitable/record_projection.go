// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package aitable

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

const projectedVerification = "verified_with_projection"
const projectionWarning = "服务端转换了字段值，已核对可比较部分；unprovableFields 列出无法逐值验证的字段。"

// Both the CLI help and schema selection describe the same read-back receipt.
const recordProjectionHelp = "记录回读为 " + projectedVerification + " 时成功退出（0），可继续原计划的后续分片。verification.unprovableFields 列出服务端转换后无法逐值证实的字段 ID，warnings 说明原因。投影成功不授权重放写入。"
const recordReadbackHelp = recordProjectionHelp + "普通记录校验中，字段目录读取或映射失败返回 verification.status=failed、verification.readback=unavailable，停止只读退避。实质字段不符返回 failed/mismatch。只有记录可见性延迟进入 pending。"

func markProjected(verification map[string]any, fields []string) {
	if len(fields) > 0 {
		verification["status"] = projectedVerification
		verification["readback"] = projectedVerification
		verification["unprovableFields"] = fields
	}
}

func reportProjected(result *compositeResult, fields []string) {
	if len(fields) > 0 {
		slices.Sort(fields)
		markProjected(result.Verification, slices.Compact(fields))
		result.Warnings = append(result.Warnings, projectionWarning)
	}
}

// All conversions require the field's actual schema. An absent value may never
// be justified by a projection of a non-empty request.
func projectedRecordValue(got, want any, fieldType string) bool {
	switch strings.ToLower(fieldType) {
	case "currency":
		actual, ok := got.(string)
		a, aok := recordNumericValue(got)
		b, bok := recordNumericValue(want)
		if !ok || !aok || !bok || strings.ContainsAny(actual, "eE") {
			return false
		}
		_, frac, _ := strings.Cut(actual, ".")
		return b.FloatString(len(frac)) == a.FloatString(len(frac))
	case "user", "department", "group":
		return projectedIdentities(got, want, strings.ToLower(fieldType))
	case "richtext":
		actual, _ := got.(map[string]any)
		expected, _ := want.(map[string]any)
		a, aok := actual["markdown"].(string)
		b, bok := expected["markdown"].(string)
		return aok && bok && len(expected) == 1 && richTextSkeleton(a) == richTextSkeleton(b)
	}
	return false
}

func recordIdentity(value any) string {
	switch v := value.(type) {
	case string:
		return strings.TrimSpace(v)
	case int, int64, float64, json.Number:
		raw, _ := json.Marshal(v)
		return string(raw)
	}
	return ""
}

// Match comparable identities before consuming the remaining IDs for opaque
// references. A single converted reference must never mask a changed sibling.
func projectedIdentities(got, want any, kind string) bool {
	actual, ok := got.([]any)
	expected, wok := want.([]any)
	if !ok || !wok || len(actual) != len(expected) {
		return false
	}
	key := map[string]string{"department": "deptId", "group": "cid", "user": "userId"}[kind]
	ref := map[string]string{"group": "openConversationId", "user": "userRef"}[kind]
	counts := map[[2]string]int{}
	references := map[string]int{}
	opaque := 0
	for _, raw := range expected {
		item, _ := raw.(map[string]any)
		if ref != "" && recordIdentity(item[ref]) != "" && len(item) == 1 {
			references[recordIdentity(item[ref])]++
			opaque++
			continue
		}
		id := recordIdentity(item[key])
		corp := recordIdentity(item["corpId"])
		if id == "" || len(item) != 1+boolCount(kind == "user") || (kind == "user" && corp == "") {
			return false
		}
		counts[[2]string{id, corp}]++
	}
	for _, raw := range actual {
		item, _ := raw.(map[string]any)
		id := recordIdentity(item[key])
		corp := recordIdentity(item["corpId"])
		if id == "" || (kind == "user" && corp == "") {
			return false
		}
		identity := [2]string{id, corp}
		if counts[identity] > 0 {
			counts[identity]--
		} else {
			// If the source ID is echoed it is comparable, even when the
			// same row also carries an internal ID.
			if source := recordIdentity(item[ref]); source != "" {
				if references[source] == 0 {
					return false
				}
				references[source]--
			}
			opaque--
		}
	}
	return opaque == 0
}

var richTextParser = goldmark.New().Parser()

// A raw inline anchor, image, or custom element still carries content. Only
// discard recognized presentation tags and spans containing a style alone.
var richTextStyleTag = regexp.MustCompile(`(?i)^</?(?:strong|b|em|i|u|s|del)>$|^</span>$|^<span(?:\s+style\s*=\s*(?:"[^"]*"|'[^']*'))?\s*>$`)

// Length-delimited text and link runs preserve link positions, destinations
// and labels while permitting changes to emphasis and other inline styling.
func richTextSkeleton(markdown string) string {
	source := []byte(markdown)
	root := richTextParser.Parse(text.NewReader(source))
	var out, plain strings.Builder
	flush := func() {
		value := strings.Join(strings.Fields(plain.String()), " ")
		fmt.Fprintf(&out, "T%d:%s", len(value), value)
		plain.Reset()
	}
	_ = ast.Walk(root, func(n ast.Node, enter bool) (ast.WalkStatus, error) {
		switch node := n.(type) {
		case *ast.Link, *ast.Image:
			flush()
			if enter {
				var dest []byte
				if link, ok := node.(*ast.Link); ok {
					dest = link.Destination
				} else {
					dest = node.(*ast.Image).Destination
				}
				fmt.Fprintf(&out, "%s%d:%s", n.Kind(), len(dest), dest)
			} else {
				out.WriteByte('/')
			}
		case *ast.AutoLink:
			if enter {
				flush()
				fmt.Fprintf(&out, "Link%d:%s", len(node.URL(source)), node.URL(source))
				plain.Write(node.Label(source))
				flush()
				out.WriteByte('/')
			}
		case *ast.Text:
			if enter {
				plain.Write(node.Value(source))
				if node.SoftLineBreak() || node.HardLineBreak() {
					plain.WriteByte(' ')
				}
			}
		case *ast.RawHTML:
			if enter {
				tag := node.Segments.Value(source)
				if !richTextStyleTag.Match(tag) {
					plain.Write(tag)
				}
			}
		default:
			if n.Type() == ast.TypeBlock && enter {
				plain.WriteByte(' ')
				if !n.HasChildren() {
					plain.Write(n.Lines().Value(source))
				}
			}
		}
		return ast.WalkContinue, nil
	})
	flush()
	return out.String()
}
