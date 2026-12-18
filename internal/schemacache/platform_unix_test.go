//go:build (darwin || linux) && (amd64 || arm64)

package schemacache

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"golang.org/x/sys/unix"
)

func testIdentity(t *testing.T, edition string) ExpectedIdentity {
	t.Helper()
	editionDigest, err := EditionSHA256(edition)
	if err != nil {
		t.Fatal(err)
	}
	return ExpectedIdentity{
		CatalogSnapshotVersion: 9,
		EditionSHA256:          editionDigest,
		SourceSHA256:           sha256.Sum256([]byte("source")),
		SurfaceSHA256:          sha256.Sum256([]byte("surface")),
		BuildID:                sha256.Sum256([]byte("build")),
	}
}

func testArtifact(kind ArtifactKind, payload []byte) Artifact {
	return Artifact{
		Expectation: ArtifactExpectation{
			Kind: kind, Serializer: SerializerProtobuf, Codec: CodecRaw,
			FormatVersion: DTOFormatVersion, EncodedLength: uint64(len(payload)),
			DecodedLength: uint64(len(payload)), EncodedSHA256: sha256.Sum256(payload),
		},
		Payload: append([]byte(nil), payload...),
	}
}

// privateTestBase creates a 0700 temp directory under the user's home so the
// secure ancestry walk succeeds. t.TempDir() lands under /tmp (1777,
// world-writable) on CI runners, which validateAncestryDirectory rejects.
func privateTestBase(t *testing.T) string {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	base, err := os.MkdirTemp(home, ".dws-schemacache-test-")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(base, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	resolved, err := filepath.EvalSymlinks(base)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

func openTestCache(t *testing.T, ops unixIO) (*Cache, *Counters, ExpectedIdentity) {
	t.Helper()
	base := privateTestBase(t)
	oldUserCacheDir, oldPlatformIO := userCacheDir, platformIO
	userCacheDir = func() (string, error) { return base, nil }
	if ops == nil {
		ops = realUnixIO{}
	}
	platformIO = ops
	t.Cleanup(func() {
		userCacheDir, platformIO = oldUserCacheDir, oldPlatformIO
	})
	counters := &Counters{}
	cache, err := Open("official", WithCounters(counters))
	if err != nil {
		t.Fatalf("Open: %v (base %s)", err, base)
	}
	t.Cleanup(func() { _ = cache.Close() })
	return cache, counters, testIdentity(t, "official")
}

func TestCrossPlatformCoverageSecureReadPathsAndCounters(t *testing.T) {
	cache, counters, identity := openTestCache(t, nil)
	meta := testArtifact(KindMeta, []byte("authenticated meta"))
	registry := testArtifact(KindRegistry, []byte("alpha-product-beta-product"))
	if err := cache.Publish(identity, registry, meta); err != nil {
		t.Fatal(err)
	}

	before := counters.Snapshot()
	gotMeta, err := cache.ReadMeta(identity, meta.Expectation)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotMeta) != string(meta.Payload) {
		t.Fatalf("Meta = %q", gotMeta)
	}
	afterMeta := counters.Snapshot()
	if afterMeta.RegistryReadOps != before.RegistryReadOps || afterMeta.RegistryReadBytes != before.RegistryReadBytes {
		t.Fatal("Meta/overview path read Registry payload")
	}

	opened, err := cache.OpenRegistry(identity, registry.Expectation)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	afterOpen := counters.Snapshot()
	if afterOpen.RegistryReadOps != afterMeta.RegistryReadOps {
		t.Fatal("OpenRegistry hashed or read Registry payload")
	}
	rangeBytes := registry.Payload[6:13]
	gotRange, err := opened.ReadRange(RangeDescriptor{Offset: 6, Length: 7, SHA256: sha256.Sum256(rangeBytes)})
	if err != nil {
		t.Fatal(err)
	}
	if string(gotRange) != string(rangeBytes) {
		t.Fatalf("range = %q", gotRange)
	}
	afterRange := counters.Snapshot()
	if delta := afterRange.RegistryReadBytes - afterOpen.RegistryReadBytes; delta != uint64(len(rangeBytes)) {
		t.Fatalf("targeted Registry read bytes = %d, want %d", delta, len(rangeBytes))
	}
	if err := opened.ValidateAggregate(); err != nil {
		t.Fatal(err)
	}
	if counters.Snapshot().RegistryReadBytes-afterRange.RegistryReadBytes != uint64(len(registry.Payload)) {
		t.Fatal("aggregate validation did not read the exact payload")
	}
}

func TestCrossPlatformCoverageReadMetaRejectsPartialTrailingAndUntrustedSelfDigest(t *testing.T) {
	cache, _, identity := openTestCache(t, nil)
	meta := testArtifact(KindMeta, []byte("trusted"))
	registry := testArtifact(KindRegistry, []byte("registry"))
	if err := cache.Publish(identity, registry, meta); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cache.Directory(), metaFileName)
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	for name, bytes := range map[string][]byte{
		"partial":  original[:len(original)-1],
		"trailing": append(append([]byte(nil), original...), 0),
	} {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(path, bytes, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := cache.ReadMeta(identity, meta.Expectation); !errors.Is(err, ErrInvalidArtifact) {
				t.Fatalf("ReadMeta error = %v", err)
			}
		})
	}

	forgedPayload := []byte("forged!")
	forged := testArtifact(KindMeta, forgedPayload)
	forgedHeader, err := envelopeFrom(identity, forged.Expectation)
	if err != nil {
		t.Fatal(err)
	}
	headerBytes, err := forgedHeader.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(headerBytes, forgedPayload...), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := cache.ReadMeta(identity, meta.Expectation); !errors.Is(err, ErrIdentityMismatch) {
		t.Fatalf("self-consistent forged artifact error = %v", err)
	}
}

