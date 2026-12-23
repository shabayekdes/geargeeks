//go:build linux && amd64

package linuxfs

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/shabayekdes/geargeeks/internal/storage/fsmeta"
	"github.com/shabayekdes/geargeeks/internal/storage/scan"
)

var _ scan.MetadataSource[*RootAnchor, *WorkerRoot] = (*Source)(nil)

func TestStatxAndOpenat2ABI(t *testing.T) {
	if got := unsafe.Sizeof(statxRaw{}); got != 256 {
		t.Fatalf("sizeof(statxRaw) = %d, want 256", got)
	}
	if got := unsafe.Sizeof(statxTimestamp{}); got != 16 {
		t.Fatalf("sizeof(statxTimestamp) = %d, want 16", got)
	}
	if got := unsafe.Sizeof(openHow{}); got != 24 {
		t.Fatalf("sizeof(openHow) = %d, want 24", got)
	}

	// Verify every UAPI field offset of struct statx against linux/stat.h on x86_64.
	statxOffsets := []struct {
		name string
		got  uintptr
		want uintptr
	}{
		{"Mask", unsafe.Offsetof(statxRaw{}.Mask), 0},
		{"Blksize", unsafe.Offsetof(statxRaw{}.Blksize), 4},
		{"Attributes", unsafe.Offsetof(statxRaw{}.Attributes), 8},
		{"Nlink", unsafe.Offsetof(statxRaw{}.Nlink), 16},
		{"UID", unsafe.Offsetof(statxRaw{}.UID), 20},
		{"GID", unsafe.Offsetof(statxRaw{}.GID), 24},
		{"Mode", unsafe.Offsetof(statxRaw{}.Mode), 28},
		{"Ino", unsafe.Offsetof(statxRaw{}.Ino), 32},
		{"Size", unsafe.Offsetof(statxRaw{}.Size), 40},
		{"Blocks", unsafe.Offsetof(statxRaw{}.Blocks), 48},
		{"AttributesMask", unsafe.Offsetof(statxRaw{}.AttributesMask), 56},
		{"Atime", unsafe.Offsetof(statxRaw{}.Atime), 64},
		{"Btime", unsafe.Offsetof(statxRaw{}.Btime), 80},
		{"Ctime", unsafe.Offsetof(statxRaw{}.Ctime), 96},
		{"Mtime", unsafe.Offsetof(statxRaw{}.Mtime), 112},
		{"RdevMajor", unsafe.Offsetof(statxRaw{}.RdevMajor), 128},
		{"RdevMinor", unsafe.Offsetof(statxRaw{}.RdevMinor), 132},
		{"DevMajor", unsafe.Offsetof(statxRaw{}.DevMajor), 136},
		{"DevMinor", unsafe.Offsetof(statxRaw{}.DevMinor), 140},
		{"MntID", unsafe.Offsetof(statxRaw{}.MntID), 144},
	}
	for _, tc := range statxOffsets {
		if tc.got != tc.want {
			t.Errorf("statxRaw.%s offset = %d, want %d", tc.name, tc.got, tc.want)
		}
	}

	openHowOffsets := []struct {
		name string
		got  uintptr
		want uintptr
	}{
		{"Flags", unsafe.Offsetof(openHow{}.Flags), 0},
		{"Mode", unsafe.Offsetof(openHow{}.Mode), 8},
		{"Resolve", unsafe.Offsetof(openHow{}.Resolve), 16},
	}
	for _, tc := range openHowOffsets {
		if tc.got != tc.want {
			t.Errorf("openHow.%s offset = %d, want %d", tc.name, tc.got, tc.want)
		}
	}
}

