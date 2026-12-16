package upgrade

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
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
		if err := checkSkillDirMoveAccess(source, skillPathEffectiveUID()); err != nil {
			return "", err
		}
		dir, err := renameSkillDirNoReplaceFallback(source, destination)
		return dir.id, err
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
func renameSkillDirNoReplaceFallback(source, destination string) (movedSkillChild, error) {
	sourceInfo, err := skillPathLstat(source)
	if err != nil {
		return movedSkillChild{}, fmt.Errorf("读取源 Skill 身份失败 %s: %w", source, err)
	}
	if err := skillPathMkdir(destination, 0o700); err != nil {
		if os.IsExist(err) {
			return movedSkillChild{}, &os.LinkError{Op: "rename", Old: source, New: destination, Err: os.ErrExist}
		}
		return movedSkillChild{}, fmt.Errorf("声明 Skill 发布目标失败 %s: %w", destination, err)
	}
	// Capture the claim identity immediately after mkdir but before any
	// children move in. A concurrent replacement of destination (unlink +
	// recreate) after this point produces a different identity.
	claim, err := skillPathLstat(destination)
	if err != nil {
		return movedSkillChild{}, fmt.Errorf("读取 Skill 目标目录身份失败 %s: %w", destination, err)
	}
	dir := movedSkillChild{id: skillPathFileIdentity(destination), info: claim}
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
		return movedSkillChild{}, err
	}
	claimEntries, claimErr := skillPathReadDir(destination)
	if claimErr != nil {
		return movedSkillChild{}, errors.Join(
			fmt.Errorf("降级发布 Skill 目录失败 %s: %w", destination, claimErr),
			removeClaimIfEmpty(destination, verifyClaim),
		)
	}
	if len(claimEntries) > 0 {
		return movedSkillChild{}, fmt.Errorf("降级发布中止，目标在声明后被并发写入 %s: %w", destination, os.ErrExist)
	}
	if err := dir.moveSkillDirChildrenIntoClaim(source, destination, sourceInfo, verifyClaim); err != nil {
		return movedSkillChild{}, fmt.Errorf("降级发布 Skill 目录失败 %s: %w", destination, err)
	}
	// Child-move succeeded: dest is still the mkdir claim we created.
	return dir, nil
}

