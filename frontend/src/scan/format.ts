export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) {
    return "0 B";
  }
  const units = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"];
  const exp = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
  const val = bytes / 1024 ** exp;
  const digits = exp === 0 ? 0 : val >= 100 ? 0 : val >= 10 ? 1 : 2;
  return `${val.toFixed(digits)} ${units[exp]}`;
}

export function formatExactBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) {
    return "0 bytes";
  }
  const rounded = Math.trunc(bytes);
  return `${rounded.toLocaleString("en-US")} ${rounded === 1 ? "byte" : "bytes"}`;
}

export function formatCount(value: number): string {
  if (!Number.isFinite(value) || value <= 0) {
    return "0";
  }
  return Math.trunc(value).toLocaleString("en-US");
}

export function formatStatusLabel(status: string): string {
  switch (status) {
    case "idle":
      return "Idle";
    case "running":
      return "Scanning";
    case "cancelling":
      return "Cancelling";
    case "complete":
      return "Complete";
    case "partial":
      return "Partial";
    case "cancelled":
      return "Cancelled";
    case "failed":
      return "Failed";
    default:
      return status ? status : "Idle";
  }
}

export function formatPhaseLabel(phase: string): string {
  switch (phase) {
    case "discovery":
      return "Discovery";
    case "analysis":
      return "Analysis";
    case "aggregation":
      return "Aggregation";
    case "finalized":
      return "Finalized";
    default:
      return "Not started";
  }
}

export interface DedupDisplayInfo {
  label: string;
  description: string;
  degraded: boolean;
  tone: "ok" | "warning" | "muted";
}

export function formatDedupInfo(state: string): DedupDisplayInfo {
  switch (state) {
    case "exact":
      return {
        label: "Exact",
        description: "Multi-link files encountered within scope were deduplicated by file identity.",
        degraded: false,
        tone: "ok",
      };
    case "capped":
      return {
        label: "Capped (Approximate)",
        description: "In-memory hard-link table reached its safety cap; deduplicated totals are approximate.",
        degraded: true,
        tone: "warning",
      };
    case "unavailable":
      return {
        label: "Unavailable",
        description: "File link or inode metadata was unavailable for some entries; deduplicated totals may over-count.",
        degraded: true,
        tone: "warning",
      };
    case "unsupported":
      return {
        label: "Unsupported",
        description: "Filesystem does not provide stable hard-link identity metadata.",
        degraded: true,
        tone: "warning",
      };
    default:
      return {
        label: state || "Unknown",
        description: "Deduplication accounting state reported by the scanner.",
        degraded: false,
        tone: "muted",
      };
  }
}

export function formatErrorClassLabel(errorClass: string): string {
  switch (errorClass) {
    case "permission_denied":
      return "Permission Denied";
    case "not_found":
      return "Not Found";
    case "io":
      return "I/O Error";
    case "unsupported":
      return "Unsupported";
    case "resource_limit":
      return "Resource Limit";
    case "invalid_request":
      return "Invalid Request";
    case "internal":
      return "Internal Error";
    default:
      return errorClass || "Error";
  }
}

export function formatErrorOpLabel(op: string): string {
  switch (op) {
    case "open_dir":
      return "Open Dir";
    case "read_dir":
      return "Read Dir";
    case "stat_entry":
      return "Stat Entry";
    default:
      return op || "Operation";
  }
}

export function validateRootPathInput(raw: string): string | null {
  const trimmed = raw.trim();
  if (trimmed === "") {
    return "Enter an absolute Linux directory path starting with '/'.";
  }
  if (raw.includes("\0")) {
    return "Directory path cannot contain NUL characters.";
  }
  if (!trimmed.startsWith("/")) {
    return "Enter an absolute Linux directory path starting with '/'.";
  }
  return null;
}

export function extractErrorMessage(err: unknown): string {
  if (err instanceof Error) {
    return err.message;
  }
  if (typeof err === "string") {
    return err;
  }
  if (
    typeof err === "object" &&
    err !== null &&
    "message" in err &&
    typeof (err as { message: unknown }).message === "string"
  ) {
    return (err as { message: string }).message;
  }
  try {
    return JSON.stringify(err) ?? "";
  } catch {
    return "";
  }
}

export function isScanNotFoundError(err: unknown): boolean {
  return extractErrorMessage(err).toLowerCase().includes("scan not found");
}

export function formatActionError(err: unknown): string {
  const raw = extractErrorMessage(err);
  const lower = raw.toLowerCase();
  if (lower.includes("another scan is active")) {
    return "A scan is already running. Cancel or wait for the active scan to finish before starting another.";
  }
  if (lower.includes("invalid scan root path")) {
    return "Enter a valid absolute Linux directory path starting with '/' before starting a scan.";
  }
  if (lower.includes("shutting down")) {
    return "GearGeeks is shutting down and cannot start new scans.";
  }
  if (lower.includes("scan not found")) {
    return "The requested scan session is no longer available. Refresh to load the current status.";
  }
  return raw || "An unexpected error occurred while communicating with the scanner.";
}
