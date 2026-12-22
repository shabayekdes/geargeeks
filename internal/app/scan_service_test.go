package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shabayekdes/geargeeks/internal/contracts"
	"github.com/shabayekdes/geargeeks/internal/storage/analyzer"
	"github.com/shabayekdes/geargeeks/internal/storage/fsmeta"
	"github.com/shabayekdes/geargeeks/internal/storage/scan"
	"github.com/shabayekdes/geargeeks/internal/storage/scanmodel"
)

type emittedEvent struct {
	name    string
	payload any
}

type recordingEmitter struct {
	mu       sync.Mutex
	events   []emittedEvent
	terminal chan contracts.ScanTerminalEvent
	// cancelFn optionally returns true (matching Wails EventManager.Emit
	// cancellation semantics) to simulate terminal/progress delivery failure.
	cancelFn func(name string, payload any) bool
}

func newRecordingEmitter() *recordingEmitter {
	return &recordingEmitter{
		terminal: make(chan contracts.ScanTerminalEvent, 16),
	}
}

func (e *recordingEmitter) Emit(name string, data ...any) bool {
	var payload any
	if len(data) > 0 {
		payload = data[0]
	}
	cancelled := false
	if e.cancelFn != nil {
		cancelled = e.cancelFn(name, payload)
	}
	e.mu.Lock()
	e.events = append(e.events, emittedEvent{name: name, payload: payload})
	e.mu.Unlock()
	if !cancelled && name == contracts.EventNameScanTerminal {
		if term, ok := payload.(contracts.ScanTerminalEvent); ok {
			e.terminal <- term
		}
	}
	return cancelled
}

func (e *recordingEmitter) snapshot() []emittedEvent {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]emittedEvent, len(e.events))
	copy(out, e.events)
	return out
}

func (e *recordingEmitter) waitTerminal(t *testing.T) contracts.ScanTerminalEvent {
	t.Helper()
	select {
	case ev := <-e.terminal:
		return ev
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for scan:terminal event")
		return contracts.ScanTerminalEvent{}
	}
}

type fakeHandle struct {
	id     fsmeta.FileIdentity
	mount  fsmeta.MountIdentity
	closed atomic.Bool
}

func (h *fakeHandle) FileIdentity() fsmeta.FileIdentity   { return h.id }
func (h *fakeHandle) MountIdentity() fsmeta.MountIdentity { return h.mount }
func (h *fakeHandle) Close() error {
	h.closed.Store(true)
	return nil
}

type fakeSource struct {
	mu            sync.Mutex
	anchor        *fakeHandle
	workers       []*fakeHandle
	openRootCalls atomic.Int64
	openWorkCalls atomic.Int64
	readDirCalls  atomic.Int64
	readDirFn     func(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error)
}

func (s *fakeSource) OpenRoot(_ context.Context, _ fsmeta.RootRequest) (*fakeHandle, error) {
	s.openRootCalls.Add(1)
	h := &fakeHandle{
		id:    fsmeta.FileIdentity{Availability: fsmeta.IdentityAvailable, VolumeID: 1, FileID: 1, Links: 1},
		mount: fsmeta.MountIdentity{Kind: fsmeta.MountIDUnique, Value: 100},
	}
	s.mu.Lock()
	s.anchor = h
	s.mu.Unlock()
	return h, nil
}

func (s *fakeSource) OpenWorkerRoot(_ context.Context, anchor *fakeHandle) (*fakeHandle, error) {
	s.openWorkCalls.Add(1)
	h := &fakeHandle{id: anchor.id, mount: anchor.mount}
	s.mu.Lock()
	s.workers = append(s.workers, h)
	s.mu.Unlock()
	return h, nil
}

func (s *fakeSource) ReadDir(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
	s.readDirCalls.Add(1)
	if s.readDirFn != nil {
		return s.readDirFn(ctx, root, task, batchSize, sink)
	}
	return fsmeta.SkipCounts{}, nil
}

func (s *fakeSource) assertAllHandlesClosed(t *testing.T) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.anchor != nil && !s.anchor.closed.Load() {
		t.Fatal("root anchor handle was not closed")
	}
	for i, w := range s.workers {
		if !w.closed.Load() {
			t.Fatalf("worker handle %d was not closed", i)
		}
	}
}

func waitActiveDone(t *testing.T, svc *ScanService) {
	t.Helper()
	svc.rt.mu.Lock()
	done := svc.rt.activeDone
	svc.rt.mu.Unlock()
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for active scan goroutine exit")
	}
}

func lastOutcome(svc *ScanService) *scanExecutionOutcome {
	svc.rt.mu.Lock()
	defer svc.rt.mu.Unlock()
	if svc.rt.lastOutcome == nil {
		return nil
	}
	cp := *svc.rt.lastOutcome
	return &cp
}

func makeRegularEntry(path string, fileID uint64, logical, allocated int64) fsmeta.Entry {
	return fsmeta.Entry{
		Path:          path,
		Kind:          fsmeta.EntryKindRegular,
		Size:          logical,
		AllocatedSize: allocated,
		Identity: fsmeta.FileIdentity{
			Availability: fsmeta.IdentityAvailable,
			VolumeID:     1,
			FileID:       fileID,
			Links:        1,
		},
	}
}

