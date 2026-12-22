import type { LargestFileItem } from "../../bindings/github.com/shabayekdes/geargeeks/internal/contracts/models";
import {
  SIZE_THRESHOLD_OPTIONS,
  type LargestFilesMetric,
  type NormalizedLargestFilesResult,
  formatLargestFilesMetricLabel,
  formatModTimeUTC,
} from "../largestFiles/format";
import {
  formatBytes,
  formatCount,
  formatExactBytes,
  formatStatusLabel,
} from "../scan/format";
import { isActiveStatus } from "../scan/state";

interface LargestFilesSectionProps {
  scanID: string;
  scanStatus: string;
  metric: LargestFilesMetric;
  minSizeBytes: number;
  appliedMinSizeBytes: number;
  files: LargestFileItem[];
  meta: Omit<NormalizedLargestFilesResult, "Files"> | null;
  loading: boolean;
  loadingMore: boolean;
  hasLoaded: boolean;
  canLoadMore: boolean;
  error: string;
  onMetricChange: (metric: LargestFilesMetric) => void;
  onMinSizeChange: (bytes: number) => void;
  onReload: () => void;
  onLoadMore: () => void;
  onDismissError: () => void;
}

export function LargestFilesSection({
  scanID,
  scanStatus,
  metric,
  minSizeBytes,
  appliedMinSizeBytes,
  files,
  meta,
  loading,
  loadingMore,
  hasLoaded,
  canLoadMore,
  error,
  onMetricChange,
  onMinSizeChange,
  onReload,
  onLoadMore,
  onDismissError,
}: LargestFilesSectionProps) {
  const hasSession = Boolean(scanID) && scanStatus !== "idle";
  const scanIsActive = hasSession && isActiveStatus(scanStatus);
  const controlsDisabled = !hasSession || loading || loadingMore;
  const scopedMeta = meta && meta.ScanID === scanID ? meta : null;
  const activeMetric = scopedMeta?.Metric ?? metric;

  return (
    <section
      className="card largest-files-card"
      aria-labelledby="largest-files-heading"
      aria-busy={loading || loadingMore}
      data-testid="largest-files-section"
    >
      <div className="section-header">
        <div>
          <div className="overview-title-row">
            <h2 id="largest-files-heading" className="section-title">
              Largest Files
            </h2>
            {scopedMeta ? (
              <span className="overview-count-pill" data-testid="largest-files-count-pill">
                {formatCount(files.length)} shown · cap {formatCount(scopedMeta.CandidateCapacity)}
              </span>
            ) : null}
          </div>
          <p className="section-caption">
            Bounded, read-only top candidates from the active scan session&apos;s in-memory metadata. Paths are session-only and are never persisted.
          </p>
        </div>

        <div className="largest-files-controls">
          <div
            className="metric-toggle-group"
            role="group"
            aria-label="Ranking size metric"
          >
            <button
              type="button"
              className={`btn btn-small ${metric === "logical" ? "btn-primary" : "btn-ghost"}`}
              aria-pressed={metric === "logical"}
              disabled={controlsDisabled}
              onClick={() => onMetricChange("logical")}
              data-testid="largest-files-metric-logical"
            >
              Logical Size
            </button>
            <button
              type="button"
              className={`btn btn-small ${metric === "allocated" ? "btn-primary" : "btn-ghost"}`}
              aria-pressed={metric === "allocated"}
              disabled={controlsDisabled}
              onClick={() => onMetricChange("allocated")}
              data-testid="largest-files-metric-allocated"
            >
              Allocated Size
            </button>
          </div>

          <label className="threshold-control" htmlFor="largest-files-threshold">
            <span className="threshold-label">Min Size</span>
            <select
              id="largest-files-threshold"
              className="threshold-select"
              value={String(minSizeBytes)}
              disabled={controlsDisabled}
              onChange={(event) => onMinSizeChange(Number(event.target.value))}
              data-testid="largest-files-threshold"
            >
              {SIZE_THRESHOLD_OPTIONS.map((option) => (
                <option key={option.bytes} value={String(option.bytes)}>
                  {option.label}
                </option>
              ))}
            </select>
          </label>

          {hasSession ? (
            <button
              type="button"
              className="btn btn-small btn-secondary"
              disabled={loading || loadingMore}
              onClick={onReload}
              data-testid="largest-files-reload"
            >
              {loading
                ? "Loading…"
                : scanIsActive && !hasLoaded
                  ? "Preview Current Results"
                  : "Refresh Largest Files"}
            </button>
          ) : null}
        </div>
      </div>

      {error ? (
        <div
          className="banner banner-error largest-files-alert"
          role="alert"
          data-testid="largest-files-error"
        >
          <div className="banner-body">
            <strong className="banner-title">Unable to load largest files</strong>
            <p className="banner-text">{error}</p>
          </div>
          <div className="banner-actions">
            <button
              type="button"
              className="btn btn-small btn-secondary"
              aria-label="Retry loading largest files"
              disabled={loading || loadingMore || !hasSession}
              onClick={onReload}
            >
              Retry
            </button>
            <button
              type="button"
              className="btn btn-small btn-ghost"
              aria-label="Dismiss largest files error"
              onClick={onDismissError}
            >
              Dismiss
            </button>
          </div>
        </div>
      ) : null}

      {!hasSession ? (
        <p className="empty-inline" data-testid="largest-files-idle">
          Start a scan to inspect the largest regular files within the scanned directory.
        </p>
      ) : scanIsActive && !hasLoaded && !loading ? (
        <div className="largest-files-notice" data-testid="largest-files-active-prompt">
          <p className="empty-inline">
            Scan <code>{scanID}</code> is in progress. Largest-file results load automatically when the scan finishes, or choose <strong>Preview Current Results</strong> to inspect candidates collected so far.
          </p>
        </div>
      ) : loading && !hasLoaded ? (
        <div className="largest-files-notice" aria-live="polite" data-testid="largest-files-loading">
          <p className="empty-inline">
            Loading bounded largest-file candidates for session <code>{scanID}</code>…
          </p>
        </div>
      ) : scopedMeta ? (
        <>
          {scopedMeta.Partial ? (
            <div
              className="largest-files-caveat largest-files-caveat-warning"
              data-testid="largest-files-partial-banner"
            >
              <strong>
                Partial results ({formatStatusLabel(scopedMeta.Status)} scan):
              </strong>{" "}
              {scopedMeta.Status === "running"
                ? "The scan is still running. Retained candidates reflect entries processed so far and may change before completion."
                : scopedMeta.Status === "cancelling"
                  ? "The scan is stopping. Retained candidates reflect entries processed so far and may change until cancellation completes."
                  : scopedMeta.Status === "cancelled"
                    ? "The scan was cancelled before finishing. Retained candidates cover only entries processed before cancellation."
                    : scopedMeta.Status === "failed"
                      ? "The scan failed before completion. Retained candidates are incomplete and must not be treated as a full inventory."
                      : "Some entries could not be read or accounting was degraded. Retained candidates may omit inaccessible files."}
            </div>
          ) : null}

          {scopedMeta.Truncated ? (
            <div
              className="largest-files-caveat largest-files-caveat-info"
              data-testid="largest-files-truncated-banner"
            >
              <strong>Bounded candidate window reached:</strong> Retaining the top{" "}
              <strong>{formatCount(scopedMeta.CandidateCapacity)}</strong> candidates by{" "}
              {formatLargestFilesMetricLabel(activeMetric).toLowerCase()}. Additional files meeting the current threshold were omitted to keep memory bounded.
            </div>
          ) : null}

          {scopedMeta.AllocatedSizeUnavailableFiles > 0 ? (
            <div
              className="largest-files-caveat largest-files-caveat-warning"
              data-testid="largest-files-unavailable-alloc-notice"
            >
              <strong>Allocated-block metadata unavailable:</strong>{" "}
              {formatCount(scopedMeta.AllocatedSizeUnavailableFiles)} regular{" "}
              {scopedMeta.AllocatedSizeUnavailableFiles === 1 ? "file lacked" : "files lacked"} trustworthy block-allocation metadata
              {activeMetric === "allocated"
                ? " and cannot be ranked by allocated size."
                : "; their allocated size is shown as Unavailable rather than 0 B."}
            </div>
          ) : null}

          {files.length === 0 ? (
            <div className="largest-files-empty" data-testid="largest-files-empty">
              <p className="empty-title">
                {appliedMinSizeBytes > 0
                  ? `No retained files meet the ${formatBytes(appliedMinSizeBytes)} minimum threshold.`
                  : activeMetric === "allocated" && scopedMeta.AllocatedSizeUnavailableFiles > 0
                    ? "No regular files with trustworthy allocated-block metadata are available to rank."
                    : "No regular files were recorded in this scan session."}
              </p>
              {appliedMinSizeBytes > 0 ? (
                <button
                  type="button"
                  className="btn btn-small btn-secondary"
                  disabled={loading || loadingMore}
                  onClick={() => onMinSizeChange(0)}
                  data-testid="largest-files-reset-threshold"
                >
                  Show All Sizes
                </button>
              ) : null}
            </div>
          ) : (
            <>
              <div className="table-scroll" data-testid="largest-files-table-region">
                <table className="largest-files-table">
                  <thead>
                    <tr>
                      <th scope="col" className="col-rank">#</th>
                      <th scope="col">Local Path</th>
                      <th
                        scope="col"
                        aria-sort={activeMetric === "logical" ? "descending" : "none"}
                        className={activeMetric === "logical" ? "col-active-metric" : ""}
                      >
                        Logical Size
                      </th>
                      <th
                        scope="col"
                        aria-sort={activeMetric === "allocated" ? "descending" : "none"}
                        className={activeMetric === "allocated" ? "col-active-metric" : ""}
                      >
                        Allocated Size
                      </th>
                      <th scope="col">Modified (UTC)</th>
                      <th scope="col">Accounting</th>
                    </tr>
                  </thead>
                  <tbody>
                    {files.map((item, idx) => (
                      <tr
                        key={`${item.Path}-${item.LogicalSizeBytes}-${item.AllocatedSizeBytes}-${idx}`}
                        data-testid={`largest-file-row-${idx}`}
                      >
                        <td className="cell-rank">{idx + 1}</td>
                        <td className="cell-path" title={item.Path}>
                          {item.Path}
                        </td>
                        <td
                          className={`cell-size ${activeMetric === "logical" ? "cell-size-primary" : ""}`}
                          title={formatExactBytes(item.LogicalSizeBytes)}
                        >
                          {formatBytes(item.LogicalSizeBytes)}
                        </td>
                        <td
                          className={`cell-size ${activeMetric === "allocated" ? "cell-size-primary" : ""}`}
                          title={
                            item.AllocatedSizeAvailable
                              ? formatExactBytes(item.AllocatedSizeBytes)
                              : "Allocated block metadata unavailable"
                          }
                        >
                          {item.AllocatedSizeAvailable ? (
                            formatBytes(item.AllocatedSizeBytes)
                          ) : (
                            <span className="size-unavailable">Unavailable</span>
                          )}
                        </td>
                        <td className="cell-nowrap cell-muted">
                          {formatModTimeUTC(item.ModTime)}
                        </td>
                        <td className="cell-accounting">
                          {item.Linked && item.LinkCount > 1 ? (
                            <span
                              className="file-tag file-tag-linked"
                              title={`Hard-linked file with ${formatCount(item.LinkCount)} links`}
                            >
                              Hard link ({formatCount(item.LinkCount)})
                            </span>
                          ) : item.LinkCount === 1 ? (
                            <span className="file-tag">Single path</span>
                          ) : (
                            <span
                              className="file-tag"
                              title="File link count metadata was unavailable or unsupported for this entry"
                            >
                              Link count unavailable
                            </span>
                          )}
                          {!item.CountedInTotals ? (
                            <span
                              className="file-tag file-tag-dup"
                              title="Physical size already counted via another hard-link path in deduplicated totals"
                            >
                              Duplicate link
                            </span>
                          ) : null}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>

              <div className="largest-files-footer">
                <span className="largest-files-footer-meta" data-testid="largest-files-footer-meta">
                  Ranked by <strong>{formatLargestFilesMetricLabel(activeMetric)}</strong>
                  {activeMetric === "logical" ? " (provisional default)" : ""} · Session{" "}
                  <code>{scopedMeta.ScanID}</code> · Showing {formatCount(files.length)} retained{" "}
                  {files.length === 1 ? "candidate" : "candidates"}
                  {scopedMeta.Truncated
                    ? ` (bounded at top ${formatCount(scopedMeta.CandidateCapacity)})`
                    : ""}
                  {scanIsActive && scopedMeta.MoreAvailable
                    ? " · Showing first page of live preview — pagination enables when scan finishes."
                    : ""}
                </span>

                {canLoadMore ? (
                  <button
                    type="button"
                    className="btn btn-small btn-secondary"
                    disabled={loading || loadingMore}
                    onClick={onLoadMore}
                    data-testid="largest-files-load-more"
                  >
                    {loadingMore ? "Loading More…" : "Load More"}
                  </button>
                ) : null}
              </div>
            </>
          )}
        </>
      ) : null}
    </section>
  );
}
