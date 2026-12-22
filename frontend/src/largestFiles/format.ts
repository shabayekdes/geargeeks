import type {
  LargestFileItem,
  LargestFilesResult,
} from "../../bindings/github.com/shabayekdes/geargeeks/internal/contracts/models";
import { extractErrorMessage } from "../scan/format";

export type LargestFilesMetric = "logical" | "allocated";

export const DEFAULT_LARGEST_FILES_METRIC: LargestFilesMetric = "logical";
export const DEFAULT_LARGEST_FILES_PAGE_SIZE = 25;

export interface SizeThresholdOption {
  label: string;
  bytes: number;
}

export const SIZE_THRESHOLD_OPTIONS: readonly SizeThresholdOption[] = [
  { label: "Any size", bytes: 0 },
  { label: "≥ 1 MiB", bytes: 1024 * 1024 },
  { label: "≥ 10 MiB", bytes: 10 * 1024 * 1024 },
  { label: "≥ 100 MiB", bytes: 100 * 1024 * 1024 },
  { label: "≥ 1 GiB", bytes: 1024 * 1024 * 1024 },
];

export interface NormalizedLargestFilesResult {
  ScanID: string;
  Status: string;
  Partial: boolean;
  Metric: LargestFilesMetric;
  Files: LargestFileItem[];
  NextCursor: string;
  MoreAvailable: boolean;
  Truncated: boolean;
  CandidateCapacity: number;
  AllocatedSizeUnavailableFiles: number;
}

export function normalizeLargestFilesMetric(raw: string | undefined): LargestFilesMetric {
  return raw === "allocated" ? "allocated" : "logical";
}

export function normalizeLargestFilesResult(
  raw: LargestFilesResult
): NormalizedLargestFilesResult {
  return {
    ScanID: raw.ScanID ?? "",
    Status: raw.Status ?? "",
    Partial: Boolean(raw.Partial),
    Metric: normalizeLargestFilesMetric(raw.Metric),
    Files: Array.isArray(raw.Files) ? raw.Files : [],
    NextCursor: raw.NextCursor ?? "",
    MoreAvailable: Boolean(raw.MoreAvailable),
    Truncated: Boolean(raw.Truncated),
    CandidateCapacity:
      typeof raw.CandidateCapacity === "number" && Number.isFinite(raw.CandidateCapacity)
        ? Math.max(0, Math.trunc(raw.CandidateCapacity))
        : 0,
    AllocatedSizeUnavailableFiles:
      typeof raw.AllocatedSizeUnavailableFiles === "number" &&
      Number.isFinite(raw.AllocatedSizeUnavailableFiles)
        ? Math.max(0, Math.trunc(raw.AllocatedSizeUnavailableFiles))
        : 0,
  };
}

export function formatLargestFilesMetricLabel(metric: LargestFilesMetric): string {
  return metric === "allocated" ? "Allocated Size" : "Logical Size";
}

export function formatModTimeUTC(iso: string): string {
  if (!iso) {
    return "—";
  }
  const ms = Date.parse(iso);
  if (Number.isNaN(ms)) {
    return "—";
  }
  return `${new Date(ms).toISOString().slice(0, 19).replace("T", " ")} UTC`;
}

export function formatLargestFilesError(err: unknown): string {
  const raw = extractErrorMessage(err);
  const lower = raw.toLowerCase();
  if (lower.includes("scan not found")) {
    return "This scan session is no longer retained in memory. Refresh scan status or start a new scan.";
  }
  if (lower.includes("invalid query cursor")) {
    return "Pagination cursor is no longer valid for this result set. Reload to start from the first page.";
  }
  if (lower.includes("invalid query limit")) {
    return "Requested page size exceeds the allowed query bound.";
  }
  if (lower.includes("invalid query metric")) {
    return "Requested ranking metric is not supported.";
  }
  return raw || "Unable to load largest files for this scan session.";
}
