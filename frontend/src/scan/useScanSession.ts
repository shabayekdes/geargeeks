import { useCallback, useEffect, useRef, useState } from "react";
import { Events } from "@wailsio/runtime";
import { ScanProgress, ScanTerminal } from "../../bindings/events";
import * as ScanService from "../../bindings/github.com/shabayekdes/geargeeks/internal/app/scanservice";
import type {
  ScanProgressEvent,
  ScanSnapshot,
  ScanTerminalEvent,
} from "../../bindings/github.com/shabayekdes/geargeeks/internal/contracts/models";
import {
  formatActionError,
  isScanNotFoundError,
  validateRootPathInput,
} from "./format";
import {
  applyAuthoritativeSnapshot,
  applyProgressEvent,
  applyTerminalEvent,
  emptySnapshot,
  isActiveStatus,
  isTerminalStatus,
  recordCompletedScanID,
} from "./state";

interface ScopedRootPath {
  scanID: string;
  path: string;
}

export interface ScanSessionState {
  rootPath: string;
  setRootPath: (value: string) => void;
  scannedRootLabel: string;
  snapshot: ScanSnapshot;
  initializing: boolean;
  starting: boolean;
  cancelling: boolean;
  refreshing: boolean;
  busy: boolean;
  active: boolean;
  validationError: string;
  actionError: string;
  initFailed: boolean;
  startScan: () => Promise<void>;
  cancelScan: () => Promise<void>;
  refreshStatus: (scanID?: string) => Promise<void>;
  dismissError: () => void;
}

