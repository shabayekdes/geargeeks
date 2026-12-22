package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/shabayekdes/geargeeks/internal/contracts"
	"github.com/shabayekdes/geargeeks/internal/storage/analyzer"
	"github.com/shabayekdes/geargeeks/internal/storage/fsmeta"
	"github.com/shabayekdes/geargeeks/internal/storage/scan"
	"github.com/shabayekdes/geargeeks/internal/storage/scanmodel"
)

// Fixed internal composition defaults, all strictly within Phase 2 P0 bounds.
const (
	defaultWorkerSlots         = 4
	defaultTaskCapacity        = 64
	defaultBatchSize           = 256
	defaultErrorSampleCapacity = 100
	defaultHardlinkCapacity    = 100_000
	defaultTopFileCapacity     = 100
	defaultProgressInterval    = 50 * time.Millisecond

	// Approved OD-4B-1 bounded in-memory directory index limits.
	defaultMaxIndexedDirectories         = 100_000
	defaultMaxDirectChildrenPerDir       = 200
	defaultMaxTotalRetainedDirectEntries = 150_000

	// defaultRetainedDirectoryIndexes bounds heavy in-memory directory index
	// retention independently of defaultRetainedSnapshots (OD-4B-3: active scan
	// plus the latest 1 completed scan).
	defaultRetainedDirectoryIndexes = 1

	// defaultRetainedSnapshots bounds the ephemeral in-memory completed
	// snapshot cache (FIFO eviction). Completed snapshots are never persisted
	// to disk or SQLite; once evicted, lookups return scan.ErrScanNotFound.
	defaultRetainedSnapshots = 16
)

var (
	// ErrInvalidRootPath indicates an empty, whitespace-only, or NUL-containing
	// root path rejected before scan admission.
	ErrInvalidRootPath = errors.New("app: invalid scan root path")

	// ErrShuttingDown indicates the desktop application is shutting down and no
	// new scans may be started.
	ErrShuttingDown = errors.New("app: scan service is shutting down")

	// ErrTerminalEventDelivery reports that the configured desktop event
	// emitter cancelled delivery of the terminal scan event.
	ErrTerminalEventDelivery = errors.New("app: terminal event delivery cancelled")
)

// EventEmitter is the narrow event dispatch port satisfied structurally by
// Wails v3's application EventManager without importing Wails into internal/app.
// Following Wails v3 EventManager.Emit semantics, the bool return reports
// whether event delivery was cancelled (false = delivered/not cancelled).
type EventEmitter interface {
	Emit(name string, data ...any) bool
}

// ScanService exposes ONLY the Wails-bound desktop RPC methods.
// Lifecycle orchestration (event emitter wiring and shutdown) lives on the
// separate ScanLifecycle handle so Wails bindings never expose lifecycle APIs.
type ScanService struct {
	rt *scanRuntime
}

// ScanLifecycle owns application lifecycle integration (event emitter wiring
// and graceful shutdown) and is never bound as a Wails RPC service.
type ScanLifecycle struct {
	rt *scanRuntime
}

type runScanFunc func(
	ctx context.Context,
	coord *scan.Coordinator,
	agg *analyzer.Analyzer,
	rootPath string,
	onEntries func([]fsmeta.Entry) error,
) (scan.RunResult, error)

// scanExecutionOutcome records the consistent terminal snapshot and explicit
// execution/delivery diagnostics for one completed scan run in memory.
type scanExecutionOutcome struct {
	ScanID            string
	Snapshot          scanmodel.Snapshot
	RunErr            error
	FlushErr          error
	MapErr            error
	TerminalCommitted bool
	Result            scan.RunResult
}

type scanRuntime struct {
	manager               *scan.Manager
	runFn                 runScanFunc
	progressInterval      time.Duration
	retainedLimit         int
	retainedDirIndexLimit int
	nowFn                 func() time.Time

	emitMu  sync.RWMutex
	emitter EventEmitter

	mu             sync.Mutex
	shuttingDown   bool
	nextID         uint64
	activeScanID   string
	activeCancel   context.CancelFunc
	activeDone     chan struct{}
	completedOrder []string
	dirIndexOrder  []string
	completed      map[string]contracts.ScanSnapshot
	outcomes       map[string]scanExecutionOutcome
	analyzers      map[string]*analyzer.Analyzer
	lastResult     *scan.RunResult
	lastOutcome    *scanExecutionOutcome
}

