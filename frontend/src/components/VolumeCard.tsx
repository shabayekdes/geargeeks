import type { VolumeInfo } from "../../bindings/github.com/shabayekdes/geargeeks/internal/contracts/models";
import { formatBytes, formatCount, formatExactBytes } from "../scan/format";
import {
  computeCapacityUsagePercent,
  computeReservedPercent,
  formatAccessModeBadge,
  formatRemovableBadge,
  formatSupportBadge,
  isDirectScanEligible,
} from "../volumes/format";

interface VolumeCardProps {
  volume: VolumeInfo;
  selected: boolean;
  scanActive: boolean;
  scanBusy: boolean;
  onSelect: (mountPoint: string) => void;
  onDirectScan: (mountPoint: string) => void;
}

export function VolumeCard({
  volume,
  selected,
  scanActive,
  scanBusy,
  onSelect,
  onDirectScan,
}: VolumeCardProps) {
  const support = formatSupportBadge(volume.SupportStatus);
  const access = formatAccessModeBadge(volume.AccessMode);
  const removableLabel = formatRemovableBadge(volume.Removable);
  const eligible = isDirectScanEligible(volume);

  const usedPercent = volume.Accessible ? computeCapacityUsagePercent(volume.Capacity) : null;
  const reservedPercent = volume.Accessible ? computeReservedPercent(volume.Capacity) : 0;
  const clampedReservedWidth =
    usedPercent !== null ? Math.min(100 - usedPercent, reservedPercent) : 0;

  const canSelect = eligible && !scanActive && !scanBusy;
  const canDirectScan = eligible && !scanActive && !scanBusy;

  let scanDisabledReason = "";
  if (!volume.Accessible) {
    scanDisabledReason = volume.UnavailableReason || "Volume is not accessible.";
  } else if (volume.SupportStatus !== "supported") {
    scanDisabledReason = volume.SupportReason || "Only verified ext4 volumes support direct scanning.";
  } else if (!eligible) {
    scanDisabledReason = "Volume mount point is invalid for scanning.";
  } else if (scanActive) {
    scanDisabledReason = "Wait for or cancel the active scan before starting another.";
  } else if (scanBusy) {
    scanDisabledReason = "Scanner is busy updating status. Try again in a moment.";
  }

  return (
    <article
      className={`volume-card ${selected ? "volume-card-selected" : ""} ${
        !volume.Accessible ? "volume-card-inaccessible" : ""
      }`}
      data-testid={`volume-card-${volume.ID}`}
      aria-label={`${volume.DisplayName} (${volume.MountPoint})`}
    >
      <div className="volume-card-head">
        <div className="volume-identity">
          <div className="volume-title-row">
            <h3 className="volume-name">{volume.DisplayName}</h3>
            {volume.DeviceName ? (
              <code className="volume-device" title="Local block device basename">
                {volume.DeviceName}
              </code>
            ) : null}
          </div>
          <code className="volume-mount" title={volume.MountPoint}>
            {volume.MountPoint}
          </code>
        </div>

        <span
          className={`vol-badge vol-badge-${support.tone}`}
          title={volume.SupportReason || undefined}
        >
          {support.label}
        </span>
      </div>

      <div className="volume-meta-row">
        <span className="vol-tag vol-tag-fs">{volume.FilesystemType}</span>
        <span className={`vol-tag vol-tag-access-${access.tone}`}>{access.label}</span>
        {removableLabel ? <span className="vol-tag vol-tag-removable">{removableLabel}</span> : null}
        {volume.IsAlias ? (
          <span
            className="vol-tag vol-tag-alias"
            title={
              volume.PrimaryMountPoint
                ? `Shares underlying filesystem capacity with ${volume.PrimaryMountPoint}`
                : "Shares underlying filesystem capacity with another mount"
            }
          >
            {volume.PrimaryMountPoint ? `Bind / Alias of ${volume.PrimaryMountPoint}` : "Bind / Alias"}
          </span>
        ) : null}
      </div>

      {volume.Accessible && volume.Capacity.Available && usedPercent !== null ? (
        <div className="volume-capacity">
          <div className="volume-bar-header">
            <span className="volume-bar-label">{usedPercent.toFixed(1)}% used</span>
            <span
              className="volume-bar-total"
              title={formatExactBytes(volume.Capacity.TotalBytes)}
            >
              {formatBytes(volume.Capacity.TotalBytes)} total
            </span>
          </div>

          <div
            className="volume-bar-track"
            role="progressbar"
            aria-label={`${volume.DisplayName} used capacity`}
            aria-valuemin={0}
            aria-valuemax={100}
            aria-valuenow={usedPercent}
            aria-valuetext={
              reservedPercent > 0
                ? `${usedPercent.toFixed(1)}% used, ${reservedPercent.toFixed(1)}% reserved`
                : `${usedPercent.toFixed(1)}% used`
            }
          >
            {usedPercent > 0 ? (
              <div
                className={`volume-bar-used ${usedPercent >= 90 ? "volume-bar-high" : ""}`}
                style={{ width: `${usedPercent}%` }}
              />
            ) : null}
            {clampedReservedWidth > 0 ? (
              <div
                className="volume-bar-reserved"
                style={{ width: `${clampedReservedWidth}%` }}
                title={`Reserved: ${formatBytes(volume.Capacity.ReservedBytes)}`}
              />
            ) : null}
          </div>

          <dl className="volume-stats-grid">
            <div className="volume-stat">
              <dt>Used</dt>
              <dd title={formatExactBytes(volume.Capacity.UsedBytes)}>
                {formatBytes(volume.Capacity.UsedBytes)}
              </dd>
            </div>
            <div className="volume-stat">
              <dt>Available</dt>
              <dd title={formatExactBytes(volume.Capacity.AvailableBytes)}>
                {formatBytes(volume.Capacity.AvailableBytes)}
              </dd>
            </div>
            {volume.Capacity.ReservedBytes > 0 ? (
              <div className="volume-stat">
                <dt>Reserved</dt>
                <dd title={formatExactBytes(volume.Capacity.ReservedBytes)}>
                  {formatBytes(volume.Capacity.ReservedBytes)}
                </dd>
              </div>
            ) : null}
          </dl>
        </div>
      ) : (
        <div className="volume-unavailable" data-testid={`volume-unavailable-${volume.ID}`}>
          <strong>Capacity unavailable</strong>
          <span>{volume.UnavailableReason || "Filesystem capacity statistics could not be read."}</span>
        </div>
      )}

      <div className="volume-inodes-row">
        <span className="volume-inodes-label">Inodes</span>
        {volume.Accessible && volume.Inodes.Available ? (
          <span className="volume-inodes-value">
            {formatCount(volume.Inodes.Used)} / {formatCount(volume.Inodes.Total)} used (
            {formatCount(volume.Inodes.Free)} free)
          </span>
        ) : (
          <span className="volume-inodes-value volume-inodes-unavailable">Unavailable</span>
        )}
      </div>

      {volume.SupportStatus !== "supported" && volume.SupportReason ? (
        <p className="volume-policy-note">{volume.SupportReason}</p>
      ) : null}

      <div className="volume-actions">
        <button
          type="button"
          className="btn btn-secondary btn-small"
          onClick={() => onSelect(volume.MountPoint)}
          disabled={!canSelect}
          aria-pressed={selected}
          aria-label={`Select ${volume.MountPoint} for scan`}
          title={canSelect ? `Populate scan root with ${volume.MountPoint}` : scanDisabledReason}
        >
          Select for Scan
        </button>
        <button
          type="button"
          className="btn btn-primary btn-small"
          onClick={() => onDirectScan(volume.MountPoint)}
          disabled={!canDirectScan}
          aria-label={`Scan ${volume.MountPoint}`}
          title={canDirectScan ? `Start read-only scan of ${volume.MountPoint}` : scanDisabledReason}
        >
          Scan
        </button>
      </div>
    </article>
  );
}
