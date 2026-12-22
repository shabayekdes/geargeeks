package app

import (
	"github.com/shabayekdes/geargeeks/internal/contracts"
	"github.com/shabayekdes/geargeeks/internal/storage/analyzer"
	"github.com/shabayekdes/geargeeks/internal/storage/scan"
	"github.com/shabayekdes/geargeeks/internal/storage/scanmodel"
)

// DirectoryInsightsService exposes ONLY the bounded, read-only directory
// insights query RPC. It shares session-scoped retained analyzer state with
// ScanService and never walks the filesystem, reads file contents, or exposes
// lifecycle or mutation APIs.
type DirectoryInsightsService struct {
	rt *scanRuntime
}

// NewDirectoryInsightsService constructs the narrow query service sharing the
// session runtime owned by scanService.
func NewDirectoryInsightsService(scanService *ScanService) *DirectoryInsightsService {
	if scanService == nil || scanService.rt == nil {
		panic("app: nil scan service")
	}
	return &DirectoryInsightsService{rt: scanService.rt}
}

// QueryDirectory returns a bounded deterministic page of direct children and
// subtree summary metadata from the retained in-memory directory index for
// scanID. Unknown, stale, or evicted ScanIDs return scan.ErrScanNotFound;
// retained scans whose directory index was evicted return
// analyzer.ErrDirectoryIndexUnavailable.
func (s *DirectoryInsightsService) QueryDirectory(scanID string, query contracts.DirectoryQuery) (contracts.DirectoryResult, error) {
	if scanID == "" {
		return contracts.DirectoryResult{}, scan.ErrScanNotFound
	}

	rt := s.rt
	rt.mu.Lock()
	agg, ok := rt.analyzers[scanID]
	if !ok {
		rt.mu.Unlock()
		return contracts.DirectoryResult{}, scan.ErrScanNotFound
	}
	var (
		snap     scanmodel.Snapshot
		haveSnap bool
	)
	if outcome, found := rt.outcomes[scanID]; found && outcome.Snapshot.ScanID == scanID && outcome.Snapshot.Status.Terminal() {
		snap = outcome.Snapshot
		haveSnap = true
	}
	// Always release rt.mu before calling rt.manager.Snapshot(scanID) to avoid
	// lock-order inversion and prevent stalling ScanService during event emits.
	rt.mu.Unlock()

	if !haveSnap {
		liveSnap, err := rt.manager.Snapshot(scanID)
		if err == nil {
			snap = liveSnap
			haveSnap = true
		} else {
			// Re-check terminal outcomes in case finalization completed and a
			// newer scan replaced manager.current during the unlocked window.
			rt.mu.Lock()
			if outcome, found := rt.outcomes[scanID]; found && outcome.Snapshot.ScanID == scanID && outcome.Snapshot.Status.Terminal() {
				snap = outcome.Snapshot
				haveSnap = true
			}
			rt.mu.Unlock()
		}
	}
	if !haveSnap {
		return contracts.DirectoryResult{}, scan.ErrScanNotFound
	}

	metric, err := analyzer.Metric(query.Metric).Resolve()
	if err != nil {
		return contracts.DirectoryResult{}, err
	}

	result, err := agg.QueryDirectory(analyzer.DirectoryQuery{
		Path:   query.Path,
		Metric: metric,
		Cursor: query.Cursor,
		Limit:  query.Limit,
	}, snap.Status)
	if err != nil {
		return contracts.DirectoryResult{}, err
	}

	dto, err := MapDirectoryResult(result)
	if err != nil {
		return contracts.DirectoryResult{}, err
	}
	dto.ScanID = scanID
	dto.Status = string(snap.Status)
	dto.Partial = snap.Status != scanmodel.StatusComplete
	return dto, nil
}
