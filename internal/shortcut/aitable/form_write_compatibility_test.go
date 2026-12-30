// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package aitable

import "context"

func (*upsertByKeyCaller) SupportsAitableFormWriteParameter(context.Context, string, string, string, string) (bool, error) {
	return true, nil
}

func (*platformCoverageCaller) SupportsAitableFormWriteParameter(context.Context, string, string, string, string) (bool, error) {
	return true, nil
}
