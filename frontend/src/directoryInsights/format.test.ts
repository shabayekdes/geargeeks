import { describe, expect, it } from "vitest";
import {
  formatChildKindLabel,
  formatCompletenessLabel,
  formatDirectoryError,
  normalizeDirectoryResult,
} from "./format";

describe("directoryInsights/format", () => {
  it("normalizes null slices and defaults safely", () => {
    const normalized = normalizeDirectoryResult({
      ScanID: "scan-1",
      RootPath: "/data",
      Status: "partial",
      Partial: true,
      DedupState: "capped",
      Metric: "allocated",
      Directory: {
        Path: "/data",
        Name: "/data",
        ParentPath: "",
        Depth: 0,
        Sizes: {
          LogicalBytes: 100,
          AllocatedBytes: 4096,
          DeduplicatedLogicalBytes: 100,
          DeduplicatedAllocatedBytes: 4096,
        },
        SubtreeFiles: 1,
        SubtreeDirectories: 0,
        DirectFiles: 1,
        DirectDirectories: 0,
        SubtreeSymlinks: 0,
        SubtreeOtherEntries: 0,
        AccessState: "accessible",
        SizeKnown: true,
        Completeness: "lower_bound",
        AllocatedSizeState: "available",
        AllocatedUnavailableFiles: 0,
        DirectErrorCount: 0,
        SubtreeErrorCount: 1,
        InaccessibleDirectoryCount: 0,
        EntryErrorClass: "",
        EntryErrorOp: "",
        SharedHardlinkRefs: 0,
        DuplicateHardlinkRefs: 0,
        IndexTruncated: false,
        OmittedSubdirectories: 0,
        DirectChildrenTruncated: false,
        OmittedDirectEntries: 0,
        OmittedDirectLogicalBytes: 0,
        OmittedDirectAllocatedBytes: 0,
        OmittedDirectDedupLogicalBytes: 0,
        OmittedDirectDedupAllocatedBytes: 0,
        OmittedDirectAllocUnavailable: 0,
        OmittedDirectErrors: 0,
      },
      Ancestors: null,
      Children: null,
      TotalRetainedChildren: 0,
      NextCursor: "",
      MoreAvailable: false,
      DirectoryIndexTruncated: false,
    });

    expect(normalized.Ancestors).toEqual([]);
    expect(normalized.Children).toEqual([]);
    expect(normalized.Metric).toBe("allocated");
    expect(normalized.Partial).toBe(true);
    expect(formatCompletenessLabel("complete")).toBe("Complete");
    expect(formatCompletenessLabel("lower_bound")).toBe("Lower Bound");
    expect(formatCompletenessLabel("unreadable")).toBe("Unreadable");
    expect(formatChildKindLabel("directory")).toBe("Dir");
    expect(formatChildKindLabel("regular")).toBe("File");
    expect(formatChildKindLabel("symlink")).toBe("Symlink");
    expect(formatChildKindLabel("error")).toBe("Error");
  });

  it("maps directory RPC errors into clear user-safe messages", () => {
    expect(formatDirectoryError(new Error("analyzer: directory index unavailable"))).toContain(
      "most recent completed scan"
    );
    expect(formatDirectoryError(new Error("scan: scan not found"))).toContain(
      "no longer retained in memory"
    );
    expect(formatDirectoryError(new Error("analyzer: directory not found"))).toContain(
      "not indexed in this scan session"
    );
    expect(formatDirectoryError(new Error("analyzer: invalid directory path"))).toContain(
      "not a valid canonical Linux path"
    );
    expect(formatDirectoryError(new Error("analyzer: invalid query cursor"))).toContain(
      "Pagination cursor is no longer valid"
    );
  });
});