// moveSkillDirChildNoReplace moves one child of a staged directory into the
// claimed destination through an atomic no-clobber primitive: directories
// recursively claim with mkdir, regular files publish via os.Link, and
// symlinks are recreated with os.Symlink. Every primitive fails with EEXIST
// when the destination entry was taken concurrently, so no step can replace
// a foreign object.
func moveSkillDirChildNoReplace(source, destination string) (movedSkillChild, error) {
	info, err := skillPathLstat(source)
	if err != nil {
		return movedSkillChild{}, fmt.Errorf("读取源 Skill 目录项失败 %s: %w", source, err)
	}
	switch {
	case info.IsDir():
		return renameSkillDirNoReplaceFallback(source, destination)
	case info.Mode().IsRegular():
		return renameSkillFileNoReplaceFallback(source, destination, info)
	case info.Mode()&os.ModeSymlink != 0:
		return renameSkillSymlinkNoReplaceFallback(source, destination)
	default:
		return movedSkillChild{}, &os.LinkError{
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
		child, err := moveSkillDirChildNoReplace(source, destination)
		return child.id, err
	}
	return "", err
}

// Carry the identities observed at creation (before unlinking the sources)
// up the tree. A directory can keep its identity while a descendant changes.
type movedSkillChild struct {
	name, id, linkTarget string
	info                 os.FileInfo
	children             []movedSkillChild
}

func (child *movedSkillChild) verify(path string) error {
	live, err := skillPathLstat(path)
	if err != nil || !skillPathIdentityProven(child.info, live, child.id, skillPathFileIdentity(path)) ||
		live.Mode().Type() != child.info.Mode().Type() {
		return errors.Join(fmt.Errorf("%w：已迁移目录项身份已变化，保留 %s", ErrSkillPathPublicationUncertain, path), err)
	}
	if child.linkTarget != "" {
		if target, err := skillPathReadlink(path); err != nil || target != child.linkTarget {
			return errors.Join(fmt.Errorf("%w：已迁移链接目标已变化，保留 %s", ErrSkillPathPublicationUncertain, path), err)
		}
	}
	if live.IsDir() {
		return child.verifyChildren(path)
	}
	if live.Size() != child.info.Size() || !live.ModTime().Equal(child.info.ModTime()) {
		return fmt.Errorf("%w：已迁移目录项内容已变化，保留 %s", ErrSkillPathPublicationUncertain, path)
	}
	return nil
}

func (dir *movedSkillChild) verifyChildren(destination string) error {
	live, err := skillPathReadDir(destination)
	if err != nil {
		return fmt.Errorf("确认降级发布目标失败 %s: %w", destination, err)
	}
	names := make(map[string]bool, len(live))
	for _, entry := range live {
		names[entry.Name()] = true
	}
	for _, child := range dir.children {
		path := filepath.Join(destination, child.name)
		if !names[child.name] {
			return fmt.Errorf("%w：已迁移目录项缺失，保留 %s", ErrSkillPathPublicationUncertain, path)
		}
		if err := child.verify(path); err != nil {
			return err
		}
	}
	if len(live) != len(dir.children) {
		return fmt.Errorf("目标出现并发目录项 %s: %w", destination, os.ErrExist)
	}
	return nil
}

// Unlinking a child requires a writable parent. Grant only owner write,
// on the verified directory handle, and restore through that same handle
// even if a different directory has appeared at its old name.
func enableSkillDirWrite(path string, expected os.FileInfo) (func(bool) error, error) {
	dir, err := openSkillSourceNoFollow(path)
	if err != nil {
		return nil, err
	}
	info, err := dir.Stat()
	if err != nil || !info.IsDir() || !os.SameFile(expected, info) {
		return nil, errors.Join(fmt.Errorf("%w：只读目录已变化 %s", ErrSkillPathPublicationUncertain, path), err, dir.Close())
	}
	mode := info.Mode()
	if mode&0o200 != 0 {
		return nil, dir.Close()
	}
	if err := dir.Chmod(mode | 0o200); err != nil {
		return nil, errors.Join(err, dir.Close())
	}
	return func(removed bool) error {
		defer dir.Close()
		if removed {
			return nil
		}
		if err := dir.Chmod(mode); err != nil {
			return fmt.Errorf("%w：恢复只读目录权限失败 %s: %w", ErrSkillPathPublicationUncertain, path, err)
		}
		return nil
	}, nil
}

// Keep the rollback list until the source shell is gone. If the final
// ownership check fails, leave both directories in place for inspection.
func (dir *movedSkillChild) moveSkillDirChildrenIntoClaim(source, destination string, sourceInfo os.FileInfo, verifyClaim func() error) (err error) {
	entries, err := skillPathReadDir(source)
	if err != nil {
		return errors.Join(
			fmt.Errorf("读取源 Skill 目录失败 %s: %w", source, err),
			removeClaimIfEmpty(destination, verifyClaim),
		)
	}
	sourceMode := sourceInfo.Mode().Perm()
	readOnly := runtime.GOOS != "windows" && sourceMode&0o200 == 0 && len(entries) > 0
	if readOnly {
		restore, openErr := enableSkillDirWrite(source, sourceInfo)
		if openErr != nil {
			return errors.Join(openErr, removeClaimIfEmpty(destination, verifyClaim))
		}
		if restore != nil {
			defer func() { err = errors.Join(err, restore(err == nil)) }()
		}
	}
	dir.children = make([]movedSkillChild, 0, len(entries))
	preserve := false
	rollback := func() error {
		var rollbackErr error
		// The final chmod may already have sealed the claim as read-only.
		var restore func(bool) error
		if readOnly && len(dir.children) > 0 {
			if err := verifyClaim(); err != nil {
				return err
			}
			var err error
			restore, err = enableSkillDirWrite(destination, dir.info)
			if err != nil {
				return err
			}
		}
		for i := len(dir.children) - 1; i >= 0; i-- {
			if err := verifyClaim(); err != nil {
				rollbackErr = errors.Join(rollbackErr, err)
				break
			}
			child := dir.children[i]
			from, to := filepath.Join(destination, child.name), filepath.Join(source, child.name)
			if err := child.verify(from); err != nil {
				rollbackErr = errors.Join(rollbackErr, err)
				continue
			}
			if err := moveSkillPathWithFallback(from, to, restoreSkillChildNoReplace); err != nil {
				rollbackErr = errors.Join(rollbackErr, err)
			}
		}
		if restore != nil {
			rollbackErr = errors.Join(rollbackErr, restore(false))
		}
		return errors.Join(rollbackErr, removeClaimIfEmpty(destination, verifyClaim))
	}
	// The parent records this directory only on success. Keep our own list
	// until the empty source is removed, including for nested directories.
	defer func() {
		if err != nil && !preserve {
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
		child, err := moveSkillDirChildNoReplace(filepath.Join(source, name), filepath.Join(destination, name))
		if err != nil {
			return fmt.Errorf("迁移 Skill 目录项失败 %s: %w", name, err)
		}
		child.name = name
		dir.children = append(dir.children, child)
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
	if err := dir.verifyChildren(destination); err != nil {
		// A replaced/missing child invalidates ownership. A transient scan
		// error or a new sibling still allows an exclusive rollback.
		preserve = errors.Is(err, ErrSkillPathPublicationUncertain)
		if preserve {
			return err
		}
		return fmt.Errorf("%w：%w", ErrSkillPathPublicationUncertain, err)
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
	source     skillFileSource
	expected   os.FileInfo
	digest     []byte
	pin        *os.File
	linkTarget string
}

func renameSkillFileNoReplaceFallback(source, destination string, info os.FileInfo) (movedSkillChild, error) {
	publication := skillChildPublication{source: newSkillFileSource(source, info), expected: info}
	// Pin the source across the link attempt, copy and final path check.
	pin, err := skillPathPinIdentity(source)
	if err != nil {
		return movedSkillChild{}, err
	}
	if pin != nil {
		defer pin.Close()
		if !skillPathPinnedIdentityMatches(pin, info) {
			return movedSkillChild{}, fmt.Errorf("%w：源文件身份已变化，保留 %s", ErrSkillPathPublicationUncertain, source)
		}
	}
	// A hard link shares the inode: comparing the two names after linking
	// cannot detect an in-place edit. Capture the original bytes first.
	originalDigest, err := publication.source.digest(source)
	if err != nil {
		return movedSkillChild{}, err
	}
	if err := skillPathLink(source, destination); err != nil {
		if errors.Is(err, os.ErrExist) {
			return movedSkillChild{}, &os.LinkError{Op: "rename", Old: source, New: destination, Err: os.ErrExist}
		}
		// EXDEV must escape the child loop so the whole tree can be staged
		// and verified before any original entry is removed.
		if !errors.Is(err, os.ErrPermission) && !errors.Is(err, errors.ErrUnsupported) &&
			!errors.Is(err, syscall.ENOTSUP) && !errors.Is(err, syscall.ENOSYS) &&
			!errors.Is(err, syscall.EOPNOTSUPP) && !errors.Is(err, syscall.EROFS) {
			return movedSkillChild{}, fmt.Errorf("发布 Skill 文件失败 %s: %w", destination, err)
		}
		if err := copySkillFileExclusive(source, destination, publication.source, &publication); err != nil {
			if publication.pin != nil {
				_ = publication.pin.Close()
			}
			return movedSkillChild{}, fmt.Errorf("独占复制 Skill 文件失败 %s: %w", destination, err)
		}
	} else {
		publication.digest = originalDigest
	}
	return publication.finish(source, destination)
}

// renameSkillSymlinkNoReplaceFallback recreates the link at the destination
// with os.Symlink — atomic, EEXIST when taken — and then removes the source.
func renameSkillSymlinkNoReplaceFallback(source, destination string) (movedSkillChild, error) {
	target, err := skillPathReadlink(source)
	if err != nil {
		return movedSkillChild{}, fmt.Errorf("读取源 Skill 链接失败 %s: %w", source, err)
	}
	if err := skillPathSymlink(target, destination); err != nil {
		if os.IsExist(err) {
			return movedSkillChild{}, &os.LinkError{Op: "rename", Old: source, New: destination, Err: os.ErrExist}
		}
		return movedSkillChild{}, fmt.Errorf("发布 Skill 链接失败 %s: %w", destination, err)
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

// Verify both names before unlink and again if unlink reports failure.
// Ownership of the destination alone cannot prove it is safe to retract:
// it may be the last surviving copy.
func (p skillChildPublication) confirm(source, destination string, output skillFileSource) error {
	if p.linkTarget != "" {
		if target, err := skillPathReadlink(source); err != nil || target != p.linkTarget {
			return errors.Join(errors.New("源链接已变化"), err)
		}
		return nil
	}
	if err := output.verifyPath(destination); err != nil {
		return err
	}
	if err := output.verifyContent(destination, p.digest); err != nil {
		return fmt.Errorf("无法确认目标副本内容: %w", err)
	}
	if err := p.source.verifyPath(source); err != nil {
		return err
	}
	if err := p.source.verifyContent(source, p.digest); err != nil {
		return err
	}
	if err := output.verifyPath(destination); err != nil {
		return err
	}
	return p.source.verifyPath(source)
}

func (p skillChildPublication) finish(source, destination string) (movedSkillChild, error) {
	// Keep the inode alive across the unlink attempt on filesystems where a
	// replacement could immediately reuse both its number and timestamps.
	if p.pin == nil {
		var err error
		p.pin, err = skillPathPinIdentity(destination)
		if err != nil {
			return movedSkillChild{}, fmt.Errorf("%w：固定已发布目录项失败 %s: %w", ErrSkillPathPublicationUncertain, destination, err)
		}
	}
	if p.pin != nil {
		defer p.pin.Close()
	}
	fileID := skillPathFileIdentity(destination)
	published, err := skillPathLstat(destination)
	if err != nil {
		return movedSkillChild{}, fmt.Errorf("%w：记录已发布目录项失败 %s: %w", ErrSkillPathPublicationUncertain, destination, err)
	}
	if err := p.verify(destination, published); err != nil {
		return movedSkillChild{}, err
	}
	output := skillFileSource{info: published, id: fileID}
	if err := p.confirm(source, destination, output); err != nil {
		return movedSkillChild{}, fmt.Errorf("%w：无法确认迁移内容，保留 %s: %w", ErrSkillPathPublicationUncertain, destination, err)
	}
	if removeErr := skillPathRemove(source); removeErr != nil {
		if err := p.confirm(source, destination, output); err != nil {
			return movedSkillChild{}, errors.Join(removeErr, fmt.Errorf("%w：无法安全撤回，保留 %s: %w", ErrSkillPathPublicationUncertain, destination, err))
		}
		return movedSkillChild{}, errors.Join(removeErr, p.retract(destination, published, fileID))
	}
	return movedSkillChild{id: fileID, info: published, linkTarget: p.linkTarget}, nil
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
