//go:build linux && amd64

package linuxfs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/shabayekdes/geargeeks/internal/storage/analyzer"
	"github.com/shabayekdes/geargeeks/internal/storage/fsmeta"
	"github.com/shabayekdes/geargeeks/internal/storage/scan"
	"github.com/shabayekdes/geargeeks/internal/storage/scanmodel"
)

func TestNormalTraversalMetadataOnlyHardlinksSparseAndSpecials(t *testing.T) {
	root := t.TempDir()

	writeTestFile(t, filepath.Join(root, "alpha.txt"), "hello world", 0o644)
	writeTestFile(t, filepath.Join(root, "sub", "beta.bin"), strings.Repeat("B", 4096), 0o644)
	if err := os.MkdirAll(filepath.Join(root, "empty_dir"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.Link(filepath.Join(root, "alpha.txt"), filepath.Join(root, "sub", "alpha_link.txt")); err != nil {
		t.Fatal(err)
	}

	sparsePath := filepath.Join(root, "sparse.dat")
	sf, err := os.OpenFile(sparsePath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if err := sf.Truncate(1024 * 1024); err != nil {
		_ = sf.Close()
		t.Fatal(err)
	}
	if err := sf.Close(); err != nil {
		t.Fatal(err)
	}

	noReadPath := filepath.Join(root, "write_only.txt")
	writeNoReadTestFile(t, noReadPath, "secret-never-read")
	zeroPermPath := filepath.Join(root, "zero_perm.txt")
	writeTestFile(t, zeroPermPath, "zero-perm-never-read", 0o000)
	defer func() {
		_ = os.Chmod(noReadPath, 0o644)
		_ = os.Chmod(zeroPermPath, 0o644)
	}()

	fifoPath := filepath.Join(root, "pipe.fifo")
	if err := syscall.Mkfifo(fifoPath, 0o644); err != nil {
		t.Fatal(err)
	}

	outside := t.TempDir()
	writeTestFile(t, filepath.Join(outside, "outside_secret.txt"), "must-not-appear", 0o644)
	if err := os.Symlink(filepath.Join(root, "alpha.txt"), filepath.Join(root, "link_file")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "sub"), filepath.Join(root, "link_dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link_outside")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "does_not_exist"), filepath.Join(root, "link_dangling")); err != nil {
		t.Fatal(err)
	}

	var (
		openMu    sync.Mutex
		openPaths []string
	)
	ops := &hookOps{
		base: rawOps{},
		openat2Fn: func(dirfd int, p string, how openHow) (int, error) {
			if how.Flags&dirOpenFlags != dirOpenFlags {
				t.Errorf("openat2(%q) missing required dir flags: got %#x want %#x", p, how.Flags, dirOpenFlags)
			}
			if how.Flags&(syscall.O_WRONLY|syscall.O_RDWR|syscall.O_CREAT|syscall.O_TRUNC) != 0 {
				t.Errorf("openat2(%q) used mutating flags %#x", p, how.Flags)
			}
			if how.Mode != 0 {
				t.Errorf("openat2(%q) mode = %#x, want 0", p, how.Mode)
			}
			if dirfd == atFDCWD {
				if how.Resolve != rootResolveFlags {
					t.Errorf("openat2 root(%q) resolve = %#x, want %#x", p, how.Resolve, rootResolveFlags)
				}
			} else {
				if how.Resolve != childResolveFlags {
					t.Errorf("openat2 child(%q) resolve = %#x, want %#x", p, how.Resolve, childResolveFlags)
				}
			}
			openMu.Lock()
			openPaths = append(openPaths, p)
			openMu.Unlock()
			return rawOps{}.openat2(dirfd, p, how)
		},
	}

	res := runProductionScan(t, &Source{ops: ops}, root, 2)
	if res.err != nil {
		t.Fatalf("scan.Run error: %v", res.err)
	}
	if res.snapshot.Status != scanmodel.StatusComplete {
		t.Fatalf("status = %q, want complete", res.snapshot.Status)
	}
	if res.maxBatch > 2 {
		t.Fatalf("maxBatch = %d, want <= 2", res.maxBatch)
	}

	byRel := entryByRelativePath(t, root, res.entries)
	wantKinds := map[string]fsmeta.EntryKind{
		".":                  fsmeta.EntryKindDirectory,
		"sub":                fsmeta.EntryKindDirectory,
		"empty_dir":          fsmeta.EntryKindDirectory,
		"alpha.txt":          fsmeta.EntryKindRegular,
		"sub/alpha_link.txt": fsmeta.EntryKindRegular,
		"sub/beta.bin":       fsmeta.EntryKindRegular,
		"sparse.dat":         fsmeta.EntryKindRegular,
		"write_only.txt":     fsmeta.EntryKindRegular,
		"zero_perm.txt":      fsmeta.EntryKindRegular,
		"pipe.fifo":          fsmeta.EntryKindOther,
		"link_file":          fsmeta.EntryKindSymlink,
		"link_dir":           fsmeta.EntryKindSymlink,
		"link_outside":       fsmeta.EntryKindSymlink,
		"link_dangling":      fsmeta.EntryKindSymlink,
	}
	if len(byRel) != len(wantKinds) {
		t.Fatalf("entry count = %d, want %d; got keys: %v", len(byRel), len(wantKinds), byRel)
	}
	for rel, wantKind := range wantKinds {
		got, ok := byRel[rel]
		if !ok {
			t.Errorf("missing expected entry %q", rel)
			continue
		}
		if got.Kind != wantKind {
			t.Errorf("entry %q kind = %q, want %q", rel, got.Kind, wantKind)
		}
		if !got.Mount.Available() || got.Mount.Kind == fsmeta.MountIDDevice {
			t.Errorf("entry %q mount = %+v, want trustworthy statx mount", rel, got.Mount)
		}
	}

	for _, p := range openPaths {
		for _, forbidden := range []string{"alpha.txt", "beta.bin", "sparse.dat", "write_only.txt", "zero_perm.txt", "pipe.fifo", "link_file", "link_dir", "link_outside", "link_dangling"} {
			if strings.Contains(p, forbidden) {
				t.Errorf("openat2 must not be called on non-directory %q", p)
			}
		}
	}

	if got := byRel["write_only.txt"].Size; got != int64(len("secret-never-read")) {
		t.Errorf("write_only.txt size = %d, want %d", got, len("secret-never-read"))
	}
	if got := byRel["zero_perm.txt"].Size; got != int64(len("zero-perm-never-read")) {
		t.Errorf("zero_perm.txt size = %d, want %d", got, len("zero-perm-never-read"))
	}
	sparse := byRel["sparse.dat"]
	if sparse.Size != 1024*1024 || sparse.AllocatedSize >= sparse.Size {
		t.Errorf("sparse size=%d allocated=%d", sparse.Size, sparse.AllocatedSize)
	}

	if res.snapshot.Aggregate.Directories != 3 || res.snapshot.Aggregate.Files != 6 {
		t.Errorf("snapshot aggregate = %+v, want dirs=3 files=6", res.snapshot.Aggregate)
	}
	if res.snapshot.Aggregate.Sizes.LogicalBytes-res.snapshot.Aggregate.Sizes.DeduplicatedLogicalBytes != uint64(len("hello world")) {
		t.Errorf("hardlink logical savings mismatch in snapshot aggregate: %+v", res.snapshot.Aggregate.Sizes)
	}
	assertNoFDsUnder(t, root)
}

func TestRootPathReplacementAfterRootAnchorCreation(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "target_root")
	writeTestFile(t, filepath.Join(root, "original.txt"), "original-data", 0o644)
	writeTestFile(t, filepath.Join(root, "nested", "inner.txt"), "inner-data", 0o644)

	attacker := filepath.Join(base, "attacker")
	writeTestFile(t, filepath.Join(attacker, "evil.txt"), "evil-data", 0o644)

	src := NewSource()
	ctx := context.Background()

	anchor, err := src.OpenRoot(ctx, fsmeta.RootRequest{Path: root})
	if err != nil {
		t.Fatal(err)
	}
	defer anchor.Close()

	moved := filepath.Join(base, "moved_original")
	if err := os.Rename(root, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(attacker, root); err != nil {
		t.Fatal(err)
	}

	if badAnchor, err := src.OpenRoot(ctx, fsmeta.RootRequest{Path: root}); !errors.Is(err, ErrSymlinkRejected) || badAnchor != nil {
		if badAnchor != nil {
			_ = badAnchor.Close()
		}
		t.Fatalf("OpenRoot on replaced symlink = (%v, %v), want (nil, ErrSymlinkRejected)", badAnchor, err)
	}

	readAllFromAnchor := func(t *testing.T) map[string]fsmeta.Entry {
		t.Helper()
		worker, err := src.OpenWorkerRoot(ctx, anchor)
		if err != nil {
			t.Fatalf("OpenWorkerRoot: %v", err)
		}
		defer worker.Close()

		var entries []fsmeta.Entry
		queue := []fsmeta.DirTask{{
			Node:             nil,
			ExpectedIdentity: anchor.FileIdentity(),
			ExpectedMount:    anchor.MountIdentity(),
		}}
		for len(queue) > 0 {
			task := queue[len(queue)-1]
			queue = queue[:len(queue)-1]
			_, err := src.ReadDir(ctx, worker, task, 8, fsmeta.DirSink{
				OnEntries: func(b []fsmeta.Entry) error {
					entries = append(entries, b...)
					return nil
				},
				OnSubdir: func(sub fsmeta.DirTask) error {
					queue = append(queue, sub)
					return nil
				},
			})
			if err != nil {
				t.Fatalf("ReadDir(%q): %v", task.Node.RelPath(), err)
			}
		}
		return entryByRelativePath(t, root, entries)
	}

	byRel := readAllFromAnchor(t)
	if _, ok := byRel["original.txt"]; !ok {
		t.Fatalf("expected original.txt from anchored root, got %v", byRel)
	}
	if _, ok := byRel["nested/inner.txt"]; !ok {
		t.Fatalf("expected nested/inner.txt from anchored root, got %v", byRel)
	}
	if _, leaked := byRel["evil.txt"]; leaked {
		t.Fatalf("attacker file leaked into anchored ReadDir")
	}

	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(root, "brand_new_dir_file.txt"), "new", 0o644)

	byRel2 := readAllFromAnchor(t)
	if _, ok := byRel2["original.txt"]; !ok {
		t.Fatalf("expected original.txt after new-dir replacement, got %v", byRel2)
	}
	if _, leaked := byRel2["brand_new_dir_file.txt"]; leaked {
		t.Fatalf("replacement directory leaked into anchored ReadDir")
	}

	if err := anchor.Close(); err != nil {
		t.Fatal(err)
	}
	assertNoFDsUnder(t, base)
}

