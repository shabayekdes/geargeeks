package app

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"sync"
	"testing"

	"github.com/shabayekdes/geargeeks/internal/contracts"
	"github.com/shabayekdes/geargeeks/internal/storage/analyzer"
	"github.com/shabayekdes/geargeeks/internal/storage/fsmeta"
	"github.com/shabayekdes/geargeeks/internal/storage/scan"
	"github.com/shabayekdes/geargeeks/internal/storage/scanmodel"
)

func TestDirectoryInsightsServiceExportsOnlyQueryDirectoryMethod(t *testing.T) {
	typ := reflect.TypeOf(&DirectoryInsightsService{})
	got := make([]string, 0, typ.NumMethod())
	for i := 0; i < typ.NumMethod(); i++ {
		got = append(got, typ.Method(i).Name)
	}
	sort.Strings(got)
	want := []string{"QueryDirectory"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("DirectoryInsightsService exported methods = %v, want %v", got, want)
	}
}

func directoryServiceForTest(t *testing.T, src *fakeSource) (*ScanService, *ScanLifecycle, *recordingEmitter, *LargestFilesService, *DirectoryInsightsService) {
	t.Helper()
	svc, lc := NewScanAppWithSource(src)
	emitter := newRecordingEmitter()
	lc.SetEventEmitter(emitter)
	return svc, lc, emitter, NewLargestFilesService(svc), NewDirectoryInsightsService(svc)
}

