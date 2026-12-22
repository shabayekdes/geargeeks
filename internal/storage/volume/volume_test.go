package volume

import (
	"context"
	"errors"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/shabayekdes/geargeeks/internal/storage/fsmeta"
)

type fakeSource struct {
	snap fsmeta.MountSnapshot
	err  error
}

func (f fakeSource) ListMounts(ctx context.Context) (fsmeta.MountSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return fsmeta.MountSnapshot{}, err
	}
	return f.snap, f.err
}

func TestClassifySupportMatrix(t *testing.T) {
	tests := []struct {
		fsType string
		want   SupportStatus
	}{
		{"ext4", SupportSupported},
		{"EXT4", SupportSupported},
		{" ext4 ", SupportSupported},
		{"xfs", SupportUnsupported},
		{"btrfs", SupportUnsupported},
		{"ntfs", SupportUnsupported},
		{"ntfs3", SupportUnsupported},
		{"fuseblk", SupportUnsupported},
		{"exfat", SupportUnsupported},
		{"vfat", SupportUnsupported},
		{"ext3", SupportUnsupported},
		{"ext2", SupportUnsupported},
		{"f2fs", SupportUnsupported},
		{"zfs", SupportUnsupported},
		{"", SupportUnknown},
		{"   ", SupportUnknown},
	}
	for _, tc := range tests {
		got, reason := ClassifySupport(tc.fsType)
		if got != tc.want {
			t.Errorf("ClassifySupport(%q) = %q, want %q", tc.fsType, got, tc.want)
		}
		if reason == "" {
			t.Errorf("ClassifySupport(%q) returned empty reason", tc.fsType)
		}
	}
}

func TestClassifyCategoryFiltersPseudoSnapAndNetwork(t *testing.T) {
	tests := []struct {
		fsType     string
		mountPoint string
		sourceKind fsmeta.MountSourceKind
		want       Category
	}{
		{"ext4", "/", fsmeta.MountSourceBlock, CategoryLocal},
		{"btrfs", "/home", fsmeta.MountSourceBlock, CategoryLocal},
		{"exfat", "/media/user/USB", fsmeta.MountSourceBlock, CategoryLocal},
		{"proc", "/proc", fsmeta.MountSourcePseudo, CategoryPseudo},
		{"sysfs", "/sys", fsmeta.MountSourcePseudo, CategoryPseudo},
		{"tmpfs", "/run", fsmeta.MountSourcePseudo, CategoryPseudo},
		{"autofs", "/proc/sys/fs/binfmt_misc", fsmeta.MountSourcePseudo, CategoryPseudo},
		{"fuse.portal", "/run/user/1000/doc", fsmeta.MountSourcePseudo, CategoryPseudo},
		{"squashfs", "/snap/firefox/4848", fsmeta.MountSourceLoop, CategorySystemPackage},
		{"squashfs", "/mnt/custom-loop", fsmeta.MountSourceLoop, CategorySystemPackage},
		{"squashfs", "/snap/core24/100", fsmeta.MountSourceOther, CategorySystemPackage},
		{"nfs4", "/mnt/nas", fsmeta.MountSourceNetwork, CategoryNetwork},
		{"cifs", "/mnt/smb", fsmeta.MountSourceOther, CategoryNetwork},
		{"fuse.sshfs", "/mnt/remote", fsmeta.MountSourceOther, CategoryNetwork},
	}
	for _, tc := range tests {
		got := ClassifyCategory(tc.fsType, tc.mountPoint, tc.sourceKind)
		if got != tc.want {
			t.Errorf("ClassifyCategory(%q, %q, %q) = %q, want %q",
				tc.fsType, tc.mountPoint, tc.sourceKind, got, tc.want)
		}
	}
}

