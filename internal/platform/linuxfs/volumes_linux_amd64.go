//go:build linux && amd64

package linuxfs

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"syscall"

	"github.com/shabayekdes/geargeeks/internal/storage/fsmeta"
)

const (
	// Linux filesystem superblock magic constants (uapi/linux/magic.h).
	procSuperMagic int64 = 0x9fa0
	sysfsMagic     int64 = 0x62656572

	// ST_RDONLY flag bit in Linux struct statfs.f_flags.
	stRdonlyFlag int64 = 0x0001

	// Hard resource ceilings for bounded read-only volume discovery.
	maxMountInfoBytes   = 1 * 1024 * 1024
	maxMountInfoEntries = 1024
	maxSysfsReadBytes   = 64

	// Descriptor open flags for read-only metadata inspection.
	procFileOpenFlags uint64 = syscall.O_RDONLY | syscall.O_CLOEXEC | syscall.O_NOFOLLOW | syscall.O_NOCTTY | syscall.O_NONBLOCK
	sysfsFileFlags    uint64 = syscall.O_RDONLY | syscall.O_CLOEXEC | syscall.O_NOFOLLOW | syscall.O_NOCTTY | syscall.O_NONBLOCK
	probeDirOpenFlags uint64 = syscall.O_RDONLY | syscall.O_DIRECTORY | syscall.O_CLOEXEC | syscall.O_NOFOLLOW | syscall.O_NOCTTY | syscall.O_NONBLOCK
	sysfsResolveFlags uint64 = resolveBeneath | resolveNoMagiclinks | resolveNoXdev
)

type volumeKernelOps interface {
	getpid() int
	openat2(dirfd int, path string, how openHow) (int, error)
	read(fd int, buf []byte) (int, error)
	statx(dirfd int, path string, flags int, mask uint32) (statxRecord, error)
	fstatfs(fd int) (syscall.Statfs_t, error)
	close(fd int) error
}

type rawVolumeOps struct {
	rawOps
}

func (rawVolumeOps) getpid() int {
	return syscall.Getpid()
}

func (rawVolumeOps) read(fd int, buf []byte) (int, error) {
	return syscall.Read(fd, buf)
}

func (rawVolumeOps) fstatfs(fd int) (syscall.Statfs_t, error) {
	var st syscall.Statfs_t
	if err := syscall.Fstatfs(fd, &st); err != nil {
		return syscall.Statfs_t{}, err
	}
	return st, nil
}

// VolumeSource is the read-only Linux amd64 volume discovery adapter.
// It satisfies internal/storage/volume.Source structurally without importing
// any domain package other than internal/storage/fsmeta.
type VolumeSource struct {
	ops volumeKernelOps
}

// NewVolumeSource creates a Linux volume discovery adapter backed by direct
// read-only kernel syscalls (openat2, statx, fstatfs, read).
func NewVolumeSource() *VolumeSource {
	return &VolumeSource{ops: rawVolumeOps{}}
}

func (s *VolumeSource) kernel() volumeKernelOps {
	if s != nil && s.ops != nil {
		return s.ops
	}
	return rawVolumeOps{}
}