func TestCrossPlatformCoverageSecureFileAndDirectoryRejections(t *testing.T) {
	t.Run("invalid edition traversal", func(t *testing.T) {
		if _, err := Open("../escape"); !errors.Is(err, ErrUnsafePath) {
			t.Fatalf("Open error = %v", err)
		}
	})

	for _, test := range []struct {
		name  string
		setup func(t *testing.T, cache *Cache, target string)
	}{
		{"symlink", func(t *testing.T, cache *Cache, target string) {
			other := filepath.Join(cache.Directory(), "other")
			if err := os.WriteFile(other, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(other, target); err != nil {
				t.Fatal(err)
			}
		}},
		{"directory", func(t *testing.T, _ *Cache, target string) {
			if err := os.Mkdir(target, 0o700); err != nil {
				t.Fatal(err)
			}
		}},
		{"wrong mode", func(t *testing.T, _ *Cache, target string) {
			if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			// 创建权限受 umask 影响；显式设置以保证命中不安全权限分支。
			if err := os.Chmod(target, 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{"hardlink", func(t *testing.T, cache *Cache, target string) {
			other := filepath.Join(cache.Directory(), "linked")
			if err := os.WriteFile(other, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(other, target); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			cache, _, identity := openTestCache(t, nil)
			target := filepath.Join(cache.Directory(), metaFileName)
			test.setup(t, cache, target)
			expected := testArtifact(KindMeta, []byte("x")).Expectation
			if _, err := cache.ReadMeta(identity, expected); !errors.Is(err, ErrUnsafePath) {
				t.Fatalf("ReadMeta error = %v", err)
			}
		})
	}
}

func TestCrossPlatformCoverageSecureRootRejectsSymlinkAndWritableOwnedSuffix(t *testing.T) {
	for name, prepare := range map[string]func(*testing.T, string){
		"symlink": func(t *testing.T, base string) {
			destination := t.TempDir()
			if err := os.Symlink(destination, filepath.Join(base, "dws")); err != nil {
				t.Fatal(err)
			}
		},
		"writable": func(t *testing.T, base string) {
			path := filepath.Join(base, "dws")
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, 0o755); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			base := privateTestBase(t)
			prepare(t, base)
			old := userCacheDir
			userCacheDir = func() (string, error) { return base, nil }
			t.Cleanup(func() { userCacheDir = old })
			if _, err := Open("official"); !errors.Is(err, ErrUnsafePath) {
				t.Fatalf("Open error = %v", err)
			}
		})
	}
}

func TestCrossPlatformCoverageUserCacheSymlinkAncestors(t *testing.T) {
	for _, env := range []string{"HOME", "XDG_CACHE_HOME"} {
		t.Run(env, func(t *testing.T) {
			if env == "XDG_CACHE_HOME" && runtime.GOOS != "linux" {
				t.Skip("only Linux uses XDG_CACHE_HOME")
			}
			home := privateTestBase(t)
			link := filepath.Join(privateTestBase(t), "alias")
			if err := os.Symlink(home, link); err != nil {
				t.Fatal(err)
			}
			t.Setenv("XDG_CACHE_HOME", "")
			suffix := ""
			if env == "XDG_CACHE_HOME" {
				suffix = "missing/cache"
			}
			t.Setenv(env, filepath.Join(link, suffix))
			if _, err := Open("open", WithUserOnly(), WithNoCreate()); !errors.Is(err, ErrNotFound) {
				t.Fatalf("cold probe = %v, want ErrNotFound", err)
			}
			base, err := os.UserCacheDir()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(base); !os.IsNotExist(err) {
				t.Fatalf("cold probe created the cache base: %v", err)
			}

			identity := testIdentity(t, "open")
			for _, writer := range []string{link, home} {
				t.Setenv(env, filepath.Join(writer, suffix))
				cache, err := Open("open", WithUserOnly())
				if err != nil {
					t.Fatal(err)
				}
				meta := testArtifact(KindMeta, []byte(filepath.Base(writer)))
				err = cache.WriteArtifact(identity, meta)
				cache.Close()
				if err != nil {
					t.Fatal(err)
				}

				t.Setenv(env, filepath.Join(link, suffix))
				warm, err := Open("open", WithUserOnly(), WithNoCreate())
				if err != nil {
					t.Fatal(err)
				}
				got, err := warm.ReadMeta(identity, meta.Expectation)
				warm.Close()
				if err != nil || !slices.Equal(got, meta.Payload) {
					t.Fatalf("warm read = %q, %v", got, err)
				}
			}
		})
	}
}

func TestCrossPlatformCoverageSymlinkedUserCacheBoundary(t *testing.T) {
	for _, part := range []string{"dws", "dws/schema", "dangling", "loop"} {
		t.Run(part, func(t *testing.T) {
			base := privateTestBase(t)
			link := filepath.Join(privateTestBase(t), "alias")
			target := base
			switch part {
			case "dangling":
				target = filepath.Join(base, "missing")
			case "loop":
				target = link
			default:
				path := filepath.Join(base, part)
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(privateTestBase(t), path); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
			UseUserCacheDirForTest(t, link)
			if _, err := Open("open", WithUserOnly()); !errors.Is(err, ErrUnsafePath) {
				t.Fatalf("Open = %v, want ErrUnsafePath", err)
			}
		})
	}

	base := privateTestBase(t)
	alias := filepath.Join(privateTestBase(t), "alias")
	if err := os.Symlink(base, alias); err != nil {
		t.Fatal(err)
	}
	UseUserCacheDirForTest(t, alias)
	cache, err := Open("open", WithUserOnly())
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	if !strings.HasPrefix(cache.Directory(), filepath.Join(base, "dws", "schema")) {
		t.Fatalf("unresolved cache directory %q", cache.Directory())
	}
	target := filepath.Join(base, "outside")
	if err := os.WriteFile(target, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(cache.Directory(), metaFileName)); err != nil {
		t.Fatal(err)
	}
	meta := testArtifact(KindMeta, []byte("meta"))
	if _, err := cache.ReadMeta(testIdentity(t, "open"), meta.Expectation); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("ReadMeta = %v, want ErrUnsafePath", err)
	}
	if err := cache.WriteArtifact(testIdentity(t, "open"), meta); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("WriteArtifact = %v, want ErrUnsafePath", err)
	}
}

func TestCrossPlatformCoverageIdentityUsesPinnedDirectory(t *testing.T) {
	UseUserCacheDirForTest(t, privateTestBase(t))
	cache, err := Open("open", WithUserOnly())
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	store, ok := cache.IdentityStore()
	if !ok {
		t.Fatal("missing descriptor-relative identity store")
	}
	dir := cache.Directory()
	moved := dir + ".moved"
	outside := privateTestBase(t)
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, dir); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(moved, "identity.old.json")
	if err := os.WriteFile(legacy, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteIdentity([]byte("pinned")); err != nil {
		t.Fatal(err)
	}
	if data, err := store.ReadIdentity(); err != nil || string(data) != "pinned" {
		t.Fatalf("identity = %q, %v", data, err)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("legacy identity survived publication: %v", err)
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Fatalf("redirected publication: %v, %v", entries, err)
	}
	sidecar := filepath.Join(moved, IdentityFileName)
	if err := os.Rename(sidecar, filepath.Join(outside, IdentityFileName)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, IdentityFileName), sidecar); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReadIdentity(); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("symlink read = %v", err)
	}
	if err := store.WriteIdentity([]byte("new")); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("symlink write = %v", err)
	}
	cache.Close()
	if _, err := store.ReadIdentity(); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed read = %v", err)
	}
	if err := store.WriteIdentity(nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed write = %v", err)
	}
}

