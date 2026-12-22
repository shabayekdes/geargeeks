//go:build linux && amd64

package linuxfs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/shabayekdes/geargeeks/internal/storage/fsmeta"
)

type fakeVolFD struct {
	kind       string // "mountinfo", "mountdir", "sysdir", "sysattr"
	path       string
	mountPoint string
	data       []byte
	offset     int
	statfs     syscall.Statfs_t
	statxFn    func(mask uint32) (statxRecord, error)
}

type fakeVolumeKernelOps struct {
	mu           sync.Mutex
	pid          int
	nextFD       int
	openFDs      map[int]*fakeVolFD
	openedPaths  []string
	mountInfo    []byte
	mountInfoFS  int64
	mounts       map[string]fakeMountTarget
	sysfsMagic   int64
	sysfsAttrs   map[string]string
	maxOpenFDs   int
	mountInfoErr error
}

type fakeMountTarget struct {
	openErr   error
	statxFn   func(mask uint32) (statxRecord, error)
	statfs    syscall.Statfs_t
	statfsErr error
}

func newFakeVolumeKernelOps(mountInfo string) *fakeVolumeKernelOps {
	return &fakeVolumeKernelOps{
		pid:         4242,
		nextFD:      100,
		openFDs:     make(map[int]*fakeVolFD),
		mountInfo:   []byte(mountInfo),
		mountInfoFS: procSuperMagic,
		mounts:      make(map[string]fakeMountTarget),
		sysfsMagic:  sysfsMagic,
		sysfsAttrs:  make(map[string]string),
	}
}

func (f *fakeVolumeKernelOps) getpid() int { return f.pid }

func (f *fakeVolumeKernelOps) openat2(dirfd int, target string, how openHow) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.openedPaths = append(f.openedPaths, target)

	if dirfd == atFDCWD && target == fmt.Sprintf("/proc/%d/mountinfo", f.pid) {
		if f.mountInfoErr != nil {
			return -1, f.mountInfoErr
		}
		return f.allocFD(&fakeVolFD{
			kind:   "mountinfo",
			path:   target,
			data:   f.mountInfo,
			statfs: syscall.Statfs_t{Type: f.mountInfoFS},
		}), nil
	}

	if dirfd == atFDCWD && target == "/sys" {
		if f.sysfsMagic == 0 {
			return -1, syscall.ENOENT
		}
		return f.allocFD(&fakeVolFD{
			kind:   "sysdir",
			path:   "/sys",
			statfs: syscall.Statfs_t{Type: f.sysfsMagic},
		}), nil
	}

	if dirfd != atFDCWD {
		parent, ok := f.openFDs[dirfd]
		if !ok || parent.kind != "sysdir" {
			return -1, syscall.EBADF
		}
		if how.Resolve != sysfsResolveFlags {
			return -1, syscall.EINVAL
		}
		val, exists := f.sysfsAttrs[target]
		if !exists {
			return -1, syscall.ENOENT
		}
		return f.allocFD(&fakeVolFD{
			kind:   "sysattr",
			path:   target,
			data:   []byte(val),
			statfs: syscall.Statfs_t{Type: f.sysfsMagic},
		}), nil
	}

	mt, ok := f.mounts[target]
	if !ok {
		return -1, syscall.ENOENT
	}
	if mt.openErr != nil {
		return -1, mt.openErr
	}
	return f.allocFD(&fakeVolFD{
		kind:       "mountdir",
		path:       target,
		mountPoint: target,
		statfs:     mt.statfs,
		statxFn:    mt.statxFn,
	}), nil
}

func (f *fakeVolumeKernelOps) allocFD(entry *fakeVolFD) int {
	fd := f.nextFD
	f.nextFD++
	f.openFDs[fd] = entry
	if len(f.openFDs) > f.maxOpenFDs {
		f.maxOpenFDs = len(f.openFDs)
	}
	return fd
}

func (f *fakeVolumeKernelOps) read(fd int, buf []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	entry, ok := f.openFDs[fd]
	if !ok {
		return 0, syscall.EBADF
	}
	if entry.offset >= len(entry.data) {
		return 0, nil
	}
	n := copy(buf, entry.data[entry.offset:])
	entry.offset += n
	return n, nil
}