// ListMounts reads /proc/<pid>/mountinfo bounded to 1 MiB, deduplicates
// stacked overmounts, skips probing network/pseudo/snap-loop mounts, and
// inspects each candidate local mount using descriptor-relative openat2 +
// statx mount-identity verification + fstatfs (holding at most one mount FD
// open at a time).
func (s *VolumeSource) ListMounts(ctx context.Context) (fsmeta.MountSnapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return fsmeta.MountSnapshot{}, err
	}

	ops := s.kernel()
	rawMountInfo, err := readProcMountInfo(ctx, ops)
	if err != nil {
		return fsmeta.MountSnapshot{}, err
	}

	parsed, truncated := parseMountInfo(rawMountInfo, maxMountInfoEntries)

	// Deduplicate stacked/overmounted paths before probing so only the topmost
	// visible mount at each mount point is inspected.
	topmostIdx := make(map[string]int, len(parsed))
	for i, entry := range parsed {
		topmostIdx[entry.MountPoint] = i
	}

	observations := make([]fsmeta.MountObservation, 0, len(topmostIdx))
	for i, entry := range parsed {
		if topmostIdx[entry.MountPoint] != i {
			continue
		}
		if err := ctx.Err(); err != nil {
			return fsmeta.MountSnapshot{}, err
		}

		if !shouldProbeMount(entry) {
			observations = append(observations, fsmeta.MountObservation{
				MountID:          entry.MountID,
				VerifiedMount:    fsmeta.MountIdentity{Kind: fsmeta.MountIDNone},
				DeviceMajor:      entry.DeviceMajor,
				DeviceMinor:      entry.DeviceMinor,
				FSRoot:           entry.FSRoot,
				MountPoint:       entry.MountPoint,
				FilesystemType:   entry.FilesystemType,
				SourceKind:       entry.SourceKind,
				SourceDeviceName: entry.SourceDeviceName,
				MountOptionsRO:   entry.MountOptionsRO,
				SuperOptionsRO:   entry.SuperOptionsRO,
				Removable:        fsmeta.TriStateUnknown,
				Accessible:       false,
				Stats:            fsmeta.FilesystemStats{ReadOnlyFlag: fsmeta.TriStateUnknown},
			})
			continue
		}

		obs, err := probeLocalMount(ctx, ops, entry)
		if err != nil {
			return fsmeta.MountSnapshot{}, err
		}
		observations = append(observations, obs)
	}

	return fsmeta.MountSnapshot{
		Entries:   observations,
		Truncated: truncated,
	}, nil
}

func readProcMountInfo(ctx context.Context, ops volumeKernelOps) ([]byte, error) {
	pid := ops.getpid()
	if pid <= 0 {
		return nil, fmt.Errorf("%w: invalid process id for mountinfo", ErrSafetyViolation)
	}
	mountInfoPath := fmt.Sprintf("/proc/%d/mountinfo", pid)
	how := openHow{
		Flags:   procFileOpenFlags,
		Mode:    0,
		Resolve: rootResolveFlags,
	}
	fd, err := openat2VolCtx(ctx, ops, atFDCWD, mountInfoPath, how)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return nil, classifyRootOpenError(err)
	}
	defer func() { _ = ops.close(fd) }()

	st, err := fstatfsVolCtx(ctx, ops, fd)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return nil, classifyStatfsError(err)
	}
	if st.Type != procSuperMagic {
		return nil, fmt.Errorf("%w: mountinfo is not backed by procfs", ErrSafetyViolation)
	}

	return readBoundedFD(ctx, ops, fd, maxMountInfoBytes)
}

func readBoundedFD(ctx context.Context, ops volumeKernelOps, fd int, maxBytes int) ([]byte, error) {
	buf := make([]byte, 0, 16*1024)
	chunk := make([]byte, 8*1024)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n, err := ops.read(fd, chunk)
		if err != nil {
			if errors.Is(err, syscall.EINTR) {
				continue
			}
			return nil, classifyReadError(err)
		}
		if n == 0 {
			return buf, nil
		}
		if len(buf)+n > maxBytes {
			return nil, ErrResourceLimit
		}
		buf = append(buf, chunk[:n]...)
	}
}

