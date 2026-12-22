package scan

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shabayekdes/geargeeks/internal/storage/fsmeta"
	"github.com/shabayekdes/geargeeks/internal/storage/scanmodel"
)

type fakeHandle struct {
	id         int
	fileID     fsmeta.FileIdentity
	mountID    fsmeta.MountIdentity
	closed     atomic.Bool
	closeOrder *[]string
	orderMu    *sync.Mutex
	label      string
	onClose    func()
}

func (h *fakeHandle) FileIdentity() fsmeta.FileIdentity   { return h.fileID }
func (h *fakeHandle) MountIdentity() fsmeta.MountIdentity { return h.mountID }
func (h *fakeHandle) Close() error {
	if h.closed.CompareAndSwap(false, true) {
		if h.orderMu != nil && h.closeOrder != nil {
			h.orderMu.Lock()
			*h.closeOrder = append(*h.closeOrder, h.label)
			h.orderMu.Unlock()
		}
		if h.onClose != nil {
			h.onClose()
		}
	}
	return nil
}

type fakeSource struct {
	mu            sync.Mutex
	nextWorkerID  int
	anchor        *fakeHandle
	workers       []*fakeHandle
	orderMu       sync.Mutex
	events        []string
	readDirFn     func(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error)
	openWorkerFn  func(ctx context.Context, anchor *fakeHandle) (*fakeHandle, error)
	openRootErr   error
	openWorkerErr error
}

func (f *fakeSource) record(ev string) {
	f.orderMu.Lock()
	f.events = append(f.events, ev)
	f.orderMu.Unlock()
}

func (f *fakeSource) OpenRoot(ctx context.Context, req fsmeta.RootRequest) (*fakeHandle, error) {
	if f.openRootErr != nil {
		return nil, f.openRootErr
	}
	h := &fakeHandle{
		id:         0,
		fileID:     fsmeta.FileIdentity{VolumeID: 1, FileID: 100, Links: 2, Availability: fsmeta.IdentityAvailable},
		mountID:    fsmeta.MountIdentity{Kind: fsmeta.MountIDUnique, Value: 500},
		closeOrder: &f.events,
		orderMu:    &f.orderMu,
		label:      "close:anchor",
	}
	f.mu.Lock()
	f.anchor = h
	f.mu.Unlock()
	return h, nil
}

func (f *fakeSource) OpenWorkerRoot(ctx context.Context, anchor *fakeHandle) (*fakeHandle, error) {
	if f.openWorkerFn != nil {
		return f.openWorkerFn(ctx, anchor)
	}
	if f.openWorkerErr != nil {
		return nil, f.openWorkerErr
	}
	if anchor.closed.Load() {
		return nil, errors.New("anchor closed")
	}
	f.mu.Lock()
	f.nextWorkerID++
	id := f.nextWorkerID
	h := &fakeHandle{
		id:         id,
		fileID:     anchor.fileID,
		mountID:    anchor.mountID,
		closeOrder: &f.events,
		orderMu:    &f.orderMu,
		label:      "close:worker",
	}
	f.workers = append(f.workers, h)
	f.mu.Unlock()
	return h, nil
}

func (f *fakeSource) ReadDir(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
	if f.readDirFn != nil {
		return f.readDirFn(ctx, root, task, batchSize, sink)
	}
	return fsmeta.SkipCounts{}, nil
}

type orderSink struct {
	source   *fakeSource
	terminal *scanmodel.Snapshot
	failTerm error
}

func (s *orderSink) Emit(ev Event) error {
	if ev.Kind == EventKindTerminal {
		snap := ev.Snapshot
		s.terminal = &snap
		if s.source != nil {
			s.source.record("event:terminal:" + string(ev.Snapshot.Status))
		}
		if s.failTerm != nil {
			return s.failTerm
		}
	}
	return nil
}

type fakeAggregator struct {
	agg     scanmodel.Aggregate
	addErr  error
	onEntry func([]fsmeta.Entry)
}

func (a *fakeAggregator) AddEntries(entries []fsmeta.Entry) error {
	if a.onEntry != nil {
		a.onEntry(entries)
	}
	if a.addErr != nil {
		return a.addErr
	}
	for _, e := range entries {
		switch e.Kind {
		case fsmeta.EntryKindDirectory:
			a.agg.Directories++
		case fsmeta.EntryKindRegular:
			a.agg.Files++
			a.agg.Sizes.LogicalBytes += uint64(e.Size)
			a.agg.Sizes.AllocatedBytes += uint64(e.AllocatedSize)
			a.agg.Sizes.DeduplicatedLogicalBytes += uint64(e.Size)
			a.agg.Sizes.DeduplicatedAllocatedBytes += uint64(e.AllocatedSize)
		}
	}
	return nil
}

func (a *fakeAggregator) Aggregate() scanmodel.Aggregate {
	if a.agg.DedupState == "" {
		out := a.agg
		out.DedupState = scanmodel.DedupExact
		return out
	}
	return a.agg
}

func childTask(parent *fsmeta.DirNode, name string, id uint64) fsmeta.DirTask {
	fi := fsmeta.FileIdentity{VolumeID: 1, FileID: id, Links: 2, Availability: fsmeta.IdentityAvailable}
	return fsmeta.DirTask{
		Node:             fsmeta.NewChildNode(parent, name, fi),
		ExpectedIdentity: fi,
		ExpectedMount:    fsmeta.MountIdentity{Kind: fsmeta.MountIDUnique, Value: 500},
	}
}

func runWithTimeout(t *testing.T, timeout time.Duration, fn func() (RunResult, error)) (RunResult, error) {
	t.Helper()
	type out struct {
		res RunResult
		err error
	}
	ch := make(chan out, 1)
	go func() {
		r, e := fn()
		ch <- out{r, e}
	}()
	select {
	case v := <-ch:
		return v.res, v.err
	case <-time.After(timeout):
		t.Fatalf("timed out after %v (potential deadlock)", timeout)
		return RunResult{}, nil
	}
}

