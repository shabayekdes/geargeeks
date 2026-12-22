import { useCallback, useEffect, useRef, useState } from "react";
import * as LargestFilesService from "../../bindings/github.com/shabayekdes/geargeeks/internal/app/largestfilesservice";
import type { LargestFileItem } from "../../bindings/github.com/shabayekdes/geargeeks/internal/contracts/models";
import { isActiveStatus, isTerminalStatus } from "../scan/state";
import {
  DEFAULT_LARGEST_FILES_METRIC,
  DEFAULT_LARGEST_FILES_PAGE_SIZE,
  type LargestFilesMetric,
  type NormalizedLargestFilesResult,
  formatLargestFilesError,
  normalizeLargestFilesResult,
} from "./format";

const EMPTY_FILES: LargestFileItem[] = [];

interface ScopedResultState {
  scanID: string;
  appliedMetric: LargestFilesMetric;
  appliedMinSizeBytes: number;
  files: LargestFileItem[];
  meta: Omit<NormalizedLargestFilesResult, "Files">;
}

interface ScopedErrorState {
  scanID: string;
  message: string;
}

interface ScopedLoadingState {
  scanID: string;
  loading: boolean;
  loadingMore: boolean;
}

export interface LargestFilesState {
  metric: LargestFilesMetric;
  minSizeBytes: number;
  appliedMinSizeBytes: number;
  files: LargestFileItem[];
  meta: Omit<NormalizedLargestFilesResult, "Files"> | null;
  loading: boolean;
  loadingMore: boolean;
  hasLoaded: boolean;
  canLoadMore: boolean;
  error: string;
  setMetric: (metric: LargestFilesMetric) => void;
  setMinSizeBytes: (minSizeBytes: number) => void;
  loadFirstPage: () => Promise<void>;
  loadMore: () => Promise<void>;
  dismissError: () => void;
}

