package fsmeta

// AccessMode describes whether a mounted filesystem is read-write, read-only,
// or could not be reliably determined.
type AccessMode string

const (
	AccessModeReadWrite AccessMode = "readwrite"
	AccessModeReadOnly  AccessMode = "readonly"
	AccessModeUnknown   AccessMode = "unknown"
)

// Valid reports whether m is an approved access mode value.
func (m AccessMode) Valid() bool {
	switch m {
	case AccessModeReadWrite, AccessModeReadOnly, AccessModeUnknown:
		return true
	default:
		return false
	}
}

// TriState represents a boolean filesystem attribute that may be genuinely
// unknown without substituting false.
type TriState string

const (
	TriStateYes     TriState = "yes"
	TriStateNo      TriState = "no"
	TriStateUnknown TriState = "unknown"
)

// Valid reports whether t is an approved tri-state value.
func (t TriState) Valid() bool {
	switch t {
	case TriStateYes, TriStateNo, TriStateUnknown:
		return true
	default:
		return false
	}
}

// MountSourceKind classifies the backing source of a mount without retaining
// sensitive mount source strings (such as network hostnames or raw options).
type MountSourceKind string

const (
	MountSourceBlock   MountSourceKind = "block"
	MountSourceLoop    MountSourceKind = "loop"
	MountSourceNetwork MountSourceKind = "network"
	MountSourcePseudo  MountSourceKind = "pseudo"
	MountSourceOther   MountSourceKind = "other"
)

// Valid reports whether k is an approved mount source kind.
func (k MountSourceKind) Valid() bool {
	switch k {
	case MountSourceBlock, MountSourceLoop, MountSourceNetwork, MountSourcePseudo, MountSourceOther:
		return true
	default:
		return false
	}
}

// FilesystemStats holds raw filesystem-level statistics (from statfs/fstatfs),
// kept strictly separate from directory traversal aggregates.
type FilesystemStats struct {
	Available       bool
	BlockSize       uint64
	TotalBlocks     uint64
	FreeBlocks      uint64 // includes root-reserved blocks (f_bfree)
	AvailBlocks     uint64 // unprivileged available blocks (f_bavail)
	InodesAvailable bool
	InodesTotal     uint64
	InodesFree      uint64
	ReadOnlyFlag    TriState
}

// MountObservation is a single read-only mount entry observed from the OS
// mount table and optionally probed via descriptor-relative statx + fstatfs.
// Raw mount option strings, network credentials/hostnames, hardware serials,
// UUIDs, and raw OS error text are deliberately excluded from this value type.
type MountObservation struct {
	MountID          uint64
	VerifiedMount    MountIdentity
	DeviceMajor      uint32
	DeviceMinor      uint32
	FSRoot           string
	MountPoint       string
	FilesystemType   string
	SourceKind       MountSourceKind
	SourceDeviceName string
	MountOptionsRO   TriState
	SuperOptionsRO   TriState
	Removable        TriState
	Accessible       bool
	ProbeIssue       IssueKind
	Stats            FilesystemStats
}

// MountSnapshot is a bounded point-in-time set of observed mounts.
type MountSnapshot struct {
	Entries   []MountObservation
	Truncated bool
}
