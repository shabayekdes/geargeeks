// Package history owns the persistence port and the redacted, allowlisted
// history record model. It contains no SQLite implementation, driver choice,
// schema, migration, or path-bearing fields. The meaning of persisted Logical
// Size / Size after hard-link accounting remains intentionally unresolved.
package history

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/shabayekdes/geargeeks/internal/storage/scanmodel"
)

// CurrentSchemaVersion is persistence schema metadata for a future adapter. It
// is intentionally not a field of Record or of the HistoryRecord DTO.
const CurrentSchemaVersion uint32 = 1

const (
	scanIDPrefix    = "scan-"
	maxScanIDLength = 64
)

var (
	ErrInvalidRecord = errors.New("history: invalid record")
	ErrInvalidQuery  = errors.New("history: invalid list query")
)

// Writer is the consumer-owned terminal history write port. Progress is never
// persisted per entry, and persistence never changes a scan's status.
type Writer interface {
	SaveTerminal(ctx context.Context, rec Record) error
}

// Reader is the consumer-owned redacted history read port. Queries accept only
// opaque IDs, time ranges, and terminal status; no path or filename filters.
type Reader interface {
	Get(ctx context.Context, scanID string) (Record, bool, error)
	List(ctx context.Context, query ListQuery) ([]Record, error)
}

// ListQuery filters and bounds redacted history reads with caller-provided
// limits. Zero time bounds are unset.
type ListQuery struct {
	StartedAfter  time.Time
	StartedBefore time.Time
	Status        *scanmodel.Status
	Limit         int
}

// PersistedSizeBytes is an opaque persisted byte aggregate used by the two
// approved size dimensions. Its accounting semantics remain deliberately
// unresolved: it does not decide whether Size after hard-link accounting means
// deduplicated logical size or allocated size. Consumers must not infer
// apparent/deduplicated or logical/allocated semantics from this type.
type PersistedSizeBytes uint64

// Record is the exact OQ-04/D-11 allowlist: scan identity, UTC timestamps and
// duration, terminal status, file/directory counts, the two opaque size
// dimensions, deduplication state, and non-identifying error counts. It cannot
// represent paths, filenames, directory names, large-file names, detailed
// extensions, error samples, raw OS error messages, category counts, warning
// counts, or schema-version data.
type Record struct {
	ScanID                     string
	StartedAt                  time.Time
	FinishedAt                 time.Time
	Duration                   time.Duration
	Status                     scanmodel.Status
	FilesScanned               uint64
	DirectoriesScanned         uint64
	LogicalSizeBytes           PersistedSizeBytes
	HardlinkAccountedSizeBytes PersistedSizeBytes
	DedupState                 scanmodel.DedupState
	ErrorCounts                []scanmodel.ErrorClassCount
}

// Validate enforces the model's structural invariants without deciding the
// unresolved persisted-size semantics. Validation errors never echo untrusted
// field values.
func (r Record) Validate() error {
	if !validScanID(r.ScanID) {
		return fmt.Errorf("%w: scan ID must be an opaque constrained identifier", ErrInvalidRecord)
	}
	if r.StartedAt.IsZero() || r.FinishedAt.IsZero() {
		return fmt.Errorf("%w: timestamps must be non-zero", ErrInvalidRecord)
	}
	if r.StartedAt.Location() != time.UTC || r.FinishedAt.Location() != time.UTC {
		return fmt.Errorf("%w: timestamps must be UTC", ErrInvalidRecord)
	}
	if r.FinishedAt.Before(r.StartedAt) {
		return fmt.Errorf("%w: finished time precedes start time", ErrInvalidRecord)
	}
	if r.Duration < 0 {
		return fmt.Errorf("%w: negative duration", ErrInvalidRecord)
	}
	if r.FinishedAt.Sub(r.StartedAt) != r.Duration {
		return fmt.Errorf("%w: duration does not match timestamps", ErrInvalidRecord)
	}
	if !r.Status.Valid() || !r.Status.Terminal() {
		return fmt.Errorf("%w: status must be a valid terminal status", ErrInvalidRecord)
	}
	if !r.DedupState.Valid() {
		return fmt.Errorf("%w: invalid deduplication state", ErrInvalidRecord)
	}

	classes := make(map[scanmodel.ErrorClass]struct{}, len(r.ErrorCounts))
	for _, errorCount := range r.ErrorCounts {
		if !errorCount.Class.Valid() {
			return fmt.Errorf("%w: invalid error class", ErrInvalidRecord)
		}
		if errorCount.Count == 0 {
			return fmt.Errorf("%w: zero error count", ErrInvalidRecord)
		}
		if _, exists := classes[errorCount.Class]; exists {
			return fmt.Errorf("%w: duplicate error class", ErrInvalidRecord)
		}
		classes[errorCount.Class] = struct{}{}
	}
	return nil
}

// Validate enforces bounded, non-identifying query filters.
func (q ListQuery) Validate() error {
	if q.Limit <= 0 {
		return fmt.Errorf("%w: limit must be positive", ErrInvalidQuery)
	}
	if q.Status != nil {
		if !q.Status.Valid() || !q.Status.Terminal() {
			return fmt.Errorf("%w: status filter must be a valid terminal status", ErrInvalidQuery)
		}
	}
	if !q.StartedAfter.IsZero() && q.StartedAfter.Location() != time.UTC {
		return fmt.Errorf("%w: StartedAfter must be UTC", ErrInvalidQuery)
	}
	if !q.StartedBefore.IsZero() && q.StartedBefore.Location() != time.UTC {
		return fmt.Errorf("%w: StartedBefore must be UTC", ErrInvalidQuery)
	}
	if !q.StartedAfter.IsZero() && !q.StartedBefore.IsZero() && q.StartedBefore.Before(q.StartedAfter) {
		return fmt.Errorf("%w: time range is inverted", ErrInvalidQuery)
	}
	return nil
}

func validScanID(id string) bool {
	if len(id) <= len(scanIDPrefix) || len(id) > maxScanIDLength {
		return false
	}
	for i := 0; i < len(scanIDPrefix); i++ {
		if id[i] != scanIDPrefix[i] {
			return false
		}
	}
	for i := len(scanIDPrefix); i < len(id); i++ {
		c := id[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '-' || c == '_' {
			continue
		}
		return false
	}
	return true
}