func TestCrossPlatformCoverageCacheBootstrapsMissingUserCacheDirectory(t *testing.T) {
	parent := privateTestBase(t)
	for _, suffix := range []string{".cache", "Library/Caches"} {
		t.Run(suffix, func(t *testing.T) {
			base := filepath.Join(parent, suffix)
			if _, _, err := openCacheDirectory(base, "edition", &Counters{}, realUnixIO{}, true, false); !errors.Is(err, ErrNotFound) {
				t.Fatalf("no-create probe on a missing base = %v, want ErrNotFound", err)
			}
			if _, err := os.Stat(base); !os.IsNotExist(err) {
				t.Fatalf("no-create probe mutated the filesystem: %v", err)
			}
			fd, path, err := openCacheDirectory(base, "edition", &Counters{}, realUnixIO{}, false, false)
			if err != nil {
				t.Fatal(err)
			}
			defer unix.Close(fd)
			if path != filepath.Join(base, "dws/schema/edition/v1") {
				t.Fatalf("unexpected cache path: %s", path)
			}
			info, err := os.Stat(base)
			if err != nil || info.Mode().Perm() != 0o700 {
				t.Fatalf("new user cache directory must be private: info=%v err=%v", info, err)
			}
		})
	}
	unsafe := filepath.Join(parent, "writable")
	if err := os.Mkdir(unsafe, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(unsafe, 0o777); err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(unsafe, "missing")
	if fd, _, err := openCacheDirectory(base, "edition", &Counters{}, realUnixIO{}, false, false); !errors.Is(err, ErrUnsafePath) {
		if fd >= 0 {
			unix.Close(fd)
		}
		t.Fatalf("writable ancestor was accepted: %v", err)
	}
	if _, err := os.Stat(base); !os.IsNotExist(err) {
		t.Fatalf("created cache below an unsafe ancestor: %v", err)
	}
}

func TestCrossPlatformCoverageStickyWorldWritableAncestryIsAccepted(t *testing.T) {
	parent := privateTestBase(t)
	sticky := filepath.Join(parent, "Library", "Caches")
	if err := os.MkdirAll(sticky, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sticky, os.ModeSticky|0o777); err != nil {
		t.Fatal(err)
	}
	var st unix.Stat_t
	if err := unix.Stat(sticky, &st); err != nil {
		t.Fatal(err)
	}
	if st.Mode&unix.S_ISVTX == 0 {
		t.Fatalf("test setup did not set Unix sticky on %s: mode=%#o", sticky, st.Mode)
	}
	base := filepath.Join(sticky, "dws-shared")
	fd, path, err := openCacheDirectory(base, "edition", &Counters{}, realUnixIO{}, false, true)
	if err != nil {
		cur := string(filepath.Separator)
		for _, part := range strings.Split(strings.TrimPrefix(base, string(filepath.Separator)), string(filepath.Separator)) {
			cur = filepath.Join(cur, part)
			info, statErr := os.Stat(cur)
			mode := "missing"
			if statErr == nil {
				mode = info.Mode().String()
			}
			t.Logf("ancestry %s mode=%s err=%v", cur, mode, statErr)
		}
		t.Fatalf("sticky world-writable ancestry rejected: %v", err)
	}
	defer unix.Close(fd)
	if path != filepath.Join(base, "dws/schema/edition/v1") {
		t.Fatalf("unexpected cache path: %s", path)
	}
	info, err := os.Stat(base)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o022 != 0 {
		t.Fatalf("shared cache base must not stay world-writable: %v", info.Mode())
	}
}

type shortPreadIO struct {
	unixIO
	mu           sync.Mutex
	payloadCalls int
}

func (s *shortPreadIO) pread(fd int, p []byte, offset int64) (int, error) {
	if offset >= HeaderSize {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.payloadCalls++
		if s.payloadCalls > 1 {
			return 0, nil
		}
		p = p[:max(1, len(p)/2)]
	}
	return s.unixIO.pread(fd, p, offset)
}

func TestCrossPlatformCoverageReadMetaRejectsShortPread(t *testing.T) {
	ops := &shortPreadIO{unixIO: realUnixIO{}}
	cache, _, identity := openTestCache(t, ops)
	meta := testArtifact(KindMeta, []byte("long enough payload"))
	registry := testArtifact(KindRegistry, []byte("registry"))
	if err := cache.Publish(identity, registry, meta); err != nil {
		t.Fatal(err)
	}
	if _, err := cache.ReadMeta(identity, meta.Expectation); !errors.Is(err, ErrInvalidArtifact) {
		t.Fatalf("ReadMeta error = %v", err)
	}
}

type chmodDuringPreadIO struct {
	unixIO
	once sync.Once
}

func (c *chmodDuringPreadIO) pread(fd int, p []byte, offset int64) (int, error) {
	n, err := c.unixIO.pread(fd, p, offset)
	if offset >= HeaderSize {
		c.once.Do(func() { _ = unix.Fchmod(fd, 0o640) })
	}
	return n, err
}

func TestCrossPlatformCoverageReadMetaRejectsFileChangedDuringRead(t *testing.T) {
	ops := &chmodDuringPreadIO{unixIO: realUnixIO{}}
	cache, _, identity := openTestCache(t, ops)
	meta := testArtifact(KindMeta, []byte("meta"))
	registry := testArtifact(KindRegistry, []byte("registry"))
	if err := cache.Publish(identity, registry, meta); err != nil {
		t.Fatal(err)
	}
	if _, err := cache.ReadMeta(identity, meta.Expectation); !errors.Is(err, ErrInvalidArtifact) {
		t.Fatalf("ReadMeta error = %v", err)
	}
}

type failWriteIO struct{ unixIO }

func (f failWriteIO) write(int, []byte) (int, error) { return 0, io.ErrShortWrite }

func TestCrossPlatformCoverageAtomicFailureKeepsOldArtifactAndCleansTemp(t *testing.T) {
	cache, _, identity := openTestCache(t, nil)
	oldMeta := testArtifact(KindMeta, []byte("old meta"))
	registry := testArtifact(KindRegistry, []byte("registry"))
	if err := cache.Publish(identity, registry, oldMeta); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cache.Directory(), metaFileName)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cache.backend.(*unixCache).ops = failWriteIO{unixIO: realUnixIO{}}
	newMeta := testArtifact(KindMeta, []byte("new meta"))
	if err := cache.WriteArtifact(identity, newMeta); err == nil {
		t.Fatal("WriteArtifact unexpectedly succeeded")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(before, after) {
		t.Fatal("failed replacement changed old artifact")
	}
	entries, err := os.ReadDir(cache.Directory())
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) == ".tmp" {
			t.Fatalf("staging file was not cleaned: %s", entry.Name())
		}
	}
}

