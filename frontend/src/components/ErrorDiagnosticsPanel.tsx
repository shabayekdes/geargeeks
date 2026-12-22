import { useState } from "react";
import type {
  ErrorClassCount,
  ScanErrorSample,
  ScanErrorSummary,
} from "../../bindings/github.com/shabayekdes/geargeeks/internal/contracts/models";
import {
  formatCount,
  formatErrorClassLabel,
  formatErrorOpLabel,
} from "../scan/format";

interface ErrorDiagnosticsPanelProps {
  errors: ScanErrorSummary;
  status: string;
}

export function ErrorDiagnosticsPanel({ errors, status }: ErrorDiagnosticsPanelProps) {
  const byClass: ErrorClassCount[] = errors.ByClass ?? [];
  const samples: ScanErrorSample[] = errors.Samples ?? [];
  const [samplesExpanded, setSamplesExpanded] = useState(true);

  const hasErrors = errors.Total > 0 || samples.length > 0 || byClass.length > 0;

  return (
    <section className="card errors-card" aria-labelledby="errors-heading">
      <div className="section-header">
        <div>
          <h2 id="errors-heading" className="section-title">
            Scan Errors &amp; Diagnostics
          </h2>
          <p className="section-caption">
            Sanitized local-session error summary. Sample paths are ephemeral and are never persisted or exported.
          </p>
        </div>
        {samples.length > 0 ? (
          <button
            type="button"
            className="btn btn-small btn-ghost"
            aria-expanded={samplesExpanded}
            aria-controls="error-samples-region"
            onClick={() => setSamplesExpanded((prev) => !prev)}
          >
            {samplesExpanded
              ? `Hide Samples (${formatCount(samples.length)})`
              : `Show Samples (${formatCount(samples.length)})`}
          </button>
        ) : null}
      </div>

      {!hasErrors ? (
        <p className="empty-inline" data-testid="no-errors-state">
          {status === "idle"
            ? "No errors to display. Start a scan to inspect a directory."
            : "No read or permission errors reported."}
        </p>
      ) : (
        <>
          <div className="error-summary-bar" data-testid="error-class-summary">
            <span className="error-pill error-pill-total">
              Total: <strong>{formatCount(errors.Total)}</strong>
            </span>
            {byClass.map((entry) => (
              <span key={entry.Class} className="error-pill">
                {formatErrorClassLabel(entry.Class)}: <strong>{formatCount(entry.Count)}</strong>
              </span>
            ))}
          </div>

          {errors.SamplesDropped > 0 ? (
            <p className="dropped-notice" data-testid="dropped-samples-notice">
              Showing {formatCount(samples.length)} bounded error{" "}
              {samples.length === 1 ? "sample" : "samples"};{" "}
              <strong>{formatCount(errors.SamplesDropped)}</strong> additional{" "}
              {errors.SamplesDropped === 1 ? "sample was" : "samples were"} omitted to keep memory bounded.
            </p>
          ) : null}

          {samples.length > 0 && samplesExpanded ? (
            <div id="error-samples-region" className="table-scroll" data-testid="error-samples">
              <table className="error-table">
                <thead>
                  <tr>
                    <th scope="col">Class</th>
                    <th scope="col">Operation</th>
                    <th scope="col">Local Path</th>
                    <th scope="col">Message</th>
                  </tr>
                </thead>
                <tbody>
                  {samples.map((sample, idx) => (
                    <tr key={`${sample.Class}-${sample.Op}-${sample.Path}-${idx}`}>
                      <td className="cell-nowrap">{formatErrorClassLabel(sample.Class)}</td>
                      <td className="cell-nowrap">{formatErrorOpLabel(sample.Op)}</td>
                      <td className="cell-path">{sample.Path || "—"}</td>
                      <td>{sample.Message || "—"}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          ) : null}

          {samples.length === 0 && errors.Total > 0 ? (
            <p className="empty-inline">
              Error counts were recorded, but detailed samples are not retained for this summary.
            </p>
          ) : null}
        </>
      )}
    </section>
  );
}