func TestSanitizeDeviceBasenameBlocksSensitiveIdentifiers(t *testing.T) {
	valid := []string{"nvme0n1p2", "sda1", "vda2", "mmcblk0p1", "dm-0", "md0", "loop4", "sr0"}
	for _, v := range valid {
		if got := SanitizeDeviceBasename(v); got != v {
			t.Errorf("SanitizeDeviceBasename(%q) = %q, want %q", v, got, v)
		}
	}

	blocked := []string{
		"",
		"   ",
		"/dev/sda1",
		"by-uuid/1234",
		"wwn-0x5002538e40123456",
		"nvme-eui.0025388901001234",
		"nvme-Samsung_SSD_980",
		"eui.0025388901001234",
		"dm-uuid-LVM-abcdef12345",
		"md-uuid-12345678",
		"scsi-3600508b400105e21",
		"ata-Samsung_SSD_980",
		"usb-SanDisk_Extreme",
		"pci-0000:00:14.0-usb-0:1",
		"server.local:/export/share",
		"//fileserver/home",
		"123e4567-e89b-12d3-a456-426614174000",
		"0123456789abcdef0123456789abcdef",
		"..",
		".",
		"name with spaces",
		"012345678901234567890123456789012", // 33 chars > 32
	}
	for _, b := range blocked {
		if got := SanitizeDeviceBasename(b); got != "" {
			t.Errorf("SanitizeDeviceBasename(%q) = %q, want empty", b, got)
		}
	}
}

func TestDiscoverCapacityReservedInodesAndOrdering(t *testing.T) {
	fixedTime := time.Date(2026, 12, 22, 15, 30, 0, 0, time.UTC)
	src := fakeSource{
		snap: fsmeta.MountSnapshot{
			Entries: []fsmeta.MountObservation{
				// Hidden mounts
				{MountID: 1, MountPoint: "/proc", FilesystemType: "proc", SourceKind: fsmeta.MountSourcePseudo},
				{MountID: 2, MountPoint: "/run", FilesystemType: "tmpfs", SourceKind: fsmeta.MountSourcePseudo},
				{MountID: 3, MountPoint: "/snap/core24/1", FilesystemType: "squashfs", SourceKind: fsmeta.MountSourceLoop, SourceDeviceName: "loop0"},
				{MountID: 4, MountPoint: "/mnt/nas", FilesystemType: "nfs4", SourceKind: fsmeta.MountSourceNetwork},
				// Primary ext4 root with 5% reserved space
				{
					MountID:          20,
					VerifiedMount:    fsmeta.MountIdentity{Kind: fsmeta.MountIDUnique, Value: 9001},
					DeviceMajor:      259,
					DeviceMinor:      2,
					FSRoot:           "/",
					MountPoint:       "/",
					FilesystemType:   "ext4",
					SourceKind:       fsmeta.MountSourceBlock,
					SourceDeviceName: "nvme0n1p2",
					MountOptionsRO:   fsmeta.TriStateNo,
					SuperOptionsRO:   fsmeta.TriStateNo,
					Removable:        fsmeta.TriStateNo,
					Accessible:       true,
					Stats: fsmeta.FilesystemStats{
						Available:       true,
						BlockSize:       4096,
						TotalBlocks:     1000,
						FreeBlocks:      400, // used = 600
						AvailBlocks:     350, // reserved = 50
						InodesAvailable: true,
						InodesTotal:     50000,
						InodesFree:      42000,
						ReadOnlyFlag:    fsmeta.TriStateNo,
					},
				},
				// Same-device bind mount of root (must be marked IsAlias=true)
				{
					MountID:          21,
					VerifiedMount:    fsmeta.MountIdentity{Kind: fsmeta.MountIDUnique, Value: 9002},
					DeviceMajor:      259,
					DeviceMinor:      2,
					FSRoot:           "/var/data",
					MountPoint:       "/mnt/bind-data",
					FilesystemType:   "ext4",
					SourceKind:       fsmeta.MountSourceBlock,
					SourceDeviceName: "nvme0n1p2",
					MountOptionsRO:   fsmeta.TriStateYes, // bind mount is read-only over rw superblock
					SuperOptionsRO:   fsmeta.TriStateNo,
					Removable:        fsmeta.TriStateNo,
					Accessible:       true,
					Stats: fsmeta.FilesystemStats{
						Available:    true,
						BlockSize:    4096,
						TotalBlocks:  1000,
						FreeBlocks:   400,
						AvailBlocks:  350,
						ReadOnlyFlag: fsmeta.TriStateYes,
					},
				},
				// Removable exFAT USB drive (unsupported, no inodes)
				{
					MountID:          30,
					VerifiedMount:    fsmeta.MountIdentity{Kind: fsmeta.MountIDBasic, Value: 30},
					DeviceMajor:      8,
					DeviceMinor:      1,
					FSRoot:           "/",
					MountPoint:       "/media/user/USB_DRIVE",
					FilesystemType:   "exfat",
					SourceKind:       fsmeta.MountSourceBlock,
					SourceDeviceName: "sda1",
					MountOptionsRO:   fsmeta.TriStateNo,
					SuperOptionsRO:   fsmeta.TriStateNo,
					Removable:        fsmeta.TriStateYes,
					Accessible:       true,
					Stats: fsmeta.FilesystemStats{
						Available:       true,
						BlockSize:       4096,
						TotalBlocks:     500,
						FreeBlocks:      200,
						AvailBlocks:     200,
						InodesAvailable: false,
						InodesTotal:     0,
						InodesFree:      0,
						ReadOnlyFlag:    fsmeta.TriStateNo,
					},
				},
			},
		},
	}

	ov, err := Discover(context.Background(), src, func() time.Time { return fixedTime })
	if err != nil {
		t.Fatalf("Discover error: %v", err)
	}
	if !ov.CollectedAt.Equal(fixedTime) {
		t.Fatalf("CollectedAt = %v, want %v", ov.CollectedAt, fixedTime)
	}
	if ov.HiddenPseudoCount != 2 || ov.HiddenSystemCount != 1 || ov.HiddenNetworkCount != 1 {
		t.Fatalf("hidden counts = pseudo:%d system:%d network:%d, want 2/1/1",
			ov.HiddenPseudoCount, ov.HiddenSystemCount, ov.HiddenNetworkCount)
	}
	if len(ov.Volumes) != 3 {
		t.Fatalf("len(Volumes) = %d, want 3", len(ov.Volumes))
	}

	// Order: "/" primary supported -> "/media/user/USB_DRIVE" primary unsupported -> "/mnt/bind-data" alias
	root := ov.Volumes[0]
	if root.MountPoint != "/" || root.DisplayName != "Root Filesystem" || root.SupportStatus != SupportSupported {
		t.Fatalf("unexpected root volume: %+v", root)
	}
	if root.IsAlias || root.PrimaryMountPoint != "" {
		t.Fatalf("root should not be alias: %+v", root)
	}
	if !root.Capacity.Available ||
		root.Capacity.TotalBytes != 1000*4096 ||
		root.Capacity.UsedBytes != 600*4096 ||
		root.Capacity.AvailableBytes != 350*4096 ||
		root.Capacity.ReservedBytes != 50*4096 {
		t.Fatalf("root capacity = %+v", root.Capacity)
	}
	if !root.Inodes.Available || root.Inodes.Total != 50000 || root.Inodes.Used != 8000 || root.Inodes.Free != 42000 {
		t.Fatalf("root inodes = %+v", root.Inodes)
	}
	if root.AccessMode != fsmeta.AccessModeReadWrite {
		t.Fatalf("root access mode = %q, want readwrite", root.AccessMode)
	}

	usb := ov.Volumes[1]
	if usb.MountPoint != "/media/user/USB_DRIVE" || usb.DisplayName != "USB_DRIVE" {
		t.Fatalf("unexpected usb volume: %+v", usb)
	}
	if usb.SupportStatus != SupportUnsupported || usb.Removable != fsmeta.TriStateYes {
		t.Fatalf("usb support/removable = %q/%q", usb.SupportStatus, usb.Removable)
	}
	if usb.Inodes.Available {
		t.Fatalf("exFAT should report Inodes.Available=false, got %+v", usb.Inodes)
	}

	bind := ov.Volumes[2]
	if bind.MountPoint != "/mnt/bind-data" || !bind.IsAlias || bind.PrimaryMountPoint != "/" {
		t.Fatalf("bind mount alias metadata wrong: %+v", bind)
	}
	if bind.AccessMode != fsmeta.AccessModeReadOnly {
		t.Fatalf("bind mount access mode = %q, want readonly", bind.AccessMode)
	}
}

