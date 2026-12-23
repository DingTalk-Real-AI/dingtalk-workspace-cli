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
	"github.com/spf13/cobra"

	chathelpers "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers/chat"
)

func init() {
	chathelpers.SetDeps(chathelpers.Deps{
		GroupRunE:                  GroupRunE,
		CallMCPToolOnServer:        CallMCPToolOnServer,
		CallMCPToolOnServerContext: CallMCPToolOnServerContext,
		DeclareLeafMetadata: func(cmd *cobra.Command, spec chathelpers.LeafSpec) *cobra.Command {
			return DeclareLeafMetadata(cmd, LeafSpec{
				Safety:   spec.Safety,
				Validate: spec.Validate,
				Contract: spec.Contract,
			})
		},
	})
}
func newChatToolbarCommand() *cobra.Command { return chathelpers.NewChatToolbarCommand() }
