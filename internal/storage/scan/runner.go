package scan

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/shabayekdes/geargeeks/internal/storage/fsmeta"
	"github.com/shabayekdes/geargeeks/internal/storage/scanmodel"
)

// Fixed internal P0 resource bounds. These are not user-configurable
// production settings; production scan.Run always enforces them directly, and
// internal test overrides cannot exceed these ceilings.
const (
	maxQueueCapacity        = 4096
	maxInlineDrainDepth     = 16
	maxDirectoryDepth       = 512
	maxTaskMetadataBytes    = 8 * 1024 * 1024  // 8 MiB hard task-queue + live-ancestry budget
	maxTransientMemoryBytes = 16 * 1024 * 1024 // 16 MiB hard scan-wide transient path + batch + buffer budget
	maxEffectiveWorkerSlots = 16
	maxBatchSize            = 1024

	// Conservative per-allocation task-metadata accounting constants (x86_64):
	//   - dirTaskSlotBytes: sizeof(fsmeta.DirTask) = 72 bytes
	//   - dirNodeMapOverhead: Go map entry + pointer overhead per unique live *DirNode
	//   - inlineFrameMetaBytes: fixed Go stack/control-frame metadata per active/inline task
	dirTaskSlotBytes     = int64(72)
	dirNodeMapOverhead   = int64(48)
	inlineFrameMetaBytes = int64(4096)
)

// ErrWorkerPanic indicates a worker panicked and was contained safely.
var ErrWorkerPanic = errors.New("scan: worker panic contained")

var errQueueClosed = errors.New("scan: work queue closed")

// runLimits holds fixed internal resource bounds. Unexported so production
// callers cannot override P0 resource policy; tests inside package scan may
// pass tighter (never looser) values through runWithLimits.
type runLimits struct {
	queueCapacity     int
	maxInlineDrain    int
	maxDepth          int
	maxMetadataBytes  int64
	maxTransientBytes int64
	maxWorkers        int
}

func defaultRunLimits() runLimits {
	return runLimits{
		queueCapacity:     maxQueueCapacity,
		maxInlineDrain:    maxInlineDrainDepth,
		maxDepth:          maxDirectoryDepth,
		maxMetadataBytes:  maxTaskMetadataBytes,
		maxTransientBytes: maxTransientMemoryBytes,
		maxWorkers:        maxEffectiveWorkerSlots,
	}
}

func validateRunLimits(lim runLimits) (runLimits, error) {
	if lim.queueCapacity <= 0 || lim.queueCapacity > maxQueueCapacity {
		return runLimits{}, ErrInvalidConfig
	}
	if lim.maxInlineDrain < 0 || lim.maxInlineDrain > maxInlineDrainDepth {
		return runLimits{}, ErrInvalidConfig
	}
	if lim.maxDepth <= 0 || lim.maxDepth > maxDirectoryDepth {
		return runLimits{}, ErrInvalidConfig
	}
	if lim.maxMetadataBytes <= 0 || lim.maxMetadataBytes > maxTaskMetadataBytes {
		return runLimits{}, ErrInvalidConfig
	}
	if lim.maxTransientBytes <= 0 || lim.maxTransientBytes > maxTransientMemoryBytes {
		return runLimits{}, ErrInvalidConfig
	}
	if lim.maxWorkers <= 0 || lim.maxWorkers > maxEffectiveWorkerSlots {
		return runLimits{}, ErrInvalidConfig
	}
	return lim, nil
}

// scanTransientBudget enforces a single scan-wide hard ceiling on application-
// owned transient path strings, getdents buffers, parsed name slices, and
// in-flight entry batches shared across all workers and nested inline frames.
type scanTransientBudget struct {
	mu    sync.Mutex
	limit int64
	used  int64
	peak  int64
}

func newScanTransientBudget(limit int64) *scanTransientBudget {
	return &scanTransientBudget{limit: limit}
}

