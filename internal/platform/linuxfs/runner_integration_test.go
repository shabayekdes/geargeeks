//go:build linux && amd64

package linuxfs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/shabayekdes/geargeeks/internal/storage/analyzer"
	"github.com/shabayekdes/geargeeks/internal/storage/fsmeta"
	"github.com/shabayekdes/geargeeks/internal/storage/scan"
	"github.com/shabayekdes/geargeeks/internal/storage/scanmodel"
)

type recordingSink struct {
	mu       sync.Mutex
	events   []scan.Event
	terminal *scan.Event
}

func (s *recordingSink) Emit(ev scan.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, ev)
	if ev.Kind == scan.EventKindTerminal {
		cp := ev
		s.terminal = &cp
	}
	return nil
}

func TestScanRunnerWithRealLinuxFSAndAnalyzerFinalAggregate(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 6; i++ {
		for j := 0; j < 5; j++ {
			writeTestFile(t, filepath.Join(root, fmt.Sprintf("d%d", i), fmt.Sprintf("f%d.txt", j)), "hello123", 0o644)
		}
	}
	if err := os.Link(filepath.Join(root, "d0", "f0.txt"), filepath.Join(root, "d1", "hardlink.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "d0"), filepath.Join(root, "sym_d0")); err != nil {
		t.Fatal(err)
	}

	sink := &recordingSink{}
	agg, err := analyzer.New(analyzer.Config{HardlinkCapacity: 64, TopFileCapacity: 10})
	if err != nil {
		t.Fatal(err)
	}
	coord, err := scan.NewCoordinator(scan.Config{
		ScanID:              "scan-real-linuxfs",
		TaskCapacity:        16,
		WorkerSlots:         4,
		ErrorSampleCapacity: 16,
		EventSink:           sink,
	})
	if err != nil {
		t.Fatal(err)
	}

	res, err := scan.Run(context.Background(), scan.RunConfig[*RootAnchor, *WorkerRoot]{
		Coordinator: coord,
		Source:      NewSource(),
		Request:     fsmeta.RootRequest{Path: root},
		BatchSize:   4,
		Aggregator:  agg,
	})
	if err != nil {
		t.Fatalf("scan.Run: %v", err)
	}
	if res.Snapshot.Status != scanmodel.StatusComplete {
		t.Fatalf("status = %q, want complete", res.Snapshot.Status)
	}
	if res.Skipped.Symlinks != 1 {
		t.Fatalf("Skipped.Symlinks = %d, want 1", res.Skipped.Symlinks)
	}

	// Verify terminal snapshot carries the exact authoritative aggregate from Analyzer.
	wantAgg := agg.Result().Aggregate
	if res.Snapshot.Aggregate != wantAgg {
		t.Fatalf("terminal snapshot aggregate = %+v, want %+v", res.Snapshot.Aggregate, wantAgg)
	}
	if res.Snapshot.Aggregate.Directories != 7 || res.Snapshot.Aggregate.Files != 31 {
		t.Errorf("aggregate counts = dirs:%d files:%d, want 7/31", res.Snapshot.Aggregate.Directories, res.Snapshot.Aggregate.Files)
	}
	if res.Snapshot.Aggregate.Sizes.LogicalBytes != 31*8 || res.Snapshot.Aggregate.Sizes.DeduplicatedLogicalBytes != 30*8 {
		t.Errorf("sizes = %+v, want logical=%d dedup=%d", res.Snapshot.Aggregate.Sizes, 31*8, 30*8)
	}
	if res.Snapshot.Aggregate.DedupState != scanmodel.DedupExact {
		t.Errorf("DedupState = %q, want exact", res.Snapshot.Aggregate.DedupState)
	}
	// Verify no terminal event was published before aggregate finalization.
	if sink.terminal == nil || sink.terminal.Snapshot.Aggregate != wantAgg {
		t.Fatalf("terminal event aggregate = %+v, want %+v", sink.terminal, wantAgg)
	}
	assertNoFDsUnder(t, root)
}

func TestScanRunnerDedupCappedAndUnavailableProducePartialTerminalStatus(t *testing.T) {
	t.Run("DedupCapped from real hard links", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, filepath.Join(root, "a1.txt"), "aaaa", 0o644)
		if err := os.Link(filepath.Join(root, "a1.txt"), filepath.Join(root, "a2.txt")); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, filepath.Join(root, "b1.txt"), "bbbb", 0o644)
		if err := os.Link(filepath.Join(root, "b1.txt"), filepath.Join(root, "b2.txt")); err != nil {
			t.Fatal(err)
		}

		// Capacity 1 tracks only the first multi-link inode; the second triggers DedupCapped.
		agg, err := analyzer.New(analyzer.Config{HardlinkCapacity: 1, TopFileCapacity: 10})
		if err != nil {
			t.Fatal(err)
		}
		coord, err := scan.NewCoordinator(scan.Config{
			ScanID:              "scan-real-capped",
			TaskCapacity:        8,
			WorkerSlots:         2,
			ErrorSampleCapacity: 8,
		})
		if err != nil {
			t.Fatal(err)
		}
		res, err := scan.Run(context.Background(), scan.RunConfig[*RootAnchor, *WorkerRoot]{
			Coordinator: coord,
			Source:      NewSource(),
			Request:     fsmeta.RootRequest{Path: root},
			BatchSize:   4,
			Aggregator:  agg,
		})
		if err != nil {
			t.Fatalf("scan.Run: %v", err)
		}
		if res.Snapshot.Status != scanmodel.StatusPartial {
			t.Fatalf("status = %q, want partial", res.Snapshot.Status)
		}
		if res.Snapshot.Aggregate.DedupState != scanmodel.DedupCapped {
			t.Fatalf("DedupState = %q, want capped", res.Snapshot.Aggregate.DedupState)
		}
		if res.Snapshot.Aggregate.Files != 4 {
			t.Fatalf("files = %d, want 4", res.Snapshot.Aggregate.Files)
		}
		assertNoFDsUnder(t, root)
	})

	t.Run("DedupUnavailable from missing STATX_NLINK on regular file", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, filepath.Join(root, "f.txt"), "data", 0o644)

		ops := &hookOps{
			base: rawOps{},
			statxFn: func(dirfd int, p string, flags int, mask uint32) (statxRecord, error) {
				rec, err := rawOps{}.statx(dirfd, p, flags, mask)
				if err != nil {
					return rec, err
				}
				if p == "f.txt" {
					rec.Mask &^= statxNlink
					rec.Nlink = 0
				}
				return rec, nil
			},
		}
		agg, err := analyzer.New(analyzer.Config{HardlinkCapacity: 16, TopFileCapacity: 10})
		if err != nil {
			t.Fatal(err)
		}
		coord, err := scan.NewCoordinator(scan.Config{
			ScanID:              "scan-real-unavail",
			TaskCapacity:        8,
			WorkerSlots:         2,
			ErrorSampleCapacity: 8,
		})
		if err != nil {
			t.Fatal(err)
		}
		res, err := scan.Run(context.Background(), scan.RunConfig[*RootAnchor, *WorkerRoot]{
			Coordinator: coord,
			Source:      &Source{ops: ops},
			Request:     fsmeta.RootRequest{Path: root},
			BatchSize:   4,
			Aggregator:  agg,
		})
		if err != nil {
			t.Fatalf("scan.Run: %v", err)
		}
		if res.Snapshot.Status != scanmodel.StatusPartial {
			t.Fatalf("status = %q, want partial", res.Snapshot.Status)
		}
		if res.Snapshot.Aggregate.DedupState != scanmodel.DedupUnavailable {
			t.Fatalf("DedupState = %q, want unavailable", res.Snapshot.Aggregate.DedupState)
		}
		assertNoFDsUnder(t, root)
	})
}

