//go:build linux && amd64

package linuxfs

import (
	"fmt"
	"strings"
	"testing"

	"github.com/shabayekdes/geargeeks/internal/storage/fsmeta"
)

func TestParseMountInfoStandardEscapesAndOptions(t *testing.T) {
	raw := strings.Join([]string{
		`28 1 259:2 / / rw,relatime shared:1 - ext4 /dev/nvme0n1p2 rw,errors=remount-ro`,
		`42 28 8:1 / /media/user/My\040USB\011Drive\134A ro,nosuid,nodev shared:7 master:2 - exfat /dev/sda1 rw,fmask=0022`,
		`55 28 0:45 / /mnt/nas rw,relatime - cifs //secret-host.corp/share rw,username=alice,password=topsecret`,
		`60 28 7:0 / /snap/firefox/4848 ro,nodev,relatime shared:12 - squashfs /dev/loop0 ro,errors=continue`,
		`61 28 0:21 / /proc rw,nosuid,nodev,noexec,relatime shared:13 - proc proc rw`,
		`62 28 259:3 / /mnt/byuuid rw - ext4 /dev/disk/by-uuid/123e4567-e89b-12d3-a456-426614174000 rw`,
		`63 28 253:0 / /mnt/lvm rw - ext4 /dev/mapper/vg0-data rw`,
		// Malformed lines that must be skipped safely
		`too few fields`,
		`bad_id 1 8:1 / /mnt/bad rw - ext4 /dev/sda1 rw`,
		`70 1 8:1 / /mnt/bad\000nul rw - ext4 /dev/sda1 rw`,
		`71 1 8:1 / relative/path rw - ext4 /dev/sda1 rw`,
	}, "\n") + "\n"

	entries, truncated := parseMountInfo([]byte(raw), 100)
	if truncated {
		t.Fatal("unexpected truncation")
	}
	if len(entries) != 7 {
		t.Fatalf("len(entries) = %d, want 7: %+v", len(entries), entries)
	}

	root := entries[0]
	if root.MountID != 28 || root.DeviceMajor != 259 || root.DeviceMinor != 2 ||
		root.MountPoint != "/" || root.FilesystemType != "ext4" ||
		root.SourceKind != fsmeta.MountSourceBlock || root.SourceDeviceName != "nvme0n1p2" ||
		root.MountOptionsRO != fsmeta.TriStateNo || root.SuperOptionsRO != fsmeta.TriStateNo {
		t.Fatalf("unexpected root entry: %+v", root)
	}
	if !shouldProbeMount(root) {
		t.Fatal("root ext4 mount should be probed")
	}

	usb := entries[1]
	if usb.MountPoint != "/media/user/My USB\tDrive\\A" {
		t.Fatalf("unescaped mountPoint = %q", usb.MountPoint)
	}
	if usb.MountOptionsRO != fsmeta.TriStateYes || usb.SuperOptionsRO != fsmeta.TriStateNo {
		t.Fatalf("usb ro flags = %q/%q, want yes/no", usb.MountOptionsRO, usb.SuperOptionsRO)
	}
	if usb.SourceDeviceName != "sda1" || !shouldProbeMount(usb) {
		t.Fatalf("unexpected usb entry: %+v", usb)
	}

	nas := entries[2]
	if nas.SourceKind != fsmeta.MountSourceNetwork || nas.SourceDeviceName != "" {
		t.Fatalf("network mount leaked source: %+v", nas)
	}
	if shouldProbeMount(nas) {
		t.Fatal("network mount must never be probed")
	}

	snap := entries[3]
	if snap.SourceKind != fsmeta.MountSourceLoop || snap.SourceDeviceName != "loop0" {
		t.Fatalf("unexpected snap entry: %+v", snap)
	}
	if shouldProbeMount(snap) {
		t.Fatal("snap squashfs loop mount must not be probed")
	}

	proc := entries[4]
	if proc.SourceKind != fsmeta.MountSourcePseudo || shouldProbeMount(proc) {
		t.Fatalf("proc mount should be pseudo and not probed: %+v", proc)
	}

	byUUID := entries[5]
	if byUUID.SourceKind != fsmeta.MountSourceBlock || byUUID.SourceDeviceName != "" {
		t.Fatalf("by-uuid device name must be stripped, got %q", byUUID.SourceDeviceName)
	}

	lvm := entries[6]
	if lvm.SourceKind != fsmeta.MountSourceBlock || lvm.SourceDeviceName != "vg0-data" {
		t.Fatalf("mapper device name = %q, want vg0-data", lvm.SourceDeviceName)
	}
}

func TestParseMountInfoEntryCapTruncates(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 15; i++ {
		fmt.Fprintf(&b, "%d 1 8:%d / /mnt/v%d rw - ext4 /dev/sda%d rw\n", i+10, i+1, i, i+1)
	}
	entries, truncated := parseMountInfo([]byte(b.String()), 10)
	if !truncated || len(entries) != 10 {
		t.Fatalf("truncated=%v len=%d, want true/10", truncated, len(entries))
	}
}

func TestUnescapeMountInfoPathRejectsInvalidEscapes(t *testing.T) {
	invalid := []string{
		`/mnt/bad\`,
		`/mnt/bad\04`,
		`/mnt/bad\089`,
		`/mnt/bad\000`,
		`/mnt/bad\400`,
		"/mnt/raw\x00nul",
	}
	for _, s := range invalid {
		if out, ok := unescapeMountInfoPath(s); ok {
			t.Errorf("unescapeMountInfoPath(%q) = %q, want rejected", s, out)
		}
	}
}

func TestParseMountInfoNonASCIIWhitespaceEmptySourceAndBadSourceEscape(t *testing.T) {
	raw := strings.Join([]string{
		// Non-ASCII NBSP (U+00A0) in mount point is not escaped by Linux show_mountinfo.
		"80 1 8:1 / /media/user/My\u00a0Drive ro,relatime - ext4 /dev/sda1 rw",
		// Empty mount source creates two consecutive ASCII spaces after fsType.
		"81 1 0:50 / /mnt/empty-src rw - ext4  rw,relatime",
		// Malformed escape in rawSource must reject the line fail-closed.
		`82 1 0:51 / /mnt/bad-src rw - customfs host:/bad\999 rw`,
	}, "\n") + "\n"

	entries, truncated := parseMountInfo([]byte(raw), 100)
	if truncated {
		t.Fatal("unexpected truncation")
	}
	if len(entries) != 2 {
		t.Fatalf("len(entries) = %d, want 2: %+v", len(entries), entries)
	}
	if entries[0].MountPoint != "/media/user/My\u00a0Drive" || entries[0].MountOptionsRO != fsmeta.TriStateYes {
		t.Fatalf("non-ASCII whitespace corrupted entry: %+v", entries[0])
	}
	if entries[1].MountPoint != "/mnt/empty-src" || entries[1].FilesystemType != "ext4" || entries[1].SuperOptionsRO != fsmeta.TriStateNo {
		t.Fatalf("empty source corrupted entry: %+v", entries[1])
	}
}
