import { describe, expect, it } from "vitest";
import {
  formatLargestFilesError,
  formatLargestFilesMetricLabel,
  formatModTimeUTC,
  normalizeLargestFilesMetric,
  normalizeLargestFilesResult,
} from "./format";

describe("largestFiles/format", () => {
  it("normalizes metrics and falls back to provisional logical default", () => {
    expect(normalizeLargestFilesMetric("allocated")).toBe("allocated");
    expect(normalizeLargestFilesMetric("logical")).toBe("logical");
    expect(normalizeLargestFilesMetric("")).toBe("logical");
    expect(normalizeLargestFilesMetric("unknown")).toBe("logical");
    expect(formatLargestFilesMetricLabel("logical")).toBe("Logical Size");
    expect(formatLargestFilesMetricLabel("allocated")).toBe("Allocated Size");
  });

  it("normalizes null Files slice and numeric bounds safely", () => {
    const normalized = normalizeLargestFilesResult({
      ScanID: "scan-1",
      Status: "partial",
      Partial: true,
      Metric: "allocated",
      Files: null,
      NextCursor: "",
      MoreAvailable: false,
      Truncated: true,
      CandidateCapacity: 100,
      AllocatedSizeUnavailableFiles: 3,
    });
    expect(normalized.Files).toEqual([]);
    expect(normalized.Metric).toBe("allocated");
    expect(normalized.Partial).toBe(true);
    expect(normalized.Truncated).toBe(true);
    expect(normalized.CandidateCapacity).toBe(100);
    expect(normalized.AllocatedSizeUnavailableFiles).toBe(3);
  });

  it("formats RFC3339 timestamps deterministically in UTC and rejects invalid dates", () => {
    expect(formatModTimeUTC("2026-12-22T15:04:05.123456789Z")).toBe("2026-12-22 15:04:05 UTC");
    expect(formatModTimeUTC("")).toBe("—");
    expect(formatModTimeUTC("not-a-timestamp")).toBe("—");
  });

  it("maps scanner/analyzer RPC errors into concise user-safe messages", () => {
    expect(formatLargestFilesError(new Error("scan: scan not found"))).toContain(
      "no longer retained in memory"
    );
    expect(formatLargestFilesError({ message: "analyzer: invalid query cursor" })).toContain(
      "Pagination cursor is no longer valid"
    );
    expect(formatLargestFilesError(new Error("analyzer: invalid query limit"))).toContain(
      "exceeds the allowed query bound"
    );
    expect(formatLargestFilesError(new Error("analyzer: invalid query metric"))).toContain(
      "not supported"
    );
    expect(formatLargestFilesError("")).toContain("Unable to load largest files");
  });
});
