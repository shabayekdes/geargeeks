// Package app is the composition root. In Phase 1 it contains only pure DTO
// mapping; no Wails runtime or platform dependency is introduced.
package app

import (
	"errors"
	"fmt"
	"time"

	"github.com/shabayekdes/geargeeks/internal/contracts"
	"github.com/shabayekdes/geargeeks/internal/history"
	"github.com/shabayekdes/geargeeks/internal/storage/analyzer"
	"github.com/shabayekdes/geargeeks/internal/storage/scan"
	"github.com/shabayekdes/geargeeks/internal/storage/scanmodel"
)

// ErrUnsafeInteger reports a wire value that cannot be represented exactly by
// JavaScript's IEEE-754 number type.
var ErrUnsafeInteger = errors.New("contracts: value exceeds JavaScript MAX_SAFE_INTEGER")

// MapScanSnapshot maps a domain snapshot to its live Wails-facing DTO.
func MapScanSnapshot(snapshot scanmodel.Snapshot) (contracts.ScanSnapshot, error) {
	if err := checkSnapshotSafety(snapshot); err != nil {
		return contracts.ScanSnapshot{}, err
	}
	dto := contracts.ScanSnapshot{
		ScanID:      snapshot.ScanID,
		Status:      string(snapshot.Status),
		Phase:       string(snapshot.Phase),
		Sequence:    snapshot.Sequence,
		Files:       snapshot.Aggregate.Files,
		Directories: snapshot.Aggregate.Directories,
		Sizes:       mapSizeMeasures(snapshot.Aggregate.Sizes),
		DedupState:  string(snapshot.Aggregate.DedupState),
		Errors: contracts.ScanErrorSummary{
			Total:          snapshot.Errors.Total,
			ByClass:        make([]contracts.ErrorClassCount, 0, len(snapshot.Errors.ByClass)),
			Samples:        make([]contracts.ScanErrorSample, 0, len(snapshot.Errors.Samples)),
			SamplesDropped: snapshot.Errors.SamplesDropped,
		},
	}
	for _, count := range snapshot.Errors.ByClass {
		dto.Errors.ByClass = append(dto.Errors.ByClass, contracts.ErrorClassCount{
			Class: string(count.Class),
			Count: count.Count,
		})
	}
	for _, sample := range snapshot.Errors.Samples {
		dto.Errors.Samples = append(dto.Errors.Samples, contracts.ScanErrorSample{
			Class:   string(sample.Class),
			Op:      string(sample.Op),
			Path:    sample.Path,
			Message: sample.Message,
		})
	}
	return dto, nil
}

// MapProgressEvent maps a scan progress event to its coalescible DTO.
func MapProgressEvent(event scan.Event) (contracts.ScanProgressEvent, error) {
	if err := checkSnapshotSafety(event.Snapshot); err != nil {
		return contracts.ScanProgressEvent{}, err
	}
	snapshot := event.Snapshot
	return contracts.ScanProgressEvent{
		ScanID:      snapshot.ScanID,
		Sequence:    snapshot.Sequence,
		Status:      string(snapshot.Status),
		Phase:       string(snapshot.Phase),
		Files:       snapshot.Aggregate.Files,
		Directories: snapshot.Aggregate.Directories,
		Sizes:       mapSizeMeasures(snapshot.Aggregate.Sizes),
		DedupState:  string(snapshot.Aggregate.DedupState),
		ErrorCount:  snapshot.Errors.Total,
	}, nil
}

// MapTerminalEvent maps a scan terminal event to its immutable DTO payload.
func MapTerminalEvent(event scan.Event) (contracts.ScanTerminalEvent, error) {
	snapshot, err := MapScanSnapshot(event.Snapshot)
	if err != nil {
		return contracts.ScanTerminalEvent{}, err
	}
	return contracts.ScanTerminalEvent{Snapshot: snapshot}, nil
}

// MapLargestFiles maps a bounded analyzer query result to its live DTO.
func MapLargestFiles(result analyzer.LargestFilesResult) (contracts.LargestFilesResult, error) {
	for _, file := range result.Files {
		if err := checkSafe("LogicalSizeBytes", file.LogicalSizeBytes); err != nil {
			return contracts.LargestFilesResult{}, err
		}
		if err := checkSafe("AllocatedSizeBytes", file.AllocatedSizeBytes); err != nil {
			return contracts.LargestFilesResult{}, err
		}
		if err := checkSafe("LinkCount", file.LinkCount); err != nil {
			return contracts.LargestFilesResult{}, err
		}
	}
	if err := checkSafe("AllocatedSizeUnavailableFiles", result.AllocatedSizeUnavailableFiles); err != nil {
		return contracts.LargestFilesResult{}, err
	}
	if result.CandidateCapacity < 0 {
		return contracts.LargestFilesResult{}, ErrUnsafeInteger
	}
	if err := checkSafe("CandidateCapacity", uint64(result.CandidateCapacity)); err != nil {
		return contracts.LargestFilesResult{}, err
	}
	dto := contracts.LargestFilesResult{
		Metric:                        string(result.Metric),
		Files:                         make([]contracts.LargestFileItem, 0, len(result.Files)),
		NextCursor:                    result.NextCursor,
		MoreAvailable:                 result.MoreAvailable,
		Truncated:                     result.Truncated,
		CandidateCapacity:             result.CandidateCapacity,
		AllocatedSizeUnavailableFiles: result.AllocatedSizeUnavailableFiles,
	}
	for _, file := range result.Files {
		dto.Files = append(dto.Files, contracts.LargestFileItem{
			Path:                   file.Path,
			LogicalSizeBytes:       file.LogicalSizeBytes,
			AllocatedSizeBytes:     file.AllocatedSizeBytes,
			AllocatedSizeAvailable: !file.AllocatedSizeUnavailable,
			ModTime:                time.Unix(0, file.ModTime).UTC().Format(time.RFC3339Nano),
			LinkCount:              file.LinkCount,
			Linked:                 file.Linked,
			CountedInTotals:        file.CountedInTotals,
		})
	}
	return dto, nil
}

