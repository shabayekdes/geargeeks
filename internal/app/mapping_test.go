package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/shabayekdes/geargeeks/internal/contracts"
	"github.com/shabayekdes/geargeeks/internal/history"
	"github.com/shabayekdes/geargeeks/internal/storage/analyzer"
	"github.com/shabayekdes/geargeeks/internal/storage/scan"
	"github.com/shabayekdes/geargeeks/internal/storage/scanmodel"
)

func sampleSnapshot() scanmodel.Snapshot {
	return scanmodel.Snapshot{
		ScanID:   "scan-1",
		Status:   scanmodel.StatusPartial,
		Phase:    scanmodel.PhaseAggregation,
		Sequence: 7,
		Aggregate: scanmodel.Aggregate{
			Files:       11,
			Directories: 3,
			Sizes: scanmodel.SizeMeasures{
				LogicalBytes:               1000,
				AllocatedBytes:             2000,
				DeduplicatedLogicalBytes:   800,
				DeduplicatedAllocatedBytes: 1600,
			},
			DedupState: scanmodel.DedupCapped,
		},
		Errors: scanmodel.ErrorSummary{
			Total: 2,
			ByClass: []scanmodel.ErrorClassCount{
				{Class: scanmodel.ErrClassPermissionDenied, Count: 1},
				{Class: scanmodel.ErrClassIO, Count: 1},
			},
			Samples: []scanmodel.ErrorSample{
				{Class: scanmodel.ErrClassPermissionDenied, Op: scanmodel.OpOpenDir, Path: "/secret", Message: "permission denied"},
			},
			SamplesDropped: 1,
		},
	}
}

func TestMapScanSnapshot(t *testing.T) {
	src := sampleSnapshot()
	dto, err := MapScanSnapshot(src)
	if err != nil {
		t.Fatalf("MapScanSnapshot: %v", err)
	}
	if dto.ScanID != "scan-1" || dto.Status != "partial" || dto.Phase != "aggregation" ||
		dto.Sequence != 7 || dto.Files != 11 || dto.Directories != 3 || dto.DedupState != "capped" {
		t.Fatalf("snapshot scalar mapping = %+v", dto)
	}
	if dto.Sizes.LogicalBytes != 1000 || dto.Sizes.AllocatedBytes != 2000 ||
		dto.Sizes.DeduplicatedLogicalBytes != 800 || dto.Sizes.DeduplicatedAllocatedBytes != 1600 {
		t.Fatalf("size mapping = %+v", dto.Sizes)
	}
	if dto.Errors.Total != 2 || len(dto.Errors.ByClass) != 2 || len(dto.Errors.Samples) != 1 ||
		dto.Errors.Samples[0].Path != "/secret" || dto.Errors.SamplesDropped != 1 {
		t.Fatalf("error mapping = %+v", dto.Errors)
	}

	// DTO must be independent of later source mutation.
	src.Errors.ByClass[0].Count = 99
	src.Errors.Samples[0].Path = "/mutated"
	if dto.Errors.ByClass[0].Count != 1 || dto.Errors.Samples[0].Path != "/secret" {
		t.Fatal("mapping aliased source slices")
	}
}

func TestMapScanSnapshotAlwaysInitializesSlices(t *testing.T) {
	src := scanmodel.Snapshot{ScanID: "scan-empty"}
	dto, err := MapScanSnapshot(src)
	if err != nil {
		t.Fatal(err)
	}
	if dto.Errors.ByClass == nil || dto.Errors.Samples == nil {
		t.Fatalf("nil slices in DTO: %+v", dto.Errors)
	}
	payload, err := json.Marshal(dto)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(payload), `"ByClass":[]`) || !strings.Contains(string(payload), `"Samples":[]`) {
		t.Fatalf("empty slices did not marshal as arrays: %s", payload)
	}
	if !strings.Contains(string(payload), `"ScanID":"scan-empty"`) {
		t.Fatalf("JSON did not use PascalCase field names: %s", payload)
	}
}

