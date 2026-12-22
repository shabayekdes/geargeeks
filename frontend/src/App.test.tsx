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

describe("Phase 3A Wails bindings and React runtime integration", () => {
  beforeEach(() => {
    listeners.clear();
    callByIDMock.mockReset();
  });

  afterEach(() => {
    cleanup();
  });

  it("exposes ONLY the three approved RPC methods on generated ScanService bindings", () => {
    const exported = Object.keys(ScanService).sort();
    expect(exported).toEqual(["CancelScan", "GetScanStatus", "StartScan"]);
    expect(exported).not.toContain("SetEventEmitter");
    expect(exported).not.toContain("Shutdown");
    expect(ScanProgress).toBe("scan:progress");
    expect(ScanTerminal).toBe("scan:terminal");
  });

  it("drives React -> Go StartScan, Go -> React progress/terminal events, and ignores stale sequences", async () => {
    callByIDMock
      .mockResolvedValueOnce(makeSnapshot()) // initial GetScanStatus("")
      .mockResolvedValueOnce(
        makeSnapshot({
          ScanID: "scan-1",
          Status: "running",
          Phase: "discovery",
          Sequence: 1,
        })
      ); // StartScan("/tmp/fixture")

    render(<App />);

    await waitFor(() => {
      expect(callByIDMock).toHaveBeenCalledTimes(1);
    });
    expect(screen.getByTestId("scan-status").textContent).toBe("idle");

    const input = screen.getByLabelText("Scan root path");
    fireEvent.change(input, { target: { value: "/tmp/fixture" } });
    fireEvent.click(screen.getByRole("button", { name: "Start Scan" }));

    await waitFor(() => {
      expect(screen.getByTestId("scan-id").textContent).toBe("scan-1");
    });
    expect(callByIDMock).toHaveBeenLastCalledWith(expect.any(Number), "/tmp/fixture");
    expect(screen.getByTestId("scan-status").textContent).toBe("running");

    // Emit valid progress event at sequence 3.
    act(() => {
      const progress: ScanProgressEvent = {
        ScanID: "scan-1",
        Sequence: 3,
        Status: "running",
        Phase: "analysis",
        Files: 12,
        Directories: 4,
        Sizes: {
          LogicalBytes: 4096,
          AllocatedBytes: 8192,
          DeduplicatedLogicalBytes: 2048,
          DeduplicatedAllocatedBytes: 4096,
        },
        DedupState: "exact",
        ErrorCount: 1,
      };
      emitRuntimeEvent(ScanProgress, progress);
    });

    expect(screen.getByTestId("scan-sequence").textContent).toBe("3");
    expect(screen.getByTestId("metric-files").textContent).toBe("12");
    expect(screen.getByTestId("metric-directories").textContent).toBe("4");
    expect(screen.getByTestId("error-total").textContent).toBe("1");

    // Stale sequence (2 < 3) must be ignored.
    act(() => {
      const stale: ScanProgressEvent = {
        ScanID: "scan-1",
        Sequence: 2,
        Status: "running",
        Phase: "discovery",
        Files: 1,
        Directories: 1,
        Sizes: {
          LogicalBytes: 100,
          AllocatedBytes: 100,
          DeduplicatedLogicalBytes: 100,
          DeduplicatedAllocatedBytes: 100,
        },
        DedupState: "exact",
        ErrorCount: 0,
      };
      emitRuntimeEvent(ScanProgress, stale);
    });
    expect(screen.getByTestId("scan-sequence").textContent).toBe("3");
    expect(screen.getByTestId("metric-files").textContent).toBe("12");

    // Foreign scan ID while scan-1 is active must be ignored.
    act(() => {
      const foreign: ScanProgressEvent = {
        ScanID: "scan-99",
        Sequence: 99,
        Status: "running",
        Phase: "analysis",
        Files: 999,
        Directories: 999,
        Sizes: {
          LogicalBytes: 999,
          AllocatedBytes: 999,
          DeduplicatedLogicalBytes: 999,
          DeduplicatedAllocatedBytes: 999,
        },
        DedupState: "exact",
        ErrorCount: 0,
      };
      emitRuntimeEvent(ScanProgress, foreign);
    });
    expect(screen.getByTestId("scan-id").textContent).toBe("scan-1");
    expect(screen.getByTestId("metric-files").textContent).toBe("12");

    // Emit authoritative terminal event.
    act(() => {
      const terminal: ScanTerminalEvent = {
        Snapshot: makeSnapshot({
          ScanID: "scan-1",
          Status: "partial",
          Phase: "finalized",
          Sequence: 5,
          Files: 25,
          Directories: 6,
          Sizes: {
            LogicalBytes: 8192,
            AllocatedBytes: 16384,
            DeduplicatedLogicalBytes: 4096,
            DeduplicatedAllocatedBytes: 8192,
          },
          DedupState: "exact",
          Errors: {
            Total: 1,
            ByClass: [{ Class: "permission_denied", Count: 1 }],
            Samples: [
              {
                Class: "permission_denied",
                Op: "open_dir",
                Path: "/tmp/fixture/locked",
                Message: "permission denied",
              },
            ],
            SamplesDropped: 0,
          },
        }),
      };
      emitRuntimeEvent(ScanTerminal, terminal);
    });

    expect(screen.getByTestId("scan-status").textContent).toBe("partial");
    expect(screen.getByTestId("scan-phase").textContent).toBe("finalized");
    expect(screen.getByTestId("scan-sequence").textContent).toBe("5");
    expect(screen.getByTestId("metric-files").textContent).toBe("25");
    expect(screen.getByTestId("metric-logical").textContent).toBe("8.00 KiB");
    expect(screen.getByTestId("metric-dedup-logical").textContent).toBe("4.00 KiB");
    expect(screen.getByTestId("error-samples").textContent).toContain("/tmp/fixture/locked");
    expect(screen.getByTestId("incomplete-banner").textContent).toContain("Partial scan");
  });

  it("invokes CancelScan through generated bindings and renders cancelled terminal state", async () => {
    callByIDMock
      .mockResolvedValueOnce(
        makeSnapshot({
          ScanID: "scan-7",
          Status: "running",
          Phase: "analysis",
          Sequence: 2,
        })
      ) // initial GetScanStatus("")
      .mockResolvedValueOnce(
        makeSnapshot({
          ScanID: "scan-7",
          Status: "cancelling",
          Phase: "analysis",
          Sequence: 3,
        })
      ); // CancelScan("scan-7")

    render(<App />);

    await waitFor(() => {
      expect(screen.getByTestId("scan-id").textContent).toBe("scan-7");
    });

    fireEvent.click(screen.getByRole("button", { name: "Cancel Scan" }));

    await waitFor(() => {
      expect(screen.getByTestId("scan-status").textContent).toBe("cancelling");
    });
    expect(callByIDMock).toHaveBeenLastCalledWith(expect.any(Number), "scan-7");

    act(() => {
      emitRuntimeEvent(ScanTerminal, {
        Snapshot: makeSnapshot({
          ScanID: "scan-7",
          Status: "cancelled",
          Phase: "finalized",
          Sequence: 4,
          Files: 3,
          Directories: 1,
        }),
      } satisfies ScanTerminalEvent);
    });

    expect(screen.getByTestId("scan-status").textContent).toBe("cancelled");
    expect(screen.getByTestId("incomplete-banner").textContent).toContain("Scan cancelled");
  });
});
