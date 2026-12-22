import { FormEvent, useCallback, useEffect, useState } from "react";
import { Events } from "@wailsio/runtime";
import { ScanProgress, ScanTerminal } from "../bindings/events";
import * as ScanService from "../bindings/github.com/shabayekdes/geargeeks/internal/app/scanservice";
import type {
  ErrorClassCount,
  ScanErrorSample,
  ScanProgressEvent,
  ScanSnapshot,
  ScanTerminalEvent,
} from "../bindings/github.com/shabayekdes/geargeeks/internal/contracts/models";

function emptySnapshot(): ScanSnapshot {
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
  };
}

function normalizeSnapshot(raw: ScanSnapshot): ScanSnapshot {
  return {
    ...raw,
    Errors: {
      Total: raw.Errors?.Total ?? 0,
      ByClass: raw.Errors?.ByClass ?? [],
      Samples: raw.Errors?.Samples ?? [],
      SamplesDropped: raw.Errors?.SamplesDropped ?? 0,
    },
  };
}

function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) {
    return "0 B";
  }
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  const exp = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
  const val = bytes / 1024 ** exp;
  const digits = exp === 0 ? 0 : val >= 100 ? 0 : val >= 10 ? 1 : 2;
  return `${val.toFixed(digits)} ${units[exp]}`;
}

function formatError(err: unknown): string {
  if (err instanceof Error) {
    return err.message;
  }
  if (typeof err === "string") {
    return err;
  }
  try {
    return JSON.stringify(err);
  } catch {
    return "Unknown error";
  }
}

function isActiveStatus(status: string): boolean {
  return status === "running" || status === "cancelling";
}

