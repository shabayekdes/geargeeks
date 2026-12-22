import type {
  DirectoryBreadcrumb,
  DirectoryChildItem,
  DirectoryResult,
  DirectorySummary,
} from "../../bindings/github.com/shabayekdes/geargeeks/internal/contracts/models";
import {
  type LargestFilesMetric,
  normalizeLargestFilesMetric,
} from "../largestFiles/format";
import { extractErrorMessage } from "../scan/format";

export type DirectoryMetric = LargestFilesMetric;

export const DEFAULT_DIRECTORY_METRIC: DirectoryMetric = "logical";
export const DEFAULT_DIRECTORY_PAGE_SIZE = 50;

export interface NormalizedDirectoryResult {
  ScanID: string;
  RootPath: string;
  Status: string;
  Partial: boolean;
  DedupState: string;
  Metric: DirectoryMetric;
  Directory: DirectorySummary;
  Ancestors: DirectoryBreadcrumb[];
  Children: DirectoryChildItem[];
  TotalRetainedChildren: number;
  NextCursor: string;
  MoreAvailable: boolean;
  DirectoryIndexTruncated: boolean;
}

function safeCount(value: number | undefined): number {
  return typeof value === "number" && Number.isFinite(value)
    ? Math.max(0, Math.trunc(value))
    : 0;
}

export function normalizeDirectoryResult(raw: DirectoryResult): NormalizedDirectoryResult {
  const dir = raw.Directory;
  return {
    ScanID: raw.ScanID ?? "",
    RootPath: raw.RootPath ?? "",
    Status: raw.Status ?? "",
    Partial: Boolean(raw.Partial),
    DedupState: raw.DedupState || "exact",
    Metric: normalizeLargestFilesMetric(raw.Metric),
    Directory: {
      Path: dir?.Path ?? "",
      Name: dir?.Name ?? "",
      ParentPath: dir?.ParentPath ?? "",
      Depth: safeCount(dir?.Depth),
      Sizes: {
        LogicalBytes: safeCount(dir?.Sizes?.LogicalBytes),
        AllocatedBytes: safeCount(dir?.Sizes?.AllocatedBytes),
        DeduplicatedLogicalBytes: safeCount(dir?.Sizes?.DeduplicatedLogicalBytes),
        DeduplicatedAllocatedBytes: safeCount(dir?.Sizes?.DeduplicatedAllocatedBytes),
      },
      SubtreeFiles: safeCount(dir?.SubtreeFiles),
      SubtreeDirectories: safeCount(dir?.SubtreeDirectories),
      DirectFiles: safeCount(dir?.DirectFiles),
      DirectDirectories: safeCount(dir?.DirectDirectories),
      SubtreeSymlinks: safeCount(dir?.SubtreeSymlinks),
      SubtreeOtherEntries: safeCount(dir?.SubtreeOtherEntries),
      AccessState: dir?.AccessState || "accessible",
      SizeKnown: Boolean(dir?.SizeKnown),
      Completeness: dir?.Completeness || "complete",
      AllocatedSizeState: dir?.AllocatedSizeState || "available",
      AllocatedUnavailableFiles: safeCount(dir?.AllocatedUnavailableFiles),
      DirectErrorCount: safeCount(dir?.DirectErrorCount),
      SubtreeErrorCount: safeCount(dir?.SubtreeErrorCount),
      InaccessibleDirectoryCount: safeCount(dir?.InaccessibleDirectoryCount),
      EntryErrorClass: dir?.EntryErrorClass ?? "",
      EntryErrorOp: dir?.EntryErrorOp ?? "",
      SharedHardlinkRefs: safeCount(dir?.SharedHardlinkRefs),
      DuplicateHardlinkRefs: safeCount(dir?.DuplicateHardlinkRefs),
      IndexTruncated: Boolean(dir?.IndexTruncated),
      OmittedSubdirectories: safeCount(dir?.OmittedSubdirectories),
      DirectChildrenTruncated: Boolean(dir?.DirectChildrenTruncated),
      OmittedDirectEntries: safeCount(dir?.OmittedDirectEntries),
      OmittedDirectLogicalBytes: safeCount(dir?.OmittedDirectLogicalBytes),
      OmittedDirectAllocatedBytes: safeCount(dir?.OmittedDirectAllocatedBytes),
      OmittedDirectDedupLogicalBytes: safeCount(dir?.OmittedDirectDedupLogicalBytes),
      OmittedDirectDedupAllocatedBytes: safeCount(dir?.OmittedDirectDedupAllocatedBytes),
      OmittedDirectAllocUnavailable: safeCount(dir?.OmittedDirectAllocUnavailable),
      OmittedDirectErrors: safeCount(dir?.OmittedDirectErrors),
    },
    Ancestors: Array.isArray(raw.Ancestors) ? raw.Ancestors : [],
    Children: Array.isArray(raw.Children) ? raw.Children : [],
    TotalRetainedChildren: safeCount(raw.TotalRetainedChildren),
    NextCursor: raw.NextCursor ?? "",
    MoreAvailable: Boolean(raw.MoreAvailable),
    DirectoryIndexTruncated: Boolean(raw.DirectoryIndexTruncated),
  };
}

export function formatCompletenessLabel(completeness: string): string {
  switch (completeness) {
    case "complete":
      return "Complete";
    case "lower_bound":
      return "Lower Bound";
    case "unreadable":
      return "Unreadable";
    default:
      return "—";
  }
}

export function formatChildKindLabel(kind: string): string {
  switch (kind) {
    case "directory":
      return "Dir";
    case "regular":
      return "File";
    case "symlink":
      return "Symlink";
    case "other":
      return "Other";
    case "error":
      return "Error";
    default:
      return kind || "Entry";
  }
}

export function formatDirectoryError(err: unknown): string {
  const raw = extractErrorMessage(err);
  const lower = raw.toLowerCase();
  if (lower.includes("directory index unavailable")) {
    return "Directory tree details are only retained for the active scan and the most recent completed scan to keep memory bounded. Start a new scan to explore this tree.";
  }
  if (lower.includes("scan not found")) {
    return "This scan session is no longer retained in memory. Refresh scan status or start a new scan.";
  }
  if (lower.includes("directory not found")) {
    return "The requested directory is not indexed in this scan session (it may be outside the scan root or beyond the directory index cap).";
  }
  if (lower.includes("invalid directory path")) {
    return "The requested directory path is not a valid canonical Linux path.";
  }
  if (lower.includes("invalid query cursor")) {
    return "Pagination cursor is no longer valid for this directory view. Refresh to start from the first page.";
  }
  if (lower.includes("invalid query limit")) {
    return "Requested page size exceeds the allowed query bound.";
  }
  if (lower.includes("invalid query metric")) {
    return "Requested ranking metric is not supported.";
  }
  return raw || "Unable to load directory insights for this scan session.";
}