func TestScanRunnerWithRealLinuxFSPermissionDeniedYieldsPartial(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root bypasses chmod 0000 permission checks")
	}

	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "ok", "file.txt"), "ok", 0o644)
	locked := filepath.Join(root, "locked")
	writeTestFile(t, filepath.Join(locked, "hidden.txt"), "hidden", 0o644)
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(locked, 0o755)

	agg, err := analyzer.New(analyzer.Config{HardlinkCapacity: 16, TopFileCapacity: 10})
	if err != nil {
		t.Fatal(err)
	}
	coord, err := scan.NewCoordinator(scan.Config{
		ScanID:              "scan-real-partial",
		TaskCapacity:        8,
		WorkerSlots:         2,
		ErrorSampleCapacity: 8,
	})
	if err != nil {
		t.Fatal(err)
	}

	res, err := scan.Run(context.Background(), scan.RunConfig[*RootAnchor, *WorkerRoot]{
		Coordinator: coord,
		Source:      NewSource(),
		Request:     fsmeta.RootRequest{Path: root},
		BatchSize:   4,
		Aggregator:  agg,
	})
	if err != nil {
		t.Fatalf("scan.Run unexpected fatal err: %v", err)
	}
	if res.Snapshot.Status != scanmodel.StatusPartial {
		t.Fatalf("status = %q, want partial", res.Snapshot.Status)
	}
	if res.Snapshot.Errors.Total != 1 {
		t.Fatalf("errors.Total = %d, want 1", res.Snapshot.Errors.Total)
	}
	if len(res.Snapshot.Errors.Samples) != 1 || res.Snapshot.Errors.Samples[0].Class != scanmodel.ErrClassPermissionDenied {
		t.Fatalf("samples = %+v, want permission_denied", res.Snapshot.Errors.Samples)
	}
	if res.Snapshot.Aggregate.Files != 1 {
		t.Fatalf("aggregate files = %d, want 1", res.Snapshot.Aggregate.Files)
	}
	assertNoFDsUnder(t, root)
}