export function useLargestFiles(
  scanID: string,
  scanStatus: string,
  pageSize = DEFAULT_LARGEST_FILES_PAGE_SIZE
): LargestFilesState {
  const [metric, setMetricState] = useState<LargestFilesMetric>(DEFAULT_LARGEST_FILES_METRIC);
  const [minSizeBytes, setMinSizeBytesState] = useState<number>(0);
  const [resultState, setResultState] = useState<ScopedResultState | null>(null);
  const [errorState, setErrorState] = useState<ScopedErrorState | null>(null);
  const [loadingState, setLoadingState] = useState<ScopedLoadingState>({
    scanID: "",
    loading: false,
    loadingMore: false,
  });
  const [previewRequestedForScan, setPreviewRequestedForScan] = useState("");

  const mountedRef = useRef(true);
  const requestSeqRef = useRef(0);
  const activeScanIDRef = useRef(scanID);
  const scanStatusRef = useRef(scanStatus);
  const metricRef = useRef(metric);
  const minSizeRef = useRef(minSizeBytes);
  const resultStateRef = useRef(resultState);
  const inFlightFirstPageRef = useRef(false);
  const inFlightAppendRef = useRef(false);

  activeScanIDRef.current = scanID;
  scanStatusRef.current = scanStatus;
  metricRef.current = metric;
  minSizeRef.current = minSizeBytes;
  resultStateRef.current = resultState;

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      requestSeqRef.current += 1;
    };
  }, []);

  // Invalidate any in-flight queries and drop retained state whenever ScanID
  // changes. Render-time scoping below also guarantees zero single-frame flash
  // of previous-session paths or errors before this effect runs.
  useEffect(() => {
    requestSeqRef.current += 1;
    inFlightFirstPageRef.current = false;
    inFlightAppendRef.current = false;
    setResultState(null);
    setErrorState(null);
    setLoadingState({ scanID, loading: false, loadingMore: false });
    setPreviewRequestedForScan("");
  }, [scanID]);

  const executeQuery = useCallback(
    async (
      targetScanID: string,
      targetMetric: LargestFilesMetric,
      targetMinSize: number,
      cursor: string,
      append: boolean
    ) => {
      if (!targetScanID) {
        return;
      }
      if (append && (inFlightAppendRef.current || inFlightFirstPageRef.current)) {
        return;
      }
      const seq = ++requestSeqRef.current;
      if (append) {
        inFlightAppendRef.current = true;
        setLoadingState({ scanID: targetScanID, loading: false, loadingMore: true });
      } else {
        inFlightFirstPageRef.current = true;
        inFlightAppendRef.current = false;
        setLoadingState({ scanID: targetScanID, loading: true, loadingMore: false });
      }

      try {
        const raw = await LargestFilesService.QueryLargestFiles(targetScanID, {
          Metric: targetMetric,
          MinSizeBytes: targetMinSize,
          Cursor: cursor,
          Limit: pageSize,
        });
        if (
          !mountedRef.current ||
          seq !== requestSeqRef.current ||
          activeScanIDRef.current !== targetScanID ||
          metricRef.current !== targetMetric ||
          minSizeRef.current !== targetMinSize
        ) {
          return;
        }
        const normalized = normalizeLargestFilesResult(raw);
        if (normalized.ScanID !== targetScanID) {
          return;
        }
        const { Files: pageFiles, ...restMeta } = normalized;
        setResultState((prev) => {
          const canAppend =
            append &&
            prev !== null &&
            prev.scanID === targetScanID &&
            prev.appliedMetric === targetMetric &&
            prev.appliedMinSizeBytes === targetMinSize;
          return {
            scanID: targetScanID,
            appliedMetric: targetMetric,
            appliedMinSizeBytes: targetMinSize,
            files: canAppend ? [...prev.files, ...pageFiles] : pageFiles,
            meta: restMeta,
          };
        });
        setErrorState(null);
      } catch (err) {
        if (
          !mountedRef.current ||
          seq !== requestSeqRef.current ||
          activeScanIDRef.current !== targetScanID ||
          metricRef.current !== targetMetric ||
          minSizeRef.current !== targetMinSize
        ) {
          return;
        }
        setErrorState({
          scanID: targetScanID,
          message: formatLargestFilesError(err),
        });
      } finally {
        if (seq === requestSeqRef.current) {
          inFlightFirstPageRef.current = false;
          inFlightAppendRef.current = false;
        }
        if (mountedRef.current && seq === requestSeqRef.current) {
          setLoadingState({ scanID: targetScanID, loading: false, loadingMore: false });
        }
      }
    },
    [pageSize]
  );

  // Automatically fetch page 1 when the active scan reaches a terminal status,
  // or when metric/threshold changes for a terminal scan or an opted-in active
  // scan preview. Never poll on every progress tick.
  const isTerminal = Boolean(scanID) && isTerminalStatus(scanStatus);
  const isActivePreview =
    Boolean(scanID) && isActiveStatus(scanStatus) && previewRequestedForScan === scanID;

  useEffect(() => {
    if (!scanID) {
      return;
    }
    if (isTerminal || isActivePreview) {
      void executeQuery(scanID, metric, minSizeBytes, "", false);
    }
  }, [scanID, isTerminal, isActivePreview, metric, minSizeBytes, executeQuery]);

  const setMetric = useCallback((nextMetric: LargestFilesMetric) => {
    setMetricState(nextMetric);
  }, []);

  const setMinSizeBytes = useCallback((nextMinSize: number) => {
    const sanitized =
      Number.isFinite(nextMinSize) && nextMinSize >= 0 ? Math.trunc(nextMinSize) : 0;
    setMinSizeBytesState(sanitized);
  }, []);

  const loadFirstPage = useCallback(async () => {
    if (!scanID) {
      return;
    }
    if (isActiveStatus(scanStatus) && previewRequestedForScan !== scanID) {
      setPreviewRequestedForScan(scanID);
      return;
    }
    await executeQuery(scanID, metricRef.current, minSizeRef.current, "", false);
  }, [scanID, scanStatus, previewRequestedForScan, executeQuery]);

  const loadMore = useCallback(async () => {
    const current = resultStateRef.current;
    if (
      !scanID ||
      isActiveStatus(scanStatusRef.current) ||
      !current ||
      current.scanID !== scanID ||
      current.appliedMetric !== metricRef.current ||
      current.appliedMinSizeBytes !== minSizeRef.current ||
      !current.meta.MoreAvailable ||
      !current.meta.NextCursor ||
      inFlightAppendRef.current ||
      inFlightFirstPageRef.current
    ) {
      return;
    }
    await executeQuery(
      scanID,
      metricRef.current,
      minSizeRef.current,
      current.meta.NextCursor,
      true
    );
  }, [scanID, executeQuery]);

  const dismissError = useCallback(() => {
    setErrorState(null);
  }, []);

  // Synchronous render-time ScanID scoping: even before passive effects flush,
  // a transition to a new or idle ScanID never exposes previous-scan rows,
  // metadata, loading flags, or error messages.
  const scopedResult =
    scanID && resultState && resultState.scanID === scanID ? resultState : null;
  const scopedError =
    scanID && errorState && errorState.scanID === scanID ? errorState.message : "";
  const loading = Boolean(scanID && loadingState.scanID === scanID && loadingState.loading);
  const loadingMore = Boolean(
    scanID && loadingState.scanID === scanID && loadingState.loadingMore
  );
  const files = scopedResult ? scopedResult.files : EMPTY_FILES;
  const meta = scopedResult ? scopedResult.meta : null;
  const hasLoaded = scopedResult !== null;
  const appliedMinSizeBytes = scopedResult ? scopedResult.appliedMinSizeBytes : minSizeBytes;
  const queryMatchesApplied = Boolean(
    scopedResult &&
      scopedResult.appliedMetric === metric &&
      scopedResult.appliedMinSizeBytes === minSizeBytes
  );
  const canLoadMore = Boolean(
    scopedResult &&
      scopedResult.meta.MoreAvailable &&
      scopedResult.meta.NextCursor &&
      !isActiveStatus(scanStatus) &&
      queryMatchesApplied
  );

  return {
    metric,
    minSizeBytes,
    appliedMinSizeBytes,
    files,
    meta,
    loading,
    loadingMore,
    hasLoaded,
    canLoadMore,
    error: scopedError,
    setMetric,
    setMinSizeBytes,
    loadFirstPage,
    loadMore,
    dismissError,
  };
}
