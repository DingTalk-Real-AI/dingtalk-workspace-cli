// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package readnode

import (
	"testing"

	"github.com/spf13/pflag"
)

func TestCrossPlatformCoverageOPT12ResolveReadNode(t *testing.T) {
	for _, sample := range []struct {
		name, node, alias, want string
		invalid                 bool
	}{
		{"missing", " ", "", "", true},
		{"conflict", "node-1", "node-2", "", true},
		{"same ID", "node-1", "node-1", "node-1", false},
		{"direct link", "https://alidocs.dingtalk.com/i/nodes/node-1?view=inline", "node-1", "node-1", false},
		{"public link", "https://alidocs.dingtalk.com/i/p/share-token", "", "https://alidocs.dingtalk.com/i/p/share-token", false},
		{"external URL", "https://example.com/i/nodes/node-1", "", "https://example.com/i/nodes/node-1", false},
		{"nested path", "https://alidocs.dingtalk.com/i/nodes/node-1/extra", "", "https://alidocs.dingtalk.com/i/nodes/node-1/extra", false},
	} {
		t.Run(sample.name, func(t *testing.T) {
			flags := pflag.NewFlagSet(sample.name, pflag.ContinueOnError)
			flags.String("node", sample.node, "")
			flags.String("node-id", sample.alias, "")
			got, err := Resolve(flags, "node-id")
			if got != sample.want || (err != nil) != sample.invalid {
				t.Fatalf("Resolve() = %q, %v", got, err)
			}
		})
	}
}