func TestChildDirectoryTOCTOUReplacementFailsClosed(t *testing.T) {
	cases := []struct {
		name     string
		swap     func(t *testing.T, victim, outside string)
		wantErrs []error
	}{
		{
			name: "replaced with symlink",
			swap: func(t *testing.T, victim, outside string) {
				if err := os.RemoveAll(victim); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, victim); err != nil {
					t.Fatal(err)
				}
			},
			wantErrs: []error{ErrSafetyViolation, ErrSymlinkRejected, ErrChildIdentityChanged},
		},
		{
			name: "replaced with different directory inode",
			swap: func(t *testing.T, victim, outside string) {
				if err := os.Rename(victim, victim+".gone"); err != nil {
					t.Fatal(err)
				}
				writeTestFile(t, filepath.Join(victim, "planted.txt"), "planted", 0o644)
			},
			wantErrs: []error{ErrSafetyViolation, ErrChildIdentityChanged},
		},
		{
			name: "replaced with regular file",
			swap: func(t *testing.T, victim, outside string) {
				if err := os.RemoveAll(victim); err != nil {
					t.Fatal(err)
				}
				writeTestFile(t, victim, "not-a-dir", 0o644)
			},
			wantErrs: []error{ErrSafetyViolation, ErrChildIdentityChanged},
		},
	}

	for _, tc := range cases {
		t.Run("scan.Run/"+tc.name, func(t *testing.T) {
			root := t.TempDir()
			outside := t.TempDir()
			writeTestFile(t, filepath.Join(outside, "outside_secret.txt"), "secret", 0o644)
			victim := filepath.Join(root, "victim")
			writeTestFile(t, filepath.Join(victim, "legit.txt"), "legit", 0o644)

			var swapped atomic.Bool
			ops := &hookOps{
				base: rawOps{},
				openat2Fn: func(dirfd int, p string, how openHow) (int, error) {
					if p == "victim" && swapped.CompareAndSwap(false, true) {
						tc.swap(t, victim, outside)
					}
					return rawOps{}.openat2(dirfd, p, how)
				},
			}

			res := runProductionScan(t, &Source{ops: ops}, root, 8)
			assertErrorIs(t, res.err, tc.wantErrs...)
			if res.snapshot.Status != scanmodel.StatusFailed {
				t.Fatalf("status = %q, want failed", res.snapshot.Status)
			}
			for _, e := range res.entries {
				if strings.Contains(e.Path, "outside_secret") || strings.Contains(e.Path, "planted.txt") {
					t.Fatalf("unverified replacement target leaked: %q", e.Path)
				}
			}
			assertNoFDsUnder(t, root)
			assertNoFDsUnder(t, outside)
		})
	}
}

