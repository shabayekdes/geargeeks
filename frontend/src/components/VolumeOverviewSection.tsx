import type { VolumeOverview } from "../../bindings/github.com/shabayekdes/geargeeks/internal/contracts/models";
import {
  formatCollectedAt,
  formatHiddenMountsSummary,
} from "../volumes/format";
import { VolumeCard } from "./VolumeCard";

interface VolumeOverviewSectionProps {
  overview: VolumeOverview;
  loading: boolean;
  refreshing: boolean;
  hasLoaded: boolean;
  error: string;
  selectedRootPath: string;
  scanActive: boolean;
  scanBusy: boolean;
  onRefresh: () => void;
  onDismissError: () => void;
  onSelectVolume: (mountPoint: string) => void;
  onDirectScanVolume: (mountPoint: string) => void;
}

export function VolumeOverviewSection({
  overview,
  loading,
  refreshing,
  hasLoaded,
  error,
  selectedRootPath,
  scanActive,
  scanBusy,
  onRefresh,
  onDismissError,
  onSelectVolume,
  onDirectScanVolume,
}: VolumeOverviewSectionProps) {
  const volumes = overview.Volumes ?? [];
  const hiddenSummary = formatHiddenMountsSummary(overview);
  const updatedLabel = formatCollectedAt(overview.CollectedAt);
  const trimmedRoot = selectedRootPath.trim();

  return (
    <section
      className="card overview-card"
      aria-labelledby="overview-heading"
      aria-busy={loading || refreshing}
    >
      <div className="overview-header">
        <div className="overview-title-block">
          <div className="overview-title-row">
            <h2 id="overview-heading" className="section-title">Storage Overview</h2>
            {hasLoaded ? (
              <span className="overview-count-pill">
                {volumes.length} {volumes.length === 1 ? "volume" : "volumes"}
              </span>
            ) : null}
          </div>
          <p className="overview-subtitle">
            Filesystem capacity reported by Linux <code>statfs</code> — separate from directory scan totals. Only verified <code>ext4</code> volumes enable direct scanning.
          </p>
        </div>

        <div className="overview-controls">
          {updatedLabel ? (
            <span className="overview-updated" aria-live="polite" data-testid="volumes-updated">
              Updated {updatedLabel}
            </span>
          ) : null}
          <button
            type="button"
            className="btn btn-secondary btn-small"
            onClick={onRefresh}
            disabled={loading || refreshing}
          >
            {refreshing ? "Refreshing…" : "Refresh Volumes"}
          </button>
        </div>
      </div>

      {hiddenSummary || overview.Truncated ? (
        <div className="overview-meta-bar" data-testid="volumes-hidden-summary">
          {hiddenSummary ? <span>{hiddenSummary}</span> : null}
          {overview.Truncated ? (
            <span className="overview-truncated-note">
              Volume list truncated at internal safety limit.
            </span>
          ) : null}
        </div>
      ) : null}

      {error ? (
        <div role="alert" className="banner banner-error overview-alert" data-testid="volumes-error">
          <div className="banner-body">
            <strong className="banner-title">Unable to load storage volumes</strong>
            <p className="banner-text">{error}</p>
          </div>
          <div className="banner-actions">
            <button
              type="button"
              className="btn btn-small"
              onClick={onRefresh}
              disabled={loading || refreshing}
            >
              Retry
            </button>
            <button
              type="button"
              className="btn btn-small btn-ghost"
              onClick={onDismissError}
              aria-label="Dismiss volume discovery error"
            >
              Dismiss
            </button>
          </div>
        </div>
      ) : null}

      {loading && !hasLoaded ? (
        <div className="overview-empty" data-testid="volumes-loading" role="status">
          <p className="empty-title">Discovering local storage volumes…</p>
          <p className="empty-body">
            Reading mounted local filesystems and OS capacity statistics read-only.
          </p>
        </div>
      ) : hasLoaded && volumes.length === 0 ? (
        <div className="overview-empty" data-testid="volumes-empty">
          <p className="empty-title">No local storage volumes found</p>
          <p className="empty-body">
            No visible local filesystems were returned for this mount namespace. You can still enter an absolute Linux path below or refresh volumes.
          </p>
        </div>
      ) : volumes.length > 0 ? (
        <div className="volumes-grid" data-testid="volumes-grid">
          {volumes.map((volume) => (
            <VolumeCard
              key={volume.ID || volume.MountPoint}
              volume={volume}
              selected={trimmedRoot !== "" && trimmedRoot === volume.MountPoint}
              scanActive={scanActive}
              scanBusy={scanBusy}
              onSelect={onSelectVolume}
              onDirectScan={onDirectScanVolume}
            />
          ))}
        </div>
      ) : null}
    </section>
  );
}
