import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ScanProgress, ScanTerminal } from "../bindings/events";
import * as ScanService from "../bindings/github.com/shabayekdes/geargeeks/internal/app/scanservice";
import type {
  ScanProgressEvent,
  ScanSnapshot,
  ScanTerminalEvent,
} from "../bindings/github.com/shabayekdes/geargeeks/internal/contracts/models";

type EventCallback = (event: { name: string; data: unknown }) => void;

const listeners = new Map<string, Set<EventCallback>>();
const callByIDMock = vi.fn();

vi.mock("@wailsio/runtime", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@wailsio/runtime")>();
  return {
    ...actual,
    Call: {
      ...actual.Call,
      ByID: (...args: unknown[]) => callByIDMock(...args),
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

describe("Phase 3B Storage Analyzer desktop experience", () => {
  beforeEach(() => {
    listeners.clear();
    callByIDMock.mockReset();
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