func TestDeepTreeExceedingPathMaxAndIntermediateReplacements(t *testing.T) {
	// Build a real directory tree deeper than PATH_MAX (4096 bytes) using
	// descriptor-relative mkdirat/openat so creation itself doesn't hit PATH_MAX.
	const (
		depth   = 180
		segName = "deep_segment_0123456789abcd" // 27 chars -> 180 * 28 = 5040 bytes > 4096!
	)

	buildDeepTreeWithDepth := func(t *testing.T, d int, seg string) (string, string) {
		t.Helper()
		root := t.TempDir()
		curFD, err := syscall.Open(root, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		var relParts []string
		for i := 0; i < d; i++ {
			name := fmt.Sprintf("%s_%03d", seg, i)
			relParts = append(relParts, name)
			if err := syscall.Mkdirat(curFD, name, 0o755); err != nil {
				_ = syscall.Close(curFD)
				t.Fatalf("Mkdirat depth %d: %v", i, err)
			}
			nextFD, err := syscall.Openat(curFD, name, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
			_ = syscall.Close(curFD)
			if err != nil {
				t.Fatalf("Openat depth %d: %v", i, err)
			}
			curFD = nextFD
		}
		leafFD, err := syscall.Openat(curFD, "deep_leaf.txt", syscall.O_CREAT|syscall.O_WRONLY|syscall.O_CLOEXEC, 0o644)
		if err != nil {
			_ = syscall.Close(curFD)
			t.Fatalf("create deep_leaf.txt: %v", err)
		}
		if _, err := syscall.Write(leafFD, []byte("deep-ok")); err != nil {
			_ = syscall.Close(leafFD)
			_ = syscall.Close(curFD)
			t.Fatal(err)
		}
		_ = syscall.Close(leafFD)
		_ = syscall.Close(curFD)

		fullRel := strings.Join(relParts, "/")
		t.Cleanup(func() {
			removeDeepTree(root)
		})
		return root, fullRel
	}

	t.Run("traverses tree exceeding PATH_MAX accurately with bounded FDs and zero retained leak", func(t *testing.T) {
		root, fullRel := buildDeepTreeWithDepth(t, depth, segName)
		if len(fullRel) <= 4096 {
			t.Fatalf("test setup error: relPath len = %d, want > 4096 (PATH_MAX)", len(fullRel))
		}
		res := runProductionScanOpts(t, context.Background(), NewSource(), root, 8, 2, 16)
		if res.err != nil {
			t.Fatalf("deep scan failed: %v", res.err)
		}
		if res.snapshot.Status != scanmodel.StatusComplete {
			t.Fatalf("status = %q, want complete", res.snapshot.Status)
		}
		if res.snapshot.Aggregate.Directories != depth+1 {
			t.Fatalf("directories = %d, want %d", res.snapshot.Aggregate.Directories, depth+1)
		}
		if res.snapshot.Aggregate.Files != 1 {
			t.Fatalf("files = %d, want 1", res.snapshot.Aggregate.Files)
		}
		if res.snapshot.Aggregate.Sizes.LogicalBytes != uint64(len("deep-ok")) {
			t.Fatalf("logical bytes = %d, want %d", res.snapshot.Aggregate.Sizes.LogicalBytes, len("deep-ok"))
		}
		if res.finalRetainedMetadataBytes != 0 || res.finalLiveAncestryNodes != 0 {
			t.Fatalf("retained metadata leaked: bytes=%d nodes=%d", res.finalRetainedMetadataBytes, res.finalLiveAncestryNodes)
		}
		assertNoFDsUnder(t, root)
	})

	t.Run("tree exceeding fixed internal depth limit terminates safely with ErrResourceLimit", func(t *testing.T) {
		// Exceeds production maxDirectoryDepth (512).
		root, _ := buildDeepTreeWithDepth(t, 520, "d")
		res := runProductionScanOpts(t, context.Background(), NewSource(), root, 8, 2, 16)
		assertErrorIs(t, res.err, scan.ErrResourceLimit)
		if res.snapshot.Status != scanmodel.StatusFailed {
			t.Fatalf("status = %q, want failed", res.snapshot.Status)
		}
		if res.finalRetainedMetadataBytes != 0 || res.finalLiveAncestryNodes != 0 {
			t.Fatalf("retained metadata leaked on depth limit: bytes=%d nodes=%d", res.finalRetainedMetadataBytes, res.finalLiveAncestryNodes)
		}
		assertNoFDsUnder(t, root)
	})

	t.Run("sibling tasks from ReadDir share immutable parent DirNode pointer", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, filepath.Join(root, "parent", "sib1", "a.txt"), "a", 0o644)
		writeTestFile(t, filepath.Join(root, "parent", "sib2", "b.txt"), "b", 0o644)

		src := NewSource()
		ctx := context.Background()
		anchor, err := src.OpenRoot(ctx, fsmeta.RootRequest{Path: root})
		if err != nil {
			t.Fatal(err)
		}
		defer anchor.Close()
		worker, err := src.OpenWorkerRoot(ctx, anchor)
		if err != nil {
			t.Fatal(err)
		}
		defer worker.Close()

		var parentTask fsmeta.DirTask
		_, err = src.ReadDir(ctx, worker, fsmeta.DirTask{Node: nil, ExpectedIdentity: anchor.FileIdentity(), ExpectedMount: anchor.MountIdentity()}, 8, fsmeta.DirSink{
			OnSubdir: func(sub fsmeta.DirTask) error {
				parentTask = sub
				return nil
			},
		})
		if err != nil || parentTask.Node == nil {
			t.Fatalf("discover parent: %v", err)
		}
		var sibs []fsmeta.DirTask
		_, err = src.ReadDir(ctx, worker, parentTask, 8, fsmeta.DirSink{
			OnSubdir: func(sub fsmeta.DirTask) error {
				sibs = append(sibs, sub)
				return nil
			},
		})
		if err != nil || len(sibs) != 2 {
			t.Fatalf("discover siblings: len=%d err=%v", len(sibs), err)
		}
		if sibs[0].Node.Parent != parentTask.Node || sibs[1].Node.Parent != parentTask.Node {
			t.Fatal("sibling DirTasks must share exact parent *DirNode pointer without copying ancestry")
		}
	})

	t.Run("intermediate component symlink replacement fails closed", func(t *testing.T) {
		root := t.TempDir()
		outside := t.TempDir()
		writeTestFile(t, filepath.Join(outside, "leaf", "secret.txt"), "secret", 0o644)
		writeTestFile(t, filepath.Join(root, "l1", "l2", "leaf", "legit.txt"), "legit", 0o644)

		src := NewSource()
		ctx := context.Background()
		anchor, err := src.OpenRoot(ctx, fsmeta.RootRequest{Path: root})
		if err != nil {
			t.Fatal(err)
		}
		defer anchor.Close()
		worker, err := src.OpenWorkerRoot(ctx, anchor)
		if err != nil {
			t.Fatal(err)
		}
		defer worker.Close()

		cur := fsmeta.DirTask{Node: nil, ExpectedIdentity: anchor.FileIdentity(), ExpectedMount: anchor.MountIdentity()}
		for _, wantName := range []string{"l1", "l2", "leaf"} {
			var next fsmeta.DirTask
			_, err := src.ReadDir(ctx, worker, cur, 8, fsmeta.DirSink{
				OnSubdir: func(sub fsmeta.DirTask) error {
					if sub.Node != nil && sub.Node.Name == wantName {
						next = sub
					}
					return nil
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			cur = next
		}

		if err := os.RemoveAll(filepath.Join(root, "l1", "l2")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(root, "l1", "l2")); err != nil {
			t.Fatal(err)
		}

		_, err = src.ReadDir(ctx, worker, cur, 8, fsmeta.DirSink{
			OnEntries: func([]fsmeta.Entry) error {
				t.Fatal("must not emit entries through symlinked intermediate directory")
				return nil
			},
		})
		assertErrorIs(t, err, ErrSafetyViolation, ErrSymlinkRejected, ErrChildIdentityChanged)
		_ = worker.Close()
		_ = anchor.Close()
		assertNoFDsUnder(t, root)
	})

	t.Run("intermediate component inode swap to different directory fails closed", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, filepath.Join(root, "l1", "l2", "leaf", "legit.txt"), "legit", 0o644)

		src := NewSource()
		ctx := context.Background()
		anchor, err := src.OpenRoot(ctx, fsmeta.RootRequest{Path: root})
		if err != nil {
			t.Fatal(err)
		}
		defer anchor.Close()
		worker, err := src.OpenWorkerRoot(ctx, anchor)
		if err != nil {
			t.Fatal(err)
		}
		defer worker.Close()

		cur := fsmeta.DirTask{Node: nil, ExpectedIdentity: anchor.FileIdentity(), ExpectedMount: anchor.MountIdentity()}
		for _, wantName := range []string{"l1", "l2", "leaf"} {
			var next fsmeta.DirTask
			_, err := src.ReadDir(ctx, worker, cur, 8, fsmeta.DirSink{
				OnSubdir: func(sub fsmeta.DirTask) error {
					if sub.Node != nil && sub.Node.Name == wantName {
						next = sub
					}
					return nil
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			cur = next
		}

		l2Path := filepath.Join(root, "l1", "l2")
		if err := os.Rename(l2Path, l2Path+".orig"); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, filepath.Join(l2Path, "leaf", "forged.txt"), "forged", 0o644)

		_, err = src.ReadDir(ctx, worker, cur, 8, fsmeta.DirSink{
			OnEntries: func([]fsmeta.Entry) error {
				t.Fatal("must not emit entries through inode-swapped intermediate directory")
				return nil
			},
		})
		assertErrorIs(t, err, ErrSafetyViolation, ErrChildIdentityChanged)
		_ = worker.Close()
		_ = anchor.Close()
		assertNoFDsUnder(t, root)
	})
}

// removeDeepTree cleans up a deep >PATH_MAX test tree using descriptor-relative
// unlinkat so t.TempDir cleanup never fails with ENAMETOOLONG.
func removeDeepTree(root string) {
	fd, err := syscall.Open(root, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return
	}
	defer syscall.Close(fd)
	removeDirFDContents(fd)
}

func removeDirFDContents(dirFD int) {
	const atRemovedir = 0x200
	buf := make([]byte, 32*1024)
	for {
		n, err := syscall.Getdents(dirFD, buf)
		if err != nil || n <= 0 {
			return
		}
		names, err := parseDirentNames(buf[:n])
		if err != nil {
			return
		}
		for _, name := range names {
			childFD, err := syscall.Openat(dirFD, name, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
			if err == nil {
				removeDirFDContents(childFD)
				_ = syscall.Close(childFD)
				if p, err := syscall.BytePtrFromString(name); err == nil {
					_, _, _ = syscall.Syscall(syscall.SYS_UNLINKAT, uintptr(dirFD), uintptr(unsafe.Pointer(p)), atRemovedir)
				}
			} else {
				_ = syscall.Unlinkat(dirFD, name)
			}
		}
	}
}

func TestUnusualValidFilenames(t *testing.T) {
	root := t.TempDir()
	maxName := strings.Repeat("m", 255)
	nonUTF8Dir := string([]byte{'d', 'i', 'r', '_', 0xff, 0xfe})
	nonUTF8File := string([]byte{'f', 'i', 'l', 'e', '_', 0x80, 0xfe, '.', 'b'})

	targets := []string{
		filepath.Join(root, "dir with spaces", "file with spaces.txt"),
		filepath.Join(root, "dir\nnewline", "file\nnewline.txt"),
		filepath.Join(root, nonUTF8Dir, nonUTF8File),
		filepath.Join(root, maxName),
	}
	for _, p := range targets {
		writeTestFile(t, p, "unusual", 0o644)
	}

	res := runProductionScan(t, NewSource(), root, 4)
	if res.err != nil {
		t.Fatalf("scan.Run: %v", res.err)
	}
	if res.snapshot.Status != scanmodel.StatusComplete {
		t.Fatalf("status = %q, want complete", res.snapshot.Status)
	}
	if res.snapshot.Aggregate.Files != 4 || res.snapshot.Aggregate.Directories != 4 {
		t.Fatalf("aggregate = %+v, want files=4 dirs=4", res.snapshot.Aggregate)
	}
	byRel := entryByRelativePath(t, root, res.entries)
	for _, wantRel := range []string{
		"dir with spaces/file with spaces.txt",
		"dir\nnewline/file\nnewline.txt",
		nonUTF8Dir + "/" + nonUTF8File,
		maxName,
	} {
		if _, ok := byRel[wantRel]; !ok {
			t.Errorf("missing unusual filename %q", wantRel)
		}
	}
	assertNoFDsUnder(t, root)
}

func TestMultiChunkGetdentsDirectoryProcessedExactlyOnce(t *testing.T) {
	const fileCount = 2000 // ~64 KiB of dirents -> requires >= 2 32 KiB chunks
	root := t.TempDir()
	for i := 0; i < fileCount; i++ {
		p := filepath.Join(root, fmt.Sprintf("entry_%05d_padding_name.dat", i))
		f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		_ = f.Close()
	}

	var nonEmptyChunks atomic.Int64
	ops := &hookOps{
		base: rawOps{},
		getdentsFn: func(fd int, buf []byte) (int, error) {
			n, err := rawOps{}.getdents(fd, buf)
			if err == nil && n > 0 {
				nonEmptyChunks.Add(1)
			}
			return n, err
		},
	}

	res := runProductionScanOpts(t, context.Background(), &Source{ops: ops}, root, 64, 2, 8)
	if res.err != nil {
		t.Fatalf("scan.Run: %v", res.err)
	}
	if res.snapshot.Status != scanmodel.StatusComplete {
		t.Fatalf("status = %q, want complete", res.snapshot.Status)
	}
	if nonEmptyChunks.Load() < 2 {
		t.Fatalf("getdents non-empty chunks = %d, want >= 2 (multi-chunk proof)", nonEmptyChunks.Load())
	}
	if res.maxBatch > 64 {
		t.Fatalf("maxBatch = %d, want <= 64", res.maxBatch)
	}
	if res.snapshot.Aggregate.Files != fileCount {
		t.Fatalf("aggregate files = %d, want %d", res.snapshot.Aggregate.Files, fileCount)
	}
	byRel := entryByRelativePath(t, root, res.entries)
	if len(byRel) != fileCount+1 { // root + 2000 files
		t.Fatalf("unique entries = %d, want %d", len(byRel), fileCount+1)
	}
	assertNoFDsUnder(t, root)
}

func TestHighSubdirectoryFanOutAndQueueSaturationStress(t *testing.T) {
	const (
		parents         = 4
		leavesPerParent = 120 // 480 leaf subdirs across 4 concurrent producers
	)
	root := t.TempDir()
	for p := 0; p < parents; p++ {
		for l := 0; l < leavesPerParent; l++ {
			writeTestFile(t, filepath.Join(root, fmt.Sprintf("p%d", p), fmt.Sprintf("l%03d", l), "f.txt"), "x", 0o644)
		}
	}

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)

	res := runProductionScanOpts(t, context.Background(), NewSource(), root, 16, 4, 16)
	if res.err != nil {
		t.Fatalf("stress scan failed: %v", res.err)
	}
	if res.snapshot.Status != scanmodel.StatusComplete {
		t.Fatalf("status = %q, want complete", res.snapshot.Status)
	}
	if res.peakTaskMetadataBytes > 8*1024*1024 {
		t.Fatalf("PeakTaskMetadataBytes = %d, exceeded 8 MiB budget", res.peakTaskMetadataBytes)
	}
	if res.finalRetainedMetadataBytes != 0 || res.finalLiveAncestryNodes != 0 {
		t.Fatalf("retained metadata leaked: bytes=%d nodes=%d", res.finalRetainedMetadataBytes, res.finalLiveAncestryNodes)
	}
	wantDirs := uint64(1 + parents + parents*leavesPerParent)
	wantFiles := uint64(parents * leavesPerParent)
	if res.snapshot.Aggregate.Directories != wantDirs || res.snapshot.Aggregate.Files != wantFiles {
		t.Fatalf("aggregate = dirs:%d files:%d, want %d/%d", res.snapshot.Aggregate.Directories, res.snapshot.Aggregate.Files, wantDirs, wantFiles)
	}
	// Verify every entry observed exactly once (entryByRelativePath fails on duplicate).
	byRel := entryByRelativePath(t, root, res.entries)
	if uint64(len(byRel)) != wantDirs+wantFiles {
		t.Fatalf("unique entries = %d, want %d", len(byRel), wantDirs+wantFiles)
	}

	runtime.GC()
	runtime.ReadMemStats(&after)
	if after.HeapAlloc > before.HeapAlloc+32*1024*1024 {
		t.Fatalf("heap grew unexpectedly: before=%d after=%d", before.HeapAlloc, after.HeapAlloc)
	}
	assertNoFDsUnder(t, root)
}

func TestPermissionDenialAndRevokedAccess(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root bypasses POSIX chmod 0000 permission checks")
	}

	t.Run("unreadable root fails OpenRoot", func(t *testing.T) {
		base := t.TempDir()
		locked := filepath.Join(base, "locked_root")
		if err := os.Mkdir(locked, 0o000); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(locked, 0o755)

		anchor, err := NewSource().OpenRoot(context.Background(), fsmeta.RootRequest{Path: locked})
		assertErrorIs(t, err, ErrPermissionDenied)
		if anchor != nil {
			_ = anchor.Close()
			t.Fatalf("anchor = %v, want nil", anchor)
		}
		assertNoFDsUnder(t, base)
	})

	t.Run("unreadable child dir reports partial permission error and continues siblings", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, filepath.Join(root, "accessible", "ok.txt"), "ok", 0o644)
		locked := filepath.Join(root, "locked")
		writeTestFile(t, filepath.Join(locked, "hidden.txt"), "hidden", 0o644)
		if err := os.Chmod(locked, 0o000); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(locked, 0o755)

		res := runProductionScan(t, NewSource(), root, 4)
		if res.err != nil {
			t.Fatalf("unexpected fatal error: %v", res.err)
		}
		if res.snapshot.Status != scanmodel.StatusPartial {
			t.Fatalf("status = %q, want partial", res.snapshot.Status)
		}
		if res.snapshot.Errors.Total != 1 || res.snapshot.Errors.Samples[0].Class != scanmodel.ErrClassPermissionDenied {
			t.Fatalf("errors = %+v, want 1 permission_denied", res.snapshot.Errors)
		}
		byRel := entryByRelativePath(t, root, res.entries)
		if _, ok := byRel["accessible/ok.txt"]; !ok {
			t.Fatalf("accessible sibling missing: %v", byRel)
		}
		if _, leaked := byRel["locked/hidden.txt"]; leaked {
			t.Fatalf("hidden file under locked dir must not appear")
		}
		assertNoFDsUnder(t, root)
	})

	t.Run("access revoked between discovery and child open", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, filepath.Join(root, "sibling.txt"), "sib", 0o644)
		revoked := filepath.Join(root, "revoked")
		writeTestFile(t, filepath.Join(revoked, "secret.txt"), "sec", 0o644)
		defer os.Chmod(revoked, 0o755)

		var didRevoke atomic.Bool
		ops := &hookOps{
			base: rawOps{},
			openat2Fn: func(dirfd int, p string, how openHow) (int, error) {
				if p == "revoked" && didRevoke.CompareAndSwap(false, true) {
					if err := os.Chmod(revoked, 0o000); err != nil {
						t.Fatal(err)
					}
				}
				return rawOps{}.openat2(dirfd, p, how)
			},
		}
		res := runProductionScan(t, &Source{ops: ops}, root, 4)
		if res.err != nil {
			t.Fatalf("unexpected fatal error: %v", res.err)
		}
		if res.snapshot.Status != scanmodel.StatusPartial || res.snapshot.Errors.Total != 1 {
			t.Fatalf("snapshot = %+v, want partial with 1 error", res.snapshot)
		}
		byRel := entryByRelativePath(t, root, res.entries)
		if _, ok := byRel["sibling.txt"]; !ok {
			t.Fatalf("sibling.txt missing after revoked child")
		}
		assertNoFDsUnder(t, root)
	})
}

