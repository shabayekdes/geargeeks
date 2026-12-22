package app

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/shabayekdes/geargeeks/internal/contracts"
	"github.com/shabayekdes/geargeeks/internal/storage/analyzer"
	"github.com/shabayekdes/geargeeks/internal/storage/fsmeta"
	"github.com/shabayekdes/geargeeks/internal/storage/scan"
	"github.com/shabayekdes/geargeeks/internal/storage/scanmodel"
)

func TestLargestFilesServiceExportsOnlyQueryRPCMethod(t *testing.T) {
	typ := reflect.TypeOf(&LargestFilesService{})
	got := make([]string, 0, typ.NumMethod())
	for i := 0; i < typ.NumMethod(); i++ {
		got = append(got, typ.Method(i).Name)
	}
	sort.Strings(got)
	want := []string{"QueryLargestFiles"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("LargestFilesService exported methods = %v, want %v", got, want)
	}
}

func queryServiceForTest(t *testing.T, src *fakeSource) (*ScanService, *recordingEmitter, *LargestFilesService) {
	t.Helper()
	svc, lc := NewScanAppWithSource(src)
	emitter := newRecordingEmitter()
	lc.SetEventEmitter(emitter)
	return svc, emitter, NewLargestFilesService(svc)
}

func runCompletedScan(t *testing.T, svc *ScanService, emitter *recordingEmitter, root string) contracts.ScanTerminalEvent {
	t.Helper()
	started, err := svc.StartScan(root)
	if err != nil {
		t.Fatalf("StartScan(%q): %v", root, err)
	}
	term := emitter.waitTerminal(t)
	waitActiveDone(t, svc)
	if term.Snapshot.ScanID != started.ScanID {
		t.Fatalf("terminal ScanID = %q, want %q", term.Snapshot.ScanID, started.ScanID)
	}
	return term
}

func entryWithAllocation(path string, fileID uint64, logical, allocated int64, unavailable bool) fsmeta.Entry {
	e := makeRegularEntry(path, fileID, logical, allocated)
	e.AllocatedSizeUnavailable = unavailable
	return e
}