func TestScanRunnerWithRealLinuxFSContainedPanicClosesAllFDs(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 4; i++ {
		writeTestFile(t, filepath.Join(root, fmt.Sprintf("d%d", i), "file.txt"), "data", 0o644)
	}

	coord, err := scan.NewCoordinator(scan.Config{
		ScanID:              "scan-real-panic",
		TaskCapacity:        8,
		WorkerSlots:         3,
		ErrorSampleCapacity: 8,
	})
	if err != nil {
		t.Fatal(err)
	}

	var tripped atomic.Bool
	res, err := scan.Run(context.Background(), scan.RunConfig[*RootAnchor, *WorkerRoot]{
		Coordinator: coord,
		Source:      NewSource(),
		Request:     fsmeta.RootRequest{Path: root},
		BatchSize:   2,
		OnEntries: func(b []fsmeta.Entry) error {
			if len(b) > 0 && b[0].Path != root && tripped.CompareAndSwap(false, true) {
				panic("simulated worker callback panic")
			}
			return nil
		},
	})
	if !errors.Is(err, scan.ErrWorkerPanic) {
		t.Fatalf("err = %v, want ErrWorkerPanic", err)
	}
	if res.Snapshot.Status != scanmodel.StatusFailed {
		t.Fatalf("status = %q, want failed", res.Snapshot.Status)
	}
	if res.PeakTransientMemoryBytes <= 0 {
		t.Fatalf("PeakTransientMemoryBytes = %d, want > 0", res.PeakTransientMemoryBytes)
	}
	if res.FinalRetainedMetadataBytes != 0 || res.FinalLiveAncestryNodes != 0 || res.FinalTransientMemoryBytes != 0 {
		t.Fatalf("leaked resources on panic: meta=%d nodes=%d transient=%d",
			res.FinalRetainedMetadataBytes, res.FinalLiveAncestryNodes, res.FinalTransientMemoryBytes)
	}
	assertNoFDsUnder(t, root)
}