func TestScanServiceExportsOnlyApprovedRPCMethods(t *testing.T) {
	typ := reflect.TypeOf(&ScanService{})
	got := make([]string, 0, typ.NumMethod())
	for i := 0; i < typ.NumMethod(); i++ {
		got = append(got, typ.Method(i).Name)
	}
	sort.Strings(got)
	want := []string{"CancelScan", "GetScanStatus", "StartScan"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ScanService exported methods = %v, want %v (lifecycle methods must stay on ScanLifecycle)", got, want)
	}

	lcTyp := reflect.TypeOf(&ScanLifecycle{})
	gotLC := make([]string, 0, lcTyp.NumMethod())
	for i := 0; i < lcTyp.NumMethod(); i++ {
		gotLC = append(gotLC, lcTyp.Method(i).Name)
	}
	sort.Strings(gotLC)
	wantLC := []string{"SetEventEmitter", "Shutdown"}
	if !reflect.DeepEqual(gotLC, wantLC) {
		t.Fatalf("ScanLifecycle exported methods = %v, want %v", gotLC, wantLC)
	}
}

func TestScanServiceValidationIdleAndSingleActiveScan(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var enteredOnce sync.Once

	src := &fakeSource{
		readDirFn: func(ctx context.Context, _ *fakeHandle, _ fsmeta.DirTask, _ int, _ fsmeta.DirSink) (fsmeta.SkipCounts, error) {
			enteredOnce.Do(func() { close(entered) })
			select {
			case <-release:
				return fsmeta.SkipCounts{}, nil
			case <-ctx.Done():
				return fsmeta.SkipCounts{}, ctx.Err()
			}
		},
	}
	svc, lc := NewScanAppWithSource(src)
	emitter := newRecordingEmitter()
	lc.SetEventEmitter(emitter)

	idle, err := svc.GetScanStatus("")
	if err != nil {
		t.Fatalf("GetScanStatus(empty): %v", err)
	}
	if idle.Status != string(scanmodel.StatusIdle) || idle.Errors.ByClass == nil || idle.Errors.Samples == nil {
		t.Fatalf("idle snapshot = %+v, want idle with non-nil slices", idle)
	}
	if _, err := svc.GetScanStatus("scan-999"); !errors.Is(err, scan.ErrScanNotFound) {
		t.Fatalf("GetScanStatus(unknown) err = %v, want ErrScanNotFound", err)
	}
	if _, err := svc.CancelScan(""); !errors.Is(err, scan.ErrScanNotFound) {
		t.Fatalf("CancelScan(idle) err = %v, want ErrScanNotFound", err)
	}
	for _, badRoot := range []string{"", "   ", "/tmp/bad\x00path"} {
		if _, err := svc.StartScan(badRoot); !errors.Is(err, ErrInvalidRootPath) {
			t.Fatalf("StartScan(%q) err = %v, want ErrInvalidRootPath", badRoot, err)
		}
	}

	started, err := svc.StartScan("/safe/root")
	if err != nil {
		t.Fatalf("StartScan: %v", err)
	}
	if !strings.HasPrefix(started.ScanID, "scan-") || strings.Contains(started.ScanID, "safe") {
		t.Fatalf("ScanID = %q, want opaque scan-* without path", started.ScanID)
	}
	if started.Status != string(scanmodel.StatusRunning) || started.Sequence == 0 {
		t.Fatalf("started snapshot = %+v", started)
	}

	<-entered
	if _, err := svc.StartScan("/another/root"); !errors.Is(err, scan.ErrScanActive) {
		t.Fatalf("concurrent StartScan err = %v, want ErrScanActive", err)
	}

	close(release)
	term := emitter.waitTerminal(t)
	waitActiveDone(t, svc)

	if term.Snapshot.ScanID != started.ScanID || term.Snapshot.Status != string(scanmodel.StatusComplete) {
		t.Fatalf("terminal event = %+v", term)
	}
	status, err := svc.GetScanStatus(started.ScanID)
	if err != nil {
		t.Fatalf("GetScanStatus(%s): %v", started.ScanID, err)
	}
	if !reflect.DeepEqual(status, term.Snapshot) {
		t.Fatalf("authoritative status = %+v, want %+v", status, term.Snapshot)
	}
	src.assertAllHandlesClosed(t)

	// Starting a second scan succeeds after completion, and the first completed
	// scan remains queryable within the bounded in-memory retention window.
	started2, err := svc.StartScan("/safe/root-2")
	if err != nil {
		t.Fatalf("second StartScan: %v", err)
	}
	if started2.ScanID == started.ScanID {
		t.Fatalf("ScanID reused: %q", started2.ScanID)
	}
	term2 := emitter.waitTerminal(t)
	waitActiveDone(t, svc)
	if term2.Snapshot.ScanID != started2.ScanID {
		t.Fatalf("second terminal = %+v, want %s", term2, started2.ScanID)
	}
	prevSnap, err := svc.GetScanStatus(started.ScanID)
	if err != nil {
		t.Fatalf("GetScanStatus(previous completed %s): %v", started.ScanID, err)
	}
	if !reflect.DeepEqual(prevSnap, term.Snapshot) {
		t.Fatalf("previous retained snapshot = %+v, want %+v", prevSnap, term.Snapshot)
	}
}

