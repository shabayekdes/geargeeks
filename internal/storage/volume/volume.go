// Package volume owns pure, read-only volume discovery contracts, filesystem
// support classification, bind-mount/alias deduplication, and overflow-safe
// capacity calculations. It performs no I/O and imports only fsmeta + stdlib.
package volume

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"math/bits"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/shabayekdes/geargeeks/internal/storage/fsmeta"
)

const (
	// maxVisibleVolumes bounds the number of visible local volume cards
	// returned in a single discovery snapshot.
	maxVisibleVolumes = 256

	maxDeviceNameLen = 32
)

// ErrNilSource is returned when Discover is called without a Source.
var ErrNilSource = errors.New("volume: nil volume source")

// Source is the narrow consumer-owned port satisfied structurally by platform
// volume discovery adapters (such as linuxfs.VolumeSource).
type Source interface {
	ListMounts(ctx context.Context) (fsmeta.MountSnapshot, error)
}

// Category classifies a mount entry for visibility and safety policy.
type Category string

const (
	CategoryLocal         Category = "local"
	CategorySystemPackage Category = "system_package"
	CategoryPseudo        Category = "pseudo"
	CategoryNetwork       Category = "network"
)

// SupportStatus describes whether a volume's filesystem is officially
// supported by the current product policy (ext4 only in Phase 3C).
type SupportStatus string

const (
	SupportSupported   SupportStatus = "supported"
	SupportUnsupported SupportStatus = "unsupported"
	SupportUnknown     SupportStatus = "unknown"
)

// Valid reports whether s is an approved support status value.
func (s SupportStatus) Valid() bool {
	switch s {
	case SupportSupported, SupportUnsupported, SupportUnknown:
		return true
	default:
		return false
	}
}

// Capacity holds overflow-safe filesystem-level capacity statistics derived
// from statfs/fstatfs, keeping reserved space separate from used and available.
type Capacity struct {
	Available      bool
	TotalBytes     uint64
	UsedBytes      uint64
	AvailableBytes uint64
	ReservedBytes  uint64
}

// Inodes holds filesystem-level inode statistics when exposed by the filesystem.
type Inodes struct {
	Available bool
	Total     uint64
	Used      uint64
	Free      uint64
}

// Info is a single classified local storage volume ready for presentation.
// MountPoint is local UI display context only and must never be persisted.
type Info struct {
	ID                string
	DisplayName       string
	DeviceName        string
	MountPoint        string
	FilesystemType    string
	SupportStatus     SupportStatus
	SupportReason     string
	AccessMode        fsmeta.AccessMode
	Removable         fsmeta.TriState
	IsAlias           bool
	PrimaryMountPoint string
	Accessible        bool
	UnavailableReason string
	Capacity          Capacity
	Inodes            Inodes
}

// Overview is the complete point-in-time read-only volume discovery result.
type Overview struct {
	CollectedAt        time.Time
	Volumes            []Info
	HiddenPseudoCount  uint64
	HiddenSystemCount  uint64
	HiddenNetworkCount uint64
	Truncated          bool
}

var pseudoFilesystemTypes = map[string]bool{
	"anon_inodefs":       true,
	"autofs":             true,
	"binder":             true,
	"binfmt_misc":        true,
	"bpf":                true,
	"cgroup":             true,
	"cgroup2":            true,
	"configfs":           true,
	"debugfs":            true,
	"devfs":              true,
	"devpts":             true,
	"devtmpfs":           true,
	"dma_buf_fs":         true,
	"efivarfs":           true,
	"fuse.appimage":      true,
	"fuse.encfs":         true,
	"fuse.gvfsd":         true,
	"fuse.gvfsd-fuse":    true,
	"fuse.lxcfs":         true,
	"fuse.portal":        true,
	"fuse.revokefs-fuse": true,
	"fuse.snapfuse":      true,
	"fusectl":            true,
	"hugetlbfs":          true,
	"mqueue":             true,
	"nsfs":               true,
	"overlay":            true,
	"overlayfs":          true,
	"pidfs":              true,
	"pipefs":             true,
	"proc":               true,
	"pstore":             true,
	"ramfs":              true,
	"resctrl":            true,
	"rpc_pipefs":         true,
	"secretmem":          true,
	"securityfs":         true,
	"selinuxfs":          true,
	"sockfs":             true,
	"sysfs":              true,
	"tmpfs":              true,
	"tracefs":            true,
}