func (f *fakeVolumeKernelOps) statx(dirfd int, _ string, _ int, mask uint32) (statxRecord, error) {
	f.mu.Lock()
	entry, ok := f.openFDs[dirfd]
	f.mu.Unlock()
	if !ok {
		return statxRecord{}, syscall.EBADF
	}
	if entry.statxFn == nil {
		return statxRecord{}, syscall.ENOSYS
	}
	return entry.statxFn(mask)
}

func (f *fakeVolumeKernelOps) fstatfs(fd int) (syscall.Statfs_t, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	entry, ok := f.openFDs[fd]
	if !ok {
		return syscall.Statfs_t{}, syscall.EBADF
	}
	if entry.kind == "mountdir" {
		if mt, ok := f.mounts[entry.mountPoint]; ok && mt.statfsErr != nil {
			return syscall.Statfs_t{}, mt.statfsErr
		}
	}
	return entry.statfs, nil
}

func (f *fakeVolumeKernelOps) close(fd int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.openFDs[fd]; !ok {
		return syscall.EBADF
	}
	delete(f.openFDs, fd)
	return nil
}

func TestVolumeSourceKernelMountIDCompatibilityUniqueAndLegacy(t *testing.T) {
	mountInfo := strings.Join([]string{
		`28 1 259:2 / / rw,relatime - ext4 /dev/nvme0n1p2 rw`,
		`35 28 8:1 / /mnt/legacy rw - ext4 /dev/sda1 rw`,
		`40 28 8:2 / /mnt/mismatch rw - ext4 /dev/sdb1 rw`,
		`45 28 8:3 / /mnt/nomntid rw - ext4 /dev/sdc1 rw`,
		`50 28 0:99 / /mnt/nas rw - nfs4 nas.internal:/exports/data rw`,
		`51 28 7:0 / /snap/core/1 ro - squashfs /dev/loop0 ro`,
	}, "\n") + "\n"

	ops := newFakeVolumeKernelOps(mountInfo)

	// Linux 6.8+ kernel: returns 64-bit STATX_MNT_ID_UNIQUE when requested with
	// statxRequestMask, and legacy 32-bit STATX_MNT_ID (28) when requested with
	// statxMntID only.
	ops.mounts["/"] = fakeMountTarget{
		statxFn: func(mask uint32) (statxRecord, error) {
			if mask&statxMntIDUnique != 0 {
				return statxRecord{
					Mask:    statxBasicStats | statxMntIDUnique,
					Mode:    syscall.S_IFDIR | 0o755,
					Inode:   2,
					MountID: 0x1000000000000028, // 64-bit unique ID != 28!
				}, nil
			}
			if mask == statxMntID {
				return statxRecord{
					Mask:    statxMntID,
					MountID: 28, // matches mountinfo ID 28
				}, nil
			}
			return statxRecord{}, syscall.EINVAL
		},
		statfs: syscall.Statfs_t{
			Frsize: 4096, Blocks: 1000, Bfree: 500, Bavail: 450,
			Files: 10000, Ffree: 9000, Flags: 0,
		},
	}

	// Linux 5.8-6.7 kernel: no STATX_MNT_ID_UNIQUE, returns legacy STATX_MNT_ID directly.
	ops.mounts["/mnt/legacy"] = fakeMountTarget{
		statxFn: func(_ uint32) (statxRecord, error) {
			return statxRecord{
				Mask:    statxBasicStats | statxMntID,
				Mode:    syscall.S_IFDIR | 0o755,
				Inode:   2,
				MountID: 35,
			}, nil
		},
		statfs: syscall.Statfs_t{
			Bsize: 4096, Frsize: 0, Blocks: 500, Bfree: 200, Bavail: 200,
			Files: 0, Ffree: 0, Flags: stRdonlyFlag,
		},
	}

	// Concurrent unmount/overmount race: mountinfo said 40, statx legacy says 999.
	ops.mounts["/mnt/mismatch"] = fakeMountTarget{
		statxFn: func(mask uint32) (statxRecord, error) {
			if mask&statxMntIDUnique != 0 {
				return statxRecord{
					Mask:    statxBasicStats | statxMntIDUnique,
					Mode:    syscall.S_IFDIR | 0o755,
					MountID: 0x2000000000000999,
				}, nil
			}
			return statxRecord{Mask: statxMntID, MountID: 999}, nil
		},
		statfs: syscall.Statfs_t{Frsize: 4096, Blocks: 100},
	}

	// Missing statx mount identity: must fail closed (never fall back to st_dev).
	ops.mounts["/mnt/nomntid"] = fakeMountTarget{
		statxFn: func(_ uint32) (statxRecord, error) {
			return statxRecord{
				Mask:     statxBasicStats,
				Mode:     syscall.S_IFDIR | 0o755,
				DevMajor: 8,
				DevMinor: 3,
				MountID:  0,
			}, nil
		},
		statfs: syscall.Statfs_t{Frsize: 4096, Blocks: 100},
	}

	// Sysfs removable attributes: partition 8:1 falls back to ../removable = 1; 259:2 = 0
	ops.sysfsAttrs["dev/block/259:2/removable"] = "0\n"
	ops.sysfsAttrs["dev/block/8:1/../removable"] = "1\n"

	src := &VolumeSource{ops: ops}
	snap, err := src.ListMounts(context.Background())
	if err != nil {
		t.Fatalf("ListMounts error: %v", err)
	}
	if len(ops.openFDs) != 0 {
		t.Fatalf("leaked FDs: %d", len(ops.openFDs))
	}
	if ops.maxOpenFDs > 2 {
		t.Fatalf("maxOpenFDs = %d, want <= 2", ops.maxOpenFDs)
	}

	// Ensure network & snap mounts were NEVER opened.
	for _, p := range ops.openedPaths {
		if p == "/mnt/nas" || p == "/snap/core/1" {
			t.Fatalf("mount %q must never be opened/probed", p)
		}
	}

	byMP := map[string]fsmeta.MountObservation{}
	for _, e := range snap.Entries {
		byMP[e.MountPoint] = e
	}

	root := byMP["/"]
	if !root.Accessible || root.VerifiedMount.Kind != fsmeta.MountIDUnique || root.VerifiedMount.Value != 0x1000000000000028 {
		t.Fatalf("root verification wrong: %+v", root)
	}
	if root.Removable != fsmeta.TriStateNo || !root.Stats.Available || !root.Stats.InodesAvailable {
		t.Fatalf("root stats/removable wrong: %+v", root)
	}

	legacy := byMP["/mnt/legacy"]
	if !legacy.Accessible || legacy.VerifiedMount.Kind != fsmeta.MountIDBasic || legacy.VerifiedMount.Value != 35 {
		t.Fatalf("legacy verification wrong: %+v", legacy)
	}
	if legacy.Removable != fsmeta.TriStateYes || legacy.Stats.ReadOnlyFlag != fsmeta.TriStateYes || legacy.Stats.InodesAvailable {
		t.Fatalf("legacy stats/removable wrong: %+v", legacy)
	}

	mismatch := byMP["/mnt/mismatch"]
	if mismatch.Accessible || mismatch.ProbeIssue != fsmeta.IssueNotFound {
		t.Fatalf("mount-ID mismatch must mark inaccessible/not_found: %+v", mismatch)
	}

	noMntID := byMP["/mnt/nomntid"]
	if noMntID.Accessible || noMntID.ProbeIssue != fsmeta.IssueUnsupported || noMntID.VerifiedMount.Kind != fsmeta.MountIDNone {
		t.Fatalf("missing statx mount ID must fail closed: %+v", noMntID)
	}
}