export default function App() {
  const [rootPath, setRootPath] = useState("");
  const [snapshot, setSnapshot] = useState<ScanSnapshot>(emptySnapshot);
  const [actionError, setActionError] = useState("");
  const [busy, setBusy] = useState(false);

  const active = isActiveStatus(snapshot.Status);

  const refreshStatus = useCallback(async (scanID: string) => {
    try {
      const next = normalizeSnapshot(await ScanService.GetScanStatus(scanID));
      setSnapshot((prev) => {
        if (prev.ScanID && next.ScanID === prev.ScanID && next.Sequence < prev.Sequence) {
          return prev;
        }
        return next;
      });
    } catch (err) {
      setActionError(formatError(err));
    }
  }, []);

  useEffect(() => {
    void refreshStatus("");

    const offProgress = Events.On(ScanProgress, (event) => {
      const progress = event.data as ScanProgressEvent | undefined;
      if (!progress) {
        return;
      }
      setSnapshot((prev) => {
        if (prev.ScanID && progress.ScanID !== prev.ScanID) {
          if (isActiveStatus(prev.Status)) {
            return prev;
          }
        } else if (prev.ScanID === progress.ScanID && progress.Sequence <= prev.Sequence) {
          return prev;
        }
        return {
          ...prev,
          ScanID: progress.ScanID,
          Sequence: progress.Sequence,
          Status: progress.Status,
          Phase: progress.Phase,
          Files: progress.Files,
          Directories: progress.Directories,
          Sizes: progress.Sizes,
          DedupState: progress.DedupState,
          Errors: {
            ...prev.Errors,
            Total: progress.ErrorCount,
          },
        };
      });
    });

    const offTerminal = Events.On(ScanTerminal, (event) => {
      const terminal = event.data as ScanTerminalEvent | undefined;
      if (!terminal?.Snapshot) {
        return;
      }
      const next = normalizeSnapshot(terminal.Snapshot);
      setSnapshot((prev) => {
        if (prev.ScanID && next.ScanID === prev.ScanID && next.Sequence < prev.Sequence) {
          return prev;
        }
        return next;
      });
    });

    return () => {
      offProgress();
      offTerminal();
    };
  }, [refreshStatus]);

  async function handleStart(event: FormEvent) {
    event.preventDefault();
    setActionError("");
    setBusy(true);
    try {
      const started = normalizeSnapshot(await ScanService.StartScan(rootPath));
      setSnapshot(started);
    } catch (err) {
      setActionError(formatError(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleCancel() {
    if (!snapshot.ScanID) {
      return;
    }
    setActionError("");
    setBusy(true);
    try {
      const next = normalizeSnapshot(await ScanService.CancelScan(snapshot.ScanID));
      setSnapshot((prev) => {
        if (prev.ScanID === next.ScanID && next.Sequence < prev.Sequence) {
          return prev;
        }
        return next;
      });
    } catch (err) {
      setActionError(formatError(err));
    } finally {
      setBusy(false);
    }
  }

  const byClass: ErrorClassCount[] = snapshot.Errors.ByClass ?? [];
  const samples: ScanErrorSample[] = snapshot.Errors.Samples ?? [];

  return (
    <main className="shell">
      <header className="header">
        <div>
          <h1>GearGeeks Read-Only Scanner</h1>
          <p className="subtitle">Phase 3A Wails v3 runtime &amp; composition shell (read-only metadata only)</p>
        </div>
        <span data-testid="scan-status" className={`badge badge-${snapshot.Status || "idle"}`}>
          {snapshot.Status || "idle"}
        </span>
      </header>

      <section className="panel">
        <form className="controls" onSubmit={handleStart}>
          <input
            aria-label="Scan root path"
            type="text"
            placeholder="/path/to/directory"
            value={rootPath}
            onChange={(e) => setRootPath(e.target.value)}
            disabled={active || busy}
          />
          <button type="submit" className="primary" disabled={active || busy || rootPath.trim() === ""}>
            Start Scan
          </button>
          <button type="button" onClick={handleCancel} disabled={!active || busy || !snapshot.ScanID}>
            Cancel Scan
          </button>
          <button type="button" onClick={() => void refreshStatus(snapshot.ScanID)} disabled={busy}>
            Refresh
          </button>
        </form>

        {actionError ? (
          <div role="alert" className="notice notice-error">
            {actionError}
          </div>
        ) : null}

        {snapshot.Status === "cancelled" ? (
          <div data-testid="incomplete-banner" className="notice notice-warning">
            Scan cancelled — totals reflect partial progress observed before stop.
          </div>
        ) : null}

        {snapshot.Status === "partial" ? (
          <div data-testid="incomplete-banner" className="notice notice-warning">
            Partial scan — some paths encountered errors or deduplication accounting was degraded.
          </div>
        ) : null}

        {snapshot.Status === "failed" ? (
          <div data-testid="failed-banner" className="notice notice-error">
            Scan failed safely — totals are not complete.
          </div>
        ) : null}
      </section>

      <section className="panel">
        <div className="meta-row">
          <span>
            Scan ID: <strong data-testid="scan-id">{snapshot.ScanID || "—"}</strong>
          </span>
          <span>
            Phase: <strong data-testid="scan-phase">{snapshot.Phase || "—"}</strong>
          </span>
          <span>
            Sequence: <strong data-testid="scan-sequence">{snapshot.Sequence}</strong>
          </span>
          <span>
            Dedup: <strong data-testid="scan-dedup">{snapshot.DedupState || "—"}</strong>
          </span>
        </div>

        <div className="grid">
          <div className="metric">
            <div className="metric-label">Directories</div>
            <div className="metric-value" data-testid="metric-directories">
              {snapshot.Directories}
            </div>
          </div>
          <div className="metric">
            <div className="metric-label">Regular Files</div>
            <div className="metric-value" data-testid="metric-files">
              {snapshot.Files}
            </div>
          </div>
          <div className="metric">
            <div className="metric-label">Logical Bytes</div>
            <div className="metric-value" data-testid="metric-logical">
              {formatBytes(snapshot.Sizes.LogicalBytes)}
            </div>
          </div>
          <div className="metric">
            <div className="metric-label">Allocated Bytes</div>
            <div className="metric-value" data-testid="metric-allocated">
              {formatBytes(snapshot.Sizes.AllocatedBytes)}
            </div>
          </div>
          <div className="metric">
            <div className="metric-label">Dedup Logical</div>
            <div className="metric-value" data-testid="metric-dedup-logical">
              {formatBytes(snapshot.Sizes.DeduplicatedLogicalBytes)}
            </div>
          </div>
          <div className="metric">
            <div className="metric-label">Dedup Allocated</div>
            <div className="metric-value" data-testid="metric-dedup-allocated">
              {formatBytes(snapshot.Sizes.DeduplicatedAllocatedBytes)}
            </div>
          </div>
        </div>
      </section>

      <section className="panel">
        <div className="meta-row">
          <span>
            Errors Total: <strong data-testid="error-total">{snapshot.Errors.Total}</strong>
          </span>
          <span>
            Samples Dropped: <strong>{snapshot.Errors.SamplesDropped}</strong>
          </span>
          {byClass.map((entry) => (
            <span key={entry.Class}>
              {entry.Class}: <strong>{entry.Count}</strong>
            </span>
          ))}
        </div>
        {samples.length > 0 ? (
          <ul className="sample-list" data-testid="error-samples">
            {samples.map((sample, idx) => (
              <li key={`${sample.Class}-${sample.Path}-${idx}`}>
                [{sample.Class}/{sample.Op}] {sample.Path}: {sample.Message}
              </li>
            ))}
          </ul>
        ) : (
          <p className="subtitle">No error samples recorded.</p>
        )}
      </section>
    </main>
  );
}