func TestHandleClosureOnNormalCancelErrorAndPanic(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 6; i++ {
		for j := 0; j < 4; j++ {
			writeTestFile(t, filepath.Join(root, fmt.Sprintf("d%d", i), fmt.Sprintf("f%d.txt", j)), "data", 0o644)
		}
	}

	t.Run("normal exit closes all handles", func(t *testing.T) {
		res := runProductionScan(t, NewSource(), root, 4)
		if res.err != nil || res.snapshot.Status != scanmodel.StatusComplete {
			t.Fatalf("res = (%q, %v), want complete/nil", res.snapshot.Status, res.err)
		}
		if res.peakTransientMemoryBytes <= 0 {
			t.Fatalf("peakTransientMemoryBytes = %d, want > 0", res.peakTransientMemoryBytes)
		}
		if res.finalRetainedMetadataBytes != 0 || res.finalLiveAncestryNodes != 0 || res.finalTransientMemoryBytes != 0 {
			t.Fatalf("leaked resources on normal exit: meta=%d nodes=%d transient=%d",
				res.finalRetainedMetadataBytes, res.finalLiveAncestryNodes, res.finalTransientMemoryBytes)
		}
		assertNoFDsUnder(t, root)
	})

	t.Run("cancellation mid-traversal closes all handles", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		coord, err := scan.NewCoordinator(scan.Config{ScanID: "scan-c", TaskCapacity: 16, WorkerSlots: 2, ErrorSampleCapacity: 8})
		if err != nil {
			t.Fatal(err)
		}
		var calls atomic.Int64
		res, err := scan.Run(ctx, scan.RunConfig[*RootAnchor, *WorkerRoot]{
			Coordinator: coord,
			Source:      NewSource(),
			Request:     fsmeta.RootRequest{Path: root},
			BatchSize:   2,
			OnEntries: func([]fsmeta.Entry) error {
				if calls.Add(1) == 2 {
					cancel()
				}
				return nil
			},
		})
		assertErrorIs(t, err, context.Canceled)
		if res.Snapshot.Status != scanmodel.StatusCancelled {
			t.Fatalf("status = %q, want cancelled", res.Snapshot.Status)
		}
		if res.PeakTransientMemoryBytes <= 0 {
			t.Fatalf("PeakTransientMemoryBytes = %d, want > 0", res.PeakTransientMemoryBytes)
		}
		if res.FinalRetainedMetadataBytes != 0 || res.FinalLiveAncestryNodes != 0 || res.FinalTransientMemoryBytes != 0 {
			t.Fatalf("leaked resources on cancel: meta=%d nodes=%d transient=%d",
				res.FinalRetainedMetadataBytes, res.FinalLiveAncestryNodes, res.FinalTransientMemoryBytes)
		}
		assertNoFDsUnder(t, root)
	})

	t.Run("callback error closes all handles", func(t *testing.T) {
		boom := errors.New("emit failed")
		coord, err := scan.NewCoordinator(scan.Config{ScanID: "scan-e", TaskCapacity: 16, WorkerSlots: 2, ErrorSampleCapacity: 8})
		if err != nil {
			t.Fatal(err)
		}
		res, err := scan.Run(context.Background(), scan.RunConfig[*RootAnchor, *WorkerRoot]{
			Coordinator: coord,
			Source:      NewSource(),
			Request:     fsmeta.RootRequest{Path: root},
			BatchSize:   2,
			OnEntries:   func([]fsmeta.Entry) error { return boom },
		})
		assertErrorIs(t, err, boom)
		if res.Snapshot.Status != scanmodel.StatusFailed {
			t.Fatalf("status = %q, want failed", res.Snapshot.Status)
		}
		if res.FinalRetainedMetadataBytes != 0 || res.FinalLiveAncestryNodes != 0 || res.FinalTransientMemoryBytes != 0 {
			t.Fatalf("leaked resources on root callback error: meta=%d nodes=%d transient=%d",
				res.FinalRetainedMetadataBytes, res.FinalLiveAncestryNodes, res.FinalTransientMemoryBytes)
		}
		assertNoFDsUnder(t, root)
	})

	t.Run("worker callback error mid-traversal releases all resources and handles", func(t *testing.T) {
		boom := errors.New("worker emit failed")
		coord, err := scan.NewCoordinator(scan.Config{ScanID: "scan-e-worker", TaskCapacity: 16, WorkerSlots: 2, ErrorSampleCapacity: 8})
		if err != nil {
			t.Fatal(err)
		}
		res, err := scan.Run(context.Background(), scan.RunConfig[*RootAnchor, *WorkerRoot]{
			Coordinator: coord,
			Source:      NewSource(),
			Request:     fsmeta.RootRequest{Path: root},
			BatchSize:   2,
			OnEntries: func(batch []fsmeta.Entry) error {
				if len(batch) > 0 && batch[0].Path != root {
					return boom
				}
				return nil
			},
		})
		assertErrorIs(t, err, boom)
		if res.Snapshot.Status != scanmodel.StatusFailed {
			t.Fatalf("status = %q, want failed", res.Snapshot.Status)
		}
		if res.PeakTransientMemoryBytes <= 0 {
			t.Fatalf("PeakTransientMemoryBytes = %d, want > 0", res.PeakTransientMemoryBytes)
		}
		if res.FinalRetainedMetadataBytes != 0 || res.FinalLiveAncestryNodes != 0 || res.FinalTransientMemoryBytes != 0 {
			t.Fatalf("leaked resources on worker callback error: meta=%d nodes=%d transient=%d",
				res.FinalRetainedMetadataBytes, res.FinalLiveAncestryNodes, res.FinalTransientMemoryBytes)
		}
		assertNoFDsUnder(t, root)
	})
}