export function useScanSession(): ScanSessionState {
  const [rootPath, setRootPathRaw] = useState("");
  const [scannedRoot, setScannedRoot] = useState<ScopedRootPath | null>(null);
  const [snapshot, setSnapshot] = useState<ScanSnapshot>(emptySnapshot);
  const [initializing, setInitializing] = useState(true);
  const [starting, setStarting] = useState(false);
  const [cancelling, setCancelling] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [validationError, setValidationError] = useState("");
  const [actionError, setActionError] = useState("");
  const [initFailed, setInitFailed] = useState(false);

  const completedIDsRef = useRef<Set<string>>(new Set());
  const inFlightActionRef = useRef(false);
  const mountedRef = useRef(true);

  const setRootPath = useCallback((value: string) => {
    setRootPathRaw(value);
    setValidationError("");
  }, []);

  const dismissError = useCallback(() => {
    setActionError("");
    setInitFailed(false);
  }, []);

  const recordTerminalIfNeeded = useCallback((snap: ScanSnapshot) => {
    if (snap.ScanID && isTerminalStatus(snap.Status)) {
      recordCompletedScanID(completedIDsRef.current, snap.ScanID);
    }
  }, []);

  const refreshStatus = useCallback(
    async (scanID?: string) => {
      if (inFlightActionRef.current) {
        return;
      }
      inFlightActionRef.current = true;
      setRefreshing(true);
      try {
        const targetID = scanID ?? "";
        let raw: ScanSnapshot;
        let allowSwitch = targetID === "";
        try {
          raw = await ScanService.GetScanStatus(targetID);
        } catch (err) {
          if (targetID !== "" && isScanNotFoundError(err)) {
            raw = await ScanService.GetScanStatus("");
            allowSwitch = true;
          } else {
            throw err;
          }
        }
        if (!mountedRef.current) {
          return;
        }
        setActionError("");
        setInitFailed(false);
        setSnapshot((prev) => {
          const next = applyAuthoritativeSnapshot(prev, raw, { allowSwitch });
          recordTerminalIfNeeded(next);
          return next;
        });
      } catch (err) {
        if (!mountedRef.current) {
          return;
        }
        setActionError(formatActionError(err));
      } finally {
        inFlightActionRef.current = false;
        if (mountedRef.current) {
          setRefreshing(false);
        }
      }
    },
    [recordTerminalIfNeeded]
  );

  useEffect(() => {
    mountedRef.current = true;

    async function hydrate() {
      try {
        const raw = await ScanService.GetScanStatus("");
        if (!mountedRef.current) {
          return;
        }
        setInitFailed(false);
        setActionError("");
        setSnapshot((prev) => {
          const next = applyAuthoritativeSnapshot(prev, raw, { allowSwitch: true });
          recordTerminalIfNeeded(next);
          return next;
        });
      } catch (err) {
        if (!mountedRef.current) {
          return;
        }
        setInitFailed(true);
        setActionError(formatActionError(err));
      } finally {
        if (mountedRef.current) {
          setInitializing(false);
        }
      }
    }

    void hydrate();

    const offProgress = Events.On(ScanProgress, (event) => {
      if (!mountedRef.current) {
        return;
      }
      const progress = event.data as ScanProgressEvent | undefined;
      setSnapshot((prev) => applyProgressEvent(prev, progress, completedIDsRef.current));
    });

    const offTerminal = Events.On(ScanTerminal, (event) => {
      if (!mountedRef.current) {
        return;
      }
      const terminal = event.data as ScanTerminalEvent | undefined;
      setSnapshot((prev) => {
        const next = applyTerminalEvent(prev, terminal, completedIDsRef.current);
        recordTerminalIfNeeded(next);
        return next;
      });
    });

    return () => {
      mountedRef.current = false;
      offProgress();
      offTerminal();
    };
  }, [recordTerminalIfNeeded]);

  useEffect(() => {
    if (!actionError) {
      return;
    }
    function handleWindowKeyDown(event: KeyboardEvent) {
      if (event.key === "Escape") {
        dismissError();
      }
    }
    window.addEventListener("keydown", handleWindowKeyDown);
    return () => {
      window.removeEventListener("keydown", handleWindowKeyDown);
    };
  }, [actionError, dismissError]);

  const startScan = useCallback(async () => {
    const validation = validateRootPathInput(rootPath);
    if (validation) {
      setValidationError(validation);
      return;
    }
    if (inFlightActionRef.current || isActiveStatus(snapshot.Status)) {
      return;
    }
    inFlightActionRef.current = true;
    setValidationError("");
    setActionError("");
    setInitFailed(false);
    setStarting(true);

    const requestedPath = rootPath.trim();
    try {
      const raw = await ScanService.StartScan(requestedPath);
      if (!mountedRef.current) {
        return;
      }
      setScannedRoot(raw.ScanID ? { scanID: raw.ScanID, path: requestedPath } : null);
      setSnapshot((prev) => {
        const next = applyAuthoritativeSnapshot(prev, raw, { allowSwitch: true });
        recordTerminalIfNeeded(next);
        return next;
      });
    } catch (err) {
      if (!mountedRef.current) {
        return;
      }
      setActionError(formatActionError(err));
    } finally {
      inFlightActionRef.current = false;
      if (mountedRef.current) {
        setStarting(false);
      }
    }
  }, [recordTerminalIfNeeded, rootPath, snapshot.Status]);

  const cancelScan = useCallback(async () => {
    if (inFlightActionRef.current || !snapshot.ScanID || snapshot.Status !== "running") {
      return;
    }
    inFlightActionRef.current = true;
    setActionError("");
    setCancelling(true);
    try {
      const raw = await ScanService.CancelScan(snapshot.ScanID);
      if (!mountedRef.current) {
        return;
      }
      setSnapshot((prev) => {
        const next = applyAuthoritativeSnapshot(prev, raw);
        recordTerminalIfNeeded(next);
        return next;
      });
    } catch (err) {
      if (!mountedRef.current) {
        return;
      }
      setActionError(formatActionError(err));
    } finally {
      inFlightActionRef.current = false;
      if (mountedRef.current) {
        setCancelling(false);
      }
    }
  }, [recordTerminalIfNeeded, snapshot.ScanID, snapshot.Status]);

  const active = isActiveStatus(snapshot.Status);
  const busy = initializing || starting || cancelling || refreshing;
  const scannedRootLabel =
    scannedRoot && snapshot.ScanID && scannedRoot.scanID === snapshot.ScanID
      ? scannedRoot.path
      : "";

  return {
    rootPath,
    setRootPath,
    scannedRootLabel,
    snapshot,
    initializing,
    starting,
    cancelling,
    refreshing,
    busy,
    active,
    validationError,
    actionError,
    initFailed,
    startScan,
    cancelScan,
    refreshStatus,
    dismissError,
  };
}
