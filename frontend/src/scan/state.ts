import type {
  ErrorClassCount,
  ScanErrorSample,
  ScanProgressEvent,
  ScanSnapshot,
  ScanTerminalEvent,
  SizeMeasures,
} from "../../bindings/github.com/shabayekdes/geargeeks/internal/contracts/models";

/** Fixed FIFO retention cap for completed scan IDs tracked in memory. */
export const MAX_COMPLETED_SCAN_IDS = 128;

export function emptySnapshot(): ScanSnapshot {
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

export function normalizeSnapshot(raw: ScanSnapshot): ScanSnapshot {
  return {
    ScanID: raw.ScanID ?? "",
    Status: raw.Status || "idle",
    Phase: raw.Phase ?? "",
    Sequence: raw.Sequence ?? 0,
    Files: raw.Files ?? 0,
    Directories: raw.Directories ?? 0,
    Sizes: {
      LogicalBytes: raw.Sizes?.LogicalBytes ?? 0,
      AllocatedBytes: raw.Sizes?.AllocatedBytes ?? 0,
      DeduplicatedLogicalBytes: raw.Sizes?.DeduplicatedLogicalBytes ?? 0,
      DeduplicatedAllocatedBytes: raw.Sizes?.DeduplicatedAllocatedBytes ?? 0,
    },
    DedupState: raw.DedupState || "exact",
    Errors: {
      Total: raw.Errors?.Total ?? 0,
      ByClass: raw.Errors?.ByClass ?? [],
      Samples: raw.Errors?.Samples ?? [],
      SamplesDropped: raw.Errors?.SamplesDropped ?? 0,
    },
  };
}

export function isActiveStatus(status: string): boolean {
  return status === "running" || status === "cancelling";
}

export function isTerminalStatus(status: string): boolean {
  return (
    status === "complete" ||
    status === "partial" ||
    status === "cancelled" ||
    status === "failed"
  );
}

/**
 * Records a completed scan ID in a FIFO-bounded Set so long-running desktop
 * sessions never accumulate unbounded completed-ID state.
 */
export function recordCompletedScanID(
  completed: Set<string>,
  scanID: string,
  limit = MAX_COMPLETED_SCAN_IDS
): void {
  if (!scanID || limit <= 0) {
    return;
  }
  if (completed.has(scanID)) {
    return;
  }
  completed.add(scanID);
  while (completed.size > limit) {
    const oldest = completed.values().next().value;
    if (oldest === undefined) {
      break;
    }
    completed.delete(oldest);
  }
}

function sizesEqual(a: SizeMeasures, b: SizeMeasures): boolean {
  return (
    a.LogicalBytes === b.LogicalBytes &&
    a.AllocatedBytes === b.AllocatedBytes &&
    a.DeduplicatedLogicalBytes === b.DeduplicatedLogicalBytes &&
    a.DeduplicatedAllocatedBytes === b.DeduplicatedAllocatedBytes
  );
}

function errorClassesEqual(
  a: ErrorClassCount[] | null,
  b: ErrorClassCount[] | null
): boolean {
  const left = a ?? [];
  const right = b ?? [];
  if (left.length !== right.length) {
    return false;
  }
  for (let i = 0; i < left.length; i++) {
    if (left[i].Class !== right[i].Class || left[i].Count !== right[i].Count) {
      return false;
    }
  }
  return true;
}

function errorSamplesEqual(
  a: ScanErrorSample[] | null,
  b: ScanErrorSample[] | null
): boolean {
  const left = a ?? [];
  const right = b ?? [];
  if (left.length !== right.length) {
    return false;
  }
  for (let i = 0; i < left.length; i++) {
    if (
      left[i].Class !== right[i].Class ||
      left[i].Op !== right[i].Op ||
      left[i].Path !== right[i].Path ||
      left[i].Message !== right[i].Message
    ) {
      return false;
    }
  }
  return true;
}

function snapshotsEqual(a: ScanSnapshot, b: ScanSnapshot): boolean {
  return (
    a.ScanID === b.ScanID &&
    a.Sequence === b.Sequence &&
    a.Status === b.Status &&
    a.Phase === b.Phase &&
    a.Files === b.Files &&
    a.Directories === b.Directories &&
    a.DedupState === b.DedupState &&
    sizesEqual(a.Sizes, b.Sizes) &&
    a.Errors.Total === b.Errors.Total &&
    a.Errors.SamplesDropped === b.Errors.SamplesDropped &&
    errorClassesEqual(a.Errors.ByClass, b.Errors.ByClass) &&
    errorSamplesEqual(a.Errors.Samples, b.Errors.Samples)
  );
}

/**
 * Applies an authoritative snapshot returned from GetScanStatus, StartScan, or
 * CancelScan while preserving monotonic sequence ordering, active-scan
 * isolation, and full field consistency (never dropping richer diagnostics at
 * equal sequence). Returning `prev` preserves reference equality on true no-ops.
 */
export function applyAuthoritativeSnapshot(
  prev: ScanSnapshot,
  rawNext: ScanSnapshot,
  options?: { allowSwitch?: boolean }
): ScanSnapshot {
  const next = normalizeSnapshot(rawNext);
  const allowSwitch = options?.allowSwitch ?? false;

  if (prev.ScanID && next.ScanID === prev.ScanID) {
    if (isTerminalStatus(prev.Status) && !isTerminalStatus(next.Status)) {
      return prev;
    }
    if (next.Sequence < prev.Sequence) {
      return prev;
    }
    if (snapshotsEqual(prev, next)) {
      return prev;
    }
    return next;
  }

  if (prev.ScanID && next.ScanID !== prev.ScanID && isActiveStatus(prev.Status) && !allowSwitch) {
    return prev;
  }

  if (snapshotsEqual(prev, next)) {
    return prev;
  }

  return next;
}

/**
 * Applies a coalescible scan:progress event while enforcing:
 * - Active-scan isolation (foreign ScanID events are ignored while active).
 * - Terminal immutability (late progress events cannot overwrite a terminal scan).
 * - Strict sequence monotonicity (out-of-order / duplicate sequences are ignored).
 * - Clean per-scan state initialization (a new ScanID never inherits previous
 *   Errors.ByClass, Errors.Samples, Errors.SamplesDropped, or DedupState).
 */
export function applyProgressEvent(
  prev: ScanSnapshot,
  progress: ScanProgressEvent | undefined,
  completedScanIDs?: ReadonlySet<string>
): ScanSnapshot {
  if (!progress || !progress.ScanID) {
    return prev;
  }
  if (completedScanIDs?.has(progress.ScanID)) {
    return prev;
  }

  const isNewScan = prev.ScanID !== progress.ScanID;
  if (prev.ScanID && isNewScan) {
    if (isActiveStatus(prev.Status)) {
      return prev;
    }
    // Ignore stale progress from a non-active foreign scan when already terminal
    // for another scan unless this is genuinely a fresh running scan.
    if (!isActiveStatus(progress.Status)) {
      return prev;
    }
  } else if (!isNewScan) {
    if (isTerminalStatus(prev.Status)) {
      return prev;
    }
    if (progress.Sequence <= prev.Sequence) {
      return prev;
    }
  }

  return {
    ScanID: progress.ScanID,
    Sequence: progress.Sequence,
    Status: progress.Status,
    Phase: progress.Phase,
    Files: progress.Files,
    Directories: progress.Directories,
    Sizes: {
      LogicalBytes: progress.Sizes?.LogicalBytes ?? 0,
      AllocatedBytes: progress.Sizes?.AllocatedBytes ?? 0,
      DeduplicatedLogicalBytes: progress.Sizes?.DeduplicatedLogicalBytes ?? 0,
      DeduplicatedAllocatedBytes: progress.Sizes?.DeduplicatedAllocatedBytes ?? 0,
    },
    DedupState: isNewScan
      ? progress.DedupState || "exact"
      : progress.DedupState || prev.DedupState,
    Errors: isNewScan
      ? {
          Total: progress.ErrorCount ?? 0,
          ByClass: [],
          Samples: [],
          SamplesDropped: 0,
        }
      : {
          ...prev.Errors,
          Total: progress.ErrorCount ?? prev.Errors.Total,
        },
  };
}

/**
 * Applies a scan:terminal event while enforcing active-scan isolation,
 * completed-ID replay protection, monotonic sequence checks, and
 * terminal-state immutability.
 */
export function applyTerminalEvent(
  prev: ScanSnapshot,
  terminal: ScanTerminalEvent | undefined,
  completedScanIDs?: ReadonlySet<string>
): ScanSnapshot {
  if (!terminal?.Snapshot || !terminal.Snapshot.ScanID) {
    return prev;
  }
  const next = normalizeSnapshot(terminal.Snapshot);

  if (completedScanIDs?.has(next.ScanID) && next.ScanID !== prev.ScanID) {
    return prev;
  }
  if (prev.ScanID && next.ScanID !== prev.ScanID && isActiveStatus(prev.Status)) {
    return prev;
  }
  if (prev.ScanID === next.ScanID) {
    if (next.Sequence < prev.Sequence) {
      return prev;
    }
    if (isTerminalStatus(prev.Status) && next.Sequence <= prev.Sequence) {
      return prev;
    }
  }
  return next;
}