func TestChildOpenAndStatxFailClosedOnKernelOrMountErrors(t *testing.T) {
	t.Run("child openat2 ENOSYS fails closed", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, filepath.Join(root, "sub", "a.txt"), "a", 0o644)
		ops := &hookOps{
			base: rawOps{},
			openat2Fn: func(dirfd int, p string, how openHow) (int, error) {
				if p == "sub" {
					return -1, syscall.ENOSYS
				}
				return rawOps{}.openat2(dirfd, p, how)
			},
		}
		res := runProductionScan(t, &Source{ops: ops}, root, 8)
		assertErrorIs(t, res.err, ErrUnsupportedKernel)
		assertNoFDsUnder(t, root)
	})

	t.Run("child statx missing mount id fails closed", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, filepath.Join(root, "a.txt"), "a", 0o644)
		ops := &hookOps{
			base: rawOps{},
			statxFn: func(dirfd int, p string, flags int, mask uint32) (statxRecord, error) {
				rec, err := rawOps{}.statx(dirfd, p, flags, mask)
				if err != nil {
					return rec, err
				}
				if p == "a.txt" {
					rec.Mask &^= statxMntID | statxMntIDUnique
				}
				return rec, nil
			},
		}
		res := runProductionScan(t, &Source{ops: ops}, root, 8)
		assertErrorIs(t, res.err, ErrMountIdentityUnavailable)
		assertNoFDsUnder(t, root)
	})

	t.Run("child post-open statx mount change fails closed", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, filepath.Join(root, "sub", "a.txt"), "a", 0o644)
		var subFD atomic.Int64
		subFD.Store(-1)
		ops := &hookOps{
			base: rawOps{},
			openat2Fn: func(dirfd int, p string, how openHow) (int, error) {
				fd, err := rawOps{}.openat2(dirfd, p, how)
				if err == nil && p == "sub" {
					subFD.Store(int64(fd))
				}
				return fd, err
			},
			statxFn: func(dirfd int, p string, flags int, mask uint32) (statxRecord, error) {
				rec, err := rawOps{}.statx(dirfd, p, flags, mask)
				if err != nil {
					return rec, err
				}
				if p == "" && flags&atEmptyPath != 0 && int64(dirfd) == subFD.Load() {
					rec.MountID++
				}
				return rec, nil
			},
		}
		res := runProductionScan(t, &Source{ops: ops}, root, 8)
		assertErrorIs(t, res.err, ErrSafetyViolation, ErrMountBoundaryCrossed, ErrChildIdentityChanged)
		assertNoFDsUnder(t, root)
	})

	t.Run("child openat2 EXDEV fails closed", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, filepath.Join(root, "sub", "a.txt"), "a", 0o644)
		ops := &hookOps{
			base: rawOps{},
			openat2Fn: func(dirfd int, p string, how openHow) (int, error) {
				if p == "sub" {
					return -1, syscall.EXDEV
				}
				return rawOps{}.openat2(dirfd, p, how)
			},
		}
		res := runProductionScan(t, &Source{ops: ops}, root, 8)
		assertErrorIs(t, res.err, ErrSafetyViolation, ErrMountBoundaryCrossed, ErrChildIdentityChanged)
		assertNoFDsUnder(t, root)
	})
}