func TestLargestFilesServiceCompletedScanQuerySortingThresholdAndPaging(t *testing.T) {
	src := &fakeSource{
		readDirFn: func(_ context.Context, _ *fakeHandle, task fsmeta.DirTask, _ int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
			if task.Node != nil {
				return fsmeta.SkipCounts{}, nil
			}
			if err := sink.OnEntries([]fsmeta.Entry{
				entryWithAllocation("/root/small", 11, 1000, 0, false),
				entryWithAllocation("/root/big", 12, 5000, 4096, false),
				entryWithAllocation("/root/mid", 13, 2000, 8192, false),
			}); err != nil {
				return fsmeta.SkipCounts{}, err
			}
			return fsmeta.SkipCounts{}, nil
		},
	}
	svc, emitter, querySvc := queryServiceForTest(t, src)
	term := runCompletedScan(t, svc, emitter, "/root")
	if term.Snapshot.Status != string(scanmodel.StatusComplete) {
		t.Fatalf("terminal status = %q, want complete", term.Snapshot.Status)
	}

	logical, err := querySvc.QueryLargestFiles(term.Snapshot.ScanID, contracts.LargestFilesQuery{Limit: 10})
	if err != nil {
		t.Fatalf("query logical: %v", err)
	}
	if logical.ScanID != term.Snapshot.ScanID || logical.Status != "complete" || logical.Partial ||
		logical.Metric != "logical" || logical.CandidateCapacity != defaultTopFileCapacity ||
		logical.AllocatedSizeUnavailableFiles != 0 {
		t.Fatalf("logical result envelope = %+v", logical)
	}
	if got := []string{logical.Files[0].Path, logical.Files[1].Path, logical.Files[2].Path}; !reflect.DeepEqual(got, []string{"/root/big", "/root/mid", "/root/small"}) {
		t.Fatalf("logical order = %v", got)
	}
	if !logical.Files[0].AllocatedSizeAvailable || !logical.Files[0].CountedInTotals || logical.Files[0].AllocatedSizeBytes != 4096 {
		t.Fatalf("logical item mapping = %+v", logical.Files[0])
	}

	page1, err := querySvc.QueryLargestFiles(term.Snapshot.ScanID, contracts.LargestFilesQuery{Metric: "logical", Limit: 1})
	if err != nil {
		t.Fatalf("logical page 1: %v", err)
	}
	if got := len(page1.Files); got != 1 || page1.Files[0].Path != "/root/big" ||
		!page1.MoreAvailable || page1.NextCursor != "v1:1" || page1.Truncated {
		t.Fatalf("logical page 1 = %+v", page1)
	}
	page2, err := querySvc.QueryLargestFiles(term.Snapshot.ScanID, contracts.LargestFilesQuery{
		Metric:       "logical",
		MinSizeBytes: 1000,
		Cursor:       page1.NextCursor,
		Limit:        2,
	})
	if err != nil {
		t.Fatalf("logical page 2: %v", err)
	}
	if got := []string{page2.Files[0].Path, page2.Files[1].Path}; !reflect.DeepEqual(got, []string{"/root/mid", "/root/small"}) ||
		page2.MoreAvailable || page2.NextCursor != "" || page2.Truncated {
		t.Fatalf("logical page 2 = %+v", page2)
	}

	threshold, err := querySvc.QueryLargestFiles(term.Snapshot.ScanID, contracts.LargestFilesQuery{MinSizeBytes: 2000, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if got := []string{threshold.Files[0].Path, threshold.Files[1].Path}; !reflect.DeepEqual(got, []string{"/root/big", "/root/mid"}) {
		t.Fatalf("threshold paths = %v", got)
	}
	below, err := querySvc.QueryLargestFiles(term.Snapshot.ScanID, contracts.LargestFilesQuery{MinSizeBytes: 2001, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(below.Files) != 1 || below.Files[0].Path != "/root/big" {
		t.Fatalf("threshold 2001 = %+v", below)
	}

	allocated, err := querySvc.QueryLargestFiles(term.Snapshot.ScanID, contracts.LargestFilesQuery{Metric: "allocated", MinSizeBytes: 0, Limit: 10})
	if err != nil {
		t.Fatalf("query allocated: %v", err)
	}
	if allocated.Metric != "allocated" {
		t.Fatalf("allocated metric = %q", allocated.Metric)
	}
	if got := []string{allocated.Files[0].Path, allocated.Files[1].Path, allocated.Files[2].Path}; !reflect.DeepEqual(got, []string{"/root/mid", "/root/big", "/root/small"}) {
		t.Fatalf("allocated order = %v, want mid/big/small (known zero retained)", got)
	}

	for _, tc := range []struct {
		name  string
		query contracts.LargestFilesQuery
		want  error
	}{
		{"zero limit", contracts.LargestFilesQuery{Limit: 0}, analyzer.ErrInvalidLimit},
		{"negative limit", contracts.LargestFilesQuery{Limit: -1}, analyzer.ErrInvalidLimit},
		{"over max limit", contracts.LargestFilesQuery{Limit: analyzer.MaxQueryLimit + 1}, analyzer.ErrInvalidLimit},
		{"invalid metric", contracts.LargestFilesQuery{Metric: "median", Limit: 10}, analyzer.ErrInvalidMetric},
		{"invalid cursor", contracts.LargestFilesQuery{Cursor: "bad", Limit: 10}, analyzer.ErrInvalidCursor},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := querySvc.QueryLargestFiles(term.Snapshot.ScanID, tc.query); !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestLargestFilesServiceCapTruncationAndUnavailableAllocation(t *testing.T) {
	entries := make([]fsmeta.Entry, 0, 106)
	for i := 0; i < 105; i++ {
		entries = append(entries, entryWithAllocation(
			fmt.Sprintf("/cap/%03d", i), uint64(1000+i), int64((i+1)*100), int64((i+1)*4096), false,
		))
	}
	entries = append(entries, entryWithAllocation("/cap/unavailable", 9999, 1_000_000, 0, true))
	src := &fakeSource{
		readDirFn: func(_ context.Context, _ *fakeHandle, task fsmeta.DirTask, _ int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
			if task.Node != nil {
				return fsmeta.SkipCounts{}, nil
			}
			if err := sink.OnEntries(entries); err != nil {
				return fsmeta.SkipCounts{}, err
			}
			return fsmeta.SkipCounts{}, nil
		},
	}
	svc, emitter, querySvc := queryServiceForTest(t, src)
	term := runCompletedScan(t, svc, emitter, "/cap")
	if term.Snapshot.Files != 106 {
		t.Fatalf("scanned files = %d, want 106", term.Snapshot.Files)
	}

	logical, err := querySvc.QueryLargestFiles(term.Snapshot.ScanID, contracts.LargestFilesQuery{Limit: 5, MinSizeBytes: 0})
	if err != nil {
		t.Fatal(err)
	}
	if logical.CandidateCapacity != defaultTopFileCapacity || !logical.Truncated || !logical.MoreAvailable {
		t.Fatalf("logical cap flags = %+v", logical)
	}
	if len(logical.Files) != 5 || logical.Files[0].Path != "/cap/unavailable" || logical.Files[0].AllocatedSizeAvailable {
		t.Fatalf("logical capped top = %+v", logical.Files)
	}
	if logical.AllocatedSizeUnavailableFiles != 1 {
		t.Fatalf("unavailable count = %d, want 1", logical.AllocatedSizeUnavailableFiles)
	}
	// The 600-byte logical candidate is the maximum candidate excluded by the
	// 100-candidate retention cap (the 100 retained are 700..10500 plus the
	// 1,000,000-byte unavailable entry).
	logicalAtExcluded, err := querySvc.QueryLargestFiles(term.Snapshot.ScanID, contracts.LargestFilesQuery{Limit: 5, MinSizeBytes: 600})
	if err != nil {
		t.Fatal(err)
	}
	if !logicalAtExcluded.Truncated {
		t.Fatal("logical threshold at max excluded candidate must report Truncated")
	}
	logicalAboveExcluded, err := querySvc.QueryLargestFiles(term.Snapshot.ScanID, contracts.LargestFilesQuery{Limit: 5, MinSizeBytes: 601})
	if err != nil {
		t.Fatal(err)
	}
	if logicalAboveExcluded.Truncated {
		t.Fatal("logical threshold above max excluded candidate must not report Truncated")
	}

	// Allocated metric excludes the unavailable-allocation entry and retains the
	// top 100 by allocated size; 20480 allocated (index 4) is the max excluded
	// eligible candidate.
	allocated, err := querySvc.QueryLargestFiles(term.Snapshot.ScanID, contracts.LargestFilesQuery{
		Metric: "allocated", MinSizeBytes: 0, Limit: 5,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !allocated.Truncated || allocated.AllocatedSizeUnavailableFiles != 1 {
		t.Fatalf("allocated cap flags = %+v", allocated)
	}
	for _, f := range allocated.Files {
		if f.Path == "/cap/unavailable" {
			t.Fatal("unavailable allocation entry must be excluded from allocated ranking")
		}
	}
	if allocated.Files[0].Path != "/cap/104" || allocated.Files[0].AllocatedSizeBytes != 105*4096 {
		t.Fatalf("allocated capped top = %+v", allocated.Files[0])
	}
	allocatedThreshold, err := querySvc.QueryLargestFiles(term.Snapshot.ScanID, contracts.LargestFilesQuery{
		Metric: "allocated", MinSizeBytes: 20480, Limit: 5,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !allocatedThreshold.Truncated {
		t.Fatal("allocated threshold at max excluded eligible candidate must report Truncated")
	}
	allocatedAbove, err := querySvc.QueryLargestFiles(term.Snapshot.ScanID, contracts.LargestFilesQuery{
		Metric: "allocated", MinSizeBytes: 20481, Limit: 5,
	})
	if err != nil {
		t.Fatal(err)
	}
	if allocatedAbove.Truncated {
		t.Fatal("allocated threshold above max excluded eligible candidate must not report Truncated")
	}
}

func TestLargestFilesServiceHardlinkDuplicatePathsRemainVisible(t *testing.T) {
	sharedIdentity := fsmeta.FileIdentity{
		Availability: fsmeta.IdentityAvailable,
		VolumeID:     1,
		FileID:       777,
		Links:        2,
	}
	makeLinked := func(path string) fsmeta.Entry {
		return fsmeta.Entry{
			Path:          path,
			Kind:          fsmeta.EntryKindRegular,
			Size:          2000,
			AllocatedSize: 8192,
			Identity:      sharedIdentity,
		}
	}
	src := &fakeSource{
		readDirFn: func(_ context.Context, _ *fakeHandle, task fsmeta.DirTask, _ int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
			if task.Node != nil {
				return fsmeta.SkipCounts{}, nil
			}
			if err := sink.OnEntries([]fsmeta.Entry{
				makeLinked("/links/origin"),
				makeLinked("/links/duplicate"),
			}); err != nil {
				return fsmeta.SkipCounts{}, err
			}
			return fsmeta.SkipCounts{}, nil
		},
	}
	svc, emitter, querySvc := queryServiceForTest(t, src)
	term := runCompletedScan(t, svc, emitter, "/links")
	res, err := querySvc.QueryLargestFiles(term.Snapshot.ScanID, contracts.LargestFilesQuery{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 2 {
		t.Fatalf("files = %+v, want both hard-link paths", res.Files)
	}
	counted := 0
	for _, f := range res.Files {
		if !f.Linked || f.LinkCount != 2 {
			t.Fatalf("linked metadata = %+v", f)
		}
		if f.CountedInTotals {
			counted++
		}
	}
	if counted != 1 {
		t.Fatalf("counted-in-totals paths = %d, want exactly 1", counted)
	}
}

func TestLargestFilesServiceSessionLookupAndEviction(t *testing.T) {
	src := &fakeSource{
		readDirFn: func(_ context.Context, _ *fakeHandle, task fsmeta.DirTask, _ int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
			if task.Node != nil {
				return fsmeta.SkipCounts{}, nil
			}
			if err := sink.OnEntries([]fsmeta.Entry{
				entryWithAllocation("/session/file", 1, 100, 4096, false),
			}); err != nil {
				return fsmeta.SkipCounts{}, err
			}
			return fsmeta.SkipCounts{}, nil
		},
	}
	svc, emitter, querySvc := queryServiceForTest(t, src)
	svc.rt.retainedLimit = 2

	if _, err := querySvc.QueryLargestFiles("", contracts.LargestFilesQuery{Limit: 10}); !errors.Is(err, scan.ErrScanNotFound) {
		t.Fatalf("empty scanID error = %v, want ErrScanNotFound", err)
	}
	if _, err := querySvc.QueryLargestFiles("scan-unknown", contracts.LargestFilesQuery{Limit: 10}); !errors.Is(err, scan.ErrScanNotFound) {
		t.Fatalf("unknown scanID error = %v, want ErrScanNotFound", err)
	}

	ids := make([]string, 0, 3)
	for i := 0; i < 3; i++ {
		started, err := svc.StartScan(fmt.Sprintf("/session-%d", i))
		if err != nil {
			t.Fatalf("StartScan #%d: %v", i, err)
		}
		emitter.waitTerminal(t)
		waitActiveDone(t, svc)
		ids = append(ids, started.ScanID)
	}

	if _, err := querySvc.QueryLargestFiles(ids[0], contracts.LargestFilesQuery{Limit: 10}); !errors.Is(err, scan.ErrScanNotFound) {
		t.Fatalf("evicted scanID error = %v, want ErrScanNotFound", err)
	}
	for _, id := range ids[1:] {
		res, err := querySvc.QueryLargestFiles(id, contracts.LargestFilesQuery{Limit: 10})
		if err != nil {
			t.Fatalf("retained %s query: %v", id, err)
		}
		if res.ScanID != id || res.Status != "complete" || res.Partial || len(res.Files) != 1 {
			t.Fatalf("retained %s result = %+v", id, res)
		}
	}
	svc.rt.mu.Lock()
	analyzerCount := len(svc.rt.analyzers)
	outcomeCount := len(svc.rt.outcomes)
	completedCount := len(svc.rt.completed)
	svc.rt.mu.Unlock()
	if analyzerCount != 2 || outcomeCount != 2 || completedCount != 2 {
		t.Fatalf("retained maps = analyzers:%d outcomes:%d completed:%d, want 2/2/2", analyzerCount, outcomeCount, completedCount)
	}
}

func TestLargestFilesServiceActivePartialCancelledFailedStatuses(t *testing.T) {
	t.Run("active scan query is Partial and queries do not re-walk filesystem", func(t *testing.T) {
		entered := make(chan struct{})
		release := make(chan struct{})
		var enteredOnce sync.Once
		src := &fakeSource{
			readDirFn: func(ctx context.Context, _ *fakeHandle, task fsmeta.DirTask, _ int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
				if task.Node != nil {
					return fsmeta.SkipCounts{}, nil
				}
				if err := sink.OnEntries([]fsmeta.Entry{
					entryWithAllocation("/active/a", 1, 500, 4096, false),
				}); err != nil {
					return fsmeta.SkipCounts{}, err
				}
				enteredOnce.Do(func() { close(entered) })
				select {
				case <-release:
					return fsmeta.SkipCounts{}, nil
				case <-ctx.Done():
					return fsmeta.SkipCounts{}, ctx.Err()
				}
			},
		}
		svc, emitter, querySvc := queryServiceForTest(t, src)
		started, err := svc.StartScan("/active")
		if err != nil {
			t.Fatal(err)
		}
		<-entered
		// Wait for all scan workers to finish opening their roots before
		// snapshotting source counters; worker startup is part of the scan, not
		// of the concurrent queries.
		deadline := time.Now().Add(2 * time.Second)
		for src.openWorkCalls.Load() < defaultWorkerSlots {
			if time.Now().After(deadline) {
				t.Fatalf("workers did not open roots: %d/%d", src.openWorkCalls.Load(), defaultWorkerSlots)
			}
			runtime.Gosched()
		}

		opensBefore := src.openRootCalls.Load()
		workersBefore := src.openWorkCalls.Load()
		readsBefore := src.readDirCalls.Load()
		var queryWG sync.WaitGroup
		queryErr := make(chan error, 16)
		for i := 0; i < 8; i++ {
			queryWG.Add(1)
			go func() {
				defer queryWG.Done()
				for j := 0; j < 20; j++ {
					res, err := querySvc.QueryLargestFiles(started.ScanID, contracts.LargestFilesQuery{Limit: 10})
					if err != nil {
						queryErr <- err
						return
					}
					if res.Status != string(scanmodel.StatusRunning) || !res.Partial || len(res.Files) != 1 || res.Files[0].Path != "/active/a" {
						queryErr <- fmt.Errorf("unexpected active result: %+v", res)
						return
					}
				}
			}()
		}
		queryWG.Wait()
		close(queryErr)
		for err := range queryErr {
			t.Fatalf("active query: %v", err)
		}
		if src.openRootCalls.Load() != opensBefore ||
			src.openWorkCalls.Load() != workersBefore ||
			src.readDirCalls.Load() != readsBefore {
			t.Fatalf("queries invoked filesystem source: opens %d->%d workers %d->%d reads %d->%d",
				opensBefore, src.openRootCalls.Load(),
				workersBefore, src.openWorkCalls.Load(),
				readsBefore, src.readDirCalls.Load())
		}

		// Query concurrently with scan completion and verify clean transition.
		var completionWG sync.WaitGroup
		completionErr := make(chan error, 16)
		for i := 0; i < 8; i++ {
			completionWG.Add(1)
			go func() {
				defer completionWG.Done()
				for j := 0; j < 40; j++ {
					res, err := querySvc.QueryLargestFiles(started.ScanID, contracts.LargestFilesQuery{Limit: 10})
					if err != nil {
						completionErr <- err
						return
					}
					if res.Status != string(scanmodel.StatusRunning) && res.Status != string(scanmodel.StatusComplete) {
						completionErr <- fmt.Errorf("unexpected transition status: %q", res.Status)
						return
					}
					if res.Partial != (res.Status != string(scanmodel.StatusComplete)) {
						completionErr <- fmt.Errorf("inconsistent Partial/status: %+v", res)
						return
					}
				}
			}()
		}
		close(release)
		term := emitter.waitTerminal(t)
		waitActiveDone(t, svc)
		completionWG.Wait()
		close(completionErr)
		for err := range completionErr {
			t.Fatalf("concurrent completion query: %v", err)
		}
		if term.Snapshot.Status != string(scanmodel.StatusComplete) {
			t.Fatalf("terminal status = %q", term.Snapshot.Status)
		}
		final, err := querySvc.QueryLargestFiles(started.ScanID, contracts.LargestFilesQuery{Limit: 10})
		if err != nil {
			t.Fatalf("final query: %v", err)
		}
		if final.Status != "complete" || final.Partial {
			t.Fatalf("final result = %+v, want complete/Partial=false", final)
		}
		if src.openRootCalls.Load() != opensBefore ||
			src.openWorkCalls.Load() != workersBefore ||
			src.readDirCalls.Load() != readsBefore {
			t.Fatal("queries after completion invoked filesystem source")
		}
	})

	t.Run("partial scan query reports Partial and retained files", func(t *testing.T) {
		src := &fakeSource{
			readDirFn: func(_ context.Context, _ *fakeHandle, task fsmeta.DirTask, _ int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
				if task.Node != nil {
					return fsmeta.SkipCounts{}, nil
				}
				if err := sink.OnIssue(fsmeta.DirIssue{
					Kind: fsmeta.IssuePermissionDenied,
					Op:   fsmeta.IssueOpOpenDir,
					Path: "/partial/locked",
				}); err != nil {
					return fsmeta.SkipCounts{}, err
				}
				if err := sink.OnEntries([]fsmeta.Entry{
					entryWithAllocation("/partial/a", 1, 100, 4096, false),
				}); err != nil {
					return fsmeta.SkipCounts{}, err
				}
				return fsmeta.SkipCounts{}, nil
			},
		}
		svc, emitter, querySvc := queryServiceForTest(t, src)
		term := runCompletedScan(t, svc, emitter, "/partial")
		if term.Snapshot.Status != string(scanmodel.StatusPartial) {
			t.Fatalf("terminal status = %q, want partial", term.Snapshot.Status)
		}
		res, err := querySvc.QueryLargestFiles(term.Snapshot.ScanID, contracts.LargestFilesQuery{Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		if res.Status != "partial" || !res.Partial || len(res.Files) != 1 || res.Files[0].Path != "/partial/a" {
			t.Fatalf("partial result = %+v", res)
		}
	})

	t.Run("cancelled scan query reports Partial and retained files", func(t *testing.T) {
		entered := make(chan struct{})
		var enteredOnce sync.Once
		src := &fakeSource{
			readDirFn: func(ctx context.Context, _ *fakeHandle, task fsmeta.DirTask, _ int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
				if task.Node != nil {
					return fsmeta.SkipCounts{}, nil
				}
				if err := sink.OnEntries([]fsmeta.Entry{
					entryWithAllocation("/cancelled/a", 1, 100, 4096, false),
				}); err != nil {
					return fsmeta.SkipCounts{}, err
				}
				enteredOnce.Do(func() { close(entered) })
				<-ctx.Done()
				return fsmeta.SkipCounts{}, ctx.Err()
			},
		}
		svc, emitter, querySvc := queryServiceForTest(t, src)
		started, err := svc.StartScan("/cancelled")
		if err != nil {
			t.Fatal(err)
		}
		<-entered
		if _, err := svc.CancelScan(started.ScanID); err != nil {
			t.Fatalf("CancelScan: %v", err)
		}
		term := emitter.waitTerminal(t)
		waitActiveDone(t, svc)
		if term.Snapshot.Status != string(scanmodel.StatusCancelled) {
			t.Fatalf("terminal status = %q, want cancelled", term.Snapshot.Status)
		}
		res, err := querySvc.QueryLargestFiles(started.ScanID, contracts.LargestFilesQuery{Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		if res.Status != "cancelled" || !res.Partial || len(res.Files) != 1 || res.Files[0].Path != "/cancelled/a" {
			t.Fatalf("cancelled result = %+v", res)
		}
	})

	t.Run("failed scan query reports Partial and retained files", func(t *testing.T) {
		src := &fakeSource{
			readDirFn: func(_ context.Context, _ *fakeHandle, task fsmeta.DirTask, _ int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
				if task.Node != nil {
					return fsmeta.SkipCounts{}, nil
				}
				if err := sink.OnEntries([]fsmeta.Entry{
					entryWithAllocation("/failed/a", 1, 100, 4096, false),
				}); err != nil {
					return fsmeta.SkipCounts{}, err
				}
				return fsmeta.SkipCounts{}, fmt.Errorf("%w: injected safety error", fsmeta.ErrSafetyViolation)
			},
		}
		svc, emitter, querySvc := queryServiceForTest(t, src)
		term := runCompletedScan(t, svc, emitter, "/failed")
		if term.Snapshot.Status != string(scanmodel.StatusFailed) {
			t.Fatalf("terminal status = %q, want failed", term.Snapshot.Status)
		}
		res, err := querySvc.QueryLargestFiles(term.Snapshot.ScanID, contracts.LargestFilesQuery{Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		if res.Status != "failed" || !res.Partial || len(res.Files) != 1 || res.Files[0].Path != "/failed/a" {
			t.Fatalf("failed result = %+v", res)
		}
	})

	t.Run("concurrent queries during scan cancellation stay consistent and race-free", func(t *testing.T) {
		entered := make(chan struct{})
		var enteredOnce sync.Once
		src := &fakeSource{
			readDirFn: func(ctx context.Context, _ *fakeHandle, task fsmeta.DirTask, _ int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
				if task.Node != nil {
					return fsmeta.SkipCounts{}, nil
				}
				if err := sink.OnEntries([]fsmeta.Entry{
					entryWithAllocation("/cancel-race/a", 1, 2048, 4096, false),
					entryWithAllocation("/cancel-race/b", 2, 1024, 8192, false),
				}); err != nil {
					return fsmeta.SkipCounts{}, err
				}
				enteredOnce.Do(func() { close(entered) })
				<-ctx.Done()
				return fsmeta.SkipCounts{}, ctx.Err()
			},
		}
		svc, emitter, querySvc := queryServiceForTest(t, src)
		started, err := svc.StartScan("/cancel-race")
		if err != nil {
			t.Fatal(err)
		}
		<-entered

		var wg sync.WaitGroup
		errCh := make(chan error, 16)
		for i := 0; i < 8; i++ {
			metric := "logical"
			if i%2 == 1 {
				metric = "allocated"
			}
			wg.Add(1)
			go func(m string) {
				defer wg.Done()
				for j := 0; j < 40; j++ {
					res, err := querySvc.QueryLargestFiles(started.ScanID, contracts.LargestFilesQuery{
						Metric: m,
						Limit:  10,
					})
					if err != nil {
						errCh <- err
						return
					}
					if res.Status != string(scanmodel.StatusRunning) &&
						res.Status != string(scanmodel.StatusCancelling) &&
						res.Status != string(scanmodel.StatusCancelled) {
						errCh <- fmt.Errorf("unexpected cancel transition status: %q", res.Status)
						return
					}
					if !res.Partial {
						errCh <- fmt.Errorf("cancelled/active query must report Partial=true: %+v", res)
						return
					}
				}
			}(metric)
		}

		if _, err := svc.CancelScan(started.ScanID); err != nil {
			t.Fatalf("CancelScan: %v", err)
		}
		term := emitter.waitTerminal(t)
		waitActiveDone(t, svc)
		wg.Wait()
		close(errCh)
		for err := range errCh {
			t.Fatalf("concurrent cancel query: %v", err)
		}
		if term.Snapshot.Status != string(scanmodel.StatusCancelled) {
			t.Fatalf("terminal status = %q, want cancelled", term.Snapshot.Status)
		}
		final, err := querySvc.QueryLargestFiles(started.ScanID, contracts.LargestFilesQuery{Metric: "allocated", Limit: 10})
		if err != nil {
			t.Fatalf("final cancelled query: %v", err)
		}
		if final.Status != "cancelled" || !final.Partial || len(final.Files) != 2 || final.Files[0].Path != "/cancel-race/b" {
			t.Fatalf("final cancelled result = %+v", final)
		}
	})
}

func TestLargestFilesServiceBoundedMemoryUnderLargeFixture(t *testing.T) {
	const totalFiles = 100_000
	src := &fakeSource{
		readDirFn: func(_ context.Context, _ *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
			if task.Node != nil {
				return fsmeta.SkipCounts{}, nil
			}
			if batchSize <= 0 {
				batchSize = defaultBatchSize
			}
			batch := make([]fsmeta.Entry, 0, batchSize)
			for i := 0; i < totalFiles; i++ {
				batch = append(batch, entryWithAllocation(
					fmt.Sprintf("/mem-fixture/dir-%03d/file-%06d.bin", i%256, i),
					uint64(i+1),
					int64((i+1)*16),
					int64((totalFiles-i)*4096),
					false,
				))
				if len(batch) == batchSize {
					if err := sink.OnEntries(batch); err != nil {
						return fsmeta.SkipCounts{}, err
					}
					batch = batch[:0]
				}
			}
			if len(batch) > 0 {
				if err := sink.OnEntries(batch); err != nil {
					return fsmeta.SkipCounts{}, err
				}
			}
			return fsmeta.SkipCounts{}, nil
		},
	}

	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)

	svc, emitter, querySvc := queryServiceForTest(t, src)
	term := runCompletedScan(t, svc, emitter, "/mem-fixture")
	if term.Snapshot.Status != string(scanmodel.StatusComplete) || term.Snapshot.Files != totalFiles {
		t.Fatalf("terminal snapshot = status:%q files:%d, want complete/%d", term.Snapshot.Status, term.Snapshot.Files, totalFiles)
	}

	runtime.GC()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)

	// Verify both retained heaps stay bounded at defaultTopFileCapacity and full
	// pagination yields exactly defaultTopFileCapacity items with Truncated=true.
	for _, metric := range []string{"logical", "allocated"} {
		collected := 0
		cursor := ""
		for {
			page, err := querySvc.QueryLargestFiles(term.Snapshot.ScanID, contracts.LargestFilesQuery{
				Metric: metric,
				Cursor: cursor,
				Limit:  25,
			})
			if err != nil {
				t.Fatalf("query %s cursor=%q: %v", metric, cursor, err)
			}
			if page.CandidateCapacity != defaultTopFileCapacity || !page.Truncated {
				t.Fatalf("%s cap/truncation = cap:%d truncated:%v", metric, page.CandidateCapacity, page.Truncated)
			}
			collected += len(page.Files)
			if !page.MoreAvailable {
				break
			}
			cursor = page.NextCursor
		}
		if collected != defaultTopFileCapacity {
			t.Fatalf("%s total paginated files = %d, want %d", metric, collected, defaultTopFileCapacity)
		}
	}

	// Keep retained heap growth bounded well below full-dataset retention
	// (100k file paths/structs would require tens of MiB if retained).
	const maxRetainedHeapGrowthBytes = 16 * 1024 * 1024
	if after.HeapAlloc > before.HeapAlloc && after.HeapAlloc-before.HeapAlloc > maxRetainedHeapGrowthBytes {
		t.Fatalf("retained HeapAlloc grew by %d bytes (> %d)", after.HeapAlloc-before.HeapAlloc, maxRetainedHeapGrowthBytes)
	}
}

func TestLargestFilesServiceCompletedScansReleaseHardlinkDedupMap(t *testing.T) {
	src := &fakeSource{
		readDirFn: func(_ context.Context, _ *fakeHandle, task fsmeta.DirTask, _ int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
			if task.Node != nil {
				return fsmeta.SkipCounts{}, nil
			}
			entries := make([]fsmeta.Entry, 0, 200)
			for i := 0; i < 100; i++ {
				id := fsmeta.FileIdentity{
					Availability: fsmeta.IdentityAvailable,
					VolumeID:     1,
					FileID:       uint64(5000 + i),
					Links:        2,
				}
				entries = append(entries,
					fsmeta.Entry{
						Path:          fmt.Sprintf("/links/a-%03d", i),
						Kind:          fsmeta.EntryKindRegular,
						Size:          int64((i + 1) * 1024),
						AllocatedSize: 4096,
						Identity:      id,
					},
					fsmeta.Entry{
						Path:          fmt.Sprintf("/links/b-%03d", i),
						Kind:          fsmeta.EntryKindRegular,
						Size:          int64((i + 1) * 1024),
						AllocatedSize: 4096,
						Identity:      id,
					},
				)
			}
			if err := sink.OnEntries(entries); err != nil {
				return fsmeta.SkipCounts{}, err
			}
			return fsmeta.SkipCounts{}, nil
		},
	}

	svc, emitter, querySvc := queryServiceForTest(t, src)
	term1 := runCompletedScan(t, svc, emitter, "/links-1")
	term2 := runCompletedScan(t, svc, emitter, "/links-2")

	for _, scanID := range []string{term1.Snapshot.ScanID, term2.Snapshot.ScanID} {
		svc.rt.mu.Lock()
		agg := svc.rt.analyzers[scanID]
		svc.rt.mu.Unlock()
		if agg == nil {
			t.Fatalf("analyzer missing for completed scan %s", scanID)
		}
		// Sealed analyzer must reject post-completion mutations (proving Seal ran
		// and released the temporary hardlink identity map).
		if err := agg.AddEntry(entryWithAllocation("/late", 99999, 1024, 4096, false)); !errors.Is(err, analyzer.ErrSealed) {
			t.Fatalf("completed scan %s analyzer AddEntry err = %v, want ErrSealed", scanID, err)
		}
		res, err := querySvc.QueryLargestFiles(scanID, contracts.LargestFilesQuery{Limit: 10})
		if err != nil {
			t.Fatalf("query completed scan %s: %v", scanID, err)
		}
		if res.Status != "complete" || res.Partial || len(res.Files) != 10 {
			t.Fatalf("completed scan %s query result = status:%q partial:%v len:%d", scanID, res.Status, res.Partial, len(res.Files))
		}
	}
}