func TestVolumeSourceRejectsFakeProcfsAndOversizedMountInfo(t *testing.T) {
	ops := newFakeVolumeKernelOps(`28 1 259:2 / / rw - ext4 /dev/nvme0n1p2 rw` + "\n")
	ops.mountInfoFS = 0xef53 // ext4 instead of PROC_SUPER_MAGIC
	src := &VolumeSource{ops: ops}
	if _, err := src.ListMounts(context.Background()); !errors.Is(err, ErrSafetyViolation) {
		t.Fatalf("fake procfs err = %v, want ErrSafetyViolation", err)
	}
	if len(ops.openFDs) != 0 {
		t.Fatalf("leaked FDs after fake procfs rejection: %d", len(ops.openFDs))
	}

	huge := strings.Repeat("a", maxMountInfoBytes+10)
	opsHuge := newFakeVolumeKernelOps(huge)
	srcHuge := &VolumeSource{ops: opsHuge}
	if _, err := srcHuge.ListMounts(context.Background()); !errors.Is(err, ErrResourceLimit) {
		t.Fatalf("oversized mountinfo err = %v, want ErrResourceLimit", err)
	}
	if len(opsHuge.openFDs) != 0 {
		t.Fatalf("leaked FDs after oversized mountinfo: %d", len(opsHuge.openFDs))
	}
}