func (b *scanTransientBudget) Reserve(bytes int64) error {
	if bytes <= 0 {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if bytes > b.limit-b.used {
		return fsmeta.ErrBudgetExceeded
	}
	b.used += bytes
	if b.used > b.peak {
		b.peak = b.used
	}
	return nil
}

func (b *scanTransientBudget) Release(bytes int64) {
	if bytes <= 0 {
		return
	}
	b.mu.Lock()
	b.used -= bytes
	if b.used < 0 {
		b.used = 0
	}
	b.mu.Unlock()
}

func (b *scanTransientBudget) stats() (peak, final int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.peak, b.used
}

// RunConfig wires a Coordinator to a platform MetadataSource without exposing
// OS handles or internal resource-limit overrides to callers.
//
// OnEntries ownership, lifetime, and cancellation contract:
//   - Batches delivered to OnEntries are serialized across workers, and their
//     slice backing array plus Entry.Path bytes remain charged to the scan-wide
//     16 MiB transient budget only until OnEntries returns.
//   - Callbacks must not retain the []fsmeta.Entry slice or Entry.Path strings
//     after returning if relying on the 16 MiB transient memory ceiling.
//   - Callbacks must be bounded and non-blocking; because OnEntries takes no
//     context, cancellation cannot preempt an actively blocked callback, which
//     holds serialization and its batch's transient reservation until it
//     returns. Workers waiting on serialization observe cancellation before
//     invoking Aggregator or OnEntries.
type RunConfig[R Handle, W Handle] struct {
	Coordinator *Coordinator
	Source      MetadataSource[R, W]
	Request     fsmeta.RootRequest
	BatchSize   int
	Aggregator  AggregateSink
	OnEntries   func([]fsmeta.Entry) error
}

// RunResult returns the authoritative terminal snapshot along with skip counts
// and bounded-resource telemetry distinguishing the task-metadata budget from
// the transient path/batch budget.
type RunResult struct {
	Snapshot                   scanmodel.Snapshot
	Skipped                    fsmeta.SkipCounts
	LaunchedWorkers            int
	MaxQueueDepth              int
	PeakTaskMetadataBytes      int64
	FinalRetainedMetadataBytes int64
	FinalLiveAncestryNodes     int
	PeakTransientMemoryBytes   int64
	FinalTransientMemoryBytes  int64
}

type dirQueue struct {
	mu                sync.Mutex
	cond              *sync.Cond
	pending           []fsmeta.DirTask
	capacity          int
	maxDepth          int
	maxMetadataBytes  int64
	maxPendingSeen    int
	inFlight          int
	maxInFlight       int
	activeWorkers     int
	waitingInPop      int
	blockedProducers  int
	closed            bool
	liveNodes         map[*fsmeta.DirNode]int
	retainedBytes     int64
	peakMetadataBytes int64
}

func newDirQueue(lim runLimits, maxInFlight, activeWorkers int, initial fsmeta.DirTask) (*dirQueue, error) {
	q := &dirQueue{
		pending:          make([]fsmeta.DirTask, 0, lim.queueCapacity),
		capacity:         lim.queueCapacity,
		maxDepth:         lim.maxDepth,
		maxMetadataBytes: lim.maxMetadataBytes,
		maxInFlight:      maxInFlight,
		activeWorkers:    activeWorkers,
		liveNodes:        make(map[*fsmeta.DirNode]int),
	}
	q.cond = sync.NewCond(&q.mu)

	// Pre-account top-level active control-frame metadata for all launched
	// workers plus the initial root task.
	initialBytes := int64(activeWorkers)*inlineFrameMetaBytes + dirTaskSlotBytes + q.newAncestryBytesLocked(initial.Node)
	if initialBytes > q.maxMetadataBytes {
		return nil, ErrResourceLimit
	}
	q.retainedBytes = int64(activeWorkers)*inlineFrameMetaBytes + dirTaskSlotBytes
	q.acquireNodeLocked(initial.Node)
	q.pending = append(q.pending, initial)
	q.maxPendingSeen = 1
	q.peakMetadataBytes = q.retainedBytes
	return q, nil
}

func nodeAccountedBytes(n *fsmeta.DirNode) int64 {
	if n == nil {
		return 0
	}
	return n.SelfBytes() + dirNodeMapOverhead
}

func (q *dirQueue) newAncestryBytesLocked(n *fsmeta.DirNode) int64 {
	var added int64
	for cur := n; cur != nil; cur = cur.Parent {
		if q.liveNodes[cur] > 0 {
			break
		}
		added += nodeAccountedBytes(cur)
	}
	return added
}

func (q *dirQueue) acquireNodeLocked(n *fsmeta.DirNode) {
	for cur := n; cur != nil; cur = cur.Parent {
		prev := q.liveNodes[cur]
		q.liveNodes[cur] = prev + 1
		if prev > 0 {
			// Parent chain is already accounted through this live node.
			break
		}
		q.retainedBytes += nodeAccountedBytes(cur)
	}
}

func (q *dirQueue) releaseNodeLocked(n *fsmeta.DirNode) {
	for cur := n; cur != nil; cur = cur.Parent {
		prev := q.liveNodes[cur]
		if prev <= 1 {
			delete(q.liveNodes, cur)
			if prev == 1 {
				q.retainedBytes -= nodeAccountedBytes(cur)
			}
			continue
		}
		q.liveNodes[cur] = prev - 1
		break
	}
}

func (q *dirQueue) pop() (fsmeta.DirTask, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for !q.closed && (len(q.pending) == 0 || q.inFlight >= q.maxInFlight) {
		q.waitingInPop++
		// If producers are waiting while we cannot pop due to inFlight ==
		// maxInFlight, wake them immediately so they re-evaluate progress.
		if q.inFlight >= q.maxInFlight && q.blockedProducers > 0 {
			q.cond.Broadcast()
		}
		q.cond.Wait()
		q.waitingInPop--
	}
	if q.closed {
		return fsmeta.DirTask{}, false
	}
	last := len(q.pending) - 1
	task := q.pending[last]
	q.pending[last] = fsmeta.DirTask{}
	q.pending = q.pending[:last]
	q.inFlight++
	q.cond.Broadcast()
	return task, true
}

// pushOrSteal enqueues task within fixed count, depth, and byte budgets.
//   - Rejects tasks exceeding maxDepth or maxMetadataBytes with ErrResourceLimit.
//   - Applies producer backpressure only when at least one other active worker
//     can genuinely make progress (never counting workers stalled in pop() at
//     the inFlight == maxInFlight limit).
//   - Breaks all-producer saturation by atomically swapping the newest LIFO
//     entry for bounded inline draining within inlineDepth, TaskCapacity, and
//     maxMetadataBytes limits.
func (q *dirQueue) pushOrSteal(task fsmeta.DirTask, inlineDepth, maxInlineDepth int) (fsmeta.DirTask, bool, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if task.Node != nil && task.Node.Depth > q.maxDepth {
		return fsmeta.DirTask{}, false, ErrResourceLimit
	}
	for {
		if q.closed {
			return fsmeta.DirTask{}, false, errQueueClosed
		}
		if len(q.pending) < q.capacity {
			delta := dirTaskSlotBytes + q.newAncestryBytesLocked(task.Node)
			if q.retainedBytes+delta > q.maxMetadataBytes {
				return fsmeta.DirTask{}, false, ErrResourceLimit
			}
			q.acquireNodeLocked(task.Node)
			q.retainedBytes += dirTaskSlotBytes
			if q.retainedBytes > q.peakMetadataBytes {
				q.peakMetadataBytes = q.retainedBytes
			}
			q.pending = append(q.pending, task)
			if len(q.pending) > q.maxPendingSeen {
				q.maxPendingSeen = len(q.pending)
			}
			q.cond.Signal()
			return fsmeta.DirTask{}, false, nil
		}

		progressCapable := q.activeWorkers - (q.blockedProducers + 1)
		if q.inFlight >= q.maxInFlight {
			// Workers waiting in pop() cannot consume while inFlight == maxInFlight.
			progressCapable -= q.waitingInPop
		}
		if progressCapable > 0 {
			q.blockedProducers++
			q.cond.Wait()
			q.blockedProducers--
			continue
		}

		if inlineDepth < maxInlineDepth && q.inFlight < q.maxInFlight {
			delta := dirTaskSlotBytes + inlineFrameMetaBytes + q.newAncestryBytesLocked(task.Node)
			if q.retainedBytes+delta > q.maxMetadataBytes {
				return fsmeta.DirTask{}, false, ErrResourceLimit
			}
			q.acquireNodeLocked(task.Node)
			q.retainedBytes += dirTaskSlotBytes + inlineFrameMetaBytes
			if q.retainedBytes > q.peakMetadataBytes {
				q.peakMetadataBytes = q.retainedBytes
			}
			last := len(q.pending) - 1
			stolen := q.pending[last]
			q.pending[last] = task
			q.inFlight++
			return stolen, true, nil
		}
		return fsmeta.DirTask{}, false, ErrResourceLimit
	}
}

func (q *dirQueue) finishTask(task fsmeta.DirTask, isInline bool) {
	q.mu.Lock()
	q.inFlight--
	q.retainedBytes -= dirTaskSlotBytes
	if isInline {
		q.retainedBytes -= inlineFrameMetaBytes
	}
	q.releaseNodeLocked(task.Node)
	if len(q.pending) == 0 && q.inFlight == 0 {
		q.closed = true
	}
	q.cond.Broadcast()
	q.mu.Unlock()
}

func (q *dirQueue) workerExit() {
	q.mu.Lock()
	if q.activeWorkers > 0 {
		q.activeWorkers--
		q.retainedBytes -= inlineFrameMetaBytes
	}
	q.cond.Broadcast()
	q.mu.Unlock()
}

func (q *dirQueue) close() {
	q.mu.Lock()
	if !q.closed {
		q.closed = true
		for i := range q.pending {
			q.retainedBytes -= dirTaskSlotBytes
			q.releaseNodeLocked(q.pending[i].Node)
			q.pending[i] = fsmeta.DirTask{}
		}
		q.pending = nil
		q.cond.Broadcast()
	}
	q.mu.Unlock()
}

func (q *dirQueue) stats() (maxDepth int, peakBytes int64, finalBytes int64, finalNodes int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.maxPendingSeen, q.peakMetadataBytes, q.retainedBytes, len(q.liveNodes)
}

// Run executes a bounded, read-only scan enforcing fixed internal P0 resource
// bounds, handle ownership, shared ancestry memory accounting, aggregate
// finalization, and deterministic safety-first error precedence.
func Run[R Handle, W Handle](ctx context.Context, cfg RunConfig[R, W]) (RunResult, error) {
	return runWithLimits(ctx, cfg, defaultRunLimits())
}

func runWithLimits[R Handle, W Handle](ctx context.Context, cfg RunConfig[R, W], rawLim runLimits) (RunResult, error) {
	if cfg.Coordinator == nil || cfg.Source == nil || cfg.BatchSize <= 0 || cfg.BatchSize > maxBatchSize {
		return RunResult{}, ErrInvalidConfig
	}
	lim, err := validateRunLimits(rawLim)
	if err != nil {
		return RunResult{}, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	c := cfg.Coordinator
	if c.cfg.WorkerSlots <= 0 || c.cfg.TaskCapacity <= 0 {
		return RunResult{}, ErrInvalidConfig
	}

	// R-02 & R-03 invariant: never launch more workers than TaskCapacity or
	// the fixed internal worker ceiling, so activeWorkers <= maxInFlight always.
	effectiveWorkers := c.cfg.WorkerSlots
	if c.cfg.TaskCapacity < effectiveWorkers {
		effectiveWorkers = c.cfg.TaskCapacity
	}
	if lim.maxWorkers < effectiveWorkers {
		effectiveWorkers = lim.maxWorkers
	}

	initialStatus := c.Snapshot().Status
	switch initialStatus {
	case scanmodel.StatusIdle:
		if _, err := c.Start(); err != nil {
			return RunResult{Snapshot: c.Snapshot()}, err
		}
	case scanmodel.StatusRunning:
		// Already started (for example via Manager.Start).
	default:
		return RunResult{Snapshot: c.Snapshot()}, ErrInvalidTransition
	}

	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()

	c.setCancelHook(cancelRun)
	defer c.setCancelHook(nil)

	if ctx.Err() != nil || c.Snapshot().Status == scanmodel.StatusCancelling {
		c.RequestCancel()
		snap, finErr := c.Finalize()
		if finErr != nil {
			return RunResult{Snapshot: snap}, finErr
		}
		if ctx.Err() != nil {
			return RunResult{Snapshot: snap}, ctx.Err()
		}
		return RunResult{Snapshot: snap}, nil
	}

	anchor, err := cfg.Source.OpenRoot(runCtx, cfg.Request)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			c.RequestCancel()
			snap, finErr := c.Finalize()
			if finErr != nil {
				return RunResult{Snapshot: snap}, errors.Join(err, finErr)
			}
			return RunResult{Snapshot: snap}, err
		}
		snap, failErr := c.Fail()
		return RunResult{Snapshot: snap}, combineErrors(err, failErr)
	}

	var anchorClosed bool
	closeAnchor := func() {
		if !anchorClosed {
			anchorClosed = true
			_ = anchor.Close()
		}
	}
	defer closeAnchor()

	var emitMu sync.Mutex
	issueSink, _ := cfg.Aggregator.(IssueSink)
	deliverEntries := func(batch []fsmeta.Entry) error {
		if len(batch) == 0 {
			return nil
		}
		emitMu.Lock()
		defer emitMu.Unlock()
		if err := runCtx.Err(); err != nil {
			return err
		}
		if cfg.Aggregator != nil {
			if err := cfg.Aggregator.AddEntries(batch); err != nil {
				return err
			}
		}
		if cfg.OnEntries != nil {
			if err := cfg.OnEntries(batch); err != nil {
				return err
			}
		}
		return nil
	}
	deliverIssue := func(issue fsmeta.DirIssue) error {
		if issueSink == nil {
			return nil
		}
		emitMu.Lock()
		defer emitMu.Unlock()
		return issueSink.AddIssue(issue)
	}

	if cfg.Aggregator != nil || cfg.OnEntries != nil {
		rootEntry := fsmeta.Entry{
			Path:     cfg.Request.Path,
			Kind:     fsmeta.EntryKindDirectory,
			Identity: anchor.FileIdentity(),
			Mount:    anchor.MountIdentity(),
		}
		var rootEmitErr error
		func() {
			defer func() {
				if r := recover(); r != nil {
					rootEmitErr = ErrWorkerPanic
				}
			}()
			rootEmitErr = deliverEntries([]fsmeta.Entry{rootEntry})
		}()
		if rootEmitErr != nil {
			closeAnchor()
			if errors.Is(rootEmitErr, context.Canceled) || errors.Is(rootEmitErr, context.DeadlineExceeded) {
				c.RequestCancel()
				snap, finErr := c.Finalize()
				if finErr != nil {
					return RunResult{Snapshot: snap}, errors.Join(rootEmitErr, finErr)
				}
				return RunResult{Snapshot: snap}, rootEmitErr
			}
			snap, failErr := c.Fail()
			return RunResult{Snapshot: snap}, combineErrors(rootEmitErr, failErr)
		}
	}

	if err := c.AdvancePhase(scanmodel.PhaseAnalysis); err != nil {
		if c.Snapshot().Status == scanmodel.StatusCancelling {
			closeAnchor()
			snap, finErr := c.Finalize()
			if finErr != nil {
				return RunResult{Snapshot: snap}, errors.Join(context.Canceled, finErr)
			}
			return RunResult{Snapshot: snap}, context.Canceled
		}
		closeAnchor()
		snap, failErr := c.Fail()
		return RunResult{Snapshot: snap}, combineErrors(err, failErr)
	}

	type startedSlot struct {
		slot uint32
		inc  WorkerIncarnationID
	}
	started := make([]startedSlot, 0, effectiveWorkers)
	var startFatal error
	for slot := uint32(0); slot < uint32(effectiveWorkers); slot++ {
		inc, err := c.StartWorker(slot)
		if err != nil {
			if c.Snapshot().Status != scanmodel.StatusCancelling {
				startFatal = err
			}
			break
		}
		started = append(started, startedSlot{slot: slot, inc: inc})
	}
	if startFatal != nil {
		for _, s := range started {
			_ = c.StopWorker(s.slot)
		}
		closeAnchor()
		snap, failErr := c.Fail()
		return RunResult{Snapshot: snap}, combineErrors(startFatal, failErr)
	}
	if len(started) == 0 {
		closeAnchor()
		if c.Snapshot().Status == scanmodel.StatusCancelling || ctx.Err() != nil {
			c.RequestCancel()
			snap, finErr := c.Finalize()
			if finErr != nil {
				return RunResult{Snapshot: snap}, finErr
			}
			if ctx.Err() != nil {
				return RunResult{Snapshot: snap}, ctx.Err()
			}
			return RunResult{Snapshot: snap}, nil
		}
		snap, failErr := c.Fail()
		return RunResult{Snapshot: snap}, combineErrors(ErrInvalidConfig, failErr)
	}

	rootTask := fsmeta.DirTask{
		Node:             nil,
		ExpectedIdentity: anchor.FileIdentity(),
		ExpectedMount:    anchor.MountIdentity(),
	}
	queue, err := newDirQueue(lim, c.cfg.TaskCapacity, len(started), rootTask)
	if err != nil {
		for _, s := range started {
			_ = c.StopWorker(s.slot)
		}
		closeAnchor()
		snap, failErr := c.Fail()
		return RunResult{Snapshot: snap}, combineErrors(err, failErr)
	}
	transientBudget := newScanTransientBudget(lim.maxTransientBytes)
	stopAfter := context.AfterFunc(runCtx, queue.close)
	defer stopAfter()

	var (
		fatalMu      sync.Mutex
		fatalErrs    []error
		primaryFatal error
		skipSymlinks atomic.Uint64
		skipMounts   atomic.Uint64
		taskOrdinal  atomic.Uint64
		wg           sync.WaitGroup
	)
	scanID := c.Snapshot().ScanID

	recordFatal := func(err error) {
		if err == nil {
			return
		}
		fatalMu.Lock()
		fatalErrs = append(fatalErrs, err)
		if primaryFatal == nil || fatalRank(err) > fatalRank(primaryFatal) {
			primaryFatal = err
		}
		fatalMu.Unlock()
		queue.close()
		cancelRun()
	}

	var executeTask func(workerRoot W, inc WorkerIncarnationID, task fsmeta.DirTask, inlineDepth int) error
	executeTask = func(workerRoot W, inc WorkerIncarnationID, task fsmeta.DirTask, inlineDepth int) error {
		isInline := inlineDepth > 0
		taskFinished := false
		finishTask := func() {
			if !taskFinished {
				taskFinished = true
				queue.finishTask(task, isInline)
			}
		}
		defer func() {
			if r := recover(); r != nil {
				finishTask()
				panic(r)
			}
		}()

		if runCtx.Err() != nil {
			finishTask()
			return runCtx.Err()
		}

		id := TaskID{ScanID: scanID, Ordinal: taskOrdinal.Add(1)}
		if err := c.AdmitTask(id, inc); err != nil {
			finishTask()
			if errors.Is(err, ErrNotRunning) {
				queue.close()
				return context.Canceled
			}
			recordFatal(err)
			return err
		}

		sink := fsmeta.DirSink{
			OnEntries: deliverEntries,
			Budget:    transientBudget,
			OnIssue: func(issue fsmeta.DirIssue) error {
				if err := c.RecordError(mapDirIssue(issue)); err != nil {
					recordFatal(err)
					return err
				}
				if err := deliverIssue(issue); err != nil {
					recordFatal(err)
					return err
				}
				return nil
			},
			OnSubdir: func(subdir fsmeta.DirTask) error {
				if runCtx.Err() != nil {
					return runCtx.Err()
				}
				stolen, mustRun, err := queue.pushOrSteal(subdir, inlineDepth, lim.maxInlineDrain)
				if err != nil {
					if errors.Is(err, errQueueClosed) {
						if runCtx.Err() != nil {
							return runCtx.Err()
						}
						return context.Canceled
					}
					recordFatal(err)
					return err
				}
				if mustRun {
					if err := executeTask(workerRoot, inc, stolen, inlineDepth+1); err != nil {
						return err
					}
				}
				return nil
			},
		}

		skipped, err := cfg.Source.ReadDir(runCtx, workerRoot, task, cfg.BatchSize, sink)
		skipSymlinks.Add(skipped.Symlinks)
		skipMounts.Add(skipped.MountBoundaries)

		if err != nil {
			if accErr := c.AcceptResult(TaskResult{
				TaskID:      id,
				Incarnation: inc,
				Outcome:     TaskOutcomeFailed,
			}); accErr != nil {
				recordFatal(accErr)
			}
			finishTask()
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return err
			}
			if errors.Is(err, fsmeta.ErrBudgetExceeded) {
				err = combineErrors(ErrResourceLimit, err)
			}
			recordFatal(err)
			return err
		}

		if accErr := c.AcceptResult(TaskResult{
			TaskID:      id,
			Incarnation: inc,
			Outcome:     TaskOutcomeSucceeded,
		}); accErr != nil {
			finishTask()
			recordFatal(accErr)
			return accErr
		}
		finishTask()
		return nil
	}

	for _, s := range started {
		wg.Add(1)
		go func(slot uint32, inc WorkerIncarnationID) {
			var workerRoot W
			var haveRoot bool
			defer func() {
				if r := recover(); r != nil {
					recordFatal(ErrWorkerPanic)
				}
				if haveRoot {
					_ = workerRoot.Close()
				}
				_ = c.StopWorker(slot)
				queue.workerExit()
				wg.Done()
			}()

			if runCtx.Err() != nil {
				return
			}
			wr, err := cfg.Source.OpenWorkerRoot(runCtx, anchor)
			if err != nil {
				if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
					recordFatal(err)
				}
				return
			}
			workerRoot = wr
			haveRoot = true

			for {
				if runCtx.Err() != nil {
					return
				}
				task, ok := queue.pop()
				if !ok {
					return
				}
				if err := executeTask(workerRoot, inc, task, 0); err != nil {
					return
				}
			}
		}(s.slot, s.inc)
	}

	// Coordinator MUST wait for every worker to close its handles and exit
	// before closing the Root Anchor, deterministically closing the queue, and
	// finalizing the scan. Synchronous stopAfter() + queue.close() eliminates
	// any async AfterFunc scheduling race on cancellation or early worker exit.
	wg.Wait()
	closeAnchor()
	stopAfter()
	queue.close()

	maxQ, peakBytes, finalBytes, finalNodes := queue.stats()
	peakTransient, finalTransient := transientBudget.stats()
	result := RunResult{
		Skipped: fsmeta.SkipCounts{
			Symlinks:        skipSymlinks.Load(),
			MountBoundaries: skipMounts.Load(),
		},
		LaunchedWorkers:            len(started),
		MaxQueueDepth:              maxQ,
		PeakTaskMetadataBytes:      peakBytes,
		FinalRetainedMetadataBytes: finalBytes,
		FinalLiveAncestryNodes:     finalNodes,
		PeakTransientMemoryBytes:   peakTransient,
		FinalTransientMemoryBytes:  finalTransient,
	}

	fatalMu.Lock()
	errFatal := buildFatalError(primaryFatal, fatalErrs)
	fatalMu.Unlock()

	if errFatal != nil {
		snap, failErr := c.Fail()
		result.Snapshot = snap
		return result, combineErrors(errFatal, failErr)
	}

	if ctx.Err() != nil {
		c.RequestCancel()
	}

	if c.Snapshot().Status == scanmodel.StatusRunning {
		if err := c.AdvancePhase(scanmodel.PhaseAggregation); err != nil {
			snap, failErr := c.Fail()
			result.Snapshot = snap
			return result, combineErrors(err, failErr)
		}
	}

	if cfg.Aggregator != nil {
		if err := c.UpdateAggregate(cfg.Aggregator.Aggregate()); err != nil {
			snap, failErr := c.Fail()
			result.Snapshot = snap
			return result, combineErrors(err, failErr)
		}
	}

	snap, finErr := c.Finalize()
	result.Snapshot = snap
	if finErr != nil {
		if snap.Status == scanmodel.StatusCancelled && ctx.Err() != nil {
			return result, errors.Join(ctx.Err(), finErr)
		}
		return result, finErr
	}
	if snap.Status == scanmodel.StatusCancelled && ctx.Err() != nil {
		return result, ctx.Err()
	}
	return result, nil
}

