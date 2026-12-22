//go:build linux && amd64

package linuxfs

import (
	"bytes"
	"path"
	"strconv"
	"strings"

	"github.com/shabayekdes/geargeeks/internal/storage/fsmeta"
)

type parsedMountInfo struct {
	MountID          uint64
	ParentID         uint64
	DeviceMajor      uint32
	DeviceMinor      uint32
	FSRoot           string
	MountPoint       string
	MountOptionsRO   fsmeta.TriState
	SuperOptionsRO   fsmeta.TriState
	FilesystemType   string
	SourceKind       fsmeta.MountSourceKind
	SourceDeviceName string
}

var linuxPseudoFSTypes = map[string]bool{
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

var linuxNetworkFSTypes = map[string]bool{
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

// parseMountInfo parses /proc/<pid>/mountinfo bytes into bounded, sanitized
// mount entries. Raw mount options and network mount sources are never
// retained beyond extracting ro/rw flags and safe source classifications.
func parseMountInfo(data []byte, maxEntries int) ([]parsedMountInfo, bool) {
	if maxEntries <= 0 {
		maxEntries = maxMountInfoEntries
	}
	entries := make([]parsedMountInfo, 0, 32)
	truncated := false

	remaining := data
	for len(remaining) > 0 {
		var line []byte
		if idx := bytes.IndexByte(remaining, '\n'); idx >= 0 {
			line = remaining[:idx]
			remaining = remaining[idx+1:]
		} else {
			line = remaining
			remaining = nil
		}
		if len(line) == 0 {
			continue
		}
		entry, ok := parseMountInfoLine(string(line))
		if !ok {
			continue
		}
		if len(entries) >= maxEntries {
			truncated = true
			break
		}
		entries = append(entries, entry)
	}
	return entries, truncated
}

func parseMountInfoLine(line string) (parsedMountInfo, bool) {
	// Linux fs/proc_namespace.c (show_mountinfo) delimits fields strictly by
	// single ASCII space (0x20) and only octal-escapes space, tab, newline,
	// and backslash. Using strings.Split avoids splitting on non-ASCII Unicode
	// whitespace (e.g., U+00A0 in volume labels) or collapsing an empty source.
	fields := strings.Split(line, " ")
	// Minimum mountinfo format:
	// (0)mntID (1)parentID (2)maj:min (3)root (4)mountPoint (5)mountOpts [optional...] (-) (fsType) (source) (superOpts)
	if len(fields) < 10 {
		return parsedMountInfo{}, false
	}

	sepIdx := -1
	for i := 6; i < len(fields); i++ {
		if fields[i] == "-" {
			sepIdx = i
			break
		}
	}
	if sepIdx < 6 || sepIdx+3 >= len(fields) {
		return parsedMountInfo{}, false
	}

	mountID, err := strconv.ParseUint(fields[0], 10, 64)
	if err != nil {
		return parsedMountInfo{}, false
	}
	parentID, err := strconv.ParseUint(fields[1], 10, 64)
	if err != nil {
		return parsedMountInfo{}, false
	}
	devMajor, devMinor, ok := parseMajorMinor(fields[2])
	if !ok {
		return parsedMountInfo{}, false
	}
	fsRoot, ok := unescapeMountInfoPath(fields[3])
	if !ok || fsRoot == "" {
		return parsedMountInfo{}, false
	}
	mountPoint, ok := unescapeMountInfoPath(fields[4])
	if !ok || mountPoint == "" || !strings.HasPrefix(mountPoint, "/") {
		return parsedMountInfo{}, false
	}
	mountPoint = path.Clean(mountPoint)

	fsType := strings.ToLower(strings.TrimSpace(fields[sepIdx+1]))
	if fsType == "" {
		return parsedMountInfo{}, false
	}
	rawSource, ok := unescapeMountInfoPath(fields[sepIdx+2])
	if !ok {
		return parsedMountInfo{}, false
	}
	mountOptsRO := parseROOption(fields[5])
	superOptsRO := parseROOption(strings.Join(fields[sepIdx+3:], " "))

	sourceKind, safeDevName := classifyAndSanitizeSource(fsType, rawSource)

	return parsedMountInfo{
		MountID:          mountID,
		ParentID:         parentID,
		DeviceMajor:      devMajor,
		DeviceMinor:      devMinor,
		FSRoot:           fsRoot,
		MountPoint:       mountPoint,
		MountOptionsRO:   mountOptsRO,
		SuperOptionsRO:   superOptsRO,
		FilesystemType:   fsType,
		SourceKind:       sourceKind,
		SourceDeviceName: safeDevName,
	}, true
}

func parseMajorMinor(raw string) (uint32, uint32, bool) {
	majStr, minStr, found := strings.Cut(raw, ":")
	if !found || majStr == "" || minStr == "" {
		return 0, 0, false
	}
	maj, err := strconv.ParseUint(majStr, 10, 32)
	if err != nil {
		return 0, 0, false
	}
	min, err := strconv.ParseUint(minStr, 10, 32)
	if err != nil {
		return 0, 0, false
	}
	return uint32(maj), uint32(min), true
}

// unescapeMountInfoPath decodes Linux proc_pid_mountinfo octal escape
// sequences (\040, \011, \012, \134, etc.) and rejects NUL bytes or malformed
// escape sequences.
func unescapeMountInfoPath(raw string) (string, bool) {
	if !strings.ContainsRune(raw, '\\') {
		if strings.ContainsRune(raw, 0) {
			return "", false
		}
		return raw, true
	}

	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if ch == 0 {
			return "", false
		}
		if ch != '\\' {
			b.WriteByte(ch)
			continue
		}
		if i+3 >= len(raw) {
			return "", false
		}
		d0, d1, d2 := raw[i+1], raw[i+2], raw[i+3]
		if !isOctalDigit(d0) || !isOctalDigit(d1) || !isOctalDigit(d2) {
			return "", false
		}
		val := int(d0-'0')*64 + int(d1-'0')*8 + int(d2-'0')
		if val == 0 || val > 255 {
			return "", false
		}
		b.WriteByte(byte(val))
		i += 3
	}
	return b.String(), true
}

func isOctalDigit(c byte) bool {
	return c >= '0' && c <= '7'
}

// parseROOption extracts only exact "ro" or "rw" tokens from comma-separated
// Linux mount options and discards all remaining options immediately.
func parseROOption(opts string) fsmeta.TriState {
	if opts == "" {
		return fsmeta.TriStateUnknown
	}
	hasRO := false
	hasRW := false
	for _, token := range strings.Split(opts, ",") {
		switch token {
		case "ro":
			hasRO = true
		case "rw":
			hasRW = true
		}
	}
	if hasRO {
		return fsmeta.TriStateYes
	}
	if hasRW {
		return fsmeta.TriStateNo
	}
	return fsmeta.TriStateUnknown
}

func classifyAndSanitizeSource(fsType, rawSource string) (fsmeta.MountSourceKind, string) {
	if linuxNetworkFSTypes[fsType] {
		return fsmeta.MountSourceNetwork, ""
	}
	if linuxPseudoFSTypes[fsType] {
		return fsmeta.MountSourcePseudo, ""
	}
	if strings.HasPrefix(rawSource, "//") || strings.Contains(rawSource, ":/") {
		return fsmeta.MountSourceNetwork, ""
	}
	if strings.HasPrefix(rawSource, "/dev/loop") {
		return fsmeta.MountSourceLoop, extractSafeDevBasename(rawSource)
	}
	if strings.HasPrefix(rawSource, "/dev/") {
		return fsmeta.MountSourceBlock, extractSafeDevBasename(rawSource)
	}
	return fsmeta.MountSourceOther, ""
}

// extractSafeDevBasename extracts only short local block/loop device names
// under /dev/<name> or /dev/mapper/<name>, explicitly rejecting /dev/disk/by-*
// symlinks, UUIDs, WWNs, serials, and PCI paths.
func extractSafeDevBasename(devPath string) string {
	cleaned := path.Clean(devPath)
	if !strings.HasPrefix(cleaned, "/dev/") {
		return ""
	}
	rest := strings.TrimPrefix(cleaned, "/dev/")
	if strings.HasPrefix(rest, "disk/") {
		return ""
	}
	var candidate string
	if strings.HasPrefix(rest, "mapper/") {
		candidate = strings.TrimPrefix(rest, "mapper/")
	} else {
		candidate = rest
	}
	if candidate == "" || len(candidate) > 32 || strings.ContainsAny(candidate, "/:\\ \t\r\n\x00") {
		return ""
	}
	lower := strings.ToLower(candidate)
	for _, prefix := range []string{"wwn-", "nvme-", "eui.", "scsi-", "ata-", "usb-", "pci-", "uuid", "partuuid", "dm-uuid-", "md-uuid-", "by-"} {
		if strings.HasPrefix(lower, prefix) {
			return ""
		}
	}
	if looksLikeHexUUID(lower) {
		return ""
	}
	for i := 0; i < len(candidate); i++ {
		c := candidate[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !isAlphaNum && c != '-' && c != '_' && c != '.' {
			return ""
		}
	}
	if candidate == "." || candidate == ".." {
		return ""
	}
	return candidate
}

func looksLikeHexUUID(lower string) bool {
	if len(lower) == 32 && isHexStr(lower) {
		return true
	}
	parts := strings.Split(lower, "-")
	return len(parts) >= 4 &&
		len(parts[0]) == 8 && len(parts[1]) == 4 && len(parts[2]) == 4 &&
		isHexStr(parts[0]) && isHexStr(parts[1]) && isHexStr(parts[2])
}

func isHexStr(s string) bool {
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

// shouldProbeMount reports whether a parsed mount entry should be opened with
// openat2/statx/fstatfs. Network, pseudo/virtual, and Ubuntu snap squashfs
// loop mounts are never probed so discovery cannot hang on dead network shares
// or trigger automounts.
func shouldProbeMount(entry parsedMountInfo) bool {
	if entry.SourceKind == fsmeta.MountSourceNetwork || entry.SourceKind == fsmeta.MountSourcePseudo {
		return false
	}
	if entry.FilesystemType == "squashfs" &&
		(entry.SourceKind == fsmeta.MountSourceLoop || entry.MountPoint == "/snap" || strings.HasPrefix(entry.MountPoint, "/snap/")) {
		return false
	}
	return true
}