// NewScanAppWithSource constructs the production composition root for any
// MetadataSource and returns separated RPC (ScanService) and lifecycle
// (ScanLifecycle) handles.
func NewScanAppWithSource[R scan.Handle, W scan.Handle](source scan.MetadataSource[R, W]) (*ScanService, *ScanLifecycle) {
	if source == nil {
		panic("app: nil metadata source")
	}
	rt := &scanRuntime{
		manager:               scan.NewManager(),
		progressInterval:      defaultProgressInterval,
		retainedLimit:         defaultRetainedSnapshots,
		retainedDirIndexLimit: defaultRetainedDirectoryIndexes,
		nowFn:                 time.Now,
		completed:             make(map[string]contracts.ScanSnapshot, defaultRetainedSnapshots),
		outcomes:              make(map[string]scanExecutionOutcome, defaultRetainedSnapshots),
		analyzers:             make(map[string]*analyzer.Analyzer, defaultRetainedSnapshots+1),
		runFn: func(
			ctx context.Context,
			coord *scan.Coordinator,
			agg *analyzer.Analyzer,
			rootPath string,
			onEntries func([]fsmeta.Entry) error,
		) (scan.RunResult, error) {
			return scan.Run(ctx, scan.RunConfig[R, W]{
				Coordinator: coord,
				Source:      source,
				Request:     fsmeta.RootRequest{Path: rootPath},
				BatchSize:   defaultBatchSize,
				Aggregator:  agg,
				OnEntries:   onEntries,
			})
		},
	}
	return &ScanService{rt: rt}, &ScanLifecycle{rt: rt}
}

// StartScan validates the root path input, admits a single active scan under
// the one-active-scan invariant, launches bounded read-only traversal, and
// returns the initial authoritative snapshot.
func (s *ScanService) StartScan(rootPath string) (contracts.ScanSnapshot, error) {
	if strings.TrimSpace(rootPath) == "" || strings.ContainsRune(rootPath, 0) {
		return contracts.ScanSnapshot{}, ErrInvalidRootPath
	}

	rt := s.rt
	rt.mu.Lock()
	if rt.shuttingDown {
		rt.mu.Unlock()
		return contracts.ScanSnapshot{}, ErrShuttingDown
	}
	if rt.activeDone != nil {
		rt.mu.Unlock()
		return contracts.ScanSnapshot{}, scan.ErrScanActive
	}

	rt.nextID++
	scanID := fmt.Sprintf("scan-%d", rt.nextID)
	runCtx, cancelRun := context.WithCancel(context.Background())
	done := make(chan struct{})
	rt.activeScanID = scanID
	rt.activeCancel = cancelRun
	rt.activeDone = done
	rt.mu.Unlock()

	agg, err := analyzer.New(analyzer.Config{
		RootPath:                      rootPath,
		HardlinkCapacity:              defaultHardlinkCapacity,
		TopFileCapacity:               defaultTopFileCapacity,
		MaxIndexedDirectories:         defaultMaxIndexedDirectories,
		MaxDirectChildrenPerDir:       defaultMaxDirectChildrenPerDir,
		MaxTotalRetainedDirectEntries: defaultMaxTotalRetainedDirectEntries,
	})
	if err != nil {
		rt.abortStart(scanID, nil, done, cancelRun)
		return contracts.ScanSnapshot{}, err
	}

	sink := &bridgeEventSink{rt: rt}
	coord, err := rt.manager.Start(scan.Config{
		ScanID:              scanID,
		TaskCapacity:        defaultTaskCapacity,
		WorkerSlots:         defaultWorkerSlots,
		ErrorSampleCapacity: defaultErrorSampleCapacity,
		EventSink:           sink,
	})
	if err != nil {
		rt.abortStart(scanID, agg, done, cancelRun)
		return contracts.ScanSnapshot{}, err
	}

	// Retain the analyzer under the exact ScanID immediately after Manager
	// admission so bounded queries may observe an active scan safely.
	rt.mu.Lock()
	rt.analyzers[scanID] = agg
	rt.mu.Unlock()

	initialSnap, err := MapScanSnapshot(coord.Snapshot())
	if err != nil {
		_, _ = coord.Fail()
		rt.abortStart(scanID, agg, done, cancelRun)
		return contracts.ScanSnapshot{}, err
	}

	go rt.executeScan(runCtx, cancelRun, done, coord, agg, rootPath)

	return initialSnap, nil
}