func TestScanServiceBoundedSnapshotRetentionDefensiveCopyAndEviction(t *testing.T) {
	var runIndex atomic.Uint64
	activeEntered := make(chan struct{})
	activeRelease := make(chan struct{})
	var holdActive atomic.Bool

	src := &fakeSource{
		readDirFn: func(ctx context.Context, _ *fakeHandle, task fsmeta.DirTask, _ int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
			if task.Node != nil {
				return fsmeta.SkipCounts{}, nil
			}
			idx := runIndex.Add(1)
			if err := sink.OnIssue(fsmeta.DirIssue{
				Kind: fsmeta.IssuePermissionDenied,
				Op:   fsmeta.IssueOpOpenDir,
				Path: fmt.Sprintf("/run-%d/locked", idx),
			}); err != nil {
				return fsmeta.SkipCounts{}, err
			}
			if err := sink.OnEntries([]fsmeta.Entry{
				makeRegularEntry(fmt.Sprintf("/run-%d/f.bin", idx), 1000+idx, int64(idx*100), int64(idx*4096)),
			}); err != nil {
				return fsmeta.SkipCounts{}, err
			}
			if holdActive.Load() {
				close(activeEntered)
				select {
				case <-activeRelease:
				case <-ctx.Done():
					return fsmeta.SkipCounts{}, ctx.Err()
				}
			}
			return fsmeta.SkipCounts{}, nil
		},
	}

	svc, lc := NewScanAppWithSource(src)
	svc.rt.retainedLimit = 3
	emitter := newRecordingEmitter()
	lc.SetEventEmitter(emitter)

	completedIDs := make([]string, 0, 4)
	completedSnaps := make([]contracts.ScanSnapshot, 0, 4)

	// Run 3 scans to fill the retention capacity of 3.
	for i := 0; i < 3; i++ {
		started, err := svc.StartScan(fmt.Sprintf("/r%d", i+1))
		if err != nil {
			t.Fatalf("StartScan #%d: %v", i+1, err)
		}
		term := emitter.waitTerminal(t)
		waitActiveDone(t, svc)
		completedIDs = append(completedIDs, started.ScanID)
		completedSnaps = append(completedSnaps, term.Snapshot)
	}

	// All 3 retained scans must be queryable by ID with exact immutable snapshots.
	for i, id := range completedIDs {
		got, err := svc.GetScanStatus(id)
		if err != nil {
			t.Fatalf("GetScanStatus(%s): %v", id, err)
		}
		if !reflect.DeepEqual(got, completedSnaps[i]) {
			t.Fatalf("retained %s = %+v, want %+v", id, got, completedSnaps[i])
		}
	}

	// Defensive copy check: mutating returned slices must not corrupt retained state.
	mutated, err := svc.GetScanStatus(completedIDs[0])
	if err != nil {
		t.Fatalf("GetScanStatus(%s): %v", completedIDs[0], err)
	}
	mutated.Errors.ByClass[0].Count = 99999
	mutated.Errors.Samples[0].Path = "/corrupted"
	rechecked, err := svc.GetScanStatus(completedIDs[0])
	if err != nil {
		t.Fatalf("recheck GetScanStatus(%s): %v", completedIDs[0], err)
	}
	if rechecked.Errors.ByClass[0].Count != 1 || rechecked.Errors.Samples[0].Path != "/run-1/locked" {
		t.Fatalf("caller mutation leaked into retained snapshot: %+v", rechecked.Errors)
	}

	// Start a 4th scan and hold it active: active scan must be authoritative for
	// both GetScanStatus("") and GetScanStatus(id4), while prior retained scans
	// remain readable until the 4th completes and evicts the oldest (scan-1).
	holdActive.Store(true)
	started4, err := svc.StartScan("/r4")
	if err != nil {
		t.Fatalf("StartScan #4: %v", err)
	}
	<-activeEntered

	activeByEmpty, err := svc.GetScanStatus("")
	if err != nil {
		t.Fatalf("GetScanStatus(empty during active): %v", err)
	}
	if activeByEmpty.ScanID != started4.ScanID || activeByEmpty.Status != string(scanmodel.StatusRunning) {
		t.Fatalf("active GetScanStatus('') = %+v, want running %s", activeByEmpty, started4.ScanID)
	}
	activeByID, err := svc.GetScanStatus(started4.ScanID)
	if err != nil || activeByID.ScanID != started4.ScanID || activeByID.Status != string(scanmodel.StatusRunning) {
		t.Fatalf("active GetScanStatus(%s) = %+v, err=%v", started4.ScanID, activeByID, err)
	}
	if stillThere, err := svc.GetScanStatus(completedIDs[0]); err != nil || stillThere.ScanID != completedIDs[0] {
		t.Fatalf("previous scan %s unavailable while #4 active: %+v, err=%v", completedIDs[0], stillThere, err)
	}

	// Complete scan #4: FIFO eviction must expire scan-1 and keep scan-2..scan-4.
	close(activeRelease)
	term4 := emitter.waitTerminal(t)
	waitActiveDone(t, svc)
	completedIDs = append(completedIDs, started4.ScanID)
	completedSnaps = append(completedSnaps, term4.Snapshot)

	if _, err := svc.GetScanStatus(completedIDs[0]); !errors.Is(err, scan.ErrScanNotFound) {
		t.Fatalf("expired %s err = %v, want ErrScanNotFound", completedIDs[0], err)
	}
	if _, err := svc.GetScanStatus("scan-unknown"); !errors.Is(err, scan.ErrScanNotFound) {
		t.Fatalf("unknown ID err = %v, want ErrScanNotFound", err)
	}
	for i := 1; i < 4; i++ {
		got, err := svc.GetScanStatus(completedIDs[i])
		if err != nil {
			t.Fatalf("retained %s err = %v", completedIDs[i], err)
		}
		if !reflect.DeepEqual(got, completedSnaps[i]) {
			t.Fatalf("retained %s = %+v, want %+v", completedIDs[i], got, completedSnaps[i])
		}
	}
	latestEmpty, err := svc.GetScanStatus("")
	if err != nil || !reflect.DeepEqual(latestEmpty, term4.Snapshot) {
		t.Fatalf("GetScanStatus('') after #4 = %+v, err=%v, want %+v", latestEmpty, err, term4.Snapshot)
	}
	svc.rt.mu.Lock()
	retainedCount := len(svc.rt.completed)
	outcomeCount := len(svc.rt.outcomes)
	svc.rt.mu.Unlock()
	if retainedCount != 3 || outcomeCount != 3 {
		t.Fatalf("bounded map sizes = completed:%d outcomes:%d, want 3/3", retainedCount, outcomeCount)
	}
}