var networkFilesystemTypes = map[string]bool{
	"9p":             true,
	"afs":            true,
	"ceph":           true,
	"cifs":           true,
	"davfs":          true,
	"fuse.davfs":     true,
	"fuse.gcsfuse":   true,
	"fuse.glusterfs": true,
	"fuse.rclone":    true,
	"fuse.s3fs":      true,
	"fuse.sshfs":     true,
	"gfs2":           true,
	"glusterfs":      true,
	"lustre":         true,
	"ncpfs":          true,
	"nfs":            true,
	"nfs4":           true,
	"ocfs2":          true,
	"smb3":           true,
	"smbfs":          true,
	"sshfs":          true,
}

// ClassifyCategory categorizes a mount entry into local, system_package,
// pseudo, or network using normalized filesystem type, mount point, and
// sanitized source kind.
func ClassifyCategory(fsType string, mountPoint string, sourceKind fsmeta.MountSourceKind) Category {
	ft := normalizeFSType(fsType)
	if sourceKind == fsmeta.MountSourceNetwork || networkFilesystemTypes[ft] {
		return CategoryNetwork
	}
	if sourceKind == fsmeta.MountSourcePseudo || pseudoFilesystemTypes[ft] {
		return CategoryPseudo
	}
	if ft == "squashfs" && (sourceKind == fsmeta.MountSourceLoop || mountPoint == "/snap" || strings.HasPrefix(mountPoint, "/snap/")) {
		return CategorySystemPackage
	}
	return CategoryLocal
}

// ClassifySupport applies the Phase 3C supported-filesystem policy: only
// verified local ext4 is marked supported; all other filesystems are
// unsupported; missing filesystem type is unknown.
func ClassifySupport(fsType string) (SupportStatus, string) {
	ft := normalizeFSType(fsType)
	if ft == "" {
		return SupportUnknown, "Filesystem type could not be determined."
	}
	if ft == "ext4" {
		return SupportSupported, "Officially supported ext4 filesystem for read-only scanning."
	}
	return SupportUnsupported, fmt.Sprintf("Filesystem %q is not yet verified for official support; only ext4 is currently supported.", ft)
}