// GetScanStatus returns the authoritative snapshot for scanID. When scanID is
// empty, it returns the active scan snapshot, the latest terminal snapshot, or
// an idle snapshot if no scan has run yet.
func (s *ScanService) GetScanStatus(scanID string) (contracts.ScanSnapshot, error) {
	rt := s.rt
	if scanID != "" {
		if snap, err := rt.manager.Snapshot(scanID); err == nil {
			return MapScanSnapshot(snap)
		} else if !errors.Is(err, scan.ErrScanNotFound) {
			return contracts.ScanSnapshot{}, err
		}

		rt.mu.Lock()
		retained, ok := rt.completed[scanID]
		rt.mu.Unlock()
		if !ok {
			return contracts.ScanSnapshot{}, scan.ErrScanNotFound
		}
		return cloneContractSnapshot(retained), nil
	}

	rt.mu.Lock()
	activeID := rt.activeScanID
	var latestCopy *contracts.ScanSnapshot
	if len(rt.completedOrder) > 0 {
		newestID := rt.completedOrder[len(rt.completedOrder)-1]
		if snap, ok := rt.completed[newestID]; ok {
			cp := cloneContractSnapshot(snap)
			latestCopy = &cp
		}
	}
	rt.mu.Unlock()

	if activeID != "" {
		if snap, err := rt.manager.Snapshot(activeID); err == nil {
			return MapScanSnapshot(snap)
		}
	}
	if latestCopy != nil {
		return *latestCopy, nil
	}
	return idleScanSnapshot(), nil
}

// CancelScan requests idempotent cooperative cancellation for scanID and
// returns the authoritative snapshot.
func (s *ScanService) CancelScan(scanID string) (contracts.ScanSnapshot, error) {
	rt := s.rt
	targetID := scanID
	if strings.TrimSpace(targetID) == "" {
		rt.mu.Lock()
		targetID = rt.activeScanID
		rt.mu.Unlock()
		if targetID == "" {
			return contracts.ScanSnapshot{}, scan.ErrScanNotFound
		}
	}

	snap, err := rt.manager.Cancel(targetID)
	if err != nil {
		return contracts.ScanSnapshot{}, err
	}
	return MapScanSnapshot(snap)
}

// SetEventEmitter attaches or clears the Wails event emitter used for
// scan:progress and scan:terminal delivery.
func (l *ScanLifecycle) SetEventEmitter(emitter EventEmitter) {
	l.rt.emitMu.Lock()
	l.rt.emitter = emitter
	l.rt.emitMu.Unlock()
}

