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
)

var (
	// ErrInvalidRootPath indicates an empty, whitespace-only, or NUL-containing
	// root path rejected before scan admission.
	ErrInvalidRootPath = errors.New("app: invalid scan root path")

	// ErrShuttingDown indicates the desktop application is shutting down and no
	// new scans may be started.
	ErrShuttingDown = errors.New("app: scan service is shutting down")
)

// EventEmitter is the narrow event dispatch port satisfied structurally by
// Wails v3's application EventManager without importing Wails into internal/app.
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

type scanRuntime struct {
	manager          *scan.Manager
	runFn            runScanFunc
	progressInterval time.Duration
	nowFn            func() time.Time

	emitMu  sync.RWMutex
	emitter EventEmitter

	mu           sync.Mutex
	shuttingDown bool
	nextID       uint64
	activeScanID string
	activeCancel context.CancelFunc
	activeDone   chan struct{}
	latest       *contracts.ScanSnapshot
	lastResult   *scan.RunResult
}

// NewScanAppWithSource constructs the production composition root for any
// MetadataSource and returns separated RPC (ScanService) and lifecycle
// (ScanLifecycle) handles.
func NewScanAppWithSource[R scan.Handle, W scan.Handle](source scan.MetadataSource[R, W]) (*ScanService, *ScanLifecycle) {
	if source == nil {
		panic("app: nil metadata source")
	}
	rt := &scanRuntime{
		manager:          scan.NewManager(),
		progressInterval: defaultProgressInterval,
		nowFn:            time.Now,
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
		HardlinkCapacity: defaultHardlinkCapacity,
		TopFileCapacity:  defaultTopFileCapacity,
	})
	if err != nil {
		rt.abortStart(done, cancelRun)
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
		rt.abortStart(done, cancelRun)
		return contracts.ScanSnapshot{}, err
	}

	initialSnap, err := MapScanSnapshot(coord.Snapshot())
	if err != nil {
		_, _ = coord.Fail()
		rt.abortStart(done, cancelRun)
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
		snap, err := rt.manager.Snapshot(scanID)
		if err != nil {
			return contracts.ScanSnapshot{}, err
		}
		return MapScanSnapshot(snap)
	}

	rt.mu.Lock()
	activeID := rt.activeScanID
	var latestCopy *contracts.ScanSnapshot
	if rt.latest != nil {
		cp := cloneContractSnapshot(*rt.latest)
		latestCopy = &cp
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
	if done == nil {
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (rt *scanRuntime) abortStart(done chan struct{}, cancel context.CancelFunc) {
	cancel()
	rt.mu.Lock()
	if rt.activeDone == done {
		rt.activeScanID = ""
		rt.activeCancel = nil
		rt.activeDone = nil
	}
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
	defer func() {
		cancelRun()
		rt.mu.Lock()
		if rt.activeDone == done {
			rt.activeScanID = ""
			rt.activeCancel = nil
			rt.activeDone = nil
		}
		rt.mu.Unlock()
		close(done)
	}()

	var lastProgress time.Time
	onEntries := func(_ []fsmeta.Entry) error {
		now := rt.nowFn()
		if !lastProgress.IsZero() && now.Sub(lastProgress) < rt.progressInterval {
			return nil
		}
		lastProgress = now
		// Coalesced progress hint: ignore sequence-overflow or already-terminal
		// errors here so traversal is never aborted by a progress hint.
		_ = coord.UpdateAggregate(agg.Aggregate())
		return nil
	}

	res, _ := rt.runFn(runCtx, coord, agg, rootPath, onEntries)

	// Retry terminal event delivery once if the initial commit encountered a
	// transient sink error (no-op when already delivered).
	_ = coord.FlushTerminal()

	dto, err := MapScanSnapshot(res.Snapshot)
	rt.mu.Lock()
	resCopy := res
	rt.lastResult = &resCopy
	if err == nil {
		dtoCopy := cloneContractSnapshot(dto)
		rt.latest = &dtoCopy
	}
	rt.mu.Unlock()
}

func (rt *scanRuntime) emitEvent(name string, payload any) {
	rt.emitMu.RLock()
	emitter := rt.emitter
	rt.emitMu.RUnlock()
	if emitter != nil {
		emitter.Emit(name, payload)
	}
}

type bridgeEventSink struct {
	rt *scanRuntime
}

func (b *bridgeEventSink) Emit(event scan.Event) error {
	switch event.Kind {
	case scan.EventKindProgress:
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
		b.rt.emitEvent(contracts.EventNameScanTerminal, dto)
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
