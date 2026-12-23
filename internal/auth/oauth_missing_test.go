// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0.

package auth

import (
	"errors"
	"fmt"
	"io/fs"
	"testing"
)

func TestCrossPlatformCoverageOAuthWrappedMissingCredential(t *testing.T) {
	p := NewOAuthProvider(t.TempDir(), nil)
	for _, cause := range []error{fs.ErrNotExist, fs.ErrPermission} {
		_, err := p.getTokenSnapshotForProfile(t.Context(), "", func() (*TokenData, error) { return nil, fmt.Errorf("reading secure data file: %w", cause) })
		if errors.Is(err, ErrTokenDataNotFound) != (cause == fs.ErrNotExist) || (cause == fs.ErrPermission && !errors.Is(err, cause)) {
			t.Fatalf("%v: %v", cause, err)
		}
	}
}