// Discover reads raw mount observations from src and produces a classified,
// deduplicated, sanitized Overview.
func Discover(ctx context.Context, src Source, nowFn func() time.Time) (Overview, error) {
	if src == nil {
		return Overview{}, ErrNilSource
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return Overview{}, err
	}
	if nowFn == nil {
		nowFn = time.Now
	}

	snap, err := src.ListMounts(ctx)
	if err != nil {
		return Overview{}, err
	}

	overview := Overview{
		CollectedAt: nowFn().UTC(),
		Volumes:     make([]Info, 0),
		Truncated:   snap.Truncated,
	}

	// Deduplicate stacked/overmounted identical mount points, preserving the
	// last (topmost visible) mount in namespace order.
	topmostIdx := make(map[string]int, len(snap.Entries))
	for i, entry := range snap.Entries {
		mp := cleanMountPoint(entry.MountPoint)
		if mp == "" {
			continue
		}
		topmostIdx[mp] = i
	}

	type candidate struct {
		obs        fsmeta.MountObservation
		mountPoint string
		fsRoot     string
		fsType     string
		deviceName string
		backingKey string
	}

	locals := make([]candidate, 0, len(topmostIdx))
	for i, entry := range snap.Entries {
		mp := cleanMountPoint(entry.MountPoint)
		if mp == "" || topmostIdx[mp] != i {
			continue
		}

		cat := ClassifyCategory(entry.FilesystemType, mp, entry.SourceKind)
		switch cat {
		case CategoryPseudo:
			overview.HiddenPseudoCount++
			continue
		case CategorySystemPackage:
			overview.HiddenSystemCount++
			continue
		case CategoryNetwork:
			overview.HiddenNetworkCount++
			continue
		}

		ft := normalizeFSType(entry.FilesystemType)
		devName := SanitizeDeviceBasename(entry.SourceDeviceName)
		fsRoot := cleanFSRoot(entry.FSRoot)
		locals = append(locals, candidate{
			obs:        entry,
			mountPoint: mp,
			fsRoot:     fsRoot,
			fsType:     ft,
			deviceName: devName,
			backingKey: backingFilesystemKey(entry.DeviceMajor, entry.DeviceMinor, ft, devName),
		})
	}

	// Elect a deterministic primary mount for each underlying backing
	// filesystem so bind mounts and Btrfs subvolume mounts are flagged as
	// aliases and never double-counted in capacity displays.
	primaryByBacking := make(map[string]int, len(locals))
	for i, c := range locals {
		if c.backingKey == "" {
			continue
		}
		prevIdx, exists := primaryByBacking[c.backingKey]
		if !exists || betterPrimary(c.mountPoint, c.fsRoot, c.obs.Accessible, c.obs.MountID,
			locals[prevIdx].mountPoint, locals[prevIdx].fsRoot, locals[prevIdx].obs.Accessible, locals[prevIdx].obs.MountID) {
			primaryByBacking[c.backingKey] = i
		}
	}

	infos := make([]Info, 0, len(locals))
	for i, c := range locals {
		supportStatus, supportReason := ClassifySupport(c.fsType)
		capInfo, capReason := computeCapacity(c.obs.Stats)
		inodeInfo := computeInodes(c.obs.Stats)
		accessMode := resolveAccessMode(c.obs.MountOptionsRO, c.obs.SuperOptionsRO, c.obs.Stats.ReadOnlyFlag)
		removable := c.obs.Removable
		if !removable.Valid() {
			removable = fsmeta.TriStateUnknown
		}

		accessible := c.obs.Accessible
		unavailableReason := ""
		if !accessible {
			capInfo = Capacity{}
			inodeInfo = Inodes{}
			unavailableReason = sanitizeProbeIssue(c.obs.ProbeIssue)
		} else if !capInfo.Available {
			unavailableReason = capReason
		}

		isAlias := false
		primaryMountPoint := ""
		if c.backingKey != "" {
			if pIdx, ok := primaryByBacking[c.backingKey]; ok && pIdx != i {
				isAlias = true
				primaryMountPoint = locals[pIdx].mountPoint
			}
		}

		fsLabel := c.fsType
		if fsLabel == "" {
			fsLabel = "unknown"
		}

		infos = append(infos, Info{
			ID:                stableVolumeID(c.obs.MountID, c.obs.VerifiedMount, c.mountPoint),
			DisplayName:       friendlyDisplayName(c.mountPoint),
			DeviceName:        c.deviceName,
			MountPoint:        c.mountPoint,
			FilesystemType:    fsLabel,
			SupportStatus:     supportStatus,
			SupportReason:     supportReason,
			AccessMode:        accessMode,
			Removable:         removable,
			IsAlias:           isAlias,
			PrimaryMountPoint: primaryMountPoint,
			Accessible:        accessible,
			UnavailableReason: unavailableReason,
			Capacity:          capInfo,
			Inodes:            inodeInfo,
		})
	}

	sort.Slice(infos, func(i, j int) bool {
		return compareVolumeOrder(infos[i], infos[j])
	})

	if len(infos) > maxVisibleVolumes {
		infos = infos[:maxVisibleVolumes]
		overview.Truncated = true
	}

	overview.Volumes = infos
	return overview, nil
}