func TestScanServiceAggregateCompletenessAndIndependentProgressCoalescing(t *testing.T) {
	t.Run("fast scan under 50ms coalesces progress events while preserving all batches in terminal snapshot", func(t *testing.T) {
		var clockMu sync.Mutex
		now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
		advance := func(d time.Duration) {
			clockMu.Lock()
			now = now.Add(d)
			clockMu.Unlock()
		}
		readNow := func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			return now
		}

		const batches = 10
		src := &fakeSource{
			readDirFn: func(_ context.Context, _ *fakeHandle, task fsmeta.DirTask, _ int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
				if task.Node != nil {
					return fsmeta.SkipCounts{}, nil
				}
				for i := 0; i < batches; i++ {
					advance(time.Millisecond) // entire scan finishes in ~10ms (< 50ms)
					entry := makeRegularEntry(fmt.Sprintf("/fast/f%d.bin", i), uint64(100+i), 512, 4096)
					if err := sink.OnEntries([]fsmeta.Entry{entry}); err != nil {
						return fsmeta.SkipCounts{}, err
					}
				}
				return fsmeta.SkipCounts{}, nil
			},
		}

		svc, lc := NewScanAppWithSource(src)
		svc.rt.nowFn = readNow
		emitter := newRecordingEmitter()
		lc.SetEventEmitter(emitter)

		started, err := svc.StartScan("/fast")
		if err != nil {
			t.Fatalf("StartScan: %v", err)
		}
		term := emitter.waitTerminal(t)
		waitActiveDone(t, svc)

		wantLogical := uint64(batches * 512)
		wantAlloc := uint64(batches * 4096)
		if term.Snapshot.Status != string(scanmodel.StatusComplete) ||
			term.Snapshot.Files != batches ||
			term.Snapshot.Sizes.LogicalBytes != wantLogical ||
			term.Snapshot.Sizes.AllocatedBytes != wantAlloc ||
			term.Snapshot.Sizes.DeduplicatedLogicalBytes != wantLogical ||
			term.Snapshot.Sizes.DeduplicatedAllocatedBytes != wantAlloc {
			t.Fatalf("terminal snapshot omitted fast batches: %+v", term.Snapshot)
		}
		auth, err := svc.GetScanStatus(started.ScanID)
		if err != nil || !reflect.DeepEqual(auth, term.Snapshot) {
			t.Fatalf("GetScanStatus = %+v, err=%v, want %+v", auth, err, term.Snapshot)
		}

		events := emitter.snapshot()
		var prevSeq uint64
		progressCount := 0
		terminalCount := 0
		for _, ev := range events {
			switch ev.name {
			case contracts.EventNameScanProgress:
				if terminalCount > 0 {
					t.Fatalf("progress emitted after terminal: %+v", events)
				}
				p := ev.payload.(contracts.ScanProgressEvent)
				if p.Sequence <= prevSeq {
					t.Fatalf("non-monotonic progress sequence %d <= %d", p.Sequence, prevSeq)
				}
				prevSeq = p.Sequence
				progressCount++
			case contracts.EventNameScanTerminal:
				tm := ev.payload.(contracts.ScanTerminalEvent)
				if tm.Snapshot.Sequence <= prevSeq {
					t.Fatalf("non-monotonic terminal sequence %d <= %d", tm.Snapshot.Sequence, prevSeq)
				}
				prevSeq = tm.Snapshot.Sequence
				terminalCount++
			}
		}
		if terminalCount != 1 {
			t.Fatalf("terminalCount = %d, want 1", terminalCount)
		}
		// Must not emit one progress event per batch: only phase transitions
		// (discovery, analysis, aggregation) should emit inside the 10ms window.
		if progressCount >= batches {
			t.Fatalf("progressCount = %d, want coalesced (< %d batches)", progressCount, batches)
		}
	})

	t.Run("final batch arriving inside coalescing interval is coalesced for UI yet reflected in terminal and fatal snapshots", func(t *testing.T) {
		var clockMu sync.Mutex
		now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
		advance := func(d time.Duration) {
			clockMu.Lock()
			now = now.Add(d)
			clockMu.Unlock()
		}
		readNow := func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			return now
		}

		src := &fakeSource{
			readDirFn: func(_ context.Context, _ *fakeHandle, task fsmeta.DirTask, _ int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
				if task.Node != nil {
					return fsmeta.SkipCounts{}, nil
				}
				// Batch 1 at t=60ms (outside 50ms window -> emits progress).
				advance(60 * time.Millisecond)
				if err := sink.OnEntries([]fsmeta.Entry{makeRegularEntry("/w/b1", 201, 1000, 4096)}); err != nil {
					return fsmeta.SkipCounts{}, err
				}
				// Batch 2 at t=120ms (outside 50ms window -> emits progress).
				advance(60 * time.Millisecond)
				if err := sink.OnEntries([]fsmeta.Entry{makeRegularEntry("/w/b2", 202, 2000, 4096)}); err != nil {
					return fsmeta.SkipCounts{}, err
				}
				// Batch 3 (final batch) at t=135ms (15ms after b2, INSIDE 50ms coalescing window).
				advance(15 * time.Millisecond)
				if err := sink.OnEntries([]fsmeta.Entry{makeRegularEntry("/w/b3", 203, 3000, 4096)}); err != nil {
					return fsmeta.SkipCounts{}, err
				}
				return fsmeta.SkipCounts{}, nil
			},
		}

		svc, lc := NewScanAppWithSource(src)
		svc.rt.nowFn = readNow
		emitter := newRecordingEmitter()
		lc.SetEventEmitter(emitter)

		started, err := svc.StartScan("/window")
		if err != nil {
			t.Fatalf("StartScan: %v", err)
		}
		term := emitter.waitTerminal(t)
		waitActiveDone(t, svc)

		if term.Snapshot.Files != 3 || term.Snapshot.Sizes.LogicalBytes != 6000 {
			t.Fatalf("terminal snapshot omitted final batch inside coalescing window: %+v", term.Snapshot)
		}
		auth, err := svc.GetScanStatus(started.ScanID)
		if err != nil || !reflect.DeepEqual(auth, term.Snapshot) {
			t.Fatalf("GetScanStatus = %+v, err=%v, want %+v", auth, err, term.Snapshot)
		}

		// Verify batch 3 did NOT emit an analysis-phase progress event (coalesced),
		// while batches 1 & 2 did.
		analysisProgressFiles := make([]uint64, 0)
		for _, ev := range emitter.snapshot() {
			if ev.name == contracts.EventNameScanProgress {
				p := ev.payload.(contracts.ScanProgressEvent)
				if p.Phase == string(scanmodel.PhaseAnalysis) && p.Files > 0 {
					analysisProgressFiles = append(analysisProgressFiles, p.Files)
				}
			}
		}
		if !reflect.DeepEqual(analysisProgressFiles, []uint64{1, 2}) {
			t.Fatalf("analysis progress file counts = %v, want [1 2] (batch 3 coalesced)", analysisProgressFiles)
		}
	})

	t.Run("fatal error immediately after coalesced batch still preserves accepted batch in Coordinator snapshot", func(t *testing.T) {
		fixedNow := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
		src := &fakeSource{
			readDirFn: func(_ context.Context, _ *fakeHandle, task fsmeta.DirTask, _ int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
				if task.Node != nil {
					return fsmeta.SkipCounts{}, nil
				}
				if err := sink.OnEntries([]fsmeta.Entry{makeRegularEntry("/f/accepted", 301, 777, 4096)}); err != nil {
					return fsmeta.SkipCounts{}, err
				}
				return fsmeta.SkipCounts{}, fmt.Errorf("%w: injected safety error", fsmeta.ErrSafetyViolation)
			},
		}

		svc, lc := NewScanAppWithSource(src)
		svc.rt.nowFn = func() time.Time { return fixedNow }
		emitter := newRecordingEmitter()
		lc.SetEventEmitter(emitter)

		started, err := svc.StartScan("/fatal-after-batch")
		if err != nil {
			t.Fatalf("StartScan: %v", err)
		}
		term := emitter.waitTerminal(t)
		waitActiveDone(t, svc)

		if term.Snapshot.Status != string(scanmodel.StatusFailed) {
			t.Fatalf("status = %q, want failed", term.Snapshot.Status)
		}
		if term.Snapshot.Files != 1 || term.Snapshot.Sizes.LogicalBytes != 777 {
			t.Fatalf("Coordinator failed snapshot omitted coalesced batch: %+v", term.Snapshot)
		}
		got, err := svc.GetScanStatus(started.ScanID)
		if err != nil || !reflect.DeepEqual(got, term.Snapshot) {
			t.Fatalf("GetScanStatus = %+v, err=%v, want %+v", got, err, term.Snapshot)
		}
	})
}

