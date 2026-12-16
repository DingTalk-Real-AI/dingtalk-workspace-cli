package upgrade

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// errNoReplaceRenameUnsupported marks a platform that has no atomic no-replace
// rename primitive at all.
var errNoReplaceRenameUnsupported = errors.New("平台不支持原子 no-replace rename")

var skillPathRenameNoReplaceAtomic = renameSkillPathNoReplaceAtomic

// renameSkillPathNoReplace moves source onto destination and never replaces an
// object that already occupies destination. On success it also returns the
// fresh mkdir-claim identity captured by the child-move directory fallback
// (empty when the atomic primitive published
// dest, or when the platform cannot report a stable file identity). The
// publication path uses that identity as a tamperproof witness that dest is
// still the mkdir claim this transaction created; every other caller ignores
// it.
//
// The atomic primitives (Linux RENAME_NOREPLACE, Darwin RENAME_EXCL) require
// support from the underlying filesystem and report EINVAL/ENOTSUP when it is
// missing — rename(2) lists only ext4, btrfs, tmpfs and cifs, so NFS, FUSE and
// overlayfs homes reject the flag. Failing there would abort the whole install
// on those filesystems, so the fallback uses truly atomic no-clobber primitives
// that work on every POSIX filesystem: os.Mkdir for directories (fails with
// EEXIST if the path is occupied), os.Link for regular files (fails with
// EEXIST if the path is occupied), and os.Symlink for symbolic links (same
// EEXIST guarantee). Neither primitive has a TOCTOU window.
func renameSkillPathNoReplace(source, destination string) (string, error) {
	err := skillPathRenameNoReplaceAtomic(source, destination)
	if err == nil {
		return "", nil
	}
	if !errors.Is(err, errNoReplaceRenameUnsupported) && !isNoReplaceRenameUnsupported(err) {
		return "", err
	}
	return renameSkillPathNoReplaceFallback(source, destination)
}

// renameSkillPathNoReplaceFallback is used when the kernel no-replace rename
// flag is unavailable. It dispatches on the source type to pick an atomic
// no-clobber primitive that does not require filesystem support. When the
// directory slow path publishes via child-move, the returned claim identity
// is the destination file identity captured immediately after mkdir; every
// other outcome returns an empty claim identity.
func renameSkillPathNoReplaceFallback(source, destination string) (string, error) {
	info, err := skillPathLstat(source)
	if err != nil {
		return "", fmt.Errorf("读取源 Skill 身份失败 %s: %w", source, err)
	}
	switch {
	case info.IsDir():
		return renameSkillDirNoReplaceFallback(source, destination)
	case info.Mode().IsRegular():
		_, err := renameSkillFileNoReplaceFallback(source, destination, info)
		return "", err
	default:
		return "", &os.LinkError{
			Op: "rename", Old: source, New: destination,
			Err: fmt.Errorf("%w: 源路径类型不支持降级发布", errNoReplaceRenameUnsupported),
		}
	}
}

// A normal rename onto a mkdir claim could silently replace a new empty
// directory at the same path. Keep the claim and move children exclusively,
// both on the forward path and when restoring a nested directory on rollback.
func renameSkillDirNoReplaceFallback(source, destination string) (string, error) {
	sourceInfo, err := skillPathLstat(source)
	if err != nil {
		return "", fmt.Errorf("读取源 Skill 身份失败 %s: %w", source, err)
	}
	if err := skillPathMkdir(destination, 0o700); err != nil {
		if os.IsExist(err) {
			return "", &os.LinkError{Op: "rename", Old: source, New: destination, Err: os.ErrExist}
		}
		return "", fmt.Errorf("声明 Skill 发布目标失败 %s: %w", destination, err)
	}
	// Capture the claim identity immediately after mkdir but before any
	// children move in. A concurrent replacement of destination (unlink +
	// recreate) after this point produces a different identity.
	claim, err := skillPathLstat(destination)
	if err != nil {
		return "", fmt.Errorf("读取 Skill 目标目录身份失败 %s: %w", destination, err)
	}
	claimID := skillPathFileIdentity(destination)
	verifyClaim := func() error {
		live, err := skillPathLstat(destination)
		if err != nil {
			return err
		}
		if !live.IsDir() || !os.SameFile(claim, live) {
			return fmt.Errorf("%w：发布目标目录已变化，保留 %s", ErrSkillPathPublicationUncertain, destination)
		}
		original, err := skillPathLstat(source)
		if err != nil {
			return err
		}
		if !original.IsDir() || !os.SameFile(sourceInfo, original) {
			return fmt.Errorf("%w：发布源目录已变化，保留 %s", ErrSkillPathPublicationUncertain, source)
		}
		return nil
	}
	if err := verifyClaim(); err != nil {
		return "", err
	}
	claimEntries, claimErr := skillPathReadDir(destination)
	if claimErr != nil {
		return "", errors.Join(
			fmt.Errorf("降级发布 Skill 目录失败 %s: %w", destination, claimErr),
			removeClaimIfEmpty(destination, verifyClaim),
		)
	}
	if len(claimEntries) > 0 {
		return "", fmt.Errorf("降级发布中止，目标在声明后被并发写入 %s: %w", destination, os.ErrExist)
	}
	if err := moveSkillDirChildrenIntoClaim(source, destination, sourceInfo.Mode().Perm(), verifyClaim); err != nil {
		return "", fmt.Errorf("降级发布 Skill 目录失败 %s: %w", destination, err)
	}
	// Child-move succeeded: dest is still the mkdir claim we created.
	return claimID, nil
}