func TestNoFileDescriptorLeaksAcrossRepeatedCycles(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 6; i++ {
		writeTestFile(t, filepath.Join(root, fmt.Sprintf("d%d", i), "sub", "file.txt"), "payload", 0o644)
	}

	countOpenFDs := func(t *testing.T) int {
		t.Helper()
		entries, err := os.ReadDir("/proc/self/fd")
		if err != nil {
			t.Skipf("/proc/self/fd unavailable: %v", err)
		}
		return len(entries)
	}

	baseline := countOpenFDs(t)
	src := NewSource()

	for i := 0; i < 20; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		coord, err := scan.NewCoordinator(scan.Config{
			ScanID:              fmt.Sprintf("scan-cycle-%d", i),
			TaskCapacity:        16,
			WorkerSlots:         2,
			ErrorSampleCapacity: 8,
		})
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		agg, err := analyzer.New(analyzer.Config{HardlinkCapacity: 64, TopFileCapacity: 10})
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		if i%2 == 0 {
			res, err := scan.Run(ctx, scan.RunConfig[*RootAnchor, *WorkerRoot]{
				Coordinator: coord,
				Source:      src,
				Request:     fsmeta.RootRequest{Path: root},
				BatchSize:   4,
				Aggregator:  agg,
			})
			if err != nil || res.Snapshot.Status != scanmodel.StatusComplete {
				cancel()
				t.Fatalf("cycle %d: status=%q err=%v", i, res.Snapshot.Status, err)
			}
		} else {
			_, _ = scan.Run(ctx, scan.RunConfig[*RootAnchor, *WorkerRoot]{
				Coordinator: coord,
				Source:      src,
				Request:     fsmeta.RootRequest{Path: root},
				BatchSize:   1,
				Aggregator:  agg,
				OnEntries: func([]fsmeta.Entry) error {
					cancel()
					return nil
				},
			})
		}
		cancel()
	}

	assertNoFDsUnder(t, root)
	after := countOpenFDs(t)
	if after > baseline+2 {
		t.Fatalf("open FD count grew from %d to %d across 20 cycles", baseline, after)
	}
}

