import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { StrictMode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ScanProgress, ScanTerminal } from "../bindings/events";
import * as DirectoryInsightsService from "../bindings/github.com/shabayekdes/geargeeks/internal/app/directoryinsightsservice";
import * as LargestFilesService from "../bindings/github.com/shabayekdes/geargeeks/internal/app/largestfilesservice";
import * as ScanService from "../bindings/github.com/shabayekdes/geargeeks/internal/app/scanservice";
import * as VolumeService from "../bindings/github.com/shabayekdes/geargeeks/internal/app/volumeservice";
import type {
  DirectoryChildItem,
  DirectoryQuery,
  DirectoryResult,
  DirectorySummary,
  LargestFileItem,
  LargestFilesQuery,
  LargestFilesResult,
  ScanProgressEvent,
  ScanSnapshot,
  ScanTerminalEvent,
  VolumeInfo,
  VolumeOverview,
} from "../bindings/github.com/shabayekdes/geargeeks/internal/contracts/models";

type EventCallback = (event: { name: string; data: unknown }) => void;

const LIST_VOLUMES_METHOD_ID = 1595745115;
const QUERY_LARGEST_FILES_METHOD_ID = 251469120;
const QUERY_DIRECTORY_METHOD_ID = 4180363461;

const listeners = new Map<string, Set<EventCallback>>();
const callByIDMock = vi.fn();
const listVolumesMock = vi.fn();
const queryLargestFilesMock = vi.fn();
const queryDirectoryMock = vi.fn();

vi.mock("@wailsio/runtime", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@wailsio/runtime")>();
  return {
    ...actual,
    Call: {
      ...actual.Call,
      ByID: (...args: unknown[]) => {
        if (args[0] === LIST_VOLUMES_METHOD_ID) {
          return listVolumesMock(...args);
        }
        if (args[0] === QUERY_LARGEST_FILES_METHOD_ID) {
          return queryLargestFilesMock(...args);
        }
        if (args[0] === QUERY_DIRECTORY_METHOD_ID) {
          return queryDirectoryMock(...args);
        }
        return callByIDMock(...args);
      },
    },
    Events: {
      ...actual.Events,
      On: (name: string, cb: EventCallback) => {
        let bucket = listeners.get(name);
        if (!bucket) {
          bucket = new Set();
          listeners.set(name, bucket);
        }
        bucket.add(cb);
        return () => {
          bucket?.delete(cb);
        };
      },
    },
  };
});

import App from "./App";
import { DirectoryInsightsSection } from "./components/DirectoryInsightsSection";
import { LargestFilesSection } from "./components/LargestFilesSection";
import { useDirectoryInsights } from "./directoryInsights/useDirectoryInsights";
import { useLargestFiles } from "./largestFiles/useLargestFiles";

function emitRuntimeEvent(name: string, data: unknown) {
  const bucket = listeners.get(name);
  if (!bucket) {
    return;
  }
  for (const cb of bucket) {
    cb({ name, data });
  }
}

function makeSnapshot(overrides: Partial<ScanSnapshot> = {}): ScanSnapshot {
  return {
    ScanID: "",
    Status: "idle",
    Phase: "",
    Sequence: 0,
    Files: 0,
    Directories: 0,
    Sizes: {
      LogicalBytes: 0,
      AllocatedBytes: 0,
      DeduplicatedLogicalBytes: 0,
      DeduplicatedAllocatedBytes: 0,
    },
    DedupState: "exact",
    Errors: {
      Total: 0,
      ByClass: [],
      Samples: [],
      SamplesDropped: 0,
    },
    ...overrides,
  };
}

function makeVolumeOverview(overrides: Partial<VolumeOverview> = {}): VolumeOverview {
  return {
    CollectedAt: "2026-12-22T16:00:00Z",
    Volumes: [],
    HiddenPseudoCount: 0,
    HiddenSystemCount: 0,
    HiddenNetworkCount: 0,
    Truncated: false,
    ...overrides,
  };
}

function makeVolumeInfo(overrides: Partial<VolumeInfo> = {}): VolumeInfo {
  return {
    ID: "vol-28-root",
    DisplayName: "Root Filesystem",
    DeviceName: "nvme0n1p2",
    MountPoint: "/",
    FilesystemType: "ext4",
    SupportStatus: "supported",
    SupportReason: "Officially supported ext4 filesystem for read-only scanning.",
    AccessMode: "readwrite",
    Removable: "no",
    IsAlias: false,
    PrimaryMountPoint: "",
    Accessible: true,
    UnavailableReason: "",
    Capacity: {
      Available: true,
      TotalBytes: 100 * 1024 ** 3,
      UsedBytes: 60 * 1024 ** 3,
      AvailableBytes: 35 * 1024 ** 3,
      ReservedBytes: 5 * 1024 ** 3,
    },
    Inodes: {
      Available: true,
      Total: 6_553_600,
      Used: 524_288,
      Free: 6_029_312,
    },
    ...overrides,
  };
}

function makeLargestFileItem(overrides: Partial<LargestFileItem> = {}): LargestFileItem {
  return {
    Path: "/data/archive.tar",
    LogicalSizeBytes: 50 * 1024 * 1024,
    AllocatedSizeBytes: 52 * 1024 * 1024,
    AllocatedSizeAvailable: true,
    ModTime: "2026-12-22T12:00:00Z",
    LinkCount: 1,
    Linked: false,
    CountedInTotals: true,
    ...overrides,
  };
}

function makeLargestFilesResult(overrides: Partial<LargestFilesResult> = {}): LargestFilesResult {
  return {
    ScanID: "scan-1",
    Status: "complete",
    Partial: false,
    Metric: "logical",
    Files: [],
    NextCursor: "",
    MoreAvailable: false,
    Truncated: false,
    CandidateCapacity: 100,
    AllocatedSizeUnavailableFiles: 0,
    ...overrides,
  };
}

function defaultLargestFilesReply(
  _methodID: unknown,
  scanID: string,
  query: LargestFilesQuery
): Promise<LargestFilesResult> {
  return Promise.resolve(
    makeLargestFilesResult({
      ScanID: scanID,
      Metric: query?.Metric || "logical",
    })
  );
}

function makeDirectorySummary(overrides: Partial<DirectorySummary> = {}): DirectorySummary {
  return {
    Path: "/data",
    Name: "/data",
    ParentPath: "",
    Depth: 0,
    Sizes: {
      LogicalBytes: 100 * 1024 * 1024,
      AllocatedBytes: 104 * 1024 * 1024,
      DeduplicatedLogicalBytes: 100 * 1024 * 1024,
      DeduplicatedAllocatedBytes: 104 * 1024 * 1024,
    },
    SubtreeFiles: 4,
    SubtreeDirectories: 1,
    DirectFiles: 2,
    DirectDirectories: 1,
    SubtreeSymlinks: 0,
    SubtreeOtherEntries: 0,
    AccessState: "accessible",
    SizeKnown: true,
    Completeness: "complete",
    AllocatedSizeState: "available",
    AllocatedUnavailableFiles: 0,
    DirectErrorCount: 0,
    SubtreeErrorCount: 0,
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
    ...overrides,
  };
}

function makeDirectoryChild(overrides: Partial<DirectoryChildItem> = {}): DirectoryChildItem {
  return {
    Name: "docs",
    Path: "/data/docs",
    Kind: "directory",
    Navigable: true,
    Sizes: {
      LogicalBytes: 60 * 1024 * 1024,
      AllocatedBytes: 64 * 1024 * 1024,
      DeduplicatedLogicalBytes: 60 * 1024 * 1024,
      DeduplicatedAllocatedBytes: 64 * 1024 * 1024,
    },
    SizeKnown: true,
    AllocatedSizeState: "available",
    AllocatedUnavailableFiles: 0,
    ModTime: "2026-12-22T12:00:00Z",
    LinkCount: 0,
    Linked: false,
    CountedInTotals: true,
    SubtreeFiles: 2,
    SubtreeDirectories: 0,
    Completeness: "complete",
    ErrorCount: 0,
    ErrorClass: "",
    ErrorOp: "",
    ...overrides,
  };
}

function makeDirectoryResult(overrides: Partial<DirectoryResult> = {}): DirectoryResult {
  return {
    ScanID: "scan-1",
    RootPath: "/data",
    Status: "complete",
    Partial: false,
    DedupState: "exact",
    Metric: "logical",
    Directory: makeDirectorySummary(),
    Ancestors: [{ Name: "/data", Path: "/data" }],
    Children: [],
    TotalRetainedChildren: 0,
    NextCursor: "",
    MoreAvailable: false,
    DirectoryIndexTruncated: false,
    ...overrides,
  };
}

function defaultDirectoryReply(
  _methodID: unknown,
  scanID: string,
  query: DirectoryQuery
): Promise<DirectoryResult> {
  return Promise.resolve(
    makeDirectoryResult({
      ScanID: scanID,
      Metric: query?.Metric || "logical",
    })
  );
}