// moveSkillDirChildNoReplace moves one child of a staged directory into the
// claimed destination through an atomic no-clobber primitive: directories
// recursively claim with mkdir, regular files publish via os.Link, and
// symlinks are recreated with os.Symlink. Every primitive fails with EEXIST
// when the destination entry was taken concurrently, so no step can replace
// a foreign object.
func moveSkillDirChildNoReplace(source, destination string) (string, error) {
	info, err := skillPathLstat(source)
	if err != nil {
		return "", fmt.Errorf("读取源 Skill 目录项失败 %s: %w", source, err)
	}
	switch {
	case info.IsDir():
		return renameSkillDirNoReplaceFallback(source, destination)
	case info.Mode().IsRegular():
		return renameSkillFileNoReplaceFallback(source, destination, info)
	case info.Mode()&os.ModeSymlink != 0:
		return renameSkillSymlinkNoReplaceFallback(source, destination)
	default:
		return "", &os.LinkError{
			Op: "rename", Old: source, New: destination,
			Err: fmt.Errorf("%w: 源路径类型不支持降级发布", errNoReplaceRenameUnsupported),
		}
	}
}

// removeClaimIfEmpty deletes the claimed destination only while it still
// holds no entries. A foreign entry that appeared after the claim must never
// be removed: the rollback has no ownership proof for it.
func removeClaimIfEmpty(destination string, verifyClaim func() error) error {
	entries, err := skillPathReadDir(destination)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("检查降级发布目标失败 %s: %w", destination, err)
	}
	if len(entries) > 0 {
		return nil
	}
	if err := verifyClaim(); err != nil {
		return err
	}
	if err := skillPathRemove(destination); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("清理降级发布目标失败 %s: %w", destination, err)
	}
	return nil
}

func restoreSkillChildNoReplace(source, destination string) (string, error) {
	err := skillPathRenameNoReplaceAtomic(source, destination)
	if errors.Is(err, errNoReplaceRenameUnsupported) || isNoReplaceRenameUnsupported(err) {
		return moveSkillDirChildNoReplace(source, destination)
	}
	return "", err
}

