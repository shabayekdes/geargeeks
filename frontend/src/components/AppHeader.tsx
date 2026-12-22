import { formatStatusLabel } from "../scan/format";

interface AppHeaderProps {
  status: string;
  initializing: boolean;
}

export function AppHeader({ status, initializing }: AppHeaderProps) {
  const effectiveStatus = initializing ? "loading" : status || "idle";
  const label = initializing ? "Connecting…" : formatStatusLabel(status);

  return (
    <header className="app-header">
      <div className="app-brand">
        <div className="app-title-row">
          <h1 className="app-title">GearGeeks</h1>
          <span className="app-module-tag">Storage Analyzer</span>
          <span className="mode-pill" title="Read-only metadata inspection only. No files are modified or deleted.">
            Read-Only
          </span>
        </div>
        <p className="app-subtitle">
          Bounded read-only Linux directory metadata scan with hard-link accounting
        </p>
      </div>

      <div className="header-status">
        <span
          role="status"
          aria-live="polite"
          data-testid="scan-status"
          className={`status-badge status-${effectiveStatus}`}
        >
          <span className="status-dot" aria-hidden="true" />
          {label}
        </span>
      </div>
    </header>
  );
}