func TestDiscoverBtrfsSubvolumeAliasAndOvermounts(t *testing.T) {
	src := fakeSource{
		snap: fsmeta.MountSnapshot{
			Entries: []fsmeta.MountObservation{
				// Shadowed mount at /mnt/data (earlier entry)
				{
					MountID: 10, DeviceMajor: 8, DeviceMinor: 2,
					FSRoot: "/", MountPoint: "/mnt/data", FilesystemType: "ext4",
					SourceKind: fsmeta.MountSourceBlock, SourceDeviceName: "sdb1",
					Accessible: true,
					Stats:      fsmeta.FilesystemStats{Available: true, BlockSize: 4096, TotalBlocks: 100},
				},
				// Topmost overmount at /mnt/data (wins)
				{
					MountID: 11, DeviceMajor: 8, DeviceMinor: 3,
					FSRoot: "/", MountPoint: "/mnt/data", FilesystemType: "xfs",
					SourceKind: fsmeta.MountSourceBlock, SourceDeviceName: "sdc1",
					Accessible: true,
					Stats:      fsmeta.FilesystemStats{Available: true, BlockSize: 4096, TotalBlocks: 200},
				},
				// Btrfs subvolumes: synthetic 0:N st_dev sharing nvme0n1p2
				{
					MountID: 20, DeviceMajor: 0, DeviceMinor: 26,
					FSRoot: "/@", MountPoint: "/", FilesystemType: "btrfs",
					SourceKind: fsmeta.MountSourceBlock, SourceDeviceName: "nvme0n1p2",
					Accessible: true,
					Stats:      fsmeta.FilesystemStats{Available: true, BlockSize: 4096, TotalBlocks: 1000},
				},
				{
					MountID: 21, DeviceMajor: 0, DeviceMinor: 27,
					FSRoot: "/@home", MountPoint: "/home", FilesystemType: "btrfs",
					SourceKind: fsmeta.MountSourceBlock, SourceDeviceName: "nvme0n1p2",
					Accessible: true,
					Stats:      fsmeta.FilesystemStats{Available: true, BlockSize: 4096, TotalBlocks: 1000},
				},
			},
		},
	}

	ov, err := Discover(context.Background(), src, nil)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if len(ov.Volumes) != 3 {
		t.Fatalf("len(Volumes) = %d, want 3 (overmounted /mnt/data deduplicated)", len(ov.Volumes))
	}

	byMP := map[string]Info{}
	for _, v := range ov.Volumes {
		byMP[v.MountPoint] = v
	}
	if byMP["/mnt/data"].FilesystemType != "xfs" || byMP["/mnt/data"].DeviceName != "sdc1" {
		t.Fatalf("topmost overmount did not win: %+v", byMP["/mnt/data"])
	}
	if byMP["/"].IsAlias {
		t.Fatalf("btrfs / should be primary, got alias: %+v", byMP["/"])
	}
	if !byMP["/home"].IsAlias || byMP["/home"].PrimaryMountPoint != "/" {
		t.Fatalf("btrfs /home should be alias of /, got: %+v", byMP["/home"])
	}
}

