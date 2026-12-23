// Package contracts contains JSON-serializable Wails-facing DTOs and event
// payloads. It imports no domain, storage, platform, persistence, or Wails
// runtime packages; the app composition root maps domain values into DTOs.
package contracts

import "errors"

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

// DirectoryQuery selects a bounded deterministic page of direct children for
// Path within an active or retained scan session. Empty Path selects the scan
// root directory. Metric is "logical" or "allocated"; empty resolves to
// "logical" per D-29.
type DirectoryQuery struct {
	Path   string
	Metric string
	Cursor string
	Limit  int
}

// DirectoryBreadcrumb identifies one ancestor directory from scan root to the
// selected directory. Path is local-only display context and must never be
// persisted.
type DirectoryBreadcrumb struct {
	Name string
	Path string
}

// DirectorySummary reports aggregate counts, sizes, completeness, error state,
// and explicit capping/omission reconciliation for one indexed directory.
type DirectorySummary struct {
	Path                             string
	Name                             string
	ParentPath                       string
	Depth                            uint64
	Sizes                            SizeMeasures
	SubtreeFiles                     uint64
	SubtreeDirectories               uint64
	DirectFiles                      uint64
	DirectDirectories                uint64
	SubtreeSymlinks                  uint64
	SubtreeOtherEntries              uint64
	AccessState                      string
	SizeKnown                        bool
	Completeness                     string
	AllocatedSizeState               string
	AllocatedUnavailableFiles        uint64
	DirectErrorCount                 uint64
	SubtreeErrorCount                uint64
	InaccessibleDirectoryCount       uint64
	EntryErrorClass                  string
	EntryErrorOp                     string
	SharedHardlinkRefs               uint64
	DuplicateHardlinkRefs            uint64
	IndexTruncated                   bool
	OmittedSubdirectories            uint64
	DirectChildrenTruncated          bool
	OmittedDirectEntries             uint64
	OmittedDirectLogicalBytes        uint64
	OmittedDirectAllocatedBytes      uint64
	OmittedDirectDedupLogicalBytes   uint64
	OmittedDirectDedupAllocatedBytes uint64
	OmittedDirectAllocUnavailable    uint64
	OmittedDirectErrors              uint64
}

// DirectoryChildItem represents one direct child entry of a queried directory.
// Path is local-only display context and must never be persisted.
type DirectoryChildItem struct {
	Name                      string
	Path                      string
	Kind                      string
	Navigable                 bool
	Sizes                     SizeMeasures
	SizeKnown                 bool
	AllocatedSizeState        string
	AllocatedUnavailableFiles uint64
	ModTime                   string
	LinkCount                 uint64
	Linked                    bool
	CountedInTotals           bool
	SubtreeFiles              uint64
	SubtreeDirectories        uint64
	Completeness              string
	ErrorCount                uint64
	ErrorClass                string
	ErrorOp                   string
}