type stagedFaultIO struct {
	unixIO
	mu      sync.Mutex
	stage   string
	staging map[int]bool
	renamed bool
}

func (f *stagedFaultIO) openat(dirfd int, path string, flags int, mode uint32) (int, error) {
	fd, err := f.unixIO.openat(dirfd, path, flags, mode)
	if err == nil && filepath.Ext(path) == ".tmp" {
		f.mu.Lock()
		if f.staging == nil {
			f.staging = make(map[int]bool)
		}
		f.staging[fd] = true
		f.mu.Unlock()
	}
	return fd, err
}

func (f *stagedFaultIO) isStaging(fd int) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.staging[fd]
}

func (f *stagedFaultIO) write(fd int, p []byte) (int, error) {
	if f.stage == "write" && f.isStaging(fd) {
		return 0, io.ErrShortWrite
	}
	return f.unixIO.write(fd, p)
}

func (f *stagedFaultIO) fsync(fd int) error {
	if f.stage == "file sync" && f.isStaging(fd) {
		return errors.New("injected file sync failure")
	}
	f.mu.Lock()
	renamed := f.renamed
	f.mu.Unlock()
	if f.stage == "directory sync" && renamed && !f.isStaging(fd) {
		return errors.New("injected directory sync failure")
	}
	return f.unixIO.fsync(fd)
}

