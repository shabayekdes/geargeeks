package app

import (
	"time"

	"github.com/shabayekdes/geargeeks/internal/contracts"
	"github.com/shabayekdes/geargeeks/internal/storage/analyzer"
)

// MapDirectoryResult maps a bounded directory-index query result to its live
// Wails-facing DTO while enforcing JavaScript MAX_SAFE_INTEGER safety and
// non-nil slices.
func MapDirectoryResult(result analyzer.DirectoryResult) (contracts.DirectoryResult, error) {
	if err := checkDirectorySummarySafety(result.Directory); err != nil {
		return contracts.DirectoryResult{}, err
	}
	if err := checkSafe("TotalRetainedChildren", result.TotalRetainedChildren); err != nil {
		return contracts.DirectoryResult{}, err
	}
	for _, child := range result.Children {
		if err := checkDirectoryChildSafety(child); err != nil {
			return contracts.DirectoryResult{}, err
		}
	}

	ancestors := make([]contracts.DirectoryBreadcrumb, 0, len(result.Ancestors))
	for _, b := range result.Ancestors {
		ancestors = append(ancestors, contracts.DirectoryBreadcrumb{
			Name: b.Name,
			Path: b.Path,
		})
	}

	children := make([]contracts.DirectoryChildItem, 0, len(result.Children))
	for _, child := range result.Children {
		modTime := ""
		if child.ModTime != 0 {
			modTime = time.Unix(0, child.ModTime).UTC().Format(time.RFC3339Nano)
		}
		children = append(children, contracts.DirectoryChildItem{
			Name:                      child.Name,
			Path:                      child.Path,
			Kind:                      string(child.Kind),
			Navigable:                 child.Navigable,
			Sizes:                     mapSizeMeasures(child.Sizes),
			SizeKnown:                 child.SizeKnown,
			AllocatedSizeState:        string(child.AllocatedSizeState),
			AllocatedUnavailableFiles: child.AllocatedUnavailableFiles,
			ModTime:                   modTime,
			LinkCount:                 child.LinkCount,
			Linked:                    child.Linked,
			CountedInTotals:           child.CountedInTotals,
			SubtreeFiles:              child.SubtreeFiles,
			SubtreeDirectories:        child.SubtreeDirectories,
			Completeness:              string(child.Completeness),
			ErrorCount:                child.ErrorCount,
			ErrorClass:                string(child.ErrorClass),
			ErrorOp:                   string(child.ErrorOp),
		})
	}

	d := result.Directory
	return contracts.DirectoryResult{
		RootPath:   result.RootPath,
		DedupState: string(result.DedupState),
		Metric:     string(result.Metric),
		Directory: contracts.DirectorySummary{
			Path:                             d.Path,
			Name:                             d.Name,
			ParentPath:                       d.ParentPath,
			Depth:                            d.Depth,
			Sizes:                            mapSizeMeasures(d.Sizes),
			SubtreeFiles:                     d.SubtreeFiles,
			SubtreeDirectories:               d.SubtreeDirectories,
			DirectFiles:                      d.DirectFiles,
			DirectDirectories:                d.DirectDirectories,
			SubtreeSymlinks:                  d.SubtreeSymlinks,
			SubtreeOtherEntries:              d.SubtreeOtherEntries,
			AccessState:                      string(d.AccessState),
			SizeKnown:                        d.SizeKnown,
			Completeness:                     string(d.Completeness),
			AllocatedSizeState:               string(d.AllocatedSizeState),
			AllocatedUnavailableFiles:        d.AllocatedUnavailableFiles,
			DirectErrorCount:                 d.DirectErrorCount,
			SubtreeErrorCount:                d.SubtreeErrorCount,
			InaccessibleDirectoryCount:       d.InaccessibleDirectoryCount,
			EntryErrorClass:                  string(d.EntryErrorClass),
			EntryErrorOp:                     string(d.EntryErrorOp),
			SharedHardlinkRefs:               d.SharedHardlinkRefs,
			DuplicateHardlinkRefs:            d.DuplicateHardlinkRefs,
			IndexTruncated:                   d.IndexTruncated,
			OmittedSubdirectories:            d.OmittedSubdirectories,
			DirectChildrenTruncated:          d.DirectChildrenTruncated,
			OmittedDirectEntries:             d.OmittedDirectEntries,
			OmittedDirectLogicalBytes:        d.OmittedDirectLogicalBytes,
			OmittedDirectAllocatedBytes:      d.OmittedDirectAllocatedBytes,
			OmittedDirectDedupLogicalBytes:   d.OmittedDirectDedupLogicalBytes,
			OmittedDirectDedupAllocatedBytes: d.OmittedDirectDedupAllocatedBytes,
			OmittedDirectAllocUnavailable:    d.OmittedDirectAllocUnavailable,
			OmittedDirectErrors:              d.OmittedDirectErrors,
		},
		Ancestors:               ancestors,
		Children:                children,
		TotalRetainedChildren:   result.TotalRetainedChildren,
		NextCursor:              result.NextCursor,
		MoreAvailable:           result.MoreAvailable,
		DirectoryIndexTruncated: result.DirectoryIndexTruncated,
	}, nil
}

