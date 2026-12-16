package upgrade

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

type mockSpecialInfo struct{}

func (mockSpecialInfo) Name() string       { return "source" }
func (mockSpecialInfo) Size() int64        { return 0 }
func (mockSpecialInfo) Mode() os.FileMode  { return os.ModeNamedPipe }
func (mockSpecialInfo) ModTime() time.Time { return time.Time{} }
func (mockSpecialInfo) IsDir() bool        { return false }
func (mockSpecialInfo) Sys() interface{}   { return nil }

func TestCrossPlatformCoverageChildLinkEXDEVStagesEntireTree(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
	seedUpgradeSkill(t, src, "first", false)
	seedUpgradeSkill(t, filepath.Join(src, "nested"), "second", false)
	forceChildMove(t)
	testseam.Swap(t, &skillPathLink, func(from, to string) error {
		if strings.HasPrefix(from, src+string(os.PathSeparator)) {
			return testCrossDeviceError()
		}
		return os.Link(from, to)
	})
	var checks []string
	testseam.Swap(t, &skillPathVerify, func(from, to string) error {
		if from != src {
			t.Fatalf("expected full source, got %s", from)
		}
		assertUpgradeSkillContent(t, src, "first")
		assertUpgradeSkillContent(t, filepath.Join(src, "nested"), "second")
		checks = append(checks, filepath.Base(to))
		return verifySkillPathCopy(from, to)
	})
	if err := moveSkillPathRecoverably(src, dst); err != nil {
		t.Fatal(err)
	}
	if strings.Join(checks, ",") != "payload,dst" {
		t.Fatalf("missing full-tree checks: %v", checks)
	}
	if _, err := os.Lstat(src); !os.IsNotExist(err) {
		t.Fatalf("source still present: %v", err)
	}
	assertUpgradeSkillContent(t, filepath.Join(dst, "nested"), "second")
}

func TestCrossPlatformCoverageExclusiveCopyLateReadFailure(t *testing.T) {
	root := t.TempDir()
	src, dst := filepath.Join(root, "src"), filepath.Join(root, "dst")
	seedUpgradeSkill(t, src, "original", false)
	testseam.Swap(t, &skillPathLink, func(string, string) error { return os.ErrPermission })
	lateErr := errors.New("read error after final bytes")
	testseam.Swap(t, &skillPathCopyBytes, func(out io.Writer, in io.Reader) (int64, error) {
		n, err := io.Copy(out, in)
		if err != nil {
			return n, err
		}
		seedUpgradeSkill(t, src, "edited", false)
		return n, lateErr
	})
	_, err := renameSkillDirNoReplaceFallback(src, dst)
	if !errors.Is(err, lateErr) || !errors.Is(err, ErrSkillPathPublicationUncertain) {
		t.Fatalf("late failure lost: %v", err)
	}
	assertUpgradeSkillContent(t, src, "edited")
	assertUpgradeSkillContent(t, dst, "original")
}

func TestCrossPlatformCoverageChildMoveReadOnlyDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX directory permissions")
	}
	t.Run("foreign owner", func(t *testing.T) {
		root := t.TempDir()
		src, dst := filepath.Join(root, "src"), filepath.Join(root, "dst")
		sub := filepath.Join(src, "z-readonly")
		seedUpgradeSkill(t, src, "first", false)
		seedUpgradeSkill(t, sub, "last", false)
		if err := os.Chmod(sub, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = os.Chmod(sub, 0o755)
			_ = os.Chmod(filepath.Join(dst, "z-readonly"), 0o755)
		})
		// Model an ordinary account distinct from the directory owner
		// without requiring chown or elevated privileges on CI.
		testseam.Swap(t, &skillPathEffectiveUID, func() int { return os.Geteuid() + 1 })
		t.Run("unsupported atomic move leaves all originals untouched", func(t *testing.T) {
			forceChildMove(t)
			testseam.Swap(t, &skillPathMkdir, func(string, os.FileMode) error {
				t.Fatal("claimed destination before checking the whole source")
				return nil
			})
			err := moveSkillPathRecoverably(src, dst)
			if !errors.Is(err, os.ErrPermission) || !strings.Contains(err.Error(), sub) {
				t.Fatalf("foreign owner not reported: %v", err)
			}
			assertUpgradeSkillContent(t, src, "first")
			assertUpgradeSkillContent(t, sub, "last")
			if info, err := os.Stat(sub); err != nil || info.Mode().Perm() != 0o555 {
				t.Fatalf("changed foreign mode: %v %v", info, err)
			}
			if _, err := os.Lstat(dst); !os.IsNotExist(err) {
				t.Fatalf("unexpected backup: %v", err)
			}
		})
		t.Run("native exclusive move preserves directory", func(t *testing.T) {
			testseam.Swap(t, &skillPathRenameNoReplaceAtomic, func(from, to string) error {
				err := renameSkillPathNoReplaceAtomic(from, to)
				if errors.Is(err, errNoReplaceRenameUnsupported) || isNoReplaceRenameUnsupported(err) {
					t.Skip("temporary filesystem has no native no-replace rename")
				}
				return err
			})
			before, err := os.Lstat(sub)
			if err != nil {
				t.Fatal(err)
			}
			if err := moveSkillPathRecoverably(src, dst); err != nil {
				t.Fatal(err)
			}
			after, err := os.Lstat(filepath.Join(dst, "z-readonly"))
			if err != nil || !os.SameFile(before, after) || after.Mode().Perm() != 0o555 {
				t.Fatalf("native move changed read-only directory: %v %v", after, err)
			}
		})
	})
	t.Run("restore held directory after path replacement", func(t *testing.T) {
		root := t.TempDir()
		src, saved := filepath.Join(root, "src"), filepath.Join(root, "saved")
		seedUpgradeSkill(t, src, "original", false)
		t.Cleanup(func() {
			_ = os.Chmod(src, 0o755)
			_ = os.Chmod(saved, 0o755)
		})
		if err := os.Chmod(src, 0o555); err != nil {
			t.Fatal(err)
		}
		forceChildMove(t)
		fail := errors.New("swapped directory")
		testseam.Swap(t, &skillPathLink, func(string, string) error {
			if err := os.Rename(src, saved); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(src, 0o700); err != nil {
				t.Fatal(err)
			}
			return fail
		})
		if err := moveSkillPathRecoverably(src, filepath.Join(root, "dst")); !errors.Is(err, fail) {
			t.Fatalf("swap: %v", err)
		}
		assertUpgradeSkillContent(t, saved, "original")
		for dir, want := range map[string]os.FileMode{saved: 0o555, src: 0o700} {
			if info, err := os.Lstat(dir); err != nil || info.Mode().Perm() != want {
				t.Fatalf("unexpected mode on %s: %v %v", dir, info, err)
			}
		}
	})
	for _, fault := range []string{"success", "unlink", "rmdir", "later sibling"} {
		t.Run(fault, func(t *testing.T) {
			root := t.TempDir()
			src, dst := filepath.Join(root, "src"), filepath.Join(root, "dst")
			sub := filepath.Join(src, "docs")
			seedUpgradeSkill(t, sub, "original", false)
			if err := os.WriteFile(filepath.Join(src, "last"), []byte("last"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(sub, 0o555); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				for _, dir := range []string{src, dst} {
					_ = os.Chmod(filepath.Join(dir, "docs"), 0o755)
				}
			})
			forceChildMove(t)
			testseam.Swap(t, &skillPathLink, func(string, string) error { return os.ErrPermission })
			fail := errors.New("move interrupted")
			block := map[string]string{"unlink": filepath.Join(sub, "SKILL.md"), "rmdir": sub, "later sibling": filepath.Join(src, "last")}
			testseam.Swap(t, &skillPathRemove, func(path string) error {
				if path == block[fault] {
					return fail
				}
				return os.Remove(path)
			})
			err := moveSkillPathRecoverably(src, dst)
			kept, gone := src, dst
			if fault == "success" {
				if err != nil {
					t.Fatal(err)
				}
				kept, gone = dst, src
			} else if !errors.Is(err, fail) {
				t.Fatalf("missing failure: %v", err)
			}
			assertUpgradeSkillContent(t, filepath.Join(kept, "docs"), "original")
			if info, err := os.Lstat(filepath.Join(kept, "docs")); err != nil || info.Mode().Perm() != 0o555 {
				t.Fatalf("lost read-only mode: %v %v", info, err)
			}
			if _, err := os.Lstat(gone); !os.IsNotExist(err) {
				t.Fatalf("unexpected residual tree: %v", err)
			}
		})
	}
}