func (f *stagedFaultIO) close(fd int) error {
	if f.stage == "close" && f.isStaging(fd) {
		f.mu.Lock()
		delete(f.staging, fd)
		f.mu.Unlock()
		_ = f.unixIO.close(fd)
		return errors.New("injected close failure")
	}
	return f.unixIO.close(fd)
}

func (f *stagedFaultIO) renameat(olddirfd int, oldpath string, newdirfd int, newpath string) error {
	if f.stage == "rename" {
		return errors.New("injected rename failure")
	}
	if err := f.unixIO.renameat(olddirfd, oldpath, newdirfd, newpath); err != nil {
		return err
	}
	f.mu.Lock()
	f.renamed = true
	f.mu.Unlock()
	return nil
}

func TestCrossPlatformCoverageAtomicWriterFaultMatrix(t *testing.T) {
	for _, stage := range []string{"write", "file sync", "close", "rename", "directory sync"} {
		t.Run(stage, func(t *testing.T) {
			cache, counters, identity := openTestCache(t, nil)
			oldMeta := testArtifact(KindMeta, []byte("old"))
			if err := cache.WriteArtifact(identity, oldMeta); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(cache.Directory(), metaFileName)
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			fault := &stagedFaultIO{unixIO: realUnixIO{}, stage: stage}
			cache.backend.(*unixCache).ops = fault
			beforeCounters := counters.Snapshot()
			if err := cache.WriteArtifact(identity, testArtifact(KindMeta, []byte("new"))); err == nil {
				t.Fatal("WriteArtifact unexpectedly succeeded")
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if stage != "directory sync" && !slices.Equal(before, after) {
				t.Fatal("failure before rename replaced the old artifact")
			}
			entries, err := os.ReadDir(cache.Directory())
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range entries {
				if filepath.Ext(entry.Name()) == ".tmp" {
					t.Fatalf("staging file was not cleaned: %s", entry.Name())
				}
			}
			if stage != "directory sync" && counters.Snapshot().RemoveOps == beforeCounters.RemoveOps {
				t.Fatal("failed staging file did not execute bounded cleanup")
			}
		})
	}
}

type wrongOwnerIO struct {
	unixIO
	mu      sync.Mutex
	targets map[int]bool
}

func (w *wrongOwnerIO) openat(dirfd int, path string, flags int, mode uint32) (int, error) {
	fd, err := w.unixIO.openat(dirfd, path, flags, mode)
	if err == nil && path == metaFileName {
		w.mu.Lock()
		if w.targets == nil {
			w.targets = make(map[int]bool)
		}
		w.targets[fd] = true
		w.mu.Unlock()
	}
	return fd, err
}

func (w *wrongOwnerIO) fstat(fd int, stat *unix.Stat_t) error {
	if err := w.unixIO.fstat(fd, stat); err != nil {
		return err
	}
	w.mu.Lock()
	isTarget := w.targets[fd]
	w.mu.Unlock()
	if isTarget {
		stat.Uid++
	}
	return nil
}

func TestCrossPlatformCoverageSecureReadRejectsWrongOwnerThroughIOSeam(t *testing.T) {
	cache, _, identity := openTestCache(t, nil)
	meta := testArtifact(KindMeta, []byte("meta"))
	if err := cache.WriteArtifact(identity, meta); err != nil {
		t.Fatal(err)
	}
	cache.backend.(*unixCache).ops = &wrongOwnerIO{unixIO: realUnixIO{}}
	if _, err := cache.ReadMeta(identity, meta.Expectation); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("ReadMeta error = %v", err)
	}
}

