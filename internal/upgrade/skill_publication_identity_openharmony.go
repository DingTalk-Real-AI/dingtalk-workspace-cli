//go:build openharmony && !linux && !darwin && !windows

package upgrade

import (
	"fmt"
	"os"
	"syscall"
)

// Some OpenHarmony toolchains also select Linux files. Those already
// provide the same device/inode witness for a directory published by mkdir.
func skillPathFileIdentityImpl(path string) string {
	info, err := skillPathLstat(path)
	if err != nil {
		return ""
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	return fmt.Sprintf("%d:%d", stat.Dev, stat.Ino)
}

func skillPathFileIncarnationImpl(info os.FileInfo) string {
	return fmt.Sprintf("%d:%d:%s", info.ModTime().UnixNano(), info.Size(), info.Mode())
}

func skillPathSameFileIdentityImpl(left, right os.FileInfo) bool {
	return os.SameFile(left, right)
}

func skillPathIdentityProven(staged, published os.FileInfo, _, _ string) bool {
	return skillPathSameFileIdentity(staged, published)
}