func TestCrossPlatformCoverageExclusiveCopyInPlaceEdit(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
	seedUpgradeSkill(t, src, "first", false)
	file := filepath.Join(src, "second")
	if err := os.WriteFile(file, []byte("before"), 0o644); err != nil {
		t.Fatal(err)
	}
	stamp := time.Unix(1700000000, 0)
	if err := os.Chtimes(file, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	initial, err := os.Lstat(file)
	if err != nil {
		t.Fatal(err)
	}
	testseam.Swap(t, &skillPathLink, func(from, to string) error {
		if from == file {
			return os.ErrPermission
		}
		return os.Link(from, to)
	})
	testseam.Swap(t, &skillPathSync, func(out *os.File) error {
		if err := out.Sync(); err != nil {
			return err
		}
		// Preserve inode, size and mtime. Only the digest detects this edit.
		if err := os.WriteFile(file, []byte("edited"), 0o644); err != nil {
			return err
		}
		return os.Chtimes(file, stamp, stamp)
	})
	if _, err := renameSkillDirNoReplaceFallback(src, dst); !errors.Is(err, ErrSkillPathPublicationUncertain) || !strings.Contains(err.Error(), "内容已变化") {
		t.Fatalf("accepted in-place source edit: %v", err)
	}
	current, err := os.Lstat(file)
	if err != nil || !os.SameFile(initial, current) || !initial.ModTime().Equal(current.ModTime()) {
		t.Fatalf("source identity or timestamp changed: %v", err)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "edited" {
		t.Fatalf("lost source edit: %q %v", data, err)
	}
	assertUpgradeSkillContent(t, src, "first")
	if data, err := os.ReadFile(filepath.Join(dst, "second")); err != nil || string(data) != "before" {
		t.Fatalf("lost original copy: %q %v", data, err)
	}
}

func TestCrossPlatformCoverageExclusiveCopyDestinationEdit(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
	if err := os.WriteFile(src, []byte("before"), 0o644); err != nil {
		t.Fatal(err)
	}
	testseam.Swap(t, &skillPathLink, func(string, string) error { return os.ErrPermission })
	testseam.Swap(t, &skillPathSync, func(out *os.File) error {
		if _, err := out.WriteAt([]byte("edited"), 0); err != nil {
			return err
		}
		return out.Sync()
	})
	if _, err := renameSkillPathNoReplaceFallback(src, dst); !errors.Is(err, ErrSkillPathPublicationUncertain) {
		t.Fatalf("accepted destination edit: %v", err)
	}
	for file, want := range map[string]string{src: "before", dst: "edited"} {
		if data, err := os.ReadFile(file); err != nil || string(data) != want {
			t.Fatalf("%s: %q %v", file, data, err)
		}
	}
}

func TestCrossPlatformCoverageChildMoveCommitIdentity(t *testing.T) {
	for _, change := range []string{"delete", "replace", "rename", "nested", "directory", "symlink", "add"} {
		t.Run(change, func(t *testing.T) {
			root := t.TempDir()
			src, dst, saved := filepath.Join(root, "src"), filepath.Join(root, "dst"), filepath.Join(root, "saved")
			seedUpgradeSkill(t, src, "original", false)
			file := filepath.Join(dst, "SKILL.md")
			switch change {
			case "nested", "directory":
				seedUpgradeSkill(t, filepath.Join(src, "sub"), "inner", false)
				file = filepath.Join(dst, "sub")
				if change == "nested" {
					file = filepath.Join(file, "SKILL.md")
				}
			case "symlink":
				if err := os.Symlink("original", filepath.Join(src, "link")); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}
				file = filepath.Join(dst, "link")
			}
			forceChildMove(t)
			testseam.Swap(t, &skillPathChmod, func(path string, mode os.FileMode) error {
				if err := os.Chmod(path, mode); err != nil || path != dst {
					return err
				}
				// The entire tree has moved. Change a child without moving the claim.
				switch change {
				case "delete":
					return os.Remove(file)
				case "rename":
					return os.Rename(file, filepath.Join(dst, "other"))
				case "add":
					return os.WriteFile(filepath.Join(dst, "extra"), []byte("new"), 0o600)
				}
				if err := os.Rename(file, saved); err != nil {
					return err
				}
				switch change {
				case "directory":
					return os.Mkdir(file, 0o755)
				case "symlink":
					return os.Symlink("foreign", file)
				}
				return os.WriteFile(file, []byte("foreign"), 0o644)
			})
			err := moveSkillPathRecoverably(src, dst)
			if !errors.Is(err, ErrSkillPathPublicationUncertain) {
				t.Fatalf("accepted %s at commit: %v", change, err)
			}
			for _, dir := range []string{src, dst} {
				if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
					t.Fatalf("lost directory %s: %v", dir, err)
				}
			}
			switch change {
			case "replace", "nested":
				assertUpgradeSkillContent(t, filepath.Dir(file), "foreign")
			case "directory":
				if entries, err := os.ReadDir(file); err != nil || len(entries) > 0 {
					t.Fatalf("replacement directory changed: %v %v", entries, err)
				}
			case "symlink":
				if target, err := os.Readlink(file); err != nil || target != "foreign" {
					t.Fatalf("replacement link changed: %q %v", target, err)
				}
			case "rename", "add":
				name := map[string]string{"rename": "other", "add": "extra"}[change]
				if _, err := os.Lstat(filepath.Join(dst, name)); err != nil {
					t.Fatal(err)
				}
				if change == "add" {
					assertUpgradeSkillContent(t, src, "original")
				}
			}
		})
	}
}

