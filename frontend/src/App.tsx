import { useLayoutEffect } from "react";
import { AppHeader } from "./components/AppHeader";
import { DirectoryInsightsSection } from "./components/DirectoryInsightsSection";
import { ErrorDiagnosticsPanel } from "./components/ErrorDiagnosticsPanel";
import { LargestFilesSection } from "./components/LargestFilesSection";
import { ScanControlBar } from "./components/ScanControlBar";
import { ScanMetricsGrid } from "./components/ScanMetricsGrid";
import { ScanStatusBanner } from "./components/ScanStatusBanner";
import { VolumeOverviewSection } from "./components/VolumeOverviewSection";
import { useDirectoryInsights } from "./directoryInsights/useDirectoryInsights";
import { useLargestFiles } from "./largestFiles/useLargestFiles";
import { useScanSession } from "./scan/useScanSession";
import { useVolumes } from "./volumes/useVolumes";

export default function App() {
  const session = useScanSession();
  const volumes = useVolumes();
  const directoryInsights = useDirectoryInsights(session.snapshot.ScanID, session.snapshot.Status);
  const largestFiles = useLargestFiles(session.snapshot.ScanID, session.snapshot.Status);

  const hasVolumeError = Boolean(volumes.error);
  const hasScanError = Boolean(session.actionError);
  const hasDirectoryError = Boolean(directoryInsights.error);
  const hasLargestFilesError = Boolean(largestFiles.error);
  const dismissVolumeError = volumes.dismissError;
  const dismissScanError = session.dismissError;
  const dismissDirectoryError = directoryInsights.dismissError;
  const dismissLargestFilesError = largestFiles.dismissError;

  // Coordinate window-level Escape dismissal so pressing Escape dismisses one
  // alert at a time (focused alert first, otherwise top-down deterministic order)
  // rather than clearing multiple alerts simultaneously.
  useLayoutEffect(() => {
    if (!hasVolumeError && !hasScanError && !hasDirectoryError && !hasLargestFilesError) {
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
      if (
        hasDirectoryError &&
        activeEl instanceof Element &&
        activeEl.closest(".directory-insights-alert")
      ) {
        dismissDirectoryError();
        return;
      }
      if (
        hasLargestFilesError &&
        activeEl instanceof Element &&
        activeEl.closest(".largest-files-alert")
      ) {
        dismissLargestFilesError();
        return;
      }
      if (hasVolumeError) {
        dismissVolumeError();
        return;
      }
      if (hasScanError) {
        dismissScanError();
        return;
      }
      if (hasDirectoryError) {
        dismissDirectoryError();
        return;
      }
      if (hasLargestFilesError) {
        dismissLargestFilesError();
      }
    }
    window.addEventListener("keydown", handleWindowKeyDown);
    return () => {
      window.removeEventListener("keydown", handleWindowKeyDown);
    };
  }, [
    hasVolumeError,
    hasScanError,
    hasDirectoryError,
    hasLargestFilesError,
    dismissVolumeError,
    dismissScanError,
    dismissDirectoryError,
    dismissLargestFilesError,
  ]);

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

        <DirectoryInsightsSection
          scanID={session.snapshot.ScanID}
          scanStatus={session.snapshot.Status}
          metric={directoryInsights.metric}
          result={directoryInsights.result}
          ancestors={directoryInsights.ancestors}
          children={directoryInsights.children}
          loading={directoryInsights.loading}
          loadingMore={directoryInsights.loadingMore}
          hasLoaded={directoryInsights.hasLoaded}
          canLoadMore={directoryInsights.canLoadMore}
          error={directoryInsights.error}
          onMetricChange={directoryInsights.setMetric}
          onNavigateTo={directoryInsights.navigateTo}
          onNavigateUp={directoryInsights.navigateUp}
          onReload={() => void directoryInsights.loadFirstPage()}
          onLoadMore={() => void directoryInsights.loadMore()}
          onDismissError={directoryInsights.dismissError}
        />

        <LargestFilesSection
          scanID={session.snapshot.ScanID}
          scanStatus={session.snapshot.Status}
          metric={largestFiles.metric}
          minSizeBytes={largestFiles.minSizeBytes}
          appliedMinSizeBytes={largestFiles.appliedMinSizeBytes}
          files={largestFiles.files}
          meta={largestFiles.meta}
          loading={largestFiles.loading}
          loadingMore={largestFiles.loadingMore}
          hasLoaded={largestFiles.hasLoaded}
          canLoadMore={largestFiles.canLoadMore}
          error={largestFiles.error}
          onMetricChange={largestFiles.setMetric}
          onMinSizeChange={largestFiles.setMinSizeBytes}
          onReload={() => void largestFiles.loadFirstPage()}
          onLoadMore={() => void largestFiles.loadMore()}
          onDismissError={largestFiles.dismissError}
        />

        <ErrorDiagnosticsPanel
          errors={session.snapshot.Errors}
          status={session.snapshot.Status}
        />
      </main>
    </div>
  );
}
