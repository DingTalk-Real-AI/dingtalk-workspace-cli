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

package helpers

import (
	"bytes"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
)

func runChatGroupTypeCommand(t *testing.T, caller *pagedCommandCaller, args ...string) error {
	t.Helper()
	InitDepsForTest(t, caller)
	var output bytes.Buffer
	deps.Out.w = &output
	cmd := newChatCommand()
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	cmd.SetArgs(args)
	return corecmd.ExecuteForTest(cmd)
}

func TestCrossPlatformCoverageChatSearchCompatGroupTypePassthrough(t *testing.T) {
	caller := &pagedCommandCaller{}
	if err := runChatGroupTypeCommand(t, caller, "search", "--query", "项目", "--group-type", "internal"); err != nil {
		t.Fatal(err)
	}
	if len(caller.calls) != 1 || caller.calls[0].server != "im" || caller.calls[0].tool != "search_groups" {
		t.Fatalf("calls = %#v", caller.calls)
	}
	if caller.calls[0].args["groupType"] != "INTERNAL" {
		t.Fatalf("args = %#v", caller.calls[0].args)
	}
}

func TestCrossPlatformCoverageChatSearchCompatWithoutGroupTypeKeepsLegacyRequest(t *testing.T) {
	caller := &pagedCommandCaller{}
	if err := runChatGroupTypeCommand(t, caller, "search", "--query", "项目"); err != nil {
		t.Fatal(err)
	}
	if len(caller.calls) != 1 {
		t.Fatalf("calls = %#v", caller.calls)
	}
	if _, present := caller.calls[0].args["groupType"]; present {
		t.Fatalf("absent --group-type must not send groupType: %#v", caller.calls[0].args)
	}
}

func TestCrossPlatformCoverageChatSearchCommonGroupTypePassthrough(t *testing.T) {
	caller := &pagedCommandCaller{}
	if err := runChatGroupTypeCommand(t, caller, "search-common", "--nicks", "one,two", "--group-type", " external "); err != nil {
		t.Fatal(err)
	}
	if len(caller.calls) != 1 || caller.calls[0].tool != "search_common_groups" {
		t.Fatalf("calls = %#v", caller.calls)
	}
	if caller.calls[0].args["groupType"] != "EXTERNAL" {
		t.Fatalf("args = %#v", caller.calls[0].args)
	}
}

func TestCrossPlatformCoverageChatMessageSearchCommonGroupTypePassthrough(t *testing.T) {
	caller := &pagedCommandCaller{}
	if err := runChatGroupTypeCommand(t, caller, "message", "search-common", "--nicks", "one", "--group-type", "NORMAL"); err != nil {
		t.Fatal(err)
	}
	if len(caller.calls) != 1 || caller.calls[0].tool != "search_common_groups" {
		t.Fatalf("calls = %#v", caller.calls)
	}
	if caller.calls[0].args["groupType"] != "NORMAL" {
		t.Fatalf("args = %#v", caller.calls[0].args)
	}
}

func TestCrossPlatformCoverageChatGroupTypeValidationErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
	}{
		{name: "compat search explicit empty", args: []string{"search", "--query", "项目", "--group-type", ""}},
		{name: "compat search invalid", args: []string{"search", "--query", "项目", "--group-type", "Public"}},
		{name: "search-common explicit empty", args: []string{"search-common", "--nicks", "one", "--group-type", ""}},
		{name: "search-common invalid", args: []string{"search-common", "--nicks", "one", "--group-type", "未知"}},
		{name: "message search-common invalid", args: []string{"message", "search-common", "--nicks", "one", "--group-type", "wrong"}},
	} {
		caller := &pagedCommandCaller{}
		err := runChatGroupTypeCommand(t, caller, tc.args...)
		if err == nil {
			t.Fatalf("%s: expected validation error", tc.name)
		}
		if !strings.Contains(err.Error(), "--group-type") {
			t.Fatalf("%s: unexpected error: %v", tc.name, err)
		}
		if len(caller.calls) != 0 {
			t.Fatalf("%s: validation must run before any call: %#v", tc.name, caller.calls)
		}
	}
}