func TestDirectoryInsightsServiceWorkerCountInvarianceAcross1_4_16Workers(t *testing.T) {
	shared1 := fsmeta.FileIdentity{Availability: fsmeta.IdentityAvailable, VolumeID: 1, FileID: 7001, Links: 3}
	shared2 := fsmeta.FileIdentity{Availability: fsmeta.IdentityAvailable, VolumeID: 1, FileID: 7002, Links: 2}

	runWithWorkers := func(workers int) map[string]contracts.DirectoryResult {
		t.Helper()
		src := &fakeSource{
			readDirFn: func(_ context.Context, _ *fakeHandle, task fsmeta.DirTask, _ int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
				if task.Node == nil {
					for _, name := range []string{"dir-a", "dir-b", "dir-c", "locked"} {
						dirID := fsmeta.FileIdentity{Availability: fsmeta.IdentityAvailable, VolumeID: 1, FileID: uint64(len(name) * 100), Links: 2}
						if err := sink.OnEntries([]fsmeta.Entry{{
							Path:     "/inv/" + name,
							Kind:     fsmeta.EntryKindDirectory,
							Identity: dirID,
						}}); err != nil {
							return fsmeta.SkipCounts{}, err
						}
						if err := sink.OnSubdir(fsmeta.DirTask{
							Node:             fsmeta.NewChildNode(nil, name, dirID),
							ExpectedIdentity: dirID,
						}); err != nil {
							return fsmeta.SkipCounts{}, err
						}
					}
					return fsmeta.SkipCounts{}, nil
				}
				switch task.Node.Name {
				case "dir-a":
					return fsmeta.SkipCounts{}, sink.OnEntries([]fsmeta.Entry{
						{Path: "/inv/dir-a/link1.bin", Kind: fsmeta.EntryKindRegular, Size: 12_000, AllocatedSize: 16384, Identity: shared1},
						{Path: "/inv/dir-a/unavail.bin", Kind: fsmeta.EntryKindRegular, Size: 3_000, AllocatedSize: 0, AllocatedSizeUnavailable: true, Identity: fsmeta.FileIdentity{Availability: fsmeta.IdentityAvailable, VolumeID: 1, FileID: 11, Links: 1}},
					})
				case "dir-b":
					if err := sink.OnIssue(fsmeta.DirIssue{Kind: fsmeta.IssueIO, Op: fsmeta.IssueOpStatEntry, Path: "/inv/dir-b/bad.bin"}); err != nil {
						return fsmeta.SkipCounts{}, err
					}
					return fsmeta.SkipCounts{}, sink.OnEntries([]fsmeta.Entry{
						{Path: "/inv/dir-b/link1.bin", Kind: fsmeta.EntryKindRegular, Size: 12_000, AllocatedSize: 16384, Identity: shared1},
						{Path: "/inv/dir-b/link2.bin", Kind: fsmeta.EntryKindRegular, Size: 7_000, AllocatedSize: 8192, Identity: shared2},
					})
				case "dir-c":
					return fsmeta.SkipCounts{}, sink.OnEntries([]fsmeta.Entry{
						{Path: "/inv/dir-c/link1.bin", Kind: fsmeta.EntryKindRegular, Size: 12_000, AllocatedSize: 16384, Identity: shared1},
						{Path: "/inv/dir-c/link2.bin", Kind: fsmeta.EntryKindRegular, Size: 7_000, AllocatedSize: 8192, Identity: shared2},
						entryWithAllocation("/inv/dir-c/plain.bin", 22, 500, 4096, false),
					})
				case "locked":
					return fsmeta.SkipCounts{}, sink.OnIssue(fsmeta.DirIssue{
						Kind: fsmeta.IssuePermissionDenied,
						Op:   fsmeta.IssueOpOpenDir,
						Path: "/inv/locked",
					})
				}
				return fsmeta.SkipCounts{}, nil
			},
		}

		agg, err := analyzer.New(analyzer.Config{
			RootPath:                      "/inv",
			HardlinkCapacity:              defaultHardlinkCapacity,
			TopFileCapacity:               defaultTopFileCapacity,
			MaxIndexedDirectories:         defaultMaxIndexedDirectories,
			MaxDirectChildrenPerDir:       defaultMaxDirectChildrenPerDir,
			MaxTotalRetainedDirectEntries: defaultMaxTotalRetainedDirectEntries,
		})
		if err != nil {
			t.Fatal(err)
		}
		coord, err := scan.NewCoordinator(scan.Config{
			ScanID:              fmt.Sprintf("scan-w%d", workers),
			TaskCapacity:        defaultTaskCapacity,
			WorkerSlots:         workers,
			ErrorSampleCapacity: defaultErrorSampleCapacity,
		})
		if err != nil {
			t.Fatal(err)
		}
		res, err := scan.Run(context.Background(), scan.RunConfig[*fakeHandle, *fakeHandle]{
			Coordinator: coord,
			Source:      src,
			Request:     fsmeta.RootRequest{Path: "/inv"},
			BatchSize:   16,
			Aggregator:  agg,
		})
		if err != nil {
			t.Fatalf("scan.Run(workers=%d): %v", workers, err)
		}
		agg.Seal()

		out := make(map[string]contracts.DirectoryResult)
		for _, p := range []string{"", "/inv/dir-a", "/inv/dir-b", "/inv/dir-c", "/inv/locked"} {
			for _, m := range []analyzer.Metric{analyzer.MetricLogical, analyzer.MetricAllocated} {
				raw, err := agg.QueryDirectory(analyzer.DirectoryQuery{Path: p, Metric: m, Limit: 50}, res.Snapshot.Status)
				if err != nil {
					t.Fatalf("workers=%d query(%q,%s): %v", workers, p, m, err)
				}
				dto, err := MapDirectoryResult(raw)
				if err != nil {
					t.Fatal(err)
				}
				out[p+"|"+string(m)] = dto
			}
		}
		return out
	}

	baseline := runWithWorkers(1)
	for _, w := range []int{4, 16} {
		got := runWithWorkers(w)
		if !reflect.DeepEqual(got, baseline) {
			t.Fatalf("results for %d workers diverged from 1 worker", w)
		}
	}
}

