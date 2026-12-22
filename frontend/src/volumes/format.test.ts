import { describe, expect, it } from "vitest";
import type { VolumeInfo } from "../../bindings/github.com/shabayekdes/geargeeks/internal/contracts/models";
import {
  computeCapacityUsagePercent,
  computeReservedPercent,
  formatAccessModeBadge,
  formatHiddenMountsSummary,
  formatRemovableBadge,
  formatSupportBadge,
  formatVolumeError,
  isDirectScanEligible,
  normalizeVolumeOverview,
} from "./format";

function makeVolume(overrides: Partial<VolumeInfo> = {}): VolumeInfo {
  return {
    ID: "vol-1",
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
      TotalBytes: 1000,
      UsedBytes: 600,
      AvailableBytes: 350,
      ReservedBytes: 50,
    },
    Inodes: {
      Available: true,
      Total: 10000,
      Used: 2500,
      Free: 7500,
    },
    ...overrides,
  };
}

describe("volume formatters and policy helpers", () => {
  it("normalizes nullable VolumeOverview safely", () => {
    const empty = normalizeVolumeOverview(null);
    expect(empty.Volumes).toEqual([]);
    expect(empty.CollectedAt).toBe("");

    const normalized = normalizeVolumeOverview({
      CollectedAt: "2026-12-22T16:00:00Z",
      Volumes: null,
      HiddenPseudoCount: 12,
      HiddenSystemCount: 25,
      HiddenNetworkCount: 1,
      Truncated: false,
    });
    expect(normalized.Volumes).toEqual([]);
    expect(formatHiddenMountsSummary(normalized)).toBe(
      "Hidden mounts: 25 snap/system · 12 virtual/pseudo · 1 network"
    );
  });

  it("computes capacity and reserved percentages honestly without fabricating unavailable values", () => {
    expect(
      computeCapacityUsagePercent({
        Available: true,
        TotalBytes: 1000,
        UsedBytes: 625,
        AvailableBytes: 325,
        ReservedBytes: 50,
      })
    ).toBe(62.5);
    expect(
      computeReservedPercent({
        Available: true,
        TotalBytes: 1000,
        UsedBytes: 625,
        AvailableBytes: 325,
        ReservedBytes: 50,
      })
    ).toBe(5);

    expect(
      computeCapacityUsagePercent({
        Available: false,
        TotalBytes: 1000,
        UsedBytes: 500,
        AvailableBytes: 500,
        ReservedBytes: 0,
      })
    ).toBeNull();
    expect(
      computeCapacityUsagePercent({
        Available: true,
        TotalBytes: 0,
        UsedBytes: 0,
        AvailableBytes: 0,
        ReservedBytes: 0,
      })
    ).toBeNull();
  });

  it("enforces strict ext4 direct-scan eligibility and badge formatting", () => {
    expect(isDirectScanEligible(makeVolume())).toBe(true);
    expect(isDirectScanEligible(makeVolume({ SupportStatus: "unsupported", FilesystemType: "btrfs" }))).toBe(false);
    expect(isDirectScanEligible(makeVolume({ SupportStatus: "unknown", FilesystemType: "unknown" }))).toBe(false);
    expect(isDirectScanEligible(makeVolume({ Accessible: false }))).toBe(false);

    expect(formatSupportBadge("supported")).toEqual({ label: "Supported", tone: "supported" });
    expect(formatSupportBadge("unsupported")).toEqual({ label: "Unsupported", tone: "unsupported" });
    expect(formatSupportBadge("unknown")).toEqual({ label: "Unknown", tone: "unknown" });

    expect(formatAccessModeBadge("readonly").label).toBe("Read-Only");
    expect(formatAccessModeBadge("readwrite").label).toBe("Read-Write");
    expect(formatAccessModeBadge("unknown").label).toBe("Access Unknown");

    expect(formatRemovableBadge("yes")).toBe("Removable");
    expect(formatRemovableBadge("no")).toBeNull();
    expect(formatRemovableBadge("unknown")).toBeNull();
  });

  it("formats sanitized volume discovery RPC errors cleanly", () => {
    expect(formatVolumeError(new Error("app: volume discovery timed out"))).toContain("timed out");
    expect(formatVolumeError({ message: "app: volume discovery requires supported Linux mount-identity primitives" })).toContain(
      "mount-identity"
    );
    expect(formatVolumeError({ message: "app: unable to discover storage volumes" })).toContain(
      "Unable to read local storage volumes"
    );
  });
});