func TestMetadataOnlyDoesNotAlterFileAtimeOrContent(t *testing.T) {
	root := t.TempDir()
	filePath := filepath.Join(root, "untouched.txt")
	writeTestFile(t, filePath, "do-not-read-my-bytes", 0o644)

	past := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(filePath, past, past); err != nil {
		t.Fatal(err)
	}
	before, err := os.Lstat(filePath)
	if err != nil {
		t.Fatal(err)
	}
	beforeStat := before.Sys().(*syscall.Stat_t)

	res := runProductionScan(t, NewSource(), root, 8)
	if res.err != nil {
		t.Fatal(res.err)
	}

	after, err := os.Lstat(filePath)
	if err != nil {
		t.Fatal(err)
	}
	afterStat := after.Sys().(*syscall.Stat_t)
	if afterStat.Atim != beforeStat.Atim {
		t.Fatalf("file atime changed: before=%+v after=%+v", beforeStat.Atim, afterStat.Atim)
	}
	if afterStat.Mtim != beforeStat.Mtim {
		t.Fatalf("file mtime changed: before=%+v after=%+v", beforeStat.Mtim, afterStat.Mtim)
	}
}

func TestConcurrentWorkersIndependentHandlesAndNoFDLeak(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 8; i++ {
		writeTestFile(t, filepath.Join(root, fmt.Sprintf("dir_%d", i), "file.txt"), "content", 0o644)
	}
	src := NewSource()
	ctx := context.Background()
	anchor, err := src.OpenRoot(ctx, fsmeta.RootRequest{Path: root})
	if err != nil {
		t.Fatal(err)
	}

	const workers = 4
	var (
		mu      sync.Mutex
		fds     = map[int]bool{anchor.fd: true}
		opened  sync.WaitGroup
		release = make(chan struct{})
		wg      sync.WaitGroup
		errs    = make(chan error, workers)
	)
	opened.Add(workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w, err := src.OpenWorkerRoot(ctx, anchor)
			if err != nil {
				opened.Done()
				errs <- err
				return
			}
			defer w.Close()
			fd := w.fd
			mu.Lock()
			dup := fd < 0 || fds[fd]
			fds[fd] = true
			mu.Unlock()
			opened.Done()
			if dup {
				errs <- fmt.Errorf("duplicate or invalid simultaneous worker fd %d", fd)
				return
			}
			<-release
			_, err = src.ReadDir(ctx, w, fsmeta.DirTask{
				Node:             nil,
				ExpectedIdentity: anchor.FileIdentity(),
				ExpectedMount:    anchor.MountIdentity(),
			}, 4, fsmeta.DirSink{})
			if err != nil {
				errs <- err
				return
			}
		}()
	}
	opened.Wait()
	close(release)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := anchor.Close(); err != nil {
		t.Fatal(err)
	}
	assertNoFDsUnder(t, root)
}