func TestOpenRootValidation(t *testing.T) {
	src := NewSource()
	ctx := context.Background()
	base := t.TempDir()
	realRoot := filepath.Join(base, "real")
	if err := os.Mkdir(realRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	linkRoot := filepath.Join(base, "link-root")
	if err := os.Symlink(realRoot, linkRoot); err != nil {
		t.Fatal(err)
	}
	linkParent := filepath.Join(base, "link-parent")
	if err := os.Symlink(base, linkParent); err != nil {
		t.Fatal(err)
	}
	filePath := filepath.Join(base, "file")
	if err := os.WriteFile(filePath, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	invalid := []string{
		"",
		"relative/path",
		"./relative",
		realRoot + "//nested",
		realRoot + "/.",
		base + "/a/../real",
		realRoot + "\x00suffix",
	}
	for _, root := range invalid {
		anchor, err := src.OpenRoot(ctx, fsmeta.RootRequest{Path: root})
		if anchor != nil {
			_ = anchor.Close()
		}
		if !errors.Is(err, ErrInvalidRoot) || anchor != nil {
			t.Errorf("OpenRoot(%q) = (%v, %v), want (nil, ErrInvalidRoot)", root, anchor, err)
		}
	}

	for name, root := range map[string]string{
		"symlink root":            linkRoot,
		"symlink ancestor":        filepath.Join(linkParent, "real"),
		"magic-link proc path":    "/proc/self/fd/0",
		"symlink within absolute": linkRoot + "/../real",
	} {
		t.Run(name, func(t *testing.T) {
			anchor, err := src.OpenRoot(ctx, fsmeta.RootRequest{Path: root})
			if anchor != nil {
				_ = anchor.Close()
			}
			if name == "symlink within absolute" {
				// Cleaning rejects this before opening; either rejection mode is
				// safe.
				if !errors.Is(err, ErrInvalidRoot) && !errors.Is(err, ErrSymlinkRejected) {
					t.Fatalf("error = %v, want ErrInvalidRoot or ErrSymlinkRejected", err)
				}
				return
			}
			assertErrorIs(t, err, ErrSymlinkRejected)
			if anchor != nil {
				t.Fatalf("anchor = %v, want nil", anchor)
			}
		})
	}

	if anchor, err := src.OpenRoot(ctx, fsmeta.RootRequest{Path: filePath}); !errors.Is(err, ErrNotDirectory) || anchor != nil {
		t.Fatalf("file root = (%v, %v), want (nil, ErrNotDirectory)", anchor, err)
	}

	anchor, err := src.OpenRoot(ctx, fsmeta.RootRequest{Path: realRoot})
	if err != nil {
		t.Fatalf("OpenRoot(realRoot): %v", err)
	}
	if anchor.fd < 0 {
		t.Fatalf("anchor fd = %d, want open", anchor.fd)
	}
	mount := anchor.MountIdentity()
	if !mount.Available() || mount.Value == 0 || mount.Kind == fsmeta.MountIDDevice || mount.Kind == fsmeta.MountIDNone {
		t.Fatalf("root mount identity = %+v, want trustworthy non-device mount ID", mount)
	}
	identity := anchor.FileIdentity()
	if identity.Availability != fsmeta.IdentityAvailable || identity.FileID == 0 || identity.VolumeID == 0 {
		t.Fatalf("root file identity = %+v, want available file identity", identity)
	}
	if err := anchor.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := anchor.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if anchor.fd != -1 {
		t.Fatalf("anchor fd after Close = %d, want -1", anchor.fd)
	}
	assertNoFDsUnder(t, realRoot)
}

func TestMountIdentityUniquePreferenceAndBasicFallback(t *testing.T) {
	root := t.TempDir()
	cases := []struct {
		name    string
		mutate  func(*statxRecord)
		wantErr error
		want    fsmeta.MountIdentity
	}{
		{
			name: "unique preferred",
			mutate: func(rec *statxRecord) {
				rec.Mask |= statxMntID | statxMntIDUnique
				rec.MountID = 424242
			},
			want: fsmeta.MountIdentity{Kind: fsmeta.MountIDUnique, Value: 424242},
		},
		{
			name: "basic fallback without unique",
			mutate: func(rec *statxRecord) {
				rec.Mask = (rec.Mask &^ statxMntIDUnique) | statxMntID
				rec.MountID = 777
			},
			want: fsmeta.MountIdentity{Kind: fsmeta.MountIDBasic, Value: 777},
		},
		{
			name: "missing mount bits fail closed",
			mutate: func(rec *statxRecord) {
				rec.Mask &^= statxMntID | statxMntIDUnique
			},
			wantErr: ErrMountIdentityUnavailable,
		},
		{
			name: "zero mount id fails closed",
			mutate: func(rec *statxRecord) {
				rec.Mask |= statxMntID | statxMntIDUnique
				rec.MountID = 0
			},
			wantErr: ErrMountIdentityUnavailable,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ops := &hookOps{
				base: rawOps{},
				statxFn: func(dirfd int, path string, flags int, mask uint32) (statxRecord, error) {
					rec, err := rawOps{}.statx(dirfd, path, flags, mask)
					if err != nil {
						return rec, err
					}
					tc.mutate(&rec)
					return rec, nil
				},
			}
			src := &Source{ops: ops}
			anchor, err := src.OpenRoot(context.Background(), fsmeta.RootRequest{Path: root})
			if tc.wantErr != nil {
				assertErrorIs(t, err, tc.wantErr)
				if anchor != nil {
					_ = anchor.Close()
					t.Fatalf("anchor = %v, want nil", anchor)
				}
				assertNoFDsUnder(t, root)
				return
			}
			if err != nil {
				t.Fatalf("OpenRoot: %v", err)
			}
			defer anchor.Close()
			if got := anchor.MountIdentity(); got != tc.want {
				t.Fatalf("mount identity = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestKernelCapabilityFailuresAreFailClosed(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()

	t.Run("openat2 ENOSYS", func(t *testing.T) {
		ops := &hookOps{
			base: rawOps{},
			openat2Fn: func(int, string, openHow) (int, error) {
				return -1, syscall.ENOSYS
			},
			statxFn: func(int, string, int, uint32) (statxRecord, error) {
				t.Fatal("statx must not be reached after openat2 is unavailable")
				return statxRecord{}, nil
			},
		}
		anchor, err := (&Source{ops: ops}).OpenRoot(ctx, fsmeta.RootRequest{Path: root})
		assertErrorIs(t, err, ErrUnsupportedKernel)
		if anchor != nil {
			t.Fatalf("anchor = %v, want nil", anchor)
		}
	})

	t.Run("openat2 EINVAL", func(t *testing.T) {
		ops := &hookOps{
			base: rawOps{},
			openat2Fn: func(int, string, openHow) (int, error) {
				return -1, syscall.EINVAL
			},
		}
		anchor, err := (&Source{ops: ops}).OpenRoot(ctx, fsmeta.RootRequest{Path: root})
		assertErrorIs(t, err, ErrUnsupportedKernel)
		if anchor != nil {
			t.Fatalf("anchor = %v, want nil", anchor)
		}
	})

	t.Run("statx ENOSYS", func(t *testing.T) {
		ops := &hookOps{
			base: rawOps{},
			statxFn: func(int, string, int, uint32) (statxRecord, error) {
				return statxRecord{}, syscall.ENOSYS
			},
		}
		anchor, err := (&Source{ops: ops}).OpenRoot(ctx, fsmeta.RootRequest{Path: root})
		assertErrorIs(t, err, ErrUnsupportedKernel)
		if anchor != nil {
			t.Fatalf("anchor = %v, want nil", anchor)
		}
		assertNoFDsUnder(t, root)
	})

	t.Run("statx EINVAL", func(t *testing.T) {
		ops := &hookOps{
			base: rawOps{},
			statxFn: func(int, string, int, uint32) (statxRecord, error) {
				return statxRecord{}, syscall.EINVAL
			},
		}
		anchor, err := (&Source{ops: ops}).OpenRoot(ctx, fsmeta.RootRequest{Path: root})
		assertErrorIs(t, err, ErrUnsupportedKernel)
		if anchor != nil {
			t.Fatalf("anchor = %v, want nil", anchor)
		}
		assertNoFDsUnder(t, root)
	})
}

func TestWorkerRootIndependenceAndDirectoryOffsets(t *testing.T) {
	src := NewSource()
	ctx := context.Background()
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "one.txt"), "one", 0o644)
	writeTestFile(t, filepath.Join(root, "two.txt"), "two", 0o644)

	anchor, err := src.OpenRoot(ctx, fsmeta.RootRequest{Path: root})
	if err != nil {
		t.Fatal(err)
	}
	worker1, err := src.OpenWorkerRoot(ctx, anchor)
	if err != nil {
		_ = anchor.Close()
		t.Fatal(err)
	}
	worker2, err := src.OpenWorkerRoot(ctx, anchor)
	if err != nil {
		_ = worker1.Close()
		_ = anchor.Close()
		t.Fatal(err)
	}

	if anchor.fd < 0 || worker1.fd < 0 || worker2.fd < 0 {
		t.Fatalf("fds = anchor:%d worker1:%d worker2:%d, want all open", anchor.fd, worker1.fd, worker2.fd)
	}
	if worker1.fd == anchor.fd || worker2.fd == anchor.fd || worker1.fd == worker2.fd {
		t.Fatalf("fds must be independent: anchor=%d worker1=%d worker2=%d", anchor.fd, worker1.fd, worker2.fd)
	}
	if worker1.FileIdentity() != anchor.FileIdentity() {
		t.Fatalf("worker1 identity = %+v, want anchor %+v", worker1.FileIdentity(), anchor.FileIdentity())
	}
	if worker2.FileIdentity() != anchor.FileIdentity() {
		t.Fatalf("worker2 identity = %+v, want anchor %+v", worker2.FileIdentity(), anchor.FileIdentity())
	}
	if worker1.MountIdentity() != anchor.MountIdentity() || worker2.MountIdentity() != anchor.MountIdentity() {
		t.Fatalf("worker mounts = %+v/%+v, want anchor %+v", worker1.MountIdentity(), worker2.MountIdentity(), anchor.MountIdentity())
	}

	for name, fd := range map[string]int{"anchor": anchor.fd, "worker1": worker1.fd, "worker2": worker2.fd} {
		off, err := syscall.Seek(fd, 0, 1) // SEEK_CUR
		if err != nil {
			t.Fatalf("Seek(%s): %v", name, err)
		}
		if off != 0 {
			t.Fatalf("%s initial directory offset = %d, want 0", name, off)
		}
	}

	buf := make([]byte, 4096)
	n, err := syscall.Getdents(worker1.fd, buf)
	if err != nil {
		t.Fatal(err)
	}
	if n <= 0 {
		t.Fatalf("Getdents(worker1) = %d, want > 0", n)
	}
	if off, err := syscall.Seek(worker2.fd, 0, 1); err != nil || off != 0 {
		t.Fatalf("worker2 offset after worker1 read = %d (err %v), want 0", off, err)
	}
	if off, err := syscall.Seek(anchor.fd, 0, 1); err != nil || off != 0 {
		t.Fatalf("anchor offset after worker1 read = %d (err %v), want 0", off, err)
	}

	if err := worker1.Close(); err != nil {
		t.Fatal(err)
	}
	if err := worker2.Close(); err != nil {
		t.Fatal(err)
	}
	if err := anchor.Close(); err != nil {
		t.Fatal(err)
	}
	assertNoFDsUnder(t, root)
}

func TestWorkerRootReopenIdentityAndMountVerification(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*statxRecord)
	}{
		{
			name: "inode mismatch",
			mutate: func(rec *statxRecord) {
				rec.Inode++
			},
		},
		{
			name: "mount mismatch",
			mutate: func(rec *statxRecord) {
				rec.MountID++
			},
		},
		{
			name: "missing mount identity",
			mutate: func(rec *statxRecord) {
				rec.Mask &^= statxMntID | statxMntIDUnique
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			calls := 0
			ops := &hookOps{
				base: rawOps{},
				statxFn: func(dirfd int, path string, flags int, mask uint32) (statxRecord, error) {
					rec, err := rawOps{}.statx(dirfd, path, flags, mask)
					if err != nil {
						return rec, err
					}
					if path == "" && flags&atEmptyPath != 0 {
						calls++
						if calls == 2 {
							tc.mutate(&rec)
						}
					}
					return rec, nil
				},
			}
			src := &Source{ops: ops}
			ctx := context.Background()
			anchor, err := src.OpenRoot(ctx, fsmeta.RootRequest{Path: root})
			if err != nil {
				t.Fatal(err)
			}
			worker, err := src.OpenWorkerRoot(ctx, anchor)
			if tc.name == "missing mount identity" {
				assertErrorIs(t, err, ErrMountIdentityUnavailable)
			} else {
				assertErrorIs(t, err, ErrRootIdentityChanged)
			}
			if worker != nil {
				_ = worker.Close()
				t.Fatalf("worker = %v, want nil", worker)
			}
			if err := anchor.Close(); err != nil {
				t.Fatal(err)
			}
			assertNoFDsUnder(t, root)
		})
	}
}

func TestWorkerRootRejectsClosedAnchor(t *testing.T) {
	src := NewSource()
	ctx := context.Background()
	root := t.TempDir()
	anchor, err := src.OpenRoot(ctx, fsmeta.RootRequest{Path: root})
	if err != nil {
		t.Fatal(err)
	}
	if err := anchor.Close(); err != nil {
		t.Fatal(err)
	}
	worker, err := src.OpenWorkerRoot(ctx, anchor)
	assertErrorIs(t, err, ErrHandleClosed)
	if worker != nil {
		t.Fatalf("worker = %v, want nil", worker)
	}
}

func makeDirentRecord(name []byte, includeNul bool, padTo int) []byte {
	total := dirent64HeaderSize + len(name)
	if includeNul {
		total++
	}
	if padTo > total {
		total = padTo
	}
	rec := make([]byte, total)
	binary.LittleEndian.PutUint64(rec[0:8], 12345)
	binary.LittleEndian.PutUint64(rec[8:16], 1)
	binary.LittleEndian.PutUint16(rec[16:18], uint16(total))
	rec[18] = 8 // DT_REG
	copy(rec[dirent64HeaderSize:], name)
	return rec
}

func TestParseDirentNames(t *testing.T) {
	t.Run("empty buffer returns nil slice", func(t *testing.T) {
		got, err := parseDirentNames(nil)
		if err != nil || len(got) != 0 {
			t.Fatalf("got (%v, %v), want (nil, nil)", got, err)
		}
	})

	t.Run("multiple records exact boundary skipping dot and dotdot", func(t *testing.T) {
		var buf []byte
		buf = append(buf, makeDirentRecord([]byte("."), true, 24)...)
		buf = append(buf, makeDirentRecord([]byte(".."), true, 24)...)
		buf = append(buf, makeDirentRecord([]byte("alpha.txt"), true, 32)...)
		buf = append(buf, makeDirentRecord([]byte("with space\nnewline"), true, 40)...)
		buf = append(buf, makeDirentRecord([]byte{'n', 'o', 'n', 0xff, 0xfe}, true, 0)...)

		got, err := parseDirentNames(buf)
		if err != nil {
			t.Fatalf("parseDirentNames: %v", err)
		}
		want := []string{"alpha.txt", "with space\nnewline", string([]byte{'n', 'o', 'n', 0xff, 0xfe})}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	malformed := map[string][]byte{
		"truncated header 1 byte":  make([]byte, 1),
		"truncated header 18 byte": make([]byte, 18),
		"reclen zero": func() []byte {
			b := make([]byte, 24)
			binary.LittleEndian.PutUint16(b[16:18], 0)
			return b
		}(),
		"reclen smaller than header": func() []byte {
			b := make([]byte, 24)
			binary.LittleEndian.PutUint16(b[16:18], 18)
			return b
		}(),
		"reclen exceeds buffer": func() []byte {
			b := make([]byte, 24)
			binary.LittleEndian.PutUint16(b[16:18], 32)
			return b
		}(),
		"missing NUL terminator": makeDirentRecord([]byte("nonul"), false, 0),
		"empty name":             makeDirentRecord([]byte(""), true, 24),
		"slash in name":          makeDirentRecord([]byte("bad/name"), true, 32),
		"trailing truncated record": append(
			makeDirentRecord([]byte("ok"), true, 24),
			make([]byte, 10)...,
		),
	}
	for name, buf := range malformed {
		t.Run("malformed/"+name, func(t *testing.T) {
			got, err := parseDirentNames(buf)
			assertErrorIs(t, err, ErrSafetyViolation, ErrMalformedDirectory)
			if got != nil {
				t.Fatalf("got %v, want nil", got)
			}
		})
	}
}

func TestValidateRelPath(t *testing.T) {
	invalid := []string{
		"",
		"/",
		"/abs",
		"/abs/path",
		".",
		"..",
		"./a",
		"../a",
		"a/.",
		"a/..",
		"a/./b",
		"a/../b",
		"a//b",
		"a/",
		"a\x00b",
		"a/b\x00/c",
	}
	for _, p := range invalid {
		if err := validateRelPath(p); !errors.Is(err, ErrSafetyViolation) {
			t.Errorf("validateRelPath(%q) = %v, want ErrSafetyViolation", p, err)
		}
	}

	valid := []string{
		"a",
		"a/b/c",
		".hidden/..double/...",
		"dir with space/sub\nline",
		string([]byte{'a', '/', 'b', 0xff, 0xfe}),
	}
	for _, p := range valid {
		if err := validateRelPath(p); err != nil {
			t.Errorf("validateRelPath(%q) = %v, want nil", p, err)
		}
	}
}

func TestModTimeFromStatxBounds(t *testing.T) {
	cases := []struct {
		name string
		rec  statxRecord
		want int64
	}{
		{
			name: "missing mtime mask returns 0",
			rec:  statxRecord{Mask: 0, MtimeSec: 1700000000, MtimeNsec: 123},
			want: 0,
		},
		{
			name: "normal UTC timestamp",
			rec:  statxRecord{Mask: statxMtime, MtimeSec: 1700000000, MtimeNsec: 123456789},
			want: 1700000000*1_000_000_000 + 123456789,
		},
		{
			name: "invalid nsec equal 1e9 returns 0",
			rec:  statxRecord{Mask: statxMtime, MtimeSec: 10, MtimeNsec: 1_000_000_000},
			want: 0,
		},
		{
			name: "invalid nsec above 1e9 returns 0",
			rec:  statxRecord{Mask: statxMtime, MtimeSec: 10, MtimeNsec: math.MaxUint32},
			want: 0,
		},
		{
			name: "exact MaxInt64 representable boundary",
			rec:  statxRecord{Mask: statxMtime, MtimeSec: maxUnixNanoSec, MtimeNsec: maxUnixNanoRem},
			want: math.MaxInt64,
		},
		{
			name: "one nanosecond above MaxInt64 does not wrap",
			rec:  statxRecord{Mask: statxMtime, MtimeSec: maxUnixNanoSec, MtimeNsec: maxUnixNanoRem + 1},
			want: 0,
		},
		{
			name: "seconds above MaxInt64 limit does not wrap",
			rec:  statxRecord{Mask: statxMtime, MtimeSec: math.MaxInt64, MtimeNsec: 0},
			want: 0,
		},
		{
			name: "exact MinInt64 representable boundary",
			rec:  statxRecord{Mask: statxMtime, MtimeSec: minUnixNanoSec, MtimeNsec: minUnixNanoMinRem},
			want: math.MinInt64,
		},
		{
			name: "one nanosecond below MinInt64 does not wrap",
			rec:  statxRecord{Mask: statxMtime, MtimeSec: minUnixNanoSec, MtimeNsec: minUnixNanoMinRem - 1},
			want: 0,
		},
		{
			name: "seconds below MinInt64 limit does not wrap",
			rec:  statxRecord{Mask: statxMtime, MtimeSec: math.MinInt64, MtimeNsec: 0},
			want: 0,
		},
		{
			name: "negative seconds within safe range",
			rec:  statxRecord{Mask: statxMtime, MtimeSec: -1, MtimeNsec: 500_000_000},
			want: -500_000_000,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := modTimeFromStatx(tc.rec); got != tc.want {
				t.Fatalf("modTimeFromStatx(%+v) = %d, want %d", tc.rec, got, tc.want)
			}
		})
	}
}

func TestVerifyOpenedDirFailsClosedWithoutExpectedIdentity(t *testing.T) {
	validRec := statxRecord{
		Mask:     statxBasicStats | statxMntIDUnique,
		Mode:     syscall.S_IFDIR | 0o755,
		Inode:    99,
		DevMajor: 0,
		DevMinor: 47,
		MountID:  777,
	}
	rootMount := fsmeta.MountIdentity{Kind: fsmeta.MountIDUnique, Value: 777}

	invalidExpected := []fsmeta.FileIdentity{
		{},
		{Availability: fsmeta.IdentityUnavailable},
		{Availability: fsmeta.IdentityUnsupported},
		{Availability: fsmeta.IdentityAvailable, VolumeID: 0, FileID: 99},
		{Availability: fsmeta.IdentityAvailable, VolumeID: mkdev(0, 47), FileID: 0},
	}
	for i, exp := range invalidExpected {
		err := verifyOpenedDir(validRec, rootMount, exp)
		assertErrorIs(t, err, ErrSafetyViolation, ErrChildIdentityChanged)
		if err == nil {
			t.Fatalf("case %d: expected fail-closed error", i)
		}
	}

	// Also verify inspectChildEntry fails closed if a child directory has no
	// verifiable inode identity.
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	ops := &hookOps{
		base: rawOps{},
		statxFn: func(dirfd int, p string, flags int, mask uint32) (statxRecord, error) {
			rec, err := rawOps{}.statx(dirfd, p, flags, mask)
			if err != nil {
				return rec, err
			}
			if p == "sub" {
				rec.Mask &^= statxIno
				rec.Inode = 0
			}
			return rec, nil
		},
	}
	res := runProductionScan(t, &Source{ops: ops}, root, 8)
	assertErrorIs(t, res.err, ErrSafetyViolation)
	assertNoFDsUnder(t, root)
}

func TestGetdentsErrorClassification(t *testing.T) {
	fatalCases := []struct {
		name     string
		errno    syscall.Errno
		wantErrs []error
	}{
		{"ENOSYS fails closed", syscall.ENOSYS, []error{ErrUnsupportedKernel, fsmeta.ErrUnsupportedCapability}},
		{"EINVAL fails closed", syscall.EINVAL, []error{ErrUnsupportedKernel, fsmeta.ErrUnsupportedCapability}},
		{"EBADF fails closed", syscall.EBADF, []error{ErrSafetyViolation, ErrHandleClosed}},
		{"ENOTDIR fails closed", syscall.ENOTDIR, []error{ErrSafetyViolation, ErrChildIdentityChanged}},
	}
	for _, tc := range fatalCases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			ops := &hookOps{
				base: rawOps{},
				getdentsFn: func(int, []byte) (int, error) {
					return 0, tc.errno
				},
			}
			res := runProductionScan(t, &Source{ops: ops}, root, 8)
			assertErrorIs(t, res.err, tc.wantErrs...)
			assertNoFDsUnder(t, root)
		})
	}

	recoverableCases := []struct {
		name     string
		errno    syscall.Errno
		wantKind fsmeta.IssueKind
	}{
		{"EACCES recoverable", syscall.EACCES, fsmeta.IssuePermissionDenied},
		{"ENOENT recoverable", syscall.ENOENT, fsmeta.IssueNotFound},
		{"EIO recoverable", syscall.EIO, fsmeta.IssueIO},
	}
	for _, tc := range recoverableCases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			src := &Source{ops: &hookOps{
				base: rawOps{},
				getdentsFn: func(int, []byte) (int, error) {
					return 0, tc.errno
				},
			}}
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

			var issues []fsmeta.DirIssue
			_, err = src.ReadDir(ctx, worker, fsmeta.DirTask{
				Node:             nil,
				ExpectedIdentity: anchor.FileIdentity(),
				ExpectedMount:    anchor.MountIdentity(),
			}, 4, fsmeta.DirSink{
				OnIssue: func(iss fsmeta.DirIssue) error {
					issues = append(issues, iss)
					return nil
				},
			})
			if err != nil {
				t.Fatalf("expected recoverable issue, got fatal err %v", err)
			}
			if len(issues) != 1 || issues[0].Kind != tc.wantKind || issues[0].Op != fsmeta.IssueOpReadDir {
				t.Fatalf("issues = %+v, want 1 %q/read_dir", issues, tc.wantKind)
			}
		})
	}
}

