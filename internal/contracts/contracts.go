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
type LargestFileItem struct {
	Path               string
	LogicalSizeBytes   uint64
	AllocatedSizeBytes uint64
	ModTime            string
	LinkCount          uint64
	Linked             bool
}

// LargestFilesQuery selects a bounded page of retained candidate files.
type LargestFilesQuery struct {
	MinSizeBytes uint64
	Cursor       string
	Limit        int
}

// LargestFilesResult reports a page plus explicit truncation state.
type LargestFilesResult struct {
	Files         []LargestFileItem
	NextCursor    string
	MoreAvailable bool
	Truncated     bool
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