// FA-04 adversarial test 1: maximum supported depth (512) with maximum-length
// 255-byte NAME_MAX components (~131 KiB total path, >32x PATH_MAX) on a real
// filesystem, plus depth 513 exceeding the internal depth bound.
func TestFA04MaxDepth512With255ByteComponents(t *testing.T) {
	buildDeepMaxNameTree := func(t *testing.T, depth int) (string, string) {
		t.Helper()
		root := t.TempDir()
		t.Cleanup(func() { removeDeepTree(root) })

		curFD, err := syscall.Open(root, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		b.WriteString(root)
		for i := 0; i < depth; i++ {
			prefix := fmt.Sprintf("d%03d_", i)
			name := prefix + strings.Repeat("x", 255-len(prefix))
			if err := syscall.Mkdirat(curFD, name, 0o755); err != nil {
				_ = syscall.Close(curFD)
				t.Fatalf("Mkdirat depth %d (255-byte name): %v", i+1, err)
			}
			nextFD, err := syscall.Openat(curFD, name, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
			_ = syscall.Close(curFD)
			if err != nil {
				t.Fatalf("Openat depth %d: %v", i+1, err)
			}
			curFD = nextFD
			b.WriteByte('/')
			b.WriteString(name)
		}
		leafFD, err := syscall.Openat(curFD, "leaf.dat", syscall.O_CREAT|syscall.O_WRONLY|syscall.O_EXCL|syscall.O_CLOEXEC, 0o644)
		_ = syscall.Close(curFD)
		if err != nil {
			t.Fatalf("create leaf at depth %d: %v", depth, err)
		}
		if _, err := syscall.Write(leafFD, []byte("deep-ok")); err != nil {
			_ = syscall.Close(leafFD)
			t.Fatal(err)
		}
		_ = syscall.Close(leafFD)
		b.WriteString("/leaf.dat")
		return root, b.String()
	}

	t.Run("depth 512 with 255-byte components completes within fixed budgets", func(t *testing.T) {
		root, wantLeafPath := buildDeepMaxNameTree(t, 512)
		if len(wantLeafPath) <= 130_000 {
			t.Fatalf("wantLeafPath len = %d, expected > 130000 bytes", len(wantLeafPath))
		}

		res := runProductionScanOpts(t, context.Background(), NewSource(), root, 16, 2, 16)
		if res.err != nil {
			t.Fatalf("scan.Run depth=512x255 failed: %v", res.err)
		}
		if res.snapshot.Status != scanmodel.StatusComplete {
			t.Fatalf("status = %q, want complete", res.snapshot.Status)
		}
		if res.snapshot.Aggregate.Directories != 513 || res.snapshot.Aggregate.Files != 1 {
			t.Fatalf("aggregate = dirs:%d files:%d, want 513/1", res.snapshot.Aggregate.Directories, res.snapshot.Aggregate.Files)
		}
		if res.peakTaskMetadataBytes > 8*1024*1024 {
			t.Fatalf("PeakTaskMetadataBytes = %d exceeded 8 MiB", res.peakTaskMetadataBytes)
		}
		if res.peakTransientMemoryBytes > 16*1024*1024 {
			t.Fatalf("PeakTransientMemoryBytes = %d exceeded 16 MiB", res.peakTransientMemoryBytes)
		}
		if res.finalRetainedMetadataBytes != 0 || res.finalLiveAncestryNodes != 0 || res.finalTransientMemoryBytes != 0 {
			t.Fatalf("leaked budgets: meta=%d nodes=%d transient=%d",
				res.finalRetainedMetadataBytes, res.finalLiveAncestryNodes, res.finalTransientMemoryBytes)
		}
		foundLeaf := false
		for _, e := range res.entries {
			if e.Kind == fsmeta.EntryKindRegular && e.Path == wantLeafPath {
				foundLeaf = true
				break
			}
		}
		if !foundLeaf {
			t.Fatalf("expected leaf entry with exact %d-byte path not found", len(wantLeafPath))
		}
		assertNoFDsUnder(t, root)
	})

	t.Run("depth 513 with 255-byte components fails cleanly with ErrResourceLimit", func(t *testing.T) {
		root, _ := buildDeepMaxNameTree(t, 513)

		res := runProductionScanOpts(t, context.Background(), NewSource(), root, 16, 2, 16)
		assertErrorIs(t, res.err, scan.ErrResourceLimit)
		if res.snapshot.Status != scanmodel.StatusFailed {
			t.Fatalf("status = %q, want failed", res.snapshot.Status)
		}
		if res.finalRetainedMetadataBytes != 0 || res.finalLiveAncestryNodes != 0 || res.finalTransientMemoryBytes != 0 {
			t.Fatalf("leaked budgets: meta=%d nodes=%d transient=%d",
				res.finalRetainedMetadataBytes, res.finalLiveAncestryNodes, res.finalTransientMemoryBytes)
		}
		assertNoFDsUnder(t, root)
	})
}

// FA-04 adversarial test 2: high-fan-out stress exercising the actual
// production queue capacity boundary (4096) with 4,500 real subdirectories.
func TestFA04HighFanOutProductionQueueCapacity4096(t *testing.T) {
	const subdirCount = 4500 // exceeds production maxQueueCapacity = 4096
	root := t.TempDir()

	rootFD, err := syscall.Open(root, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < subdirCount; i++ {
		if err := syscall.Mkdirat(rootFD, fmt.Sprintf("sub_%05d", i), 0o755); err != nil {
			_ = syscall.Close(rootFD)
			t.Fatalf("Mkdirat %d: %v", i, err)
		}
	}
	_ = syscall.Close(rootFD)

	// Use 1 worker with TaskCapacity=16 so the root ReadDir produces all 4,500
	// subdirs directly into the production 4096-capacity queue, guaranteeing
	// queue saturation at 4096 and exercising production inline draining.
	res := runProductionScanOpts(t, context.Background(), NewSource(), root, 64, 1, 16)
	if res.err != nil {
		t.Fatalf("production 4500-dir scan failed: %v", res.err)
	}
	if res.snapshot.Status != scanmodel.StatusComplete {
		t.Fatalf("status = %q, want complete", res.snapshot.Status)
	}
	if res.maxQueueDepth != 4096 {
		t.Fatalf("MaxQueueDepth = %d, want exact production ceiling 4096", res.maxQueueDepth)
	}
	if res.snapshot.Aggregate.Directories != subdirCount+1 {
		t.Fatalf("directories = %d, want %d", res.snapshot.Aggregate.Directories, subdirCount+1)
	}
	byRel := entryByRelativePath(t, root, res.entries)
	if len(byRel) != subdirCount+1 {
		t.Fatalf("unique entries = %d, want %d", len(byRel), subdirCount+1)
	}
	if res.peakTaskMetadataBytes > 8*1024*1024 {
		t.Fatalf("PeakTaskMetadataBytes = %d exceeded 8 MiB", res.peakTaskMetadataBytes)
	}
	if res.peakTransientMemoryBytes > 16*1024*1024 {
		t.Fatalf("PeakTransientMemoryBytes = %d exceeded 16 MiB", res.peakTransientMemoryBytes)
	}
	if res.finalRetainedMetadataBytes != 0 || res.finalLiveAncestryNodes != 0 || res.finalTransientMemoryBytes != 0 {
		t.Fatalf("leaked budgets: meta=%d nodes=%d transient=%d",
			res.finalRetainedMetadataBytes, res.finalLiveAncestryNodes, res.finalTransientMemoryBytes)
	}
	assertNoFDsUnder(t, root)
}

// FA-04 adversarial test 3: repeated production scans with heap and retained-
// reference verification to detect accumulation across completed scans.
func TestFA04RepeatedScansNoHeapOrReferenceAccumulation(t *testing.T) {
	root := t.TempDir()
	for d := 0; d < 25; d++ {
		for f := 0; f < 8; f++ {
			writeTestFile(t, filepath.Join(root, fmt.Sprintf("dir_%02d", d), fmt.Sprintf("file_%02d.dat", f)), "payload-bytes", 0o644)
		}
	}

	runOnce := func(idx int) {
		coord, err := scan.NewCoordinator(scan.Config{
			ScanID:              fmt.Sprintf("scan-heap-%02d", idx),
			TaskCapacity:        16,
			WorkerSlots:         4,
			ErrorSampleCapacity: 32,
		})
		if err != nil {
			t.Fatal(err)
		}
		agg, err := analyzer.New(analyzer.Config{HardlinkCapacity: 1024, TopFileCapacity: 32})
		if err != nil {
			t.Fatal(err)
		}
		res, err := scan.Run(context.Background(), scan.RunConfig[*RootAnchor, *WorkerRoot]{
			Coordinator: coord,
			Source:      NewSource(),
			Request:     fsmeta.RootRequest{Path: root},
			BatchSize:   32,
			Aggregator:  agg,
		})
		if err != nil || res.Snapshot.Status != scanmodel.StatusComplete {
			t.Fatalf("iter %d: status=%q err=%v", idx, res.Snapshot.Status, err)
		}
		if res.Snapshot.Aggregate.Directories != 26 || res.Snapshot.Aggregate.Files != 200 {
			t.Fatalf("iter %d: aggregate=%+v", idx, res.Snapshot.Aggregate)
		}
		if res.FinalRetainedMetadataBytes != 0 || res.FinalLiveAncestryNodes != 0 || res.FinalTransientMemoryBytes != 0 {
			t.Fatalf("iter %d leaked: meta=%d nodes=%d transient=%d",
				idx, res.FinalRetainedMetadataBytes, res.FinalLiveAncestryNodes, res.FinalTransientMemoryBytes)
		}
	}

	for i := 0; i < 5; i++ {
		runOnce(i)
	}
	runtime.GC()
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)

	for i := 5; i < 30; i++ {
		runOnce(i)
	}
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&after)

	if after.HeapAlloc > before.HeapAlloc+4*1024*1024 {
		t.Fatalf("retained HeapAlloc grew across 25 scans: before=%d after=%d", before.HeapAlloc, after.HeapAlloc)
	}
	assertNoFDsUnder(t, root)
}
