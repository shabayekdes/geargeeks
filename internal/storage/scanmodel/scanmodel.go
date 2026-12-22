// Package scanmodel contains pure scan domain value types: lifecycle statuses,
// phases, deduplication states, error classifications, and aggregate snapshots.
// It performs no I/O and has no UI, persistence, or platform dependencies.
package scanmodel

// Status is the product-visible lifecycle state of a scan.
type Status string

const (
	StatusIdle       Status = "idle"
	StatusRunning    Status = "running"
	StatusCancelling Status = "cancelling"
	StatusComplete   Status = "complete"
	StatusPartial    Status = "partial"
	StatusCancelled  Status = "cancelled"
	StatusFailed     Status = "failed"
)

// Valid reports whether s is an approved scan status.
func (s Status) Valid() bool {
	switch s {
	case StatusIdle, StatusRunning, StatusCancelling,
		StatusComplete, StatusPartial, StatusCancelled, StatusFailed:
		return true
	default:
		return false
	}
}

// Terminal reports whether s is one of the approved terminal statuses.
func (s Status) Terminal() bool {
	switch s {
	case StatusComplete, StatusPartial, StatusCancelled, StatusFailed:
		return true
	default:
		return false
	}
}

// Phase is the monotonic stage of a scan. Finalized is an internal phase, not
// a status.
type Phase string

const (
	PhaseDiscovery   Phase = "discovery"
	PhaseAnalysis    Phase = "analysis"
	PhaseAggregation Phase = "aggregation"
	PhaseFinalized   Phase = "finalized"
)

// Valid reports whether p is an approved scan phase. No hashing phase exists.
func (p Phase) Valid() bool {
	switch p {
	case PhaseDiscovery, PhaseAnalysis, PhaseAggregation, PhaseFinalized:
		return true
	default:
		return false
	}
}

// DedupState describes whether hard-link identity accounting was exact,
// capped, unsupported, or unavailable.
type DedupState string

const (
	DedupExact       DedupState = "exact"
	DedupCapped      DedupState = "capped"
	DedupUnsupported DedupState = "unsupported"
	DedupUnavailable DedupState = "unavailable"
)

// Valid reports whether d is an approved deduplication state.
func (d DedupState) Valid() bool {
	switch d {
	case DedupExact, DedupCapped, DedupUnsupported, DedupUnavailable:
		return true
	default:
		return false
	}
}

// DegradesAccounting reports whether the state makes deduplicated totals
// incomplete or approximate.
func (d DedupState) DegradesAccounting() bool {
	return d != DedupExact
}

// Approximate reports whether the capped state makes deduplicated totals an
// explicit approximate conservative bound.
func (d DedupState) Approximate() bool {
	return d == DedupCapped
}

// ErrorClass is a stable, allowlisted error category. New classes require a
// contract/version update and tests.
type ErrorClass string

const (
	ErrClassInvalidRequest   ErrorClass = "invalid_request"
	ErrClassPermissionDenied ErrorClass = "permission_denied"
	ErrClassNotFound         ErrorClass = "not_found"
	ErrClassIO               ErrorClass = "io"
	ErrClassUnsupported      ErrorClass = "unsupported"
	ErrClassResourceLimit    ErrorClass = "resource_limit"
	ErrClassInternal         ErrorClass = "internal"
)

// Valid reports whether c is an approved error class.
func (c ErrorClass) Valid() bool {
	switch c {
	case ErrClassInvalidRequest, ErrClassPermissionDenied, ErrClassNotFound,
		ErrClassIO, ErrClassUnsupported, ErrClassResourceLimit, ErrClassInternal:
		return true
	default:
		return false
	}
}

// ErrorOp is the allowlisted operation associated with an error sample.
type ErrorOp string

const (
	OpValidateRoot ErrorOp = "validate_root"
	OpOpenDir      ErrorOp = "open_dir"
	OpReadDir      ErrorOp = "read_dir"
	OpStatEntry    ErrorOp = "stat_entry"
	OpVolumeInfo   ErrorOp = "volume_info"
	OpFinalize     ErrorOp = "finalize"
)

// Valid reports whether o is an approved error operation.
func (o ErrorOp) Valid() bool {
	switch o {
	case OpValidateRoot, OpOpenDir, OpReadDir, OpStatEntry, OpVolumeInfo, OpFinalize:
		return true
	default:
		return false
	}
}

// ErrorClassCount is an aggregate, non-identifying error count by class.
type ErrorClassCount struct {
	Class ErrorClass
	Count uint64
}

// ErrorSample is ephemeral local-only error display context. Path is never
// persisted or sent to telemetry, and Message must be a sanitized allowlisted
// message rather than raw OS error text.
type ErrorSample struct {
	Class   ErrorClass
	Op      ErrorOp
	Path    string
	Message string
}

// ErrorSummary combines complete class counts with bounded local samples.
type ErrorSummary struct {
	Total          uint64
	ByClass        []ErrorClassCount
	Samples        []ErrorSample
	SamplesDropped uint64
}

// SizeMeasures keeps the four approved live size measures distinct. Hard-link
// accounting and allocation semantics are represented separately, never as an
// implicit zero.
type SizeMeasures struct {
	LogicalBytes               uint64
	AllocatedBytes             uint64
	DeduplicatedLogicalBytes   uint64
	DeduplicatedAllocatedBytes uint64
}

// Aggregate is the pure result of scan aggregation.
type Aggregate struct {
	Files       uint64
	Directories uint64
	Sizes       SizeMeasures
	DedupState  DedupState
}

// Snapshot is the authoritative immutable value returned for scan state.
// Slices inside Errors are local-only and must be cloned at boundaries.
type Snapshot struct {
	ScanID    string
	Status    Status
	Phase     Phase
	Sequence  uint64
	Aggregate Aggregate
	Errors    ErrorSummary
}