type recordingIO struct {
	unixIO
	mu      sync.Mutex
	renames []string
	failOn  string
}

func (r *recordingIO) renameat(olddirfd int, oldpath string, newdirfd int, newpath string) error {
	r.mu.Lock()
	r.renames = append(r.renames, newpath)
	r.mu.Unlock()
	if newpath == r.failOn {
		return errors.New("injected rename failure")
	}
	return r.unixIO.renameat(olddirfd, oldpath, newdirfd, newpath)
}

func TestCrossPlatformCoverageRuntimeDoesNotCreateMissingSystemCacheBase(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "system-dws-must-not-appear")
	userBase := privateTestBase(t)
	testseam.Swap(t, &linuxSystemSchemaCacheBase, missing)
	testseam.Swap(t, &currentGOOS, "linux")
	testseam.Swap(t, &userCacheDir, func() (string, error) { return userBase, nil })
	t.Setenv("DWS_SCHEMA_CACHE_DIR", "")
	cache, err := Open("official")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cache.Close() })
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("runtime created system cache base %s: %v", missing, err)
	}
	if !strings.HasPrefix(cache.Directory(), userBase) {
		t.Fatalf("expected user cache under %s, got %s", userBase, cache.Directory())
	}
}

func TestCrossPlatformCoveragePublishMetaLastReadersRejectPartialGeneration(t *testing.T) {
	cache, _, oldID := openTestCache(t, nil)
	oldReg := testArtifact(KindRegistry, []byte("old-registry-bytes"))
	oldMeta := testArtifact(KindMeta, []byte("old-meta-bytes"))
	oldPay := testArtifact(KindPayloads, []byte("old-payload-bytes"))
	if err := cache.Publish(oldID, oldReg, oldMeta, oldPay); err != nil {
		t.Fatal(err)
	}
	newID := oldID
	newID.BuildID = sha256.Sum256([]byte("next-generation"))
	newReg := testArtifact(KindRegistry, []byte("new-registry-bytes"))
	newMeta := testArtifact(KindMeta, []byte("new-meta-bytes"))
	newPay := testArtifact(KindPayloads, []byte("new-payload-bytes"))
	recorder := &recordingIO{unixIO: realUnixIO{}, failOn: metaFileName}
	cache.backend.(*unixCache).ops = recorder
	if err := cache.Publish(newID, newReg, newMeta, newPay); err == nil {
		t.Fatal("meta-last failure succeeded")
	}
	if !slices.Contains(recorder.renames, registryFileName) {
		t.Fatalf("registry was not committed before Meta: %v", recorder.renames)
	}
	if !slices.Contains(recorder.renames, metaFileName) {
		t.Fatalf("Meta rename was not attempted: %v", recorder.renames)
	}
	if _, err := cache.ReadMeta(newID, newMeta.Expectation); err == nil {
		t.Fatal("new identity observed uncommitted Meta")
	}
	if payload, err := cache.ReadMeta(oldID, oldMeta.Expectation); err != nil || string(payload) != string(oldMeta.Payload) {
		t.Fatalf("old meta after partial publish = %q %v", payload, err)
	}
	if _, err := cache.OpenRegistry(oldID, oldReg.Expectation); err == nil {
		t.Fatal("old identity read mixed new registry as a consistent generation")
	}
}