func TestDirectoryInsightsServiceRetentionEvictionShutdownAndLifecycle(t *testing.T) {
	src := &fakeSource{
		readDirFn: func(_ context.Context, _ *fakeHandle, task fsmeta.DirTask, _ int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
			if task.Node != nil {
				return fsmeta.SkipCounts{}, nil
			}
			return fsmeta.SkipCounts{}, sink.OnEntries([]fsmeta.Entry{
				entryWithAllocation("/ret/a.bin", 1, 1024, 4096, false),
			})
		},
	}
	svc, lc, emitter, lfSvc, dirSvc := directoryServiceForTest(t, src)

	// Unknown / empty scanID returns ErrScanNotFound.
	if _, err := dirSvc.QueryDirectory("", contracts.DirectoryQuery{Limit: 10}); !errors.Is(err, scan.ErrScanNotFound) {
		t.Fatalf("empty scanID err = %v, want ErrScanNotFound", err)
	}
	if _, err := dirSvc.QueryDirectory("scan-missing", contracts.DirectoryQuery{Limit: 10}); !errors.Is(err, scan.ErrScanNotFound) {
		t.Fatalf("unknown scanID err = %v, want ErrScanNotFound", err)
	}

	// Run scan 1 -> directory index available.
	term1 := runCompletedScan(t, svc, emitter, "/ret")
	res1, err := dirSvc.QueryDirectory(term1.Snapshot.ScanID, contracts.DirectoryQuery{Limit: 10})
	if err != nil || res1.Status != "complete" || res1.Partial || len(res1.Children) != 1 {
		t.Fatalf("scan 1 dir query = (%+v, %v)", res1, err)
	}

	// Run scan 2 -> OD-4B-3 retains ONLY latest 1 completed directory index.
	// Scan 1 directory index is released (ErrDirectoryIndexUnavailable), while
	// scan 1 GetScanStatus and QueryLargestFiles remain available!
	term2 := runCompletedScan(t, svc, emitter, "/ret")
	if _, err := dirSvc.QueryDirectory(term1.Snapshot.ScanID, contracts.DirectoryQuery{Limit: 10}); !errors.Is(err, analyzer.ErrDirectoryIndexUnavailable) {
		t.Fatalf("evicted scan 1 dir query err = %v, want ErrDirectoryIndexUnavailable", err)
	}
	if snap1, err := svc.GetScanStatus(term1.Snapshot.ScanID); err != nil || snap1.ScanID != term1.Snapshot.ScanID {
		t.Fatalf("scan 1 GetScanStatus after dir-index eviction = (%+v, %v)", snap1, err)
	}
	if lf1, err := lfSvc.QueryLargestFiles(term1.Snapshot.ScanID, contracts.LargestFilesQuery{Limit: 10}); err != nil || len(lf1.Files) != 1 {
		t.Fatalf("scan 1 LargestFiles after dir-index eviction = (%+v, %v)", lf1, err)
	}
	if res2, err := dirSvc.QueryDirectory(term2.Snapshot.ScanID, contracts.DirectoryQuery{Limit: 10}); err != nil || len(res2.Children) != 1 {
		t.Fatalf("scan 2 dir query = (%+v, %v)", res2, err)
	}

	// Application Shutdown releases all retained directory indexes (OD-4B-3).
	if err := lc.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if _, err := dirSvc.QueryDirectory(term2.Snapshot.ScanID, contracts.DirectoryQuery{Limit: 10}); !errors.Is(err, analyzer.ErrDirectoryIndexUnavailable) {
		t.Fatalf("post-Shutdown dir query err = %v, want ErrDirectoryIndexUnavailable", err)
	}
}

type failingOpenRootSource struct {
	failOpen bool
	inner    *fakeSource
}

func (s *failingOpenRootSource) OpenRoot(ctx context.Context, req fsmeta.RootRequest) (*fakeHandle, error) {
	if s.failOpen {
		return nil, fsmeta.ErrSafetyViolation
	}
	return s.inner.OpenRoot(ctx, req)
}

func (s *failingOpenRootSource) OpenWorkerRoot(ctx context.Context, anchor *fakeHandle) (*fakeHandle, error) {
	return s.inner.OpenWorkerRoot(ctx, anchor)
}