// DirectoryResult reports the selected directory's summary, breadcrumbs, and a
// bounded deterministic page of direct children.
type DirectoryResult struct {
	ScanID                  string
	RootPath                string
	Status                  string
	Partial                 bool
	DedupState              string
	Metric                  string
	Directory               DirectorySummary
	Ancestors               []DirectoryBreadcrumb
	Children                []DirectoryChildItem
	TotalRetainedChildren   uint64
	NextCursor              string
	MoreAvailable           bool
	DirectoryIndexTruncated bool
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

// CleanupTier is the four-way effective classification of a cleanup candidate.
// Only Tier1 and Tier2 can ever become executable; Tier3 and Unknown MUST NOT.
type CleanupTier string

const (
	// Tier1KnownSafeCache is a regenerable cache declared by a reviewed provider rule.
	// Still requires explicit user approval; Tier1 is a classification, not consent.
	Tier1KnownSafeCache CleanupTier = "tier_1_known_safe_cache"
	// Tier2ReviewRequired is potentially reclaimable but needs per-item review;
	// never auto-selected or bulk-approved by default.
	Tier2ReviewRequired CleanupTier = "tier_2_review_required"
	// Tier3Protected is protected/sensitive data that must never be cleaned.
	Tier3Protected CleanupTier = "tier_3_protected"
	// UnknownClassification is unclassified; never executable.
	UnknownClassification CleanupTier = "unknown"
)

// IsExecutable reports whether this tier can ever become a cleanup target.
func (t CleanupTier) IsExecutable() bool {
	return t == Tier1KnownSafeCache || t == Tier2ReviewRequired
}

// ProviderInfo is a compiled-in, reviewed cache provider definition.
// Providers describe and validate; they never perform filesystem mutations.
type ProviderInfo struct {
	ID          string
	Name        string
	Version     string
	Tier        CleanupTier // declared tier upper bound (Tier1 or Tier2)
	Platform    string      // validated platforms (linux/darwin/windows)
	Enabled     bool        // cleanup disabled until all provider-specific safety gates pass
	Description string
	Rationale   string // why the cache is regenerable; what the user might lose (time/bandwidth, not user data)
}

// CleanupCandidate is one possible cleanup target discovered by a provider rule.
// Being a candidate does not mean it will be deleted. Path is local-only display
// context and must never be persisted in audit history.
type CleanupCandidate struct {
	ItemID                 string // backend-generated; never supplied by the frontend
	ProviderID             string
	Path                   string // local-only display context; never persisted
	Sizes                  SizeMeasures
	Tier                   CleanupTier
	Rationale              string
	Protected              bool
	ProtectionReason       string
	Preconditions          []string // e.g. "owning application must be closed"
	PreservedSubpaths      []string // entries that must never be removed under this cache root
	RecoveryDisposition    string   // trash / irreversible / unknown
	EstimatedBytes         uint64   // allocated bytes where available; otherwise 0 with AllocatedSizeAvailable=false
	AllocatedSizeAvailable bool
}

// ProtectedPathVerdict is the result of evaluating a candidate against the
// protected-path policy. Default-deny; fail closed on error.
type ProtectedPathVerdict struct {
	Protected     bool
	Reason        string
	Class         string // system-critical / user-critical / runtime-critical / none
	IdentityMatch bool   // device/inode identity matched a protected root
	MountBoundary bool   // candidate crosses or is a mount boundary
}

// TierEstimate is one tier's estimated reclaimable bytes within a preview.
type TierEstimate struct {
	Tier  CleanupTier
	Bytes uint64
}

// CleanupPreview is a backend-owned snapshot of proposed cleanup items, bound
// to a preview identifier with an expiry and an immutable manifest hash.
type CleanupPreview struct {
	PreviewID        string
	CreatedAt        string // UTC timestamp
	ExpiresAt        string // UTC timestamp; preview is not executable after expiry
	ManifestHash     string // hash of the immutable per-entry manifest
	Items            []CleanupPreviewItem
	TotalsByTier     []TierEstimate // estimated bytes by tier (non-nil)
	EstimateLabel    string         // e.g. "estimated"; never presented as a guarantee
	ProviderVersions []string
	PolicyVersion    string
	BlockedItems     []CleanupPreviewItem // Tier3/Unknown/changed items with reasons
	Expired          bool
}

// CleanupPreviewItem is one item within a preview.
type CleanupPreviewItem struct {
	ItemID         string
	ProviderID     string
	Path           string // local-only display context; never persisted
	Tier           CleanupTier
	Operation      string // provider-defined bounded operation (e.g. "remove cache contents, keep directory")
	EstimatedBytes uint64
	EstimateBasis  string // e.g. "sum of allocated bytes of provider-targeted entries"
	Recoverable    bool
	RecoveryNote   string // why recovery is or is not possible
	Preconditions  []string
	Warnings       []string
}

// CleanupDryRunResult is the zero-mutation simulation outcome for a preview.
type CleanupDryRunResult struct {
	PreviewID    string
	ZeroMutation bool // true only when no filesystem modification occurred
	Repeatable   bool // consistent results while filesystem and policy unchanged
	PerItem      []CleanupDryRunItemOutcome
}

// CleanupDryRunItemOutcome is the simulated outcome for one item.
type CleanupDryRunItemOutcome struct {
	ItemID         string
	WouldClean     bool
	WouldSkip      bool
	Error          bool
	Reason         string
	EstimatedBytes uint64
}

// ConfirmationToken is a backend-issued, single-use confirmation binding.
// The raw token is in-memory only; TokenRef is a non-reversible operation reference.
type ConfirmationToken struct {
	TokenRef      string // non-reversible hash; never the raw token, never logged/persisted
	PreviewID     string
	SelectionHash string // hash of the exact dry-run-verified selection
	IssuedAt      string // UTC timestamp
	ExpiresAt     string // UTC timestamp; five-minute lifetime per D-14
	SingleUse     bool   // always true
	Consumed      bool
}

// ConfirmationTokenStatus reports the lifecycle state of a token.
type ConfirmationTokenStatus string

const (
	TokenStatusIssued   ConfirmationTokenStatus = "issued"
	TokenStatusConsumed ConfirmationTokenStatus = "consumed"
	TokenStatusExpired  ConfirmationTokenStatus = "expired"
	TokenStatusRevoked  ConfirmationTokenStatus = "revoked"
)

// RevalidationResult is the per-item pre-mutation revalidation outcome.
type RevalidationResult struct {
	ItemID         string
	Valid          bool
	Reason         string
	IdentityMatch  bool // device/inode matches preview
	MountStable    bool // no mount boundary change
	ProtectedOK    bool // still satisfies protected-path rules
	PreconditionOK bool // provider preconditions still hold
	NoSymlinkSwap  bool // target/ancestors not replaced by symlink/reparse
}

// AuditStatus is the lifecycle state of an audit operation.
type AuditStatus string

const (
	AuditStatusInProgress  AuditStatus = "in_progress"
	AuditStatusCompleted   AuditStatus = "completed"
	AuditStatusPartial     AuditStatus = "partial"
	AuditStatusFailed      AuditStatus = "failed"
	AuditStatusCancelled   AuditStatus = "cancelled"
	AuditStatusInterrupted AuditStatus = "interrupted"
)

// IsTerminal reports whether this audit status is terminal.
func (s AuditStatus) IsTerminal() bool {
	switch s {
	case AuditStatusCompleted, AuditStatusPartial, AuditStatusFailed, AuditStatusCancelled, AuditStatusInterrupted:
		return true
	}
	return false
}

// AuditIntent is the durable pre-execution intent recorded before the first
// destructive operation. Contains no paths or filenames.
type AuditIntent struct {
	OperationID      string
	PreviewID        string
	StartedAt        string      // UTC timestamp
	Status           AuditStatus // always in_progress at intent time
	ProviderVersions []string
	PolicyVersion    string
}

// AuditItemOutcome is the per-item outcome within an audit record.
type AuditItemOutcome struct {
	ItemID        string // local-only reference; not a path
	Outcome       string // cleaned / skipped / failed / not_attempted
	Reason        string
	ErrorClass    string
	Revalidated   bool
	MeasuredBytes uint64
}

// AuditRecord is an append-only record of one cleanup operation.
// Contains no file contents, credentials, tokens, or confirmation secrets.
type AuditRecord struct {
	OperationID         string
	PreviewID           string
	StartedAt           string      // UTC timestamp
	FinishedAt          string      // UTC timestamp
	Status              AuditStatus // terminal
	ItemOutcomes        []AuditItemOutcome
	EstimatedBytes      uint64
	MeasuredBytes       uint64
	RecoveryDisposition string // trash / irreversible / mixed / unknown
	ElevationUsed       bool
	ConfirmationRef     string // non-reversible operation reference, never the raw token
	PolicyVersion       string
	PreviousHash        string // hash of the previous audit record (tamper-evident hash chain)
	RecordHash          string // hash of this record (tamper-evident)
}

// ErrAuditUnavailable is returned when the audit store cannot be trusted or
// written. Operations MUST NOT begin while this error is active (fail closed).
var ErrAuditUnavailable = errors.New("cleanup: audit store unavailable or untrusted")

// DiscoveryStatus reports whether a discovered provider candidate is present,
// absent, inaccessible, or unverifiable.
type DiscoveryStatus string

const (
	// DiscoveryStatusPresent means the candidate path exists and was stat'd
	// successfully with trustworthy identity.
	DiscoveryStatusPresent DiscoveryStatus = "present"
	// DiscoveryStatusAbsent means the candidate path does not exist.
	DiscoveryStatusAbsent DiscoveryStatus = "absent"
	// DiscoveryStatusInaccessible means the path exists but could not be
	// fully inspected (permission error, unsupported capability, etc.).
	DiscoveryStatusInaccessible DiscoveryStatus = "inaccessible"
	// DiscoveryStatusUnverifiable means the path could not be trusted
	// (symlink, mount ambiguity, missing identity, unsupported filesystem).
	DiscoveryStatusUnverifiable DiscoveryStatus = "unverifiable"
)

// DiscoveryEvidence holds read-only filesystem evidence for a discovered
// candidate. All fields are metadata-only; no file contents are read.
type DiscoveryEvidence struct {
	FilesystemType     string // e.g. "ext4", "xfs", "vfat" (from statfs)
	IsExt4             bool   // true when FilesystemType is "ext4" (P0 supported filesystem)
	UID                uint32 // owner user ID (0 if unavailable)
	GID                uint32 // owner group ID (0 if unavailable)
	Mode               uint16 // permission bits (0 if unavailable)
	VolumeID           uint64 // statx device major/minor encoded (0 if unavailable)
	FileID             uint64 // statx inode number (0 if unavailable)
	LinkCount          uint64 // hard link count (0 if unavailable)
	AllocatedBytes     uint64 // allocated size from statx blocks (0 if unavailable)
	AllocatedAvailable bool   // true if allocation metadata is available
	MountID            uint64 // statx mount ID (0 if unavailable)
	MountIDKind        string // statx mount ID kind string (empty if unavailable)
	SymlinkDetected    bool   // true if path or an ancestor is a symlink/reparse point
	MountBoundary      bool   // true if path crosses a mount boundary relative to protected root
}

// DiscoveryCandidate is one discovered path with its read-only evidence.
type DiscoveryCandidate struct {
	Path     string // local-only display context; never persisted
	Status   DiscoveryStatus
	Evidence DiscoveryEvidence
	Verdict  *ProtectedPathVerdict // protected-path evaluation result (nil if not evaluated)
	Reasons  []string              // human-readable reasons for the status
}

// DiscoveryResult is the result of discovering candidates for one provider.
type DiscoveryResult struct {
	ProviderID    string
	ProviderName  string
	Candidates    []DiscoveryCandidate
	OverallStatus DiscoveryStatus
	ScanErrors    []string // errors encountered during discovery (non-fatal)
}
