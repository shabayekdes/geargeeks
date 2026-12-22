import type {
  DirectoryBreadcrumb,
  DirectoryChildItem,
  DirectorySummary,
} from "../../bindings/github.com/shabayekdes/geargeeks/internal/contracts/models";
import {
  type DirectoryMetric,
  formatChildKindLabel,
  formatCompletenessLabel,
} from "../directoryInsights/format";
import {
  formatLargestFilesMetricLabel,
  formatModTimeUTC,
} from "../largestFiles/format";
import {
  formatBytes,
  formatCount,
  formatDedupInfo,
  formatErrorClassLabel,
  formatErrorOpLabel,
  formatExactBytes,
  formatStatusLabel,
} from "../scan/format";
import { isActiveStatus } from "../scan/state";

interface DirectoryResultSummary {
  scanID: string;
  appliedPath: string;
  appliedMetric: DirectoryMetric;
  rootPath: string;
  status: string;
  partial: boolean;
  dedupState: string;
  directory: DirectorySummary;
  totalRetainedChildren: number;
  nextCursor: string;
  moreAvailable: boolean;
  directoryIndexTruncated: boolean;
}

interface DirectoryInsightsSectionProps {
  scanID: string;
  scanStatus: string;
  metric: DirectoryMetric;
  result: DirectoryResultSummary | null;
  ancestors: DirectoryBreadcrumb[];
  children: DirectoryChildItem[];
  loading: boolean;
  loadingMore: boolean;
  hasLoaded: boolean;
  canLoadMore: boolean;
  error: string;
  onMetricChange: (metric: DirectoryMetric) => void;
  onNavigateTo: (path: string) => void;
  onNavigateUp: () => void;
  onReload: () => void;
  onLoadMore: () => void;
  onDismissError: () => void;
}

function renderDirectoryLogicalValue(dir: DirectorySummary): string {
  if (!dir.SizeKnown || dir.AccessState === "unreadable") {
    return "Unknown";
  }
  return formatBytes(dir.Sizes.DeduplicatedLogicalBytes);
}

function renderDirectoryAllocatedValue(dir: DirectorySummary): string {
  if (!dir.SizeKnown || dir.AccessState === "unreadable") {
    return "Unknown";
  }
  if (dir.AllocatedSizeState === "unavailable") {
    return "Unavailable";
  }
  return formatBytes(dir.Sizes.DeduplicatedAllocatedBytes);
}

