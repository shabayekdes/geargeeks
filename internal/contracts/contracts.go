// Package contracts contains JSON-serializable Wails-facing DTOs and event
// payloads. It imports no domain, storage, platform, persistence, or Wails
// runtime packages; the app composition root maps domain values into DTOs.
package contracts

// ContractVersion versions the Go DTO boundary consumed by Wails generation.
const ContractVersion uint32 = 1

// Event names are the generated-event constants expected by the desktop bridge.
const (
	EventNameScanProgress = "scan:progress"
	EventNameScanTerminal = "scan:terminal"
)

// MaxSafeInteger is the largest integer JavaScript can represent exactly.
// Mapping code rejects wire values above this gate instead of silently losing
// precision.
const MaxSafeInteger uint64 = 9007199254740991

// SizeMeasures keeps the four approved live size measures distinct.
type SizeMeasures struct {
	LogicalBytes               uint64
	AllocatedBytes             uint64
	DeduplicatedLogicalBytes   uint64
	DeduplicatedAllocatedBytes uint64
}

// ErrorClassCount is an aggregate error count keyed by stable class string.
type ErrorClassCount struct {
	Class string
	Count uint64
}

// ScanErrorSample is local-only live display context. Path must never be
// persisted in history, and Message must be sanitized.
type ScanErrorSample struct {
	Class   string
	Op      string
	Path    string
	Message string
}

// ScanErrorSummary combines complete class counts with bounded local samples.
type ScanErrorSummary struct {
	Total          uint64
	ByClass        []ErrorClassCount
	Samples        []ScanErrorSample
	SamplesDropped uint64
}

// ScanSnapshot is the live authoritative scan snapshot DTO. Slices emitted by
// mapping are always non-nil.
type ScanSnapshot struct {
	ScanID      string
	Status      string
	Phase       string
	Sequence    uint64
	Files       uint64
	Directories uint64
	Sizes       SizeMeasures
	DedupState  string
	Errors      ScanErrorSummary
}

// ScanProgressEvent is a coalescible progress hint; snapshots remain
// authoritative after missed events.
type ScanProgressEvent struct {
	ScanID      string
	Sequence    uint64
	Status      string
	Phase       string
	Files       uint64
	Directories uint64
	Sizes       SizeMeasures
	DedupState  string
	ErrorCount  uint64
}

// ScanTerminalEvent carries the immutable terminal snapshot once.
type ScanTerminalEvent struct {
	Snapshot ScanSnapshot
}

// LargestFileItem is one live largest-file entry. Path is local-only.
// CountedInTotals is false for a duplicate hard-link path retained for
// display while its physical allocation is counted once.
type LargestFileItem struct {
	Path                   string
	LogicalSizeBytes       uint64
	AllocatedSizeBytes     uint64
	AllocatedSizeAvailable bool
	ModTime                string
	LinkCount              uint64
	Linked                 bool
	CountedInTotals        bool
}

// LargestFilesQuery selects a bounded page of retained candidate files.
// Metric is "logical" or "allocated"; empty provisionally resolves to logical
// pending D-29.
type LargestFilesQuery struct {
	Metric       string
	MinSizeBytes uint64
	Cursor       string
	Limit        int
}

// LargestFilesResult reports a page plus explicit scan-session, metric, cap,
// availability, and truncation state.
type LargestFilesResult struct {
	ScanID                        string
	Status                        string
	Partial                       bool
	Metric                        string
	Files                         []LargestFileItem
	NextCursor                    string
	MoreAvailable                 bool
	Truncated                     bool
	CandidateCapacity             int
	AllocatedSizeUnavailableFiles uint64
}

// HistoryRecord is the separate redacted history DTO matching the exact
// OQ-04/D-11 allowlist. It has no path, filename, directory-name, large-file,
// extension, sample, raw-error, category-count, warning-count, or schema-field
// representation. LogicalSizeBytes and HardlinkAccountedSizeBytes are opaque
// values copied without deciding apparent/deduplicated or logical/allocated
// accounting semantics.
type HistoryRecord struct {
	ScanID                     string
	StartedAt                  string
	FinishedAt                 string
	DurationMilliseconds       uint64
	Status                     string
	FilesScanned               uint64
	DirectoriesScanned         uint64
	LogicalSizeBytes           uint64
	HardlinkAccountedSizeBytes uint64
	DedupState                 string
	ErrorCounts                []ErrorClassCount
}

// VolumeCapacity reports filesystem-level capacity statistics from statfs,
// strictly separate from directory scan traversal totals. When Available is
// false, byte fields must not be displayed as zero capacity.
type VolumeCapacity struct {
	Available      bool
	TotalBytes     uint64
	UsedBytes      uint64
	AvailableBytes uint64
	ReservedBytes  uint64
}

// VolumeInodes reports filesystem-level inode counts when exposed by the
// filesystem. When Available is false, inode counts are unavailable.
type VolumeInodes struct {
	Available bool
	Total     uint64
	Used      uint64
	Free      uint64
}

// VolumeInfo describes one discovered local storage volume for the Storage
// Overview. MountPoint is local-only display context and must never be
// persisted in scan history.
type VolumeInfo struct {
	ID                string
	DisplayName       string
	DeviceName        string
	MountPoint        string
	FilesystemType    string
	SupportStatus     string
	SupportReason     string
	AccessMode        string
	Removable         string
	IsAlias           bool
	PrimaryMountPoint string
	Accessible        bool
	UnavailableReason string
	Capacity          VolumeCapacity
	Inodes            VolumeInodes
}

// VolumeOverview is the point-in-time read-only storage overview response.
// Slices emitted by mapping are always non-nil.
type VolumeOverview struct {
	CollectedAt        string
	Volumes            []VolumeInfo
	HiddenPseudoCount  uint64
	HiddenSystemCount  uint64
	HiddenNetworkCount uint64
	Truncated          bool
}
