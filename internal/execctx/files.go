package execctx

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// OpenFile anchors request IO to os.Root after physical path validation.
func OpenFile(ctx context.Context, path string, flags int, perm os.FileMode) (*os.File, error) {
	resolved, err := ResolvePath(ctx, path)
	if err != nil {
		return nil, err
	}
	if !IsServerMode(ctx) {
		return os.OpenFile(resolved, flags, perm)
	}
	ec, _ := From(ctx)
	rootPath, err := filepath.EvalSymlinks(ec.FS.AllowedRoot)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	rel, err := filepath.Rel(rootPath, resolved)
	if err != nil {
		return nil, err
	}
	file, err := root.OpenFile(rel, flags|syscall.O_NONBLOCK, perm)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		file.Close()
		return nil, &PathError{Code: "FS_FILE_TYPE_DISABLED"}
	}
	return file, nil
}

func ReadFile(ctx context.Context, path string) ([]byte, error) {
	f, err := OpenFile(ctx, path, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

func WriteFile(ctx context.Context, path string, data []byte, perm os.FileMode) error {
	f, err := OpenFile(ctx, path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(data)
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}

func (e *PathError) ExitCode() int { return 3 }

// ReadDir uses the same rooted filesystem as request file reads.
func ReadDir(ctx context.Context, path string) ([]os.DirEntry, error) {
	root, rel, err := rootPath(ctx, path)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return fs.ReadDir(root.FS(), filepath.ToSlash(rel))
}

func rootPath(ctx context.Context, path string) (*os.Root, string, error) {
	resolved, err := ResolvePath(ctx, path)
	if err != nil {
		return nil, "", err
	}
	ec, _ := From(ctx)
	base, err := filepath.EvalSymlinks(ec.FS.AllowedRoot)
	if err != nil {
		return nil, "", err
	}
	rel, err := filepath.Rel(base, resolved)
	if err != nil {
		return nil, "", err
	}
	root, err := os.OpenRoot(base)
	return root, rel, err
}
func MkdirAll(ctx context.Context, path string, perm os.FileMode) error {
	if !IsServerMode(ctx) {
		return os.MkdirAll(path, perm)
	}
	root, rel, err := rootPath(ctx, path)
	if err != nil {
		return err
	}
	defer root.Close()
	return root.MkdirAll(rel, perm)
}
func Remove(ctx context.Context, path string) error {
	if !IsServerMode(ctx) {
		return os.Remove(path)
	}
	root, rel, err := rootPath(ctx, path)
	if err != nil {
		return err
	}
	defer root.Close()
	return root.Remove(rel)
}
func RemoveAll(ctx context.Context, path string) error {
	if !IsServerMode(ctx) {
		return os.RemoveAll(path)
	}
	root, rel, err := rootPath(ctx, path)
	if err != nil {
		return err
	}
	defer root.Close()
	return root.RemoveAll(rel)
}

func MkdirTemp(ctx context.Context, dir, pattern string) (string, error) {
	if !IsServerMode(ctx) {
		return os.MkdirTemp(dir, pattern)
	}
	ec, _ := From(ctx)
	if dir == "" {
		dir = ec.FS.WorkDir
		if dir == "" {
			dir = ec.FS.AllowedRoot
		}
	}
	base, err := ResolvePath(ctx, dir)
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return "", err
	}
	defer root.Close()
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	name := fmt.Sprintf(".dws-%x", random)
	if err := root.Mkdir(name, 0700); err != nil {
		return "", err
	}
	return filepath.Join(base, name), nil
}

func WriteStreamAtomic(ctx context.Context, path string, reader io.Reader) (int64, error) {
	resolved, err := ResolvePath(ctx, path)
	if err != nil {
		return 0, err
	}
	ec, _ := From(ctx)
	base, err := filepath.EvalSymlinks(ec.FS.AllowedRoot)
	if err != nil {
		return 0, err
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	target, err := filepath.Rel(base, resolved)
	if err != nil {
		return 0, err
	}
	if err := root.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return 0, err
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return 0, err
	}
	temp := filepath.Join(filepath.Dir(target), fmt.Sprintf(".dws-%x.part", random))
	f, err := root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return 0, err
	}
	defer root.Remove(temp)
	n, err := io.Copy(f, reader)
	if err != nil {
		f.Close()
		return n, err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return n, err
	}
	if err := f.Close(); err != nil {
		return n, err
	}
	return n, root.Rename(temp, target)
}

func Stat(ctx context.Context, path string) (os.FileInfo, error) {
	if !IsServerMode(ctx) {
		return os.Stat(path)
	}
	root, rel, err := rootPath(ctx, path)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.Stat(rel)
}

// Rename publishes a request-owned directory/file without leaving the root.
func Rename(ctx context.Context, oldPath, newPath string) error {
	if !IsServerMode(ctx) {
		return os.Rename(oldPath, newPath)
	}
	root, oldName, err := rootPath(ctx, oldPath)
	if err != nil {
		return err
	}
	defer root.Close()
	target, err := ResolvePath(ctx, newPath)
	if err != nil {
		return err
	}
	ec, _ := From(ctx)
	base, err := filepath.EvalSymlinks(ec.FS.AllowedRoot)
	if err != nil {
		return err
	}
	newName, err := filepath.Rel(base, target)
	if err != nil {
		return err
	}
	return root.Rename(oldName, newName)
}

// Link atomically publishes a request-owned file without clobbering an existing target.
func Link(ctx context.Context, oldPath, newPath string) error {
	if !IsServerMode(ctx) {
		return os.Link(oldPath, newPath)
	}
	root, oldName, err := rootPath(ctx, oldPath)
	if err != nil {
		return err
	}
	defer root.Close()
	target, err := ResolvePath(ctx, newPath)
	if err != nil {
		return err
	}
	ec, _ := From(ctx)
	base, err := filepath.EvalSymlinks(ec.FS.AllowedRoot)
	if err != nil {
		return err
	}
	newName, err := filepath.Rel(base, target)
	if err != nil {
		return err
	}
	return root.Link(oldName, newName)
}

// CreateTemp creates an exclusive regular file anchored to the request root.
func CreateTemp(ctx context.Context, dir, pattern string) (*os.File, error) {
	if !IsServerMode(ctx) {
		return os.CreateTemp(dir, pattern)
	}
	if dir == "" {
		dir = "."
	}
	prefix, suffix, found := strings.Cut(pattern, "*")
	if !found {
		suffix = ""
	}
	return OpenFile(ctx, filepath.Join(dir, prefix+rand.Text()+suffix), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
}