func TestScanServiceExplicitRunErrorHandlingAndTerminalPreservation(t *testing.T) {
	t.Run("cancellation error preserves StatusCancelled and records outcome consistently", func(t *testing.T) {
		entered := make(chan struct{})
		var enteredOnce sync.Once
		src := &fakeSource{
			readDirFn: func(ctx context.Context, _ *fakeHandle, _ fsmeta.DirTask, _ int, _ fsmeta.DirSink) (fsmeta.SkipCounts, error) {
				enteredOnce.Do(func() { close(entered) })
				<-ctx.Done()
				return fsmeta.SkipCounts{}, ctx.Err()
			},
		}
		svc, lc := NewScanAppWithSource(src)
		emitter := newRecordingEmitter()
		lc.SetEventEmitter(emitter)

		started, err := svc.StartScan("/cancel-outcome")
		if err != nil {
			t.Fatalf("StartScan: %v", err)
		}
		<-entered

		if err := lc.Shutdown(context.Background()); err != nil {
			t.Fatalf("Shutdown: %v", err)
		}
		term := emitter.waitTerminal(t)
		out := lastOutcome(svc)
		if out == nil {
			t.Fatal("missing execution outcome")
		}
		if !out.TerminalCommitted || out.Snapshot.Status != scanmodel.StatusCancelled || term.Snapshot.Status != string(scanmodel.StatusCancelled) {
			t.Fatalf("outcome = %+v, terminal = %+v; want cancelled", out, term)
		}
		if !errors.Is(out.RunErr, context.Canceled) {
			t.Fatalf("outcome.RunErr = %v, want context.Canceled", out.RunErr)
		}
		if out.FlushErr != nil || out.MapErr != nil {
			t.Fatalf("unexpected flush/map err: flush=%v map=%v", out.FlushErr, out.MapErr)
		}
		if got, err := svc.GetScanStatus(started.ScanID); err != nil || got.Status != string(scanmodel.StatusCancelled) {
			t.Fatalf("GetScanStatus = %+v, err=%v; want cancelled", got, err)
		}
	})

	t.Run("fatal scan error preserves StatusFailed and exact error without overwriting terminal state", func(t *testing.T) {
		src := &fakeSource{
			readDirFn: func(_ context.Context, _ *fakeHandle, _ fsmeta.DirTask, _ int, _ fsmeta.DirSink) (fsmeta.SkipCounts, error) {
				return fsmeta.SkipCounts{}, fmt.Errorf("%w: tampered mount", fsmeta.ErrSafetyViolation)
			},
		}
		svc, lc := NewScanAppWithSource(src)
		emitter := newRecordingEmitter()
		lc.SetEventEmitter(emitter)

		started, err := svc.StartScan("/fatal-outcome")
		if err != nil {
			t.Fatalf("StartScan: %v", err)
		}
		term := emitter.waitTerminal(t)
		waitActiveDone(t, svc)

		out := lastOutcome(svc)
		if out == nil {
			t.Fatal("missing execution outcome")
		}
		if !out.TerminalCommitted || out.Snapshot.Status != scanmodel.StatusFailed || term.Snapshot.Status != string(scanmodel.StatusFailed) {
			t.Fatalf("outcome = %+v, term = %+v; want failed", out, term)
		}
		if !errors.Is(out.RunErr, fsmeta.ErrSafetyViolation) {
			t.Fatalf("outcome.RunErr = %v, want ErrSafetyViolation", out.RunErr)
		}
		if out.Result.Snapshot.Sequence != term.Snapshot.Sequence {
			t.Fatalf("outcome.Result.Snapshot seq=%d != terminal seq=%d", out.Result.Snapshot.Sequence, term.Snapshot.Sequence)
		}
		if got, err := svc.GetScanStatus(started.ScanID); err != nil || !reflect.DeepEqual(got, term.Snapshot) {
			t.Fatalf("GetScanStatus = %+v, err=%v, want %+v", got, err, term.Snapshot)
		}
	})

	t.Run("transient terminal event delivery failure retries via FlushTerminal without changing committed status", func(t *testing.T) {
		src := &fakeSource{}
		svc, lc := NewScanAppWithSource(src)

		var terminalAttempts atomic.Int32
		emitter := newRecordingEmitter()
		emitter.cancelFn = func(name string, _ any) bool {
			if name == contracts.EventNameScanTerminal && terminalAttempts.Add(1) == 1 {
				return true // fail first delivery; allow FlushTerminal retry to succeed
			}
			return false
		}
		lc.SetEventEmitter(emitter)

		started, err := svc.StartScan("/transient-delivery")
		if err != nil {
			t.Fatalf("StartScan: %v", err)
		}
		term := emitter.waitTerminal(t)
		waitActiveDone(t, svc)

		if terminalAttempts.Load() != 2 {
			t.Fatalf("terminalAttempts = %d, want 2 (initial fail + FlushTerminal retry)", terminalAttempts.Load())
		}
		if term.Snapshot.Status != string(scanmodel.StatusComplete) {
			t.Fatalf("retried terminal status = %q, want complete (must not overwrite committed status)", term.Snapshot.Status)
		}
		out := lastOutcome(svc)
		if out == nil {
			t.Fatal("missing execution outcome")
		}
		if !errors.Is(out.RunErr, ErrTerminalEventDelivery) {
			t.Fatalf("outcome.RunErr = %v, want ErrTerminalEventDelivery from initial emit", out.RunErr)
		}
		if out.FlushErr != nil {
			t.Fatalf("outcome.FlushErr = %v, want nil after successful retry", out.FlushErr)
		}
		if out.Snapshot.Status != scanmodel.StatusComplete {
			t.Fatalf("outcome.Snapshot.Status = %q, want complete", out.Snapshot.Status)
		}
		if got, err := svc.GetScanStatus(started.ScanID); err != nil || !reflect.DeepEqual(got, term.Snapshot) {
			t.Fatalf("GetScanStatus = %+v, err=%v, want %+v", got, err, term.Snapshot)
		}
	})

	t.Run("persistent terminal event delivery failure records FlushErr explicitly while preserving immutable snapshot", func(t *testing.T) {
		src := &fakeSource{}
		svc, lc := NewScanAppWithSource(src)

		var terminalAttempts atomic.Int32
		emitter := newRecordingEmitter()
		emitter.cancelFn = func(name string, _ any) bool {
			if name == contracts.EventNameScanTerminal {
				terminalAttempts.Add(1)
				return true // reject both initial emit and FlushTerminal retry
			}
			return false
		}
		lc.SetEventEmitter(emitter)

		started, err := svc.StartScan("/persistent-delivery")
		if err != nil {
			t.Fatalf("StartScan: %v", err)
		}
		waitActiveDone(t, svc)

		if terminalAttempts.Load() != 2 {
			t.Fatalf("terminalAttempts = %d, want 2", terminalAttempts.Load())
		}
		out := lastOutcome(svc)
		if out == nil {
			t.Fatal("missing execution outcome")
		}
		if !out.TerminalCommitted || out.Snapshot.Status != scanmodel.StatusComplete {
			t.Fatalf("outcome = %+v, want committed complete", out)
		}
		if !errors.Is(out.RunErr, ErrTerminalEventDelivery) {
			t.Fatalf("outcome.RunErr = %v, want ErrTerminalEventDelivery", out.RunErr)
		}
		if !errors.Is(out.FlushErr, ErrTerminalEventDelivery) {
			t.Fatalf("outcome.FlushErr = %v, want ErrTerminalEventDelivery", out.FlushErr)
		}
		got, err := svc.GetScanStatus(started.ScanID)
		if err != nil {
			t.Fatalf("GetScanStatus: %v", err)
		}
		if got.Status != string(scanmodel.StatusComplete) || got.Phase != string(scanmodel.PhaseFinalized) {
			t.Fatalf("authoritative snapshot = %+v, want complete/finalized", got)
		}
	})

	t.Run("early runFn error before terminal commit transitions Coordinator once without wedging Manager", func(t *testing.T) {
		src := &fakeSource{}
		svc, lc := NewScanAppWithSource(src)
		emitter := newRecordingEmitter()
		lc.SetEventEmitter(emitter)

		injected := errors.New("injected pre-finalize run failure")
		svc.rt.runFn = func(_ context.Context, _ *scan.Coordinator, _ *analyzer.Analyzer, _ string, _ func([]fsmeta.Entry) error) (scan.RunResult, error) {
			// Return error without calling coord.Fail() or coord.Finalize().
			return scan.RunResult{}, injected
		}

		started, err := svc.StartScan("/early-run-err")
		if err != nil {
			t.Fatalf("StartScan: %v", err)
		}
		term := emitter.waitTerminal(t)
		waitActiveDone(t, svc)

		if term.Snapshot.Status != string(scanmodel.StatusFailed) || term.Snapshot.Phase != string(scanmodel.PhaseFinalized) {
			t.Fatalf("terminal = %+v, want failed/finalized", term.Snapshot)
		}
		out := lastOutcome(svc)
		if out == nil || !errors.Is(out.RunErr, injected) || !out.TerminalCommitted || out.Snapshot.Status != scanmodel.StatusFailed {
			t.Fatalf("outcome = %+v, want failed with injected error", out)
		}
		if got, err := svc.GetScanStatus(started.ScanID); err != nil || !reflect.DeepEqual(got, term.Snapshot) {
			t.Fatalf("GetScanStatus = %+v, err=%v, want %+v", got, err, term.Snapshot)
		}

		// Manager must not be wedged: a subsequent scan can start cleanly.
		svc.rt.runFn = func(ctx context.Context, coord *scan.Coordinator, agg *analyzer.Analyzer, rootPath string, onEntries func([]fsmeta.Entry) error) (scan.RunResult, error) {
			return scan.Run(ctx, scan.RunConfig[*fakeHandle, *fakeHandle]{
				Coordinator: coord,
				Source:      src,
				Request:     fsmeta.RootRequest{Path: rootPath},
				BatchSize:   defaultBatchSize,
				Aggregator:  agg,
				OnEntries:   onEntries,
			})
		}
		if _, err := svc.StartScan("/recovered-next"); err != nil {
			t.Fatalf("next StartScan after early run failure: %v", err)
		}
		nextTerm := emitter.waitTerminal(t)
		waitActiveDone(t, svc)
		if nextTerm.Snapshot.Status != string(scanmodel.StatusComplete) {
			t.Fatalf("next scan status = %q, want complete", nextTerm.Snapshot.Status)
		}
	})
}