// Shutdown prevents any new scans from starting, cancels any active scan, and
// waits for all worker goroutines, directory handles, and terminal finalization
// to complete or until ctx expires. It is safe to call repeatedly.
func (l *ScanLifecycle) Shutdown(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	rt := l.rt
	rt.mu.Lock()
	rt.shuttingDown = true
	activeID := rt.activeScanID
	cancel := rt.activeCancel
	done := rt.activeDone
	rt.mu.Unlock()

	if activeID != "" {
		_, _ = rt.manager.Cancel(activeID)
	}
	if cancel != nil {
		cancel()
	}
	if done != nil {
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	// Release all retained directory indexes on application shutdown so no
	// ephemeral directory trees or path details linger in memory (OD-4B-3).
	rt.releaseAllDirectoryIndexes()
	return nil
}

func (rt *scanRuntime) releaseAllDirectoryIndexes() {
	rt.mu.Lock()
	toRelease := make([]*analyzer.Analyzer, 0, len(rt.analyzers))
	for _, agg := range rt.analyzers {
		if agg != nil {
			toRelease = append(toRelease, agg)
		}
	}
	rt.dirIndexOrder = nil
	rt.mu.Unlock()
	for _, agg := range toRelease {
		agg.ReleaseDirectoryIndex()
	}
}

func (rt *scanRuntime) abortStart(scanID string, agg *analyzer.Analyzer, done chan struct{}, cancel context.CancelFunc) {
	cancel()
	if agg != nil {
		agg.Seal()
		agg.ReleaseDirectoryIndex()
	}
	rt.mu.Lock()
	if rt.activeDone == done {
		rt.activeScanID = ""
		rt.activeCancel = nil
		rt.activeDone = nil
	}
	delete(rt.analyzers, scanID)
	rt.mu.Unlock()
	close(done)
}

func (rt *scanRuntime) executeScan(
	runCtx context.Context,
	cancelRun context.CancelFunc,
	done chan struct{},
	coord *scan.Coordinator,
	agg *analyzer.Analyzer,
	rootPath string,
) {
	scanID := coord.Snapshot().ScanID
	recorded := false
	defer func() {
		cancelRun()
		if !recorded {
			agg.Seal()
			agg.ReleaseDirectoryIndex()
		}
		rt.mu.Lock()
		if !recorded && scanID != "" {
			delete(rt.analyzers, scanID)
		}
		if rt.activeDone == done {
			rt.activeScanID = ""
			rt.activeCancel = nil
			rt.activeDone = nil
		}
		rt.mu.Unlock()
		close(done)
	}()

	// Keep the Coordinator's aggregate synchronized with every accepted batch.
	// UI progress notification coalescing is performed independently in
	// bridgeEventSink so batch-level aggregate accuracy is never throttled.
	onEntries := func(_ []fsmeta.Entry) error {
		if err := coord.UpdateAggregate(agg.Aggregate()); err != nil {
			// Do not abort traversal on non-fatal state/sequence progress
			// boundary conditions; scan.Run's final UpdateAggregate/Finalize
			// remains authoritative.
			if errors.Is(err, scan.ErrSequenceOverflow) ||
				errors.Is(err, scan.ErrAlreadyTerminal) ||
				errors.Is(err, scan.ErrNotRunning) {
				return nil
			}
			return err
		}
		return nil
	}

	res, runErr := rt.runFn(runCtx, coord, agg, rootPath, onEntries)

	// Reconcile against the Coordinator's authoritative snapshot. Never attempt
	// to overwrite or fabricate a new status when the Coordinator has already
	// committed an immutable terminal state.
	authSnap := coord.Snapshot()
	if !authSnap.Status.Terminal() {
		var termErr error
		if runCtx.Err() != nil || authSnap.Status == scanmodel.StatusCancelling {
			coord.RequestCancel()
			authSnap, termErr = coord.Finalize()
		} else {
			authSnap, termErr = coord.Fail()
		}
		if termErr != nil && !errors.Is(termErr, scan.ErrAlreadyTerminal) {
			runErr = errors.Join(runErr, termErr)
		}
		authSnap = coord.Snapshot()
	}

	res.Snapshot = authSnap

	// Once scan.Run has stopped all workers and the Coordinator has committed a
	// terminal state, seal the analyzer to release the temporary hardlink
	// identity map while keeping the bounded candidate heaps queryable. If the
	// scan failed before opening/indexing even the root directory, release the
	// unused directory index so it never reports a fabricated 0 B root or evicts
	// a prior completed scan's valid directory index.
	retainDirIndex := true
	if authSnap.Status.Terminal() {
		agg.Seal()
		if authSnap.Status == scanmodel.StatusFailed && authSnap.Aggregate.Directories == 0 && authSnap.Errors.Total == 0 {
			agg.ReleaseDirectoryIndex()
			retainDirIndex = false
		}
	}

	// Retry terminal event delivery once if the initial commit encountered a
	// transient sink error (no-op when already delivered or sequence-exhausted).
	flushErr := coord.FlushTerminal()

	dto, mapErr := MapScanSnapshot(authSnap)
	outcome := scanExecutionOutcome{
		ScanID:            authSnap.ScanID,
		Snapshot:          authSnap,
		RunErr:            runErr,
		FlushErr:          flushErr,
		MapErr:            mapErr,
		TerminalCommitted: authSnap.Status.Terminal(),
		Result:            res,
	}

	var toReleaseDirIndexes []*analyzer.Analyzer
	rt.mu.Lock()
	resCopy := res
	rt.lastResult = &resCopy
	outcomeCopy := outcome
	rt.lastOutcome = &outcomeCopy
	if authSnap.Status.Terminal() {
		toReleaseDirIndexes = rt.recordCompletedLocked(dto, mapErr == nil, outcomeCopy, retainDirIndex)
		recorded = true
	}
	rt.mu.Unlock()

	for _, evictedAgg := range toReleaseDirIndexes {
		evictedAgg.ReleaseDirectoryIndex()
	}
}

func (rt *scanRuntime) recordCompletedLocked(dto contracts.ScanSnapshot, hasDTO bool, outcome scanExecutionOutcome, retainDirIndex bool) []*analyzer.Analyzer {
	scanID := outcome.ScanID
	if scanID == "" {
		return nil
	}
	limit := rt.retainedLimit
	if limit <= 0 {
		limit = defaultRetainedSnapshots
	}
	dirLimit := rt.retainedDirIndexLimit
	if dirLimit <= 0 {
		dirLimit = defaultRetainedDirectoryIndexes
	}
	if _, exists := rt.outcomes[scanID]; !exists {
		rt.completedOrder = append(rt.completedOrder, scanID)
		if retainDirIndex {
			rt.dirIndexOrder = append(rt.dirIndexOrder, scanID)
		}
	}
	if hasDTO {
		rt.completed[scanID] = cloneContractSnapshot(dto)
	}
	rt.outcomes[scanID] = outcome

	var releaseDirIndexes []*analyzer.Analyzer
	for len(rt.dirIndexOrder) > dirLimit {
		evictedDirID := rt.dirIndexOrder[0]
		rt.dirIndexOrder = rt.dirIndexOrder[1:]
		if agg, ok := rt.analyzers[evictedDirID]; ok && agg != nil {
			releaseDirIndexes = append(releaseDirIndexes, agg)
		}
	}

	for len(rt.completedOrder) > limit {
		evicted := rt.completedOrder[0]
		rt.completedOrder = rt.completedOrder[1:]
		if agg, ok := rt.analyzers[evicted]; ok && agg != nil {
			releaseDirIndexes = append(releaseDirIndexes, agg)
		}
		delete(rt.completed, evicted)
		delete(rt.outcomes, evicted)
		delete(rt.analyzers, evicted)
	}
	return releaseDirIndexes
}

func (rt *scanRuntime) emitEvent(name string, payload any) bool {
	rt.emitMu.RLock()
	emitter := rt.emitter
	rt.emitMu.RUnlock()
	if emitter == nil {
		return false
	}
	return emitter.Emit(name, payload)
}

// bridgeEventSink translates Coordinator events into Wails DTO notifications
// and coalesces high-frequency scan:progress UI hints independently of
// Coordinator aggregate updates. Terminal events are never coalesced.
type bridgeEventSink struct {
	rt *scanRuntime

	mu         sync.Mutex
	lastEmit   time.Time
	lastPhase  scanmodel.Phase
	lastStatus scanmodel.Status
}

func (b *bridgeEventSink) Emit(event scan.Event) error {
	switch event.Kind {
	case scan.EventKindProgress:
		now := b.rt.nowFn()
		b.mu.Lock()
		shouldEmit := b.lastEmit.IsZero() ||
			event.Snapshot.Status != b.lastStatus ||
			event.Snapshot.Phase != b.lastPhase ||
			now.Sub(b.lastEmit) >= b.rt.progressInterval
		if shouldEmit {
			b.lastEmit = now
			b.lastPhase = event.Snapshot.Phase
			b.lastStatus = event.Snapshot.Status
		}
		b.mu.Unlock()
		if !shouldEmit {
			return nil
		}

		dto, err := MapProgressEvent(event)
		if err != nil {
			return err
		}
		b.rt.emitEvent(contracts.EventNameScanProgress, dto)
		return nil
	case scan.EventKindTerminal:
		dto, err := MapTerminalEvent(event)
		if err != nil {
			return err
		}
		if cancelled := b.rt.emitEvent(contracts.EventNameScanTerminal, dto); cancelled {
			return ErrTerminalEventDelivery
		}
		return nil
	default:
		return nil
	}
}

func idleScanSnapshot() contracts.ScanSnapshot {
	return contracts.ScanSnapshot{
		Status:     string(scanmodel.StatusIdle),
		DedupState: string(scanmodel.DedupExact),
		Errors: contracts.ScanErrorSummary{
			ByClass: make([]contracts.ErrorClassCount, 0),
			Samples: make([]contracts.ScanErrorSample, 0),
		},
	}
}

func cloneContractSnapshot(in contracts.ScanSnapshot) contracts.ScanSnapshot {
	out := in
	out.Errors.ByClass = make([]contracts.ErrorClassCount, len(in.Errors.ByClass))
	copy(out.Errors.ByClass, in.Errors.ByClass)
	out.Errors.Samples = make([]contracts.ScanErrorSample, len(in.Errors.Samples))
	copy(out.Errors.Samples, in.Errors.Samples)
	return out
}