func TestDiscoverHandlesOverflowInconsistentStatsAndInaccessibleMounts(t *testing.T) {
	src := fakeSource{
		snap: fsmeta.MountSnapshot{
			Entries: []fsmeta.MountObservation{
				// Overflowing Blocks * BlockSize
				{
					MountID: 1, DeviceMajor: 8, DeviceMinor: 1,
					FSRoot: "/", MountPoint: "/mnt/overflow", FilesystemType: "ext4",
					SourceKind: fsmeta.MountSourceBlock, Accessible: true,
					Stats: fsmeta.FilesystemStats{
						Available:   true,
						BlockSize:   4096,
						TotalBlocks: math.MaxUint64,
						FreeBlocks:  10,
						AvailBlocks: 10,
					},
				},
				// Inconsistent FreeBlocks > TotalBlocks
				{
					MountID: 2, DeviceMajor: 8, DeviceMinor: 2,
					FSRoot: "/", MountPoint: "/mnt/inconsistent", FilesystemType: "ext4",
					SourceKind: fsmeta.MountSourceBlock, Accessible: true,
					Stats: fsmeta.FilesystemStats{
						Available:   true,
						BlockSize:   4096,
						TotalBlocks: 100,
						FreeBlocks:  200,
						AvailBlocks: 50,
					},
				},
				// Permission denied mount point
				{
					MountID: 3, DeviceMajor: 8, DeviceMinor: 3,
					FSRoot: "/", MountPoint: "/mnt/restricted", FilesystemType: "ext4",
					SourceKind: fsmeta.MountSourceBlock, Accessible: false,
					ProbeIssue: fsmeta.IssuePermissionDenied,
					Stats: fsmeta.FilesystemStats{
						Available:   true, // must be cleared when Accessible=false
						BlockSize:   4096,
						TotalBlocks: 100,
					},
				},
				// Zero total blocks reported by statfs
				{
					MountID: 4, DeviceMajor: 8, DeviceMinor: 4,
					FSRoot: "/", MountPoint: "/mnt/zeroblocks", FilesystemType: "ext4",
					SourceKind: fsmeta.MountSourceBlock, Accessible: true,
					Stats: fsmeta.FilesystemStats{
						Available:   true,
						BlockSize:   4096,
						TotalBlocks: 0,
						FreeBlocks:  0,
						AvailBlocks: 0,
					},
				},
			},
		},
	}

	ov, err := Discover(context.Background(), src, nil)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	byMP := map[string]Info{}
	for _, v := range ov.Volumes {
		byMP[v.MountPoint] = v
	}
	if byMP["/mnt/overflow"].Capacity.Available || byMP["/mnt/overflow"].UnavailableReason == "" {
		t.Fatalf("overflow should report capacity unavailable: %+v", byMP["/mnt/overflow"])
	}
	if byMP["/mnt/inconsistent"].Capacity.Available || byMP["/mnt/inconsistent"].UnavailableReason == "" {
		t.Fatalf("inconsistent blocks should report capacity unavailable: %+v", byMP["/mnt/inconsistent"])
	}
	if byMP["/mnt/zeroblocks"].Capacity.Available || byMP["/mnt/zeroblocks"].UnavailableReason == "" {
		t.Fatalf("zero total blocks should report capacity unavailable: %+v", byMP["/mnt/zeroblocks"])
	}
	restricted := byMP["/mnt/restricted"]
	if restricted.Accessible || restricted.Capacity.Available || restricted.Capacity.TotalBytes != 0 {
		t.Fatalf("restricted mount must not claim capacity: %+v", restricted)
	}
	if restricted.UnavailableReason != "Permission denied accessing mount point." {
		t.Fatalf("unexpected restricted reason: %q", restricted.UnavailableReason)
	}
}