func TestCrossPlatformCoveragePublishRegistryFirstMetaLastAndStopsOnFailure(t *testing.T) {
	for _, failRegistry := range []bool{false, true} {
		t.Run(fmt.Sprintf("fail=%v", failRegistry), func(t *testing.T) {
			recorder := &recordingIO{unixIO: realUnixIO{}}
			if failRegistry {
				recorder.failOn = registryFileName
			}
			cache, _, identity := openTestCache(t, recorder)
			err := cache.Publish(identity, testArtifact(KindRegistry, []byte("registry")), testArtifact(KindMeta, []byte("meta")))
			if failRegistry {
				if err == nil {
					t.Fatal("Publish unexpectedly succeeded")
				}
				if !slices.Equal(recorder.renames, []string{registryFileName}) {
					t.Fatalf("renames = %v", recorder.renames)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(recorder.renames, []string{registryFileName, metaFileName}) {
				t.Fatalf("renames = %v", recorder.renames)
			}
		})
	}
}

func TestCrossPlatformCoverageRegistryRangeBoundsAndDigest(t *testing.T) {
	cache, _, identity := openTestCache(t, nil)
	registry := testArtifact(KindRegistry, []byte("registry"))
	meta := testArtifact(KindMeta, []byte("meta"))
	if err := cache.Publish(identity, registry, meta); err != nil {
		t.Fatal(err)
	}
	opened, err := cache.OpenRegistry(identity, registry.Expectation)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	badDigest := sha256.Sum256([]byte("wrong"))
	tests := []RangeDescriptor{
		{Offset: 0, Length: 0, SHA256: badDigest},
		{Offset: 0, Length: MaxProductRangeSize + 1, SHA256: badDigest},
		{Offset: uint64(len(registry.Payload)), Length: 1, SHA256: badDigest},
		{Offset: 0, Length: 1, SHA256: badDigest},
	}
	for _, descriptor := range tests {
		if _, err := opened.ReadRange(descriptor); err == nil {
			t.Fatalf("ReadRange(%+v) unexpectedly succeeded", descriptor)
		}
	}
}

func TestCrossPlatformCoverageRegistryRejectsChangedOpenFile(t *testing.T) {
	cache, _, identity := openTestCache(t, nil)
	registry := testArtifact(KindRegistry, []byte("registry"))
	if err := cache.WriteArtifact(identity, registry); err != nil {
		t.Fatal(err)
	}
	opened, err := cache.OpenRegistry(identity, registry.Expectation)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	backend := opened.backend.(*unixRegistry)
	if err := unix.Fchmod(backend.fd, 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := opened.ReadRange(RangeDescriptor{
		Length: uint64(len(registry.Payload)), SHA256: sha256.Sum256(registry.Payload),
	}); !errors.Is(err, ErrInvalidArtifact) {
		t.Fatalf("ReadRange error = %v", err)
	}
}

func TestCrossPlatformCoverageConcurrentAtomicReplacementNeverExposesPartialArtifact(t *testing.T) {
	cache, _, identity := openTestCache(t, nil)
	oldMeta := testArtifact(KindMeta, []byte("old payload"))
	newMeta := testArtifact(KindMeta, []byte("new payload"))
	if err := cache.WriteArtifact(identity, oldMeta); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errCh := make(chan error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			artifact := oldMeta
			if i%2 != 0 {
				artifact = newMeta
			}
			if err := cache.WriteArtifact(identity, artifact); err != nil {
				errCh <- err
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			if payload, err := cache.ReadMeta(identity, oldMeta.Expectation); err == nil {
				if !slices.Equal(payload, oldMeta.Payload) {
					errCh <- errors.New("old expectation returned other bytes")
					return
				}
			} else if !errors.Is(err, ErrIdentityMismatch) && !errors.Is(err, ErrInvalidArtifact) && !errors.Is(err, ErrUnsafePath) {
				errCh <- fmt.Errorf("old read failed unexpectedly: %w", err)
				return
			}
			if payload, err := cache.ReadMeta(identity, newMeta.Expectation); err == nil {
				if !slices.Equal(payload, newMeta.Payload) {
					errCh <- errors.New("new expectation returned other bytes")
					return
				}
			} else if !errors.Is(err, ErrIdentityMismatch) && !errors.Is(err, ErrInvalidArtifact) && !errors.Is(err, ErrUnsafePath) {
				errCh <- fmt.Errorf("new read failed unexpectedly: %w", err)
				return
			}
		}
	}()
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
}

func TestCrossPlatformCoverageLockTimeoutIsDistinctAndLockRemainsUsable(t *testing.T) {
	cache, _, _ := openTestCache(t, nil)
	first, err := cache.AcquireLock(context.Background(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cache.AcquireLock(context.Background(), 20*time.Millisecond); !errors.Is(err, ErrLockTimeout) {
		t.Fatalf("second AcquireLock error = %v", err)
	}
	if err := first.Release(); err != nil {
		t.Fatal(err)
	}
	third, err := cache.AcquireLock(context.Background(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := third.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestCrossPlatformCoverageCrossProcessFlockTimeout(t *testing.T) {
	cache, _, _ := openTestCache(t, nil)
	path := filepath.Join(cache.Directory(), lockFileName)
	fd, err := unix.Open(path, unix.O_CREAT|unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	defer unix.Flock(fd, unix.LOCK_UN)
	if _, err := cache.AcquireLock(context.Background(), 20*time.Millisecond); !errors.Is(err, ErrLockTimeout) {
		t.Fatalf("AcquireLock error = %v", err)
	}
}

func TestValidateCacheFileSharedOwnership(t *testing.T) {
	uid := uint32(unix.Geteuid())
	reg := uint32(unix.S_IFREG)
	cases := []struct {
		name   string
		state  fileState
		shared bool
		wantOK bool
	}{
		{"shared root-owned 0644", fileState{mode: reg | 0o644, uid: 0, nlink: 1}, true, true},
		{"shared current-user 0644", fileState{mode: reg | 0o644, uid: uid, nlink: 1}, true, true},
		{"shared world-writable rejected", fileState{mode: reg | 0o666, uid: 0, nlink: 1}, true, false},
		{"shared other-user rejected", fileState{mode: reg | 0o644, uid: uid + 1, nlink: 1}, true, false},
		{"shared multi-link rejected", fileState{mode: reg | 0o644, uid: 0, nlink: 2}, true, false},
		{"shared non-regular rejected", fileState{mode: unix.S_IFDIR | 0o644, uid: 0, nlink: 1}, true, false},
		{"strict root-owned rejected", fileState{mode: reg | 0o644, uid: 0, nlink: 1}, false, false},
		{"strict current-user 0600", fileState{mode: reg | 0o600, uid: uid, nlink: 1}, false, true},
		{"strict current-user 0644 rejected", fileState{mode: reg | 0o644, uid: uid, nlink: 1}, false, false},
	}
	for _, tc := range cases {
		err := validateCacheFile(tc.state, tc.shared)
		if (err == nil) != tc.wantOK {
			t.Errorf("%s: validateCacheFile err=%v, wantOK=%v", tc.name, err, tc.wantOK)
		}
	}
}