func checkDirectorySummarySafety(d analyzer.DirectorySummary) error {
	checks := []struct {
		name  string
		value uint64
	}{
		{"Directory.Depth", d.Depth},
		{"Directory.Sizes.LogicalBytes", d.Sizes.LogicalBytes},
		{"Directory.Sizes.AllocatedBytes", d.Sizes.AllocatedBytes},
		{"Directory.Sizes.DeduplicatedLogicalBytes", d.Sizes.DeduplicatedLogicalBytes},
		{"Directory.Sizes.DeduplicatedAllocatedBytes", d.Sizes.DeduplicatedAllocatedBytes},
		{"Directory.SubtreeFiles", d.SubtreeFiles},
		{"Directory.SubtreeDirectories", d.SubtreeDirectories},
		{"Directory.DirectFiles", d.DirectFiles},
		{"Directory.DirectDirectories", d.DirectDirectories},
		{"Directory.SubtreeSymlinks", d.SubtreeSymlinks},
		{"Directory.SubtreeOtherEntries", d.SubtreeOtherEntries},
		{"Directory.AllocatedUnavailableFiles", d.AllocatedUnavailableFiles},
		{"Directory.DirectErrorCount", d.DirectErrorCount},
		{"Directory.SubtreeErrorCount", d.SubtreeErrorCount},
		{"Directory.InaccessibleDirectoryCount", d.InaccessibleDirectoryCount},
		{"Directory.SharedHardlinkRefs", d.SharedHardlinkRefs},
		{"Directory.DuplicateHardlinkRefs", d.DuplicateHardlinkRefs},
		{"Directory.OmittedSubdirectories", d.OmittedSubdirectories},
		{"Directory.OmittedDirectEntries", d.OmittedDirectEntries},
		{"Directory.OmittedDirectLogicalBytes", d.OmittedDirectLogicalBytes},
		{"Directory.OmittedDirectAllocatedBytes", d.OmittedDirectAllocatedBytes},
		{"Directory.OmittedDirectDedupLogicalBytes", d.OmittedDirectDedupLogicalBytes},
		{"Directory.OmittedDirectDedupAllocatedBytes", d.OmittedDirectDedupAllocatedBytes},
		{"Directory.OmittedDirectAllocUnavailable", d.OmittedDirectAllocUnavailable},
		{"Directory.OmittedDirectErrors", d.OmittedDirectErrors},
	}
	for _, c := range checks {
		if err := checkSafe(c.name, c.value); err != nil {
			return err
		}
	}
	return nil
}

func checkDirectoryChildSafety(c analyzer.DirectoryChildItem) error {
	checks := []struct {
		name  string
		value uint64
	}{
		{"Child.Sizes.LogicalBytes", c.Sizes.LogicalBytes},
		{"Child.Sizes.AllocatedBytes", c.Sizes.AllocatedBytes},
		{"Child.Sizes.DeduplicatedLogicalBytes", c.Sizes.DeduplicatedLogicalBytes},
		{"Child.Sizes.DeduplicatedAllocatedBytes", c.Sizes.DeduplicatedAllocatedBytes},
		{"Child.AllocatedUnavailableFiles", c.AllocatedUnavailableFiles},
		{"Child.LinkCount", c.LinkCount},
		{"Child.SubtreeFiles", c.SubtreeFiles},
		{"Child.SubtreeDirectories", c.SubtreeDirectories},
		{"Child.ErrorCount", c.ErrorCount},
	}
	for _, check := range checks {
		if err := checkSafe(check.name, check.value); err != nil {
			return err
		}
	}
	return nil
}
