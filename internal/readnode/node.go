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

// Package readnode resolves node selectors for document and file reads.
package readnode

import (
	"net/url"
	"strings"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/spf13/pflag"
)

// Resolve accepts equivalent spellings when they identify the same node.
func Resolve(flags *pflag.FlagSet, aliases ...string) (string, error) {
	var selected, source string
	for _, name := range append([]string{"node"}, aliases...) {
		raw, _ := flags.GetString(name)
		value := normalize(strings.TrimSpace(raw))
		if value == "" {
			continue
		}
		if selected != "" && value != selected {
			return "", apperrors.NewValidation("--" + source + " 与 --" + name + " 指向不同节点")
		}
		selected, source = value, name
	}
	if selected == "" {
		return "", apperrors.NewValidation("请通过 --node 或 --node-id 提供节点 ID 或文档 URL")
	}
	return selected, nil
}

func normalize(value string) string {
	link, err := url.Parse(value)
	if err != nil || link.Scheme != "https" || link.User != nil || link.Port() != "" ||
		!(strings.EqualFold(link.Hostname(), "alidocs.dingtalk.com") || strings.EqualFold(link.Hostname(), "docs.dingtalk.com")) {
		return value
	}
	// Public share URLs may carry access information. Only convert direct node links.
	node, ok := strings.CutPrefix(strings.TrimSuffix(link.Path, "/"), "/i/nodes/")
	if ok && node != "" && !strings.Contains(node, "/") && node != "." && node != ".." {
		return node
	}
	return value
}
