//go:build windows

package upgrade

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"golang.org/x/sys/windows"
)

func TestCrossPlatformCoverageWindowsNoReplaceRenameRetry(t *testing.T) {
	t.Run("retries transient contention while destination is absent", func(t *testing.T) {
		dir := t.TempDir()
		src := filepath.Join(dir, "stage")
		dst := filepath.Join(dir, "dest")
		calls := 0
		sleeps := 0
		testseam.Swap(t, &windowsMoveFileNoReplace, func(*uint16, *uint16) error {
			calls++
			switch calls {
			case 1:
				return windows.ERROR_ACCESS_DENIED
			case 2:
				return windows.ERROR_SHARING_VIOLATION
			default:
				return nil
			}
		})
		testseam.Swap(t, &windowsMoveFileSleep, func(time.Duration) { sleeps++ })
		if err := renameSkillPathNoReplaceAtomic(src, dst); err != nil {
			t.Fatalf("renameSkillPathNoReplaceAtomic() = %v, want nil", err)
		}
		if calls != 3 || sleeps != 2 {
			t.Fatalf("calls=%d sleeps=%d, want 3 and 2", calls, sleeps)
		}
	})

	t.Run("does not retry when destination already exists", func(t *testing.T) {
		dir := t.TempDir()
		src := filepath.Join(dir, "stage")
		dst := filepath.Join(dir, "existing")
		if err := os.Mkdir(dst, 0o755); err != nil {
			t.Fatal(err)
		}
		calls := 0
		sleeps := 0
		testseam.Swap(t, &windowsMoveFileNoReplace, func(*uint16, *uint16) error {
			calls++
			return windows.ERROR_ACCESS_DENIED
		})
		testseam.Swap(t, &windowsMoveFileSleep, func(time.Duration) { sleeps++ })
		if err := renameSkillPathNoReplaceAtomic(src, dst); !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			t.Fatalf("renameSkillPathNoReplaceAtomic() = %v, want ERROR_ACCESS_DENIED", err)
		}
		if calls != 1 || sleeps != 0 {
			t.Fatalf("calls=%d sleeps=%d, want 1 and 0", calls, sleeps)
		}
	})

	t.Run("stops after bounded retries when contention persists", func(t *testing.T) {
		dir := t.TempDir()
		src := filepath.Join(dir, "stage")
		dst := filepath.Join(dir, "absent")
		calls := 0
		sleeps := 0
		testseam.Swap(t, &windowsMoveFileNoReplace, func(*uint16, *uint16) error {
			calls++
			return windows.ERROR_ACCESS_DENIED
		})
		testseam.Swap(t, &windowsMoveFileSleep, func(time.Duration) { sleeps++ })
		if err := renameSkillPathNoReplaceAtomic(src, dst); !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			t.Fatalf("renameSkillPathNoReplaceAtomic() = %v, want ERROR_ACCESS_DENIED", err)
		}
		if calls != 11 || sleeps != 10 {
			t.Fatalf("calls=%d sleeps=%d, want 11 and 10", calls, sleeps)
		}
	})

	t.Run("does not retry non-busy errors", func(t *testing.T) {
		dir := t.TempDir()
		src := filepath.Join(dir, "stage")
		dst := filepath.Join(dir, "dest")
		calls := 0
		sleeps := 0
		testseam.Swap(t, &windowsMoveFileNoReplace, func(*uint16, *uint16) error {
			calls++
			return windows.ERROR_ALREADY_EXISTS
		})
		testseam.Swap(t, &windowsMoveFileSleep, func(time.Duration) { sleeps++ })
		if err := renameSkillPathNoReplaceAtomic(src, dst); !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			t.Fatalf("renameSkillPathNoReplaceAtomic() = %v, want ERROR_ALREADY_EXISTS", err)
		}
		if calls != 1 || sleeps != 0 {
			t.Fatalf("calls=%d sleeps=%d, want 1 and 0", calls, sleeps)
		}
	})

	t.Run("rejects invalid UTF16 paths", func(t *testing.T) {
		if err := renameSkillPathNoReplaceAtomic("bad\x00src", "dst"); err == nil {
			t.Fatal("accepted NUL in source path")
		}
		if err := renameSkillPathNoReplaceAtomic("src", "bad\x00dst"); err == nil {
			t.Fatal("accepted NUL in destination path")
		}
	})
}
