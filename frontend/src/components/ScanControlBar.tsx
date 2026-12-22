import { FormEvent } from "react";
import { validateRootPathInput } from "../scan/format";

interface ScanControlBarProps {
  rootPath: string;
  onRootPathChange: (value: string) => void;
  onStart: () => void;
  onCancel: () => void;
  onRefresh: () => void;
  onDismissError: () => void;
  status: string;
  scanID: string;
  active: boolean;
  initializing: boolean;
  starting: boolean;
  cancelling: boolean;
  refreshing: boolean;
  busy: boolean;
  validationError: string;
  actionError: string;
  initFailed: boolean;
}

export function ScanControlBar({
  rootPath,
  onRootPathChange,
  onStart,
  onCancel,
  onRefresh,
  onDismissError,
  status,
  scanID,
  active,
  initializing,
  starting,
  cancelling,
  refreshing,
  busy,
  validationError,
  actionError,
  initFailed,
}: ScanControlBarProps) {
  const canStart = !active && !busy && validateRootPathInput(rootPath) === null;
  const canCancel = status === "running" && !busy && Boolean(scanID);
  const canRefresh = !initializing && !busy;

  function handleSubmit(event: FormEvent) {
    event.preventDefault();
    onStart();
  }

  return (
    <section
      className="card control-card"
      aria-label="Scan controls"
      aria-busy={busy || active}
    >
      <form className="control-form" onSubmit={handleSubmit} noValidate>
        <div className="field-group">
          <label className="field-label" htmlFor="scan-root-input">
            Scan Root Directory
          </label>
          <div className="control-row">
            <input
              id="scan-root-input"
              className={`path-input ${validationError ? "path-input-invalid" : ""}`}
              type="text"
              inputMode="text"
              autoComplete="off"
              spellCheck={false}
              placeholder="/home/user/projects"
              value={rootPath}
              onChange={(e) => onRootPathChange(e.target.value)}
              disabled={active || busy}
              aria-invalid={Boolean(validationError)}
              aria-describedby={validationError ? "scan-root-error scan-root-hint" : "scan-root-hint"}
            />
            <div className="button-group">
              <button
                type="submit"
                className="btn btn-primary"
                disabled={!canStart}
              >
                {starting ? "Starting…" : "Start Scan"}
              </button>
              <button
                type="button"
                className="btn btn-stop"
                onClick={onCancel}
                disabled={!canCancel}
              >
                {cancelling || status === "cancelling" ? "Cancelling…" : "Cancel Scan"}
              </button>
              <button
                type="button"
                className="btn btn-secondary"
                onClick={onRefresh}
                disabled={!canRefresh}
              >
                {refreshing ? "Refreshing…" : "Refresh"}
              </button>
            </div>
          </div>

          {validationError ? (
            <p id="scan-root-error" role="alert" className="field-error">
              {validationError}
            </p>
          ) : null}

          <p id="scan-root-hint" className="field-hint">
            Enter an absolute Linux directory path starting with <code>/</code>. Inspects metadata read-only within the mount boundary; symlinks and nested mounts are skipped safely.
          </p>
        </div>
      </form>

      {actionError ? (
        <div role="alert" className="banner banner-error action-alert">
          <div className="banner-body">
            <strong className="banner-title">
              {initFailed ? "Unable to connect to scanner status" : "Action could not be completed"}
            </strong>
            <p className="banner-text">{actionError}</p>
          </div>
          <div className="banner-actions">
            {initFailed ? (
              <button type="button" className="btn btn-small" onClick={onRefresh} disabled={refreshing}>
                Retry
              </button>
            ) : null}
            <button
              type="button"
              className="btn btn-small btn-ghost"
              onClick={onDismissError}
              aria-label="Dismiss error message"
            >
              Dismiss
            </button>
          </div>
        </div>
      ) : null}
    </section>
  );
}