func TestScanServiceCancellationAndShutdownCloseHandles(t *testing.T) {
	t.Run("CancelScan stops active scan idempotently and closes handles", func(t *testing.T) {
		entered := make(chan struct{})
		sawCancel := make(chan struct{})
		var enteredOnce, cancelOnce sync.Once

		src := &fakeSource{
			readDirFn: func(ctx context.Context, _ *fakeHandle, _ fsmeta.DirTask, _ int, _ fsmeta.DirSink) (fsmeta.SkipCounts, error) {
				enteredOnce.Do(func() { close(entered) })
				<-ctx.Done()
				cancelOnce.Do(func() { close(sawCancel) })
				return fsmeta.SkipCounts{}, ctx.Err()
			},
		}
		svc, lc := NewScanAppWithSource(src)
		emitter := newRecordingEmitter()
		lc.SetEventEmitter(emitter)

		started, err := svc.StartScan("/cancel-me")
		if err != nil {
			t.Fatalf("StartScan: %v", err)
		}
		<-entered

		c1, err := svc.CancelScan(started.ScanID)
		if err != nil {
			t.Fatalf("first CancelScan: %v", err)
		}
		if c1.Status != string(scanmodel.StatusCancelling) && c1.Status != string(scanmodel.StatusCancelled) {
			t.Fatalf("cancel snapshot status = %q, want cancelling/cancelled", c1.Status)
		}
		if _, err := svc.CancelScan(started.ScanID); err != nil {
			t.Fatalf("repeated CancelScan: %v", err)
		}

		select {
		case <-sawCancel:
		case <-time.After(3 * time.Second):
			t.Fatal("worker did not observe cancellation")
		}
		term := emitter.waitTerminal(t)
		waitActiveDone(t, svc)

		if term.Snapshot.Status != string(scanmodel.StatusCancelled) || term.Snapshot.Phase != string(scanmodel.PhaseFinalized) {
			t.Fatalf("terminal snapshot = %+v, want cancelled/finalized", term.Snapshot)
		}
		src.assertAllHandlesClosed(t)
	})

	t.Run("Shutdown cancels active scan, waits for handle closure, and rejects new scans", func(t *testing.T) {
		entered := make(chan struct{})
		var enteredOnce sync.Once

		src := &fakeSource{
			readDirFn: func(ctx context.Context, _ *fakeHandle, _ fsmeta.DirTask, _ int, _ fsmeta.DirSink) (fsmeta.SkipCounts, error) {
				enteredOnce.Do(func() { close(entered) })
				<-ctx.Done()
				return fsmeta.SkipCounts{}, ctx.Err()
			},
		}
		svc, lc := NewScanAppWithSource(src)
		emitter := newRecordingEmitter()
		lc.SetEventEmitter(emitter)

		if _, err := svc.StartScan("/shutdown-me"); err != nil {
			t.Fatalf("StartScan: %v", err)
		}
		<-entered

		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := lc.Shutdown(ctx); err != nil {
			t.Fatalf("Shutdown: %v", err)
		}
		// Repeated Shutdown is idempotent.
		if err := lc.Shutdown(ctx); err != nil {
			t.Fatalf("second Shutdown: %v", err)
		}

		term := emitter.waitTerminal(t)
		if term.Snapshot.Status != string(scanmodel.StatusCancelled) {
			t.Fatalf("shutdown terminal status = %q, want cancelled", term.Snapshot.Status)
		}
		src.assertAllHandlesClosed(t)

		if _, err := svc.StartScan("/after-shutdown"); !errors.Is(err, ErrShuttingDown) {
			t.Fatalf("StartScan after Shutdown err = %v, want ErrShuttingDown", err)
		}
	})

	t.Run("Shutdown respects context timeout without leaking goroutine once unblocked", func(t *testing.T) {
		entered := make(chan struct{})
		unblock := make(chan struct{})
		var enteredOnce sync.Once

		src := &fakeSource{
			readDirFn: func(_ context.Context, _ *fakeHandle, _ fsmeta.DirTask, _ int, _ fsmeta.DirSink) (fsmeta.SkipCounts, error) {
				enteredOnce.Do(func() { close(entered) })
				<-unblock
				return fsmeta.SkipCounts{}, context.Canceled
			},
		}
		svc, lc := NewScanAppWithSource(src)
		if _, err := svc.StartScan("/stuck"); err != nil {
			t.Fatalf("StartScan: %v", err)
		}
		<-entered

		shortCtx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		if err := lc.Shutdown(shortCtx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Shutdown err = %v, want DeadlineExceeded", err)
		}
		close(unblock)
		if err := lc.Shutdown(context.Background()); err != nil {
			t.Fatalf("Shutdown after unblock: %v", err)
		}
		src.assertAllHandlesClosed(t)
	})
}

