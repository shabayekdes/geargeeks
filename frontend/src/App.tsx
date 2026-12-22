import { useEffect } from "react";
import { AppHeader } from "./components/AppHeader";
import { ErrorDiagnosticsPanel } from "./components/ErrorDiagnosticsPanel";
import { ScanControlBar } from "./components/ScanControlBar";
import { ScanMetricsGrid } from "./components/ScanMetricsGrid";
import { ScanStatusBanner } from "./components/ScanStatusBanner";
import { VolumeOverviewSection } from "./components/VolumeOverviewSection";
import { useScanSession } from "./scan/useScanSession";
import { useVolumes } from "./volumes/useVolumes";

export default function App() {
  const session = useScanSession();
  const volumes = useVolumes();

  const hasVolumeError = Boolean(volumes.error);
  const hasScanError = Boolean(session.actionError);
  const dismissVolumeError = volumes.dismissError;
  const dismissScanError = session.dismissError;

  // Coordinate window-level Escape dismissal so pressing Escape dismisses one
  // alert at a time (focused alert first, otherwise top-down deterministic order)
  // rather than clearing both volume and scan alerts simultaneously.
  useEffect(() => {
    if (!hasVolumeError && !hasScanError) {
      return;
    }
    function handleWindowKeyDown(event: KeyboardEvent) {
      if (event.key !== "Escape") {
        return;
      }
      const activeEl = document.activeElement;
      if (hasVolumeError && activeEl instanceof Element && activeEl.closest(".overview-alert")) {
        dismissVolumeError();
        return;
      }
      if (hasScanError && activeEl instanceof Element && activeEl.closest(".action-alert")) {
        dismissScanError();
        return;
      }
      if (hasVolumeError) {
        dismissVolumeError();
        return;
      }
      if (hasScanError) {
        dismissScanError();
      }
    }
    window.addEventListener("keydown", handleWindowKeyDown);
    return () => {
      window.removeEventListener("keydown", handleWindowKeyDown);
    };
  }, [hasVolumeError, hasScanError, dismissVolumeError, dismissScanError]);

  function handleSelectVolume(mountPoint: string) {
    session.setRootPath(mountPoint);
    const input = document.getElementById("scan-root-input");
    if (input instanceof HTMLInputElement && !input.disabled) {
      input.focus();
    }
  }

  function handleDirectScanVolume(mountPoint: string) {
    void session.startScan(mountPoint);
  }

  return (
    <div className="app-frame">
      <main className="app-shell">
        <AppHeader status={session.snapshot.Status} initializing={session.initializing} />

        <VolumeOverviewSection
          overview={volumes.overview}
          loading={volumes.loading}
          refreshing={volumes.refreshing}
          hasLoaded={volumes.hasLoaded}
          error={volumes.error}
          selectedRootPath={session.rootPath}
          scanActive={session.active}
          scanBusy={session.busy}
          onRefresh={() => void volumes.refreshVolumes()}
          onDismissError={volumes.dismissError}
          onSelectVolume={handleSelectVolume}
          onDirectScanVolume={handleDirectScanVolume}
        />

        <ScanControlBar
          rootPath={session.rootPath}
          onRootPathChange={session.setRootPath}
          onStart={() => void session.startScan()}
          onCancel={() => void session.cancelScan()}
          onRefresh={() => void session.refreshStatus(session.snapshot.ScanID)}
          onDismissError={session.dismissError}
          status={session.snapshot.Status}
          scanID={session.snapshot.ScanID}
          active={session.active}
          initializing={session.initializing}
          starting={session.starting}
          cancelling={session.cancelling}
          refreshing={session.refreshing}
          busy={session.busy}
          validationError={session.validationError}
          actionError={session.actionError}
          initFailed={session.initFailed}
        />

        <ScanStatusBanner
          snapshot={session.snapshot}
          initializing={session.initializing}
          scannedRootLabel={session.scannedRootLabel}
        />

        <ScanMetricsGrid snapshot={session.snapshot} />

        <ErrorDiagnosticsPanel
          errors={session.snapshot.Errors}
          status={session.snapshot.Status}
        />
      </main>
    </div>
  );
}