// moveSkillDirChildrenIntoClaim moves every top-level child of source into
// the claimed destination — each through moveSkillDirChildNoReplace, so a
// concurrently created same-name entry fails atomically — and restores the
// source mode on the claim. The claim is re-read after the moves: an entry
// count above the source's means a different-named foreign object landed
// mid-move, and the publication aborts with the destination retained. Any
// failure moves the already relocated children back and removes the claim
// only while it is empty, leaving the source intact and foreign entries in
// place.
func moveSkillDirChildrenIntoClaim(source, destination string, sourceMode os.FileMode, verifyClaim func() error) (err error) {
	entries, err := skillPathReadDir(source)
	if err != nil {
		return errors.Join(
			fmt.Errorf("读取源 Skill 目录失败 %s: %w", source, err),
			removeClaimIfEmpty(destination, verifyClaim),
		)
	}
	type movedChild struct{ name, id string }
	moved := make([]movedChild, 0, len(entries))
	rollback := func() error {
		var rollbackErr error
		for i := len(moved) - 1; i >= 0; i-- {
			if err := verifyClaim(); err != nil {
				return errors.Join(rollbackErr, err)
			}
			child := moved[i]
			from, to := filepath.Join(destination, child.name), filepath.Join(source, child.name)
			if child.id != "" && skillPathFileIdentity(from) != child.id {
				rollbackErr = errors.Join(rollbackErr, fmt.Errorf("%w：回滚目录项身份已变化，保留 %s", ErrSkillPathPublicationUncertain, from))
				continue
			}
			if err := moveSkillPathWithFallback(from, to, restoreSkillChildNoReplace); err != nil {
				rollbackErr = errors.Join(rollbackErr, err)
			}
		}
		return errors.Join(rollbackErr, removeClaimIfEmpty(destination, verifyClaim))
	}
	// The parent records this directory only on success. Keep our own list
	// until the empty source is removed, including for nested directories.
	defer func() {
		if err != nil {
			if restoreErr := rollback(); restoreErr != nil {
				err = errors.Join(err, fmt.Errorf("%w：回滚 Skill 目录失败 %s: %w", ErrSkillPathPublicationUncertain, source, restoreErr))
			}
		}
	}()
	for _, entry := range entries {
		if err := verifyClaim(); err != nil {
			return err
		}
		name := entry.Name()
		id, err := moveSkillDirChildNoReplace(filepath.Join(source, name), filepath.Join(destination, name))
		if err != nil {
			return fmt.Errorf("迁移 Skill 目录项失败 %s: %w", name, err)
		}
		moved = append(moved, movedChild{name, id})
	}
	live, liveErr := skillPathReadDir(destination)
	if liveErr != nil {
		return fmt.Errorf("确认降级发布目标失败 %s: %w", destination, liveErr)
	}
	if len(live) > len(entries) {
		return fmt.Errorf("降级发布中止，目标出现并发目录项 %s: %w", destination, os.ErrExist)
	}
	if err := verifyClaim(); err != nil {
		return err
	}
	if err := skillPathChmod(destination, sourceMode); err != nil {
		return fmt.Errorf("恢复已发布 Skill 目录权限失败 %s: %w", destination, err)
	}
	if err := verifyClaim(); err != nil {
		return err
	}
	// Remove only an empty directory. If a writer added an entry, restore
	// our own children alongside it without replacing anything it created.
	if err := skillPathRemove(source); err != nil {
		return fmt.Errorf("清理已迁移 Skill 源目录失败 %s: %w", source, err)
	}
	return nil
}

// A path lookup after publication cannot establish ownership. Hard links
// must match the original source, copies the file created with O_EXCL.
type skillChildPublication struct {
	source       skillFileSource
	expected     os.FileInfo
	copiedSHA256 []byte
	pin          *os.File
	linkTarget   string
}

func renameSkillFileNoReplaceFallback(source, destination string, info os.FileInfo) (string, error) {
	publication := skillChildPublication{source: newSkillFileSource(source, info), expected: info}
	// Pin the source across the link attempt, copy and final path check.
	pin, err := skillPathPinIdentity(source)
	if err != nil {
		return "", err
	}
	if pin != nil {
		defer pin.Close()
		if !skillPathPinnedIdentityMatches(pin, info) {
			return "", fmt.Errorf("%w：源文件身份已变化，保留 %s", ErrSkillPathPublicationUncertain, source)
		}
	}
	if err := skillPathLink(source, destination); err != nil {
		if errors.Is(err, os.ErrExist) {
			return "", &os.LinkError{Op: "rename", Old: source, New: destination, Err: os.ErrExist}
		}
		// EXDEV must escape the child loop so the whole tree can be staged
		// and verified before any original entry is removed.
		if !errors.Is(err, os.ErrPermission) && !errors.Is(err, errors.ErrUnsupported) &&
			!errors.Is(err, syscall.ENOTSUP) && !errors.Is(err, syscall.ENOSYS) &&
			!errors.Is(err, syscall.EOPNOTSUPP) && !errors.Is(err, syscall.EROFS) {
			return "", fmt.Errorf("发布 Skill 文件失败 %s: %w", destination, err)
		}
		if err := copySkillFileExclusive(source, destination, publication.source, &publication); err != nil {
			if publication.pin != nil {
				_ = publication.pin.Close()
			}
			return "", fmt.Errorf("独占复制 Skill 文件失败 %s: %w", destination, err)
		}
	}
	return publication.finish(source, destination)
}

