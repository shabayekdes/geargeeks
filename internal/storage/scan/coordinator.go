package scan

import (
	"math"
	"strings"
	"sync"

	"github.com/shabayekdes/geargeeks/internal/storage/scanmodel"
)

// Config holds caller-provided bounds and scan identity. No production numeric
// resource limits are assumed by this package.
type Config struct {
	ScanID              string
	TaskCapacity        int
	WorkerSlots         int
	ErrorSampleCapacity int
	EventSink           EventSink
}

// Coordinator owns one scan's lifecycle state machine, task admission, worker
// incarnations, snapshot sequencing, and event delivery semantics.
type Coordinator struct {
	mu sync.Mutex

	cfg    Config
	scanID string

	snapshot    scanmodel.Snapshot
	errorCounts map[scanmodel.ErrorClass]uint64

	workerSlots []workerSlotState
	tasks       map[TaskID]taskRecord
	outstanding int

	pendingTerminal   *Event
	terminalDelivered bool
	cancelHook        func()
}

type workerSlotState struct {
	active     bool
	generation uint64
}

type taskRecord struct {
	state       TaskState
	incarnation WorkerIncarnationID
}

var errorClassOrder = []scanmodel.ErrorClass{
	scanmodel.ErrClassInvalidRequest,
	scanmodel.ErrClassPermissionDenied,
	scanmodel.ErrClassNotFound,
	scanmodel.ErrClassIO,
	scanmodel.ErrClassUnsupported,
	scanmodel.ErrClassResourceLimit,
	scanmodel.ErrClassInternal,
}

// NewCoordinator validates configuration and creates an idle scan coordinator.
func NewCoordinator(cfg Config) (*Coordinator, error) {
	if strings.TrimSpace(cfg.ScanID) == "" {
		return nil, ErrInvalidConfig
	}
	if cfg.TaskCapacity <= 0 || cfg.WorkerSlots <= 0 || cfg.ErrorSampleCapacity < 0 {
		return nil, ErrInvalidConfig
	}
	c := &Coordinator{
		cfg:         cfg,
		scanID:      cfg.ScanID,
		errorCounts: make(map[scanmodel.ErrorClass]uint64),
		workerSlots: make([]workerSlotState, cfg.WorkerSlots),
		tasks:       make(map[TaskID]taskRecord),
		snapshot: scanmodel.Snapshot{
			ScanID: cfg.ScanID,
			Status: scanmodel.StatusIdle,
			Aggregate: scanmodel.Aggregate{
				DedupState: scanmodel.DedupExact,
			},
			Errors: scanmodel.ErrorSummary{
				ByClass: make([]scanmodel.ErrorClassCount, 0),
				Samples: make([]scanmodel.ErrorSample, 0),
			},
		},
	}
	return c, nil
}

// Start transitions an idle coordinator to running in discovery and emits the
// first progress event.
func (c *Coordinator) Start() (scanmodel.Snapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.snapshot.Status != scanmodel.StatusIdle {
		return cloneSnapshot(c.snapshot), ErrInvalidTransition
	}
	nextSeq, err := nextProgressSequence(c.snapshot.Sequence)
	if err != nil {
		return cloneSnapshot(c.snapshot), err
	}
	c.snapshot.Status = scanmodel.StatusRunning
	c.snapshot.Phase = scanmodel.PhaseDiscovery
	c.commitProgressLocked(nextSeq)
	return cloneSnapshot(c.snapshot), nil
}

// Snapshot returns a defensive copy of the authoritative snapshot.
func (c *Coordinator) Snapshot() scanmodel.Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return cloneSnapshot(c.snapshot)
}

// AdvancePhase moves running scans through discovery, analysis, and
// aggregation. Finalization is only performed by Finalize or Fail.
func (c *Coordinator) AdvancePhase(next scanmodel.Phase) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.snapshot.Status != scanmodel.StatusRunning {
		return ErrInvalidTransition
	}
	if !next.Valid() {
		return ErrInvalidPhase
	}
	allowed := false
	switch c.snapshot.Phase {
	case scanmodel.PhaseDiscovery:
		allowed = next == scanmodel.PhaseAnalysis
	case scanmodel.PhaseAnalysis:
		allowed = next == scanmodel.PhaseAggregation
	case scanmodel.PhaseAggregation:
		allowed = false
	default:
		allowed = false
	}
	if !allowed {
		return ErrInvalidTransition
	}
	nextSeq, err := nextProgressSequence(c.snapshot.Sequence)
	if err != nil {
		return err
	}
	c.snapshot.Phase = next
	c.commitProgressLocked(nextSeq)
	return nil
}