func TestCrossPlatformCoverageChildMoveSourceDirRemovalFailure(t *testing.T) {
	for _, where := range []string{"root", "nested", "same name"} {
		t.Run(where, func(t *testing.T) {
			root := t.TempDir()
			src, dst := filepath.Join(root, "src"), filepath.Join(root, "dst")
			nested := filepath.Join(src, "nested")
			seedUpgradeSkill(t, src, "first", false)
			seedUpgradeSkill(t, nested, "second", false)
			forceChildMove(t)
			testseam.Swap(t, &skillPathLink, func(string, string) error { return os.ErrPermission })
			blocked := src
			if where == "nested" {
				blocked = nested
			}
			foreign := filepath.Join(blocked, "concurrent")
			if where == "same name" {
				foreign = filepath.Join(src, "SKILL.md")
			}
			var removeErr error
			testseam.Swap(t, &skillPathRemove, func(path string) error {
				if path == blocked {
					assertUpgradeSkillContent(t, dst, "first")
					assertUpgradeSkillContent(t, filepath.Join(dst, "nested"), "second")
					if err := os.WriteFile(foreign, []byte("new"), 0o644); err != nil {
						t.Fatal(err)
					}
					removeErr = os.Remove(path)
					return removeErr
				}
				return os.Remove(path)
			})
			err := moveSkillPathRecoverably(src, dst)
			if removeErr == nil || !errors.Is(err, removeErr) {
				t.Fatalf("missing source directory removal error: %v", err)
			}
			if data, err := os.ReadFile(foreign); err != nil || string(data) != "new" {
				t.Fatalf("lost concurrent entry: %q %v", data, err)
			}
			assertUpgradeSkillContent(t, nested, "second")
			if where == "same name" {
				if !errors.Is(err, os.ErrExist) {
					t.Fatalf("missing restore conflict: %v", err)
				}
				assertUpgradeSkillContent(t, dst, "first")
				return
			}
			assertUpgradeSkillContent(t, src, "first")
			if _, err := os.Lstat(dst); !os.IsNotExist(err) {
				t.Fatalf("claim survived rollback: %v", err)
			}
		})
	}
}

func TestCrossPlatformCoverageChildMoveCrossDeviceRollback(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		name := "restore"
		if conflict {
			name = "concurrent source"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			src, dst := filepath.Join(root, "src"), filepath.Join(root, "dst")
			seedUpgradeSkill(t, src, "first", false)
			first, second := filepath.Join(src, "SKILL.md"), filepath.Join(src, "second")
			if err := os.WriteFile(second, []byte("second"), 0o644); err != nil {
				t.Fatal(err)
			}
			fail := errors.New("second child failed")
			rollback := false
			original := skillPathRenameNoReplaceAtomic
			testseam.Swap(t, &skillPathRenameNoReplaceAtomic, func(from, to string) error {
				if filepath.Dir(from) == dst && to == first {
					rollback = true
					return testCrossDeviceError()
				}
				return original(from, to)
			})
			testseam.Swap(t, &skillPathLink, func(from, to string) error {
				if from == second {
					assertUpgradeSkillContent(t, dst, "first")
					if _, err := os.Lstat(first); !os.IsNotExist(err) {
						t.Fatalf("first child has not moved: %v", err)
					}
					if conflict {
						seedUpgradeSkill(t, src, "foreign", false)
					}
					return fail
				}
				if from == first {
					return os.ErrPermission
				}
				return os.Link(from, to)
			})
			_, err := renameSkillDirNoReplaceFallback(src, dst)
			if !errors.Is(err, fail) {
				t.Fatalf("missing original error: %v", err)
			}
			if data, err := os.ReadFile(second); err != nil || string(data) != "second" {
				t.Fatalf("second child: %q %v", data, err)
			}
			if conflict {
				assertUpgradeSkillContent(t, src, "foreign")
				assertUpgradeSkillContent(t, dst, "first")
				if !errors.Is(err, os.ErrExist) {
					t.Fatalf("missing rollback conflict: %v", err)
				}
			} else {
				assertUpgradeSkillContent(t, src, "first")
				if _, err := os.Lstat(dst); !os.IsNotExist(err) || !rollback {
					t.Fatalf("expected cross-device rollback and claim cleanup: %v", err)
				}
			}
		})
	}
}