func TestMappingRejectsValuesAboveJavaScriptSafeInteger(t *testing.T) {
	unsafe := contracts.MaxSafeInteger + 1

	cases := []struct {
		name  string
		build func() (any, error)
	}{
		{
			name: "snapshot size",
			build: func() (any, error) {
				s := sampleSnapshot()
				s.Aggregate.Sizes.LogicalBytes = unsafe
				return MapScanSnapshot(s)
			},
		},
		{
			name: "snapshot sequence",
			build: func() (any, error) {
				s := sampleSnapshot()
				s.Sequence = unsafe
				return MapScanSnapshot(s)
			},
		},
		{
			name: "snapshot error class count",
			build: func() (any, error) {
				s := sampleSnapshot()
				s.Errors.ByClass[0].Count = unsafe
				return MapScanSnapshot(s)
			},
		},
		{
			name: "progress event count",
			build: func() (any, error) {
				s := sampleSnapshot()
				s.Errors.Total = unsafe
				return MapProgressEvent(scan.Event{Kind: scan.EventKindProgress, Snapshot: s})
			},
		},
		{
			name: "terminal event directs",
			build: func() (any, error) {
				s := sampleSnapshot()
				s.Aggregate.Sizes.AllocatedBytes = unsafe
				return MapTerminalEvent(scan.Event{Kind: scan.EventKindTerminal, Snapshot: s})
			},
		},
		{
			name: "largest file size",
			build: func() (any, error) {
				return MapLargestFiles(analyzer.LargestFilesResult{
					Files: []analyzer.File{{Path: "/big", LogicalSizeBytes: unsafe}},
				})
			},
		},
		{
			name: "largest file allocated size",
			build: func() (any, error) {
				return MapLargestFiles(analyzer.LargestFilesResult{
					Files: []analyzer.File{{Path: "/big", AllocatedSizeBytes: unsafe}},
				})
			},
		},
		{
			name: "largest file link count",
			build: func() (any, error) {
				return MapLargestFiles(analyzer.LargestFilesResult{
					Files: []analyzer.File{{Path: "/big", LinkCount: unsafe}},
				})
			},
		},
		{
			name: "largest files unavailable count",
			build: func() (any, error) {
				return MapLargestFiles(analyzer.LargestFilesResult{
					AllocatedSizeUnavailableFiles: unsafe,
				})
			},
		},
		{
			name: "largest files negative candidate capacity",
			build: func() (any, error) {
				return MapLargestFiles(analyzer.LargestFilesResult{
					CandidateCapacity: -1,
				})
			},
		},
		{
			name: "largest files candidate capacity above safe integer",
			build: func() (any, error) {
				return MapLargestFiles(analyzer.LargestFilesResult{
					CandidateCapacity: int(unsafe),
				})
			},
		},
		{
			name: "history logical size",
			build: func() (any, error) {
				rec := validHistoryRecord()
				rec.LogicalSizeBytes = history.PersistedSizeBytes(unsafe)
				return MapHistoryRecord(rec)
			},
		},
		{
			name: "history hardlink accounted size",
			build: func() (any, error) {
				rec := validHistoryRecord()
				rec.HardlinkAccountedSizeBytes = history.PersistedSizeBytes(unsafe)
				return MapHistoryRecord(rec)
			},
		},
		{
			name: "history error count",
			build: func() (any, error) {
				rec := validHistoryRecord()
				rec.ErrorCounts[0].Count = unsafe
				return MapHistoryRecord(rec)
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.build(); !errors.Is(err, ErrUnsafeInteger) {
				t.Fatalf("error = %v, want ErrUnsafeInteger", err)
			}
		})
	}

	// The exact boundary is representable and accepted.
	s := sampleSnapshot()
	s.Aggregate.Sizes.LogicalBytes = contracts.MaxSafeInteger
	if _, err := MapScanSnapshot(s); err != nil {
		t.Fatalf("MaxSafeInteger boundary rejected: %v", err)
	}
}

func TestMapEvents(t *testing.T) {
	src := sampleSnapshot()
	progress, err := MapProgressEvent(scan.Event{Kind: scan.EventKindProgress, Snapshot: src})
	if err != nil {
		t.Fatal(err)
	}
	if progress.ScanID != "scan-1" || progress.Sequence != 7 || progress.Status != "partial" ||
		progress.Phase != "aggregation" || progress.Files != 11 || progress.Directories != 3 ||
		progress.DedupState != "capped" || progress.ErrorCount != 2 {
		t.Fatalf("progress event = %+v", progress)
	}
	if progress.Sizes != (contracts.SizeMeasures{
		LogicalBytes: 1000, AllocatedBytes: 2000,
		DeduplicatedLogicalBytes: 800, DeduplicatedAllocatedBytes: 1600,
	}) {
		t.Fatalf("progress sizes = %+v", progress.Sizes)
	}

	terminal, err := MapTerminalEvent(scan.Event{Kind: scan.EventKindTerminal, Snapshot: src})
	if err != nil {
		t.Fatal(err)
	}
	if terminal.Snapshot.ScanID != "scan-1" || terminal.Snapshot.Sequence != 7 {
		t.Fatalf("terminal event = %+v", terminal)
	}
}

