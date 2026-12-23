//go:build linux && amd64

package linuxfs

import (
	"syscall"
	"unsafe"
)

// Linux x86_64 syscall numbers and ABI constants from UAPI headers:
//   - asm/unistd_64.h: __NR_statx = 332, __NR_openat2 = 437
//   - linux/stat.h: struct statx (256 bytes), STATX_* flags
//   - linux/openat2.h: struct open_how (24 bytes), RESOLVE_* flags
//   - linux/fcntl.h: AT_* flags
const (
	sysStatx   uintptr = 332
	sysOpenat2 uintptr = 437

	atFDCWD           = -100
	atSymlinkNofollow = 0x100
	atNoAutomount     = 0x800
	atEmptyPath       = 0x1000
	atStatxSyncAsStat = 0x0000

	statxType        uint32 = 0x00000001
	statxMode        uint32 = 0x00000002
	statxNlink       uint32 = 0x00000004
	statxMtime       uint32 = 0x00000040
	statxIno         uint32 = 0x00000100
	statxSize        uint32 = 0x00000200
	statxBlocks      uint32 = 0x00000400
	statxBasicStats  uint32 = 0x000007ff
	statxMntID       uint32 = 0x00001000
	statxMntIDUnique uint32 = 0x00004000

	statxRequestMask uint32 = statxBasicStats | statxMntID | statxMntIDUnique

	statxAttrAutomount uint64 = 0x00001000
	statxAttrMountRoot uint64 = 0x00002000

	resolveNoXdev       uint64 = 0x01
	resolveNoMagiclinks uint64 = 0x02
	resolveNoSymlinks   uint64 = 0x04
	resolveBeneath      uint64 = 0x08

	dirOpenFlags uint64 = syscall.O_RDONLY | syscall.O_DIRECTORY | syscall.O_CLOEXEC | syscall.O_NOFOLLOW | syscall.O_NOCTTY

	rootResolveFlags  uint64 = resolveNoSymlinks | resolveNoMagiclinks
	childResolveFlags uint64 = resolveBeneath | resolveNoSymlinks | resolveNoMagiclinks | resolveNoXdev
)

// openHow matches Linux UAPI struct open_how (24 bytes).
type openHow struct {
	Flags   uint64
	Mode    uint64
	Resolve uint64
}

// statxTimestamp matches Linux UAPI struct statx_timestamp (16 bytes).
type statxTimestamp struct {
	Sec      int64
	Nsec     uint32
	Reserved int32
}

// statxRaw matches Linux UAPI struct statx (256 bytes) on x86_64.
type statxRaw struct {
	Mask                   uint32
	Blksize                uint32
	Attributes             uint64
	Nlink                  uint32
	UID                    uint32
	GID                    uint32
	Mode                   uint16
	spare0                 [1]uint16
	Ino                    uint64
	Size                   uint64
	Blocks                 uint64
	AttributesMask         uint64
	Atime                  statxTimestamp
	Btime                  statxTimestamp
	Ctime                  statxTimestamp
	Mtime                  statxTimestamp
	RdevMajor              uint32
	RdevMinor              uint32
	DevMajor               uint32
	DevMinor               uint32
	MntID                  uint64
	DioMemAlign            uint32
	DioOffsetAlign         uint32
	Subvol                 uint64
	AtomicWriteUnitMin     uint32
	AtomicWriteUnitMax     uint32
	AtomicWriteSegmentsMax uint32
	DioReadOffsetAlign     uint32
	AtomicWriteUnitMaxOpt  uint32
	spare2                 [1]uint32
	spare3                 [8]uint64
}

// statxRecord is the normalized metadata extracted from statxRaw.
type statxRecord struct {
	Mask           uint32
	Attributes     uint64
	AttributesMask uint64
	Nlink          uint32
	Mode           uint16
	UID            uint32
	GID            uint32
	Inode          uint64
	Size           uint64
	Blocks         uint64
	MtimeSec       int64
	MtimeNsec      uint32
	DevMajor       uint32
	DevMinor       uint32
	MountID        uint64
}

type kernelOps interface {
	openat2(dirfd int, path string, how openHow) (int, error)
	statx(dirfd int, path string, flags int, mask uint32) (statxRecord, error)
	getdents(fd int, buf []byte) (int, error)
	close(fd int) error
}

type rawOps struct{}

func (rawOps) openat2(dirfd int, path string, how openHow) (int, error) {
	p, err := syscall.BytePtrFromString(path)
	if err != nil {
		return -1, syscall.EINVAL
	}
	r1, _, errno := syscall.Syscall6(
		sysOpenat2,
		uintptr(dirfd),
		uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&how)),
		unsafe.Sizeof(how),
		0,
		0,
	)
	if errno != 0 {
		return -1, errno
	}
	return int(r1), nil
}

func (rawOps) statx(dirfd int, path string, flags int, mask uint32) (statxRecord, error) {
	p, err := syscall.BytePtrFromString(path)
	if err != nil {
		return statxRecord{}, syscall.EINVAL
	}
	var raw statxRaw
	_, _, errno := syscall.Syscall6(
		sysStatx,
		uintptr(dirfd),
		uintptr(unsafe.Pointer(p)),
		uintptr(flags),
		uintptr(mask),
		uintptr(unsafe.Pointer(&raw)),
		0,
	)
	if errno != 0 {
		return statxRecord{}, errno
	}
	return statxRecord{
		Mask:           raw.Mask,
		Attributes:     raw.Attributes,
		AttributesMask: raw.AttributesMask,
		Nlink:          raw.Nlink,
		Mode:           raw.Mode,
		UID:            raw.UID,
		GID:            raw.GID,
		Inode:          raw.Ino,
		Size:           raw.Size,
		Blocks:         raw.Blocks,
		MtimeSec:       raw.Mtime.Sec,
		MtimeNsec:      raw.Mtime.Nsec,
		DevMajor:       raw.DevMajor,
		DevMinor:       raw.DevMinor,
		MountID:        raw.MntID,
	}, nil
}

func (rawOps) getdents(fd int, buf []byte) (int, error) {
	return syscall.Getdents(fd, buf)
}

func (rawOps) close(fd int) error {
	return syscall.Close(fd)
}

// mkdev encodes Linux major/minor device numbers identically to glibc makedev.
func mkdev(major, minor uint32) uint64 {
	maj := uint64(major)
	min := uint64(minor)
	return ((maj & 0xfffff000) << 32) |
		((maj & 0x00000fff) << 8) |
		((min & 0xffffff00) << 12) |
		(min & 0x000000ff)
}