// RequestCancel requests cooperative cancellation. It is idempotent and safe
// on idle and terminal scans, changing nothing in those states. Cancellation
// signaling is independent of progress-event sequence allocation: when no
// progress sequence remains, status still transitions to cancelling and the
// cancellation hook is still invoked without emitting a duplicate-sequence
// progress event.
func (c *Coordinator) RequestCancel() scanmodel.Snapshot {
	c.mu.Lock()
	var hook func()
	if c.snapshot.Status == scanmodel.StatusRunning {
		c.snapshot.Status = scanmodel.StatusCancelling
		if nextSeq, err := nextProgressSequence(c.snapshot.Sequence); err == nil {
			c.commitProgressLocked(nextSeq)
		}
		hook = c.cancelHook
	}
	snap := cloneSnapshot(c.snapshot)
	c.mu.Unlock()
	if hook != nil {
		hook()
	}
	return snap
}

func (c *Coordinator) setCancelHook(fn func()) {
	c.mu.Lock()
	c.cancelHook = fn
	c.mu.Unlock()
}

// UpdateAggregate records an aggregate snapshot while the scan is active.
func (c *Coordinator) UpdateAggregate(agg scanmodel.Aggregate) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.requireActiveLocked(); err != nil {
		return err
	}
	if !agg.DedupState.Valid() {
		return ErrInvalidDedupState
	}
	nextSeq, err := nextProgressSequence(c.snapshot.Sequence)
	if err != nil {
		return err
	}
	c.snapshot.Aggregate = agg
	c.commitProgressLocked(nextSeq)
	return nil
}

// RecordError records one classified recoverable error with a bounded local
// sample list. It is transactional on counter overflow and validation failure.
func (c *Coordinator) RecordError(sample scanmodel.ErrorSample) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !sample.Class.Valid() {
		return ErrInvalidErrorClass
	}
	if !sample.Op.Valid() {
		return ErrInvalidErrorOp
	}
	if err := c.requireActiveLocked(); err != nil {
		return err
	}

	newTotal, ok := incrementCounter(c.snapshot.Errors.Total)
	if !ok {
		return ErrCounterOverflow
	}
	classCount := c.errorCounts[sample.Class]
	newClassCount, ok := incrementCounter(classCount)
	if !ok {
		return ErrCounterOverflow
	}
	newSamplesDropped := c.snapshot.Errors.SamplesDropped
	appendSample := len(c.snapshot.Errors.Samples) < c.cfg.ErrorSampleCapacity
	if !appendSample {
		newSamplesDropped, ok = incrementCounter(newSamplesDropped)
		if !ok {
			return ErrCounterOverflow
		}
	}

	nextSeq, err := nextProgressSequence(c.snapshot.Sequence)
	if err != nil {
		return err
	}

	c.errorCounts[sample.Class] = newClassCount
	c.snapshot.Errors.Total = newTotal
	c.snapshot.Errors.SamplesDropped = newSamplesDropped
	if appendSample {
		c.snapshot.Errors.Samples = append(c.snapshot.Errors.Samples, sample)
	}
	c.snapshot.Errors.ByClass = c.buildErrorCountsLocked()
	c.commitProgressLocked(nextSeq)
	return nil
}

// Finalize publishes the terminal snapshot from a running or cancelling scan.
// Terminal status precedence is failed, cancelled, partial, complete. A
// transport error from the terminal event does not roll back the committed
// terminal snapshot; FlushTerminal retries the same immutable event.
func (c *Coordinator) Finalize() (scanmodel.Snapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch c.snapshot.Status {
	case scanmodel.StatusIdle:
		return cloneSnapshot(c.snapshot), ErrInvalidTransition
	case scanmodel.StatusComplete, scanmodel.StatusPartial,
		scanmodel.StatusCancelled, scanmodel.StatusFailed:
		return cloneSnapshot(c.snapshot), ErrAlreadyTerminal
	}

	status := scanmodel.StatusComplete
	if c.snapshot.Status == scanmodel.StatusCancelling {
		status = scanmodel.StatusCancelled
	} else if c.snapshot.Errors.Total > 0 || c.snapshot.Aggregate.DedupState.DegradesAccounting() {
		status = scanmodel.StatusPartial
	}
	return c.commitTerminalLocked(status)
}

