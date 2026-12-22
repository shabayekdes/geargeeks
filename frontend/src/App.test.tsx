import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { StrictMode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ScanProgress, ScanTerminal } from "../bindings/events";
import * as ScanService from "../bindings/github.com/shabayekdes/geargeeks/internal/app/scanservice";
import * as VolumeService from "../bindings/github.com/shabayekdes/geargeeks/internal/app/volumeservice";
import type {
  ScanProgressEvent,
  ScanSnapshot,
  ScanTerminalEvent,
  VolumeInfo,
  VolumeOverview,
} from "../bindings/github.com/shabayekdes/geargeeks/internal/contracts/models";

type EventCallback = (event: { name: string; data: unknown }) => void;

const LIST_VOLUMES_METHOD_ID = 1595745115;

const listeners = new Map<string, Set<EventCallback>>();
const callByIDMock = vi.fn();
const listVolumesMock = vi.fn();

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

describe("Phase 3B Storage Analyzer desktop experience", () => {
  beforeEach(() => {
    listeners.clear();
    callByIDMock.mockReset();
    listVolumesMock.mockReset();
    listVolumesMock.mockResolvedValue(makeVolumeOverview());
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