func TestClassifyProbeErrnoPreservesFailClosedClasses(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want fsmeta.IssueKind
	}{
		{name: "ENOENT not found", err: syscall.ENOENT, want: fsmeta.IssueNotFound},
		{name: "ENOTDIR not found", err: syscall.ENOTDIR, want: fsmeta.IssueNotFound},
		{name: "ELOOP unsupported", err: syscall.ELOOP, want: fsmeta.IssueUnsupported},
		{name: "EXDEV unsupported", err: syscall.EXDEV, want: fsmeta.IssueUnsupported},
		{name: "ENOSYS unsupported", err: syscall.ENOSYS, want: fsmeta.IssueUnsupported},
		{name: "EACCES permission denied", err: syscall.EACCES, want: fsmeta.IssuePermissionDenied},
		{name: "EMFILE resource limit", err: syscall.EMFILE, want: fsmeta.IssueResourceLimit},
		{name: "EIO I/O", err: syscall.EIO, want: fsmeta.IssueIO},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyProbeErrno(tc.err); got != tc.want {
				t.Fatalf("classifyProbeErrno(%v) = %q, want %q", tc.err, got, tc.want)
			}
		})
	}
}

func TestVolumeSourceRejectsAutomountTriggerDescriptor(t *testing.T) {
	mountInfo := `60 1 8:4 / /mnt/automount rw - ext4 /dev/sdd1 rw` + "\n"
	ops := newFakeVolumeKernelOps(mountInfo)
	ops.mounts["/mnt/automount"] = fakeMountTarget{
		statxFn: func(mask uint32) (statxRecord, error) {
			if mask&statxMntIDUnique != 0 {
				return statxRecord{
					Mask:           statxBasicStats | statxMntIDUnique,
					Mode:           syscall.S_IFDIR | 0o755,
					MountID:        0x1000000000000060,
					Attributes:     statxAttrAutomount,
					AttributesMask: statxAttrAutomount,
				}, nil
			}
			// Return a valid legacy mount identity so removal of the automount
			// trigger check would incorrectly make this volume accessible.
			return statxRecord{
				Mask:    statxBasicStats | statxMntID,
				Mode:    syscall.S_IFDIR | 0o755,
				MountID: 60,
			}, nil
		},
		statfs: syscall.Statfs_t{
			Frsize: 4096, Blocks: 100, Bfree: 50, Bavail: 40,
		},
	}

	src := &VolumeSource{ops: ops}
	snap, err := src.ListMounts(context.Background())
	if err != nil {
		t.Fatalf("ListMounts error: %v", err)
	}
	if len(ops.openFDs) != 0 {
		t.Fatalf("leaked FDs after automount rejection: %d", len(ops.openFDs))
	}
	if ops.maxOpenFDs > 2 {
		t.Fatalf("maxOpenFDs = %d, want <= 2", ops.maxOpenFDs)
	}
	if len(snap.Entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(snap.Entries))
	}
	entry := snap.Entries[0]
	if entry.Accessible || entry.ProbeIssue != fsmeta.IssueUnsupported || entry.VerifiedMount.Kind != fsmeta.MountIDNone {
		t.Fatalf("automount trigger must fail closed as unsupported: %+v", entry)
	}
}