func (s *failingOpenRootSource) ReadDir(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
	return s.inner.ReadDir(ctx, root, task, batchSize, sink)
}

func TestDirectoryInsightsServiceFailedOpenRootDoesNotFabricateZeroRootOrEvictPriorIndex(t *testing.T) {
	src := &failingOpenRootSource{
		inner: &fakeSource{
			readDirFn: func(_ context.Context, _ *fakeHandle, task fsmeta.DirTask, _ int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
				if task.Node != nil {
					return fsmeta.SkipCounts{}, nil
				}
				return fsmeta.SkipCounts{}, sink.OnEntries([]fsmeta.Entry{
					entryWithAllocation("/valid/a.bin", 1, 2048, 4096, false),
				})
			},
		},
	}
	svc, lc := NewScanAppWithSource(src)
	emitter := newRecordingEmitter()
	lc.SetEventEmitter(emitter)
	dirSvc := NewDirectoryInsightsService(svc)

	term1 := runCompletedScan(t, svc, emitter, "/valid")
	if _, err := dirSvc.QueryDirectory(term1.Snapshot.ScanID, contracts.DirectoryQuery{Limit: 10}); err != nil {
		t.Fatalf("scan 1 query: %v", err)
	}

	// Scan 2 fails during OpenRoot before any directory is opened or indexed.
	src.failOpen = true
	term2 := runCompletedScan(t, svc, emitter, "/unopened")
	if term2.Snapshot.Status != string(scanmodel.StatusFailed) {
		t.Fatalf("scan 2 status = %q, want failed", term2.Snapshot.Status)
	}
	// Scan 2 must NOT fabricate an accessible 0 B root.
	if _, err := dirSvc.QueryDirectory(term2.Snapshot.ScanID, contracts.DirectoryQuery{Limit: 10}); !errors.Is(err, analyzer.ErrDirectoryIndexUnavailable) {
		t.Fatalf("failed OpenRoot scan 2 query err = %v, want ErrDirectoryIndexUnavailable", err)
	}
	// Scan 1's valid directory index must NOT have been evicted by failed OpenRoot scan 2.
	res1, err := dirSvc.QueryDirectory(term1.Snapshot.ScanID, contracts.DirectoryQuery{Limit: 10})
	if err != nil || len(res1.Children) != 1 || res1.Children[0].Path != "/valid/a.bin" {
		t.Fatalf("scan 1 directory index after failed OpenRoot scan 2 = (%+v, %v)", res1, err)
	}
}