func TestCrossPlatformCoverageExclusiveCopySourceReplacement(t *testing.T) {
	for _, when := range []string{"before open", "before unlink"} {
		for _, kind := range []string{"regular", "symlink"} {
			t.Run(when+"/"+kind, func(t *testing.T) {
				dir := t.TempDir()
				src, dst, saved := filepath.Join(dir, "src"), filepath.Join(dir, "dst"), filepath.Join(dir, "saved")
				if err := os.WriteFile(src, []byte("original"), 0o644); err != nil {
					t.Fatal(err)
				}
				swap := func() {
					if err := os.Rename(src, saved); err != nil {
						t.Fatal(err)
					}
					if kind == "symlink" {
						// A following open would see the exact same file through the new link.
						if err := os.Symlink(saved, src); err != nil {
							t.Skipf("symlinks unavailable: %v", err)
						}
					} else if err := os.WriteFile(src, []byte("foreign"), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				testseam.Swap(t, &skillPathLink, func(string, string) error {
					if when == "before open" {
						swap()
					}
					return os.ErrPermission
				})
				testseam.Swap(t, &skillPathSync, func(out *os.File) error {
					if when == "before open" {
						t.Fatal("read through a replaced source")
					}
					swap()
					return out.Sync()
				})
				_, err := renameSkillPathNoReplaceFallback(src, dst)
				if err == nil {
					t.Fatal("accepted a replaced source")
				}
				if when == "before open" {
					if _, err := os.Lstat(dst); !os.IsNotExist(err) {
						t.Fatalf("empty copy was not retracted: %v", err)
					}
				} else if data, readErr := os.ReadFile(dst); !errors.Is(err, ErrSkillPathPublicationUncertain) || readErr != nil || string(data) != "original" {
					t.Fatalf("lost completed copy: %q %v %v", data, readErr, err)
				}
				if kind == "symlink" {
					if target, err := os.Readlink(src); err != nil || target != saved {
						t.Fatalf("replacement link: %q %v", target, err)
					}
				} else if data, err := os.ReadFile(src); err != nil || string(data) != "foreign" {
					t.Fatalf("replacement: %q %v", data, err)
				}
				if data, err := os.ReadFile(saved); err != nil || string(data) != "original" {
					t.Fatalf("original: %q %v", data, err)
				}
			})
		}
	}
}

func TestCrossPlatformCoverageChildMoveEarlyReplacement(t *testing.T) {
	for _, kind := range []string{"copy", "hardlink"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
			if err := os.WriteFile(src, []byte("staged"), 0o644); err != nil {
				t.Fatal(err)
			}
			// Windows can forbid renaming an open writer. Simulate the same
			// replacement there by returning the foreign entry from Lstat.
			foreign := filepath.Join(dir, "foreign")
			if err := os.WriteFile(foreign, []byte("foreign"), 0o600); err != nil {
				t.Fatal(err)
			}
			swap := func() {
				if runtime.GOOS == "windows" && kind == "copy" {
					testseam.Swap(t, &skillPathLstat, func(name string) (os.FileInfo, error) {
						if name == dst {
							return os.Lstat(foreign)
						}
						return os.Lstat(name)
					})
					return
				}
				if err := os.Rename(dst, dst+".aside"); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(foreign, dst); err != nil {
					t.Fatal(err)
				}
				foreign = dst
			}
			if kind == "copy" {
				testseam.Swap(t, &skillPathLink, func(string, string) error { return os.ErrPermission })
				testseam.Swap(t, &skillPathSync, func(out *os.File) error {
					if err := out.Sync(); err != nil {
						return err
					}
					swap()
					return nil
				})
			} else {
				testseam.Swap(t, &skillPathLink, func(from, to string) error {
					if err := os.Link(from, to); err != nil {
						return err
					}
					swap()
					return nil
				})
			}
			testseam.Swap(t, &skillPathRemove, func(name string) error {
				t.Fatalf("must not remove %s after replacement", name)
				return os.ErrPermission
			})
			if _, err := renameSkillPathNoReplaceFallback(src, dst); !errors.Is(err, ErrSkillPathPublicationUncertain) {
				t.Fatalf("expected an ownership error: %v", err)
			}
			for file, want := range map[string]string{src: "staged", foreign: "foreign"} {
				if data, err := os.ReadFile(file); err != nil || string(data) != want {
					t.Fatalf("%s: %q, %v", file, data, err)
				}
			}
		})
	}
}