func TestVolumeSourcePermissionDeniedAndDisappearedMountIsolateFaults(t *testing.T) {
	mountInfo := strings.Join([]string{
		`10 1 8:1 / /mnt/denied rw - ext4 /dev/sda1 rw`,
		`11 1 8:2 / /mnt/vanished rw - ext4 /dev/sdb1 rw`,
		`12 1 8:3 / /mnt/symlink rw - ext4 /dev/sdc1 rw`,
		`13 1 8:4 / /mnt/ok rw - ext4 /dev/sdd1 rw`,
	}, "\n") + "\n"

	ops := newFakeVolumeKernelOps(mountInfo)
	ops.mounts["/mnt/denied"] = fakeMountTarget{openErr: syscall.EACCES}
	ops.mounts["/mnt/vanished"] = fakeMountTarget{openErr: syscall.ENOENT}
	ops.mounts["/mnt/symlink"] = fakeMountTarget{openErr: syscall.ELOOP}
	ops.mounts["/mnt/ok"] = fakeMountTarget{
		statxFn: func(_ uint32) (statxRecord, error) {
			return statxRecord{Mask: statxBasicStats | statxMntID, Mode: syscall.S_IFDIR | 0o755, MountID: 13}, nil
		},
		statfs: syscall.Statfs_t{Frsize: 4096, Blocks: 100, Bfree: 50, Bavail: 40},
	}

	src := &VolumeSource{ops: ops}
	snap, err := src.ListMounts(context.Background())
	if err != nil {
		t.Fatalf("ListMounts error: %v", err)
	}
	if len(ops.openFDs) != 0 {
		t.Fatalf("leaked FDs: %d", len(ops.openFDs))
	}
	if ops.maxOpenFDs > 2 {
		t.Fatalf("maxOpenFDs = %d, want <= 2", ops.maxOpenFDs)
	}

	byMP := map[string]fsmeta.MountObservation{}
	for _, e := range snap.Entries {
		byMP[e.MountPoint] = e
	}
	if byMP["/mnt/denied"].Accessible || byMP["/mnt/denied"].ProbeIssue != fsmeta.IssuePermissionDenied {
		t.Fatalf("denied mount = %+v", byMP["/mnt/denied"])
	}
	if byMP["/mnt/vanished"].Accessible || byMP["/mnt/vanished"].ProbeIssue != fsmeta.IssueNotFound {
		t.Fatalf("vanished mount = %+v", byMP["/mnt/vanished"])
	}
	if byMP["/mnt/symlink"].Accessible || byMP["/mnt/symlink"].ProbeIssue != fsmeta.IssueUnsupported {
		t.Fatalf("symlink mount = %+v", byMP["/mnt/symlink"])
	}
	if !byMP["/mnt/ok"].Accessible || !byMP["/mnt/ok"].Stats.Available {
		t.Fatalf("healthy sibling mount failed: %+v", byMP["/mnt/ok"])
	}
}

func TestRealLinuxVolumeDiscoveryLiveHostZeroFDLeak(t *testing.T) {
	beforeFDs := countOpenProcFDs(t)

	src := NewVolumeSource()
	snap, err := src.ListMounts(context.Background())
	if err != nil {
		t.Fatalf("real ListMounts error: %v", err)
	}

	afterFDs := countOpenProcFDs(t)
	if afterFDs != beforeFDs {
		t.Fatalf("open FDs changed across ListMounts: before=%d after=%d", beforeFDs, afterFDs)
	}
	if len(snap.Entries) == 0 {
		t.Fatal("expected at least one mount entry on live Linux host")
	}

	var foundRoot bool
	for _, e := range snap.Entries {
		if e.MountPoint == "/" {
			foundRoot = true
			if !e.Accessible {
				t.Fatalf("root mount '/' not accessible: issue=%q", e.ProbeIssue)
			}
			if !e.VerifiedMount.Available() || (e.VerifiedMount.Kind != fsmeta.MountIDUnique && e.VerifiedMount.Kind != fsmeta.MountIDBasic) {
				t.Fatalf("root mount lacked trustworthy statx mount ID: %+v", e.VerifiedMount)
			}
			if !e.Stats.Available || e.Stats.BlockSize == 0 || e.Stats.TotalBlocks == 0 {
				t.Fatalf("root mount stats invalid: %+v", e.Stats)
			}
		}
	}
	if !foundRoot {
		t.Fatal("root mount '/' not found in real ListMounts output")
	}
}