// Fail publishes a failed terminal snapshot from a running or cancelling scan.
func (c *Coordinator) Fail() (scanmodel.Snapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch c.snapshot.Status {
	case scanmodel.StatusIdle:
		return cloneSnapshot(c.snapshot), ErrInvalidTransition
	case scanmodel.StatusComplete, scanmodel.StatusPartial,
		scanmodel.StatusCancelled, scanmodel.StatusFailed:
		return cloneSnapshot(c.snapshot), ErrAlreadyTerminal
	}
	return c.commitTerminalLocked(scanmodel.StatusFailed)
}

// FlushTerminal retries an undelivered terminal event with its original
// sequence and snapshot. After successful delivery it is a no-op forever.
func (c *Coordinator) FlushTerminal() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pendingTerminal == nil || c.terminalDelivered {
		return nil
	}
	if err := c.emitEventLocked(*c.pendingTerminal); err != nil {
		return err
	}
	c.terminalDelivered = true
	c.pendingTerminal = nil
	return nil
}

// StartWorker activates a bounded worker slot and returns a fresh incarnation.
func (c *Coordinator) StartWorker(slot uint32) (WorkerIncarnationID, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.snapshot.Status != scanmodel.StatusRunning {
		return WorkerIncarnationID{}, ErrNotRunning
	}
	if uint64(slot) >= uint64(len(c.workerSlots)) {
		return WorkerIncarnationID{}, ErrInvalidWorkerSlot
	}
	state := &c.workerSlots[slot]
	if state.active {
		return WorkerIncarnationID{}, ErrWorkerAlreadyActive
	}
	if state.generation == math.MaxUint64 {
		return WorkerIncarnationID{}, ErrCounterOverflow
	}
	state.generation++
	state.active = true
	return WorkerIncarnationID{Slot: slot, Generation: state.generation}, nil
}

// StopWorker retires a worker incarnation and marks its leased tasks failed.
// Those tasks are never retried.
func (c *Coordinator) StopWorker(slot uint32) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.snapshot.Status != scanmodel.StatusRunning && c.snapshot.Status != scanmodel.StatusCancelling {
		return ErrNotRunning
	}
	if uint64(slot) >= uint64(len(c.workerSlots)) {
		return ErrInvalidWorkerSlot
	}
	state := &c.workerSlots[slot]
	if !state.active {
		return ErrWorkerNotActive
	}
	incarnation := WorkerIncarnationID{Slot: slot, Generation: state.generation}
	state.active = false
	for id, record := range c.tasks {
		if record.state == TaskStateLeased && record.incarnation == incarnation {
			record.state = TaskStateFailed
			c.tasks[id] = record
			c.outstanding--
		}
	}
	return nil
}

// AdmitTask leases a unique task to an active worker incarnation while the
// scan is running and capacity allows. Terminal tasks are never retried.
func (c *Coordinator) AdmitTask(id TaskID, incarnation WorkerIncarnationID) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if id.ScanID != c.scanID {
		return ErrTaskScanMismatch
	}
	if c.snapshot.Status != scanmodel.StatusRunning {
		return ErrNotRunning
	}
	if record, exists := c.tasks[id]; exists {
		if record.state == TaskStateLeased {
			return ErrDuplicateTask
		}
		return ErrTaskNotRetryable
	}
	if !c.activeIncarnationLocked(incarnation) {
		return ErrStaleWorker
	}
	if c.outstanding >= c.cfg.TaskCapacity {
		return ErrTaskCapacity
	}
	c.tasks[id] = taskRecord{state: TaskStateLeased, incarnation: incarnation}
	c.outstanding++
	return nil
}

// AcceptResult accepts exactly one terminal result for a leased task. Duplicate
// submissions and submissions arriving after scan finalization are rejected
// without mutating the ledger.
func (c *Coordinator) AcceptResult(result TaskResult) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if result.TaskID.ScanID != c.scanID {
		return ErrTaskScanMismatch
	}
	if !result.Outcome.Valid() {
		return ErrInvalidTaskResult
	}
	if c.snapshot.Status.Terminal() {
		return ErrLateResult
	}
	record, exists := c.tasks[result.TaskID]
	if !exists {
		return ErrUnknownTask
	}
	if record.state != TaskStateLeased {
		return ErrDuplicateResult
	}
	if record.incarnation != result.Incarnation || !c.activeIncarnationLocked(result.Incarnation) {
		return ErrStaleWorker
	}
	switch result.Outcome {
	case TaskOutcomeSucceeded:
		record.state = TaskStateSucceeded
	case TaskOutcomeFailed:
		record.state = TaskStateFailed
	}
	c.tasks[result.TaskID] = record
	c.outstanding--
	return nil
}

// TaskState reports the current ledger state for a task.
func (c *Coordinator) TaskState(id TaskID) (TaskState, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	record, ok := c.tasks[id]
	if !ok {
		return "", false
	}
	return record.state, true
}

