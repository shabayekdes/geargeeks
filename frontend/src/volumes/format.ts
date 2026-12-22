import type {
  VolumeCapacity,
  VolumeInfo,
  VolumeInodes,
  VolumeOverview,
} from "../../bindings/github.com/shabayekdes/geargeeks/internal/contracts/models";
import { extractErrorMessage, validateRootPathInput } from "../scan/format";

export function emptyVolumeOverview(): VolumeOverview {
  return {
    CollectedAt: "",
    Volumes: [],
    HiddenPseudoCount: 0,
    HiddenSystemCount: 0,
    HiddenNetworkCount: 0,
    Truncated: false,
  };
}

function normalizeCapacity(raw: VolumeCapacity | null | undefined): VolumeCapacity {
  return {
    Available: Boolean(raw?.Available),
    TotalBytes: raw?.TotalBytes ?? 0,
    UsedBytes: raw?.UsedBytes ?? 0,
    AvailableBytes: raw?.AvailableBytes ?? 0,
    ReservedBytes: raw?.ReservedBytes ?? 0,
  };
}

function normalizeInodes(raw: VolumeInodes | null | undefined): VolumeInodes {
  return {
    Available: Boolean(raw?.Available),
    Total: raw?.Total ?? 0,
    Used: raw?.Used ?? 0,
    Free: raw?.Free ?? 0,
  };
}

function normalizeVolumeInfo(raw: VolumeInfo): VolumeInfo {
  return {
    ID: raw.ID ?? "",
    DisplayName: raw.DisplayName || "Mounted Volume",
    DeviceName: raw.DeviceName ?? "",
    MountPoint: raw.MountPoint ?? "",
    FilesystemType: raw.FilesystemType || "unknown",
    SupportStatus: raw.SupportStatus || "unknown",
    SupportReason: raw.SupportReason ?? "",
    AccessMode: raw.AccessMode || "unknown",
    Removable: raw.Removable || "unknown",
    IsAlias: Boolean(raw.IsAlias),
    PrimaryMountPoint: raw.PrimaryMountPoint ?? "",
    Accessible: Boolean(raw.Accessible),
    UnavailableReason: raw.UnavailableReason ?? "",
    Capacity: normalizeCapacity(raw.Capacity),
    Inodes: normalizeInodes(raw.Inodes),
  };
}

export function normalizeVolumeOverview(raw: VolumeOverview | null | undefined): VolumeOverview {
  if (!raw) {
    return emptyVolumeOverview();
  }
  return {
    CollectedAt: raw.CollectedAt ?? "",
    Volumes: (raw.Volumes ?? []).map(normalizeVolumeInfo),
    HiddenPseudoCount: raw.HiddenPseudoCount ?? 0,
    HiddenSystemCount: raw.HiddenSystemCount ?? 0,
    HiddenNetworkCount: raw.HiddenNetworkCount ?? 0,
    Truncated: Boolean(raw.Truncated),
  };
}

/**
 * Returns used percentage of TotalBytes (0..100, 1 decimal) strictly when
 * filesystem capacity is available and TotalBytes > 0. Never fabricates a
 * percentage for unavailable or zero-capacity volumes.
 */
export function computeCapacityUsagePercent(cap: VolumeCapacity): number | null {
  if (!cap.Available || !Number.isFinite(cap.TotalBytes) || cap.TotalBytes <= 0) {
    return null;
  }
  const pct = (cap.UsedBytes / cap.TotalBytes) * 100;
  if (!Number.isFinite(pct)) {
    return null;
  }
  return Math.min(100, Math.max(0, Math.round(pct * 10) / 10));
}

export function computeReservedPercent(cap: VolumeCapacity): number {
  if (
    !cap.Available ||
    !Number.isFinite(cap.TotalBytes) ||
    cap.TotalBytes <= 0 ||
    !Number.isFinite(cap.ReservedBytes) ||
    cap.ReservedBytes <= 0
  ) {
    return 0;
  }
  const pct = (cap.ReservedBytes / cap.TotalBytes) * 100;
  if (!Number.isFinite(pct)) {
    return 0;
  }
  return Math.min(100, Math.max(0, Math.round(pct * 10) / 10));
}

export interface SupportBadgeInfo {
  label: string;
  tone: "supported" | "unsupported" | "unknown";
}

export function formatSupportBadge(status: string): SupportBadgeInfo {
  switch (status) {
    case "supported":
      return { label: "Supported", tone: "supported" };
    case "unsupported":
      return { label: "Unsupported", tone: "unsupported" };
    default:
      return { label: "Unknown", tone: "unknown" };
  }
}

export interface AccessModeBadgeInfo {
  label: string;
  tone: "readonly" | "readwrite" | "unknown";
}

export function formatAccessModeBadge(mode: string): AccessModeBadgeInfo {
  switch (mode) {
    case "readonly":
      return { label: "Read-Only", tone: "readonly" };
    case "readwrite":
      return { label: "Read-Write", tone: "readwrite" };
    default:
      return { label: "Access Unknown", tone: "unknown" };
  }
}

/**
 * Only reports "Removable" when sysfs explicitly indicates removable media.
 * Does not claim "Internal" for removable="no" because external USB SSDs
 * frequently report removable=0 in Linux sysfs.
 */
export function formatRemovableBadge(state: string): string | null {
  return state === "yes" ? "Removable" : null;
}

export function formatCollectedAt(iso: string): string {
  if (!iso) {
    return "";
  }
  const parsed = new Date(iso);
  if (Number.isNaN(parsed.getTime())) {
    return iso;
  }
  return parsed.toLocaleTimeString([], {
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  });
}

export function formatHiddenMountsSummary(overview: VolumeOverview): string {
  const parts: string[] = [];
  if (overview.HiddenSystemCount > 0) {
    parts.push(`${overview.HiddenSystemCount} snap/system`);
  }
  if (overview.HiddenPseudoCount > 0) {
    parts.push(`${overview.HiddenPseudoCount} virtual/pseudo`);
  }
  if (overview.HiddenNetworkCount > 0) {
    parts.push(`${overview.HiddenNetworkCount} network`);
  }
  if (parts.length === 0) {
    return "";
  }
  return `Hidden mounts: ${parts.join(" · ")}`;
}

/**
 * Strict Phase 3C policy (DEC-01 / DEC-05): only verified, accessible ext4
 * volumes enable direct scanning from the Storage Overview.
 */
export function isDirectScanEligible(volume: VolumeInfo): boolean {
  return (
    volume.SupportStatus === "supported" &&
    volume.Accessible &&
    validateRootPathInput(volume.MountPoint) === null
  );
}

export function formatVolumeError(err: unknown): string {
  const raw = extractErrorMessage(err);
  const lower = raw.toLowerCase();
  if (lower.includes("timed out")) {
    return "Volume discovery timed out. Try refreshing once storage devices respond.";
  }
  if (lower.includes("mount-identity")) {
    return "This Linux kernel does not expose required mount-identity primitives for safe volume discovery.";
  }
  if (lower.includes("unable to discover")) {
    return "Unable to read local storage volumes. Refresh to try again.";
  }
  return raw || "An unexpected error occurred while discovering storage volumes.";
}
