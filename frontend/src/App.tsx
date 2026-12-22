import { AppHeader } from "./components/AppHeader";
import { ErrorDiagnosticsPanel } from "./components/ErrorDiagnosticsPanel";
import { ScanControlBar } from "./components/ScanControlBar";
import { ScanMetricsGrid } from "./components/ScanMetricsGrid";
import { ScanStatusBanner } from "./components/ScanStatusBanner";
import { useScanSession } from "./scan/useScanSession";

export default function App() {
  const session = useScanSession();

  return (
    <div className="app-frame">
      <main className="app-shell">
        <AppHeader status={session.snapshot.Status} initializing={session.initializing} />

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
