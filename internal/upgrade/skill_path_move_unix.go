//go:build !windows

package upgrade

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

func isCrossDeviceError(err error) bool {
	return errors.Is(err, syscall.EXDEV)
}

// A linkless filesystem can return EPERM before testing for EXDEV. Check
// the volume before moving any children, following the destination parent.
func skillMoveCrossesDevice(src os.FileInfo, parent string) bool {
	dir, err := os.Stat(parent)
	if err != nil {
		return false
	}
	from, srcOK := src.Sys().(*syscall.Stat_t)
	to, dirOK := dir.Sys().(*syscall.Stat_t)
	return srcOK && dirOK && from.Dev != to.Dev
}

func openSkillSourceNoFollow(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}

// A native no-replace rename moves even a foreign read-only subtree
// intact. If it is unavailable, detect that subtree before unlinking any
// siblings. This check never grants access or replaces the live checks.
func checkSkillDirMoveAccess(root string, uid int) error {
	if uid == 0 {
		return nil
	}
	return filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil || !entry.IsDir() {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if stat, ok := info.Sys().(*syscall.Stat_t); ok && int(stat.Uid) != uid && info.Mode().Perm()&0o222 == 0 {
			return fmt.Errorf("只读目录 %s 属于其他用户，请由所有者迁移 Skill，原目录已保留: %w", path, os.ErrPermission)
		}
		return nil
	})
}

func isSkillPathLink(mode os.FileMode) bool {
	return mode&os.ModeSymlink != 0
}

func copySkillPathLink(target, dst string, _ os.FileMode) error {
	return skillPathSymlink(target, dst)
}

func upgradeEntryIsDirLike(entry os.DirEntry) bool {
	return entry.IsDir() || entry.Type()&os.ModeSymlink != 0
}

func createUpgradeSkillLink(_, relativeTarget, link string) error {
	return upgradeSymlink(relativeTarget, link)
}

func upgradeResolvePhysicalSkillRoot(path string) (string, error) {
	return upgradeEvalSymlinks(path)
}