func TestMapLargestFiles(t *testing.T) {
	mod := time.Date(2026, 12, 21, 10, 11, 12, 123456789, time.UTC)
	result, err := MapLargestFiles(analyzer.LargestFilesResult{
		Metric: analyzer.MetricAllocated,
		Files: []analyzer.File{
			{
				Path:               "/big",
				LogicalSizeBytes:   900,
				AllocatedSizeBytes: 4096,
				ModTime:            mod.UnixNano(),
				LinkCount:          2,
				Linked:             true,
				CountedInTotals:    true,
			},
			{
				Path:                     "/unavailable",
				LogicalSizeBytes:         100,
				AllocatedSizeUnavailable: true,
			},
		},
		NextCursor:                    "v1:1",
		MoreAvailable:                 true,
		Truncated:                     true,
		CandidateCapacity:             100,
		AllocatedSizeUnavailableFiles: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 2 {
		t.Fatalf("files = %+v", result.Files)
	}
	got := result.Files[0]
	if got.Path != "/big" || got.LogicalSizeBytes != 900 || got.AllocatedSizeBytes != 4096 ||
		got.ModTime != "2026-12-21T10:11:12.123456789Z" || got.LinkCount != 2 || !got.Linked ||
		!got.AllocatedSizeAvailable || !got.CountedInTotals {
		t.Fatalf("file mapping = %+v", got)
	}
	unavailable := result.Files[1]
	if unavailable.AllocatedSizeAvailable || unavailable.CountedInTotals {
		t.Fatalf("unavailable file mapping = %+v", unavailable)
	}
	if result.NextCursor != "v1:1" || !result.MoreAvailable || !result.Truncated ||
		result.Metric != "allocated" || result.CandidateCapacity != 100 || result.AllocatedSizeUnavailableFiles != 1 {
		t.Fatalf("result flags = %+v", result)
	}

	empty, err := MapLargestFiles(analyzer.LargestFilesResult{})
	if err != nil {
		t.Fatal(err)
	}
	if empty.Files == nil {
		t.Fatal("empty LargestFilesResult.Files must be non-nil")
	}
}

func validHistoryRecord() history.Record {
	started := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	return history.Record{
		ScanID:                     "scan-1",
		StartedAt:                  started,
		FinishedAt:                 started.Add(1500 * time.Millisecond),
		Duration:                   1500 * time.Millisecond,
		Status:                     scanmodel.StatusPartial,
		FilesScanned:               10,
		DirectoriesScanned:         2,
		LogicalSizeBytes:           123456,
		HardlinkAccountedSizeBytes: 654321,
		DedupState:                 scanmodel.DedupCapped,
		ErrorCounts: []scanmodel.ErrorClassCount{
			{Class: scanmodel.ErrClassPermissionDenied, Count: 1},
		},
	}
}

func TestMapHistoryRecordCopiesAllowlistWithoutInterpretingSize(t *testing.T) {
	rec := validHistoryRecord()
	dto, err := MapHistoryRecord(rec)
	if err != nil {
		t.Fatal(err)
	}
	if dto.ScanID != "scan-1" ||
		dto.Status != "partial" || dto.FilesScanned != 10 || dto.DirectoriesScanned != 2 ||
		dto.DedupState != "capped" || dto.DurationMilliseconds != 1500 {
		t.Fatalf("history scalar mapping = %+v", dto)
	}
	if dto.StartedAt != "2026-12-21T10:00:00Z" || dto.FinishedAt != "2026-12-21T10:00:01.5Z" {
		t.Fatalf("timestamps = %q / %q", dto.StartedAt, dto.FinishedAt)
	}
	if dto.LogicalSizeBytes != 123456 || dto.HardlinkAccountedSizeBytes != 654321 {
		t.Fatalf("size dimensions mapped = %d / %d", dto.LogicalSizeBytes, dto.HardlinkAccountedSizeBytes)
	}
	if len(dto.ErrorCounts) != 1 || dto.ErrorCounts[0].Class != "permission_denied" || dto.ErrorCounts[0].Count != 1 {
		t.Fatalf("error counts = %+v", dto.ErrorCounts)
	}

	rec.ErrorCounts[0].Count = 999
	if dto.ErrorCounts[0].Count != 1 {
		t.Fatal("history DTO aliased error count slice")
	}

	// Empty slices must serialize as arrays, not null.
	rec2 := validHistoryRecord()
	rec2.ErrorCounts = nil
	empty, err := MapHistoryRecord(rec2)
	if err != nil {
		t.Fatal(err)
	}
	if empty.ErrorCounts == nil {
		t.Fatalf("nil history slice: %+v", empty)
	}
	payload, err := json.Marshal(empty)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(payload), `"ErrorCounts":[]`) {
		t.Fatalf("empty history slice did not marshal as array: %s", payload)
	}
	for _, forbidden := range []string{
		"AnalyzedSizeBytes",
		"Categories",
		"CategoryID",
		"Extension",
		"FileName",
		"LargeFile",
		"Message",
		"Name",
		"Path",
		"SchemaVersion",
		"WarningCount",
	} {
		if strings.Contains(string(payload), `"`+forbidden+`"`) {
			t.Fatalf("history DTO contains forbidden field %q: %s", forbidden, payload)
		}
	}
}

func TestMapHistoryRecordPreservesOpaqueSizesAndDedupStatesIndependently(t *testing.T) {
	for _, sizes := range [][2]history.PersistedSizeBytes{{5, 900}, {900, 5}} {
		for _, state := range []scanmodel.DedupState{
			scanmodel.DedupExact,
			scanmodel.DedupCapped,
			scanmodel.DedupUnavailable,
			scanmodel.DedupUnsupported,
		} {
			rec := validHistoryRecord()
			rec.LogicalSizeBytes = sizes[0]
			rec.HardlinkAccountedSizeBytes = sizes[1]
			rec.DedupState = state
			dto, err := MapHistoryRecord(rec)
			if err != nil {
				t.Fatalf("MapHistoryRecord: %v", err)
			}
			if dto.LogicalSizeBytes != uint64(sizes[0]) ||
				dto.HardlinkAccountedSizeBytes != uint64(sizes[1]) ||
				dto.DedupState != string(state) {
				t.Fatalf("opaque history fields = %+v", dto)
			}
		}
	}
}

func TestMapHistoryRecordRejectsSentinelContent(t *testing.T) {
	sentinels := []string{
		"/home/alice/photos/secret.jpg",
		"quarterly-report.pdf",
		"private-folder",
		".tar.gz",
		"archive-2026.mkv",
		"open /secret/file: permission denied",
	}
	for _, sentinel := range sentinels {
		t.Run(sentinel, func(t *testing.T) {
			cases := []struct {
				name  string
				apply func(*history.Record)
			}{
				{"scan_id", func(r *history.Record) { r.ScanID = sentinel }},
				{"status", func(r *history.Record) { r.Status = scanmodel.Status(sentinel) }},
				{"dedup_state", func(r *history.Record) { r.DedupState = scanmodel.DedupState(sentinel) }},
				{"error_class", func(r *history.Record) {
					r.ErrorCounts[0].Class = scanmodel.ErrorClass(sentinel)
				}},
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					rec := validHistoryRecord()
					tc.apply(&rec)
					dto, err := MapHistoryRecord(rec)
					if !errors.Is(err, history.ErrInvalidRecord) {
						t.Fatalf("error = %v, want history.ErrInvalidRecord", err)
					}
					if !reflect.DeepEqual(dto, contracts.HistoryRecord{}) {
						t.Fatalf("rejected record produced DTO: %+v", dto)
					}
					if strings.Contains(fmt.Sprint(dto), sentinel) {
						t.Fatalf("sentinel escaped into DTO: %v", dto)
					}
				})
			}
		})
	}
}

func TestMapHistoryRecordRejectsInvalidDomainRecord(t *testing.T) {
	rec := validHistoryRecord()
	rec.StartedAt = rec.StartedAt.In(time.FixedZone("CET", 3600))
	if _, err := MapHistoryRecord(rec); !errors.Is(err, history.ErrInvalidRecord) {
		t.Fatalf("error = %v, want history.ErrInvalidRecord", err)
	}
}