export function DirectoryInsightsSection({
  scanID,
  scanStatus,
  metric,
  result,
  ancestors,
  children,
  loading,
  loadingMore,
  hasLoaded,
  canLoadMore,
  error,
  onMetricChange,
  onNavigateTo,
  onNavigateUp,
  onReload,
  onLoadMore,
  onDismissError,
}: DirectoryInsightsSectionProps) {
  const hasSession = Boolean(scanID) && scanStatus !== "idle";
  const scanIsActive = hasSession && isActiveStatus(scanStatus);
  const controlsDisabled = !hasSession || loading || loadingMore;
  const scopedResult = result && result.scanID === scanID ? result : null;
  const activeMetric = scopedResult?.appliedMetric ?? metric;
  const dir = scopedResult?.directory ?? null;
  const dedupInfo = scopedResult ? formatDedupInfo(scopedResult.dedupState) : null;

  return (
    <section
      className="card directory-insights-card"
      aria-labelledby="directory-insights-heading"
      aria-busy={loading || loadingMore}
      data-testid="directory-insights-section"
    >
      <div className="section-header">
        <div>
          <div className="overview-title-row">
            <h2 id="directory-insights-heading" className="section-title">
              Directory Insights
            </h2>
            {scopedResult && dir ? (
              <span className="overview-count-pill" data-testid="dir-completeness-pill">
                {formatCompletenessLabel(dir.Completeness)} ·{" "}
                {formatCount(children.length)} of {formatCount(scopedResult.totalRetainedChildren)}{" "}
                retained
              </span>
            ) : null}
          </div>
          <p className="section-caption">
            Read-only directory totals and direct children from the active scan session&apos;s bounded in-memory index. Never re-walks the filesystem or persists paths.
          </p>
        </div>

        <div className="largest-files-controls">
          <div
            className="metric-toggle-group"
            role="group"
            aria-label="Directory ranking size metric"
          >
            <button
              type="button"
              className={`btn btn-small ${metric === "logical" ? "btn-primary" : "btn-ghost"}`}
              aria-pressed={metric === "logical"}
              disabled={controlsDisabled}
              onClick={() => onMetricChange("logical")}
              data-testid="dir-metric-logical"
            >
              Logical Size
            </button>
            <button
              type="button"
              className={`btn btn-small ${metric === "allocated" ? "btn-primary" : "btn-ghost"}`}
              aria-pressed={metric === "allocated"}
              disabled={controlsDisabled}
              onClick={() => onMetricChange("allocated")}
              data-testid="dir-metric-allocated"
            >
              Allocated Size
            </button>
          </div>

          {hasSession ? (
            <button
              type="button"
              className="btn btn-small btn-secondary"
              disabled={loading || loadingMore}
              onClick={onReload}
              data-testid="dir-reload"
            >
              {loading
                ? "Loading…"
                : scanIsActive && !hasLoaded
                  ? "Preview Directory Tree"
                  : "Refresh Directory"}
            </button>
          ) : null}
        </div>
      </div>

      {error ? (
        <div
          className="banner banner-error directory-insights-alert"
          role="alert"
          data-testid="dir-error"
        >
          <div className="banner-body">
            <strong className="banner-title">Unable to load directory insights</strong>
            <p className="banner-text">{error}</p>
          </div>
          <div className="banner-actions">
            <button
              type="button"
              className="btn btn-small btn-secondary"
              aria-label="Retry loading directory"
              disabled={loading || loadingMore || !hasSession}
              onClick={onReload}
            >
              Retry
            </button>
            <button
              type="button"
              className="btn btn-small btn-ghost"
              aria-label="Dismiss directory error"
              onClick={onDismissError}
            >
              Dismiss
            </button>
          </div>
        </div>
      ) : null}

      {!hasSession ? (
        <p className="empty-inline" data-testid="dir-idle">
          Start a scan to explore directory totals, subtree counts, and direct children.
        </p>
      ) : scanIsActive && !hasLoaded && !loading ? (
        <div className="largest-files-notice" data-testid="dir-active-prompt">
          <p className="empty-inline">
            Scan <code>{scanID}</code> is in progress. Directory Insights loads the scan root automatically when traversal finishes, or choose <strong>Preview Directory Tree</strong> to inspect indexed directories so far.
          </p>
        </div>
      ) : loading && !hasLoaded ? (
        <div className="largest-files-notice" aria-live="polite" data-testid="dir-loading">
          <p className="empty-inline">
            Loading directory index for session <code>{scanID}</code>…
          </p>
        </div>
      ) : scopedResult && dir ? (
        <>
          <div className="dir-nav-bar">
            <button
              type="button"
              className="btn btn-small btn-secondary"
              disabled={!dir.ParentPath || loading || loadingMore}
              onClick={onNavigateUp}
              data-testid="dir-parent-btn"
            >
              Up to Parent
            </button>

            <nav className="dir-breadcrumbs" aria-label="Directory path" data-testid="dir-breadcrumbs">
              <ol className="dir-breadcrumb-list">
                {ancestors.map((crumb, idx) => {
                  const isCurrent = idx === ancestors.length - 1;
                  return (
                    <li key={`${crumb.Path}-${idx}`} className="dir-breadcrumb-item">
                      {idx > 0 ? (
                        <span className="dir-breadcrumb-sep" aria-hidden="true">
                          /
                        </span>
                      ) : null}
                      {isCurrent ? (
                        <span className="dir-breadcrumb-current" aria-current="location">
                          {crumb.Name}
                        </span>
                      ) : (
                        <button
                          type="button"
                          className="dir-breadcrumb-btn"
                          disabled={loading || loadingMore}
                          onClick={() => onNavigateTo(crumb.Path)}
                        >
                          {crumb.Name}
                        </button>
                      )}
                    </li>
                  );
                })}
              </ol>
            </nav>
          </div>

          {scopedResult.partial ? (
            <div
              className="largest-files-caveat largest-files-caveat-warning"
              data-testid="dir-partial-banner"
            >
              <strong>Partial scan ({formatStatusLabel(scopedResult.status)}):</strong>{" "}
              {scopedResult.status === "running"
                ? "The scan is still running. Directory totals and children reflect entries indexed so far."
                : scopedResult.status === "cancelling"
                  ? "The scan is stopping. Directory totals reflect entries processed before cancellation completes."
                  : scopedResult.status === "cancelled"
                    ? "The scan was cancelled before finishing. Directory totals are a lower bound of entries processed before cancellation."
                    : scopedResult.status === "failed"
                      ? "The scan failed safely before completion. Directory totals are incomplete and must not be treated as complete accounting."
                      : "One or more entries in this scan could not be read or deduplication was degraded."}
            </div>
          ) : null}

          {dir.AccessState === "unreadable" || !dir.SizeKnown ? (
            <div
              className="largest-files-caveat largest-files-caveat-error"
              data-testid="dir-unreadable-banner"
            >
              <strong>Directory unreadable — size unknown:</strong>{" "}
              {dir.EntryErrorClass
                ? `${formatErrorClassLabel(dir.EntryErrorClass)} during ${formatErrorOpLabel(dir.EntryErrorOp)}.`
                : "This directory could not be opened."}{" "}
              Its contents and true size are unknown and are never reported as 0 B.
            </div>
          ) : dir.Completeness === "lower_bound" ? (
            <div
              className="largest-files-caveat largest-files-caveat-warning"
              data-testid="dir-lower-bound-banner"
            >
              <strong>Lower-bound subtree total:</strong>{" "}
              {dir.SubtreeErrorCount > 0 ? (
                <>
                  {formatCount(dir.SubtreeErrorCount)}{" "}
                  {dir.SubtreeErrorCount === 1 ? "error" : "errors"}
                  {dir.InaccessibleDirectoryCount > 0
                    ? ` (${formatCount(dir.InaccessibleDirectoryCount)} unreadable ${
                        dir.InaccessibleDirectoryCount === 1 ? "directory" : "directories"
                      })`
                    : ""}{" "}
                  within this subtree.
                </>
              ) : null}{" "}
              {dedupInfo?.degraded
                ? `Deduplication state is ${dedupInfo.label}; totals are approximate.`
                : "Displayed totals exclude unreadable or unvisited content."}
            </div>
          ) : null}

          {dir.AllocatedUnavailableFiles > 0 && dir.SizeKnown ? (
            <div
              className="largest-files-caveat largest-files-caveat-warning"
              data-testid="dir-alloc-unavailable-banner"
            >
              <strong>Allocated-block metadata unavailable:</strong>{" "}
              {formatCount(dir.AllocatedUnavailableFiles)} regular{" "}
              {dir.AllocatedUnavailableFiles === 1 ? "file" : "files"} in this subtree lacked trustworthy allocation metadata
              {dir.AllocatedSizeState === "unavailable"
                ? "; directory allocated size is Unavailable (not 0 B)."
                : "; directory allocated size is a partial lower bound."}
            </div>
          ) : null}

          {dir.IndexTruncated || scopedResult.directoryIndexTruncated ? (
            <div
              className="largest-files-caveat largest-files-caveat-info"
              data-testid="dir-index-capped-banner"
            >
              <strong>Directory index cap reached:</strong>{" "}
              {dir.OmittedSubdirectories > 0
                ? `${formatCount(dir.OmittedSubdirectories)} deeper ${
                    dir.OmittedSubdirectories === 1 ? "subdirectory was" : "subdirectories were"
                  } omitted from navigable drill-down under this directory to keep memory bounded.`
                : "Some deeper subdirectories in this scan exceeded the 100,000-directory index cap."}{" "}
              Subtree totals on indexed ancestors still include all scanned entries beneath them.
            </div>
          ) : null}

          {dir.DirectChildrenTruncated ? (
            <div
              className="largest-files-caveat largest-files-caveat-info"
              data-testid="dir-children-omitted-banner"
            >
              <strong>Direct children bounded:</strong>{" "}
                  {dir.OmittedDirectEntries > 0 ? (
                    <>
                      <strong>{formatCount(dir.OmittedDirectEntries)}</strong> additional direct{" "}
                      {dir.OmittedDirectEntries === 1 ? "entry" : "entries"} omitted to keep memory bounded (apparent logical:{" "}
                      <strong>{formatBytes(dir.OmittedDirectLogicalBytes)}</strong>, deduplicated logical:{" "}
                      <strong>{formatBytes(dir.OmittedDirectDedupLogicalBytes)}</strong>, apparent allocated:{" "}
                      <strong>
                        {dir.OmittedDirectAllocUnavailable > 0 &&
                        dir.OmittedDirectAllocUnavailable >= dir.OmittedDirectEntries
                          ? "Unavailable"
                          : formatBytes(dir.OmittedDirectAllocatedBytes)}
                      </strong>
                      , deduplicated allocated:{" "}
                      <strong>
                        {dir.OmittedDirectAllocUnavailable > 0 &&
                        dir.OmittedDirectAllocUnavailable >= dir.OmittedDirectEntries
                          ? "Unavailable"
                          : formatBytes(dir.OmittedDirectDedupAllocatedBytes)}
                      </strong>
                      {dir.OmittedDirectAllocUnavailable > 0 &&
                      dir.OmittedDirectAllocUnavailable < dir.OmittedDirectEntries
                        ? ` (partial — ${formatCount(dir.OmittedDirectAllocUnavailable)} unavailable)`
                        : ""}
                      ).
                    </>
                  ) : null}
              {dir.OmittedDirectErrors > 0
                ? ` ${formatCount(dir.OmittedDirectErrors)} additional direct entry error ${
                    dir.OmittedDirectErrors === 1 ? "row" : "rows"
                  } omitted.`
                : ""}
            </div>
          ) : null}

          <div className="dir-summary-grid" data-testid="dir-summary-grid">
            <div className="metric-tile">
              <span className="metric-label">Directory Logical Size</span>
              <span className="metric-value" data-testid="dir-summary-logical">
                {renderDirectoryLogicalValue(dir)}
              </span>
              <span className="metric-subtext">
                {!dir.SizeKnown
                  ? "Unknown (directory could not be read)"
                  : dir.Sizes.LogicalBytes !== dir.Sizes.DeduplicatedLogicalBytes
                    ? `Deduplicated · apparent ${formatBytes(dir.Sizes.LogicalBytes)}`
                    : `Deduplicated (${formatExactBytes(dir.Sizes.DeduplicatedLogicalBytes)})`}
              </span>
            </div>

            <div className="metric-tile">
              <span className="metric-label">Directory Allocated Size</span>
              <span className="metric-value" data-testid="dir-summary-allocated">
                {renderDirectoryAllocatedValue(dir)}
              </span>
              <span className="metric-subtext">
                {!dir.SizeKnown
                  ? "Unknown (directory could not be read)"
                  : dir.AllocatedSizeState === "unavailable"
                    ? "Block allocation metadata unavailable"
                    : dir.AllocatedSizeState === "partial"
                      ? `Partial lower bound (${formatCount(dir.AllocatedUnavailableFiles)} unavailable)`
                      : dir.Sizes.AllocatedBytes !== dir.Sizes.DeduplicatedAllocatedBytes
                        ? `Deduplicated · apparent ${formatBytes(dir.Sizes.AllocatedBytes)}`
                        : `Deduplicated (${formatExactBytes(dir.Sizes.DeduplicatedAllocatedBytes)})`}
              </span>
            </div>

            <div className="metric-tile">
              <span className="metric-label">Files / Subdirectories</span>
              <span className="metric-value" data-testid="dir-summary-counts">
                {!dir.SizeKnown
                  ? "Unknown"
                  : `${formatCount(dir.SubtreeFiles)} / ${formatCount(dir.SubtreeDirectories)}`}
              </span>
              <span className="metric-subtext">
                {!dir.SizeKnown
                  ? "Subtree counts unavailable"
                  : `Direct: ${formatCount(dir.DirectFiles)} files · ${formatCount(dir.DirectDirectories)} subdirs`}
              </span>
            </div>

            <div
              className={`metric-tile ${
                dir.SubtreeErrorCount > 0 || !dir.SizeKnown ? "metric-tile-warning" : ""
              }`}
            >
              <span className="metric-label">Subtree Errors</span>
              <span className="metric-value" data-testid="dir-summary-errors">
                {formatCount(dir.SubtreeErrorCount)}
              </span>
              <span className="metric-subtext" data-testid="dir-summary-errors-subtext">
                {!dir.SizeKnown || dir.AccessState === "unreadable"
                  ? "Directory unreadable — contents and size unknown"
                  : dir.SubtreeErrorCount > 0
                    ? `${
                        dir.InaccessibleDirectoryCount > 0
                          ? `${formatCount(dir.InaccessibleDirectoryCount)} unreadable ${
                              dir.InaccessibleDirectoryCount === 1 ? "directory" : "directories"
                            }`
                          : `${formatCount(dir.SubtreeErrorCount)} subtree access/read ${
                              dir.SubtreeErrorCount === 1 ? "error" : "errors"
                            }`
                      }${
                        dir.SharedHardlinkRefs > 0
                          ? ` · ${formatCount(dir.SharedHardlinkRefs)} hard-link refs`
                          : ""
                      }`
                    : dir.SharedHardlinkRefs > 0
                      ? `${formatCount(dir.SharedHardlinkRefs)} hard-link refs (${formatCount(dir.DuplicateHardlinkRefs)} attributed elsewhere) · no subtree errors`
                      : "No subtree access errors"}
              </span>
            </div>
          </div>

          {children.length === 0 ? (
            <div className="largest-files-empty" data-testid="dir-empty">
              <p className="empty-title">
                {!dir.SizeKnown
                  ? "Directory contents cannot be listed because this directory is unreadable."
                  : dir.DirectChildrenTruncated
                    ? "Direct entries in this directory were omitted by the scan-wide retention cap; see the omitted reconciliation summary above."
                    : "This directory has no scanned direct children."}
              </p>
            </div>
          ) : (
            <>
              <div
                className="table-scroll"
                role="region"
                tabIndex={0}
                aria-label="Directory contents"
                data-testid="dir-children-table-region"
              >
                <table className="largest-files-table">
                  <thead>
                    <tr>
                      <th scope="col">Entry</th>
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
                      <th scope="col">Details</th>
                      <th scope="col">Status</th>
                    </tr>
                  </thead>
                  <tbody>
                    {children.map((child, idx) => {
                      const isDir = child.Kind === "directory";
                      const logicalDisplay = !child.SizeKnown
                        ? "Unknown"
                        : isDir
                          ? formatBytes(child.Sizes.DeduplicatedLogicalBytes)
                          : formatBytes(child.Sizes.LogicalBytes);
                      const allocatedDisplay = !child.SizeKnown
                        ? "Unknown"
                        : child.AllocatedSizeState === "unavailable"
                          ? "Unavailable"
                          : isDir
                            ? formatBytes(child.Sizes.DeduplicatedAllocatedBytes)
                            : formatBytes(child.Sizes.AllocatedBytes);

                      return (
                        <tr
                          key={`${child.Kind}-${child.Path}-${idx}`}
                          data-testid={`dir-child-row-${idx}`}
                        >
                          <td className="cell-path" title={child.Path}>
                            <div className="dir-entry-cell">
                              <span
                                className={`file-tag dir-kind-tag dir-kind-${child.Kind}`}
                              >
                                {formatChildKindLabel(child.Kind)}
                              </span>
                              {child.Navigable ? (
                                <button
                                  type="button"
                                  className="dir-child-link"
                                  disabled={loading || loadingMore}
                                  aria-label={`Open directory ${child.Name}`}
                                  onClick={() => onNavigateTo(child.Path)}
                                >
                                  {child.Name}
                                </button>
                              ) : (
                                <span>{child.Name}</span>
                              )}
                            </div>
                          </td>
                          <td
                            className={`cell-size ${activeMetric === "logical" ? "cell-size-primary" : ""}`}
                          >
                            {!child.SizeKnown ? (
                              <span className="size-unavailable">Unknown</span>
                            ) : (
                              logicalDisplay
                            )}
                          </td>
                          <td
                            className={`cell-size ${activeMetric === "allocated" ? "cell-size-primary" : ""}`}
                          >
                            {!child.SizeKnown || child.AllocatedSizeState === "unavailable" ? (
                              <span className="size-unavailable">{allocatedDisplay}</span>
                            ) : (
                              <>
                                {allocatedDisplay}
                                {child.AllocatedSizeState === "partial" ? (
                                  <span className="size-partial-tag"> (partial)</span>
                                ) : null}
                              </>
                            )}
                          </td>
                          <td className="cell-accounting">
                            {isDir ? (
                              child.SizeKnown ? (
                                <span className="file-tag">
                                  {formatCount(child.SubtreeFiles)} files ·{" "}
                                  {formatCount(child.SubtreeDirectories)} subdirs
                                </span>
                              ) : (
                                <span className="file-tag file-tag-dup">Contents unknown</span>
                              )
                            ) : child.Kind === "regular" ? (
                              <>
                                {child.Linked && child.LinkCount > 1 ? (
                                  <span className="file-tag file-tag-linked">
                                    Hard link ({formatCount(child.LinkCount)})
                                  </span>
                                ) : child.LinkCount === 1 ? (
                                  <span className="file-tag">Single path</span>
                                ) : (
                                  <span
                                    className="file-tag"
                                    title="File link count metadata was unavailable or unsupported for this entry"
                                  >
                                    Link count unavailable
                                  </span>
                                )}
                                {!child.CountedInTotals ? (
                                  <span
                                    className="file-tag file-tag-dup"
                                    title="Physical size attributed to lexicographically smaller hard-link path"
                                  >
                                    Duplicate link
                                  </span>
                                ) : null}
                              </>
                            ) : child.Kind === "error" ? (
                              <span className="file-tag file-tag-dup">
                                {formatErrorOpLabel(child.ErrorOp)}
                              </span>
                            ) : (
                              <span className="file-tag">
                                {child.ModTime ? formatModTimeUTC(child.ModTime) : "Metadata only"}
                              </span>
                            )}
                          </td>
                          <td className="cell-nowrap">
                            {child.Kind === "error" || !child.SizeKnown ? (
                              <span className="dir-status-error">
                                {child.ErrorClass
                                  ? formatErrorClassLabel(child.ErrorClass)
                                  : "Unreadable"}
                              </span>
                            ) : isDir && child.Completeness === "lower_bound" ? (
                              <span className="dir-status-warning">
                                Lower Bound
                                {child.ErrorCount > 0
                                  ? ` (${formatCount(child.ErrorCount)})`
                                  : ""}
                              </span>
                            ) : isDir ? (
                              <span className="dir-status-ok">Complete</span>
                            ) : (
                              <span className="cell-muted">
                                {child.ModTime ? formatModTimeUTC(child.ModTime) : "—"}
                              </span>
                            )}
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>

              <div className="largest-files-footer">
                <span className="largest-files-footer-meta" data-testid="dir-footer-meta">
                  Ranked by <strong>{formatLargestFilesMetricLabel(activeMetric)}</strong> · Path{" "}
                  <code>{dir.Path}</code> · Showing {formatCount(children.length)} of{" "}
                  {formatCount(scopedResult.totalRetainedChildren)} retained{" "}
                  {scopedResult.totalRetainedChildren === 1 ? "child" : "children"}
                  {scanIsActive && scopedResult.moreAvailable
                    ? " · Showing first page of live preview — pagination enables when scan finishes."
                    : ""}
                </span>

                {canLoadMore ? (
                  <button
                    type="button"
                    className="btn btn-small btn-secondary"
                    disabled={loading || loadingMore}
                    onClick={onLoadMore}
                    data-testid="dir-load-more"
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