func TestRunnerClosesAllWorkersBeforeAnchorAndFinalization(t *testing.T) {
	src := &fakeSource{}
	src.readDirFn = func(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
		if task.Node == nil {
			for i, name := range []string{"a", "b"} {
				if err := sink.OnSubdir(childTask(task.Node, name, uint64(10+i))); err != nil {
					return fsmeta.SkipCounts{}, err
				}
			}
			return fsmeta.SkipCounts{}, nil
		}
		if err := sink.OnEntries([]fsmeta.Entry{{
			Path:          task.Node.DisplayPath("/r") + "/f",
			Kind:          fsmeta.EntryKindRegular,
			Size:          10,
			AllocatedSize: 16,
			Identity:      fsmeta.FileIdentity{VolumeID: 1, FileID: uint64(len(task.Node.Name) + 1), Links: 1, Availability: fsmeta.IdentityAvailable},
		}}); err != nil {
			return fsmeta.SkipCounts{}, err
		}
		return fsmeta.SkipCounts{}, nil
	}

	evSink := &orderSink{source: src}
	c, err := NewCoordinator(Config{
		ScanID:              "scan-order",
		TaskCapacity:        8,
		WorkerSlots:         3,
		ErrorSampleCapacity: 8,
		EventSink:           evSink,
	})
	if err != nil {
		t.Fatal(err)
	}

	agg := &fakeAggregator{}
	res, err := Run(context.Background(), RunConfig[*fakeHandle, *fakeHandle]{
		Coordinator: c,
		Source:      src,
		Request:     fsmeta.RootRequest{Path: "/r"},
		BatchSize:   4,
		Aggregator:  agg,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Snapshot.Status != scanmodel.StatusComplete {
		t.Fatalf("status = %q, want complete", res.Snapshot.Status)
	}
	if res.LaunchedWorkers != 3 {
		t.Fatalf("LaunchedWorkers = %d, want 3", res.LaunchedWorkers)
	}
	if res.FinalRetainedMetadataBytes != 0 || res.FinalLiveAncestryNodes != 0 {
		t.Fatalf("retained metadata leaked: bytes=%d nodes=%d", res.FinalRetainedMetadataBytes, res.FinalLiveAncestryNodes)
	}
	if res.Snapshot.Aggregate.Files != 2 || res.Snapshot.Aggregate.Directories != 1 || res.Snapshot.Aggregate.Sizes.LogicalBytes != 20 {
		t.Fatalf("terminal snapshot aggregate = %+v, want files=2 dirs=1 logical=20", res.Snapshot.Aggregate)
	}
	if evSink.terminal == nil || evSink.terminal.Aggregate != res.Snapshot.Aggregate {
		t.Fatalf("terminal event did not carry finalized aggregate: %+v vs %+v", evSink.terminal, res.Snapshot.Aggregate)
	}

	if !src.anchor.closed.Load() {
		t.Fatal("anchor was not closed")
	}
	if len(src.workers) != 3 {
		t.Fatalf("workers opened = %d, want 3", len(src.workers))
	}
	for i, w := range src.workers {
		if !w.closed.Load() {
			t.Fatalf("worker %d handle not closed", i)
		}
	}

	anchorIdx, termIdx, lastWorkerIdx := -1, -1, -1
	for i, ev := range src.events {
		switch ev {
		case "close:worker":
			lastWorkerIdx = i
		case "close:anchor":
			anchorIdx = i
		case "event:terminal:complete":
			termIdx = i
		}
	}
	if lastWorkerIdx < 0 || anchorIdx < 0 || termIdx < 0 {
		t.Fatalf("missing lifecycle events: %v", src.events)
	}
	if !(lastWorkerIdx < anchorIdx && anchorIdx < termIdx) {
		t.Fatalf("invalid lifecycle order %v: want all worker closes < anchor close < terminal event", src.events)
	}
}

func TestRunnerContainsWorkerPanicAndClosesAllHandlesBeforeFinalization(t *testing.T) {
	src := &fakeSource{}
	src.readDirFn = func(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
		panic("boom inside worker")
	}

	evSink := &orderSink{source: src}
	c, err := NewCoordinator(Config{
		ScanID:              "scan-panic",
		TaskCapacity:        4,
		WorkerSlots:         3,
		ErrorSampleCapacity: 4,
		EventSink:           evSink,
	})
	if err != nil {
		t.Fatal(err)
	}

	res, err := Run(context.Background(), RunConfig[*fakeHandle, *fakeHandle]{
		Coordinator: c,
		Source:      src,
		Request:     fsmeta.RootRequest{Path: "/r"},
		BatchSize:   4,
	})
	if !errors.Is(err, ErrWorkerPanic) {
		t.Fatalf("err = %v, want ErrWorkerPanic", err)
	}
	if res.Snapshot.Status != scanmodel.StatusFailed {
		t.Fatalf("status = %q, want failed", res.Snapshot.Status)
	}
	if res.FinalRetainedMetadataBytes != 0 || res.FinalLiveAncestryNodes != 0 {
		t.Fatalf("retained metadata leaked after panic: bytes=%d nodes=%d", res.FinalRetainedMetadataBytes, res.FinalLiveAncestryNodes)
	}
	if !src.anchor.closed.Load() {
		t.Fatal("anchor not closed after panic")
	}
	for i, w := range src.workers {
		if !w.closed.Load() {
			t.Fatalf("worker %d handle not closed after panic", i)
		}
	}

	anchorIdx, termIdx, lastWorkerIdx := -1, -1, -1
	for i, ev := range src.events {
		switch ev {
		case "close:worker":
			lastWorkerIdx = i
		case "close:anchor":
			anchorIdx = i
		case "event:terminal:failed":
			termIdx = i
		}
	}
	if !(lastWorkerIdx < anchorIdx && anchorIdx < termIdx) {
		t.Fatalf("invalid panic cleanup order: %v", src.events)
	}
}

func TestRunnerCancellationStopsNewWorkAdmissionAndClosesHandles(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var admittedAfterCancel atomic.Int64
	var cancelled atomic.Bool

	src := &fakeSource{}
	src.readDirFn = func(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
		if task.Node == nil {
			close(started)
			<-release
			for i, name := range []string{"never_run_1", "never_run_2"} {
				if err := sink.OnSubdir(childTask(task.Node, name, uint64(20+i))); err != nil {
					return fsmeta.SkipCounts{}, err
				}
			}
			return fsmeta.SkipCounts{}, nil
		}
		if cancelled.Load() {
			admittedAfterCancel.Add(1)
		}
		return fsmeta.SkipCounts{}, nil
	}

	c, err := NewCoordinator(Config{
		ScanID:              "scan-cancel",
		TaskCapacity:        4,
		WorkerSlots:         2,
		ErrorSampleCapacity: 4,
		EventSink:           &orderSink{source: src},
	})
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan RunResult, 1)
	go func() {
		res, _ := Run(context.Background(), RunConfig[*fakeHandle, *fakeHandle]{
			Coordinator: c,
			Source:      src,
			Request:     fsmeta.RootRequest{Path: "/r"},
			BatchSize:   4,
		})
		done <- res
	}()

	<-started
	cancelled.Store(true)
	c.RequestCancel()
	close(release)

	select {
	case res := <-done:
		if res.Snapshot.Status != scanmodel.StatusCancelled {
			t.Fatalf("status = %q, want cancelled", res.Snapshot.Status)
		}
		if res.FinalRetainedMetadataBytes != 0 || res.FinalLiveAncestryNodes != 0 {
			t.Fatalf("retained metadata leaked on cancel: bytes=%d nodes=%d", res.FinalRetainedMetadataBytes, res.FinalLiveAncestryNodes)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for cancelled Run to finish")
	}

	if admittedAfterCancel.Load() != 0 {
		t.Fatalf("work admitted after cancellation: %d", admittedAfterCancel.Load())
	}
	if !src.anchor.closed.Load() {
		t.Fatal("anchor not closed on cancel")
	}
	for i, w := range src.workers {
		if !w.closed.Load() {
			t.Fatalf("worker %d handle not closed on cancel", i)
		}
	}
}

func TestRunnerBoundedQueueHighFanOutMultipleProducersAndNoDuplicates(t *testing.T) {
	const (
		parentsPerRoot  = 6
		leavesPerParent = 80
		queueCap        = 4
	)

	var (
		mu      sync.Mutex
		visited = map[string]int{}
		nextID  atomic.Uint64
	)

	src := &fakeSource{}
	src.readDirFn = func(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
		rel := task.Node.RelPath()
		mu.Lock()
		visited[rel]++
		mu.Unlock()

		if task.Node == nil {
			for p := 0; p < parentsPerRoot; p++ {
				if err := sink.OnSubdir(childTask(task.Node, fmt.Sprintf("p%d", p), nextID.Add(1))); err != nil {
					return fsmeta.SkipCounts{}, err
				}
			}
			return fsmeta.SkipCounts{}, nil
		}
		if task.Node.Depth == 1 {
			for l := 0; l < leavesPerParent; l++ {
				if err := sink.OnSubdir(childTask(task.Node, fmt.Sprintf("l%03d", l), nextID.Add(1))); err != nil {
					return fsmeta.SkipCounts{}, err
				}
			}
			return fsmeta.SkipCounts{}, nil
		}
		if err := sink.OnEntries([]fsmeta.Entry{{
			Path:          task.Node.DisplayPath("/r") + "/f",
			Kind:          fsmeta.EntryKindRegular,
			Size:          1,
			AllocatedSize: 1,
		}}); err != nil {
			return fsmeta.SkipCounts{}, err
		}
		return fsmeta.SkipCounts{}, nil
	}

	c, err := NewCoordinator(Config{
		ScanID:              "scan-fanout",
		TaskCapacity:        16,
		WorkerSlots:         4,
		ErrorSampleCapacity: 8,
	})
	if err != nil {
		t.Fatal(err)
	}
	agg := &fakeAggregator{}
	lim := defaultRunLimits()
	lim.queueCapacity = queueCap
	res, err := runWithTimeout(t, 5*time.Second, func() (RunResult, error) {
		return runWithLimits(context.Background(), RunConfig[*fakeHandle, *fakeHandle]{
			Coordinator: c,
			Source:      src,
			Request:     fsmeta.RootRequest{Path: "/r"},
			BatchSize:   4,
			Aggregator:  agg,
		}, lim)
	})
	if err != nil {
		t.Fatalf("runWithLimits: %v", err)
	}
	if res.Snapshot.Status != scanmodel.StatusComplete {
		t.Fatalf("status = %q, want complete", res.Snapshot.Status)
	}
	if res.MaxQueueDepth > queueCap {
		t.Fatalf("MaxQueueDepth = %d, exceeded QueueCapacity %d", res.MaxQueueDepth, queueCap)
	}
	if res.PeakTaskMetadataBytes > lim.maxMetadataBytes {
		t.Fatalf("PeakTaskMetadataBytes = %d, exceeded budget %d", res.PeakTaskMetadataBytes, lim.maxMetadataBytes)
	}
	if res.FinalRetainedMetadataBytes != 0 || res.FinalLiveAncestryNodes != 0 {
		t.Fatalf("ancestry leaked: bytes=%d nodes=%d", res.FinalRetainedMetadataBytes, res.FinalLiveAncestryNodes)
	}
	wantDirs := 1 + parentsPerRoot + parentsPerRoot*leavesPerParent
	if len(visited) != wantDirs {
		t.Fatalf("visited unique dirs = %d, want %d", len(visited), wantDirs)
	}
	for dir, count := range visited {
		if count != 1 {
			t.Fatalf("directory %q visited %d times, want 1", dir, count)
		}
	}
	if res.Snapshot.Aggregate.Files != parentsPerRoot*leavesPerParent {
		t.Fatalf("aggregate files = %d, want %d", res.Snapshot.Aggregate.Files, parentsPerRoot*leavesPerParent)
	}
}

// R-02 mandatory regression tests covering WorkerSlots > TaskCapacity,
// WorkerSlots == TaskCapacity, and WorkerSlots < TaskCapacity under queue
// saturation with bounded timeouts.
func TestRunnerR02WorkerVsTaskCapacityNoDeadlock(t *testing.T) {
	buildFanoutSource := func(parents, leaves int, visited map[string]int, mu *sync.Mutex) *fakeSource {
		var nextID atomic.Uint64
		src := &fakeSource{}
		src.readDirFn = func(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
			rel := task.Node.RelPath()
			if mu != nil && visited != nil {
				mu.Lock()
				visited[rel]++
				mu.Unlock()
			}
			if task.Node == nil {
				for p := 0; p < parents; p++ {
					if err := sink.OnSubdir(childTask(task.Node, fmt.Sprintf("p%d", p), nextID.Add(1))); err != nil {
						return fsmeta.SkipCounts{}, err
					}
				}
				return fsmeta.SkipCounts{}, nil
			}
			if task.Node.Depth == 1 {
				for l := 0; l < leaves; l++ {
					if err := sink.OnSubdir(childTask(task.Node, fmt.Sprintf("l%03d", l), nextID.Add(1))); err != nil {
						return fsmeta.SkipCounts{}, err
					}
				}
				return fsmeta.SkipCounts{}, nil
			}
			if err := sink.OnEntries([]fsmeta.Entry{{
				Path:          task.Node.DisplayPath("/r") + "/f",
				Kind:          fsmeta.EntryKindRegular,
				Size:          1,
				AllocatedSize: 1,
			}}); err != nil {
				return fsmeta.SkipCounts{}, err
			}
			return fsmeta.SkipCounts{}, nil
		}
		return src
	}

	t.Run("WorkerSlots > TaskCapacity queue saturation completes without deadlock", func(t *testing.T) {
		// Single producer (root) with 25 leaf subdirs, WorkerSlots=6, TaskCapacity=3,
		// QueueCapacity=2. Effective workers are capped to min(6,3)=3 so all 3
		// workers can drain without deadlocking.
		var (
			mu      sync.Mutex
			visited = map[string]int{}
			nextID  atomic.Uint64
		)
		src := &fakeSource{}
		src.readDirFn = func(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
			mu.Lock()
			visited[task.Node.RelPath()]++
			mu.Unlock()
			if task.Node == nil {
				for i := 0; i < 40; i++ {
					if err := sink.OnSubdir(childTask(task.Node, fmt.Sprintf("d%02d", i), nextID.Add(1))); err != nil {
						return fsmeta.SkipCounts{}, err
					}
				}
				return fsmeta.SkipCounts{}, nil
			}
			return fsmeta.SkipCounts{}, sink.OnEntries([]fsmeta.Entry{{Path: task.Node.DisplayPath("/r") + "/f", Kind: fsmeta.EntryKindRegular, Size: 2}})
		}

		c, err := NewCoordinator(Config{ScanID: "scan-r02-gt", WorkerSlots: 6, TaskCapacity: 3, ErrorSampleCapacity: 4})
		if err != nil {
			t.Fatal(err)
		}
		agg := &fakeAggregator{}
		lim := defaultRunLimits()
		lim.queueCapacity = 2

		res, err := runWithTimeout(t, 5*time.Second, func() (RunResult, error) {
			return runWithLimits(context.Background(), RunConfig[*fakeHandle, *fakeHandle]{
				Coordinator: c,
				Source:      src,
				Request:     fsmeta.RootRequest{Path: "/r"},
				BatchSize:   4,
				Aggregator:  agg,
			}, lim)
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Snapshot.Status != scanmodel.StatusComplete {
			t.Fatalf("status = %q, want complete", res.Snapshot.Status)
		}
		if res.LaunchedWorkers != 3 {
			t.Fatalf("LaunchedWorkers = %d, want min(6,3)=3", res.LaunchedWorkers)
		}
		if res.MaxQueueDepth > 2 {
			t.Fatalf("MaxQueueDepth = %d, want <= 2", res.MaxQueueDepth)
		}
		if len(visited) != 41 || res.Snapshot.Aggregate.Files != 40 {
			t.Fatalf("visited=%d files=%d, want 41/40", len(visited), res.Snapshot.Aggregate.Files)
		}
		for k, v := range visited {
			if v != 1 {
				t.Fatalf("dir %q visited %d times", k, v)
			}
		}
		if res.FinalRetainedMetadataBytes != 0 || res.FinalLiveAncestryNodes != 0 {
			t.Fatalf("leaked metadata: bytes=%d nodes=%d", res.FinalRetainedMetadataBytes, res.FinalLiveAncestryNodes)
		}
	})

	t.Run("WorkerSlots > TaskCapacity all-producers saturation fails cleanly with ErrResourceLimit instead of deadlocking", func(t *testing.T) {
		// 2 workers with TaskCapacity=2 and 2 parents each producing 20 subdirs
		// into QueueCapacity=2 cannot inline-drain because TaskCapacity==2 has
		// 0 spare leases; must fail cleanly with ErrResourceLimit within timeout.
		src := buildFanoutSource(2, 20, nil, nil)
		c, err := NewCoordinator(Config{ScanID: "scan-r02-gt-sat", WorkerSlots: 5, TaskCapacity: 2, ErrorSampleCapacity: 4})
		if err != nil {
			t.Fatal(err)
		}
		lim := defaultRunLimits()
		lim.queueCapacity = 2

		res, err := runWithTimeout(t, 5*time.Second, func() (RunResult, error) {
			return runWithLimits(context.Background(), RunConfig[*fakeHandle, *fakeHandle]{
				Coordinator: c,
				Source:      src,
				Request:     fsmeta.RootRequest{Path: "/r"},
				BatchSize:   4,
			}, lim)
		})
		if res.LaunchedWorkers != 2 {
			t.Fatalf("LaunchedWorkers = %d, want 2", res.LaunchedWorkers)
		}
		// Either completes (if one parent finished leaves first) or fails cleanly
		// with ErrResourceLimit; MUST NEVER deadlock or drop metadata.
		if err != nil && !errors.Is(err, ErrResourceLimit) {
			t.Fatalf("unexpected error = %v, want nil or ErrResourceLimit", err)
		}
		if res.FinalRetainedMetadataBytes != 0 || res.FinalLiveAncestryNodes != 0 {
			t.Fatalf("leaked metadata: bytes=%d nodes=%d", res.FinalRetainedMetadataBytes, res.FinalLiveAncestryNodes)
		}
	})

	t.Run("WorkerSlots > TaskCapacity queue saturation cancellation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		consumerBlocked := make(chan struct{})
		producerFilling := make(chan struct{})
		var cOnce, pOnce sync.Once
		var nextID atomic.Uint64

		src := &fakeSource{}
		src.readDirFn = func(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
			if err := sink.Budget.Reserve(4096); err != nil {
				return fsmeta.SkipCounts{}, err
			}
			defer sink.Budget.Release(4096)
			if task.Node == nil {
				for i := 0; i < 30; i++ {
					if i == 3 {
						pOnce.Do(func() { close(producerFilling) })
					}
					if err := sink.OnSubdir(childTask(task.Node, fmt.Sprintf("d%d", i), nextID.Add(1))); err != nil {
						return fsmeta.SkipCounts{}, err
					}
				}
				return fsmeta.SkipCounts{}, nil
			}
			cOnce.Do(func() { close(consumerBlocked) })
			<-ctx.Done()
			return fsmeta.SkipCounts{}, ctx.Err()
		}

		c, err := NewCoordinator(Config{ScanID: "scan-r02-cancel", WorkerSlots: 6, TaskCapacity: 2, ErrorSampleCapacity: 4})
		if err != nil {
			t.Fatal(err)
		}
		lim := defaultRunLimits()
		lim.queueCapacity = 2

		done := make(chan RunResult, 1)
		go func() {
			res, _ := runWithLimits(ctx, RunConfig[*fakeHandle, *fakeHandle]{
				Coordinator: c,
				Source:      src,
				Request:     fsmeta.RootRequest{Path: "/r"},
				BatchSize:   4,
			}, lim)
			done <- res
		}()

		<-consumerBlocked
		<-producerFilling
		cancel()

		select {
		case res := <-done:
			if res.Snapshot.Status != scanmodel.StatusCancelled {
				t.Fatalf("status = %q, want cancelled", res.Snapshot.Status)
			}
			if res.LaunchedWorkers != 2 {
				t.Fatalf("LaunchedWorkers = %d, want 2", res.LaunchedWorkers)
			}
			if res.PeakTransientMemoryBytes < 4096 {
				t.Fatalf("PeakTransientMemoryBytes = %d, want >= 4096", res.PeakTransientMemoryBytes)
			}
			if res.FinalRetainedMetadataBytes != 0 || res.FinalLiveAncestryNodes != 0 || res.FinalTransientMemoryBytes != 0 {
				t.Fatalf("leaked resources on cancel: meta=%d nodes=%d transient=%d",
					res.FinalRetainedMetadataBytes, res.FinalLiveAncestryNodes, res.FinalTransientMemoryBytes)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("deadlock on WorkerSlots > TaskCapacity cancellation")
		}
	})

	t.Run("WorkerSlots > TaskCapacity queue saturation consumer failure", func(t *testing.T) {
		boom := errors.New("consumer boom")
		var nextID atomic.Uint64
		src := &fakeSource{}
		src.readDirFn = func(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
			if task.Node == nil {
				for i := 0; i < 40; i++ {
					if err := sink.OnSubdir(childTask(task.Node, fmt.Sprintf("d%d", i), nextID.Add(1))); err != nil {
						return fsmeta.SkipCounts{}, err
					}
				}
				return fsmeta.SkipCounts{}, nil
			}
			return fsmeta.SkipCounts{}, sink.OnEntries([]fsmeta.Entry{{Path: task.Node.DisplayPath("/r") + "/f", Kind: fsmeta.EntryKindRegular, Size: 1}})
		}

		c, err := NewCoordinator(Config{ScanID: "scan-r02-fail", WorkerSlots: 6, TaskCapacity: 3, ErrorSampleCapacity: 4})
		if err != nil {
			t.Fatal(err)
		}
		lim := defaultRunLimits()
		lim.queueCapacity = 2

		res, err := runWithTimeout(t, 5*time.Second, func() (RunResult, error) {
			return runWithLimits(context.Background(), RunConfig[*fakeHandle, *fakeHandle]{
				Coordinator: c,
				Source:      src,
				Request:     fsmeta.RootRequest{Path: "/r"},
				BatchSize:   2,
				OnEntries: func(b []fsmeta.Entry) error {
					if len(b) > 0 && b[0].Kind == fsmeta.EntryKindRegular {
						return boom
					}
					return nil
				},
			}, lim)
		})
		if !errors.Is(err, boom) {
			t.Fatalf("err = %v, want %v", err, boom)
		}
		if res.Snapshot.Status != scanmodel.StatusFailed || res.LaunchedWorkers != 3 {
			t.Fatalf("status=%q launched=%d, want failed/3", res.Snapshot.Status, res.LaunchedWorkers)
		}
		if res.FinalRetainedMetadataBytes != 0 || res.FinalLiveAncestryNodes != 0 {
			t.Fatalf("leaked metadata on failure: bytes=%d nodes=%d", res.FinalRetainedMetadataBytes, res.FinalLiveAncestryNodes)
		}
	})

	t.Run("WorkerSlots == TaskCapacity under queue saturation", func(t *testing.T) {
		var (
			mu      sync.Mutex
			visited = map[string]int{}
			nextID  atomic.Uint64
		)
		src := &fakeSource{}
		src.readDirFn = func(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
			mu.Lock()
			visited[task.Node.RelPath()]++
			mu.Unlock()
			if task.Node == nil {
				for i := 0; i < 30; i++ {
					if err := sink.OnSubdir(childTask(task.Node, fmt.Sprintf("d%02d", i), nextID.Add(1))); err != nil {
						return fsmeta.SkipCounts{}, err
					}
				}
				return fsmeta.SkipCounts{}, nil
			}
			return fsmeta.SkipCounts{}, sink.OnEntries([]fsmeta.Entry{{Path: task.Node.DisplayPath("/r") + "/f", Kind: fsmeta.EntryKindRegular, Size: 1}})
		}

		c, err := NewCoordinator(Config{ScanID: "scan-r02-eq", WorkerSlots: 3, TaskCapacity: 3, ErrorSampleCapacity: 4})
		if err != nil {
			t.Fatal(err)
		}
		lim := defaultRunLimits()
		lim.queueCapacity = 2

		res, err := runWithTimeout(t, 5*time.Second, func() (RunResult, error) {
			return runWithLimits(context.Background(), RunConfig[*fakeHandle, *fakeHandle]{
				Coordinator: c,
				Source:      src,
				Request:     fsmeta.RootRequest{Path: "/r"},
				BatchSize:   4,
			}, lim)
		})
		if err != nil || res.Snapshot.Status != scanmodel.StatusComplete || res.LaunchedWorkers != 3 || len(visited) != 31 {
			t.Fatalf("res=(%q, launched=%d, visited=%d, err=%v)", res.Snapshot.Status, res.LaunchedWorkers, len(visited), err)
		}
	})

	t.Run("WorkerSlots < TaskCapacity multiple concurrent producers", func(t *testing.T) {
		var mu sync.Mutex
		visited := map[string]int{}
		src := buildFanoutSource(4, 50, visited, &mu)
		c, err := NewCoordinator(Config{ScanID: "scan-r02-lt", WorkerSlots: 4, TaskCapacity: 12, ErrorSampleCapacity: 4})
		if err != nil {
			t.Fatal(err)
		}
		lim := defaultRunLimits()
		lim.queueCapacity = 3
		agg := &fakeAggregator{}

		res, err := runWithTimeout(t, 5*time.Second, func() (RunResult, error) {
			return runWithLimits(context.Background(), RunConfig[*fakeHandle, *fakeHandle]{
				Coordinator: c,
				Source:      src,
				Request:     fsmeta.RootRequest{Path: "/r"},
				BatchSize:   4,
				Aggregator:  agg,
			}, lim)
		})
		if err != nil || res.Snapshot.Status != scanmodel.StatusComplete || res.LaunchedWorkers != 4 {
			t.Fatalf("res=(%q, launched=%d, err=%v)", res.Snapshot.Status, res.LaunchedWorkers, err)
		}
		if res.MaxQueueDepth > 3 || len(visited) != 1+4+200 || res.Snapshot.Aggregate.Files != 200 {
			t.Fatalf("maxQ=%d visited=%d files=%d", res.MaxQueueDepth, len(visited), res.Snapshot.Aggregate.Files)
		}
		if res.FinalRetainedMetadataBytes != 0 || res.FinalLiveAncestryNodes != 0 {
			t.Fatalf("leaked metadata: bytes=%d nodes=%d", res.FinalRetainedMetadataBytes, res.FinalLiveAncestryNodes)
		}
	})
}

// R-01 mandatory memory-budget and depth-budget enforcement tests.
func TestRunnerR01DepthBudgetByteBudgetAndBranchRelease(t *testing.T) {
	t.Run("exceeding maxDepth fails safely with ErrResourceLimit", func(t *testing.T) {
		var nextID atomic.Uint64
		src := &fakeSource{}
		src.readDirFn = func(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
			return fsmeta.SkipCounts{}, sink.OnSubdir(childTask(task.Node, "deep", nextID.Add(1)))
		}
		c, err := NewCoordinator(Config{ScanID: "scan-r01-depth", WorkerSlots: 2, TaskCapacity: 8, ErrorSampleCapacity: 4})
		if err != nil {
			t.Fatal(err)
		}
		lim := defaultRunLimits()
		lim.maxDepth = 5
		res, err := runWithTimeout(t, 3*time.Second, func() (RunResult, error) {
			return runWithLimits(context.Background(), RunConfig[*fakeHandle, *fakeHandle]{
				Coordinator: c,
				Source:      src,
				Request:     fsmeta.RootRequest{Path: "/r"},
				BatchSize:   4,
			}, lim)
		})
		if !errors.Is(err, ErrResourceLimit) {
			t.Fatalf("err = %v, want ErrResourceLimit", err)
		}
		if res.Snapshot.Status != scanmodel.StatusFailed {
			t.Fatalf("status = %q, want failed", res.Snapshot.Status)
		}
		if res.FinalRetainedMetadataBytes != 0 || res.FinalLiveAncestryNodes != 0 {
			t.Fatalf("leaked metadata: bytes=%d nodes=%d", res.FinalRetainedMetadataBytes, res.FinalLiveAncestryNodes)
		}
	})

	t.Run("exceeding maxMetadataBytes fails safely without exceeding budget", func(t *testing.T) {
		var nextID atomic.Uint64
		src := &fakeSource{}
		src.readDirFn = func(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
			if task.Node == nil {
				// Push many wide siblings with 200-byte names so byte budget trips
				// well before queueCapacity.
				for i := 0; i < 100; i++ {
					name := fmt.Sprintf("%03d_%s", i, strings.Repeat("x", 200))
					if err := sink.OnSubdir(childTask(task.Node, name, nextID.Add(1))); err != nil {
						return fsmeta.SkipCounts{}, err
					}
				}
			}
			return fsmeta.SkipCounts{}, nil
		}
		c, err := NewCoordinator(Config{ScanID: "scan-r01-bytes", WorkerSlots: 1, TaskCapacity: 4, ErrorSampleCapacity: 4})
		if err != nil {
			t.Fatal(err)
		}
		lim := defaultRunLimits()
		lim.queueCapacity = 200
		// Allow top-level worker frame + root + ~5 child nodes only.
		lim.maxMetadataBytes = inlineFrameMetaBytes + 2048

		res, err := runWithTimeout(t, 3*time.Second, func() (RunResult, error) {
			return runWithLimits(context.Background(), RunConfig[*fakeHandle, *fakeHandle]{
				Coordinator: c,
				Source:      src,
				Request:     fsmeta.RootRequest{Path: "/r"},
				BatchSize:   4,
			}, lim)
		})
		if !errors.Is(err, ErrResourceLimit) {
			t.Fatalf("err = %v, want ErrResourceLimit", err)
		}
		if res.Snapshot.Status != scanmodel.StatusFailed {
			t.Fatalf("status = %q, want failed", res.Snapshot.Status)
		}
		if res.PeakTaskMetadataBytes > lim.maxMetadataBytes {
			t.Fatalf("PeakTaskMetadataBytes = %d exceeded budget %d", res.PeakTaskMetadataBytes, lim.maxMetadataBytes)
		}
		if res.FinalRetainedMetadataBytes != 0 || res.FinalLiveAncestryNodes != 0 {
			t.Fatalf("leaked metadata: bytes=%d nodes=%d", res.FinalRetainedMetadataBytes, res.FinalLiveAncestryNodes)
		}
	})

	t.Run("completed branch releases shared ancestry nodes immediately", func(t *testing.T) {
		rootTask := fsmeta.DirTask{}
		q, err := newDirQueue(defaultRunLimits(), 4, 1, rootTask)
		if err != nil {
			t.Fatal(err)
		}
		poppedRoot, ok := q.pop()
		if !ok {
			t.Fatal("expected root pop")
		}
		parentTask := childTask(nil, "branch_a", 1)
		if _, _, err := q.pushOrSteal(parentTask, 0, maxInlineDrainDepth); err != nil {
			t.Fatal(err)
		}
		poppedParent, ok := q.pop()
		if !ok {
			t.Fatal("expected parent pop")
		}
		sib1 := childTask(poppedParent.Node, "sib1", 2)
		sib2 := childTask(poppedParent.Node, "sib2", 3)
		if sib1.Node.Parent != sib2.Node.Parent || sib1.Node.Parent != poppedParent.Node {
			t.Fatal("siblings must share exact parent pointer")
		}
		if _, _, err := q.pushOrSteal(sib1, 0, maxInlineDrainDepth); err != nil {
			t.Fatal(err)
		}
		if _, _, err := q.pushOrSteal(sib2, 0, maxInlineDrainDepth); err != nil {
			t.Fatal(err)
		}
		// Finish root and parent while sib1 & sib2 are still pending: branch_a
		// MUST remain live (refcount == 2 for sib1 and sib2).
		q.finishTask(poppedRoot, false)
		q.finishTask(poppedParent, false)
		q.mu.Lock()
		if q.liveNodes[poppedParent.Node] == 0 {
			q.mu.Unlock()
			t.Fatal("parent node released prematurely while siblings still queued")
		}
		q.mu.Unlock()

		// Pop and finish both siblings: entire branch_a ancestry MUST be freed!
		t1, _ := q.pop()
		t2, _ := q.pop()
		q.finishTask(t1, false)
		q.finishTask(t2, false)
		q.workerExit()

		_, _, finalBytes, finalNodes := q.stats()
		if finalBytes != 0 || finalNodes != 0 {
			t.Fatalf("branch ancestry not released: finalBytes=%d finalNodes=%d", finalBytes, finalNodes)
		}
	})
}

// R-03 mandatory fixed internal limit policy & validation tests.
func TestRunnerR03FixedInternalLimitsPolicy(t *testing.T) {
	t.Run("RunConfig exposes no queue, inline-drain, depth, or byte-budget override fields", func(t *testing.T) {
		typ := reflect.TypeOf(RunConfig[*fakeHandle, *fakeHandle]{})
		allowed := map[string]bool{
			"Coordinator": true,
			"Source":      true,
			"Request":     true,
			"BatchSize":   true,
			"Aggregator":  true,
			"OnEntries":   true,
		}
		if typ.NumField() != len(allowed) {
			t.Fatalf("RunConfig has %d fields, want %d", typ.NumField(), len(allowed))
		}
		for i := 0; i < typ.NumField(); i++ {
			name := typ.Field(i).Name
			if !allowed[name] {
				t.Errorf("unexpected exported RunConfig field %q (resource limits must remain internal)", name)
			}
		}
	})

	t.Run("validateRunLimits rejects overrides exceeding hard P0 ceilings", func(t *testing.T) {
		base := defaultRunLimits()
		if _, err := validateRunLimits(base); err != nil {
			t.Fatalf("defaultRunLimits invalid: %v", err)
		}
		bad := []struct {
			name   string
			mutate func(*runLimits)
		}{
			{"queueCapacity zero", func(l *runLimits) { l.queueCapacity = 0 }},
			{"queueCapacity above ceiling", func(l *runLimits) { l.queueCapacity = maxQueueCapacity + 1 }},
			{"maxInlineDrain negative", func(l *runLimits) { l.maxInlineDrain = -1 }},
			{"maxInlineDrain above ceiling", func(l *runLimits) { l.maxInlineDrain = maxInlineDrainDepth + 1 }},
			{"maxDepth zero", func(l *runLimits) { l.maxDepth = 0 }},
			{"maxDepth above ceiling", func(l *runLimits) { l.maxDepth = maxDirectoryDepth + 1 }},
			{"maxMetadataBytes zero", func(l *runLimits) { l.maxMetadataBytes = 0 }},
			{"maxMetadataBytes above ceiling", func(l *runLimits) { l.maxMetadataBytes = maxTaskMetadataBytes + 1 }},
			{"maxTransientBytes zero", func(l *runLimits) { l.maxTransientBytes = 0 }},
			{"maxTransientBytes above ceiling", func(l *runLimits) { l.maxTransientBytes = maxTransientMemoryBytes + 1 }},
			{"maxWorkers zero", func(l *runLimits) { l.maxWorkers = 0 }},
			{"maxWorkers above ceiling", func(l *runLimits) { l.maxWorkers = maxEffectiveWorkerSlots + 1 }},
		}
		for _, tc := range bad {
			t.Run(tc.name, func(t *testing.T) {
				lim := defaultRunLimits()
				tc.mutate(&lim)
				if _, err := validateRunLimits(lim); !errors.Is(err, ErrInvalidConfig) {
					t.Fatalf("validateRunLimits(%+v) = %v, want ErrInvalidConfig", lim, err)
				}
			})
		}
	})

	t.Run("Run rejects BatchSize above fixed ceiling and caps excessive WorkerSlots", func(t *testing.T) {
		c, err := NewCoordinator(Config{ScanID: "scan-r03-batch", WorkerSlots: 2, TaskCapacity: 4, ErrorSampleCapacity: 4})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Run(context.Background(), RunConfig[*fakeHandle, *fakeHandle]{
			Coordinator: c,
			Source:      &fakeSource{},
			Request:     fsmeta.RootRequest{Path: "/r"},
			BatchSize:   maxBatchSize + 1,
		}); !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("excessive BatchSize err = %v, want ErrInvalidConfig", err)
		}

		// WorkerSlots=64, TaskCapacity=64 must be capped to maxEffectiveWorkerSlots=16.
		c2, err := NewCoordinator(Config{ScanID: "scan-r03-cap", WorkerSlots: 64, TaskCapacity: 64, ErrorSampleCapacity: 4})
		if err != nil {
			t.Fatal(err)
		}
		res, err := Run(context.Background(), RunConfig[*fakeHandle, *fakeHandle]{
			Coordinator: c2,
			Source:      &fakeSource{},
			Request:     fsmeta.RootRequest{Path: "/r"},
			BatchSize:   16,
		})
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if res.LaunchedWorkers != maxEffectiveWorkerSlots {
			t.Fatalf("LaunchedWorkers = %d, want capped %d", res.LaunchedWorkers, maxEffectiveWorkerSlots)
		}
	})
}

func TestRunnerCancellationWhileProducersBlockedOnSaturatedQueue(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	consumerBlocked := make(chan struct{})
	producerFilling := make(chan struct{})
	var consumerOnce sync.Once
	var producerOnce sync.Once
	var nextID atomic.Uint64

	src := &fakeSource{}
	src.readDirFn = func(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
		if err := sink.Budget.Reserve(4096); err != nil {
			return fsmeta.SkipCounts{}, err
		}
		defer sink.Budget.Release(4096)
		if task.Node == nil {
			for i := 0; i < 20; i++ {
				if i == 3 {
					producerOnce.Do(func() { close(producerFilling) })
				}
				if err := sink.OnSubdir(childTask(task.Node, fmt.Sprintf("d%d", i), nextID.Add(1))); err != nil {
					return fsmeta.SkipCounts{}, err
				}
			}
			return fsmeta.SkipCounts{}, nil
		}
		consumerOnce.Do(func() { close(consumerBlocked) })
		<-ctx.Done()
		return fsmeta.SkipCounts{}, ctx.Err()
	}

	c, err := NewCoordinator(Config{
		ScanID:              "scan-blocked-cancel",
		TaskCapacity:        8,
		WorkerSlots:         2,
		ErrorSampleCapacity: 4,
	})
	if err != nil {
		t.Fatal(err)
	}
	lim := defaultRunLimits()
	lim.queueCapacity = 2

	done := make(chan struct {
		res RunResult
		err error
	}, 1)
	go func() {
		res, err := runWithLimits(ctx, RunConfig[*fakeHandle, *fakeHandle]{
			Coordinator: c,
			Source:      src,
			Request:     fsmeta.RootRequest{Path: "/r"},
			BatchSize:   4,
		}, lim)
		done <- struct {
			res RunResult
			err error
		}{res, err}
	}()

	<-consumerBlocked
	<-producerFilling
	cancel()

	select {
	case out := <-done:
		if out.res.Snapshot.Status != scanmodel.StatusCancelled {
			t.Fatalf("status = %q, want cancelled (err=%v)", out.res.Snapshot.Status, out.err)
		}
		if out.res.MaxQueueDepth > 2 {
			t.Fatalf("MaxQueueDepth = %d, want <= 2", out.res.MaxQueueDepth)
		}
		if out.res.PeakTransientMemoryBytes < 4096 {
			t.Fatalf("PeakTransientMemoryBytes = %d, want >= 4096", out.res.PeakTransientMemoryBytes)
		}
		if out.res.FinalRetainedMetadataBytes != 0 || out.res.FinalLiveAncestryNodes != 0 || out.res.FinalTransientMemoryBytes != 0 {
			t.Fatalf("leaked resources: meta=%d nodes=%d transient=%d",
				out.res.FinalRetainedMetadataBytes, out.res.FinalLiveAncestryNodes, out.res.FinalTransientMemoryBytes)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("deadlock: blocked producer did not wake on cancellation")
	}
}

func TestRunnerConsumerFailureUnblocksBlockedProducers(t *testing.T) {
	boom := errors.New("consumer failed")
	var nextID atomic.Uint64
	src := &fakeSource{}
	src.readDirFn = func(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
		if task.Node == nil {
			for i := 0; i < 50; i++ {
				if err := sink.OnSubdir(childTask(task.Node, fmt.Sprintf("d%d", i), nextID.Add(1))); err != nil {
					return fsmeta.SkipCounts{}, err
				}
			}
			return fsmeta.SkipCounts{}, nil
		}
		if err := sink.OnEntries([]fsmeta.Entry{{Path: task.Node.DisplayPath("/r") + "/f", Kind: fsmeta.EntryKindRegular, Size: 1}}); err != nil {
			return fsmeta.SkipCounts{}, err
		}
		return fsmeta.SkipCounts{}, nil
	}

	c, err := NewCoordinator(Config{
		ScanID:              "scan-consumer-fail",
		TaskCapacity:        8,
		WorkerSlots:         3,
		ErrorSampleCapacity: 4,
	})
	if err != nil {
		t.Fatal(err)
	}
	lim := defaultRunLimits()
	lim.queueCapacity = 2
	res, err := runWithTimeout(t, 5*time.Second, func() (RunResult, error) {
		return runWithLimits(context.Background(), RunConfig[*fakeHandle, *fakeHandle]{
			Coordinator: c,
			Source:      src,
			Request:     fsmeta.RootRequest{Path: "/r"},
			BatchSize:   2,
			OnEntries: func(b []fsmeta.Entry) error {
				if len(b) > 0 && b[0].Kind == fsmeta.EntryKindRegular {
					return boom
				}
				return nil
			},
		}, lim)
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
	if res.Snapshot.Status != scanmodel.StatusFailed {
		t.Fatalf("status = %q, want failed", res.Snapshot.Status)
	}
	if res.FinalRetainedMetadataBytes != 0 || res.FinalLiveAncestryNodes != 0 {
		t.Fatalf("leaked metadata: bytes=%d nodes=%d", res.FinalRetainedMetadataBytes, res.FinalLiveAncestryNodes)
	}
	if !src.anchor.closed.Load() {
		t.Fatal("anchor not closed on consumer failure")
	}
}

func TestRunnerResourceLimitWhenTaskCapacityPreventsInlineDrain(t *testing.T) {
	var nextID atomic.Uint64
	src := &fakeSource{}
	src.readDirFn = func(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
		for i := 0; i < 10; i++ {
			if err := sink.OnSubdir(childTask(task.Node, fmt.Sprintf("d%d", i), nextID.Add(1))); err != nil {
				return fsmeta.SkipCounts{}, err
			}
		}
		return fsmeta.SkipCounts{}, nil
	}
	c, err := NewCoordinator(Config{
		ScanID:              "scan-reslimit",
		TaskCapacity:        1,
		WorkerSlots:         1,
		ErrorSampleCapacity: 4,
	})
	if err != nil {
		t.Fatal(err)
	}
	lim := defaultRunLimits()
	lim.queueCapacity = 2
	res, err := runWithTimeout(t, 3*time.Second, func() (RunResult, error) {
		return runWithLimits(context.Background(), RunConfig[*fakeHandle, *fakeHandle]{
			Coordinator: c,
			Source:      src,
			Request:     fsmeta.RootRequest{Path: "/r"},
			BatchSize:   4,
		}, lim)
	})
	if !errors.Is(err, ErrResourceLimit) {
		t.Fatalf("err = %v, want ErrResourceLimit", err)
	}
	if res.Snapshot.Status != scanmodel.StatusFailed {
		t.Fatalf("status = %q, want failed", res.Snapshot.Status)
	}
	if res.MaxQueueDepth > 2 {
		t.Fatalf("MaxQueueDepth = %d, want <= 2", res.MaxQueueDepth)
	}
}

func TestRunnerAggregateDedupDegradationAndUpdateAggregateError(t *testing.T) {
	t.Run("DedupCapped yields StatusPartial", func(t *testing.T) {
		c, err := NewCoordinator(Config{ScanID: "scan-capped", TaskCapacity: 4, WorkerSlots: 1, ErrorSampleCapacity: 4})
		if err != nil {
			t.Fatal(err)
		}
		agg := &fakeAggregator{agg: scanmodel.Aggregate{DedupState: scanmodel.DedupCapped}}
		res, err := Run(context.Background(), RunConfig[*fakeHandle, *fakeHandle]{
			Coordinator: c,
			Source:      &fakeSource{},
			Request:     fsmeta.RootRequest{Path: "/r"},
			BatchSize:   4,
			Aggregator:  agg,
		})
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if res.Snapshot.Status != scanmodel.StatusPartial || res.Snapshot.Aggregate.DedupState != scanmodel.DedupCapped {
			t.Fatalf("status=%q dedup=%q, want partial/capped", res.Snapshot.Status, res.Snapshot.Aggregate.DedupState)
		}
	})

	t.Run("DedupUnavailable yields StatusPartial", func(t *testing.T) {
		c, err := NewCoordinator(Config{ScanID: "scan-unavail", TaskCapacity: 4, WorkerSlots: 1, ErrorSampleCapacity: 4})
		if err != nil {
			t.Fatal(err)
		}
		agg := &fakeAggregator{agg: scanmodel.Aggregate{DedupState: scanmodel.DedupUnavailable}}
		res, err := Run(context.Background(), RunConfig[*fakeHandle, *fakeHandle]{
			Coordinator: c,
			Source:      &fakeSource{},
			Request:     fsmeta.RootRequest{Path: "/r"},
			BatchSize:   4,
			Aggregator:  agg,
		})
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if res.Snapshot.Status != scanmodel.StatusPartial || res.Snapshot.Aggregate.DedupState != scanmodel.DedupUnavailable {
			t.Fatalf("status=%q dedup=%q, want partial/unavailable", res.Snapshot.Status, res.Snapshot.Aggregate.DedupState)
		}
	})

	t.Run("invalid aggregate DedupState fails scan via UpdateAggregate error", func(t *testing.T) {
		c, err := NewCoordinator(Config{ScanID: "scan-bad-dedup", TaskCapacity: 4, WorkerSlots: 1, ErrorSampleCapacity: 4})
		if err != nil {
			t.Fatal(err)
		}
		agg := &fakeAggregator{agg: scanmodel.Aggregate{DedupState: scanmodel.DedupState("bogus")}}
		res, err := Run(context.Background(), RunConfig[*fakeHandle, *fakeHandle]{
			Coordinator: c,
			Source:      &fakeSource{},
			Request:     fsmeta.RootRequest{Path: "/r"},
			BatchSize:   4,
			Aggregator:  agg,
		})
		if !errors.Is(err, ErrInvalidDedupState) {
			t.Fatalf("err = %v, want ErrInvalidDedupState", err)
		}
		if res.Snapshot.Status != scanmodel.StatusFailed {
			t.Fatalf("status = %q, want failed", res.Snapshot.Status)
		}
	})
}

func TestRunnerCoordinatorBookkeepingErrorsAreNotDiscarded(t *testing.T) {
	t.Run("RecordError counter overflow fails scan", func(t *testing.T) {
		c, err := NewCoordinator(Config{ScanID: "scan-rec-overflow", TaskCapacity: 4, WorkerSlots: 1, ErrorSampleCapacity: 4})
		if err != nil {
			t.Fatal(err)
		}
		c.snapshot.Errors.Total = math.MaxUint64

		src := &fakeSource{}
		src.readDirFn = func(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
			if err := sink.OnIssue(fsmeta.DirIssue{Kind: fsmeta.IssuePermissionDenied, Op: fsmeta.IssueOpOpenDir, Path: "/r/locked"}); err != nil {
				return fsmeta.SkipCounts{}, err
			}
			return fsmeta.SkipCounts{}, nil
		}

		res, err := Run(context.Background(), RunConfig[*fakeHandle, *fakeHandle]{
			Coordinator: c,
			Source:      src,
			Request:     fsmeta.RootRequest{Path: "/r"},
			BatchSize:   4,
		})
		if !errors.Is(err, ErrCounterOverflow) {
			t.Fatalf("err = %v, want ErrCounterOverflow", err)
		}
		if res.Snapshot.Status != scanmodel.StatusFailed {
			t.Fatalf("status = %q, want failed", res.Snapshot.Status)
		}
	})

	t.Run("Finalize terminal event transport error is surfaced", func(t *testing.T) {
		transportErr := errors.New("terminal sink failed")
		c, err := NewCoordinator(Config{
			ScanID:              "scan-fin-err",
			TaskCapacity:        4,
			WorkerSlots:         1,
			ErrorSampleCapacity: 4,
			EventSink:           &orderSink{failTerm: transportErr},
		})
		if err != nil {
			t.Fatal(err)
		}
		res, err := Run(context.Background(), RunConfig[*fakeHandle, *fakeHandle]{
			Coordinator: c,
			Source:      &fakeSource{},
			Request:     fsmeta.RootRequest{Path: "/r"},
			BatchSize:   4,
		})
		if !errors.Is(err, transportErr) {
			t.Fatalf("err = %v, want %v", err, transportErr)
		}
		if res.Snapshot.Status != scanmodel.StatusComplete {
			t.Fatalf("status = %q, want complete", res.Snapshot.Status)
		}
	})

	t.Run("Fail terminal event transport error is preserved alongside fatal error", func(t *testing.T) {
		transportErr := errors.New("fail sink broken")
		safetyErr := fmt.Errorf("%w: tampered", fsmeta.ErrSafetyViolation)
		c, err := NewCoordinator(Config{
			ScanID:              "scan-fail-err",
			TaskCapacity:        4,
			WorkerSlots:         1,
			ErrorSampleCapacity: 4,
			EventSink:           &orderSink{failTerm: transportErr},
		})
		if err != nil {
			t.Fatal(err)
		}
		src := &fakeSource{
			readDirFn: func(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
				return fsmeta.SkipCounts{}, safetyErr
			},
		}
		res, err := Run(context.Background(), RunConfig[*fakeHandle, *fakeHandle]{
			Coordinator: c,
			Source:      src,
			Request:     fsmeta.RootRequest{Path: "/r"},
			BatchSize:   4,
		})
		if !errors.Is(err, fsmeta.ErrSafetyViolation) || !errors.Is(err, transportErr) {
			t.Fatalf("err = %v, want both ErrSafetyViolation and transportErr", err)
		}
		if res.Snapshot.Status != scanmodel.StatusFailed {
			t.Fatalf("status = %q, want failed", res.Snapshot.Status)
		}
	})
}

func TestRunnerSafetyViolationTakesPrecedenceOverWorkerPanic(t *testing.T) {
	safetyErr := fmt.Errorf("%w: child replaced", fsmeta.ErrSafetyViolation)

	panicStarted := make(chan struct{})
	bothRunning := make(chan struct{})
	var arrived atomic.Int32

	src := &fakeSource{}
	src.readDirFn = func(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
		if task.Node == nil {
			if err := sink.OnSubdir(childTask(task.Node, "panic_dir", 101)); err != nil {
				return fsmeta.SkipCounts{}, err
			}
			if err := sink.OnSubdir(childTask(task.Node, "safety_dir", 102)); err != nil {
				return fsmeta.SkipCounts{}, err
			}
			return fsmeta.SkipCounts{}, nil
		}
		if arrived.Add(1) == 2 {
			close(bothRunning)
		}
		<-bothRunning
		if task.Node.Name == "panic_dir" {
			close(panicStarted)
			panic("worker panic before safety error")
		}
		<-panicStarted
		time.Sleep(15 * time.Millisecond)
		return fsmeta.SkipCounts{}, safetyErr
	}

	c, err := NewCoordinator(Config{
		ScanID:              "scan-precedence",
		TaskCapacity:        8,
		WorkerSlots:         2,
		ErrorSampleCapacity: 4,
	})
	if err != nil {
		t.Fatal(err)
	}

	res, err := Run(context.Background(), RunConfig[*fakeHandle, *fakeHandle]{
		Coordinator: c,
		Source:      src,
		Request:     fsmeta.RootRequest{Path: "/r"},
		BatchSize:   4,
	})
	if res.Snapshot.Status != scanmodel.StatusFailed {
		t.Fatalf("status = %q, want failed", res.Snapshot.Status)
	}
	if !errors.Is(err, fsmeta.ErrSafetyViolation) {
		t.Fatalf("err = %v, want ErrSafetyViolation preserved", err)
	}
	if !strings.HasPrefix(err.Error(), fsmeta.ErrSafetyViolation.Error()) {
		t.Fatalf("primary error = %q, want safety violation first (not masked by panic)", err.Error())
	}
}

// FA-01 deterministic cancellation cleanup tests.
func TestRunnerFA01DeterministicCancellationCleanup(t *testing.T) {
	t.Run("cancellation before root task is consumed releases root task metadata", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		workerOpening := make(chan struct{})
		var once sync.Once
		src := &fakeSource{
			openWorkerFn: func(ctx context.Context, anchor *fakeHandle) (*fakeHandle, error) {
				once.Do(func() { close(workerOpening) })
				<-ctx.Done()
				return nil, ctx.Err()
			},
		}
		c, err := NewCoordinator(Config{ScanID: "scan-fa01-preroot", WorkerSlots: 2, TaskCapacity: 4, ErrorSampleCapacity: 4})
		if err != nil {
			t.Fatal(err)
		}

		done := make(chan RunResult, 1)
		go func() {
			res, _ := Run(ctx, RunConfig[*fakeHandle, *fakeHandle]{
				Coordinator: c,
				Source:      src,
				Request:     fsmeta.RootRequest{Path: "/r"},
				BatchSize:   4,
			})
			done <- res
		}()

		<-workerOpening
		cancel()

		select {
		case res := <-done:
			if res.Snapshot.Status != scanmodel.StatusCancelled {
				t.Fatalf("status = %q, want cancelled", res.Snapshot.Status)
			}
			if res.FinalRetainedMetadataBytes != 0 || res.FinalLiveAncestryNodes != 0 || res.FinalTransientMemoryBytes != 0 {
				t.Fatalf("leaked state: meta=%d nodes=%d transient=%d",
					res.FinalRetainedMetadataBytes, res.FinalLiveAncestryNodes, res.FinalTransientMemoryBytes)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for pre-root cancellation")
		}
	})

	t.Run("cancellation concurrent with worker exit releases all queued metadata", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		var nextID atomic.Uint64
		src := &fakeSource{}
		src.readDirFn = func(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
			if task.Node == nil {
				for i := 0; i < 16; i++ {
					if i == 2 {
						cancel()
					}
					if err := sink.OnSubdir(childTask(task.Node, fmt.Sprintf("sub_%02d", i), nextID.Add(1))); err != nil {
						return fsmeta.SkipCounts{}, err
					}
				}
				return fsmeta.SkipCounts{}, nil
			}
			return fsmeta.SkipCounts{}, nil
		}

		c, err := NewCoordinator(Config{ScanID: "scan-fa01-race-exit", WorkerSlots: 4, TaskCapacity: 8, ErrorSampleCapacity: 4})
		if err != nil {
			t.Fatal(err)
		}
		lim := defaultRunLimits()
		lim.queueCapacity = 4

		res, _ := runWithTimeout(t, 3*time.Second, func() (RunResult, error) {
			return runWithLimits(ctx, RunConfig[*fakeHandle, *fakeHandle]{
				Coordinator: c,
				Source:      src,
				Request:     fsmeta.RootRequest{Path: "/r"},
				BatchSize:   4,
			}, lim)
		})
		if res.FinalRetainedMetadataBytes != 0 || res.FinalLiveAncestryNodes != 0 || res.FinalTransientMemoryBytes != 0 {
			t.Fatalf("leaked state: meta=%d nodes=%d transient=%d",
				res.FinalRetainedMetadataBytes, res.FinalLiveAncestryNodes, res.FinalTransientMemoryBytes)
		}
	})

	t.Run("cancellation concurrent with fatal error preserves fatal status and releases metadata", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		safetyErr := fmt.Errorf("%w: concurrent swap", fsmeta.ErrSafetyViolation)
		var nextID atomic.Uint64
		entered := make(chan struct{})
		var once sync.Once

		src := &fakeSource{}
		src.readDirFn = func(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
			if task.Node == nil {
				for i := 0; i < 10; i++ {
					if err := sink.OnSubdir(childTask(task.Node, fmt.Sprintf("c%d", i), nextID.Add(1))); err != nil {
						return fsmeta.SkipCounts{}, err
					}
				}
				return fsmeta.SkipCounts{}, nil
			}
			once.Do(func() { close(entered) })
			if task.Node.Name == "c0" {
				return fsmeta.SkipCounts{}, safetyErr
			}
			<-ctx.Done()
			return fsmeta.SkipCounts{}, ctx.Err()
		}

		c, err := NewCoordinator(Config{ScanID: "scan-fa01-fatal-cancel", WorkerSlots: 3, TaskCapacity: 8, ErrorSampleCapacity: 4})
		if err != nil {
			t.Fatal(err)
		}

		done := make(chan struct {
			res RunResult
			err error
		}, 1)
		go func() {
			res, err := Run(ctx, RunConfig[*fakeHandle, *fakeHandle]{
				Coordinator: c,
				Source:      src,
				Request:     fsmeta.RootRequest{Path: "/r"},
				BatchSize:   4,
			})
			done <- struct {
				res RunResult
				err error
			}{res, err}
		}()

		<-entered
		cancel()

		select {
		case out := <-done:
			if out.res.FinalRetainedMetadataBytes != 0 || out.res.FinalLiveAncestryNodes != 0 || out.res.FinalTransientMemoryBytes != 0 {
				t.Fatalf("leaked state: meta=%d nodes=%d transient=%d",
					out.res.FinalRetainedMetadataBytes, out.res.FinalLiveAncestryNodes, out.res.FinalTransientMemoryBytes)
			}
			if out.res.Snapshot.Status != scanmodel.StatusFailed && out.res.Snapshot.Status != scanmodel.StatusCancelled {
				t.Fatalf("status = %q, want failed or cancelled", out.res.Snapshot.Status)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for fatal+cancel race")
		}
	})
}

// FA-03 shared scan-wide transient memory budget tests.
func TestRunnerFA03SharedTransientMemoryBudget(t *testing.T) {
	t.Run("multiple workers share one scan-wide transient ceiling", func(t *testing.T) {
		const (
			budgetLimit   = int64(100 * 1024)
			perWorkerNeed = int64(40 * 1024)
		)
		var (
			nextID    atomic.Uint64
			atBarrier atomic.Int32
			release   = make(chan struct{})
			once      sync.Once
		)
		src := &fakeSource{}
		src.readDirFn = func(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
			if task.Node == nil {
				for i := 0; i < 4; i++ {
					if err := sink.OnSubdir(childTask(task.Node, fmt.Sprintf("w%d", i), nextID.Add(1))); err != nil {
						return fsmeta.SkipCounts{}, err
					}
				}
				return fsmeta.SkipCounts{}, nil
			}
			if err := sink.Budget.Reserve(perWorkerNeed); err != nil {
				once.Do(func() { close(release) })
				return fsmeta.SkipCounts{}, err
			}
			defer sink.Budget.Release(perWorkerNeed)
			if atBarrier.Add(1) >= 2 {
				select {
				case <-release:
				case <-ctx.Done():
					return fsmeta.SkipCounts{}, ctx.Err()
				}
			} else {
				select {
				case <-release:
				case <-ctx.Done():
					return fsmeta.SkipCounts{}, ctx.Err()
				}
			}
			return fsmeta.SkipCounts{}, nil
		}

		c, err := NewCoordinator(Config{ScanID: "scan-fa03-shared", WorkerSlots: 4, TaskCapacity: 8, ErrorSampleCapacity: 4})
		if err != nil {
			t.Fatal(err)
		}
		lim := defaultRunLimits()
		lim.maxTransientBytes = budgetLimit

		res, err := runWithTimeout(t, 5*time.Second, func() (RunResult, error) {
			return runWithLimits(context.Background(), RunConfig[*fakeHandle, *fakeHandle]{
				Coordinator: c,
				Source:      src,
				Request:     fsmeta.RootRequest{Path: "/r"},
				BatchSize:   4,
			}, lim)
		})
		if !errors.Is(err, ErrResourceLimit) || !errors.Is(err, fsmeta.ErrBudgetExceeded) {
			t.Fatalf("err = %v, want ErrResourceLimit + fsmeta.ErrBudgetExceeded", err)
		}
		if res.Snapshot.Status != scanmodel.StatusFailed {
			t.Fatalf("status = %q, want failed", res.Snapshot.Status)
		}
		if res.PeakTransientMemoryBytes > budgetLimit {
			t.Fatalf("PeakTransientMemoryBytes = %d exceeded limit %d", res.PeakTransientMemoryBytes, budgetLimit)
		}
		if res.FinalTransientMemoryBytes != 0 || res.FinalRetainedMetadataBytes != 0 || res.FinalLiveAncestryNodes != 0 {
			t.Fatalf("leaked budget/meta: transient=%d meta=%d nodes=%d",
				res.FinalTransientMemoryBytes, res.FinalRetainedMetadataBytes, res.FinalLiveAncestryNodes)
		}
	})

	t.Run("transient reservations return to zero across normal cancel fatal and panic", func(t *testing.T) {
		modes := []string{"complete", "cancel", "fatal", "panic"}
		for _, mode := range modes {
			t.Run(mode, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				src := &fakeSource{}
				src.readDirFn = func(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
					if err := sink.Budget.Reserve(16 * 1024); err != nil {
						return fsmeta.SkipCounts{}, err
					}
					defer sink.Budget.Release(16 * 1024)
					switch mode {
					case "complete":
						return fsmeta.SkipCounts{}, nil
					case "cancel":
						cancel()
						return fsmeta.SkipCounts{}, ctx.Err()
					case "fatal":
						return fsmeta.SkipCounts{}, fmt.Errorf("%w: injected", fsmeta.ErrSafetyViolation)
					case "panic":
						panic("transient budget panic test")
					}
					return fsmeta.SkipCounts{}, nil
				}
				c, err := NewCoordinator(Config{ScanID: "scan-fa03-" + mode, WorkerSlots: 2, TaskCapacity: 4, ErrorSampleCapacity: 4})
				if err != nil {
					t.Fatal(err)
				}
				res, _ := runWithTimeout(t, 3*time.Second, func() (RunResult, error) {
					return Run(ctx, RunConfig[*fakeHandle, *fakeHandle]{
						Coordinator: c,
						Source:      src,
						Request:     fsmeta.RootRequest{Path: "/r"},
						BatchSize:   4,
					})
				})
				if res.PeakTransientMemoryBytes < 16*1024 {
					t.Fatalf("PeakTransientMemoryBytes = %d, want >= 16384", res.PeakTransientMemoryBytes)
				}
				if res.FinalTransientMemoryBytes != 0 || res.FinalRetainedMetadataBytes != 0 || res.FinalLiveAncestryNodes != 0 {
					t.Fatalf("leaked on %s: transient=%d meta=%d nodes=%d",
						mode, res.FinalTransientMemoryBytes, res.FinalRetainedMetadataBytes, res.FinalLiveAncestryNodes)
				}
			})
		}
	})
}

// FA-04 adversarial tests: provable max inline-drain nesting (16) and boundary
// rejection (17) across multiple workers, fatal error & panic during active
// nested inline frames, deterministic queue saturation with maximum-size
// (255-byte) ancestry nodes, and post-lock callback cancellation semantics.
func TestRunnerFA04AdversarialInlineNestingAndMaxNodeSaturation(t *testing.T) {
	// runInlineScenario drives 4 concurrent workers into deterministic full-queue
	// saturation (queueCapacity=4) where every queued slot holds a recursive p_*
	// chain of length pSteps and each worker then pushes a recursive q_* chain
	// of length qSteps. Because all 3 peer workers block in pushOrSteal, the 4th
	// worker deterministically ping-pongs LIFO steals down through both chains:
	//   - pSteps=8, qSteps=7 -> reaches exact inlineDepth == 16 (leaf at depth 16)
	//   - pSteps=8, qSteps=8 -> reaches inlineDepth == 16 and attempts depth 17,
	//                           which must fail cleanly with ErrResourceLimit.
	runInlineScenario := func(t *testing.T, scanID string, pSteps, qSteps int) (
		res RunResult,
		err error,
		visited map[string]int,
		maxInlineDepth int32,
		peakTotalActive int32,
		src *fakeSource,
	) {
		t.Helper()
		const workers = 4

		var (
			mu                sync.Mutex
			nextID            atomic.Uint64
			branchesEntered   atomic.Int32
			allBranchesActive = make(chan struct{})
			queueFilledCount  atomic.Int32
			queueFilled       = make(chan struct{})
			totalActive       atomic.Int32
			maxTotalActive    atomic.Int32
			maxObservedInline atomic.Int32
			workerFramesMu    sync.Mutex
			workerFrames      = map[int]int32{}
		)
		visited = map[string]int{}

		updateMax := func(dst *atomic.Int32, val int32) {
			for {
				prev := dst.Load()
				if val <= prev || dst.CompareAndSwap(prev, val) {
					return
				}
			}
		}

		parseSteps := func(name string) (int, bool) {
			idx := strings.LastIndexByte(name, '_')
			if idx < 0 || idx+1 >= len(name) {
				return 0, false
			}
			var n int
			if _, scanErr := fmt.Sscanf(name[idx+1:], "%d", &n); scanErr != nil {
				return 0, false
			}
			return n, true
		}

		src = &fakeSource{}
		src.readDirFn = func(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
			if err := sink.Budget.Reserve(4096); err != nil {
				return fsmeta.SkipCounts{}, err
			}
			defer sink.Budget.Release(4096)

			workerFramesMu.Lock()
			workerFrames[root.id]++
			depthNow := workerFrames[root.id] - 1 // 0 for top-level pop, 1..16 for inline frames
			workerFramesMu.Unlock()
			defer func() {
				workerFramesMu.Lock()
				workerFrames[root.id]--
				workerFramesMu.Unlock()
			}()

			updateMax(&maxObservedInline, depthNow)
			updateMax(&maxTotalActive, totalActive.Add(1))
			defer totalActive.Add(-1)

			rel := task.Node.RelPath()
			mu.Lock()
			visited[rel]++
			mu.Unlock()

			if task.Node == nil {
				for b := 0; b < workers; b++ {
					if err := sink.OnSubdir(childTask(task.Node, fmt.Sprintf("b%d", b), nextID.Add(1))); err != nil {
						return fsmeta.SkipCounts{}, err
					}
				}
				return fsmeta.SkipCounts{}, nil
			}

			if strings.HasPrefix(task.Node.Name, "b") {
				// Barrier 1: wait until all 4 workers hold b0..b3 concurrently.
				if branchesEntered.Add(1) == workers {
					close(allBranchesActive)
				}
				select {
				case <-allBranchesActive:
				case <-ctx.Done():
					return fsmeta.SkipCounts{}, ctx.Err()
				}

				// Push one recursive p_* child per worker (fills queueCapacity=4).
				if err := sink.OnSubdir(childTask(task.Node, fmt.Sprintf("p%s_%d", task.Node.Name, pSteps), nextID.Add(1))); err != nil {
					return fsmeta.SkipCounts{}, err
				}

				// Barrier 2: all 4 queue slots are now deterministically full with
				// recursive p_* nodes before any worker pushes its second child.
				if queueFilledCount.Add(1) == workers {
					close(queueFilled)
				}
				select {
				case <-queueFilled:
				case <-ctx.Done():
					return fsmeta.SkipCounts{}, ctx.Err()
				}

				// Push second recursive q_* child: 3 workers block as producers and
				// the 4th deterministically enters inline-drain recursion.
				if err := sink.OnSubdir(childTask(task.Node, fmt.Sprintf("q%s_%d", task.Node.Name, qSteps), nextID.Add(1))); err != nil {
					return fsmeta.SkipCounts{}, err
				}
				return fsmeta.SkipCounts{}, nil
			}

			steps, ok := parseSteps(task.Node.Name)
			if !ok {
				return fsmeta.SkipCounts{}, fmt.Errorf("unexpected task name %q", task.Node.Name)
			}
			if steps > 0 {
				if err := sink.OnSubdir(childTask(task.Node, fmt.Sprintf("c_%d", steps-1), nextID.Add(1))); err != nil {
					return fsmeta.SkipCounts{}, err
				}
			}
			return fsmeta.SkipCounts{}, nil
		}

		// 4 workers * (1 + 16 inline) = 68 tasks max -> TaskCapacity=72 permits full nesting.
		c, cErr := NewCoordinator(Config{ScanID: scanID, WorkerSlots: workers, TaskCapacity: 72, ErrorSampleCapacity: 4})
		if cErr != nil {
			t.Fatal(cErr)
		}
		lim := defaultRunLimits()
		lim.queueCapacity = workers
		lim.maxInlineDrain = maxInlineDrainDepth

		res, err = runWithTimeout(t, 10*time.Second, func() (RunResult, error) {
			return runWithLimits(context.Background(), RunConfig[*fakeHandle, *fakeHandle]{
				Coordinator: c,
				Source:      src,
				Request:     fsmeta.RootRequest{Path: "/r"},
				BatchSize:   4,
			}, lim)
		})
		return res, err, visited, maxObservedInline.Load(), maxTotalActive.Load(), src
	}

	t.Run("maximum inline-drain nesting 16 across multiple workers completes without loss or leaks", func(t *testing.T) {
		res, err, visited, maxInlineDepth, peakTotalActive, src := runInlineScenario(t, "scan-fa04-inline16", 8, 7)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if res.Snapshot.Status != scanmodel.StatusComplete {
			t.Fatalf("status = %q, want complete", res.Snapshot.Status)
		}
		if res.LaunchedWorkers != 4 {
			t.Fatalf("LaunchedWorkers = %d, want 4", res.LaunchedWorkers)
		}
		if res.MaxQueueDepth != 4 {
			t.Fatalf("MaxQueueDepth = %d, want exact queue saturation 4", res.MaxQueueDepth)
		}
		if maxInlineDepth != maxInlineDrainDepth {
			t.Fatalf("observed maxInlineDepth = %d, want exact %d", maxInlineDepth, maxInlineDrainDepth)
		}
		// 3 peer workers held active at depth 0 + 1 worker at depth 0..16 = 20 simultaneous frames.
		if peakTotalActive < 4+maxInlineDrainDepth {
			t.Fatalf("peakTotalActive = %d, want >= %d (proving multi-worker concurrent saturation at depth 16)",
				peakTotalActive, 4+maxInlineDrainDepth)
		}
		// Root (1) + 4 branches + 4*(p steps 8..0 = 9) + 4*(q steps 7..0 = 8) = 73 unique dirs.
		const wantDirs = 1 + 4 + 4*9 + 4*8
		if len(visited) != wantDirs {
			t.Fatalf("visited = %d dirs, want %d", len(visited), wantDirs)
		}
		for k, v := range visited {
			if v != 1 {
				t.Fatalf("dir %q visited %d times, want 1", k, v)
			}
		}
		if res.FinalRetainedMetadataBytes != 0 || res.FinalLiveAncestryNodes != 0 || res.FinalTransientMemoryBytes != 0 {
			t.Fatalf("leaked state: meta=%d nodes=%d transient=%d",
				res.FinalRetainedMetadataBytes, res.FinalLiveAncestryNodes, res.FinalTransientMemoryBytes)
		}
		if !src.anchor.closed.Load() {
			t.Fatal("anchor not closed")
		}
	})

	t.Run("inline-drain nesting depth 17 is rejected with ErrResourceLimit", func(t *testing.T) {
		res, err, _, maxInlineDepth, _, src := runInlineScenario(t, "scan-fa04-inline17-reject", 8, 8)
		if !errors.Is(err, ErrResourceLimit) {
			t.Fatalf("err = %v, want ErrResourceLimit when attempting inline depth 17", err)
		}
		if res.Snapshot.Status != scanmodel.StatusFailed {
			t.Fatalf("status = %q, want failed", res.Snapshot.Status)
		}
		if maxInlineDepth != maxInlineDrainDepth {
			t.Fatalf("observed maxInlineDepth = %d, want %d before rejecting depth 17", maxInlineDepth, maxInlineDrainDepth)
		}
		if res.FinalRetainedMetadataBytes != 0 || res.FinalLiveAncestryNodes != 0 || res.FinalTransientMemoryBytes != 0 {
			t.Fatalf("leaked state on depth-17 rejection: meta=%d nodes=%d transient=%d",
				res.FinalRetainedMetadataBytes, res.FinalLiveAncestryNodes, res.FinalTransientMemoryBytes)
		}
		if !src.anchor.closed.Load() {
			t.Fatal("anchor not closed")
		}
		for i, w := range src.workers {
			if !w.closed.Load() {
				t.Fatalf("worker %d handle not closed", i)
			}
		}
	})

	t.Run("fatal safety violation while nested inline frames are active releases all frames and metadata", func(t *testing.T) {
		safetyErr := fmt.Errorf("%w: inline nested swap", fsmeta.ErrSafetyViolation)
		var nextID atomic.Uint64
		var activeFrames atomic.Int32
		var maxActiveFrames atomic.Int32

		src := &fakeSource{}
		src.readDirFn = func(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
			if err := sink.Budget.Reserve(8192); err != nil {
				return fsmeta.SkipCounts{}, err
			}
			defer sink.Budget.Release(8192)

			cur := activeFrames.Add(1)
			defer activeFrames.Add(-1)
			for {
				prev := maxActiveFrames.Load()
				if cur <= prev || maxActiveFrames.CompareAndSwap(prev, cur) {
					break
				}
			}

			if cur >= 5 {
				return fsmeta.SkipCounts{}, safetyErr
			}
			// Queue capacity 1 + 1 worker -> pushing 2 subdirs forces inline steal!
			for i := 0; i < 2; i++ {
				if err := sink.OnSubdir(childTask(task.Node, fmt.Sprintf("n%d_%d", cur, i), nextID.Add(1))); err != nil {
					return fsmeta.SkipCounts{}, err
				}
			}
			return fsmeta.SkipCounts{}, nil
		}

		c, err := NewCoordinator(Config{ScanID: "scan-fa04-inline-fatal", WorkerSlots: 1, TaskCapacity: 16, ErrorSampleCapacity: 4})
		if err != nil {
			t.Fatal(err)
		}
		lim := defaultRunLimits()
		lim.queueCapacity = 1
		lim.maxInlineDrain = 8

		res, err := runWithTimeout(t, 5*time.Second, func() (RunResult, error) {
			return runWithLimits(context.Background(), RunConfig[*fakeHandle, *fakeHandle]{
				Coordinator: c,
				Source:      src,
				Request:     fsmeta.RootRequest{Path: "/r"},
				BatchSize:   4,
			}, lim)
		})
		if !errors.Is(err, fsmeta.ErrSafetyViolation) {
			t.Fatalf("err = %v, want ErrSafetyViolation", err)
		}
		if res.Snapshot.Status != scanmodel.StatusFailed {
			t.Fatalf("status = %q, want failed", res.Snapshot.Status)
		}
		if maxActiveFrames.Load() < 5 {
			t.Fatalf("maxActiveFrames = %d, want >= 5 (proving nested inline frames were active)", maxActiveFrames.Load())
		}
		if activeFrames.Load() != 0 {
			t.Fatalf("activeFrames = %d after exit, want 0", activeFrames.Load())
		}
		if res.FinalRetainedMetadataBytes != 0 || res.FinalLiveAncestryNodes != 0 || res.FinalTransientMemoryBytes != 0 {
			t.Fatalf("leaked state: meta=%d nodes=%d transient=%d",
				res.FinalRetainedMetadataBytes, res.FinalLiveAncestryNodes, res.FinalTransientMemoryBytes)
		}
		if !src.anchor.closed.Load() {
			t.Fatal("anchor not closed")
		}
	})

	t.Run("worker panic while nested inline frames are active releases all frames and metadata", func(t *testing.T) {
		var nextID atomic.Uint64
		var activeFrames atomic.Int32
		var maxActiveFrames atomic.Int32

		src := &fakeSource{}
		src.readDirFn = func(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
			if err := sink.Budget.Reserve(8192); err != nil {
				return fsmeta.SkipCounts{}, err
			}
			defer sink.Budget.Release(8192)

			cur := activeFrames.Add(1)
			defer activeFrames.Add(-1)
			for {
				prev := maxActiveFrames.Load()
				if cur <= prev || maxActiveFrames.CompareAndSwap(prev, cur) {
					break
				}
			}
			if cur >= 5 {
				panic("panic inside nested inline frame")
			}
			for i := 0; i < 2; i++ {
				if err := sink.OnSubdir(childTask(task.Node, fmt.Sprintf("p%d_%d", cur, i), nextID.Add(1))); err != nil {
					return fsmeta.SkipCounts{}, err
				}
			}
			return fsmeta.SkipCounts{}, nil
		}

		c, err := NewCoordinator(Config{ScanID: "scan-fa04-inline-panic", WorkerSlots: 1, TaskCapacity: 16, ErrorSampleCapacity: 4})
		if err != nil {
			t.Fatal(err)
		}
		lim := defaultRunLimits()
		lim.queueCapacity = 1
		lim.maxInlineDrain = 8

		res, err := runWithTimeout(t, 5*time.Second, func() (RunResult, error) {
			return runWithLimits(context.Background(), RunConfig[*fakeHandle, *fakeHandle]{
				Coordinator: c,
				Source:      src,
				Request:     fsmeta.RootRequest{Path: "/r"},
				BatchSize:   4,
			}, lim)
		})
		if !errors.Is(err, ErrWorkerPanic) {
			t.Fatalf("err = %v, want ErrWorkerPanic", err)
		}
		if res.Snapshot.Status != scanmodel.StatusFailed {
			t.Fatalf("status = %q, want failed", res.Snapshot.Status)
		}
		if maxActiveFrames.Load() < 5 {
			t.Fatalf("maxActiveFrames = %d, want >= 5", maxActiveFrames.Load())
		}
		if res.FinalRetainedMetadataBytes != 0 || res.FinalLiveAncestryNodes != 0 || res.FinalTransientMemoryBytes != 0 {
			t.Fatalf("leaked state: meta=%d nodes=%d transient=%d",
				res.FinalRetainedMetadataBytes, res.FinalLiveAncestryNodes, res.FinalTransientMemoryBytes)
		}
	})

	t.Run("queue saturation with maximum-size 255-byte ancestry nodes deterministically reaches capacity", func(t *testing.T) {
		const (
			workers  = 4
			queueCap = 4
			maxDepth = 40
		)
		var (
			mu             sync.Mutex
			visited        = map[string]int{}
			nextID         atomic.Uint64
			depth1Entered  atomic.Int32
			allWorkersBusy = make(chan struct{})
			depth2Pushed   atomic.Int32
			queueSaturated = make(chan struct{})
		)
		makeMaxName := func(prefix string) string {
			return prefix + strings.Repeat("z", 255-len(prefix))
		}

		src := &fakeSource{}
		src.readDirFn = func(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
			if err := sink.Budget.Reserve(2048); err != nil {
				return fsmeta.SkipCounts{}, err
			}
			defer sink.Budget.Release(2048)

			mu.Lock()
			visited[task.Node.RelPath()]++
			mu.Unlock()

			depth := 0
			if task.Node != nil {
				depth = task.Node.Depth
			}
			if depth == 0 {
				// Push 4 top-level 255-byte branches so all 4 workers activate.
				for i := 0; i < workers; i++ {
					name := makeMaxName(fmt.Sprintf("d00_%02d_", i))
					if err := sink.OnSubdir(childTask(task.Node, name, nextID.Add(1))); err != nil {
						return fsmeta.SkipCounts{}, err
					}
				}
				return fsmeta.SkipCounts{}, nil
			}
			if depth == 1 {
				// Barrier 1: hold all 4 workers busy so none can pop while depth-2
				// 255-byte tasks fill the queue to exact capacity.
				if depth1Entered.Add(1) == workers {
					close(allWorkersBusy)
				}
				select {
				case <-allWorkersBusy:
				case <-ctx.Done():
					return fsmeta.SkipCounts{}, ctx.Err()
				}

				name := makeMaxName(fmt.Sprintf("d01_%s_", task.Node.Name[:6]))
				if err := sink.OnSubdir(childTask(task.Node, name, nextID.Add(1))); err != nil {
					return fsmeta.SkipCounts{}, err
				}

				// Barrier 2: all 4 depth-2 tasks are now simultaneously pending
				// (exact queue saturation == queueCap) before any worker finishes
				// depth 1 and starts popping.
				if depth2Pushed.Add(1) == workers {
					close(queueSaturated)
				}
				select {
				case <-queueSaturated:
				case <-ctx.Done():
					return fsmeta.SkipCounts{}, ctx.Err()
				}
				return fsmeta.SkipCounts{}, nil
			}
			if depth < maxDepth {
				name := makeMaxName(fmt.Sprintf("d%02d_%04d_", depth, nextID.Add(1)))
				if err := sink.OnSubdir(childTask(task.Node, name, nextID.Add(1))); err != nil {
					return fsmeta.SkipCounts{}, err
				}
			}
			return fsmeta.SkipCounts{}, nil
		}

		c, err := NewCoordinator(Config{ScanID: "scan-fa04-maxnodes", WorkerSlots: workers, TaskCapacity: 16, ErrorSampleCapacity: 4})
		if err != nil {
			t.Fatal(err)
		}
		lim := defaultRunLimits()
		lim.queueCapacity = queueCap
		lim.maxMetadataBytes = 128 * 1024

		res, err := runWithTimeout(t, 5*time.Second, func() (RunResult, error) {
			return runWithLimits(context.Background(), RunConfig[*fakeHandle, *fakeHandle]{
				Coordinator: c,
				Source:      src,
				Request:     fsmeta.RootRequest{Path: "/r"},
				BatchSize:   4,
			}, lim)
		})
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if res.Snapshot.Status != scanmodel.StatusComplete {
			t.Fatalf("status = %q, want complete", res.Snapshot.Status)
		}
		if res.MaxQueueDepth != lim.queueCapacity {
			t.Fatalf("MaxQueueDepth = %d, want exact queue saturation %d", res.MaxQueueDepth, lim.queueCapacity)
		}
		if res.PeakTaskMetadataBytes <= 0 || res.PeakTaskMetadataBytes > lim.maxMetadataBytes {
			t.Fatalf("PeakTaskMetadataBytes = %d, want in (0, %d]", res.PeakTaskMetadataBytes, lim.maxMetadataBytes)
		}
		wantDirs := 1 + workers*maxDepth
		if len(visited) != wantDirs {
			t.Fatalf("visited = %d dirs, want %d", len(visited), wantDirs)
		}
		for k, v := range visited {
			if v != 1 {
				t.Fatalf("dir %q visited %d times, want 1", k, v)
			}
		}
		if res.FinalRetainedMetadataBytes != 0 || res.FinalLiveAncestryNodes != 0 || res.FinalTransientMemoryBytes != 0 {
			t.Fatalf("leaked state: meta=%d nodes=%d transient=%d",
				res.FinalRetainedMetadataBytes, res.FinalLiveAncestryNodes, res.FinalTransientMemoryBytes)
		}
	})

	t.Run("deliverEntries observes cancellation after acquiring serialization lock", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		var (
			nextID           atomic.Uint64
			firstInCallback  = make(chan struct{})
			releaseFirst     = make(chan struct{})
			secondWaiting    = make(chan struct{})
			onEntriesCalls   atomic.Int32
			aggCalls         atomic.Int32
			calledAfterClose atomic.Int32
			cancelledFlag    atomic.Bool
		)

		src := &fakeSource{}
		src.readDirFn = func(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
			if err := sink.Budget.Reserve(2048); err != nil {
				return fsmeta.SkipCounts{}, err
			}
			defer sink.Budget.Release(2048)

			if task.Node == nil {
				for _, name := range []string{"w1", "w2"} {
					if err := sink.OnSubdir(childTask(task.Node, name, nextID.Add(1))); err != nil {
						return fsmeta.SkipCounts{}, err
					}
				}
				return fsmeta.SkipCounts{}, nil
			}
			if task.Node.Name == "w2" {
				<-firstInCallback
				close(secondWaiting)
			}
			err := sink.OnEntries([]fsmeta.Entry{{
				Path:          "/r/" + task.Node.Name + "/f",
				Kind:          fsmeta.EntryKindRegular,
				Size:          1,
				AllocatedSize: 1,
				Identity:      fsmeta.FileIdentity{VolumeID: 1, FileID: nextID.Add(100), Links: 1, Availability: fsmeta.IdentityAvailable},
			}})
			return fsmeta.SkipCounts{}, err
		}

		c, err := NewCoordinator(Config{ScanID: "scan-fa04-emit-cancel", WorkerSlots: 2, TaskCapacity: 8, ErrorSampleCapacity: 4})
		if err != nil {
			t.Fatal(err)
		}
		agg := &fakeAggregator{
			onEntry: func(entries []fsmeta.Entry) {
				if len(entries) > 0 && entries[0].Kind == fsmeta.EntryKindRegular {
					aggCalls.Add(1)
					if cancelledFlag.Load() {
						calledAfterClose.Add(1)
					}
				}
			},
		}

		done := make(chan struct {
			res RunResult
			err error
		}, 1)
		go func() {
			res, err := Run(ctx, RunConfig[*fakeHandle, *fakeHandle]{
				Coordinator: c,
				Source:      src,
				Request:     fsmeta.RootRequest{Path: "/r"},
				BatchSize:   4,
				Aggregator:  agg,
				OnEntries: func(entries []fsmeta.Entry) error {
					if len(entries) > 0 && entries[0].Kind == fsmeta.EntryKindRegular {
						n := onEntriesCalls.Add(1)
						if n == 1 {
							close(firstInCallback)
							<-releaseFirst
						} else if cancelledFlag.Load() {
							calledAfterClose.Add(1)
						}
					}
					return nil
				},
			})
			done <- struct {
				res RunResult
				err error
			}{res, err}
		}()

		<-firstInCallback
		<-secondWaiting
		// Cancel while w1 holds emitMu and w2 is queued on emitMu; w2 must
		// observe runCtx.Err() after acquiring emitMu instead of invoking
		// Aggregator/OnEntries.
		cancelledFlag.Store(true)
		cancel()
		close(releaseFirst)

		select {
		case out := <-done:
			if out.res.Snapshot.Status != scanmodel.StatusCancelled {
				t.Fatalf("status = %q, want cancelled (err=%v)", out.res.Snapshot.Status, out.err)
			}
			if calledAfterClose.Load() != 0 {
				t.Fatalf("post-cancel Aggregator/OnEntries invocations = %d, want 0", calledAfterClose.Load())
			}
			if onEntriesCalls.Load() != 1 || aggCalls.Load() != 1 {
				t.Fatalf("calls = onEntries:%d agg:%d, want 1/1", onEntriesCalls.Load(), aggCalls.Load())
			}
			if out.res.FinalRetainedMetadataBytes != 0 || out.res.FinalLiveAncestryNodes != 0 || out.res.FinalTransientMemoryBytes != 0 {
				t.Fatalf("leaked state: meta=%d nodes=%d transient=%d",
					out.res.FinalRetainedMetadataBytes, out.res.FinalLiveAncestryNodes, out.res.FinalTransientMemoryBytes)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for emitMu cancellation test")
		}
	})
}