// fatalRank defines deterministic fatal error precedence so safety invariant
// violations are never masked by worker panics or lower-priority errors.
func fatalRank(err error) int {
	switch {
	case errors.Is(err, fsmeta.ErrSafetyViolation):
		return 4
	case errors.Is(err, fsmeta.ErrUnsupportedCapability):
		return 3
	case errors.Is(err, ErrSequenceOverflow),
		errors.Is(err, ErrCounterOverflow),
		errors.Is(err, ErrResourceLimit),
		errors.Is(err, fsmeta.ErrBudgetExceeded),
		errors.Is(err, ErrInvalidTransition),
		errors.Is(err, ErrAlreadyTerminal),
		errors.Is(err, ErrStaleWorker),
		errors.Is(err, ErrDuplicateResult),
		errors.Is(err, ErrUnknownTask),
		errors.Is(err, ErrLateResult),
		errors.Is(err, ErrInvalidDedupState):
		return 2
	case errors.Is(err, ErrWorkerPanic):
		return 1
	default:
		return 0
	}
}

func buildFatalError(primary error, all []error) error {
	if primary == nil {
		return nil
	}
	if len(all) <= 1 {
		return primary
	}
	ordered := make([]error, 0, len(all))
	ordered = append(ordered, primary)
	for _, err := range all {
		if err == nil || err == primary {
			continue
		}
		ordered = append(ordered, err)
	}
	if len(ordered) == 1 {
		return primary
	}
	return errors.Join(ordered...)
}