// SanitizeDeviceBasename returns a safe short local block/loop device basename
// (for example "nvme0n1p2" or "sda1") and returns "" for any value resembling
// a path, UUID, WWN, serial, PCI address, or network share.
func SanitizeDeviceBasename(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > maxDeviceNameLen {
		return ""
	}
	if strings.ContainsAny(s, "/:\\ \t\r\n\x00") {
		return ""
	}
	lower := strings.ToLower(s)
	for _, blockedPrefix := range []string{"wwn-", "nvme-", "eui.", "scsi-", "ata-", "usb-", "pci-", "uuid", "partuuid", "dm-uuid-", "md-uuid-", "by-"} {
		if strings.HasPrefix(lower, blockedPrefix) {
			return ""
		}
	}
	if looksLikeUUID(lower) {
		return ""
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		isAlphaNum := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9')
		isSafePunct := ch == '-' || ch == '_' || ch == '.'
		if !isAlphaNum && !isSafePunct {
			return ""
		}
	}
	if s == "." || s == ".." {
		return ""
	}
	return s
}

func looksLikeUUID(lower string) bool {
	// Standard 36-char UUID (already >32), plus 32-char compact hex UUIDs and
	// hyphenated UUID prefixes (8-4-4-...).
	if len(lower) == 32 && isAllHex(lower) {
		return true
	}
	parts := strings.Split(lower, "-")
	if len(parts) >= 4 && len(parts[0]) == 8 && len(parts[1]) == 4 && len(parts[2]) == 4 &&
		isAllHex(parts[0]) && isAllHex(parts[1]) && isAllHex(parts[2]) {
		return true
	}
	return false
}