// renameSkillSymlinkNoReplaceFallback recreates the link at the destination
// with os.Symlink — atomic, EEXIST when taken — and then removes the source.
func renameSkillSymlinkNoReplaceFallback(source, destination string) (string, error) {
	target, err := skillPathReadlink(source)
	if err != nil {
		return "", fmt.Errorf("读取源 Skill 链接失败 %s: %w", source, err)
	}
	if err := skillPathSymlink(target, destination); err != nil {
		if os.IsExist(err) {
			return "", &os.LinkError{Op: "rename", Old: source, New: destination, Err: os.ErrExist}
		}
		return "", fmt.Errorf("发布 Skill 链接失败 %s: %w", destination, err)
	}
	return (skillChildPublication{linkTarget: target}).finish(source, destination)
}

func (p skillChildPublication) verify(destination string, live os.FileInfo) error {
	if (p.expected != nil && !os.SameFile(p.expected, live)) || !skillPathPinnedIdentityMatches(p.pin, live) {
		return fmt.Errorf("%w：已发布目录项身份已变化，保留 %s", ErrSkillPathPublicationUncertain, destination)
	}
	if p.linkTarget != "" {
		target, err := skillPathReadlink(destination)
		if err != nil || target != p.linkTarget {
			return errors.Join(fmt.Errorf("%w：无法确认链接目标，保留 %s", ErrSkillPathPublicationUncertain, destination), err)
		}
	}
	return nil
}

// The parent can only roll back children that returned success. If unlinking
// the source fails, retract this child here, after proving it is still ours.
func (p skillChildPublication) finish(source, destination string) (string, error) {
	// Keep the inode alive across the unlink attempt on filesystems where a
	// replacement could immediately reuse both its number and timestamps.
	if p.pin == nil {
		var err error
		p.pin, err = skillPathPinIdentity(destination)
		if err != nil {
			return "", fmt.Errorf("%w：固定已发布目录项失败 %s: %w", ErrSkillPathPublicationUncertain, destination, err)
		}
	}
	if p.pin != nil {
		defer p.pin.Close()
	}
	fileID := skillPathFileIdentity(destination)
	published, err := skillPathLstat(destination)
	if err != nil {
		return "", fmt.Errorf("%w：记录已发布目录项失败 %s: %w", ErrSkillPathPublicationUncertain, destination, err)
	}
	if err := p.verify(destination, published); err != nil {
		return "", err
	}
	var removeErr error
	if p.copiedSHA256 != nil {
		// The path may still be ours even though another writer has edited
		// its bytes. Preserve both entries in that case.
		output := newSkillFileSource(destination, published)
		if err := output.verifyContent(destination, p.copiedSHA256); err != nil {
			return "", fmt.Errorf("%w：无法确认目标副本内容，保留 %s: %w", ErrSkillPathPublicationUncertain, destination, err)
		}
		removeErr = p.source.verifyContent(source, p.copiedSHA256)
		if err := output.verifyPath(destination); err != nil {
			return "", errors.Join(removeErr, fmt.Errorf("%w：目标副本已变化，保留 %s: %w", ErrSkillPathPublicationUncertain, destination, err))
		}
	}
	if removeErr == nil {
		if p.source.info != nil {
			removeErr = p.source.verifyPath(source)
		} else if target, err := skillPathReadlink(source); err != nil || target != p.linkTarget {
			removeErr = errors.Join(fmt.Errorf("%w：源链接已变化，保留 %s", ErrSkillPathPublicationUncertain, source), err)
		}
	}
	if removeErr == nil {
		removeErr = skillPathRemove(source)
	}
	if removeErr == nil {
		return fileID, nil
	}
	return "", errors.Join(removeErr, p.retract(destination, published, fileID))
}

func (p skillChildPublication) retract(destination string, published os.FileInfo, fileID string) error {
	live, err := skillPathLstat(destination)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("检查待撤回目录项失败 %s: %w", destination, err)
	}
	if !skillPathIdentityProven(published, live, fileID, skillPathFileIdentity(destination)) ||
		skillPathFileIncarnation(published) != skillPathFileIncarnation(live) {
		return fmt.Errorf("%w：待撤回目录项身份已变化，保留 %s", ErrSkillPathPublicationUncertain, destination)
	}
	if err := p.verify(destination, live); err != nil {
		return err
	}
	if err := skillPathRemove(destination); err != nil {
		return fmt.Errorf("撤回已发布目录项失败 %s: %w", destination, err)
	}
	return nil
}