func combineErrors(primary, secondary error) error {
	if secondary == nil {
		return primary
	}
	if primary == nil {
		return secondary
	}
	return errors.Join(primary, secondary)
}

func mapDirIssue(issue fsmeta.DirIssue) scanmodel.ErrorSample {
	class := scanmodel.ErrClassIO
	msg := "filesystem I/O error"
	switch issue.Kind {
	case fsmeta.IssuePermissionDenied:
		class = scanmodel.ErrClassPermissionDenied
		msg = "permission denied"
	case fsmeta.IssueNotFound:
		class = scanmodel.ErrClassNotFound
		msg = "entry not found"
	case fsmeta.IssueUnsupported:
		class = scanmodel.ErrClassUnsupported
		msg = "unsupported filesystem capability"
	case fsmeta.IssueResourceLimit:
		class = scanmodel.ErrClassResourceLimit
		msg = "resource limit reached"
	}

	op := scanmodel.OpReadDir
	switch issue.Op {
	case fsmeta.IssueOpOpenDir:
		op = scanmodel.OpOpenDir
	case fsmeta.IssueOpStatEntry:
		op = scanmodel.OpStatEntry
	}

	return scanmodel.ErrorSample{
		Class:   class,
		Op:      op,
		Path:    issue.Path,
		Message: msg,
	}
}