func TestDirectoryInsightsServiceActiveConcurrentCancelAndPanicCleanup(t *testing.T) {
	t.Run("concurrent queries during active scan and cancellation stay race-free", func(t *testing.T) {
		entered := make(chan struct{})
		var once sync.Once
		src := &fakeSource{
			readDirFn: func(ctx context.Context, _ *fakeHandle, task fsmeta.DirTask, _ int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
				if task.Node != nil {
					return fsmeta.SkipCounts{}, nil
				}
				if err := sink.OnEntries([]fsmeta.Entry{
					entryWithAllocation("/live/file.bin", 1, 2048, 4096, false),
				}); err != nil {
					return fsmeta.SkipCounts{}, err
				}
				once.Do(func() { close(entered) })
				<-ctx.Done()
				return fsmeta.SkipCounts{}, ctx.Err()
			},
		}
		svc, _, emitter, _, dirSvc := directoryServiceForTest(t, src)
		started, err := svc.StartScan("/live")
		if err != nil {
			t.Fatal(err)
		}
		<-entered

		var wg sync.WaitGroup
		errCh := make(chan error, 16)
		for i := 0; i < 6; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for j := 0; j < 30; j++ {
					res, err := dirSvc.QueryDirectory(started.ScanID, contracts.DirectoryQuery{Limit: 10})
					if err != nil {
						errCh <- err
						return
					}
					if !res.Partial {
						errCh <- fmt.Errorf("active/cancelled query must report Partial=true: %+v", res)
						return
					}
				}
			}()
		}

		if _, err := svc.CancelScan(started.ScanID); err != nil {
			t.Fatalf("CancelScan: %v", err)
		}
		term := emitter.waitTerminal(t)
		waitActiveDone(t, svc)
		wg.Wait()
		close(errCh)
		for err := range errCh {
			t.Fatalf("concurrent dir query: %v", err)
		}
		if term.Snapshot.Status != string(scanmodel.StatusCancelled) {
			t.Fatalf("terminal status = %q, want cancelled", term.Snapshot.Status)
		}
		final, err := dirSvc.QueryDirectory(started.ScanID, contracts.DirectoryQuery{Limit: 10})
		if err != nil || final.Status != "cancelled" || !final.Partial || final.Directory.Completeness != string(analyzer.CompletenessLowerBound) {
			t.Fatalf("final cancelled dir query = (%+v, %v)", final, err)
		}
	})

	t.Run("worker panic terminates as failed safely without leaking index", func(t *testing.T) {
		src := &fakeSource{
			readDirFn: func(_ context.Context, _ *fakeHandle, task fsmeta.DirTask, _ int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
				if task.Node != nil {
					return fsmeta.SkipCounts{}, nil
				}
				_ = sink.OnEntries([]fsmeta.Entry{entryWithAllocation("/panic/a.bin", 1, 512, 4096, false)})
				panic("injected worker panic")
			},
		}
		svc, lc, emitter, _, dirSvc := directoryServiceForTest(t, src)
		term := runCompletedScan(t, svc, emitter, "/panic")
		if term.Snapshot.Status != string(scanmodel.StatusFailed) {
			t.Fatalf("panic terminal status = %q, want failed", term.Snapshot.Status)
		}
		res, err := dirSvc.QueryDirectory(term.Snapshot.ScanID, contracts.DirectoryQuery{Limit: 10})
		if err != nil || res.Status != "failed" || !res.Partial || res.Directory.Completeness != string(analyzer.CompletenessLowerBound) {
			t.Fatalf("failed dir query = (%+v, %v)", res, err)
		}
		if err := lc.Shutdown(context.Background()); err != nil {
			t.Fatal(err)
		}
		if _, err := dirSvc.QueryDirectory(term.Snapshot.ScanID, contracts.DirectoryQuery{Limit: 10}); !errors.Is(err, analyzer.ErrDirectoryIndexUnavailable) {
			t.Fatalf("post-shutdown panic scan err = %v, want ErrDirectoryIndexUnavailable", err)
		}
	})
}

func TestMapDirectoryResultEnforcesMaxSafeIntegerAndNonNilSlices(t *testing.T) {
	empty, err := MapDirectoryResult(analyzer.DirectoryResult{})
	if err != nil {
		t.Fatal(err)
	}
	if empty.Ancestors == nil || empty.Children == nil {
		t.Fatal("empty Ancestors/Children slices must be non-nil")
	}

	unsafe := contracts.MaxSafeInteger + 1
	if _, err := MapDirectoryResult(analyzer.DirectoryResult{
		Directory: analyzer.DirectorySummary{
			Sizes: scanmodel.SizeMeasures{LogicalBytes: unsafe},
		},
	}); !errors.Is(err, ErrUnsafeInteger) {
		t.Fatalf("unsafe directory size err = %v, want ErrUnsafeInteger", err)
	}
	if _, err := MapDirectoryResult(analyzer.DirectoryResult{
		Children: []analyzer.DirectoryChildItem{{
			Sizes: scanmodel.SizeMeasures{AllocatedBytes: unsafe},
		}},
	}); !errors.Is(err, ErrUnsafeInteger) {
		t.Fatalf("unsafe child size err = %v, want ErrUnsafeInteger", err)
	}
}