// FA-02 linear-time display path construction proof.
func TestFA02BuildDisplayPathLinearAllocations(t *testing.T) {
	makeChain := func(depth int) []*fsmeta.DirNode {
		var cur *fsmeta.DirNode
		for i := 0; i < depth; i++ {
			prefix := fmt.Sprintf("d%03d_", i)
			name := prefix + strings.Repeat("a", 255-len(prefix))
			cur = fsmeta.NewChildNode(cur, name, fsmeta.FileIdentity{
				VolumeID:     1,
				FileID:       uint64(i + 1),
				Links:        2,
				Availability: fsmeta.IdentityAvailable,
			})
		}
		return cur.Components()
	}

	comps64 := makeChain(64)
	comps512 := makeChain(512)

	for _, rootPath := range []string{"/", "/scan/root"} {
		got := buildDisplayPath(rootPath, comps512)
		wantLen := displayPathByteLen(rootPath, comps512)
		if int64(len(got)) != wantLen {
			t.Fatalf("root=%q len(got)=%d, want %d", rootPath, len(got), wantLen)
		}
		var wantParts []string
		for _, c := range comps512 {
			wantParts = append(wantParts, c.Name)
		}
		var want string
		if rootPath == "/" {
			want = "/" + strings.Join(wantParts, "/")
		} else {
			want = rootPath + "/" + strings.Join(wantParts, "/")
		}
		if got != want {
			t.Fatalf("root=%q reconstructed path mismatch", rootPath)
		}
	}

	// Prove O(1) allocations per call (1 allocation from strings.Builder.Grow),
	// NOT O(D) = 512 allocations.
	allocs512 := testing.AllocsPerRun(20, func() {
		s := buildDisplayPath("/scan/root", comps512)
		if len(s) == 0 {
			t.Fatal("empty")
		}
	})
	if allocs512 > 2 {
		t.Fatalf("buildDisplayPath depth=512 allocs = %.1f, want <= 2 (O(1) pre-sized builder)", allocs512)
	}

	// Measure total allocated bytes per call at depth 64 vs depth 512 to prove
	// linear (~8x) rather than quadratic (~64x) allocation growth.
	measureBytesPerCall := func(comps []*fsmeta.DirNode) uint64 {
		const iters = 20
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		var sink string
		for i := 0; i < iters; i++ {
			sink = buildDisplayPath("/scan/root", comps)
		}
		runtime.ReadMemStats(&after)
		runtime.KeepAlive(sink)
		return (after.TotalAlloc - before.TotalAlloc) / iters
	}

	bytes64 := measureBytesPerCall(comps64)
	bytes512 := measureBytesPerCall(comps512)
	wantLen512 := uint64(displayPathByteLen("/scan/root", comps512))
	if bytes512 > wantLen512*2 {
		t.Fatalf("depth=512 allocated %d bytes/call (path len=%d), exceeds linear 2x bound", bytes512, wantLen512)
	}
	if bytes64 > 0 && bytes512 > bytes64*12 {
		t.Fatalf("allocation growth depth 64->512 (8x depth) was %.1fx (%d -> %d bytes), exceeds linear bound",
			float64(bytes512)/float64(bytes64), bytes64, bytes512)
	}
}

