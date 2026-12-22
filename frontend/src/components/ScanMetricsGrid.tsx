import type { ScanSnapshot } from "../../bindings/github.com/shabayekdes/geargeeks/internal/contracts/models";
import {
  formatBytes,
  formatCount,
  formatDedupInfo,
  formatExactBytes,
  formatPhaseLabel,
} from "../scan/format";

interface ScanMetricsGridProps {
  snapshot: ScanSnapshot;
}

export function ScanMetricsGrid({ snapshot }: ScanMetricsGridProps) {
  const dedup = formatDedupInfo(snapshot.DedupState);
  const hasIncompleteScope =
    snapshot.Status === "partial" ||
    snapshot.Status === "cancelled" ||
    snapshot.Status === "failed";

  return (
    <section className="card metrics-card" aria-labelledby="metrics-heading">
      <div className="section-header">
        <div>
          <h2 id="metrics-heading" className="section-title">
            Scanned Entry Totals
          </h2>
          <p className="section-caption">
            Measurements cover enumerated files and directories under the scan root only — not filesystem volume capacity.
          </p>
        </div>
        {hasIncompleteScope ? (
          <span className="scope-caveat-pill" data-testid="incomplete-scope-pill">
            Incomplete scope
          </span>
        ) : null}
      </div>

      <div className="metrics-group">
        <h3 className="group-heading">Enumeration &amp; Accounting</h3>
        <div className="metrics-grid">
          <div className="metric-tile">
            <span className="metric-label">Directories Scanned</span>
            <span className="metric-value" data-testid="metric-directories">
              {formatCount(snapshot.Directories)}
            </span>
            <span className="metric-subtext">Visited directories within mount boundary</span>
          </div>

          <div className="metric-tile">
            <span className="metric-label">Regular Files Scanned</span>
            <span className="metric-value" data-testid="metric-files">
              {formatCount(snapshot.Files)}
            </span>
            <span className="metric-subtext">Metadata-only entries (no file contents read)</span>
          </div>

          <div className={`metric-tile metric-tile-${dedup.tone}`}>
            <span className="metric-label">Deduplication State</span>
            <span className="metric-value metric-value-text" data-testid="scan-dedup">
              {dedup.label}
            </span>
            <span className="metric-subtext">{dedup.description}</span>
          </div>

          <div className={`metric-tile ${snapshot.Errors.Total > 0 ? "metric-tile-warning" : ""}`}>
            <span className="metric-label">Errors Recorded</span>
            <span className="metric-value" data-testid="error-total">
              {formatCount(snapshot.Errors.Total)}
            </span>
            <span className="metric-subtext">
              {snapshot.Errors.Total === 0
                ? "No access or read issues recorded"
                : "See error diagnostics below"}
            </span>
          </div>
        </div>
      </div>

      <div className="metrics-group">
        <h3 className="group-heading">
          Size Measures
          {dedup.degraded ? (
            <span className="inline-caveat">Deduplicated totals are approximate</span>
          ) : null}
        </h3>
        <div className="metrics-grid">
          <div className="metric-tile">
            <span className="metric-label">Logical Size</span>
            <span className="metric-value" data-testid="metric-logical">
              {formatBytes(snapshot.Sizes.LogicalBytes)}
            </span>
            <span className="metric-subtext">
              Apparent file size sum ({formatExactBytes(snapshot.Sizes.LogicalBytes)})
            </span>
          </div>

          <div className="metric-tile">
            <span className="metric-label">Allocated Size</span>
            <span className="metric-value" data-testid="metric-allocated">
              {formatBytes(snapshot.Sizes.AllocatedBytes)}
            </span>
            <span className="metric-subtext">
              Apparent disk blocks ({formatExactBytes(snapshot.Sizes.AllocatedBytes)})
            </span>
          </div>

          <div className={`metric-tile ${dedup.degraded ? "metric-tile-warning" : ""}`}>
            <span className="metric-label">Deduplicated Logical Size</span>
            <span className="metric-value" data-testid="metric-dedup-logical">
              {formatBytes(snapshot.Sizes.DeduplicatedLogicalBytes)}
            </span>
            <span className="metric-subtext">
              Hard links counted once ({formatExactBytes(snapshot.Sizes.DeduplicatedLogicalBytes)})
            </span>
          </div>

          <div className={`metric-tile ${dedup.degraded ? "metric-tile-warning" : ""}`}>
            <span className="metric-label">Deduplicated Allocated Size</span>
            <span className="metric-value" data-testid="metric-dedup-allocated">
              {formatBytes(snapshot.Sizes.DeduplicatedAllocatedBytes)}
            </span>
            <span className="metric-subtext">
              Allocated blocks deduplicated ({formatExactBytes(snapshot.Sizes.DeduplicatedAllocatedBytes)})
            </span>
          </div>
        </div>
      </div>

      <dl className="session-meta" aria-label="Session diagnostics">
        <div className="session-meta-item">
          <dt>Scan ID</dt>
          <dd data-testid="scan-id">{snapshot.ScanID || "—"}</dd>
        </div>
        <div className="session-meta-item">
          <dt>Phase</dt>
          <dd data-testid="scan-phase">{formatPhaseLabel(snapshot.Phase)}</dd>
        </div>
        <div className="session-meta-item">
          <dt>Sequence</dt>
          <dd data-testid="scan-sequence">{formatCount(snapshot.Sequence)}</dd>
        </div>
      </dl>
    </section>
  );
}