func probeLocalMount(ctx context.Context, ops volumeKernelOps, entry parsedMountInfo) (fsmeta.MountObservation, error) {
	obs := fsmeta.MountObservation{
		MountID:          entry.MountID,
		VerifiedMount:    fsmeta.MountIdentity{Kind: fsmeta.MountIDNone},
		DeviceMajor:      entry.DeviceMajor,
		DeviceMinor:      entry.DeviceMinor,
		FSRoot:           entry.FSRoot,
		MountPoint:       entry.MountPoint,
		FilesystemType:   entry.FilesystemType,
		SourceKind:       entry.SourceKind,
		SourceDeviceName: entry.SourceDeviceName,
		MountOptionsRO:   entry.MountOptionsRO,
		SuperOptionsRO:   entry.SuperOptionsRO,
		Removable:        fsmeta.TriStateUnknown,
		Accessible:       false,
		Stats:            fsmeta.FilesystemStats{ReadOnlyFlag: fsmeta.TriStateUnknown},
	}

	if err := ctx.Err(); err != nil {
		return fsmeta.MountObservation{}, err
	}

	how := openHow{
		Flags:   probeDirOpenFlags,
		Mode:    0,
		Resolve: rootResolveFlags,
	}
	fd, err := openat2VolCtx(ctx, ops, atFDCWD, entry.MountPoint, how)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return fsmeta.MountObservation{}, err
		}
		obs.ProbeIssue = classifyProbeErrno(err)
		return obs, nil
	}
	fdOpen := true
	closeMountFD := func() {
		if fdOpen {
			fdOpen = false
			_ = ops.close(fd)
		}
	}
	defer closeMountFD()

	verifiedMount, probeIssue, err := verifyMountDescriptor(ctx, ops, fd, entry.MountID)
	if err != nil {
		return fsmeta.MountObservation{}, err
	}
	if probeIssue != "" {
		obs.ProbeIssue = probeIssue
		return obs, nil
	}
	obs.VerifiedMount = verifiedMount

	st, err := fstatfsVolCtx(ctx, ops, fd)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return fsmeta.MountObservation{}, err
		}
		obs.ProbeIssue = classifyProbeErrno(err)
		return obs, nil
	}

	// Close the mount directory descriptor before opening sysfs so discovery
	// never exceeds 2 concurrent open descriptors.
	closeMountFD()

	obs.Stats = statsFromStatfs(st)
	obs.Accessible = true

	if entry.SourceKind == fsmeta.MountSourceBlock && entry.DeviceMajor != 0 {
		obs.Removable = readSysfsRemovable(ctx, ops, entry.DeviceMajor, entry.DeviceMinor)
	}
	return obs, nil
}

// verifyMountDescriptor verifies via statx that fd is a directory, obtains a
// trustworthy mount identity without falling back to st_dev, and compares the
// legacy 32-bit STATX_MNT_ID against /proc/<pid>/mountinfo's mount ID.
//
// Kernel compatibility note:
// On Linux 6.8+ (Ubuntu 24.04 / 26.04), requesting STATX_MNT_ID|STATX_MNT_ID_UNIQUE
// populates stx_mnt_id with the 64-bit unique mount ID and sets STATX_MNT_ID_UNIQUE
// in stx_mask (not the legacy 32-bit mountinfo ID). We therefore perform a second
// lightweight statx requesting ONLY STATX_MNT_ID to obtain the legacy 32-bit mount
// ID for exact comparison with mountinfo, while retaining the 64-bit MountIDUnique
// as the authoritative VerifiedMount.
func verifyMountDescriptor(
	ctx context.Context,
	ops volumeKernelOps,
	fd int,
	expectedMountInfoID uint64,
) (fsmeta.MountIdentity, fsmeta.IssueKind, error) {
	rec, err := statxVolCtx(ctx, ops, fd, "", atEmptyPath|atNoAutomount|atStatxSyncAsStat, statxRequestMask)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return fsmeta.MountIdentity{Kind: fsmeta.MountIDNone}, "", err
		}
		return fsmeta.MountIdentity{Kind: fsmeta.MountIDNone}, classifyProbeErrno(err), nil
	}

	kind, err := entryKindFromStatx(rec)
	if err != nil || kind != fsmeta.EntryKindDirectory {
		return fsmeta.MountIdentity{Kind: fsmeta.MountIDNone}, fsmeta.IssueNotFound, nil
	}
	if isAutomountTrigger(rec) {
		return fsmeta.MountIdentity{Kind: fsmeta.MountIDNone}, fsmeta.IssueUnsupported, nil
	}

	if rec.Mask&statxMntIDUnique != 0 && rec.MountID != 0 {
		verified := fsmeta.MountIdentity{
			Kind:  fsmeta.MountIDUnique,
			Value: rec.MountID,
		}
		legacyRec, err := statxVolCtx(ctx, ops, fd, "", atEmptyPath|atNoAutomount|atStatxSyncAsStat, statxMntID)
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return fsmeta.MountIdentity{Kind: fsmeta.MountIDNone}, "", err
			}
			return fsmeta.MountIdentity{Kind: fsmeta.MountIDNone}, classifyProbeErrno(err), nil
		}
		if legacyRec.Mask&statxMntID == 0 || legacyRec.Mask&statxMntIDUnique != 0 || legacyRec.MountID == 0 {
			return fsmeta.MountIdentity{Kind: fsmeta.MountIDNone}, fsmeta.IssueUnsupported, nil
		}
		if legacyRec.MountID != expectedMountInfoID {
			return fsmeta.MountIdentity{Kind: fsmeta.MountIDNone}, fsmeta.IssueNotFound, nil
		}
		return verified, "", nil
	}

	if rec.Mask&statxMntID != 0 && rec.MountID != 0 {
		if rec.MountID != expectedMountInfoID {
			return fsmeta.MountIdentity{Kind: fsmeta.MountIDNone}, fsmeta.IssueNotFound, nil
		}
		return fsmeta.MountIdentity{
			Kind:  fsmeta.MountIDBasic,
			Value: rec.MountID,
		}, "", nil
	}

	// Never fall back to st_dev when trustworthy statx mount identity is absent.
	return fsmeta.MountIdentity{Kind: fsmeta.MountIDNone}, fsmeta.IssueUnsupported, nil
}

