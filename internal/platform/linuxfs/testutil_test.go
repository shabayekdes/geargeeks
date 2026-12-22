//go:build linux && amd64

package linuxfs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shabayekdes/geargeeks/internal/storage/analyzer"
	"github.com/shabayekdes/geargeeks/internal/storage/fsmeta"
	"github.com/shabayekdes/geargeeks/internal/storage/scan"
	"github.com/shabayekdes/geargeeks/internal/storage/scanmodel"
)

const (
	privChildEnv = "GEARGEEKS_LINUXFS_PRIV_CHILD"
	modeNested   = "nested"
	modeBind     = "bind"
)

func writeTestFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func writeNoReadTestFile(t *testing.T, path, content string) {
	t.Helper()
	writeTestFile(t, path, content, 0o200)
}

type runScanResult struct {
	entries                    []fsmeta.Entry
	snapshot                   scanmodel.Snapshot
	skipped                    fsmeta.SkipCounts
	launchedWorkers            int
	maxQueueDepth              int
	peakTaskMetadataBytes      int64
	finalRetainedMetadataBytes int64
	finalLiveAncestryNodes     int
	peakTransientMemoryBytes   int64
	finalTransientMemoryBytes  int64
	emitCalls                  int
	maxBatch                   int
	err                        error
}

// runProductionScan drives the single production bounded-FD scan.Run + ReadDir
// pipeline (with fixed internal P0 resource limits and Analyzer aggregation).
func runProductionScan(t *testing.T, src *Source, root string, batchSize int) runScanResult {
	t.Helper()
	return runProductionScanOpts(t, context.Background(), src, root, batchSize, 2, 16)
}

func runProductionScanOpts(
	t *testing.T,
	ctx context.Context,
	src *Source,
	root string,
	batchSize int,
	workers int,
	taskCap int,
) runScanResult {
	t.Helper()
	coord, err := scan.NewCoordinator(scan.Config{
		ScanID:              "scan-test",
		TaskCapacity:        taskCap,
		WorkerSlots:         workers,
		ErrorSampleCapacity: 64,
	})
	if err != nil {
		t.Fatal(err)
	}
	agg, err := analyzer.New(analyzer.Config{
		HardlinkCapacity: 4096,
		TopFileCapacity:  64,
	})
	if err != nil {
		t.Fatal(err)
	}
	result := runScanResult{}
	runRes, runErr := scan.Run(ctx, scan.RunConfig[*RootAnchor, *WorkerRoot]{
		Coordinator: coord,
		Source:      src,
		Request:     fsmeta.RootRequest{Path: root},
		BatchSize:   batchSize,
		Aggregator:  agg,
		OnEntries: func(batch []fsmeta.Entry) error {
			result.emitCalls++
			if len(batch) > result.maxBatch {
				result.maxBatch = len(batch)
			}
			result.entries = append(result.entries, batch...)
			return nil
		},
	})
	result.snapshot = runRes.Snapshot
	result.skipped = runRes.Skipped
	result.launchedWorkers = runRes.LaunchedWorkers
	result.maxQueueDepth = runRes.MaxQueueDepth
	result.peakTaskMetadataBytes = runRes.PeakTaskMetadataBytes
	result.finalRetainedMetadataBytes = runRes.FinalRetainedMetadataBytes
	result.finalLiveAncestryNodes = runRes.FinalLiveAncestryNodes
	result.peakTransientMemoryBytes = runRes.PeakTransientMemoryBytes
	result.finalTransientMemoryBytes = runRes.FinalTransientMemoryBytes
	result.err = runErr
	return result
}

func entryByRelativePath(t *testing.T, root string, entries []fsmeta.Entry) map[string]fsmeta.Entry {
	t.Helper()
	out := make(map[string]fsmeta.Entry, len(entries))
	for _, entry := range entries {
		rel, err := filepath.Rel(root, entry.Path)
		if err != nil {
			t.Fatalf("Rel(%q, %q): %v", root, entry.Path, err)
		}
		rel = filepath.ToSlash(rel)
		if _, exists := out[rel]; exists {
			t.Fatalf("duplicate entry for %q", rel)
		}
		out[rel] = entry
	}
	return out
}

func assertNoFDsUnder(t *testing.T, path string) {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Skipf("/proc/self/fd unavailable: %v", err)
	}
	cleanPath := filepath.Clean(path)
	for _, entry := range entries {
		fdPath := filepath.Join("/proc/self/fd", entry.Name())
		target, err := os.Readlink(fdPath)
		if err != nil {
			continue
		}
		cleanTarget := strings.TrimSuffix(filepath.Clean(target), " (deleted)")
		if cleanTarget == cleanPath || strings.HasPrefix(cleanTarget, cleanPath+string(os.PathSeparator)) {
			t.Errorf("leaked fd %s -> %s (under %s)", entry.Name(), target, cleanPath)
		}
	}
}

func assertErrorIs(t *testing.T, err error, targets ...error) {
	t.Helper()
	if err == nil {
		t.Fatalf("error = nil, want %v", targets)
	}
	for _, target := range targets {
		if !errors.Is(err, target) {
			t.Errorf("error %v does not match %v", err, target)
		}
	}
}
