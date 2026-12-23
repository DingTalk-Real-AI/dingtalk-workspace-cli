// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package app

import (
	"strings"
	"testing"
)

// service-window 与 whiteboard 同形态：端点在 edition 补充服务里，
// Cobra 树由 helpers 显式注册；命令面登记在内置灰度，测试用已命中身份。
func TestCrossPlatformCoverageRootHelpListsServiceWindow(t *testing.T) {
	out := executeHelpOutputWithRoot(t, newECTrialTestRoot(), "--help")
	if !strings.Contains(out, "Discovered MCP Services:") {
		t.Fatalf("root help missing service section:\n%s", out)
	}
	if !strings.Contains(out, "service-window") {
		t.Fatalf("root help does not list service-window:\n%s", out)
	}
	if !strings.Contains(out, "钉钉服务窗") {
		t.Fatalf("root help does not render service-window short:\n%s", out)
	}
}

func TestCrossPlatformCoverageServiceWindowHelpShowsGroupAndLeaf(t *testing.T) {
	out := executeHelpOutputWithRoot(t, newECTrialTestRoot(), "service-window", "--help")
	for _, want := range []string{"dws service-window", "article", "tag", "my", "follower", "文档解析与数据统计"} {
		if !strings.Contains(out, want) {
			t.Fatalf("dws service-window --help missing %q:\n%s", want, out)
		}
	}

	leaf := executeHelpOutputWithRoot(t, newECTrialTestRoot(), "service-window", "article", "stat", "--help")
	for _, want := range []string{
		"dws service-window article stat",
		"Related skills:",
		"dingtalk-shared",
		"references/schema-usage.md",
		"Safety:",
		"--record-id",
	} {
		if !strings.Contains(leaf, want) {
			t.Fatalf("dws service-window article stat --help missing %q:\n%s", want, leaf)
		}
	}
}