func isAllHex(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func normalizeFSType(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

func cleanMountPoint(raw string) string {
	if raw == "" || strings.ContainsRune(raw, 0) || !strings.HasPrefix(raw, "/") {
		return ""
	}
	return path.Clean(raw)
}

func cleanFSRoot(raw string) string {
	if raw == "" || strings.ContainsRune(raw, 0) {
		return "/"
	}
	if !strings.HasPrefix(raw, "/") {
		return "/" + path.Clean(raw)
	}
	return path.Clean(raw)
}

func backingFilesystemKey(major, minor uint32, fsType, deviceName string) string {
	if major != 0 {
		return fmt.Sprintf("dev:%d:%d", major, minor)
	}
	// Filesystems such as Btrfs allocate synthetic anonymous st_dev (0:N) per
	// subvolume while sharing the same underlying block device (e.g. nvme0n1p2).
	if deviceName != "" && fsType != "" {
		return fmt.Sprintf("fsdev:%s:%s", fsType, deviceName)
	}
	if minor != 0 {
		return fmt.Sprintf("anon:0:%d", minor)
	}
	return ""
}

func betterPrimary(
	mpA, rootA string, accA bool, idA uint64,
	mpB, rootB string, accB bool, idB uint64,
) bool {
	if (mpA == "/") != (mpB == "/") {
		return mpA == "/"
	}
	if (rootA == "/") != (rootB == "/") {
		return rootA == "/"
	}
	if accA != accB {
		return accA
	}
	depthA := pathDepth(mpA)
	depthB := pathDepth(mpB)
	if depthA != depthB {
		return depthA < depthB
	}
	if len(mpA) != len(mpB) {
		return len(mpA) < len(mpB)
	}
	if mpA != mpB {
		return mpA < mpB
	}
	return idA < idB
}

func pathDepth(p string) int {
	if p == "/" {
		return 0
	}
	return strings.Count(p, "/")
}

func computeCapacity(stats fsmeta.FilesystemStats) (Capacity, string) {
	if !stats.Available {
		return Capacity{}, "Filesystem capacity statistics are unavailable."
	}
	if stats.BlockSize == 0 || stats.TotalBlocks == 0 {
		return Capacity{}, "Filesystem reported unavailable or zero capacity blocks."
	}
	if stats.FreeBlocks > stats.TotalBlocks || stats.AvailBlocks > stats.FreeBlocks {
		return Capacity{}, "Filesystem reported inconsistent capacity block counters."
	}

	totalBytes, okTotal := mulUint64(stats.TotalBlocks, stats.BlockSize)
	usedBlocks := stats.TotalBlocks - stats.FreeBlocks
	usedBytes, okUsed := mulUint64(usedBlocks, stats.BlockSize)
	availBytes, okAvail := mulUint64(stats.AvailBlocks, stats.BlockSize)
	reservedBlocks := stats.FreeBlocks - stats.AvailBlocks
	reservedBytes, okReserved := mulUint64(reservedBlocks, stats.BlockSize)

	if !okTotal || !okUsed || !okAvail || !okReserved {
		return Capacity{}, "Filesystem capacity statistics overflowed representable byte bounds."
	}

	return Capacity{
		Available:      true,
		TotalBytes:     totalBytes,
		UsedBytes:      usedBytes,
		AvailableBytes: availBytes,
		ReservedBytes:  reservedBytes,
	}, ""
}

func computeInodes(stats fsmeta.FilesystemStats) Inodes {
	if !stats.InodesAvailable || stats.InodesTotal == 0 || stats.InodesFree > stats.InodesTotal {
		return Inodes{Available: false}
	}
	return Inodes{
		Available: true,
		Total:     stats.InodesTotal,
		Used:      stats.InodesTotal - stats.InodesFree,
		Free:      stats.InodesFree,
	}
}

func mulUint64(a, b uint64) (uint64, bool) {
	hi, lo := bits.Mul64(a, b)
	if hi != 0 {
		return 0, false
	}
	return lo, true
}

func resolveAccessMode(mountRO, superRO, statfsRO fsmeta.TriState) fsmeta.AccessMode {
	if mountRO == fsmeta.TriStateYes || superRO == fsmeta.TriStateYes || statfsRO == fsmeta.TriStateYes {
		return fsmeta.AccessModeReadOnly
	}
	if mountRO == fsmeta.TriStateNo || superRO == fsmeta.TriStateNo || statfsRO == fsmeta.TriStateNo {
		return fsmeta.AccessModeReadWrite
	}
	return fsmeta.AccessModeUnknown
}

func sanitizeProbeIssue(issue fsmeta.IssueKind) string {
	switch issue {
	case fsmeta.IssuePermissionDenied:
		return "Permission denied accessing mount point."
	case fsmeta.IssueNotFound:
		return "Volume mount point is missing, has vanished, or is no longer a directory."
	case fsmeta.IssueIO:
		return "Filesystem I/O error while reading volume metadata."
	case fsmeta.IssueUnsupported:
		return "Volume mount point could not be verified safely because its path or mount is unsupported."
	case fsmeta.IssueResourceLimit:
		return "Internal resource limit reached while inspecting this volume."
	default:
		return "Volume could not be inspected."
	}
}

func friendlyDisplayName(mountPoint string) string {
	switch mountPoint {
	case "/":
		return "Root Filesystem"
	case "/home":
		return "Home"
	case "/boot":
		return "Boot"
	case "/boot/efi":
		return "EFI System"
	case "/var":
		return "System Data"
	case "/srv":
		return "Service Data"
	case "/opt":
		return "Optional Software"
	case "/usr":
		return "System Programs"
	}
	base := path.Base(mountPoint)
	if base == "" || base == "." || base == "/" {
		return "Mounted Volume"
	}
	return base
}

func stableVolumeID(mountID uint64, verified fsmeta.MountIdentity, mountPoint string) string {
	h := fnv.New64a()
	_, _ = h.Write([]byte(mountPoint))
	idNum := mountID
	if verified.Available() && verified.Kind == fsmeta.MountIDUnique && verified.Value != 0 {
		idNum = verified.Value
	}
	return fmt.Sprintf("vol-%d-%08x", idNum, uint32(h.Sum64()))
}

func compareVolumeOrder(a, b Info) bool {
	if (a.MountPoint == "/") != (b.MountPoint == "/") {
		return a.MountPoint == "/"
	}
	if a.IsAlias != b.IsAlias {
		return !a.IsAlias
	}
	rankA := supportRank(a.SupportStatus)
	rankB := supportRank(b.SupportStatus)
	if rankA != rankB {
		return rankA < rankB
	}
	if a.MountPoint != b.MountPoint {
		return a.MountPoint < b.MountPoint
	}
	return a.ID < b.ID
}

func supportRank(s SupportStatus) int {
	switch s {
	case SupportSupported:
		return 0
	case SupportUnsupported:
		return 1
	default:
		return 2
	}
}