func TestSanitizeProbeIssueWording(t *testing.T) {
	tests := []struct {
		name       string
		issue      fsmeta.IssueKind
		wantReason string
	}{
		{
			name:       "permission denied",
			issue:      fsmeta.IssuePermissionDenied,
			wantReason: "Permission denied accessing mount point.",
		},
		{
			name:       "not found or not directory",
			issue:      fsmeta.IssueNotFound,
			wantReason: "Volume mount point is missing, has vanished, or is no longer a directory.",
		},
		{
			name:       "I/O",
			issue:      fsmeta.IssueIO,
			wantReason: "Filesystem I/O error while reading volume metadata.",
		},
		{
			name:       "unsupported path or mount",
			issue:      fsmeta.IssueUnsupported,
			wantReason: "Volume mount point could not be verified safely because its path or mount is unsupported.",
		},
		{
			name:       "resource limit",
			issue:      fsmeta.IssueResourceLimit,
			wantReason: "Internal resource limit reached while inspecting this volume.",
		},
		{
			name:       "unknown issue",
			issue:      fsmeta.IssueKind("unexpected"),
			wantReason: "Volume could not be inspected.",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := sanitizeProbeIssue(tc.issue); got != tc.wantReason {
				t.Fatalf("sanitizeProbeIssue(%q) = %q, want %q", tc.issue, got, tc.wantReason)
			}
		})
	}
}

func TestDiscoverErrorsAndTruncationBound(t *testing.T) {
	if _, err := Discover(context.Background(), nil, nil); !errors.Is(err, ErrNilSource) {
		t.Fatalf("nil source err = %v, want ErrNilSource", err)
	}
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Discover(canceledCtx, fakeSource{}, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled err = %v, want context.Canceled", err)
	}

	entries := make([]fsmeta.MountObservation, 0, maxVisibleVolumes+10)
	for i := 0; i < maxVisibleVolumes+10; i++ {
		entries = append(entries, fsmeta.MountObservation{
			MountID:        uint64(i + 1),
			DeviceMajor:    8,
			DeviceMinor:    uint32(i + 1),
			FSRoot:         "/",
			MountPoint:     fmt.Sprintf("/mnt/vol-%03d", i),
			FilesystemType: "ext4",
			SourceKind:     fsmeta.MountSourceBlock,
			Accessible:     true,
			Stats:          fsmeta.FilesystemStats{Available: true, BlockSize: 4096, TotalBlocks: 10},
		})
	}
	ov, err := Discover(context.Background(), fakeSource{snap: fsmeta.MountSnapshot{Entries: entries}}, nil)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if !ov.Truncated || len(ov.Volumes) != maxVisibleVolumes {
		t.Fatalf("Truncated=%v len=%d, want true/%d", ov.Truncated, len(ov.Volumes), maxVisibleVolumes)
	}
}