func statsFromStatfs(st syscall.Statfs_t) fsmeta.FilesystemStats {
	blockSize := st.Frsize
	if blockSize <= 0 {
		blockSize = st.Bsize
	}
	roFlag := fsmeta.TriStateNo
	if st.Flags&stRdonlyFlag != 0 {
		roFlag = fsmeta.TriStateYes
	}

	if blockSize <= 0 {
		return fsmeta.FilesystemStats{
			Available:    false,
			ReadOnlyFlag: roFlag,
		}
	}

	inodesAvail := st.Files > 0 && st.Ffree <= st.Files
	return fsmeta.FilesystemStats{
		Available:       true,
		BlockSize:       uint64(blockSize),
		TotalBlocks:     st.Blocks,
		FreeBlocks:      st.Bfree,
		AvailBlocks:     st.Bavail,
		InodesAvailable: inodesAvail,
		InodesTotal:     st.Files,
		InodesFree:      st.Ffree,
		ReadOnlyFlag:    roFlag,
	}
}

// readSysfsRemovable performs a best-effort, bounded (64-byte) lookup of
// /sys/dev/block/<major>:<minor>/removable (falling back to the parent block
// device's ../removable for partitions), confined strictly beneath /sys via
// openat2(RESOLVE_BENEATH|RESOLVE_NO_MAGICLINKS|RESOLVE_NO_XDEV) and verified
// against SYSFS_MAGIC. Any missing/unreadable sysfs state returns TriStateUnknown.
func readSysfsRemovable(ctx context.Context, ops volumeKernelOps, major, minor uint32) fsmeta.TriState {
	if ctx.Err() != nil {
		return fsmeta.TriStateUnknown
	}
	sysfd, err := openat2VolCtx(ctx, ops, atFDCWD, "/sys", openHow{
		Flags:   probeDirOpenFlags,
		Mode:    0,
		Resolve: rootResolveFlags,
	})
	if err != nil {
		return fsmeta.TriStateUnknown
	}
	defer func() { _ = ops.close(sysfd) }()

	sysStat, err := fstatfsVolCtx(ctx, ops, sysfd)
	if err != nil || sysStat.Type != sysfsMagic {
		return fsmeta.TriStateUnknown
	}

	candidates := []string{
		fmt.Sprintf("dev/block/%d:%d/removable", major, minor),
		fmt.Sprintf("dev/block/%d:%d/../removable", major, minor),
	}
	for _, rel := range candidates {
		val, ok := readSysfsAttribute(ctx, ops, sysfd, rel)
		if !ok {
			continue
		}
		switch strings.TrimSpace(val) {
		case "1":
			return fsmeta.TriStateYes
		case "0":
			return fsmeta.TriStateNo
		}
	}
	return fsmeta.TriStateUnknown
}