describe("Phase 3B Storage Analyzer desktop experience", () => {
  beforeEach(() => {
    listeners.clear();
    callByIDMock.mockReset();
    listVolumesMock.mockReset();
    queryLargestFilesMock.mockReset();
    queryDirectoryMock.mockReset();
    listVolumesMock.mockResolvedValue(makeVolumeOverview());
    queryLargestFilesMock.mockImplementation(defaultLargestFilesReply);
    queryDirectoryMock.mockImplementation(defaultDirectoryReply);
  });

  afterEach(() => {
    cleanup();
  });

  it("preserves the exact Wails RPC surface with zero lifecycle methods exposed", () => {
    const exported = Object.keys(ScanService).sort();
    expect(exported).toEqual(["CancelScan", "GetScanStatus", "StartScan"]);
    expect(exported).not.toContain("SetEventEmitter");
    expect(exported).not.toContain("Shutdown");
    expect(ScanProgress).toBe("scan:progress");
    expect(ScanTerminal).toBe("scan:terminal");
  });

  it("renders initial idle state with accessible controls and enforces absolute Linux path validation (F-06)", async () => {
    callByIDMock.mockResolvedValueOnce(makeSnapshot());

    render(<App />);

    await waitFor(() => {
      expect(screen.getByTestId("empty-state")).toBeTruthy();
    });

    expect(screen.getByTestId("scan-status").textContent).toBe("Idle");
    const input = screen.getByLabelText("Scan Root Directory") as HTMLInputElement;
    const startBtn = screen.getByRole("button", { name: "Start Scan" }) as HTMLButtonElement;
    const cancelBtn = screen.getByRole("button", { name: "Cancel Scan" }) as HTMLButtonElement;

    expect(startBtn.disabled).toBe(true);
    expect(cancelBtn.disabled).toBe(true);
    expect(screen.getByTestId("no-errors-state").textContent).toContain("No errors");

    // Empty submission shows inline validation without RPC.
    fireEvent.submit(input.closest("form")!);
    expect(screen.getByRole("alert").textContent).toContain("starting with '/'");
    expect(callByIDMock).toHaveBeenCalledTimes(1);

    // Relative and tilde paths disable Start Scan and fail validation consistently.
    for (const invalidPath of ["projects", "./relative", "~/projects"]) {
      fireEvent.change(input, { target: { value: invalidPath } });
      expect(startBtn.disabled).toBe(true);
      fireEvent.submit(input.closest("form")!);
      expect(screen.getByRole("alert").textContent).toContain("starting with '/'");
    }
    expect(callByIDMock).toHaveBeenCalledTimes(1);

    // Path containing NUL disables Start Scan and rejects submission.
    fireEvent.change(input, { target: { value: "/tmp/bad\0dir" } });
    expect(startBtn.disabled).toBe(true);
    fireEvent.submit(input.closest("form")!);
    expect(screen.getByRole("alert").textContent).toContain("NUL");
    expect(callByIDMock).toHaveBeenCalledTimes(1);

    // Valid absolute path enables Start Scan.
    fireEvent.change(input, { target: { value: "/home/user/projects" } });
    expect(startBtn.disabled).toBe(false);
  });

  it("handles live progress, out-of-order/stale events, active-scan isolation, and complete terminal state", async () => {
    callByIDMock
      .mockResolvedValueOnce(makeSnapshot()) // initial GetScanStatus("")
      .mockResolvedValueOnce(
        makeSnapshot({
          ScanID: "scan-1",
          Status: "running",
          Phase: "discovery",
          Sequence: 1,
        })
      ); // StartScan("/home/user/data")

    render(<App />);

    await waitFor(() => {
      expect(screen.getByTestId("scan-status").textContent).toBe("Idle");
    });

    const input = screen.getByLabelText("Scan Root Directory");
    fireEvent.change(input, { target: { value: "  /home/user/data  " } });
    fireEvent.click(screen.getByRole("button", { name: "Start Scan" }));

    await waitFor(() => {
      expect(screen.getByTestId("scan-id").textContent).toBe("scan-1");
    });
    expect(callByIDMock).toHaveBeenLastCalledWith(expect.any(Number), "/home/user/data");
    expect(screen.getByTestId("scan-status").textContent).toBe("Scanning");
    expect(screen.getByRole("progressbar")).toBeTruthy();
    expect((screen.getByRole("button", { name: "Start Scan" }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole("button", { name: "Cancel Scan" }) as HTMLButtonElement).disabled).toBe(false);

    // Valid progress update at sequence 4.
    act(() => {
      const progress: ScanProgressEvent = {
        ScanID: "scan-1",
        Sequence: 4,
        Status: "running",
        Phase: "analysis",
        Files: 1250,
        Directories: 42,
        Sizes: {
          LogicalBytes: 4 * 1024 * 1024,
          AllocatedBytes: 6 * 1024 * 1024,
          DeduplicatedLogicalBytes: 3 * 1024 * 1024,
          DeduplicatedAllocatedBytes: 5 * 1024 * 1024,
        },
        DedupState: "exact",
        ErrorCount: 0,
      };
      emitRuntimeEvent(ScanProgress, progress);
    });

    expect(screen.getByTestId("scan-phase").textContent).toBe("Analysis");
    expect(screen.getByTestId("scan-sequence").textContent).toBe("4");
    expect(screen.getByTestId("metric-directories").textContent).toBe("42");
    expect(screen.getByTestId("metric-files").textContent).toBe("1,250");
    expect(screen.getByTestId("metric-logical").textContent).toBe("4.00 MiB");
    expect(screen.getByTestId("metric-allocated").textContent).toBe("6.00 MiB");
    expect(screen.getByTestId("metric-dedup-logical").textContent).toBe("3.00 MiB");
    expect(screen.getByTestId("metric-dedup-allocated").textContent).toBe("5.00 MiB");

    // Out-of-order / stale sequence must be ignored.
    act(() => {
      emitRuntimeEvent(ScanProgress, {
        ScanID: "scan-1",
        Sequence: 2,
        Status: "running",
        Phase: "discovery",
        Files: 1,
        Directories: 1,
        Sizes: {
          LogicalBytes: 10,
          AllocatedBytes: 10,
          DeduplicatedLogicalBytes: 10,
          DeduplicatedAllocatedBytes: 10,
        },
        DedupState: "exact",
        ErrorCount: 99,
      } satisfies ScanProgressEvent);
    });
    expect(screen.getByTestId("scan-sequence").textContent).toBe("4");
    expect(screen.getByTestId("metric-files").textContent).toBe("1,250");

    // Foreign scan progress and foreign terminal must be ignored while scan-1 is active.
    act(() => {
      emitRuntimeEvent(ScanProgress, {
        ScanID: "scan-foreign",
        Sequence: 99,
        Status: "running",
        Phase: "analysis",
        Files: 9999,
        Directories: 999,
        Sizes: {
          LogicalBytes: 999,
          AllocatedBytes: 999,
          DeduplicatedLogicalBytes: 999,
          DeduplicatedAllocatedBytes: 999,
        },
        DedupState: "exact",
        ErrorCount: 5,
      } satisfies ScanProgressEvent);
      emitRuntimeEvent(ScanTerminal, {
        Snapshot: makeSnapshot({
          ScanID: "scan-foreign",
          Status: "failed",
          Phase: "finalized",
          Sequence: 100,
        }),
      } satisfies ScanTerminalEvent);
    });
    expect(screen.getByTestId("scan-id").textContent).toBe("scan-1");
    expect(screen.getByTestId("scan-status").textContent).toBe("Scanning");

    // Terminal Complete event for scan-1.
    act(() => {
      emitRuntimeEvent(ScanTerminal, {
        Snapshot: makeSnapshot({
          ScanID: "scan-1",
          Status: "complete",
          Phase: "finalized",
          Sequence: 6,
          Files: 2500,
          Directories: 80,
          Sizes: {
            LogicalBytes: 10 * 1024 * 1024,
            AllocatedBytes: 12 * 1024 * 1024,
            DeduplicatedLogicalBytes: 8 * 1024 * 1024,
            DeduplicatedAllocatedBytes: 10 * 1024 * 1024,
          },
          DedupState: "exact",
        }),
      } satisfies ScanTerminalEvent);
    });

    expect(screen.getByTestId("scan-status").textContent).toBe("Complete");
    expect(screen.getByTestId("complete-banner").textContent).toContain("not total filesystem volume capacity");
    expect(screen.getByTestId("complete-banner").textContent).toContain("/home/user/data");
    expect(screen.getByTestId("metric-files").textContent).toBe("2,500");
    expect(screen.getByTestId("scan-phase").textContent).toBe("Finalized");
    expect((screen.getByRole("button", { name: "Start Scan" }) as HTMLButtonElement).disabled).toBe(false);
    expect((screen.getByRole("button", { name: "Cancel Scan" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("prevents cross-scan error/dedup leakage and root-path misattribution when new scan progress arrives before StartScan resolves (F-01, F-05)", async () => {
    let resolveStart2!: (snap: ScanSnapshot) => void;
    const start2Promise = new Promise<ScanSnapshot>((resolve) => {
      resolveStart2 = resolve;
    });

    callByIDMock
      .mockResolvedValueOnce(makeSnapshot()) // hydrate
      .mockResolvedValueOnce(
        makeSnapshot({
          ScanID: "scan-1",
          Status: "running",
          Phase: "discovery",
          Sequence: 1,
        })
      ) // StartScan("/dirA")
      .mockReturnValueOnce(start2Promise); // StartScan("/dirB/clean")

    render(<App />);
    await waitFor(() => expect(screen.getByTestId("scan-status").textContent).toBe("Idle"));

    const input = screen.getByLabelText("Scan Root Directory");
    fireEvent.change(input, { target: { value: "/dirA" } });
    fireEvent.click(screen.getByRole("button", { name: "Start Scan" }));
    await waitFor(() => expect(screen.getByTestId("scan-id").textContent).toBe("scan-1"));

    // scan-1 finishes partial with error samples, dropped samples, and capped dedup.
    act(() => {
      emitRuntimeEvent(ScanTerminal, {
        Snapshot: makeSnapshot({
          ScanID: "scan-1",
          Status: "partial",
          Phase: "finalized",
          Sequence: 5,
          Files: 10,
          Directories: 2,
          DedupState: "capped",
          Errors: {
            Total: 6,
            ByClass: [{ Class: "permission_denied", Count: 6 }],
            Samples: [
              {
                Class: "permission_denied",
                Op: "open_dir",
                Path: "/dirA/secret",
                Message: "permission denied",
              },
            ],
            SamplesDropped: 5,
          },
        }),
      } satisfies ScanTerminalEvent);
    });
    expect(screen.getByTestId("error-samples").textContent).toContain("/dirA/secret");
    expect(screen.getByTestId("scan-dedup").textContent).toBe("Capped (Approximate)");

    // Start scan-2 on /dirB/clean; emit scan-2 progress (seq 1 & 2) BEFORE StartScan resolves.
    fireEvent.change(input, { target: { value: "/dirB/clean" } });
    fireEvent.click(screen.getByRole("button", { name: "Start Scan" }));

    act(() => {
      emitRuntimeEvent(ScanProgress, {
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
        DedupState: "exact",
        ErrorCount: 0,
      } satisfies ScanProgressEvent);
      emitRuntimeEvent(ScanProgress, {
        ScanID: "scan-2",
        Sequence: 2,
        Status: "running",
        Phase: "analysis",
        Files: 3,
        Directories: 1,
        Sizes: {
          LogicalBytes: 1024,
          AllocatedBytes: 4096,
          DeduplicatedLogicalBytes: 1024,
          DeduplicatedAllocatedBytes: 4096,
        },
        DedupState: "exact",
        ErrorCount: 0,
      } satisfies ScanProgressEvent);
    });

    // F-01: Zero error paths, class counts, dropped samples, or capped dedup from scan-1 may appear.
    expect(screen.getByTestId("scan-id").textContent).toBe("scan-2");
    expect(screen.getByTestId("scan-dedup").textContent).toBe("Exact");
    expect(screen.getByTestId("error-total").textContent).toBe("0");
    expect(screen.queryByTestId("error-samples")).toBeNull();
    expect(screen.queryByTestId("dropped-samples-notice")).toBeNull();
    expect(screen.getByTestId("no-errors-state")).toBeTruthy();

    // F-05: During early progress before StartScan resolves, /dirA must NOT appear on scan-2.
    expect(screen.getByTestId("active-banner").textContent).not.toContain("/dirA");

    // Resolve StartScan("/dirB/clean") with sequence 1 (behind already-received seq 2).
    await act(async () => {
      resolveStart2(
        makeSnapshot({
          ScanID: "scan-2",
          Status: "running",
          Phase: "discovery",
          Sequence: 1,
        })
      );
    });

    expect(screen.getByTestId("scan-sequence").textContent).toBe("2");
    expect(screen.getByTestId("active-banner").textContent).toContain("/dirB/clean");
    expect(screen.getByTestId("active-banner").textContent).not.toContain("/dirA");
  });

  it("ignores delayed/replayed terminal events for an older completed scan after a newer scan finishes (F-02)", async () => {
    callByIDMock
      .mockResolvedValueOnce(
        makeSnapshot({
          ScanID: "scan-1",
          Status: "complete",
          Phase: "finalized",
          Sequence: 4,
          Files: 10,
        })
      ) // hydrate sees completed scan-1
      .mockResolvedValueOnce(
        makeSnapshot({
          ScanID: "scan-2",
          Status: "running",
          Phase: "discovery",
          Sequence: 1,
        })
      ); // StartScan("/dir2")

    render(<App />);
    await waitFor(() => expect(screen.getByTestId("scan-id").textContent).toBe("scan-1"));
    // Hydrated scan has no fabricated root path (F-05).
    expect(screen.getByTestId("complete-banner").textContent).not.toContain("/dir");

    const input = screen.getByLabelText("Scan Root Directory");
    fireEvent.change(input, { target: { value: "/dir2" } });
    fireEvent.click(screen.getByRole("button", { name: "Start Scan" }));
    await waitFor(() => expect(screen.getByTestId("scan-id").textContent).toBe("scan-2"));

    act(() => {
      emitRuntimeEvent(ScanTerminal, {
        Snapshot: makeSnapshot({
          ScanID: "scan-2",
          Status: "complete",
          Phase: "finalized",
          Sequence: 5,
          Files: 222,
          Directories: 7,
        }),
      } satisfies ScanTerminalEvent);
    });
    expect(screen.getByTestId("scan-id").textContent).toBe("scan-2");
    expect(screen.getByTestId("metric-files").textContent).toBe("222");

    // Replayed terminal event for older completed scan-1 must NOT overwrite scan-2.
    act(() => {
      emitRuntimeEvent(ScanTerminal, {
        Snapshot: makeSnapshot({
          ScanID: "scan-1",
          Status: "partial",
          Phase: "finalized",
          Sequence: 9,
          Files: 10,
          Directories: 1,
        }),
      } satisfies ScanTerminalEvent);
    });

    expect(screen.getByTestId("scan-id").textContent).toBe("scan-2");
    expect(screen.getByTestId("scan-status").textContent).toBe("Complete");
    expect(screen.getByTestId("metric-files").textContent).toBe("222");
  });

  it("recovers automatically via GetScanStatus('') on evicted ScanID refresh, reports fallback failure, and preserves unrelated errors (F-03, F-05)", async () => {
    callByIDMock
      .mockResolvedValueOnce(makeSnapshot()) // hydrate idle
      .mockResolvedValueOnce(
        makeSnapshot({
          ScanID: "scan-1",
          Status: "complete",
          Phase: "finalized",
          Sequence: 3,
          Files: 4,
        })
      ) // StartScan("/dir1")
      // 1. Refresh on evicted scan-1 -> not found -> fallback GetScanStatus("") succeeds with scan-20
      .mockRejectedValueOnce({ message: "scan: scan not found" })
      .mockResolvedValueOnce(
        makeSnapshot({
          ScanID: "scan-20",
          Status: "complete",
          Phase: "finalized",
          Sequence: 7,
          Files: 77,
          Directories: 9,
        })
      )
      // 2. Refresh on evicted scan-20 -> not found -> fallback GetScanStatus("") also fails
      .mockRejectedValueOnce(new Error("scan: scan not found"))
      .mockRejectedValueOnce({ message: "runtime disconnected" })
      // 3. Refresh fails with unrelated error -> must NOT call GetScanStatus("")
      .mockRejectedValueOnce({ message: "bridge timeout" });

    render(<App />);
    await waitFor(() => expect(screen.getByTestId("scan-status").textContent).toBe("Idle"));

    const input = screen.getByLabelText("Scan Root Directory");
    fireEvent.change(input, { target: { value: "/dir1" } });
    fireEvent.click(screen.getByRole("button", { name: "Start Scan" }));
    await waitFor(() => expect(screen.getByTestId("scan-id").textContent).toBe("scan-1"));
    expect(screen.getByTestId("complete-banner").textContent).toContain("/dir1");

    // 1. Evicted ScanID fallback succeeds -> switches to scan-20 and clears /dir1 root label (F-05).
    fireEvent.click(screen.getByRole("button", { name: "Refresh" }));
    await waitFor(() => expect(screen.getByTestId("scan-id").textContent).toBe("scan-20"));
    expect(screen.getByTestId("metric-files").textContent).toBe("77");
    expect(screen.queryByRole("alert")).toBeNull();
    expect(screen.getByTestId("complete-banner").textContent).not.toContain("/dir1");

    // 2. Evicted ScanID fallback failure surfaces fallback error (plain object .message extracted, F-08).
    fireEvent.click(screen.getByRole("button", { name: "Refresh" }));
    await waitFor(() => {
      const alertText = screen.getByRole("alert").textContent ?? "";
      expect(alertText).toContain("runtime disconnected");
      expect(alertText).not.toContain('{"message"');
    });

    // 3. Unrelated refresh error must not trigger a fallback call and surfaces directly.
    const callsBefore = callByIDMock.mock.calls.length;
    fireEvent.click(screen.getByRole("button", { name: "Refresh" }));
    await waitFor(() => {
      expect(screen.getByRole("alert").textContent).toContain("bridge timeout");
    });
    expect(callByIDMock.mock.calls.length).toBe(callsBefore + 1);
  });

  it("updates richer authoritative diagnostics when Refresh shares the same sequence as progress (F-04)", async () => {
    callByIDMock
      .mockResolvedValueOnce(
        makeSnapshot({
          ScanID: "scan-eq",
          Status: "running",
          Phase: "discovery",
          Sequence: 1,
        })
      ) // hydrate
      .mockResolvedValueOnce(
        makeSnapshot({
          ScanID: "scan-eq",
          Status: "running",
          Phase: "analysis",
          Sequence: 4,
          Files: 10,
          Directories: 2,
          DedupState: "capped",
          Sizes: {
            LogicalBytes: 4096,
            AllocatedBytes: 8192,
            DeduplicatedLogicalBytes: 2048,
            DeduplicatedAllocatedBytes: 4096,
          },
          Errors: {
            Total: 2,
            ByClass: [{ Class: "io", Count: 2 }],
            Samples: [],
            SamplesDropped: 2,
          },
        })
      ); // Refresh at same Sequence 4 with richer diagnostics

    render(<App />);
    await waitFor(() => expect(screen.getByTestId("scan-id").textContent).toBe("scan-eq"));

    act(() => {
      emitRuntimeEvent(ScanProgress, {
        ScanID: "scan-eq",
        Sequence: 4,
        Status: "running",
        Phase: "analysis",
        Files: 10,
        Directories: 2,
        Sizes: {
          LogicalBytes: 4096,
          AllocatedBytes: 8192,
          DeduplicatedLogicalBytes: 4096,
          DeduplicatedAllocatedBytes: 8192,
        },
        DedupState: "exact",
        ErrorCount: 2,
      } satisfies ScanProgressEvent);
    });

    expect(screen.getByTestId("scan-sequence").textContent).toBe("4");
    expect(screen.getByTestId("scan-dedup").textContent).toBe("Exact");
    expect(screen.queryByTestId("dropped-samples-notice")).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "Refresh" }));

    await waitFor(() => {
      expect(screen.getByTestId("scan-dedup").textContent).toBe("Capped (Approximate)");
    });
    expect(screen.getByTestId("error-class-summary").textContent).toContain("I/O Error: 2");
    expect(screen.getByTestId("dropped-samples-notice").textContent).toContain("2");
    expect(screen.getByTestId("metric-dedup-logical").textContent).toBe("2.00 KiB");
  });

  it("renders partial terminal state with degraded dedup, error classes, dropped samples, and toggleable sample table", async () => {
    callByIDMock.mockResolvedValueOnce(
      makeSnapshot({
        ScanID: "scan-partial",
        Status: "partial",
        Phase: "finalized",
        Sequence: 9,
        Files: 500,
        Directories: 18,
        Sizes: {
          LogicalBytes: 8192,
          AllocatedBytes: 16384,
          DeduplicatedLogicalBytes: 4096,
          DeduplicatedAllocatedBytes: 8192,
        },
        DedupState: "capped",
        Errors: {
          Total: 105,
          ByClass: [
            { Class: "permission_denied", Count: 103 },
            { Class: "io", Count: 2 },
          ],
          Samples: [
            {
              Class: "permission_denied",
              Op: "open_dir",
              Path: "/var/private/secret",
              Message: "permission denied",
            },
            {
              Class: "io",
              Op: "read_dir",
              Path: "/var/private/corrupt",
              Message: "filesystem I/O error",
            },
          ],
          SamplesDropped: 103,
        },
      })
    );

    render(<App />);

    await waitFor(() => {
      expect(screen.getByTestId("scan-status").textContent).toBe("Partial");
    });

    expect(screen.getByTestId("incomplete-banner").textContent).toContain("may be incomplete");
    expect(screen.getByTestId("incomplete-scope-pill")).toBeTruthy();
    expect(screen.getByTestId("scan-dedup").textContent).toBe("Capped (Approximate)");
    expect(screen.getByTestId("error-total").textContent).toBe("105");
    expect(screen.getByTestId("error-class-summary").textContent).toContain("Permission Denied: 103");
    expect(screen.getByTestId("error-class-summary").textContent).toContain("I/O Error: 2");
    expect(screen.getByTestId("dropped-samples-notice").textContent).toContain("103");
    expect(screen.getByTestId("error-samples").textContent).toContain("/var/private/secret");

    const toggleBtn = screen.getByRole("button", { name: "Hide Samples (2)" });
    expect(toggleBtn.getAttribute("aria-expanded")).toBe("true");
    fireEvent.click(toggleBtn);
    expect(screen.queryByTestId("error-samples")).toBeNull();
    const showBtn = screen.getByRole("button", { name: "Show Samples (2)" });
    expect(showBtn.getAttribute("aria-expanded")).toBe("false");
    fireEvent.click(showBtn);
    expect(screen.getByTestId("error-samples")).toBeTruthy();
  });

  it("cancels an active scan through CancelScan and displays cancelled terminal notice", async () => {
    callByIDMock
      .mockResolvedValueOnce(
        makeSnapshot({
          ScanID: "scan-7",
          Status: "running",
          Phase: "analysis",
          Sequence: 2,
          Files: 40,
          Directories: 5,
        })
      )
      .mockResolvedValueOnce(
        makeSnapshot({
          ScanID: "scan-7",
          Status: "cancelling",
          Phase: "analysis",
          Sequence: 3,
          Files: 40,
          Directories: 5,
        })
      );

    render(<App />);

    await waitFor(() => {
      expect(screen.getByTestId("scan-id").textContent).toBe("scan-7");
    });

    fireEvent.click(screen.getByRole("button", { name: "Cancel Scan" }));

    await waitFor(() => {
      expect(screen.getByTestId("scan-status").textContent).toBe("Cancelling");
    });
    expect(callByIDMock).toHaveBeenLastCalledWith(expect.any(Number), "scan-7");
    expect(screen.getByRole("button", { name: "Cancelling…" }).hasAttribute("disabled")).toBe(true);

    act(() => {
      emitRuntimeEvent(ScanTerminal, {
        Snapshot: makeSnapshot({
          ScanID: "scan-7",
          Status: "cancelled",
          Phase: "finalized",
          Sequence: 4,
          Files: 52,
          Directories: 6,
        }),
      } satisfies ScanTerminalEvent);
    });

    expect(screen.getByTestId("scan-status").textContent).toBe("Cancelled");
    expect(screen.getByTestId("incomplete-banner").textContent).toContain("partial progress retained");
    expect(screen.getByTestId("metric-files").textContent).toBe("52");
  });

  it("renders failed terminal state clearly without implying complete accounting", async () => {
    callByIDMock.mockResolvedValueOnce(
      makeSnapshot({
        ScanID: "scan-fail",
        Status: "failed",
        Phase: "finalized",
        Sequence: 3,
        Files: 2,
        Directories: 1,
      })
    );

    render(<App />);

    await waitFor(() => {
      expect(screen.getByTestId("scan-status").textContent).toBe("Failed");
    });
    expect(screen.getByTestId("failed-banner").textContent).toContain("must not be treated as complete");
    expect(screen.getByTestId("incomplete-scope-pill")).toBeTruthy();
  });

  it("dismisses RPC errors via window-wide Escape from outside the control card and handles Retry/Refresh (F-08)", async () => {
    callByIDMock
      .mockRejectedValueOnce({ message: "runtime bridge unavailable" })
      .mockResolvedValueOnce(makeSnapshot()) // Retry -> GetScanStatus("")
      .mockRejectedValueOnce(new Error("scan: another scan is active")); // StartScan failure

    render(<App />);

    await waitFor(() => {
      expect(screen.getByRole("alert").textContent).toContain("runtime bridge unavailable");
    });

    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    await waitFor(() => {
      expect(screen.queryByRole("alert")).toBeNull();
    });

    const input = screen.getByLabelText("Scan Root Directory");
    fireEvent.change(input, { target: { value: "/tmp/test" } });
    fireEvent.click(screen.getByRole("button", { name: "Start Scan" }));

    await waitFor(() => {
      expect(screen.getByRole("alert").textContent).toContain("already running");
    });

    // Press Escape on window (focus outside the control card) -> dismisses error alert.
    fireEvent.keyDown(window, { key: "Escape" });
    await waitFor(() => {
      expect(screen.queryByRole("alert")).toBeNull();
    });
  });

  it("cleans up event listeners and ignores settled RPCs after unmount (F-07)", async () => {
    let resolveStart!: (snap: ScanSnapshot) => void;
    const pendingStart = new Promise<ScanSnapshot>((resolve) => {
      resolveStart = resolve;
    });
    callByIDMock
      .mockResolvedValueOnce(makeSnapshot())
      .mockReturnValueOnce(pendingStart);

    const { unmount } = render(<App />);
    await waitFor(() => expect(screen.getByTestId("scan-status").textContent).toBe("Idle"));
    expect(listeners.get(ScanProgress)?.size).toBe(1);
    expect(listeners.get(ScanTerminal)?.size).toBe(1);

    const input = screen.getByLabelText("Scan Root Directory");
    fireEvent.change(input, { target: { value: "/tmp/unmount" } });
    fireEvent.click(screen.getByRole("button", { name: "Start Scan" }));

    unmount();
    expect(listeners.get(ScanProgress)?.size).toBe(0);
    expect(listeners.get(ScanTerminal)?.size).toBe(0);

    // Settling the in-flight RPC after unmount must not throw.
    await act(async () => {
      resolveStart(makeSnapshot({ ScanID: "scan-after-unmount", Status: "running", Sequence: 1 }));
    });
  });
});

describe("Phase 3C Volume Discovery & Storage Overview integration", () => {
  beforeEach(() => {
    listeners.clear();
    callByIDMock.mockReset();
    listVolumesMock.mockReset();
    queryLargestFilesMock.mockReset();
    queryDirectoryMock.mockReset();
    queryLargestFilesMock.mockImplementation(defaultLargestFilesReply);
    queryDirectoryMock.mockImplementation(defaultDirectoryReply);
  });

  afterEach(() => {
    cleanup();
  });

  it("exposes strictly the approved VolumeService RPC method alongside ScanService", () => {
    expect(Object.keys(VolumeService).sort()).toEqual(["ListVolumes"]);
    expect(Object.keys(ScanService).sort()).toEqual(["CancelScan", "GetScanStatus", "StartScan"]);
  });

  it("renders loading, empty, error/retry, and escape-dismiss states for Storage Overview", async () => {
    let resolveInitial!: (ov: VolumeOverview) => void;
    const pendingVolumes = new Promise<VolumeOverview>((resolve) => {
      resolveInitial = resolve;
    });

    callByIDMock.mockResolvedValueOnce(makeSnapshot());
    listVolumesMock
      .mockReturnValueOnce(pendingVolumes)
      .mockRejectedValueOnce(new Error("app: volume discovery timed out"))
      .mockResolvedValueOnce(
        makeVolumeOverview({
          HiddenPseudoCount: 14,
          HiddenSystemCount: 22,
          HiddenNetworkCount: 1,
        })
      );

    render(<App />);

    expect(screen.getByTestId("volumes-loading")).toBeTruthy();

    await act(async () => {
      resolveInitial(makeVolumeOverview());
    });

    await waitFor(() => {
      expect(screen.getByTestId("volumes-empty")).toBeTruthy();
    });

    // Refresh fails -> error alert renders with Retry + Escape dismissal.
    fireEvent.click(screen.getByRole("button", { name: "Refresh Volumes" }));
    await waitFor(() => {
      expect(screen.getByTestId("volumes-error").textContent).toContain("timed out");
    });

    // Escape dismisses volume error alert cleanly.
    fireEvent.keyDown(window, { key: "Escape" });
    await waitFor(() => {
      expect(screen.queryByTestId("volumes-error")).toBeNull();
    });

    // Subsequent refresh succeeds and surfaces hidden mount counts.
    fireEvent.click(screen.getByRole("button", { name: "Refresh Volumes" }));
    await waitFor(() => {
      expect(screen.getByTestId("volumes-hidden-summary").textContent).toContain(
        "22 snap/system · 14 virtual/pseudo · 1 network"
      );
    });
  });

  it("renders supported ext4, unsupported exFAT, inaccessible mounts, reserved space, aliases, and enforces scan policy", async () => {
    const ext4Root = makeVolumeInfo();
    const usbExfat = makeVolumeInfo({
      ID: "vol-30-usb",
      DisplayName: "USB_DRIVE",
      DeviceName: "sda1",
      MountPoint: "/media/user/USB_DRIVE",
      FilesystemType: "exfat",
      SupportStatus: "unsupported",
      SupportReason: 'Filesystem "exfat" is not yet verified for official support; only ext4 is currently supported.',
      AccessMode: "readonly",
      Removable: "yes",
      Inodes: { Available: false, Total: 0, Used: 0, Free: 0 },
      Capacity: {
        Available: true,
        TotalBytes: 32 * 1024 ** 3,
        UsedBytes: 8 * 1024 ** 3,
        AvailableBytes: 24 * 1024 ** 3,
        ReservedBytes: 0,
      },
    });
    const restrictedMount = makeVolumeInfo({
      ID: "vol-40-denied",
      DisplayName: "restricted",
      DeviceName: "sdb1",
      MountPoint: "/mnt/restricted",
      FilesystemType: "ext4",
      SupportStatus: "supported",
      Accessible: false,
      UnavailableReason: "Permission denied accessing mount point.",
      Capacity: {
        Available: false,
        TotalBytes: 0,
        UsedBytes: 0,
        AvailableBytes: 0,
        ReservedBytes: 0,
      },
      Inodes: { Available: false, Total: 0, Used: 0, Free: 0 },
    });
    const bindAlias = makeVolumeInfo({
      ID: "vol-41-bind",
      DisplayName: "bind-data",
      DeviceName: "nvme0n1p2",
      MountPoint: "/mnt/bind-data",
      FilesystemType: "ext4",
      SupportStatus: "supported",
      IsAlias: true,
      PrimaryMountPoint: "/",
    });

    callByIDMock
      .mockResolvedValueOnce(makeSnapshot())
      .mockResolvedValueOnce(
        makeSnapshot({
          ScanID: "scan-vol-1",
          Status: "running",
          Phase: "discovery",
          Sequence: 1,
        })
      );

    listVolumesMock.mockResolvedValueOnce(
      makeVolumeOverview({
        Volumes: [ext4Root, usbExfat, restrictedMount, bindAlias],
      })
    );

    render(<App />);

    await waitFor(() => {
      expect(screen.getByTestId("volumes-grid")).toBeTruthy();
    });

    // Root ext4 card displays capacity, reserved space, device basename, and enabled actions.
    const rootCard = screen.getByTestId("volume-card-vol-28-root");
    expect(rootCard.textContent).toContain("Root Filesystem");
    expect(rootCard.textContent).toContain("nvme0n1p2");
    expect(rootCard.textContent).toContain("Supported");
    expect(rootCard.textContent).toContain("Reserved");
    expect(rootCard.textContent).toContain("5.00 GiB");
    expect(rootCard.textContent).toContain("524,288 / 6,553,600 used");

    // Unsupported exFAT card displays Unsupported badge, Read-Only, Removable, Unavailable inodes, and disabled Scan.
    const usbCard = screen.getByTestId("volume-card-vol-30-usb");
    expect(usbCard.textContent).toContain("Unsupported");
    expect(usbCard.textContent).toContain("Read-Only");
    expect(usbCard.textContent).toContain("Removable");
    expect(usbCard.textContent).toContain("Unavailable");
    const usbScanBtn = screen.getByRole("button", { name: "Scan /media/user/USB_DRIVE" }) as HTMLButtonElement;
    expect(usbScanBtn.disabled).toBe(true);

    // Inaccessible card renders Capacity unavailable (never 0 B) and disabled Scan.
    const deniedCard = screen.getByTestId("volume-card-vol-40-denied");
    expect(screen.getByTestId("volume-unavailable-vol-40-denied").textContent).toContain(
      "Permission denied accessing mount point."
    );
    expect(deniedCard.textContent).not.toContain("0 B total");
    expect((screen.getByRole("button", { name: "Scan /mnt/restricted" }) as HTMLButtonElement).disabled).toBe(true);

    // Bind alias clearly references its primary mount point.
    expect(screen.getByTestId("volume-card-vol-41-bind").textContent).toContain("Bind / Alias of /");

    // Select for Scan populates ScanControlBar root path input.
    fireEvent.click(screen.getByRole("button", { name: "Select /mnt/bind-data for scan" }));
    const input = screen.getByLabelText("Scan Root Directory") as HTMLInputElement;
    expect(input.value).toBe("/mnt/bind-data");

    // Direct Scan on supported ext4 "/" triggers StartScan("/") and disables volume Scan buttons while active.
    fireEvent.click(screen.getByRole("button", { name: "Scan /" }));
    await waitFor(() => {
      expect(screen.getByTestId("scan-status").textContent).toBe("Scanning");
    });
    expect(input.value).toBe("/");
    expect((screen.getByRole("button", { name: "Scan /" }) as HTMLButtonElement).disabled).toBe(true);

    // Scan completion updates scan metrics without mutating Storage Overview capacity figures (AC-SA-02).
    act(() => {
      emitRuntimeEvent(ScanTerminal, {
        Snapshot: makeSnapshot({
          ScanID: "scan-vol-1",
          Status: "complete",
          Phase: "finalized",
          Sequence: 5,
          Files: 12,
          Directories: 3,
          Sizes: {
            LogicalBytes: 4096,
            AllocatedBytes: 4096,
            DeduplicatedLogicalBytes: 4096,
            DeduplicatedAllocatedBytes: 4096,
          },
        }),
      } satisfies ScanTerminalEvent);
    });

    await waitFor(() => {
      expect(screen.getByTestId("scan-status").textContent).toBe("Complete");
    });
    expect(screen.getByTestId("volume-card-vol-28-root").textContent).toContain("100 GiB total");
    expect((screen.getByRole("button", { name: "Scan /" }) as HTMLButtonElement).disabled).toBe(false);
  });

  it("ignores stale overlapping volume responses, retains loaded cards on refresh error, recovers on Retry, and cleans up on unmount", async () => {
    let resolveInitial!: (ov: VolumeOverview) => void;
    const initialPending = new Promise<VolumeOverview>((resolve) => {
      resolveInitial = resolve;
    });

    const initialRoot = makeVolumeInfo({
      ID: "vol-initial",
      DisplayName: "Root Filesystem",
      Capacity: {
        Available: true,
        TotalBytes: 100 * 1024 ** 3,
        UsedBytes: 50 * 1024 ** 3,
        AvailableBytes: 45 * 1024 ** 3,
        ReservedBytes: 5 * 1024 ** 3,
      },
    });
    const refreshedRoot = makeVolumeInfo({
      ID: "vol-refreshed",
      DisplayName: "Root Filesystem",
      Capacity: {
        Available: true,
        TotalBytes: 200 * 1024 ** 3,
        UsedBytes: 80 * 1024 ** 3,
        AvailableBytes: 110 * 1024 ** 3,
        ReservedBytes: 10 * 1024 ** 3,
      },
    });

    callByIDMock.mockResolvedValueOnce(makeSnapshot());
    listVolumesMock
      .mockReturnValueOnce(initialPending)
      .mockRejectedValueOnce(new Error("app: unable to discover storage volumes"))
      .mockResolvedValueOnce(makeVolumeOverview({ Volumes: [refreshedRoot] }));

    render(<App />);
    expect(screen.getByTestId("volumes-loading")).toBeTruthy();

    await act(async () => {
      resolveInitial(makeVolumeOverview({ Volumes: [initialRoot] }));
    });
    await waitFor(() => {
      expect(screen.getByTestId("volume-card-vol-initial")).toBeTruthy();
    });

    // Refresh fails -> error alert appears while previously loaded volume card stays visible.
    fireEvent.click(screen.getByRole("button", { name: "Refresh Volumes" }));
    await waitFor(() => {
      expect(screen.getByTestId("volumes-error").textContent).toContain(
        "Unable to read local storage volumes"
      );
    });
    expect(screen.getByTestId("volume-card-vol-initial")).toBeTruthy();

    // Clicking Retry inside volumes-error recovers and renders updated overview.
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    await waitFor(() => {
      expect(screen.queryByTestId("volumes-error")).toBeNull();
      expect(screen.getByTestId("volume-card-vol-refreshed")).toBeTruthy();
    });

    // Unmount while a subsequent refresh is still pending must not throw.
    let resolveLate!: (ov: VolumeOverview) => void;
    const latePending = new Promise<VolumeOverview>((resolve) => {
      resolveLate = resolve;
    });
    listVolumesMock.mockReturnValueOnce(latePending);
    const refreshBtn = screen.getByRole("button", { name: "Refresh Volumes" }) as HTMLButtonElement;
    fireEvent.click(refreshBtn);
    expect(listVolumesMock).toHaveBeenCalledTimes(4);
    expect(refreshBtn.disabled).toBe(true);
    expect(refreshBtn.textContent).toBe("Refreshing…");

    // Concurrent refresh click while in-flight is deduplicated.
    fireEvent.click(refreshBtn);
    expect(listVolumesMock).toHaveBeenCalledTimes(4);

    cleanup();
    await act(async () => {
      resolveLate(makeVolumeOverview({ Volumes: [initialRoot] }));
    });
  });

  it("ignores an earlier overlapping volume response that resolves after the latest request", async () => {
    let resolveFirst!: (overview: VolumeOverview) => void;
    let resolveSecond!: (overview: VolumeOverview) => void;
    const firstPending = new Promise<VolumeOverview>((resolve) => {
      resolveFirst = resolve;
    });
    const secondPending = new Promise<VolumeOverview>((resolve) => {
      resolveSecond = resolve;
    });

    const staleRoot = makeVolumeInfo({
      ID: "vol-stale",
      DisplayName: "Stale Root",
      Capacity: {
        Available: true,
        TotalBytes: 50 * 1024 ** 3,
        UsedBytes: 10 * 1024 ** 3,
        AvailableBytes: 35 * 1024 ** 3,
        ReservedBytes: 5 * 1024 ** 3,
      },
    });
    const latestRoot = makeVolumeInfo({
      ID: "vol-latest",
      DisplayName: "Latest Root",
      Capacity: {
        Available: true,
        TotalBytes: 200 * 1024 ** 3,
        UsedBytes: 80 * 1024 ** 3,
        AvailableBytes: 110 * 1024 ** 3,
        ReservedBytes: 10 * 1024 ** 3,
      },
    });

    callByIDMock.mockResolvedValue(makeSnapshot());
    listVolumesMock.mockReturnValueOnce(firstPending).mockReturnValueOnce(secondPending);

    render(
      <StrictMode>
        <App />
      </StrictMode>
    );

    await waitFor(() => {
      expect(listVolumesMock).toHaveBeenCalledTimes(2);
    });

    await act(async () => {
      resolveSecond(makeVolumeOverview({ Volumes: [latestRoot] }));
    });
    await waitFor(() => {
      expect(screen.getByTestId("volume-card-vol-latest")).toBeTruthy();
    });

    await act(async () => {
      resolveFirst(makeVolumeOverview({ Volumes: [staleRoot] }));
    });

    expect(screen.queryByTestId("volume-card-vol-stale")).toBeNull();
    expect(screen.getByTestId("volume-card-vol-latest").textContent).toContain("200 GiB total");
    expect(screen.queryByTestId("volumes-loading")).toBeNull();
    expect(screen.getByTestId("volumes-grid")).toBeTruthy();
  });

  it("enforces AC-SA-02 reverse independence, rapid double-scan guard, focus/aria-pressed, zero-block/unknown UI, and coordinated Escape", async () => {
    const ext4Root = makeVolumeInfo();
    const ext4Home = makeVolumeInfo({
      ID: "vol-home",
      DisplayName: "Home",
      DeviceName: "nvme0n1p3",
      MountPoint: "/home",
      FilesystemType: "ext4",
      SupportStatus: "supported",
      Accessible: true,
    });
    const zeroBlockVol = makeVolumeInfo({
      ID: "vol-zero",
      DisplayName: "zero-blocks",
      DeviceName: "sdc1",
      MountPoint: "/mnt/zero",
      FilesystemType: "unknown",
      SupportStatus: "unknown",
      SupportReason: "Filesystem type could not be determined.",
      Removable: "no",
      Accessible: true,
      Capacity: {
        Available: true,
        TotalBytes: 0,
        UsedBytes: 0,
        AvailableBytes: 0,
        ReservedBytes: 0,
      },
    });

    let resolveStart!: (snap: ScanSnapshot) => void;
    const pendingStart = new Promise<ScanSnapshot>((resolve) => {
      resolveStart = resolve;
    });

    callByIDMock
      .mockResolvedValueOnce(makeSnapshot())
      .mockReturnValueOnce(pendingStart);

    listVolumesMock
      .mockResolvedValueOnce(makeVolumeOverview({ Volumes: [ext4Root, ext4Home, zeroBlockVol] }))
      .mockResolvedValueOnce(makeVolumeOverview({ Volumes: [ext4Root, ext4Home, zeroBlockVol] }));

    render(<App />);
    await waitFor(() => {
      expect(screen.getByTestId("volumes-grid")).toBeTruthy();
    });

    // Zero-block + unknown filesystem card renders Capacity unavailable (no 0 B / progressbar) and does not claim "Internal".
    const zeroCard = screen.getByTestId("volume-card-vol-zero");
    expect(zeroCard.textContent).toContain("Unknown");
    expect(zeroCard.textContent).not.toContain("Internal");
    expect(zeroCard.textContent).not.toContain("Removable");
    expect(screen.getByTestId("volume-unavailable-vol-zero")).toBeTruthy();
    expect(zeroCard.querySelector('[role="progressbar"]')).toBeNull();
    expect((screen.getByRole("button", { name: "Select /mnt/zero for scan" }) as HTMLButtonElement).disabled).toBe(true);

    // Select for Scan sets rootPath, moves focus to #scan-root-input, and sets aria-pressed=true.
    const selectHomeBtn = screen.getByRole("button", { name: "Select /home for scan" });
    fireEvent.click(selectHomeBtn);
    const input = screen.getByLabelText("Scan Root Directory") as HTMLInputElement;
    expect(input.value).toBe("/home");
    expect(document.activeElement).toBe(input);
    expect(selectHomeBtn.getAttribute("aria-pressed")).toBe("true");

    // Rapid double-click across two direct Scan buttons: first claims in-flight for "/",
    // second for "/home" must be ignored without clobbering rootPath back to "/home".
    fireEvent.click(screen.getByRole("button", { name: "Scan /" }));
    fireEvent.click(screen.getByRole("button", { name: "Scan /home" }));
    expect(input.value).toBe("/");
    expect(callByIDMock).toHaveBeenCalledTimes(2); // initial GetScanStatus + single StartScan("/")

    await act(async () => {
      resolveStart(makeSnapshot({ ScanID: "scan-rapid-1", Status: "running", Phase: "analysis", Sequence: 2 }));
    });
    await waitFor(() => {
      expect(screen.getByTestId("scan-status").textContent).toBe("Scanning");
    });

    // Reverse AC-SA-02 independence: refreshing volumes during an active scan does not alter scan state or rootPath.
    fireEvent.click(screen.getByRole("button", { name: "Refresh Volumes" }));
    await waitFor(() => {
      expect(listVolumesMock).toHaveBeenCalledTimes(2);
    });
    expect(screen.getByTestId("scan-status").textContent).toBe("Scanning");
    expect(input.value).toBe("/");

    // Coordinated Escape: when both volume error and scan error are visible, first Escape
    // dismisses only the volume alert and second Escape dismisses the scan alert.
    listVolumesMock.mockRejectedValueOnce(new Error("app: volume discovery timed out"));
    callByIDMock.mockRejectedValueOnce(new Error("scan: cancel failed"));

    fireEvent.click(screen.getByRole("button", { name: "Refresh Volumes" }));
    fireEvent.click(screen.getByRole("button", { name: "Cancel Scan" }));
    await waitFor(() => {
      expect(screen.getByTestId("volumes-error")).toBeTruthy();
      expect(screen.getAllByRole("alert")).toHaveLength(2);
    });

    fireEvent.keyDown(window, { key: "Escape" });
    await waitFor(() => {
      expect(screen.queryByTestId("volumes-error")).toBeNull();
      expect(screen.getAllByRole("alert")).toHaveLength(1);
    });

    fireEvent.keyDown(window, { key: "Escape" });
    await waitFor(() => {
      expect(screen.queryAllByRole("alert")).toHaveLength(0);
    });
  });
});

describe("Phase 4A Largest Files Finder integration", () => {
  beforeEach(() => {
    listeners.clear();
    callByIDMock.mockReset();
    listVolumesMock.mockReset();
    queryLargestFilesMock.mockReset();
    queryDirectoryMock.mockReset();
    listVolumesMock.mockResolvedValue(makeVolumeOverview());
    queryDirectoryMock.mockImplementation(defaultDirectoryReply);
  });

  afterEach(() => {
    cleanup();
  });

  it("exposes strictly the narrow QueryLargestFiles RPC alongside ScanService and VolumeService", () => {
    expect(Object.keys(LargestFilesService).sort()).toEqual(["QueryLargestFiles"]);
    expect(Object.keys(ScanService).sort()).toEqual(["CancelScan", "GetScanStatus", "StartScan"]);
    expect(Object.keys(VolumeService).sort()).toEqual(["ListVolumes"]);
  });

  it("stays idle with zero queries, previews an active scan on demand, and auto-loads on completion", async () => {
    callByIDMock
      .mockResolvedValueOnce(makeSnapshot()) // hydrate idle
      .mockResolvedValueOnce(
        makeSnapshot({
          ScanID: "scan-4a-1",
          Status: "running",
          Phase: "analysis",
          Sequence: 1,
        })
      ); // StartScan("/home/user/videos")

    queryLargestFilesMock
      .mockResolvedValueOnce(
        makeLargestFilesResult({
          ScanID: "scan-4a-1",
          Status: "running",
          Partial: true,
          Metric: "logical",
          Files: [
            makeLargestFileItem({
              Path: "/home/user/videos/clip-in-progress.mkv",
              LogicalSizeBytes: 25 * 1024 * 1024,
              AllocatedSizeBytes: 25 * 1024 * 1024,
            }),
          ],
        })
      )
      .mockResolvedValueOnce(
        makeLargestFilesResult({
          ScanID: "scan-4a-1",
          Status: "complete",
          Partial: false,
          Metric: "logical",
          Files: [
            makeLargestFileItem({
              Path: "/home/user/videos/movie.mkv",
              LogicalSizeBytes: 500 * 1024 * 1024,
              AllocatedSizeBytes: 500 * 1024 * 1024,
            }),
          ],
        })
      );

    render(<App />);
    await waitFor(() => {
      expect(screen.getByTestId("largest-files-idle")).toBeTruthy();
    });
    expect(queryLargestFilesMock).not.toHaveBeenCalled();

    const input = screen.getByLabelText("Scan Root Directory");
    fireEvent.change(input, { target: { value: "/home/user/videos" } });
    fireEvent.click(screen.getByRole("button", { name: "Start Scan" }));

    await waitFor(() => {
      expect(screen.getByTestId("largest-files-active-prompt")).toBeTruthy();
    });
    expect(queryLargestFilesMock).not.toHaveBeenCalled();

    // Preview during running scan sends exactly one query and renders Partial banner.
    fireEvent.click(screen.getByRole("button", { name: "Preview Current Results" }));
    await waitFor(() => {
      expect(screen.getByTestId("largest-file-row-0").textContent).toContain(
        "/home/user/videos/clip-in-progress.mkv"
      );
    });
    expect(queryLargestFilesMock).toHaveBeenCalledTimes(1);
    expect(screen.getByTestId("largest-files-partial-banner").textContent).toContain(
      "still running"
    );

    // Transition to complete automatically reloads final authoritative page 1.
    act(() => {
      emitRuntimeEvent(ScanTerminal, {
        Snapshot: makeSnapshot({
          ScanID: "scan-4a-1",
          Status: "complete",
          Phase: "finalized",
          Sequence: 5,
          Files: 20,
          Directories: 3,
        }),
      } satisfies ScanTerminalEvent);
    });

    await waitFor(() => {
      expect(screen.getByTestId("largest-file-row-0").textContent).toContain(
        "/home/user/videos/movie.mkv"
      );
    });
    expect(queryLargestFilesMock).toHaveBeenCalledTimes(2);
    expect(screen.queryByTestId("largest-files-partial-banner")).toBeNull();
  });

  it("renders capped truncation, cursor pagination, hard links, unavailable allocation, metric switching, and threshold filtering", async () => {
    callByIDMock.mockResolvedValueOnce(
      makeSnapshot({
        ScanID: "scan-rich",
        Status: "complete",
        Phase: "finalized",
        Sequence: 8,
        Files: 500,
        Directories: 12,
      })
    );

    queryLargestFilesMock
      // 1. Initial logical page 1 (capped + more available + hardlink + unavailable alloc)
      .mockResolvedValueOnce(
        makeLargestFilesResult({
          ScanID: "scan-rich",
          Status: "complete",
          Partial: false,
          Metric: "logical",
          CandidateCapacity: 100,
          Truncated: true,
          MoreAvailable: true,
          NextCursor: "v1:2",
          AllocatedSizeUnavailableFiles: 2,
          Files: [
            makeLargestFileItem({
              Path: "/data/no-blocks.img",
              LogicalSizeBytes: 200 * 1024 * 1024,
              AllocatedSizeBytes: 0,
              AllocatedSizeAvailable: false,
            }),
            makeLargestFileItem({
              Path: "/data/link-copy.bin",
              LogicalSizeBytes: 100 * 1024 * 1024,
              AllocatedSizeBytes: 100 * 1024 * 1024,
              LinkCount: 2,
              Linked: true,
              CountedInTotals: false,
            }),
          ],
        })
      )
      // 2. Load More page 2
      .mockResolvedValueOnce(
        makeLargestFilesResult({
          ScanID: "scan-rich",
          Status: "complete",
          Partial: false,
          Metric: "logical",
          CandidateCapacity: 100,
          Truncated: true,
          MoreAvailable: false,
          NextCursor: "",
          AllocatedSizeUnavailableFiles: 2,
          Files: [
            makeLargestFileItem({
              Path: "/data/page2-file.bin",
              LogicalSizeBytes: 50 * 1024 * 1024,
              AllocatedSizeBytes: 50 * 1024 * 1024,
            }),
          ],
        })
      )
      // 3. Switch to allocated metric
      .mockResolvedValueOnce(
        makeLargestFilesResult({
          ScanID: "scan-rich",
          Status: "complete",
          Partial: false,
          Metric: "allocated",
          CandidateCapacity: 100,
          Truncated: false,
          MoreAvailable: false,
          NextCursor: "",
          AllocatedSizeUnavailableFiles: 2,
          Files: [
            makeLargestFileItem({
              Path: "/data/dense.bin",
              LogicalSizeBytes: 60 * 1024 * 1024,
              AllocatedSizeBytes: 120 * 1024 * 1024,
            }),
          ],
        })
      )
      // 4. Filter threshold >= 1 GiB -> empty state
      .mockResolvedValueOnce(
        makeLargestFilesResult({
          ScanID: "scan-rich",
          Status: "complete",
          Partial: false,
          Metric: "allocated",
          CandidateCapacity: 100,
          Truncated: false,
          MoreAvailable: false,
          NextCursor: "",
          AllocatedSizeUnavailableFiles: 2,
          Files: [],
        })
      )
      // 5. Reset threshold -> Any size
      .mockResolvedValueOnce(
        makeLargestFilesResult({
          ScanID: "scan-rich",
          Status: "complete",
          Partial: false,
          Metric: "allocated",
          CandidateCapacity: 100,
          Truncated: false,
          MoreAvailable: false,
          NextCursor: "",
          AllocatedSizeUnavailableFiles: 2,
          Files: [
            makeLargestFileItem({
              Path: "/data/dense.bin",
              LogicalSizeBytes: 60 * 1024 * 1024,
              AllocatedSizeBytes: 120 * 1024 * 1024,
            }),
          ],
        })
      );

    render(<App />);

    await waitFor(() => {
      expect(screen.getByTestId("largest-file-row-0")).toBeTruthy();
    });

    // Truncated banner, unavailable allocation notice, Unavailable cell, and hardlink tags.
    expect(screen.getByTestId("largest-files-truncated-banner").textContent).toContain("top 100");
    expect(screen.getByTestId("largest-files-unavailable-alloc-notice").textContent).toContain(
      "2 regular files lacked"
    );
    expect(screen.getByTestId("largest-file-row-0").textContent).toContain("Unavailable");
    expect(screen.getByTestId("largest-file-row-1").textContent).toContain("Hard link (2)");
    expect(screen.getByTestId("largest-file-row-1").textContent).toContain("Duplicate link");

    // Load More appends page 2 via cursor "v1:2" and hides button when MoreAvailable is false.
    fireEvent.click(screen.getByTestId("largest-files-load-more"));
    await waitFor(() => {
      expect(screen.getByTestId("largest-file-row-2").textContent).toContain("/data/page2-file.bin");
    });
    expect(queryLargestFilesMock).toHaveBeenNthCalledWith(2, QUERY_LARGEST_FILES_METHOD_ID, "scan-rich", {
      Metric: "logical",
      MinSizeBytes: 0,
      Cursor: "v1:2",
      Limit: 25,
    });
    expect(screen.queryByTestId("largest-files-load-more")).toBeNull();

    // Switch metric to Allocated Size.
    fireEvent.click(screen.getByTestId("largest-files-metric-allocated"));
    await waitFor(() => {
      expect(screen.getByTestId("largest-file-row-0").textContent).toContain("/data/dense.bin");
    });
    expect(screen.getByTestId("largest-files-unavailable-alloc-notice").textContent).toContain(
      "cannot be ranked by allocated size"
    );

    // Filter >= 1 GiB -> empty state with Show All Sizes reset button.
    fireEvent.change(screen.getByTestId("largest-files-threshold"), {
      target: { value: String(1024 * 1024 * 1024) },
    });
    await waitFor(() => {
      expect(screen.getByTestId("largest-files-empty").textContent).toContain("1.00 GiB");
    });

    fireEvent.click(screen.getByTestId("largest-files-reset-threshold"));
    await waitFor(() => {
      expect(screen.getByTestId("largest-file-row-0").textContent).toContain("/data/dense.bin");
    });
  });

  it("ignores out-of-order overlapping responses in StrictMode and clears old paths immediately on new scan", async () => {
    let resolveFirst!: (res: LargestFilesResult) => void;
    let resolveSecond!: (res: LargestFilesResult) => void;
    const firstPending = new Promise<LargestFilesResult>((resolve) => {
      resolveFirst = resolve;
    });
    const secondPending = new Promise<LargestFilesResult>((resolve) => {
      resolveSecond = resolve;
    });

    function StrictHarness({ scanID, status }: { scanID: string; status: string }) {
      const state = useLargestFiles(scanID, status);
      return (
        <LargestFilesSection
          scanID={scanID}
          scanStatus={status}
          metric={state.metric}
          minSizeBytes={state.minSizeBytes}
          appliedMinSizeBytes={state.appliedMinSizeBytes}
          files={state.files}
          meta={state.meta}
          loading={state.loading}
          loadingMore={state.loadingMore}
          hasLoaded={state.hasLoaded}
          canLoadMore={state.canLoadMore}
          error={state.error}
          onMetricChange={state.setMetric}
          onMinSizeChange={state.setMinSizeBytes}
          onReload={() => void state.loadFirstPage()}
          onLoadMore={() => void state.loadMore()}
          onDismissError={state.dismissError}
        />
      );
    }

    queryLargestFilesMock.mockReturnValueOnce(firstPending).mockReturnValueOnce(secondPending);

    const { rerender } = render(
      <StrictMode>
        <StrictHarness scanID="scan-strict" status="complete" />
      </StrictMode>
    );

    await waitFor(() => {
      expect(queryLargestFilesMock).toHaveBeenCalledTimes(2);
    });
    expect(screen.getByTestId("largest-files-loading")).toBeTruthy();

    await act(async () => {
      resolveSecond(
        makeLargestFilesResult({
          ScanID: "scan-strict",
          Files: [makeLargestFileItem({ Path: "/latest/winner.iso" })],
        })
      );
    });
    await waitFor(() => {
      expect(screen.getByTestId("largest-file-row-0").textContent).toContain("/latest/winner.iso");
    });

    // Late resolution of first overlapping request must not overwrite latest rows.
    await act(async () => {
      resolveFirst(
        makeLargestFilesResult({
          ScanID: "scan-strict",
          Files: [makeLargestFileItem({ Path: "/stale/loser.iso" })],
        })
      );
    });
    expect(screen.getByTestId("largest-file-row-0").textContent).toContain("/latest/winner.iso");
    expect(screen.queryByText("/stale/loser.iso")).toBeNull();

    // Switching to a new active scan immediately clears paths belonging to scan-strict.
    rerender(
      <StrictMode>
        <StrictHarness scanID="scan-next" status="running" />
      </StrictMode>
    );
    await waitFor(() => {
      expect(screen.getByTestId("largest-files-active-prompt")).toBeTruthy();
    });
    expect(screen.queryByText("/latest/winner.iso")).toBeNull();
  });

  it("discards a pending response from a previous scan session after a newer scan completes", async () => {
    let resolveScan1Query!: (res: LargestFilesResult) => void;
    const scan1Pending = new Promise<LargestFilesResult>((resolve) => {
      resolveScan1Query = resolve;
    });

    callByIDMock
      .mockResolvedValueOnce(
        makeSnapshot({
          ScanID: "scan-old",
          Status: "complete",
          Phase: "finalized",
          Sequence: 3,
        })
      )
      .mockResolvedValueOnce(
        makeSnapshot({
          ScanID: "scan-new",
          Status: "running",
          Phase: "discovery",
          Sequence: 1,
        })
      );

    queryLargestFilesMock
      .mockReturnValueOnce(scan1Pending)
      .mockResolvedValueOnce(
        makeLargestFilesResult({
          ScanID: "scan-new",
          Status: "complete",
          Partial: false,
          Files: [makeLargestFileItem({ Path: "/new-scan/current.bin" })],
        })
      );

    render(<App />);
    await waitFor(() => {
      expect(queryLargestFilesMock).toHaveBeenCalledTimes(1);
    });

    // Start scan-new while scan-old's query is still pending, then complete scan-new.
    const input = screen.getByLabelText("Scan Root Directory");
    fireEvent.change(input, { target: { value: "/new-scan" } });
    fireEvent.click(screen.getByRole("button", { name: "Start Scan" }));
    await waitFor(() => {
      expect(screen.getByTestId("scan-id").textContent).toBe("scan-new");
    });

    act(() => {
      emitRuntimeEvent(ScanTerminal, {
        Snapshot: makeSnapshot({
          ScanID: "scan-new",
          Status: "complete",
          Phase: "finalized",
          Sequence: 4,
          Files: 1,
          Directories: 1,
        }),
      } satisfies ScanTerminalEvent);
    });
    await waitFor(() => {
      expect(screen.getByTestId("largest-file-row-0").textContent).toContain("/new-scan/current.bin");
    });

    // Late resolution of scan-old's query must be ignored completely.
    await act(async () => {
      resolveScan1Query(
        makeLargestFilesResult({
          ScanID: "scan-old",
          Status: "complete",
          Partial: false,
          Files: [makeLargestFileItem({ Path: "/old-scan/leaked.bin" })],
        })
      );
    });
    expect(screen.getByTestId("largest-file-row-0").textContent).toContain("/new-scan/current.bin");
    expect(screen.queryByText("/old-scan/leaked.bin")).toBeNull();
  });

  it("handles stale/evicted session errors, Retry, Escape dismissal, mismatched ScanID rejection, and unmount cleanup", async () => {
    let resolveLate!: (res: LargestFilesResult) => void;
    const latePending = new Promise<LargestFilesResult>((resolve) => {
      resolveLate = resolve;
    });

    callByIDMock.mockResolvedValueOnce(
      makeSnapshot({
        ScanID: "scan-evicted",
        Status: "partial",
        Phase: "finalized",
        Sequence: 6,
      })
    );

    queryLargestFilesMock
      .mockRejectedValueOnce(new Error("scan: scan not found"))
      .mockResolvedValueOnce(
        // Mismatched ScanID payload must be ignored without corrupting UI.
        makeLargestFilesResult({
          ScanID: "scan-foreign-id",
          Status: "complete",
          Partial: false,
          Files: [makeLargestFileItem({ Path: "/foreign/secret.bin" })],
        })
      )
      .mockResolvedValueOnce(
        makeLargestFilesResult({
          ScanID: "scan-evicted",
          Status: "partial",
          Partial: true,
          Files: [makeLargestFileItem({ Path: "/evicted/recovered.bin" })],
        })
      )
      .mockReturnValueOnce(latePending);

    const { unmount } = render(<App />);

    await waitFor(() => {
      expect(screen.getByTestId("largest-files-error").textContent).toContain(
        "no longer retained in memory"
      );
    });

    // Escape dismisses the largest-files error alert.
    fireEvent.keyDown(window, { key: "Escape" });
    await waitFor(() => {
      expect(screen.queryByTestId("largest-files-error")).toBeNull();
    });

    // Refresh gets mismatched ScanID -> must be discarded.
    fireEvent.click(screen.getByTestId("largest-files-reload"));
    await waitFor(() => {
      expect(queryLargestFilesMock).toHaveBeenCalledTimes(2);
    });
    expect(screen.queryByText("/foreign/secret.bin")).toBeNull();

    // Next Refresh succeeds with matching ScanID and partial status caveat.
    fireEvent.click(screen.getByTestId("largest-files-reload"));
    await waitFor(() => {
      expect(screen.getByTestId("largest-file-row-0").textContent).toContain(
        "/evicted/recovered.bin"
      );
    });
    expect(screen.getByTestId("largest-files-partial-banner").textContent).toContain(
      "Partial scan"
    );

    // Unmount while a query is in-flight must not throw when it settles later.
    fireEvent.click(screen.getByTestId("largest-files-reload"));
    unmount();
    await act(async () => {
      resolveLate(
        makeLargestFilesResult({
          ScanID: "scan-evicted",
          Files: [makeLargestFileItem({ Path: "/after-unmount.bin" })],
        })
      );
    });
  });

  it("prevents cross-filter Load More corruption and stale empty-state text after failed filter switches (F-01, F-05)", async () => {
    callByIDMock.mockResolvedValueOnce(
      makeSnapshot({
        ScanID: "scan-filter-err",
        Status: "complete",
        Phase: "finalized",
        Sequence: 4,
      })
    );

    queryLargestFilesMock
      // 1. Initial logical page 1 with MoreAvailable=true
      .mockResolvedValueOnce(
        makeLargestFilesResult({
          ScanID: "scan-filter-err",
          Metric: "logical",
          MoreAvailable: true,
          NextCursor: "v1:1",
          Files: [makeLargestFileItem({ Path: "/logical/first.bin" })],
        })
      )
      // 2. Switch to allocated fails transiently
      .mockRejectedValueOnce(new Error("bridge busy"))
      // 3. Click Retry inside alert recovers allocated view
      .mockResolvedValueOnce(
        makeLargestFilesResult({
          ScanID: "scan-filter-err",
          Metric: "allocated",
          MoreAvailable: false,
          NextCursor: "",
          Files: [],
        })
      )
      // 4. Filter >= 1 GiB returns empty
      .mockResolvedValueOnce(
        makeLargestFilesResult({
          ScanID: "scan-filter-err",
          Metric: "allocated",
          MoreAvailable: false,
          NextCursor: "",
          Files: [],
        })
      )
      // 5. Clicking Show All Sizes fails transiently -> applied threshold copy must stay honest
      .mockRejectedValueOnce(new Error("transient failure"));

    render(<App />);
    await waitFor(() => {
      expect(screen.getByTestId("largest-files-load-more")).toBeTruthy();
    });

    // Switch to Allocated Size -> fails -> Load More must NOT remain available for old logical cursor.
    fireEvent.click(screen.getByTestId("largest-files-metric-allocated"));
    await waitFor(() => {
      expect(screen.getByTestId("largest-files-error").textContent).toContain("bridge busy");
    });
    expect(screen.queryByTestId("largest-files-load-more")).toBeNull();
    expect(screen.getByTestId("largest-file-row-0").textContent).toContain("/logical/first.bin");

    // Click Retry button explicitly (with contextual aria-label) to recover.
    fireEvent.click(screen.getByRole("button", { name: "Retry loading largest files" }));
    await waitFor(() => {
      expect(screen.queryByTestId("largest-files-error")).toBeNull();
      expect(screen.getByTestId("largest-files-empty").textContent).toContain(
        "No regular files were recorded"
      );
    });

    // Apply >= 1 GiB threshold -> empty threshold message shown.
    fireEvent.change(screen.getByTestId("largest-files-threshold"), {
      target: { value: String(1024 * 1024 * 1024) },
    });
    await waitFor(() => {
      expect(screen.getByTestId("largest-files-empty").textContent).toContain("1.00 GiB");
    });

    // Click Show All Sizes -> fails -> empty copy must STILL refer to 1.00 GiB, not "No regular files".
    fireEvent.click(screen.getByTestId("largest-files-reset-threshold"));
    await waitFor(() => {
      expect(screen.getByTestId("largest-files-error").textContent).toContain("transient failure");
    });
    expect(screen.getByTestId("largest-files-empty").textContent).toContain("1.00 GiB");
    expect(screen.getByTestId("largest-files-empty").textContent).not.toContain(
      "No regular files were recorded"
    );

    // Click Dismiss button explicitly (with contextual aria-label).
    fireEvent.click(screen.getByRole("button", { name: "Dismiss largest files error" }));
    expect(screen.queryByTestId("largest-files-error")).toBeNull();
  });

  it("synchronously clears previous scan paths on ScanID transition, hides Load More in active preview, handles Load More failure/dedup, LinkCount=0, a11y, and lifecycle caveats (F-02, F-03, F-04, F-06, F-07)", async () => {
    let resolvePage2!: (res: LargestFilesResult) => void;
    const pendingPage2 = new Promise<LargestFilesResult>((resolve) => {
      resolvePage2 = resolve;
    });

    const renderedPathsDuringTransition: string[] = [];
    function TransitionProbe({ scanID, status }: { scanID: string; status: string }) {
      const state = useLargestFiles(scanID, status);
      if (scanID === "scan-b") {
        renderedPathsDuringTransition.push(...state.files.map((f) => f.Path));
      }
      return (
        <LargestFilesSection
          scanID={scanID}
          scanStatus={status}
          metric={state.metric}
          minSizeBytes={state.minSizeBytes}
          appliedMinSizeBytes={state.appliedMinSizeBytes}
          files={state.files}
          meta={state.meta}
          loading={state.loading}
          loadingMore={state.loadingMore}
          hasLoaded={state.hasLoaded}
          canLoadMore={state.canLoadMore}
          error={state.error}
          onMetricChange={state.setMetric}
          onMinSizeChange={state.setMinSizeBytes}
          onReload={() => void state.loadFirstPage()}
          onLoadMore={() => void state.loadMore()}
          onDismissError={state.dismissError}
        />
      );
    }

    queryLargestFilesMock
      // 1. scan-a complete with LinkCount=0 entry + MoreAvailable=true
      .mockResolvedValueOnce(
        makeLargestFilesResult({
          ScanID: "scan-a",
          Status: "complete",
          Partial: false,
          Metric: "logical",
          MoreAvailable: true,
          NextCursor: "v1:1",
          Files: [
            makeLargestFileItem({
              Path: "/scan-a/unknown-links.bin",
              LinkCount: 0,
              Linked: false,
              CountedInTotals: true,
            }),
          ],
        })
      )
      // 2. Load More fails with invalid cursor -> preserves page-1 rows
      .mockRejectedValueOnce(new Error("analyzer: invalid query cursor"))
      // 3. Load More retry stays pending to verify double-click deduplication & aria-busy
      .mockReturnValueOnce(pendingPage2)
      // 4. Active preview on scan-b with MoreAvailable=true -> Load More hidden during active scan
      .mockResolvedValueOnce(
        makeLargestFilesResult({
          ScanID: "scan-b",
          Status: "running",
          Partial: true,
          Metric: "logical",
          MoreAvailable: true,
          NextCursor: "v1:1",
          Files: [makeLargestFileItem({ Path: "/scan-b/live.bin" })],
        })
      )
      // 5. scan-b cancelled -> auto-loads cancelled caveat
      .mockResolvedValueOnce(
        makeLargestFilesResult({
          ScanID: "scan-b",
          Status: "cancelled",
          Partial: true,
          Metric: "logical",
          MoreAvailable: false,
          NextCursor: "",
          Files: [makeLargestFileItem({ Path: "/scan-b/cancelled.bin" })],
        })
      )
      // 6. scan-c failed -> auto-loads failed caveat + all allocation unavailable empty state
      .mockResolvedValueOnce(
        makeLargestFilesResult({
          ScanID: "scan-c",
          Status: "failed",
          Partial: true,
          Metric: "allocated",
          AllocatedSizeUnavailableFiles: 4,
          Files: [],
        })
      );

    const { rerender } = render(<TransitionProbe scanID="scan-a" status="complete" />);

    await waitFor(() => {
      expect(screen.getByTestId("largest-file-row-0")).toBeTruthy();
    });

    // F-03: LinkCount === 0 must NOT be labeled "Single path".
    expect(screen.getByTestId("largest-file-row-0").textContent).toContain("Link count unavailable");
    expect(screen.getByTestId("largest-file-row-0").textContent).not.toContain("Single path");

    // F-06: aria-sort reflects active logical metric and aria-pressed matches toggle.
    expect(screen.getByRole("columnheader", { name: "Logical Size" }).getAttribute("aria-sort")).toBe(
      "descending"
    );
    expect(
      screen.getByRole("columnheader", { name: "Allocated Size" }).getAttribute("aria-sort")
    ).toBe("none");
    expect(screen.getByTestId("largest-files-metric-logical").getAttribute("aria-pressed")).toBe(
      "true"
    );
    expect(screen.getByTestId("largest-files-section").getAttribute("aria-busy")).toBe("false");

    // Load More error preserves page-1 rows and reports cursor error.
    fireEvent.click(screen.getByTestId("largest-files-load-more"));
    await waitFor(() => {
      expect(screen.getByTestId("largest-files-error").textContent).toContain(
        "Pagination cursor is no longer valid"
      );
    });
    expect(screen.getByTestId("largest-file-row-0").textContent).toContain(
      "/scan-a/unknown-links.bin"
    );

    // Double-click Load More deduplicates in-flight append and sets aria-busy="true".
    const loadMoreBtn = screen.getByTestId("largest-files-load-more");
    fireEvent.click(loadMoreBtn);
    fireEvent.click(loadMoreBtn);
    expect(queryLargestFilesMock).toHaveBeenCalledTimes(3);
    expect(screen.getByTestId("largest-files-section").getAttribute("aria-busy")).toBe("true");

    await act(async () => {
      resolvePage2(
        makeLargestFilesResult({
          ScanID: "scan-a",
          Status: "complete",
          MoreAvailable: false,
          Files: [makeLargestFileItem({ Path: "/scan-a/page2.bin" })],
        })
      );
    });
    await waitFor(() => {
      expect(screen.getByTestId("largest-file-row-1").textContent).toContain("/scan-a/page2.bin");
    });

    // F-02: Switching to scan-b must synchronously expose zero paths from scan-a on the first render.
    rerender(<TransitionProbe scanID="scan-b" status="running" />);
    expect(renderedPathsDuringTransition).toEqual([]);
    expect(screen.queryByText("/scan-a/unknown-links.bin")).toBeNull();

    // F-04: Active-scan preview hides Load More even when MoreAvailable=true.
    fireEvent.click(screen.getByRole("button", { name: "Preview Current Results" }));
    await waitFor(() => {
      expect(screen.getByTestId("largest-file-row-0").textContent).toContain("/scan-b/live.bin");
    });
    expect(screen.queryByTestId("largest-files-load-more")).toBeNull();
    expect(screen.getByTestId("largest-files-footer-meta").textContent).toContain(
      "pagination enables when scan finishes"
    );

    // Transition running -> cancelling does NOT trigger an extra RPC; -> cancelled auto-loads once.
    const callsBeforeCancelling = queryLargestFilesMock.mock.calls.length;
    rerender(<TransitionProbe scanID="scan-b" status="cancelling" />);
    expect(queryLargestFilesMock).toHaveBeenCalledTimes(callsBeforeCancelling);

    rerender(<TransitionProbe scanID="scan-b" status="cancelled" />);
    await waitFor(() => {
      expect(screen.getByTestId("largest-file-row-0").textContent).toContain(
        "/scan-b/cancelled.bin"
      );
    });
    expect(screen.getByTestId("largest-files-partial-banner").textContent).toContain(
      "cancelled before finishing"
    );

    // Failed scan with all allocation unavailable under allocated metric renders honest empty copy.
    rerender(<TransitionProbe scanID="scan-c" status="failed" />);
    await waitFor(() => {
      expect(screen.getByTestId("largest-files-partial-banner").textContent).toContain(
        "failed before completion"
      );
    });
    expect(screen.getByTestId("largest-files-empty").textContent).toContain(
      "No regular files with trustworthy allocated-block metadata"
    );
  });

  it("coordinates window Escape across all three alert panels (focused largest-files alert first, then top-down)", async () => {
    listVolumesMock.mockRejectedValueOnce(new Error("app: volume discovery timed out"));
    callByIDMock
      .mockResolvedValueOnce(
        makeSnapshot({
          ScanID: "scan-3alerts",
          Status: "complete",
          Phase: "finalized",
          Sequence: 5,
        })
      )
      .mockRejectedValueOnce(new Error("bridge timeout")); // Refresh scan error
    queryLargestFilesMock.mockRejectedValueOnce(new Error("scan: scan not found"));

    render(<App />);

    await waitFor(() => {
      expect(screen.getByTestId("volumes-error")).toBeTruthy();
      expect(screen.getByTestId("largest-files-error")).toBeTruthy();
    });

    fireEvent.click(screen.getByRole("button", { name: "Refresh" }));
    await waitFor(() => {
      expect(screen.getAllByRole("alert")).toHaveLength(3);
    });

    // Focus inside .largest-files-alert -> Escape dismisses ONLY largest-files alert first.
    const dismissLargestBtn = screen.getByRole("button", { name: "Dismiss largest files error" });
    dismissLargestBtn.focus();
    fireEvent.keyDown(window, { key: "Escape" });
    await waitFor(() => {
      expect(screen.queryByTestId("largest-files-error")).toBeNull();
      expect(screen.getAllByRole("alert")).toHaveLength(2);
    });

    // Next Escape dismisses volume alert (top-down), final Escape dismisses scan alert.
    fireEvent.keyDown(window, { key: "Escape" });
    await waitFor(() => {
      expect(screen.queryByTestId("volumes-error")).toBeNull();
      expect(screen.getAllByRole("alert")).toHaveLength(1);
    });

    fireEvent.keyDown(window, { key: "Escape" });
    await waitFor(() => {
      expect(screen.queryAllByRole("alert")).toHaveLength(0);
    });
  });
});

describe("Phase 4B Directory Insights Explorer integration", () => {
  beforeEach(() => {
    listeners.clear();
    callByIDMock.mockReset();
    listVolumesMock.mockReset();
    queryLargestFilesMock.mockReset();
    queryDirectoryMock.mockReset();
    listVolumesMock.mockResolvedValue(makeVolumeOverview());
    queryLargestFilesMock.mockImplementation(defaultLargestFilesReply);
  });

  afterEach(() => {
    cleanup();
  });

  it("exposes strictly the narrow QueryDirectory RPC alongside ScanService, VolumeService, and LargestFilesService", () => {
    expect(Object.keys(DirectoryInsightsService).sort()).toEqual(["QueryDirectory"]);
    expect(Object.keys(LargestFilesService).sort()).toEqual(["QueryLargestFiles"]);
    expect(Object.keys(ScanService).sort()).toEqual(["CancelScan", "GetScanStatus", "StartScan"]);
    expect(Object.keys(VolumeService).sort()).toEqual(["ListVolumes"]);
  });

  it("drills into child directories, navigates via breadcrumbs and Up to Parent, switches metrics, and paginates with Load More", async () => {
    callByIDMock.mockResolvedValueOnce(
      makeSnapshot({
        ScanID: "scan-dir-1",
        Status: "complete",
        Phase: "finalized",
        Sequence: 7,
        Files: 50,
        Directories: 4,
      })
    );

    queryDirectoryMock
      // 1. Root page 1 (MoreAvailable=true, capped omitted summary)
      .mockResolvedValueOnce(
        makeDirectoryResult({
          ScanID: "scan-dir-1",
          RootPath: "/data",
          Metric: "logical",
          Directory: makeDirectorySummary({
            Path: "/data",
            Name: "/data",
            ParentPath: "",
            DirectChildrenTruncated: true,
            OmittedDirectEntries: 12,
            OmittedDirectLogicalBytes: 5 * 1024 * 1024,
            OmittedDirectAllocatedBytes: 6 * 1024 * 1024,
            OmittedDirectDedupLogicalBytes: 4 * 1024 * 1024,
            OmittedDirectDedupAllocatedBytes: 5 * 1024 * 1024,
          }),
          Ancestors: [{ Name: "/data", Path: "/data" }],
          Children: [
            makeDirectoryChild({
              Name: "docs",
              Path: "/data/docs",
              Kind: "directory",
              Navigable: true,
            }),
          ],
          TotalRetainedChildren: 2,
          MoreAvailable: true,
          NextCursor: "v1:1",
        })
      )
      // 2. Root page 2 via Load More
      .mockResolvedValueOnce(
        makeDirectoryResult({
          ScanID: "scan-dir-1",
          RootPath: "/data",
          Metric: "logical",
          Directory: makeDirectorySummary({ Path: "/data", Name: "/data", ParentPath: "" }),
          Ancestors: [{ Name: "/data", Path: "/data" }],
          Children: [
            makeDirectoryChild({
              Name: "shared.bin",
              Path: "/data/shared.bin",
              Kind: "regular",
              Navigable: false,
              LinkCount: 2,
              Linked: true,
              CountedInTotals: false,
            }),
          ],
          TotalRetainedChildren: 2,
          MoreAvailable: false,
          NextCursor: "",
        })
      )
      // 3. Drill into /data/docs
      .mockResolvedValueOnce(
        makeDirectoryResult({
          ScanID: "scan-dir-1",
          RootPath: "/data",
          Metric: "logical",
          Directory: makeDirectorySummary({
            Path: "/data/docs",
            Name: "docs",
            ParentPath: "/data",
            Depth: 1,
          }),
          Ancestors: [
            { Name: "/data", Path: "/data" },
            { Name: "docs", Path: "/data/docs" },
          ],
          Children: [
            makeDirectoryChild({
              Name: "notes.txt",
              Path: "/data/docs/notes.txt",
              Kind: "regular",
              Navigable: false,
              LinkCount: 0,
              Linked: false,
              CountedInTotals: true,
              AllocatedSizeState: "unavailable",
            }),
          ],
          TotalRetainedChildren: 1,
          MoreAvailable: false,
        })
      )
      // 4. Switch to Allocated Size inside /data/docs
      .mockResolvedValueOnce(
        makeDirectoryResult({
          ScanID: "scan-dir-1",
          RootPath: "/data",
          Metric: "allocated",
          Directory: makeDirectorySummary({
            Path: "/data/docs",
            Name: "docs",
            ParentPath: "/data",
            Depth: 1,
            AllocatedSizeState: "unavailable",
            AllocatedUnavailableFiles: 1,
          }),
          Ancestors: [
            { Name: "/data", Path: "/data" },
            { Name: "docs", Path: "/data/docs" },
          ],
          Children: [
            makeDirectoryChild({
              Name: "notes.txt",
              Path: "/data/docs/notes.txt",
              Kind: "regular",
              Navigable: false,
              LinkCount: 0,
              Linked: false,
              CountedInTotals: true,
              AllocatedSizeState: "unavailable",
            }),
          ],
          TotalRetainedChildren: 1,
        })
      )
      // 5. Up to Parent -> /data
      .mockResolvedValueOnce(
        makeDirectoryResult({
          ScanID: "scan-dir-1",
          RootPath: "/data",
          Metric: "allocated",
          Directory: makeDirectorySummary({ Path: "/data", Name: "/data", ParentPath: "" }),
          Ancestors: [{ Name: "/data", Path: "/data" }],
          Children: [makeDirectoryChild({ Name: "docs", Path: "/data/docs" })],
          TotalRetainedChildren: 1,
        })
      );

    render(<App />);
    await waitFor(() => {
      expect(screen.getByTestId("dir-child-row-0")).toBeTruthy();
    });

    // Omitted reconciliation banner is visible and Up to Parent is disabled at root.
    expect(screen.getByTestId("dir-children-omitted-banner").textContent).toContain("12");
    expect((screen.getByTestId("dir-parent-btn") as HTMLButtonElement).disabled).toBe(true);

    // Load More appends page 2 via cursor "v1:1" and shows hard-link/duplicate badges.
    fireEvent.click(screen.getByTestId("dir-load-more"));
    await waitFor(() => {
      expect(screen.getByTestId("dir-child-row-1").textContent).toContain("shared.bin");
    });
    expect(screen.getByTestId("dir-child-row-1").textContent).toContain("Hard link (2)");
    expect(screen.getByTestId("dir-child-row-1").textContent).toContain("Duplicate link");

    // Drill into /data/docs -> breadcrumbs update, Up to Parent enabled, LinkCount=0 & Unavailable shown honestly.
    fireEvent.click(screen.getByRole("button", { name: "Open directory docs" }));
    await waitFor(() => {
      expect(screen.getByTestId("dir-breadcrumbs").textContent).toContain("docs");
      expect(screen.getByTestId("dir-child-row-0").textContent).toContain("notes.txt");
    });
    expect((screen.getByTestId("dir-parent-btn") as HTMLButtonElement).disabled).toBe(false);
    expect(screen.getByTestId("dir-child-row-0").textContent).toContain("Link count unavailable");
    expect(screen.getByTestId("dir-child-row-0").textContent).toContain("Unavailable");

    // Switch metric to Allocated Size -> aria-sort updates and summary shows Unavailable (never 0 B).
    fireEvent.click(screen.getByTestId("dir-metric-allocated"));
    await waitFor(() => {
      expect(screen.getByTestId("dir-summary-allocated").textContent).toBe("Unavailable");
    });
    expect(screen.getByTestId("dir-alloc-unavailable-banner")).toBeTruthy();

    // Up to Parent returns to /data.
    fireEvent.click(screen.getByTestId("dir-parent-btn"));
    await waitFor(() => {
      expect((screen.getByTestId("dir-parent-btn") as HTMLButtonElement).disabled).toBe(true);
    });
  });

  it("renders unreadable directory as Unknown (never 0 B), disables pagination in live active preview, guards ScanID synchronously, and handles evicted index + 4-alert Escape", async () => {
    let resolveFirst!: (res: DirectoryResult) => void;
    let resolveSecond!: (res: DirectoryResult) => void;
    const firstPending = new Promise<DirectoryResult>((resolve) => {
      resolveFirst = resolve;
    });
    const secondPending = new Promise<DirectoryResult>((resolve) => {
      resolveSecond = resolve;
    });

    const pathsSeenOnScanB: string[] = [];
    function DirHarness({ scanID, status }: { scanID: string; status: string }) {
      const state = useDirectoryInsights(scanID, status);
      if (scanID === "scan-b") {
        pathsSeenOnScanB.push(...state.children.map((c) => c.Path));
      }
      return (
        <DirectoryInsightsSection
          scanID={scanID}
          scanStatus={status}
          metric={state.metric}
          result={state.result}
          ancestors={state.ancestors}
          children={state.children}
          loading={state.loading}
          loadingMore={state.loadingMore}
          hasLoaded={state.hasLoaded}
          canLoadMore={state.canLoadMore}
          error={state.error}
          onMetricChange={state.setMetric}
          onNavigateTo={state.navigateTo}
          onNavigateUp={state.navigateUp}
          onReload={() => void state.loadFirstPage()}
          onLoadMore={() => void state.loadMore()}
          onDismissError={state.dismissError}
        />
      );
    }

    queryDirectoryMock
      .mockReturnValueOnce(firstPending)
      .mockReturnValueOnce(secondPending)
      // Live preview on scan-b with MoreAvailable=true -> Load More disabled
      .mockResolvedValueOnce(
        makeDirectoryResult({
          ScanID: "scan-b",
          Status: "running",
          Partial: true,
          Directory: makeDirectorySummary({
            Path: "/live",
            Name: "/live",
            Completeness: "lower_bound",
          }),
          Ancestors: [{ Name: "/live", Path: "/live" }],
          Children: [makeDirectoryChild({ Name: "sub", Path: "/live/sub" })],
          TotalRetainedChildren: 2,
          MoreAvailable: true,
          NextCursor: "v1:1",
        })
      );

    const { rerender, unmount } = render(
      <StrictMode>
        <DirHarness scanID="scan-a" status="partial" />
      </StrictMode>
    );

    await waitFor(() => {
      expect(queryDirectoryMock).toHaveBeenCalledTimes(2);
    });

    // Resolve newer StrictMode request with an unreadable directory.
    await act(async () => {
      resolveSecond(
        makeDirectoryResult({
          ScanID: "scan-a",
          Status: "partial",
          Partial: true,
          Directory: makeDirectorySummary({
            Path: "/data/locked",
            Name: "locked",
            ParentPath: "/data",
            AccessState: "unreadable",
            SizeKnown: false,
            Completeness: "unreadable",
            AllocatedSizeState: "unavailable",
            EntryErrorClass: "permission_denied",
            EntryErrorOp: "open_dir",
            SubtreeErrorCount: 1,
            InaccessibleDirectoryCount: 1,
          }),
          Ancestors: [
            { Name: "/data", Path: "/data" },
            { Name: "locked", Path: "/data/locked" },
          ],
          Children: [],
          TotalRetainedChildren: 0,
        })
      );
    });

    await waitFor(() => {
      expect(screen.getByTestId("dir-unreadable-banner")).toBeTruthy();
    });
    expect(screen.getByTestId("dir-summary-logical").textContent).toBe("Unknown");
    expect(screen.getByTestId("dir-summary-allocated").textContent).toBe("Unknown");
    expect(screen.getByTestId("dir-summary-counts").textContent).toBe("Unknown");

    // Stale first StrictMode response must not overwrite unreadable state.
    await act(async () => {
      resolveFirst(
        makeDirectoryResult({
          ScanID: "scan-a",
          Children: [makeDirectoryChild({ Name: "stale.bin", Path: "/stale.bin", Kind: "regular", Navigable: false })],
          TotalRetainedChildren: 1,
        })
      );
    });
    expect(screen.queryByText("stale.bin")).toBeNull();
    expect(screen.getByTestId("dir-unreadable-banner")).toBeTruthy();

    // Switching to scan-b synchronously clears prior-scan state (zero 1-frame flash).
    rerender(
      <StrictMode>
        <DirHarness scanID="scan-b" status="running" />
      </StrictMode>
    );
    expect(pathsSeenOnScanB).toEqual([]);
    expect(screen.getByTestId("dir-active-prompt")).toBeTruthy();

    // Opt-in live preview hides Load More even when MoreAvailable=true.
    fireEvent.click(screen.getByRole("button", { name: "Preview Directory Tree" }));
    await waitFor(() => {
      expect(screen.getByTestId("dir-child-row-0").textContent).toContain("sub");
    });
    expect(screen.queryByTestId("dir-load-more")).toBeNull();
    expect(screen.getByTestId("dir-footer-meta").textContent).toContain(
      "pagination enables when scan finishes"
    );
    unmount();

    // Full App test for evicted directory index + 4-alert coordinated Escape dismissal.
    listVolumesMock.mockRejectedValueOnce(new Error("app: volume discovery timed out"));
    callByIDMock
      .mockResolvedValueOnce(
        makeSnapshot({
          ScanID: "scan-4alerts",
          Status: "complete",
          Phase: "finalized",
          Sequence: 5,
        })
      )
      .mockRejectedValueOnce(new Error("bridge timeout"));
    queryDirectoryMock.mockRejectedValueOnce(new Error("analyzer: directory index unavailable"));
    queryLargestFilesMock.mockRejectedValueOnce(new Error("scan: scan not found"));

    render(<App />);
    await waitFor(() => {
      expect(screen.getByTestId("dir-error").textContent).toContain("most recent completed scan");
      expect(screen.getByTestId("volumes-error")).toBeTruthy();
      expect(screen.getByTestId("largest-files-error")).toBeTruthy();
    });
    fireEvent.click(screen.getByRole("button", { name: "Refresh" }));
    await waitFor(() => {
      expect(screen.getAllByRole("alert")).toHaveLength(4);
    });

    // Focus inside .directory-insights-alert -> Escape dismisses ONLY directory alert first.
    screen.getByRole("button", { name: "Dismiss directory error" }).focus();
    fireEvent.keyDown(window, { key: "Escape" });
    await waitFor(() => {
      expect(screen.queryByTestId("dir-error")).toBeNull();
      expect(screen.getAllByRole("alert")).toHaveLength(3);
    });
  });

  it("handles failed navigation recovery without dead re-clicks, breadcrumb navigation, Load More errors/dedup, Subtree Errors copy, deduplicated omitted allocated bytes, a11y, and XSS-safe names (M-1..M-5)", async () => {
    let resolvePage2!: (res: DirectoryResult) => void;
    const pendingPage2 = new Promise<DirectoryResult>((resolve) => {
      resolvePage2 = resolve;
    });

    callByIDMock.mockResolvedValueOnce(
      makeSnapshot({
        ScanID: "scan-m-fixes",
        Status: "partial",
        Phase: "finalized",
        Sequence: 9,
      })
    );

    queryDirectoryMock
      // 1. Initial root with stat_entry error (SubtreeErrorCount=3, InaccessibleDirectoryCount=0),
      //    omitted dedup allocated bytes, index cap, HTML-like child name, error/symlink/partial rows.
      .mockResolvedValueOnce(
        makeDirectoryResult({
          ScanID: "scan-m-fixes",
          Status: "partial",
          Partial: true,
          Metric: "logical",
          DirectoryIndexTruncated: true,
          Directory: makeDirectorySummary({
            Path: "/data",
            Name: "/data",
            ParentPath: "",
            Completeness: "lower_bound",
            SubtreeErrorCount: 3,
            DirectErrorCount: 3,
            InaccessibleDirectoryCount: 0,
            IndexTruncated: true,
            OmittedSubdirectories: 4,
            DirectChildrenTruncated: true,
            OmittedDirectEntries: 10,
            OmittedDirectLogicalBytes: 8 * 1024 * 1024,
            OmittedDirectAllocatedBytes: 12 * 1024 * 1024,
            OmittedDirectDedupLogicalBytes: 6 * 1024 * 1024,
            OmittedDirectDedupAllocatedBytes: 7 * 1024 * 1024,
          }),
          Ancestors: [{ Name: "/data", Path: "/data" }],
          Children: [
            makeDirectoryChild({
              Name: "<img src=x onerror=alert(1)>",
              Path: "/data/<img src=x onerror=alert(1)>",
              Kind: "directory",
              Navigable: true,
              AllocatedSizeState: "partial",
              Completeness: "lower_bound",
              ErrorCount: 2,
            }),
            makeDirectoryChild({
              Name: "broken.lnk",
              Path: "/data/broken.lnk",
              Kind: "symlink",
              Navigable: false,
            }),
            makeDirectoryChild({
              Name: "bad.dat",
              Path: "/data/bad.dat",
              Kind: "error",
              Navigable: false,
              SizeKnown: false,
              AllocatedSizeState: "unavailable",
              Completeness: "unreadable",
              ErrorCount: 1,
              ErrorClass: "io",
              ErrorOp: "stat_entry",
            }),
          ],
          TotalRetainedChildren: 4,
          MoreAvailable: true,
          NextCursor: "v1:3",
        })
      )
      // 2. Drill into child fails -> Load More must hide, re-click must NOT dead-click
      .mockRejectedValueOnce(new Error("analyzer: directory not found"))
      // 3. Re-clicking child succeeds (proving M-1 navVersion prevents dead re-click)
      .mockResolvedValueOnce(
        makeDirectoryResult({
          ScanID: "scan-m-fixes",
          Status: "partial",
          Partial: true,
          Metric: "logical",
          Directory: makeDirectorySummary({
            Path: "/data/<img src=x onerror=alert(1)>",
            Name: "<img src=x onerror=alert(1)>",
            ParentPath: "/data",
            Depth: 1,
            DirectChildrenTruncated: true,
            OmittedDirectEntries: 5,
          }),
          Ancestors: [
            { Name: "/data", Path: "/data" },
            { Name: "<img src=x onerror=alert(1)>", Path: "/data/<img src=x onerror=alert(1)>" },
          ],
          Children: [],
          TotalRetainedChildren: 0,
        })
      )
      // 4. Breadcrumb click back to /data succeeds with MoreAvailable=true
      .mockResolvedValueOnce(
        makeDirectoryResult({
          ScanID: "scan-m-fixes",
          Status: "partial",
          Partial: true,
          Metric: "logical",
          Directory: makeDirectorySummary({ Path: "/data", Name: "/data", ParentPath: "" }),
          Ancestors: [{ Name: "/data", Path: "/data" }],
          Children: [makeDirectoryChild({ Name: "docs", Path: "/data/docs" })],
          TotalRetainedChildren: 2,
          MoreAvailable: true,
          NextCursor: "v1:1",
        })
      )
      // 5. Failed navigation to /data/docs -> Dismiss must revert currentPath back to /data & restore Load More without extra fetch
      .mockRejectedValueOnce(new Error("bridge transient error"))
      // 6. Load More fails with invalid query cursor -> page-1 rows stay visible
      .mockRejectedValueOnce(new Error("analyzer: invalid query cursor"))
      // 7. Load More retry stays pending to test double-click dedup & aria-busy="true"
      .mockReturnValueOnce(pendingPage2)
      // 8. Metric switch to Allocated fails -> aria-sort stays on logical
      .mockRejectedValueOnce(new Error("metric switch transient failure"));

    const { unmount } = render(<App />);
    await waitFor(() => {
      expect(screen.getByTestId("dir-child-row-0")).toBeTruthy();
    });

    // M-2: Subtree Errors tile with SubtreeErrorCount=3 & InaccessibleDirectoryCount=0 must NOT say "No subtree access errors".
    expect(screen.getByTestId("dir-summary-errors").textContent).toBe("3");
    expect(screen.getByTestId("dir-summary-errors-subtext").textContent).toContain("3 subtree access/read errors");
    expect(screen.getByTestId("dir-summary-errors-subtext").textContent).not.toContain("No subtree access errors");

    // M-3: Omitted direct-children banner includes deduplicated allocated bytes (7.00 MiB).
    expect(screen.getByTestId("dir-children-omitted-banner").textContent).toContain("deduplicated allocated");
    expect(screen.getByTestId("dir-children-omitted-banner").textContent).toContain("7.00 MiB");
    expect(screen.getByTestId("dir-index-capped-banner").textContent).toContain("4 deeper subdirectories");
    expect(screen.getByTestId("dir-lower-bound-banner")).toBeTruthy();

    // M-4 & a11y: table-scroll has role="region" + tabIndex=0; aria-sort, aria-pressed, aria-current verified.
    const tableRegion = screen.getByTestId("dir-children-table-region");
    expect(tableRegion.getAttribute("role")).toBe("region");
    expect(tableRegion.getAttribute("tabindex")).toBe("0");
    const dirTableHeaders = tableRegion.querySelectorAll("th");
    expect(dirTableHeaders[1].getAttribute("aria-sort")).toBe("descending");
    expect(dirTableHeaders[2].getAttribute("aria-sort")).toBe("none");
    expect(screen.getByTestId("dir-metric-logical").getAttribute("aria-pressed")).toBe("true");
    expect(screen.getByTestId("dir-breadcrumbs").querySelector('[aria-current="location"]')?.textContent).toBe("/data");

    // XSS-safe rendering: HTML-like directory name rendered as text, zero injected <img> elements.
    expect(tableRegion.querySelector("img")).toBeNull();
    expect(screen.getByTestId("dir-child-row-0").textContent).toContain("(partial)");
    expect(screen.getByTestId("dir-child-row-1").textContent).toContain("Symlink");
    expect(screen.getByTestId("dir-child-row-2").textContent).toContain("I/O Error");

    // M-1: Click child -> fails -> Load More hidden -> re-click SAME child triggers a new RPC and succeeds!
    const childBtn = screen.getByRole("button", { name: "Open directory <img src=x onerror=alert(1)>" });
    fireEvent.click(childBtn);
    await waitFor(() => {
      expect(screen.getByTestId("dir-error").textContent).toContain("not indexed");
    });
    expect(screen.queryByTestId("dir-load-more")).toBeNull();

    fireEvent.click(childBtn);
    await waitFor(() => {
      expect(screen.getByTestId("dir-empty").textContent).toContain("omitted by the scan-wide retention cap");
    });
    expect(screen.getByTestId("dir-breadcrumbs").querySelector('[aria-current="location"]')?.textContent).toBe(
      "<img src=x onerror=alert(1)>"
    );

    // Breadcrumb click navigates back to /data.
    const rootCrumbBtn = screen.getByTestId("dir-breadcrumbs").querySelector("button")!;
    fireEvent.click(rootCrumbBtn);
    await waitFor(() => {
      expect(screen.getByTestId("dir-load-more")).toBeTruthy();
    });

    // M-1: Navigate to /data/docs fails -> Dismiss reverts currentPath to /data & restores Load More with ZERO extra RPC!
    fireEvent.click(screen.getByRole("button", { name: "Open directory docs" }));
    await waitFor(() => {
      expect(screen.getByTestId("dir-error").textContent).toContain("bridge transient error");
    });
    expect(screen.queryByTestId("dir-load-more")).toBeNull();
    const callsBeforeDismiss = queryDirectoryMock.mock.calls.length;
    fireEvent.click(screen.getByRole("button", { name: "Dismiss directory error" }));
    await waitFor(() => {
      expect(screen.queryByTestId("dir-error")).toBeNull();
      expect(screen.getByTestId("dir-load-more")).toBeTruthy();
    });
    expect(queryDirectoryMock).toHaveBeenCalledTimes(callsBeforeDismiss);

    // Load More fails with invalid query cursor -> page-1 rows preserved.
    fireEvent.click(screen.getByTestId("dir-load-more"));
    await waitFor(() => {
      expect(screen.getByTestId("dir-error").textContent).toContain("Pagination cursor is no longer valid");
    });
    expect(screen.getByTestId("dir-child-row-0").textContent).toContain("docs");

    // Double-click Load More deduplicates append RPC and sets aria-busy="true".
    const loadMoreBtn = screen.getByTestId("dir-load-more");
    fireEvent.click(loadMoreBtn);
    fireEvent.click(loadMoreBtn);
    expect(queryDirectoryMock).toHaveBeenCalledTimes(7);
    expect(screen.getByTestId("directory-insights-section").getAttribute("aria-busy")).toBe("true");

    await act(async () => {
      resolvePage2(
        makeDirectoryResult({
          ScanID: "scan-m-fixes",
          Status: "partial",
          Partial: true,
          Metric: "logical",
          Directory: makeDirectorySummary({ Path: "/data", Name: "/data", ParentPath: "" }),
          Ancestors: [{ Name: "/data", Path: "/data" }],
          Children: [makeDirectoryChild({ Name: "page2.bin", Path: "/data/page2.bin", Kind: "regular", Navigable: false })],
          TotalRetainedChildren: 2,
          MoreAvailable: false,
        })
      );
    });
    await waitFor(() => {
      expect(screen.getByTestId("dir-child-row-1").textContent).toContain("page2.bin");
    });

    // Failed metric switch keeps aria-sort on applied logical metric.
    fireEvent.click(screen.getByTestId("dir-metric-allocated"));
    await waitFor(() => {
      expect(screen.getByTestId("dir-error").textContent).toContain("metric switch transient failure");
    });
    const headersAfterFail = screen.getByTestId("dir-children-table-region").querySelectorAll("th");
    expect(headersAfterFail[1].getAttribute("aria-sort")).toBe("descending");
    expect(headersAfterFail[2].getAttribute("aria-sort")).toBe("none");

    unmount();
  });

  it("ignores stale responses across path switches, mismatched ScanIDs, and unmount, and handles cancelling/cancelled/failed states", async () => {
    let resolveDocs!: (res: DirectoryResult) => void;
    let resolveLate!: (res: DirectoryResult) => void;
    const docsPending = new Promise<DirectoryResult>((resolve) => {
      resolveDocs = resolve;
    });
    const latePending = new Promise<DirectoryResult>((resolve) => {
      resolveLate = resolve;
    });

    function LifecycleHarness({ scanID, status }: { scanID: string; status: string }) {
      const state = useDirectoryInsights(scanID, status);
      return (
        <DirectoryInsightsSection
          scanID={scanID}
          scanStatus={status}
          metric={state.metric}
          result={state.result}
          ancestors={state.ancestors}
          children={state.children}
          loading={state.loading}
          loadingMore={state.loadingMore}
          hasLoaded={state.hasLoaded}
          canLoadMore={state.canLoadMore}
          error={state.error}
          onMetricChange={state.setMetric}
          onNavigateTo={state.navigateTo}
          onNavigateUp={state.navigateUp}
          onReload={() => void state.loadFirstPage()}
          onLoadMore={() => void state.loadMore()}
          onDismissError={state.dismissError}
        />
      );
    }

    queryDirectoryMock
      // 1. scan-life complete root
      .mockResolvedValueOnce(
        makeDirectoryResult({
          ScanID: "scan-life",
          Status: "complete",
          Partial: false,
          Directory: makeDirectorySummary({ Path: "/root", Name: "/root" }),
          Ancestors: [{ Name: "/root", Path: "/root" }],
          Children: [
            makeDirectoryChild({ Name: "docs", Path: "/root/docs" }),
            makeDirectoryChild({ Name: "media", Path: "/root/media" }),
          ],
          TotalRetainedChildren: 2,
        })
      )
      // 2. Navigate to /root/docs stays pending
      .mockReturnValueOnce(docsPending)
      // 3. Mismatched ScanID payload on Refresh -> discarded
      .mockResolvedValueOnce(
        makeDirectoryResult({
          ScanID: "scan-foreign",
          Directory: makeDirectorySummary({ Path: "/foreign", Name: "/foreign" }),
          Children: [makeDirectoryChild({ Name: "foreign.bin", Path: "/foreign/foreign.bin", Kind: "regular", Navigable: false })],
          TotalRetainedChildren: 1,
        })
      )
      // 4. scan-cancel cancelled state
      .mockResolvedValueOnce(
        makeDirectoryResult({
          ScanID: "scan-cancel",
          Status: "cancelled",
          Partial: true,
          Directory: makeDirectorySummary({ Path: "/c", Name: "/c", Completeness: "lower_bound" }),
          Ancestors: [{ Name: "/c", Path: "/c" }],
          Children: [],
          TotalRetainedChildren: 0,
        })
      )
      // 5. scan-fail failed state stays pending for unmount check
      .mockReturnValueOnce(latePending);

    const { rerender, unmount } = render(<LifecycleHarness scanID="scan-life" status="complete" />);
    await waitFor(() => {
      expect(screen.getByTestId("dir-child-row-0")).toBeTruthy();
    });

    // Click docs (pending), then Refresh triggers a newer request (mismatched ScanID).
    fireEvent.click(screen.getByRole("button", { name: "Open directory docs" }));
    await waitFor(() => {
      expect(queryDirectoryMock).toHaveBeenCalledTimes(2);
    });

    // Transition to cancelling -> no RPC (idle preview), then cancelled -> auto-loads cancelled banner.
    rerender(<LifecycleHarness scanID="scan-cancel" status="cancelling" />);
    expect(queryDirectoryMock).toHaveBeenCalledTimes(2);

    // Late resolution of docsPending from scan-life must be discarded completely.
    await act(async () => {
      resolveDocs(
        makeDirectoryResult({
          ScanID: "scan-life",
          Directory: makeDirectorySummary({ Path: "/root/docs", Name: "docs" }),
          Children: [makeDirectoryChild({ Name: "leaked.txt", Path: "/root/docs/leaked.txt", Kind: "regular", Navigable: false })],
          TotalRetainedChildren: 1,
        })
      );
    });
    expect(screen.queryByText("leaked.txt")).toBeNull();

    // First response for scan-cancel is mismatched ScanID ("scan-foreign") -> ignored, next Refresh gets real cancelled state.
    rerender(<LifecycleHarness scanID="scan-cancel" status="cancelled" />);
    await waitFor(() => {
      expect(queryDirectoryMock).toHaveBeenCalledTimes(3);
    });
    expect(screen.queryByText("foreign.bin")).toBeNull();

    fireEvent.click(screen.getByTestId("dir-reload"));
    await waitFor(() => {
      expect(screen.getByTestId("dir-partial-banner").textContent).toContain("cancelled before finishing");
    });

    // Unmount while scan-fail query is pending must not throw when it settles.
    rerender(<LifecycleHarness scanID="scan-fail" status="failed" />);
    await waitFor(() => {
      expect(queryDirectoryMock).toHaveBeenCalledTimes(5);
    });
    unmount();
    await act(async () => {
      resolveLate(
        makeDirectoryResult({
          ScanID: "scan-fail",
          Status: "failed",
          Partial: true,
        })
      );
    });
  });
});
