package app

import (
	"github.com/shabayekdes/geargeeks/internal/contracts"
	"github.com/shabayekdes/geargeeks/internal/storage/analyzer"
	"github.com/shabayekdes/geargeeks/internal/storage/scan"
	"github.com/shabayekdes/geargeeks/internal/storage/scanmodel"
)

// LargestFilesService exposes ONLY the bounded, read-only largest-files query
// RPC. It shares session-scoped retained analyzer state with ScanService and
// never walks the filesystem, reads file contents, or exposes lifecycle or
// mutation APIs.
type LargestFilesService struct {
	rt *scanRuntime
}

// NewLargestFilesService constructs the narrow query service sharing the
// session runtime owned by scanService.
func NewLargestFilesService(scanService *ScanService) *LargestFilesService {
	if scanService == nil || scanService.rt == nil {
		panic("app: nil scan service")
	}
	return &LargestFilesService{rt: scanService.rt}
}

// QueryLargestFiles returns a bounded deterministic page from the retained
// metadata analyzer for the exact scanID. Unknown, stale, or evicted ScanIDs
// return scan.ErrScanNotFound. Active, partial, cancelled, and failed scans
// remain queryable but are explicitly reported as Partial with their status.
func (s *LargestFilesService) QueryLargestFiles(scanID string, query contracts.LargestFilesQuery) (contracts.LargestFilesResult, error) {
	if scanID == "" {
		return contracts.LargestFilesResult{}, scan.ErrScanNotFound
	}

	rt := s.rt
	rt.mu.Lock()
	agg, ok := rt.analyzers[scanID]
	if !ok {
		rt.mu.Unlock()
		return contracts.LargestFilesResult{}, scan.ErrScanNotFound
	}

	var snap scanmodel.Snapshot
	if outcome, found := rt.outcomes[scanID]; found && outcome.Snapshot.ScanID == scanID && outcome.Snapshot.Status.Terminal() {
		snap = outcome.Snapshot
	} else if rt.activeScanID == scanID {
		activeSnap, err := rt.manager.Snapshot(scanID)
		if err != nil {
			rt.mu.Unlock()
			return contracts.LargestFilesResult{}, scan.ErrScanNotFound
		}
		snap = activeSnap
	} else if latestSnap, err := rt.manager.Snapshot(scanID); err == nil {
		// Covers the short finalization window after the Coordinator reaches a
		// terminal snapshot and before executeScan records its outcome copy.
		snap = latestSnap
	} else {
		rt.mu.Unlock()
		return contracts.LargestFilesResult{}, scan.ErrScanNotFound
	}
	rt.mu.Unlock()

	metric, err := analyzer.Metric(query.Metric).Resolve()
	if err != nil {
		return contracts.LargestFilesResult{}, err
	}

	result, err := agg.LargestFiles(analyzer.Query{
		Metric:       metric,
		MinSizeBytes: query.MinSizeBytes,
		Cursor:       query.Cursor,
		Limit:        query.Limit,
	})
	if err != nil {
		return contracts.LargestFilesResult{}, err
	}

	dto, err := MapLargestFiles(result)
	if err != nil {
		return contracts.LargestFilesResult{}, err
	}
	dto.ScanID = scanID
	dto.Status = string(snap.Status)
	dto.Partial = snap.Status != scanmodel.StatusComplete
	return dto, nil
}