func TestLinuxScanAppRealFilesystemEndToEndAndFDClosure(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	f1 := filepath.Join(sub, "alpha.txt")
	if err := os.WriteFile(f1, []byte("hello123"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(f1, filepath.Join(sub, "alpha_link.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(f1, filepath.Join(root, "sym.txt")); err != nil {
		t.Fatal(err)
	}

	svc, lc := NewLinuxScanApp()
	emitter := newRecordingEmitter()
	lc.SetEventEmitter(emitter)

	started, err := svc.StartScan(root)
	if err != nil {
		t.Fatalf("StartScan: %v", err)
	}
	term := emitter.waitTerminal(t)
	waitActiveDone(t, svc)

	snap := term.Snapshot
	if snap.ScanID != started.ScanID || snap.Status != string(scanmodel.StatusComplete) || snap.Phase != string(scanmodel.PhaseFinalized) {
		t.Fatalf("terminal snapshot = %+v, want complete/finalized", snap)
	}
	if snap.Directories != 2 || snap.Files != 2 {
		t.Fatalf("counts = dirs:%d files:%d, want 2/2", snap.Directories, snap.Files)
	}
	if snap.Sizes.LogicalBytes != 16 || snap.Sizes.DeduplicatedLogicalBytes != 8 {
		t.Fatalf("sizes = %+v, want logical=16 dedup=8", snap.Sizes)
	}
	if snap.DedupState != string(scanmodel.DedupExact) {
		t.Fatalf("DedupState = %q, want exact", snap.DedupState)
	}

	svc.rt.mu.Lock()
	lastRes := svc.rt.lastResult
	svc.rt.mu.Unlock()
	if lastRes == nil {
		t.Fatal("missing lastResult")
	}
	if lastRes.FinalRetainedMetadataBytes != 0 || lastRes.FinalLiveAncestryNodes != 0 || lastRes.FinalTransientMemoryBytes != 0 {
		t.Fatalf("resource leak after real LinuxFS scan: meta=%d nodes=%d transient=%d",
			lastRes.FinalRetainedMetadataBytes, lastRes.FinalLiveAncestryNodes, lastRes.FinalTransientMemoryBytes)
	}
	assertNoOpenFDsUnderPath(t, root)

	// Symlink root must fail closed with StatusFailed and zero leaked FDs.
	symRoot := filepath.Join(t.TempDir(), "root-symlink")
	if err := os.Symlink(root, symRoot); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.StartScan(symRoot); err != nil {
		t.Fatalf("StartScan(symlink root) unexpected admission err: %v", err)
	}
	symTerm := emitter.waitTerminal(t)
	waitActiveDone(t, svc)
	if symTerm.Snapshot.Status != string(scanmodel.StatusFailed) {
		t.Fatalf("symlink root terminal status = %q, want failed", symTerm.Snapshot.Status)
	}
	assertNoOpenFDsUnderPath(t, root)
}

func assertNoOpenFDsUnderPath(t *testing.T, root string) {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatalf("ReadDir(/proc/self/fd): %v", err)
	}
	cleanRoot := filepath.Clean(root)
	prefix := cleanRoot + string(os.PathSeparator)
	for _, entry := range entries {
		target, err := os.Readlink(filepath.Join("/proc/self/fd", entry.Name()))
		if err != nil {
			continue
		}
		if target == cleanRoot || strings.HasPrefix(target, prefix) {
			t.Fatalf("leaked open file descriptor fd=%s -> %s", entry.Name(), target)
		}
	}
}