func readSysfsAttribute(ctx context.Context, ops volumeKernelOps, sysfd int, relPath string) (string, bool) {
	fd, err := openat2VolCtx(ctx, ops, sysfd, relPath, openHow{
		Flags:   sysfsFileFlags,
		Mode:    0,
		Resolve: sysfsResolveFlags,
	})
	if err != nil {
		return "", false
	}
	defer func() { _ = ops.close(fd) }()

	st, err := fstatfsVolCtx(ctx, ops, fd)
	if err != nil || st.Type != sysfsMagic {
		return "", false
	}

	buf := make([]byte, maxSysfsReadBytes)
	for {
		if ctx.Err() != nil {
			return "", false
		}
		n, err := ops.read(fd, buf)
		if err != nil {
			if errors.Is(err, syscall.EINTR) {
				continue
			}
			return "", false
		}
		return string(buf[:n]), true
	}
}

func openat2VolCtx(ctx context.Context, ops volumeKernelOps, dirfd int, target string, how openHow) (int, error) {
	for {
		if err := ctx.Err(); err != nil {
			return -1, err
		}
		fd, err := ops.openat2(dirfd, target, how)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		return fd, err
	}
}

func statxVolCtx(ctx context.Context, ops volumeKernelOps, dirfd int, target string, flags int, mask uint32) (statxRecord, error) {
	for {
		if err := ctx.Err(); err != nil {
			return statxRecord{}, err
		}
		rec, err := ops.statx(dirfd, target, flags, mask)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		return rec, err
	}
}

func fstatfsVolCtx(ctx context.Context, ops volumeKernelOps, fd int) (syscall.Statfs_t, error) {
	for {
		if err := ctx.Err(); err != nil {
			return syscall.Statfs_t{}, err
		}
		st, err := ops.fstatfs(fd)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		return st, err
	}
}

func classifyProbeErrno(err error) fsmeta.IssueKind {
	switch {
	case errors.Is(err, syscall.EACCES), errors.Is(err, syscall.EPERM):
		return fsmeta.IssuePermissionDenied
	case errors.Is(err, syscall.ENOENT), errors.Is(err, syscall.ESTALE), errors.Is(err, syscall.ENODEV), errors.Is(err, syscall.ENOTDIR):
		return fsmeta.IssueNotFound
	case errors.Is(err, syscall.ENOSYS), errors.Is(err, syscall.EINVAL), errors.Is(err, syscall.EOPNOTSUPP), errors.Is(err, syscall.ELOOP), errors.Is(err, syscall.EXDEV):
		return fsmeta.IssueUnsupported
	case errors.Is(err, syscall.EMFILE), errors.Is(err, syscall.ENFILE), errors.Is(err, syscall.ENOMEM):
		return fsmeta.IssueResourceLimit
	default:
		return fsmeta.IssueIO
	}
}

func classifyStatfsError(err error) error {
	switch {
	case errors.Is(err, syscall.EACCES), errors.Is(err, syscall.EPERM):
		return ErrPermissionDenied
	case errors.Is(err, syscall.ENOENT), errors.Is(err, syscall.ESTALE):
		return ErrNotFound
	case errors.Is(err, syscall.ENOSYS), errors.Is(err, syscall.EOPNOTSUPP):
		return ErrUnsupportedKernel
	default:
		return ErrIO
	}
}

func classifyReadError(err error) error {
	switch {
	case errors.Is(err, syscall.EACCES), errors.Is(err, syscall.EPERM):
		return ErrPermissionDenied
	case errors.Is(err, syscall.ENOMEM):
		return ErrResourceLimit
	default:
		return ErrIO
	}
}
