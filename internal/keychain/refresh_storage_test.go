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

//go:build darwin || linux || openharmony

package keychain

import (
	"errors"
	"os"
	"syscall"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestCrossPlatformCoverageRefreshProbe(t *testing.T) {
	for _, step := range []string{"success", "write", "rename", "remove"} {
		t.Run(step, func(t *testing.T) {
			t.Setenv(StorageDirEnv, t.TempDir())
			switch step {
			case "write":
				testseam.Swap(t, &keychainWriteFile, func(path string, b []byte, mode os.FileMode) error {
					if mode != 0600 {
						t.Fatalf("mode %v", mode)
					}
					if err := os.WriteFile(path, b, mode); err != nil {
						return err
					}
					return syscall.EROFS
				})
			case "rename":
				testseam.Swap(t, &keychainRename, func(string, string) error { return syscall.EPERM })
			case "remove":
				first := true
				testseam.Swap(t, &keychainRemove, func(path string) error {
					if first {
						first = false
						return syscall.EPERM
					}
					return os.Remove(path)
				})
			}
			err := CheckStorageWritable(Service)
			want := map[string]error{"write": syscall.EROFS, "rename": syscall.EPERM, "remove": syscall.EPERM}[step]
			if !errors.Is(err, want) {
				t.Fatalf("got %v want %v", err, want)
			}
			files, err := os.ReadDir(StorageDir(Service))
			if err != nil || len(files) != 0 {
				t.Fatalf("probe leftovers %v: %v", files, err)
			}
		})
	}
}
