import type { ScanSnapshot } from "../../bindings/github.com/shabayekdes/geargeeks/internal/contracts/models";
import { formatPhaseLabel } from "../scan/format";

interface ScanStatusBannerProps {
  snapshot: ScanSnapshot;
  initializing: boolean;
  scannedRootLabel: string;
}

const PHASES = [
  { id: "discovery", label: "Discovery" },
  { id: "analysis", label: "Analysis" },
  { id: "aggregation", label: "Aggregation" },
  { id: "finalized", label: "Finalized" },
] as const;

function phaseIndex(phase: string): number {
  return PHASES.findIndex((p) => p.id === phase);
}

export function ScanStatusBanner({
  snapshot,
  initializing,
  scannedRootLabel,
}: ScanStatusBannerProps) {
  if (initializing) {
    return (
      <section className="banner banner-neutral" aria-live="polite" data-testid="state-banner">
        <div className="banner-body">
          <strong className="banner-title">Loading scanner status…</strong>
          <p className="banner-text">
            Checking for an active or recently completed scan session.
          </p>
        </div>
      </section>
    );
  }

  const currentPhaseIdx = phaseIndex(snapshot.Phase);

  if (snapshot.Status === "idle" || !snapshot.ScanID) {
    return (
      <section className="banner banner-neutral" data-testid="empty-state">
        <div className="banner-body">
          <strong className="banner-title">Ready to scan</strong>
          <p className="banner-text">
            Enter a Linux directory path above and select <strong>Start Scan</strong> to inspect file counts, logical and allocated sizes, and hard-link deduplication without modifying disk contents.
          </p>
        </div>
      </section>
    );
  }

  if (snapshot.Status === "running" || snapshot.Status === "cancelling") {
    const isCancelling = snapshot.Status === "cancelling";
    return (
      <section
        className={`banner ${isCancelling ? "banner-warning" : "banner-active"}`}
        aria-live="polite"
        data-testid="active-banner"
      >
        <div className="banner-body">
          <div className="banner-header-row">
            <strong className="banner-title">
              {isCancelling
                ? "Stopping scan — closing directory handles"
                : `Scanning in progress (${formatPhaseLabel(snapshot.Phase)})`}
            </strong>
            <span className="banner-meta">
              {scannedRootLabel ? <code className="inline-path">{scannedRootLabel}</code> : null}
              <span>Session {snapshot.ScanID}</span>
            </span>
          </div>

          <div
            className="indeterminate-track"
            role="progressbar"
            aria-label={isCancelling ? "Stopping scan" : "Scan in progress"}
            aria-valuetext={isCancelling ? "Cancelling" : formatPhaseLabel(snapshot.Phase)}
          >
            <div className="indeterminate-bar" />
          </div>

          <ol className="phase-stepper" aria-label="Scan lifecycle phases">
            {PHASES.map((step, idx) => {
              const state =
                currentPhaseIdx === idx
                  ? "current"
                  : currentPhaseIdx > idx
                    ? "done"
                    : "pending";
              return (
                <li
                  key={step.id}
                  className={`phase-step phase-step-${state}`}
                  aria-current={state === "current" ? "step" : undefined}
                >
                  {step.label}
                </li>
              );
            })}
          </ol>
        </div>
      </section>
    );
  }

  if (snapshot.Status === "complete") {
    return (
      <section className="banner banner-success" data-testid="complete-banner">
        <div className="banner-body">
          <strong className="banner-title">Scan complete</strong>
          <p className="banner-text">
            All accessible entries within the scanned root were enumerated and accounted
            {scannedRootLabel ? (
              <>
                {" "}
                for <code className="inline-path">{scannedRootLabel}</code>
              </>
            ) : null}
            . Totals reflect scanned entries only, not total filesystem volume capacity.
          </p>
        </div>
      </section>
    );
  }

  if (snapshot.Status === "partial") {
    return (
      <section className="banner banner-warning" data-testid="incomplete-banner">
        <div className="banner-body">
          <strong className="banner-title">Partial scan — results may be incomplete</strong>
          <p className="banner-text">
            One or more entries could not be read or deduplication accounting was degraded. Displayed totals represent a lower-bound or approximate accounting of accessible entries, not complete coverage.
          </p>
        </div>
      </section>
    );
  }

  if (snapshot.Status === "cancelled") {
    return (
      <section className="banner banner-warning" data-testid="incomplete-banner">
        <div className="banner-body">
          <strong className="banner-title">Scan cancelled — partial progress retained</strong>
          <p className="banner-text">
            Traversal stopped before finishing. Displayed counts and sizes reflect only entries processed before cancellation and do not represent the full directory tree.
          </p>
        </div>
      </section>
    );
  }

  return (
    <section className="banner banner-error" data-testid="failed-banner">
      <div className="banner-body">
        <strong className="banner-title">Scan failed safely</strong>
        <p className="banner-text">
          The scan terminated due to an invalid root, unsupported safety capability, resource limit, or safety invariant violation. Any displayed totals are incomplete and must not be treated as complete storage accounting.
        </p>
      </div>
    </section>
  );
}
