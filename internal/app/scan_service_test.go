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
}

func newRecordingEmitter() *recordingEmitter {
	return &recordingEmitter{
		terminal: make(chan contracts.ScanTerminalEvent, 4),
	}
}

func (e *recordingEmitter) Emit(name string, data ...any) bool {
	var payload any
	if len(data) > 0 {
		payload = data[0]
	}
	e.mu.Lock()
	e.events = append(e.events, emittedEvent{name: name, payload: payload})
	e.mu.Unlock()
	if name == contracts.EventNameScanTerminal {
		if term, ok := payload.(contracts.ScanTerminalEvent); ok {
			e.terminal <- term
		}
	}
	return true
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
	mu        sync.Mutex
	anchor    *fakeHandle
	workers   []*fakeHandle
	readDirFn func(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error)
}

func (s *fakeSource) OpenRoot(_ context.Context, _ fsmeta.RootRequest) (*fakeHandle, error) {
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
	h := &fakeHandle{id: anchor.id, mount: anchor.mount}
	s.mu.Lock()
	s.workers = append(s.workers, h)
	s.mu.Unlock()
	return h, nil
}

func (s *fakeSource) ReadDir(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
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

	// Starting a second scan succeeds after completion and isolates the prior ID.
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
	if _, err := svc.GetScanStatus(started.ScanID); !errors.Is(err, scan.ErrScanNotFound) {
		t.Fatalf("stale ScanID lookup err = %v, want ErrScanNotFound", err)
	}
}

func TestScanServiceCoalescedProgressMonotonicAndSingleTerminal(t *testing.T) {
	src := &fakeSource{
		readDirFn: func(_ context.Context, _ *fakeHandle, task fsmeta.DirTask, _ int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
			if task.Node != nil {
				return fsmeta.SkipCounts{}, nil
			}
			for i := 0; i < 20; i++ {
				entry := fsmeta.Entry{
					Path:          fmt.Sprintf("/r/f%d.bin", i),
					Kind:          fsmeta.EntryKindRegular,
					Size:          1024,
					AllocatedSize: 4096,
					Identity: fsmeta.FileIdentity{
						Availability: fsmeta.IdentityAvailable,
						VolumeID:     1,
						FileID:       uint64(100 + i),
						Links:        1,
					},
				}
				if err := sink.OnEntries([]fsmeta.Entry{entry}); err != nil {
					return fsmeta.SkipCounts{}, err
				}
			}
			return fsmeta.SkipCounts{}, nil
		},
	}

	svc, lc := NewScanAppWithSource(src)
	// Fixed clock keeps all batches within one 50ms interval, verifying coalescing.
	fixedNow := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	svc.rt.nowFn = func() time.Time { return fixedNow }

	emitter := newRecordingEmitter()
	lc.SetEventEmitter(emitter)

	started, err := svc.StartScan("/r")
	if err != nil {
		t.Fatalf("StartScan: %v", err)
	}
	term := emitter.waitTerminal(t)
	waitActiveDone(t, svc)

	if term.Snapshot.Status != string(scanmodel.StatusComplete) || term.Snapshot.Files != 20 || term.Snapshot.Sizes.LogicalBytes != 20*1024 {
		t.Fatalf("terminal snapshot = %+v", term.Snapshot)
	}

	events := emitter.snapshot()
	var (
		prevSeq       uint64
		progressCount int
		terminalCount int
	)
	for i, ev := range events {
		switch ev.name {
		case contracts.EventNameScanProgress:
			if terminalCount > 0 {
				t.Fatalf("progress event emitted after terminal: %+v", events)
			}
			p, ok := ev.payload.(contracts.ScanProgressEvent)
			if !ok {
				t.Fatalf("event %d payload type = %T, want ScanProgressEvent", i, ev.payload)
			}
			if p.ScanID != started.ScanID || p.Sequence <= prevSeq {
				t.Fatalf("event %d non-monotonic/wrong scan: %+v (prevSeq=%d)", i, p, prevSeq)
			}
			prevSeq = p.Sequence
			progressCount++
		case contracts.EventNameScanTerminal:
			tm, ok := ev.payload.(contracts.ScanTerminalEvent)
			if !ok {
				t.Fatalf("event %d payload type = %T, want ScanTerminalEvent", i, ev.payload)
			}
			if tm.Snapshot.ScanID != started.ScanID || tm.Snapshot.Sequence <= prevSeq {
				t.Fatalf("terminal event non-monotonic/wrong scan: %+v (prevSeq=%d)", tm, prevSeq)
			}
			prevSeq = tm.Snapshot.Sequence
			terminalCount++
		default:
			t.Fatalf("unexpected event name %q", ev.name)
		}
	}
	if terminalCount != 1 {
		t.Fatalf("terminal event count = %d, want 1", terminalCount)
	}
	// With 20 batches on a fixed clock, coalescing keeps progress events far below 20.
	if progressCount >= 10 {
		t.Fatalf("progressCount = %d, expected coalescing below 10", progressCount)
	}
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
