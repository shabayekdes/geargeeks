import { describe, expect, it } from "vitest";
import type {
  ScanProgressEvent,
  ScanSnapshot,
  ScanTerminalEvent,
} from "../../bindings/github.com/shabayekdes/geargeeks/internal/contracts/models";
import {
  formatActionError,
  formatBytes,
  formatCount,
  formatDedupInfo,
  formatExactBytes,
  isScanNotFoundError,
  validateRootPathInput,
} from "./format";
import {
  MAX_COMPLETED_SCAN_IDS,
  applyAuthoritativeSnapshot,
  applyProgressEvent,
  applyTerminalEvent,
  emptySnapshot,
  recordCompletedScanID,
} from "./state";

function snap(overrides: Partial<ScanSnapshot> = {}): ScanSnapshot {
  return {
    ...emptySnapshot(),
    ...overrides,
  };
}

describe("scan formatting utilities", () => {
  it("formats binary bytes, exact bytes, and large counters consistently", () => {
    expect(formatBytes(0)).toBe("0 B");
    expect(formatBytes(-5)).toBe("0 B");
    expect(formatBytes(512)).toBe("512 B");
    expect(formatBytes(1024)).toBe("1.00 KiB");
    expect(formatBytes(15 * 1024 * 1024)).toBe("15.0 MiB");
    expect(formatBytes(250 * 1024 * 1024 * 1024)).toBe("250 GiB");
    expect(formatExactBytes(1)).toBe("1 byte");
    expect(formatExactBytes(8192)).toBe("8,192 bytes");
    expect(formatCount(1_234_567)).toBe("1,234,567");
  });

  it("describes dedup states accurately and enforces absolute Linux root path validation (F-06)", () => {
    expect(formatDedupInfo("exact").degraded).toBe(false);
    expect(formatDedupInfo("capped").degraded).toBe(true);
    expect(formatDedupInfo("unavailable").degraded).toBe(true);
    expect(formatDedupInfo("unsupported").degraded).toBe(true);

    expect(validateRootPathInput("")).toContain("starting with '/'");
    expect(validateRootPathInput("   ")).toContain("starting with '/'");
    expect(validateRootPathInput("projects")).toContain("starting with '/'");
    expect(validateRootPathInput("./relative")).toContain("starting with '/'");
    expect(validateRootPathInput("~/projects")).toContain("starting with '/'");
    expect(validateRootPathInput("/tmp/bad\0path")).toContain("NUL");
    expect(validateRootPathInput("/")).toBeNull();
    expect(validateRootPathInput("/home/user/projects")).toBeNull();
    expect(validateRootPathInput("  /var/log  ")).toBeNull();
  });

  it("translates known backend errors and extracts plain { message } RPC objects (F-08)", () => {
    expect(formatActionError(new Error("scan: another scan is active"))).toContain(
      "already running"
    );
    expect(formatActionError(new Error("app: invalid scan root path"))).toContain(
      "starting with '/'"
    );
    expect(formatActionError(new Error("scan: scan not found"))).toContain(
      "no longer available"
    );
    expect(formatActionError({ message: "custom RPC bridge fault" })).toBe(
      "custom RPC bridge fault"
    );
    expect(isScanNotFoundError({ message: "scan: scan not found" })).toBe(true);
    expect(isScanNotFoundError({ message: "transport timeout" })).toBe(false);
  });
});