func countOpenProcFDs(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatalf("read /proc/self/fd: %v", err)
	}
	return len(entries)
}

func TestVolumeDiscoveryRealBindAndReadOnlyMountNamespace(t *testing.T) {
	if os.Getenv("GEARGEEKS_REAL_VOL_MOUNT_CHILD") == "1" {
		runRealVolumeMountChild(t)
		return
	}

	unshareBin, err := exec.LookPath("unshare")
	if err != nil {
		t.Skipf("unshare unavailable: %v", err)
	}
	mountBin, err := exec.LookPath("mount")
	if err != nil {
		t.Skipf("mount binary unavailable: %v", err)
	}

	// Use a writable directory on a real (non-tmpfs) filesystem such as /var/tmp
	// so the bind mount inherits a real local filesystem (e.g., ext4) rather than
	// /tmp's pseudo tmpfs (which is intentionally excluded from probing).
	baseDir := "/var/tmp"
	var baseStat syscall.Statfs_t
	if err := syscall.Statfs(baseDir, &baseStat); err != nil || baseStat.Type == 0x01021994 /* TMPFS_MAGIC */ {
		cwd, cwdErr := os.Getwd()
		if cwdErr != nil {
			t.Skipf("no non-tmpfs writable base dir available: %v", err)
		}
		baseDir = cwd
	}
	tmpDir, err := os.MkdirTemp(baseDir, "geargeeks-real-vol-mount-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmpDir) })

	srcDir := filepath.Join(tmpDir, "src")
	bindDir := filepath.Join(tmpDir, "bind-ro")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(bindDir, 0o755); err != nil {
		t.Fatal(err)
	}

	testBin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	script := fmt.Sprintf(
		"%q --bind %q %q && %q -o remount,bind,ro %q && exec %q -test.run=^TestVolumeDiscoveryRealBindAndReadOnlyMountNamespace$ -test.v",
		mountBin, srcDir, bindDir, mountBin, bindDir, testBin,
	)
	cmd := exec.Command(unshareBin, "-U", "-r", "-m", "/bin/sh", "-c", script)
	cmd.Env = append(os.Environ(),
		"GEARGEEKS_REAL_VOL_MOUNT_CHILD=1",
		"GEARGEEKS_REAL_VOL_BIND_DIR="+bindDir,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		lower := strings.ToLower(string(out))
		if strings.Contains(lower, "operation not permitted") || strings.Contains(lower, "permission denied") {
			t.Skipf("unprivileged mount namespace unavailable on host: %v\n%s", err, out)
		}
		t.Fatalf("real mount-namespace volume discovery test failed: %v\n%s", err, out)
	}
}

func runRealVolumeMountChild(t *testing.T) {
	bindDir := os.Getenv("GEARGEEKS_REAL_VOL_BIND_DIR")
	if bindDir == "" {
		t.Fatal("missing GEARGEEKS_REAL_VOL_BIND_DIR")
	}

	src := NewVolumeSource()
	snap, err := src.ListMounts(context.Background())
	if err != nil {
		t.Fatalf("ListMounts in mount namespace failed: %v", err)
	}

	var found *fsmeta.MountObservation
	for i := range snap.Entries {
		if snap.Entries[i].MountPoint == bindDir {
			found = &snap.Entries[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("bind mount %q not discovered in mount namespace", bindDir)
	}
	if !found.Accessible {
		t.Fatalf("bind mount %q not accessible: issue=%q", bindDir, found.ProbeIssue)
	}
	if !found.VerifiedMount.Available() {
		t.Fatalf("bind mount %q missing verified statx mount ID: %+v", bindDir, found.VerifiedMount)
	}
	if found.MountOptionsRO != fsmeta.TriStateYes && found.Stats.ReadOnlyFlag != fsmeta.TriStateYes {
		t.Fatalf("read-only bind mount %q not detected as read-only: opts=%q statfs=%q",
			bindDir, found.MountOptionsRO, found.Stats.ReadOnlyFlag)
	}
}