func TestCrossPlatformCoverageChildMoveRetainsLastCopy(t *testing.T) {
	for _, kind := range []string{"copy", "hardlink"} {
		for _, fault := range []string{"before-missing", "before-replaced", "before-edited", "missing", "replaced", "edited", "unreadable", "unchanged"} {
			t.Run(kind+"/"+fault, func(t *testing.T) {
				change, before := strings.CutPrefix(fault, "before-")
				root := t.TempDir()
				src, dst := filepath.Join(root, "src"), filepath.Join(root, "dst")
				seedUpgradeSkill(t, src, "first", false)
				file, published := filepath.Join(src, "second"), filepath.Join(dst, "second")
				if err := os.WriteFile(file, []byte("before"), 0o644); err != nil {
					t.Fatal(err)
				}
				stamp := time.Unix(1700000000, 0)
				if err := os.Chtimes(file, stamp, stamp); err != nil {
					t.Fatal(err)
				}
				forceChildMove(t)
				if kind == "copy" {
					testseam.Swap(t, &skillPathLink, func(string, string) error { return os.ErrPermission })
				}
				changed := false
				inject := func() {
					changed = true
					if data, err := os.ReadFile(published); err != nil || string(data) != "before" {
						t.Fatalf("missing publication: %q %v", data, err)
					}
					switch change {
					case "missing":
						if err := os.Remove(file); err != nil {
							t.Fatal(err)
						}
					case "replaced":
						if err := os.Rename(file, file+".saved"); err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(file, []byte("before"), 0o644); err != nil {
							t.Fatal(err)
						}
					case "edited":
						if err := os.WriteFile(file, []byte("edited"), 0o644); err != nil {
							t.Fatal(err)
						}
					case "unreadable":
						testseam.Swap(t, &skillPathLstat, func(name string) (os.FileInfo, error) {
							if name == file {
								return nil, os.ErrPermission
							}
							return os.Lstat(name)
						})
					}
					if change == "edited" || change == "replaced" {
						if err := os.Chtimes(file, stamp, stamp); err != nil {
							t.Fatal(err)
						}
					}
				}
				if before {
					// First source check after the destination digest has been verified.
					testseam.Swap(t, &skillPathLstat, func(path string) (os.FileInfo, error) {
						if path == file && !changed {
							if _, err := os.Lstat(published); err == nil {
								inject()
							}
						}
						return os.Lstat(path)
					})
				}
				removeErr := errors.New("source unlink failed")
				testseam.Swap(t, &skillPathRemove, func(path string) error {
					if path != file {
						return os.Remove(path)
					}
					if before {
						t.Fatal("unlink attempted after source changed")
					}
					inject()
					return removeErr
				})
				err := moveSkillPathRecoverably(src, dst)
				if !changed || (!before && !errors.Is(err, removeErr)) || errors.Is(err, ErrSkillPathPublicationUncertain) != (change != "unchanged") {
					t.Fatalf("unexpected move outcome: %v", err)
				}
				assertUpgradeSkillContent(t, src, "first")
				if change == "missing" {
					if _, err := os.Lstat(file); !os.IsNotExist(err) {
						t.Fatalf("unexpected source restoration: %v", err)
					}
				} else {
					want := "before"
					if change == "edited" {
						want = "edited"
					}
					if data, err := os.ReadFile(file); err != nil || string(data) != want {
						t.Fatalf("source changed: %q %v", data, err)
					}
				}
				if change == "unchanged" {
					if _, err := os.Lstat(dst); !os.IsNotExist(err) {
						t.Fatalf("unchanged source should permit retraction: %v", err)
					}
					return
				}
				want := "before"
				if kind == "hardlink" && change == "edited" {
					want = "edited" // Both names share the same inode.
				}
				if data, err := os.ReadFile(published); err != nil || string(data) != want {
					t.Fatalf("retained destination: %q %v", data, err)
				}
			})
		}
	}
}