func (c *Coordinator) requireActiveLocked() error {
	if c.snapshot.Status.Terminal() {
		return ErrAlreadyTerminal
	}
	if c.snapshot.Status != scanmodel.StatusRunning && c.snapshot.Status != scanmodel.StatusCancelling {
		return ErrNotRunning
	}
	return nil
}

func (c *Coordinator) activeIncarnationLocked(incarnation WorkerIncarnationID) bool {
	if uint64(incarnation.Slot) >= uint64(len(c.workerSlots)) {
		return false
	}
	state := c.workerSlots[incarnation.Slot]
	return state.active && state.generation == incarnation.Generation
}

func (c *Coordinator) buildErrorCountsLocked() []scanmodel.ErrorClassCount {
	counts := make([]scanmodel.ErrorClassCount, 0, len(c.errorCounts))
	for _, class := range errorClassOrder {
		if count := c.errorCounts[class]; count > 0 {
			counts = append(counts, scanmodel.ErrorClassCount{Class: class, Count: count})
		}
	}
	return counts
}

func (c *Coordinator) commitProgressLocked(sequence uint64) {
	c.snapshot.Sequence = sequence
	if c.cfg.EventSink == nil {
		return
	}
	// Progress is a hint; snapshot queries remain authoritative on failure.
	_ = c.emitEventLocked(Event{
		Kind:     EventKindProgress,
		Snapshot: c.snapshot,
	})
}

func (c *Coordinator) commitTerminalLocked(status scanmodel.Status) (scanmodel.Snapshot, error) {
	nextSeq, err := nextTerminalSequence(c.snapshot.Sequence)
	if err != nil {
		// Forced maximum sequence: commit terminal state and retire active
		// workers without wrapping/reusing the sequence or emitting a
		// duplicate-sequence terminal event.
		c.snapshot.Status = status
		c.snapshot.Phase = scanmodel.PhaseFinalized
		c.stopAllWorkersLocked()
		c.terminalDelivered = true
		c.pendingTerminal = nil
		return cloneSnapshot(c.snapshot), err
	}
	c.snapshot.Status = status
	c.snapshot.Phase = scanmodel.PhaseFinalized
	c.snapshot.Sequence = nextSeq
	c.stopAllWorkersLocked()

	event := Event{
		Kind:     EventKindTerminal,
		Snapshot: cloneSnapshot(c.snapshot),
	}
	if c.cfg.EventSink == nil {
		c.terminalDelivered = true
		c.pendingTerminal = nil
		return cloneSnapshot(c.snapshot), nil
	}
	if err := c.emitEventLocked(event); err != nil {
		c.pendingTerminal = &event
		return cloneSnapshot(c.snapshot), err
	}
	c.terminalDelivered = true
	c.pendingTerminal = nil
	return cloneSnapshot(c.snapshot), nil
}

func (c *Coordinator) emitEventLocked(event Event) error {
	if c.cfg.EventSink == nil {
		return nil
	}
	// Always pass a defensive snapshot copy so a sink cannot mutate state
	// retained for terminal retry.
	event.Snapshot = cloneSnapshot(event.Snapshot)
	return c.cfg.EventSink.Emit(event)
}

func (c *Coordinator) stopAllWorkersLocked() {
	for i := range c.workerSlots {
		c.workerSlots[i].active = false
	}
	for id, record := range c.tasks {
		if record.state == TaskStateLeased {
			record.state = TaskStateFailed
			c.tasks[id] = record
			c.outstanding--
		}
	}
}

func incrementCounter(total uint64) (uint64, bool) {
	if total == math.MaxUint64 {
		return 0, false
	}
	return total + 1, true
}

const maxProgressSequence uint64 = math.MaxUint64 - 1

func nextProgressSequence(current uint64) (uint64, error) {
	if current >= maxProgressSequence {
		return 0, ErrSequenceOverflow
	}
	return current + 1, nil
}

func nextTerminalSequence(current uint64) (uint64, error) {
	if current == math.MaxUint64 {
		return 0, ErrSequenceOverflow
	}
	return current + 1, nil
}

func cloneSnapshot(snapshot scanmodel.Snapshot) scanmodel.Snapshot {
	out := snapshot
	out.Errors.ByClass = cloneSlice(snapshot.Errors.ByClass)
	out.Errors.Samples = cloneSlice(snapshot.Errors.Samples)
	return out
}

func cloneSlice[T any](in []T) []T {
	if in == nil {
		return nil
	}
	out := make([]T, len(in))
	copy(out, in)
	return out
}