// MapHistoryRecord maps the allowlisted domain history record to its separate
// redacted DTO. It copies both approved size dimensions and the deduplication
// state without interpreting unresolved size semantics.
func MapHistoryRecord(record history.Record) (contracts.HistoryRecord, error) {
	if err := record.Validate(); err != nil {
		return contracts.HistoryRecord{}, err
	}
	durationMs := uint64(record.Duration.Milliseconds())
	if err := checkSafe("DurationMilliseconds", durationMs); err != nil {
		return contracts.HistoryRecord{}, err
	}
	if err := checkSafe("FilesScanned", record.FilesScanned); err != nil {
		return contracts.HistoryRecord{}, err
	}
	if err := checkSafe("DirectoriesScanned", record.DirectoriesScanned); err != nil {
		return contracts.HistoryRecord{}, err
	}
	logicalSize := uint64(record.LogicalSizeBytes)
	if err := checkSafe("LogicalSizeBytes", logicalSize); err != nil {
		return contracts.HistoryRecord{}, err
	}
	hardlinkAccountedSize := uint64(record.HardlinkAccountedSizeBytes)
	if err := checkSafe("HardlinkAccountedSizeBytes", hardlinkAccountedSize); err != nil {
		return contracts.HistoryRecord{}, err
	}
	for _, errorCount := range record.ErrorCounts {
		if err := checkSafe("ErrorCount.Count", errorCount.Count); err != nil {
			return contracts.HistoryRecord{}, err
		}
	}

	dto := contracts.HistoryRecord{
		ScanID:                     record.ScanID,
		StartedAt:                  record.StartedAt.UTC().Format(time.RFC3339Nano),
		FinishedAt:                 record.FinishedAt.UTC().Format(time.RFC3339Nano),
		DurationMilliseconds:       durationMs,
		Status:                     string(record.Status),
		FilesScanned:               record.FilesScanned,
		DirectoriesScanned:         record.DirectoriesScanned,
		LogicalSizeBytes:           logicalSize,
		HardlinkAccountedSizeBytes: hardlinkAccountedSize,
		DedupState:                 string(record.DedupState),
		ErrorCounts:                make([]contracts.ErrorClassCount, 0, len(record.ErrorCounts)),
	}
	for _, errorCount := range record.ErrorCounts {
		dto.ErrorCounts = append(dto.ErrorCounts, contracts.ErrorClassCount{
			Class: string(errorCount.Class),
			Count: errorCount.Count,
		})
	}
	return dto, nil
}

func mapSizeMeasures(sizes scanmodel.SizeMeasures) contracts.SizeMeasures {
	return contracts.SizeMeasures{
		LogicalBytes:               sizes.LogicalBytes,
		AllocatedBytes:             sizes.AllocatedBytes,
		DeduplicatedLogicalBytes:   sizes.DeduplicatedLogicalBytes,
		DeduplicatedAllocatedBytes: sizes.DeduplicatedAllocatedBytes,
	}
}

func checkSnapshotSafety(snapshot scanmodel.Snapshot) error {
	checks := []struct {
		name  string
		value uint64
	}{
		{"Sequence", snapshot.Sequence},
		{"Files", snapshot.Aggregate.Files},
		{"Directories", snapshot.Aggregate.Directories},
		{"LogicalBytes", snapshot.Aggregate.Sizes.LogicalBytes},
		{"AllocatedBytes", snapshot.Aggregate.Sizes.AllocatedBytes},
		{"DeduplicatedLogicalBytes", snapshot.Aggregate.Sizes.DeduplicatedLogicalBytes},
		{"DeduplicatedAllocatedBytes", snapshot.Aggregate.Sizes.DeduplicatedAllocatedBytes},
		{"Errors.Total", snapshot.Errors.Total},
		{"Errors.SamplesDropped", snapshot.Errors.SamplesDropped},
	}
	for _, check := range checks {
		if err := checkSafe(check.name, check.value); err != nil {
			return err
		}
	}
	for _, count := range snapshot.Errors.ByClass {
		if err := checkSafe("Errors.ByClass.Count", count.Count); err != nil {
			return err
		}
	}
	return nil
}

func checkSafe(name string, value uint64) error {
	if value > contracts.MaxSafeInteger {
		return fmt.Errorf("%w: %s=%d", ErrUnsafeInteger, name, value)
	}
	return nil
}