func TestCrossPlatformCoverageChildMoveSourceRemovalFailure(t *testing.T) {
	for _, kind := range []string{"copy", "hardlink", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
			seedUpgradeSkill(t, src, "first", false)
			child, published := filepath.Join(src, "z-child"), filepath.Join(dst, "z-child")
			if kind == "symlink" {
				if err := os.Symlink("SKILL.md", child); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}
			} else if err := os.WriteFile(child, []byte("last"), 0o644); err != nil {
				t.Fatal(err)
			}
			if kind == "copy" {
				testseam.Swap(t, &skillPathLink, func(string, string) error { return os.ErrPermission })
			}
			removeErr := errors.New("injected source removal failure")
			fail := true
			testseam.Swap(t, &skillPathRemove, func(name string) error {
				if name == child && fail {
					before, err := os.Lstat(child)
					if err != nil {
						t.Fatal(err)
					}
					after, err := os.Lstat(published)
					if err != nil || os.SameFile(before, after) != (kind == "hardlink") {
						t.Fatalf("expected %s publication before source removal, got %v, %v", kind, after, err)
					}
					return removeErr
				}
				return os.Remove(name)
			})
			if _, err := renameSkillDirNoReplaceFallback(src, dst); !errors.Is(err, removeErr) {
				t.Fatalf("lost source error: %v", err)
			}
			assertUpgradeSkillContent(t, src, "first")
			if _, err := os.Lstat(dst); !os.IsNotExist(err) {
				t.Fatalf("claim survived rollback: %v", err)
			}
			fail = false
			if _, err := renameSkillDirNoReplaceFallback(src, dst); err != nil {
				t.Fatalf("retry: %v", err)
			}
			if _, err := os.Lstat(published); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCrossPlatformCoverageChildMoveRetraction(t *testing.T) {
	t.Run("changed link target", func(t *testing.T) {
		dir := t.TempDir()
		src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
		removeErr := errors.New("remove source")
		removed := false
		testseam.Swap(t, &skillPathReadlink, func(name string) (string, error) {
			if name == src || !removed {
				return "original", nil
			}
			return "foreign", nil
		})
		testseam.Swap(t, &skillPathSymlink, func(target, name string) error {
			return os.WriteFile(name, []byte(target), 0o644)
		})
		testseam.Swap(t, &skillPathRemove, func(name string) error {
			if name != src {
				t.Fatalf("removing a different link: %s", name)
			}
			removed = true
			return removeErr
		})
		_, err := renameSkillSymlinkNoReplaceFallback(src, dst)
		if !errors.Is(err, removeErr) || !errors.Is(err, ErrSkillPathPublicationUncertain) {
			t.Fatalf("expected retained link and source error: %v", err)
		}
	})

	for _, action := range []string{"remove fails", "replaced", "gone", "stat fails"} {
		t.Run(action, func(t *testing.T) {
			dir := t.TempDir()
			src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
			if err := os.WriteFile(src, []byte("payload"), 0o644); err != nil {
				t.Fatal(err)
			}
			removeErr, retractErr := errors.New("remove source"), errors.New("retract destination")
			testseam.Swap(t, &skillPathLink, func(string, string) error { return os.ErrPermission })
			testseam.Swap(t, &skillPathRemove, func(name string) error {
				if name == dst {
					if action != "remove fails" {
						t.Fatalf("removing unowned destination: %s", name)
					}
					return retractErr
				}
				switch action {
				case "replaced":
					if err := os.Rename(dst, dst+".aside"); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(dst, []byte("foreign"), 0o644); err != nil {
						t.Fatal(err)
					}
				case "gone":
					if err := os.Remove(dst); err != nil {
						t.Fatal(err)
					}
				case "stat fails":
					testseam.Swap(t, &skillPathLstat, func(string) (os.FileInfo, error) { return nil, retractErr })
				}
				return removeErr
			})
			_, err := renameSkillPathNoReplaceFallback(src, dst)
			if !errors.Is(err, removeErr) || ((action == "remove fails" || action == "stat fails") && !errors.Is(err, retractErr)) {
				t.Fatalf("missing original or cleanup error: %v", err)
			}
			if action == "replaced" {
				if data, err := os.ReadFile(dst); err != nil || string(data) != "foreign" {
					t.Fatalf("replacement changed: %q, %v", data, err)
				}
			}
		})
	}
}

// TestCrossPlatformCoverageNoReplaceRenameFallback pins the degradation path for
// filesystems that reject RENAME_NOREPLACE / RENAME_EXCL (NFS, FUSE, overlayfs).
// Those installs must still publish, and must still refuse to clobber an
// occupied destination. The fallback uses atomic no-clobber primitives
// (os.Mkdir for directories, os.Link for files) instead of a TOCTOU-prone
// check-then-rename.
func TestCrossPlatformCoverageNoReplaceRenameFallback(t *testing.T) {
	unsupported := testNoReplaceUnsupportedErrors()

	t.Run("publishes a file when the filesystem rejects the flag", func(t *testing.T) {
		for _, unsupportedErr := range unsupported {
			dir := t.TempDir()
			source := filepath.Join(dir, "source")
			destination := filepath.Join(dir, "destination")
			if err := os.WriteFile(source, []byte("payload"), 0o644); err != nil {
				t.Fatal(err)
			}
			testseam.Swap(t, &skillPathRenameNoReplaceAtomic, func(string, string) error { return unsupportedErr })
			if _, err := renameSkillPathNoReplace(source, destination); err != nil {
				t.Fatalf("fallback must publish for %v, got %v", unsupportedErr, err)
			}
			if data, err := os.ReadFile(destination); err != nil || string(data) != "payload" {
				t.Fatalf("destination = %q, %v", data, err)
			}
			if _, err := os.Lstat(source); !os.IsNotExist(err) {
				t.Fatalf("source must be gone, stat err=%v", err)
			}
		}
	})

	t.Run("publishes a directory when the filesystem rejects the flag", func(t *testing.T) {
		for _, unsupportedErr := range unsupported {
			dir := t.TempDir()
			source := filepath.Join(dir, "source")
			destination := filepath.Join(dir, "destination")
			seedUpgradeSkill(t, source, "payload", false)
			testseam.Swap(t, &skillPathRenameNoReplaceAtomic, func(string, string) error { return unsupportedErr })
			if _, err := renameSkillPathNoReplace(source, destination); err != nil {
				t.Fatalf("fallback must publish for %v, got %v", unsupportedErr, err)
			}
			assertUpgradeSkillContent(t, destination, "payload")
			if _, err := os.Lstat(source); !os.IsNotExist(err) {
				t.Fatalf("source must be gone, stat err=%v", err)
			}
		}
	})

	t.Run("still refuses an occupied destination for files", func(t *testing.T) {
		dir := t.TempDir()
		source := filepath.Join(dir, "source")
		destination := filepath.Join(dir, "destination")
		for _, path := range []string{source, destination} {
			if err := os.WriteFile(path, []byte(filepath.Base(path)), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		testseam.Swap(t, &skillPathRenameNoReplaceAtomic, func(string, string) error { return errNoReplaceRenameUnsupported })
		_, err := renameSkillPathNoReplace(source, destination)
		if !errors.Is(err, os.ErrExist) {
			t.Fatalf("occupied destination must report ErrExist, got %v", err)
		}
		if data, readErr := os.ReadFile(destination); readErr != nil || string(data) != "destination" {
			t.Fatalf("destination must be untouched, got %q, %v", data, readErr)
		}
		if _, statErr := os.Lstat(source); statErr != nil {
			t.Fatalf("source must be preserved: %v", statErr)
		}
	})

	t.Run("link permission or capability errors use exclusive copy", func(t *testing.T) {
		dir := t.TempDir()
		source, destination := filepath.Join(dir, "source"), filepath.Join(dir, "destination")
		testseam.Swap(t, &skillPathRenameNoReplaceAtomic, func(string, string) error { return errNoReplaceRenameUnsupported })
		for _, failure := range []error{os.ErrPermission, syscall.EPERM, syscall.EACCES, syscall.ENOTSUP, syscall.ENOSYS, syscall.EROFS, errors.ErrUnsupported} {
			t.Run(failure.Error(), func(t *testing.T) {
				testseam.Swap(t, &skillPathLink, func(string, string) error { return &os.LinkError{Op: "link", Err: failure} })
				if err := os.WriteFile(source, []byte("payload"), 0o755); err != nil {
					t.Fatal(err)
				}
				before, err := os.Stat(source)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := renameSkillPathNoReplace(source, destination); err != nil {
					t.Fatal(err)
				}
				after, err := os.Stat(destination)
				if err != nil || after.Mode().Perm() != before.Mode().Perm() {
					t.Fatalf("copied permissions: %v %v", after, err)
				}
				if _, err := os.Lstat(source); !os.IsNotExist(err) {
					t.Fatalf("source left behind: %v", err)
				}
				if err := os.WriteFile(source, []byte("next"), 0o644); err != nil {
					t.Fatal(err)
				}
				if _, err := renameSkillPathNoReplace(source, destination); !errors.Is(err, os.ErrExist) {
					t.Fatalf("occupied copy target: %v", err)
				}
				for name, want := range map[string]string{source: "next", destination: "payload"} {
					if got, err := os.ReadFile(name); err != nil || string(got) != want {
						t.Fatalf("%s: %q %v", name, got, err)
					}
					if err := os.Remove(name); err != nil {
						t.Fatal(err)
					}
				}
			})
		}
	})

	t.Run("failed exclusive copy preserves source and retracts partial output", func(t *testing.T) {
		dir := t.TempDir()
		source, destination := filepath.Join(dir, "source"), filepath.Join(dir, "destination")
		if err := os.WriteFile(source, []byte("payload"), 0o644); err != nil {
			t.Fatal(err)
		}
		testseam.Swap(t, &skillPathRenameNoReplaceAtomic, func(string, string) error { return errNoReplaceRenameUnsupported })
		testseam.Swap(t, &skillPathLink, func(string, string) error { return os.ErrPermission })
		testseam.Swap(t, &skillPathSync, func(*os.File) error { return os.ErrInvalid })
		if _, err := renameSkillPathNoReplace(source, destination); !errors.Is(err, os.ErrInvalid) {
			t.Fatalf("sync error: %v", err)
		}
		if _, err := os.Lstat(destination); !os.IsNotExist(err) {
			t.Fatalf("partial file retained: %v", err)
		}
		if data, err := os.ReadFile(source); err != nil || string(data) != "payload" {
			t.Fatalf("source changed: %q %v", data, err)
		}
	})

	t.Run("directory claim survives linkless publication", func(t *testing.T) {
		dir := t.TempDir()
		source, destination := filepath.Join(dir, "source"), filepath.Join(dir, "destination")
		seedUpgradeSkill(t, source, "payload", false)
		forceChildMove(t)
		testseam.Swap(t, &skillPathLink, func(string, string) error { return os.ErrPermission })
		publication, err := PublishSkillPathNoReplace(source, destination)
		if err != nil {
			t.Fatal(err)
		}
		defer ReleaseSkillPathPublications([]SkillPathPublication{publication})
		assertUpgradeSkillContent(t, destination, "payload")
	})

	t.Run("refuses an occupied directory destination via mkdir EEXIST", func(t *testing.T) {
		dir := t.TempDir()
		source := filepath.Join(dir, "source")
		destination := filepath.Join(dir, "destination")
		seedUpgradeSkill(t, source, "payload", false)
		seedUpgradeSkill(t, destination, "existing", false)
		testseam.Swap(t, &skillPathRenameNoReplaceAtomic, func(string, string) error { return errNoReplaceRenameUnsupported })
		_, err := renameSkillPathNoReplace(source, destination)
		if !errors.Is(err, os.ErrExist) {
			t.Fatalf("occupied destination must report ErrExist, got %v", err)
		}
		assertUpgradeSkillContent(t, destination, "existing")
		assertUpgradeSkillContent(t, source, "payload")
	})

	t.Run("concurrent entry in the claimed directory aborts with the destination retained", func(t *testing.T) {
		dir := t.TempDir()
		source := filepath.Join(dir, "source")
		destination := filepath.Join(dir, "destination")
		seedUpgradeSkill(t, source, "payload", false)
		testseam.Swap(t, &skillPathRenameNoReplaceAtomic, func(string, string) error { return errNoReplaceRenameUnsupported })
		testseam.Swap(t, &skillPathMkdir, func(dst string, mode os.FileMode) error {
			if err := os.Mkdir(dst, mode); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(dst, "foreign"), []byte("foreign"), 0o644)
		})
		_, err := renameSkillPathNoReplace(source, destination)
		if !errors.Is(err, os.ErrExist) || !strings.Contains(err.Error(), "并发写入") {
			t.Fatalf("concurrent claim entry must abort with ErrExist, got %v", err)
		}
		if data, readErr := os.ReadFile(filepath.Join(destination, "foreign")); readErr != nil || string(data) != "foreign" {
			t.Fatalf("foreign entry must be retained, got %q, %v", data, readErr)
		}
		assertUpgradeSkillContent(t, source, "payload")
	})

	t.Run("a genuine error is not retried", func(t *testing.T) {
		dir := t.TempDir()
		source := filepath.Join(dir, "source")
		if err := os.WriteFile(source, []byte("payload"), 0o644); err != nil {
			t.Fatal(err)
		}
		calls := 0
		testseam.Swap(t, &skillPathRenameNoReplaceAtomic, func(string, string) error {
			calls++
			return os.ErrPermission
		})
		if _, err := renameSkillPathNoReplace(source, filepath.Join(dir, "destination")); !errors.Is(err, os.ErrPermission) {
			t.Fatalf("permission error must surface, got %v", err)
		}
		if calls != 1 {
			t.Fatalf("atomic attempts = %d, want 1", calls)
		}
	})

	t.Run("source stat failure surfaces without rename", func(t *testing.T) {
		dir := t.TempDir()
		source := filepath.Join(dir, "source")
		if err := os.WriteFile(source, []byte("payload"), 0o644); err != nil {
			t.Fatal(err)
		}
		destination := filepath.Join(dir, "destination")
		testseam.Swap(t, &skillPathRenameNoReplaceAtomic, func(string, string) error { return errNoReplaceRenameUnsupported })
		testseam.Swap(t, &skillPathLstat, func(string) (os.FileInfo, error) { return nil, os.ErrPermission })
		_, err := renameSkillPathNoReplace(source, destination)
		if !errors.Is(err, os.ErrPermission) {
			t.Fatalf("stat error must surface, got %v", err)
		}
		if _, statErr := os.Lstat(source); statErr != nil {
			t.Fatalf("source must be preserved: %v", statErr)
		}
	})

	t.Run("cross-device errors still reach the copy fallback", func(t *testing.T) {
		crossDevice := testCrossDeviceError()
		if isNoReplaceRenameUnsupported(crossDevice) {
			t.Fatal("cross-device error must not be treated as an unsupported flag")
		}
		dir := t.TempDir()
		source := filepath.Join(dir, "source")
		if err := os.MkdirAll(source, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(source, "SKILL.md"), []byte("payload"), 0o644); err != nil {
			t.Fatal(err)
		}
		destination := filepath.Join(dir, "backup", "destination")
		original := skillPathRenameNoReplaceAtomic
		testseam.Swap(t, &skillPathRenameNoReplaceAtomic, func(from, to string) error {
			if from == source {
				return crossDevice
			}
			return original(from, to)
		})
		if err := moveSkillPathRecoverably(source, destination); err != nil {
			t.Fatalf("cross-device move = %v", err)
		}
		if data, err := os.ReadFile(filepath.Join(destination, "SKILL.md")); err != nil || string(data) != "payload" {
			t.Fatalf("cross-device destination = %q, %v", data, err)
		}
	})

	t.Run("mkdir failure with non-EEXIST error surfaces", func(t *testing.T) {
		dir := t.TempDir()
		source := filepath.Join(dir, "source")
		destination := filepath.Join(dir, "destination")
		seedUpgradeSkill(t, source, "payload", false)
		testseam.Swap(t, &skillPathRenameNoReplaceAtomic, func(string, string) error { return errNoReplaceRenameUnsupported })
		testseam.Swap(t, &skillPathMkdir, func(string, os.FileMode) error { return os.ErrPermission })
		_, err := renameSkillPathNoReplace(source, destination)
		if !errors.Is(err, os.ErrPermission) {
			t.Fatalf("mkdir error must surface, got %v", err)
		}
		assertUpgradeSkillContent(t, source, "payload")
	})

	t.Run("remove failure after exclusive publication surfaces", func(t *testing.T) {
		dir := t.TempDir()
		source := filepath.Join(dir, "source")
		destination := filepath.Join(dir, "destination")
		seedUpgradeSkill(t, source, "payload", false)
		testseam.Swap(t, &skillPathRenameNoReplaceAtomic, func(string, string) error { return errNoReplaceRenameUnsupported })
		removeErr := errors.New("simulated remove failure")
		testseam.Swap(t, &skillPathRemove, func(string) error { return removeErr })
		_, err := renameSkillPathNoReplace(source, destination)
		if !errors.Is(err, removeErr) {
			t.Fatalf("remove error must surface, got %v", err)
		}
		if _, statErr := os.Lstat(destination); statErr != nil {
			t.Fatalf("destination must still exist after remove failure: %v", statErr)
		}
		assertUpgradeSkillContent(t, source, "payload")
		_ = os.RemoveAll(destination)
	})

	t.Run("fallback uses exclusive child moves even for an empty destination", func(t *testing.T) {
		dir := t.TempDir()
		source := filepath.Join(dir, "source")
		destination := filepath.Join(dir, "destination")
		seedUpgradeSkill(t, source, "payload", false)
		testseam.Swap(t, &skillPathRenameNoReplaceAtomic, func(string, string) error { return errNoReplaceRenameUnsupported })
		testseam.Swap(t, &skillPathRename, func(string, string) error {
			t.Fatal("must not rename over a directory claim")
			return os.ErrExist
		})
		if _, err := renameSkillPathNoReplace(source, destination); err != nil {
			t.Fatalf("child-move must publish, got %v", err)
		}
		assertUpgradeSkillContent(t, destination, "payload")
		if _, err := os.Lstat(source); !os.IsNotExist(err) {
			t.Fatalf("source must be gone, stat err=%v", err)
		}
	})

	t.Run("a swapped empty directory is never populated or removed", func(t *testing.T) {
		dir := t.TempDir()
		src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
		seedUpgradeSkill(t, src, "original", false)
		var replacement os.FileInfo
		testseam.Swap(t, &skillPathReadDir, func(name string) ([]os.DirEntry, error) {
			if name == dst && replacement == nil {
				if err := os.Rename(dst, dst+".aside"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(dst, 0o700); err != nil {
					t.Fatal(err)
				}
				var err error
				if replacement, err = os.Lstat(dst); err != nil {
					t.Fatal(err)
				}
			}
			return os.ReadDir(name)
		})
		if _, err := renameSkillDirNoReplaceFallback(src, dst); !errors.Is(err, ErrSkillPathPublicationUncertain) {
			t.Fatalf("swapped directory: %v", err)
		}
		assertUpgradeSkillContent(t, src, "original")
		if entry, err := os.Lstat(dst); err != nil || !os.SameFile(entry, replacement) {
			t.Fatalf("replacement removed: %v", err)
		}
		if entries, err := os.ReadDir(dst); err != nil || len(entries) != 0 {
			t.Fatalf("replacement populated: %v %v", entries, err)
		}
	})

	t.Run("non-regular non-directory source fails safely", func(t *testing.T) {
		dir := t.TempDir()
		source := filepath.Join(dir, "source")
		destination := filepath.Join(dir, "destination")
		if err := os.WriteFile(source, []byte("payload"), 0o644); err != nil {
			t.Fatal(err)
		}
		testseam.Swap(t, &skillPathRenameNoReplaceAtomic, func(string, string) error { return errNoReplaceRenameUnsupported })
		testseam.Swap(t, &skillPathLstat, func(string) (os.FileInfo, error) { return mockSpecialInfo{}, nil })
		_, err := renameSkillPathNoReplace(source, destination)
		if !errors.Is(err, errNoReplaceRenameUnsupported) {
			t.Fatalf("unsupported error must surface for special files, got %v", err)
		}
	})
}