type trackingBudget struct {
	mu       sync.Mutex
	limit    int64
	used     int64
	peak     int64
	underRun bool
}

func (b *trackingBudget) Reserve(n int64) error {
	if n <= 0 {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if n > b.limit-b.used {
		return fsmeta.ErrBudgetExceeded
	}
	b.used += n
	if b.used > b.peak {
		b.peak = b.used
	}
	return nil
}

func (b *trackingBudget) Release(n int64) {
	if n <= 0 {
		return
	}
	b.mu.Lock()
	b.used -= n
	if b.used < 0 {
		b.underRun = true
		b.used = 0
	}
	b.mu.Unlock()
}

func (b *trackingBudget) snapshot() (used, peak int64, underRun bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.used, b.peak, b.underRun
}

// FA-03 linuxfs transient budget enforcement and deterministic release tests.
func TestFA03TransientBudgetEnforcementInLinuxFS(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 40; i++ {
		writeTestFile(t, filepath.Join(root, fmt.Sprintf("f_%03d.txt", i)), "hello", 0o644)
	}
	if err := os.Mkdir(filepath.Join(root, "child_dir"), 0o755); err != nil {
		t.Fatal(err)
	}

	openRootPair := func(t *testing.T, src *Source) (*RootAnchor, *WorkerRoot) {
		t.Helper()
		ctx := context.Background()
		anchor, err := src.OpenRoot(ctx, fsmeta.RootRequest{Path: root})
		if err != nil {
			t.Fatal(err)
		}
		worker, err := src.OpenWorkerRoot(ctx, anchor)
		if err != nil {
			_ = anchor.Close()
			t.Fatal(err)
		}
		return anchor, worker
	}

	t.Run("normal ReadDir accounts all transient allocations and releases to zero", func(t *testing.T) {
		src := NewSource()
		anchor, worker := openRootPair(t, src)
		defer anchor.Close()
		defer worker.Close()

		budget := &trackingBudget{limit: 1024 * 1024}
		var count int
		var sawChildEntryBeforeSubdir bool
		_, err := src.ReadDir(context.Background(), worker, fsmeta.DirTask{
			ExpectedIdentity: anchor.FileIdentity(),
			ExpectedMount:    anchor.MountIdentity(),
		}, 16, fsmeta.DirSink{
			Budget: budget,
			OnEntries: func(entries []fsmeta.Entry) error {
				used, _, _ := budget.snapshot()
				if used <= 0 {
					t.Error("expected positive budget reservation while OnEntries callback holds batch")
				}
				for _, e := range entries {
					if e.Kind == fsmeta.EntryKindDirectory && strings.HasSuffix(e.Path, "/child_dir") {
						sawChildEntryBeforeSubdir = true
					}
				}
				count += len(entries)
				return nil
			},
			OnSubdir: func(fsmeta.DirTask) error {
				if !sawChildEntryBeforeSubdir {
					t.Error("OnSubdir invoked before emitter flushed buffered entries")
				}
				return nil
			},
		})
		if err != nil {
			t.Fatalf("ReadDir: %v", err)
		}
		if count != 41 {
			t.Fatalf("count = %d, want 41", count)
		}
		used, peak, underRun := budget.snapshot()
		if used != 0 || underRun || peak <= getdentsBufSize || peak > budget.limit {
			t.Fatalf("budget state: used=%d peak=%d underRun=%v limit=%d", used, peak, underRun, budget.limit)
		}
	})

	t.Run("tight budget below getdentsBufSize fails closed with ErrBudgetExceeded and releases cleanly", func(t *testing.T) {
		src := NewSource()
		anchor, worker := openRootPair(t, src)
		defer anchor.Close()
		defer worker.Close()

		budget := &trackingBudget{limit: 1024}
		_, err := src.ReadDir(context.Background(), worker, fsmeta.DirTask{
			ExpectedIdentity: anchor.FileIdentity(),
			ExpectedMount:    anchor.MountIdentity(),
		}, 16, fsmeta.DirSink{
			Budget:    budget,
			OnEntries: func([]fsmeta.Entry) error { return nil },
		})
		if !errors.Is(err, fsmeta.ErrBudgetExceeded) {
			t.Fatalf("err = %v, want fsmeta.ErrBudgetExceeded", err)
		}
		used, peak, underRun := budget.snapshot()
		if used != 0 || underRun || peak > budget.limit {
			t.Fatalf("budget state: used=%d peak=%d underRun=%v", used, peak, underRun)
		}
		_ = worker.Close()
		_ = anchor.Close()
		assertNoFDsUnder(t, root)
	})

	t.Run("tight batch budget flushes early instead of exceeding ceiling", func(t *testing.T) {
		src := NewSource()
		anchor, worker := openRootPair(t, src)
		defer anchor.Close()
		defer worker.Close()

		// Just enough for displayPath + 32 KiB getdents buf + names chunk + a few entries,
		// forcing batchEmitter to shrink/flush rather than exceeding limit.
		budget := &trackingBudget{limit: getdentsBufSize + 4096}
		var count int
		_, err := src.ReadDir(context.Background(), worker, fsmeta.DirTask{
			ExpectedIdentity: anchor.FileIdentity(),
			ExpectedMount:    anchor.MountIdentity(),
		}, 1024, fsmeta.DirSink{
			Budget: budget,
			OnEntries: func(entries []fsmeta.Entry) error {
				count += len(entries)
				return nil
			},
		})
		if err != nil {
			t.Fatalf("ReadDir under tight batch budget: %v", err)
		}
		if count != 41 {
			t.Fatalf("count = %d, want 41", count)
		}
		used, peak, underRun := budget.snapshot()
		if used != 0 || underRun || peak > budget.limit {
			t.Fatalf("budget state: used=%d peak=%d underRun=%v limit=%d", used, peak, underRun, budget.limit)
		}
	})

	t.Run("callback error and panic release all transient reservations and FDs", func(t *testing.T) {
		for _, mode := range []string{"entries_err", "entries_panic", "subdir_err", "subdir_panic"} {
			t.Run(mode, func(t *testing.T) {
				src := NewSource()
				anchor, worker := openRootPair(t, src)
				defer anchor.Close()
				defer worker.Close()

				budget := &trackingBudget{limit: 1024 * 1024}
				var caught any
				var err error
				func() {
					defer func() { caught = recover() }()
					_, err = src.ReadDir(context.Background(), worker, fsmeta.DirTask{
						ExpectedIdentity: anchor.FileIdentity(),
						ExpectedMount:    anchor.MountIdentity(),
					}, 8, fsmeta.DirSink{
						Budget: budget,
						OnEntries: func([]fsmeta.Entry) error {
							if mode == "entries_err" {
								return errors.New("boom")
							}
							if mode == "entries_panic" {
								panic("entries panic")
							}
							return nil
						},
						OnSubdir: func(fsmeta.DirTask) error {
							if mode == "subdir_err" {
								return errors.New("subdir boom")
							}
							if mode == "subdir_panic" {
								panic("subdir panic")
							}
							return nil
						},
					})
				}()
				if strings.HasSuffix(mode, "_panic") && caught == nil {
					t.Fatal("expected panic")
				}
				if strings.HasSuffix(mode, "_err") && err == nil {
					t.Fatal("expected error")
				}
				used, _, underRun := budget.snapshot()
				if used != 0 || underRun {
					t.Fatalf("leaked budget on %s: used=%d underRun=%v", mode, used, underRun)
				}
			})
		}
		assertNoFDsUnder(t, root)
	})
}

type releaseHookBudget struct {
	inner     *trackingBudget
	onRelease func(n int64)
}

func (b *releaseHookBudget) Reserve(n int64) error {
	return b.inner.Reserve(n)
}

func (b *releaseHookBudget) Release(n int64) {
	b.inner.Release(n)
	if b.onRelease != nil {
		b.onRelease(n)
	}
}

// buildDeepRealDirTask constructs a real nested directory chain of the given
// depth using 255-byte component names and descriptor-relative syscalls,
// creates the requested files inside the leaf directory, and returns the real
// verified DirTask for that leaf directory along with its exact display path.
func buildDeepRealDirTask(
	t *testing.T,
	depth int,
	fileNames []string,
) (root string, leafTask fsmeta.DirTask, leafDisplayPath string) {
	t.Helper()
	root = t.TempDir()
	t.Cleanup(func() { removeDeepTree(root) })

	ops := rawOps{}
	curFD, err := syscall.Open(root, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	rootRec, err := ops.statx(curFD, "", atEmptyPath|atNoAutomount|atStatxSyncAsStat, statxRequestMask)
	if err != nil {
		_ = syscall.Close(curFD)
		t.Fatal(err)
	}
	rootMount, err := mountIdentityFromStatx(rootRec)
	if err != nil {
		_ = syscall.Close(curFD)
		t.Fatal(err)
	}

	var (
		node *fsmeta.DirNode
		b    strings.Builder
	)
	b.WriteString(root)
	for i := 0; i < depth; i++ {
		prefix := fmt.Sprintf("d%04d_", i)
		name := prefix + strings.Repeat("x", 255-len(prefix))
		if err := syscall.Mkdirat(curFD, name, 0o755); err != nil {
			_ = syscall.Close(curFD)
			t.Fatalf("Mkdirat depth %d: %v", i+1, err)
		}
		nextFD, err := syscall.Openat(curFD, name, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
		_ = syscall.Close(curFD)
		if err != nil {
			t.Fatalf("Openat depth %d: %v", i+1, err)
		}
		curFD = nextFD
		rec, err := ops.statx(curFD, "", atEmptyPath|atNoAutomount|atStatxSyncAsStat, statxRequestMask)
		if err != nil {
			_ = syscall.Close(curFD)
			t.Fatalf("statx depth %d: %v", i+1, err)
		}
		id := fileIdentityFromStatx(rec)
		node = fsmeta.NewChildNode(node, name, id)
		b.WriteByte('/')
		b.WriteString(name)
	}

	for _, fn := range fileNames {
		fd, err := syscall.Openat(curFD, fn, syscall.O_CREAT|syscall.O_WRONLY|syscall.O_EXCL|syscall.O_CLOEXEC, 0o644)
		if err != nil {
			_ = syscall.Close(curFD)
			t.Fatalf("create leaf file %q: %v", fn, err)
		}
		_, _ = syscall.Write(fd, []byte("ok"))
		_ = syscall.Close(fd)
	}
	_ = syscall.Close(curFD)

	leafTask = fsmeta.DirTask{
		Node:             node,
		ExpectedIdentity: node.ExpectedIdentity,
		ExpectedMount:    rootMount,
	}
	return root, leafTask, b.String()
}

// TestFA03RealLinuxFSTransientBudgetPaths exercises the production
// linuxfs.Source.ReadDir + batchEmitter + shared TransientBudget paths on real
// filesystem trees:
//   - 256 KiB soft-cap flush;
//   - single entry path exceeding 256 KiB (allowed within hard budget AND
//     rejected when hard budget cannot accommodate it);
//   - budget exhaustion while batches are active;
//   - cap=1 fallback success and cap=1 fallback failure;
//   - multiple concurrent workers contending for and exhausting one shared
//     transient budget.
func TestFA03RealLinuxFSTransientBudgetPaths(t *testing.T) {
	openRootPair := func(t *testing.T, src *Source, root string) (*RootAnchor, *WorkerRoot) {
		t.Helper()
		ctx := context.Background()
		anchor, err := src.OpenRoot(ctx, fsmeta.RootRequest{Path: root})
		if err != nil {
			t.Fatal(err)
		}
		worker, err := src.OpenWorkerRoot(ctx, anchor)
		if err != nil {
			_ = anchor.Close()
			t.Fatal(err)
		}
		return anchor, worker
	}

	t.Run("256 KiB soft-cap flushes batch early without entry loss or duplicates", func(t *testing.T) {
		const fileCount = 40
		names := make([]string, fileCount)
		for i := 0; i < fileCount; i++ {
			prefix := fmt.Sprintf("f_%03d_", i)
			names[i] = prefix + strings.Repeat("n", 200-len(prefix))
		}
		// Depth 40 * 256 bytes = ~10.2 KiB dir path -> 40 files * ~10.4 KiB = ~416 KiB > 256 KiB.
		root, leafTask, leafDisplay := buildDeepRealDirTask(t, 40, names)
		if int64(len(leafDisplay))*fileCount <= maxBatchTransientBytes {
			t.Fatalf("test setup error: aggregate path bytes %d <= %d", int64(len(leafDisplay))*fileCount, maxBatchTransientBytes)
		}

		src := NewSource()
		anchor, worker := openRootPair(t, src, root)
		defer func() {
			_ = worker.Close()
			_ = anchor.Close()
			assertNoFDsUnder(t, root)
		}()

		budget := &trackingBudget{limit: 16 * 1024 * 1024}
		var (
			batchSizes []int
			seen       = map[string]int{}
		)
		_, err := src.ReadDir(context.Background(), worker, leafTask, 1024, fsmeta.DirSink{
			Budget: budget,
			OnEntries: func(entries []fsmeta.Entry) error {
				batchSizes = append(batchSizes, len(entries))
				var batchPathBytes int64
				for _, e := range entries {
					seen[e.Path]++
					batchPathBytes += int64(len(e.Path))
				}
				if len(entries) > 1 && batchPathBytes+int64(cap(entries))*entryStructBytes > maxBatchTransientBytes {
					t.Errorf("multi-entry batch exceeded soft cap: len=%d pathBytes=%d capBytes=%d",
						len(entries), batchPathBytes, int64(cap(entries))*entryStructBytes)
				}
				return nil
			},
		})
		if err != nil {
			t.Fatalf("ReadDir: %v", err)
		}
		if len(batchSizes) < 2 {
			t.Fatalf("batchSizes = %v, want >= 2 flushes proving 256 KiB soft cap triggered before batchSize=1024", batchSizes)
		}
		if len(seen) != fileCount {
			t.Fatalf("unique entries = %d, want %d", len(seen), fileCount)
		}
		for p, c := range seen {
			if c != 1 {
				t.Fatalf("entry %q delivered %d times, want 1", p, c)
			}
		}
		used, peak, underRun := budget.snapshot()
		if used != 0 || underRun || peak <= maxBatchTransientBytes/2 || peak > budget.limit {
			t.Fatalf("budget state: used=%d peak=%d underRun=%v limit=%d", used, peak, underRun, budget.limit)
		}
	})

	t.Run("single entry path exceeding 256 KiB respects shared hard budget", func(t *testing.T) {
		// Note: scan.Run enforces maxDirectoryDepth=512 (so max Linux path under
		// scan.Run is <= ~135 KiB < 256 KiB). Calling production linuxfs.Source.ReadDir
		// directly on a real depth-1050 directory exercises a genuine >256 KiB
		// (~269 KiB) entry path on disk.
		fileNames := []string{"big_a.dat", "big_b.dat"}
		root, leafTask, leafDisplay := buildDeepRealDirTask(t, 1050, fileNames)
		if int64(len(leafDisplay)) <= maxBatchTransientBytes {
			t.Fatalf("test setup error: leafDisplay len=%d, want > %d", len(leafDisplay), maxBatchTransientBytes)
		}

		t.Run("allowed when hard budget accommodates single >256 KiB path", func(t *testing.T) {
			src := NewSource()
			anchor, worker := openRootPair(t, src, root)
			defer func() {
				_ = worker.Close()
				_ = anchor.Close()
				assertNoFDsUnder(t, root)
			}()

			budget := &trackingBudget{limit: 2 * 1024 * 1024}
			var (
				batchSizes []int
				seen       = map[string]int{}
			)
			_, err := src.ReadDir(context.Background(), worker, leafTask, 16, fsmeta.DirSink{
				Budget: budget,
				OnEntries: func(entries []fsmeta.Entry) error {
					batchSizes = append(batchSizes, len(entries))
					for _, e := range entries {
						if int64(len(e.Path)) <= maxBatchTransientBytes {
							t.Errorf("entry path len = %d, want > %d", len(e.Path), maxBatchTransientBytes)
						}
						seen[e.Path]++
					}
					return nil
				},
			})
			if err != nil {
				t.Fatalf("ReadDir: %v", err)
			}
			if len(batchSizes) != 2 || batchSizes[0] != 1 || batchSizes[1] != 1 {
				t.Fatalf("batchSizes = %v, want [1 1] (each >256 KiB entry flushed immediately)", batchSizes)
			}
			if len(seen) != 2 {
				t.Fatalf("unique entries = %d, want 2", len(seen))
			}
			for _, fn := range fileNames {
				want := leafDisplay + "/" + fn
				if seen[want] != 1 {
					t.Fatalf("missing or duplicate >256 KiB entry %q (count=%d)", want, seen[want])
				}
			}
			used, peak, underRun := budget.snapshot()
			if used != 0 || underRun || peak <= int64(len(leafDisplay))*2 || peak > budget.limit {
				t.Fatalf("budget state: used=%d peak=%d underRun=%v limit=%d", used, peak, underRun, budget.limit)
			}
		})

		t.Run("rejected when hard budget cannot fit >256 KiB path (no soft-cap bypass)", func(t *testing.T) {
			src := NewSource()
			anchor, worker := openRootPair(t, src, root)
			defer func() {
				_ = worker.Close()
				_ = anchor.Close()
				assertNoFDsUnder(t, root)
			}()

			// Enough for openTaskDir displayPath (~269 KiB) + getdentsBuf (32 KiB) +
			// small chunk (~100 B), but NOT enough to also allocate childDisplay (~269 KiB).
			tightLimit := int64(len(leafDisplay)) + getdentsBufSize + 64*1024
			budget := &trackingBudget{limit: tightLimit}
			var emitted int
			_, err := src.ReadDir(context.Background(), worker, leafTask, 16, fsmeta.DirSink{
				Budget: budget,
				OnEntries: func(entries []fsmeta.Entry) error {
					emitted += len(entries)
					return nil
				},
			})
			if !errors.Is(err, fsmeta.ErrBudgetExceeded) {
				t.Fatalf("err = %v, want fsmeta.ErrBudgetExceeded", err)
			}
			if emitted != 0 {
				t.Fatalf("emitted = %d, want 0", emitted)
			}
			used, peak, underRun := budget.snapshot()
			if used != 0 || underRun || peak > tightLimit {
				t.Fatalf("budget state: used=%d peak=%d underRun=%v limit=%d", used, peak, underRun, tightLimit)
			}
		})
	})

	t.Run("cap=1 fallback succeeds under tight headroom and fails cleanly when <120 bytes remain", func(t *testing.T) {
		const fileCount = 20
		root := t.TempDir()
		const fileNameLen = 8 // "f_00.txt"
		for i := 0; i < fileCount; i++ {
			writeTestFile(t, filepath.Join(root, fmt.Sprintf("f_%02d.txt", i)), "x", 0o644)
		}

		// Exact base reservations for this single-chunk directory:
		//   displayPath (len(root)) + getdentsBufSize + chunkBytes (20*(16+8))
		chunkBytes := int64(fileCount) * (stringHeaderBytes + fileNameLen)
		childPathBytes := int64(len(root)) + 1 + fileNameLen
		baseWithOneChild := int64(len(root)) + getdentsBufSize + chunkBytes + childPathBytes

		t.Run("cap=1 fallback succeeds and delivers every entry once", func(t *testing.T) {
			src := NewSource()
			anchor, worker := openRootPair(t, src, root)
			defer func() {
				_ = worker.Close()
				_ = anchor.Close()
				assertNoFDsUnder(t, root)
			}()

			// Leave 160 B after childPathBytes: fits cap=1 (120 B), rejects cap=32 (3840 B)
			// and rejects buffering a second entry (childPathBytes > 40 B).
			budget := &trackingBudget{limit: baseWithOneChild + 160}
			seen := map[string]int{}
			maxBatch := 0
			_, err := src.ReadDir(context.Background(), worker, fsmeta.DirTask{
				ExpectedIdentity: anchor.FileIdentity(),
				ExpectedMount:    anchor.MountIdentity(),
			}, 64, fsmeta.DirSink{
				Budget: budget,
				OnEntries: func(entries []fsmeta.Entry) error {
					if len(entries) > maxBatch {
						maxBatch = len(entries)
					}
					for _, e := range entries {
						seen[e.Path]++
					}
					return nil
				},
			})
			if err != nil {
				t.Fatalf("ReadDir under cap=1 fallback: %v", err)
			}
			if maxBatch != 1 {
				t.Fatalf("maxBatch = %d, want 1 (proving cap=1 fallback executed)", maxBatch)
			}
			if len(seen) != fileCount {
				t.Fatalf("unique entries = %d, want %d", len(seen), fileCount)
			}
			for p, c := range seen {
				if c != 1 {
					t.Fatalf("entry %q delivered %d times, want 1", p, c)
				}
			}
			used, peak, underRun := budget.snapshot()
			if used != 0 || underRun || peak > budget.limit {
				t.Fatalf("budget state: used=%d peak=%d underRun=%v limit=%d", used, peak, underRun, budget.limit)
			}
		})

		t.Run("cap=1 fallback failure returns ErrBudgetExceeded and releases pathBytes cleanly", func(t *testing.T) {
			src := NewSource()
			anchor, worker := openRootPair(t, src, root)
			defer func() {
				_ = worker.Close()
				_ = anchor.Close()
				assertNoFDsUnder(t, root)
			}()

			// Leave 60 B after childPathBytes: childPathBytes succeeds, then BOTH
			// cap=32 (3840 B) and cap=1 (120 B) fail inside batchEmitter.push.
			budget := &trackingBudget{limit: baseWithOneChild + 60}
			emitted := 0
			_, err := src.ReadDir(context.Background(), worker, fsmeta.DirTask{
				ExpectedIdentity: anchor.FileIdentity(),
				ExpectedMount:    anchor.MountIdentity(),
			}, 64, fsmeta.DirSink{
				Budget: budget,
				OnEntries: func(entries []fsmeta.Entry) error {
					emitted += len(entries)
					return nil
				},
			})
			if !errors.Is(err, fsmeta.ErrBudgetExceeded) {
				t.Fatalf("err = %v, want fsmeta.ErrBudgetExceeded", err)
			}
			if emitted != 0 {
				t.Fatalf("emitted = %d, want 0", emitted)
			}
			used, peak, underRun := budget.snapshot()
			if used != 0 || underRun || peak > budget.limit {
				t.Fatalf("budget state: used=%d peak=%d underRun=%v limit=%d", used, peak, underRun, budget.limit)
			}
		})
	})

	t.Run("budget exhaustion while active batch flushes releases all reservations cleanly", func(t *testing.T) {
		const fileCount = 40
		root := t.TempDir()
		const fileNameLen = 8 // "f_00.txt"
		for i := 0; i < fileCount; i++ {
			writeTestFile(t, filepath.Join(root, fmt.Sprintf("f_%02d.txt", i)), "x", 0o644)
		}

		src := NewSource()
		anchor, worker := openRootPair(t, src, root)
		defer func() {
			_ = worker.Close()
			_ = anchor.Close()
			assertNoFDsUnder(t, root)
		}()

		// Exact base overhead for this single-chunk directory:
		//   displayPath (len(root)) + getdentsBufSize + chunkBytes (40*(16+8))
		// Set limit so 32 entries buffer inside cap=32, entry 33 reserves
		// childPathBytes, and doubling to cap=64 (7680 B) fails and flushes the
		// 32-entry active batch. Right as that batch releases, a contending peer
		// reservation takes the freed space leaving <120 B so cap=1 retry fails
		// with ErrBudgetExceeded while releasing entry 33's pathBytes cleanly.
		chunkBytes := int64(fileCount) * (stringHeaderBytes + fileNameLen)
		childPathBytes := int64(len(root)) + 1 + fileNameLen
		base := int64(len(root)) + getdentsBufSize + chunkBytes
		batch32Bytes := 32*entryStructBytes + 32*childPathBytes
		// Fits base + 32-entry batch + entry 33's childPathBytes + 512 B headroom
		// (strictly less than nextCap=64 = 7680 B).
		limit := base + batch32Bytes + childPathBytes + 512

		inner := &trackingBudget{limit: limit}
		var (
			peerArmed    atomic.Bool
			peerReserved atomic.Int64
		)
		// contendBudget models another worker claiming freed budget immediately
		// after the active 32-entry batch releases from OnEntries.
		contendBudget := &releaseHookBudget{
			inner: inner,
			onRelease: func(n int64) {
				if n == batch32Bytes && peerArmed.CompareAndSwap(true, false) {
					// Leave strictly < 120 B (entryStructBytes) free so cap=1 fails.
					claim := batch32Bytes + 512 - 60
					if err := inner.Reserve(claim); err == nil {
						peerReserved.Store(claim)
					}
				}
			},
		}

		seen := map[string]int{}
		flushes := 0
		_, err := src.ReadDir(context.Background(), worker, fsmeta.DirTask{
			ExpectedIdentity: anchor.FileIdentity(),
			ExpectedMount:    anchor.MountIdentity(),
		}, 64, fsmeta.DirSink{
			Budget: contendBudget,
			OnEntries: func(entries []fsmeta.Entry) error {
				flushes++
				used, _, _ := inner.snapshot()
				if used <= base {
					t.Errorf("expected active batch reservation during OnEntries, used=%d base=%d", used, base)
				}
				for _, e := range entries {
					seen[e.Path]++
				}
				peerArmed.Store(true)
				return nil
			},
		})
		if held := peerReserved.Swap(0); held > 0 {
			inner.Release(held)
		}

		if !errors.Is(err, fsmeta.ErrBudgetExceeded) {
			t.Fatalf("err = %v, want fsmeta.ErrBudgetExceeded after active-batch flush", err)
		}
		if flushes != 1 || len(seen) != 32 {
			t.Fatalf("flushes=%d uniqueEntries=%d, want 1 flush of 32 buffered entries before exhaustion", flushes, len(seen))
		}
		for p, c := range seen {
			if c != 1 {
				t.Fatalf("entry %q delivered %d times, want 1", p, c)
			}
		}
		used, peak, underRun := inner.snapshot()
		if used != 0 || underRun || peak > limit {
			t.Fatalf("budget state: used=%d peak=%d underRun=%v limit=%d", used, peak, underRun, limit)
		}
	})

	t.Run("multiple real linuxfs workers contend for and exhaust one shared transient budget", func(t *testing.T) {
		const (
			workers        = 4
			filesPerWorker = 20
		)
		root := t.TempDir()
		for w := 0; w < workers; w++ {
			for f := 0; f < filesPerWorker; f++ {
				prefix := fmt.Sprintf("f_%02d_", f)
				name := prefix + strings.Repeat("k", 180-len(prefix))
				writeTestFile(t, filepath.Join(root, fmt.Sprintf("w%d", w), name), "payload", 0o644)
			}
		}

		src := NewSource()
		ctx := context.Background()
		anchor, err := src.OpenRoot(ctx, fsmeta.RootRequest{Path: root})
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			_ = anchor.Close()
			assertNoFDsUnder(t, root)
		}()

		discoverer, err := src.OpenWorkerRoot(ctx, anchor)
		if err != nil {
			t.Fatal(err)
		}
		var tasks []fsmeta.DirTask
		_, err = src.ReadDir(ctx, discoverer, fsmeta.DirTask{
			ExpectedIdentity: anchor.FileIdentity(),
			ExpectedMount:    anchor.MountIdentity(),
		}, 16, fsmeta.DirSink{
			OnSubdir: func(sub fsmeta.DirTask) error {
				tasks = append(tasks, sub)
				return nil
			},
		})
		_ = discoverer.Close()
		if err != nil || len(tasks) != workers {
			t.Fatalf("discover tasks: len=%d err=%v", len(tasks), err)
		}

		t.Run("tight shared budget completes across 4 real workers without loss or duplicates", func(t *testing.T) {
			// 4 real workers simultaneously need ~4 * (32 KiB + ~13 KiB of
			// display paths and batch storage) ≈ 180 KiB; set 192 KiB so all 4
			// can hold active batches concurrently while still constrained by
			// the shared budget. A callback barrier makes that overlap
			// deterministic instead of relying on goroutine scheduling.
			budget := &trackingBudget{limit: 192 * 1024}
			var (
				mu      sync.Mutex
				seen    = map[string]int{}
				errs    = make([]error, workers)
				wg      sync.WaitGroup
				entered sync.WaitGroup
				release = make(chan struct{})
			)
			entered.Add(workers)
			go func() {
				entered.Wait()
				close(release)
			}()
			for i := 0; i < workers; i++ {
				wg.Add(1)
				go func(idx int) {
					defer wg.Done()
					wr, openErr := src.OpenWorkerRoot(ctx, anchor)
					if openErr != nil {
						errs[idx] = openErr
						return
					}
					defer wr.Close()
					_, readErr := src.ReadDir(ctx, wr, tasks[idx], 32, fsmeta.DirSink{
						Budget: budget,
						OnEntries: func(entries []fsmeta.Entry) error {
							mu.Lock()
							for _, e := range entries {
								seen[e.Path]++
							}
							mu.Unlock()
							entered.Done()
							select {
							case <-release:
								return nil
							case <-time.After(5 * time.Second):
								return errors.New("timed out waiting for workers to overlap")
							}
						},
					})
					errs[idx] = readErr
				}(i)
			}
			wg.Wait()

			for i, e := range errs {
				if e != nil {
					t.Fatalf("worker %d failed: %v", i, e)
				}
			}
			if len(seen) != workers*filesPerWorker {
				t.Fatalf("unique entries = %d, want %d", len(seen), workers*filesPerWorker)
			}
			for p, c := range seen {
				if c != 1 {
					t.Fatalf("entry %q delivered %d times, want 1", p, c)
				}
			}
			used, peak, underRun := budget.snapshot()
			if used != 0 || underRun || peak > budget.limit || peak <= 2*getdentsBufSize {
				t.Fatalf("budget state: used=%d peak=%d underRun=%v limit=%d", used, peak, underRun, budget.limit)
			}
		})

		t.Run("4 real workers exhaust shared budget while active batches are held in OnEntries", func(t *testing.T) {
			// Limit of 96 KiB fits 2 real workers with active batches (~84 KiB),
			// while workers 3 & 4 contend and deterministically hit ErrBudgetExceeded.
			budget := &trackingBudget{limit: 96 * 1024}
			var (
				mu            sync.Mutex
				seen          = map[string]int{}
				errs          = make([]error, workers)
				inCallback    atomic.Int32
				exhaustedCh   = make(chan struct{})
				exhaustedOnce sync.Once
				wg            sync.WaitGroup
			)
			for i := 0; i < workers; i++ {
				wg.Add(1)
				go func(idx int) {
					defer wg.Done()
					wr, openErr := src.OpenWorkerRoot(ctx, anchor)
					if openErr != nil {
						errs[idx] = openErr
						return
					}
					defer wr.Close()
					_, readErr := src.ReadDir(ctx, wr, tasks[idx], 8, fsmeta.DirSink{
						Budget: budget,
						OnEntries: func(entries []fsmeta.Entry) error {
							mu.Lock()
							for _, e := range entries {
								seen[e.Path]++
							}
							mu.Unlock()
							// Hold active batch reservation in OnEntries until a contending
							// peer hits ErrBudgetExceeded (proving active-batch exhaustion).
							if inCallback.Add(1) <= 2 {
								<-exhaustedCh
							}
							return nil
						},
					})
					if errors.Is(readErr, fsmeta.ErrBudgetExceeded) {
						exhaustedOnce.Do(func() { close(exhaustedCh) })
					}
					errs[idx] = readErr
				}(i)
			}
			wg.Wait()

			var budgetErrors int
			for i, e := range errs {
				if e == nil {
					continue
				}
				if errors.Is(e, fsmeta.ErrBudgetExceeded) {
					budgetErrors++
					continue
				}
				t.Fatalf("worker %d unexpected err: %v", i, e)
			}
			if budgetErrors == 0 {
				t.Fatal("expected at least one worker to hit fsmeta.ErrBudgetExceeded under shared 96 KiB limit")
			}
			for p, c := range seen {
				if c != 1 {
					t.Fatalf("entry %q delivered %d times, want 1", p, c)
				}
			}
			used, peak, underRun := budget.snapshot()
			if used != 0 || underRun || peak > budget.limit {
				t.Fatalf("budget state: used=%d peak=%d underRun=%v limit=%d", used, peak, underRun, budget.limit)
			}
		})
	})
}

func TestSizesFromStatxAvailabilityAndSafety(t *testing.T) {
	t.Run("non-regular entries report zero sizes and no unavailable flag", func(t *testing.T) {
		size, allocated, unavailable, err := sizesFromStatx(statxRecord{
			Mask:   statxBasicStats,
			Size:   12345,
			Blocks: 8,
		}, fsmeta.EntryKindDirectory)
		if err != nil || size != 0 || allocated != 0 || unavailable {
			t.Fatalf("directory sizes = (%d, %d, %v, %v), want zero/available/nil", size, allocated, unavailable, err)
		}
	})

	t.Run("regular file with size and blocks masks reports exact values", func(t *testing.T) {
		size, allocated, unavailable, err := sizesFromStatx(statxRecord{
			Mask:   statxSize | statxBlocks,
			Size:   12345,
			Blocks: 8,
		}, fsmeta.EntryKindRegular)
		if err != nil || size != 12345 || allocated != 4096 || unavailable {
			t.Fatalf("regular sizes = (%d, %d, %v, %v), want 12345/4096/false/nil", size, allocated, unavailable, err)
		}
	})

	t.Run("regular file with known zero blocks remains available", func(t *testing.T) {
		size, allocated, unavailable, err := sizesFromStatx(statxRecord{
			Mask:   statxSize | statxBlocks,
			Size:   1024,
			Blocks: 0,
		}, fsmeta.EntryKindRegular)
		if err != nil || size != 1024 || allocated != 0 || unavailable {
			t.Fatalf("known zero blocks = (%d, %d, %v, %v), want 1024/0/false/nil", size, allocated, unavailable, err)
		}
	})

	t.Run("missing blocks mask marks allocation unavailable rather than zero", func(t *testing.T) {
		size, allocated, unavailable, err := sizesFromStatx(statxRecord{
			Mask:   statxSize,
			Size:   1024,
			Blocks: 8,
		}, fsmeta.EntryKindRegular)
		if err != nil || size != 1024 || allocated != 0 || !unavailable {
			t.Fatalf("missing blocks = (%d, %d, %v, %v), want 1024/0/true/nil", size, allocated, unavailable, err)
		}
	})

	t.Run("blocks overflow fails closed", func(t *testing.T) {
		_, _, _, err := sizesFromStatx(statxRecord{
			Mask:   statxSize | statxBlocks,
			Blocks: math.MaxInt64/statxBlockBytes + 1,
		}, fsmeta.EntryKindRegular)
		assertErrorIs(t, err, ErrSafetyViolation)
	})

	t.Run("size overflow fails closed", func(t *testing.T) {
		_, _, _, err := sizesFromStatx(statxRecord{
			Mask:   statxSize | statxBlocks,
			Size:   math.MaxInt64 + 1,
			Blocks: 8,
		}, fsmeta.EntryKindRegular)
		assertErrorIs(t, err, ErrSafetyViolation)
	})
}
