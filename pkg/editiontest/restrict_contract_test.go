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

package editiontest

import (
	"fmt"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
)

type restrictFatalSentinel struct {
	msg string
}

type restrictStubTB struct {
	testing.TB
	logs []string
}

func (s *restrictStubTB) Helper() {}

func (s *restrictStubTB) Log(args ...any) {
	s.logs = append(s.logs, fmt.Sprint(args...))
}

func (s *restrictStubTB) Logf(format string, args ...any) {
	s.logs = append(s.logs, fmt.Sprintf(format, args...))
}

func (s *restrictStubTB) Fatalf(format string, args ...any) {
	panic(restrictFatalSentinel{msg: fmt.Sprintf(format, args...)})
}

func TestCrossPlatformCoverageRestrictContract(t *testing.T) {
	// Valid cases through the public RunContractTests entry point.
	RunContractTests(t, &edition.Hooks{
		Name: "empty-restrict",
		Restrict: func() []edition.CommandRule {
			return nil
		},
	})
	RunContractTests(t, &edition.Hooks{
		Name: "allow-all-and-channel",
		Restrict: func() []edition.CommandRule {
			return []edition.CommandRule{
				{Name: "allow-all"},
				{
					Name:          "with-channel",
					Allow:         []string{"calendar/**"},
					AllowChannels: []string{"api"},
				},
			}
		},
	})

	// Cover empty and informational log branches directly on stub TB too.
	stub := &restrictStubTB{TB: t}
	checkRestrictContract(stub, nil)
	checkRestrictContract(stub, func() []edition.CommandRule { return nil })
	checkRestrictContract(stub, func() []edition.CommandRule {
		return []edition.CommandRule{
			{Name: "open"},
			{Name: "chan", Allow: []string{"auth/**"}, AllowChannels: []string{"api"}},
		}
	})
	if len(stub.logs) != 3 {
		t.Fatalf("logs = %v, want 3 log entries", stub.logs)
	}

	// Cover invalid rule rejection branch (Fatalf).
	var failed string
	func() {
		defer func() {
			if r := recover(); r != nil {
				if s, ok := r.(restrictFatalSentinel); ok {
					failed = s.msg
					return
				}
				panic(r)
			}
		}()
		checkRestrictContract(stub, func() []edition.CommandRule {
			return []edition.CommandRule{{}}
		})
	}()
	if !strings.Contains(failed, "invalid rule set") {
		t.Fatalf("invalid rule failure = %q, want invalid rule set message", failed)
	}
}