describe("scan state reducer invariants", () => {
  it("preserves reference identity on stale or duplicate progress events to prevent extra rerenders", () => {
    const current = snap({
      ScanID: "scan-1",
      Status: "running",
      Phase: "analysis",
      Sequence: 5,
      Files: 10,
    });

    const stale: ScanProgressEvent = {
      ScanID: "scan-1",
      Sequence: 4,
      Status: "running",
      Phase: "analysis",
      Files: 2,
      Directories: 1,
      Sizes: current.Sizes,
      DedupState: "exact",
      ErrorCount: 0,
    };
    expect(applyProgressEvent(current, stale)).toBe(current);

    const dup: ScanProgressEvent = { ...stale, Sequence: 5 };
    expect(applyProgressEvent(current, dup)).toBe(current);
  });

  it("does not inherit previous scan Errors or DedupState when accepting progress for a new ScanID (F-01)", () => {
    const prevPartial = snap({
      ScanID: "scan-1",
      Status: "partial",
      Phase: "finalized",
      Sequence: 10,
      Files: 50,
      Directories: 5,
      DedupState: "capped",
      Errors: {
        Total: 4,
        ByClass: [{ Class: "permission_denied", Count: 4 }],
        Samples: [
          {
            Class: "permission_denied",
            Op: "open_dir",
            Path: "/dirA/secret",
            Message: "permission denied",
          },
        ],
        SamplesDropped: 3,
      },
    });

    const nextProgress: ScanProgressEvent = {
      ScanID: "scan-2",
      Sequence: 1,
      Status: "running",
      Phase: "discovery",
      Files: 0,
      Directories: 0,
      Sizes: {
        LogicalBytes: 0,
        AllocatedBytes: 0,
        DeduplicatedLogicalBytes: 0,
        DeduplicatedAllocatedBytes: 0,
      },
      DedupState: "",
      ErrorCount: 0,
    };

    const next = applyProgressEvent(prevPartial, nextProgress, new Set(["scan-1"]));
    expect(next.ScanID).toBe("scan-2");
    expect(next.DedupState).toBe("exact");
    expect(next.Errors).toEqual({
      Total: 0,
      ByClass: [],
      Samples: [],
      SamplesDropped: 0,
    });
  });

  it("isolates active scan from foreign progress and foreign terminal events", () => {
    const active = snap({
      ScanID: "scan-2",
      Status: "running",
      Phase: "analysis",
      Sequence: 3,
    });

    const foreignProgress: ScanProgressEvent = {
      ScanID: "scan-1",
      Sequence: 99,
      Status: "running",
      Phase: "analysis",
      Files: 999,
      Directories: 99,
      Sizes: active.Sizes,
      DedupState: "exact",
      ErrorCount: 0,
    };
    expect(applyProgressEvent(active, foreignProgress)).toBe(active);

    const foreignTerminal: ScanTerminalEvent = {
      Snapshot: snap({
        ScanID: "scan-1",
        Status: "complete",
        Phase: "finalized",
        Sequence: 100,
      }),
    };
    expect(applyTerminalEvent(active, foreignTerminal)).toBe(active);
  });

  it("rejects delayed/replayed terminal events from older completed scans when current scan is terminal (F-02)", () => {
    const completed = new Set<string>(["scan-1", "scan-2"]);
    const currentTerminal = snap({
      ScanID: "scan-2",
      Status: "complete",
      Phase: "finalized",
      Sequence: 8,
      Files: 120,
    });

    const replayedScan1: ScanTerminalEvent = {
      Snapshot: snap({
        ScanID: "scan-1",
        Status: "partial",
        Phase: "finalized",
        Sequence: 15,
        Files: 5,
      }),
    };

    expect(applyTerminalEvent(currentTerminal, replayedScan1, completed)).toBe(currentTerminal);
  });

  it("accepts richer authoritative diagnostics at equal sequence without discarding ByClass, SamplesDropped, DedupState, or Sizes (F-04)", () => {
    const fromProgress = snap({
      ScanID: "scan-4",
      Status: "running",
      Phase: "analysis",
      Sequence: 4,
      Files: 10,
      Directories: 2,
      DedupState: "exact",
      Sizes: {
        LogicalBytes: 1000,
        AllocatedBytes: 4096,
        DeduplicatedLogicalBytes: 1000,
        DeduplicatedAllocatedBytes: 4096,
      },
      Errors: {
        Total: 2,
        ByClass: [],
        Samples: [],
        SamplesDropped: 0,
      },
    });

    const authoritative = snap({
      ScanID: "scan-4",
      Status: "running",
      Phase: "analysis",
      Sequence: 4,
      Files: 10,
      Directories: 2,
      DedupState: "capped",
      Sizes: {
        LogicalBytes: 1000,
        AllocatedBytes: 4096,
        DeduplicatedLogicalBytes: 800,
        DeduplicatedAllocatedBytes: 4096,
      },
      Errors: {
        Total: 2,
        ByClass: [{ Class: "io", Count: 2 }],
        Samples: [],
        SamplesDropped: 2,
      },
    });

    const updated = applyAuthoritativeSnapshot(fromProgress, authoritative);
    expect(updated).not.toBe(fromProgress);
    expect(updated.Errors.ByClass).toEqual([{ Class: "io", Count: 2 }]);
    expect(updated.Errors.SamplesDropped).toBe(2);
    expect(updated.DedupState).toBe("capped");
    expect(updated.Sizes.DeduplicatedLogicalBytes).toBe(800);

    // Identical follow-up snapshot preserves reference identity.
    expect(applyAuthoritativeSnapshot(updated, authoritative)).toBe(updated);
  });

  it("keeps terminal snapshots immutable against late progress or lower-sequence authoritative polls", () => {
    const terminal = snap({
      ScanID: "scan-3",
      Status: "complete",
      Phase: "finalized",
      Sequence: 12,
      Files: 40,
    });

    const lateProgress: ScanProgressEvent = {
      ScanID: "scan-3",
      Sequence: 15,
      Status: "running",
      Phase: "analysis",
      Files: 10,
      Directories: 2,
      Sizes: terminal.Sizes,
      DedupState: "exact",
      ErrorCount: 0,
    };
    expect(applyProgressEvent(terminal, lateProgress)).toBe(terminal);

    const regressed = snap({
      ScanID: "scan-3",
      Status: "running",
      Phase: "analysis",
      Sequence: 11,
      Files: 10,
    });
    expect(applyAuthoritativeSnapshot(terminal, regressed)).toBe(terminal);
  });

  it("bounds completedScanIDs retention with FIFO eviction (F-07)", () => {
    const completed = new Set<string>();
    const total = MAX_COMPLETED_SCAN_IDS + 12;
    for (let i = 1; i <= total; i++) {
      recordCompletedScanID(completed, `scan-${i}`);
    }
    expect(completed.size).toBe(MAX_COMPLETED_SCAN_IDS);
    expect(completed.has("scan-1")).toBe(false);
    expect(completed.has("scan-12")).toBe(false);
    expect(completed.has("scan-13")).toBe(true);
    expect(completed.has(`scan-${total}`)).toBe(true);
  });
});
