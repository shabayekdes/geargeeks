// Package scan owns scan lifecycle contracts, the pure state machine,
// coordinator task admission, worker-incarnation tracking, and event ordering.
// It declares narrow consumer-owned interfaces and has no platform, persistence,
// Wails, or filesystem-handle dependencies.
package scan

import (
	"context"
	"errors"

	"github.com/shabayekdes/geargeeks/internal/storage/fsmeta"
	"github.com/shabayekdes/geargeeks/internal/storage/scanmodel"
)

var (
	ErrInvalidConfig       = errors.New("scan: invalid configuration")
	ErrInvalidScanID       = errors.New("scan: invalid scan ID")
	ErrScanActive          = errors.New("scan: another scan is active")
	ErrScanIDInUse         = errors.New("scan: scan ID already in use")
	ErrScanNotFound        = errors.New("scan: scan not found")
	ErrInvalidPhase        = errors.New("scan: invalid phase")
	ErrInvalidTransition   = errors.New("scan: invalid state transition")
	ErrNotRunning          = errors.New("scan: scan is not running")
	ErrAlreadyTerminal     = errors.New("scan: scan is already terminal")
	ErrInvalidDedupState   = errors.New("scan: invalid deduplication state")
	ErrInvalidErrorClass   = errors.New("scan: invalid error class")
	ErrInvalidErrorOp      = errors.New("scan: invalid error operation")
	ErrCounterOverflow     = errors.New("scan: counter overflow")
	ErrSequenceOverflow    = errors.New("scan: snapshot sequence overflow")
	ErrInvalidWorkerSlot   = errors.New("scan: invalid worker slot")
	ErrWorkerAlreadyActive = errors.New("scan: worker slot already active")
	ErrWorkerNotActive     = errors.New("scan: worker slot not active")
	ErrStaleWorker         = errors.New("scan: stale worker incarnation")
	ErrTaskCapacity        = errors.New("scan: task capacity reached")
	ErrTaskScanMismatch    = errors.New("scan: task belongs to another scan")
	ErrDuplicateTask       = errors.New("scan: task already leased")
	ErrTaskNotRetryable    = errors.New("scan: task is already terminal and cannot be retried")
	ErrUnknownTask         = errors.New("scan: unknown task")
	ErrInvalidTaskResult   = errors.New("scan: invalid task result")
	ErrDuplicateResult     = errors.New("scan: duplicate task result")
	ErrLateResult          = errors.New("scan: late task result after terminal state")
	ErrResourceLimit       = errors.New("scan: internal resource bound reached")
)

// EventKind identifies progress hints versus the single terminal event.
type EventKind string

const (
	EventKindProgress EventKind = "progress"
	EventKindTerminal EventKind = "terminal"
)

// Event carries an authoritative snapshot value at the event's sequence.
// Progress events are hints; terminal events are emitted at most once after
// successful delivery and can be retried through FlushTerminal.
type Event struct {
	Kind     EventKind
	Snapshot scanmodel.Snapshot
}

// EventSink is a consumer-owned narrow event transport. The app adapter owns
// Wails emission; the scan package owns sequence and terminal-once semantics.
type EventSink interface {
	Emit(Event) error
}

// WorkerIncarnationID identifies one activation of a bounded worker slot.
// Reusing a slot increments its generation so stale work is distinguishable.
type WorkerIncarnationID struct {
	Slot       uint32
	Generation uint64
}

// TaskID is an opaque task identity scoped to a scan.
type TaskID struct {
	ScanID  string
	Ordinal uint64
}

// TaskOutcome is the terminal outcome reported for one leased task.
type TaskOutcome string

const (
	TaskOutcomeSucceeded TaskOutcome = "succeeded"
	TaskOutcomeFailed    TaskOutcome = "failed"
)

// Valid reports whether o is an approved task outcome.
func (o TaskOutcome) Valid() bool {
	return o == TaskOutcomeSucceeded || o == TaskOutcomeFailed
}

// TaskResult is submitted by a worker incarnation for one leased task.
type TaskResult struct {
	TaskID      TaskID
	Incarnation WorkerIncarnationID
	Outcome     TaskOutcome
}

// TaskState is the ledger state of an admitted task. Failed tasks are terminal
// and are never retried automatically.
type TaskState string

const (
	TaskStateLeased    TaskState = "leased"
	TaskStateSucceeded TaskState = "succeeded"
	TaskStateFailed    TaskState = "failed"
)

// Handle is an opaque, closeable, identity-bearing filesystem handle owned by
// either the coordinator (root anchor) or a single worker (worker root).
type Handle interface {
	FileIdentity() fsmeta.FileIdentity
	MountIdentity() fsmeta.MountIdentity
	Close() error
}

// MetadataSource is the single production consumer-owned interface implemented
// by platform metadata adapters. Traversal is strictly bounded-FD and
// streaming through ReadDir; no recursive multi-FD Traverse API is exposed.
type MetadataSource[R Handle, W Handle] interface {
	OpenRoot(ctx context.Context, req fsmeta.RootRequest) (R, error)
	OpenWorkerRoot(ctx context.Context, anchor R) (W, error)
	ReadDir(ctx context.Context, root W, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error)
}

// AggregateSink is the narrow consumer-owned seam through which scan.Run feeds
// entries to an analyzer and retrieves the single authoritative
// scanmodel.Aggregate for Coordinator.UpdateAggregate before finalization.
type AggregateSink interface {
	AddEntries([]fsmeta.Entry) error
	Aggregate() scanmodel.Aggregate
}

// IssueSink is an optional consumer-owned seam implemented by analyzers that
// record directory/entry traversal issues alongside entries during scan.Run.
type IssueSink interface {
	AddIssue(fsmeta.DirIssue) error
}
